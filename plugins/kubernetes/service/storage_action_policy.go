package service

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrStorageWriteDisabled = errors.New("存储动作未启用或共享策略不可核实")
var ErrStoragePlanRequired = errors.New("该存储变更须经 /storage/v3/plans 预检查与持久化任务提交")
var storageActions = []string{"pvc.create", "pvc.expand", "storageclass.create", "snapshot.create", "snapshot.delete", "snapshot.restore", "metadata.update"}
var storageActionEnv = map[string]string{"metadata.update": "OPSHUB_KUBERNETES_STORAGE_METADATA_UPDATE_ENABLED", "pvc.create": "OPSHUB_KUBERNETES_STORAGE_PVC_CREATE_ENABLED", "pvc.expand": "OPSHUB_KUBERNETES_STORAGE_PVC_EXPAND_ENABLED", "storageclass.create": "OPSHUB_KUBERNETES_STORAGECLASS_APPLY_ENABLED", "snapshot.create": "OPSHUB_KUBERNETES_STORAGE_SNAPSHOT_CREATE_ENABLED", "snapshot.delete": "OPSHUB_KUBERNETES_STORAGE_SNAPSHOT_DELETE_ENABLED", "snapshot.restore": "OPSHUB_KUBERNETES_STORAGE_SNAPSHOT_RESTORE_ENABLED"}

func storageEnvEnabled(action string) bool {
	key := storageActionEnv[action]
	if key == "" {
		return false
	}
	if action == "storageclass.create" {
		template := strings.ToLower(strings.TrimSpace(os.Getenv("OPSHUB_KUBERNETES_STORAGECLASS_TEMPLATE_ENABLED")))
		if template != "" && template != "true" && template != "1" && template != "yes" && template != "on" && template != "enabled" {
			return false
		}
	}
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	return v == "true" || v == "1" || v == "yes" || v == "on" || v == "enabled"
}
func MigrateStoragePlans(db *gorm.DB) error {
	if err := db.AutoMigrate(&model.StoragePlan{}, &model.StorageActionPolicy{}, &model.StoragePolicyRevision{}, &model.StoragePolicyInstance{}, &model.StorageSnapshotFence{}, &model.StorageSnapshotUse{}); err != nil {
		return err
	}
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.StoragePolicyRevision{Key: "storage-actions", Revision: 1}).Error
}
func StorageCurrentActionPolicy(ctx context.Context, db *gorm.DB, cluster uint, action string) (model.StorageActionPolicy, error) {
	p := model.StorageActionPolicy{ClusterID: cluster, Action: action}
	if db == nil || storageActionEnv[action] == "" {
		return p, ErrStorageWriteDisabled
	}
	err := db.WithContext(ctx).Where("cluster_id = ? AND action = ?", cluster, action).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return p, nil
	}
	return p, err
}
func StorageRequireActionEnabled(ctx context.Context, db *gorm.DB, cluster uint, action string) error {
	p, err := StorageCurrentActionPolicy(ctx, db, cluster, action)
	if err != nil || !p.Enabled || !storageEnvEnabled(action) {
		return ErrStorageWriteDisabled
	}
	return nil
}
func (s *StoragePlanService) UpdatePolicy(ctx context.Context, actor, cluster uint, action string, enabled bool, expected uint64) (*model.StorageActionPolicy, error) {
	if err := s.requireAdministrator(ctx, actor, cluster); err != nil {
		return nil, err
	}
	if storageActionEnv[action] == "" {
		return nil, ErrResourceOperationInvalid
	}
	var result model.StorageActionPolicy
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rev model.StoragePolicyRevision
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("`key` = ?", "storage-actions").First(&rev).Error; err != nil {
			return err
		}
		p := model.StorageActionPolicy{ClusterID: cluster, Action: action}
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("cluster_id = ? AND action = ?", cluster, action).First(&p).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if p.Revision != expected {
			return ErrResourceOperationConflict
		}
		rev.Revision++
		if err = tx.Model(&rev).Update("revision", rev.Revision).Error; err != nil {
			return err
		}
		p.Enabled = enabled
		p.Revision = rev.Revision
		p.ChangedBy = actor
		p.UpdatedAt = time.Now().UTC()
		if err = tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "cluster_id"}, {Name: "action"}}, DoUpdates: clause.AssignmentColumns([]string{"enabled", "revision", "changed_by", "updated_at"})}).Create(&p).Error; err != nil {
			return err
		}
		result = p
		return nil
	})
	return &result, err
}

