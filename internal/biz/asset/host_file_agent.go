package asset

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	sshclient "github.com/ydcloud-dy/opshub/pkg/ssh"
)

const (
	hostArchiveMaxFiles = 5000
	hostArchiveMaxDepth = 16
	hostArchiveMaxBytes = int64(2 * 1024 * 1024 * 1024) // 2 GiB
	// The reverse proxy additionally allows multipart framing overhead. Keep
	// the payload limit here to protect non-HTTP callers as well.
	HostFileMaxUploadBytes     = int64(512 * 1024 * 1024) // 512 MiB
	HostFileMultipartOverhead  = int64(10 * 1024 * 1024)
	hostUploadMaxFilenameBytes = 180
	hostUploadRenameAttempts   = 1000
)

// HostFileConflictPolicy controls how a single-host upload handles an existing
// destination. The zero value is deliberately not accepted after parsing so
// every storage implementation receives an explicit policy.
type HostFileConflictPolicy string

const (
	HostFileConflictPolicyError     HostFileConflictPolicy = "error"
	HostFileConflictPolicyOverwrite HostFileConflictPolicy = "overwrite"
	HostFileConflictPolicyRename    HostFileConflictPolicy = "rename"
	HostFileConflictPolicySkip      HostFileConflictPolicy = "skip"
)

var (
	ErrHostFileConflict       = errors.New("目标文件已存在")
	ErrHostFileInvalidRequest = errors.New("文件上传参数无效")
	ErrHostFileUploadTooLarge = errors.New("上传文件超过大小限制")
)

type HostFileUploadResult struct {
	Status         string                 `json:"status"`
	TransferID     string                 `json:"transferId,omitempty"`
	Size           int64                  `json:"size"`
	Filename       string                 `json:"filename"`
	RemotePath     string                 `json:"remotePath"`
	ConflictPolicy HostFileConflictPolicy `json:"conflictPolicy"`
	Transport      string                 `json:"transport"`
	Atomic         bool                   `json:"atomic"`
}

// ParseHostFileConflictPolicy applies the safe default and rejects unknown
// values rather than silently falling back to overwriting a remote file.
func ParseHostFileConflictPolicy(value string) (HostFileConflictPolicy, error) {
	switch HostFileConflictPolicy(strings.ToLower(strings.TrimSpace(value))) {
	case "", HostFileConflictPolicyError:
		return HostFileConflictPolicyError, nil
	case HostFileConflictPolicyOverwrite:
		return HostFileConflictPolicyOverwrite, nil
	case HostFileConflictPolicyRename:
		return HostFileConflictPolicyRename, nil
	case HostFileConflictPolicySkip:
		return HostFileConflictPolicySkip, nil
	default:
		return "", fmt.Errorf("%w: conflictPolicy 仅支持 error、overwrite、rename 或 skip", ErrHostFileInvalidRequest)
	}
}

type hostArchiveState struct {
	fileCount int
	totalSize int64
}

func newHostArchiveState() *hostArchiveState {
	return &hostArchiveState{}
}

func (s *hostArchiveState) checkDepth(depth int) error {
	if depth > hostArchiveMaxDepth {
		return fmt.Errorf("目录层级过深，超过限制（最大 %d 层）", hostArchiveMaxDepth)
	}
	return nil
}

func (s *hostArchiveState) addFile(size int64) error {
	if s.fileCount+1 > hostArchiveMaxFiles {
		return fmt.Errorf("目录文件数量过多，超过限制（最大 %d 个）", hostArchiveMaxFiles)
	}
	if size < 0 {
		size = 0
	}
	nextTotal := s.totalSize + size
	if nextTotal > hostArchiveMaxBytes {
		return fmt.Errorf("目录总大小超过限制（最大 %s）", formatBinarySize(hostArchiveMaxBytes))
	}
	s.fileCount++
	s.totalSize = nextTotal
	return nil
}

func (uc *HostUseCase) shouldUseAgentFileProxy(host *Host) bool {
	// File transport is independent of collection/desktop management mode.
	// Resolving the endpoint verifies the bound Agent and its access token.
	return host != nil && host.OSType == OSTypeWindows
}

func (uc *HostUseCase) listFilesViaSSH(ctx context.Context, host *Host, remotePath string) ([]*HostFileEntry, error) {
	sshClient, displayPath, actualPath, err := uc.openSSHFileSession(ctx, host, remotePath)
	if err != nil {
		return nil, err
	}
	defer sshClient.Close()

	statInfo, err := sshClient.StatFile(actualPath)
	if err != nil {
		return nil, fmt.Errorf("路径不存在或无权限访问: %s, 错误: %w", actualPath, err)
	}
	if !statInfo.IsDir {
		return nil, fmt.Errorf("路径不是目录: %s", displayPath)
	}

	files, err := sshClient.ListDir(actualPath)
	if err != nil {
		return nil, fmt.Errorf("列出目录失败: %w", err)
	}

	entries := make([]*HostFileEntry, 0, len(files))
	for _, item := range files {
		entries = append(entries, &HostFileEntry{
			Name:    item.Name,
			Path:    joinLinuxDisplayPath(displayPath, item.Name),
			Size:    item.Size,
			Mode:    item.Mode,
			IsDir:   item.IsDir,
			ModTime: item.ModTime,
		})
	}

	return entries, nil
}

