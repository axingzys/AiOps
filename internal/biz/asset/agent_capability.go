package asset

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	AgentCapabilityStatusReady         = "ready"
	AgentCapabilityStatusMissing       = "missing"
	AgentCapabilityStatusUnsupported   = "unsupported"
	AgentCapabilityStatusError         = "error"
	AgentCapabilityStatusNotConfigured = "not_configured"
	AgentCapabilityStatusCollecting    = "collecting"

	AgentMonitoringOverallReady          = "ready"
	AgentMonitoringOverallDegraded       = "degraded"
	AgentMonitoringOverallActionRequired = "action_required"
)

type AgentCapabilitySiteGatewayVO struct {
	ID           uint   `json:"id"`
	Name         string `json:"name"`
	URL          string `json:"url,omitempty"`
	Version      string `json:"version,omitempty"`
	Online       bool   `json:"online"`
	Enabled      bool   `json:"enabled"`
	IsSelfHost   bool   `json:"isSelfHost,omitempty"`
	LastSeenAt   string `json:"lastSeenAt,omitempty"`
	LastReportAt string `json:"lastReportAt,omitempty"`
}

type AgentMonitoringCapabilityContext struct {
	SelfGateway          *AgentSiteGateway
	BoundGateway         *AgentSiteGateway
	MaintenancePreflight *SiteGatewayPreflightResult
	DesktopPreflight     *SiteGatewayPreflightResult
	LatestAgentVersion   string
}

type AgentMonitoringCapabilityVO struct {
	HostID               uint                            `json:"hostId"`
	OverallStatus        string                          `json:"overallStatus"`
	Summary              string                          `json:"summary"`
	CollectionMode       string                          `json:"collectionMode,omitempty"`
	PipelineMode         string                          `json:"pipelineMode,omitempty"`
	LatestAgentVersion   string                          `json:"latestAgentVersion,omitempty"`
	UpgradeAvailable     bool                            `json:"upgradeAvailable"`
	ActionableIssueCount int                             `json:"actionableIssueCount"`
	SiteGateway          *AgentCapabilitySiteGatewayVO   `json:"siteGateway,omitempty"`
	MaintenancePreflight *SiteGatewayPreflightResult     `json:"maintenancePreflight,omitempty"`
	DesktopPreflight     *SiteGatewayPreflightResult     `json:"desktopPreflight,omitempty"`
	Items                []AgentMonitoringCapabilityItem `json:"items"`
	GeneratedAt          string                          `json:"generatedAt"`
}

type AgentMonitoringCapabilityItem struct {
	Key      string         `json:"key"`
	Title    string         `json:"title"`
	Category string         `json:"category"`
	Status   string         `json:"status"`
	Severity string         `json:"severity"`
	Message  string         `json:"message"`
	Action   string         `json:"action,omitempty"`
	Evidence map[string]any `json:"evidence,omitempty"`
}

type AgentMonitoringRecommendation struct {
	Key            string         `json:"key"`
	Label          string         `json:"label"`
	Description    string         `json:"description"`
	Category       string         `json:"category"`
	Readiness      string         `json:"readiness"`
	BlockingReason string         `json:"blockingReason,omitempty"`
	Rule           map[string]any `json:"rule,omitempty"`
}

func (uc *AgentUseCase) GetMonitoringCapability(ctx context.Context, hostID uint) (*AgentMonitoringCapabilityVO, error) {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return nil, err
	}
	var agentModel *AssetAgent
	if uc.agentRepo != nil {
		agentModel, err = uc.agentRepo.GetByHostID(ctx, hostID)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			agentModel = nil
		}
	}

	inventory, err := uc.GetInventory(ctx, hostID)
	if err != nil {
		return nil, err
	}

	capCtx := AgentMonitoringCapabilityContext{
		LatestAgentVersion: agentVersionCurrent,
	}
	if gateways, gwErr := uc.selfGatewaysByHost(ctx, []uint{hostID}); gwErr == nil {
		if gw, ok := gateways[hostID]; ok {
			gwCopy := gw
			capCtx.SelfGateway = &gwCopy
		}
	}
	if capCtx.SelfGateway == nil && host.AgentSiteGatewayID != 0 && uc.siteGatewayRepo != nil {
		if gw, gwErr := uc.siteGatewayRepo.GetGateway(ctx, host.AgentSiteGatewayID); gwErr == nil {
			capCtx.BoundGateway = gw
		}
	}
	gatewayID := host.AgentSiteGatewayID
	if capCtx.SelfGateway != nil {
		gatewayID = capCtx.SelfGateway.ID
	}
	if gatewayID != 0 && uc.siteGatewayPreflightRepo != nil {
		if rows, pfErr := uc.siteGatewayPreflightRepo.ListSitePreflightsByGateway(ctx, gatewayID); pfErr == nil {
			for _, row := range rows {
				if row.HostID != hostID || (row.Status != SitePreflightStatusPassed && row.Status != SitePreflightStatusFailed) {
					continue
				}
				snapshot := &SiteGatewayPreflightResult{
					Status:    row.Status,
					Message:   row.Message,
					CheckedAt: row.CheckedAt,
				}
				switch row.Kind {
				case SitePreflightKindMaintenance:
					capCtx.MaintenancePreflight = snapshot
				case SitePreflightKindDesktop:
					capCtx.DesktopPreflight = snapshot
				}
			}
		}
	}

	var target agentPrometheusTargetHealth
	var trend *HostMetricTrendVO
	if uc.promCfg.Enabled {
		if host.AgentSiteGatewayID != 0 {
			targets, err := uc.querySiteMetricHealth(ctx)
			metric := targets[hostID]
			switch {
			case err != nil:
				target = agentPrometheusTargetHealth{Health: "down", LastError: "站点指标状态查询失败"}
			case metric.GatewayID == host.AgentSiteGatewayID && metric.Up:
				target.Health = "up"
			case metric.GatewayID == host.AgentSiteGatewayID:
				target = agentPrometheusTargetHealth{Health: "down", LastError: "站点无法抓取该 Agent 的指标"}
			default:
				target.Health = "site_waiting"
			}
		} else {
			targets, err := uc.queryAgentPrometheusTargets(ctx)
			if err != nil {
				target = agentPrometheusTargetHealth{Health: "down", LastError: err.Error()}
			} else if targets != nil {
				target = targets[hostID]
			}
		}
		if item, err := uc.loadAgentCapabilityPSITrend(ctx, hostID); err == nil {
			trend = item
		}
	}
	watches, err := uc.listAgentRuntimeWatches(ctx, hostID)
	if err != nil {
		return nil, err
	}
	return BuildAgentMonitoringCapabilityWithContext(host, agentModel, inventory, trend, target, uc.promCfg.Enabled, watches, capCtx), nil
}

