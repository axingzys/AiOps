package asset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/inspection"
	"github.com/ydcloud-dy/opshub/internal/conf"
	"gorm.io/gorm"
)

const (
	hostInspectionRuleVersion            = "v4.5"
	hostInspectionSchemaVersion          = "v4.3"
	hostInspectionExtendedWindowMaxHosts = 10
)

type HostInspectionUseCase struct {
	authorizeManual   func(context.Context, uint, uint) bool
	monitorProvider   HostInspectionMonitorProvider
	inspectionSources map[string]inspection.Source
	brandProvider     func(context.Context) string
	repo              HostInspectionRepo
	hostRepo          HostRepo
	groupRepo         AssetGroupRepo
	inventoryRepo     AssetHostInventoryRepo
	siteGatewayRepo   AgentSiteGatewayRepo
	hostUseCase       *HostUseCase
	cfg               conf.HostInspectionConfig
	agentCfg          conf.AgentConfig
	prometheusLimiter chan struct{}
}

func (uc *HostInspectionUseCase) SetManualAuthorization(check func(context.Context, uint, uint) bool) {
	uc.authorizeManual = check
}

func (uc *HostInspectionUseCase) SetBrandProvider(fn func(context.Context) string) {
	if uc != nil {
		uc.brandProvider = fn
	}
}

func (uc *HostInspectionUseCase) SetSiteGatewayRepo(repo AgentSiteGatewayRepo) {
	if uc != nil {
		uc.siteGatewayRepo = repo
	}
}

func (uc *HostInspectionUseCase) ResolveSiteGatewayTargets(ctx context.Context, gatewayIDs []uint, includeSelf *bool) (*SiteGatewayInspectionResolution, error) {
	if uc == nil {
		return nil, errors.New("主机巡检用例未配置")
	}
	return resolveSiteGatewayInspectionTargets(ctx, uc.siteGatewayRepo, uc.hostRepo, gatewayIDs, includeGatewaySelfDefault(includeSelf), time.Now())
}

func (uc *HostInspectionUseCase) reportBrand(ctx context.Context) string {
	if uc != nil && uc.brandProvider != nil {
		if name := strings.TrimSpace(uc.brandProvider(ctx)); name != "" && !strings.EqualFold(name, "OpsHub") {
			return name
		}
	}
	return hostInspectionReportBrand
}

func NewHostInspectionUseCase(repo HostInspectionRepo, hostRepo HostRepo, groupRepo AssetGroupRepo, inventoryRepo AssetHostInventoryRepo, hostUseCase *HostUseCase, cfg conf.HostInspectionConfig, agentCfg conf.AgentConfig) *HostInspectionUseCase {
	promConcurrency := cfg.GetPrometheusQueryConcurrency()
	return &HostInspectionUseCase{
		repo:              repo,
		hostRepo:          hostRepo,
		groupRepo:         groupRepo,
		inventoryRepo:     inventoryRepo,
		hostUseCase:       hostUseCase,
		cfg:               cfg,
		agentCfg:          agentCfg,
		prometheusLimiter: make(chan struct{}, promConcurrency),
	}
}

func (uc *HostInspectionUseCase) CreateHostInspection(ctx context.Context, hostID uint, req RunHostInspectionRequest, operator HostInspectionOperator) (*HostInspectionReportListItemVO, error) {
	mode := normalizeInspectionMode(req.Mode, false)
	if key := strings.TrimSpace(req.IdempotencyKey); key != "" {
		if existing, err := uc.repo.FindReportByIdempotencyKey(ctx, operator.ID, key); err == nil && existing != nil {
			return uc.toReportListItem(existing), nil
		} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}
	if active, err := uc.repo.FindActiveReport(ctx, operator.ID, hostID, mode, time.Now().Add(-60*time.Second)); err == nil && active != nil {
		return uc.toReportListItem(active), nil
	} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return nil, fmt.Errorf("主机不存在")
	}
	snapshot, err := uc.resolveInspectionTemplate(ctx, req.TemplateID, operator.ID, req.Categories)
	if err != nil {
		return nil, err
	}
	groupName := uc.groupName(ctx, host.GroupID)
	report := uc.newReport(host, groupName, HostInspectionReportTypeManual, mode, req.MetricWindow, operator, req.IdempotencyKey, req.Remark)
	ApplyHostInspectionTemplateSnapshot(report, inspectionSnapshotForHost(snapshot, host.ID))
	if err := uc.repo.CreateReport(ctx, report); err != nil {
		return nil, err
	}
	return uc.toReportListItem(report), nil
}

func (uc *HostInspectionUseCase) CreateBatchInspection(ctx context.Context, hosts []*Host, skippedCount int, req BatchRunHostInspectionRequest, operator HostInspectionOperator) (*HostInspectionBatchVO, error) {
	return uc.createBatchInspection(ctx, 0, HostInspectionTriggerTypeManual, hosts, skippedCount, req, operator)
}

func (uc *HostInspectionUseCase) CreateScheduledBatchInspection(ctx context.Context, scheduleID uint, hosts []*Host, skippedCount int, req BatchRunHostInspectionRequest, operator HostInspectionOperator) (*HostInspectionBatchVO, error) {
	return uc.createBatchInspection(ctx, scheduleID, HostInspectionTriggerTypeSchedule, hosts, skippedCount, req, operator)
}

func (uc *HostInspectionUseCase) createBatchInspection(ctx context.Context, scheduleID uint, triggerType string, hosts []*Host, skippedCount int, req BatchRunHostInspectionRequest, operator HostInspectionOperator) (*HostInspectionBatchVO, error) {
	mode := normalizeInspectionMode(req.Mode, true)
	if mode != HostInspectionModeQuick {
		return nil, fmt.Errorf("批量巡检 V1 只支持 quick 模式")
	}
	window := normalizeInspectionWindow(req.MetricWindow, true)
	if key := strings.TrimSpace(req.IdempotencyKey); key != "" {
		if existing, err := uc.repo.FindBatchByIdempotencyKey(ctx, operator.ID, key); err == nil && existing != nil {
			return uc.GetBatch(ctx, existing.ID)
		} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}

	maxHosts := uc.cfg.GetMaxBatchHosts()
	if len(hosts) > maxHosts {
		extra := len(hosts) - maxHosts
		hosts = hosts[:maxHosts]
		skippedCount += extra
	}
	if len(hosts) == 0 {
		return nil, fmt.Errorf("没有可执行巡检的主机")
	}
	if isExtendedInspectionWindow(window) && len(hosts) > hostInspectionExtendedWindowMaxHosts {
		return nil, fmt.Errorf("批量巡检超过 %d 台时数据范围最多支持 24 小时", hostInspectionExtendedWindowMaxHosts)
	}
	concurrency := req.Concurrency
	if concurrency <= 0 {
		concurrency = uc.cfg.GetDefaultBatchConcurrency()
	}
	if maxConcurrency := uc.cfg.GetMaxBatchConcurrency(); concurrency > maxConcurrency {
		concurrency = maxConcurrency
	}

	snapshot, err := uc.resolveInspectionTemplate(ctx, req.TemplateID, operator.ID, req.Categories)
	if err != nil {
		return nil, err
	}
	window = inspectionTaskWindow(req.MetricWindow, snapshot.ReportWindow)
	if isExtendedInspectionWindow(window) && len(hosts) > hostInspectionExtendedWindowMaxHosts {
		return nil, fmt.Errorf("批量巡检超过 %d 台时数据范围最多支持 24 小时", hostInspectionExtendedWindowMaxHosts)
	}
	templateReport := &HostInspectionReport{MetricWindow: window}
	ApplyHostInspectionTemplateSnapshot(templateReport, snapshot)
	hostBindings := resolveHostSiteGatewayBindings(ctx, uc.siteGatewayRepo, hosts)
	batchName := "主机批量巡检"
	if len(req.SiteGatewayIDs) > 0 {
		siteNames := make([]string, 0, len(req.SiteGatewayIDs))
		seenNames := make(map[string]struct{}, len(req.SiteGatewayIDs))
		for _, host := range hosts {
			if host == nil {
				continue
			}
			if b, ok := hostBindings[host.ID]; ok && strings.TrimSpace(b.GatewayName) != "" {
				if _, dup := seenNames[b.GatewayName]; !dup {
					seenNames[b.GatewayName] = struct{}{}
					siteNames = append(siteNames, b.GatewayName)
				}
			}
		}
		if len(siteNames) == 0 && uc.siteGatewayRepo != nil {
			for _, gwID := range normalizeSiteGatewayIDs(req.SiteGatewayIDs) {
				if gw, gwErr := uc.siteGatewayRepo.GetGateway(ctx, gwID); gwErr == nil && gw != nil && strings.TrimSpace(gw.Name) != "" {
					if _, dup := seenNames[gw.Name]; !dup {
						seenNames[gw.Name] = struct{}{}
						siteNames = append(siteNames, gw.Name)
					}
				}
			}
		}
		batchName = formatSiteBatchTitle("站点巡检", siteNames)
	}
	batch := &HostInspectionBatch{
		TemplateID:           templateReport.TemplateID,
		TemplateVersion:      templateReport.TemplateVersion,
		TemplateNameSnapshot: templateReport.TemplateNameSnapshot,
		TemplateSnapshotHash: templateReport.TemplateSnapshotHash,
		TemplateSnapshotJSON: templateReport.TemplateSnapshotJSON,
		BatchNo:              newInspectionNo("HIB"),
		ScheduleID:           scheduleID,
		TriggerType:          triggerType,
		BatchName:            batchName,
		CollectMode:          mode,
		MetricWindow:         window,
		Status:               HostInspectionStatusPending,
		TotalHosts:           len(hosts),
		SkippedCount:         skippedCount,
		Concurrency:          concurrency,
		IdempotencyKey:       idempotencyKeyPtr(req.IdempotencyKey),
		OperatorID:           operator.ID,
		OperatorName:         operator.Username,
		Remark:               strings.TrimSpace(req.Remark),
	}

	items := make([]*HostInspectionBatchItem, 0, len(hosts))
	reports := make([]*HostInspectionReport, 0, len(hosts))
	for _, host := range hosts {
		if host == nil {
			continue
		}
		groupName := uc.groupName(ctx, host.GroupID)
		report := uc.newReport(host, groupName, HostInspectionReportTypeBatch, mode, window, operator, "", req.Remark)
		ApplyHostInspectionTemplateSnapshot(report, inspectionSnapshotForHost(snapshot, host.ID))
		report.ScheduleID = scheduleID
		report.TriggerType = triggerType
		reports = append(reports, report)
		binding := hostBindings[host.ID]
		items = append(items, &HostInspectionBatchItem{
			HostID:                  host.ID,
			HostNameSnapshot:        host.Name,
			HostIPSnapshot:          host.IP,
			SiteGatewayIDSnapshot:   binding.GatewayID,
			SiteGatewayNameSnapshot: binding.GatewayName,
			SiteGatewayRoleSnapshot: binding.Role,
			Status:                  HostInspectionStatusPending,
		})
	}
	if len(reports) == 0 {
		return nil, fmt.Errorf("没有可执行巡检的主机")
	}
	if err := uc.repo.CreateBatch(ctx, batch, items, reports); err != nil {
		return nil, err
	}
	return uc.GetBatch(ctx, batch.ID)
}