func (uc *HostUseCase) uploadFileViaSSH(ctx context.Context, host *Host, reader io.Reader, remotePath, filename string, policy HostFileConflictPolicy) (*HostFileUploadResult, error) {
	sshClient, displayPath, actualPath, err := uc.openSSHFileSession(ctx, host, remotePath)
	if err != nil {
		return nil, err
	}
	defer sshClient.Close()

	sftpClient, err := sshClient.NewSFTPClient()
	if err != nil {
		return nil, fmt.Errorf("创建 SFTP 客户端失败: %w", err)
	}
	defer sftpClient.Close()

	result, err := UploadSFTPFileAtomic(ctx, sftpClient, reader, actualPath, filename, policy)
	if err != nil {
		return nil, fmt.Errorf("上传文件失败: %w", err)
	}
	result.RemotePath = joinLinuxDisplayPath(displayPath, result.Filename)
	result.Transport = "sftp"
	return result, nil
}

// UploadSFTPFileAtomic stages bytes in the destination directory and exposes
// them only after a successful close/rename. It is exported so file distribution
// uses the exact same no-partial-write semantics as single-host uploads.
func UploadSFTPFileAtomic(ctx context.Context, sftpClient *sftp.Client, reader io.Reader, directory, filename string, policy HostFileConflictPolicy) (*HostFileUploadResult, error) {
	if sftpClient == nil || reader == nil {
		return nil, fmt.Errorf("%w: 上传内容不能为空", ErrHostFileInvalidRequest)
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("上传已取消: %w", err)
	}

	safeName, err := SanitizeHostUploadFilename(filename)
	if err != nil {
		return nil, err
	}
	policy, err = ParseHostFileConflictPolicy(string(policy))
	if err != nil {
		return nil, err
	}
	directory = strings.TrimSpace(directory)
	if directory == "" || strings.ContainsRune(directory, '\x00') {
		return nil, fmt.Errorf("%w: 目标目录无效", ErrHostFileInvalidRequest)
	}

	finalName, exists, err := resolveSFTPUploadName(sftpClient, directory, safeName, policy)
	if err != nil {
		return nil, err
	}
	finalPath := pathpkg.Join(directory, finalName)
	result := &HostFileUploadResult{
		Status:         "uploaded",
		Filename:       finalName,
		RemotePath:     finalPath,
		ConflictPolicy: policy,
		Transport:      "sftp",
		Atomic:         true,
	}
	if exists && policy == HostFileConflictPolicySkip {
		result.Status = "skipped"
		return result, nil
	}

	tempPath, tempFile, err := createSFTPStagingFile(sftpClient, directory, safeName)
	if err != nil {
		return nil, err
	}
	tempPresent := true
	defer func() {
		if tempPresent {
			_ = sftpClient.Remove(tempPath)
		}
	}()

	limited := newHostUploadLimitReader(&contextReader{ctx: ctx, reader: reader}, HostFileMaxUploadBytes)
	if _, err := io.Copy(tempFile, limited); err != nil {
		_ = tempFile.Close()
		return nil, err
	}
	if _, supported := sftpClient.HasExtension("fsync@openssh.com"); supported {
		if err := tempFile.Sync(); err != nil {
			_ = tempFile.Close()
			return nil, fmt.Errorf("刷新临时文件失败: %w", err)
		}
	}
	if err := tempFile.Close(); err != nil {
		return nil, fmt.Errorf("关闭临时文件失败: %w", err)
	}

	if policy == HostFileConflictPolicySkip || policy == HostFileConflictPolicyError {
		_, destinationExists, statErr := sftpPathExists(sftpClient, finalPath)
		if statErr != nil {
			return nil, statErr
		}
		if destinationExists {
			if policy == HostFileConflictPolicySkip {
				result.Status = "skipped"
				return result, nil
			}
			return nil, fmt.Errorf("%w: %s", ErrHostFileConflict, finalPath)
		}
	}

	if policy == HostFileConflictPolicyOverwrite {
		_, destinationExists, statErr := sftpPathExists(sftpClient, finalPath)
		if statErr != nil {
			return nil, statErr
		}
		if destinationExists {
			if _, supported := sftpClient.HasExtension("posix-rename@openssh.com"); !supported {
				return nil, fmt.Errorf("目标服务器不支持原子覆盖，请改用 rename 或 skip 策略")
			}
			if err := sftpClient.PosixRename(tempPath, finalPath); err != nil {
				return nil, fmt.Errorf("原子替换目标文件失败: %w", err)
			}
			tempPresent = false
			return result, nil
		}
	}

	if err := sftpClient.Rename(tempPath, finalPath); err != nil {
		return nil, fmt.Errorf("提交上传文件失败: %w", err)
	}
	tempPresent = false
	return result, nil
}

