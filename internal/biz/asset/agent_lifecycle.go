package asset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/internal/conf"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	sshclient "github.com/ydcloud-dy/opshub/pkg/ssh"
	"gorm.io/gorm"
)

const (
	agentLifecycleRunningTimeout = 7 * time.Minute
	agentLifecycleTimeoutLimit   = 100
	agentDeployPreflightStage    = "preflight"
)

func (uc *AgentUseCase) Deploy(ctx context.Context, hostIDs []uint, operatorID uint, baseURL string) ([]*AgentJobVO, error) {
	baseURL = resolveAgentBaseURL(baseURL)

	results := make([]*AgentJobVO, 0, len(hostIDs))
	for _, hostID := range dedupeHostIDs(hostIDs) {
		jobVO, err := uc.withAgentOperation(ctx, hostID, func(runCtx context.Context) (*AgentJobVO, error) {
			return uc.deployOne(runCtx, hostID, operatorID, baseURL, true)
		})
		if err != nil {
			if jobVO != nil {
				results = append(results, jobVO)
				continue
			}
			results = append(results, &AgentJobVO{
				HostID:     hostID,
				JobType:    AgentJobTypeDeploy,
				Status:     AgentJobStatusFailed,
				Progress:   0,
				Stage:      "failed",
				Message:    "部署失败",
				Error:      err.Error(),
				UpdateTime: time.Now().Format("2006-01-02 15:04:05"),
			})
			continue
		}
		results = append(results, jobVO)
	}

	return results, nil
}

func (uc *AgentUseCase) Reinstall(ctx context.Context, hostIDs []uint, operatorID uint, baseURL string) ([]*AgentJobVO, error) {
	baseURL = resolveAgentBaseURL(baseURL)

	results := make([]*AgentJobVO, 0, len(hostIDs))
	for _, hostID := range dedupeHostIDs(hostIDs) {
		job, err := uc.withAgentOperation(ctx, hostID, func(runCtx context.Context) (*AgentJobVO, error) {
			uninstallJob, uninstallErr := uc.uninstallOne(runCtx, hostID, operatorID)
			if uninstallErr != nil || isAgentJobFailed(uninstallJob) {
				return uninstallJob, uninstallErr
			}
			if err := runCtx.Err(); err != nil {
				return nil, err
			}
			return uc.deployOne(runCtx, hostID, operatorID, baseURL, false)
		})
		if job == nil {
			job = newAgentJobFailureVO(hostID, AgentJobTypeReinstall, "重新部署 Agent 失败", err)
		}
		if err != nil {
			job.Status, job.Error = AgentJobStatusFailed, err.Error()
		}
		results = append(results, job)
	}

	return results, nil
}

func (uc *AgentUseCase) Uninstall(ctx context.Context, hostIDs []uint, operatorID uint) ([]*AgentJobVO, error) {
	results := make([]*AgentJobVO, 0, len(hostIDs))
	for _, hostID := range dedupeHostIDs(hostIDs) {
		jobVO, err := uc.withAgentOperation(ctx, hostID, func(runCtx context.Context) (*AgentJobVO, error) {
			return uc.uninstallOne(runCtx, hostID, operatorID)
		})
		if err != nil {
			if jobVO != nil {
				results = append(results, jobVO)
				continue
			}
			results = append(results, &AgentJobVO{
				HostID:     hostID,
				JobType:    AgentJobTypeUninstall,
				Status:     AgentJobStatusFailed,
				Progress:   0,
				Stage:      "failed",
				Message:    "卸载失败",
				Error:      err.Error(),
				UpdateTime: time.Now().Format("2006-01-02 15:04:05"),
			})
			continue
		}
		results = append(results, jobVO)
	}

	return results, nil
}

func (uc *AgentUseCase) List(ctx context.Context, query AgentListQuery) ([]*AgentListItemVO, int64, error) {
	now := time.Now()
	if err := uc.reconcileStaleAgentLifecycle(ctx, now); err != nil {
		return nil, 0, err
	}

	if query.NeedsAttention {
		records, err := uc.agentRepo.ListGovernance(ctx, query.AccessibleHostIDs)
		if err != nil {
			return nil, 0, err
		}
		matching := make([]uint, 0)
		for _, record := range records {
			host, agent := hostAndAgentFromGovernanceRecord(record)
			if assessAgentGovernance(host, agent, now).NeedsAttention {
				matching = append(matching, host.ID)
			}
		}
		if len(matching) == 0 {
			return []*AgentListItemVO{}, 0, nil
		}
		query.AccessibleHostIDs = matching
	}
	query.CurrentVersion = agentVersionCurrent
	query.HeartbeatCutoff = now.Add(-agentHeartbeatTimeout)
	agents, total, err := uc.agentRepo.List(ctx, query)
	if err != nil {
		return nil, 0, err
	}

	monitorSnapshot := uc.loadAgentMonitorSnapshot(ctx)
	var siteMetricHealth map[uint]agentSiteMetricHealth
	var siteMetricsError error
	siteMetricsLoaded := false
	sites := make(map[uint]*AgentSiteGateway)
	list := make([]*AgentListItemVO, 0, len(agents))
	for _, agentModel := range agents {
		host, err := uc.hostRepo.GetByID(ctx, agentModel.HostID)
		if err != nil {
			continue
		}

		displayStatus := resolvedAgentDisplayStatus(agentModel)
		hostIP := agentListHostIP(host)
		item := &AgentListItemVO{
			HostID:           host.ID,
			SiteGatewayID:    host.AgentSiteGatewayID,
			HostName:         host.Name,
			OSType:           host.OSType,
			IP:               hostIP,
			HostIP:           hostIP,
			PrimaryPrivateIP: host.PrimaryPrivateIP,
			PrimaryPublicIP:  host.PrimaryPublicIP,
			Version:          firstNonEmpty([]string{agentModel.Version, host.AgentVersion}),
			Status:           displayStatus,
			StatusText:       AgentStatusText(displayStatus),
			ListenPort:       firstPositive(agentModel.ListenPort, host.AgentPort, uc.agentCfg.GetDefaultListenPort()),
			InstallProgress:  agentModel.InstallProgress,
			InstallStage:     agentModel.InstallStage,
			InstallStageText: AgentStageText(agentModel.InstallStage),
			HealthStatus:     AgentHealthStatus(displayStatus, agentModel.LastHeartbeatAt),
			UpdateTime:       agentModel.UpdatedAt.Format("2006-01-02 15:04:05"),
			LastError:        firstNonEmpty([]string{agentModel.LastError, host.AgentLastError}),
			AgentID:          firstNonEmpty([]string{agentModel.AgentID, host.AgentID}),
			ServiceName:      agentModel.ServiceName,
		}
		if agentModel.LastHeartbeatAt != nil {
			item.LastHeartbeatAt = agentModel.LastHeartbeatAt.Format("2006-01-02 15:04:05")
		}
		if agentModel.LastReportAt != nil {
			item.LastReportAt = agentModel.LastReportAt.Format("2006-01-02 15:04:05")
		}
		if host.AgentSiteGatewayID != 0 && uc.siteGatewayRepo != nil {
			gateway, seen := sites[host.AgentSiteGatewayID]
			if !seen {
				if row, err := uc.siteGatewayRepo.GetGateway(ctx, host.AgentSiteGatewayID); err == nil {
					gateway = row
				}
				sites[host.AgentSiteGatewayID] = gateway
			}
			if !siteMetricsLoaded {
				siteMetricHealth, siteMetricsError = uc.querySiteMetricHealth(ctx)
				siteMetricsLoaded = true
			}
			applySiteMetricStatus(item, gateway, siteMetricHealth[host.ID], siteMetricsError)
		} else {
			applyAgentMonitorStatus(host, agentModel, item, monitorSnapshot)
		}
		applyAgentGovernanceAssessment(item, host, agentModel, now)
		list = append(list, item)
	}

	return list, total, nil
}

