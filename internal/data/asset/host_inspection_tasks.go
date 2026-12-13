package asset

import (
	"context"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
)

type hostInspectionTaskRef struct {
	Kind string
	ID   uint
}

const (
	reportIncompleteSQL = `(
		status <> 'success' OR COALESCE(data_source_status, '') <> 'ok' OR
		CASE WHEN JSON_VALID(data_freshness_json)
			THEN COALESCE(JSON_UNQUOTE(JSON_EXTRACT(data_freshness_json, '$.confidenceLevel')), '')
			ELSE '' END <> 'high'
	)`
	childReportIncompleteSQL = `(
		child_reports.status <> 'success' OR COALESCE(child_reports.data_source_status, '') <> 'ok' OR
		CASE WHEN JSON_VALID(child_reports.data_freshness_json)
			THEN COALESCE(JSON_UNQUOTE(JSON_EXTRACT(child_reports.data_freshness_json, '$.confidenceLevel')), '')
			ELSE '' END <> 'high'
	)`
)

func (r *hostInspectionRepo) applyInspectionTaskScope(ctx context.Context, reports *gorm.DB, batches *gorm.DB, query asset.HostInspectionTaskQuery) (*gorm.DB, *gorm.DB) {
	if query.AccessibleHostIDs != nil {
		if len(query.AccessibleHostIDs) == 0 {
			reports = reports.Where("1 = 0")
		} else {
			reports = reports.Where("host_id IN ?", query.AccessibleHostIDs)
		}
	}
	if query.OperatorID == 0 {
		batches = batches.Where("1 = 0")
	} else {
		batches = batches.Where("operator_id = ?", query.OperatorID)
	}
	if query.HostID > 0 {
		reports = reports.Where("host_id = ?", query.HostID)
		items := r.db.WithContext(ctx).Model(&asset.HostInspectionBatchItem{}).
			Select("batch_id").Where("host_id = ?", query.HostID)
		batches = batches.Where("id IN (?)", items)
	}
	if query.Keyword != "" {
		like := "%" + query.Keyword + "%"
		reports = reports.Where("(host_name_snapshot LIKE ? OR host_ip_snapshot LIKE ? OR report_no LIKE ?)", like, like, like)
		batches = batches.Where("(batch_no LIKE ? OR batch_name LIKE ? OR remark LIKE ?)", like, like, like)
	}
	if query.Status != "" {
		reports = reports.Where("status = ?", query.Status)
		batches = batches.Where("status = ?", query.Status)
	}
	if query.TriggerType != "" {
		reports = reports.Where("COALESCE(NULLIF(trigger_type, ''), 'manual') = ?", query.TriggerType)
		batches = batches.Where("COALESCE(NULLIF(trigger_type, ''), 'manual') = ?", query.TriggerType)
	}
	if query.Kind == "batch" {
		reports = reports.Where("1 = 0")
	} else if query.Kind == "report" {
		batches = batches.Where("1 = 0")
	}
	return reports, batches
}

