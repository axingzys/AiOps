package asset

import (
	"context"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func NewSiteGatewayPreflightRepo(db *gorm.DB) assetbiz.SiteGatewayPreflightRepo {
	return &agentSiteGatewayRepo{db: db}
}

func (r *agentSiteGatewayRepo) UpsertSitePreflight(ctx context.Context, record *assetbiz.AgentSitePreflight) error {
	now := record.UpdatedAt
	if now.IsZero() {
		now = time.Now()
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "gateway_id"}, {Name: "host_id"}, {Name: "kind"}},
		DoUpdates: clause.Assignments(map[string]any{
			"status":     record.Status,
			"message":    record.Message,
			"checked_at": record.CheckedAt,
			"updated_at": now,
		}),
	}).Create(record).Error
}

func (r *agentSiteGatewayRepo) ListSitePreflightsByGateway(ctx context.Context, gatewayID uint) ([]assetbiz.AgentSitePreflight, error) {
	var rows []assetbiz.AgentSitePreflight
	err := r.db.WithContext(ctx).Where("gateway_id = ?", gatewayID).Find(&rows).Error
	return rows, err
}

func (r *agentSiteGatewayRepo) ListDesktopPreflights(ctx context.Context) ([]assetbiz.AgentSitePreflight, error) {
	var rows []assetbiz.AgentSitePreflight
	err := r.db.WithContext(ctx).Where("kind = ?", assetbiz.SitePreflightKindDesktop).Find(&rows).Error
	return rows, err
}

func (r *agentSiteGatewayRepo) DeleteSitePreflightsByGateway(ctx context.Context, gatewayID uint) error {
	return r.db.WithContext(ctx).Where("gateway_id = ?", gatewayID).Delete(&assetbiz.AgentSitePreflight{}).Error
}

func (r *agentSiteGatewayRepo) DeleteSitePreflightsByHost(ctx context.Context, hostID uint) error {
	return r.db.WithContext(ctx).Where("host_id = ?", hostID).Delete(&assetbiz.AgentSitePreflight{}).Error
}
