package asset

import (
	"context"
	"fmt"
	"path"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

func (uc *AgentUseCase) upgradeInstalledAgent(ctx context.Context, hostID uint, baseURL, version string, progress func(string, string) error) error {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return err
	}
	if host.AgentSiteGatewayID != 0 {
		if err := progress("site_gateway", "等待站点网关执行原地升级"); err != nil {
			return err
		}
		_, err = uc.runSiteTask(ctx, host, agentgateway.ActionUpgrade, version)
		return err
	}
	agent, err := uc.agentRepo.GetByHostID(ctx, hostID)
	if err != nil {
		return err
	}
	home := defaultString(agent.InstallPath, defaultAgentInstallPath(host, uc.agentCfg))
	service := defaultString(agent.ServiceName, defaultAgentServiceName(host, uc.agentCfg))
	switch host.OSType {
	case OSTypeLinux:
		target, credential, err := uc.resolveLinuxDeployTarget(ctx, host)
		if err != nil {
			return err
		}
		conn, err := uc.createSSHClientContext(ctx, target, credential)
		if err != nil {
			return err
		}
		defer conn.Close()
		binary := path.Join(home, uc.agentCfg.GetBinaryName())
		_, err = conn.ExecuteWithContext(ctx, renderLinuxAgentUpgrade(binary, service, baseURL, version), 8*time.Minute)
		return err
	case OSTypeWindows:
		target, credential, err := uc.resolveWindowsDeployTarget(ctx, host)
		if err != nil {
			return err
		}
		return uc.upgradeInstalledWindowsAgent(ctx, target, credential, home+`\opshub-agent.exe`, service, baseURL, progress)
	default:
		return fmt.Errorf("当前操作系统不支持原地升级 Agent")
	}
}

func renderLinuxAgentUpgrade(binary, service, baseURL, version string) string {
	const script = `
set -eu
test -x "$binary"
systemctl is-active --quiet "$service"
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "不支持的 CPU 架构" >&2; exit 1 ;;
esac
candidate=$(mktemp "${binary}.upgrade.XXXXXX")
trap 'rm -f -- "$candidate"' EXIT
curl -fsSL --connect-timeout 10 --max-time 420 -o "$candidate" -- "$download/$arch"
chmod 0755 "$candidate"
test "$("$candidate" --version)" = "$version"
mv -f -- "$candidate" "$binary"
systemctl restart "$service"
systemctl is-active --quiet "$service"
`
	return "binary=" + shellSingleQuote(binary) +
		"\nservice=" + shellSingleQuote(service) +
		"\ndownload=" + shellSingleQuote(baseURL+"/api/v1/public/agents/download/linux") +
		"\nversion=" + shellSingleQuote(version) + script
}
