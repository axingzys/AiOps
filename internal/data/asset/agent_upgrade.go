package asset

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type agentUpgradeRepo struct{ db *gorm.DB }

func NewAgentUpgradeRepo(db *gorm.DB) asset.AgentUpgradeRepo { return &agentUpgradeRepo{db: db} }

func (r *agentUpgradeRepo) CreateBatch(ctx context.Context, batch *asset.AgentUpgradeBatch, items []*asset.AgentUpgradeItem) (*asset.AgentUpgradeBatch, error) {
	// Fast replay path; the unique key also handles simultaneous first submissions.
	existing, err := r.findRequest(ctx, batch)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].HostID < items[j].HostID })
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(batch).Error; err != nil {
			return err
		}
		for _, item := range items {
			item.BatchID = batch.ID
			// Host rows serialize reservation with deploy/reinstall/uninstall, even
			// across server processes. Always lock hosts in ascending order.
			err := reserveAgentHost(tx, item.HostID, item.Owner, nil)
			if errors.Is(err, asset.ErrAgentOperationBusy) || errors.Is(err, gorm.ErrRecordNotFound) {
				now := time.Now()
				item.Status, item.Stage, item.FinishedAt = asset.AgentUpgradeSkipped, "precheck", &now
				item.Message = "主机不存在"
				if errors.Is(err, asset.ErrAgentOperationBusy) {
					item.Message = err.Error()
				}
			} else if err != nil {
				return err
			}
			if err := tx.Create(item).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if existing, replayErr := r.findRequest(ctx, batch); replayErr == nil {
			return existing, nil
		} else if errors.Is(replayErr, asset.ErrAgentUpgradeRequestConflict) {
			return nil, replayErr
		}
		return nil, err
	}
	return batch, nil
}

func (r *agentUpgradeRepo) findRequest(ctx context.Context, batch *asset.AgentUpgradeBatch) (*asset.AgentUpgradeBatch, error) {
	var existing asset.AgentUpgradeBatch
	result := r.db.WithContext(ctx).Where("operator_id = ? AND request_id = ?", batch.OperatorID, batch.RequestID).Limit(1).Find(&existing)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	if existing.RequestHash != batch.RequestHash {
		return nil, asset.ErrAgentUpgradeRequestConflict
	}
	return &existing, nil
}

func (r *agentUpgradeRepo) GetBatch(ctx context.Context, id, operatorID uint) (*asset.AgentUpgradeBatch, []*asset.AgentUpgradeItem, error) {
	var batch asset.AgentUpgradeBatch
	if err := r.db.WithContext(ctx).Where("id = ? AND operator_id = ?", id, operatorID).First(&batch).Error; err != nil {
		return nil, nil, err
	}
	items := make([]*asset.AgentUpgradeItem, 0)
	err := r.db.WithContext(ctx).Where("batch_id = ?", id).Order("id ASC").Find(&items).Error
	return &batch, items, err
}

func (r *agentUpgradeRepo) ListBatches(ctx context.Context, operatorID uint) ([]*asset.AgentUpgradeBatch, error) {
	batches := make([]*asset.AgentUpgradeBatch, 0)
	err := r.db.WithContext(ctx).Where("operator_id = ?", operatorID).
		Order("CASE WHEN EXISTS (SELECT 1 FROM asset_agent_upgrade_items i WHERE i.batch_id = asset_agent_upgrade_batches.id AND i.status IN ('pending', 'running')) THEN 0 ELSE 1 END, id DESC").Limit(20).Find(&batches).Error
	return batches, err
}

func (r *agentUpgradeRepo) ClaimNext(ctx context.Context) (*asset.AgentUpgradeBatch, *asset.AgentUpgradeItem, error) {
	var batch asset.AgentUpgradeBatch
	var item asset.AgentUpgradeItem
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Where("status = ?", asset.AgentUpgradePending).Order("id ASC").Limit(1).Find(&item)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		if err := tx.First(&batch, item.BatchID).Error; err != nil {
			return err
		}
		now := time.Now()
		item.Status, item.Stage, item.Message, item.StartedAt = asset.AgentUpgradeRunning, "precheck", "正在检查心跳、管理通道和回连", &now
		return tx.Save(&item).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return &batch, &item, nil
}

func (r *agentUpgradeRepo) UpdateItem(ctx context.Context, item *asset.AgentUpgradeItem) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&asset.AgentUpgradeItem{}).Where("id = ? AND owner = ? AND status = ?", item.ID, item.Owner, asset.AgentUpgradeRunning).
			Updates(map[string]any{"status": item.Status, "stage": item.Stage, "message": item.Message, "job_id": item.JobID, "finished_at": item.FinishedAt, "updated_at": time.Now()})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("升级任务已结束或执行权已失效")
		}
		if item.Status != asset.AgentUpgradeRunning {
			return tx.Where("host_id = ? AND owner = ?", item.HostID, item.Owner).Delete(&asset.AgentOperationLock{}).Error
		}
		return nil
	})
}

func (r *agentUpgradeRepo) RecoverInterrupted(ctx context.Context, cutoff time.Time) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var items []*asset.AgentUpgradeItem
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Where("status = ? AND started_at < ?", asset.AgentUpgradeRunning, cutoff).Limit(100).Find(&items).Error; err != nil {
			return err
		}
		for _, item := range items {
			now := time.Now()
			item.Status, item.Stage, item.Message, item.FinishedAt = asset.AgentUpgradeFailed, "interrupted", "任务超时或服务中断，请核实主机状态后重试", &now
			if err := tx.Save(item).Error; err != nil {
				return err
			}
			if err := tx.Where("host_id = ? AND owner = ?", item.HostID, item.Owner).Delete(&asset.AgentOperationLock{}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func reserveAgentHost(tx *gorm.DB, hostID uint, owner string, expiresAt *time.Time) error {
	var host asset.Host
	if err := tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).First(&host, hostID).Error; err != nil {
		return err
	}
	var lock asset.AgentOperationLock
	result := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("host_id = ?", hostID).Limit(1).Find(&lock)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		if lock.ExpiresAt == nil || lock.ExpiresAt.After(time.Now()) {
			return asset.ErrAgentOperationBusy
		}
		if err := tx.Delete(&lock).Error; err != nil {
			return err
		}
	}
	return tx.Create(&asset.AgentOperationLock{HostID: hostID, Owner: owner, ExpiresAt: expiresAt}).Error
}

func (r *agentUpgradeRepo) AcquireHost(ctx context.Context, hostID uint, owner string, expiresAt time.Time) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return reserveAgentHost(tx, hostID, owner, &expiresAt) })
}

func (r *agentUpgradeRepo) ReleaseHost(ctx context.Context, hostID uint, owner string) error {
	return r.db.WithContext(ctx).Where("host_id = ? AND owner = ?", hostID, owner).Delete(&asset.AgentOperationLock{}).Error
}
