package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

type metadataTaskRepo struct{ db *gorm.DB }

func NewMetadataTaskRepo(db *gorm.DB) dbbiz.MetadataTaskRepo { return &metadataTaskRepo{db} }
func (r *metadataTaskRepo) Enqueue(ctx context.Context, items []*dbbiz.DatabaseMetadataTask) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return tx.CreateInBatches(items, 100).Error })
}
func (r *metadataTaskRepo) List(ctx context.Context, id uint, batch string) ([]*dbbiz.DatabaseMetadataTask, error) {
	tx := r.db.WithContext(ctx).Where("instance_id = ?", id)
	if batch == "" {
		var latest dbbiz.DatabaseMetadataTask
		err := tx.Order("id DESC").Take(&latest).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return []*dbbiz.DatabaseMetadataTask{}, nil
		}
		if err != nil {
			return nil, err
		}
		batch = latest.BatchID
	}
	items := []*dbbiz.DatabaseMetadataTask{}
	err := r.db.WithContext(ctx).Where("instance_id = ? AND batch_id = ?", id, batch).Order("id").Limit(500).Find(&items).Error
	return items, err
}
func (r *metadataTaskRepo) Claim(ctx context.Context) (*dbbiz.DatabaseMetadataTask, error) {
	var task dbbiz.DatabaseMetadataTask
	err := r.db.WithContext(ctx).Session(&gorm.Session{Logger: r.db.Logger.LogMode(logger.Warn)}).Transaction(func(tx *gorm.DB) error {
		// Use the control database clock, never worker wall clocks.
		result := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Where("status = 'queued' OR (status = 'running' AND lease_until < CURRENT_TIMESTAMP(3))").Order("id").Limit(1).Find(&task)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		task.Token = uuid.NewString()
		task.Attempts++
		task.Status = "running"
		task.Progress = 10
		task.Message = "正在采集结构"
		return tx.Model(&task).Updates(map[string]any{"token": task.Token, "attempts": task.Attempts, "status": "running", "progress": 10, "message": task.Message, "started_at": gorm.Expr("CURRENT_TIMESTAMP(3)"), "finished_at": nil, "lease_until": gorm.Expr("DATE_ADD(CURRENT_TIMESTAMP(3), INTERVAL 120 SECOND)")}).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &task, err
}
func (r *metadataTaskRepo) UpdateTask(ctx context.Context, t *dbbiz.DatabaseMetadataTask, status string, progress int, message string) (bool, error) {
	values := map[string]any{"status": status, "progress": gorm.Expr("GREATEST(progress, ?)", progress), "message": message, "lease_until": gorm.Expr("DATE_ADD(CURRENT_TIMESTAMP(3), INTERVAL 120 SECOND)")}
	if status != "running" {
		values["finished_at"] = gorm.Expr("CURRENT_TIMESTAMP(3)")
		values["lease_until"] = nil
	}
	result := r.db.WithContext(ctx).Model(&dbbiz.DatabaseMetadataTask{}).Where("id = ? AND token = ? AND status = 'running' AND lease_until > CURRENT_TIMESTAMP(3)", t.ID, t.Token).Updates(values)
	return result.RowsAffected == 1, result.Error
}
func (r *metadataTaskRepo) Retry(ctx context.Context, id uint, batch string, ids []uint, operator uint) error {
	if len(ids) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Model(&dbbiz.DatabaseMetadataTask{}).Where("instance_id = ? AND batch_id = ? AND id IN ? AND status = 'failed'", id, batch, ids).Updates(map[string]any{"status": "queued", "progress": 0, "message": "等待重试", "operator_id": operator, "finished_at": nil, "lease_until": nil, "token": ""}).Error
}
func (r *metadataTaskRepo) AcquireLease(ctx context.Context, key, token string, ttl time.Duration) (bool, error) {
	ok := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// INSERT IGNORE creates only the initial row; the lock serializes acquisitions.
		if err := tx.Exec("INSERT IGNORE INTO database_metadata_leases (`key`,token,expires_at) VALUES (?, '', CURRENT_TIMESTAMP(3))", key).Error; err != nil {
			return err
		}
		var lease dbbiz.DatabaseMetadataLease
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("`key` = ?", key).Take(&lease).Error; err != nil {
			return err
		}
		res := tx.Model(&dbbiz.DatabaseMetadataLease{}).Where("`key` = ? AND expires_at <= CURRENT_TIMESTAMP(3)", key).Updates(map[string]any{"token": token, "expires_at": gorm.Expr("DATE_ADD(CURRENT_TIMESTAMP(3), INTERVAL ? SECOND)", int(ttl.Seconds()))})
		ok = res.RowsAffected == 1
		return res.Error
	})
	return ok, err
}
func (r *metadataTaskRepo) RenewLease(ctx context.Context, key, token string, ttl time.Duration) (bool, error) {
	res := r.db.WithContext(ctx).Model(&dbbiz.DatabaseMetadataLease{}).Where("`key` = ? AND token = ? AND expires_at > CURRENT_TIMESTAMP(3)", key, token).Update("expires_at", gorm.Expr("DATE_ADD(CURRENT_TIMESTAMP(3), INTERVAL ? SECOND)", int(ttl.Seconds())))
	return res.RowsAffected == 1, res.Error
}
func (r *metadataTaskRepo) ReleaseLease(ctx context.Context, key, token string) error {
	return r.db.WithContext(ctx).Model(&dbbiz.DatabaseMetadataLease{}).Where("`key` = ? AND token = ?", key, token).Update("expires_at", gorm.Expr("CURRENT_TIMESTAMP(3)")).Error
}
func checkMetadataLease(ctx context.Context, tx *gorm.DB) error {
	lease := dbbiz.MetadataLeaseFromContext(ctx)
	if lease.Key == "" {
		return nil
	}
	var record dbbiz.DatabaseMetadataLease
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("`key` = ? AND token = ? AND expires_at > CURRENT_TIMESTAMP(3)", lease.Key, lease.Token).Take(&record).Error; err != nil {
		return fmt.Errorf("同步租约已失效，保留原结构快照: %w", err)
	}
	return ctx.Err()
}
