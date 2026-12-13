// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package model

import "time"

type Operation struct {
	CapabilityV2Identity
	TargetType                string          `gorm:"type:varchar(48);not null;index:idx_addon_operation_target,priority:1" json:"targetType"`
	TargetUID                 string          `gorm:"type:char(26);not null;index:idx_addon_operation_target,priority:2" json:"targetUid"`
	ClusterID                 *uint64         `gorm:"index" json:"clusterId,omitempty"`
	Action                    string          `gorm:"type:varchar(96);not null;index" json:"action"`
	ScopeKey                  string          `gorm:"type:varchar(512);not null;uniqueIndex:uk_addon_operation_idempotency,priority:2" json:"scopeKey"`
	Status                    OperationStatus `gorm:"type:varchar(32);not null;default:Pending;index:idx_addon_operation_claim,priority:1" json:"status"`
	ExecutionPhase            string          `gorm:"type:varchar(64);not null;default:Pending" json:"executionPhase"`
	RequestID                 string          `gorm:"type:varchar(120);not null;index" json:"requestId"`
	TraceID                   *string         `gorm:"type:varchar(120);index" json:"traceId,omitempty"`
	IdempotencyKey            string          `gorm:"type:varchar(120);not null;uniqueIndex:uk_addon_operation_idempotency,priority:3" json:"-"`
	RequestHash               string          `gorm:"type:char(64);not null" json:"requestHash"`
	CommandJSONRedacted       string          `gorm:"column:command_json_redacted;type:json;not null" json:"-"`
	DesiredGeneration         uint64          `gorm:"not null;default:0" json:"desiredGeneration"`
	OwnershipEpoch            uint64          `gorm:"not null;default:0" json:"ownershipEpoch"`
	CurrentStep               *string         `gorm:"type:varchar(96)" json:"currentStep,omitempty"`
	CompletedSteps            uint32          `gorm:"not null;default:0" json:"completedSteps"`
	TotalSteps                uint32          `gorm:"not null;default:0" json:"totalSteps"`
	Attempt                   uint32          `gorm:"not null;default:0" json:"attempt"`
	MaxAttempts               uint32          `gorm:"not null;default:3" json:"maxAttempts"`
	NotBefore                 time.Time       `gorm:"type:datetime(3);not null;default:CURRENT_TIMESTAMP(3);index:idx_addon_operation_claim,priority:2" json:"notBefore"`
	LeaseOwner                *string         `gorm:"type:varchar(160);index" json:"-"`
	LeaseToken                *string         `gorm:"type:char(36)" json:"-"`
	LeaseExpiresAt            *time.Time      `gorm:"type:datetime(3);index" json:"leaseExpiresAt,omitempty"`
	HeartbeatAt               *time.Time      `gorm:"type:datetime(3)" json:"heartbeatAt,omitempty"`
	CancelRequestedAt         *time.Time      `gorm:"type:datetime(3)" json:"cancelRequestedAt,omitempty"`
	ErrorCode                 *string         `gorm:"type:varchar(96)" json:"errorCode,omitempty"`
	ErrorMessage              *string         `gorm:"type:text" json:"errorMessage,omitempty"`
	ErrorDetailsJSON          string          `gorm:"column:error_details_json;type:json;not null" json:"-"`
	OperatorID                uint64          `gorm:"not null;uniqueIndex:uk_addon_operation_idempotency,priority:1;index" json:"operatorId"`
	OperatorName              string          `gorm:"type:varchar(160);not null" json:"operatorName"`
	ExecutorCredentialVersion *string         `gorm:"type:varchar(160)" json:"-"`
	LegacyTaskID              *uint64         `gorm:"index" json:"legacyTaskId,omitempty"`
	StartedAt                 *time.Time      `gorm:"type:datetime(3)" json:"startedAt,omitempty"`
	FinishedAt                *time.Time      `gorm:"type:datetime(3)" json:"finishedAt,omitempty"`
	CapabilityV2Timestamps
}

