// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

// Package capability contains the versioned, transport-independent contracts
// for the Kubernetes capability centre.  Keeping these DTOs outside the HTTP
// package makes the application projection reusable by capability-v2 and the
// temporary addon-v1 compatibility adapter.
package capability

import (
	"encoding/json"
	"time"
)

const SchemaVersion = "capability-v2"

type HealthStatus string

const (
	HealthHealthy     HealthStatus = "Healthy"
	HealthProgressing HealthStatus = "Progressing"
	HealthDegraded    HealthStatus = "Degraded"
	HealthSuspended   HealthStatus = "Suspended"
	HealthUnknown     HealthStatus = "Unknown"
)

type SyncStatus string

const (
	SyncSynced    SyncStatus = "Synced"
	SyncOutOfSync SyncStatus = "OutOfSync"
	SyncUnknown   SyncStatus = "Unknown"
)

type CatalogStatus string

const (
	CatalogActive     CatalogStatus = "Active"
	CatalogDeprecated CatalogStatus = "Deprecated"
	CatalogBlocked    CatalogStatus = "Blocked"
)

type LifecycleStatus string

const (
	LifecyclePending     LifecycleStatus = "Pending"
	LifecycleInstalled   LifecycleStatus = "Installed"
	LifecycleUninstalled LifecycleStatus = "Uninstalled"
	LifecycleDetached    LifecycleStatus = "Detached"
)

type CompatibilityStatus string

const (
	CompatibilityCompatible   CompatibilityStatus = "Compatible"
	CompatibilityIncompatible CompatibilityStatus = "Incompatible"
	CompatibilityUnknown      CompatibilityStatus = "Unknown"
)

type FreshnessStatus string

const (
	FreshnessFresh   FreshnessStatus = "Fresh"
	FreshnessStale   FreshnessStatus = "Stale"
	FreshnessUnknown FreshnessStatus = "Unknown"
)

type OperationStatus string

const (
	OperationPending   OperationStatus = "Pending"
	OperationRunning   OperationStatus = "Running"
	OperationSucceeded OperationStatus = "Succeeded"
	OperationFailed    OperationStatus = "Failed"
	OperationCancelled OperationStatus = "Cancelled"
)

type ActionName string

const (
	ActionCapabilityOpen              ActionName = "capability.open"
	ActionInstallationInstall         ActionName = "installation.install"
	ActionInstallationUpgrade         ActionName = "installation.upgrade"
	ActionInstallationRollback        ActionName = "installation.rollback"
	ActionInstallationUninstall       ActionName = "installation.uninstall"
	ActionInstallationReconcile       ActionName = "installation.reconcile"
	ActionInstallationExport          ActionName = "installation.export"
	ActionInstallationDetach          ActionName = "installation.detach"
	ActionInstallationMigrate         ActionName = "installation.migrate"
	ActionInstallationResolveRecovery ActionName = "installation.resolveRecovery"
	ActionIntegrationBind             ActionName = "integration.bind"
	ActionIntegrationUnbind           ActionName = "integration.unbind"
	ActionIntegrationTest             ActionName = "integration.test"
	ActionIntegrationDiscover         ActionName = "integration.discover"
	ActionComponentObserve            ActionName = "component.observe"
	ActionOperationCancel             ActionName = "operation.cancel"
	ActionRepositorySync              ActionName = "repository.sync"
	ActionPackageVersionBlock         ActionName = "packageVersion.block"
	ActionPackageVersionUnblock       ActionName = "packageVersion.unblock"
)

type EligibilityState string

const (
	EligibilityAllowed           EligibilityState = "allowed"
	EligibilityDenied            EligibilityState = "denied"
	EligibilityRequiresPreflight EligibilityState = "requiresPreflight"
)

type ActionEligibility struct {
	Name       ActionName       `json:"name"`
	State      EligibilityState `json:"state"`
	ReasonCode string           `json:"reasonCode,omitempty"`
	Reason     string           `json:"reason,omitempty"`
}

type Condition struct {
	Type               string `json:"type"`
	Status             string `json:"status"`
	Reason             string `json:"reason"`
	Message            string `json:"message"`
	ObservedGeneration uint64 `json:"observedGeneration"`
	LastTransitionAt   string `json:"lastTransitionAt"`
}