func (r *hostInspectionRepo) inspectionTaskOutcomeQuery(ctx context.Context, query asset.HostInspectionTaskQuery) *gorm.DB {
	reports := r.db.WithContext(ctx).Model(&asset.HostInspectionReport{}).
		Select(`'report' AS kind, id, created_at,
			CASE WHEN status IN ('pending', 'running') THEN 1 ELSE 0 END AS is_active,
			CASE WHEN status IN ('failed', 'timeout', 'canceled') THEN 1 ELSE 0 END AS has_failed,
			CASE WHEN status IN ('success', 'partial_failed') AND generated_at IS NOT NULL AND (critical_count > 0 OR high_count > 0 OR warning_count > 0) THEN 1 ELSE 0 END AS has_risk,
			CASE WHEN status IN ('success', 'partial_failed') AND generated_at IS NOT NULL AND ` + reportIncompleteSQL + ` THEN 1 ELSE 0 END AS has_unknown`).
		Where("batch_id = ?", 0)

	batchCounts := r.db.WithContext(ctx).Table("asset_host_inspection_reports AS child_reports").
		Select(`child_reports.batch_id,
			SUM(CASE WHEN child_reports.status IN ('failed', 'timeout', 'canceled') THEN 1 ELSE 0 END) AS failed_hosts,
			SUM(CASE WHEN child_reports.status IN ('success', 'partial_failed') AND child_reports.generated_at IS NOT NULL AND (child_reports.critical_count > 0 OR child_reports.high_count > 0 OR child_reports.warning_count > 0) THEN 1 ELSE 0 END) AS risk_hosts,
			SUM(CASE WHEN child_reports.status IN ('success', 'partial_failed') AND child_reports.generated_at IS NOT NULL AND ` + childReportIncompleteSQL + ` THEN 1 ELSE 0 END) AS unknown_hosts`).
		Where("child_reports.deleted_at IS NULL AND child_reports.batch_id > 0").
		Group("child_reports.batch_id")

	batches := r.db.WithContext(ctx).Model(&asset.HostInspectionBatch{}).
		Select(`'batch' AS kind, asset_host_inspection_batches.id AS id, asset_host_inspection_batches.created_at AS created_at,
			CASE WHEN asset_host_inspection_batches.status IN ('pending', 'running') THEN 1 ELSE 0 END AS is_active,
			CASE WHEN asset_host_inspection_batches.status IN ('failed', 'timeout', 'canceled') OR COALESCE(bc.failed_hosts, 0) > 0 THEN 1 ELSE 0 END AS has_failed,
			CASE WHEN COALESCE(bc.risk_hosts, 0) > 0 THEN 1 ELSE 0 END AS has_risk,
			CASE WHEN COALESCE(bc.unknown_hosts, 0) > 0 THEN 1 ELSE 0 END AS has_unknown`).
		Joins("LEFT JOIN (?) AS bc ON bc.batch_id = asset_host_inspection_batches.id", batchCounts)

	reports, batches = r.applyInspectionTaskScope(ctx, reports, batches, query)
	return r.db.WithContext(ctx).Table("(? UNION ALL ?) AS inspection_tasks", reports, batches)
}

func applyInspectionTaskResultFilter(unionDB *gorm.DB, result string) *gorm.DB {
	switch result {
	case asset.HostInspectionTaskResultActive:
		return unionDB.Where("is_active = 1")
	case asset.HostInspectionTaskResultRisk:
		return unionDB.Where("has_risk = 1")
	case asset.HostInspectionTaskResultInsufficient:
		return unionDB.Where("has_unknown = 1")
	case asset.HostInspectionTaskResultFailed:
		return unionDB.Where("has_failed = 1")
	case asset.HostInspectionTaskResultClean:
		return unionDB.Where("is_active = 0 AND has_risk = 0 AND has_unknown = 0 AND has_failed = 0")
	default:
		return unionDB
	}
}

// inspectionTaskQuery performs filtering and pagination over the union, before
// loading any reports. Batch children are deliberately excluded as task rows.
func (r *hostInspectionRepo) inspectionTaskQuery(ctx context.Context, query asset.HostInspectionTaskQuery) *gorm.DB {
	if query.Result != "" {
		return applyInspectionTaskResultFilter(r.inspectionTaskOutcomeQuery(ctx, query), query.Result)
	}
	reports := r.db.WithContext(ctx).Model(&asset.HostInspectionReport{}).
		Select("'report' AS kind, id, created_at").Where("batch_id = ?", 0)
	batches := r.db.WithContext(ctx).Model(&asset.HostInspectionBatch{}).
		Select("'batch' AS kind, id, created_at")
	reports, batches = r.applyInspectionTaskScope(ctx, reports, batches, query)
	return r.db.WithContext(ctx).Table("(? UNION ALL ?) AS inspection_tasks", reports, batches)
}

func (r *hostInspectionRepo) SummarizeTasks(ctx context.Context, query asset.HostInspectionTaskQuery) (asset.HostInspectionTaskSummary, error) {
	query, err := asset.NormalizeHostInspectionTaskQuery(query)
	if err != nil {
		return asset.HostInspectionTaskSummary{}, err
	}
	query.Result = ""
	var summary asset.HostInspectionTaskSummary
	err = r.inspectionTaskOutcomeQuery(ctx, query).Select(`
		COUNT(*) AS total,
		COALESCE(SUM(is_active), 0) AS active,
		COALESCE(SUM(has_risk), 0) AS risk,
		COALESCE(SUM(has_unknown), 0) AS insufficient,
		COALESCE(SUM(has_failed), 0) AS failed,
		COALESCE(SUM(CASE WHEN is_active = 0 AND has_risk = 0 AND has_unknown = 0 AND has_failed = 0 THEN 1 ELSE 0 END), 0) AS clean
	`).Find(&summary).Error
	return summary, err
}