func (uc *HostInspectionUseCase) ListReports(ctx context.Context, query HostInspectionReportQuery) ([]*HostInspectionReportListItemVO, int64, error) {
	if query.GroupID > 0 && len(query.GroupIDs) == 0 && uc.groupRepo != nil {
		if groups, err := uc.groupRepo.GetAll(ctx); err == nil {
			if node := findAssetGroup(buildAssetGroupTree(groups), query.GroupID); node != nil {
				query.GroupIDs = collectAssetGroupIDs(nil, node)
			}
		}
	}
	reports, total, err := uc.repo.ListReports(ctx, query)
	if err != nil {
		return nil, 0, err
	}
	items := make([]*HostInspectionReportListItemVO, 0, len(reports))
	for _, report := range reports {
		items = append(items, uc.toReportListItem(report))
	}
	return items, total, nil
}

func (uc *HostInspectionUseCase) GetLatestReport(ctx context.Context, hostID uint) (*HostInspectionReportListItemVO, error) {
	report, err := uc.repo.GetLatestReportByHostID(ctx, hostID)
	if err != nil {
		return nil, err
	}
	return uc.toReportListItem(report), nil
}

func (uc *HostInspectionUseCase) GetReportRaw(ctx context.Context, id uint) (*HostInspectionReport, error) {
	return uc.repo.GetReportByID(ctx, id)
}

func (uc *HostInspectionUseCase) GetHostRaw(ctx context.Context, id uint) (*Host, error) {
	return uc.hostRepo.GetByID(ctx, id)
}

func (uc *HostInspectionUseCase) GetReportDetail(ctx context.Context, id uint) (*HostInspectionReportDetailVO, error) {
	report, err := uc.repo.GetReportByID(ctx, id)
	if err != nil {
		return nil, err
	}
	findings, err := uc.repo.GetFindingsByReportID(ctx, id)
	if err != nil {
		return nil, err
	}
	snapshot := decodeInspectionJSON(report.SnapshotJSON)
	resourceSummary := decodeInspectionJSON(report.ResourceSummaryJSON)
	diskSummary := decodeInspectionJSON(report.DiskSummaryJSON)
	agentSummary := decodeInspectionJSON(report.AgentSummaryJSON)
	networkSummary := decodeInspectionJSON(report.NetworkSummaryJSON)
	processSummary := decodeInspectionJSON(report.ProcessSummaryJSON)
	metricSummary := decodeInspectionJSON(report.MetricSummaryJSON)
	alertSummary := decodeInspectionJSON(encodeInspectionJSON(decodeInspectionAlerts(report.AlertSummaryJSON)))
	dataFreshness := decodeInspectionJSON(report.DataFreshnessJSON)
	templateSnapshot, snapshotErr := DecodeHostInspectionTemplateSnapshot(report.TemplateSnapshotJSON)
	checks := DecodeHostInspectionChecks(report)
	detail := &HostInspectionReportDetailVO{
		BasicInformation:     inspectionBasicInformation(report),
		ProcessSnapshot:      decodeInspectionProcessSnapshot(report.ProcessSnapshotJSON, checks),
		AlertHistory:         uc.reportAlertHistory(ctx, report),
		Checks:               checks,
		Coverage:             DecodeHostInspectionCoverage(report),
		Report:               uc.toReportListItem(report),
		Findings:             make([]*HostInspectionFindingVO, 0, len(findings)),
		Snapshot:             snapshot,
		ResourceSummary:      resourceSummary,
		DiskSummary:          diskSummary,
		AgentSummary:         agentSummary,
		NetworkSummary:       networkSummary,
		ProcessSummary:       processSummary,
		MetricSummary:        metricSummary,
		AlertSummary:         alertSummary,
		DataFreshness:        dataFreshness,
		DataSources:          buildInspectionDataSources(dataFreshness),
		ResourceItems:        buildInspectionResourceItems(resourceSummary, metricSummary, templateSnapshot.Thresholds),
		DiskItems:            normalizeInspectionList(diskSummary),
		NetworkPorts:         inspectionMapValueList(networkSummary, "listeningPorts"),
		ProcessItems:         normalizeInspectionList(processSummary),
		AgentItems:           buildInspectionAgentItems(agentSummary),
		AlertItems:           normalizeInspectionList(alertSummary),
		RiskLevelExplanation: riskLevelExplanation(report),
	}
	if detail.ProcessSnapshot != nil && detail.ProcessSnapshot.CPUPercentBasis == "host" {
		detail.ProcessItems = detail.ProcessSnapshot.Items
	}
	detail.MonitoringSummary = uc.reportMonitoringSummary(ctx, report, detail.AlertHistory)
	combinedCoverage := inspectionPeriodCoverage(detail.Checks, detail.MonitoringSummary)
	detail.Coverage = &combinedCoverage
	if snapshotErr == nil && report.TemplateSnapshotJSON != "" {
		publicSnapshot := inspectionSnapshotForHost(templateSnapshot, report.HostID)
		publicSnapshot.MonitorRules = append([]HostInspectionMonitorRule(nil), publicSnapshot.MonitorRules...)
		for i := range publicSnapshot.MonitorRules {
			publicSnapshot.MonitorRules[i].Config = nil
			publicSnapshot.MonitorRules[i].HostIDs = nil
		}
		detail.TemplateSnapshot = &publicSnapshot
	}
	for _, finding := range findings {
		evidence := decodeInspectionJSON(finding.EvidenceJSON)
		reason, impact, verify, source, collectedAt := extractFindingEvidenceFields(evidence)
		detail.Findings = append(detail.Findings, &HostInspectionFindingVO{
			ID:           finding.ID,
			Category:     finding.Category,
			CheckKey:     finding.CheckKey,
			ResourceKey:  finding.ResourceKey,
			Title:        finding.Title,
			Severity:     finding.Severity,
			Status:       finding.Status,
			ScoreDeduct:  finding.ScoreDeduct,
			CurrentValue: finding.CurrentValue,
			Threshold:    finding.Threshold,
			Evidence:     evidence,
			Suggestion:   finding.Suggestion,
			Reason:       reason,
			Impact:       impact,
			Verify:       verify,
			Source:       source,
			CollectedAt:  collectedAt,
			SortOrder:    finding.SortOrder,
		})
	}

	return detail, nil
}

func (uc *HostInspectionUseCase) GetBatchHostIDs(ctx context.Context, id uint) ([]uint, error) {
	items, err := uc.repo.GetBatchItems(ctx, id)
	if err != nil {
		return nil, err
	}
	seen := make(map[uint]struct{}, len(items))
	hostIDs := make([]uint, 0, len(items))
	for _, item := range items {
		if item.HostID == 0 {
			continue
		}
		if _, ok := seen[item.HostID]; ok {
			continue
		}
		seen[item.HostID] = struct{}{}
		hostIDs = append(hostIDs, item.HostID)
	}
	return hostIDs, nil
}

func (uc *HostInspectionUseCase) GetBatch(ctx context.Context, id uint) (*HostInspectionBatchVO, error) {
	batch, err := uc.repo.GetBatchByID(ctx, id)
	if err != nil {
		return nil, err
	}
	items, err := uc.repo.GetBatchItems(ctx, id)
	if err != nil {
		return nil, err
	}
	vo := toBatchVO(batch, items)
	uc.backfillBatchItemSiteGateways(ctx, vo)
	if snapshot, err := DecodeHostInspectionTemplateSnapshot(batch.TemplateSnapshotJSON); err == nil {
		vo.Appendices = snapshot.Appendices
	}

	reportIDs := make([]uint, 0, len(items))
	for _, item := range items {
		if item.ReportID > 0 {
			reportIDs = append(reportIDs, item.ReportID)
		}
	}
	if len(reportIDs) == 0 {
		populateInspectionBatchSummary(vo, nil)
		return vo, nil
	}
	reports, err := uc.repo.GetReportsByIDs(ctx, reportIDs)
	if err != nil {
		return nil, err
	}
	byID := make(map[uint]*HostInspectionReport, len(reports))
	for _, report := range reports {
		byID[report.ID] = report
	}
	for _, item := range vo.Items {
		if report := byID[item.ReportID]; report != nil {
			item.Coverage = DecodeHostInspectionCoverage(report)
			item.AlertHistory = uc.reportAlertHistory(ctx, report)
			item.MonitoringSummary = uc.reportMonitoringSummary(ctx, report, item.AlertHistory)
			combinedCoverage := inspectionPeriodCoverage(DecodeHostInspectionChecks(report), item.MonitoringSummary)
			item.Coverage = &combinedCoverage
			mergeMonitoringSummary(&vo.MonitoringSummary, item.MonitoringSummary)
			if item.Coverage != nil {
				addInspectionCoverage(&vo.Coverage, *item.Coverage)
			}
			mergeInspectionAlertHistory(&vo.AlertHistory, item.AlertHistory)
			item.FindingTotal = report.FindingTotal
			item.CriticalCount = report.CriticalCount
			item.HighCount = report.HighCount
			item.WarningCount = report.WarningCount
			item.DataSourceStatus = report.DataSourceStatus
			if freshness, ok := decodeInspectionJSON(report.DataFreshnessJSON).(map[string]any); ok {
				item.ConfidenceLevel, _ = freshness["confidenceLevel"].(string)
			}
		}
	}
	populateInspectionBatchSummary(vo, byID)
	vo.AlertHistory.summarize()
	return vo, nil
}