type DetailRef struct {
	Kind string `json:"kind"`
	Key  string `json:"key"`
}

type ComponentSummary struct {
	Key         string          `json:"key"`
	DisplayName string          `json:"displayName"`
	Source      string          `json:"source"`
	Presence    string          `json:"presence"`
	Health      HealthStatus    `json:"health"`
	Version     *string         `json:"version"`
	Freshness   FreshnessStatus `json:"freshness"`
	ObservedAt  *string         `json:"observedAt"`
}

type IntegrationSummary struct {
	Key           string          `json:"key"`
	DisplayName   string          `json:"displayName"`
	BindingStatus string          `json:"bindingStatus"`
	Health        HealthStatus    `json:"health"`
	Freshness     FreshnessStatus `json:"freshness"`
	ObservedAt    *string         `json:"observedAt"`
}

type LifecycleSummary struct {
	Pending     int64 `json:"pending"`
	Installed   int64 `json:"installed"`
	Uninstalled int64 `json:"uninstalled"`
	Detached    int64 `json:"detached"`
}

type VersionSummary struct {
	Mode                 string   `json:"mode"`
	Versions             []string `json:"versions"`
	UpdateAvailableCount int64    `json:"updateAvailableCount"`
}

type Progress struct {
	CurrentStep *string `json:"currentStep"`
	Completed   int     `json:"completed"`
	Total       int     `json:"total"`
}

type OperatorSummary struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

type OperationError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type OperationSummary struct {
	ID                string          `json:"id"`
	Legacy            bool            `json:"legacy"`
	LegacyRecoverable bool            `json:"legacyRecoverable"`
	TargetType        string          `json:"targetType"`
	TargetID          string          `json:"targetId"`
	InstallationID    *string         `json:"installationId"`
	ClusterID         *string         `json:"clusterId"`
	Namespace         *string         `json:"namespace"`
	ReleaseName       *string         `json:"releaseName"`
	Action            ActionName      `json:"action"`
	Status            OperationStatus `json:"status"`
	Progress          Progress        `json:"progress"`
	Operator          OperatorSummary `json:"operator"`
	RequestID         *string         `json:"requestId"`
	CanCancel         bool            `json:"canCancel"`
	CreatedAt         string          `json:"createdAt"`
	StartedAt         *string         `json:"startedAt"`
	FinishedAt        *string         `json:"finishedAt"`
	Error             *OperationError `json:"error"`
}

type InstallationPreview struct {
	ID              string          `json:"id"`
	PackageKey      string          `json:"packageKey"`
	Namespace       string          `json:"namespace"`
	ReleaseName     string          `json:"releaseName"`
	LifecycleStatus LifecycleStatus `json:"lifecycleStatus"`
	Health          HealthStatus    `json:"health"`
	Sync            SyncStatus      `json:"sync"`
	Version         *string         `json:"version"`
	UpdatedAt       string          `json:"updatedAt"`
}

type CatalogItem struct {
	Key                     string                `json:"key"`
	Kind                    string                `json:"kind"`
	Category                string                `json:"category"`
	DisplayName             string                `json:"displayName"`
	Description             string                `json:"description"`
	Stability               string                `json:"stability"`
	CatalogStatus           CatalogStatus         `json:"catalogStatus"`
	DetailRef               *DetailRef            `json:"detailRef,omitempty"`
	ManagementMode          string                `json:"managementMode"`
	LifecycleSummary        LifecycleSummary      `json:"lifecycleSummary"`
	Health                  HealthStatus          `json:"health"`
	Sync                    SyncStatus            `json:"sync"`
	Compatibility           CompatibilityStatus   `json:"compatibility"`
	Freshness               FreshnessStatus       `json:"freshness"`
	LastObservedAt          *string               `json:"lastObservedAt"`
	ActiveOperationCount    int64                 `json:"activeOperationCount"`
	ActiveOperationsPreview []OperationSummary    `json:"activeOperationsPreview"`
	InstallationCount       int64                 `json:"installationCount"`
	InstallationsPreview    []InstallationPreview `json:"installationsPreview"`
	VersionSummary          VersionSummary        `json:"versionSummary"`
	ComponentSummaries      []ComponentSummary    `json:"componentSummaries"`
	IntegrationSummaries    []IntegrationSummary  `json:"integrationSummaries"`
	Conditions              []Condition           `json:"conditions"`
	ActionEligibility       []ActionEligibility   `json:"actionEligibility"`
}

