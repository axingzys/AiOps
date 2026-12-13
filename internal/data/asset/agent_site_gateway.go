package asset

import (
	"context"
	"errors"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type agentSiteGatewayRepo struct{ db *gorm.DB }

func NewAgentSiteGatewayRepo(db *gorm.DB) assetbiz.AgentSiteGatewayRepo {
	return &agentSiteGatewayRepo{db: db}
}

func (r *agentSiteGatewayRepo) ListGateways(ctx context.Context) ([]assetbiz.AgentSiteGateway, error) {
	var rows []assetbiz.AgentSiteGateway
	err := r.db.WithContext(ctx).Order("id DESC").Find(&rows).Error
	return rows, err
}

func (r *agentSiteGatewayRepo) GetGateway(ctx context.Context, id uint) (*assetbiz.AgentSiteGateway, error) {
	var row assetbiz.AgentSiteGateway
	err := r.db.WithContext(ctx).First(&row, id).Error
	return &row, err
}

func (r *agentSiteGatewayRepo) CreateGateway(ctx context.Context, gateway *assetbiz.AgentSiteGateway) error {
	return r.db.WithContext(ctx).Create(gateway).Error
}

func (r *agentSiteGatewayRepo) UpdateGatewayMetadata(ctx context.Context, id uint, name string, defaultGroupID uint) error {
	result := r.db.WithContext(ctx).Model(&assetbiz.AgentSiteGateway{}).Where("id = ?", id).Updates(map[string]any{
		"name":             name,
		"default_group_id": defaultGroupID,
	})
	return gatewayChanged(result, assetbiz.ErrSiteGatewayNotFound)
}

func (r *agentSiteGatewayRepo) SetGatewayEnrollment(ctx context.Context, id uint, hash string, until time.Time) error {
	result := r.db.WithContext(ctx).Model(&assetbiz.AgentSiteGateway{}).Where("id = ? AND enabled = ?", id, true).
		Updates(map[string]any{"enrollment_hash": hash, "enrollment_until": until})
	return gatewayChanged(result, gorm.ErrRecordNotFound)
}

func (r *agentSiteGatewayRepo) SetGatewayEnabled(ctx context.Context, id uint, enabled bool) error {
	updates := map[string]any{"enabled": enabled}
	if !enabled {
		updates["last_seen_at"] = nil
		updates["enrollment_hash"] = nil
		updates["enrollment_until"] = nil
	}
	return r.db.WithContext(ctx).Model(&assetbiz.AgentSiteGateway{}).Where("id = ?", id).Updates(updates).Error
}

func (r *agentSiteGatewayRepo) DeleteGateway(ctx context.Context, id uint) error {
	now := time.Now()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row assetbiz.AgentSiteGateway
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&row, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return assetbiz.ErrSiteGatewayNotFound
			}
			return err
		}
		if row.Enabled {
			return assetbiz.ErrSiteGatewayEnabled
		}
		if row.SelfHostID != nil {
			return assetbiz.ErrSiteGatewayHasSelfHost
		}
		var hostCount int64
		if err := tx.Model(&assetbiz.Host{}).Where("agent_site_gateway_id = ?", id).Count(&hostCount).Error; err != nil {
			return err
		}
		if hostCount > 0 {
			return assetbiz.ErrSiteGatewayHasHosts
		}
		var upgrade assetbiz.AgentSiteGatewayUpgrade
		err := tx.Where("gateway_id = ?", id).Take(&upgrade).Error
		if err == nil {
			if upgrade.BlocksDelete(now) {
				return assetbiz.ErrSiteGatewayUpgradeActive
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := tx.Where("gateway_id = ?", id).Delete(&assetbiz.AgentSiteTask{}).Error; err != nil {
			return err
		}
		if err := tx.Where("gateway_id = ?", id).Delete(&assetbiz.AgentSitePreflight{}).Error; err != nil {
			return err
		}
		if err := tx.Where("gateway_id = ?", id).Delete(&assetbiz.AgentSiteGatewayUpgrade{}).Error; err != nil {
			return err
		}
		if err := tx.Where("gateway_id = ?", id).Delete(&assetbiz.AgentSiteGatewayUpgradeHistory{}).Error; err != nil {
			return err
		}
		result := tx.Where("id = ? AND enabled = ?", id, false).Delete(&assetbiz.AgentSiteGateway{})
		return gatewayChanged(result, assetbiz.ErrSiteGatewayNotFound)
	})
}