func resolveSFTPUploadName(sftpClient *sftp.Client, directory, filename string, policy HostFileConflictPolicy) (string, bool, error) {
	targetPath := pathpkg.Join(directory, filename)
	info, exists, err := sftpPathExists(sftpClient, targetPath)
	if err != nil {
		return "", false, err
	}
	if exists && info.IsDir() {
		return "", false, fmt.Errorf("%w: 目标路径是目录: %s", ErrHostFileConflict, targetPath)
	}
	if !exists || policy == HostFileConflictPolicyOverwrite || policy == HostFileConflictPolicySkip {
		return filename, exists, nil
	}
	if policy == HostFileConflictPolicyError {
		return "", true, fmt.Errorf("%w: %s", ErrHostFileConflict, targetPath)
	}

	for index := 1; index <= hostUploadRenameAttempts; index++ {
		candidate := renamedHostUploadFilename(filename, index)
		candidateInfo, candidateExists, statErr := sftpPathExists(sftpClient, pathpkg.Join(directory, candidate))
		if statErr != nil {
			return "", false, statErr
		}
		if candidateExists && candidateInfo.IsDir() {
			continue
		}
		if !candidateExists {
			return candidate, false, nil
		}
	}
	return "", false, fmt.Errorf("无法为 %s 生成可用的重命名目标", filename)
}

func sftpPathExists(sftpClient *sftp.Client, remotePath string) (os.FileInfo, bool, error) {
	info, err := sftpClient.Lstat(remotePath)
	if err == nil {
		return info, true, nil
	}
	if os.IsNotExist(err) || errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("检查远程文件失败: %s: %w", remotePath, err)
}

func createSFTPStagingFile(sftpClient *sftp.Client, directory, filename string) (string, *sftp.File, error) {
	for attempt := 0; attempt < 4; attempt++ {
		token := make([]byte, 8)
		if _, err := rand.Read(token); err != nil {
			return "", nil, fmt.Errorf("生成临时文件名失败: %w", err)
		}
		tempName := "." + filename + ".opshub-" + hex.EncodeToString(token) + ".part"
		tempPath := pathpkg.Join(directory, tempName)
		file, err := sftpClient.OpenFile(tempPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err == nil {
			return tempPath, file, nil
		}
		if !os.IsExist(err) {
			return "", nil, fmt.Errorf("创建远程临时文件失败: %w", err)
		}
	}
	return "", nil, fmt.Errorf("创建远程临时文件失败: 临时文件名冲突")
}

// SanitizeHostUploadFilename validates that a browser-supplied name is a plain
// filename, never a path selected by the client.
func SanitizeHostUploadFilename(filename string) (string, error) {
	filename = strings.TrimSpace(filename)
	if filename == "" || filename == "." || filename == ".." {
		return "", fmt.Errorf("%w: 文件名不能为空", ErrHostFileInvalidRequest)
	}
	if len([]byte(filename)) > hostUploadMaxFilenameBytes {
		return "", fmt.Errorf("%w: 文件名过长", ErrHostFileInvalidRequest)
	}
	if strings.ContainsAny(filename, "/\\") || strings.ContainsRune(filename, '\x00') {
		return "", fmt.Errorf("%w: 文件名不能包含路径分隔符", ErrHostFileInvalidRequest)
	}
	for _, char := range filename {
		if char < 0x20 || char == 0x7f {
			return "", fmt.Errorf("%w: 文件名不能包含控制字符", ErrHostFileInvalidRequest)
		}
	}
	return filename, nil
}

func renamedHostUploadFilename(filename string, index int) string {
	extension := pathpkg.Ext(filename)
	lowerName := strings.ToLower(filename)
	for _, compoundExtension := range []string{".tar.gz", ".tar.bz2", ".tar.xz", ".tar.zst"} {
		if strings.HasSuffix(lowerName, compoundExtension) {
			extension = filename[len(filename)-len(compoundExtension):]
			break
		}
	}
	base := strings.TrimSuffix(filename, extension)
	return fmt.Sprintf("%s (%d)%s", base, index, extension)
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}

type hostUploadLimitReader struct {
	reader    io.Reader
	remaining int64
}

func newHostUploadLimitReader(reader io.Reader, maximum int64) io.Reader {
	return &hostUploadLimitReader{reader: reader, remaining: maximum}
}

func (r *hostUploadLimitReader) Read(buffer []byte) (int, error) {
	if len(buffer) == 0 {
		return 0, nil
	}
	if r.remaining <= 0 {
		var probe [1]byte
		count, err := r.reader.Read(probe[:])
		if count > 0 {
			return 0, fmt.Errorf("%w（最大 %s）", ErrHostFileUploadTooLarge, formatBinarySize(HostFileMaxUploadBytes))
		}
		return 0, err
	}
	readSize := int64(len(buffer))
	if readSize > r.remaining+1 {
		readSize = r.remaining + 1
	}
	count, err := r.reader.Read(buffer[:readSize])
	if int64(count) > r.remaining {
		allowed := int(r.remaining)
		r.remaining = 0
		return allowed, fmt.Errorf("%w（最大 %s）", ErrHostFileUploadTooLarge, formatBinarySize(HostFileMaxUploadBytes))
	}
	r.remaining -= int64(count)
	return count, err
}

func (uc *HostUseCase) downloadFileViaSSH(ctx context.Context, host *Host, remotePath string, writer io.Writer) error {
	sshClient, _, actualPath, err := uc.openSSHFileSession(ctx, host, remotePath)
	if err != nil {
		return err
	}
	defer sshClient.Close()

	statInfo, err := sshClient.StatFile(actualPath)
	if err != nil {
		return fmt.Errorf("读取文件信息失败: %w", err)
	}

	if statInfo.IsDir {
		return uc.downloadDirectoryViaSSH(ctx, sshClient, actualPath, remotePath, writer)
	}

	if err := sshClient.DownloadToWriter(actualPath, writer); err != nil {
		return fmt.Errorf("下载文件失败: %w", err)
	}

	return nil
}

func (uc *HostUseCase) downloadDirectoryViaSSH(ctx context.Context, sshClient *sshclient.Client, actualPath, remotePath string, writer io.Writer) error {
	sftpClient, err := sshClient.NewSFTPClient()
	if err != nil {
		return fmt.Errorf("创建 SFTP 客户端失败: %w", err)
	}
	defer sftpClient.Close()

	zipWriter := zip.NewWriter(writer)
	rootName := deriveDirectoryArchiveBaseName(remotePath, actualPath)
	archiveState := newHostArchiveState()
	if err := uc.addSSHDirectoryToZip(ctx, sftpClient, actualPath, rootName, 0, archiveState, zipWriter); err != nil {
		_ = zipWriter.Close()
		return err
	}
	if err := zipWriter.Close(); err != nil {
		return fmt.Errorf("生成压缩文件失败: %w", err)
	}

	return nil
}

func (uc *HostUseCase) addSSHDirectoryToZip(ctx context.Context, sftpClient *sftp.Client, remotePath, archivePath string, depth int, archiveState *hostArchiveState, zipWriter *zip.Writer) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("下载已取消: %w", err)
	}
	if err := archiveState.checkDepth(depth); err != nil {
		return err
	}

	items, err := sftpClient.ReadDir(remotePath)
	if err != nil {
		return fmt.Errorf("读取目录失败: %s, 错误: %w", remotePath, err)
	}

	if len(items) == 0 {
		if err := addEmptyDirectoryToZip(zipWriter, archivePath); err != nil {
			return fmt.Errorf("写入空目录失败: %s, 错误: %w", archivePath, err)
		}
		return nil
	}

	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("下载已取消: %w", err)
		}

		entryName := sanitizeArchivePathSegment(item.Name())
		if entryName == "" {
			continue
		}

		childRemotePath := pathpkg.Join(remotePath, item.Name())
		childArchivePath := pathpkg.Join(archivePath, entryName)

		if item.IsDir() {
			if err := uc.addSSHDirectoryToZip(ctx, sftpClient, childRemotePath, childArchivePath, depth+1, archiveState, zipWriter); err != nil {
				return err
			}
			continue
		}

		if err := archiveState.addFile(item.Size()); err != nil {
			return err
		}

		if err := addSSHFileToZip(sftpClient, childRemotePath, childArchivePath, item, zipWriter); err != nil {
			return err
		}
	}

	return nil
}