func (Operation) TableName() string { return "k8s_addon_operations" }

type OperationEvent struct {
	CapabilityV2Identity
	OperationID uint64    `gorm:"not null;uniqueIndex:uk_addon_operation_event_sequence,priority:1" json:"-"`
	Sequence    uint64    `gorm:"not null;uniqueIndex:uk_addon_operation_event_sequence,priority:2" json:"sequence"`
	StepKey     string    `gorm:"type:varchar(96);not null" json:"stepKey"`
	Level       string    `gorm:"type:varchar(24);not null;index" json:"level"`
	Code        string    `gorm:"type:varchar(96);not null;index" json:"code"`
	Message     string    `gorm:"type:text;not null" json:"message"`
	DetailsJSON string    `gorm:"column:details_json;type:json;not null" json:"-"`
	CreatedAt   time.Time `gorm:"type:datetime(3);not null;index" json:"createdAt"`
}

func (OperationEvent) TableName() string { return "k8s_addon_operation_events" }

// OperationLock and RecoveryHold are internal coordination rows. Their stable,
// normalized scope is deliberately the primary key; neither is an API entity.
type OperationLock struct {
	ScopeKey       string    `gorm:"type:varchar(512);primaryKey" json:"scopeKey"`
	OperationID    uint64    `gorm:"not null;uniqueIndex" json:"-"`
	LeaseOwner     string    `gorm:"type:varchar(160);not null" json:"-"`
	LeaseToken     string    `gorm:"type:char(36);not null" json:"-"`
	FencingToken   uint64    `gorm:"not null;default:1" json:"fencingToken"`
	LeaseExpiresAt time.Time `gorm:"type:datetime(3);not null;index" json:"leaseExpiresAt"`
	HeartbeatAt    time.Time `gorm:"type:datetime(3);not null" json:"heartbeatAt"`
	UpdatedAt      time.Time `gorm:"type:datetime(3);not null" json:"updatedAt"`
}

func (OperationLock) TableName() string { return "k8s_addon_operation_locks" }

type RecoveryHold struct {
	ScopeKey              string             `gorm:"type:varchar(512);primaryKey" json:"scopeKey"`
	Status                RecoveryHoldStatus `gorm:"type:varchar(24);not null;index" json:"status"`
	Generation            uint64             `gorm:"not null;default:1" json:"generation"`
	ReasonCode            string             `gorm:"type:varchar(96);not null" json:"reasonCode"`
	EvidenceJSONRedacted  string             `gorm:"column:evidence_json_redacted;type:json;not null" json:"-"`
	SourceOperationID     uint64             `gorm:"not null;index" json:"-"`
	HeldAt                time.Time          `gorm:"type:datetime(3);not null" json:"heldAt"`
	HeldBy                string             `gorm:"type:varchar(160);not null" json:"heldBy"`
	ReleasedAt            *time.Time         `gorm:"type:datetime(3)" json:"releasedAt,omitempty"`
	ReleasedBy            *string            `gorm:"type:varchar(160)" json:"releasedBy,omitempty"`
	ResolutionOperationID *uint64            `gorm:"index" json:"-"`
	ResolutionNote        *string            `gorm:"type:text" json:"resolutionNote,omitempty"`
	UpdatedAt             time.Time          `gorm:"type:datetime(3);not null" json:"updatedAt"`
}

func (RecoveryHold) TableName() string { return "k8s_addon_recovery_holds" }

type EngineOwnership struct {
	ScopeKey       string      `gorm:"type:varchar(512);primaryKey" json:"scopeKey"`
	Owner          EngineOwner `gorm:"type:varchar(16);not null;index" json:"owner"`
	OwnershipEpoch uint64      `gorm:"not null;default:0" json:"ownershipEpoch"`
	UpdatedAt      time.Time   `gorm:"type:datetime(3);not null" json:"updatedAt"`
	UpdatedBy      uint64      `gorm:"not null" json:"updatedBy"`
}

