package asset

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/inspection"
	"gorm.io/gorm"
)

type inspectionTemplateTestRepo struct {
	*fakeExportInspectionRepo
	templates map[uint]*HostInspectionTemplate
	writes    int
}

func (r *inspectionTemplateTestRepo) EnsureInspectionTemplates(context.Context, []*HostInspectionTemplate) error {
	return nil
}
func (r *inspectionTemplateTestRepo) ListInspectionTemplates(context.Context, uint) ([]*HostInspectionTemplate, error) {
	return nil, nil
}
func (r *inspectionTemplateTestRepo) GetInspectionTemplate(_ context.Context, id uint) (*HostInspectionTemplate, error) {
	if m := r.templates[id]; m != nil {
		return m, nil
	}
	return nil, gorm.ErrRecordNotFound
}
func (r *inspectionTemplateTestRepo) CreateInspectionTemplate(_ context.Context, m *HostInspectionTemplate) error {
	r.writes++
	m.ID = uint(len(r.templates) + 1)
	r.templates[m.ID] = m
	return nil
}
func (r *inspectionTemplateTestRepo) UpdateInspectionTemplate(_ context.Context, m *HostInspectionTemplate, v int) error {
	if r.templates[m.ID].Version != v {
		return ErrInspectionTemplateConflict
	}
	r.writes++
	r.templates[m.ID] = m
	return nil
}
func (r *inspectionTemplateTestRepo) DeleteInspectionTemplate(context.Context, uint, uint) error {
	return nil
}

func TestInspectionTemplateValidationOwnershipAndOptimisticVersion(t *testing.T) {
	repo := &inspectionTemplateTestRepo{fakeExportInspectionRepo: &fakeExportInspectionRepo{}, templates: map[uint]*HostInspectionTemplate{}}
	uc := &HostInspectionUseCase{repo: repo}
	ctx := context.Background()
	base := HostInspectionTemplateRequest{Name: "生产 CPU", Categories: []string{"resource"}, Thresholds: map[string]float64{"cpuWarning": 80, "cpuHigh": 95}}
	for _, req := range []HostInspectionTemplateRequest{
		{Name: "empty categories"},
		{Name: "unknown category", Categories: []string{"script"}},
		{Name: "inverted", Categories: base.Categories, Thresholds: map[string]float64{"cpuWarning": 95, "cpuHigh": 80}},
		{Name: "unknown threshold", Categories: base.Categories, Thresholds: map[string]float64{"cpuTypo": 80}},
		{Name: "negative", Categories: base.Categories, Thresholds: map[string]float64{"hostStaleHours": -1}},
	} {
		if _, err := uc.SaveInspectionTemplate(ctx, 0, req, 7); err == nil {
			t.Fatalf("accepted invalid template: %#v", req)
		}
	}
	if repo.writes != 0 {
		t.Fatal("invalid request reached persistence")
	}
	created, err := uc.SaveInspectionTemplate(ctx, 0, base, 7)
	if err != nil {
		t.Fatal(err)
	}
	if created.Thresholds.CPUWarning != 80 || created.Thresholds.MemoryWarning != 75 {
		t.Fatalf("partial threshold defaults = %#v", created.Thresholds)
	}
	if _, err = uc.GetInspectionTemplate(ctx, created.ID, 8); !errors.Is(err, ErrInspectionTemplateForbidden) {
		t.Fatalf("cross-owner access: %v", err)
	}
	base.Version = 1
	if _, err = uc.SaveInspectionTemplate(ctx, created.ID, base, 8); !errors.Is(err, ErrInspectionTemplateForbidden) {
		t.Fatalf("cross-owner edit: %v", err)
	}
	updated, err := uc.SaveInspectionTemplate(ctx, created.ID, base, 7)
	if err != nil || updated.Version != 2 {
		t.Fatalf("version update = %#v %v", updated, err)
	}
	if _, err = uc.SaveInspectionTemplate(ctx, created.ID, base, 7); !errors.Is(err, ErrInspectionTemplateConflict) {
		t.Fatalf("stale update accepted: %v", err)
	}
	key := "default"
	repo.templates[created.ID].BuiltinKey = &key
	base.Version = 2
	if _, err = uc.SaveInspectionTemplate(ctx, created.ID, base, 7); !errors.Is(err, ErrInspectionTemplateForbidden) {
		t.Fatalf("builtin edited: %v", err)
	}
}