func addSSHFileToZip(sftpClient *sftp.Client, remotePath, archivePath string, info os.FileInfo, zipWriter *zip.Writer) error {
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return fmt.Errorf("创建压缩条目失败: %w", err)
	}
	header.Name = archivePath
	header.Method = zip.Deflate

	entryWriter, err := zipWriter.CreateHeader(header)
	if err != nil {
		return fmt.Errorf("创建压缩条目失败: %w", err)
	}

	remoteFile, err := sftpClient.Open(remotePath)
	if err != nil {
		return fmt.Errorf("打开远程文件失败: %s, 错误: %w", remotePath, err)
	}
	defer remoteFile.Close()

	if _, err := io.Copy(entryWriter, remoteFile); err != nil {
		return fmt.Errorf("写入压缩条目失败: %s, 错误: %w", archivePath, err)
	}

	return nil
}

func (uc *HostUseCase) deleteFileViaSSH(ctx context.Context, host *Host, remotePath string) error {
	sshClient, _, actualPath, err := uc.openSSHFileSession(ctx, host, remotePath)
	if err != nil {
		return err
	}
	defer sshClient.Close()

	if err := sshClient.RemoveFile(actualPath); err != nil {
		return fmt.Errorf("删除文件失败: %w", err)
	}

	return nil
}

func (uc *HostUseCase) openSSHFileSession(ctx context.Context, host *Host, remotePath string) (*sshclient.Client, string, string, error) {
	if host.CredentialID == 0 {
		return nil, "", "", fmt.Errorf("主机未配置凭证")
	}

	credential, err := uc.credentialRepo.GetByIDDecrypted(ctx, host.CredentialID)
	if err != nil {
		return nil, "", "", fmt.Errorf("获取凭证失败: %w", err)
	}

	sshClient, err := uc.openFileSSHClient(ctx, host, credential)
	if err != nil {
		return nil, "", "", fmt.Errorf("创建SSH连接失败: %w", err)
	}

	displayPath, actualPath, err := resolveLinuxRemotePath(sshClient, remotePath)
	if err != nil {
		sshClient.Close()
		return nil, "", "", err
	}

	return sshClient, displayPath, actualPath, nil
}