func (uc *HostInspectionUseCase) ListBatches(ctx context.Context, query HostInspectionBatchQuery) ([]*HostInspectionBatchVO, int64, error) {
	batches, total, err := uc.repo.ListBatches(ctx, query)
	if err != nil {
		return nil, 0, err
	}
	list := make([]*HostInspectionBatchVO, 0, len(batches))
	for _, batch := range batches {
		list = append(list, toBatchVO(batch, nil))
	}
	return list, total, nil
}

func (uc *HostInspectionUseCase) ListEmailLogs(ctx context.Context, query HostInspectionEmailLogQuery) ([]*HostInspectionEmailLogVO, int64, error) {
	if uc == nil || uc.repo == nil {
		return nil, 0, errors.New("主机巡检用例未配置")
	}
	items, total, err := uc.repo.ListEmailLogs(ctx, query)
	if err != nil {
		return nil, 0, err
	}
	result := make([]*HostInspectionEmailLogVO, 0, len(items))
	for _, item := range items {
		result = append(result, hostInspectionEmailLogVO(item))
	}
	return result, total, nil
}

func (uc *HostInspectionUseCase) GetBatchRaw(ctx context.Context, id uint) (*HostInspectionBatch, error) {
	return uc.repo.GetBatchByID(ctx, id)
}

func (uc *HostInspectionUseCase) RunWorkerOnce(ctx context.Context) (bool, error) {
	if err := uc.reconcileStaleRunning(ctx); err != nil {
		return false, err
	}
	pending, err := uc.repo.GetPendingReport(ctx)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	startedAt := time.Now()
	report, claimed, err := uc.repo.ClaimReport(ctx, pending.ID, startedAt)
	if err != nil {
		return false, err
	}
	if !claimed {
		// Another worker claimed this candidate; look for the next eligible one.
		return true, nil
	}
	executionCtx, cancel := context.WithTimeout(ctx, time.Duration(uc.cfg.GetReportTimeoutSeconds())*time.Second)
	defer cancel()
	var findings []*HostInspectionFinding
	var executionErr error
	if uc.authorizeManual != nil && !uc.authorizeManual(executionCtx, report.OperatorID, report.HostID) {
		executionErr = errors.New("发起人已失去该主机的巡检权限")
	} else {
		findings, executionErr = uc.executeReport(executionCtx, report)
	}
	if executionCtx.Err() != nil {
		executionErr = executionCtx.Err()
	}
	if executionErr != nil {
		finishInspectionReportError(report, executionErr)
		findings = nil
	}
	return true, uc.finalizeReport(ctx, report, findings)
}

func finishInspectionReportError(report *HostInspectionReport, err error) {
	finishedAt := time.Now()
	report.Status = HostInspectionStatusFailed
	report.ErrorMessage = sanitizeInspectionText(err.Error())
	if errors.Is(err, context.DeadlineExceeded) {
		report.Status = HostInspectionStatusTimeout
		report.ErrorMessage = "巡检任务执行超时"
	} else if errors.Is(err, context.Canceled) {
		report.Status = HostInspectionStatusCanceled
		report.ErrorMessage = "巡检任务执行已中断"
	}
	report.GeneratedAt = nil
	report.FinishedAt = &finishedAt
	if report.StartedAt != nil {
		report.DurationMS = finishedAt.Sub(*report.StartedAt).Milliseconds()
	}
}

func (uc *HostInspectionUseCase) finalizeReport(ctx context.Context, report *HostInspectionReport, findings []*HostInspectionFinding) error {
	// A deadline or service shutdown must not cancel the terminal state write.
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if _, err = uc.repo.FinalizeReport(persistCtx, report, findings); err == nil {
			return nil
		}
		if attempt == 2 {
			break
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 100 * time.Millisecond)
		select {
		case <-persistCtx.Done():
			timer.Stop()
			return fmt.Errorf("保存巡检报告 %d 终态失败: %w", report.ID, errors.Join(err, persistCtx.Err()))
		case <-timer.C:
		}
	}
	return fmt.Errorf("保存巡检报告 %d 终态失败: %w", report.ID, err)
}

func (uc *HostInspectionUseCase) reconcileStaleRunning(ctx context.Context) error {
	timeout := time.Duration(uc.cfg.GetReportTimeoutSeconds()) * time.Second
	cutoff := time.Now().Add(-timeout)
	reports, err := uc.repo.GetRunningReportsOlderThan(ctx, cutoff, 100)
	if err != nil {
		return err
	}
	for _, report := range reports {
		finishInspectionReportError(report, context.DeadlineExceeded)
		if err := uc.finalizeReport(ctx, report, nil); err != nil {
			return err
		}
	}
	return nil
}

func (uc *HostInspectionUseCase) executeReport(ctx context.Context, report *HostInspectionReport) ([]*HostInspectionFinding, error) {
	now := time.Now()
	host, err := uc.hostRepo.GetByID(ctx, report.HostID)
	if err != nil {
		return nil, fmt.Errorf("读取巡检主机失败: %w", err)
	}

	snapshot, err := DecodeHostInspectionTemplateSnapshot(report.TemplateSnapshotJSON)
	if err != nil {
		return nil, err
	}
	if report.TemplateSnapshotJSON == "" {
		ApplyHostInspectionTemplateSnapshot(report, inspectionSnapshotForHost(snapshot, host.ID))
	}
	var liveErr error
	partial := false
	if report.CollectMode == HostInspectionModeLive && uc.hostUseCase == nil {
		partial = true
		liveErr = fmt.Errorf("实时采集服务未配置")
	}
	if report.CollectMode == HostInspectionModeLive && uc.hostUseCase != nil {
		if err := uc.hostUseCase.CollectHostInfo(ctx, host.ID); err != nil {
			partial = true
			liveErr = err
		} else if refreshed, refreshErr := uc.hostRepo.GetByID(ctx, report.HostID); refreshErr == nil {
			host = refreshed
		}
	}

	groupName := uc.groupName(ctx, host.GroupID)
	selfGateway := uc.resolveSelfGatewayForHost(ctx, host.ID)
	inventory, inventoryModel := uc.loadInventory(ctx, host)
	processScan := uc.inspectionProcesses(ctx, host, inventoryModel, report.CollectMode, snapshot, selfGateway)
	var trend *HostMetricTrendVO
	var currentTrend *HostMetricTrendVO
	var alerts []HostInspectionAlert
	for _, category := range snapshot.Categories {
		if category == "metric" {
			trend, _ = uc.loadMetricTrend(ctx, host.ID, report.MetricWindow)
			currentTrend = trend
			if report.MetricWindow != "1h" {
				currentTrend, _ = uc.loadMetricTrend(ctx, host.ID, "1h")
			}
		}
		if category == "alert" {
			alerts, _ = uc.repo.ListFiringAlerts(ctx, host.ID)
		}
	}
	snapshot = inspectionSnapshotForHost(snapshot, host.ID)
	ApplyHostInspectionTemplateSnapshot(report, snapshot)
	evaluationSnapshot := snapshot
	evaluationSnapshot.Categories = []string{}
	for _, category := range snapshot.Categories {
		if category != "alert" && (category != "process" || processScan == nil) {
			evaluationSnapshot.Categories = append(evaluationSnapshot.Categories, category)
		}
	}
	now = time.Now()
	checks, findings := evaluateHostInspectionRulesWithSelfGateway(evaluationSnapshot, host, inventory, currentTrend, nil, inventoryModel, selfGateway, now, liveErr, nil, report.CollectMode == HostInspectionModeLive)
	processChecks, processFindings, processSnapshot := evaluateInspectionProcesses(snapshot, host.ID, processScan, time.Now())
	checks = append(checks, processChecks...)
	findings = append(findings, processFindings...)
	if processSnapshot != nil {
		report.ProcessSnapshotJSON = encodeInspectionJSON(processSnapshot)
		if !processSnapshot.Complete {
			partial = true
		}
	}
	checks, findings = deduplicateInspectionChecks(snapshot, checks, findings)
	checks, findings = uc.appendInspectionMonitorChecks(ctx, snapshot, host, checks, findings)
	coverage := BuildHostInspectionCoverage(checks)
	report.CheckResultsJSON = encodeInspectionJSON(checks)
	report.CoverageJSON = encodeInspectionJSON(coverage)
	for i, finding := range findings {
		finding.ReportID = report.ID
		finding.HostID = host.ID
		if finding.SortOrder == 0 {
			finding.SortOrder = i + 1
		}
		finding.EvidenceJSON = enrichInspectionEvidenceJSON(finding, host, inventoryModel, trend)
	}

	risk := inspectionRiskFromFindings(findings)
	if coverage.Evaluated == 0 || (coverage.Skipped > 0 && len(findings) == 0) {
		risk = "unknown"
	}
	counts := countInspectionFindings(findings)
	finishedAt := time.Now()
	generatedAt := finishedAt
	report.HostNameSnapshot = host.Name
	report.HostIPSnapshot = host.IP
	report.HostGroupIDSnapshot = host.GroupID
	report.HostGroupNameSnapshot = groupName
	report.OSTypeSnapshot = host.OSType
	report.ManagementModeSnapshot = host.ManagementMode
	report.Status = HostInspectionStatusSuccess
	if partial {
		report.Status = HostInspectionStatusPartialFailed
	}
	report.HealthScore = 0
	report.RiskLevel = risk
	report.Summary = buildInspectionSummary(risk, counts, findings)
	if coverage.Skipped > 0 || coverage.Evaluated == 0 {
		report.Summary = fmt.Sprintf("检查覆盖率 %.1f%%（%d/%d）；%d 项缺少有效数据，发现 %d 项风险。未评估项目不代表健康。", coverage.Percent, coverage.Evaluated, coverage.Applicable, coverage.Skipped, len(findings))
	}
	report.DataSourceStatus = dataSourceStatus(partial, inventoryModel, trend)
	report.FindingTotal = counts.Total
	report.CriticalCount = counts.Critical
	report.HighCount = counts.High
	report.WarningCount = counts.Warning
	report.InfoCount = counts.Info
	report.RuleVersion = hostInspectionRuleVersion
	report.SchemaVersion = hostInspectionSchemaVersion
	report.GeneratedAt = &generatedAt
	history := uc.readInspectionAlertHistory(ctx, report)
	report.CheckResultsJSON = encodeInspectionJSON(checks)
	monitoring := uc.freezeMonitoringSummary(ctx, report, history)
	if err := uc.captureInspectionSources(ctx, report, &history, &monitoring); err != nil {
		return nil, err
	}
	monitoring.normalizeCoverage(report)
	report.AlertHistoryJSON = encodeInspectionJSON(history)
	report.MonitoringSummaryJSON = encodeInspectionJSON(monitoring)
	coverage = inspectionPeriodCoverage(checks, monitoring)
	report.CoverageJSON = encodeInspectionJSON(coverage)

	report.FinishedAt = &finishedAt
	if report.StartedAt != nil {
		report.DurationMS = finishedAt.Sub(*report.StartedAt).Milliseconds()
	}
	uc.fillReportSummaries(report, host, groupName, inventory, trend, alerts, inventoryModel, partial)
	applySelfGatewayReportSummary(report, selfGateway)
	if processSnapshot != nil {
		report.ProcessSummaryJSON = encodeInspectionJSON(processSnapshot.Items)
	}
	applyInspectionCoverageConfidence(report, snapshot, checks, coverage)
	report.Summary = reportCoverageSummary(&coverage) + "；" + reportHistorySummary(history)
	report.ErrorMessage = ""
	return findings, nil
}