func (uc *AgentUseCase) GetMonitoringRecommendations(ctx context.Context, hostID uint) ([]AgentMonitoringRecommendation, error) {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return nil, err
	}
	capability, err := uc.GetMonitoringCapability(ctx, hostID)
	if err != nil {
		return nil, err
	}
	inventory, err := uc.GetInventory(ctx, hostID)
	if err != nil {
		return nil, err
	}
	return BuildAgentMonitoringRecommendations(host, capability, inventory), nil
}

func BuildAgentMonitoringCapability(host *Host, agentModel *AssetAgent, inventory *HostInventoryVO, trend *HostMetricTrendVO, target agentPrometheusTargetHealth, prometheusEnabled bool, watches []AgentWatchConfig) *AgentMonitoringCapabilityVO {
	return BuildAgentMonitoringCapabilityWithContext(host, agentModel, inventory, trend, target, prometheusEnabled, watches, AgentMonitoringCapabilityContext{
		LatestAgentVersion: agentVersionCurrent,
	})
}

func BuildAgentMonitoringCapabilityWithContext(host *Host, agentModel *AssetAgent, inventory *HostInventoryVO, trend *HostMetricTrendVO, target agentPrometheusTargetHealth, prometheusEnabled bool, watches []AgentWatchConfig, capCtx AgentMonitoringCapabilityContext) *AgentMonitoringCapabilityVO {
	now := time.Now()
	latestVersion := strings.TrimSpace(capCtx.LatestAgentVersion)
	if latestVersion == "" {
		latestVersion = agentVersionCurrent
	}
	pipelineMode := "builtin_snapshot"
	if prometheusEnabled {
		pipelineMode = "prometheus"
	}

	result := &AgentMonitoringCapabilityVO{
		OverallStatus:        AgentMonitoringOverallReady,
		PipelineMode:         pipelineMode,
		LatestAgentVersion:   latestVersion,
		MaintenancePreflight: capCtx.MaintenancePreflight,
		DesktopPreflight:     capCtx.DesktopPreflight,
		GeneratedAt:          now.Format(time.RFC3339),
	}
	if host != nil {
		result.HostID = host.ID
	}

	result.CollectionMode = resolveHostCollectionMode(host, capCtx)
	result.SiteGateway = buildCapabilitySiteGatewayVO(capCtx, now)

	agentItem, upgradeAvailable := buildAgentRuntimeCapabilityWithContext(host, agentModel, capCtx, latestVersion, now)
	result.UpgradeAvailable = upgradeAvailable

	channelHasSample := agentItem.Status == AgentCapabilityStatusReady ||
		(inventory != nil && strings.TrimSpace(inventory.CollectedAt) != "") ||
		(host != nil && host.LastCollectAt != nil)

	items := []AgentMonitoringCapabilityItem{
		agentItem,
		buildPrometheusCapability(target, prometheusEnabled, channelHasSample),
		buildDiskPressureCapability(host, inventory, trend, prometheusEnabled),
		buildFilesystemCapability(host, inventory, trend, prometheusEnabled),
		buildPSICapability(host, trend, prometheusEnabled),
		buildSMARTCapability(host, inventory),
		buildTopIOCapability(host, inventory, prometheusEnabled),
		buildJVMCapability(inventory, watches),
	}
	result.Items = items
	result.ActionableIssueCount = countActionableCapabilityIssues(items)
	result.OverallStatus = summarizeMonitoringCapability(items)
	result.Summary = monitoringCapabilitySummary(result.OverallStatus, prometheusEnabled)
	return result
}

func resolveHostCollectionMode(host *Host, capCtx AgentMonitoringCapabilityContext) string {
	if capCtx.SelfGateway != nil {
		return "site_gateway_self"
	}
	if host == nil {
		return "unconfigured"
	}
	if strings.TrimSpace(host.AgentID) != "" {
		if host.AgentSiteGatewayID != 0 {
			return "site_gateway_agent"
		}
		return "agent_direct"
	}
	if host.AgentSiteGatewayID != 0 {
		return "site_gateway_pending"
	}
	return "unconfigured"
}