type agentMonitorSnapshot struct {
	Enabled    bool
	QueryError error
	Targets    map[uint]agentPrometheusTargetHealth
}

type agentPrometheusTargetHealth struct {
	Health     string
	LastError  string
	ScrapeURL  string
	LastScrape string
}

const (
	agentPrometheusCollectingMessage = "等待首次监控数据上报"
	agentPrometheusCollectingStage   = "等待首次采集"
)

type agentPrometheusTargetsResponse struct {
	Status string `json:"status"`
	Error  string `json:"error"`
	Data   struct {
		ActiveTargets []struct {
			Labels     map[string]string `json:"labels"`
			ScrapeURL  string            `json:"scrapeUrl"`
			Health     string            `json:"health"`
			LastError  string            `json:"lastError"`
			LastScrape string            `json:"lastScrape"`
		} `json:"activeTargets"`
	} `json:"data"`
}

func (uc *AgentUseCase) loadAgentMonitorSnapshot(ctx context.Context) agentMonitorSnapshot {
	if !uc.promCfg.Enabled && strings.TrimSpace(uc.promCfg.BaseURL) == "" {
		return agentMonitorSnapshot{}
	}

	targets, err := uc.queryAgentPrometheusTargets(ctx)
	return agentMonitorSnapshot{
		Enabled:    true,
		QueryError: err,
		Targets:    targets,
	}
}

