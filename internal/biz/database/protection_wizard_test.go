package database

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildMySQLPITRWizardSyntheticRuleJSONDefaults(t *testing.T) {
	payload := buildMySQLPITRWizardSyntheticRuleJSON(&DatabaseMySQLPITRWizardRequest{}, &mysqlPITRWizardResolved{})
	var got map[string]any
	if err := json.Unmarshal([]byte(payload), &got); err != nil {
		t.Fatalf("unmarshal synthetic rule: %v", err)
	}
	if got["mode"] != "rolling_synthetic_full" {
		t.Fatalf("mode = %#v", got["mode"])
	}
	if got["autoRun"] != true || got["requireRestoreProof"] != true || got["neverDeleteWithoutProof"] != true {
		t.Fatalf("unexpected safety defaults: %#v", got)
	}
	if got["triggerAfterIncrementals"].(float64) != 5 || got["mergeOldestIncrementals"].(float64) != 5 {
		t.Fatalf("unexpected incremental defaults: %#v", got)
	}
}

func TestBuildMySQLPITRWizardSyntheticRuleJSONOverrides(t *testing.T) {
	falseValue := false
	req := &DatabaseMySQLPITRWizardRequest{
		SyntheticAutoRun:                  &falseValue,
		SyntheticTriggerAfterIncrementals: 7,
		SyntheticMergeOldestIncrementals:  3,
		SyntheticRequireRestoreProof:      &falseValue,
		SyntheticNeverDeleteWithoutProof:  &falseValue,
		SyntheticMarkSupersededAfterProof: &falseValue,
		SyntheticSupersededKeepDays:       11,
	}
	payload := buildMySQLPITRWizardSyntheticRuleJSON(req, &mysqlPITRWizardResolved{})
	var got map[string]any
	if err := json.Unmarshal([]byte(payload), &got); err != nil {
		t.Fatalf("unmarshal synthetic rule: %v", err)
	}
	if got["autoRun"] != false || got["requireRestoreProof"] != false || got["neverDeleteWithoutProof"] != false || got["markSupersededAfterProof"] != false {
		t.Fatalf("unexpected boolean overrides: %#v", got)
	}
	if got["triggerAfterIncrementals"].(float64) != 7 || got["mergeOldestIncrementals"].(float64) != 3 || got["supersededKeepDaysAfterProof"].(float64) != 11 {
		t.Fatalf("unexpected numeric overrides: %#v", got)
	}
}

func TestBuildMySQLPITRWizardRetentionJSONDefaultsAndOverrides(t *testing.T) {
	falseValue := false
	resolved := &mysqlPITRWizardResolved{BinlogRetentionDays: 33}
	req := &DatabaseMySQLPITRWizardRequest{
		RetentionFullKeepMonths:          12,
		RetentionIncrementalKeepDays:     90,
		RetentionNeverDeleteWithoutProof: &falseValue,
	}
	payload := buildMySQLPITRWizardRetentionJSON(req, resolved)
	var got map[string]any
	if err := json.Unmarshal([]byte(payload), &got); err != nil {
		t.Fatalf("unmarshal retention: %v", err)
	}
	if got["fullKeepMonths"].(float64) != 12 || got["incrementalKeepDays"].(float64) != 90 || got["binlogKeepDays"].(float64) != 33 {
		t.Fatalf("unexpected retention values: %#v", got)
	}
	if got["neverDeleteWithoutProof"] != false {
		t.Fatalf("unexpected proof retention default: %#v", got)
	}
}

func TestMySQLPITRWizardTemplateAndDefaults(t *testing.T) {
	if mysqlPITRWizardTemplateKey("") != "rolling_synthetic_full" {
		t.Fatalf("empty template key should use rolling_synthetic_full")
	}
	if mysqlPITRWizardTemplateName("conservative_pitr") == mysqlPITRWizardTemplateName("") {
		t.Fatalf("conservative template should have a distinct label")
	}
	trueValue := true
	if !boolDefault(&trueValue, false) || !boolDefault(nil, true) {
		t.Fatalf("boolDefault returned unexpected values")
	}
	if intDefault(0, 8) != 8 || intDefault(9, 8) != 9 {
		t.Fatalf("intDefault returned unexpected values")
	}
}