func (r *agentSiteGatewayRepo) RedeemGatewayEnrollment(ctx context.Context, enrollment, runtime, siteURL string, now time.Time) (*assetbiz.AgentSiteGateway, error) {
	var row assetbiz.AgentSiteGateway
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("enabled = ? AND enrollment_hash = ? AND enrollment_until > ?", true, enrollment, now).
			Take(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return assetbiz.ErrSiteGatewayUnauthorized
			}
			return err
		}
		if siteURL != "" && siteURL != row.URL {
			return assetbiz.ErrSiteGatewayAddressMismatch
		}
		return tx.Model(&row).Updates(map[string]any{
			"runtime_hash": runtime, "enrollment_hash": nil, "enrollment_until": nil, "last_seen_at": nil,
		}).Error
	})
	return &row, err
}

func (r *agentSiteGatewayRepo) AuthenticateGateway(ctx context.Context, hash string) (*assetbiz.AgentSiteGateway, error) {
	var row assetbiz.AgentSiteGateway
	err := r.db.WithContext(ctx).Where("runtime_hash = ? AND enabled = ?", hash, true).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = assetbiz.ErrSiteGatewayUnauthorized
	}
	return &row, err
}

func (r *agentSiteGatewayRepo) TouchGateway(ctx context.Context, id uint, hash, version string, now time.Time) error {
	result := r.db.WithContext(ctx).Model(&assetbiz.AgentSiteGateway{}).
		Where("id = ? AND runtime_hash = ? AND enabled = ?", id, hash, true).
		Updates(map[string]any{"last_seen_at": now, "version": version})
	return gatewayChanged(result, assetbiz.ErrSiteGatewayUnauthorized)
}

func (r *agentSiteGatewayRepo) CountGatewayHosts(ctx context.Context, id uint) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&assetbiz.Host{}).Where("agent_site_gateway_id = ?", id).Count(&count).Error
	return count, err
}

func (r *agentSiteGatewayRepo) ListGatewayHosts(ctx context.Context, id uint) ([]assetbiz.Host, error) {
	var rows []assetbiz.Host
	err := r.db.WithContext(ctx).Select("id", "name", "ip", "os_type", "desktop_enabled", "agent_id", "agent_port", "agent_last_report_at", "agent_site_gateway_id").
		Where("agent_site_gateway_id = ?", id).Order("id ASC").Find(&rows).Error
	return rows, err
}

func (r *agentSiteGatewayRepo) BindGatewayHost(ctx context.Context, hostID, gatewayID uint) error {
	var boundAt *time.Time
	if gatewayID != 0 {
		now := time.Now()
		boundAt = &now
	}
	return r.db.WithContext(ctx).Model(&assetbiz.Host{}).Where("id = ?", hostID).Updates(map[string]any{
		"agent_site_gateway_id": gatewayID, "agent_site_gateway_bound_at": boundAt,
	}).Error
}

func (r *agentSiteGatewayRepo) CreateSiteTask(ctx context.Context, task *assetbiz.AgentSiteTask) error {
	return r.db.WithContext(ctx).Create(task).Error
}

func (r *agentSiteGatewayRepo) ClaimSiteTask(ctx context.Context, gatewayID uint, hash string, now time.Time) (*assetbiz.AgentSiteTask, error) {
	var task assetbiz.AgentSiteTask
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("gateway_id = ? AND status = ? AND deadline > ?", gatewayID, "pending", now).
			Order("id ASC").Take(&task).Error; err != nil {
			return err
		}
		return tx.Model(&task).Updates(map[string]any{"status": "running", "lease_hash": hash}).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &task, err
}

func (r *agentSiteGatewayRepo) GetSiteTask(ctx context.Context, id uint) (*assetbiz.AgentSiteTask, error) {
	var task assetbiz.AgentSiteTask
	err := r.db.WithContext(ctx).First(&task, id).Error
	return &task, err
}

func (r *agentSiteGatewayRepo) CompleteSiteTask(ctx context.Context, gatewayID, taskID uint, hash, status, message string, snapshot []byte, now time.Time) error {
	result := r.db.WithContext(ctx).Model(&assetbiz.AgentSiteTask{}).
		Where("id = ? AND gateway_id = ? AND lease_hash = ? AND status = ? AND deadline > ?", taskID, gatewayID, hash, "running", now).
		Updates(map[string]any{"status": status, "error": message, "snapshot": snapshot})
	return gatewayChanged(result, assetbiz.ErrSiteTaskLease)
}

func (r *agentSiteGatewayRepo) DeleteExpiredSiteTasks(ctx context.Context, cutoff time.Time) error {
	return r.db.WithContext(ctx).Where("deadline < ?", cutoff).Delete(&assetbiz.AgentSiteTask{}).Error
}

func gatewayChanged(result *gorm.DB, missing error) error {
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return missing
	}
	return nil
}
