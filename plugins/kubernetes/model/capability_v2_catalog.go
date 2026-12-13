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

// Repository describes an approved immutable-source package repository.
type Repository struct {
	CapabilityV2Identity
	RepositoryKey        string               `gorm:"type:varchar(120);not null;uniqueIndex:uk_addon_repository_key" json:"repositoryKey"`
	DisplayName          string               `gorm:"type:varchar(160);not null" json:"displayName"`
	RepositoryType       RepositoryType       `gorm:"type:varchar(32);not null" json:"repositoryType"`
	URL                  string               `gorm:"type:varchar(1000);not null" json:"url"`
	AuthSecretRef        *string              `gorm:"type:varchar(512)" json:"-"`
	CASecretRef          *string              `gorm:"type:varchar(512)" json:"-"`
	TrustPolicyJSON      string               `gorm:"column:trust_policy_json;type:json;not null" json:"-"`
	Enabled              bool                 `gorm:"not null;default:true;index" json:"enabled"`
	SyncStatus           RepositorySyncStatus `gorm:"type:varchar(32);not null;default:NeverSynced;index" json:"syncStatus"`
	SyncGeneration       uint64               `gorm:"not null;default:0" json:"syncGeneration"`
	ActiveSyncSnapshotID *uint64              `gorm:"index" json:"-"`
	IndexDigest          *string              `gorm:"type:char(64)" json:"indexDigest,omitempty"`
	LastSyncedAt         *time.Time           `gorm:"type:datetime(3)" json:"lastSyncedAt,omitempty"`
	LastErrorCode        *string              `gorm:"type:varchar(96)" json:"lastErrorCode,omitempty"`
	LastErrorMessage     *string              `gorm:"type:text" json:"lastErrorMessage,omitempty"`
	CreatedBy            uint64               `gorm:"not null;default:0" json:"createdBy"`
	UpdatedBy            uint64               `gorm:"not null;default:0" json:"updatedBy"`
	CapabilityV2Timestamps
}

func (Repository) TableName() string { return "k8s_addon_repositories" }

type RepositorySyncSnapshot struct {
	CapabilityV2Identity
	RepositoryID      uint64     `gorm:"not null;index:idx_addon_repository_snapshots_repo_generation,priority:1" json:"-"`
	SourceOperationID *uint64    `gorm:"uniqueIndex:uk_addon_repository_snapshots_source_operation" json:"-"`
	Generation        uint64     `gorm:"not null;index:idx_addon_repository_snapshots_repo_generation,priority:2" json:"generation"`
	Status            string     `gorm:"type:varchar(32);not null;index" json:"status"`
	IndexDigest       *string    `gorm:"type:char(64)" json:"indexDigest,omitempty"`
	FailureCode       *string    `gorm:"type:varchar(96)" json:"failureCode,omitempty"`
	FailureMessage    *string    `gorm:"type:text" json:"failureMessage,omitempty"`
	ActivatedAt       *time.Time `gorm:"type:datetime(3)" json:"activatedAt,omitempty"`
	CreatedAt         time.Time  `gorm:"type:datetime(3);not null" json:"createdAt"`
}

func (RepositorySyncSnapshot) TableName() string {
	return "k8s_addon_repository_sync_snapshots"
}

type RepositorySyncItem struct {
	CapabilityV2Identity
	SnapshotID        uint64    `gorm:"not null;uniqueIndex:uk_addon_repository_sync_item,priority:1" json:"-"`
	ItemKey           string    `gorm:"type:varchar(255);not null;uniqueIndex:uk_addon_repository_sync_item,priority:2" json:"itemKey"`
	ItemType          string    `gorm:"type:varchar(48);not null;index" json:"itemType"`
	PackageSourceName *string   `gorm:"type:varchar(255);index" json:"packageSourceName,omitempty"`
	Version           *string   `gorm:"type:varchar(128)" json:"version,omitempty"`
	ArtifactRef       *string   `gorm:"type:varchar(1024)" json:"artifactRef,omitempty"`
	ArtifactDigest    *string   `gorm:"type:char(64);index" json:"artifactDigest,omitempty"`
	CandidateJSON     string    `gorm:"column:candidate_json;type:json;not null" json:"-"`
	ValidationStatus  string    `gorm:"type:varchar(32);not null;index" json:"validationStatus"`
	ReasonCode        *string   `gorm:"type:varchar(96)" json:"reasonCode,omitempty"`
	ReasonMessage     *string   `gorm:"type:text" json:"reasonMessage,omitempty"`
	CreatedAt         time.Time `gorm:"type:datetime(3);not null" json:"createdAt"`
}