func (uc *HostUseCase) openFileSSHClient(ctx context.Context, host *Host, credential *Credential) (*sshclient.Client, error) {
	if host.AgentSiteGatewayID == 0 {
		return uc.createSSHClientContext(ctx, host, credential)
	}
	if uc.siteGateway == nil || uc.siteFileHostKey == nil {
		return nil, fmt.Errorf("站点文件传输尚未配置")
	}
	stream, gateway, err := uc.siteGateway.OpenSiteTerminal(ctx, host.ID, host.AgentSiteGatewayID)
	if err != nil {
		return nil, fmt.Errorf("站点网关文件通道建立失败: %w", err)
	}
	var privateKey []byte
	if credential.Type == "key" {
		privateKey = []byte(credential.PrivateKey)
	}
	address := net.JoinHostPort(host.IP, strconv.Itoa(host.Port))
	client, err := sshclient.NewClientFromConnContext(ctx, stream, host.IP, host.Port, host.SSHUser,
		credential.Password, privateKey, credential.Passphrase, uc.siteFileHostKey(ctx, host.ID, address))
	if err != nil {
		return nil, fmt.Errorf("经站点网关 %s 连接 %s 失败: %w", gateway, address, err)
	}
	return client, nil
}

// ExecuteReadOnlyDiagnosticSSH executes a single pre-validated read-only Linux diagnostic command
// over direct SSH or through the host's bound Site Gateway reverse tunnel, enforcing a strict timeout and 32KB output cap.
func (uc *HostUseCase) ExecuteReadOnlyDiagnosticSSH(
	ctx context.Context,
	hostID uint,
	command string,
	timeout time.Duration,
) (output string, exitCode int, viaGateway string, hostName string, hostIP string, truncated bool, err error) {
	if hostID == 0 {
		return "", -1, "", "", "", false, fmt.Errorf("缺少目标主机 ID")
	}
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil || host == nil {
		return "", -1, "", "", "", false, fmt.Errorf("目标主机不存在或已删除")
	}
	hostName = host.Name
	hostIP = host.IP
	if strings.EqualFold(strings.TrimSpace(host.OSType), OSTypeWindows) {
		return "", -1, "", hostName, hostIP, false, fmt.Errorf("目标主机 [%s] 为 Windows 系统，不支持 Linux SSH 命令；请改用 get_host_telemetry_and_snapshot 查看其实时进程、监听端口与磁盘快照", hostName)
	}
	if !host.AllowsSSHAccess() || host.CredentialID == 0 {
		return "", -1, "", hostName, hostIP, false, fmt.Errorf("目标主机 [%s] 未启用 SSH 终端或未配置 SSH 凭据；请改用 get_host_telemetry_and_snapshot 查看 Agent 实时快照", hostName)
	}
	credential, err := uc.credentialRepo.GetByIDDecrypted(ctx, host.CredentialID)
	if err != nil || credential == nil {
		return "", -1, "", hostName, hostIP, false, fmt.Errorf("读取主机 SSH 凭据失败: %w", err)
	}

	if host.AgentSiteGatewayID != 0 {
		viaGateway = fmt.Sprintf("SiteGateway#%d", host.AgentSiteGatewayID)
	}
	if timeout <= 0 || timeout > 12*time.Second {
		timeout = 8 * time.Second
	}

	sshClient, err := uc.openFileSSHClient(ctx, host, credential)
	if err != nil {
		return "", -1, viaGateway, hostName, hostIP, false, err
	}
	defer sshClient.Close()

	out, code, trunc, execErr := sshClient.ExecuteBoundedReadOnly(ctx, command, timeout, 32*1024)
	return out, code, viaGateway, hostName, hostIP, trunc, execErr
}

func resolveLinuxRemotePath(sshClient *sshclient.Client, remotePath string) (string, string, error) {
	displayPath := strings.TrimSpace(remotePath)
	if displayPath == "" {
		displayPath = "~"
	}

	actualPath := displayPath
	if strings.HasPrefix(displayPath, "~") {
		homeDir, err := sshClient.Execute("echo $HOME")
		if err != nil {
			return "", "", fmt.Errorf("获取用户主目录失败: %w", err)
		}
		actualPath = strings.Replace(displayPath, "~", strings.TrimSpace(homeDir), 1)
	}

	return displayPath, actualPath, nil
}

func joinLinuxDisplayPath(basePath, name string) string {
	basePath = strings.TrimSpace(basePath)
	switch basePath {
	case "", "~":
		return "~/" + name
	case "/":
		return "/" + name
	default:
		return strings.TrimRight(basePath, "/") + "/" + name
	}
}

func (uc *HostUseCase) listFilesViaAgent(ctx context.Context, host *Host, remotePath string) ([]*HostFileEntry, error) {
	endpoint, _, err := uc.resolveAgentFileEndpoint(ctx, host)
	if err != nil {
		return nil, err
	}

	return uc.listFilesViaAgentWithAuth(ctx, endpoint, remotePath)
}