func (uc *HostInspectionUseCase) newReport(host *Host, groupName, reportType, mode, window string, operator HostInspectionOperator, idempotencyKey, remark string) *HostInspectionReport {
	return &HostInspectionReport{
		ReportNo:               newInspectionNo("HIR"),
		HostID:                 host.ID,
		HostNameSnapshot:       host.Name,
		HostIPSnapshot:         host.IP,
		HostGroupIDSnapshot:    host.GroupID,
		HostGroupNameSnapshot:  groupName,
		OSTypeSnapshot:         host.OSType,
		ManagementModeSnapshot: host.ManagementMode,
		ReportType:             reportType,
		TriggerType:            HostInspectionTriggerTypeManual,
		CollectMode:            mode,
		MetricWindow:           window,
		Status:                 HostInspectionStatusPending,
		HealthScore:            0,
		RiskLevel:              "",
		RuleVersion:            hostInspectionRuleVersion,
		SchemaVersion:          hostInspectionSchemaVersion,
		IdempotencyKey:         idempotencyKeyPtr(idempotencyKey),
		OperatorID:             operator.ID,
		OperatorName:           operator.Username,
		Remark:                 strings.TrimSpace(remark),
	}
}

func (uc *HostInspectionUseCase) groupName(ctx context.Context, groupID uint) string {
	if groupID == 0 || uc.groupRepo == nil {
		return ""
	}
	group, err := uc.groupRepo.GetByID(ctx, groupID)
	if err != nil || group == nil {
		return ""
	}
	return group.Name
}

func (uc *HostInspectionUseCase) loadInventory(ctx context.Context, host *Host) (*HostInventoryVO, *AssetHostInventory) {
	vo := &HostInventoryVO{HostID: host.ID}
	item, err := uc.inventoryRepo.GetByHostID(ctx, host.ID)
	if err == nil && item != nil {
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
		applyHostInventoryIPFallback(vo, host)
		return vo, item
	}
	applyHostInventoryIPFallback(vo, host)
	return vo, nil
}

func (uc *HostInspectionUseCase) loadMetricTrend(ctx context.Context, hostID uint, window string) (*HostMetricTrendVO, *HostInspectionFinding) {
	if uc.hostUseCase == nil {
		return nil, newFinding(hostID, "metric", "prometheus_skipped", "Prometheus 指标未启用", HostInspectionSeverityInfo, HostInspectionFindingStatusSkipped, 0, "", "", nil, "启用 Prometheus 后可展示趋势巡检结果", 80)
	}
	select {
	case uc.prometheusLimiter <- struct{}{}:
		defer func() { <-uc.prometheusLimiter }()
	case <-ctx.Done():
		return nil, newFinding(hostID, "metric", "prometheus_skipped", "Prometheus 查询取消", HostInspectionSeverityInfo, HostInspectionFindingStatusSkipped, 0, ctx.Err().Error(), "", nil, "", 80)
	}
	trend, err := uc.hostUseCase.GetMetricTrend(ctx, hostID, window)
	if err != nil {
		return nil, newFinding(hostID, "metric", "prometheus_skipped", "Prometheus 查询失败", HostInspectionSeverityInfo, HostInspectionFindingStatusSkipped, 0, err.Error(), "", map[string]any{"error": err.Error()}, "检查 Prometheus 服务和 Agent 指标上报", 80)
	}
	if !trendHasAnyData(trend) {
		return trend, newFinding(hostID, "metric", "prometheus_no_data", "Prometheus 暂无可用数据", HostInspectionSeverityInfo, HostInspectionFindingStatusSkipped, 0, "", "", map[string]any{"window": window}, "等待 Agent 指标上报或检查 Prometheus target", 81)
	}
	return trend, nil
}

func (uc *HostInspectionUseCase) resolveSelfGatewayForHost(ctx context.Context, hostID uint) *AgentSiteGateway {
	if uc == nil || uc.siteGatewayRepo == nil || hostID == 0 {
		return nil
	}
	rows, err := uc.siteGatewayRepo.ListSelfGateways(ctx, []uint{hostID})
	if err != nil {
		return nil
	}
	for i := range rows {
		if rows[i].SelfHostID != nil && *rows[i].SelfHostID == hostID {
			gw := rows[i]
			return &gw
		}
	}
	return nil
}

func (uc *HostInspectionUseCase) fillReportSummaries(report *HostInspectionReport, host *Host, groupName string, inventory *HostInventoryVO, trend *HostMetricTrendVO, alerts []HostInspectionAlert, inventoryModel *AssetHostInventory, partial bool) {
	report.ResourceSummaryJSON = encodeInspectionJSON(map[string]any{
		"cpuCores":    host.CPUCores,
		"cpuUsage":    roundInspection(host.CPUUsage),
		"memoryTotal": host.MemoryTotal,
		"memoryUsed":  host.MemoryUsed,
		"memoryUsage": roundInspection(host.MemoryUsage),
		"diskTotal":   host.DiskTotal,
		"diskUsed":    host.DiskUsed,
		"diskUsage":   roundInspection(host.DiskUsage),
		"uptime":      host.Uptime,
	})
	report.DiskSummaryJSON = encodeInspectionJSON(inventory.Disks)
	report.AgentSummaryJSON = encodeInspectionJSON(map[string]any{
		"agentId":              host.AgentID,
		"agentVersion":         host.AgentVersion,
		"agentLastHeartbeatAt": formatTimePtr(host.AgentLastHeartbeatAt),
		"agentLastReportAt":    formatTimePtr(host.AgentLastReportAt),
		"agentLastError":       sanitizeInspectionText(host.AgentLastError),
		"inventoryCollectedAt": inventory.CollectedAt,
	})
	report.NetworkSummaryJSON = encodeInspectionJSON(map[string]any{
		"privateIps":     inventory.PrivateIPs,
		"publicIps":      inventory.PublicIPs,
		"interfaces":     inventory.Interfaces,
		"listeningPorts": inventory.ListeningPorts,
	})
	processes := make([]map[string]any, 0, len(inventory.TopProcesses))
	for _, process := range inventory.TopProcesses {
		processes = append(processes, map[string]any{
			"pid":            process.PID,
			"name":           process.Name,
			"displayName":    process.DisplayName,
			"command":        sanitizeInspectionText(process.Command),
			"cpuPercent":     process.CPUPercent,
			"memoryPercent":  process.MemoryPercent,
			"readBytesRate":  process.ReadBytesRate,
			"writeBytesRate": process.WriteBytesRate,
			"readOpsRate":    process.ReadOpsRate,
			"writeOpsRate":   process.WriteOpsRate,
		})
	}
	report.ProcessSummaryJSON = encodeInspectionJSON(processes)
	report.MetricSummaryJSON = encodeInspectionJSON(metricSummary(trend))
	report.AlertSummaryJSON = encodeInspectionJSON(alerts)
	report.DataFreshnessJSON = encodeInspectionJSON(buildDataFreshness(host, inventoryModel, trend, alerts, partial))
	report.SnapshotJSON = encodeInspectionJSON(map[string]any{
		"host": map[string]any{
			"hostname":       host.Hostname,
			"cpuModel":       inspectionCPUModel(host),
			"id":             host.ID,
			"name":           host.Name,
			"ip":             host.IP,
			"groupName":      groupName,
			"osType":         host.OSType,
			"os":             host.OS,
			"kernel":         host.Kernel,
			"arch":           host.Arch,
			"managementMode": host.ManagementMode,
			"collectStatus":  host.CollectStatus,
			"collectError":   sanitizeInspectionText(host.CollectError),
			"lastCollectAt":  formatTimePtr(host.LastCollectAt),
		},
		"inventoryCollectedAt": inventory.CollectedAt,
		"metricWindow":         report.MetricWindow,
	})
}

