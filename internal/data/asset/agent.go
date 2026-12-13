package asset

import (
	"context"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type assetAgentRepo struct {
	db *gorm.DB
}

func NewAssetAgentRepo(db *gorm.DB) asset.AssetAgentRepo {
	return &assetAgentRepo{db: db}
}

func (r *assetAgentRepo) Create(ctx context.Context, agentModel *asset.AssetAgent) error {
	return r.db.WithContext(ctx).Create(agentModel).Error
}

func (r *assetAgentRepo) Update(ctx context.Context, agentModel *asset.AssetAgent) error {
	return r.db.WithContext(ctx).Save(agentModel).Error
}

func (r *assetAgentRepo) GetByHostID(ctx context.Context, hostID uint) (*asset.AssetAgent, error) {
	var item asset.AssetAgent
	if err := r.db.WithContext(ctx).Where("host_id = ?", hostID).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *assetAgentRepo) GetByAgentID(ctx context.Context, agentID string) (*asset.AssetAgent, error) {
	var item asset.AssetAgent
	if err := r.db.WithContext(ctx).Where("agent_id = ?", agentID).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *assetAgentRepo) List(ctx context.Context, filter asset.AgentListQuery) ([]*asset.AssetAgent, int64, error) {
	var (
		list  []*asset.AssetAgent
		total int64
	)

	query := r.db.WithContext(ctx).Model(&asset.AssetAgent{}).
		Joins("JOIN hosts ON hosts.id = asset_agents.host_id AND hosts.deleted_at IS NULL")
	if filter.Keyword != "" {
		keyword := "%" + filter.Keyword + "%"
		query = query.Where(
			"hosts.name LIKE ? OR hosts.ip LIKE ? OR hosts.primary_private_ip LIKE ? OR hosts.primary_public_ip LIKE ? OR asset_agents.agent_id LIKE ?",
			keyword, keyword, keyword, keyword, keyword,
		)
	}
	if filter.AccessibleHostIDs != nil {
		if len(filter.AccessibleHostIDs) == 0 {
			return []*asset.AssetAgent{}, 0, nil
		}
		query = query.Where("asset_agents.host_id IN ?", filter.AccessibleHostIDs)
	}
	if filter.Status != "" {
		switch filter.Status {
		case asset.AgentStatusRunning:
			query = query.Where("asset_agents.status = ? AND asset_agents.last_heartbeat_at IS NOT NULL AND asset_agents.last_heartbeat_at >= ?", asset.AgentStatusRunning, filter.HeartbeatCutoff)
		case asset.AgentStatusOffline:
			query = query.Where("asset_agents.status = ? OR (asset_agents.status = ? AND (asset_agents.last_heartbeat_at IS NULL OR asset_agents.last_heartbeat_at < ?))", asset.AgentStatusOffline, asset.AgentStatusRunning, filter.HeartbeatCutoff)
		default:
			query = query.Where("asset_agents.status = ?", filter.Status)
		}
	}
	if filter.VersionStatus != "" {
		// Use the same version precedence and case-sensitive comparison as Agent governance.
		const version = "CAST(COALESCE(NULLIF(TRIM(asset_agents.version), ''), TRIM(hosts.agent_version), '') AS BINARY)"
		switch filter.VersionStatus {
		case asset.AgentVersionStatusCurrent:
			query = query.Where(version+" = ?", filter.CurrentVersion)
		case asset.AgentVersionStatusOutdated:
			query = query.Where(version+" <> '' AND "+version+" <> ?", filter.CurrentVersion)
		case asset.AgentVersionStatusUnknown:
			query = query.Where(version + " = ''")
		}
	}
	if filter.HeartbeatStatus != "" {
		switch filter.HeartbeatStatus {
		case asset.AgentHeartbeatStatusFresh:
			query = query.Where("asset_agents.last_heartbeat_at IS NOT NULL AND asset_agents.last_heartbeat_at >= ?", filter.HeartbeatCutoff)
		case asset.AgentHeartbeatStatusStale:
			query = query.Where("asset_agents.last_heartbeat_at IS NOT NULL AND asset_agents.last_heartbeat_at < ?", filter.HeartbeatCutoff)
		case asset.AgentHeartbeatStatusMissing:
			query = query.Where("asset_agents.last_heartbeat_at IS NULL")
		}
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page := filter.Page
	if page < 1 {
		page = 1
	}
	pageSize := filter.PageSize
	if pageSize < 1 {
		pageSize = 20
	}
	if err := query.Order("asset_agents.id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&list).Error; err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

func (r *assetAgentRepo) ListGovernance(ctx context.Context, accessibleHostIDs []uint) ([]*asset.AgentGovernanceRecord, error) {
	list := make([]*asset.AgentGovernanceRecord, 0)
	query := r.db.WithContext(ctx).
		Table("hosts AS h").
		Select(`h.id AS host_id,
			h.name AS host_name,
			h.status AS host_status,
			h.os_type AS os_type,
			h.ssh_user AS ssh_user,
			h.credential_id AS credential_id,
			h.management_mode AS management_mode,
			h.management_credential_id AS management_credential_id,
			h.winrm_credential_id AS winrm_credential_id,
			h.agent_id AS host_agent_id,
			h.agent_version AS host_agent_version,
			COALESCE(a.id, 0) AS agent_record_id,
			COALESCE(a.agent_id, '') AS agent_id,
			COALESCE(a.version, '') AS agent_version,
			COALESCE(a.status, '') AS agent_status,
			a.last_heartbeat_at AS last_heartbeat_at`).
		Joins("LEFT JOIN asset_agents AS a ON a.host_id = h.id AND a.deleted_at IS NULL").
		Where("h.deleted_at IS NULL")

	if accessibleHostIDs != nil {
		if len(accessibleHostIDs) == 0 {
			return list, nil
		}
		query = query.Where("h.id IN ?", accessibleHostIDs)
	}

	if err := query.Order("h.id ASC").Scan(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

func (r *assetAgentRepo) ListUnconfirmedOlderThan(ctx context.Context, cutoff time.Time, limit int) ([]*asset.AssetAgent, error) {
	var list []*asset.AssetAgent
	query := r.db.WithContext(ctx).
		Where("status IN ? AND deployed_at IS NOT NULL AND deployed_at < ?", []string{asset.AgentStatusRunning, asset.AgentStatusWaiting}, cutoff).
		Where("last_heartbeat_at IS NULL AND last_report_at IS NULL").
		Order("deployed_at ASC, id ASC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	if err := query.Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

func (r *assetAgentRepo) DeleteByHostID(ctx context.Context, hostID uint) error {
	return r.db.WithContext(ctx).Unscoped().Where("host_id = ?", hostID).Delete(&asset.AssetAgent{}).Error
}

type hostInventoryRepo struct {
	db *gorm.DB
}

func NewAssetHostInventoryRepo(db *gorm.DB) asset.AssetHostInventoryRepo {
	return &hostInventoryRepo{db: db}
}

func (r *hostInventoryRepo) Upsert(ctx context.Context, inventory *asset.AssetHostInventory) error {
	var existing asset.AssetHostInventory
	err := r.db.WithContext(ctx).Where("host_id = ?", inventory.HostID).First(&existing).Error
	if err == nil {
		inventory.ID = existing.ID
		inventory.CreatedAt = existing.CreatedAt
		inventory.DeletedAt = existing.DeletedAt
		return r.db.WithContext(ctx).Omit("ProcessSnapshotJSON").Save(inventory).Error
	}
	if err != nil && err != gorm.ErrRecordNotFound {
		return err
	}
	return r.db.WithContext(ctx).Create(inventory).Error
}

// Periodic Top-N inventory updates must not replace the on-demand full scan.
func (r *hostInventoryRepo) SaveProcessSnapshot(ctx context.Context, hostID uint, raw string) error {
	return r.db.WithContext(ctx).Select("HostID", "ProcessSnapshotJSON", "CreatedAt", "UpdatedAt").Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "host_id"}},
		DoUpdates: clause.Assignments(map[string]any{"process_snapshot_json": raw, "updated_at": time.Now()}),
	}).Create(&asset.AssetHostInventory{HostID: hostID, ProcessSnapshotJSON: raw}).Error
}

func (r *hostInventoryRepo) GetByHostID(ctx context.Context, hostID uint) (*asset.AssetHostInventory, error) {
	var item asset.AssetHostInventory
	if err := r.db.WithContext(ctx).Where("host_id = ?", hostID).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *hostInventoryRepo) DeleteByHostID(ctx context.Context, hostID uint) error {
	return r.db.WithContext(ctx).Unscoped().Where("host_id = ?", hostID).Delete(&asset.AssetHostInventory{}).Error
}

type hostPublicIPHistoryRepo struct {
	db *gorm.DB
}

func NewAssetHostPublicIPHistoryRepo(db *gorm.DB) asset.AssetHostPublicIPHistoryRepo {
	return &hostPublicIPHistoryRepo{db: db}
}

func (r *hostPublicIPHistoryRepo) Observe(ctx context.Context, hostID uint, ip, source string, observedAt time.Time) error {
	ip = strings.TrimSpace(ip)
	if hostID == 0 || ip == "" {
		return nil
	}
	source = strings.TrimSpace(source)
	if source == "" {
		source = "agent_detected"
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current asset.AssetHostPublicIPHistory
		err := tx.Where("host_id = ? AND is_current = ?", hostID, true).Order("id DESC").First(&current).Error
		if err != nil && err != gorm.ErrRecordNotFound {
			return err
		}

		if err == nil && strings.TrimSpace(current.IP) == ip {
			current.LastSeenAt = observedAt
			current.SeenCount++
			current.Source = source
			current.IsCurrent = true
			return tx.Save(&current).Error
		}

		if err == nil {
			if err := tx.Model(&asset.AssetHostPublicIPHistory{}).
				Where("host_id = ? AND is_current = ?", hostID, true).
				Updates(map[string]any{
					"is_current":   false,
					"last_seen_at": observedAt,
				}).Error; err != nil {
				return err
			}
		}

		item := &asset.AssetHostPublicIPHistory{
			HostID:      hostID,
			IP:          ip,
			Source:      source,
			FirstSeenAt: observedAt,
			LastSeenAt:  observedAt,
			SeenCount:   1,
			IsCurrent:   true,
		}
		return tx.Create(item).Error
	})
}

func (r *hostPublicIPHistoryRepo) ListByHostID(ctx context.Context, hostID uint, limit int) ([]*asset.AssetHostPublicIPHistory, error) {
	if limit <= 0 {
		limit = 20
	}
	var list []*asset.AssetHostPublicIPHistory
	if err := r.db.WithContext(ctx).
		Where("host_id = ?", hostID).
		Order("is_current DESC, last_seen_at DESC, id DESC").
		Limit(limit).
		Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

type assetAgentJobRepo struct {
	db *gorm.DB
}

func NewAssetAgentJobRepo(db *gorm.DB) asset.AssetAgentJobRepo {
	return &assetAgentJobRepo{db: db}
}

func (r *assetAgentJobRepo) Create(ctx context.Context, job *asset.AssetAgentJob) error {
	return r.db.WithContext(ctx).Create(job).Error
}

func (r *assetAgentJobRepo) Update(ctx context.Context, job *asset.AssetAgentJob) error {
	return r.db.WithContext(ctx).Save(job).Error
}

func (r *assetAgentJobRepo) GetByID(ctx context.Context, id uint) (*asset.AssetAgentJob, error) {
	var item asset.AssetAgentJob
	if err := r.db.WithContext(ctx).First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *assetAgentJobRepo) GetLatestByHostID(ctx context.Context, hostID uint) (*asset.AssetAgentJob, error) {
	var item asset.AssetAgentJob
	if err := r.db.WithContext(ctx).Where("host_id = ?", hostID).Order("id DESC").First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *assetAgentJobRepo) ListRunningOlderThan(ctx context.Context, cutoff time.Time, limit int) ([]*asset.AssetAgentJob, error) {
	var list []*asset.AssetAgentJob
	query := r.db.WithContext(ctx).
		Where("status = ? AND started_at IS NOT NULL AND started_at < ?", asset.AgentJobStatusRunning, cutoff).
		Order("started_at ASC, id ASC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	if err := query.Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}
