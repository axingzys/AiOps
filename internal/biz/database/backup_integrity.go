package database

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

func calculateFileSHA256(filePath string) (string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", fmt.Errorf("读取备份文件失败: %w", err)
	}
	defer file.Close()

	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", fmt.Errorf("计算备份文件 checksum 失败: %w", err)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (uc *UseCase) verifyBackupRecordFile(ctx context.Context, record *DatabaseBackupRecord, filePath string) (os.FileInfo, error) {
	if record == nil {
		return nil, fmt.Errorf("备份记录不存在")
	}
	if runnerHostID := runnerHostIDFromRunnerStorageURI(record.StorageURI); runnerHostID > 0 && strings.TrimSpace(filePath) == "" {
		return uc.verifyRunnerBackupRecordFile(ctx, record, runnerHostID)
	}
	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		var err error
		filePath, err = uc.secureBackupFilePath(ctx, record.FilePath)
		if err != nil {
			return nil, fmt.Errorf("备份文件路径无效: %w", err)
		}
	}

	info, err := os.Stat(filePath)
	if err != nil || info == nil || info.IsDir() {
		return nil, fmt.Errorf("备份文件不存在")
	}
	if record.FileSize > 0 && info.Size() != record.FileSize {
		return nil, fmt.Errorf("备份文件大小校验失败：记录 %d 字节，实际 %d 字节", record.FileSize, info.Size())
	}
	expectedChecksum := strings.ToLower(strings.TrimSpace(record.ChecksumSHA256))
	if expectedChecksum == "" {
		return nil, fmt.Errorf("备份记录缺少 checksum，请重新执行备份")
	}
	actualChecksum, err := calculateFileSHA256(filePath)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(expectedChecksum, actualChecksum) {
		return nil, fmt.Errorf("备份文件 checksum 校验失败")
	}
	return info, nil
}

func (uc *UseCase) verifyRunnerBackupRecordFile(ctx context.Context, record *DatabaseBackupRecord, runnerHostID uint) (os.FileInfo, error) {
	if uc.runnerHostRepo == nil {
		return nil, fmt.Errorf("Runner 仓库未配置")
	}
	if uc.credentialResolver == nil {
		return nil, fmt.Errorf("连接凭据解析器未配置")
	}
	host, err := uc.runnerHostRepo.GetByID(ctx, runnerHostID)
	if err != nil || host == nil {
		return nil, fmt.Errorf("Runner 主机不存在")
	}
	if host.RunnerType != DatabaseRunnerTypeSSH {
		return nil, fmt.Errorf("当前仅支持 SSH Runner 远端校验")
	}
	if !host.Enabled || host.Status == DatabaseRunnerHostStatusDisabled {
		return nil, fmt.Errorf("Runner 主机已禁用")
	}
	remotePath, err := resolveRunnerReadableArtifactPath(record.StorageURI, record.FilePath, runnerHostID)
	if err != nil {
		return nil, err
	}
	expectedChecksum := strings.ToLower(strings.TrimSpace(record.ChecksumSHA256))
	if expectedChecksum == "" {
		return nil, fmt.Errorf("备份记录缺少 checksum，请重新执行备份")
	}
	credential, err := uc.credentialResolver(ctx, host.CredentialID)
	if err != nil {
		return nil, fmt.Errorf("解析 Runner 凭据失败: %w", err)
	}
	script := strings.Join([]string{
		"set -eu",
		"path=" + shellSingleQuote(remotePath),
		`if [ ! -f "$path" ]; then echo "备份文件不存在"; exit 11; fi`,
		`size="$(wc -c < "$path" | tr -d ' ')"`,
		`sha="$(sha256sum "$path" | awk '{print $1}')"`,
		`printf 'OPSHUB_VERIFY_SIZE=%s\n' "$size"`,
		`printf 'OPSHUB_VERIFY_SHA256=%s\n' "$sha"`,
	}, "\n")
	stdout, stderr, _, runErr := executeSSHRunnerScript(ctx, host.Host, host.Port, credential, script, time.Duration(normalizeRunnerTimeoutMinutes(host.TimeoutMinutes))*time.Minute)
	if runErr != nil {
		return nil, fmt.Errorf("Runner 远端校验失败: %s", trimText(firstNonEmpty(stdout, stderr, runErr.Error()), 1000))
	}
	size, checksum, err := parseRunnerVerifyOutput(stdout)
	if err != nil {
		return nil, err
	}
	if record.FileSize > 0 && size != record.FileSize {
		return nil, fmt.Errorf("备份文件大小校验失败：记录 %d 字节，实际 %d 字节", record.FileSize, size)
	}
	if !strings.EqualFold(expectedChecksum, checksum) {
		return nil, fmt.Errorf("备份文件 checksum 校验失败")
	}
	return backupVerifiedFileInfo{name: record.FileName, size: size, modTime: time.Now()}, nil
}

func parseRunnerVerifyOutput(stdout string) (int64, string, error) {
	var size int64
	checksum := ""
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "OPSHUB_VERIFY_SIZE=") {
			parsed, err := strconv.ParseInt(strings.TrimPrefix(line, "OPSHUB_VERIFY_SIZE="), 10, 64)
			if err != nil {
				return 0, "", fmt.Errorf("解析 Runner 文件大小失败: %w", err)
			}
			size = parsed
			continue
		}
		if strings.HasPrefix(line, "OPSHUB_VERIFY_SHA256=") {
			checksum = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, "OPSHUB_VERIFY_SHA256=")))
		}
	}
	if size <= 0 {
		return 0, "", fmt.Errorf("Runner 远端校验未返回文件大小")
	}
	if checksum == "" {
		return 0, "", fmt.Errorf("Runner 远端校验未返回 checksum")
	}
	return size, checksum, nil
}

type backupVerifiedFileInfo struct {
	name    string
	size    int64
	modTime time.Time
}

func (i backupVerifiedFileInfo) Name() string       { return i.name }
func (i backupVerifiedFileInfo) Size() int64        { return i.size }
func (i backupVerifiedFileInfo) Mode() os.FileMode  { return 0o644 }
func (i backupVerifiedFileInfo) ModTime() time.Time { return i.modTime }
func (i backupVerifiedFileInfo) IsDir() bool        { return false }
func (i backupVerifiedFileInfo) Sys() any           { return nil }
