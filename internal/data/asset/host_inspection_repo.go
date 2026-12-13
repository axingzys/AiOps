package asset

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func formatFloat(value float64) string {
	return strconv.FormatFloat(value, 'f', 2, 64)
}

type hostInspectionRepo struct {
	db *gorm.DB
}

func NewHostInspectionRepo(db *gorm.DB) asset.HostInspectionRepo {
	return &hostInspectionRepo{db: db}
}

func (r *hostInspectionRepo) CreateReport(ctx context.Context, report *asset.HostInspectionReport) error {
	return r.db.WithContext(ctx).Create(report).Error
}

func (r *hostInspectionRepo) CreateBatch(ctx context.Context, batch *asset.HostInspectionBatch, items []*asset.HostInspectionBatchItem, reports []*asset.HostInspectionReport) error {
	batch.NotificationSnapshotJSON = asset.HostInspectionDeliverySnapshotFromContext(ctx)
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(batch).Error; err != nil {
			return err
		}
		for i, report := range reports {
			report.BatchID = batch.ID
			report.ScheduleID = batch.ScheduleID
			if strings.TrimSpace(report.TriggerType) == "" {
				report.TriggerType = batch.TriggerType
			}
			if err := tx.Create(report).Error; err != nil {
				return err
			}
			if i < len(items) {
				items[i].BatchID = batch.ID
				items[i].ReportID = report.ID
				if items[i].Status == "" {
					items[i].Status = asset.HostInspectionStatusPending
				}
				if err := tx.Create(items[i]).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (r *hostInspectionRepo) UpdateReport(ctx context.Context, report *asset.HostInspectionReport) error {
	return r.db.WithContext(ctx).Save(report).Error
}

func (r *hostInspectionRepo) UpdateBatch(ctx context.Context, batch *asset.HostInspectionBatch) error {
	return r.db.WithContext(ctx).Save(batch).Error
}

func (r *hostInspectionRepo) UpdateBatchItem(ctx context.Context, item *asset.HostInspectionBatchItem) error {
	return r.db.WithContext(ctx).Save(item).Error
}

func (r *hostInspectionRepo) ReplaceFindings(ctx context.Context, reportID uint, findings []*asset.HostInspectionFinding) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("report_id = ?", reportID).Delete(&asset.HostInspectionFinding{}).Error; err != nil {
			return err
		}
		if len(findings) == 0 {
			return nil
		}
		return tx.Create(&findings).Error
	})
}

func (r *hostInspectionRepo) GetReportByID(ctx context.Context, id uint) (*asset.HostInspectionReport, error) {
	var report asset.HostInspectionReport
	if err := r.db.WithContext(ctx).First(&report, id).Error; err != nil {
		return nil, err
	}
	return &report, nil
}

func (r *hostInspectionRepo) GetReportsByIDs(ctx context.Context, ids []uint) ([]*asset.HostInspectionReport, error) {
	reports := make([]*asset.HostInspectionReport, 0)
	if len(ids) == 0 {
		return reports, nil
	}
	err := r.db.WithContext(ctx).
		Where("id IN ?", ids).
		Order("id ASC").
		Find(&reports).Error
	return reports, err
}

func (r *hostInspectionRepo) GetLatestReportByHostID(ctx context.Context, hostID uint) (*asset.HostInspectionReport, error) {
	var report asset.HostInspectionReport
	err := r.db.WithContext(ctx).
		Where("host_id = ?", hostID).
		Where("status IN ?", []string{asset.HostInspectionStatusSuccess, asset.HostInspectionStatusPartialFailed, asset.HostInspectionStatusPending, asset.HostInspectionStatusRunning}).
		Order("COALESCE(generated_at, created_at) DESC").
		First(&report).Error
	if err != nil {
		return nil, err
	}
	return &report, nil
}

func (r *hostInspectionRepo) GetFindingsByReportID(ctx context.Context, reportID uint) ([]*asset.HostInspectionFinding, error) {
	var findings []*asset.HostInspectionFinding
	err := r.db.WithContext(ctx).
		Where("report_id = ?", reportID).
		Order("sort_order ASC, id ASC").
		Find(&findings).Error
	return findings, err
}

func (r *hostInspectionRepo) GetFindingsByReportIDs(ctx context.Context, reportIDs []uint) ([]*asset.HostInspectionFinding, error) {
	findings := make([]*asset.HostInspectionFinding, 0)
	if len(reportIDs) == 0 {
		return findings, nil
	}
	err := r.db.WithContext(ctx).
		Where("report_id IN ?", reportIDs).
		Order("report_id ASC, sort_order ASC, id ASC").
		Find(&findings).Error
	return findings, err
}