func TestBuildMySQLBinlogArchiveConfigJSONDefaultsAutoFlush(t *testing.T) {
	payload, err := buildMySQLBinlogArchiveConfigJSON(`{"source":"wizard"}`, 120, DatabaseArchiveModePolling)
	if err != nil {
		t.Fatalf("build archive config: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(payload), &got); err != nil {
		t.Fatalf("unmarshal archive config: %v", err)
	}
	if got["source"] != "wizard" {
		t.Fatalf("existing config should be preserved: %#v", got)
	}
	autoFlush, ok := got["autoFlushBinaryLogs"].(map[string]any)
	if !ok {
		t.Fatalf("expected auto flush config: %#v", got)
	}
	if autoFlush["enabled"] != true || autoFlush["lagThresholdSeconds"].(float64) != 120 || autoFlush["cooldownSeconds"].(float64) != defaultMySQLBinlogAutoFlushCooldownSeconds {
		t.Fatalf("unexpected auto flush defaults: %#v", autoFlush)
	}
}

func TestBuildMySQLBinlogArchiveConfigJSONRespectsExplicitAutoFlush(t *testing.T) {
	payload, err := buildMySQLBinlogArchiveConfigJSON(`{"autoFlushBinaryLogs":{"enabled":false}}`, 120, DatabaseArchiveModePolling)
	if err != nil {
		t.Fatalf("build archive config: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(payload), &got); err != nil {
		t.Fatalf("unmarshal archive config: %v", err)
	}
	autoFlush := got["autoFlushBinaryLogs"].(map[string]any)
	if autoFlush["enabled"] != false {
		t.Fatalf("explicit auto flush config should be preserved: %#v", autoFlush)
	}
}

func TestBuildMySQLBinlogArchiveConfigJSONSkipsNonPolling(t *testing.T) {
	payload, err := buildMySQLBinlogArchiveConfigJSON(`{"source":"wizard"}`, 120, DatabaseArchiveModeStreaming)
	if err != nil {
		t.Fatalf("build archive config: %v", err)
	}
	if payload != `{"source":"wizard"}` {
		t.Fatalf("non-polling config should not be changed: %s", payload)
	}
}

func TestAppendMySQLPITRStreamReadinessDetectsPurgedLastArchive(t *testing.T) {
	resolved := &mysqlPITRWizardResolved{
		ExistingStream: &DatabaseLogArchiveStream{
			LastArchiveName: "mysql-bin.000001",
			Status:          DatabaseLogArchiveStreamStatusRunning,
		},
	}
	appendMySQLPITRStreamReadinessChecks(resolved, &mysqlPITRSourceReadiness{
		Logs: []mysqlBinaryLogFile{{Name: "mysql-bin.000002"}},
	})
	if len(resolved.ReadinessChecks) == 0 {
		t.Fatalf("expected readiness checks")
	}
	if got := resolved.ReadinessChecks[0]; got.ID != "archive_stream_purge_gap" || got.Status != DatabaseProtectionReadinessFailed || !got.Blocking {
		t.Fatalf("unexpected purge readiness: %#v", got)
	}
	if len(resolved.BlockingReasons) == 0 || !containsProtectionWizardString(resolved.BlockingReasons, "重新做 full backup") {
		t.Fatalf("expected full backup blocking reason, got %#v", resolved.BlockingReasons)
	}
}

func TestAppendMySQLPITRStreamReadinessKeepsDegradedAsWarning(t *testing.T) {
	resolved := &mysqlPITRWizardResolved{
		ExistingStream: &DatabaseLogArchiveStream{
			Status:    DatabaseLogArchiveStreamStatusDegraded,
			LastError: "Runner Agent 上报归档流降级",
		},
	}
	appendMySQLPITRStreamReadinessChecks(resolved, &mysqlPITRSourceReadiness{
		Logs: []mysqlBinaryLogFile{{Name: "mysql-bin.000001"}},
	})
	if len(resolved.ReadinessChecks) == 0 {
		t.Fatalf("expected readiness checks")
	}
	if got := resolved.ReadinessChecks[0]; got.Status != DatabaseProtectionReadinessWarning || got.Blocking {
		t.Fatalf("unexpected degraded readiness: %#v", got)
	}
	if len(resolved.Warnings) == 0 {
		t.Fatalf("expected warning to be surfaced")
	}
}

func containsProtectionWizardString(values []string, needle string) bool {
	for _, value := range values {
		if strings.Contains(value, needle) {
			return true
		}
	}
	return false
}
