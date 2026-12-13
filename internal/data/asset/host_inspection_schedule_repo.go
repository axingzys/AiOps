package asset

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *hostInspectionRepo) CreateSchedule(ctx context.Context, schedule *asset.HostInspectionSchedule) error {
	return r.db.WithContext(ctx).Create(schedule).Error
}

func (r *hostInspectionRepo) UpdateSchedule(ctx context.Context, schedule *asset.HostInspectionSchedule) error {
	return r.db.WithContext(ctx).Save(schedule).Error
}

func (r *hostInspectionRepo) DeleteSchedule(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&asset.HostInspectionSchedule{}, id).Error
}

func (r *hostInspectionRepo) GetScheduleByID(ctx context.Context, id uint) (*asset.HostInspectionSchedule, error) {
	var schedule asset.HostInspectionSchedule
	if err := r.db.WithContext(ctx).First(&schedule, id).Error; err != nil {
		return nil, err
	}
	return &schedule, nil
}

func (r *hostInspectionRepo) ListSchedules(ctx context.Context, query asset.HostInspectionScheduleQuery) ([]*asset.HostInspectionSchedule, int64, error) {
	var schedules []*asset.HostInspectionSchedule
	var total int64

	db := r.db.WithContext(ctx).Model(&asset.HostInspectionSchedule{})
	if query.CreatedBy > 0 {
		db = db.Where("created_by = ?", query.CreatedBy)
	}
	if query.Enabled != nil {
		db = db.Where("enabled = ?", *query.Enabled)
	}
	if status := strings.TrimSpace(query.Status); status != "" {
		db = db.Where("last_status = ?", status)
	}
	if keyword := strings.TrimSpace(query.Keyword); keyword != "" {
		like := "%" + keyword + "%"
		db = db.Where("name LIKE ? OR cron_expr LIKE ? OR created_by_name LIKE ?", like, like, like)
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
		Find(&schedules).Error
	return schedules, total, err
}

func (r *hostInspectionRepo) ClaimDueSchedule(ctx context.Context, now time.Time) (*asset.HostInspectionSchedule, bool, error) {
	now = now.UTC()
	var schedule asset.HostInspectionSchedule
	claimed := false

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		staleBefore := now.Add(-5 * time.Minute)
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("enabled = ?", true).
			Where("next_run_at IS NOT NULL AND next_run_at <= ?", now).
			Where("(last_status <> ? OR last_status IS NULL OR updated_at < ?)", "dispatching", staleBefore).
			Order("next_run_at ASC, id ASC").
			First(&schedule).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}

		if err := tx.Model(&asset.HostInspectionSchedule{}).
			Where("id = ?", schedule.ID).
			Updates(map[string]any{
				"last_status": "dispatching",
				"last_run_at": now,
				"last_error":  "",
			}).Error; err != nil {
			return err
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

	lastRunAt := now
	schedule.LastStatus = "dispatching"
	schedule.LastRunAt = &lastRunAt
	schedule.LastError = ""
	return &schedule, true, nil
}

func (r *hostInspectionRepo) UpdateScheduleRunResult(ctx context.Context, scheduleID uint, batchID uint, lastRunAt time.Time, nextRunAt *time.Time, status string, errorMessage string) error {
	lastRunAt = lastRunAt.UTC()
	if nextRunAt != nil {
		nextRunAtUTC := nextRunAt.UTC()
		nextRunAt = &nextRunAtUTC
	}
	update := func(tx *gorm.DB) error {
		return tx.Model(&asset.HostInspectionSchedule{}).Where("id = ?", scheduleID).Updates(map[string]any{
			"last_batch_id": batchID, "last_run_at": lastRunAt, "next_run_at": nextRunAt,
			"last_status": status, "last_error": errorMessage,
		}).Error
	}
	if batchID > 0 && (status == asset.HostInspectionStatusPending || status == asset.HostInspectionStatusRunning) {
		// A short batch may finish before the scheduler records its ID. Use the
		// same batch-before-schedule lock order as finalization so a stale pending
		// response cannot overwrite the completed result.
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var batch asset.HostInspectionBatch
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&batch, batchID).Error; err != nil {
				return err
			}
			status, errorMessage = batch.Status, batch.ErrorMessage
			return update(tx)
		})
	}
	return update(r.db.WithContext(ctx))
}

func (r *hostInspectionRepo) ListCompletedUnnotifiedSchedules(ctx context.Context, limit int) ([]*asset.HostInspectionSchedule, error) {
	if limit <= 0 {
		limit = 50
	}

	var schedules []*asset.HostInspectionSchedule
	err := r.db.WithContext(ctx).
		Model(&asset.HostInspectionSchedule{}).
		Joins("JOIN asset_host_inspection_batches b ON b.id = asset_host_inspection_schedules.last_batch_id").
		Where("(asset_host_inspection_schedules.notify_enabled = ? OR asset_host_inspection_schedules.notify_email_report_enabled = ?)", true, true).
		Where("asset_host_inspection_schedules.last_batch_id > 0").
		Where("asset_host_inspection_schedules.last_notified_batch_id <> asset_host_inspection_schedules.last_batch_id").
		Where("b.status IN ?", []string{
			asset.HostInspectionStatusSuccess,
			asset.HostInspectionStatusPartialFailed,
			asset.HostInspectionStatusFailed,
			asset.HostInspectionStatusTimeout,
			asset.HostInspectionStatusCanceled,
		}).
		Order("b.finished_at ASC, b.id ASC").
		Limit(limit).
		Find(&schedules).Error
	return schedules, err
}

func (r *hostInspectionRepo) UpdateScheduleNotifyResult(ctx context.Context, scheduleID uint, batchID uint, status string, errorMessage string) error {
	return r.db.WithContext(ctx).Model(&asset.HostInspectionSchedule{}).
		Where("id = ?", scheduleID).
		Updates(map[string]any{
			"last_notified_batch_id": batchID,
			"last_notify_status":     status,
			"last_notify_error":      errorMessage,
		}).Error
}

func (r *hostInspectionRepo) ListBatchesByScheduleID(ctx context.Context, scheduleID uint, query asset.HostInspectionBatchQuery) ([]*asset.HostInspectionBatch, int64, error) {
	var batches []*asset.HostInspectionBatch
	var total int64

	db := r.db.WithContext(ctx).Model(&asset.HostInspectionBatch{}).
		Where("schedule_id = ?", scheduleID)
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
