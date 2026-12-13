package deployer

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	sshclient "github.com/ydcloud-dy/opshub/pkg/ssh"
	"github.com/ydcloud-dy/opshub/plugins/ssl-cert/model"
)

// NginxSSHDeployer Nginx SSH部署器
type NginxSSHDeployer struct {
	deps *Dependencies
}

// NewNginxSSHDeployer 创建Nginx SSH部署器
func NewNginxSSHDeployer(deps *Dependencies) *NginxSSHDeployer {
	return &NginxSSHDeployer{deps: deps}
}

// Type 返回部署器类型
func (d *NginxSSHDeployer) Type() string {
	return model.DeployTypeNginxSSH
}

// ParseNginxTarget admits only certificate paths and fixed nginx commands.
func ParseNginxTarget(raw string) (model.NginxSSHConfig, error) {
	var cfg model.NginxSSHConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil || cfg.HostID == 0 {
		return cfg, fmt.Errorf("无效的 Nginx 证书部署目标")
	}
	if !validDeployPath(cfg.CertPath) || !validDeployPath(cfg.KeyPath) ||
		(cfg.ChainPath != "" && !validDeployPath(cfg.ChainPath)) ||
		(cfg.BackupPath != "" && !validDeployPath(cfg.BackupPath)) {
		return cfg, fmt.Errorf("证书部署路径必须是有效的绝对路径")
	}
	if cfg.NginxBin == "" {
		cfg.NginxBin = "nginx"
	}
	if cfg.NginxBin != "nginx" && (!validDeployPath(cfg.NginxBin) || path.Base(cfg.NginxBin) != "nginx") {
		return cfg, fmt.Errorf("仅支持 nginx 可执行文件")
	}
	switch strings.TrimSpace(cfg.ReloadCommand) {
	case "", "nginx -s reload", cfg.NginxBin + " -s reload":
	default:
		return cfg, fmt.Errorf("仅支持固定 Nginx 重载动作")
	}
	return cfg, nil
}

func validDeployPath(value string) bool {
	return path.IsAbs(value) && path.Clean(value) != "/" && !strings.ContainsAny(value, "\x00\r\n")
}