func buildCapabilitySiteGatewayVO(capCtx AgentMonitoringCapabilityContext, now time.Time) *AgentCapabilitySiteGatewayVO {
	var gw *AgentSiteGateway
	isSelf := false
	if capCtx.SelfGateway != nil {
		gw = capCtx.SelfGateway
		isSelf = true
	} else if capCtx.BoundGateway != nil {
		gw = capCtx.BoundGateway
	}
	if gw == nil {
		return nil
	}
	vo := &AgentCapabilitySiteGatewayVO{
		ID:         gw.ID,
		Name:       gw.Name,
		URL:        gw.URL,
		Version:    gw.Version,
		Online:     gw.Online(now),
		Enabled:    gw.Enabled,
		IsSelfHost: isSelf,
	}
	if gw.LastSeenAt != nil {
		vo.LastSeenAt = gw.LastSeenAt.Format(time.RFC3339)
	}
	if gw.SelfReportAt != nil {
		vo.LastReportAt = gw.SelfReportAt.Format(time.RFC3339)
	}
	return vo
}

func countActionableCapabilityIssues(items []AgentMonitoringCapabilityItem) int {
	count := 0
	for _, item := range items {
		if item.Status == AgentCapabilityStatusReady {
			continue
		}
		if item.Status == AgentCapabilityStatusError || item.Severity == "critical" || item.Severity == "warning" {
			count++
		}
	}
	return count
}

func isBuiltinSnapshotPipeline(capability *AgentMonitoringCapabilityVO) bool {
	if capability == nil {
		return false
	}
	if capability.PipelineMode == "builtin_snapshot" {
		return true
	}
	for _, item := range capability.Items {
		if item.Key == "prometheus" && item.Evidence != nil {
			if mode, ok := item.Evidence["mode"].(string); ok && mode == "builtin_snapshot" {
				return true
			}
		}
	}
	return false
}

