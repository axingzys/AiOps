package service

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/pkg/sftp"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	sshclient "github.com/ydcloud-dy/opshub/pkg/ssh"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	gossh "golang.org/x/crypto/ssh"
)

const (
	fileBackupDefaultSSHScanMode       = "sftp"
	fileBackupDefaultSSHScanTimeoutSec = 60
	fileBackupDefaultSSHMaxDepth       = 5
	fileBackupDefaultSSHMaxFiles       = 10000
	fileBackupDefaultSSHManifestSample = 100
	fileBackupDefaultSSHProbeSample    = 20
)

type FileBackupSSHHostOption struct {
	ID                     uint   `json:"id"`
	Name                   string `json:"name"`
	IP                     string `json:"ip"`
	PrimaryPrivateIP       string `json:"primaryPrivateIp"`
	PrimaryPublicIP        string `json:"primaryPublicIp"`
	Port                   int    `json:"port"`
	SSHUser                string `json:"sshUser"`
	CredentialID           uint   `json:"credentialId"`
	ManagementMode         string `json:"managementMode"`
	ManagementPort         int    `json:"managementPort"`
	ManagementCredentialID uint   `json:"managementCredentialId"`
}

type FileBackupRemoteFileSample struct {
	Path    string    `json:"path"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

type FileBackupRemotePathResult struct {
	Path              string                       `json:"path"`
	Exists            bool                         `json:"exists"`
	BackupStatus      string                       `json:"backupStatus"`
	ReasonCode        string                       `json:"reasonCode"`
	Message           string                       `json:"message"`
	MatchedFileCount  int                          `json:"matchedFileCount"`
	TotalBytes        int64                        `json:"totalBytes"`
	LatestModTime     *time.Time                   `json:"latestModTime"`
	LatestFingerprint string                       `json:"latestFingerprint"`
	ScannedFiles      int                          `json:"scannedFiles"`
	UnstableFileCount int                          `json:"unstableFileCount"`
	SmallFileCount    int                          `json:"smallFileCount"`
	Truncated         bool                         `json:"truncated"`
	SampleFiles       []FileBackupRemoteFileSample `json:"sampleFiles"`
}

type fileBackupSSHConnection struct {
	RemoteHost         string
	Port               int
	Username           string
	CredentialID       uint
	Password           string
	PrivateKey         string
	Passphrase         string
	Paths              []string
	DisplayName        string
	HostKeyFingerprint string
}

type fileBackupRemoteScanSummary struct {
	ScanStatus        string
	BackupStatus      string
	ReasonCode        string
	Message           string
	RemoteHost        string
	Paths             []FileBackupRemotePathResult
	FileCount         int
	TotalBytes        int64
	LatestModTime     *time.Time
	LatestFingerprint string
	Truncated         bool
	DurationMs        int64
	WindowFrom        time.Time
	CheckedAt         time.Time
}

func (s *FileBackupService) ListSSHHosts(ctx context.Context, allowedHostIDs []uint) ([]FileBackupSSHHostOption, error) {
	if len(allowedHostIDs) == 0 {
		return []FileBackupSSHHostOption{}, nil
	}
	var hosts []assetbiz.Host
	if err := s.db.WithContext(ctx).
		Where("id IN ?", allowedHostIDs).
		Where("management_mode = ? OR credential_id > 0 OR management_credential_id > 0", assetbiz.ManagementModeSSH).
		Order("id DESC").
		Limit(500).
		Find(&hosts).Error; err != nil {
		return nil, err
	}
	options := make([]FileBackupSSHHostOption, 0, len(hosts))
	for _, host := range hosts {
		options = append(options, FileBackupSSHHostOption{
			ID:                     host.ID,
			Name:                   host.Name,
			IP:                     host.IP,
			PrimaryPrivateIP:       host.PrimaryPrivateIP,
			PrimaryPublicIP:        host.PrimaryPublicIP,
			Port:                   host.Port,
			SSHUser:                host.SSHUser,
			CredentialID:           host.CredentialID,
			ManagementMode:         host.ManagementMode,
			ManagementPort:         host.ManagementPort,
			ManagementCredentialID: host.ManagementCredentialID,
		})
	}
	return options, nil
}

func normalizeFileBackupPolicyConfig(policy *model.FileBackupPolicy) {
	if policy == nil {
		return
	}
	policy.SourceConfig.Type = strings.TrimSpace(policy.SourceConfig.Type)
	if policy.SourceConfig.Type == "" {
		policy.SourceConfig.Type = strings.TrimSpace(policy.SourceType)
	}
	policy.SourceConfig.Host = strings.TrimSpace(policy.SourceConfig.Host)
	policy.SourceConfig.Username = strings.TrimSpace(policy.SourceConfig.Username)
	policy.SourceConfig.ScanMode = strings.TrimSpace(policy.SourceConfig.ScanMode)
	policy.SourceConfig.HostKeyFingerprint = strings.TrimSpace(policy.SourceConfig.HostKeyFingerprint)
	policy.SourceConfig.Paths = sanitizeStringSlice(policy.SourceConfig.Paths)

	policy.RuleConfig.Include = sanitizeStringSlice(policy.RuleConfig.Include)
	policy.RuleConfig.Exclude = sanitizeStringSlice(policy.RuleConfig.Exclude)
	policy.RuleConfig.PathMode = strings.TrimSpace(policy.RuleConfig.PathMode)

	if policy.SourceType != model.FileBackupSourceSSHHost {
		if len(policy.RuleConfig.Include) == 0 {
			policy.RuleConfig.Include = policy.IncludeGlobs
		}
		if len(policy.RuleConfig.Exclude) == 0 {
			policy.RuleConfig.Exclude = policy.ExcludeGlobs
		}
		return
	}

	policy.Mode = model.FileBackupModeMonitorOnly
	// SSH backup probes always verify the server identity. The bool remains in
	// the API model for compatibility, but callers cannot downgrade this check.
	policy.SourceConfig.StrictHostKeyCheck = true
	if policy.SourceConfig.ScanMode == "" {
		policy.SourceConfig.ScanMode = fileBackupDefaultSSHScanMode
	}
	if policy.SourceConfig.Port < 0 || policy.SourceConfig.Port > 65535 {
		policy.SourceConfig.Port = 0
	}
	if policy.SourceConfig.ScanTimeoutSeconds <= 0 {
		policy.SourceConfig.ScanTimeoutSeconds = fileBackupDefaultSSHScanTimeoutSec
	}
	if policy.SourceConfig.MaxScanDepth <= 0 {
		policy.SourceConfig.MaxScanDepth = fileBackupDefaultSSHMaxDepth
	}
	if policy.SourceConfig.MaxScanFiles <= 0 {
		policy.SourceConfig.MaxScanFiles = fileBackupDefaultSSHMaxFiles
	}
	if len(policy.SourceConfig.Paths) == 0 {
		policy.SourceConfig.Paths = sanitizeStringSlice(policy.SourcePaths)
	}
	policy.SourcePaths = policy.SourceConfig.Paths

	if len(policy.RuleConfig.Include) == 0 {
		policy.RuleConfig.Include = policy.IncludeGlobs
	}
	if len(policy.RuleConfig.Exclude) == 0 {
		policy.RuleConfig.Exclude = policy.ExcludeGlobs
	}
	if len(policy.RuleConfig.Exclude) == 0 {
		policy.RuleConfig.Exclude = []string{"*.tmp", "*.part", "*.uploading", "*.swp"}
	}
	policy.IncludeGlobs = policy.RuleConfig.Include
	policy.ExcludeGlobs = policy.RuleConfig.Exclude
	if policy.RuleConfig.MinFileCount <= 0 {
		policy.RuleConfig.MinFileCount = policy.MinFileCount
	}
	if policy.RuleConfig.MinTotalBytes <= 0 {
		policy.RuleConfig.MinTotalBytes = policy.MinTotalBytes
	}
	if policy.RuleConfig.StabilitySeconds <= 0 {
		policy.RuleConfig.StabilitySeconds = policy.StabilitySeconds
	}
	if policy.RuleConfig.PathMode == "" {
		policy.RuleConfig.PathMode = model.FileBackupPathModeAll
		policy.RuleConfig.RequireNewArtifact = true
	}
	if policy.RuleConfig.SampleLimit <= 0 {
		policy.RuleConfig.SampleLimit = fileBackupDefaultSSHManifestSample
	}
	if policy.RuleConfig.SampleLimit > fileBackupDefaultSSHManifestSample {
		policy.RuleConfig.SampleLimit = fileBackupDefaultSSHManifestSample
	}
}

func (s *FileBackupService) executeSSHMonitorBackup(ctx context.Context, policy *model.FileBackupPolicy, now time.Time) (*fileBackupArchiveResult, error) {
	started := time.Now()
	summary, err := s.scanSSHPolicy(ctx, policy, now, fileBackupDefaultSSHManifestSample)
	result := &fileBackupArchiveResult{
		ArtifactPath:  fmt.Sprintf("ssh://%s%s", summary.RemoteHost, strings.Join(effectiveFileBackupSourcePaths(policy), ",")),
		ArtifactName:  summary.RemoteHost,
		FileCount:     summary.FileCount,
		TotalBytes:    summary.TotalBytes,
		ScanStatus:    summary.ScanStatus,
		BackupStatus:  summary.BackupStatus,
		ReasonCode:    summary.ReasonCode,
		LatestModTime: summary.LatestModTime,
		Fingerprint:   summary.LatestFingerprint,
		VerifyStatus:  model.FileBackupVerifySkipped,
		VerifyMessage: "SSH/SFTP 远端监控不校验 OpsHub 归档",
		Manifest: map[string]interface{}{
			"mode":              policy.Mode,
			"sourceType":        policy.SourceType,
			"remoteHost":        summary.RemoteHost,
			"scanMode":          policy.SourceConfig.ScanMode,
			"scanStatus":        summary.ScanStatus,
			"backupStatus":      summary.BackupStatus,
			"reasonCode":        summary.ReasonCode,
			"checkedAt":         summary.CheckedAt,
			"windowFrom":        summary.WindowFrom,
			"durationMs":        time.Since(started).Milliseconds(),
			"fileCount":         summary.FileCount,
			"totalBytes":        summary.TotalBytes,
			"latestModTime":     summary.LatestModTime,
			"latestFingerprint": summary.LatestFingerprint,
			"truncated":         summary.Truncated,
			"rule":              policy.RuleConfig,
			"paths":             summary.Paths,
		},
	}
	if err != nil {
		return result, err
	}
	return result, nil
}

func (s *FileBackupService) testSSHPolicySource(ctx context.Context, policy *model.FileBackupPolicy) (*FileBackupProbeResult, error) {
	started := time.Now()
	summary, err := s.scanSSHPolicy(ctx, policy, time.Now(), fileBackupDefaultSSHProbeSample)
	probe := &FileBackupProbeResult{
		OK:            err == nil,
		Message:       summary.Message,
		FileCount:     summary.FileCount,
		TotalBytes:    summary.TotalBytes,
		Paths:         effectiveFileBackupSourcePaths(policy),
		ScanStatus:    summary.ScanStatus,
		BackupStatus:  summary.BackupStatus,
		ReasonCode:    summary.ReasonCode,
		RemoteHost:    summary.RemoteHost,
		DurationMs:    time.Since(started).Milliseconds(),
		LatestModTime: summary.LatestModTime,
		Truncated:     summary.Truncated,
		PathResults:   summary.Paths,
	}
	if probe.Message == "" {
		probe.Message = "SSH/SFTP 远端扫描通过"
	}
	if err != nil {
		return probe, err
	}
	return probe, nil
}

func (s *FileBackupService) scanSSHPolicy(ctx context.Context, policy *model.FileBackupPolicy, now time.Time, sampleLimit int) (*fileBackupRemoteScanSummary, error) {
	normalizeFileBackupPolicyConfig(policy)
	conn, err := s.resolveSSHConnection(ctx, policy)
	if err != nil {
		summary := failedRemoteScanSummary(policy, "", model.FileBackupStatusScanFailed, "auth_failed", err.Error(), now)
		return summary, err
	}
	if sampleLimit <= 0 || sampleLimit > fileBackupDefaultSSHManifestSample {
		sampleLimit = fileBackupDefaultSSHManifestSample
	}
	rule := normalizedSSHRule(policy)
	rule.SampleLimit = sampleLimit
	window := fileBackupExpectedInterval(policy) + time.Duration(policy.GraceMinutes)*time.Minute
	if window <= 0 {
		window = fileBackupOverdueFallbackInterval
	}
	timeout := time.Duration(policy.SourceConfig.ScanTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = fileBackupDefaultSSHScanTimeoutSec * time.Second
	}
	scanCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	started := time.Now()
	hostKeyCallback, err := pinnedSSHHostKeyCallback(conn.HostKeyFingerprint)
	if err != nil {
		summary := failedRemoteScanSummary(policy, conn.RemoteHost, model.FileBackupStatusScanFailed, "host_key_invalid", err.Error(), now)
		return summary, err
	}
	client, err := sshclient.NewClientWithHostKeyCallback(conn.RemoteHost, conn.Port, conn.Username, conn.Password, []byte(conn.PrivateKey), conn.Passphrase, hostKeyCallback)
	if err != nil {
		reason := classifySSHConnectError(err)
		summary := failedRemoteScanSummary(policy, conn.RemoteHost, model.FileBackupStatusScanFailed, reason, fmt.Sprintf("SSH/SFTP 扫描失败: %s", err.Error()), now)
		summary.DurationMs = time.Since(started).Milliseconds()
		return summary, fmt.Errorf("%s: %s", model.FileBackupAlertScanFailed, summary.Message)
	}
	defer client.Close()

	sftpClient, err := client.NewSFTPClient()
	if err != nil {
		summary := failedRemoteScanSummary(policy, conn.RemoteHost, model.FileBackupStatusScanFailed, "ssh_connect_failed", fmt.Sprintf("创建 SFTP 客户端失败: %s", err.Error()), now)
		summary.DurationMs = time.Since(started).Milliseconds()
		return summary, fmt.Errorf("%s: %s", model.FileBackupAlertScanFailed, summary.Message)
	}
	defer sftpClient.Close()

	pathResults := make([]FileBackupRemotePathResult, 0, len(conn.Paths))
	for _, remotePath := range conn.Paths {
		if scanCtx.Err() != nil {
			pathResults = append(pathResults, timeoutRemotePathResult(remotePath, scanCtx.Err()))
			break
		}
		pathResult := scanSFTPPath(scanCtx, sftpClient, remotePath, rule, policy, now, now.Add(-window))
		pathResults = append(pathResults, pathResult)
	}
	summary := evaluateRemotePathResults(policy, conn.RemoteHost, pathResults, now, now.Add(-window), time.Since(started).Milliseconds())
	if summary.BackupStatus == model.FileBackupStatusOK {
		summary.Message = "SSH/SFTP 远端扫描通过"
		return summary, nil
	}
	if summary.Message == "" {
		summary.Message = "SSH/SFTP 远端扫描未满足备份规则"
	}
	alertType := model.FileBackupAlertArtifactMissing
	if summary.BackupStatus == model.FileBackupStatusScanFailed || summary.BackupStatus == model.FileBackupStatusPartial {
		alertType = model.FileBackupAlertScanFailed
	} else if summary.BackupStatus == model.FileBackupStatusTooSmall {
		alertType = model.FileBackupAlertArtifactTooSmall
	} else if summary.BackupStatus == model.FileBackupStatusStale {
		alertType = model.FileBackupAlertOverdue
	}
	return summary, fmt.Errorf("%s: %s", alertType, summary.Message)
}

func (s *FileBackupService) resolveSSHConnection(ctx context.Context, policy *model.FileBackupPolicy) (*fileBackupSSHConnection, error) {
	conn, err := s.resolveSSHConnectionMetadata(ctx, policy)
	if err != nil {
		return nil, err
	}
	credential, err := s.credentialRepo.GetByIDDecrypted(ctx, conn.CredentialID)
	if err != nil {
		return nil, fmt.Errorf("读取 SSH 凭据失败: %w", err)
	}
	if err := assetbiz.ValidateCredentialForBinding(credential, fileBackupCredentialBindingQuery()); err != nil {
		return nil, fmt.Errorf("SSH 凭据不可用: %w", err)
	}
	conn.Username = firstNonEmpty(conn.Username, credential.Username)
	if conn.Username == "" {
		return nil, errors.New("资产主机和凭据都未配置 SSH 用户")
	}
	conn.Password = credential.Password
	conn.PrivateKey = credential.PrivateKey
	conn.Passphrase = credential.Passphrase
	return conn, nil
}

func (s *FileBackupService) resolveSSHConnectionMetadata(ctx context.Context, policy *model.FileBackupPolicy) (*fileBackupSSHConnection, error) {
	if policy == nil {
		return nil, errors.New("备份策略不能为空")
	}
	normalizeFileBackupPolicyConfig(policy)
	cfg := policy.SourceConfig
	if cfg.AssetHostID == 0 {
		return nil, errors.New("SSH 远端源必须绑定已授权的资产主机")
	}
	host, err := s.hostRepo.GetByID(ctx, cfg.AssetHostID)
	if err != nil {
		return nil, fmt.Errorf("资产主机不存在: %w", err)
	}
	managementMode := assetbiz.NormalizeManagementMode(host.OSType, host.ManagementMode, host.CredentialID, host.ManagementCredentialID)
	if managementMode != assetbiz.ManagementModeSSH {
		return nil, errors.New("资产主机未配置 SSH 管理方式")
	}
	credentialID := assetbiz.NormalizeManagementCredentialID(managementMode, host.ManagementCredentialID, host.CredentialID)
	if credentialID == 0 {
		return nil, errors.New("资产主机未绑定 SSH 凭据")
	}
	credential, err := s.credentialRepo.GetByID(ctx, credentialID)
	if err != nil {
		return nil, fmt.Errorf("读取 SSH 凭据元数据失败: %w", err)
	}
	if err := assetbiz.ValidateCredentialForBinding(credential, fileBackupCredentialBindingQuery()); err != nil {
		return nil, fmt.Errorf("SSH 凭据不可用: %w", err)
	}
	fingerprint, err := normalizeSSHHostKeyFingerprint(cfg.HostKeyFingerprint)
	if err != nil {
		return nil, err
	}
	remoteHost := firstNonEmpty(host.IP, host.PrimaryPrivateIP, host.PrimaryPublicIP)
	if remoteHost == "" {
		return nil, errors.New("资产主机未配置可连接 IP")
	}
	if net.ParseIP(remoteHost) == nil && !isLikelyDNSName(remoteHost) {
		return nil, fmt.Errorf("资产主机地址格式无效: %s", remoteHost)
	}
	paths := sanitizeStringSlice(cfg.Paths)
	if len(paths) == 0 {
		return nil, errors.New("未配置远端路径")
	}

	// Host address, port, user and credential are always derived from the asset.
	// Request JSON cannot override them and redirect a stored password elsewhere.
	conn := &fileBackupSSHConnection{
		DisplayName:        host.Name,
		RemoteHost:         remoteHost,
		Port:               firstPositive(host.ManagementPort, host.Port, 22),
		Username:           firstNonEmpty(host.SSHUser, credential.Username),
		CredentialID:       credentialID,
		Paths:              paths,
		HostKeyFingerprint: fingerprint,
	}
	policy.SourceConfig.Host = conn.RemoteHost
	policy.SourceConfig.Port = conn.Port
	policy.SourceConfig.Username = conn.Username
	policy.SourceConfig.CredentialID = conn.CredentialID
	policy.SourceConfig.StrictHostKeyCheck = true
	policy.SourceConfig.HostKeyFingerprint = conn.HostKeyFingerprint
	return conn, nil
}

func fileBackupCredentialBindingQuery() assetbiz.CredentialOptionQuery {
	return assetbiz.CredentialOptionQuery{TargetType: "linux", Purpose: "backup.source", Protocol: assetbiz.ManagementModeSSH}
}

func normalizeSSHHostKeyFingerprint(value string) (string, error) {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "SHA256:") {
		return "", errors.New("SSH 远端源必须配置 SHA256 主机密钥指纹")
	}
	encoded := strings.TrimSuffix(strings.TrimPrefix(value, "SHA256:"), "=")
	digest, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil || len(digest) != 32 {
		return "", errors.New("SSH 主机密钥指纹格式无效，应为 SHA256:<base64>")
	}
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(digest), nil
}

func pinnedSSHHostKeyCallback(expected string) (gossh.HostKeyCallback, error) {
	expected, err := normalizeSSHHostKeyFingerprint(expected)
	if err != nil {
		return nil, err
	}
	return func(_ string, _ net.Addr, key gossh.PublicKey) error {
		actual := gossh.FingerprintSHA256(key)
		if subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) != 1 {
			return fmt.Errorf("SSH 主机密钥指纹不匹配：期望 %s，实际 %s", expected, actual)
		}
		return nil
	}, nil
}

func scanSFTPPath(ctx context.Context, client *sftp.Client, root string, rule model.FileBackupRuleConfig, policy *model.FileBackupPolicy, now, cutoff time.Time) FileBackupRemotePathResult {
	root = path.Clean(strings.TrimSpace(root))
	result := FileBackupRemotePathResult{
		Path:         root,
		BackupStatus: model.FileBackupStatusOK,
		SampleFiles:  []FileBackupRemoteFileSample{},
	}
	if err := validateRemoteScanPath(root); err != nil {
		result.BackupStatus = model.FileBackupStatusScanFailed
		result.ReasonCode = "permission_denied"
		result.Message = err.Error()
		return result
	}
	info, err := client.Stat(root)
	if err != nil {
		result.BackupStatus = model.FileBackupStatusScanFailed
		result.ReasonCode = classifyRemotePathError(err)
		result.Message = fmt.Sprintf("读取远端路径失败 %s: %s", root, err.Error())
		return result
	}
	result.Exists = true
	stabilityCutoff := now.Add(-time.Duration(rule.StabilitySeconds) * time.Second)
	acc := &fileBackupRemotePathAccumulator{
		root:            root,
		rule:            rule,
		maxDepth:        policy.SourceConfig.MaxScanDepth,
		maxFiles:        policy.SourceConfig.MaxScanFiles,
		followSymlink:   policy.SourceConfig.FollowSymlink,
		stabilityCutoff: stabilityCutoff,
		cutoff:          cutoff,
		now:             now,
		sampleLimit:     rule.SampleLimit,
	}
	if !info.IsDir() {
		acc.acceptFile(root, path.Base(root), info)
	} else {
		err = acc.walk(ctx, client, root, 0)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				result.BackupStatus = model.FileBackupStatusPartial
				result.ReasonCode = classifyRemotePathError(err)
				result.Message = "扫描超时或被取消，结果不完整"
				result.Truncated = true
				acc.applyTo(&result)
				return result
			}
			result.BackupStatus = model.FileBackupStatusScanFailed
			result.ReasonCode = classifyRemotePathError(err)
			result.Message = fmt.Sprintf("扫描远端路径失败 %s: %s", root, err.Error())
			return result
		}
	}
	acc.applyTo(&result)
	evaluateRemotePathResult(&result, rule, cutoff)
	return result
}

type fileBackupRemotePathAccumulator struct {
	root              string
	rule              model.FileBackupRuleConfig
	maxDepth          int
	maxFiles          int
	followSymlink     bool
	stabilityCutoff   time.Time
	cutoff            time.Time
	now               time.Time
	sampleLimit       int
	scannedFiles      int
	matchedAll        int
	windowCount       int
	totalBytes        int64
	unsettledCount    int
	smallCount        int
	truncated         bool
	latestModTime     *time.Time
	latestFingerprint string
	samples           []FileBackupRemoteFileSample
}

func (a *fileBackupRemotePathAccumulator) walk(ctx context.Context, client *sftp.Client, dir string, depth int) error {
	if err := ctx.Err(); err != nil {
		a.truncated = true
		return err
	}
	if depth > a.effectiveMaxDepth() {
		a.truncated = true
		return nil
	}
	entries, err := client.ReadDir(dir)
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			a.truncated = true
			return err
		}
		if entry.Mode()&os.ModeSymlink != 0 && !a.followSymlink {
			continue
		}
		fullPath := path.Join(dir, entry.Name())
		if entry.IsDir() {
			if depth+1 > a.effectiveMaxDepth() {
				a.truncated = true
				continue
			}
			if err := a.walk(ctx, client, fullPath, depth+1); err != nil {
				return err
			}
			continue
		}
		a.scannedFiles++
		if a.effectiveMaxFiles() > 0 && a.scannedFiles > a.effectiveMaxFiles() {
			a.truncated = true
			return nil
		}
		rel := strings.TrimPrefix(fullPath, strings.TrimRight(a.root, "/")+"/")
		if rel == fullPath {
			rel = path.Base(fullPath)
		}
		a.acceptFile(fullPath, rel, entry)
	}
	return nil
}

func (a *fileBackupRemotePathAccumulator) acceptFile(fullPath, rel string, info os.FileInfo) {
	rel = strings.TrimPrefix(path.Clean(rel), "/")
	base := path.Base(rel)
	if !matchesFileBackupGlobs(rel, base, a.rule.Include, a.rule.Exclude) {
		return
	}
	sample := FileBackupRemoteFileSample{
		Path:    rel,
		Size:    info.Size(),
		ModTime: info.ModTime(),
	}
	if len(a.samples) < a.sampleLimit {
		a.samples = append(a.samples, sample)
	}
	if info.ModTime().After(a.stabilityCutoff) {
		a.unsettledCount++
		return
	}
	a.matchedAll++
	if a.rule.MinFileBytes > 0 && info.Size() < a.rule.MinFileBytes {
		a.smallCount++
		return
	}
	if a.latestModTime == nil || info.ModTime().After(*a.latestModTime) {
		modTime := info.ModTime()
		a.latestModTime = &modTime
		a.latestFingerprint = fmt.Sprintf("%s|%d|%d", rel, info.Size(), info.ModTime().UnixNano())
	}
	if info.ModTime().Before(a.cutoff) {
		return
	}
	a.windowCount++
	a.totalBytes += info.Size()
	_ = fullPath
}

func (a *fileBackupRemotePathAccumulator) applyTo(result *FileBackupRemotePathResult) {
	result.MatchedFileCount = a.windowCount
	result.TotalBytes = a.totalBytes
	result.LatestModTime = a.latestModTime
	result.LatestFingerprint = a.latestFingerprint
	result.ScannedFiles = a.scannedFiles
	result.UnstableFileCount = a.unsettledCount
	result.SmallFileCount = a.smallCount
	result.Truncated = a.truncated
	result.SampleFiles = a.samples
}

func (a *fileBackupRemotePathAccumulator) effectiveMaxDepth() int {
	if a.maxDepth <= 0 {
		return fileBackupDefaultSSHMaxDepth
	}
	return a.maxDepth
}

func (a *fileBackupRemotePathAccumulator) effectiveMaxFiles() int {
	if a.maxFiles <= 0 {
		return fileBackupDefaultSSHMaxFiles
	}
	return a.maxFiles
}

func evaluateRemotePathResult(result *FileBackupRemotePathResult, rule model.FileBackupRuleConfig, cutoff time.Time) {
	if result.BackupStatus == model.FileBackupStatusScanFailed {
		return
	}
	if result.Truncated {
		result.BackupStatus = model.FileBackupStatusPartial
		result.ReasonCode = "scan_limited"
		result.Message = "扫描结果不完整，无法确认备份状态"
		return
	}
	if result.LatestModTime == nil {
		if result.SmallFileCount > 0 {
			result.BackupStatus = model.FileBackupStatusTooSmall
			result.ReasonCode = "artifact_too_small"
			result.Message = "匹配文件小于单文件最小字节数"
			return
		}
		result.BackupStatus = model.FileBackupStatusMissing
		result.ReasonCode = "artifact_missing"
		result.Message = "未发现满足匹配规则且已稳定的备份产物"
		return
	}
	if result.LatestModTime.Before(cutoff) {
		result.BackupStatus = model.FileBackupStatusStale
		result.ReasonCode = "artifact_stale"
		result.Message = "最新备份产物早于检查窗口"
		return
	}
	minFileCount := rule.MinFileCount
	if minFileCount <= 0 {
		minFileCount = 1
	}
	if result.MatchedFileCount < minFileCount {
		result.BackupStatus = model.FileBackupStatusMissing
		result.ReasonCode = "artifact_missing"
		result.Message = fmt.Sprintf("检查窗口内文件数 %d 小于最小要求 %d", result.MatchedFileCount, minFileCount)
		return
	}
	if rule.MinFileBytes > 0 && result.SmallFileCount > 0 && result.MatchedFileCount == 0 {
		result.BackupStatus = model.FileBackupStatusTooSmall
		result.ReasonCode = "artifact_too_small"
		result.Message = "匹配文件小于单文件最小字节数"
		return
	}
	if rule.MinTotalBytes > 0 && result.TotalBytes < rule.MinTotalBytes {
		result.BackupStatus = model.FileBackupStatusTooSmall
		result.ReasonCode = "artifact_too_small"
		result.Message = fmt.Sprintf("检查窗口内文件总大小 %s 小于最小要求 %s", formatFileBackupBytes(result.TotalBytes), formatFileBackupBytes(rule.MinTotalBytes))
		return
	}
	result.BackupStatus = model.FileBackupStatusOK
	result.ReasonCode = ""
	result.Message = "远端路径扫描通过"
}

func evaluateRemotePathResults(policy *model.FileBackupPolicy, remoteHost string, paths []FileBackupRemotePathResult, now, cutoff time.Time, durationMs int64) *fileBackupRemoteScanSummary {
	summary := &fileBackupRemoteScanSummary{
		ScanStatus:   model.FileBackupScanStatusSuccess,
		BackupStatus: model.FileBackupStatusOK,
		RemoteHost:   remoteHost,
		Paths:        paths,
		CheckedAt:    now,
		WindowFrom:   cutoff,
		DurationMs:   durationMs,
	}
	if len(paths) == 0 {
		summary.ScanStatus = model.FileBackupScanStatusFailed
		summary.BackupStatus = model.FileBackupStatusScanFailed
		summary.ReasonCode = "path_not_found"
		summary.Message = "未配置远端路径"
		return summary
	}
	pathMode := policy.RuleConfig.PathMode
	if pathMode == "" || pathMode == model.FileBackupPathModePer {
		pathMode = model.FileBackupPathModeAll
	}
	okCount := 0
	firstIssue := FileBackupRemotePathResult{}
	for _, item := range paths {
		if item.BackupStatus == model.FileBackupStatusOK {
			okCount++
			summary.FileCount += item.MatchedFileCount
			summary.TotalBytes += item.TotalBytes
			if item.LatestModTime != nil && (summary.LatestModTime == nil || item.LatestModTime.After(*summary.LatestModTime)) {
				latest := *item.LatestModTime
				summary.LatestModTime = &latest
				summary.LatestFingerprint = item.LatestFingerprint
			}
			continue
		}
		if firstIssue.BackupStatus == "" || remoteBackupStatusRank(item.BackupStatus) > remoteBackupStatusRank(firstIssue.BackupStatus) {
			firstIssue = item
		}
		if item.BackupStatus == model.FileBackupStatusPartial {
			summary.Truncated = true
		}
	}
	if firstIssue.BackupStatus == model.FileBackupStatusScanFailed {
		summary.ScanStatus = model.FileBackupScanStatusFailed
		summary.BackupStatus = model.FileBackupStatusScanFailed
		summary.ReasonCode = firstIssue.ReasonCode
		summary.Message = remoteSummaryMessage(policy, remoteHost, firstIssue)
		return summary
	}
	if firstIssue.BackupStatus == model.FileBackupStatusPartial {
		summary.ScanStatus = model.FileBackupScanStatusPartial
		summary.BackupStatus = model.FileBackupStatusPartial
		summary.ReasonCode = firstIssue.ReasonCode
		summary.Message = remoteSummaryMessage(policy, remoteHost, firstIssue)
		return summary
	}
	if pathMode == model.FileBackupPathModeAny && okCount > 0 {
		return applyRemoteNewArtifactRule(summary, policy)
	}
	if pathMode == model.FileBackupPathModeAll && okCount == len(paths) {
		return applyRemoteNewArtifactRule(summary, policy)
	}
	if firstIssue.BackupStatus == "" {
		firstIssue = paths[0]
	}
	summary.BackupStatus = firstIssue.BackupStatus
	summary.ReasonCode = firstIssue.ReasonCode
	summary.Message = remoteSummaryMessage(policy, remoteHost, firstIssue)
	if summary.BackupStatus == model.FileBackupStatusOK {
		return applyRemoteNewArtifactRule(summary, policy)
	}
	return summary
}

func applyRemoteNewArtifactRule(summary *fileBackupRemoteScanSummary, policy *model.FileBackupPolicy) *fileBackupRemoteScanSummary {
	if summary.BackupStatus != model.FileBackupStatusOK || !policy.RuleConfig.RequireNewArtifact {
		return summary
	}
	if strings.TrimSpace(policy.LastSeenFingerprint) != "" && summary.LatestFingerprint == policy.LastSeenFingerprint {
		summary.BackupStatus = model.FileBackupStatusStale
		summary.ReasonCode = "artifact_not_new"
		summary.Message = "开启新产物要求后，本次未发现新的备份产物指纹"
		return summary
	}
	if policy.LastSeenLatestModTime != nil && summary.LatestModTime != nil && !summary.LatestModTime.After(*policy.LastSeenLatestModTime) {
		summary.BackupStatus = model.FileBackupStatusStale
		summary.ReasonCode = "artifact_not_new"
		summary.Message = "开启新产物要求后，最新产物时间未晚于上次成功记录"
	}
	return summary
}

func normalizedSSHRule(policy *model.FileBackupPolicy) model.FileBackupRuleConfig {
	normalizeFileBackupPolicyConfig(policy)
	rule := policy.RuleConfig
	if rule.MinFileCount <= 0 {
		rule.MinFileCount = 1
	}
	if rule.MinTotalBytes <= 0 {
		rule.MinTotalBytes = 1
	}
	if rule.StabilitySeconds <= 0 {
		rule.StabilitySeconds = fileBackupDefaultSSHScanTimeoutSec * 2
	}
	if rule.PathMode == "" {
		rule.PathMode = model.FileBackupPathModeAll
	}
	if rule.SampleLimit <= 0 {
		rule.SampleLimit = fileBackupDefaultSSHManifestSample
	}
	return rule
}

func failedRemoteScanSummary(policy *model.FileBackupPolicy, remoteHost, backupStatus, reason, message string, now time.Time) *fileBackupRemoteScanSummary {
	if remoteHost == "" && policy != nil {
		remoteHost = policy.SourceConfig.Host
	}
	return &fileBackupRemoteScanSummary{
		ScanStatus:   model.FileBackupScanStatusFailed,
		BackupStatus: backupStatus,
		ReasonCode:   reason,
		Message:      message,
		RemoteHost:   remoteHost,
		Paths:        []FileBackupRemotePathResult{},
		CheckedAt:    now,
		WindowFrom:   now,
	}
}

func timeoutRemotePathResult(remotePath string, err error) FileBackupRemotePathResult {
	reason := "scan_timeout"
	if !errors.Is(err, context.DeadlineExceeded) {
		reason = "scan_limited"
	}
	return FileBackupRemotePathResult{
		Path:         remotePath,
		BackupStatus: model.FileBackupStatusPartial,
		ReasonCode:   reason,
		Message:      "扫描超时或被取消，结果不完整",
		Truncated:    true,
		SampleFiles:  []FileBackupRemoteFileSample{},
	}
}

func validateRemoteScanPath(remotePath string) error {
	if remotePath == "" || !strings.HasPrefix(remotePath, "/") {
		return fmt.Errorf("远端路径必须是绝对路径: %s", remotePath)
	}
	clean := path.Clean(remotePath)
	forbidden := []string{"/", "/proc", "/sys", "/dev", "/run"}
	for _, item := range forbidden {
		if clean == item || strings.HasPrefix(clean+"/", item+"/") {
			return fmt.Errorf("禁止扫描敏感远端路径: %s", clean)
		}
	}
	return nil
}

func classifyRemotePathError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "scan_timeout"
	}
	if os.IsNotExist(err) {
		return "path_not_found"
	}
	if os.IsPermission(err) {
		return "permission_denied"
	}
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "no such file"), strings.Contains(message, "not exist"):
		return "path_not_found"
	case strings.Contains(message, "permission denied"), strings.Contains(message, "access denied"):
		return "permission_denied"
	case strings.Contains(message, "deadline"), strings.Contains(message, "timeout"):
		return "scan_timeout"
	default:
		return "ssh_connect_failed"
	}
}

func classifySSHConnectError(err error) string {
	if err == nil {
		return ""
	}
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "unable to authenticate") || strings.Contains(message, "no supported methods remain") || strings.Contains(message, "permission denied") {
		return "auth_failed"
	}
	if strings.Contains(message, "timeout") || strings.Contains(message, "deadline") {
		return "ssh_connect_failed"
	}
	return "ssh_connect_failed"
}

func remoteSummaryMessage(policy *model.FileBackupPolicy, remoteHost string, issue FileBackupRemotePathResult) string {
	rules := strings.Join(policy.RuleConfig.Include, ", ")
	if rules == "" {
		rules = strings.Join(policy.IncludeGlobs, ", ")
	}
	if rules == "" {
		rules = "*"
	}
	return fmt.Sprintf("策略 %s 远端主机 %s 路径 %s 检查未通过，匹配规则 [%s]，当前结果 %s，reason_code=%s：%s",
		policy.Name,
		remoteHost,
		issue.Path,
		rules,
		issue.BackupStatus,
		issue.ReasonCode,
		issue.Message,
	)
}

func remoteBackupStatusRank(status string) int {
	switch status {
	case model.FileBackupStatusScanFailed:
		return 50
	case model.FileBackupStatusPartial:
		return 40
	case model.FileBackupStatusStale:
		return 30
	case model.FileBackupStatusTooSmall:
		return 20
	case model.FileBackupStatusMissing:
		return 10
	default:
		return 0
	}
}

func fileBackupGlobMatch(pattern, candidate string) bool {
	pattern = strings.TrimSpace(path.Clean(strings.ReplaceAll(pattern, "\\", "/")))
	candidate = strings.TrimPrefix(path.Clean(strings.ReplaceAll(candidate, "\\", "/")), "/")
	if pattern == "." || pattern == "" {
		return false
	}
	if strings.HasPrefix(pattern, "**/") && fileBackupGlobMatch(strings.TrimPrefix(pattern, "**/"), candidate) {
		return true
	}
	if ok, _ := path.Match(pattern, candidate); ok {
		return true
	}
	regex, err := regexp.Compile("^" + globPatternToRegex(pattern) + "$")
	if err != nil {
		return false
	}
	return regex.MatchString(candidate)
}

func globPatternToRegex(pattern string) string {
	var builder strings.Builder
	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		switch ch {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				i++
				if i+1 < len(pattern) && pattern[i+1] == '/' {
					i++
					builder.WriteString("(?:.*/)?")
				} else {
					builder.WriteString(".*")
				}
			} else {
				builder.WriteString("[^/]*")
			}
		case '?':
			builder.WriteString("[^/]")
		case '.', '+', '(', ')', '|', '^', '$', '{', '}', '[', ']', '\\':
			builder.WriteByte('\\')
			builder.WriteByte(ch)
		default:
			builder.WriteByte(ch)
		}
	}
	return builder.String()
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func firstPositive(values ...int) int {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

func firstPositiveUint(values ...uint) uint {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

func isLikelyDNSName(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || strings.ContainsAny(value, "/\\") {
		return false
	}
	return strings.Contains(value, ".") || regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`).MatchString(value)
}
