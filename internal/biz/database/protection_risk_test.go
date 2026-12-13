package database

import "testing"

func TestProtectionIssueTypeForRisk(t *testing.T) {
	tests := []struct {
		name    string
		message string
		action  DatabaseProtectionActionVO
		want    string
	}{
		{
			name:    "missing full baseline",
			message: "当前物理备份链缺少可用全量基线",
			action:  DatabaseProtectionActionVO{Action: "run_full_backup"},
			want:    DatabaseProtectionIssueMissingFullBackup,
		},
		{
			name:    "wal gap",
			message: "PostgreSQL WAL 链存在 1 处缺口",
			action:  DatabaseProtectionActionVO{Action: "sync_barman_wal"},
			want:    DatabaseProtectionIssueLogChainGap,
		},
		{
			name:    "restore drill failed",
			message: "最近一次恢复演练失败",
			action:  DatabaseProtectionActionVO{Action: "run_restore_drill"},
			want:    DatabaseProtectionIssueRestoreDrillFailed,
		},
		{
			name:    "archive lag",
			message: "日志归档延迟超过目标 RPO",
			action:  DatabaseProtectionActionVO{Action: "inspect_archive_lag"},
			want:    DatabaseProtectionIssueArchiveLagHigh,
		},
		{
			name:    "barman check",
			message: "Barman Server 检查失败",
			action:  DatabaseProtectionActionVO{Action: "check_barman_server"},
			want:    DatabaseProtectionIssueRunnerToolMissing,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := protectionIssueTypeForRisk(tt.message, tt.action); got != tt.want {
				t.Fatalf("issue type = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestExpandProtectionRisksFiltersIssueType(t *testing.T) {
	profile := &DatabaseProtectionProfileVO{
		ProfileID:          "instance-1",
		InstanceID:         1,
		InstanceName:       "pg-prod",
		Engine:             DBTypePostgreSQL,
		RiskLevel:          DatabaseQueryRiskCritical,
		RiskMessages:       []string{"PostgreSQL WAL 链存在 1 处缺口", "尚未完成恢复演练 proof"},
		RecommendedActions: []DatabaseProtectionActionVO{protectionAction(DatabaseQueryRiskCritical, "sync_barman_wal", "同步 WAL", true), protectionAction(DatabaseQueryRiskMedium, "run_restore_drill", "演练", false)},
	}
	risks := expandProtectionRisks(profile, DatabaseProtectionIssueLogChainGap)
	if len(risks) != 1 {
		t.Fatalf("risks len = %d, want 1", len(risks))
	}
	if risks[0].IssueType != DatabaseProtectionIssueLogChainGap {
		t.Fatalf("issue = %s", risks[0].IssueType)
	}
}

func TestExpandProtectionRisksSuppressesReplicaDelayIssue(t *testing.T) {
	profile := &DatabaseProtectionProfileVO{
		ProfileID:    "instance-15",
		InstanceID:   15,
		InstanceName: "192.168.1.15-pg",
		Engine:       DBTypePostgreSQL,
		RiskLevel:    DatabaseQueryRiskCritical,
		RiskMessages: []string{
			"当前实例没有启用备份策略或成功备份记录",
			"延迟副本保护窗口不可用或降级",
		},
		RecommendedActions: []DatabaseProtectionActionVO{
			protectionAction(DatabaseQueryRiskCritical, "enable_protection", "启用数据库保护策略", true),
		},
	}

	risks := expandProtectionRisks(profile, "")
	if len(risks) != 1 {
		t.Fatalf("risks len = %d, want 1", len(risks))
	}
	if risks[0].IssueType != DatabaseProtectionIssueMissingFullBackup {
		t.Fatalf("first issue = %s, want %s", risks[0].IssueType, DatabaseProtectionIssueMissingFullBackup)
	}
	if legacy := expandProtectionRisks(profile, DatabaseProtectionIssueReplicaDelayUnavailable); len(legacy) != 0 {
		t.Fatalf("legacy replica delay filter emitted %d risks, want 0", len(legacy))
	}
	if got := ProtectionIssueTypeText(DatabaseProtectionIssueReplicaDelayUnavailable); got != "延迟副本不可用" {
		t.Fatalf("legacy issue text = %q, want 延迟副本不可用", got)
	}
}