func BuildAgentMonitoringRecommendations(host *Host, capability *AgentMonitoringCapabilityVO, inventory *HostInventoryVO) []AgentMonitoringRecommendation {
	hostID := uint(0)
	hostName := "主机"
	if capability != nil && capability.HostID > 0 {
		hostID = capability.HostID
	}
	if host != nil {
		if host.ID > 0 {
			hostID = host.ID
		}
		if strings.TrimSpace(host.Name) != "" {
			hostName = strings.TrimSpace(host.Name)
		}
	}
	statuses := capabilityStatusMap(capability)
	channelConfigured := statuses["agent"] != AgentCapabilityStatusNotConfigured
	builtinPipeline := isBuiltinSnapshotPipeline(capability)
	prometheusReady := statuses["prometheus"] == AgentCapabilityStatusReady && !builtinPipeline

	items := []AgentMonitoringRecommendation{
		nativeSnapshotRuleRecommendation("cpu_usage", "CPU 持续偏高", "5 分钟平均 CPU 使用率达到 85% 时触发告警，低于 75% 自动恢复。", "基础资源守护", hostID, channelConfigured, map[string]any{
			"name":             hostName + " CPU 持续偏高",
			"metric":           "cpu_usage",
			"threshold":        85,
			"recoverThreshold": 75,
			"datasource":       "db_snapshot",
			"windowSeconds":    300,
			"aggregation":      "avg",
			"triggerCount":     3,
			"triggerTotal":     5,
			"recoverCount":     3,
			"repeatInterval":   600,
			"alertInterval":    600,
			"noDataPolicy":     "ignore",
			"severity":         "warning",
			"enabled":          true,
			"description":      "由主机监控与守护向导生成。",
		}),
		nativeSnapshotRuleRecommendation("memory_usage", "内存使用率偏高", "5 分钟平均内存使用率达到 90% 时触发告警，低于 85% 自动恢复。", "基础资源守护", hostID, channelConfigured, map[string]any{
			"name":             hostName + " 内存使用率偏高",
			"metric":           "memory_usage",
			"threshold":        90,
			"recoverThreshold": 85,
			"datasource":       "db_snapshot",
			"windowSeconds":    300,
			"aggregation":      "avg",
			"triggerCount":     3,
			"triggerTotal":     5,
			"recoverCount":     3,
			"repeatInterval":   600,
			"alertInterval":    600,
			"noDataPolicy":     "ignore",
			"severity":         "warning",
			"enabled":          true,
			"description":      "由主机监控与守护向导生成。",
		}),
		nativeSnapshotRuleRecommendation("disk_usage", "磁盘容量不足", "主机磁盘汇总使用率达到 85% 时触发告警，低于 80% 自动恢复。", "基础资源守护", hostID, channelConfigured, map[string]any{
			"name":             hostName + " 磁盘容量不足",
			"metric":           "disk_usage",
			"threshold":        85,
			"recoverThreshold": 80,
			"datasource":       "db_snapshot",
			"windowSeconds":    300,
			"aggregation":      "avg",
			"triggerCount":     3,
			"triggerTotal":     3,
			"recoverCount":     3,
			"repeatInterval":   600,
			"alertInterval":    600,
			"noDataPolicy":     "ignore",
			"severity":         "warning",
			"enabled":          true,
			"description":      "由主机监控与守护向导生成。",
		}),
		nativeSnapshotRuleRecommendation("agent_report_stale", "采集心跳超时", "超过 180 秒未收到 Agent 或站点网关上报样本时立即触发告警。", "基础资源守护", hostID, channelConfigured, map[string]any{
			"name":             hostName + " 采集心跳超时",
			"metric":           "agent_report_stale",
			"threshold":        180,
			"recoverThreshold": 180,
			"datasource":       "db_snapshot",
			"windowSeconds":    180,
			"aggregation":      "last",
			"triggerCount":     1,
			"triggerTotal":     1,
			"recoverCount":     2,
			"repeatInterval":   600,
			"alertInterval":    600,
			"noDataPolicy":     "ignore",
			"severity":         "critical",
			"enabled":          true,
			"description":      "由主机监控与守护向导生成。",
		}),
		prometheusRuleRecommendation("disk_io_pressure", "磁盘忙且慢", "磁盘 busy 与 await 同时升高时触发，适合定位磁盘 IO 压力。", "高级磁盘 / IO", hostID, prometheusReady, map[string]any{
			"name":           hostName + " 磁盘忙且慢",
			"metric":         "disk_io_pressure",
			"threshold":      80,
			"datasource":     "prometheus",
			"dimensionKey":   "device",
			"dimensionValue": "",
			"windowSeconds":  300,
			"aggregation":    "max",
			"triggerCount":   3,
			"triggerTotal":   3,
			"recoverCount":   2,
			"repeatInterval": 300,
			"alertInterval":  300,
			"noDataPolicy":   "ignore",
			"severity":       "warning",
			"enabled":        true,
			"watchConfig":    map[string]any{"type": "disk_io", "diskType": "ssd", "awaitThresholdSeconds": 0.02},
			"description":    "由主机监控启用向导生成。",
		}),
		prometheusRuleRecommendation("inode_usage", "inode 使用率", "挂载点 inode 使用率过高时触发。", "高级磁盘 / IO", hostID, prometheusReady, map[string]any{
			"name":           hostName + " inode 使用率过高",
			"metric":         "inode_usage",
			"threshold":      85,
			"datasource":     "prometheus",
			"dimensionKey":   "mount_point",
			"dimensionValue": "",
			"windowSeconds":  300,
			"aggregation":    "max",
			"triggerCount":   3,
			"triggerTotal":   3,
			"recoverCount":   2,
			"repeatInterval": 300,
			"alertInterval":  300,
			"noDataPolicy":   "ignore",
			"severity":       "warning",
			"enabled":        true,
			"description":    "由主机监控启用向导生成。",
		}),
		prometheusRuleRecommendation("filesystem_readonly", "文件系统只读", "任意挂载点变为只读时触发。", "高级磁盘 / IO", hostID, prometheusReady, map[string]any{
			"name":           hostName + " 文件系统只读",
			"metric":         "filesystem_readonly",
			"threshold":      1,
			"datasource":     "prometheus",
			"dimensionKey":   "mount_point",
			"dimensionValue": "",
			"windowSeconds":  300,
			"aggregation":    "max",
			"triggerCount":   1,
			"triggerTotal":   1,
			"recoverCount":   1,
			"repeatInterval": 300,
			"alertInterval":  300,
			"noDataPolicy":   "ignore",
			"severity":       "critical",
			"enabled":        true,
			"description":    "由主机监控启用向导生成。",
		}),
		prometheusRuleRecommendation("smart_health", "磁盘健康状态", "SMART/NVMe 健康状态异常时触发。", "高级磁盘 / IO", hostID, prometheusReady && statuses["smart"] == AgentCapabilityStatusReady, map[string]any{
			"name":           hostName + " 磁盘健康异常",
			"metric":         "smart_health",
			"threshold":      1,
			"datasource":     "prometheus",
			"dimensionKey":   "device",
			"dimensionValue": "",
			"windowSeconds":  300,
			"aggregation":    "min",
			"triggerCount":   1,
			"triggerTotal":   1,
			"recoverCount":   1,
			"repeatInterval": 300,
			"alertInterval":  300,
			"noDataPolicy":   "ignore",
			"severity":       "critical",
			"enabled":        true,
			"description":    "由主机监控启用向导生成。",
		}),
	}
	if hasJavaProcess(inventory) && statuses["jvm"] != AgentCapabilityStatusReady {
		port := firstJavaPort(inventory)
		jvmDatasource := "agent_snapshot"
		if prometheusReady {
			jvmDatasource = "prometheus"
		}
		items = append(items, AgentMonitoringRecommendation{
			Key:         "jvm_http",
			Label:       "JVM HTTP Watch",
			Description: "检测到 Java 进程，可配置 Spring Actuator、Jolokia 或 JMX exporter HTTP endpoint。",
			Category:    "JVM",
			Readiness:   "ready",
			Rule: map[string]any{
				"hostId":         hostID,
				"hostIds":        []uint{hostID},
				"name":           hostName + " JVM Heap 使用率过高",
				"metric":         "jvm_heap_usage",
				"threshold":      85,
				"datasource":     jvmDatasource,
				"dimensionKey":   "watch_id",
				"dimensionValue": "jvm_http",
				"windowSeconds":  300,
				"aggregation":    "max",
				"triggerCount":   3,
				"triggerTotal":   3,
				"recoverCount":   2,
				"repeatInterval": 300,
				"alertInterval":  300,
				"noDataPolicy":   "ignore",
				"severity":       "warning",
				"enabled":        true,
				"watchConfig": map[string]any{
					"watchId":        "jvm_http",
					"type":           "jvm_http",
					"scheme":         "http",
					"address":        "127.0.0.1",
					"port":           port,
					"path":           "/actuator/metrics",
					"method":         "GET",
					"expectedStatus": 200,
					"timeoutSeconds": 3,
				},
				"description": "由主机监控启用向导生成。",
			},
		})
	}
	return items
}

func nativeSnapshotRuleRecommendation(key, label, description, category string, hostID uint, ready bool, rule map[string]any) AgentMonitoringRecommendation {
	rule["hostId"] = hostID
	rule["hostIds"] = []uint{hostID}
	item := AgentMonitoringRecommendation{
		Key:         key,
		Label:       label,
		Description: description,
		Category:    category,
		Readiness:   "ready",
		Rule:        rule,
	}
	if !ready {
		item.Readiness = "blocked"
		item.BlockingReason = "需先安装注册 Agent 或绑定站点网关自采集。"
	}
	return item
}