func (uc *AgentUseCase) queryAgentPrometheusTargets(ctx context.Context) (map[uint]agentPrometheusTargetHealth, error) {
	baseURL := uc.promCfg.GetBaseURL()
	values := url.Values{}
	values.Set("state", "active")

	queryCtx, cancel := context.WithTimeout(ctx, time.Duration(uc.promCfg.GetQueryTimeoutSeconds())*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(queryCtx, http.MethodGet, baseURL+"/api/v1/targets?"+values.Encode(), nil)
	if err != nil {
		return nil, err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 Prometheus targets 失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Prometheus targets 返回异常状态 %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var result agentPrometheusTargetsResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("解析 Prometheus targets 响应失败: %w", err)
	}
	if result.Status != "success" {
		errText := strings.TrimSpace(result.Error)
		if errText == "" {
			errText = "unknown error"
		}
		return nil, fmt.Errorf("Prometheus targets 查询失败: %s", errText)
	}

	targets := make(map[uint]agentPrometheusTargetHealth)
	for _, target := range result.Data.ActiveTargets {
		if !strings.EqualFold(strings.TrimSpace(target.Labels["job"]), "opshub_agent") {
			continue
		}
		hostID, err := strconv.ParseUint(strings.TrimSpace(target.Labels["host_id"]), 10, 32)
		if err != nil || hostID == 0 {
			continue
		}
		targets[uint(hostID)] = agentPrometheusTargetHealth{
			Health:     strings.TrimSpace(target.Health),
			LastError:  strings.TrimSpace(target.LastError),
			ScrapeURL:  strings.TrimSpace(target.ScrapeURL),
			LastScrape: strings.TrimSpace(target.LastScrape),
		}
	}

	return targets, nil
}

func applyAgentMonitorStatus(host *Host, agentModel *AssetAgent, item *AgentListItemVO, snapshot agentMonitorSnapshot) {
	if host == nil || item == nil || !snapshot.Enabled {
		return
	}
	if item.Status != AgentStatusRunning {
		return
	}
	if !shouldSyncPrometheusTarget(host, item.Version) {
		return
	}

	inGrace := isAgentPrometheusInGrace(agentModel)
	if snapshot.QueryError != nil {
		if inGrace {
			markAgentMonitorCollecting(item)
			return
		}
		markAgentMonitorError(item, fmt.Sprintf("Prometheus 查询失败: %v", snapshot.QueryError))
		return
	}

	target, ok := snapshot.Targets[host.ID]
	if !ok {
		if inGrace {
			markAgentMonitorCollecting(item)
			return
		}
		markAgentMonitorError(item, "Prometheus 未发现该 Agent 抓取目标")
		return
	}
	if isCollectingPrometheusTarget(target) && inGrace {
		markAgentMonitorCollecting(item)
		return
	}
	if inGrace && isTransientPrometheusTargetDown(target) {
		markAgentMonitorCollecting(item)
		return
	}
	if !strings.EqualFold(target.Health, "up") {
		message := strings.TrimSpace(target.LastError)
		if message == "" {
			message = fmt.Sprintf("target health=%s", defaultString(target.Health, "unknown"))
		}
		markAgentMonitorError(item, "Prometheus 抓取失败: "+message)
		return
	}
}

func isAgentPrometheusInGrace(agentModel *AssetAgent) bool {
	if agentModel == nil {
		return false
	}
	startedAt := agentModel.DeployedAt
	if startedAt == nil {
		startedAt = agentModel.LastHeartbeatAt
	}
	if startedAt == nil {
		return false
	}
	return time.Since(*startedAt) <= agentPrometheusGrace
}

func isCollectingPrometheusTarget(target agentPrometheusTargetHealth) bool {
	health := strings.TrimSpace(target.Health)
	return health == "" || strings.EqualFold(health, "unknown")
}

func isTransientPrometheusTargetDown(target agentPrometheusTargetHealth) bool {
	if !strings.EqualFold(strings.TrimSpace(target.Health), "down") {
		return false
	}
	message := strings.ToLower(strings.TrimSpace(target.LastError))
	if message == "" {
		return true
	}
	transientMarkers := []string{
		"connection refused",
		"actively refused",
		"connection reset",
		"connection reset by peer",
		"i/o timeout",
		"context deadline exceeded",
		"no route to host",
	}
	for _, marker := range transientMarkers {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

func markAgentMonitorCollecting(item *AgentListItemVO) {
	item.HealthStatus = AgentHealthStatusCollecting
	item.MonitorMessage = agentPrometheusCollectingMessage
	item.LastError = ""
	if item.InstallProgress >= 100 {
		item.InstallStageText = agentPrometheusCollectingStage
	}
}

func markAgentMonitorError(item *AgentListItemVO, message string) {
	item.Status = AgentStatusError
	item.StatusText = AgentStatusText(AgentStatusError)
	item.HealthStatus = AgentHealthStatusDegraded
	item.MonitorMessage = ""
	item.LastError = strings.TrimSpace(message)
}

func (uc *AgentUseCase) GetInventory(ctx context.Context, hostID uint) (*HostInventoryVO, error) {
	host, _ := uc.hostRepo.GetByID(ctx, hostID)
	item, err := uc.inventoryRepo.GetByHostID(ctx, hostID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			vo := &HostInventoryVO{HostID: hostID}
			applyHostInventoryIPFallback(vo, host)
			return vo, nil
		}
		return nil, err
	}

	vo := &HostInventoryVO{
		HostID: hostID,
	}
	decodeJSON(item.PrivateIPsJSON, &vo.PrivateIPs)
	decodeJSON(item.PublicIPsJSON, &vo.PublicIPs)
	decodeJSON(item.InterfacesJSON, &vo.Interfaces)
	decodeJSON(item.DisksJSON, &vo.Disks)
	vo.Disks = convertDiskInventory(vo.Disks)
	decodeJSON(item.TopProcessesJSON, &vo.TopProcesses)
	applyTopIOProcesses(vo)
	decodeJSON(item.ListeningPortsJSON, &vo.ListeningPorts)
	decodeJSON(item.WatchResultsJSON, &vo.WatchResults)
	decodeJSON(item.ConfigSummaryJSON, &vo.ConfigSummary)
	decodeJSON(item.MachineIdentityJSON, &vo.MachineIdentity)
	if item.CollectedAt != nil {
		vo.CollectedAt = item.CollectedAt.Format("2006-01-02 15:04:05")
	}
	vo.PublicIPHistory = uc.listPublicIPHistory(ctx, hostID)
	if len(vo.PublicIPHistory) == 0 {
		vo.PublicIPHistory = buildPublicIPHistoryFallback(host)
	}
	applyHostInventoryIPFallback(vo, host)
	return vo, nil
}

func (uc *AgentUseCase) GetJob(ctx context.Context, id uint) (*AgentJobVO, error) {
	job, err := uc.jobRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return toAgentJobVO(job), nil
}

func (uc *AgentUseCase) deployOne(ctx context.Context, hostID uint, operatorID uint, baseURL string, preflight bool) (*AgentJobVO, error) {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return nil, fmt.Errorf("获取主机失败: %w", err)
	}
	if err := uc.checkGatewaySelfCollection(ctx, hostID); err != nil {
		return nil, err
	}
	switch host.OSType {
	case OSTypeLinux, OSTypeWindows:
	default:
		return nil, fmt.Errorf("当前操作系统暂不支持自动部署 Agent")
	}
	if host.AgentSiteGatewayID != 0 {
		return uc.deployThroughSiteGateway(ctx, host, operatorID)
	}

	now := time.Now()
	job := &AssetAgentJob{
		HostID:     host.ID,
		JobType:    AgentJobTypeDeploy,
		Status:     AgentJobStatusRunning,
		Progress:   5,
		Stage:      "building",
		Message:    "准备生成安装命令",
		OperatorID: operatorID,
		StartedAt:  &now,
	}
	if preflight {
		job.Progress = 0
		job.Stage = agentDeployPreflightStage
		job.Message = "检查目标主机与 OpsHub 的连通性"
	}
	if err := uc.jobRepo.Create(ctx, job); err != nil {
		return nil, fmt.Errorf("创建部署任务失败: %w", err)
	}

	agentModel, created, err := uc.getOrCreateAgentModel(ctx, host)
	if err != nil {
		_ = uc.markJobFailed(ctx, job, "building", "初始化 Agent 记录失败", err)
		return toAgentJobVO(job), err
	}
	agentModel.Status = AgentStatusDeploying
	agentModel.InstallProgress = job.Progress
	agentModel.InstallStage = job.Stage
	agentModel.LastError = ""
	agentModel.DeployedBy = operatorID
	agentModel.DeployedAt = &now
	if err := uc.saveAgentModel(ctx, agentModel, created); err != nil {
		_ = uc.markJobFailed(ctx, job, "building", "保存 Agent 记录失败", err)
		return toAgentJobVO(job), err
	}

	var healthURL string
	if preflight {
		healthURL, err = agentHealthCheckURL(baseURL)
		if err != nil {
			return uc.failAgentDeployPreparation(ctx, job, agentModel, "", fmt.Errorf("主机 %s 的 OpsHub 回连地址无效", agentListHostIP(host)))
		}
	}
	if host.OSType == OSTypeWindows {
		return uc.deployWindowsOne(ctx, host, job, agentModel, baseURL, healthURL)
	}

	targetHost, credential, err := uc.resolveLinuxDeployTarget(ctx, host)
	if err != nil {
		return uc.failAgentDeployPreparation(ctx, job, agentModel, "校验 SSH 信息失败", fmt.Errorf("主机 %s 的 SSH 配置无法使用：%w", agentListHostIP(host), err))
	}

	sshConn, err := uc.createSSHClientContext(ctx, targetHost, credential)
	if err != nil {
		if preflight {
			err = fmt.Errorf("无法通过 SSH 连接主机 %s，请检查端口和凭据", agentListHostIP(host))
		}
		return uc.failAgentDeployPreparation(ctx, job, agentModel, "创建 SSH 连接失败", err)
	}
	defer sshConn.Close()

	if preflight {
		if err := checkSSHAgentCallback(ctx, host, sshConn, healthURL); err != nil {
			return uc.failAgentDeployPreparation(ctx, job, agentModel, "", err)
		}
	}

	bootstrap, err := uc.GenerateBootstrap(ctx, host.ID, baseURL)
	if err != nil {
		_ = uc.markJobFailed(ctx, job, "building", "生成安装命令失败", err)
		agentModel.Status = AgentStatusError
		agentModel.LastError = err.Error()
		agentModel.InstallStage = "building"
		_ = uc.agentRepo.Update(ctx, agentModel)
		return toAgentJobVO(job), err
	}

	if err := uc.markJobRunning(ctx, job, 20, "uploading", "执行远程安装命令"); err != nil {
		return toAgentJobVO(job), err
	}
	agentModel.Status = AgentStatusDeploying
	agentModel.InstallProgress = 20
	agentModel.InstallStage = "uploading"
	if err := uc.agentRepo.Update(ctx, agentModel); err != nil {
		return toAgentJobVO(job), err
	}

	if _, err := sshConn.ExecuteWithContext(ctx, bootstrap.InstallCommand, 5*time.Minute); err != nil {
		_ = uc.markJobFailed(ctx, job, "uploading", "远程安装命令执行失败", err)
		agentModel.Status = AgentStatusError
		agentModel.LastError = err.Error()
		agentModel.InstallStage = "uploading"
		_ = uc.agentRepo.Update(ctx, agentModel)
		return toAgentJobVO(job), err
	}

	refreshedAgent, activated := uc.waitForAgentActivity(ctx, host.ID, now, 12*time.Second)
	if activated {
		agentModel = refreshedAgent
		agentModel.Status = AgentStatusRunning
		agentModel.InstallProgress = 100
		agentModel.InstallStage = "running"
		agentModel.LastError = ""
		if err := uc.agentRepo.Update(ctx, agentModel); err != nil {
			return toAgentJobVO(job), err
		}
		if err := uc.markLatestJobSuccess(ctx, host.ID, "Agent 部署成功"); err != nil {
			return toAgentJobVO(job), nil
		}
		latestJob, err := uc.jobRepo.GetLatestByHostID(ctx, host.ID)
		if err == nil {
			return toAgentJobVO(latestJob), nil
		}
		return toAgentJobVO(job), nil
	}

	if err := uc.markJobRunning(ctx, job, 90, "waiting_register", "安装命令执行完成，等待首次上报"); err != nil {
		return toAgentJobVO(job), err
	}
	agentModel.Status = AgentStatusWaiting
	agentModel.InstallProgress = 90
	agentModel.InstallStage = "waiting_register"
	agentModel.LastError = ""
	if err := uc.agentRepo.Update(ctx, agentModel); err != nil {
		return toAgentJobVO(job), err
	}

	latestJob, err := uc.jobRepo.GetLatestByHostID(ctx, host.ID)
	if err == nil {
		return toAgentJobVO(latestJob), nil
	}
	return toAgentJobVO(job), nil
}

func (uc *AgentUseCase) failAgentDeployPreparation(ctx context.Context, job *AssetAgentJob, agentModel *AssetAgent, message string, err error) (*AgentJobVO, error) {
	if job.Stage == agentDeployPreflightStage {
		message = "连通性预检失败"
	}
	agentModel.Status = AgentStatusError
	agentModel.LastError = err.Error()
	jobErr := uc.markJobFailed(ctx, job, job.Stage, message, err)
	agentErr := uc.agentRepo.Update(ctx, agentModel)
	return toAgentJobVO(job), errors.Join(err, jobErr, agentErr)
}

func (uc *AgentUseCase) uninstallOne(ctx context.Context, hostID uint, operatorID uint) (*AgentJobVO, error) {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return uc.cleanupOrphanAgentPlatformState(ctx, hostID, operatorID, "主机不存在，清理平台侧 Agent 记录")
		}
		return nil, fmt.Errorf("获取主机失败: %w", err)
	}
	if err := uc.checkGatewaySelfCollection(ctx, hostID); err != nil {
		return nil, err
	}
	if host.AgentSiteGatewayID != 0 {
		return nil, errors.New("站点网关支持安全升级。卸载请由站点运维执行")
	}
	switch host.OSType {
	case OSTypeLinux:
	case OSTypeWindows:
		return uc.uninstallWindowsOne(ctx, host, operatorID)
	default:
		return nil, fmt.Errorf("当前操作系统暂不支持自动卸载 Agent")
	}

	agentModel, err := uc.agentRepo.GetByHostID(ctx, host.ID)
	missingAgentRecord := false
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("获取 Agent 记录失败: %w", err)
		}
		missingAgentRecord = true
		now := time.Now()
		agentModel = &AssetAgent{
			HostID:      host.ID,
			ListenPort:  uc.agentCfg.GetDefaultListenPort(),
			InstallPath: uc.agentCfg.GetDefaultInstallPath(),
			ServiceName: fmt.Sprintf("%s-%d", uc.agentCfg.GetServicePrefix(), host.ID),
			Status:      AgentStatusUninstalling,
			DeployedAt:  &now,
		}
	}

	now := time.Now()
	job := &AssetAgentJob{
		HostID:     host.ID,
		JobType:    AgentJobTypeUninstall,
		Status:     AgentJobStatusRunning,
		Progress:   10,
		Stage:      "removing",
		Message:    "准备卸载 Agent",
		OperatorID: operatorID,
		StartedAt:  &now,
	}
	if err := uc.jobRepo.Create(ctx, job); err != nil {
		return nil, fmt.Errorf("创建卸载任务失败: %w", err)
	}

	targetHost, credential, err := uc.resolveLinuxDeployTarget(ctx, host)
	if err != nil {
		_ = uc.markJobFailed(ctx, job, "removing", "校验 SSH 信息失败", err)
		return toAgentJobVO(job), err
	}

	sshConn, err := uc.createSSHClientContext(ctx, targetHost, credential)
	if err != nil {
		_ = uc.markJobFailed(ctx, job, "removing", "创建 SSH 连接失败", err)
		return toAgentJobVO(job), err
	}
	defer sshConn.Close()

	if err := uc.markJobRunning(ctx, job, 35, "removing", "执行远程卸载命令"); err != nil {
		return toAgentJobVO(job), err
	}

	agentModel.Status = AgentStatusUninstalling
	agentModel.InstallProgress = 35
	agentModel.InstallStage = "removing"
	agentModel.LastError = ""
	if !missingAgentRecord {
		if err := uc.agentRepo.Update(ctx, agentModel); err != nil {
			return toAgentJobVO(job), err
		}
	}

	if _, err := sshConn.ExecuteWithContext(ctx, renderAgentUninstallShellScript(agentModel.ServiceName, agentModel.InstallPath), 3*time.Minute); err != nil {
		_ = uc.markJobFailed(ctx, job, "removing", "远程卸载命令执行失败", err)
		if !missingAgentRecord {
			agentModel.Status = AgentStatusError
			agentModel.LastError = err.Error()
			agentModel.InstallStage = "removing"
			_ = uc.agentRepo.Update(ctx, agentModel)
		}
		return toAgentJobVO(job), err
	}

	if err := uc.markJobRunning(ctx, job, 75, "removing", "清理平台侧 Agent 记录"); err != nil {
		return toAgentJobVO(job), err
	}

	if err := uc.inventoryRepo.DeleteByHostID(ctx, host.ID); err != nil {
		_ = uc.markJobFailed(ctx, job, "removing", "清理库存快照失败", err)
		return toAgentJobVO(job), err
	}
	if !missingAgentRecord {
		if err := uc.agentRepo.DeleteByHostID(ctx, host.ID); err != nil {
			_ = uc.markJobFailed(ctx, job, "removing", "清理 Agent 记录失败", err)
			return toAgentJobVO(job), err
		}
	}
	if err := uc.removePrometheusTarget(host.ID); err != nil {
		_ = uc.markJobFailed(ctx, job, "removing", "清理 Prometheus 目标失败", err)
		return toAgentJobVO(job), err
	}

	uc.resetHostAgentState(host)
	if err := uc.hostRepo.Update(ctx, host); err != nil {
		_ = uc.markJobFailed(ctx, job, "removing", "更新主机状态失败", err)
		return toAgentJobVO(job), err
	}

	if err := uc.markJobSuccess(ctx, job, "removed", "Agent 卸载成功"); err != nil {
		return toAgentJobVO(job), err
	}
	return toAgentJobVO(job), nil
}