func (r *hostInspectionRepo) ListFiringAlerts(ctx context.Context, hostID uint) ([]asset.HostInspectionAlert, error) {
	if !r.db.Migrator().HasTable("alert_incidents") {
		return nil, asset.ErrInspectionAlertSourceUnavailable
	}
	var items []struct {
		ID                    uint
		HostID                uint
		Metric                string
		Severity              string
		Summary               string
		CurrentValue          *float64
		ThresholdValue        *float64
		RecoverThresholdValue *float64
		StartsAt              *time.Time
	}
	err := r.db.WithContext(ctx).
		Table("alert_incidents").
		Select("id, host_id, metric, severity, summary, current_value, threshold_value, recover_threshold_value, starts_at").
		Where("host_id = ? AND status = ?", hostID, "firing").
		Order("severity DESC, id DESC").
		Scan(&items).Error
	if err != nil {
		return nil, err
	}
	alerts := make([]asset.HostInspectionAlert, 0, len(items))
	for _, item := range items {
		alert := asset.HostInspectionAlert{
			ID:       item.ID,
			HostID:   item.HostID,
			Metric:   item.Metric,
			Severity: item.Severity,
			Summary:  item.Summary,
			StartsAt: item.StartsAt,
		}
		if item.CurrentValue != nil {
			alert.CurrentValue = formatFloat(*item.CurrentValue)
		}
		if item.ThresholdValue != nil {
			alert.ThresholdValue = formatFloat(*item.ThresholdValue)
		}
		alerts = append(alerts, alert)
	}
	return alerts, nil
}

func (r *hostInspectionRepo) ListReports(ctx context.Context, query asset.HostInspectionReportQuery) ([]*asset.HostInspectionReport, int64, error) {
	var reports []*asset.HostInspectionReport
	var total int64

	db := r.db.WithContext(ctx).Model(&asset.HostInspectionReport{})
	if query.AccessibleHostIDs != nil {
		if len(query.AccessibleHostIDs) == 0 {
			return []*asset.HostInspectionReport{}, 0, nil
		}
		db = db.Where("host_id IN ?", query.AccessibleHostIDs)
	}
	if query.HostID > 0 {
		db = db.Where("host_id = ?", query.HostID)
	}
	if len(query.GroupIDs) > 0 {
		db = db.Where("host_group_id_snapshot IN ?", query.GroupIDs)
	} else if query.GroupID > 0 {
		db = db.Where("host_group_id_snapshot = ?", query.GroupID)
	}
	if keyword := strings.TrimSpace(query.Keyword); keyword != "" {
		like := "%" + keyword + "%"
		db = db.Where("host_name_snapshot LIKE ? OR host_ip_snapshot LIKE ? OR report_no LIKE ?", like, like, like)
	}
	if query.Status != "" {
		db = db.Where("status = ?", query.Status)
	}
	if query.RiskLevel != "" {
		db = db.Where("risk_level = ?", query.RiskLevel)
	}
	if query.ReportType != "" {
		db = db.Where("report_type = ?", query.ReportType)
	}
	if query.CollectMode != "" {
		db = db.Where("collect_mode = ?", query.CollectMode)
	}
	if query.StartTime != nil {
		db = db.Where("created_at >= ?", *query.StartTime)
	}
	if query.EndTime != nil {
		db = db.Where("created_at <= ?", *query.EndTime)
	}

	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page := query.Page
	pageSize := query.PageSize
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 10
	}
	err := db.Order("COALESCE(generated_at, created_at) DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&reports).Error
	return reports, total, err
}

