package asset

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

func inspectionRetryKey(operatorID uint, kind, key string) (string, error) {
	key = strings.TrimSpace(key)
	if len(key) > 100 {
		return "", fmt.Errorf("幂等键不能超过100字节")
	}
	if key == "" {
		var entropy [24]byte
		if _, err := rand.Read(entropy[:]); err != nil {
			return "", err
		}
		key = hex.EncodeToString(entropy[:])
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("%d:%s:%s", operatorID, kind, key)))
	return hex.EncodeToString(digest[:]), nil
}

func copyInspectionReportPolicy(target, source *HostInspectionReport) error {
	snapshot, err := decodeInspectionReplaySnapshot(source.TemplateSnapshotJSON, source.TemplateSnapshotHash)
	if err != nil {
		return err
	}
	window, err := inspectionReplayWindow(source.MetricWindow, snapshot.ReportWindow)
	if err != nil {
		return err
	}
	if err := validateInspectionReplayMetadata(snapshot, source.TemplateID, source.TemplateVersion, source.TemplateNameSnapshot); err != nil {
		return err
	}
	target.MetricWindow = window
	ApplyHostInspectionTemplateSnapshot(target, snapshot)
	return nil
}

// Historical display remains permissive. A new execution must have its own
// complete frozen policy: filling missing thresholds from today's defaults
// would silently change the checks being retried.
func decodeInspectionReplaySnapshot(raw, expectedHash string) (HostInspectionTemplateSnapshot, error) {
	var snapshot HostInspectionTemplateSnapshot
	incomplete := func() (HostInspectionTemplateSnapshot, error) {
		return snapshot, fmt.Errorf("原巡检快照缺少完整执行策略，无法按原配置重试，请重新创建巡检")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil || fields == nil {
		return incomplete()
	}
	for _, key := range []string{"id", "name", "version", "ruleVersion", "categories", "thresholds", "monitorMode", "reportWindow", "monitorRuleIds"} {
		value, ok := fields[key]
		if !ok || (string(value) == "null" && key != "categories" && key != "monitorRuleIds") {
			return incomplete()
		}
	}
	var thresholds map[string]json.RawMessage
	if err := json.Unmarshal(fields["thresholds"], &thresholds); err != nil || thresholds == nil {
		return incomplete()
	}
	// Presence and validity are separate: missing values must never be filled
	// from current defaults. The normal threshold validator still applies.
	schemaJSON, _ := json.Marshal(HostInspectionThresholds{})
	var schema map[string]json.RawMessage
	_ = json.Unmarshal(schemaJSON, &schema)
	for key := range schema {
		value, ok := thresholds[key]
		if !ok || string(value) == "null" {
			return incomplete()
		}
	}
	if err := json.Unmarshal([]byte(raw), &snapshot); err != nil || snapshot.Version < 1 || strings.TrimSpace(snapshot.Name) == "" || strings.TrimSpace(snapshot.RuleVersion) == "" {
		return incomplete()
	}
	if snapshot.MonitorMode != "auto" && snapshot.MonitorMode != "selected" {
		return incomplete()
	}
	if _, err := normalizeInspectionTemplateCategories(snapshot.Categories, true); err != nil {
		return incomplete()
	}
	if err := validateInspectionThresholds(snapshot.Thresholds); err != nil {
		return incomplete()
	}
	if _, err := inspectionReplayWindow("", snapshot.ReportWindow); err != nil {
		return snapshot, err
	}
	ruleIDs := make(map[uint]bool)
	for _, rule := range snapshot.MonitorRules {
		if rule.ID == 0 || ruleIDs[rule.ID] || len(rule.Config) == 0 || !json.Valid(rule.Config) || string(rule.Config) == "null" {
			return incomplete()
		}
		ruleIDs[rule.ID] = true
	}
	if len(ruleIDs) != len(snapshot.MonitorRuleIDs) {
		return incomplete()
	}
	bindings := make(map[uint]bool)
	for _, id := range snapshot.MonitorRuleIDs {
		if !ruleIDs[id] || bindings[id] {
			return incomplete()
		}
		bindings[id] = true
	}
	if expectedHash != "" {
		digest := sha256.Sum256([]byte(raw))
		if !strings.EqualFold(expectedHash, hex.EncodeToString(digest[:])) {
			return snapshot, fmt.Errorf("原巡检快照校验不一致，无法按原配置重试")
		}
	}
	return snapshot, nil
}

func inspectionReplayWindow(requested, frozen string) (string, error) {
	window := strings.TrimSpace(requested)
	if window == "" {
		window = strings.TrimSpace(frozen)
	}
	switch window {
	case "1h", "24h", "7d", "15d", "30d":
		return window, nil
	default:
		return "", fmt.Errorf("原巡检快照的统计周期无效，无法按原配置重试")
	}
}

func validateInspectionReplayMetadata(snapshot HostInspectionTemplateSnapshot, templateID uint, version int, name string) error {
	if (templateID != 0 && templateID != snapshot.ID) || (version != 0 && version != snapshot.Version) || (name != "" && name != snapshot.Name) {
		return fmt.Errorf("原巡检模板元信息与快照不一致，无法按原配置重试")
	}
	return nil
}

func (uc *HostInspectionUseCase) RecheckIssue(ctx context.Context, issueID uint, req HostInspectionRetryRequest, operator HostInspectionOperator) (*HostInspectionReportListItemVO, error) {
	if operator.ID == 0 {
		return nil, fmt.Errorf("权限不足")
	}
	repo, err := uc.followupRepo()
	if err != nil {
		return nil, err
	}
	issue, err := repo.GetInspectionIssue(ctx, issueID)
	if err != nil {
		return nil, err
	}
	source, err := uc.repo.GetReportByID(ctx, issue.LastReportID)
	if err != nil {
		return nil, err
	}
	host, err := uc.hostRepo.GetByID(ctx, issue.HostID)
	if err != nil {
		return nil, fmt.Errorf("主机不存在或已删除")
	}
	report := uc.newReport(host, uc.groupName(ctx, host.GroupID), HostInspectionReportTypeManual, source.CollectMode, source.MetricWindow, operator, "", fmt.Sprintf("复检问题 #%d，沿用报告 %s 的巡检配置", issue.ID, source.ReportNo))
	if err := copyInspectionReportPolicy(report, source); err != nil {
		return nil, err
	}
	key, err := inspectionRetryKey(operator.ID, "issue", req.IdempotencyKey)
	if err != nil {
		return nil, err
	}
	link := &HostInspectionRetryLink{RequestKeyHash: key, IssueID: issue.ID, SourceReportID: source.ID, OperatorID: operator.ID}
	created, err := repo.CreateInspectionRecheck(ctx, issueID, report, link, operator)
	if err != nil {
		return nil, err
	}
	return uc.toReportListItem(created), nil
}

func IsHostInspectionRetryable(status string) bool {
	return status == HostInspectionStatusFailed || status == HostInspectionStatusTimeout || status == HostInspectionStatusCanceled
}

// RetryFailedBatch receives only hosts re-authorized by the service. It checks
// source membership/status again before creating a separate immutable run.
func (uc *HostInspectionUseCase) RetryFailedBatch(ctx context.Context, sourceID uint, hosts []*Host, skipped int, req HostInspectionRetryRequest, operator HostInspectionOperator) (*HostInspectionBatchVO, error) {
	source, err := uc.repo.GetBatchByID(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	if operator.ID == 0 || source.OperatorID != operator.ID {
		return nil, fmt.Errorf("权限不足")
	}
	if source.Status == HostInspectionStatusPending || source.Status == HostInspectionStatusRunning {
		return nil, fmt.Errorf("原批次仍在执行，请等待结束后重试失败项")
	}
	items, err := uc.repo.GetBatchItems(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	allowed := make(map[uint]bool)
	sourceItems := make(map[uint]*HostInspectionBatchItem, len(items))
	for _, item := range items {
		sourceItems[item.HostID] = item
		if IsHostInspectionRetryable(item.Status) {
			allowed[item.HostID] = true
		}
	}
	if len(hosts) == 0 {
		return nil, fmt.Errorf("没有可重试的失败主机")
	}
	snapshot, err := decodeInspectionReplaySnapshot(source.TemplateSnapshotJSON, source.TemplateSnapshotHash)
	if err != nil {
		return nil, err
	}
	if err := validateInspectionReplayMetadata(snapshot, source.TemplateID, source.TemplateVersion, source.TemplateNameSnapshot); err != nil {
		return nil, err
	}
	window, err := inspectionReplayWindow(source.MetricWindow, snapshot.ReportWindow)
	if err != nil {
		return nil, err
	}
	policy := &HostInspectionReport{MetricWindow: window}
	ApplyHostInspectionTemplateSnapshot(policy, snapshot)
	// Keep the original batch evidence, including compatible extension metadata.
	// Each host report below gets its own canonical, host-scoped policy.
	policy.TemplateSnapshotJSON = source.TemplateSnapshotJSON
	policy.TemplateSnapshotHash = source.TemplateSnapshotHash
	if policy.TemplateSnapshotHash == "" {
		digest := sha256.Sum256([]byte(source.TemplateSnapshotJSON))
		policy.TemplateSnapshotHash = hex.EncodeToString(digest[:])
	}
	batch := &HostInspectionBatch{BatchNo: newInspectionNo("HIB"), BatchName: source.BatchName + " · 失败重试", TriggerType: HostInspectionTriggerTypeManual, CollectMode: source.CollectMode, MetricWindow: policy.MetricWindow, Status: HostInspectionStatusPending, Concurrency: source.Concurrency, SkippedCount: skipped, OperatorID: operator.ID, OperatorName: operator.Username, Remark: fmt.Sprintf("重试批次 %s 的失败项", source.BatchNo), TemplateID: policy.TemplateID, TemplateVersion: policy.TemplateVersion, TemplateNameSnapshot: policy.TemplateNameSnapshot, TemplateSnapshotHash: policy.TemplateSnapshotHash, TemplateSnapshotJSON: policy.TemplateSnapshotJSON}
	hostBindings := resolveHostSiteGatewayBindings(ctx, uc.siteGatewayRepo, hosts)
	newItems := make([]*HostInspectionBatchItem, 0, len(hosts))
	reports := make([]*HostInspectionReport, 0, len(hosts))
	seen := make(map[uint]bool)
	for _, host := range hosts {
		if host == nil || seen[host.ID] {
			continue
		}
		if !allowed[host.ID] {
			return nil, fmt.Errorf("主机不属于原批次的失败项")
		}
		seen[host.ID] = true
		report := uc.newReport(host, uc.groupName(ctx, host.GroupID), HostInspectionReportTypeBatch, source.CollectMode, batch.MetricWindow, operator, "", batch.Remark)
		ApplyHostInspectionTemplateSnapshot(report, inspectionSnapshotForHost(snapshot, host.ID))
		reports = append(reports, report)
		newItem := &HostInspectionBatchItem{HostID: host.ID, HostNameSnapshot: host.Name, HostIPSnapshot: host.IP, Status: HostInspectionStatusPending}
		if binding, ok := hostBindings[host.ID]; ok {
			newItem.SiteGatewayIDSnapshot = binding.GatewayID
			newItem.SiteGatewayNameSnapshot = binding.GatewayName
			newItem.SiteGatewayRoleSnapshot = binding.Role
		} else if srcItem := sourceItems[host.ID]; srcItem != nil {
			newItem.SiteGatewayIDSnapshot = srcItem.SiteGatewayIDSnapshot
			newItem.SiteGatewayNameSnapshot = srcItem.SiteGatewayNameSnapshot
			newItem.SiteGatewayRoleSnapshot = srcItem.SiteGatewayRoleSnapshot
		}
		newItems = append(newItems, newItem)
	}
	if len(reports) == 0 {
		return nil, fmt.Errorf("没有可重试的失败主机")
	}
	batch.TotalHosts = len(reports)
	key, err := inspectionRetryKey(operator.ID, "batch", req.IdempotencyKey)
	if err != nil {
		return nil, err
	}
	link := &HostInspectionRetryLink{RequestKeyHash: key, SourceBatchID: source.ID, OperatorID: operator.ID}
	repo, err := uc.followupRepo()
	if err != nil {
		return nil, err
	}
	created, err := repo.CreateInspectionBatchRetry(ctx, batch, newItems, reports, link)
	if err != nil {
		return nil, err
	}
	return uc.GetBatch(ctx, created.ID)
}
