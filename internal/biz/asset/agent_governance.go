package asset

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	sshclient "github.com/ydcloud-dy/opshub/pkg/ssh"
)

const (
	agentRemediationNone                = "none"
	agentRemediationUpgrade             = "upgrade"
	agentRemediationRestoreHeartbeat    = "restore_heartbeat"
	agentRemediationInspectError        = "inspect_error"
	agentRemediationWait                = "wait"
	agentRemediationConfigureManagement = "configure_management"
	agentRemediationRedeploy            = "redeploy"
)

type agentGovernanceAssessment struct {
	VersionStatus        string
	VersionStatusText    string
	HeartbeatStatus      string
	HeartbeatStatusText  string
	UpgradeEligible      bool
	UpgradeBlockedReason string
	RemediationCode      string
	RemediationText      string
	NeedsAttention       bool
}

func AgentCurrentVersion() string {
	return agentVersionCurrent
}

func agentVersionGovernanceStatus(version string) string {
	version = strings.TrimSpace(version)
	if version == "" {
		return AgentVersionStatusUnknown
	}
	if version == agentVersionCurrent {
		return AgentVersionStatusCurrent
	}
	return AgentVersionStatusOutdated
}

func agentVersionGovernanceStatusText(status string) string {
	switch status {
	case AgentVersionStatusCurrent:
		return "当前版本"
	case AgentVersionStatusOutdated:
		return "待升级"
	default:
		return "版本未知"
	}
}

func agentHeartbeatGovernanceStatus(lastHeartbeatAt *time.Time, now time.Time) string {
	if lastHeartbeatAt == nil {
		return AgentHeartbeatStatusMissing
	}
	if now.Before(*lastHeartbeatAt) || now.Sub(*lastHeartbeatAt) <= agentHeartbeatTimeout {
		return AgentHeartbeatStatusFresh
	}
	return AgentHeartbeatStatusStale
}

func agentHeartbeatGovernanceStatusText(status string) string {
	switch status {
	case AgentHeartbeatStatusFresh:
		return "心跳正常"
	case AgentHeartbeatStatusStale:
		return "心跳超时"
	default:
		return "从未上报"
	}
}

func agentManagementReadiness(host *Host) (bool, string) {
	if host == nil {
		return false, "主机不存在"
	}
	switch host.OSType {
	case OSTypeLinux:
		if strings.TrimSpace(host.SSHUser) == "" {
			return false, "未配置 SSH 用户"
		}
		if host.SSHCredentialID() == 0 {
			return false, "未配置 SSH 凭据"
		}
		return true, ""
	case OSTypeWindows:
		if _, credentialID := host.WinRMSettings(); credentialID == 0 {
			return false, "未配置 WinRM 凭据"
		}
		return true, ""
	default:
		return false, "当前操作系统不支持自动升级"
	}
}

func assessAgentGovernance(host *Host, agentModel *AssetAgent, now time.Time) agentGovernanceAssessment {
	version := ""
	status := ""
	var lastHeartbeatAt *time.Time
	if host != nil {
		version = strings.TrimSpace(host.AgentVersion)
	}
	if agentModel != nil {
		version = firstNonEmpty([]string{agentModel.Version, version})
		status = strings.TrimSpace(agentModel.Status)
		lastHeartbeatAt = agentModel.LastHeartbeatAt
	}

	assessment := agentGovernanceAssessment{
		VersionStatus:   agentVersionGovernanceStatus(version),
		HeartbeatStatus: agentHeartbeatGovernanceStatus(lastHeartbeatAt, now),
		RemediationCode: agentRemediationNone,
		RemediationText: "运行正常",
		NeedsAttention:  false,
	}
	assessment.VersionStatusText = agentVersionGovernanceStatusText(assessment.VersionStatus)
	assessment.HeartbeatStatusText = agentHeartbeatGovernanceStatusText(assessment.HeartbeatStatus)

	managementReady, managementReason := agentManagementReadiness(host)
	switch {
	case agentModel == nil:
		assessment.UpgradeBlockedReason = "尚未部署 Agent"
	case assessment.VersionStatus == AgentVersionStatusCurrent:
		assessment.UpgradeBlockedReason = "已是当前版本"
	case assessment.VersionStatus == AgentVersionStatusUnknown:
		assessment.UpgradeBlockedReason = "Agent 版本未知"
	case isInProgressAgentStatus(status):
		assessment.UpgradeBlockedReason = "Agent 生命周期任务正在执行"
	case status != AgentStatusRunning:
		assessment.UpgradeBlockedReason = "Agent 当前未正常运行"
	case assessment.HeartbeatStatus != AgentHeartbeatStatusFresh:
		assessment.UpgradeBlockedReason = "Agent 心跳异常"
	case !managementReady:
		assessment.UpgradeBlockedReason = managementReason
	default:
		assessment.UpgradeEligible = true
	}

	switch {
	case agentModel == nil:
		assessment.RemediationCode = agentRemediationRedeploy
		assessment.RemediationText = "部署 Agent 后即可纳入统一治理"
	case isInProgressAgentStatus(status):
		assessment.RemediationCode = agentRemediationWait
		assessment.RemediationText = "生命周期任务执行中，请等待完成"
	case status == AgentStatusError:
		assessment.RemediationCode = agentRemediationInspectError
		assessment.RemediationText = "查看最近错误，检查凭据后重新部署"
		assessment.NeedsAttention = true
	case assessment.HeartbeatStatus != AgentHeartbeatStatusFresh:
		assessment.RemediationCode = agentRemediationRestoreHeartbeat
		assessment.RemediationText = "检查网络、Agent 服务和回连地址"
		assessment.NeedsAttention = true
	case assessment.VersionStatus == AgentVersionStatusUnknown:
		assessment.RemediationCode = agentRemediationRedeploy
		assessment.RemediationText = "恢复版本上报，必要时重新部署"
		assessment.NeedsAttention = true
	case assessment.VersionStatus == AgentVersionStatusOutdated && assessment.UpgradeEligible:
		assessment.RemediationCode = agentRemediationUpgrade
		assessment.RemediationText = fmt.Sprintf("可安全升级到 %s", agentVersionCurrent)
		assessment.NeedsAttention = true
	case assessment.VersionStatus == AgentVersionStatusOutdated:
		assessment.RemediationCode = agentRemediationConfigureManagement
		assessment.RemediationText = assessment.UpgradeBlockedReason
		assessment.NeedsAttention = true
	case status != AgentStatusRunning:
		assessment.RemediationCode = agentRemediationInspectError
		assessment.RemediationText = "确认 Agent 服务状态和最近错误"
		assessment.NeedsAttention = true
	}

	return assessment
}