func prometheusRuleRecommendation(key, label, description, category string, hostID uint, ready bool, rule map[string]any) AgentMonitoringRecommendation {
	rule["hostId"] = hostID
	rule["hostIds"] = []uint{hostID}
	item := AgentMonitoringRecommendation{
		Key:         key,
		Label:       label,
		Description: description,
		Category:    category,
		Readiness:   "ready",
		Rule:        rule,
	}
	if !ready {
		item.Readiness = "blocked"
		item.BlockingReason = "需要先启用 Prometheus 并确认该主机指标可查询。"
	}
	return item
}

func capabilityStatusMap(capability *AgentMonitoringCapabilityVO) map[string]string {
	result := make(map[string]string)
	if capability == nil {
		return result
	}
	for _, item := range capability.Items {
		result[item.Key] = item.Status
	}
	return result
}

func hasJavaProcess(inventory *HostInventoryVO) bool {
	if inventory == nil {
		return false
	}
	for _, item := range inventory.TopProcesses {
		if isJavaProcessName(item.Name) || strings.Contains(strings.ToLower(item.Command), "java ") {
			return true
		}
	}
	for _, item := range inventory.TopIOProcesses {
		if isJavaProcessName(item.Name) || strings.Contains(strings.ToLower(item.Command), "java ") {
			return true
		}
	}
	return false
}

func firstJavaPort(inventory *HostInventoryVO) int {
	if inventory != nil {
		for _, item := range inventory.ListeningPorts {
			if item.Port > 0 && (isJavaProcessName(item.ProcessName) || strings.Contains(strings.ToLower(item.Command), "java ")) {
				return item.Port
			}
		}
	}
	return 8080
}

func isJavaProcessName(name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	return name == "java" || name == "java.exe"
}

func buildAgentRuntimeCapability(host *Host, agentModel *AssetAgent) AgentMonitoringCapabilityItem {
	item, _ := buildAgentRuntimeCapabilityWithContext(host, agentModel, AgentMonitoringCapabilityContext{LatestAgentVersion: agentVersionCurrent}, agentVersionCurrent, time.Now())
	return item
}

func buildAgentRuntimeCapabilityWithContext(host *Host, agentModel *AssetAgent, capCtx AgentMonitoringCapabilityContext, latestVersion string, now time.Time) (AgentMonitoringCapabilityItem, bool) {
	if capCtx.SelfGateway != nil {
		gw := capCtx.SelfGateway
		gwName := strings.TrimSpace(gw.Name)
		if gwName == "" {
			gwName = fmt.Sprintf("#%d", gw.ID)
		}
		item := AgentMonitoringCapabilityItem{
			Key:      "agent",
			Title:    "站点网关本机自采集",
			Category: "agent",
			Evidence: map[string]any{
				"mode":          "site_gateway_self",
				"gatewayId":     gw.ID,
				"gatewayName":   gwName,
				"gatewayOnline": gw.Online(now),
				"version":       strings.TrimSpace(gw.Version),
			},
		}
		if gw.SelfReportAt != nil {
			item.Evidence["lastReportAt"] = gw.SelfReportAt.Format(time.RFC3339)
		}
		switch {
		case !gw.Enabled:
			item.Status = AgentCapabilityStatusError
			item.Severity = "warning"
			item.Message = fmt.Sprintf("所属站点网关 %s 已停用，本机自采集已暂停。", gwName)
			item.Action = "前往站点网关管理重新启用该网关。"
		case gw.SelfReportAt == nil:
			item.Status = AgentCapabilityStatusCollecting
			item.Severity = "warning"
			item.Message = fmt.Sprintf("已绑定站点网关 %s 自采集，正在等待首次上报。", gwName)
			item.Action = "确认站点网关服务运行正常并等待下一个上报周期。"
		case now.Sub(*gw.SelfReportAt) > SiteGatewaySelfReportTimeout:
			item.Status = AgentCapabilityStatusError
			item.Severity = "critical"
			item.Message = fmt.Sprintf("站点网关 %s 本机采集上报已超时。", gwName)
			item.Action = "检查站点网关服务状态及回连平台网络。"
		default:
			item.Status = AgentCapabilityStatusReady
			item.Severity = "success"
			item.Message = fmt.Sprintf("站点网关 %s 正在稳定采集本机资源、磁盘、进程与端口。", gwName)
		}
		return item, false
	}

	item := AgentMonitoringCapabilityItem{Key: "agent", Title: "Agent 运行状态", Category: "agent", Evidence: map[string]any{}}
	version := ""
	if host != nil {
		version = strings.TrimSpace(host.AgentVersion)
	}
	if agentModel != nil && strings.TrimSpace(agentModel.Version) != "" {
		version = strings.TrimSpace(agentModel.Version)
	}
	item.Evidence["version"] = version
	if latestVersion != "" {
		item.Evidence["latestVersion"] = latestVersion
	}
	if agentModel != nil && agentModel.LastReportAt != nil {
		item.Evidence["lastReportAt"] = agentModel.LastReportAt.Format(time.RFC3339)
	}
	if capCtx.BoundGateway != nil {
		item.Evidence["gatewayId"] = capCtx.BoundGateway.ID
		item.Evidence["gatewayName"] = capCtx.BoundGateway.Name
		item.Evidence["gatewayOnline"] = capCtx.BoundGateway.Online(now)
	}

	if host == nil || strings.TrimSpace(host.AgentID) == "" {
		item.Status = AgentCapabilityStatusNotConfigured
		item.Severity = "warning"
		item.Message = "该主机尚未安装或注册 Agent。"
		item.Action = "先部署 Agent，再开启主机守护与持续监控。"
		return item, false
	}
	if agentModel == nil {
		item.Status = AgentCapabilityStatusCollecting
		item.Severity = "warning"
		item.Message = "Agent 已登记，但生命周期记录暂未就绪。"
		item.Action = "等待 Agent 首次上报，或重新部署 Agent。"
		return item, false
	}
	if agentModel.Status != AgentStatusRunning {
		item.Status = AgentCapabilityStatusError
		item.Severity = "critical"
		item.Message = "Agent 当前不处于运行状态。"
		item.Action = "查看 Agent 部署任务或重新部署 Agent。"
		return item, false
	}
	if agentModel.LastReportAt == nil {
		item.Status = AgentCapabilityStatusCollecting
		item.Severity = "warning"
		item.Message = "Agent 运行中，但还没有上报监控数据。"
		item.Action = "等待一个上报周期，或检查 Agent 日志。"
		return item, false
	}
	if now.Sub(*agentModel.LastReportAt) > agentHeartbeatTimeout {
		item.Status = AgentCapabilityStatusError
		item.Severity = "critical"
		item.Message = "Agent 上报已超时。"
		item.Action = "检查 Agent 服务、站点网关链路或后端访问地址。"
		return item, false
	}

	upgradeAvailable := version != "" && latestVersion != "" && !agentVersionAtLeast(version, latestVersion)
	if !agentVersionAtLeast(version, agentVersionMVP) {
		item.Status = AgentCapabilityStatusMissing
		item.Severity = "warning"
		item.Message = "Agent 版本较旧，部分监控与进程端口探测指标不可用。"
		item.Action = "升级 Agent 到最新版本。"
		return item, true
	}
	item.Status = AgentCapabilityStatusReady
	item.Severity = "success"
	if capCtx.BoundGateway != nil {
		gwName := strings.TrimSpace(capCtx.BoundGateway.Name)
		if gwName == "" {
			gwName = fmt.Sprintf("#%d", capCtx.BoundGateway.ID)
		}
		if capCtx.BoundGateway.Online(now) {
			item.Message = fmt.Sprintf("Agent 已在线，经由站点网关 %s 稳定上报。", gwName)
		} else {
			item.Message = fmt.Sprintf("Agent 最近上报有效，但所属站点网关 %s 当前离线。", gwName)
		}
	} else {
		item.Message = "Agent 已在线并稳定上报资源、清单与探测指标。"
	}
	return item, upgradeAvailable
}

