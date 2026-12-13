package database

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	overviewStatusSuccess        = "success"
	overviewStatusInfo           = "info"
	overviewStatusWarning        = "warning"
	overviewStatusDanger         = "danger"
	overviewPageSize             = 500
	overviewTodoPerCategoryLimit = 5
	overviewTodoTotalLimit       = 20

	DatabaseOverviewSectionInstances   = "instances"
	DatabaseOverviewSectionPermissions = "permissions"
	DatabaseOverviewSectionSQLRisk     = "sqlRisk"
	DatabaseOverviewSectionBackup      = "backup"
	DatabaseOverviewSectionInspection  = "inspection"
	DatabaseOverviewSectionCapacity    = "capacity"
)

type DatabaseOverviewSectionScope struct {
	Allowed            bool
	RestrictToAllowed  bool
	AllowedInstanceIDs []uint
}

type DatabaseOverviewRequest struct {
	Environment            string                                  `form:"environment"`
	RestrictToAllowed      bool                                    `form:"-" json:"-"`
	AllowedInstanceIDs     []uint                                  `form:"-" json:"-"`
	PermissionMode         string                                  `form:"-" json:"-"`
	PermissionRulesEnabled bool                                    `form:"-" json:"-"`
	PermissionModeEnforced bool                                    `form:"-" json:"-"`
	SectionScopes          map[string]DatabaseOverviewSectionScope `form:"-" json:"-"`
}

type DatabaseOverviewMetric struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Value       int64  `json:"value"`
	ValueText   string `json:"valueText,omitempty"`
	Status      string `json:"status"`
	Description string `json:"description,omitempty"`
	Link        string `json:"link,omitempty"`
}