func (r *hostInspectionRepo) ListBatches(ctx context.Context, query asset.HostInspectionBatchQuery) ([]*asset.HostInspectionBatch, int64, error) {
	var batches []*asset.HostInspectionBatch
	var total int64

	db := r.db.WithContext(ctx).Model(&asset.HostInspectionBatch{})
	if query.OperatorID > 0 {
		db = db.Where("operator_id = ?", query.OperatorID)
	}
	if keyword := strings.TrimSpace(query.Keyword); keyword != "" {
		like := "%" + keyword + "%"
		db = db.Where("batch_no LIKE ? OR batch_name LIKE ? OR remark LIKE ?", like, like, like)
	}
	if query.Status != "" {
		db = db.Where("status = ?", query.Status)
	}
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	page := query.Page
	if page <= 0 {
		page = 1
	}
	pageSize := query.PageSize
	if pageSize <= 0 {
		pageSize = 10
	}
	err := db.Order("created_at DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&batches).Error
	return batches, total, err
}

func (r *hostInspectionRepo) GetPendingReport(ctx context.Context) (*asset.HostInspectionReport, error) {
	var report asset.HostInspectionReport
	err := r.db.WithContext(ctx).
		Where("status = ?", asset.HostInspectionStatusPending).
		Where(`batch_id = 0 OR batch_id IN (
			SELECT b.id FROM asset_host_inspection_batches b
			WHERE b.deleted_at IS NULL AND b.status IN ?
			AND (SELECT COUNT(*) FROM asset_host_inspection_reports active
				WHERE active.batch_id = b.id AND active.status = ? AND active.deleted_at IS NULL)
				< CASE WHEN b.concurrency > 0 THEN b.concurrency ELSE 1 END
		)`, []string{asset.HostInspectionStatusPending, asset.HostInspectionStatusRunning}, asset.HostInspectionStatusRunning).
		Order("id ASC").
		First(&report).Error
	if err != nil {
		return nil, err
	}
	return &report, nil
}

func (r *hostInspectionRepo) GetRunningReportsOlderThan(ctx context.Context, cutoff time.Time, limit int) ([]*asset.HostInspectionReport, error) {
	var reports []*asset.HostInspectionReport
	if limit <= 0 {
		limit = 100
	}
	err := r.db.WithContext(ctx).
		Where("status = ? AND started_at < ?", asset.HostInspectionStatusRunning, cutoff).
		Order("started_at ASC").
		Limit(limit).
		Find(&reports).Error
	return reports, err
}

func (r *hostInspectionRepo) FindActiveReport(ctx context.Context, operatorID, hostID uint, mode string, since time.Time) (*asset.HostInspectionReport, error) {
	var report asset.HostInspectionReport
	err := r.db.WithContext(ctx).
		Where("operator_id = ? AND host_id = ? AND collect_mode = ?", operatorID, hostID, mode).
		Where("status IN ?", []string{asset.HostInspectionStatusPending, asset.HostInspectionStatusRunning}).
		Where("created_at >= ?", since).
		Order("id DESC").
		First(&report).Error
	if err != nil {
		return nil, err
	}
	return &report, nil
}

func (r *hostInspectionRepo) FindReportByIdempotencyKey(ctx context.Context, operatorID uint, key string) (*asset.HostInspectionReport, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, gorm.ErrRecordNotFound
	}
	var report asset.HostInspectionReport
	err := r.db.WithContext(ctx).
		Where("operator_id = ? AND idempotency_key = ?", operatorID, key).
		Order("id DESC").
		First(&report).Error
	if err != nil {
		return nil, err
	}
	return &report, nil
}

func (r *hostInspectionRepo) ClaimReport(ctx context.Context, id uint, startedAt time.Time) (*asset.HostInspectionReport, bool, error) {
	// Read the immutable batch ID before the transaction so its first read is
	// the batch lock. With MySQL's repeatable-read isolation, the running count
	// then sees the claim committed by the previous owner of that lock.
	var candidate asset.HostInspectionReport
	if err := r.db.WithContext(ctx).First(&candidate, id).Error; err != nil {
		return nil, false, err
	}
	var report asset.HostInspectionReport
	claimed := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if candidate.BatchID > 0 {
			var batch asset.HostInspectionBatch
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&batch, candidate.BatchID).Error; err != nil {
				return err
			}
			if batch.Status != asset.HostInspectionStatusPending && batch.Status != asset.HostInspectionStatusRunning {
				return nil
			}
			var running int64
			if err := tx.Model(&asset.HostInspectionReport{}).
				Where("batch_id = ? AND status = ?", batch.ID, asset.HostInspectionStatusRunning).Count(&running).Error; err != nil {
				return err
			}
			if running >= int64(max(1, batch.Concurrency)) {
				return nil
			}
		}
		result := tx.Model(&asset.HostInspectionReport{}).
			Where("id = ? AND status = ?", id, asset.HostInspectionStatusPending).
			Updates(map[string]any{
				"status":     asset.HostInspectionStatusRunning,
				"started_at": startedAt,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&report, id).Error; err != nil {
			return err
		}
		if report.BatchID > 0 {
			txRepo := &hostInspectionRepo{db: tx}
			if err := txRepo.UpdateBatchItemByReport(ctx, &report); err != nil {
				return err
			}
			if _, err := txRepo.refreshBatchStatus(ctx, report.BatchID); err != nil {
				return err
			}
		}
		claimed = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	if !claimed {
		return nil, false, nil
	}
	return &report, true, nil
}

func (r *hostInspectionRepo) GetBatchByID(ctx context.Context, id uint) (*asset.HostInspectionBatch, error) {
	var batch asset.HostInspectionBatch
	if err := r.db.WithContext(ctx).First(&batch, id).Error; err != nil {
		return nil, err
	}
	return &batch, nil
}

func (r *hostInspectionRepo) GetBatchItems(ctx context.Context, batchID uint) ([]*asset.HostInspectionBatchItem, error) {
	var items []*asset.HostInspectionBatchItem
	err := r.db.WithContext(ctx).
		Where("batch_id = ?", batchID).
		Order("id ASC").
		Find(&items).Error
	return items, err
}

