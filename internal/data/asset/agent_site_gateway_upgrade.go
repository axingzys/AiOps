package asset

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func NewSiteGatewayUpgradeRepo(db *gorm.DB) assetbiz.SiteGatewayUpgradeRepo {
	return &agentSiteGatewayRepo{db: db}
}

func (r *agentSiteGatewayRepo) ListGatewayUpgrades(ctx context.Context) (map[uint]assetbiz.AgentSiteGatewayUpgrade, error) {
	var rows []assetbiz.AgentSiteGatewayUpgrade
	if err := r.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	jobs := make(map[uint]assetbiz.AgentSiteGatewayUpgrade, len(rows))
	for _, row := range rows {
		jobs[row.GatewayID] = row
	}
	return jobs, nil
}

func (r *agentSiteGatewayRepo) ListGatewayUpgradeHistory(ctx context.Context, id uint, limit int) ([]assetbiz.AgentSiteGatewayUpgrade, error) {
	jobs := make([]assetbiz.AgentSiteGatewayUpgrade, 0, limit)
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var latest assetbiz.AgentSiteGatewayUpgrade
		if err := tx.Where("gateway_id = ?", id).Take(&latest).Error; err == nil {
			jobs = append(jobs, latest)
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var history []assetbiz.AgentSiteGatewayUpgradeHistory
		if err := tx.Where("gateway_id = ? AND id <> ?", id, latest.ID).
			Order("requested_at DESC, id DESC").Limit(limit - len(jobs)).Find(&history).Error; err != nil {
			return err
		}
		for _, row := range history {
			var job assetbiz.AgentSiteGatewayUpgrade
			if err := json.Unmarshal(row.Snapshot, &job); err != nil {
				return err
			}
			jobs = append(jobs, job)
		}
		return nil
	})
	return jobs, err
}

func (r *agentSiteGatewayRepo) UpdateGatewayUpgrade(ctx context.Context, id uint, hash *string,
	update func(*assetbiz.AgentSiteGateway, *assetbiz.AgentSiteGatewayUpgrade) (bool, error)) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var gateway assetbiz.AgentSiteGateway
		query := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND enabled = ?", id, true)
		if hash != nil {
			query = query.Where("runtime_hash = ?", *hash)
		}
		if err := query.Take(&gateway).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return assetbiz.ErrSiteGatewayUnauthorized
			}
			return err
		}
		var job assetbiz.AgentSiteGatewayUpgrade
		err := tx.Where("gateway_id = ?", id).Take(&job).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		previous := job
		previousSeen := gateway.UpdaterSeenAt
		save, err := update(&gateway, &job)
		if err != nil {
			return err
		}
		if gateway.UpdaterSeenAt != previousSeen {
			if err := tx.Model(&gateway).Updates(map[string]any{
				"updater_seen_at": gateway.UpdaterSeenAt, "updater_key": gateway.UpdaterKey,
			}).Error; err != nil {
				return err
			}
		}
		if !save {
			return nil
		}
		if previous.ID != "" && previous.ID != job.ID {
			snapshot, err := json.Marshal(previous)
			if err != nil {
				return err
			}
			archived := assetbiz.AgentSiteGatewayUpgradeHistory{
				ID: previous.ID, GatewayID: id, RequestedAt: previous.RequestedAt, Snapshot: snapshot,
			}
			if err := tx.Create(&archived).Error; err != nil {
				return err
			}
		}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&job).Error
	})
}

func (r *agentSiteGatewayRepo) GatewayUpgradePackageAllowed(ctx context.Context, id uint, hash, task, digest string, after time.Time) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&assetbiz.AgentSiteGatewayUpgrade{}).
		Joins("JOIN asset_agent_site_gateways AS gateway ON gateway.id = asset_agent_site_gateway_upgrades.gateway_id").
		Where("gateway.id = ? AND gateway.runtime_hash = ? AND gateway.enabled = ?", id, hash, true).
		Where("asset_agent_site_gateway_upgrades.id = ? AND digest = ? AND status = ? AND requested_at > ?",
			task, digest, agentgateway.UpgradeDownloading, after).Count(&count).Error
	return count == 1, err
}