func shellArgument(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

type nginxRemoteClient interface {
	Execute(cmd string) (string, error)
	UploadFromReader(reader io.Reader, remotePath string) error
}

func validateCertBundleKeyPair(cert *model.CertBundle) error {
	if cert == nil || strings.TrimSpace(cert.Certificate) == "" || strings.TrimSpace(cert.PrivateKey) == "" {
		return errors.New("证书或私钥内容不能为空")
	}
	certPEM := cert.Certificate
	if strings.TrimSpace(cert.CertChain) != "" {
		certPEM = cert.Certificate + "\n" + cert.CertChain
	}
	if _, err := tls.X509KeyPair([]byte(certPEM), []byte(cert.PrivateKey)); err != nil {
		return fmt.Errorf("证书与私钥不匹配或格式无效: %w", err)
	}
	return nil
}

// Deploy 部署证书到Nginx
func (d *NginxSSHDeployer) Deploy(ctx context.Context, cert *model.CertBundle, config *model.DeployConfig) error {
	// 解析配置
	nginxConfig, err := ParseNginxTarget(config.TargetConfig)
	if err != nil {
		return err
	}
	if err := validateCertBundleKeyPair(cert); err != nil {
		return err
	}

	// 获取主机信息
	hostInfo, err := d.deps.HostGetter.GetHost(ctx, nginxConfig.HostID)
	if err != nil {
		return fmt.Errorf("get host info failed: %w", err)
	}

	// 创建SSH客户端
	client, err := sshclient.NewClient(
		hostInfo.Host,
		hostInfo.Port,
		hostInfo.Username,
		hostInfo.Password,
		hostInfo.PrivateKey,
		hostInfo.Passphrase,
	)
	if err != nil {
		return fmt.Errorf("create ssh client failed: %w", err)
	}
	defer client.Close()

	return deployNginxCertWithClient(client, cert, nginxConfig, time.Now())
}

type stagedNginxFile struct {
	targetPath   string
	stagingPath  string
	rollbackPath string
	content      string
	mode         string
	backupSuffix string
}

func deployNginxCertWithClient(client nginxRemoteClient, cert *model.CertBundle, nginxConfig model.NginxSSHConfig, now time.Time) error {
	timestamp := now.Format("20060102150405.000000000")
	backupTs := now.Format("20060102150405")

	files := []stagedNginxFile{
		{
			targetPath:   nginxConfig.CertPath,
			stagingPath:  nginxConfig.CertPath + ".opshub-staging-" + timestamp,
			rollbackPath: nginxConfig.CertPath + ".opshub-prev-" + timestamp,
			content:      cert.Certificate,
			mode:         "644",
			backupSuffix: backupTs,
		},
		{
			targetPath:   nginxConfig.KeyPath,
			stagingPath:  nginxConfig.KeyPath + ".opshub-staging-" + timestamp,
			rollbackPath: nginxConfig.KeyPath + ".opshub-prev-" + timestamp,
			content:      cert.PrivateKey,
			mode:         "600",
			backupSuffix: backupTs,
		},
	}
	if cert.CertChain != "" && nginxConfig.ChainPath != "" {
		files = append(files, stagedNginxFile{
			targetPath:   nginxConfig.ChainPath,
			stagingPath:  nginxConfig.ChainPath + ".opshub-staging-" + timestamp,
			rollbackPath: nginxConfig.ChainPath + ".opshub-prev-" + timestamp,
			content:      cert.CertChain,
			mode:         "644",
			backupSuffix: backupTs,
		})
	}

	// 确保所有目标目录存在
	seenDirs := make(map[string]struct{}, len(files))
	for _, f := range files {
		dir := path.Dir(f.targetPath)
		if _, ok := seenDirs[dir]; ok {
			continue
		}
		seenDirs[dir] = struct{}{}
		if _, err := client.Execute(fmt.Sprintf("mkdir -p -- %s", shellArgument(dir))); err != nil {
			return fmt.Errorf("create cert directory failed: %w", err)
		}
	}

	cleanupStaging := func() {
		args := make([]string, 0, len(files))
		for _, f := range files {
			args = append(args, shellArgument(f.stagingPath))
		}
		_, _ = client.Execute("rm -f -- " + strings.Join(args, " "))
	}
	defer cleanupStaging()

	// 1. 先全部上传到暂存路径并设置好权限，避免中途中断破坏正式文件
	for _, f := range files {
		if err := client.UploadFromReader(strings.NewReader(f.content), f.stagingPath); err != nil {
			return fmt.Errorf("upload staged file %s failed: %w", f.targetPath, err)
		}
		if _, err := client.Execute(fmt.Sprintf("chmod %s -- %s", f.mode, shellArgument(f.stagingPath))); err != nil {
			return fmt.Errorf("set permission on staged file %s failed: %w", f.targetPath, err)
		}
	}

	// 2. 若开启备份，备份已存在的旧文件（复制报错不可静默忽略）
	if nginxConfig.BackupEnabled {
		backupPath := nginxConfig.BackupPath
		if backupPath == "" {
			backupPath = path.Dir(nginxConfig.CertPath) + "/backup"
		}
		if _, err := client.Execute(fmt.Sprintf("mkdir -p -- %s", shellArgument(backupPath))); err != nil {
			return fmt.Errorf("create backup directory failed: %w", err)
		}
		for _, f := range files {
			filename := path.Base(f.targetPath)
			ext := path.Ext(filename)
			base := strings.TrimSuffix(filename, ext)
			backupFile := path.Join(backupPath, fmt.Sprintf("%s_%s%s", base, f.backupSuffix, ext))
			backupCmd := fmt.Sprintf("if [ -e %s ]; then cp -p -- %s %s; fi", shellArgument(f.targetPath), shellArgument(f.targetPath), shellArgument(backupFile))
			if _, err := client.Execute(backupCmd); err != nil {
				return fmt.Errorf("backup existing file %s failed: %w", f.targetPath, err)
			}
		}
	}

	// 3. 保存回滚快照并切换暂存文件到正式路径
	var snapshotParts []string
	var switchParts []string
	var rollbackParts []string
	var cleanupRollbackArgs []string
	for _, f := range files {
		tgt := shellArgument(f.targetPath)
		stg := shellArgument(f.stagingPath)
		rb := shellArgument(f.rollbackPath)
		snapshotParts = append(snapshotParts, fmt.Sprintf("if [ -e %s ]; then cp -p -- %s %s; fi", tgt, tgt, rb))
		switchParts = append(switchParts, fmt.Sprintf("mv -f -- %s %s", stg, tgt))
		rollbackParts = append(rollbackParts, fmt.Sprintf("if [ -e %s ]; then mv -f -- %s %s; else rm -f -- %s; fi", rb, rb, tgt, tgt))
		cleanupRollbackArgs = append(cleanupRollbackArgs, rb)
	}

	if _, err := client.Execute(strings.Join(snapshotParts, " && ")); err != nil {
		_, _ = client.Execute("rm -f -- " + strings.Join(cleanupRollbackArgs, " "))
		return fmt.Errorf("prepare rollback snapshot failed: %w", err)
	}

	rollbackLive := func() {
		_, _ = client.Execute(strings.Join(rollbackParts, " ; "))
		_, _ = client.Execute("rm -f -- " + strings.Join(cleanupRollbackArgs, " "))
	}

	if _, err := client.Execute(strings.Join(switchParts, " && ")); err != nil {
		rollbackLive()
		return fmt.Errorf("activate staged certificate files failed: %w", err)
	}

	// 4. 校验并重载 Nginx，任一步失败立即自动回滚至原文件
	if _, err := client.Execute(fmt.Sprintf("%s -t", shellArgument(nginxConfig.NginxBin))); err != nil {
		rollbackLive()
		return fmt.Errorf("nginx config test failed (rolled back): %w", err)
	}

	if _, err := client.Execute(fmt.Sprintf("%s -s reload", shellArgument(nginxConfig.NginxBin))); err != nil {
		rollbackLive()
		return fmt.Errorf("nginx reload failed (rolled back): %w", err)
	}

	_, _ = client.Execute("rm -f -- " + strings.Join(cleanupRollbackArgs, " "))
	return nil
}

// Test 测试部署配置
func (d *NginxSSHDeployer) Test(ctx context.Context, config *model.DeployConfig) error {
	// 解析配置
	nginxConfig, err := ParseNginxTarget(config.TargetConfig)
	if err != nil {
		return err
	}

	// 获取主机信息
	hostInfo, err := d.deps.HostGetter.GetHost(ctx, nginxConfig.HostID)
	if err != nil {
		return fmt.Errorf("get host info failed: %w", err)
	}

	// 创建SSH客户端并测试连接
	client, err := sshclient.NewClient(
		hostInfo.Host,
		hostInfo.Port,
		hostInfo.Username,
		hostInfo.Password,
		hostInfo.PrivateKey,
		hostInfo.Passphrase,
	)
	if err != nil {
		return fmt.Errorf("create ssh client failed: %w", err)
	}
	defer client.Close()

	// 测试SSH连接
	if err := client.TestConnection(); err != nil {
		return fmt.Errorf("ssh connection test failed: %w", err)
	}

	// 测试Nginx是否存在
	if _, err := client.Execute(fmt.Sprintf("command -v %s", shellArgument(nginxConfig.NginxBin))); err != nil {
		return fmt.Errorf("nginx not found: %w", err)
	}

	// 测试目录是否可写
	certDir := path.Dir(nginxConfig.CertPath)
	if _, err := client.Execute(fmt.Sprintf("test -w %s || mkdir -p -- %s", shellArgument(certDir), shellArgument(certDir))); err != nil {
		return fmt.Errorf("cert directory not writable: %w", err)
	}

	return nil
}