func (uc *AgentUseCase) cleanupOrphanAgentPlatformState(ctx context.Context, hostID uint, operatorID uint, message string) (*AgentJobVO, error) {
	now := time.Now()
	job := &AssetAgentJob{
		HostID:     hostID,
		JobType:    AgentJobTypeUninstall,
		Status:     AgentJobStatusRunning,
		Progress:   10,
		Stage:      "removing",
		Message:    "准备清理 Agent 记录",
		OperatorID: operatorID,
		StartedAt:  &now,
	}
	if err := uc.jobRepo.Create(ctx, job); err != nil {
		return nil, fmt.Errorf("创建卸载任务失败: %w", err)
	}

	if err := uc.markJobRunning(ctx, job, 75, "removing", message); err != nil {
		return toAgentJobVO(job), err
	}
	if err := uc.inventoryRepo.DeleteByHostID(ctx, hostID); err != nil {
		_ = uc.markJobFailed(ctx, job, "removing", "清理库存快照失败", err)
		return toAgentJobVO(job), err
	}
	if err := uc.agentRepo.DeleteByHostID(ctx, hostID); err != nil {
		_ = uc.markJobFailed(ctx, job, "removing", "清理 Agent 记录失败", err)
		return toAgentJobVO(job), err
	}
	if err := uc.removePrometheusTarget(hostID); err != nil {
		_ = uc.markJobFailed(ctx, job, "removing", "清理 Prometheus 目标失败", err)
		return toAgentJobVO(job), err
	}
	if err := uc.markJobSuccess(ctx, job, "removed", "Agent 记录已清理"); err != nil {
		return toAgentJobVO(job), err
	}
	return toAgentJobVO(job), nil
}

