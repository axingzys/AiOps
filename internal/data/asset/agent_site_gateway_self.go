package asset

import (
	"context"
	"errors"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const unboundSiteGatewaySelf = "NOT EXISTS (SELECT 1 FROM asset_agent_site_gateways WHERE self_host_id = hosts.id)"

func (r *agentSiteGatewayRepo) SetSelfHost(ctx context.Context, gatewayID, hostID uint) (uint, error) {
	var previousHostID uint
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var gateway assetbiz.AgentSiteGateway
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&gateway, gatewayID).Error; err != nil {
			return err
		}
		var binding *uint
		if hostID != 0 {
			if gateway.SelfHostID != nil && *gateway.SelfHostID == hostID {
				return nil
			}
			if !gateway.Enabled {
				return assetbiz.ErrSiteGatewayUnauthorized
			}
			var host assetbiz.Host
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&host, hostID).Error; err != nil {
				return err
			}
			var agentCount int64
			if err := tx.Model(&assetbiz.AssetAgent{}).Where("host_id = ?", hostID).Count(&agentCount).Error; err != nil {
				return err
			}
			if host.AgentSiteGatewayID != 0 || agentCount > 0 {
				return assetbiz.ErrGatewaySelfHostInUse
			}
			var otherGatewayCount int64
			if err := tx.Model(&assetbiz.AgentSiteGateway{}).Where("self_host_id = ?", hostID).Count(&otherGatewayCount).Error; err != nil {
				return err
			}
			if otherGatewayCount > 0 {
				return assetbiz.ErrGatewaySelfHostInUse
			}
			binding = &hostID
		}
		if gateway.SelfHostID != nil {
			previousHostID = *gateway.SelfHostID
		}
		result := tx.Model(&gateway).Updates(map[string]any{
			"self_host_id": binding, "self_report_at": nil, "self_requested_at": nil,
		})
		if errors.Is(result.Error, gorm.ErrDuplicatedKey) {
			return assetbiz.ErrGatewaySelfHostInUse
		}
		return result.Error
	})
	return previousHostID, err
}

func (r *agentSiteGatewayRepo) ListSelfGateways(ctx context.Context, hostIDs []uint) ([]assetbiz.AgentSiteGateway, error) {
	var rows []assetbiz.AgentSiteGateway
	// Only select display fields for host readers, which include non-admin users.
	err := r.db.WithContext(ctx).Select("id", "name", "enabled", "last_seen_at", "self_host_id", "self_report_at").
		Where("self_host_id IN ?", hostIDs).Find(&rows).Error
	return rows, err
}

func (r *agentSiteGatewayRepo) RequestSelfCollection(ctx context.Context, gatewayID, hostID uint, now time.Time) error {
	query := r.db.WithContext(ctx).Model(&assetbiz.AgentSiteGateway{}).
		Where("id = ? AND enabled = ? AND self_host_id = ?", gatewayID, true, hostID)
	result := query.Session(&gorm.Session{}).
		Update("self_requested_at", gorm.Expr("CASE WHEN self_requested_at > ? THEN self_requested_at ELSE ? END", now, now))
	if result.Error != nil || result.RowsAffected > 0 {
		return result.Error
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return assetbiz.ErrGatewaySelfHost
	}
	return nil
}

func (r *agentSiteGatewayRepo) SaveSelfReport(ctx context.Context, gateway *assetbiz.AgentSiteGateway, host *assetbiz.Host, inventory *assetbiz.AssetHostInventory, now time.Time) error {
	if gateway.RuntimeHash == nil {
		return assetbiz.ErrSiteGatewayUnauthorized
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current assetbiz.AgentSiteGateway
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("runtime_hash = ? AND enabled = ?", *gateway.RuntimeHash, true).First(&current, gateway.ID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return assetbiz.ErrSiteGatewayUnauthorized
		}
		if err != nil {
			return err
		}
		if current.SelfHostID == nil || *current.SelfHostID != host.ID {
			return assetbiz.ErrGatewaySelfHost
		}
		if current.SelfReportAt != nil && !now.After(*current.SelfReportAt) {
			return nil
		}
		fields := append([]string{"PrimaryPrivateIP"}, hostCollectionFields...)
		result := tx.Model(host).Where("agent_site_gateway_id = 0").Select(fields).Updates(host)
		if err := gatewayChanged(result, assetbiz.ErrGatewaySelfHost); err != nil {
			return err
		}
		if err := NewAssetHostInventoryRepo(tx).Upsert(ctx, inventory); err != nil {
			return err
		}
		return tx.Model(&current).Update("self_report_at", now).Error
	})
}