func (EngineOwnership) TableName() string { return "k8s_addon_engine_ownership" }

type Installation struct {
	CapabilityV2Identity
	ClusterID               uint64                      `gorm:"not null;uniqueIndex:uk_addon_helm_release_target,priority:1;index:idx_addon_installation_package,priority:1" json:"clusterId"`
	PackageID               uint64                      `gorm:"not null;index:idx_addon_installation_package,priority:2" json:"-"`
	ReleaseName             string                      `gorm:"type:varchar(253);not null;uniqueIndex:uk_addon_helm_release_target,priority:3" json:"releaseName"`
	Namespace               string                      `gorm:"type:varchar(253);not null;uniqueIndex:uk_addon_helm_release_target,priority:2" json:"namespace"`
	ManagementMode          InstallationManagementMode  `gorm:"type:varchar(32);not null;index" json:"managementMode"`
	LifecycleStatus         InstallationLifecycleStatus `gorm:"type:varchar(32);not null;index" json:"lifecycleStatus"`
	DesiredPackageVersionID *uint64                     `gorm:"index" json:"-"`
	CurrentRevisionID       *uint64                     `gorm:"index" json:"-"`
	NextRevisionNumber      uint64                      `gorm:"not null;default:1" json:"nextRevisionNumber"`
	Generation              uint64                      `gorm:"not null;default:0" json:"generation"`
	ObservedGeneration      uint64                      `gorm:"not null;default:0" json:"observedGeneration"`
	SyncStatus              string                      `gorm:"type:varchar(32);not null;index" json:"syncStatus"`
	HealthStatus            string                      `gorm:"type:varchar(32);not null;index" json:"healthStatus"`
	OwnershipKey            string                      `gorm:"type:varchar(160);not null;uniqueIndex" json:"ownershipKey"`
	LastReconciledAt        *time.Time                  `gorm:"type:datetime(3)" json:"lastReconciledAt,omitempty"`
	CreatedBy               uint64                      `gorm:"not null" json:"createdBy"`
	UpdatedBy               uint64                      `gorm:"not null" json:"updatedBy"`
	LegacySourceID          *uint64                     `gorm:"index" json:"legacySourceId,omitempty"`
	CapabilityV2Timestamps
}

func (Installation) TableName() string { return "k8s_addon_installations" }

type Revision struct {
	CapabilityV2Identity
	InstallationID              uint64    `gorm:"not null;uniqueIndex:uk_addon_installation_revision,priority:1" json:"-"`
	RevisionNumber              uint64    `gorm:"not null;uniqueIndex:uk_addon_installation_revision,priority:2" json:"revisionNumber"`
	HelmRevision                *uint32   `gorm:"index" json:"helmRevision,omitempty"`
	PackageVersionID            uint64    `gorm:"not null;index" json:"-"`
	ArtifactID                  *uint64   `gorm:"index" json:"-"`
	ArtifactDigest              string    `gorm:"type:char(64);not null;index" json:"artifactDigest"`
	EffectiveValuesRedactedJSON string    `gorm:"column:effective_values_redacted_json;type:json;not null" json:"-"`
	SecretRefsJSON              string    `gorm:"column:secret_refs_json;type:json;not null" json:"-"`
	DisplayManifestDigest       string    `gorm:"type:char(64);not null" json:"displayManifestDigest"`
	ExecutionBundleMAC          string    `gorm:"column:execution_bundle_mac;type:varchar(255);not null" json:"-"`
	MACKeyVersion               string    `gorm:"column:mac_key_version;type:varchar(96);not null" json:"-"`
	ResourceInventoryJSON       string    `gorm:"column:resource_inventory_json;type:json;not null" json:"-"`
	SourceOperationID           uint64    `gorm:"not null;uniqueIndex:uk_addon_revision_source_operation" json:"-"`
	RollbackFromRevisionID      *uint64   `gorm:"index" json:"-"`
	CreatedAt                   time.Time `gorm:"type:datetime(3);not null" json:"createdAt"`
}

