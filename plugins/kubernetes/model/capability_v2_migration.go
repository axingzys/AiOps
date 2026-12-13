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

type LegacyEndpointHit struct {
	ID             uint64    `gorm:"primaryKey;autoIncrement" json:"-"`
	ObservedDate   time.Time `gorm:"type:date;not null;uniqueIndex:uk_addon_legacy_endpoint_hit,priority:1" json:"observedDate"`
	RouteTemplate  string    `gorm:"type:varchar(255);not null;uniqueIndex:uk_addon_legacy_endpoint_hit,priority:2" json:"routeTemplate"`
	Method         string    `gorm:"type:varchar(12);not null;uniqueIndex:uk_addon_legacy_endpoint_hit,priority:3" json:"method"`
	ClusterID      *uint64   `gorm:"index" json:"clusterId,omitempty"`
	ResponseStatus uint16    `gorm:"not null;uniqueIndex:uk_addon_legacy_endpoint_hit,priority:5" json:"responseStatus"`
	HitCount       uint64    `gorm:"not null;default:1" json:"hitCount"`
	FirstSeenAt    time.Time `gorm:"type:datetime(3);not null" json:"firstSeenAt"`
	LastSeenAt     time.Time `gorm:"type:datetime(3);not null" json:"lastSeenAt"`
	CapabilityV2Timestamps
}

func (LegacyEndpointHit) TableName() string { return "k8s_addon_legacy_endpoint_hits" }

// LegacyTelemetryRecorderState is a singleton, durable health/watermark row
// for the retirement telemetry recorder. Each accepted recording attempt first
// advances AttemptWatermark and InFlight before the aggregate hit is written.
// This makes a crash or a partial database failure fail closed instead of being
// indistinguishable from a zero-hit release window.
type LegacyTelemetryRecorderState struct {
	SingletonKey         string     `gorm:"primaryKey;type:varchar(32)" json:"-"`
	RecorderEpoch        string     `gorm:"type:char(26);not null" json:"recorderEpoch"`
	GapGeneration        uint64     `gorm:"not null;default:1" json:"gapGeneration"`
	GapOpen              bool       `gorm:"not null;default:true" json:"gapOpen"`
	ContinuitySealDigest *string    `gorm:"type:varchar(71)" json:"continuitySealDigest,omitempty"`
	ContinuitySealedAt   *time.Time `gorm:"type:datetime(3)" json:"continuitySealedAt,omitempty"`
	AttemptWatermark     uint64     `gorm:"not null;default:0" json:"attemptWatermark"`
	SuccessWatermark     uint64     `gorm:"not null;default:0" json:"successWatermark"`
	FailureWatermark     uint64     `gorm:"not null;default:0" json:"failureWatermark"`
	InFlight             uint64     `gorm:"not null;default:0" json:"inFlight"`
	Healthy              bool       `gorm:"not null;default:false" json:"healthy"`
	LastAttemptAt        *time.Time `gorm:"type:datetime(3)" json:"lastAttemptAt,omitempty"`
	LastSuccessAt        *time.Time `gorm:"type:datetime(3)" json:"lastSuccessAt,omitempty"`
	LastFailureAt        *time.Time `gorm:"type:datetime(3)" json:"lastFailureAt,omitempty"`
	LastHealthcheckAt    *time.Time `gorm:"type:datetime(3)" json:"lastHealthcheckAt,omitempty"`
	LastErrorCode        *string    `gorm:"type:varchar(96)" json:"lastErrorCode,omitempty"`
	CapabilityV2Timestamps
}

func (LegacyTelemetryRecorderState) TableName() string {
	return "k8s_addon_legacy_telemetry_recorder_state"
}