type CatalogPayload struct {
	SchemaVersion string        `json:"schemaVersion"`
	ClusterID     string        `json:"clusterId"`
	ObservedAt    string        `json:"observedAt"`
	Items         []CatalogItem `json:"items"`
	Page          int           `json:"page"`
	PageSize      int           `json:"pageSize"`
	Total         int64         `json:"total"`
}

type CompositionItem struct {
	SubjectKind              string `json:"subjectKind"`
	Key                      string `json:"key"`
	Role                     string `json:"role"`
	ContributesHealth        bool   `json:"contributesHealth"`
	ContributesSync          bool   `json:"contributesSync"`
	ContributesCompatibility bool   `json:"contributesCompatibility"`
	SortOrder                int    `json:"sortOrder"`
}

type AvailablePackage struct {
	PackageKey    string              `json:"packageKey"`
	DisplayName   string              `json:"displayName"`
	Compatibility CompatibilityStatus `json:"compatibility"`
	CatalogStatus CatalogStatus       `json:"catalogStatus"`
}

type DetailPayload struct {
	SchemaVersion     string             `json:"schemaVersion"`
	ClusterID         string             `json:"clusterId"`
	Capability        CatalogItem        `json:"capability"`
	Composition       []CompositionItem  `json:"composition"`
	AvailablePackages []AvailablePackage `json:"availablePackages"`
}

type RevisionSummary struct {
	ID                     string                `json:"id"`
	RevisionNumber         uint64                `json:"revisionNumber"`
	HelmRevision           *int                  `json:"helmRevision"`
	PackageVersion         PackageVersionSummary `json:"packageVersion"`
	DisplayManifestDigest  string                `json:"displayManifestDigest"`
	RollbackFromRevisionID *string               `json:"rollbackFromRevisionId"`
	CreatedAt              string                `json:"createdAt"`
}

type PackageVersionSummary struct {
	ID             string  `json:"id"`
	Version        string  `json:"version"`
	AppVersion     *string `json:"appVersion"`
	ArtifactDigest string  `json:"artifactDigest"`
}

type InstallationSummary struct {
	ID                 string              `json:"id"`
	PackageKey         string              `json:"packageKey"`
	DisplayName        string              `json:"displayName"`
	ClusterID          string              `json:"clusterId"`
	Namespace          string              `json:"namespace"`
	ReleaseName        string              `json:"releaseName"`
	Generation         uint64              `json:"generation"`
	ObservedGeneration uint64              `json:"observedGeneration"`
	ETag               string              `json:"etag"`
	LifecycleStatus    LifecycleStatus     `json:"lifecycleStatus"`
	Health             HealthStatus        `json:"health"`
	Sync               SyncStatus          `json:"sync"`
	Compatibility      CompatibilityStatus `json:"compatibility"`
	Freshness          FreshnessStatus     `json:"freshness"`
	LastObservedAt     *string             `json:"lastObservedAt"`
	CurrentRevision    *RevisionSummary    `json:"currentRevision"`
	ActiveOperation    *OperationSummary   `json:"activeOperation"`
	ActionEligibility  []ActionEligibility `json:"actionEligibility"`
	UpdatedAt          string              `json:"updatedAt"`
}

type ResourceSummary struct {
	APIVersion string       `json:"apiVersion"`
	Kind       string       `json:"kind"`
	Namespace  *string      `json:"namespace"`
	Name       string       `json:"name"`
	Health     HealthStatus `json:"health"`
}

type RecoveryHoldSummary struct {
	Generation        uint64 `json:"generation"`
	ReasonCode        string `json:"reasonCode"`
	SourceOperationID string `json:"sourceOperationId"`
	HeldAt            string `json:"heldAt"`
}

type InstallationDetail struct {
	InstallationSummary
	Conditions              []Condition          `json:"conditions"`
	Resources               []ResourceSummary    `json:"resources"`
	EffectiveValuesRedacted json.RawMessage      `json:"effectiveValuesRedacted"`
	RevisionsPreview        []RevisionSummary    `json:"revisionsPreview"`
	RecoveryHold            *RecoveryHoldSummary `json:"recoveryHold"`
}