func (uc *HostUseCase) listFilesViaAgentWithAuth(ctx context.Context, endpoint agentFileEndpoint, remotePath string) ([]*HostFileEntry, error) {
	reqURL, err := buildAgentFileURL(endpoint.address, "/files", strings.TrimSpace(remotePath))
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("创建 Agent 请求失败: %w", err)
	}

	resp, err := endpoint.do(req, 45*time.Second)
	if err != nil {
		return nil, fmt.Errorf("请求 Agent 文件列表失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("请求 Agent 文件列表失败: %s", readAgentFileError(resp.Body))
	}

	var entries []*HostFileEntry
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil {
		return nil, fmt.Errorf("解析 Agent 文件列表失败: %w", err)
	}

	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	return entries, nil
}

func (uc *HostUseCase) uploadFileViaAgent(ctx context.Context, host *Host, reader io.Reader, remotePath, filename string, policy HostFileConflictPolicy) (*HostFileUploadResult, error) {
	return uc.uploadFileViaAgentOptions(ctx, host, reader, remotePath, filename, policy, HostFileUploadOptions{Size: -1})
}

func (uc *HostUseCase) uploadFileViaAgentWithAuth(ctx context.Context, endpoint agentFileEndpoint, host *Host, reader io.Reader, remotePath, filename string, policy HostFileConflictPolicy) (*HostFileUploadResult, error) {
	safeName, err := SanitizeHostUploadFilename(filename)
	if err != nil {
		return nil, err
	}
	policy, err = ParseHostFileConflictPolicy(string(policy))
	if err != nil {
		return nil, err
	}

	entries, err := uc.listFilesViaAgentWithAuth(ctx, endpoint, remotePath)
	if err != nil {
		return nil, fmt.Errorf("检查 Agent 目标目录失败: %w", err)
	}
	finalName, exists, err := resolveAgentUploadName(entries, safeName, policy, host != nil && host.OSType == OSTypeWindows)
	if err != nil {
		return nil, err
	}
	finalPath := pathpkg.Join(strings.TrimSpace(remotePath), finalName)
	if host != nil && host.OSType == OSTypeWindows {
		finalPath = joinWindowsRemotePath(remotePath, finalName)
	}
	result := &HostFileUploadResult{
		Status:         "uploaded",
		Filename:       finalName,
		RemotePath:     finalPath,
		ConflictPolicy: policy,
		Transport:      "agent",
		// Agents prior to the atomic-upload capability write directly to the
		// destination. We keep them compatible but report this accurately.
		Atomic: false,
	}
	if exists && policy == HostFileConflictPolicySkip {
		result.Status = "skipped"
		return result, nil
	}

	pr, pw := io.Pipe()
	defer pr.Close()
	writer := multipart.NewWriter(pw)

	go func() {
		defer pw.Close()
		defer writer.Close()

		if err := writer.WriteField("path", strings.TrimSpace(remotePath)); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if err := writer.WriteField("conflictPolicy", string(policy)); err != nil {
			_ = pw.CloseWithError(err)
			return
		}

		part, err := writer.CreateFormFile("file", finalName)
		if err != nil {
			_ = pw.CloseWithError(err)
			return
		}

		limited := newHostUploadLimitReader(&contextReader{ctx: ctx, reader: reader}, HostFileMaxUploadBytes)
		if _, err := io.Copy(part, limited); err != nil {
			_ = pw.CloseWithError(err)
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(endpoint.address, "/")+"/files/upload", pr)
	if err != nil {
		return nil, fmt.Errorf("创建 Agent 上传请求失败: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-OpsHub-Conflict-Policy", string(policy))

	resp, err := endpoint.do(req, 30*time.Minute)
	if err != nil {
		return nil, fmt.Errorf("上传文件到 Agent 失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("上传文件到 Agent 失败: %s", readAgentFileError(resp.Body))
	}

	return result, nil
}

func resolveAgentUploadName(entries []*HostFileEntry, filename string, policy HostFileConflictPolicy, caseInsensitive bool) (string, bool, error) {
	lookup := make(map[string]*HostFileEntry, len(entries))
	keyFor := func(value string) string {
		if caseInsensitive {
			return strings.ToLower(value)
		}
		return value
	}
	for _, entry := range entries {
		if entry != nil {
			lookup[keyFor(entry.Name)] = entry
		}
	}

	existing := lookup[keyFor(filename)]
	if existing == nil {
		return filename, false, nil
	}
	if existing.IsDir {
		return "", true, fmt.Errorf("%w: 目标路径是目录: %s", ErrHostFileConflict, filename)
	}
	switch policy {
	case HostFileConflictPolicyError:
		return "", true, fmt.Errorf("%w: %s", ErrHostFileConflict, filename)
	case HostFileConflictPolicyOverwrite, HostFileConflictPolicySkip:
		return filename, true, nil
	case HostFileConflictPolicyRename:
		for index := 1; index <= hostUploadRenameAttempts; index++ {
			candidate := renamedHostUploadFilename(filename, index)
			if lookup[keyFor(candidate)] == nil {
				return candidate, false, nil
			}
		}
		return "", false, fmt.Errorf("无法为 %s 生成可用的重命名目标", filename)
	default:
		return "", false, fmt.Errorf("%w: conflictPolicy 无效", ErrHostFileInvalidRequest)
	}
}

func (uc *HostUseCase) downloadFileViaAgent(ctx context.Context, host *Host, remotePath string, writer io.Writer) error {
	endpoint, _, err := uc.resolveAgentFileCapabilities(ctx, host)
	if err != nil {
		return err
	}

	normalizedPath := normalizeWindowsAgentPath(remotePath)
	if normalizedPath == "" {
		return fmt.Errorf("请指定具体路径")
	}

	_, listErr := uc.listFilesViaAgentWithAuth(ctx, endpoint, normalizedPath)
	if listErr == nil {
		return uc.downloadDirectoryViaAgent(ctx, endpoint, normalizedPath, writer)
	}
	if !isAgentNotDirectoryError(listErr) {
		return listErr
	}

	return uc.downloadFileViaAgentWithAuth(ctx, endpoint, normalizedPath, writer)
}

func (uc *HostUseCase) downloadDirectoryViaAgent(ctx context.Context, endpoint agentFileEndpoint, remotePath string, writer io.Writer) error {
	zipWriter := zip.NewWriter(writer)
	rootName := deriveDirectoryArchiveBaseName(remotePath, remotePath)
	archiveState := newHostArchiveState()

	if err := uc.addAgentDirectoryToZip(ctx, endpoint, remotePath, rootName, 0, archiveState, zipWriter); err != nil {
		_ = zipWriter.Close()
		return err
	}
	if err := zipWriter.Close(); err != nil {
		return fmt.Errorf("生成压缩文件失败: %w", err)
	}

	return nil
}

func (uc *HostUseCase) addAgentDirectoryToZip(ctx context.Context, endpoint agentFileEndpoint, remotePath, archivePath string, depth int, archiveState *hostArchiveState, zipWriter *zip.Writer) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("下载已取消: %w", err)
	}
	if err := archiveState.checkDepth(depth); err != nil {
		return err
	}

	entries, err := uc.listFilesViaAgentWithAuth(ctx, endpoint, remotePath)
	if err != nil {
		return err
	}

	if len(entries) == 0 {
		if err := addEmptyDirectoryToZip(zipWriter, archivePath); err != nil {
			return fmt.Errorf("写入空目录失败: %s, 错误: %w", archivePath, err)
		}
		return nil
	}

	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("下载已取消: %w", err)
		}

		entryName := sanitizeArchivePathSegment(entry.Name)
		if entryName == "" {
			continue
		}

		childRemotePath := strings.TrimSpace(entry.Path)
		if childRemotePath == "" {
			childRemotePath = joinWindowsRemotePath(remotePath, entry.Name)
		}
		childArchivePath := pathpkg.Join(archivePath, entryName)

		if entry.IsDir {
			if err := uc.addAgentDirectoryToZip(ctx, endpoint, childRemotePath, childArchivePath, depth+1, archiveState, zipWriter); err != nil {
				return err
			}
			continue
		}

		if err := archiveState.addFile(entry.Size); err != nil {
			return err
		}

		if err := uc.addAgentFileToZip(ctx, endpoint, childRemotePath, childArchivePath, entry, zipWriter); err != nil {
			return err
		}
	}

	return nil
}

