package model

import (
	"encoding/json"
	"time"
)

const (
	ResourceOperationPending        = "Pending"
	ResourceOperationRunning        = "Running"
	ResourceOperationSucceeded      = "Succeeded"
	ResourceOperationFailed         = "Failed"
	ResourceOperationCancelled      = "Cancelled"
	ResourceOperationNeedsAttention = "NeedsAttention"
)

// ResourceOperation contains references and redacted results only. Secret-bearing
// domain plans must be encrypted in their own store, never copied into Payload.
type ResourceOperation struct {
	ID              string          `gorm:"size:36;primaryKey" json:"id"`
	ActorID         uint            `gorm:"not null;uniqueIndex:idx_resource_operation_request,priority:1;index" json:"actorId"`
	IdempotencyKey  string          `gorm:"size:128;not null;uniqueIndex:idx_resource_operation_request,priority:2" json:"-"`
	RequestHash     string          `gorm:"size:64;not null" json:"-"`
	Kind            string          `gorm:"size:64;not null;index" json:"kind"`
	Target          ResourceRef     `gorm:"serializer:json;type:text;not null" json:"target"`
	TargetKey       string          `gorm:"size:64;not null;index" json:"-"`
	Payload         json.RawMessage `gorm:"type:json" json:"-"`
	Status          string          `gorm:"size:24;not null;index" json:"status"`
	CancelRequested bool            `gorm:"not null;default:false" json:"cancelRequested"`
	Result          json.RawMessage `gorm:"type:json" json:"result,omitempty"`
	ErrorCode       string          `gorm:"size:64" json:"errorCode,omitempty"`
	ErrorMessage    string          `gorm:"size:512" json:"errorMessage,omitempty"`
	WorkerToken     string          `gorm:"size:36" json:"-"`
	LeaseUntil      *time.Time      `gorm:"precision:3;index" json:"-"`
	EventSequence   uint64          `gorm:"not null;default:0" json:"-"`
	CreatedAt       time.Time       `gorm:"precision:3" json:"createdAt"`
	UpdatedAt       time.Time       `gorm:"precision:3" json:"updatedAt"`
	StartedAt       *time.Time      `gorm:"precision:3" json:"startedAt,omitempty"`
	FinishedAt      *time.Time      `gorm:"precision:3" json:"finishedAt,omitempty"`
	ResolvedAt      *time.Time      `gorm:"precision:3" json:"resolvedAt,omitempty"`
	ResolvedBy      uint            `json:"resolvedBy,omitempty"`
	Resolution      json.RawMessage `gorm:"type:json" json:"resolution,omitempty"`
}

func (ResourceOperation) TableName() string { return "k8s_resource_operations" }

// A durable reservation remains held for uncertain outcomes. Neither expiry nor
// process restart releases it; another worker must never replay that target.
type ResourceOperationLock struct {
	TargetKey   string    `gorm:"size:64;primaryKey"`
	OperationID string    `gorm:"size:36;not null;uniqueIndex"`
	CreatedAt   time.Time `gorm:"precision:3"`
}

func (ResourceOperationLock) TableName() string { return "k8s_resource_operation_locks" }

type ResourceOperationEvent struct {
	OperationID string    `gorm:"size:36;primaryKey" json:"-"`
	Sequence    uint64    `gorm:"primaryKey;autoIncrement:false" json:"sequence"`
	Type        string    `gorm:"size:64;not null" json:"type"`
	Message     string    `gorm:"size:512;not null" json:"message"`
	CreatedAt   time.Time `gorm:"precision:3" json:"createdAt"`
}

func (ResourceOperationEvent) TableName() string { return "k8s_resource_operation_events" }

type ResourceOperationInspectionBatch struct {
	ID             string    `gorm:"size:36;primaryKey" json:"id"`
	ActorID        uint      `gorm:"not null;uniqueIndex:idx_resource_inspection_request,priority:1" json:"actorId"`
	IdempotencyKey string    `gorm:"size:128;not null;uniqueIndex:idx_resource_inspection_request,priority:2" json:"-"`
	RequestHash    string    `gorm:"size:64;not null" json:"-"`
	CreatedAt      time.Time `gorm:"precision:3" json:"createdAt"`
}

func (ResourceOperationInspectionBatch) TableName() string { return "k8s_resource_inspection_batches" }

type ResourceOperationInspectionChild struct {
	BatchID      string `gorm:"size:36;primaryKey" json:"-"`
	ClusterID    uint64 `gorm:"primaryKey;autoIncrement:false" json:"clusterId"`
	OperationID  string `gorm:"size:36;index" json:"operationId,omitempty"`
	Status       string `gorm:"size:24;not null" json:"status"`
	ErrorCode    string `gorm:"size:64" json:"errorCode,omitempty"`
	ErrorMessage string `gorm:"size:512" json:"errorMessage,omitempty"`
}

func (ResourceOperationInspectionChild) TableName() string { return "k8s_resource_inspection_children" }