type InstallationDetailPayload struct {
	SchemaVersion string             `json:"schemaVersion"`
	Installation  InstallationDetail `json:"installation"`
}

type PagedInstallationPayload struct {
	SchemaVersion string                `json:"schemaVersion"`
	Items         []InstallationSummary `json:"items"`
	Page          int                   `json:"page"`
	PageSize      int                   `json:"pageSize"`
	Total         int64                 `json:"total"`
}

type OperationDetail struct {
	OperationSummary
	SchemaVersion     string  `json:"schemaVersion"`
	ExecutionPhase    *string `json:"executionPhase"`
	Attempt           int     `json:"attempt"`
	MaxAttempts       int     `json:"maxAttempts"`
	CancelRequestedAt *string `json:"cancelRequestedAt"`
}

type PagedOperationPayload struct {
	SchemaVersion string             `json:"schemaVersion"`
	Items         []OperationSummary `json:"items"`
	Page          int                `json:"page"`
	PageSize      int                `json:"pageSize"`
	Total         int64              `json:"total"`
}

type SecretRefMetadata struct {
	Ref                         string         `json:"ref"`
	DisplayNameMasked           string         `json:"displayNameMasked"`
	Provider                    string         `json:"provider"`
	Purpose                     string         `json:"purpose"`
	Scope                       SecretRefScope `json:"scope"`
	Version                     string         `json:"version"`
	HistoricalVersionResolvable bool           `json:"historicalVersionResolvable"`
}

type SecretRefScope struct {
	TenantID  string  `json:"tenantId"`
	ClusterID *string `json:"clusterId,omitempty"`
	Namespace *string `json:"namespace,omitempty"`
}

type IntegrationAuth struct {
	Configured bool               `json:"configured"`
	SecretRef  *SecretRefMetadata `json:"secretRef"`
}

type IntegrationTLS struct {
	Mode               string  `json:"mode"`
	ServerName         *string `json:"serverName"`
	CustomCAConfigured bool    `json:"customCAConfigured"`
}

type IntegrationEndpoint struct {
	Type        string `json:"type"`
	LogicalURL  string `json:"logicalUrl,omitempty"`
	Namespace   string `json:"namespace,omitempty"`
	ServiceName string `json:"serviceName,omitempty"`
	Port        int    `json:"port,omitempty"`
	Scheme      string `json:"scheme,omitempty"`
}

type IntegrationBinding struct {
	ID                 string               `json:"id"`
	ClusterID          string               `json:"clusterId"`
	IntegrationKey     string               `json:"integrationKey"`
	DisplayName        string               `json:"displayName"`
	BindingStatus      string               `json:"bindingStatus"`
	Generation         uint64               `json:"generation"`
	ObservedGeneration uint64               `json:"observedGeneration"`
	ETag               string               `json:"etag"`
	Endpoint           *IntegrationEndpoint `json:"endpoint"`
	Auth               IntegrationAuth      `json:"auth"`
	TLS                IntegrationTLS       `json:"tls"`
	NonSensitiveConfig json.RawMessage      `json:"nonSensitiveConfig"`
	Health             HealthStatus         `json:"health"`
	Freshness          FreshnessStatus      `json:"freshness"`
	LastObservedAt     *string              `json:"lastObservedAt"`
	LastTestedAt       *string              `json:"lastTestedAt"`
	Capabilities       map[string]bool      `json:"capabilities"`
	Conditions         []Condition          `json:"conditions"`
	ActionEligibility  []ActionEligibility  `json:"actionEligibility"`
	UpdatedAt          string               `json:"updatedAt"`
}

type IntegrationDetailPayload struct {
	SchemaVersion string             `json:"schemaVersion"`
	Binding       IntegrationBinding `json:"binding"`
}

type PagedIntegrationPayload struct {
	SchemaVersion string               `json:"schemaVersion"`
	Items         []IntegrationBinding `json:"items"`
	Page          int                  `json:"page"`
	PageSize      int                  `json:"pageSize"`
	Total         int64                `json:"total"`
}

func RFC3339(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}