func (uc *AgentUseCase) resolveLinuxDeployTarget(ctx context.Context, host *Host) (*Host, *Credential, error) {
	if strings.TrimSpace(host.SSHUser) == "" {
		return nil, nil, fmt.Errorf("主机未配置 SSH 用户")
	}

	credential, credentialID, err := uc.resolveLinuxCredential(ctx, host)
	if err != nil {
		return nil, nil, err
	}

	target := *host
	if target.Port <= 0 {
		target.Port = 22
	}
	if host.CredentialID == 0 {
		host.CredentialID = credentialID
	}
	if host.ManagementCredentialID == 0 {
		host.ManagementCredentialID = credentialID
	}
	return &target, credential, nil
}

func (uc *AgentUseCase) resolveLinuxCredential(ctx context.Context, host *Host) (*Credential, uint, error) {
	seen := map[uint]struct{}{}
	var lastErr error
	for _, credentialID := range []uint{host.CredentialID, host.ManagementCredentialID} {
		if credentialID == 0 {
			continue
		}
		if _, ok := seen[credentialID]; ok {
			continue
		}
		seen[credentialID] = struct{}{}

		credential, err := uc.credentialRepo.GetByIDDecrypted(ctx, credentialID)
		if err == nil && normalizeCredentialProtocol(credential.Protocol) != ManagementModeSSH {
			err = fmt.Errorf("Linux 远程维护需要 SSH 凭据")
		}
		if err == nil {
			return credential, credentialID, nil
		}
		lastErr = err
	}

	if lastErr != nil {
		return nil, 0, fmt.Errorf("获取主机已绑定 SSH 凭证失败: %w", lastErr)
	}
	return nil, 0, fmt.Errorf("主机未配置 SSH 凭证")
}

func (uc *AgentUseCase) createSSHClient(host *Host, credential *Credential) (*sshclient.Client, error) {
	return uc.createSSHClientContext(context.Background(), host, credential)
}