func applySelfGatewayReportSummary(report *HostInspectionReport, selfGateway *AgentSiteGateway) {
	if report == nil || selfGateway == nil {
		return
	}
	summary, _ := decodeInspectionJSON(report.AgentSummaryJSON).(map[string]any)
	if summary == nil {
		summary = map[string]any{}
	}
	summary["collectionMode"] = "site_gateway_self"
	summary["siteGatewayId"] = selfGateway.ID
	summary["siteGatewayName"] = selfGateway.Name
	summary["siteGatewayEnabled"] = selfGateway.Enabled
	summary["siteGatewayLastSeenAt"] = formatTimePtr(selfGateway.LastSeenAt)
	summary["siteGatewaySelfReportAt"] = formatTimePtr(selfGateway.SelfReportAt)
	report.AgentSummaryJSON = encodeInspectionJSON(summary)
}

type inspectionFindingCounts struct {
	Total    int
	Critical int
	High     int
	Warning  int
	Info     int
}

func countInspectionFindings(findings []*HostInspectionFinding) inspectionFindingCounts {
	var counts inspectionFindingCounts
	for _, finding := range findings {
		if finding == nil {
			continue
		}
		counts.Total++
		switch finding.Severity {
		case HostInspectionSeverityCritical:
			counts.Critical++
		case HostInspectionSeverityHigh:
			counts.High++
		case HostInspectionSeverityWarning:
			counts.Warning++
		default:
			counts.Info++
		}
	}
	return counts
}

func inspectionRiskFromFindings(findings []*HostInspectionFinding) string {
	risk := HostInspectionRiskLow
	for _, finding := range findings {
		if finding == nil || finding.Status != HostInspectionFindingStatusFailed {
			continue
		}
		candidate := HostInspectionRiskLow
		switch finding.Severity {
		case HostInspectionSeverityCritical:
			candidate = HostInspectionRiskCritical
		case HostInspectionSeverityHigh:
			candidate = HostInspectionRiskHigh
		case HostInspectionSeverityWarning:
			candidate = HostInspectionRiskMedium
		}
		if riskLevelRank(candidate) > riskLevelRank(risk) {
			risk = candidate
		}
	}
	return risk
}

func networkPortFindings(host *Host, inventory *HostInventoryVO) []*HostInspectionFinding {
	ports := map[int]string{
		22:    "SSH",
		3389:  "RDP",
		3306:  "MySQL",
		5432:  "PostgreSQL",
		6379:  "Redis",
		9200:  "Elasticsearch",
		9300:  "Elasticsearch Transport",
		27017: "MongoDB",
		15672: "RabbitMQ 管理端",
		5672:  "RabbitMQ",
		8080:  "常见 Web 管理端",
		9090:  "Prometheus",
		3000:  "Grafana / Node 应用",
	}
	dataServices := map[int]bool{6379: true, 9200: true, 9300: true, 27017: true}
	public := hostHasPublicIP(host, inventory)
	var findings []*HostInspectionFinding
	for _, port := range inventory.ListeningPorts {
		service, ok := ports[port.Port]
		if !ok {
			continue
		}
		addr := strings.TrimSpace(port.ListenAddr)
		if isLoopbackListenAddr(addr) {
			continue
		}
		severity := HostInspectionSeverityWarning
		if isUnspecifiedListenAddr(addr) && public {
			severity = HostInspectionSeverityHigh
			if dataServices[port.Port] {
				severity = HostInspectionSeverityCritical
			}
		}
		title := fmt.Sprintf("%s 敏感端口监听范围较大", service)
		findings = append(findings, newFinding(host.ID, "network", "sensitive_port_exposed", title, severity, HostInspectionFindingStatusFailed, 0, fmt.Sprintf("%s/%d %s", port.Protocol, port.Port, addr), "仅监听必要地址", port, "收敛监听地址、限制安全组或增加访问控制", 50+len(findings)))
	}
	return findings
}

func metricSummary(trend *HostMetricTrendVO) map[string]any {
	result := map[string]any{}
	if trend == nil {
		result["status"] = "skipped"
		return result
	}
	result["range"] = trend.Range
	result["start"] = trend.Start
	result["end"] = trend.End
	result["points"] = len(trend.Points)
	setMax := func(key string, value *float64) {
		if value == nil {
			return
		}
		current, ok := result[key].(float64)
		if !ok || *value > current {
			result[key] = roundInspection(*value)
		}
	}
	for _, point := range trend.Points {
		if point == nil {
			continue
		}
		setMax("cpuMax", point.CPUUsage)
		setMax("memoryMax", point.MemoryUsage)
		setMax("diskMax", point.DiskUsage)
		setMax("load1Max", point.Load1)
		setMax("networkRecvRateMax", point.NetworkRecvRate)
		setMax("networkSendRateMax", point.NetworkSendRate)
		setMax("diskReadRateMax", point.DiskReadRate)
		setMax("diskWriteRateMax", point.DiskWriteRate)
		setMax("cpuIOWaitRatioMax", point.CPUIOWaitRatio)
		setMax("diskBusyRatioMax", point.DiskBusyRatio)
		setMax("diskAwaitSecondsMax", point.DiskAwaitSeconds)
		setMax("diskReadAwaitSecondsMax", point.DiskReadAwaitSeconds)
		setMax("diskWriteAwaitSecondsMax", point.DiskWriteAwaitSeconds)
		setMax("diskIOPSMax", point.DiskIOPS)
		setMax("diskQueueDepthMax", point.DiskQueueDepth)
		if point.DiskBusyRatio == nil {
			setMax("diskBusyRatioMax", point.WindowsDiskBusy)
		}
		if point.DiskAwaitSeconds == nil {
			setMax("diskAwaitSecondsMax", windowsMaxLatencySeconds(point))
		}
		if point.DiskReadAwaitSeconds == nil && point.WindowsReadLatencyMs != nil {
			sec := *point.WindowsReadLatencyMs / 1000.0
			setMax("diskReadAwaitSecondsMax", &sec)
		}
		if point.DiskWriteAwaitSeconds == nil && point.WindowsWriteLatencyMs != nil {
			sec := *point.WindowsWriteLatencyMs / 1000.0
			setMax("diskWriteAwaitSecondsMax", &sec)
		}
		if point.DiskQueueDepth == nil {
			setMax("diskQueueDepthMax", point.WindowsDiskQueue)
		}
		setMax("diskInFlightMax", point.DiskInFlight)
		setMax("inodeUsageMax", point.InodeUsage)
		setMax("filesystemReadonlyCountMax", point.FilesystemReadonlyCount)
	}
	if len(result) <= 4 {
		result["status"] = "empty"
	} else {
		result["status"] = "ok"
	}
	return result
}

func trendHasAnyData(trend *HostMetricTrendVO) bool {
	if trend == nil {
		return false
	}
	for _, point := range trend.Points {
		if point == nil {
			continue
		}
		if point.CPUUsage != nil || point.MemoryUsage != nil || point.DiskUsage != nil || point.Load1 != nil ||
			point.DiskBusyRatio != nil || point.DiskAwaitSeconds != nil || point.InodeUsage != nil || point.FilesystemReadonlyCount != nil ||
			point.WindowsDiskBusy != nil || point.WindowsDiskQueue != nil || point.WindowsReadLatencyMs != nil || point.WindowsWriteLatencyMs != nil {
			return true
		}
	}
	return false
}

func newFinding(hostID uint, category, key, title, severity, status string, deduct int, currentValue, threshold string, evidence any, suggestion string, order int) *HostInspectionFinding {
	return &HostInspectionFinding{
		HostID:       hostID,
		Category:     category,
		CheckKey:     key,
		Title:        title,
		Severity:     severity,
		Status:       status,
		ScoreDeduct:  deduct,
		CurrentValue: sanitizeInspectionText(currentValue),
		Threshold:    threshold,
		EvidenceJSON: encodeInspectionJSON(evidence),
		Suggestion:   suggestion,
		SortOrder:    order,
	}
}

func normalizeInspectionMode(mode string, batch bool) string {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		if batch {
			return HostInspectionModeQuick
		}
		return HostInspectionModeQuick
	}
	if mode != HostInspectionModeLive {
		return HostInspectionModeQuick
	}
	return HostInspectionModeLive
}

func normalizeInspectionWindow(window string, batch bool) string {
	window = strings.ToLower(strings.TrimSpace(window))
	switch window {
	case "24h":
		return "24h"
	case "7d", "15d", "30d":
		return window
	default:
		return "1h"
	}
}

func isExtendedInspectionWindow(window string) bool {
	switch strings.ToLower(strings.TrimSpace(window)) {
	case "7d", "15d", "30d":
		return true
	default:
		return false
	}
}