type StoragePolicyStatus struct {
	Revision                 uint64                        `json:"revision"`
	AllInstancesAcknowledged bool                          `json:"allInstancesAcknowledged"`
	Instances                []model.StoragePolicyInstance `json:"instances,omitempty"`
	Policies                 []model.StorageActionPolicy   `json:"policies"`
	InFlight                 int64                         `json:"inFlight"`
	InstancesTruncated       bool                          `json:"instancesTruncated"`
}

func (s *StoragePlanService) PolicyStatus(ctx context.Context, actor, cluster uint) (*StoragePolicyStatus, error) {
	if err := s.requireAdministrator(ctx, actor, cluster); err != nil {
		return nil, err
	}
	var rev model.StoragePolicyRevision
	if err := s.db.WithContext(ctx).Where("`key` = ?", "storage-actions").First(&rev).Error; err != nil {
		return nil, err
	}
	r := &StoragePolicyStatus{Revision: rev.Revision, AllInstancesAcknowledged: true, Instances: []model.StoragePolicyInstance{}, Policies: []model.StorageActionPolicy{}}
	if err := s.db.WithContext(ctx).Where("retired_at IS NULL").Limit(101).Find(&r.Instances).Error; err != nil {
		return nil, err
	}
	if len(r.Instances) > 100 {
		r.Instances = r.Instances[:100]
		r.InstancesTruncated = true
		r.AllInstancesAcknowledged = false
	}
	for index, i := range r.Instances {
		if i.LastSeenUnixMilli > 0 {
			r.Instances[index].LastSeenAt = time.UnixMilli(i.LastSeenUnixMilli).UTC()
		}
		if i.Revision < rev.Revision || i.LastSeenUnixMilli == 0 || time.Now().UnixMilli()-i.LastSeenUnixMilli > 30000 {
			r.AllInstancesAcknowledged = false
		}
	}
	for _, a := range storageActions {
		p, err := StorageCurrentActionPolicy(ctx, s.db, cluster, a)
		if err != nil {
			return nil, err
		}
		r.Policies = append(r.Policies, p)
	}
	err := s.db.WithContext(ctx).Model(&model.ResourceOperation{}).Where("JSON_EXTRACT(target, '$.clusterId') = ? AND kind LIKE ? AND status = ?", cluster, "storage.%", model.ResourceOperationRunning).Count(&r.InFlight).Error
	return r, err
}
func (s *StoragePlanService) observePolicy(ctx context.Context) error {
	var rev model.StoragePolicyRevision
	if err := s.db.WithContext(ctx).Where("`key` = ?", "storage-actions").First(&rev).Error; err != nil {
		return err
	}
	i := model.StoragePolicyInstance{ID: s.instanceID, Revision: rev.Revision, LastSeenAt: time.Now().UTC(), LastSeenUnixMilli: time.Now().UnixMilli()}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"revision", "last_seen_at", "last_seen_unix_milli"})}).Create(&i).Error
}
func (s *StoragePlanService) observePolicies(ctx context.Context) {
	timer := time.NewTicker(5 * time.Second)
	defer timer.Stop()
	for {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		_ = s.observePolicy(c)
		s.reconcileSnapshotUses(c)
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}
func (s *StoragePlanService) retirePolicyInstance() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = s.db.WithContext(ctx).Model(&model.StoragePolicyInstance{}).Where("id = ?", s.instanceID).Update("retired_at", time.Now().UTC()).Error
}
func (s *StoragePlanService) RetireInstance(ctx context.Context, actor, cluster uint, id, ack string) error {
	if err := s.requireAdministrator(ctx, actor, cluster); err != nil {
		return err
	}
	if ack != "I_VERIFIED_INSTANCE_STOPPED" || len(id) != 36 {
		return ErrResourceOperationInvalid
	}
	result := s.db.WithContext(ctx).Model(&model.StoragePolicyInstance{}).Where("id = ? AND retired_at IS NULL", id).Updates(map[string]interface{}{"retired_at": time.Now().UTC(), "retired_by": actor})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
func storagePolicyRevisionString(p model.StorageActionPolicy) string {
	return strconv.FormatUint(p.Revision, 10)
}