func (Revision) TableName() string { return "k8s_addon_revisions" }

type IntegrationBinding struct {
	CapabilityV2Identity
	ClusterID          uint64     `gorm:"not null;uniqueIndex:uk_cluster_integration,priority:1" json:"clusterId"`
	IntegrationKey     string     `gorm:"type:varchar(120);not null;uniqueIndex:uk_cluster_integration,priority:2" json:"integrationKey"`
	EndpointURL        *string    `gorm:"type:varchar(1000)" json:"endpointUrl,omitempty"`
	AuthSecretRef      *string    `gorm:"type:varchar(512)" json:"-"`
	TLSConfigJSON      string     `gorm:"column:tls_config_json;type:json;not null" json:"-"`
	ConfigJSON         string     `gorm:"column:config_json;type:json;not null" json:"-"`
	BindingStatus      string     `gorm:"type:varchar(24);not null;index" json:"bindingStatus"`
	Generation         uint64     `gorm:"not null;default:0" json:"generation"`
	ObservedGeneration uint64     `gorm:"not null;default:0" json:"observedGeneration"`
	HealthStatus       string     `gorm:"type:varchar(32);not null;index" json:"healthStatus"`
	CapabilitiesJSON   string     `gorm:"column:capabilities_json;type:json;not null" json:"-"`
	LastTestedAt       *time.Time `gorm:"type:datetime(3)" json:"lastTestedAt,omitempty"`
	CreatedBy          uint64     `gorm:"not null" json:"createdBy"`
	UpdatedBy          uint64     `gorm:"not null" json:"updatedBy"`
	CapabilityV2Timestamps
}

func (IntegrationBinding) TableName() string { return "k8s_integration_bindings" }

type IntegrationTestReceipt struct {
	CapabilityV2Identity
	ClusterID               uint64     `gorm:"not null;uniqueIndex:uk_integration_receipt_idempotency,priority:2;index" json:"clusterId"`
	IntegrationKey          string     `gorm:"type:varchar(120);not null;uniqueIndex:uk_integration_receipt_idempotency,priority:3" json:"integrationKey"`
	OperatorID              uint64     `gorm:"not null;uniqueIndex:uk_integration_receipt_idempotency,priority:1" json:"operatorId"`
	Intent                  string     `gorm:"type:varchar(24);not null" json:"intent"`
	BaseBindingUID          *string    `gorm:"type:char(26)" json:"baseBindingUid,omitempty"`
	BaseGeneration          uint64     `gorm:"not null;default:0" json:"baseGeneration"`
	BaseETag                *string    `gorm:"column:base_etag;type:varchar(160)" json:"baseEtag,omitempty"`
	CanonicalConfigRedacted string     `gorm:"column:canonical_config_redacted;type:json;not null" json:"-"`
	RequestHash             string     `gorm:"type:char(64);not null" json:"requestHash"`
	IdempotencyKey          string     `gorm:"type:varchar(120);not null;uniqueIndex:uk_integration_receipt_idempotency,priority:4" json:"-"`
	SecretRefVersion        *string    `gorm:"type:varchar(512)" json:"-"`
	ResultJSON              string     `gorm:"column:result_json;type:json;not null" json:"-"`
	ExpiresAt               time.Time  `gorm:"type:datetime(3);not null;index" json:"expiresAt"`
	ConsumedBindingID       *uint64    `gorm:"index" json:"-"`
	ConsumedAt              *time.Time `gorm:"type:datetime(3)" json:"consumedAt,omitempty"`
	CreatedAt               time.Time  `gorm:"type:datetime(3);not null" json:"createdAt"`
}

func (IntegrationTestReceipt) TableName() string {
	return "k8s_integration_test_receipts"
}

