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

const CapabilityV2SchemaVersion = "capability-v2"

// CapabilityV2Identity is embedded by persisted entities that have a public API
// identity. Internal references always use ID; APIs must only expose UID.
type CapabilityV2Identity struct {
	ID  uint64 `gorm:"primaryKey;autoIncrement" json:"-"`
	UID string `gorm:"type:char(26);not null;uniqueIndex" json:"uid"`
}

type CapabilityV2Timestamps struct {
	CreatedAt time.Time `gorm:"type:datetime(3);not null" json:"createdAt"`
	UpdatedAt time.Time `gorm:"type:datetime(3);not null" json:"updatedAt"`
}

type CapabilityCatalogKind string

const (
	CapabilityCatalogKindSuite       CapabilityCatalogKind = "suite"
	CapabilityCatalogKindComponent   CapabilityCatalogKind = "component"
	CapabilityCatalogKindIntegration CapabilityCatalogKind = "integration"
)

type CapabilityCatalogStatus string

const (
	CapabilityCatalogStatusActive     CapabilityCatalogStatus = "Active"
	CapabilityCatalogStatusDeprecated CapabilityCatalogStatus = "Deprecated"
	CapabilityCatalogStatusBlocked    CapabilityCatalogStatus = "Blocked"
)

type RepositoryType string

const (
	RepositoryTypeHelmHTTP RepositoryType = "helm-http"
	RepositoryTypeHelmOCI  RepositoryType = "helm-oci"
)

type RepositorySyncStatus string

const (
	RepositorySyncStatusNeverSynced RepositorySyncStatus = "NeverSynced"
	RepositorySyncStatusSyncing     RepositorySyncStatus = "Syncing"
	RepositorySyncStatusReady       RepositorySyncStatus = "Ready"
	RepositorySyncStatusFailed      RepositorySyncStatus = "Failed"
)

type PackageLifecycleStatus string

const (
	PackageLifecycleStatusActive     PackageLifecycleStatus = "Active"
	PackageLifecycleStatusDeprecated PackageLifecycleStatus = "Deprecated"
	PackageLifecycleStatusBlocked    PackageLifecycleStatus = "Blocked"
)

type InstallationManagementMode string

const (
	InstallationManagementModeManaged       InstallationManagementMode = "Managed"
	InstallationManagementModeAdopted       InstallationManagementMode = "Adopted"
	InstallationManagementModeLegacyManaged InstallationManagementMode = "LegacyManaged"
	InstallationManagementModeDetached      InstallationManagementMode = "Detached"
)

type InstallationLifecycleStatus string

const (
	InstallationLifecycleStatusPending     InstallationLifecycleStatus = "Pending"
	InstallationLifecycleStatusInstalled   InstallationLifecycleStatus = "Installed"
	InstallationLifecycleStatusUninstalled InstallationLifecycleStatus = "Uninstalled"
	InstallationLifecycleStatusDetached    InstallationLifecycleStatus = "Detached"
)

type OperationStatus string

const (
	OperationStatusPending   OperationStatus = "Pending"
	OperationStatusRunning   OperationStatus = "Running"
	OperationStatusSucceeded OperationStatus = "Succeeded"
	OperationStatusFailed    OperationStatus = "Failed"
	OperationStatusCancelled OperationStatus = "Cancelled"
)

type RecoveryHoldStatus string

const (
	RecoveryHoldStatusActive   RecoveryHoldStatus = "Active"
	RecoveryHoldStatusReleased RecoveryHoldStatus = "Released"
)

type EngineOwner string

const (
	EngineOwnerLegacy EngineOwner = "Legacy"
	EngineOwnerNew    EngineOwner = "New"
)

// CatalogDefinition is the version-controlled registry entry. It deliberately
// has no TableName: P2 ships definitions with the service instead of creating a
// second mutable catalog source of truth.
type CatalogDefinition struct {
	Key         string                    `json:"key"`
	Kind        CapabilityCatalogKind     `json:"kind"`
	Category    string                    `json:"category"`
	DisplayName string                    `json:"displayName"`
	Description string                    `json:"description"`
	Stability   string                    `json:"stability"`
	DetailKind  string                    `json:"detailKind"`
	DetailKey   string                    `json:"detailKey"`
	DriverKey   string                    `json:"driverKey"`
	FeatureGate string                    `json:"featureGate"`
	Composition []CatalogCompositionEntry `json:"composition"`
	SortOrder   int                       `json:"sortOrder"`
	Status      CapabilityCatalogStatus   `json:"catalogStatus"`
}

type CatalogCompositionEntry struct {
	ParticipantType          string `json:"participantType"`
	ParticipantKey           string `json:"participantKey"`
	Required                 bool   `json:"required"`
	ContributesHealth        bool   `json:"contributesHealth"`
	ContributesSync          bool   `json:"contributesSync"`
	ContributesCompatibility bool   `json:"contributesCompatibility"`
	SortOrder                int    `json:"sortOrder"`
}