func (uc *HostUseCase) addAgentFileToZip(ctx context.Context, endpoint agentFileEndpoint, remotePath, archivePath string, entry *HostFileEntry, zipWriter *zip.Writer) error {
	reader, err := uc.openAgentDownloadStream(ctx, endpoint, remotePath)
	if err != nil {
		return err
	}
	defer reader.Close()

	header := &zip.FileHeader{
		Name:   archivePath,
		Method: zip.Deflate,
	}
	if entry != nil {
		if entry.Size > 0 {
			header.UncompressedSize64 = uint64(entry.Size)
		}
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(entry.ModTime), time.Local); err == nil {
			header.Modified = t
		}
	}

	entryWriter, err := zipWriter.CreateHeader(header)
	if err != nil {
		return fmt.Errorf("创建压缩条目失败: %w", err)
	}

	if _, err := io.Copy(entryWriter, reader); err != nil {
		return fmt.Errorf("写入压缩条目失败: %s, 错误: %w", archivePath, err)
	}

	return nil
}

func (uc *HostUseCase) downloadFileViaAgentWithAuth(ctx context.Context, endpoint agentFileEndpoint, remotePath string, writer io.Writer) error {
	reader, err := uc.openAgentDownloadStream(ctx, endpoint, remotePath)
	if err != nil {
		return err
	}
	defer reader.Close()

	if _, err := io.Copy(writer, reader); err != nil {
		return fmt.Errorf("读取 Agent 文件内容失败: %w", err)
	}

	return nil
}