func (r *hostInspectionRepo) ListTasks(ctx context.Context, query asset.HostInspectionTaskQuery) ([]*asset.HostInspectionTaskVO, int64, error) {
	query, err := asset.NormalizeHostInspectionTaskQuery(query)
	if err != nil {
		return nil, 0, err
	}
	var total int64
	if err := r.inspectionTaskQuery(ctx, query).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	result := make([]*asset.HostInspectionTaskVO, 0)
	if total == 0 {
		return result, total, nil
	}
	var refs []hostInspectionTaskRef
	if err := r.inspectionTaskQuery(ctx, query).Select("kind, id").
		Order("created_at DESC, kind ASC, id DESC").Offset((query.Page - 1) * query.PageSize).Limit(query.PageSize).
		Find(&refs).Error; err != nil {
		return nil, 0, err
	}
	reportIDs, batchIDs := make([]uint, 0), make([]uint, 0)
	for _, ref := range refs {
		if ref.Kind == "report" {
			reportIDs = append(reportIDs, ref.ID)
		} else {
			batchIDs = append(batchIDs, ref.ID)
		}
	}
	reportTasks := make(map[uint]*asset.HostInspectionTaskVO, len(reportIDs))
	if len(reportIDs) > 0 {
		var reports []*asset.HostInspectionReport
		if err := r.db.WithContext(ctx).Where("id IN ?", reportIDs).Find(&reports).Error; err != nil {
			return nil, 0, err
		}
		for _, report := range reports {
			reportTasks[report.ID] = asset.HostInspectionReportTask(report)
		}
	}
	batchTasks := make(map[uint]*asset.HostInspectionTaskVO, len(batchIDs))
	if len(batchIDs) > 0 {
		var batches []*asset.HostInspectionBatch
		if err := r.db.WithContext(ctx).Where("id IN ?", batchIDs).Find(&batches).Error; err != nil {
			return nil, 0, err
		}
		counts, err := r.inspectionTaskBatchCounts(ctx, batchIDs)
		if err != nil {
			return nil, 0, err
		}
		for _, batch := range batches {
			batchTasks[batch.ID] = asset.HostInspectionBatchTask(batch, counts[batch.ID])
		}
	}
	for _, ref := range refs {
		task := reportTasks[ref.ID]
		if ref.Kind == "batch" {
			task = batchTasks[ref.ID]
		}
		if task != nil {
			result = append(result, task)
		}
	}
	return result, total, nil
}

func (r *hostInspectionRepo) inspectionTaskBatchCounts(ctx context.Context, batchIDs []uint) (map[uint]asset.HostInspectionTaskCounts, error) {
	var rows []struct {
		BatchID                        uint
		asset.HostInspectionTaskCounts `gorm:"embedded"`
	}
	err := r.db.WithContext(ctx).Model(&asset.HostInspectionReport{}).
		Select(`batch_id,
			SUM(CASE WHEN status IN ('success', 'partial_failed', 'failed', 'timeout', 'canceled') THEN 1 ELSE 0 END) AS completed_hosts,
			SUM(CASE WHEN status IN ('failed', 'timeout', 'canceled') THEN 1 ELSE 0 END) AS failed_hosts,
			SUM(CASE WHEN status IN ('success', 'partial_failed') AND generated_at IS NOT NULL AND (critical_count > 0 OR high_count > 0 OR warning_count > 0) THEN 1 ELSE 0 END) AS risk_hosts,
			SUM(CASE WHEN status IN ('success', 'partial_failed') AND generated_at IS NOT NULL AND (
				status <> 'success' OR COALESCE(data_source_status, '') <> 'ok' OR
				CASE WHEN JSON_VALID(data_freshness_json)
					THEN COALESCE(JSON_UNQUOTE(JSON_EXTRACT(data_freshness_json, '$.confidenceLevel')), '')
					ELSE '' END <> 'high'
			) THEN 1 ELSE 0 END) AS unknown_hosts`).
		Where("batch_id IN ?", batchIDs).Group("batch_id").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	counts := make(map[uint]asset.HostInspectionTaskCounts, len(rows))
	for _, row := range rows {
		counts[row.BatchID] = row.HostInspectionTaskCounts
	}
	return counts, nil
}