func newInspectionNo(prefix string) string {
	now := time.Now()
	return fmt.Sprintf("%s%s%06d", prefix, now.Format("20060102150405"), now.Nanosecond()/1000)
}

func idempotencyKeyPtr(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

func encodeInspectionJSON(value any) string {
	if value == nil {
		return ""
	}
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return sanitizeInspectionJSON(string(data))
}

func decodeInspectionJSON(raw string) any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return raw
	}
	return value
}

func roundInspection(value float64) float64 {
	return math.Round(value*100) / 100
}

func buildInspectionSummary(risk string, counts inspectionFindingCounts, findings []*HostInspectionFinding) string {
	failed := make([]*HostInspectionFinding, 0, len(findings))
	categoryCount := make(map[string]int)
	for _, finding := range findings {
		if finding == nil || finding.Status != HostInspectionFindingStatusFailed {
			continue
		}
		failed = append(failed, finding)
		categoryCount[finding.Category]++
	}
	if len(failed) == 0 {
		return "巡检完成，未发现明显风险。"
	}
	sortFindingsForExport(failed)
	mainCategory := ""
	mainCount := 0
	for category, count := range categoryCount {
		if count > mainCount {
			mainCategory = category
			mainCount = count
		}
	}
	top := failed[0]
	return fmt.Sprintf("巡检完成，风险等级 %s。共发现 %d 个风险项，其中 Critical %d、High %d、Warning %d。主要风险集中在%s，最高优先级问题为“%s”，建议优先按报告风险项处理并重新巡检验证。",
		risk, counts.Total, counts.Critical, counts.High, counts.Warning, inspectionCategoryText(mainCategory), top.Title)
}

func dataSourceStatus(partial bool, inventory *AssetHostInventory, trend *HostMetricTrendVO) string {
	if partial {
		return "partial"
	}
	if inventory == nil && !trendHasAnyData(trend) {
		return "missing"
	}
	if inventory == nil || !trendHasAnyData(trend) {
		return "partial"
	}
	return "ok"
}

func buildDataFreshness(host *Host, inventory *AssetHostInventory, trend *HostMetricTrendVO, alerts []HostInspectionAlert, partial bool) map[string]any {
	missingSources := make([]string, 0)
	staleSources := make([]string, 0)
	score := 100
	hostStatus := "ok"
	hostMessage := "主机摘要可用"
	if host.LastCollectAt == nil {
		hostStatus = "missing"
		hostMessage = "主机尚未完成采集"
		missingSources = append(missingSources, "hostSnapshot")
		score -= 25
	} else if time.Since(*host.LastCollectAt) > 24*time.Hour {
		hostStatus = "stale"
		hostMessage = "主机摘要超过 24 小时未更新"
		staleSources = append(staleSources, "hostSnapshot")
		score -= 10
	}

	inventoryStatus := "missing"
	inventoryMessage := "Agent 库存缺失"
	inventoryTime := ""
	if inventory == nil {
		missingSources = append(missingSources, "inventory")
		score -= 25
	} else {
		inventoryStatus = "ok"
		inventoryMessage = "Agent 库存可用"
		inventoryTime = formatTimePtr(inventory.CollectedAt)
		if inventory.CollectedAt != nil && time.Since(*inventory.CollectedAt) > 24*time.Hour {
			inventoryStatus = "stale"
			inventoryMessage = "Agent 库存超过 24 小时未更新"
			staleSources = append(staleSources, "inventory")
			score -= 10
		}
	}

	prometheusStatus := "skipped"
	prometheusMessage := "Prometheus 指标未参与本次报告"
	if trendHasAnyData(trend) {
		prometheusStatus = "ok"
		prometheusMessage = "Prometheus 指标可用"
	} else {
		missingSources = append(missingSources, "prometheus")
		score -= 20
	}
	if partial {
		score -= 15
	}
	if score < 0 {
		score = 0
	}
	confidence := "high"
	switch {
	case score <= 0:
		confidence = "unknown"
	case score < 60:
		confidence = "low"
	case score < 85:
		confidence = "medium"
	}
	message := "数据完整，报告可信度高"
	if confidence == "medium" {
		message = "部分数据源不可用或过期，报告基于可用数据生成"
	} else if confidence == "low" {
		message = "数据不完整，建议执行实时巡检"
	} else if confidence == "unknown" {
		message = "无有效数据，无法生成高可信报告"
	}

	result := map[string]any{
		"confidenceLevel": confidence,
		"confidenceScore": score,
		"missingSources":  missingSources,
		"staleSources":    staleSources,
		"message":         message,
		"hostSnapshot": map[string]any{
			"status":  hostStatus,
			"time":    formatTimePtr(host.LastCollectAt),
			"message": hostMessage,
		},
		"inventory": map[string]any{
			"status":  inventoryStatus,
			"time":    inventoryTime,
			"message": inventoryMessage,
		},
		"prometheus": map[string]any{
			"status":  prometheusStatus,
			"message": prometheusMessage,
		},
		"alerts": map[string]any{
			"status":  "ok",
			"count":   len(alerts),
			"message": fmt.Sprintf("当前关联 %d 条 firing 告警", len(alerts)),
		},
	}
	if partial {
		result["liveCollect"] = map[string]any{"status": "partial_failed", "message": "实时采集失败，报告基于可用旧数据生成"}
	}
	if trendHasAnyData(trend) {
		result["prometheus"] = map[string]any{
			"status":  "ok",
			"window":  trend.Range,
			"start":   trend.Start,
			"end":     trend.End,
			"message": prometheusMessage,
		}
	}
	return result
}

func enrichInspectionEvidenceJSON(finding *HostInspectionFinding, host *Host, inventory *AssetHostInventory, trend *HostMetricTrendVO) string {
	if finding == nil {
		return ""
	}
	value := decodeInspectionJSON(finding.EvidenceJSON)
	evidence := map[string]any{}
	if raw, ok := value.(map[string]any); ok {
		for k, v := range raw {
			evidence[k] = v
		}
	} else if value != nil {
		evidence["raw"] = value
	}
	source, reason, impact, verify := findingEvidenceDefaults(finding)
	setEvidenceStringIfMissing(evidence, "source", source)
	setEvidenceStringIfMissing(evidence, "reason", reason)
	setEvidenceStringIfMissing(evidence, "impact", impact)
	setEvidenceStringIfMissing(evidence, "verify", verify)
	setEvidenceStringIfMissing(evidence, "collectedAt", findingEvidenceCollectedAt(source, host, inventory, trend))
	if shouldAttachTopIOEvidence(finding) {
		setEvidenceValueIfMissing(evidence, "topIoProcesses", topIOProcessEvidenceFromInventory(inventory, defaultTopIOProcessLimit))
	}
	return encodeInspectionJSON(evidence)
}

func setEvidenceStringIfMissing(evidence map[string]any, key, value string) {
	if strings.TrimSpace(value) == "" {
		return
	}
	if current, ok := evidence[key]; ok && strings.TrimSpace(fmt.Sprint(current)) != "" {
		return
	}
	evidence[key] = value
}

func setEvidenceValueIfMissing(evidence map[string]any, key string, value any) {
	if value == nil {
		return
	}
	if current, ok := evidence[key]; ok && current != nil {
		return
	}
	evidence[key] = value
}

func shouldAttachTopIOEvidence(finding *HostInspectionFinding) bool {
	if finding == nil {
		return false
	}
	switch finding.CheckKey {
	case "disk_io_pressure", "disk_io_await", "metric_disk_io_pressure", "metric_disk_io_await":
		return true
	default:
		return false
	}
}

func topIOProcessEvidenceFromInventory(inventory *AssetHostInventory, limit int) []map[string]any {
	if inventory == nil || limit <= 0 {
		return nil
	}
	var processes []AgentProcessInfo
	decodeJSON(inventory.TopProcessesJSON, &processes)
	topIO := deriveTopIOProcesses(processes, limit)
	if len(topIO) == 0 {
		return nil
	}
	items := make([]map[string]any, 0, len(topIO))
	for _, process := range topIO {
		items = append(items, map[string]any{
			"pid":            process.PID,
			"name":           process.Name,
			"displayName":    process.DisplayName,
			"command":        sanitizeInspectionText(process.Command),
			"readBytesRate":  roundInspection(process.ReadBytesRate),
			"writeBytesRate": roundInspection(process.WriteBytesRate),
			"readOpsRate":    roundInspection(process.ReadOpsRate),
			"writeOpsRate":   roundInspection(process.WriteOpsRate),
		})
	}
	return items
}

func findingEvidenceDefaults(finding *HostInspectionFinding) (string, string, string, string) {
	source := findingSource(finding)
	reason := findingReason(finding)
	impact := findingImpact(finding)
	verify := findingVerify(finding)
	return source, reason, impact, verify
}

func findingSource(finding *HostInspectionFinding) string {
	switch finding.CheckKey {
	case "collect_channel_missing":
		return "hosts.management_mode"
	case "collect_offline", "collect_not_configured":
		return "hosts.collect_status"
	case "collect_never", "collect_stale":
		return "hosts.last_collect_at"
	case "cpu_usage":
		return "hosts.cpu_usage"
	case "memory_usage":
		return "hosts.memory_usage"
	case "disk_usage":
		return "hosts.disk_usage"
	case "mount_usage_high", "mount_usage_warning":
		return "inventory.disks_json"
	case "agent_missing":
		return "hosts.agent_id"
	case "agent_heartbeat_stale":
		return "hosts.agent_last_heartbeat_at"
	case "agent_report_stale":
		return "hosts.agent_last_report_at"
	case "inventory_missing":
		return "asset_host_inventory"
	case "sensitive_port_exposed":
		return "inventory.listening_ports_json"
	case "top_process_high_usage":
		return "inventory.top_processes_json"
	case "prometheus_skipped", "prometheus_no_data", "metric_cpu_peak", "metric_memory_peak", "metric_disk_peak",
		"metric_disk_io_pressure", "metric_disk_io_await", "metric_inode_usage", "metric_filesystem_readonly":
		return "prometheus.host_metrics"
	case "active_alert", "alert_query_skipped":
		return "alert_incidents"
	default:
		if finding.Category != "" {
			return finding.Category
		}
		return "host_inspection"
	}
}