func applyAgentGovernanceAssessment(item *AgentListItemVO, host *Host, agentModel *AssetAgent, now time.Time) {
	if item == nil {
		return
	}
	assessment := assessAgentGovernance(host, agentModel, now)
	item.CurrentVersion = agentVersionCurrent
	item.VersionStatus = assessment.VersionStatus
	item.VersionStatusText = assessment.VersionStatusText
	item.HeartbeatStatus = assessment.HeartbeatStatus
	item.HeartbeatStatusText = assessment.HeartbeatStatusText
	item.UpgradeEligible = assessment.UpgradeEligible
	item.UpgradeBlockedReason = assessment.UpgradeBlockedReason
	item.RemediationCode = assessment.RemediationCode
	item.RemediationText = assessment.RemediationText
	item.NeedsAttention = assessment.NeedsAttention
	if item.Status == AgentStatusError && assessment.RemediationCode == agentRemediationNone {
		item.RemediationCode = agentRemediationInspectError
		item.RemediationText = "检查监控采集状态和最近错误"
	}
}

func hostAndAgentFromGovernanceRecord(record *AgentGovernanceRecord) (*Host, *AssetAgent) {
	if record == nil {
		return nil, nil
	}
	host := &Host{
		Name:                   record.HostName,
		Status:                 record.HostStatus,
		OSType:                 record.OSType,
		SSHUser:                record.SSHUser,
		CredentialID:           record.CredentialID,
		ManagementMode:         record.ManagementMode,
		ManagementCredentialID: record.ManagementCredentialID,
		WinRMCredentialID:      record.WinRMCredentialID,
		AgentID:                record.HostAgentID,
		AgentVersion:           record.HostAgentVersion,
	}
	host.ID = record.HostID
	if record.AgentRecordID == 0 {
		return host, nil
	}
	agentModel := &AssetAgent{
		HostID:          record.HostID,
		AgentID:         record.AgentID,
		Version:         record.AgentVersion,
		Status:          record.AgentStatus,
		LastHeartbeatAt: record.LastHeartbeatAt,
	}
	agentModel.ID = record.AgentRecordID
	return host, agentModel
}

