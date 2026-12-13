package asset

import (
	"encoding/json"
	"testing"

	"gorm.io/gorm"
)

func comparisonReportForTest(id uint, status, hash, version string, checks ...HostInspectionCheckResult) *HostInspectionReport {
	raw, _ := json.Marshal(checks)
	return &HostInspectionReport{Model: gorm.Model{ID: id}, HostID: 7, Status: status, TemplateSnapshotHash: hash, RuleVersion: version, CheckResultsJSON: string(raw)}
}

func TestInspectionComparisonRequiresExplicitCompatiblePass(t *testing.T) {
	failed := HostInspectionCheckResult{CheckKey: "cpu_usage", ResourceKey: "cpu", Status: "failed", Trustworthy: true}
	passed := failed
	passed.Status = "passed"
	baseline := comparisonReportForTest(1, "success", "policy1", "v2", failed)
	for _, tt := range []struct {
		name, status, hash, version string
		checks                      []HostInspectionCheckResult
		change                      string
	}{
		{"recovered", "success", "policy1", "v2", []HostInspectionCheckResult{passed}, "resolved"},
		{"missing coverage", "success", "policy1", "v2", nil, "unknown"},
		{"missing data", "success", "policy1", "v2", []HostInspectionCheckResult{{CheckKey: "cpu_usage", ResourceKey: "cpu", Status: "skipped"}}, "unknown"},
		{"not applicable", "success", "policy1", "v2", []HostInspectionCheckResult{{CheckKey: "cpu_usage", ResourceKey: "cpu", Status: "not_applicable"}}, "unknown"},
		{"template changed", "success", "policy2", "v2", []HostInspectionCheckResult{passed}, "unknown"},
		{"rule implementation changed", "success", "policy1", "v3", []HostInspectionCheckResult{passed}, "unknown"},
		{"unrelated source missing", "partial_failed", "policy1", "v2", []HostInspectionCheckResult{passed}, "resolved"},
		{"execution failed", "failed", "policy1", "v2", []HostInspectionCheckResult{passed}, "unknown"},
		{"persistent", "success", "policy1", "v2", []HostInspectionCheckResult{failed}, "persistent"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result := BuildHostInspectionComparison(comparisonReportForTest(2, tt.status, tt.hash, tt.version, tt.checks...), baseline)
			if len(result.Items) != 1 || result.Items[0].Change != tt.change {
				t.Fatalf("comparison=%#v items=%#v", result, result.Items)
			}
		})
	}
	result := BuildHostInspectionComparison(comparisonReportForTest(2, "success", "policy1", "v2", failed), comparisonReportForTest(1, "success", "policy1", "v2", passed))
	if result.NewCount != 1 {
		t.Fatalf("new count=%d", result.NewCount)
	}
	if HostInspectionIssueIdentity(7, "mount_usage", "mount:/") == HostInspectionIssueIdentity(7, "mount_usage", "mount:/data") {
		t.Fatal("different resources must not share an issue")
	}
}

func TestInspectionIssueActionsRequireReasonAndVersion(t *testing.T) {
	for _, req := range []HostInspectionIssueAction{{Action: "claim"}, {Action: "ignore", Version: 1}, {Action: "reopen", Version: 1}, {Action: "comment", Version: 1}, {Action: "resolve", Version: 1, Note: "pretend fixed"}} {
		if _, err := ValidateHostInspectionIssueAction(req); err == nil {
			t.Fatalf("expected validation failure for %#v", req)
		}
	}
	for _, req := range []HostInspectionIssueAction{{Action: "claim", Version: 1}, {Action: "ignore", Version: 1, Note: "maintenance window"}, {Action: "reopen", Version: 1, Note: "investigate again"}} {
		if _, err := ValidateHostInspectionIssueAction(req); err != nil {
			t.Fatal(err)
		}
	}
}