func (uc *AgentUseCase) createSSHClientContext(ctx context.Context, host *Host, credential *Credential) (*sshclient.Client, error) {
	var privateKey []byte
	if credential.Type == "password" && credential.Password == "" {
		return nil, fmt.Errorf("SSH 密码为空")
	}
	if credential.Type == "key" {
		if strings.TrimSpace(credential.PrivateKey) == "" {
			return nil, fmt.Errorf("SSH 私钥为空")
		}
		privateKey = []byte(credential.PrivateKey)
	}

	return sshclient.NewClientContext(
		ctx,
		host.IP,
		host.Port,
		host.SSHUser,
		credential.Password,
		privateKey,
		credential.Passphrase,
	)
}

func (uc *AgentUseCase) syncPrometheusTarget(host *Host) error {
	if host.AgentSiteGatewayID != 0 {
		return uc.removePrometheusTarget(host.ID)
	}
	fileSDDir := strings.TrimSpace(uc.promCfg.FileSDDir)
	if !uc.promCfg.Enabled && fileSDDir == "" {
		return nil
	}

	targetIP := resolvePrometheusTargetIP(host)
	if targetIP == "" || host.AgentPort <= 0 {
		return nil
	}

	if fileSDDir == "" {
		fileSDDir = uc.promCfg.GetFileSDDir()
	}
	if err := os.MkdirAll(fileSDDir, 0o755); err != nil {
		return err
	}

	payload := []map[string]any{
		{
			"targets": []string{fmt.Sprintf("%s:%d", targetIP, host.AgentPort)},
			"labels": map[string]string{
				"job":       "opshub_agent",
				"host_id":   fmt.Sprintf("%d", host.ID),
				"host_name": host.Name,
				"os_type":   host.OSType,
			},
		},
	}

	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}

	filePath := filepath.Join(fileSDDir, fmt.Sprintf("agent-%d.json", host.ID))
	return os.WriteFile(filePath, data, 0o644)
}

func (uc *AgentUseCase) deployThroughSiteGateway(ctx context.Context, host *Host, operatorID uint) (*AgentJobVO, error) {
	if host.AgentSiteGatewayBoundAt != nil && host.AgentLastReportAt != nil &&
		host.AgentLastReportAt.After(*host.AgentSiteGatewayBoundAt) && time.Since(*host.AgentLastReportAt) < agentHeartbeatTimeout {
		return nil, errors.New("本站点 Agent 已正常上报，需要更新版本时请使用安全升级")
	}
	now := time.Now()
	job := &AssetAgentJob{HostID: host.ID, JobType: AgentJobTypeDeploy, Status: AgentJobStatusRunning, Stage: agentDeployPreflightStage,
		Message: "等待站点网关预检并安装", OperatorID: operatorID, StartedAt: &now}
	if err := uc.jobRepo.Create(ctx, job); err != nil {
		return nil, err
	}
	agent, created, err := uc.getOrCreateAgentModel(ctx, host)
	if err != nil {
		_ = uc.markJobFailed(ctx, job, "building", "初始化 Agent 记录失败", err)
		return toAgentJobVO(job), err
	}
	agent.Status, agent.InstallStage, agent.LastError = AgentStatusDeploying, agentDeployPreflightStage, ""
	agent.InstallProgress, agent.DeployedBy, agent.DeployedAt = 0, operatorID, &now
	if err := uc.saveAgentModel(ctx, agent, created); err != nil {
		_ = uc.markJobFailed(ctx, job, "building", "保存 Agent 记录失败", err)
		return toAgentJobVO(job), err
	}
	_, taskErr := uc.runSiteTask(ctx, host, agentgateway.ActionInstall, "")
	agent, err = uc.agentRepo.GetByHostID(ctx, host.ID)
	if err == nil && agent.LastReportAt != nil && !agent.LastReportAt.Before(now) {
		_ = uc.markJobSuccess(ctx, job, "running", "Agent 已通过站点网关上报")
		return toAgentJobVO(job), nil
	}
	if taskErr != nil {
		_ = uc.markJobFailed(ctx, job, agentDeployPreflightStage, "站点网关部署失败", taskErr)
		if err == nil && agent.Status == AgentStatusDeploying {
			agent.Status, agent.LastError = AgentStatusError, taskErr.Error()
			_ = uc.agentRepo.Update(ctx, agent)
		}
		return toAgentJobVO(job), taskErr
	}
	return toAgentJobVO(job), nil
}

func resolvePrometheusTargetIP(host *Host) string {
	if host == nil {
		return ""
	}

	publicIP := normalizeReportedIP(host.PrimaryPublicIP)
	privateIP := normalizeReportedIP(host.PrimaryPrivateIP)
	hostIP := normalizeReportedIP(host.IP)

	// Cloud hosts are often only reachable from Prometheus via their public address.
	if strings.EqualFold(strings.TrimSpace(host.Type), "cloud") {
		if isPublicReportedIP(publicIP) {
			return publicIP
		}
		if isPublicReportedIP(hostIP) {
			return hostIP
		}
		if privateIP != "" {
			return privateIP
		}
		return hostIP
	}

	if privateIP != "" {
		return privateIP
	}
	if hostIP != "" {
		return hostIP
	}
	return publicIP
}

func (uc *AgentUseCase) removePrometheusTarget(hostID uint) error {
	return removePrometheusTargetFile(uc.promCfg, hostID)
}