func (uc *AgentUseCase) GetGovernanceSummary(ctx context.Context, accessibleHostIDs []uint) (*AgentGovernanceSummaryVO, error) {
	now := time.Now()
	if err := uc.reconcileStaleAgentLifecycle(ctx, now); err != nil {
		return nil, err
	}

	records, err := uc.agentRepo.ListGovernance(ctx, accessibleHostIDs)
	if err != nil {
		return nil, err
	}

	summary := &AgentGovernanceSummaryVO{
		CurrentVersion:         agentVersionCurrent,
		SafeUpgradeableHostIDs: make([]uint, 0),
	}
	for _, record := range records {
		host, agentModel := hostAndAgentFromGovernanceRecord(record)
		summary.TotalHosts++
		if agentModel == nil {
			summary.NotInstalled++
			continue
		}

		summary.TotalAgents++
		assessment := assessAgentGovernance(host, agentModel, now)
		switch assessment.VersionStatus {
		case AgentVersionStatusCurrent:
			summary.CurrentVersionCount++
		case AgentVersionStatusOutdated:
			summary.Outdated++
		default:
			summary.UnknownVersion++
		}
		switch assessment.HeartbeatStatus {
		case AgentHeartbeatStatusStale:
			summary.HeartbeatStale++
		case AgentHeartbeatStatusMissing:
			summary.HeartbeatMissing++
		}
		if agentModel.Status == AgentStatusRunning && assessment.HeartbeatStatus == AgentHeartbeatStatusFresh {
			summary.Healthy++
		}
		if agentModel.Status == AgentStatusError {
			summary.Error++
		}
		if isInProgressAgentStatus(agentModel.Status) {
			summary.InProgress++
		}
		if assessment.UpgradeEligible {
			summary.SafeUpgradeableHostIDs = append(summary.SafeUpgradeableHostIDs, host.ID)
		} else if assessment.VersionStatus == AgentVersionStatusOutdated {
			summary.BlockedUpgrade++
		}
		if assessment.NeedsAttention {
			summary.NeedsAttention++
		}
	}
	sort.Slice(summary.SafeUpgradeableHostIDs, func(i, j int) bool {
		return summary.SafeUpgradeableHostIDs[i] < summary.SafeUpgradeableHostIDs[j]
	})
	summary.SafeUpgradeable = len(summary.SafeUpgradeableHostIDs)
	return summary, nil
}

func (uc *AgentUseCase) PrepareSafeUpgrade(ctx context.Context, requestedHostIDs, accessibleHostIDs []uint, baseURL string) (*AgentSafeUpgradePlan, error) {
	records, err := uc.agentRepo.ListGovernance(ctx, accessibleHostIDs)
	if err != nil {
		return nil, err
	}
	plan := &AgentSafeUpgradePlan{
		CurrentVersion:  agentVersionCurrent,
		EligibleHostIDs: make([]uint, 0),
		Skipped:         make([]*AgentSafeUpgradeSkippedVO, 0),
	}
	recordByHostID := make(map[uint]*AgentGovernanceRecord, len(records))
	for _, record := range records {
		if record != nil {
			recordByHostID[record.HostID] = record
		}
	}

	hostIDs := dedupeHostIDs(requestedHostIDs)
	if len(hostIDs) == 0 {
		for _, record := range records {
			if record == nil {
				continue
			}
			_, agentModel := hostAndAgentFromGovernanceRecord(record)
			if agentModel != nil && agentVersionGovernanceStatus(firstNonEmpty([]string{agentModel.Version, record.HostAgentVersion})) == AgentVersionStatusOutdated {
				hostIDs = append(hostIDs, record.HostID)
			}
		}
	}

	for _, hostID := range hostIDs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		record := recordByHostID[hostID]
		if record == nil {
			plan.Skipped = append(plan.Skipped, &AgentSafeUpgradeSkippedVO{HostID: hostID, Reason: "主机不存在或无访问权限"})
			continue
		}
		host, agentModel := hostAndAgentFromGovernanceRecord(record)
		assessment := assessAgentGovernance(host, agentModel, time.Now())
		if !assessment.UpgradeEligible {
			reason := assessment.UpgradeBlockedReason
			if reason == "" {
				reason = "当前不满足安全升级条件"
			}
			plan.Skipped = append(plan.Skipped, &AgentSafeUpgradeSkippedVO{HostID: hostID, HostName: record.HostName, Reason: reason})
			continue
		}
		freshHost, err := uc.hostRepo.GetByID(ctx, hostID)
		if err != nil {
			plan.Skipped = append(plan.Skipped, &AgentSafeUpgradeSkippedVO{HostID: hostID, HostName: record.HostName, Reason: "读取主机配置失败: " + err.Error()})
			continue
		}
		if err := uc.preflightSafeAgentUpgrade(ctx, freshHost, baseURL); err != nil {
			plan.Skipped = append(plan.Skipped, &AgentSafeUpgradeSkippedVO{HostID: hostID, HostName: record.HostName, Reason: err.Error()})
			continue
		}
		plan.EligibleHostIDs = append(plan.EligibleHostIDs, hostID)
	}
	return plan, nil
}