type DatabaseOverviewTodoItem struct {
	Key          string `json:"key"`
	Severity     string `json:"severity"`
	SeverityText string `json:"severityText"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	InstanceID   uint   `json:"instanceId,omitempty"`
	InstanceName string `json:"instanceName,omitempty"`
	Link         string `json:"link,omitempty"`
}

type DatabaseOverviewVO struct {
	GeneratedAt            string                      `json:"generatedAt"`
	Environment            string                      `json:"environment"`
	PermissionMode         string                      `json:"permissionMode"`
	PermissionModeText     string                      `json:"permissionModeText"`
	PermissionRulesEnabled bool                        `json:"permissionRulesEnabled"`
	PermissionModeEnforced bool                        `json:"permissionModeEnforced"`
	SectionAccess          map[string]bool             `json:"sectionAccess"`
	Available              map[string]bool             `json:"available"`
	UnavailableReasons     map[string]string           `json:"unavailableReasons,omitempty"`
	InstanceSummary        []*DatabaseOverviewMetric   `json:"instanceSummary"`
	PermissionSummary      []*DatabaseOverviewMetric   `json:"permissionSummary"`
	SQLRiskSummary         []*DatabaseOverviewMetric   `json:"sqlRiskSummary"`
	BackupSummary          []*DatabaseOverviewMetric   `json:"backupSummary"`
	InspectionSummary      []*DatabaseOverviewMetric   `json:"inspectionSummary"`
	CapacitySummary        []*DatabaseOverviewMetric   `json:"capacitySummary"`
	TodoItems              []*DatabaseOverviewTodoItem `json:"todoItems"`
}

func (uc *UseCase) GetOverview(ctx context.Context, req *DatabaseOverviewRequest) (*DatabaseOverviewVO, error) {
	if uc == nil || uc.instanceRepo == nil {
		return nil, fmt.Errorf("数据库实例仓库未配置")
	}
	if req == nil {
		req = &DatabaseOverviewRequest{}
	}
	req.Environment = strings.TrimSpace(req.Environment)
	req.PermissionMode = normalizeOverviewPermissionMode(req.PermissionMode)

	now := time.Now()
	instances, err := uc.listOverviewInstances(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("查询数据库实例概览失败: %w", err)
	}

	sectionAccess := overviewSectionAccess(req)
	available := map[string]bool{
		DatabaseOverviewSectionInstances:   true,
		DatabaseOverviewSectionPermissions: sectionAccess[DatabaseOverviewSectionPermissions],
		DatabaseOverviewSectionSQLRisk:     sectionAccess[DatabaseOverviewSectionSQLRisk] && uc.auditRepo != nil,
		DatabaseOverviewSectionBackup:      sectionAccess[DatabaseOverviewSectionBackup] && uc.backupTaskRepo != nil && uc.backupRecordRepo != nil,
		DatabaseOverviewSectionInspection:  sectionAccess[DatabaseOverviewSectionInspection] && uc.inspectionReportRepo != nil,
		DatabaseOverviewSectionCapacity:    sectionAccess[DatabaseOverviewSectionCapacity] && uc.capacitySnapshotRepo != nil,
	}
	unavailableReasons := make(map[string]string)
	for section, ok := range available {
		if !ok && sectionAccess[section] {
			unavailableReasons[section] = "数据仓库未配置"
		}
	}

	// The environment filter is resolved against instances first. Every
	// downstream repository is then constrained to exactly those instance IDs,
	// so cross-environment records can never bleed into an overview.
	visibleInstanceIDs := overviewInstanceIDs(instances)

	var audits []*DatabaseQueryAudit
	if available[DatabaseOverviewSectionSQLRisk] {
		scopedReq := overviewScopedRequest(req, DatabaseOverviewSectionSQLRisk, visibleInstanceIDs)
		audits, err = uc.listOverviewAudits(ctx, &scopedReq, now.Add(-24*time.Hour))
		if err != nil {
			return nil, fmt.Errorf("查询 SQL 风险概览失败: %w", err)
		}
	}
	var backupTasks []*DatabaseBackupTask
	var backupRecords []*DatabaseBackupRecord
	backupInstances := []*DatabaseInstance(nil)
	if available[DatabaseOverviewSectionBackup] {
		backupInstances = overviewScopedInstances(instances, overviewSectionScope(req, DatabaseOverviewSectionBackup))
		scopedReq := overviewScopedRequest(req, DatabaseOverviewSectionBackup, visibleInstanceIDs)
		backupTasks, err = uc.listOverviewBackupTasks(ctx, &scopedReq)
		if err != nil {
			return nil, fmt.Errorf("查询备份任务概览失败: %w", err)
		}
		backupRecords, err = uc.listOverviewBackupRecords(ctx, &scopedReq, now.AddDate(0, 0, -30))
		if err != nil {
			return nil, fmt.Errorf("查询备份记录概览失败: %w", err)
		}
	}
	var inspectionReports []*DatabaseInspectionReport
	inspectionInstances := []*DatabaseInstance(nil)
	if available[DatabaseOverviewSectionInspection] {
		inspectionInstances = overviewScopedInstances(instances, overviewSectionScope(req, DatabaseOverviewSectionInspection))
		scopedReq := overviewScopedRequest(req, DatabaseOverviewSectionInspection, visibleInstanceIDs)
		inspectionReports, err = uc.listOverviewInspectionReports(ctx, &scopedReq)
		if err != nil {
			return nil, fmt.Errorf("查询巡检概览失败: %w", err)
		}
	}
	var capacityStats overviewCapacityStats
	if available[DatabaseOverviewSectionCapacity] {
		capacityInstances := overviewScopedInstances(instances, overviewSectionScope(req, DatabaseOverviewSectionCapacity))
		capacityStats, err = uc.loadOverviewCapacityStats(ctx, capacityInstances, now)
		if err != nil {
			return nil, fmt.Errorf("查询容量概览失败: %w", err)
		}
	}

	instanceStats := buildOverviewInstanceStats(instances, now)
	backupStats := buildOverviewBackupStats(backupInstances, backupTasks, backupRecords, now)
	sqlStats := buildOverviewSQLStats(audits)
	inspectionStats := buildOverviewInspectionStats(inspectionInstances, inspectionReports)

	overview := &DatabaseOverviewVO{
		GeneratedAt:            now.Format("2006-01-02 15:04:05"),
		Environment:            req.Environment,
		PermissionMode:         req.PermissionMode,
		PermissionModeText:     overviewPermissionModeText(req.PermissionMode),
		PermissionRulesEnabled: req.PermissionRulesEnabled,
		PermissionModeEnforced: req.PermissionModeEnforced,
		SectionAccess:          sectionAccess,
		Available:              available,
		UnavailableReasons:     unavailableReasons,
		InstanceSummary:        buildOverviewInstanceMetrics(instanceStats),
	}
	if available[DatabaseOverviewSectionPermissions] {
		overview.PermissionSummary = buildOverviewPermissionMetrics(req)
	}
	if available[DatabaseOverviewSectionSQLRisk] {
		overview.SQLRiskSummary = buildOverviewSQLMetrics(sqlStats)
	}
	if available[DatabaseOverviewSectionBackup] {
		overview.BackupSummary = buildOverviewBackupMetrics(backupStats)
	}
	if available[DatabaseOverviewSectionInspection] {
		overview.InspectionSummary = buildOverviewInspectionMetrics(inspectionStats)
	}
	if available[DatabaseOverviewSectionCapacity] {
		overview.CapacitySummary = buildOverviewCapacityMetrics(capacityStats)
	}
	overview.TodoItems = buildOverviewTodoItems(req, now, instances, sqlStats, backupInstances, backupTasks, backupRecords, backupStats, inspectionInstances, inspectionReports, capacityStats, available)
	return overview, nil
}

func overviewSectionAccess(req *DatabaseOverviewRequest) map[string]bool {
	result := map[string]bool{
		DatabaseOverviewSectionInstances:   true,
		DatabaseOverviewSectionPermissions: true,
		DatabaseOverviewSectionSQLRisk:     true,
		DatabaseOverviewSectionBackup:      true,
		DatabaseOverviewSectionInspection:  true,
		DatabaseOverviewSectionCapacity:    true,
	}
	if req == nil || req.SectionScopes == nil {
		return result
	}
	for _, section := range []string{
		DatabaseOverviewSectionPermissions,
		DatabaseOverviewSectionSQLRisk,
		DatabaseOverviewSectionBackup,
		DatabaseOverviewSectionInspection,
		DatabaseOverviewSectionCapacity,
	} {
		scope, ok := req.SectionScopes[section]
		result[section] = ok && scope.Allowed
	}
	return result
}

func overviewSectionScope(req *DatabaseOverviewRequest, section string) DatabaseOverviewSectionScope {
	if req == nil || req.SectionScopes == nil {
		return DatabaseOverviewSectionScope{Allowed: true}
	}
	return req.SectionScopes[section]
}

func overviewScopedRequest(req *DatabaseOverviewRequest, section string, visibleInstanceIDs []uint) DatabaseOverviewRequest {
	result := *req
	result.RestrictToAllowed = true
	result.AllowedInstanceIDs = append([]uint(nil), visibleInstanceIDs...)
	scope := overviewSectionScope(req, section)
	if scope.RestrictToAllowed {
		result.AllowedInstanceIDs = intersectOverviewInstanceIDs(result.AllowedInstanceIDs, scope.AllowedInstanceIDs)
	}
	return result
}

func overviewScopedInstances(instances []*DatabaseInstance, scope DatabaseOverviewSectionScope) []*DatabaseInstance {
	if !scope.RestrictToAllowed {
		return instances
	}
	allowed := make(map[uint]struct{}, len(scope.AllowedInstanceIDs))
	for _, id := range scope.AllowedInstanceIDs {
		allowed[id] = struct{}{}
	}
	result := make([]*DatabaseInstance, 0, len(instances))
	seen := make(map[uint]struct{}, len(instances))
	for _, item := range instances {
		if item == nil {
			continue
		}
		if _, ok := allowed[item.ID]; !ok {
			continue
		}
		if _, duplicate := seen[item.ID]; duplicate {
			continue
		}
		seen[item.ID] = struct{}{}
		result = append(result, item)
	}
	return result
}

func intersectOverviewInstanceIDs(left, right []uint) []uint {
	rightSet := make(map[uint]struct{}, len(right))
	for _, id := range right {
		rightSet[id] = struct{}{}
	}
	result := make([]uint, 0, len(left))
	for _, id := range left {
		if _, ok := rightSet[id]; ok {
			result = append(result, id)
		}
	}
	return result
}

func overviewInstanceIDs(instances []*DatabaseInstance) []uint {
	ids := make([]uint, 0, len(instances))
	for _, item := range instances {
		if item != nil && item.ID > 0 {
			ids = append(ids, item.ID)
		}
	}
	return ids
}

func (uc *UseCase) listOverviewInstances(ctx context.Context, req *DatabaseOverviewRequest) ([]*DatabaseInstance, error) {
	result := make([]*DatabaseInstance, 0)
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		items, total, err := uc.instanceRepo.List(ctx, &DatabaseInstanceListRequest{
			Page:              page,
			PageSize:          overviewPageSize,
			Environment:       req.Environment,
			RestrictToAllowed: req.RestrictToAllowed,
			AllowedIDs:        req.AllowedInstanceIDs,
		})
		if err != nil {
			return nil, err
		}
		result = append(result, items...)
		if overviewPageComplete(len(result), len(items), total) {
			return result, nil
		}
	}
}

func (uc *UseCase) listOverviewAudits(ctx context.Context, req *DatabaseOverviewRequest, since time.Time) ([]*DatabaseQueryAudit, error) {
	if uc == nil || uc.auditRepo == nil {
		return nil, nil
	}
	result := make([]*DatabaseQueryAudit, 0)
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		items, total, err := uc.auditRepo.List(ctx, &DatabaseQueryAuditListRequest{
			Page:               page,
			PageSize:           overviewPageSize,
			StartTime:          since.Format("2006-01-02 15:04:05"),
			RestrictToAllowed:  req.RestrictToAllowed,
			AllowedInstanceIDs: req.AllowedInstanceIDs,
		})
		if err != nil {
			return nil, err
		}
		result = append(result, items...)
		if overviewPageComplete(len(result), len(items), total) {
			return result, nil
		}
	}
}

func (uc *UseCase) listOverviewBackupTasks(ctx context.Context, req *DatabaseOverviewRequest) ([]*DatabaseBackupTask, error) {
	if uc == nil || uc.backupTaskRepo == nil {
		return nil, nil
	}
	result := make([]*DatabaseBackupTask, 0)
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		items, total, err := uc.backupTaskRepo.List(ctx, &DatabaseBackupTaskListRequest{
			Page:               page,
			PageSize:           overviewPageSize,
			RestrictToAllowed:  req.RestrictToAllowed,
			AllowedInstanceIDs: req.AllowedInstanceIDs,
		})
		if err != nil {
			return nil, err
		}
		result = append(result, items...)
		if overviewPageComplete(len(result), len(items), total) {
			return result, nil
		}
	}
}

func (uc *UseCase) listOverviewBackupRecords(ctx context.Context, req *DatabaseOverviewRequest, since time.Time) ([]*DatabaseBackupRecord, error) {
	if uc == nil || uc.backupRecordRepo == nil {
		return nil, nil
	}
	result := make([]*DatabaseBackupRecord, 0)
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		items, total, err := uc.backupRecordRepo.List(ctx, &DatabaseBackupRecordListRequest{
			Page:               page,
			PageSize:           overviewPageSize,
			DateFrom:           since.Format("2006-01-02 15:04:05"),
			RestrictToAllowed:  req.RestrictToAllowed,
			AllowedInstanceIDs: req.AllowedInstanceIDs,
		})
		if err != nil {
			return nil, err
		}
		result = append(result, items...)
		if overviewPageComplete(len(result), len(items), total) {
			return result, nil
		}
	}
}

func (uc *UseCase) listOverviewInspectionReports(ctx context.Context, req *DatabaseOverviewRequest) ([]*DatabaseInspectionReport, error) {
	if uc == nil || uc.inspectionReportRepo == nil {
		return nil, nil
	}
	result := make([]*DatabaseInspectionReport, 0)
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		items, total, err := uc.inspectionReportRepo.List(ctx, &DatabaseInspectionReportListRequest{
			Page:               page,
			PageSize:           overviewPageSize,
			RestrictToAllowed:  req.RestrictToAllowed,
			AllowedInstanceIDs: req.AllowedInstanceIDs,
		})
		if err != nil {
			return nil, err
		}
		result = append(result, items...)
		if overviewPageComplete(len(result), len(items), total) {
			return result, nil
		}
	}
}

func overviewPageComplete(loaded, pageItems int, total int64) bool {
	return pageItems == 0 || int64(loaded) >= total
}

type overviewInstanceStats struct {
	total       int64
	enabled     int64
	disabled    int64
	production  int64
	staleSync   int64
	neverTested int64
}

func buildOverviewInstanceStats(instances []*DatabaseInstance, now time.Time) overviewInstanceStats {
	cutoff := now.AddDate(0, 0, -7)
	var stats overviewInstanceStats
	for _, item := range instances {
		if item == nil {
			continue
		}
		stats.total++
		if strings.TrimSpace(item.Status) == DatabaseInstanceStatusDisabled {
			stats.disabled++
		} else {
			stats.enabled++
			if item.LastSyncAt == nil || item.LastSyncAt.Before(cutoff) {
				stats.staleSync++
			}
			if item.LastTestAt == nil {
				stats.neverTested++
			}
		}
		if isProductionEnvironment(item.Environment) {
			stats.production++
		}
	}
	return stats
}

type overviewSQLStats struct {
	total        int64
	denied       int64
	failed       int64
	highRisk     int64
	writeActions int64
}

func buildOverviewSQLStats(audits []*DatabaseQueryAudit) overviewSQLStats {
	var stats overviewSQLStats
	for _, item := range audits {
		if item == nil {
			continue
		}
		stats.total++
		switch strings.TrimSpace(item.Status) {
		case DatabaseQueryStatusDenied:
			stats.denied++
		case DatabaseQueryStatusFailed:
			stats.failed++
		}
		if isHighOverviewRisk(item.RiskLevel) {
			stats.highRisk++
		}
		if isDatabaseChangeAuditAction(item.AuditAction) {
			stats.writeActions++
		}
	}
	return stats
}

func isDatabaseChangeAuditAction(action string) bool {
	switch normalizeAuditAction(action) {
	case DatabaseAuditActionChangeExecute, DatabaseAuditActionDDLExecute:
		return true
	default:
		return false
	}
}

type overviewBackupStats struct {
	taskTotal              int64
	enabledTaskTotal       int64
	supportedInstances     int64
	instancesWithoutTask   int64
	noRecentSuccess        int64
	recentFailedRecords    int64
	verifyFailedRecords    int64
	verifyPendingRecords   int64
	restoreUntestedRecords int64
}

func buildOverviewBackupStats(instances []*DatabaseInstance, tasks []*DatabaseBackupTask, records []*DatabaseBackupRecord, now time.Time) overviewBackupStats {
	taskInstanceIDs := make(map[uint]struct{})
	recentSuccessInstanceIDs := make(map[uint]struct{})
	cutoff := now.AddDate(0, 0, -7)
	var stats overviewBackupStats

	for _, task := range tasks {
		if task == nil {
			continue
		}
		stats.taskTotal++
		taskInstanceIDs[task.InstanceID] = struct{}{}
		if task.Enabled {
			stats.enabledTaskTotal++
		}
	}

	for _, record := range records {
		if record == nil {
			continue
		}
		if record.Status == DatabaseBackupStatusFailed && record.CreatedAt.After(cutoff) {
			stats.recentFailedRecords++
		}
		if record.Status != DatabaseBackupStatusSuccess {
			continue
		}
		if record.CreatedAt.After(cutoff) || (record.FinishedAt != nil && record.FinishedAt.After(cutoff)) {
			recentSuccessInstanceIDs[record.InstanceID] = struct{}{}
		}
		switch strings.TrimSpace(record.VerifyStatus) {
		case DatabaseBackupVerifyStatusFailed:
			stats.verifyFailedRecords++
		case "", DatabaseBackupVerifyStatusPending:
			stats.verifyPendingRecords++
		}
		if strings.TrimSpace(record.FileName) != "" && strings.TrimSpace(record.RestoreTestStatus) != DatabaseBackupStatusSuccess {
			stats.restoreUntestedRecords++
		}
	}

	for _, item := range instances {
		if item == nil || strings.TrimSpace(item.Status) == DatabaseInstanceStatusDisabled || !supportsBackupTask(item.DBType) {
			continue
		}
		stats.supportedInstances++
		if _, ok := taskInstanceIDs[item.ID]; !ok {
			stats.instancesWithoutTask++
			continue
		}
		if _, ok := recentSuccessInstanceIDs[item.ID]; !ok {
			stats.noRecentSuccess++
		}
	}
	return stats
}

type overviewInspectionStats struct {
	reportTotal            int64
	failedReports          int64
	highRiskReports        int64
	lowScoreReports        int64
	instancesWithoutReport int64
}

type overviewCapacityStats struct {
	trackedInstances int64
	missingSnapshots int64
	staleSnapshots   int64
	totalSizeBytes   int64
	missingItems     []*DatabaseInstance
	staleItems       []*DatabaseInstance
}

func (uc *UseCase) loadOverviewCapacityStats(ctx context.Context, instances []*DatabaseInstance, now time.Time) (overviewCapacityStats, error) {
	var stats overviewCapacityStats
	staleBefore := now.Add(-24 * time.Hour)
	// CapacitySnapshotRepo currently exposes only per-instance latest reads.
	// Keep this bounded to the already environment/permission-scoped instance
	// set and surface every repository error; a future aggregate query can
	// replace this without changing the response contract.
	for _, instance := range instances {
		if instance == nil || instance.ID == 0 || strings.TrimSpace(instance.Status) == DatabaseInstanceStatusDisabled {
			continue
		}
		latest, err := uc.capacitySnapshotRepo.LatestInstance(ctx, instance.ID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				stats.missingSnapshots++
				stats.missingItems = append(stats.missingItems, instance)
				continue
			}
			return overviewCapacityStats{}, err
		}
		if latest == nil {
			stats.missingSnapshots++
			stats.missingItems = append(stats.missingItems, instance)
			continue
		}
		stats.trackedInstances++
		stats.totalSizeBytes += latest.TotalSizeBytes
		if latest.CollectedAt.IsZero() || latest.CollectedAt.Before(staleBefore) {
			stats.staleSnapshots++
			stats.staleItems = append(stats.staleItems, instance)
		}
	}
	return stats, nil
}

func buildOverviewInspectionStats(instances []*DatabaseInstance, reports []*DatabaseInspectionReport) overviewInspectionStats {
	latestByInstance := make(map[uint]*DatabaseInspectionReport)
	var stats overviewInspectionStats
	for _, report := range reports {
		if report == nil {
			continue
		}
		stats.reportTotal++
		if strings.TrimSpace(report.Status) == DatabaseBackupStatusFailed {
			stats.failedReports++
		}
		if isHighOverviewRisk(report.RiskLevel) {
			stats.highRiskReports++
		}
		if report.Status == DatabaseBackupStatusSuccess && report.HealthScore > 0 && report.HealthScore < 80 {
			stats.lowScoreReports++
		}
		if existing := latestByInstance[report.InstanceID]; existing == nil || report.CreatedAt.After(existing.CreatedAt) {
			latestByInstance[report.InstanceID] = report
		}
	}
	for _, item := range instances {
		if item == nil || strings.TrimSpace(item.Status) == DatabaseInstanceStatusDisabled {
			continue
		}
		if latestByInstance[item.ID] == nil {
			stats.instancesWithoutReport++
		}
	}
	return stats
}

func buildOverviewInstanceMetrics(stats overviewInstanceStats) []*DatabaseOverviewMetric {
	return []*DatabaseOverviewMetric{
		overviewMetric("instance_total", "实例总数", stats.total, overviewStatusInfo, "当前可见数据库实例数", "instances"),
		overviewMetric("instance_enabled", "启用实例", stats.enabled, overviewStatusSuccess, "处于启用状态的实例", "instances"),
		overviewMetric("instance_prod", "生产实例", stats.production, overviewStatusInfo, "环境标记为生产的实例（分类计数，不代表风险）", "instances"),
		overviewMetric("instance_stale_sync", "结构未同步", stats.staleSync, overviewCountStatus(stats.staleSync), "启用实例中从未同步或超过 7 天未同步结构的数量", "schemas"),
		overviewMetric("instance_never_tested", "未测试连接", stats.neverTested, overviewCountStatus(stats.neverTested), "启用实例中从未执行连接测试的数量", "instances"),
	}
}

func buildOverviewPermissionMetrics(req *DatabaseOverviewRequest) []*DatabaseOverviewMetric {
	modeStatus := overviewStatusWarning
	if req.PermissionMode == "whitelist" {
		modeStatus = overviewStatusSuccess
	}
	rulesStatus := overviewStatusWarning
	rulesValue := int64(0)
	rulesText := "未配置"
	if req.PermissionRulesEnabled {
		rulesStatus = overviewStatusSuccess
		rulesValue = 1
		rulesText = "已配置"
	}
	enforcedStatus := overviewStatusWarning
	enforcedValue := int64(0)
	enforcedText := "未收敛"
	if req.PermissionModeEnforced {
		enforcedStatus = overviewStatusSuccess
		enforcedValue = 1
		enforcedText = "已收敛"
	}
	return []*DatabaseOverviewMetric{
		overviewTextMetric("permission_mode", "权限模式", overviewPermissionModeText(req.PermissionMode), modeStatus, "实例对象权限模式", "permissions"),
		overviewTextMetricWithValue("permission_rules", "授权规则", rulesValue, rulesText, rulesStatus, "是否已配置实例级授权规则", "permissions"),
		overviewTextMetricWithValue("permission_enforced", "权限收敛", enforcedValue, enforcedText, enforcedStatus, "非 admin 用户是否按实例权限收敛", "permissions"),
	}
}

func buildOverviewSQLMetrics(stats overviewSQLStats) []*DatabaseOverviewMetric {
	return []*DatabaseOverviewMetric{
		overviewMetric("sql_total_24h", "24h 审计", stats.total, overviewStatusInfo, "最近 24 小时数据库审计动作", "audit"),
		overviewMetric("sql_denied_24h", "24h 拦截", stats.denied, overviewCountStatus(stats.denied), "最近 24 小时被拦截的 SQL / 高危动作", "audit"),
		overviewMetric("sql_failed_24h", "24h 失败", stats.failed, overviewCountStatus(stats.failed), "最近 24 小时执行失败的数据库动作", "audit"),
		overviewMetric("sql_high_risk_24h", "24h 高风险", stats.highRisk, overviewCountStatus(stats.highRisk), "最近 24 小时高 / 严重风险动作", "audit"),
		overviewMetric("sql_write_24h", "24h 变更", stats.writeActions, overviewCountStatus(stats.writeActions), "最近 24 小时受控 DML / DDL 变更动作", "audit"),
	}
}

func buildOverviewBackupMetrics(stats overviewBackupStats) []*DatabaseOverviewMetric {
	return []*DatabaseOverviewMetric{
		overviewMetric("backup_task_total", "备份任务", stats.taskTotal, overviewStatusInfo, "当前备份任务总数", "backup"),
		overviewMetric("backup_supported_instances", "可备份实例", stats.supportedInstances, overviewStatusInfo, "启用且已接入备份能力的实例", "backup"),
		overviewMetric("backup_without_task", "未配置备份", stats.instancesWithoutTask, overviewCountStatus(stats.instancesWithoutTask), "可备份实例中未配置备份任务的数量", "backup"),
		overviewMetric("backup_no_recent_success", "7天无成功备份", stats.noRecentSuccess, overviewCountStatus(stats.noRecentSuccess), "已配置任务但最近 7 天没有成功备份的实例", "backup"),
		overviewMetric("backup_failed_recent", "7天备份失败", stats.recentFailedRecords, overviewCountStatus(stats.recentFailedRecords), "最近 7 天失败的备份记录", "backup"),
		overviewMetric("backup_verify_failed", "校验失败", stats.verifyFailedRecords, overviewCountStatus(stats.verifyFailedRecords), "最近备份记录中校验失败的数量", "backup"),
		overviewMetric("backup_restore_untested", "未恢复演练", stats.restoreUntestedRecords, overviewCountStatus(stats.restoreUntestedRecords), "成功备份但尚未恢复演练成功的记录", "backup"),
	}
}

func buildOverviewInspectionMetrics(stats overviewInspectionStats) []*DatabaseOverviewMetric {
	return []*DatabaseOverviewMetric{
		overviewMetric("inspection_total", "巡检报告", stats.reportTotal, overviewStatusInfo, "当前可见巡检报告数", "inspection"),
		overviewMetric("inspection_without_report", "未巡检实例", stats.instancesWithoutReport, overviewCountStatus(stats.instancesWithoutReport), "启用实例中从未生成巡检报告的数量", "inspection"),
		overviewMetric("inspection_failed", "巡检失败", stats.failedReports, overviewCountStatus(stats.failedReports), "失败的巡检报告数量", "inspection"),
		overviewMetric("inspection_high_risk", "高风险报告", stats.highRiskReports, overviewCountStatus(stats.highRiskReports), "风险等级为高或严重的巡检报告", "inspection"),
		overviewMetric("inspection_low_score", "健康分低", stats.lowScoreReports, overviewCountStatus(stats.lowScoreReports), "健康分低于 80 的成功巡检报告", "inspection"),
	}
}

func buildOverviewCapacityMetrics(stats overviewCapacityStats) []*DatabaseOverviewMetric {
	return []*DatabaseOverviewMetric{
		overviewTextMetricWithValue("capacity_total_bytes", "实例总容量", stats.totalSizeBytes, humanizeBytes(stats.totalSizeBytes), overviewStatusInfo, "当前可见实例最近一次容量采样之和", "capacity"),
		overviewMetric("capacity_tracked_instances", "已采样实例", stats.trackedInstances, overviewStatusSuccess, "已生成容量采样的启用实例数", "capacity"),
		overviewMetric("capacity_missing", "未采样实例", stats.missingSnapshots, overviewCountStatus(stats.missingSnapshots), "尚无容量采样的启用实例数", "capacity"),
		overviewMetric("capacity_stale", "采样滞后", stats.staleSnapshots, overviewCountStatus(stats.staleSnapshots), "最近容量采样超过 24 小时的实例数", "capacity"),
	}
}

func buildOverviewTodoItems(
	req *DatabaseOverviewRequest,
	now time.Time,
	instances []*DatabaseInstance,
	sql overviewSQLStats,
	backupInstances []*DatabaseInstance,
	backupTasks []*DatabaseBackupTask,
	backupRecords []*DatabaseBackupRecord,
	backup overviewBackupStats,
	inspectionInstances []*DatabaseInstance,
	inspectionReports []*DatabaseInspectionReport,
	capacity overviewCapacityStats,
	available map[string]bool,
) []*DatabaseOverviewTodoItem {
	items := make([]*DatabaseOverviewTodoItem, 0)
	if available[DatabaseOverviewSectionPermissions] && !req.PermissionModeEnforced {
		items = append(items, overviewTodo("permission_not_enforced", DatabaseQueryRiskHigh, "实例权限未形成白名单收敛", "实例权限当前未按对象授权规则收敛，非 admin 用户可能拥有兼容模式的默认访问范围。", "permissions"))
	}
	items = append(items, buildOverviewInstanceFreshnessTodos(instances, now)...)
	if available[DatabaseOverviewSectionBackup] {
		items = append(items, buildOverviewBackupInstanceTodos(backupInstances, backupTasks, backupRecords, now)...)
	}
	if available[DatabaseOverviewSectionBackup] && (backup.recentFailedRecords > 0 || backup.verifyFailedRecords > 0) {
		items = append(items, overviewTodo("backup_failed", DatabaseQueryRiskHigh, "处理备份失败或校验失败记录", fmt.Sprintf("最近 7 天备份失败 %d 条，文件校验失败 %d 条。", backup.recentFailedRecords, backup.verifyFailedRecords), "backup"))
	}
	if available[DatabaseOverviewSectionBackup] && backup.restoreUntestedRecords > 0 {
		items = append(items, overviewTodo("backup_restore_untested", DatabaseQueryRiskMedium, "补齐备份恢复演练", fmt.Sprintf("%d 条成功备份尚未恢复演练成功。", backup.restoreUntestedRecords), "backup"))
	}
	if available[DatabaseOverviewSectionSQLRisk] && (sql.denied > 0 || sql.failed > 0 || sql.highRisk > 0) {
		items = append(items, overviewTodo("sql_risk_24h", DatabaseQueryRiskMedium, "复核最近 24 小时 SQL 风险", fmt.Sprintf("拦截 %d 条，失败 %d 条，高风险 %d 条。", sql.denied, sql.failed, sql.highRisk), "audit"))
	}
	if available[DatabaseOverviewSectionInspection] {
		items = append(items, buildOverviewInspectionInstanceTodos(inspectionInstances, inspectionReports)...)
	}
	if available[DatabaseOverviewSectionCapacity] {
		items = append(items, buildOverviewCapacityInstanceTodos(capacity)...)
	}
	sort.SliceStable(items, func(i, j int) bool {
		return overviewSeverityRank(items[i].Severity) > overviewSeverityRank(items[j].Severity)
	})
	if len(items) > overviewTodoTotalLimit {
		items = items[:overviewTodoTotalLimit]
	}
	return items
}

func buildOverviewInstanceFreshnessTodos(instances []*DatabaseInstance, now time.Time) []*DatabaseOverviewTodoItem {
	items := make([]*DatabaseOverviewTodoItem, 0, overviewTodoPerCategoryLimit*2)
	staleCount, untestedCount := 0, 0
	staleBefore := now.AddDate(0, 0, -7)
	for _, instance := range instances {
		if instance == nil || strings.TrimSpace(instance.Status) == DatabaseInstanceStatusDisabled {
			continue
		}
		if staleCount < overviewTodoPerCategoryLimit && (instance.LastSyncAt == nil || instance.LastSyncAt.Before(staleBefore)) {
			detail := "从未同步元数据"
			if instance.LastSyncAt != nil {
				detail = "最近同步于 " + instance.LastSyncAt.Format("2006-01-02 15:04:05")
			}
			items = append(items, overviewInstanceTodo("instance_stale_sync", instance, DatabaseQueryRiskMedium, "同步实例结构："+instance.Name, detail+"，请进入结构页执行同步。", "schemas"))
			staleCount++
		}
		if untestedCount < overviewTodoPerCategoryLimit && instance.LastTestAt == nil {
			items = append(items, overviewInstanceTodo("instance_never_tested", instance, DatabaseQueryRiskMedium, "测试实例连接："+instance.Name, "该实例从未完成连接测试，请在实例列表验证连接可用性。", "instances"))
			untestedCount++
		}
	}
	return items
}

func buildOverviewBackupInstanceTodos(instances []*DatabaseInstance, tasks []*DatabaseBackupTask, records []*DatabaseBackupRecord, now time.Time) []*DatabaseOverviewTodoItem {
	taskInstanceIDs := make(map[uint]struct{})
	recentSuccessInstanceIDs := make(map[uint]struct{})
	for _, task := range tasks {
		if task != nil {
			taskInstanceIDs[task.InstanceID] = struct{}{}
		}
	}
	recentBefore := now.AddDate(0, 0, -7)
	for _, record := range records {
		if record == nil || record.Status != DatabaseBackupStatusSuccess {
			continue
		}
		if record.CreatedAt.After(recentBefore) || (record.FinishedAt != nil && record.FinishedAt.After(recentBefore)) {
			recentSuccessInstanceIDs[record.InstanceID] = struct{}{}
		}
	}
	items := make([]*DatabaseOverviewTodoItem, 0, overviewTodoPerCategoryLimit*2)
	withoutTaskCount, noSuccessCount := 0, 0
	for _, instance := range instances {
		if instance == nil || strings.TrimSpace(instance.Status) == DatabaseInstanceStatusDisabled || !supportsBackupTask(instance.DBType) {
			continue
		}
		if _, ok := taskInstanceIDs[instance.ID]; !ok {
			if withoutTaskCount < overviewTodoPerCategoryLimit {
				items = append(items, overviewInstanceTodo("backup_without_task", instance, DatabaseQueryRiskHigh, "配置实例备份："+instance.Name, "该实例已支持备份但尚未配置备份任务。", "backup"))
				withoutTaskCount++
			}
			continue
		}
		if _, ok := recentSuccessInstanceIDs[instance.ID]; !ok && noSuccessCount < overviewTodoPerCategoryLimit {
			items = append(items, overviewInstanceTodo("backup_no_recent_success", instance, DatabaseQueryRiskHigh, "检查实例备份："+instance.Name, "该实例最近 7 天没有成功备份记录。", "backup"))
			noSuccessCount++
		}
	}
	return items
}

func buildOverviewInspectionInstanceTodos(instances []*DatabaseInstance, reports []*DatabaseInspectionReport) []*DatabaseOverviewTodoItem {
	latestByInstance := make(map[uint]*DatabaseInspectionReport)
	for _, report := range reports {
		if report == nil {
			continue
		}
		if existing := latestByInstance[report.InstanceID]; existing == nil || report.CreatedAt.After(existing.CreatedAt) {
			latestByInstance[report.InstanceID] = report
		}
	}
	items := make([]*DatabaseOverviewTodoItem, 0, overviewTodoPerCategoryLimit*2)
	missingCount, riskCount := 0, 0
	for _, instance := range instances {
		if instance == nil || strings.TrimSpace(instance.Status) == DatabaseInstanceStatusDisabled {
			continue
		}
		report := latestByInstance[instance.ID]
		if report == nil {
			if missingCount < overviewTodoPerCategoryLimit {
				items = append(items, overviewInstanceTodo("inspection_without_report", instance, DatabaseQueryRiskMedium, "生成实例巡检："+instance.Name, "该实例尚无巡检报告。", "inspection"))
				missingCount++
			}
			continue
		}
		risky := report.Status == DatabaseBackupStatusFailed || isHighOverviewRisk(report.RiskLevel) || (report.Status == DatabaseBackupStatusSuccess && report.HealthScore > 0 && report.HealthScore < 80)
		if !risky || riskCount >= overviewTodoPerCategoryLimit {
			continue
		}
		severity := DatabaseQueryRiskMedium
		if report.Status == DatabaseBackupStatusFailed || isHighOverviewRisk(report.RiskLevel) {
			severity = DatabaseQueryRiskHigh
		}
		description := strings.TrimSpace(report.Summary)
		if description == "" {
			description = fmt.Sprintf("最新巡检状态 %s，健康分 %d，风险等级 %s。", BackupStatusText(report.Status), report.HealthScore, QueryRiskLevelText(report.RiskLevel))
		}
		items = append(items, overviewInstanceTodo("inspection_risk", instance, severity, "处理实例巡检风险："+instance.Name, description, "inspection"))
		riskCount++
	}
	return items
}

func buildOverviewCapacityInstanceTodos(capacity overviewCapacityStats) []*DatabaseOverviewTodoItem {
	items := make([]*DatabaseOverviewTodoItem, 0, overviewTodoPerCategoryLimit*2)
	for index, instance := range capacity.missingItems {
		if index >= overviewTodoPerCategoryLimit {
			break
		}
		items = append(items, overviewInstanceTodo("capacity_missing", instance, DatabaseQueryRiskMedium, "采集实例容量："+instance.Name, "该实例尚无容量采样。", "capacity"))
	}
	for index, instance := range capacity.staleItems {
		if index >= overviewTodoPerCategoryLimit {
			break
		}
		items = append(items, overviewInstanceTodo("capacity_stale", instance, DatabaseQueryRiskMedium, "刷新实例容量："+instance.Name, "该实例最近容量采样已超过 24 小时。", "capacity"))
	}
	return items
}

func overviewMetric(key, label string, value int64, status, description, link string) *DatabaseOverviewMetric {
	return &DatabaseOverviewMetric{
		Key:         key,
		Label:       label,
		Value:       value,
		Status:      status,
		Description: description,
		Link:        link,
	}
}

func overviewTextMetric(key, label, valueText, status, description, link string) *DatabaseOverviewMetric {
	return overviewTextMetricWithValue(key, label, 0, valueText, status, description, link)
}

func overviewTextMetricWithValue(key, label string, value int64, valueText, status, description, link string) *DatabaseOverviewMetric {
	return &DatabaseOverviewMetric{
		Key:         key,
		Label:       label,
		Value:       value,
		ValueText:   valueText,
		Status:      status,
		Description: description,
		Link:        link,
	}
}

func overviewTodo(key, severity, title, description, link string) *DatabaseOverviewTodoItem {
	return &DatabaseOverviewTodoItem{
		Key:          key,
		Severity:     severity,
		SeverityText: QueryRiskLevelText(severity),
		Title:        title,
		Description:  description,
		Link:         link,
	}
}

func overviewInstanceTodo(key string, instance *DatabaseInstance, severity, title, description, link string) *DatabaseOverviewTodoItem {
	item := overviewTodo(key, severity, title, description, link)
	if instance == nil {
		return item
	}
	item.Key = fmt.Sprintf("%s:%d", key, instance.ID)
	item.InstanceID = instance.ID
	item.InstanceName = instance.Name
	return item
}

func overviewCountStatus(value int64) string {
	if value > 0 {
		return overviewStatusWarning
	}
	return overviewStatusSuccess
}

func isHighOverviewRisk(riskLevel string) bool {
	switch strings.TrimSpace(riskLevel) {
	case DatabaseQueryRiskHigh, DatabaseQueryRiskCritical:
		return true
	default:
		return false
	}
}

func normalizeOverviewPermissionMode(mode string) string {
	normalized, _ := ParseDatabasePermissionMode(mode)
	return normalized
}

func overviewPermissionModeText(mode string) string {
	switch normalizeOverviewPermissionMode(mode) {
	case DatabasePermissionModeWhitelist:
		return "白名单模式"
	case DatabasePermissionModeOpenCompat:
		return "开放兼容模式"
	default:
		return "自动兼容模式"
	}
}

func overviewSeverityRank(severity string) int {
	switch strings.TrimSpace(severity) {
	case DatabaseQueryRiskCritical:
		return 4
	case DatabaseQueryRiskHigh:
		return 3
	case DatabaseQueryRiskMedium:
		return 2
	case DatabaseQueryRiskLow:
		return 1
	default:
		return 0
	}
}
