package model

import "time"

type StoragePlan struct {
	ID                 string      `gorm:"size:36;primaryKey" json:"id"`
	ActorID            uint        `gorm:"not null;index:idx_storage_plan_actor_expiry,priority:1" json:"-"`
	ClusterID          uint        `gorm:"not null;index" json:"clusterId"`
	Action             string      `gorm:"size:48;not null" json:"action"`
	Target             ResourceRef `gorm:"serializer:json;type:text;not null" json:"target"`
	Hash               string      `gorm:"size:64;not null" json:"hash"`
	PublicJSON         string      `gorm:"type:text;not null" json:"-"`
	KeyID              string      `gorm:"size:16;not null" json:"-"`
	EncryptedMaterial  []byte      `gorm:"type:mediumblob;not null" json:"-"`
	ExpiresAt          time.Time   `gorm:"precision:3;not null;index:idx_storage_plan_actor_expiry,priority:2" json:"expiresAt"`
	ExpiresAtUnixMilli int64       `gorm:"not null;default:0;index" json:"-"`
	OperationID        *string     `gorm:"size:36;uniqueIndex" json:"operationId,omitempty"`
	CreatedAt          time.Time   `gorm:"precision:3" json:"createdAt"`
}

func (StoragePlan) TableName() string { return "k8s_storage_plans" }

type StorageActionPolicy struct {
	ClusterID uint      `gorm:"primaryKey;autoIncrement:false" json:"clusterId"`
	Action    string    `gorm:"size:48;primaryKey" json:"action"`
	Enabled   bool      `gorm:"not null;default:false" json:"enabled"`
	Revision  uint64    `gorm:"not null" json:"revision"`
	ChangedBy uint      `json:"changedBy"`
	UpdatedAt time.Time `gorm:"precision:3" json:"updatedAt"`
}

func (StorageActionPolicy) TableName() string { return "k8s_storage_action_policies" }

type StoragePolicyRevision struct {
	Key      string `gorm:"size:32;primaryKey"`
	Revision uint64 `gorm:"not null"`
}

func (StoragePolicyRevision) TableName() string { return "k8s_storage_policy_revision" }

type StoragePolicyInstance struct {
	ID                string     `gorm:"size:36;primaryKey" json:"id"`
	Revision          uint64     `gorm:"not null" json:"revision"`
	LastSeenUnixMilli int64      `gorm:"not null;default:0" json:"-"`
	LastSeenAt        time.Time  `gorm:"precision:3;not null" json:"lastSeenAt"`
	RetiredAt         *time.Time `gorm:"precision:3" json:"retiredAt,omitempty"`
	RetiredBy         uint       `json:"retiredBy,omitempty"`
}

func (StoragePolicyInstance) TableName() string { return "k8s_storage_policy_instances" }

// Snapshot coordination is independent of target locks: restore locks a new
// PVC while delete locks its source Snapshot. This row is the cross-actor fence.
type StorageSnapshotFence struct {
	SourceKey         string `gorm:"size:64;primaryKey"`
	DeleteOperationID string `gorm:"size:36"`
}

func (StorageSnapshotFence) TableName() string { return "k8s_storage_snapshot_fences" }

type StorageSnapshotUse struct {
	OperationID   string      `gorm:"size:36;primaryKey" json:"operationId"`
	ActorID       uint        `gorm:"not null;index" json:"-"`
	SourceKey     string      `gorm:"size:64;not null;index" json:"-"`
	Source        ResourceRef `gorm:"serializer:json;type:text;not null" json:"source"`
	Target        ResourceRef `gorm:"serializer:json;type:text;not null" json:"target"`
	State         string      `gorm:"size:32;not null;index" json:"state"`
	ReleasedAt    *time.Time  `gorm:"precision:3" json:"releasedAt,omitempty"`
	ReleasedBy    uint        `json:"releasedBy,omitempty"`
	EvidenceCode  string      `gorm:"size:64" json:"evidenceCode,omitempty"`
	LastCheckedAt *time.Time  `gorm:"precision:3;index" json:"-"`
	CreatedAt     time.Time   `gorm:"precision:3" json:"createdAt"`
}

func (StorageSnapshotUse) TableName() string { return "k8s_storage_snapshot_uses" }