type ComponentObservation struct {
	CapabilityV2Identity
	ClusterID            uint64     `gorm:"not null;uniqueIndex:uk_component_observation,priority:1" json:"clusterId"`
	ComponentKey         string     `gorm:"type:varchar(160);not null;uniqueIndex:uk_component_observation,priority:2" json:"componentKey"`
	Source               string     `gorm:"type:varchar(24);not null" json:"source"`
	PresenceStatus       string     `gorm:"type:varchar(24);not null;index" json:"presenceStatus"`
	HealthStatus         string     `gorm:"type:varchar(32);not null;index" json:"healthStatus"`
	Version              *string    `gorm:"type:varchar(160)" json:"version,omitempty"`
	CapabilitiesJSON     string     `gorm:"column:capabilities_json;type:json;not null" json:"-"`
	EvidenceJSONRedacted string     `gorm:"column:evidence_json_redacted;type:json;not null" json:"-"`
	DetectorKey          string     `gorm:"type:varchar(160);not null" json:"detectorKey"`
	DetectorVersion      string     `gorm:"type:varchar(96);not null" json:"detectorVersion"`
	DetectorGeneration   uint64     `gorm:"not null;default:0" json:"detectorGeneration"`
	ObservedAt           *time.Time `gorm:"type:datetime(3)" json:"observedAt,omitempty"`
	ExpiresAt            *time.Time `gorm:"type:datetime(3);index" json:"expiresAt,omitempty"`
	ConsecutiveFailures  uint32     `gorm:"not null;default:0" json:"consecutiveFailures"`
	NextProbeAt          time.Time  `gorm:"type:datetime(3);not null;index" json:"nextProbeAt"`
	LastErrorCode        *string    `gorm:"type:varchar(96)" json:"lastErrorCode,omitempty"`
	LastErrorMessage     *string    `gorm:"type:text" json:"lastErrorMessage,omitempty"`
	CapabilityV2Timestamps
}

func (ComponentObservation) TableName() string { return "k8s_component_observations" }

type Condition struct {
	CapabilityV2Identity
	SubjectType        string     `gorm:"type:varchar(48);not null;uniqueIndex:uk_capability_condition,priority:1" json:"subjectType"`
	SubjectUID         string     `gorm:"type:char(26);not null;uniqueIndex:uk_capability_condition,priority:2" json:"subjectUid"`
	ConditionType      string     `gorm:"type:varchar(96);not null;uniqueIndex:uk_capability_condition,priority:3" json:"type"`
	ClusterID          *uint64    `gorm:"index" json:"clusterId,omitempty"`
	Status             string     `gorm:"type:varchar(16);not null;index" json:"status"`
	Reason             string     `gorm:"type:varchar(96);not null" json:"reason"`
	Message            string     `gorm:"type:text;not null" json:"message"`
	ObservedGeneration uint64     `gorm:"not null;default:0" json:"observedGeneration"`
	LastProbeAt        *time.Time `gorm:"type:datetime(3)" json:"lastProbeAt,omitempty"`
	LastTransitionAt   time.Time  `gorm:"type:datetime(3);not null" json:"lastTransitionAt"`
	CapabilityV2Timestamps
}

func (Condition) TableName() string { return "k8s_capability_conditions" }