func removePrometheusTargetFile(promCfg conf.PrometheusConfig, hostID uint) error {
	fileSDDir := strings.TrimSpace(promCfg.FileSDDir)
	if fileSDDir == "" {
		fileSDDir = promCfg.GetFileSDDir()
	}
	if fileSDDir == "" {
		return nil
	}

	filePath := filepath.Join(fileSDDir, fmt.Sprintf("agent-%d.json", hostID))
	err := os.Remove(filePath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (uc *AgentUseCase) markLatestJobSuccess(ctx context.Context, hostID uint, message string) error {
	job, err := uc.jobRepo.GetLatestByHostID(ctx, hostID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if job.Status != AgentJobStatusRunning {
		return nil
	}
	switch job.JobType {
	case AgentJobTypeDeploy, AgentJobTypeReinstall, AgentJobTypeRestart:
	default:
		return nil
	}
	return uc.markJobSuccess(ctx, job, "running", message)
}

// reconcileStaleAgentLifecycle persists lifecycle timeouts before an endpoint
// reads Agent state. Keeping this in one shared step prevents list and
// governance endpoints from returning different snapshots for the same Agent.
func (uc *AgentUseCase) reconcileStaleAgentLifecycle(ctx context.Context, now time.Time) error {
	if err := uc.markStaleRunningAgentJobs(ctx, now); err != nil {
		return err
	}
	return uc.markStaleUnconfirmedAgents(ctx, now)
}

func (uc *AgentUseCase) markStaleRunningAgentJobs(ctx context.Context, now time.Time) error {
	if uc == nil || uc.jobRepo == nil {
		return nil
	}

	cutoff := now.Add(-agentLifecycleRunningTimeout)
	jobs, err := uc.jobRepo.ListRunningOlderThan(ctx, cutoff, agentLifecycleTimeoutLimit)
	if err != nil {
		return err
	}

	timeoutErr := errors.New("Agent 部署任务超时，请检查 SSH/WinRM 凭据、远程安装脚本执行结果和 Agent 上报连通性")
	for _, job := range jobs {
		if job == nil || job.Status != AgentJobStatusRunning {
			continue
		}
		if err := uc.markJobFailed(ctx, job, "timeout", "Agent 部署任务超时", timeoutErr); err != nil {
			return err
		}
		if err := uc.markAgentFailedForLatestTimedOutJob(ctx, job, timeoutErr); err != nil {
			return err
		}
	}
	return nil
}

func (uc *AgentUseCase) markStaleUnconfirmedAgents(ctx context.Context, now time.Time) error {
	if uc == nil || uc.agentRepo == nil {
		return nil
	}

	cutoff := now.Add(-agentLifecycleRunningTimeout)
	agents, err := uc.agentRepo.ListUnconfirmedOlderThan(ctx, cutoff, agentLifecycleTimeoutLimit)
	if err != nil {
		return err
	}

	timeoutErr := errors.New("Agent 安装命令已完成，但超过等待时间仍未完成首次上报，请检查 Agent 服务、监听端口和网络连通性")
	for _, agentModel := range agents {
		if agentModel == nil || agentModel.DeployedAt == nil {
			continue
		}
		if hasAgentActivitySince(agentModel, *agentModel.DeployedAt) {
			continue
		}
		if err := uc.markLatestActivationJobFailed(ctx, agentModel.HostID, timeoutErr); err != nil {
			return err
		}

		agentModel.Status = AgentStatusError
		agentModel.InstallStage = "timeout"
		agentModel.LastError = timeoutErr.Error()
		if err := uc.agentRepo.Update(ctx, agentModel); err != nil {
			return err
		}
	}
	return nil
}

func (uc *AgentUseCase) markLatestActivationJobFailed(ctx context.Context, hostID uint, timeoutErr error) error {
	if uc == nil || uc.jobRepo == nil {
		return nil
	}

	job, err := uc.jobRepo.GetLatestByHostID(ctx, hostID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if job == nil {
		return nil
	}
	if job.Status == AgentJobStatusRunning {
		return nil
	}
	if job.Status == AgentJobStatusFailed {
		return nil
	}
	if job.JobType != AgentJobTypeDeploy && job.JobType != AgentJobTypeReinstall {
		return nil
	}
	return uc.markJobFailed(ctx, job, "timeout", "Agent 首次上报超时", timeoutErr)
}

func (uc *AgentUseCase) markAgentFailedForLatestTimedOutJob(ctx context.Context, job *AssetAgentJob, timeoutErr error) error {
	if uc == nil || uc.agentRepo == nil || uc.jobRepo == nil || job == nil {
		return nil
	}

	latest, err := uc.jobRepo.GetLatestByHostID(ctx, job.HostID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if latest == nil || latest.ID != job.ID {
		return nil
	}

	agentModel, err := uc.agentRepo.GetByHostID(ctx, job.HostID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if !isInProgressAgentStatus(agentModel.Status) {
		return nil
	}

	agentModel.Status = AgentStatusError
	agentModel.InstallStage = "timeout"
	agentModel.LastError = timeoutErr.Error()
	return uc.agentRepo.Update(ctx, agentModel)
}

func (uc *AgentUseCase) markJobRunning(ctx context.Context, job *AssetAgentJob, progress int, stage, message string) error {
	job.Status = AgentJobStatusRunning
	job.Progress = progress
	job.Stage = stage
	job.Message = message
	job.Error = ""
	return uc.jobRepo.Update(ctx, job)
}

func (uc *AgentUseCase) markJobSuccess(ctx context.Context, job *AssetAgentJob, stage, message string) error {
	now := time.Now()
	job.Status = AgentJobStatusSuccess
	job.Progress = 100
	job.Stage = stage
	job.Message = message
	job.Error = ""
	job.FinishedAt = &now
	return uc.jobRepo.Update(ctx, job)
}

func (uc *AgentUseCase) markJobFailed(ctx context.Context, job *AssetAgentJob, stage, message string, err error) error {
	now := time.Now()
	job.Status = AgentJobStatusFailed
	job.Stage = stage
	job.Message = message
	if err != nil {
		job.Error = err.Error()
	}
	job.FinishedAt = &now
	return uc.jobRepo.Update(ctx, job)
}

func toAgentJobVO(job *AssetAgentJob) *AgentJobVO {
	vo := &AgentJobVO{
		ID:         job.ID,
		HostID:     job.HostID,
		JobType:    job.JobType,
		Status:     job.Status,
		Progress:   job.Progress,
		Stage:      job.Stage,
		Message:    job.Message,
		Error:      job.Error,
		UpdateTime: job.UpdatedAt.Format("2006-01-02 15:04:05"),
	}
	if job.StartedAt != nil {
		vo.StartedAt = job.StartedAt.Format("2006-01-02 15:04:05")
	}
	if job.FinishedAt != nil {
		vo.FinishedAt = job.FinishedAt.Format("2006-01-02 15:04:05")
	}
	return vo
}

func resolvedAgentDisplayStatus(agentModel *AssetAgent) string {
	if agentModel.Status == AgentStatusError &&
		agentModel.InstallProgress >= 100 &&
		agentModel.InstallStage == "running" &&
		agentModel.LastHeartbeatAt != nil &&
		time.Since(*agentModel.LastHeartbeatAt) <= agentHeartbeatTimeout {
		return AgentStatusRunning
	}
	if agentModel.Status == AgentStatusRunning && agentModel.LastHeartbeatAt != nil && time.Since(*agentModel.LastHeartbeatAt) > agentHeartbeatTimeout {
		return AgentStatusOffline
	}
	if agentModel.Status == AgentStatusRunning && agentModel.LastHeartbeatAt == nil {
		return AgentStatusWaiting
	}
	return agentModel.Status
}

func dedupeHostIDs(hostIDs []uint) []uint {
	seen := make(map[uint]struct{}, len(hostIDs))
	items := make([]uint, 0, len(hostIDs))
	for _, hostID := range hostIDs {
		if hostID == 0 {
			continue
		}
		if _, ok := seen[hostID]; ok {
			continue
		}
		seen[hostID] = struct{}{}
		items = append(items, hostID)
	}
	return items
}

func isAgentJobFailed(job *AgentJobVO) bool {
	return job == nil || job.Status == AgentJobStatusFailed
}

func newAgentJobFailureVO(hostID uint, jobType, message string, err error) *AgentJobVO {
	errorMessage := ""
	if err != nil {
		errorMessage = err.Error()
	}
	return &AgentJobVO{
		HostID:     hostID,
		JobType:    jobType,
		Status:     AgentJobStatusFailed,
		Progress:   0,
		Stage:      "failed",
		Message:    message,
		Error:      errorMessage,
		UpdateTime: time.Now().Format("2006-01-02 15:04:05"),
	}
}

func agentListHostIP(host *Host) string {
	if host == nil {
		return ""
	}
	return firstNonEmpty([]string{host.IP, host.PrimaryPrivateIP, host.PrimaryPublicIP})
}

func firstPositive(values ...int) int {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

func applyHostInventoryIPFallback(vo *HostInventoryVO, host *Host) {
	if vo == nil || host == nil {
		return
	}
	vo.PrivateIPs = prependUniqueReportedIP(vo.PrivateIPs, host.PrimaryPrivateIP, isPrivateReportedIP)
	vo.PublicIPs = prependUniqueReportedIP(vo.PublicIPs, host.PrimaryPublicIP, isPublicReportedIP)
}

func prependUniqueReportedIP(items []string, preferred string, validator func(string) bool) []string {
	preferred = normalizeReportedIP(preferred)
	normalized := make([]string, 0, len(items)+1)
	seen := make(map[string]struct{}, len(items)+1)

	if preferred != "" && (validator == nil || validator(preferred)) {
		seen[preferred] = struct{}{}
		normalized = append(normalized, preferred)
	}

	for _, item := range items {
		item = normalizeReportedIP(item)
		if item == "" {
			continue
		}
		if validator != nil && !validator(item) {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		normalized = append(normalized, item)
	}

	return normalized
}

func (uc *AgentUseCase) listPublicIPHistory(ctx context.Context, hostID uint) []HostPublicIPHistoryVO {
	if uc.publicIPHistoryRepo == nil {
		return []HostPublicIPHistoryVO{}
	}
	items, err := uc.publicIPHistoryRepo.ListByHostID(ctx, hostID, 10)
	if err != nil || len(items) == 0 {
		return []HostPublicIPHistoryVO{}
	}
	result := make([]HostPublicIPHistoryVO, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		result = append(result, HostPublicIPHistoryVO{
			IP:          strings.TrimSpace(item.IP),
			Source:      strings.TrimSpace(item.Source),
			FirstSeenAt: item.FirstSeenAt.Format("2006-01-02 15:04:05"),
			LastSeenAt:  item.LastSeenAt.Format("2006-01-02 15:04:05"),
			SeenCount:   item.SeenCount,
			IsCurrent:   item.IsCurrent,
		})
	}
	return result
}

func buildPublicIPHistoryFallback(host *Host) []HostPublicIPHistoryVO {
	if host == nil || !isPublicReportedIP(strings.TrimSpace(host.PrimaryPublicIP)) {
		return []HostPublicIPHistoryVO{}
	}

	observedAt := host.UpdatedAt
	for _, item := range []*time.Time{host.AgentLastReportAt, host.LastCollectAt, host.LastSeen} {
		if item != nil {
			observedAt = *item
			break
		}
	}

	timeText := observedAt.Format("2006-01-02 15:04:05")
	return []HostPublicIPHistoryVO{
		{
			IP:          strings.TrimSpace(host.PrimaryPublicIP),
			Source:      "host_snapshot",
			FirstSeenAt: timeText,
			LastSeenAt:  timeText,
			SeenCount:   1,
			IsCurrent:   true,
		},
	}
}

func renderAgentUninstallShellScript(serviceName, installPath string) string {
	return fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail

service_name=%q
agent_home=%q
binary_path="${agent_home}/opshub-agent"
config_path="${agent_home}/config.json"

if command -v systemctl >/dev/null 2>&1; then
  systemctl stop "${service_name}" >/dev/null 2>&1 || true
  systemctl disable "${service_name}" >/dev/null 2>&1 || true
  rm -f "/etc/systemd/system/${service_name}.service"
  systemctl daemon-reload >/dev/null 2>&1 || true
fi

pkill -f "${binary_path} --config ${config_path}" >/dev/null 2>&1 || true
rm -rf "${agent_home}"
echo "OpsHub Agent 已卸载"
`, defaultString(serviceName, "opshub-agent"), defaultString(installPath, "/opt/opshub-agent"))
}

func hasAgentActivitySince(agentModel *AssetAgent, startedAt time.Time) bool {
	if agentModel == nil {
		return false
	}

	for _, timestamp := range []*time.Time{agentModel.LastReportAt, agentModel.LastHeartbeatAt} {
		if timestamp != nil && !timestamp.Before(startedAt) {
			return true
		}
	}
	return false
}

func isInProgressAgentStatus(status string) bool {
	switch status {
	case AgentStatusPending, AgentStatusDeploying, AgentStatusWaiting, AgentStatusRestarting, AgentStatusUninstalling:
		return true
	default:
		return false
	}
}

func (uc *AgentUseCase) waitForAgentActivity(ctx context.Context, hostID uint, startedAt time.Time, timeout time.Duration) (*AssetAgent, bool) {
	deadline := time.Now().Add(timeout)
	for {
		agentModel, err := uc.agentRepo.GetByHostID(ctx, hostID)
		if err == nil && hasAgentActivitySince(agentModel, startedAt) {
			return agentModel, true
		}
		if time.Now().After(deadline) {
			return agentModel, false
		}
		select {
		case <-ctx.Done():
			return nil, false
		case <-time.After(2 * time.Second):
		}
	}
}