func (RepositorySyncItem) TableName() string {
	return "k8s_addon_repository_sync_items"
}

// RepositorySnapshotVersion is the immutable catalog-membership edge for one
// completely verified repository snapshot. Package membership is derived
// through PackageVersion.PackageID so a row cannot name a package that differs
// from the referenced version. Historical PackageVersion and Revision rows are
// retained even after this snapshot is no longer the repository's active one.
type RepositorySnapshotVersion struct {
	SnapshotID       uint64    `gorm:"primaryKey;autoIncrement:false" json:"-"`
	PackageVersionID uint64    `gorm:"primaryKey;autoIncrement:false;index" json:"-"`
	CreatedAt        time.Time `gorm:"type:datetime(3);not null" json:"-"`
}

func (RepositorySnapshotVersion) TableName() string {
	return "k8s_addon_repository_snapshot_versions"
}

type Artifact struct {
	CapabilityV2Identity
	Digest         string     `gorm:"type:char(64);not null;uniqueIndex:uk_addon_artifact_digest" json:"digest"`
	MediaType      string     `gorm:"type:varchar(160);not null" json:"mediaType"`
	Size           uint64     `gorm:"not null" json:"size"`
	StorageRef     string     `gorm:"type:varchar(1024);not null" json:"-"`
	VerifiedAt     *time.Time `gorm:"type:datetime(3)" json:"verifiedAt,omitempty"`
	RefCount       uint64     `gorm:"not null;default:0" json:"refCount"`
	RetentionUntil *time.Time `gorm:"type:datetime(3);index" json:"retentionUntil,omitempty"`
	CapabilityV2Timestamps
}

func (Artifact) TableName() string { return "k8s_addon_artifacts" }

type Package struct {
	CapabilityV2Identity
	PackageKey      string                 `gorm:"type:varchar(160);not null;uniqueIndex:uk_addon_package_key" json:"packageKey"`
	RepositoryID    uint64                 `gorm:"not null;uniqueIndex:uk_addon_package_source,priority:1" json:"-"`
	SourceName      string                 `gorm:"type:varchar(255);not null;uniqueIndex:uk_addon_package_source,priority:2" json:"sourceName"`
	DisplayName     string                 `gorm:"type:varchar(160);not null" json:"displayName"`
	Description     string                 `gorm:"type:text;not null" json:"description"`
	Category        string                 `gorm:"type:varchar(80);not null;index" json:"category"`
	PackageKind     CapabilityCatalogKind  `gorm:"type:varchar(32);not null;index" json:"packageKind"`
	DeliveryType    string                 `gorm:"type:varchar(32);not null;default:helm" json:"deliveryType"`
	IconKey         *string                `gorm:"type:varchar(120)" json:"iconKey,omitempty"`
	Homepage        *string                `gorm:"type:varchar(1000)" json:"homepage,omitempty"`
	SourceURL       *string                `gorm:"type:varchar(1000)" json:"sourceUrl,omitempty"`
	License         *string                `gorm:"type:varchar(120)" json:"license,omitempty"`
	MaintainersJSON string                 `gorm:"column:maintainers_json;type:json;not null" json:"-"`
	LifecycleStatus PackageLifecycleStatus `gorm:"type:varchar(32);not null;default:Active;index" json:"lifecycleStatus"`
	RiskLevel       string                 `gorm:"type:varchar(24);not null;index" json:"riskLevel"`
	CapabilityV2Timestamps
}