type Preflight struct {
	CapabilityV2Identity
	ClusterID                    uint64     `gorm:"not null;index" json:"clusterId"`
	OperatorID                   uint64     `gorm:"not null;index" json:"operatorId"`
	Action                       string     `gorm:"type:varchar(96);not null;index" json:"action"`
	InstallationID               *uint64    `gorm:"index" json:"-"`
	PackageVersionID             uint64     `gorm:"not null;index" json:"-"`
	ArtifactDigest               string     `gorm:"type:char(64);not null" json:"artifactDigest"`
	TargetJSON                   string     `gorm:"column:target_json;type:json;not null" json:"-"`
	RequestHash                  string     `gorm:"type:char(64);not null;index" json:"requestHash"`
	DisplayManifestDigest        string     `gorm:"type:char(64);not null" json:"displayManifestDigest"`
	ExecutionBundleMAC           string     `gorm:"column:execution_bundle_mac;type:varchar(255);not null" json:"-"`
	MACKeyVersion                string     `gorm:"column:mac_key_version;type:varchar(96);not null" json:"-"`
	RendererVersion              string     `gorm:"type:varchar(160);not null" json:"rendererVersion"`
	RenderContextHash            string     `gorm:"type:char(64);not null" json:"renderContextHash"`
	ResourceBaselineHash         string     `gorm:"type:char(64);not null" json:"resourceBaselineHash"`
	CanonicalCommandJSONRedacted string     `gorm:"column:canonical_command_json_redacted;type:json;not null" json:"-"`
	EffectiveValuesRedactedJSON  string     `gorm:"column:effective_values_redacted_json;type:json;not null" json:"-"`
	SecretRefVersionsJSON        string     `gorm:"column:secret_ref_versions_json;type:json;not null" json:"-"`
	BaseRevisionID               *uint64    `gorm:"index" json:"-"`
	BaseGeneration               uint64     `gorm:"not null;default:0" json:"baseGeneration"`
	RiskSetHash                  string     `gorm:"type:char(64);not null" json:"riskSetHash"`
	ResultJSON                   string     `gorm:"column:result_json;type:json;not null" json:"-"`
	ExpiresAt                    time.Time  `gorm:"type:datetime(3);not null;index" json:"expiresAt"`
	ConsumedOperationID          *uint64    `gorm:"uniqueIndex" json:"-"`
	ConsumedAt                   *time.Time `gorm:"type:datetime(3)" json:"consumedAt,omitempty"`
	CapabilityV2Timestamps
}

func (Preflight) TableName() string { return "k8s_addon_preflights" }

type AuditOutbox struct {
	CapabilityV2Identity
	AggregateType       string     `gorm:"type:varchar(64);not null;index:idx_addon_audit_outbox_aggregate,priority:1" json:"aggregateType"`
	AggregateUID        string     `gorm:"type:char(26);not null;index:idx_addon_audit_outbox_aggregate,priority:2" json:"aggregateUid"`
	EventType           string     `gorm:"type:varchar(96);not null;index" json:"eventType"`
	PayloadRedactedJSON string     `gorm:"column:payload_redacted_json;type:json;not null" json:"-"`
	RequestID           string     `gorm:"type:varchar(120);not null;index" json:"requestId"`
	TraceID             *string    `gorm:"type:varchar(120);index" json:"traceId,omitempty"`
	ActorID             uint64     `gorm:"not null;index" json:"actorId"`
	ActorName           string     `gorm:"type:varchar(160);not null" json:"actorName"`
	OperationID         *uint64    `gorm:"index" json:"-"`
	DedupeKey           string     `gorm:"type:varchar(255);not null;uniqueIndex:uk_addon_audit_outbox_dedupe" json:"-"`
	DeliveryStatus      string     `gorm:"type:varchar(24);not null;index:idx_addon_audit_outbox_claim,priority:1" json:"deliveryStatus"`
	Attempt             uint32     `gorm:"not null;default:0" json:"attempt"`
	AvailableAt         time.Time  `gorm:"type:datetime(3);not null;index:idx_addon_audit_outbox_claim,priority:2" json:"availableAt"`
	LeaseOwner          *string    `gorm:"type:varchar(160)" json:"-"`
	LeaseToken          *string    `gorm:"type:char(36)" json:"-"`
	LeaseExpiresAt      *time.Time `gorm:"type:datetime(3);index" json:"leaseExpiresAt,omitempty"`
	PublishedAt         *time.Time `gorm:"type:datetime(3)" json:"publishedAt,omitempty"`
	LastErrorCode       *string    `gorm:"type:varchar(96)" json:"lastErrorCode,omitempty"`
	LastErrorMessage    *string    `gorm:"type:text" json:"lastErrorMessage,omitempty"`
	CapabilityV2Timestamps
}

func (AuditOutbox) TableName() string { return "k8s_addon_audit_outbox" }
