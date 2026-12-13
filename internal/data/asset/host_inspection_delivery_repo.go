package asset

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *hostInspectionRepo) enqueueBatchDeliveries(ctx context.Context, batch *asset.HostInspectionBatch) error {
	rows, err := asset.BuildHostInspectionDeliveries(batch, time.Now().UTC())
	if err != nil {
		return err
	}
	if len(rows) > 0 {
		if err := r.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error; err != nil {
			return err
		}
	}
	// Last status is only a summary. Each batch has its own durable delivery rows.
	if batch.ScheduleID > 0 && batch.Status != asset.HostInspectionStatusPending && batch.Status != asset.HostInspectionStatusRunning {
		return r.db.WithContext(ctx).Model(&asset.HostInspectionSchedule{}).Where("id = ? AND last_batch_id = ?", batch.ScheduleID, batch.ID).Updates(map[string]any{"last_status": batch.Status}).Error
	}
	return nil
}

func (r *hostInspectionRepo) ClaimDelivery(ctx context.Context, now time.Time) (*asset.HostInspectionDelivery, bool, error) {
	var row asset.HostInspectionDelivery
	claimed := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// A crashed final attempt becomes a visible failed record instead of a
		// permanently sending row. No successful delivery can enter this predicate.
		if err := tx.Model(&asset.HostInspectionDelivery{}).Where("status = ? AND lease_until <= ? AND attempts >= max_attempts", asset.HostInspectionDeliverySending, now).Updates(map[string]any{"status": asset.HostInspectionDeliveryFailed, "lease_until": nil, "claim_token": "", "next_attempt_at": nil, "error_message": "发送进程中断，已达到自动重试上限，请人工确认后重试"}).Error; err != nil {
			return err
		}
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Where("attempts < max_attempts AND ((status IN ? AND next_attempt_at <= ?) OR (status = ? AND lease_until <= ?))", []string{asset.HostInspectionDeliveryPending, asset.HostInspectionDeliveryFailed}, now, asset.HostInspectionDeliverySending, now).Order("id ASC").First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		token := make([]byte, 24)
		if _, err := rand.Read(token); err != nil {
			return err
		}
		row.ClaimToken = hex.EncodeToString(token)
		row.Status = asset.HostInspectionDeliverySending
		row.Attempts++
		row.LastAttemptAt = &now
		until := now.Add(asset.HostInspectionDeliveryLease)
		row.LeaseUntil = &until
		row.NextAttemptAt = nil
		if err := tx.Save(&row).Error; err != nil {
			return err
		}
		claimed = true
		return nil
	})
	return &row, claimed, err
}

func (r *hostInspectionRepo) RenewDeliveryLease(ctx context.Context, id uint, token string, now time.Time) (bool, error) {
	result := r.db.WithContext(ctx).Model(&asset.HostInspectionDelivery{}).Where("id = ? AND status = ? AND claim_token = ? AND lease_until > ?", id, asset.HostInspectionDeliverySending, token, now).Update("lease_until", now.Add(asset.HostInspectionDeliveryLease))
	return result.RowsAffected == 1, result.Error
}

func (r *hostInspectionRepo) FinishDelivery(ctx context.Context, id uint, token string, now time.Time, errorMessage string, next *time.Time) (bool, error) {
	updated := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row asset.HostInspectionDelivery
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&row, id).Error; err != nil {
			return err
		}
		if row.Status != asset.HostInspectionDeliverySending || row.ClaimToken != token || row.LeaseUntil == nil || !row.LeaseUntil.After(now) {
			return nil
		}
		row.Status = asset.HostInspectionDeliverySuccess
		row.SentAt = &now
		row.NextAttemptAt = nil
		row.ErrorMessage = errorMessage
		row.LeaseUntil = nil
		row.ClaimToken = ""
		if errorMessage != "" {
			row.Status = asset.HostInspectionDeliveryFailed
			row.SentAt = nil
			if row.Attempts < row.MaxAttempts {
				row.NextAttemptAt = next
			}
		}
		if err := tx.Save(&row).Error; err != nil {
			return err
		}
		updated = true
		if row.ScheduleID == 0 {
			return nil
		}
		var pending int64
		if err := tx.Model(&asset.HostInspectionDelivery{}).Where("batch_id = ? AND status <> ?", row.BatchID, asset.HostInspectionDeliverySuccess).Count(&pending).Error; err != nil {
			return err
		}
		status := asset.HostInspectionDeliverySuccess
		if pending > 0 {
			status = asset.HostInspectionDeliveryPending
		}
		if errorMessage != "" {
			status = asset.HostInspectionDeliveryFailed
		}
		return tx.Model(&asset.HostInspectionSchedule{}).Where("id = ? AND last_batch_id = ?", row.ScheduleID, row.BatchID).Updates(map[string]any{"last_notified_batch_id": row.BatchID, "last_notify_status": status, "last_notify_error": errorMessage}).Error
	})
	return updated && err == nil, err
}
func (r *hostInspectionRepo) ListDeliveries(ctx context.Context, query asset.HostInspectionDeliveryQuery) ([]*asset.HostInspectionDelivery, int64, error) {
	rows := []*asset.HostInspectionDelivery{}
	var total int64
	db := r.db.WithContext(ctx).Model(&asset.HostInspectionDelivery{}).Where("operator_id = ?", query.OperatorID)
	if query.BatchID > 0 {
		db = db.Where("batch_id = ?", query.BatchID)
	}
	if query.Status != "" {
		db = db.Where("status = ?", query.Status)
	}
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if query.Page < 1 {
		query.Page = 1
	}
	if query.PageSize < 1 {
		query.PageSize = 20
	}
	if query.PageSize > 100 {
		query.PageSize = 100
	}
	err := db.Order("id DESC").Offset((query.Page - 1) * query.PageSize).Limit(query.PageSize).Find(&rows).Error
	return rows, total, err
}
func (r *hostInspectionRepo) GetDelivery(ctx context.Context, id uint) (*asset.HostInspectionDelivery, error) {
	var row asset.HostInspectionDelivery
	err := r.db.WithContext(ctx).First(&row, id).Error
	return &row, err
}
func (r *hostInspectionRepo) RetryDelivery(ctx context.Context, id, operatorID uint, now time.Time) (bool, error) {
	// A single compare-and-set enforces both ownership and terminal failure. An
	// operator cannot reset a successful/sending delivery or change its payload.
	result := r.db.WithContext(ctx).Model(&asset.HostInspectionDelivery{}).Where("id = ? AND operator_id = ? AND status = ? AND batch_id IN (SELECT id FROM asset_host_inspection_batches WHERE operator_id = ? AND deleted_at IS NULL)", id, operatorID, asset.HostInspectionDeliveryFailed, operatorID).Updates(map[string]any{"status": asset.HostInspectionDeliveryPending, "max_attempts": gorm.Expr("attempts + ?", asset.HostInspectionDeliveryMaxAttempts), "next_attempt_at": now, "error_message": "", "claim_token": "", "lease_until": nil})
	return result.RowsAffected == 1, result.Error
}