func (r *hostInspectionRepo) FindBatchByIdempotencyKey(ctx context.Context, operatorID uint, key string) (*asset.HostInspectionBatch, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, gorm.ErrRecordNotFound
	}
	var batch asset.HostInspectionBatch
	err := r.db.WithContext(ctx).
		Where("operator_id = ? AND idempotency_key = ?", operatorID, key).
		Order("id DESC").
		First(&batch).Error
	if err != nil {
		return nil, err
	}
	return &batch, nil
}

func (r *hostInspectionRepo) UpdateBatchItemByReport(ctx context.Context, report *asset.HostInspectionReport) error {
	if report == nil || report.BatchID == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Model(&asset.HostInspectionBatchItem{}).
		Where("report_id = ?", report.ID).
		Updates(map[string]any{
			"status":        report.Status,
			"health_score":  report.HealthScore,
			"risk_level":    report.RiskLevel,
			"error_message": report.ErrorMessage,
			"started_at":    report.StartedAt,
			"finished_at":   report.FinishedAt,
			"duration_ms":   report.DurationMS,
		}).Error
}

func (r *hostInspectionRepo) RefreshBatchStatus(ctx context.Context, batchID uint) (*asset.HostInspectionBatch, error) {
	var batch *asset.HostInspectionBatch
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		batch, err = (&hostInspectionRepo{db: tx}).refreshBatchStatus(ctx, batchID)
		return err
	})
	return batch, err
}

// refreshBatchStatus runs inside the caller's transaction and serializes all
// updates to the batch, preventing concurrent finalizers from losing counts.
func (r *hostInspectionRepo) refreshBatchStatus(ctx context.Context, batchID uint) (*asset.HostInspectionBatch, error) {
	if batchID == 0 {
		return nil, nil
	}
	var batch asset.HostInspectionBatch
	if err := r.db.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).First(&batch, batchID).Error; err != nil {
		return nil, err
	}
	var items []*asset.HostInspectionBatchItem
	if err := r.db.WithContext(ctx).Where("batch_id = ?", batchID).Find(&items).Error; err != nil {
		return nil, err
	}
	successCount := 0
	failedCount := 0
	runningCount := 0
	partialCount := 0
	var startedAt *time.Time
	var finishedAt *time.Time
	for _, item := range items {
		if item.StartedAt != nil && (startedAt == nil || item.StartedAt.Before(*startedAt)) {
			t := *item.StartedAt
			startedAt = &t
		}
		if item.FinishedAt != nil && (finishedAt == nil || item.FinishedAt.After(*finishedAt)) {
			t := *item.FinishedAt
			finishedAt = &t
		}
		switch item.Status {
		case asset.HostInspectionStatusSuccess:
			successCount++
		case asset.HostInspectionStatusPartialFailed:
			partialCount++
		case asset.HostInspectionStatusFailed, asset.HostInspectionStatusTimeout, asset.HostInspectionStatusCanceled:
			failedCount++
		default:
			runningCount++
		}
	}
	status := batch.Status
	if batch.Status != asset.HostInspectionStatusPending && batch.Status != asset.HostInspectionStatusRunning {
		// A canceled/finished batch cannot be revived by a late child result.
		status = batch.Status
	} else if len(items) == 0 {
		status = asset.HostInspectionStatusFailed
	} else if runningCount > 0 {
		status = asset.HostInspectionStatusRunning
	} else if failedCount == 0 && partialCount == 0 {
		status = asset.HostInspectionStatusSuccess
	} else if successCount > 0 || partialCount > 0 {
		status = asset.HostInspectionStatusPartialFailed
	} else {
		status = asset.HostInspectionStatusFailed
	}
	updates := map[string]any{
		"status":        status,
		"success_count": successCount,
		"failed_count":  failedCount + partialCount,
		"running_count": runningCount,
		"started_at":    startedAt,
	}
	if runningCount > 0 && (status == asset.HostInspectionStatusPending || status == asset.HostInspectionStatusRunning) {
		updates["finished_at"] = nil
		updates["duration_ms"] = 0
	}
	if runningCount == 0 {
		updates["finished_at"] = finishedAt
		if startedAt != nil && finishedAt != nil {
			updates["duration_ms"] = finishedAt.Sub(*startedAt).Milliseconds()
		}
	}
	if err := r.db.WithContext(ctx).Model(&asset.HostInspectionBatch{}).Where("id = ?", batchID).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := r.db.WithContext(ctx).First(&batch, batchID).Error; err != nil {
		return nil, err
	}
	if err := r.enqueueBatchDeliveries(ctx, &batch); err != nil {
		return nil, err
	}
	return &batch, nil
}
