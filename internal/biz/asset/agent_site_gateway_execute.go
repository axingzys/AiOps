package asset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/masterzen/winrm"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
	sshclient "github.com/ydcloud-dy/opshub/pkg/ssh"
	"golang.org/x/crypto/ssh"
)

// ExecuteSiteAssignment runs an allowlisted Agent operation using the same
// installation and in-place upgrade scripts as direct deployments.
func ExecuteSiteAssignment(ctx context.Context, task *agentgateway.Assignment, hostKey ssh.HostKeyCallback, winRMCA []byte) (json.RawMessage, error) {
	if task.Action == agentgateway.ActionSnapshot {
		return fetchSiteSnapshot(ctx, task.Target, task.SnapshotToken)
	}
	if task.Action == agentgateway.ActionProcessSnapshot {
		return fetchSiteProcessSnapshot(ctx, task.Target, task.SnapshotToken)
	}
	if task.Action != agentgateway.ActionPreflight && task.Action != agentgateway.ActionInstall && task.Action != agentgateway.ActionUpgrade {
		return nil, errors.New(agentgateway.UnsupportedTaskError)
	}
	healthURL, err := agentHealthCheckURL(task.SiteURL)
	if err != nil {
		return nil, err
	}
	switch task.Target.OS {
	case OSTypeLinux:
		err = executeSiteLinux(ctx, task, hostKey, healthURL)
	case OSTypeWindows:
		err = executeSiteWindows(ctx, task, winRMCA, healthURL)
	default:
		err = fmt.Errorf("不支持的目标系统")
	}
	return nil, err
}

func executeSiteLinux(ctx context.Context, task *agentgateway.Assignment, hostKey ssh.HostKeyCallback, healthURL string) error {
	target := task.Target
	if hostKey == nil {
		return fmt.Errorf("请在网关配置目标主机的 SSH known_hosts")
	}
	sshConn, err := sshclient.NewClientContextWithHostKeyCallback(ctx, target.Address, target.Port, target.Username, target.Password,
		[]byte(target.Key), target.Passphrase, hostKey)
	if err != nil {
		return fmt.Errorf("网关无法通过 SSH 访问 %s:%d，请检查网络、凭据和主机指纹", target.Address, target.Port)
	}
	defer sshConn.Close()
	if err := checkSSHAgentCallback(ctx, &Host{IP: target.Address}, sshConn, healthURL); err != nil {
		return err
	}
	var command string
	switch task.Action {
	case agentgateway.ActionPreflight:
		return nil
	case agentgateway.ActionInstall:
		if task.InstallToken == "" {
			return fmt.Errorf("缺少该节点的注册令牌")
		}
		installer := task.SiteURL + "/api/v1/public/agents/install.sh?token=" + url.QueryEscape(task.InstallToken)
		command = "bash -o pipefail -c " + shellSingleQuote("curl -fsSL -- "+shellSingleQuote(installer)+" | bash")
	case agentgateway.ActionUpgrade:
		if task.BinaryPath == "" || task.Service == "" || task.Version == "" {
			return fmt.Errorf("升级信息不完整")
		}
		command = renderLinuxAgentUpgrade(task.BinaryPath, task.Service, task.SiteURL, task.Version)
	}
	if _, err := sshConn.ExecuteWithContext(ctx, command, 8*time.Minute); err != nil {
		return fmt.Errorf("主机 %s 的 Agent %s 命令未完成，请检查 Agent 服务和现场日志", target.Address, siteOperationName(task.Action))
	}
	return nil
}

