package database

import "testing"

func TestCalculateInspectionScore(t *testing.T) {
	cases := []struct {
		name     string
		findings []*DatabaseInspectionFindingVO
		score    int
		risk     string
	}{
		{name: "clean", score: 100, risk: DatabaseQueryRiskLow},
		{
			name: "medium",
			findings: []*DatabaseInspectionFindingVO{
				{Severity: "warning"},
			},
			score: 85,
			risk:  DatabaseQueryRiskMedium,
		},
		{
			name: "high",
			findings: []*DatabaseInspectionFindingVO{
				{Severity: "warning"},
				{Severity: "warning"},
			},
			score: 70,
			risk:  DatabaseQueryRiskHigh,
		},
		{
			name: "critical",
			findings: []*DatabaseInspectionFindingVO{
				{Severity: "critical"},
				{Severity: "warning"},
				{Severity: "info"},
			},
			score: 55,
			risk:  DatabaseQueryRiskCritical,
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			score, risk := calculateInspectionScore(tt.findings)
			if score != tt.score {
				t.Fatalf("score = %d, want %d", score, tt.score)
			}
			if risk != tt.risk {
				t.Fatalf("risk = %q, want %q", risk, tt.risk)
			}
		})
	}
}

func TestCalculateCapacityGrowth(t *testing.T) {
	growthBytes, growthPercent := calculateCapacityGrowth([]*DatabaseCapacitySnapshot{
		{TotalSizeBytes: 200},
		{TotalSizeBytes: 260},
	})

	if growthBytes != 60 {
		t.Fatalf("growth bytes = %d, want 60", growthBytes)
	}
	if growthPercent != 30 {
		t.Fatalf("growth percent = %.2f, want 30.00", growthPercent)
	}
}

func TestProtectionProfilePITRInspectionSummary(t *testing.T) {
	cases := []struct {
		name             string
		profile          *DatabaseProtectionProfileVO
		wantOK           bool
		wantStrategy     string
		wantPITRStatus   string
		wantMetricStatus string
		wantFindingTitle string
	}{
		{
			name: "postgres barman pitr capable",
			profile: &DatabaseProtectionProfileVO{
				ProtectionMode:  DatabaseProtectionModePostgresBarmanPITR,
				ProtectionLevel: DatabaseProtectionLevelPITRCapable,
			},
			wantOK:           true,
			wantStrategy:     "PostgreSQL Barman PITR",
			wantPITRStatus:   "支持 PITR，待演练",
			wantMetricStatus: "warning",
			wantFindingTitle: "PITR 未演练",
		},
		{
			name: "postgres barman pitr verified",
			profile: &DatabaseProtectionProfileVO{
				ProtectionMode:  DatabaseProtectionModePostgresBarmanPITR,
				ProtectionLevel: DatabaseProtectionLevelPITRVerified,
			},
			wantOK:           true,
			wantStrategy:     "PostgreSQL Barman PITR",
			wantPITRStatus:   "支持 PITR，已演练",
			wantMetricStatus: "success",
		},
		{
			name: "legacy ha and pitr verified",
			profile: &DatabaseProtectionProfileVO{
				ProtectionMode:  DatabaseProtectionModePostgresBarmanPITR,
				ProtectionLevel: DatabaseProtectionLevelHAAndPITRVerified,
			},
			wantOK:           true,
			wantStrategy:     "PostgreSQL Barman PITR",
			wantPITRStatus:   "支持 PITR，已演练",
			wantMetricStatus: "success",
		},
		{
			name: "pitr mode but chain incomplete",
			profile: &DatabaseProtectionProfileVO{
				ProtectionMode:        DatabaseProtectionModePostgresBarmanPITR,
				ProtectionLevel:       DatabaseProtectionLevelBackupOnly,
				BackupChainStatusText: "备份链完整",
				LogChainStatusText:    "缺少 WAL",
			},
			wantOK:           true,
			wantStrategy:     "PostgreSQL Barman PITR",
			wantPITRStatus:   "PITR 链路未完整",
			wantMetricStatus: "warning",
			wantFindingTitle: "PITR 未就绪",
		},
		{
			name:             "logical backup",
			profile:          &DatabaseProtectionProfileVO{ProtectionMode: DatabaseProtectionModeLogicalBackup, ProtectionLevel: DatabaseProtectionLevelBackupOnly},
			wantMetricStatus: "",
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			strategy, pitrStatus, metricStatus, _, findingTitle, _, ok := protectionProfilePITRInspectionSummary(tt.profile)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if strategy != tt.wantStrategy {
				t.Fatalf("strategy = %q, want %q", strategy, tt.wantStrategy)
			}
			if pitrStatus != tt.wantPITRStatus {
				t.Fatalf("pitr status = %q, want %q", pitrStatus, tt.wantPITRStatus)
			}
			if metricStatus != tt.wantMetricStatus {
				t.Fatalf("metric status = %q, want %q", metricStatus, tt.wantMetricStatus)
			}
			if findingTitle != tt.wantFindingTitle {
				t.Fatalf("finding title = %q, want %q", findingTitle, tt.wantFindingTitle)
			}
		})
	}
}
