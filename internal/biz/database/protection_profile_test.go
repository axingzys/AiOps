package database

import (
	"strings"
	"testing"
	"time"
)

func TestProtectionProfileInstanceID(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    uint
		wantErr bool
	}{
		{name: "instance prefix", input: "instance-12", want: 12},
		{name: "numeric", input: "34", want: 34},
		{name: "future composite id", input: "mysql:56:78", want: 56},
		{name: "empty", input: "", wantErr: true},
		{name: "bad", input: "instance-abc", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ProtectionProfileInstanceID(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestProtectionProfileDeriveLevel(t *testing.T) {
	profile := &DatabaseProtectionProfileVO{
		ProtectionMode:        DatabaseProtectionModeMySQLPhysicalPITR,
		RestoreDrillStatus:    DatabaseRestoreDrillStatusSuccess,
		LogArchiveStream:      &DatabaseLogArchiveStreamVO{Enabled: true, Status: DatabaseLogArchiveStreamStatusRunning},
		ReplicaProtection:     &DatabaseReplicaProtectionVO{ProtectionStatus: DatabaseReplicaProtectionProtected},
		BackupPolicy:          &DatabaseBackupPolicyVO{Chain: &DatabaseBackupChainStateVO{CurrentBaseRecordID: 1, Status: DatabaseBackupChainStateHealthy}},
		LatestBackupRecord:    &DatabaseBackupRecordVO{ID: 1},
		LatestLogArchive:      &DatabaseLogArchiveVO{ID: 2},
		RecommendedActions:    []DatabaseProtectionActionVO{},
		ReplicaProtectionText: "受保护",
	}
	if got := profile.deriveProtectionLevel(); got != DatabaseProtectionLevelPITRVerified {
		t.Fatalf("got %s, want %s", got, DatabaseProtectionLevelPITRVerified)
	}

	profile.ReplicaProtection = nil
	if got := profile.deriveProtectionLevel(); got != DatabaseProtectionLevelPITRVerified {
		t.Fatalf("level without replica protection = %s, want %s", got, DatabaseProtectionLevelPITRVerified)
	}

	profile.RestoreDrillStatus = DatabaseRestoreDrillStatusNone
	if got := profile.deriveProtectionLevel(); got != DatabaseProtectionLevelPITRCapable {
		t.Fatalf("got %s, want %s", got, DatabaseProtectionLevelPITRCapable)
	}

	profile.LogArchiveStream.Status = DatabaseLogArchiveStreamStatusFailed
	if got := profile.deriveProtectionLevel(); got != DatabaseProtectionLevelBackupOnly {
		t.Fatalf("got %s, want %s", got, DatabaseProtectionLevelBackupOnly)
	}
}

func TestProtectionProfileAssessmentIgnoresReplicaDelayAvailability(t *testing.T) {
	tests := []struct {
		name              string
		replicaProtection *DatabaseReplicaProtectionVO
	}{
		{name: "replica protection not configured"},
		{
			name: "no delayed replica",
			replicaProtection: &DatabaseReplicaProtectionVO{
				ProtectionStatus: DatabaseReplicaProtectionUnprotected,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			profile := &DatabaseProtectionProfileVO{
				ProtectionMode:          DatabaseProtectionModeLogicalBackup,
				LogicalTask:             &DatabaseBackupTaskVO{LastStatus: DatabaseBackupStatusSuccess},
				ReplicaProtection:       tt.replicaProtection,
				RestoreDrillStatus:      DatabaseRestoreDrillStatusNone,
				BackupChainStatus:       DatabaseBackupChainStatusUnsupported,
				LogChainStatus:          DatabaseLogChainStatusUnsupported,
				RecommendedActions:      []DatabaseProtectionActionVO{},
				ReplicaProtectionStatus: DatabaseReplicaProtectionUnknown,
			}

			profile.applyProtectionAssessment(time.Now())

			if profile.RiskLevel != DatabaseQueryRiskLow {
				t.Fatalf("risk = %s, want %s, messages=%v", profile.RiskLevel, DatabaseQueryRiskLow, profile.RiskMessages)
			}
			if containsProtectionRiskMessage(profile.RiskMessages, "延迟副本") {
				t.Fatalf("replica delay must not affect backup risk: %v", profile.RiskMessages)
			}
		})
	}
}

func TestLegacyHAProtectionLevelReadsAsPITRVerified(t *testing.T) {
	if got := canonicalProtectionLevel(DatabaseProtectionLevelHAAndPITRVerified); got != DatabaseProtectionLevelPITRVerified {
		t.Fatalf("canonical level = %q, want %q", got, DatabaseProtectionLevelPITRVerified)
	}
	if got := ProtectionLevelText(DatabaseProtectionLevelHAAndPITRVerified); got != "HA + PITR 已演练" {
		t.Fatalf("legacy level text = %q, want HA + PITR 已演练", got)
	}
	if !profileMatchesRequest(
		&DatabaseProtectionProfileVO{ProtectionLevel: DatabaseProtectionLevelPITRVerified},
		&DatabaseProtectionProfileListRequest{ProtectionLevel: DatabaseProtectionLevelHAAndPITRVerified},
	) {
		t.Fatalf("legacy protection level filter should match canonical PITR verified profiles")
	}
	inherited := &DatabaseProtectionProfileVO{
		BackupRequirement:        DatabaseProtectionBackupRequirementInherited,
		InheritedProtection:      true,
		InheritedProtectionLevel: DatabaseProtectionLevelHAAndPITRVerified,
	}
	if got := inherited.deriveProtectionLevel(); got != DatabaseProtectionLevelPITRVerified {
		t.Fatalf("inherited legacy level = %q, want %q", got, DatabaseProtectionLevelPITRVerified)
	}
}

func TestProfileInstanceMatchesRequiresEnabledInstance(t *testing.T) {
	req := &DatabaseProtectionProfileListRequest{}
	enabled := &DatabaseInstance{Name: "enabled-mysql", DBType: DBTypeMySQL, Status: DatabaseInstanceStatusEnabled}
	disabled := &DatabaseInstance{Name: "disabled-mysql", DBType: DBTypeMySQL, Status: DatabaseInstanceStatusDisabled}

	if !profileInstanceMatches(enabled, req) {
		t.Fatalf("enabled instance should match protection profile list")
	}
	if profileInstanceMatches(disabled, req) {
		t.Fatalf("disabled instance should not match protection profile list")
	}
}

func TestLatestBackupRecordTimeFallsBackToCreatedAt(t *testing.T) {
	createdAt := time.Date(2026, 6, 5, 16, 47, 33, 0, time.Local)
	record := &DatabaseBackupRecord{
		BackupLevel: DatabaseBackupLevelFull,
	}
	record.CreatedAt = createdAt
	if got := latestBackupRecordTime(record, DatabaseBackupLevelFull); got != "2026-06-05 16:47:33" {
		t.Fatalf("got %q, want created_at fallback", got)
	}
}

func TestProtectionProfileInheritedReplicaUsesPrimaryProtection(t *testing.T) {
	profile := &DatabaseProtectionProfileVO{
		BackupRequirement:            DatabaseProtectionBackupRequirementInherited,
		InheritedProtection:          true,
		InheritedProtectionLevel:     DatabaseProtectionLevelPITRCapable,
		InheritedProtectionRiskLevel: DatabaseQueryRiskLow,
		PrimaryInstanceID:            1,
		PrimaryInstanceName:          "opshub-mysql",
		ProtectionMode:               DatabaseProtectionModeInherited,
		ReplicaRole:                  DatabaseReplicaRoleDelayed,
		ReplicaRoleText:              ReplicaRoleText(DatabaseReplicaRoleDelayed),
		ConfiguredDelaySeconds:       3600,
		RecommendedActions:           []DatabaseProtectionActionVO{},
		BackupChainStatus:            DatabaseBackupChainStatusUnsupported,
		LogChainStatus:               DatabaseLogChainStatusUnsupported,
		ReplicaProtectionStatus:      DatabaseReplicaProtectionUnknown,
		RestoreDrillStatus:           DatabaseRestoreDrillStatusNone,
		RemainingDelaySeconds:        -1,
	}

	profile.applyProtectionAssessment(time.Now())

	if profile.RiskLevel != DatabaseQueryRiskLow {
		t.Fatalf("got risk %s, want %s, messages=%v", profile.RiskLevel, DatabaseQueryRiskLow, profile.RiskMessages)
	}
	if profile.ProtectionLevel != DatabaseProtectionLevelPITRCapable {
		t.Fatalf("got level %s, want %s", profile.ProtectionLevel, DatabaseProtectionLevelPITRCapable)
	}
	for _, message := range profile.RiskMessages {
		if strings.Contains(message, "没有启用备份策略") {
			t.Fatalf("inherited replica should not require own backup, got message %q", message)
		}
	}
	if profile.InheritedProtectionText == "" || !strings.Contains(profile.InheritedProtectionText, "opshub-mysql") {
		t.Fatalf("unexpected inherited text: %q", profile.InheritedProtectionText)
	}
}

func TestProtectionProfileInheritedReplicaRequiresProtectedPrimary(t *testing.T) {
	profile := &DatabaseProtectionProfileVO{
		BackupRequirement:       DatabaseProtectionBackupRequirementInherited,
		PrimaryInstanceID:       1,
		PrimaryInstanceName:     "opshub-mysql",
		ProtectionMode:          DatabaseProtectionModeInherited,
		RecommendedActions:      []DatabaseProtectionActionVO{},
		BackupChainStatus:       DatabaseBackupChainStatusUnsupported,
		LogChainStatus:          DatabaseLogChainStatusUnsupported,
		ReplicaProtectionStatus: DatabaseReplicaProtectionUnknown,
		RestoreDrillStatus:      DatabaseRestoreDrillStatusNone,
	}

	profile.applyProtectionAssessment(time.Now())

	if profile.RiskLevel != DatabaseQueryRiskCritical {
		t.Fatalf("got risk %s, want %s", profile.RiskLevel, DatabaseQueryRiskCritical)
	}
	if !containsProtectionRiskMessage(profile.RiskMessages, "来源主库尚未启用") {
		t.Fatalf("expected primary protection risk, got %v", profile.RiskMessages)
	}
	if profile.ProtectionLevel != DatabaseProtectionLevelNone {
		t.Fatalf("got level %s, want %s", profile.ProtectionLevel, DatabaseProtectionLevelNone)
	}
}

func TestProtectionChainSummaryForPostgresBarmanUsesBaseBackupAndWAL(t *testing.T) {
	profile := &DatabaseProtectionProfileVO{
		Engine:                  DBTypePostgreSQL,
		ProtectionMode:          DatabaseProtectionModePostgresBarmanPITR,
		LastFullAt:              "2026-07-18 00:02:57",
		LastIncrementalAt:       "should-not-be-shown",
		LastSyntheticAt:         "should-not-be-shown",
		LastLogArchiveAt:        "2026-07-18 00:29:55",
		BackupChainStatus:       DatabaseBackupChainStatusComplete,
		BackupChainStatusText:   BackupChainStatusText(DatabaseBackupChainStatusComplete),
		LogChainStatus:          DatabaseLogChainStatusComplete,
		LogChainStatusText:      LogChainStatusText(DatabaseLogChainStatusComplete),
		TimelineID:              "1",
		WALGapCount:             0,
		LatestLogArchive:        &DatabaseLogArchiveVO{FileName: "00000001000000000000000D"},
		BarmanServer:            &DatabaseBarmanServerVO{ID: 7, Name: "pg-main", BarmanServerName: "pg_47_main", Status: DatabaseBarmanServerStatusHealthy, StatusText: BarmanServerStatusText(DatabaseBarmanServerStatusHealthy)},
		LogArchiveStream:        &DatabaseLogArchiveStreamVO{ID: 4, ArchiveType: DatabaseArchiveTypeWAL, Status: DatabaseLogArchiveStreamStatusRunning, StatusText: LogArchiveStreamStatusText(DatabaseLogArchiveStreamStatusRunning)},
		RecommendedActions:      []DatabaseProtectionActionVO{},
		ReplicaProtectionStatus: DatabaseReplicaProtectionUnknown,
		RestoreDrillStatus:      DatabaseRestoreDrillStatusNone,
	}

	summary := buildProtectionChainSummary(profile)

	if summary == nil {
		t.Fatalf("expected PostgreSQL chain summary")
	}
	if summary.BackupLabel != "Base Backup" || summary.LogLabel != "WAL" {
		t.Fatalf("unexpected labels: backup=%q log=%q", summary.BackupLabel, summary.LogLabel)
	}
	if summary.ShowIncremental || summary.ShowSynthetic {
		t.Fatalf("PostgreSQL Barman summary must not show MySQL incremental/synthetic fields: %+v", summary)
	}
	if summary.LatestBaseAt != "2026-07-18 00:02:57" || summary.LatestLogAt != "2026-07-18 00:29:55" {
		t.Fatalf("unexpected time summary: %+v", summary)
	}
	if summary.LatestLogName != "00000001000000000000000D" || summary.TimelineID != "1" || summary.WALGapCount != 0 {
		t.Fatalf("unexpected WAL summary: %+v", summary)
	}
	if summary.BackupResourceType != "barman_server" || summary.BackupResourceID != 7 {
		t.Fatalf("unexpected backup resource: %+v", summary)
	}
}

func TestProtectionChainSummaryForMySQLKeepsIncrementalAndSynthetic(t *testing.T) {
	profile := &DatabaseProtectionProfileVO{
		Engine:                  DBTypeMySQL,
		ProtectionMode:          DatabaseProtectionModeMySQLPhysicalPITR,
		LastFullAt:              "2026-07-17 14:40:51",
		LastIncrementalAt:       "2026-07-18 03:01:31",
		LastSyntheticAt:         "2026-07-16 01:06:47",
		LastLogArchiveAt:        "2026-07-18 03:02:22",
		BackupChainStatus:       DatabaseBackupChainStatusComplete,
		BackupChainStatusText:   BackupChainStatusText(DatabaseBackupChainStatusComplete),
		LogChainStatus:          DatabaseLogChainStatusComplete,
		LogChainStatusText:      LogChainStatusText(DatabaseLogChainStatusComplete),
		LatestLogArchive:        &DatabaseLogArchiveVO{FileName: "binlog.000132"},
		BackupPolicy:            &DatabaseBackupPolicyVO{ID: 1, Name: "opshub-mysql-物理PITR保护"},
		LogArchiveStream:        &DatabaseLogArchiveStreamVO{ID: 1, ArchiveType: DatabaseArchiveTypeBinlog, Status: DatabaseLogArchiveStreamStatusRunning},
		RecommendedActions:      []DatabaseProtectionActionVO{},
		ReplicaProtectionStatus: DatabaseReplicaProtectionUnknown,
		RestoreDrillStatus:      DatabaseRestoreDrillStatusNone,
	}

	summary := buildProtectionChainSummary(profile)

	if summary == nil {
		t.Fatalf("expected MySQL chain summary")
	}
	if summary.BackupLabel != "Full" || summary.LogLabel != "binlog" {
		t.Fatalf("unexpected labels: backup=%q log=%q", summary.BackupLabel, summary.LogLabel)
	}
	if !summary.ShowIncremental || !summary.ShowSynthetic {
		t.Fatalf("MySQL summary should keep incremental/synthetic fields: %+v", summary)
	}
	if summary.LatestIncrementalAt != "2026-07-18 03:01:31" || summary.LatestSyntheticAt != "2026-07-16 01:06:47" {
		t.Fatalf("unexpected MySQL detail fields: %+v", summary)
	}
	if summary.BackupResourceType != "backup_policy" || summary.BackupResourceID != 1 {
		t.Fatalf("unexpected backup resource: %+v", summary)
	}
}

func containsProtectionRiskMessage(messages []string, want string) bool {
	for _, message := range messages {
		if strings.Contains(message, want) {
			return true
		}
	}
	return false
}