func (Package) TableName() string { return "k8s_addon_packages" }

type PackageVersion struct {
	CapabilityV2Identity
	PackageID             uint64                 `gorm:"not null;uniqueIndex:uk_addon_package_version,priority:1" json:"-"`
	Version               string                 `gorm:"type:varchar(128);not null;uniqueIndex:uk_addon_package_version,priority:2" json:"version"`
	AppVersion            *string                `gorm:"type:varchar(128)" json:"appVersion,omitempty"`
	ArtifactID            *uint64                `gorm:"index" json:"-"`
	ArtifactRef           string                 `gorm:"type:varchar(1024);not null" json:"artifactRef"`
	ArtifactDigest        string                 `gorm:"type:char(64);not null;index:idx_addon_package_digest" json:"artifactDigest"`
	KubeVersionConstraint *string                `gorm:"type:varchar(255)" json:"kubeVersionConstraint,omitempty"`
	ChartMetadataJSON     string                 `gorm:"column:chart_metadata_json;type:json;not null" json:"-"`
	ValuesSchemaJSON      string                 `gorm:"column:values_schema_json;type:json;not null" json:"-"`
	ValuesSchemaDigest    string                 `gorm:"type:char(64);not null" json:"valuesSchemaDigest"`
	UISchemaJSON          string                 `gorm:"column:ui_schema_json;type:json;not null" json:"-"`
	UISchemaDigest        string                 `gorm:"type:char(64);not null" json:"uiSchemaDigest"`
	DependenciesJSON      string                 `gorm:"column:dependencies_json;type:json;not null" json:"-"`
	ImagesJSON            string                 `gorm:"column:images_json;type:json;not null" json:"-"`
	CRDsJSON              string                 `gorm:"column:crds_json;type:json;not null" json:"-"`
	Changelog             *string                `gorm:"type:longtext" json:"changelog,omitempty"`
	SignatureStatus       string                 `gorm:"type:varchar(32);not null;index" json:"signatureStatus"`
	SecuritySummaryJSON   string                 `gorm:"column:security_summary_json;type:json;not null" json:"-"`
	Status                PackageLifecycleStatus `gorm:"type:varchar(32);not null;default:Active;index" json:"status"`
	PublishedAt           *time.Time             `gorm:"type:datetime(3)" json:"publishedAt,omitempty"`
	SyncedAt              time.Time              `gorm:"type:datetime(3);not null" json:"syncedAt"`
	CapabilityV2Timestamps
}

func (PackageVersion) TableName() string { return "k8s_addon_package_versions" }

type ArtifactObservation struct {
	CapabilityV2Identity
	RepositoryID   uint64    `gorm:"not null;index:idx_addon_artifact_observation_identity,priority:1" json:"-"`
	PackageID      *uint64   `gorm:"index:idx_addon_artifact_observation_identity,priority:2" json:"-"`
	SnapshotID     *uint64   `gorm:"index" json:"-"`
	Version        string    `gorm:"type:varchar(128);not null;index:idx_addon_artifact_observation_identity,priority:3" json:"version"`
	ObservedDigest string    `gorm:"type:char(64);not null;index" json:"observedDigest"`
	ExpectedDigest *string   `gorm:"type:char(64)" json:"expectedDigest,omitempty"`
	ArtifactRef    string    `gorm:"type:varchar(1024);not null" json:"artifactRef"`
	ObservedAt     time.Time `gorm:"type:datetime(3);not null;index" json:"observedAt"`
	Result         string    `gorm:"type:varchar(32);not null;index" json:"result"`
	ReasonCode     *string   `gorm:"type:varchar(96)" json:"reasonCode,omitempty"`
	DetailsJSON    string    `gorm:"column:details_json;type:json;not null" json:"-"`
	CreatedAt      time.Time `gorm:"type:datetime(3);not null" json:"createdAt"`
}

func (ArtifactObservation) TableName() string {
	return "k8s_addon_artifact_observations"
}