func TestInspectionTemplateSnapshotIsCanonicalAndIncludesRuleVersion(t *testing.T) {
	snapshot := DefaultHostInspectionTemplateSnapshot()
	snapshot.ID = 17
	snapshot.Categories = []string{"resource", "disk"}
	first := &HostInspectionReport{}
	ApplyHostInspectionTemplateSnapshot(first, snapshot)
	snapshot.Categories = []string{"disk", "resource"}
	second := &HostInspectionReport{}
	ApplyHostInspectionTemplateSnapshot(second, snapshot)
	if first.TemplateSnapshotHash != second.TemplateSnapshotHash {
		t.Fatal("category ordering changed effective template hash")
	}
	snapshot.RuleVersion = "future-engine"
	ApplyHostInspectionTemplateSnapshot(second, snapshot)
	if first.TemplateSnapshotHash == second.TemplateSnapshotHash {
		t.Fatal("rule implementation version missing from hash")
	}
	snapshot.Thresholds.CPUWarning = 83
	restored, err := DecodeHostInspectionTemplateSnapshot(first.TemplateSnapshotJSON)
	if err != nil || restored.Thresholds.CPUWarning != 75 || restored.ID != 17 {
		t.Fatalf("snapshot mutated with source: %#v %v", restored, err)
	}
}

func TestInspectionTemplateThresholdsAndCoverageReachExports(t *testing.T) {
	snapshot := DefaultHostInspectionTemplateSnapshot()
	snapshot.Thresholds.CPUWarning, snapshot.Thresholds.CPUHigh = 83, 96
	rows := docxThresholdRows(&snapshot)
	found := false
	for _, row := range rows {
		if strings.Contains(strings.Join(row, " "), "83%") {
			found = true
		}
	}
	if !found {
		t.Fatalf("export contains hardcoded thresholds: %#v", rows)
	}
	resources := buildInspectionResourceItems(map[string]any{"cpuUsage": 80.0}, nil, snapshot.Thresholds)
	if resources[0].Threshold != "< 83%" || resources[0].Status != "success" {
		t.Fatalf("resource summary ignored template: %#v", resources[0])
	}
	if inspectionRiskText("unknown") != "未完整评估" {
		t.Fatal("unknown risk is not localized")
	}
}

type fakeAppLogInspectionSource struct {
	rules  []inspection.RuleReport
	alerts []inspection.AlertRecord
}

func (f *fakeAppLogInspectionSource) Key() string  { return "application_logs" }
func (f *fakeAppLogInspectionSource) Name() string { return "应用日志监控" }
func (f *fakeAppLogInspectionSource) Capture(context.Context, inspection.CaptureRequest) (inspection.SourceReport, error) {
	return inspection.SourceReport{
		Rules:         f.rules,
		Alerts:        f.alerts,
		HistoryStatus: "complete",
	}, nil
}
func (f *fakeAppLogInspectionSource) Refresh(context.Context, inspection.CaptureRequest, []inspection.AlertRecord) ([]inspection.AlertRecord, error) {
	return nil, nil
}