func findingReason(finding *HostInspectionFinding) string {
	if finding.Status == HostInspectionFindingStatusSkipped {
		return fmt.Sprintf("%s，相关数据源不可用或没有数据。", finding.Title)
	}
	if strings.TrimSpace(finding.CurrentValue) != "" && strings.TrimSpace(finding.Threshold) != "" {
		return fmt.Sprintf("%s：当前值为 %s，期望值为 %s。", finding.Title, finding.CurrentValue, finding.Threshold)
	}
	if strings.TrimSpace(finding.CurrentValue) != "" {
		return fmt.Sprintf("%s：当前值为 %s。", finding.Title, finding.CurrentValue)
	}
	return finding.Title
}

func findingImpact(finding *HostInspectionFinding) string {
	switch finding.Category {
	case "connectivity":
		return "采集链路异常会降低报告可信度，并可能导致无法及时发现主机真实风险。"
	case "resource":
		return "资源使用率过高可能导致业务响应变慢、任务排队或进程异常。"
	case "disk":
		return "磁盘空间不足可能导致日志、数据库或业务文件写入失败。"
	case "agent":
		return "Agent 异常会影响库存、指标和巡检数据的时效性。"
	case "network":
		return "监听范围过大可能扩大服务暴露面，增加被扫描、爆破或误访问风险。"
	case "process":
		return "异常进程资源占用可能挤占业务资源，影响主机稳定性。"
	case "metric":
		if finding.Status == HostInspectionFindingStatusSkipped {
			return "趋势指标未参与检查，报告无法反映该时间窗口内的资源峰值。"
		}
		return "指标峰值偏高说明近期存在资源压力，需要结合业务流量和进程排查。"
	case "alert":
		return "当前监控系统已有 firing 告警，说明风险正在发生或尚未恢复。"
	default:
		return "该风险可能影响主机稳定性、安全性或数据可信度。"
	}
}

func findingVerify(finding *HostInspectionFinding) string {
	switch finding.Category {
	case "connectivity":
		return "修复采集通道后重新采集或重新巡检，确认采集状态恢复正常。"
	case "resource", "disk":
		return "重新巡检，确认最近一次有效采样低于异常阈值。"
	case "process", "metric":
		return "处理负载或容量问题后重新巡检，确认当前值和窗口峰值低于阈值。"
	case "agent":
		return "修复 Agent 后确认心跳和库存上报时间更新，再重新巡检。"
	case "network":
		return "收敛监听地址或安全组后重新巡检，确认敏感端口不再暴露。"
	case "alert":
		return "处理告警后确认监控恢复，再重新巡检验证。"
	default:
		return "处理后重新巡检，确认该风险项消失。"
	}
}

func findingEvidenceCollectedAt(source string, host *Host, inventory *AssetHostInventory, trend *HostMetricTrendVO) string {
	switch {
	case strings.HasPrefix(source, "hosts."):
		if host != nil {
			return formatTimePtr(host.LastCollectAt)
		}
	case strings.HasPrefix(source, "inventory."), source == "asset_host_inventory":
		if inventory != nil {
			return formatTimePtr(inventory.CollectedAt)
		}
	case strings.HasPrefix(source, "prometheus."):
		if trend != nil {
			return trend.End
		}
	}
	return ""
}

func extractFindingEvidenceFields(evidence any) (string, string, string, string, string) {
	value, _ := evidence.(map[string]any)
	return mapString(value, "reason"),
		mapString(value, "impact"),
		mapString(value, "verify"),
		mapString(value, "source"),
		mapString(value, "collectedAt")
}

func buildInspectionDataSources(dataFreshness any) []*HostInspectionDataSourceVO {
	value, _ := dataFreshness.(map[string]any)
	defs := []struct {
		key          string
		name         string
		usedForScore bool
	}{
		{"hostSnapshot", "主机摘要", true},
		{"inventory", "Agent 库存", true},
		{"prometheus", "Prometheus 指标", true},
		{"alerts", "告警事件", true},
		{"liveCollect", "实时采集", true},
	}
	items := make([]*HostInspectionDataSourceVO, 0, len(defs))
	for _, def := range defs {
		raw, ok := value[def.key]
		if !ok && def.key == "liveCollect" {
			continue
		}
		source, _ := raw.(map[string]any)
		items = append(items, &HostInspectionDataSourceVO{
			Key:          def.key,
			Name:         def.name,
			Status:       mapString(source, "status"),
			Time:         firstNonEmptyString(mapString(source, "time"), mapString(source, "end")),
			UsedForScore: def.usedForScore,
			Message:      mapString(source, "message"),
		})
	}
	return items
}

func buildInspectionResourceItems(resourceSummary any, metricSummary any, thresholds ...HostInspectionThresholds) []*HostInspectionResourceItemVO {
	t := DefaultHostInspectionThresholds()
	if len(thresholds) > 0 {
		t = thresholds[0]
	}
	resource, _ := resourceSummary.(map[string]any)
	metric, _ := metricSummary.(map[string]any)
	return []*HostInspectionResourceItemVO{
		resourceItem("cpuUsage", "CPU 当前使用率", resource["cpuUsage"], "%", fmt.Sprintf("< %g%%", t.CPUWarning), percentStatus(floatFromAny(resource["cpuUsage"]), t.CPUWarning, t.CPUHigh)),
		resourceItem("memoryUsage", "内存当前使用率", resource["memoryUsage"], "%", fmt.Sprintf("< %g%%", t.MemoryWarning), percentStatus(floatFromAny(resource["memoryUsage"]), t.MemoryWarning, t.MemoryHigh)),
		resourceItem("diskUsage", "磁盘当前使用率", resource["diskUsage"], "%", fmt.Sprintf("< %g%%", t.DiskWarning), percentStatus(floatFromAny(resource["diskUsage"]), t.DiskWarning, t.DiskHigh)),
		resourceItem("cpuMax", "CPU 窗口峰值", metric["cpuMax"], "%", fmt.Sprintf("< %g%%", t.CPUWarning), percentStatus(floatFromAny(metric["cpuMax"]), t.CPUWarning, t.CPUHigh)),
		resourceItem("memoryMax", "内存窗口峰值", metric["memoryMax"], "%", fmt.Sprintf("< %g%%", t.MemoryWarning), percentStatus(floatFromAny(metric["memoryMax"]), t.MemoryWarning, t.MemoryHigh)),
		resourceItem("diskMax", "磁盘窗口峰值", metric["diskMax"], "%", fmt.Sprintf("< %g%%", t.DiskWarning), percentStatus(floatFromAny(metric["diskMax"]), t.DiskWarning, t.DiskHigh)),
		resourceItem("load1Max", "Load1 窗口峰值", metric["load1Max"], "", "-", valueStatus(metric["load1Max"])),
		resourceItem("networkRecvRateMax", "网络接收峰值", metric["networkRecvRateMax"], "B/s", "-", valueStatus(metric["networkRecvRateMax"])),
		resourceItem("networkSendRateMax", "网络发送峰值", metric["networkSendRateMax"], "B/s", "-", valueStatus(metric["networkSendRateMax"])),
		resourceItem("diskReadRateMax", "磁盘读取峰值", metric["diskReadRateMax"], "B/s", "-", valueStatus(metric["diskReadRateMax"])),
		resourceItem("diskWriteRateMax", "磁盘写入峰值", metric["diskWriteRateMax"], "B/s", "-", valueStatus(metric["diskWriteRateMax"])),
	}
}

func resourceItem(key, name string, value any, unit, threshold, status string) *HostInspectionResourceItemVO {
	return &HostInspectionResourceItemVO{Key: key, Name: name, Value: value, Unit: unit, Threshold: threshold, Status: status}
}

func buildInspectionAgentItems(agentSummary any) []*HostInspectionKeyValueVO {
	value, _ := agentSummary.(map[string]any)
	keys := []struct {
		key   string
		label string
	}{
		{"agentId", "Agent ID"},
		{"agentVersion", "Agent 版本"},
		{"agentLastHeartbeatAt", "最后心跳"},
		{"agentLastReportAt", "最后上报"},
		{"inventoryCollectedAt", "库存采集时间"},
		{"agentLastError", "最近错误"},
	}
	items := make([]*HostInspectionKeyValueVO, 0, len(keys))
	for _, item := range keys {
		items = append(items, &HostInspectionKeyValueVO{Key: item.key, Label: item.label, Value: value[item.key]})
	}
	return items
}

func normalizeInspectionList(value any) any {
	if value == nil {
		return []any{}
	}
	if _, ok := value.([]any); ok {
		return value
	}
	return []any{value}
}

func inspectionMapValueList(value any, key string) any {
	if data, ok := value.(map[string]any); ok {
		return normalizeInspectionList(data[key])
	}
	return []any{}
}

func percentStatus(value float64, warning float64, high float64) string {
	if value <= 0 {
		return "info"
	}
	if value >= high {
		return "danger"
	}
	if value >= warning {
		return "warning"
	}
	return "success"
}

func valueStatus(value any) string {
	if value == nil {
		return "info"
	}
	return "success"
}

func mapString(value map[string]any, key string) string {
	if value == nil {
		return ""
	}
	raw, ok := value[key]
	if !ok || raw == nil {
		return ""
	}
	return fmt.Sprint(raw)
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func floatFromAny(value any) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case uint64:
		return float64(v)
	case json.Number:
		f, _ := v.Float64()
		return f
	default:
		return 0
	}
}