func (uc *AgentUseCase) preflightSafeAgentUpgrade(ctx context.Context, host *Host, baseURL string) error {
	if host.AgentSiteGatewayID != 0 {
		_, err := uc.runSiteTask(ctx, host, agentgateway.ActionPreflight, "")
		return err
	}
	healthURL, err := agentHealthCheckURL(baseURL)
	if err != nil {
		return fmt.Errorf("OpsHub 回连地址无效")
	}
	switch host.OSType {
	case OSTypeLinux:
		target, credential, err := uc.resolveLinuxDeployTarget(ctx, host)
		if err != nil {
			return fmt.Errorf("SSH 预检失败: %w", err)
		}
		client, err := uc.createSSHClientContext(ctx, target, credential)
		if err != nil {
			return fmt.Errorf("SSH 预检失败: %w", err)
		}
		defer client.Close()
		return checkSSHAgentCallback(ctx, target, client, healthURL)
	case OSTypeWindows:
		target, credential, err := uc.resolveWindowsDeployTarget(ctx, host)
		if err != nil {
			return fmt.Errorf("WinRM 预检失败: %w", err)
		}
		return uc.checkWinRMAgentCallback(ctx, target, credential, healthURL)
	default:
		return fmt.Errorf("当前操作系统不支持自动升级")
	}
}

func checkSSHAgentCallback(ctx context.Context, host *Host, client *sshclient.Client, healthURL string) error {
	command := "if ! command -v curl >/dev/null 2>&1; then printf 'missing-curl'; else curl -fsSL --connect-timeout 5 --max-time 10 -o /dev/null -w '%{http_code}' -- " + shellSingleQuote(healthURL) + "; fi"
	output, err := client.ExecuteWithContext(ctx, command, 15*time.Second)
	if err == nil {
		switch strings.TrimSpace(output) {
		case "200":
			return nil
		case "missing-curl":
			return fmt.Errorf("主机 %s 缺少 curl，无法检查 %s", agentListHostIP(host), healthURL)
		}
	}
	return agentCallbackFailure(host, healthURL)
}

func (uc *AgentUseCase) checkWinRMAgentCallback(ctx context.Context, host *Host, credential *Credential, healthURL string) error {
	return checkWinRMAgentConnectivity(ctx, uc.windowsAgentRunner(host, credential), agentListHostIP(host), healthURL)
}

func checkWinRMAgentConnectivity(ctx context.Context, run windowsAgentCommand, target, healthURL string) error {
	checkCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	const identify = `if ([string]::IsNullOrWhiteSpace($env:COMPUTERNAME)) { exit 1 }
[Console]::Out.WriteLine('OPSHUB_WINRM_READY')`
	if err := checkWinRMOutput(checkCtx, run, identify, "OPSHUB_WINRM_READY", "未收到 PowerShell 执行确认"); err != nil {
		return fmt.Errorf("主机 %s 的 WinRM 远程命令预检失败，%w", target, err)
	}
	command := fmt.Sprintf(`$ProgressPreference = 'SilentlyContinue'
try {
    $response = Invoke-WebRequest -UseBasicParsing -Uri %s -TimeoutSec 10 -ErrorAction Stop
    [Console]::Out.WriteLine([int]$response.StatusCode)
} catch {
    $e = $_.Exception
    if ($e.Status -in @('Timeout', 'ConnectFailure', 'ConnectionClosed', 'ReceiveFailure') -or
        ($e.Response -and [int]$e.Response.StatusCode -in @(408, 502, 503, 504))) {
        [Console]::Out.WriteLine('OPSHUB_WINRM_RETRY')
    }
    [Console]::Error.WriteLine($_.Exception.Message)
    exit 1
}
`, powerShellSingleQuote(healthURL))
	if err := checkWinRMOutput(checkCtx, run, command, "200", "未收到 HTTP 200 确认"); err != nil {
		return fmt.Errorf("主机 %s 的 WinRM 已连接，访问 %s 验证失败，%w", target, healthURL, err)
	}
	return nil
}

func checkWinRMOutput(ctx context.Context, run windowsAgentCommand, script, expected, fallback string) error {
	return retryWinRMCheck(ctx, func() error {
		stdout, stderr, exitCode, err := run(ctx, script)
		output := trimWinRMOutput(stdout)
		if err == nil && exitCode == 0 && output == expected {
			return nil
		}
		cause := err
		if err == nil && (output == "OPSHUB_WINRM_RETRY" || (exitCode == 0 && output == "")) {
			cause = errWinRMCheckIncomplete
		}
		return &winRMCheckError{describeWinRMDiagnostic(err, stderr, exitCode, fallback), cause}
	})
}

func agentCallbackFailure(host *Host, healthURL string) error {
	return fmt.Errorf("主机 %s 访问 %s 失败，请检查主机到 OpsHub 的网络连通性", agentListHostIP(host), healthURL)
}

func agentHealthCheckURL(baseURL string) (string, error) {
	baseURL = strings.TrimSpace(strings.TrimRight(baseURL, "/"))
	if baseURL == "" || strings.ContainsAny(baseURL, "\r\n") {
		return "", fmt.Errorf("empty or invalid base url")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("invalid base url")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/health"
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

func shellSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func powerShellSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