func buildPrometheusCapability(target agentPrometheusTargetHealth, enabled bool, channelHasSample bool) AgentMonitoringCapabilityItem {
	item := AgentMonitoringCapabilityItem{Key: "prometheus", Title: "Prometheus 抓取", Category: "pipeline", Evidence: map[string]any{"enabled": enabled}}
	if !enabled {
		item.Title = "平台内置快照采集"
		item.Evidence["mode"] = "builtin_snapshot"
		if channelHasSample {
			item.Status = AgentCapabilityStatusReady
			item.Severity = "success"
			item.Message = "当前采用平台内置快照链路，持续记录资源趋势、资产清单与告警评估。"
		} else {
			item.Status = AgentCapabilityStatusCollecting
			item.Severity = "info"
			item.Message = "当前采用平台内置快照链路，等待采集通道首次上报样本。"
		}
		return item
	}
	item.Evidence["mode"] = "prometheus"
	health := strings.ToLower(strings.TrimSpace(target.Health))
	item.Evidence["health"] = health
	if target.LastError != "" {
		item.Evidence["lastError"] = target.LastError
	}
	switch health {
	case "up":
		item.Status = AgentCapabilityStatusReady
		item.Severity = "success"
		item.Message = "Prometheus 正在抓取该 Agent。"
	case "", "unknown":
		item.Status = AgentCapabilityStatusCollecting
		item.Severity = "warning"
		item.Message = "Prometheus 目标正在等待首次抓取。"
		item.Action = "等待一个抓取周期，或检查 file_sd 目标。"
	case "site_waiting":
		item.Status = AgentCapabilityStatusCollecting
		item.Severity = "warning"
		item.Message = "暂未收到有效的站点指标样本。"
		item.Action = "检查站点 Prometheus Agent、网关到 Agent 指标端口及中央指标接收。"
	default:
		item.Status = AgentCapabilityStatusError
		item.Severity = "critical"
		item.Message = "Prometheus 抓取失败。"
		item.Action = "检查 Prometheus target、网络、防火墙和 Agent /metrics。"
	}
	return item
}

func buildDiskPressureCapability(host *Host, inventory *HostInventoryVO, trend *HostMetricTrendVO, prometheusEnabled bool) AgentMonitoringCapabilityItem {
	item := AgentMonitoringCapabilityItem{Key: "disk_pressure", Title: "磁盘 IO 压力", Category: "disk", Evidence: map[string]any{}}
	if isWindowsHost(host) {
		item.Status = AgentCapabilityStatusUnsupported
		item.Severity = "info"
		item.Message = "Windows 节点当前提供磁盘分区容量监控，不采集 Linux 块设备 IO 压力。"
		return item
	}
	if len(trendDiskPressureDevices(trend)) > 0 || trendHasDiskPressure(trend) {
		item.Status = AgentCapabilityStatusReady
		item.Severity = "success"
		item.Message = "已采集磁盘 busy、await、queue 或 in-flight 指标。"
		item.Evidence["devices"] = len(trendDiskPressureDevices(trend))
		return item
	}
	if !prometheusEnabled {
		item.Title = "磁盘分区与容量快照"
		if inventoryHasDisks(inventory) {
			item.Status = AgentCapabilityStatusReady
			item.Severity = "success"
			item.Message = "已通过内置快照采集各挂载分区容量与使用率（细粒度 IO 时延属于外部 Prometheus 扩展项）。"
			item.Evidence["disks"] = len(inventory.Disks)
			return item
		}
		item.Status = AgentCapabilityStatusCollecting
		item.Severity = "info"
		item.Message = "等待采集通道首次上报磁盘分区清单。"
		return item
	}
	if inventoryHasDisks(inventory) {
		item.Status = AgentCapabilityStatusCollecting
		item.Severity = "warning"
		item.Message = "Agent 已上报磁盘清单，但 Prometheus 暂未采到磁盘压力指标。"
		item.Action = "确认 Agent 已升级、Prometheus 已启用并抓取新指标。"
		return item
	}
	item.Status = AgentCapabilityStatusMissing
	item.Severity = "warning"
	item.Message = "尚未发现磁盘压力指标。"
	item.Action = "升级 Agent 并启用 Prometheus 抓取。"
	return item
}