func TestInspectionTemplateAllowedPortsAndExcludedAppLogRules(t *testing.T) {
	repo := &inspectionTemplateTestRepo{fakeExportInspectionRepo: &fakeExportInspectionRepo{}, templates: map[uint]*HostInspectionTemplate{}}
	uc := &HostInspectionUseCase{repo: repo}
	ctx := context.Background()

	// Invalid ports rejected.
	for _, badPorts := range [][]int{{0}, {65536}, {-1}} {
		if _, err := uc.SaveInspectionTemplate(ctx, 0, HostInspectionTemplateRequest{
			Name:                "bad ports",
			Categories:          []string{"network"},
			AllowedExposedPorts: badPorts,
		}, 1); err == nil {
			t.Fatalf("expected invalid ports %v to fail", badPorts)
		}
	}

	// Valid template normalizes, deduplicates, and sorts ports & rule names.
	created, err := uc.SaveInspectionTemplate(ctx, 0, HostInspectionTemplateRequest{
		Name:                    "珠海消防站点巡检",
		MonitorMode:             "auto",
		Categories:              HostInspectionCategories,
		AllowedExposedPorts:     []int{6379, 5432, 6379, 3306},
		ExcludedAppLogRuleNames: []string{"  错误日志持续增多 ", "错误日志持续增多", ""},
	}, 1)
	if err != nil {
		t.Fatalf("SaveInspectionTemplate() error = %v", err)
	}
	if len(created.AllowedExposedPorts) != 3 || created.AllowedExposedPorts[0] != 3306 || created.AllowedExposedPorts[2] != 6379 {
		t.Fatalf("unexpected AllowedExposedPorts = %v", created.AllowedExposedPorts)
	}
	if len(created.ExcludedAppLogRuleNames) != 1 || created.ExcludedAppLogRuleNames[0] != "错误日志持续增多" {
		t.Fatalf("unexpected ExcludedAppLogRuleNames = %v", created.ExcludedAppLogRuleNames)
	}

	// Verify sensitive port allowlist marks allowed ports as passed and keeps unallowed ports failed.
	now := time.Now()
	recent := now.Add(-10 * time.Second)
	host := &Host{
		Model:            gorm.Model{ID: 101},
		Name:             "珠海消防-10.42.188.95",
		IP:               "10.42.188.95",
		OSType:           OSTypeLinux,
		ManagementMode:   ManagementModeAgent,
		CollectStatus:    CollectStatusOnline,
		PrimaryPublicIP:  "219.131.199.74",
		LastCollectAt:    &recent,
		AgentID:          "agent-101",
		AgentLastReportAt: &recent,
	}
	invModel := &AssetHostInventory{
		HostID:             101,
		CollectedAt:        &recent,
		ListeningPortsJSON: `[{"protocol":"tcp","port":5432,"listenAddr":"::"},{"protocol":"tcp","port":6379,"listenAddr":"::"},{"protocol":"tcp","port":27017,"listenAddr":"0.0.0.0"}]`,
	}
	invVO := &HostInventoryVO{
		HostID: 101,
		ListeningPorts: []AgentPortInfo{
			{Protocol: "tcp", Port: 5432, ListenAddr: "::"},
			{Protocol: "tcp", Port: 6379, ListenAddr: "::"},
			{Protocol: "tcp", Port: 27017, ListenAddr: "0.0.0.0"},
		},
	}
	snapshot := created.HostInspectionTemplateSnapshot
	snapshot.Categories = []string{"network"}
	checks, findings := evaluateHostInspectionRules(snapshot, host, invVO, nil, nil, invModel, now, nil, nil, false)
	byRes := map[string]HostInspectionCheckResult{}
	for _, c := range checks {
		byRes[c.ResourceKey] = c
	}
	for _, key := range []string{"port:tcp:5432", "port:tcp:6379"} {
		c := byRes[key]
		if c.Status != HostInspectionCheckPassed || c.Evidence["allowedByTemplate"] != true {
			t.Fatalf("expected allowed port %s to pass with allowedByTemplate=true, got %+v", key, c)
		}
	}
	if byRes["port:tcp:27017"].Status != HostInspectionCheckFailed {
		t.Fatalf("expected unallowed exposed port 27017 to fail, got %+v", byRes["port:tcp:27017"])
	}
	if len(findings) != 1 || findings[0].ResourceKey != "port:tcp:27017" {
		t.Fatalf("expected exactly 1 finding for port 27017, got %+v", findings)
	}

	// Verify captureInspectionSources omits excluded application_logs rules and their alerts.
	if err := uc.AddInspectionSource(&fakeAppLogInspectionSource{
		rules: []inspection.RuleReport{
			{
				RuleID:          17,
				HostID:          101,
				RuleName:        "错误日志持续增多",
				MonitorObject:   "twms-brace-zuul",
				RuleState:       "enabled",
				Status:          HostInspectionCheckFailed,
				AlertCount:      1,
				AlertCountKnown: true,
				CoveredSeconds:  3600,
			},
			{
				RuleID:          18,
				HostID:          101,
				RuleName:        "JVM 内存溢出",
				MonitorObject:   "twms-brace-zuul",
				RuleState:       "enabled",
				Status:          HostInspectionCheckPassed,
				AlertCount:      0,
				AlertCountKnown: true,
				CoveredSeconds:  3600,
			},
		},
		alerts: []inspection.AlertRecord{
			{
				ID:            99,
				EpisodeKey:    "application_logs:99",
				RuleID:        17,
				HostID:        101,
				RuleName:      "错误日志持续增多",
				MonitorObject: "twms-brace-zuul",
				Status:        "recovered",
			},
		},
	}); err != nil {
		t.Fatalf("AddInspectionSource() error = %v", err)
	}
	report := &HostInspectionReport{
		HostID:           101,
		HostNameSnapshot: host.Name,
		HostIPSnapshot:   host.IP,
		OperatorID:       1,
	}
	ApplyHostInspectionTemplateSnapshot(report, created.HostInspectionTemplateSnapshot)
	history := HostInspectionAlertHistory{PeriodStart: now.Add(-time.Hour), PeriodEnd: now, DataStatus: "complete"}
	summary := HostInspectionMonitoringSummary{Version: 1, PeriodStart: now.Add(-time.Hour), PeriodEnd: now}
	if err := uc.captureInspectionSources(ctx, report, &history, &summary); err != nil {
		t.Fatalf("captureInspectionSources() error = %v", err)
	}
	if len(summary.Items) != 1 || summary.Items[0].RuleName != "JVM 内存溢出" {
		t.Fatalf("expected only JVM 内存溢出 rule after exclusion, got %+v", summary.Items)
	}
	if len(history.Items) != 0 {
		t.Fatalf("expected excluded rule alerts to be omitted, got %+v", history.Items)
	}
}
