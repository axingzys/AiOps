package asset

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func replayTestPolicy() *HostInspectionReport {
	snapshot := DefaultHostInspectionTemplateSnapshot()
	snapshot.ID, snapshot.Version, snapshot.Name = 8, 3, "frozen policy"
	snapshot.ReportWindow = "7d"
	snapshot.Thresholds.CPUHigh = 93
	report := &HostInspectionReport{MetricWindow: "7d"}
	ApplyHostInspectionTemplateSnapshot(report, snapshot)
	return report
}

func TestInspectionReplayUsesFrozenPolicyWithoutCurrentDefaults(t *testing.T) {
	source := replayTestPolicy()
	before := *source
	// Older metadata may omit the task window; the saved policy still has it.
	source.MetricWindow = ""
	target := &HostInspectionReport{MetricWindow: "1h"}
	if err := copyInspectionReportPolicy(target, source); err != nil {
		t.Fatal(err)
	}
	snapshot, err := DecodeHostInspectionTemplateSnapshot(target.TemplateSnapshotJSON)
	if err != nil || snapshot.Thresholds.CPUHigh != 93 || target.MetricWindow != "7d" || target.TemplateID != 8 || target.TemplateVersion != 3 || target.TemplateSnapshotHash != before.TemplateSnapshotHash {
		t.Fatalf("frozen execution policy drifted: %+v %v", target, err)
	}
	if source.TemplateSnapshotJSON != before.TemplateSnapshotJSON || source.TemplateSnapshotHash != before.TemplateSnapshotHash {
		t.Fatal("original report evidence was rewritten")
	}
	// Complete old evidence without a stored hash can be replayed and receives
	// a new derived hash; nothing is fetched from the current template store.
	source.TemplateSnapshotHash = ""
	if err := copyInspectionReportPolicy(target, source); err != nil || target.TemplateSnapshotHash != before.TemplateSnapshotHash {
		t.Fatalf("complete legacy policy was rejected or changed: %v", err)
	}
}

func TestInspectionReplayRejectsIncompletePolicyWhileDisplayStaysCompatible(t *testing.T) {
	valid := replayTestPolicy()
	for _, tc := range []struct {
		name   string
		mutate func(map[string]json.RawMessage)
	}{
		{"missing categories", func(m map[string]json.RawMessage) { delete(m, "categories") }},
		{"missing binding manifest", func(m map[string]json.RawMessage) { delete(m, "monitorRuleIds") }},
		{"missing threshold", func(m map[string]json.RawMessage) {
			var thresholds map[string]json.RawMessage
			_ = json.Unmarshal(m["thresholds"], &thresholds)
			delete(thresholds, "cpuHigh")
			m["thresholds"], _ = json.Marshal(thresholds)
		}},
		{"null threshold", func(m map[string]json.RawMessage) {
			var thresholds map[string]json.RawMessage
			_ = json.Unmarshal(m["thresholds"], &thresholds)
			thresholds["cpuHigh"] = json.RawMessage("null")
			m["thresholds"], _ = json.Marshal(thresholds)
		}},
		{"missing frozen rule", func(m map[string]json.RawMessage) { m["monitorRuleIds"] = json.RawMessage("[99]") }},
		{"unknown category", func(m map[string]json.RawMessage) { m["categories"] = json.RawMessage(`["not-a-check"]`) }},
		{"invalid window", func(m map[string]json.RawMessage) { m["reportWindow"] = json.RawMessage(`"2h"`) }},
		{"missing rule version", func(m map[string]json.RawMessage) { delete(m, "ruleVersion") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fields map[string]json.RawMessage
			_ = json.Unmarshal([]byte(valid.TemplateSnapshotJSON), &fields)
			tc.mutate(fields)
			raw, _ := json.Marshal(fields)
			digest := sha256.Sum256(raw)
			if _, err := decodeInspectionReplaySnapshot(string(raw), hex.EncodeToString(digest[:])); err == nil {
				t.Fatal("incomplete frozen evidence accepted for a new execution")
			}
		})
	}
	if _, err := DecodeHostInspectionTemplateSnapshot(`{"immutable":true}`); err != nil {
		t.Fatalf("historical display decoder was made strict: %v", err)
	}
	if _, err := decodeInspectionReplaySnapshot(`{"immutable":true}`, ""); err == nil {
		t.Fatal("placeholder policy became a default-template execution")
	}
	if _, err := decodeInspectionReplaySnapshot(valid.TemplateSnapshotJSON, strings.Repeat("0", 64)); err == nil {
		t.Fatal("changed policy hash accepted")
	}
}