func buildFilesystemCapability(host *Host, inventory *HostInventoryVO, trend *HostMetricTrendVO, prometheusEnabled bool) AgentMonitoringCapabilityItem {
	item := AgentMonitoringCapabilityItem{Key: "filesystem", Title: "inode / 只读文件系统", Category: "disk"}
	if isWindowsHost(host) {
		item.Status = AgentCapabilityStatusUnsupported
		item.Severity = "info"
		item.Message = "Windows 文件系统不适用 Linux inode 计数。"
		return item
	}
	if trendHasFilesystemPressure(trend) || inventoryHasInodeData(inventory) {
		item.Status = AgentCapabilityStatusReady
		item.Severity = "success"
		item.Message = "已具备挂载点 inode 使用率和只读文件系统快照数据。"
		return item
	}
	if !prometheusEnabled {
		item.Status = AgentCapabilityStatusMissing
		item.Severity = "info"
		item.Message = "当前快照暂未包含 inode 计数，基础磁盘容量监控正常可用。"
		return item
	}
	item.Status = AgentCapabilityStatusMissing
	item.Severity = "warning"
	item.Message = "尚未发现 inode 或只读文件系统指标。"
	item.Action = "确认 Agent 已升级并已完成一次上报。"
	return item
}

func buildPSICapability(host *Host, trend *HostMetricTrendVO, prometheusEnabled bool) AgentMonitoringCapabilityItem {
	item := AgentMonitoringCapabilityItem{Key: "psi", Title: "Linux PSI IO", Category: "disk"}
	if isWindowsHost(host) {
		item.Status = AgentCapabilityStatusUnsupported
		item.Severity = "info"
		item.Message = "Windows 不支持 Linux PSI。"
		return item
	}
	if trendHasPSI(trend) {
		item.Status = AgentCapabilityStatusReady
		item.Severity = "success"
		item.Message = "已采集 /proc/pressure/io 内核阻塞压力。"
		return item
	}
	if !prometheusEnabled {
		item.Status = AgentCapabilityStatusNotConfigured
		item.Severity = "info"
		item.Message = "按需可选（内置快照模式默认不拉取内核 PSI 曲线，不影响常规负载与磁盘监控）。"
		return item
	}
	item.Status = AgentCapabilityStatusMissing
	item.Severity = "info"
	item.Message = "未采到 PSI IO，可能是内核未开启 CONFIG_PSI 或尚未上报。"
	item.Action = "按需确认宿主机 /proc/pressure/io 是否存在。"
	return item
}

func buildSMARTCapability(host *Host, inventory *HostInventoryVO) AgentMonitoringCapabilityItem {
	item := AgentMonitoringCapabilityItem{Key: "smart", Title: "SMART / NVMe 硬件健康", Category: "disk"}
	if isWindowsHost(host) {
		item.Status = AgentCapabilityStatusUnsupported
		item.Severity = "info"
		item.Message = "Windows 节点当前不采集底层 SMART/NVMe 寄存器。"
		return item
	}
	if inventory != nil && len(inventory.ConfigSummary.DiskHealth) > 0 {
		item.Status = AgentCapabilityStatusReady
		item.Severity = "success"
		item.Message = "已采集物理磁盘健康、温度和错误计数。"
		return item
	}
	item.Status = AgentCapabilityStatusMissing
	item.Severity = "info"
	item.Message = "按需可选（宿主机安装 smartctl 或 nvme-cli 后可自动补充物理盘寿命数据）。"
	return item
}

func buildTopIOCapability(host *Host, inventory *HostInventoryVO, prometheusEnabled bool) AgentMonitoringCapabilityItem {
	item := AgentMonitoringCapabilityItem{Key: "top_io", Title: "Top IO 进程快照", Category: "process"}
	if isWindowsHost(host) {
		item.Status = AgentCapabilityStatusUnsupported
		item.Severity = "info"
		item.Message = "Windows 节点通过常规进程与监听端口清单提供业务快照。"
		return item
	}
	if inventory != nil && len(inventory.TopIOProcesses) > 0 {
		item.Status = AgentCapabilityStatusReady
		item.Severity = "success"
		item.Message = "已采集活跃读写进程的 IO 速率快照。"
		return item
	}
	item.Status = AgentCapabilityStatusMissing
	item.Severity = "info"
	if !prometheusEnabled && inventory != nil && (len(inventory.TopProcesses) > 0 || len(inventory.ListeningPorts) > 0) {
		item.Message = "当前采样窗口内无显著磁盘读写波动（常规进程与监听端口快照正常）。"
		return item
	}
	item.Message = "当前采样窗口暂未发现有显著 IO 速率的进程。"
	return item
}