func (uc *HostUseCase) openAgentDownloadStream(ctx context.Context, endpoint agentFileEndpoint, remotePath string) (io.ReadCloser, error) {
	reqURL, err := buildAgentFileURL(endpoint.address, "/files/download", strings.TrimSpace(remotePath))
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("创建 Agent 下载请求失败: %w", err)
	}

	resp, err := endpoint.do(req, 30*time.Minute)
	if err != nil {
		return nil, fmt.Errorf("从 Agent 下载文件失败: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, fmt.Errorf("从 Agent 下载文件失败: %s", readAgentFileError(resp.Body))
	}

	return resp.Body, nil
}

func (uc *HostUseCase) deleteFileViaAgent(ctx context.Context, host *Host, remotePath string) error {
	endpoint, _, err := uc.resolveDirectAgentFileCapabilities(ctx, host)
	if err != nil {
		return err
	}

	reqURL, err := buildAgentFileURL(endpoint.address, "/files", strings.TrimSpace(remotePath))
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, reqURL, nil)
	if err != nil {
		return fmt.Errorf("创建 Agent 删除请求失败: %w", err)
	}

	resp, err := endpoint.do(req, 45*time.Second)
	if err != nil {
		return fmt.Errorf("删除 Agent 文件失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("删除 Agent 文件失败: %s", readAgentFileError(resp.Body))
	}

	return nil
}

func buildAgentFileURL(endpoint, routePath, filePath string) (string, error) {
	parsed, err := url.Parse(strings.TrimRight(endpoint, "/") + routePath)
	if err != nil {
		return "", fmt.Errorf("构造 Agent URL 失败: %w", err)
	}
	if filePath != "" {
		query := parsed.Query()
		query.Set("path", filePath)
		parsed.RawQuery = query.Encode()
	}
	return parsed.String(), nil
}

func readAgentFileError(reader io.Reader) string {
	body, err := io.ReadAll(io.LimitReader(reader, 4096))
	if err != nil {
		return "读取错误信息失败"
	}
	message := strings.TrimSpace(string(body))
	if message == "" {
		return "Agent 未返回错误信息"
	}
	return message
}

func newAgentFileHTTPClient(timeout time.Duration) *http.Client {
	transport := &http.Transport{
		DisableKeepAlives: true,
		Proxy: func(*http.Request) (*url.URL, error) {
			return nil, nil
		},
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	return &http.Client{
		Timeout:       timeout,
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func formatBinarySize(size int64) string {
	if size <= 0 {
		return "0 B"
	}

	units := []string{"B", "KB", "MB", "GB", "TB"}
	value := float64(size)
	unitIndex := 0
	for value >= 1024 && unitIndex < len(units)-1 {
		value /= 1024
		unitIndex++
	}

	if unitIndex == 0 {
		return fmt.Sprintf("%d %s", size, units[unitIndex])
	}
	return fmt.Sprintf("%.2f %s", value, units[unitIndex])
}

func normalizeWindowsAgentPath(path string) string {
	path = strings.TrimSpace(strings.ReplaceAll(path, "/", `\`))
	if path == "" {
		return ""
	}
	if len(path) == 2 && path[1] == ':' {
		return path + `\`
	}
	if len(path) >= 3 && path[1] == ':' && path[2] != '\\' {
		return path[:2] + `\` + path[2:]
	}
	return filepath.Clean(path)
}

func joinWindowsRemotePath(basePath, name string) string {
	basePath = normalizeWindowsAgentPath(basePath)
	if basePath == "" {
		return normalizeWindowsAgentPath(name)
	}
	if strings.HasSuffix(basePath, `\`) {
		return basePath + name
	}
	return basePath + `\` + name
}

func deriveDirectoryArchiveBaseName(remotePath, fallbackPath string) string {
	baseName := sanitizeArchivePathSegment(pathBaseName(remotePath))
	if baseName == "" {
		baseName = sanitizeArchivePathSegment(pathBaseName(fallbackPath))
	}
	if baseName == "" {
		baseName = "directory"
	}
	return baseName
}

func pathBaseName(remotePath string) string {
	normalized := strings.TrimSpace(strings.ReplaceAll(remotePath, "\\", "/"))
	normalized = strings.TrimRight(normalized, "/")
	if normalized == "" || normalized == "~" {
		return ""
	}
	if idx := strings.LastIndex(normalized, "/"); idx >= 0 {
		return normalized[idx+1:]
	}
	return normalized
}

func sanitizeArchivePathSegment(name string) string {
	name = strings.TrimSpace(strings.ReplaceAll(name, `\`, "_"))
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, ":", "")
	switch name {
	case "", ".", "..":
		return ""
	default:
		return name
	}
}

func addEmptyDirectoryToZip(zipWriter *zip.Writer, archivePath string) error {
	archivePath = strings.TrimSuffix(archivePath, "/") + "/"
	header := &zip.FileHeader{
		Name:   archivePath,
		Method: zip.Store,
	}
	header.SetMode(os.ModeDir | 0o755)
	_, err := zipWriter.CreateHeader(header)
	return err
}

func isAgentNotDirectoryError(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	return strings.Contains(message, "路径不是目录") || strings.Contains(strings.ToLower(message), "not a directory")
}