func inspectionCategoryText(category string) string {
	switch category {
	case "monitor":
		return "主机监控规则"
	case "connectivity":
		return "采集连通性"
	case "resource":
		return "资源使用"
	case "disk":
		return "磁盘容量"
	case "agent":
		return "Agent 状态"
	case "network":
		return "网络端口"
	case "process":
		return "进程资源"
	case "metric":
		return "指标趋势"
	case "alert":
		return "当前告警"
	default:
		return "主机风险"
	}
}

func hostHasPublicIP(host *Host, inventory *HostInventoryVO) bool {
	if host != nil && isPublicReportedIP(host.PrimaryPublicIP) {
		return true
	}
	if inventory != nil {
		for _, ip := range inventory.PublicIPs {
			if isPublicReportedIP(ip) {
				return true
			}
		}
	}
	return false
}

func isLoopbackListenAddr(addr string) bool {
	addr = normalizeListenAddr(addr)
	return addr == "127.0.0.1" || addr == "::1" || strings.EqualFold(addr, "localhost")
}

func isUnspecifiedListenAddr(addr string) bool {
	addr = normalizeListenAddr(addr)
	return addr == "" || addr == "0.0.0.0" || addr == "::" || addr == "[::]"
}

func normalizeListenAddr(addr string) string {
	addr = strings.TrimSpace(addr)
	if strings.Contains(addr, ":") {
		host, _, err := net.SplitHostPort(addr)
		if err == nil {
			return strings.Trim(host, "[]")
		}
	}
	return strings.Trim(addr, "[]")
}

func normalizeAlertSeverity(severity string) string {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case HostInspectionSeverityCritical:
		return HostInspectionSeverityCritical
	case HostInspectionSeverityHigh:
		return HostInspectionSeverityHigh
	case "warning", "warn", "medium":
		return HostInspectionSeverityWarning
	default:
		return HostInspectionSeverityWarning
	}
}

func formatTimePtr(value *time.Time) string {
	if value == nil || value.IsZero() {
		return ""
	}
	return value.Format("2006-01-02 15:04:05")
}

func formatInspectionTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format("2006-01-02 15:04:05")
}

func (uc *HostInspectionUseCase) toReportListItem(report *HostInspectionReport) *HostInspectionReportListItemVO {
	if report == nil {
		return nil
	}
	return &HostInspectionReportListItemVO{
		TemplateID:           report.TemplateID,
		TemplateVersion:      report.TemplateVersion,
		TemplateName:         report.TemplateNameSnapshot,
		TemplateSnapshotHash: report.TemplateSnapshotHash,
		Coverage:             DecodeHostInspectionCoverage(report),
		ID:                   report.ID,
		ReportNo:             report.ReportNo,
		BatchID:              report.BatchID,
		HostID:               report.HostID,
		HostName:             report.HostNameSnapshot,
		HostIP:               report.HostIPSnapshot,
		GroupName:            report.HostGroupNameSnapshot,
		ReportType:           report.ReportType,
		CollectMode:          report.CollectMode,
		MetricWindow:         report.MetricWindow,
		Status:               report.Status,
		HealthScore:          report.HealthScore,
		RiskLevel:            report.RiskLevel,
		Summary:              inspectionReportSummary(report),
		FindingTotal:         report.FindingTotal,
		CriticalCount:        report.CriticalCount,
		HighCount:            report.HighCount,
		WarningCount:         report.WarningCount,
		InfoCount:            report.InfoCount,
		DataSourceStatus:     report.DataSourceStatus,
		OperatorName:         report.OperatorName,
		GeneratedAt:          formatTimePtr(report.GeneratedAt),
		StartedAt:            formatTimePtr(report.StartedAt),
		FinishedAt:           formatTimePtr(report.FinishedAt),
		DurationMS:           report.DurationMS,
		ErrorMessage:         report.ErrorMessage,
		RiskLevelExplanation: riskLevelExplanation(report),
		CreatedAt:            formatInspectionTime(report.CreatedAt),
	}
}

func riskLevelExplanation(report *HostInspectionReport) string {
	if report == nil {
		return ""
	}
	if report.RiskLevel == "unknown" {
		return "所选检查尚未获得完整有效数据，无法判定整体健康；缺少数据不代表通过。"
	}
	if coverage := DecodeHostInspectionCoverage(report); coverage != nil && coverage.Skipped > 0 {
		return "已发现风险来自有效证据；部分检查未评估，当前风险不代表完整健康结论。"
	}
	return "风险等级取已发现异常的最高严重程度。"
}

func toBatchVO(batch *HostInspectionBatch, items []*HostInspectionBatchItem) *HostInspectionBatchVO {
	if batch == nil {
		return nil
	}
	vo := &HostInspectionBatchVO{
		TemplateID:           batch.TemplateID,
		TemplateVersion:      batch.TemplateVersion,
		TemplateName:         batch.TemplateNameSnapshot,
		TemplateSnapshotHash: batch.TemplateSnapshotHash,
		ID:                   batch.ID,
		BatchNo:              batch.BatchNo,
		BatchName:            batch.BatchName,
		CollectMode:          batch.CollectMode,
		MetricWindow:         batch.MetricWindow,
		Status:               batch.Status,
		TotalHosts:           batch.TotalHosts,
		SuccessCount:         batch.SuccessCount,
		FailedCount:          batch.FailedCount,
		RunningCount:         batch.RunningCount,
		SkippedCount:         batch.SkippedCount,
		Concurrency:          batch.Concurrency,
		OperatorName:         batch.OperatorName,
		StartedAt:            formatTimePtr(batch.StartedAt),
		FinishedAt:           formatTimePtr(batch.FinishedAt),
		DurationMS:           batch.DurationMS,
		ErrorMessage:         batch.ErrorMessage,
		CreatedAt:            formatInspectionTime(batch.CreatedAt),
		Items:                make([]*HostInspectionBatchItemVO, 0, len(items)),
	}
	for _, item := range items {
		vo.Items = append(vo.Items, &HostInspectionBatchItemVO{
			ID:              item.ID,
			HostID:          item.HostID,
			ReportID:        item.ReportID,
			HostName:        item.HostNameSnapshot,
			HostIP:          item.HostIPSnapshot,
			SiteGatewayID:   item.SiteGatewayIDSnapshot,
			SiteGatewayName: item.SiteGatewayNameSnapshot,
			SiteGatewayRole: item.SiteGatewayRoleSnapshot,
			Status:          item.Status,
			HealthScore:     item.HealthScore,
			RiskLevel:       item.RiskLevel,
			ErrorMessage:    item.ErrorMessage,
			StartedAt:       formatTimePtr(item.StartedAt),
			FinishedAt:      formatTimePtr(item.FinishedAt),
			DurationMS:      item.DurationMS,
		})
	}
	vo.SiteGatewayNames = collectBatchSiteGatewayNames(vo.Items)
	return vo
}

func (uc *HostInspectionUseCase) backfillBatchItemSiteGateways(ctx context.Context, vo *HostInspectionBatchVO) {
	if uc == nil || vo == nil || uc.siteGatewayRepo == nil || uc.hostRepo == nil || len(vo.Items) == 0 {
		return
	}
	missing := make([]*Host, 0)
	for _, item := range vo.Items {
		if item == nil || item.HostID == 0 || strings.TrimSpace(item.SiteGatewayName) != "" {
			continue
		}
		if host, err := uc.hostRepo.GetByID(ctx, item.HostID); err == nil && host != nil {
			missing = append(missing, host)
		}
	}
	if len(missing) == 0 {
		vo.SiteGatewayNames = collectBatchSiteGatewayNames(vo.Items)
		return
	}
	bindings := resolveHostSiteGatewayBindings(ctx, uc.siteGatewayRepo, missing)
	for _, item := range vo.Items {
		if item == nil || strings.TrimSpace(item.SiteGatewayName) != "" {
			continue
		}
		if binding, ok := bindings[item.HostID]; ok {
			item.SiteGatewayID = binding.GatewayID
			item.SiteGatewayName = binding.GatewayName
			item.SiteGatewayRole = binding.Role
		}
	}
	vo.SiteGatewayNames = collectBatchSiteGatewayNames(vo.Items)
}

func sortFindingsForExport(findings []*HostInspectionFinding) {
	sort.SliceStable(findings, func(i, j int) bool {
		ri := severityRank(findings[i].Severity)
		rj := severityRank(findings[j].Severity)
		if ri != rj {
			return ri > rj
		}
		if findings[i].SortOrder != findings[j].SortOrder {
			return findings[i].SortOrder < findings[j].SortOrder
		}
		return findings[i].ID < findings[j].ID
	})
}

func severityRank(severity string) int {
	switch severity {
	case HostInspectionSeverityCritical:
		return 4
	case HostInspectionSeverityHigh:
		return 3
	case HostInspectionSeverityWarning:
		return 2
	default:
		return 1
	}
}

func parseUintList(values []string) []uint {
	result := make([]uint, 0, len(values))
	for _, value := range values {
		id, err := strconv.ParseUint(strings.TrimSpace(value), 10, 32)
		if err == nil && id > 0 {
			result = append(result, uint(id))
		}
	}
	return result
}

// Old snapshots remain immutable; their displayed summary omits retired scores.
func inspectionReportSummary(report *HostInspectionReport) string {
	if !strings.Contains(report.Summary, "健康分") && !strings.Contains(report.Summary, "评分") {
		return report.Summary
	}
	return fmt.Sprintf("巡检完成，发现 %d 项异常：严重 %d 项、高风险 %d 项、需关注 %d 项。", report.FindingTotal, report.CriticalCount, report.HighCount, report.WarningCount)
}