func buildJVMCapability(inventory *HostInventoryVO, watches []AgentWatchConfig) AgentMonitoringCapabilityItem {
	item := AgentMonitoringCapabilityItem{Key: "jvm", Title: "JVM 运行时探测", Category: "runtime"}
	if hasJVMWatch(watches) || inventoryHasJVMWatchResult(inventory) {
		if inventoryHasJVMWatchResult(inventory) {
			item.Status = AgentCapabilityStatusReady
			item.Severity = "success"
			item.Message = "已配置 JVM HTTP 探测并正常返回堆内存与 GC 指标。"
			return item
		}
		item.Status = AgentCapabilityStatusCollecting
		item.Severity = "warning"
		item.Message = "已配置 JVM HTTP 探测，等待 Agent 返回首次探测结果。"
		item.Action = "确认本机 JVM Actuator / Jolokia 端口可访问。"
		return item
	}
	item.Status = AgentCapabilityStatusNotConfigured
	item.Severity = "info"
	if hasJavaProcess(inventory) {
		item.Message = "检测到运行中的 Java 进程，可按需开启 JVM 堆内存或 HTTP 健康守护。"
	} else {
		item.Message = "按需可选（当前未检测到 Java 进程，无需配置 JVM 运行时探测）。"
	}
	return item
}

func summarizeMonitoringCapability(items []AgentMonitoringCapabilityItem) string {
	hasError := false
	hasMissing := false
	for _, item := range items {
		switch item.Status {
		case AgentCapabilityStatusError:
			hasError = true
		case AgentCapabilityStatusMissing, AgentCapabilityStatusNotConfigured, AgentCapabilityStatusCollecting:
			if item.Severity != "info" {
				hasMissing = true
			}
		}
	}
	if hasError {
		return AgentMonitoringOverallActionRequired
	}
	if hasMissing {
		return AgentMonitoringOverallDegraded
	}
	return AgentMonitoringOverallReady
}

func monitoringCapabilitySummary(status string, prometheusEnabled bool) string {
	switch status {
	case AgentMonitoringOverallReady:
		if !prometheusEnabled {
			return "采集与监控守护链路运行正常"
		}
		return "高级监控链路已就绪"
	case AgentMonitoringOverallDegraded:
		return "部分监控通道或配置正在等待数据就绪"
	default:
		return "监控采集链路存在需要处理的异常"
	}
}

func isWindowsHost(host *Host) bool {
	return host != nil && strings.EqualFold(strings.TrimSpace(host.OSType), OSTypeWindows)
}

func inventoryHasDisks(inventory *HostInventoryVO) bool {
	return inventory != nil && len(inventory.Disks) > 0
}

func inventoryHasInodeData(inventory *HostInventoryVO) bool {
	if inventory == nil {
		return false
	}
	for _, disk := range inventory.Disks {
		if disk.InodesTotal > 0 || disk.InodesUsed > 0 || disk.InodesFree > 0 || disk.InodeUsage > 0 || disk.ReadOnly {
			return true
		}
	}
	return false
}

func trendDiskPressureDevices(trend *HostMetricTrendVO) []HostDiskPressureDevicePoint {
	if trend == nil {
		return nil
	}
	return trend.DiskPressureDevices
}

func trendHasDiskPressure(trend *HostMetricTrendVO) bool {
	if trend == nil {
		return false
	}
	for _, point := range trend.Points {
		if point != nil && (point.DiskBusyRatio != nil || point.DiskAwaitSeconds != nil || point.DiskQueueDepth != nil || point.DiskInFlight != nil) {
			return true
		}
	}
	return false
}

func trendHasFilesystemPressure(trend *HostMetricTrendVO) bool {
	if trend == nil {
		return false
	}
	for _, point := range trend.Points {
		if point != nil && (point.InodeUsage != nil || point.FilesystemReadonlyCount != nil) {
			return true
		}
	}
	return false
}

func trendHasPSI(trend *HostMetricTrendVO) bool {
	if trend == nil {
		return false
	}
	for _, point := range trend.Points {
		if point != nil && (point.PressureIOSomeRatio != nil || point.PressureIOFullRatio != nil) {
			return true
		}
	}
	return false
}

func hasJVMWatch(watches []AgentWatchConfig) bool {
	for _, watch := range watches {
		if strings.EqualFold(strings.TrimSpace(watch.Type), "jvm_http") {
			return true
		}
	}
	return false
}

func inventoryHasJVMWatchResult(inventory *HostInventoryVO) bool {
	if inventory == nil {
		return false
	}
	for _, item := range inventory.WatchResults {
		if strings.EqualFold(strings.TrimSpace(item.Type), "jvm_http") {
			return true
		}
	}
	return false
}

func agentVersionAtLeast(version, minimum string) bool {
	current := parseAgentVersion(version)
	required := parseAgentVersion(minimum)
	for i := 0; i < len(required); i++ {
		if current[i] > required[i] {
			return true
		}
		if current[i] < required[i] {
			return false
		}
	}
	return true
}

func parseAgentVersion(version string) [3]int {
	version = strings.TrimSpace(version)
	if index := strings.LastIndex(version, "/"); index >= 0 {
		version = version[index+1:]
	}
	version = strings.TrimPrefix(version, "v")
	parts := strings.Split(version, ".")
	var result [3]int
	for i := 0; i < len(parts) && i < len(result); i++ {
		for _, r := range parts[i] {
			if r < '0' || r > '9' {
				break
			}
			result[i] = result[i]*10 + int(r-'0')
		}
	}
	return result
}
