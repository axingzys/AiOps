package database

import (
	"context"
	"strings"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/gorm"
)

type instanceReplicaRepo struct {
	db *gorm.DB
}

func NewInstanceReplicaRepo(db *gorm.DB) dbbiz.InstanceReplicaRepo {
	return &instanceReplicaRepo{db: db}
}

func (r *instanceReplicaRepo) Create(ctx context.Context, item *dbbiz.DatabaseInstanceReplica) error {
	return r.db.WithContext(ctx).Create(item).Error
}

func (r *instanceReplicaRepo) Update(ctx context.Context, item *dbbiz.DatabaseInstanceReplica) error {
	return r.db.WithContext(ctx).Save(item).Error
}

func (r *instanceReplicaRepo) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Unscoped().Delete(&dbbiz.DatabaseInstanceReplica{}, id).Error
}

func (r *instanceReplicaRepo) GetByID(ctx context.Context, id uint) (*dbbiz.DatabaseInstanceReplica, error) {
	var item dbbiz.DatabaseInstanceReplica
	if err := r.db.WithContext(ctx).First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *instanceReplicaRepo) GetByReplicaInstanceID(ctx context.Context, replicaInstanceID uint) (*dbbiz.DatabaseInstanceReplica, error) {
	var item dbbiz.DatabaseInstanceReplica
	if err := r.db.WithContext(ctx).Where("replica_instance_id = ?", replicaInstanceID).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *instanceReplicaRepo) UpsertByReplicaInstance(ctx context.Context, item *dbbiz.DatabaseInstanceReplica) (*dbbiz.DatabaseInstanceReplica, error) {
	if item == nil {
		return nil, nil
	}
	var existing dbbiz.DatabaseInstanceReplica
	err := r.db.WithContext(ctx).Where("replica_instance_id = ?", item.ReplicaInstanceID).First(&existing).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}
	if err == gorm.ErrRecordNotFound {
		if item.Status == "" {
			item.Status = dbbiz.DatabaseReplicaHealthUnknown
		}
		if item.ReplicaRole == "" {
			item.ReplicaRole = dbbiz.DatabaseReplicaRoleUnknown
		}
		if item.DiscoverySource == "" {
			item.DiscoverySource = dbbiz.DatabaseReplicaDiscoveryInferred
		}
		if err := r.db.WithContext(ctx).Create(item).Error; err != nil {
			return nil, err
		}
		return item, nil
	}

	manualLocked := existing.DiscoverySource == dbbiz.DatabaseReplicaDiscoveryManual && item.DiscoverySource != dbbiz.DatabaseReplicaDiscoveryManual
	if !manualLocked {
		existing.PrimaryInstanceID = item.PrimaryInstanceID
		existing.Engine = item.Engine
		existing.ReplicaRole = item.ReplicaRole
		existing.SourceHost = item.SourceHost
		existing.SourcePort = item.SourcePort
		existing.SourceServerUUID = item.SourceServerUUID
		existing.PGSystemIdentifier = item.PGSystemIdentifier
		existing.ApplicationName = item.ApplicationName
		existing.ConfiguredDelaySeconds = item.ConfiguredDelaySeconds
		existing.DiscoverySource = item.DiscoverySource
	} else {
		existing.Engine = item.Engine
	}
	existing.Status = item.Status
	existing.LastCheckID = item.LastCheckID
	existing.LastCheckedAt = item.LastCheckedAt
	existing.LastError = item.LastError
	if err := r.db.WithContext(ctx).Save(&existing).Error; err != nil {
		return nil, err
	}
	return &existing, nil
}