type MigrationMapping struct {
	CapabilityV2Identity
	SourceTable      string    `gorm:"type:varchar(128);not null;uniqueIndex:uk_addon_migration_mapping,priority:1" json:"sourceTable"`
	SourcePK         string    `gorm:"type:varchar(191);not null;uniqueIndex:uk_addon_migration_mapping,priority:2" json:"sourcePk"`
	SourceFragment   string    `gorm:"type:varchar(128);not null;uniqueIndex:uk_addon_migration_mapping,priority:3" json:"sourceFragment"`
	SourceChecksum   string    `gorm:"type:char(64);not null" json:"sourceChecksum"`
	TargetType       string    `gorm:"type:varchar(64);not null;uniqueIndex:uk_addon_migration_mapping,priority:4;index:idx_addon_migration_mapping_target,priority:1" json:"targetType"`
	TargetUID        string    `gorm:"type:char(26);not null;index:idx_addon_migration_mapping_target,priority:2" json:"targetUid"`
	MigrationVersion string    `gorm:"type:varchar(64);not null;index" json:"migrationVersion"`
	MigratedAt       time.Time `gorm:"type:datetime(3);not null" json:"migratedAt"`
	CreatedAt        time.Time `gorm:"type:datetime(3);not null" json:"createdAt"`
}

func (MigrationMapping) TableName() string { return "k8s_addon_migration_mappings" }

type MigrationIssue struct {
	CapabilityV2Identity
	SourceTable          string     `gorm:"type:varchar(128);not null;uniqueIndex:uk_addon_migration_issue,priority:1" json:"sourceTable"`
	SourcePK             string     `gorm:"type:varchar(191);not null;uniqueIndex:uk_addon_migration_issue,priority:2" json:"sourcePk"`
	SourceFragment       string     `gorm:"type:varchar(128);not null;uniqueIndex:uk_addon_migration_issue,priority:3" json:"sourceFragment"`
	ClusterID            *uint64    `gorm:"index" json:"clusterId,omitempty"`
	ReasonCode           string     `gorm:"type:varchar(96);not null;uniqueIndex:uk_addon_migration_issue,priority:4;index" json:"reasonCode"`
	EvidenceJSONRedacted string     `gorm:"column:evidence_json_redacted;type:json;not null" json:"-"`
	Severity             string     `gorm:"type:varchar(24);not null;index" json:"severity"`
	ResolutionStatus     string     `gorm:"type:varchar(24);not null;default:Unresolved;index" json:"resolutionStatus"`
	ResolutionNote       *string    `gorm:"type:text" json:"resolutionNote,omitempty"`
	ResolvedBy           *uint64    `json:"resolvedBy,omitempty"`
	ResolvedAt           *time.Time `gorm:"type:datetime(3)" json:"resolvedAt,omitempty"`
	CapabilityV2Timestamps
}

func (MigrationIssue) TableName() string { return "k8s_addon_migration_issues" }

// MigrationCheckpoint makes shadow import resumable without mutating either the
// legacy source row or an already-created v2 target.
type MigrationCheckpoint struct {
	CapabilityV2Identity
	ImporterKey      string     `gorm:"type:varchar(128);not null;uniqueIndex:uk_addon_migration_checkpoint,priority:1" json:"importerKey"`
	SourceTable      string     `gorm:"type:varchar(128);not null;uniqueIndex:uk_addon_migration_checkpoint,priority:2" json:"sourceTable"`
	MigrationVersion string     `gorm:"type:varchar(64);not null" json:"migrationVersion"`
	LastSourcePK     *string    `gorm:"type:varchar(191)" json:"lastSourcePk,omitempty"`
	LastChecksum     *string    `gorm:"type:char(64)" json:"lastChecksum,omitempty"`
	Status           string     `gorm:"type:varchar(24);not null;index" json:"status"`
	ProcessedCount   uint64     `gorm:"not null;default:0" json:"processedCount"`
	MappedCount      uint64     `gorm:"not null;default:0" json:"mappedCount"`
	IssueCount       uint64     `gorm:"not null;default:0" json:"issueCount"`
	ReportJSON       string     `gorm:"column:report_json;type:json;not null" json:"-"`
	StartedAt        *time.Time `gorm:"type:datetime(3)" json:"startedAt,omitempty"`
	FinishedAt       *time.Time `gorm:"type:datetime(3)" json:"finishedAt,omitempty"`
	CapabilityV2Timestamps
}

func (MigrationCheckpoint) TableName() string {
	return "k8s_addon_migration_checkpoints"
}