func executeSiteWindows(ctx context.Context, task *agentgateway.Assignment, ca []byte, healthURL string) error {
	target := task.Target
	if target.Port != 5986 {
		return fmt.Errorf("主机 %s 的站点维护需要 WinRM HTTPS 5986", target.Address)
	}
	endpoint := winrm.NewEndpoint(target.Address, target.Port, true, false, ca, nil, nil, 15*time.Second)
	params := *winrm.DefaultParameters
	params.Timeout = "PT2S"
	params.TransportDecorator = func() winrm.Transporter { return winrm.NewClientNTLMWithProxyFunc(winRMNoProxyFunc) }
	client, err := winrm.NewClientWithParameters(endpoint, target.Username, target.Password, &params)
	if err != nil {
		return fmt.Errorf("无法初始化主机 %s 的 WinRM HTTPS 连接", target.Address)
	}
	run := func(runCtx context.Context, script string) (string, string, int, error) {
		if inline := winRMPowerShellCommand(script); task.Action != agentgateway.ActionInstall && len(inline) <= 7800 {
			return client.RunCmdWithContext(runCtx, inline)
		}
		return runWinRMPowerShell(runCtx, client, script)
	}
	if err := checkWinRMAgentConnectivity(ctx, run, target.Address, healthURL); err != nil {
		return fmt.Errorf("主机 %s 的 WinRM HTTPS 或回连 %s 预检失败，请检查端口、凭据、证书及内网路由", target.Address, healthURL)
	}
	switch task.Action {
	case agentgateway.ActionPreflight:
		return nil
	case agentgateway.ActionInstall:
		if task.InstallToken == "" {
			return fmt.Errorf("缺少该节点的注册令牌")
		}
		installer := task.SiteURL + "/api/v1/public/agents/install.ps1?token=" + url.QueryEscape(task.InstallToken)
		script := "$ErrorActionPreference = 'Stop'\n& ([scriptblock]::Create((Invoke-RestMethod -UseBasicParsing -Uri " + powerShellSingleQuote(installer) + ")))"
		if _, _, code, err := run(ctx, script); err != nil || code != 0 {
			return fmt.Errorf("主机 %s 的 Agent 安装未完成，请检查 Windows 服务和事件日志", target.Address)
		}
	case agentgateway.ActionUpgrade:
		if task.BinaryPath == "" || task.Service == "" || task.Packages == "" {
			return fmt.Errorf("升级信息不完整")
		}
		prefix := "$binary = " + powerShellSingleQuote(task.BinaryPath) +
			"\n$service = " + powerShellSingleQuote(task.Service) +
			"\n$download = " + powerShellSingleQuote(task.SiteURL+"/api/v1/public/agents/download/windows") +
			"\n$packages = " + powerShellSingleQuote(task.Packages) + "\n"
		if err := runWindowsAgentUpgrade(ctx, run, prefix, func(string, string) error { return nil }); err != nil {
			return fmt.Errorf("主机 %s 的 Agent 原地升级未完成: %w", target.Address, err)
		}
	}
	return nil
}

func fetchSiteSnapshot(ctx context.Context, target agentgateway.Target, token string) (json.RawMessage, error) {
	addr := net.JoinHostPort(target.Address, strconv.Itoa(target.Port))
	client := newAgentSnapshotHTTPClient(agentSnapshotHTTPTimeout, agentSnapshotDialTimeout)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+agentSnapshotPath, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("站点网关访问 %s 的 Agent 快照接口失败", addr)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("主机 %s 的 Agent 快照接口返回 HTTP %d", addr, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, agentgateway.MaxSnapshotBytes+1))
	if err != nil || len(body) > agentgateway.MaxSnapshotBytes || !json.Valid(body) {
		return nil, fmt.Errorf("主机 %s 返回了无效的 Agent 快照", addr)
	}
	return json.RawMessage(body), nil
}

func fetchSiteProcessSnapshot(ctx context.Context, target agentgateway.Target, token string) (json.RawMessage, error) {
	addr := net.JoinHostPort(target.Address, strconv.Itoa(target.Port))
	client := newAgentSnapshotHTTPClient(agentProcessSnapshotTimeout, agentSnapshotDialTimeout)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+agentprocess.SnapshotPath, nil)
	if err != nil {
		return nil, fmt.Errorf("无法创建站点网关全量进程采集请求")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		var op *net.OpError
		if errors.Is(err, context.DeadlineExceeded) && !(errors.As(err, &op) && op.Op == "dial") {
			return nil, fmt.Errorf("站点网关等待主机 %s 的 Agent 全量进程数据超时", addr)
		}
		return nil, fmt.Errorf("站点网关无法连接主机 %s 的 Agent 全量进程接口", addr)
	}
	snapshot, err := decodeProcessSnapshot(resp, agentgateway.MaxSnapshotBytes)
	if err != nil {
		return nil, err
	}
	return encodeSiteProcessSnapshot(snapshot)
}

func siteOperationName(action string) string {
	if strings.EqualFold(action, agentgateway.ActionUpgrade) {
		return "升级"
	}
	return "安装"
}