func (r *instanceReplicaRepo) List(ctx context.Context, req *dbbiz.DatabaseInstanceReplicaListRequest) ([]*dbbiz.DatabaseInstanceReplica, int64, error) {
	var (
		items []*dbbiz.DatabaseInstanceReplica
		total int64
	)
	query := r.db.WithContext(ctx).Model(&dbbiz.DatabaseInstanceReplica{})
	if req != nil {
		if req.RestrictToAllowed {
			if len(req.AllowedInstanceIDs) == 0 {
				query = query.Where("1 = 0")
			} else {
				query = query.Where("primary_instance_id IN ? OR replica_instance_id IN ?", req.AllowedInstanceIDs, req.AllowedInstanceIDs)
			}
		}
		if req.InstanceID > 0 {
			query = query.Where("primary_instance_id = ? OR replica_instance_id = ?", req.InstanceID, req.InstanceID)
		}
		if req.PrimaryInstanceID > 0 {
			query = query.Where("primary_instance_id = ?", req.PrimaryInstanceID)
		}
		if req.ReplicaInstanceID > 0 {
			query = query.Where("replica_instance_id = ?", req.ReplicaInstanceID)
		}
		if engine := strings.TrimSpace(req.Engine); engine != "" {
			query = query.Where("engine = ?", engine)
		}
		if role := strings.TrimSpace(req.ReplicaRole); role != "" {
			query = query.Where("replica_role = ?", role)
		}
		if status := strings.TrimSpace(req.Status); status != "" {
			query = query.Where("status = ?", status)
		}
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, pageSize := normalizeRepoPage(reqPage(req), reqPageSize(req))
	if err := query.Order("last_checked_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

type replicationCheckRepo struct {
	db *gorm.DB
}

func NewReplicationCheckRepo(db *gorm.DB) dbbiz.ReplicationCheckRepo {
	return &replicationCheckRepo{db: db}
}

func (r *replicationCheckRepo) Create(ctx context.Context, item *dbbiz.DatabaseReplicationCheck) error {
	return r.db.WithContext(ctx).Create(item).Error
}

func (r *replicationCheckRepo) Update(ctx context.Context, item *dbbiz.DatabaseReplicationCheck) error {
	return r.db.WithContext(ctx).Save(item).Error
}

// MergeAutomatic only updates the latest unchanged automatic interval. Action
// and incident snapshots remain immutable; a concurrent writer wins by append.
func (r *replicationCheckRepo) MergeAutomatic(ctx context.Context, previous, current *dbbiz.DatabaseReplicationCheck) (bool, error) {
	if previous == nil || current == nil || previous.ID == 0 || current.InstanceID != previous.InstanceID || current.StateChanged || previous.CheckedAt == nil || current.CheckedAt == nil || !current.CheckedAt.After(*previous.CheckedAt) {
		return false, nil
	}
	for _, sample := range []*dbbiz.DatabaseReplicationCheck{previous, current} {
		if sample.OperatorID != 0 || (sample.TriggerSource != dbbiz.DatabaseReplicationCheckTriggerScheduler && sample.TriggerSource != dbbiz.DatabaseReplicationCheckTriggerTopologyAutoRefresh) {
			return false, nil
		}
	}
	next := *current
	next.Model = previous.Model
	next.FirstCheckedAt = previous.FirstCheckedAt
	if next.FirstCheckedAt == nil {
		next.FirstCheckedAt = previous.CheckedAt
	}
	next.RepeatCount = max(uint64(1), previous.RepeatCount) + 1
	next.RetentionClass, next.StateChanged = previous.RetentionClass, previous.StateChanged
	// Keep first evidence separately. Topology and health readers must always
	// see the latest raw result, even if the interval started as a transition.
	next.FirstRawStatusJSON = previous.FirstRawStatusJSON
	if next.FirstRawStatusJSON == "" {
		next.FirstRawStatusJSON = previous.RawStatusJSON
	}
	result := r.db.WithContext(ctx).Model(&dbbiz.DatabaseReplicationCheck{}).
		Where("id = ? AND instance_id = ? AND checked_at = ? AND repeat_count = ?", previous.ID, previous.InstanceID, previous.CheckedAt, previous.RepeatCount).
		Where("id = (SELECT latest_id FROM (SELECT id AS latest_id FROM database_replication_checks WHERE instance_id=? AND deleted_at IS NULL ORDER BY checked_at DESC,id DESC LIMIT 1) AS latest_sample)", previous.InstanceID).
		Where("NOT EXISTS (SELECT 1 FROM database_replica_incident_guides g WHERE g.preferred_check_id = database_replication_checks.id)").
		Where("NOT EXISTS (SELECT 1 FROM database_replica_actions a WHERE a.before_check_id = database_replication_checks.id OR a.after_check_id = database_replication_checks.id)").
		Select("*").Omit("id", "created_at", "deleted_at").Updates(&next)
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		return false, nil
	}
	next.Merged = true
	*current = next
	return true, nil
}

func (r *replicationCheckRepo) GetByID(ctx context.Context, id uint) (*dbbiz.DatabaseReplicationCheck, error) {
	var item dbbiz.DatabaseReplicationCheck
	if err := r.db.WithContext(ctx).First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *replicationCheckRepo) LatestByInstanceID(ctx context.Context, instanceID uint) (*dbbiz.DatabaseReplicationCheck, error) {
	var item dbbiz.DatabaseReplicationCheck
	if err := r.db.WithContext(ctx).Where("instance_id = ?", instanceID).Order("checked_at DESC, id DESC").First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *replicationCheckRepo) List(ctx context.Context, req *dbbiz.DatabaseReplicationCheckListRequest) ([]*dbbiz.DatabaseReplicationCheck, int64, error) {
	var (
		items []*dbbiz.DatabaseReplicationCheck
		total int64
	)
	query := r.db.WithContext(ctx).Model(&dbbiz.DatabaseReplicationCheck{})
	if req != nil {
		query = applyAllowedInstanceFilter(query, "instance_id", req.RestrictToAllowed, req.AllowedInstanceIDs)
		if req.InstanceID > 0 {
			query = query.Where("instance_id = ?", req.InstanceID)
		}
		if req.ReplicaID > 0 {
			query = query.Where("replica_id = ?", req.ReplicaID)
		}
		if engine := strings.TrimSpace(req.Engine); engine != "" {
			query = query.Where("engine = ?", engine)
		}
		if role := strings.TrimSpace(req.RoleDetected); role != "" {
			query = query.Where("role_detected = ?", role)
		}
		if status := strings.TrimSpace(req.HealthStatus); status != "" {
			query = query.Where("health_status = ?", status)
		}
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, pageSize := normalizeRepoPage(reqPage(req), reqPageSize(req))
	if err := query.Order("checked_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *replicationCheckRepo) DeleteExpiredBatch(ctx context.Context, req dbbiz.DatabaseReplicationCheckCleanupRequest) (int64, error) {
	batchSize := req.BatchSize
	if batchSize <= 0 {
		batchSize = 500
	}
	if batchSize > 5000 {
		batchSize = 5000
	}

	const (
		checkTable      = "database_replication_checks"
		checkAlias      = "retention_candidates"
		candidateTime   = "retention_candidates.checked_at"
		newerCheckGuard = `EXISTS (
			SELECT 1 FROM database_replication_checks AS newer_check
			WHERE newer_check.instance_id = retention_candidates.instance_id
			  AND newer_check.deleted_at IS NULL
			  AND (
				COALESCE(newer_check.checked_at, newer_check.created_at) > COALESCE(retention_candidates.checked_at, retention_candidates.created_at)
				OR (
					COALESCE(newer_check.checked_at, newer_check.created_at) = COALESCE(retention_candidates.checked_at, retention_candidates.created_at)
					AND newer_check.id > retention_candidates.id
				)
			  )
		)`
	)

	var ids []uint
	query := r.db.WithContext(ctx).
		Table(checkTable+" AS "+checkAlias).
		Select(checkAlias+".id").
		Where("retention_candidates.deleted_at IS NULL").
		Where("retention_candidates.retention_class = ?", dbbiz.DatabaseReplicationCheckRetentionRoutine).
		Where("retention_candidates.checked_at IS NOT NULL").
		Where(candidateTime+" < ?", req.RoutineBefore).
		Where(newerCheckGuard).
		Where("NOT EXISTS (SELECT 1 FROM database_instance_replicas AS protected_relation WHERE protected_relation.last_check_id = retention_candidates.id)").
		Where("NOT EXISTS (SELECT 1 FROM database_replica_incident_guides AS protected_guide WHERE protected_guide.preferred_check_id = retention_candidates.id)").
		Where("NOT EXISTS (SELECT 1 FROM database_replica_actions AS protected_action WHERE protected_action.before_check_id = retention_candidates.id OR protected_action.after_check_id = retention_candidates.id)").
		Order(candidateTime + " ASC, retention_candidates.id ASC").
		Limit(batchSize)
	if err := query.Pluck(checkAlias+".id", &ids).Error; err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}

	// Re-check every mutable eligibility and evidence predicate in the delete
	// statement. Latest-per-instance protection is established by the candidate
	// query; a sample can still be reclassified or referenced before deletion.
	deleteQuery := r.db.WithContext(ctx).Unscoped().
		Where("id IN ?", ids).
		Where("database_replication_checks.deleted_at IS NULL").
		Where("database_replication_checks.retention_class = ?", dbbiz.DatabaseReplicationCheckRetentionRoutine).
		Where("database_replication_checks.checked_at IS NOT NULL").
		Where("database_replication_checks.checked_at < ?", req.RoutineBefore).
		Where("NOT EXISTS (SELECT 1 FROM database_instance_replicas AS protected_relation WHERE protected_relation.last_check_id = database_replication_checks.id)").
		Where("NOT EXISTS (SELECT 1 FROM database_replica_incident_guides AS protected_guide WHERE protected_guide.preferred_check_id = database_replication_checks.id)").
		Where("NOT EXISTS (SELECT 1 FROM database_replica_actions AS protected_action WHERE protected_action.before_check_id = database_replication_checks.id OR protected_action.after_check_id = database_replication_checks.id)")
	result := deleteQuery.Delete(&dbbiz.DatabaseReplicationCheck{})
	return result.RowsAffected, result.Error
}

type replicaIncidentGuideRepo struct {
	db *gorm.DB
}

func NewReplicaIncidentGuideRepo(db *gorm.DB) dbbiz.ReplicaIncidentGuideRepo {
	return &replicaIncidentGuideRepo{db: db}
}

func (r *replicaIncidentGuideRepo) Create(ctx context.Context, item *dbbiz.DatabaseReplicaIncidentGuide) error {
	return r.db.WithContext(ctx).Create(item).Error
}

func (r *replicaIncidentGuideRepo) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&dbbiz.DatabaseReplicaIncidentGuide{}, id).Error
}

func (r *replicaIncidentGuideRepo) GetByID(ctx context.Context, id uint) (*dbbiz.DatabaseReplicaIncidentGuide, error) {
	var item dbbiz.DatabaseReplicaIncidentGuide
	if err := r.db.WithContext(ctx).First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *replicaIncidentGuideRepo) List(ctx context.Context, req *dbbiz.DatabaseReplicaIncidentGuideListRequest) ([]*dbbiz.DatabaseReplicaIncidentGuide, int64, error) {
	var (
		items []*dbbiz.DatabaseReplicaIncidentGuide
		total int64
	)
	query := r.db.WithContext(ctx).Model(&dbbiz.DatabaseReplicaIncidentGuide{})
	if req != nil {
		query = applyAllowedInstanceFilter(query, "instance_id", req.RestrictToAllowed, req.AllowedInstanceIDs)
		if req.InstanceID > 0 {
			query = query.Where("instance_id = ?", req.InstanceID)
		}
		if typ := strings.TrimSpace(req.IncidentType); typ != "" {
			query = query.Where("incident_type = ?", typ)
		}
		if status := strings.TrimSpace(req.Status); status != "" {
			query = query.Where("status = ?", status)
		}
		if value := strings.TrimSpace(req.CanIntercept); value != "" {
			switch strings.ToLower(value) {
			case "true", "1", "yes":
				query = query.Where("can_intercept = ?", true)
			case "false", "0", "no":
				query = query.Where("can_intercept = ?", false)
			}
		}
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, pageSize := normalizeRepoPage(reqPage(req), reqPageSize(req))
	if err := query.Order("created_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

type replicaActionRepo struct {
	db *gorm.DB
}

func NewReplicaActionRepo(db *gorm.DB) dbbiz.ReplicaActionRepo {
	return &replicaActionRepo{db: db}
}

func (r *replicaActionRepo) Create(ctx context.Context, item *dbbiz.DatabaseReplicaAction) error {
	return r.db.WithContext(ctx).Create(item).Error
}

func (r *replicaActionRepo) Update(ctx context.Context, item *dbbiz.DatabaseReplicaAction) error {
	return r.db.WithContext(ctx).Save(item).Error
}

func (r *replicaActionRepo) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&dbbiz.DatabaseReplicaAction{}, id).Error
}

func (r *replicaActionRepo) GetByID(ctx context.Context, id uint) (*dbbiz.DatabaseReplicaAction, error) {
	var item dbbiz.DatabaseReplicaAction
	if err := r.db.WithContext(ctx).First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *replicaActionRepo) List(ctx context.Context, req *dbbiz.DatabaseReplicaActionListRequest) ([]*dbbiz.DatabaseReplicaAction, int64, error) {
	var (
		items []*dbbiz.DatabaseReplicaAction
		total int64
	)
	query := r.db.WithContext(ctx).Model(&dbbiz.DatabaseReplicaAction{})
	if req != nil {
		if req.RestrictToAllowed {
			if len(req.AllowedInstanceIDs) == 0 {
				query = query.Where("1 = 0")
			} else {
				query = query.Where("primary_instance_id IN ? OR replica_instance_id IN ?", req.AllowedInstanceIDs, req.AllowedInstanceIDs)
			}
		}
		if req.ReplicaID > 0 {
			query = query.Where("replica_id = ?", req.ReplicaID)
		}
		if req.InstanceID > 0 {
			query = query.Where("primary_instance_id = ? OR replica_instance_id = ?", req.InstanceID, req.InstanceID)
		}
		if action := strings.TrimSpace(req.Action); action != "" {
			query = query.Where("action = ?", action)
		}
		if status := strings.TrimSpace(req.Status); status != "" {
			query = query.Where("status = ?", status)
		}
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, pageSize := normalizeRepoPage(reqPage(req), reqPageSize(req))
	if err := query.Order("created_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}
