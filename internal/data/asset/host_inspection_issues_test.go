package asset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newInspectionIssueTestRepo(t *testing.T) *hostInspectionRepo {
	t.Helper()
	dsn := os.Getenv("OPSHUB_INSPECTION_ISSUE_TEST_DSN")
	if dsn == "" {
		t.Skip("set OPSHUB_INSPECTION_ISSUE_TEST_DSN for isolated MySQL issue lifecycle regression")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid issue test DSN")
	}
	cfg.DBName = ""
	cfg.ParseTime = true
	admin, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("inspection_issue_%d_%d_test", os.Getpid(), time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin.Exec("DROP DATABASE " + name).Error; err != nil {
			t.Error(err)
		}
		sqlDB, _ := admin.DB()
		_ = sqlDB.Close()
	})
	cfg.DBName = name
	db, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB, _ := db.DB(); _ = sqlDB.Close() })
	if err := db.AutoMigrate(&assetbiz.HostInspectionReport{}, &assetbiz.HostInspectionFinding{}, &assetbiz.HostInspectionBatch{}, &assetbiz.HostInspectionBatchItem{}, &assetbiz.HostInspectionIssue{}, &assetbiz.HostInspectionIssueEvent{}, &assetbiz.HostInspectionIssueOccurrence{}, &assetbiz.HostInspectionIssueHostState{}, &assetbiz.HostInspectionRetryLink{}); err != nil {
		t.Fatal(err)
	}
	return &hostInspectionRepo{db: db}
}

func issueTestReport(t *testing.T, repo *hostInspectionRepo, observed time.Time, hash, version string, checks ...assetbiz.HostInspectionCheckResult) *assetbiz.HostInspectionReport {
	t.Helper()
	observed = observed.Truncate(time.Millisecond)
	raw, _ := json.Marshal(checks)
	snapshot, _ := json.Marshal(assetbiz.DefaultHostInspectionTemplateSnapshot())
	report := &assetbiz.HostInspectionReport{ReportNo: fmt.Sprintf("issue-%d", time.Now().UnixNano()), HostID: 7, HostNameSnapshot: "production", Status: "running", StartedAt: &observed, TemplateSnapshotHash: hash, RuleVersion: version, CheckResultsJSON: string(raw), CollectMode: "quick", MetricWindow: "24h"}
	report.TemplateSnapshotJSON = string(snapshot)
	if err := repo.db.Create(report).Error; err != nil {
		t.Fatal(err)
	}
	return report
}

// Legacy issue reconciliation is deliberately separate from the current report
// completion path (bcc19b3). Exercise its compatibility contract explicitly in
// a test transaction; do not re-enable automatic issue writes in production.
func finalizeLegacyIssueReport(ctx context.Context, repo *hostInspectionRepo, report *assetbiz.HostInspectionReport) (bool, error) {
	finalized := false
	err := repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		ok, err := (&hostInspectionRepo{db: tx}).FinalizeReport(ctx, report, nil)
		if err != nil || !ok {
			return err
		}
		if err := reconcileInspectionIssues(tx, report); err != nil {
			return err
		}
		finalized = true
		return nil
	})
	return finalized && err == nil, err
}

func finishLegacyIssueReport(t *testing.T, repo *hostInspectionRepo, report *assetbiz.HostInspectionReport, status string) {
	t.Helper()
	finished := time.Now().Truncate(time.Millisecond)
	report.Status = status
	report.FinishedAt = &finished
	report.GeneratedAt = &finished
	ok, err := finalizeLegacyIssueReport(context.Background(), repo, report)
	if err != nil || !ok {
		t.Fatalf("finalize=%v error=%v", ok, err)
	}
}

func TestInspectionLegacyIssuesMySQLLifecycleAndImmutableHistory(t *testing.T) {
	repo := newInspectionIssueTestRepo(t)
	ctx := context.Background()
	base := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	failed := assetbiz.HostInspectionCheckResult{CheckKey: "mount_usage", ResourceKey: "mount:/data", Title: "磁盘空间不足", Category: "disk", Severity: "warning", Status: "failed", Trustworthy: true}
	passed := failed
	passed.Status = "passed"
	first := issueTestReport(t, repo, base, "hash1", "v2", failed)
	finishLegacyIssueReport(t, repo, first, "success")
	var issue assetbiz.HostInspectionIssue
	if err := repo.db.First(&issue).Error; err != nil {
		t.Fatal(err)
	}
	if issue.Status != "open" || issue.FirstReportID != first.ID {
		t.Fatalf("initial issue=%#v", issue)
	}
	claimed, err := repo.ApplyInspectionIssueAction(ctx, issue.ID, assetbiz.HostInspectionIssueAction{Action: "claim", Version: issue.Version}, assetbiz.HostInspectionOperator{ID: 42, Username: "operator"})
	if err != nil || claimed.Status != "acknowledged" || claimed.AssigneeID != 42 {
		t.Fatalf("claim=%#v error=%v", claimed, err)
	}
	if _, err := repo.ApplyInspectionIssueAction(ctx, issue.ID, assetbiz.HostInspectionIssueAction{Action: "ignore", Version: issue.Version, Note: "stale"}, assetbiz.HostInspectionOperator{ID: 42}); !errors.Is(err, assetbiz.ErrHostInspectionIssueConflict) {
		t.Fatalf("stale action error=%v", err)
	}
	for i, tt := range []struct {
		name, hash, version string
		check               assetbiz.HostInspectionCheckResult
	}{
		{"missing data", "hash1", "v2", assetbiz.HostInspectionCheckResult{CheckKey: failed.CheckKey, ResourceKey: failed.ResourceKey, Status: "skipped", Reason: "inventory unavailable"}},
		{"not applicable", "hash1", "v2", assetbiz.HostInspectionCheckResult{CheckKey: failed.CheckKey, ResourceKey: failed.ResourceKey, Status: "not_applicable"}},
		{"changed template", "hash2", "v2", passed},
		{"changed rule implementation", "hash1", "v3", passed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			report := issueTestReport(t, repo, base.Add(time.Duration(i+1)*time.Minute), tt.hash, tt.version, tt.check)
			finishLegacyIssueReport(t, repo, report, "success")
			current, err := repo.GetInspectionIssue(ctx, issue.ID)
			if err != nil || current.Status != "acknowledged" {
				t.Fatalf("must not recover: %#v err=%v", current, err)
			}
			var occurrence assetbiz.HostInspectionIssueOccurrence
			if err := repo.db.Where("report_id = ?", report.ID).First(&occurrence).Error; err != nil || occurrence.Change != "unknown" {
				t.Fatalf("occurrence=%#v err=%v", occurrence, err)
			}
		})
	}
	oldFailure := issueTestReport(t, repo, base.Add(5*time.Minute), "hash1", "v2", failed)
	recovery := issueTestReport(t, repo, base.Add(6*time.Minute), "hash1", "v2", passed)
	finishLegacyIssueReport(t, repo, recovery, "partial_failed") // unrelated source failed; this disk check explicitly passed
	current, err := repo.GetInspectionIssue(ctx, issue.ID)
	if err != nil || current.Status != "resolved" {
		t.Fatalf("explicit compatible pass must resolve: %#v %v", current, err)
	}
	resolvedVersion := current.Version
	finishLegacyIssueReport(t, repo, oldFailure, "success")
	current, err = repo.GetInspectionIssue(ctx, issue.ID)
	if err != nil || current.Status != "resolved" || current.Version != resolvedVersion || current.LastEvaluatedReportID != recovery.ID {
		t.Fatalf("old result rolled state back: %#v %v", current, err)
	}
	var oldOccurrence assetbiz.HostInspectionIssueOccurrence
	if err := repo.db.Where("report_id = ?", oldFailure.ID).First(&oldOccurrence).Error; err != nil || oldOccurrence.Change != "unknown" {
		t.Fatalf("late run occurrence=%#v %v", oldOccurrence, err)
	}
	refailure := issueTestReport(t, repo, base.Add(7*time.Minute), "hash1", "v2", failed)
	finishLegacyIssueReport(t, repo, refailure, "success")
	current, _ = repo.GetInspectionIssue(ctx, issue.ID)
	if current.Status != "open" || current.FirstReportID != first.ID || current.LastReportID != refailure.ID {
		t.Fatalf("reappeared issue=%#v", current)
	}
	ignored, err := repo.ApplyInspectionIssueAction(ctx, issue.ID, assetbiz.HostInspectionIssueAction{Action: "ignore", Version: current.Version, Note: "planned capacity maintenance"}, assetbiz.HostInspectionOperator{ID: 42})
	if err != nil || ignored.IgnoreReason == "" || ignored.Status != "ignored" {
		t.Fatalf("ignore=%#v err=%v", ignored, err)
	}
	next := issueTestReport(t, repo, base.Add(8*time.Minute), "hash1", "v2", failed)
	finishLegacyIssueReport(t, repo, next, "success")
	current, _ = repo.GetInspectionIssue(ctx, issue.ID)
	if current.Status != "ignored" {
		t.Fatalf("persistent finding must preserve ignore state: %#v", current)
	}
	reopened, err := repo.ApplyInspectionIssueAction(ctx, issue.ID, assetbiz.HostInspectionIssueAction{Action: "reopen", Version: current.Version, Note: "maintenance completed"}, assetbiz.HostInspectionOperator{ID: 42})
	if err != nil || reopened.Status != "open" || reopened.IgnoreReason != "" {
		t.Fatalf("reopen=%#v err=%v", reopened, err)
	}
	detail, err := repo.GetInspectionIssueDetail(ctx, issue.ID)
	if err != nil || len(detail.Occurrences) != 9 || len(detail.Events) < 6 {
		t.Fatalf("history=%#v err=%v", detail, err)
	}
	var original assetbiz.HostInspectionReport
	if err := repo.db.First(&original, first.ID).Error; err != nil {
		t.Fatal(err)
	}
	if original.CheckResultsJSON != first.CheckResultsJSON || original.Status != "success" {
		t.Fatal("old report changed during issue actions")
	}
	ok, err := repo.FinalizeReport(ctx, first, nil)
	if err != nil || ok {
		t.Fatalf("terminal report must remain immutable: %v %v", ok, err)
	}
	merged := failed
	merged.Evidence = map[string]any{"mergedInto": []string{"more-specific-resource"}}
	mergedReport := issueTestReport(t, repo, base.Add(9*time.Minute), "hash1", "v2", merged)
	finishLegacyIssueReport(t, repo, mergedReport, "success")
	current, _ = repo.GetInspectionIssue(ctx, issue.ID)
	var mergedOccurrence assetbiz.HostInspectionIssueOccurrence
	if err := repo.db.Where("report_id = ?", mergedReport.ID).First(&mergedOccurrence).Error; err != nil || mergedOccurrence.Change != "unknown" || current.Status != "open" || current.LastReportID != next.ID {
		t.Fatalf("merged evidence must retain existing issue without claiming persistence: %#v %#v %v", current, mergedOccurrence, err)
	}
	comparison := assetbiz.BuildHostInspectionComparison(mergedReport, next)
	if comparison.UnknownCount != 1 || comparison.PersistentCount != 0 {
		t.Fatalf("merged comparison=%#v", comparison)
	}
}

func TestInspectionLegacyIssuesMySQLRecheckAndBatchRetryAreSeparateIdempotentRuns(t *testing.T) {
	repo := newInspectionIssueTestRepo(t)
	ctx := context.Background()
	observed := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	failed := assetbiz.HostInspectionCheckResult{CheckKey: "cpu_usage", ResourceKey: "cpu", Status: "failed", Trustworthy: true}
	source := issueTestReport(t, repo, observed, "policy-snapshot", "v2", failed)
	finishLegacyIssueReport(t, repo, source, "success")
	var issue assetbiz.HostInspectionIssue
	if err := repo.db.First(&issue).Error; err != nil {
		t.Fatal(err)
	}
	newReport := &assetbiz.HostInspectionReport{ReportNo: "recheck-new", HostID: 7, Status: "pending", TemplateSnapshotHash: source.TemplateSnapshotHash, TemplateSnapshotJSON: `{"immutable":"policy"}`}
	link := &assetbiz.HostInspectionRetryLink{RequestKeyHash: "recheck-key", IssueID: issue.ID, SourceReportID: source.ID, OperatorID: 42}
	created, err := repo.CreateInspectionRecheck(ctx, issue.ID, newReport, link, assetbiz.HostInspectionOperator{ID: 42})
	if err != nil || created.ID == source.ID {
		t.Fatalf("recheck=%#v %v", created, err)
	}
	duplicate, err := repo.CreateInspectionRecheck(ctx, issue.ID, &assetbiz.HostInspectionReport{HostID: 7}, &assetbiz.HostInspectionRetryLink{RequestKeyHash: "recheck-key", IssueID: issue.ID, SourceReportID: source.ID, OperatorID: 42}, assetbiz.HostInspectionOperator{ID: 42})
	if err != nil || duplicate.ID != created.ID {
		t.Fatalf("recheck duplicate=%#v %v", duplicate, err)
	}
	lineage, err := repo.GetInspectionFollowupLink(ctx, created.ID, 0)
	if err != nil || lineage.IssueID != issue.ID || lineage.SourceReportID != source.ID {
		t.Fatalf("lineage=%#v %v", lineage, err)
	}
	sourceBatch := &assetbiz.HostInspectionBatch{BatchNo: "original-batch", OperatorID: 42, Status: "partial_failed", TotalHosts: 2, TemplateSnapshotHash: "original-policy"}
	if err := repo.db.Create(sourceBatch).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.db.Create(&[]assetbiz.HostInspectionBatchItem{{BatchID: sourceBatch.ID, HostID: 7, Status: "timeout"}, {BatchID: sourceBatch.ID, HostID: 8, Status: "success"}}).Error; err != nil {
		t.Fatal(err)
	}
	batch := &assetbiz.HostInspectionBatch{BatchNo: "retry-batch", OperatorID: 42, Status: "pending", TotalHosts: 1, TemplateSnapshotHash: sourceBatch.TemplateSnapshotHash}
	batchLink := &assetbiz.HostInspectionRetryLink{RequestKeyHash: "batch-retry-key", SourceBatchID: sourceBatch.ID, OperatorID: 42}
	createdBatch, err := repo.CreateInspectionBatchRetry(ctx, batch, []*assetbiz.HostInspectionBatchItem{{HostID: 7}}, []*assetbiz.HostInspectionReport{{ReportNo: "retry-child", HostID: 7, Status: "pending"}}, batchLink)
	if err != nil || createdBatch.ID == sourceBatch.ID {
		t.Fatalf("retry batch=%#v %v", createdBatch, err)
	}
	duplicateBatch, err := repo.CreateInspectionBatchRetry(ctx, &assetbiz.HostInspectionBatch{}, nil, nil, &assetbiz.HostInspectionRetryLink{RequestKeyHash: "batch-retry-key", SourceBatchID: sourceBatch.ID, OperatorID: 42})
	if err != nil || duplicateBatch.ID != createdBatch.ID {
		t.Fatalf("retry duplicate=%#v %v", duplicateBatch, err)
	}
	_, err = repo.CreateInspectionBatchRetry(ctx, &assetbiz.HostInspectionBatch{BatchNo: "invalid-retry"}, []*assetbiz.HostInspectionBatchItem{{HostID: 8}}, nil, &assetbiz.HostInspectionRetryLink{RequestKeyHash: "invalid-key", SourceBatchID: sourceBatch.ID, OperatorID: 42})
	if err == nil {
		t.Fatal("successful original host must not be retried")
	}
	var original assetbiz.HostInspectionBatch
	if err := repo.db.First(&original, sourceBatch.ID).Error; err != nil || original.Status != "partial_failed" {
		t.Fatalf("original batch mutated: %#v %v", original, err)
	}
}

func TestInspectionLegacyIssuesMySQLCompleteSourcesPersistRecoveryEvidence(t *testing.T) {
	repo := newInspectionIssueTestRepo(t)
	ctx := context.Background()
	base := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	first := issueTestReport(t, repo, base, "policy", "v2",
		assetbiz.HostInspectionCheckResult{CheckKey: "sensitive_port_exposed", ResourceKey: "port:tcp:3306", Category: "network", Title: "数据库端口暴露", Status: "failed", Trustworthy: true},
		assetbiz.HostInspectionCheckResult{CheckKey: "active_alert", ResourceKey: "alert:custom_metric", Category: "alert", Title: "活动告警", Status: "failed", Trustworthy: true},
		assetbiz.HostInspectionCheckResult{CheckKey: "top_process_high_usage", ResourceKey: "process:worker", Category: "process", Title: "进程资源过高", Status: "failed", Trustworthy: true},
		assetbiz.HostInspectionCheckResult{CheckKey: "disk_usage", ResourceKey: "disk:all", Status: "failed", Trustworthy: true, Evidence: map[string]any{"mergedInto": []string{"mount:/data"}}},
	)
	finishLegacyIssueReport(t, repo, first, "success")
	var issues []*assetbiz.HostInspectionIssue
	if err := repo.db.Find(&issues).Error; err != nil || len(issues) != 3 {
		t.Fatalf("merged aggregate must not duplicate issues: %d %v", len(issues), err)
	}
	for i, tt := range []struct {
		name, hash, status string
		trustworthy        bool
	}{
		{"missing or stale source", "policy", "partial_failed", false},
		{"changed template", "other-policy", "success", true},
		{"failed execution", "policy", "failed", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			status := "passed"
			if !tt.trustworthy {
				status = "skipped"
			}
			report := issueTestReport(t, repo, base.Add(time.Duration(i+1)*time.Minute), tt.hash, "v2",
				assetbiz.HostInspectionCheckResult{CheckKey: "network_source", ResourceKey: "ports:all", Status: status, Trustworthy: tt.trustworthy},
				assetbiz.HostInspectionCheckResult{CheckKey: "alert_source", ResourceKey: "alerts:all", Status: status, Trustworthy: tt.trustworthy},
			)
			finishLegacyIssueReport(t, repo, report, tt.status)
			for _, issue := range issues {
				current, err := repo.GetInspectionIssue(ctx, issue.ID)
				if err != nil || current.Status != "open" {
					t.Fatalf("insufficient proof resolved issue: %#v %v", current, err)
				}
			}
			if len(assetbiz.DecodeHostInspectionChecks(report)) != 2 {
				t.Fatal("insufficient proof generated recovery checks")
			}
		})
	}
	recovery := issueTestReport(t, repo, base.Add(4*time.Minute), "policy", "v2",
		assetbiz.HostInspectionCheckResult{CheckKey: "network_source", ResourceKey: "ports:all", Status: "passed", Trustworthy: true, Source: "inventory", CollectedAt: &base},
		assetbiz.HostInspectionCheckResult{CheckKey: "alert_source", ResourceKey: "alerts:all", Status: "passed", Trustworthy: true, Source: "alerts", CollectedAt: &base},
		assetbiz.HostInspectionCheckResult{CheckKey: "host_source", ResourceKey: "host", Status: "skipped", Source: "hostSnapshot"},
	)
	finishLegacyIssueReport(t, repo, recovery, "partial_failed")
	var saved assetbiz.HostInspectionReport
	if err := repo.db.First(&saved, recovery.ID).Error; err != nil {
		t.Fatal(err)
	}
	checks := assetbiz.DecodeHostInspectionChecks(&saved)
	if len(checks) != 5 {
		t.Fatalf("recovery checks were not persisted: %#v", checks)
	}
	for _, issue := range issues {
		current, err := repo.GetInspectionIssue(ctx, issue.ID)
		want := "resolved"
		if issue.CheckKey == "top_process_high_usage" {
			want = "open"
		}
		if err != nil || current.Status != want {
			t.Fatalf("issue=%#v want=%s err=%v", current, want, err)
		}
	}
	coverage := assetbiz.DecodeHostInspectionCoverage(&saved)
	var freshness struct {
		Coverage        assetbiz.HostInspectionCoverage `json:"coverage"`
		ConfidenceScore float64                         `json:"confidenceScore"`
		ConfidenceLevel string                          `json:"confidenceLevel"`
	}
	if err := json.Unmarshal([]byte(saved.DataFreshnessJSON), &freshness); err != nil {
		t.Fatal(err)
	}
	if coverage == nil || coverage.Total != 5 || coverage.Percent != 80 || freshness.Coverage != *coverage || freshness.ConfidenceScore != coverage.Percent || freshness.ConfidenceLevel != "medium" || saved.DataSourceStatus != "partial" {
		t.Fatalf("coverage/freshness mismatch: coverage=%#v freshness=%#v status=%s", coverage, freshness, saved.DataSourceStatus)
	}
	comparison := assetbiz.BuildHostInspectionComparison(&saved, first)
	if comparison.ResolvedCount != 2 || comparison.UnknownCount != 1 {
		t.Fatalf("comparison must reconstruct persisted recovery facts: %#v", comparison)
	}
	var occurrences []assetbiz.HostInspectionIssueOccurrence
	if err := repo.db.Where("report_id = ? AND `change` = ?", saved.ID, "resolved").Find(&occurrences).Error; err != nil || len(occurrences) != 2 {
		t.Fatalf("recovery occurrences=%#v %v", occurrences, err)
	}
	list, total, err := repo.ListInspectionIssues(ctx, assetbiz.HostInspectionIssueQuery{Page: 1, PageSize: 1, AccessibleHostIDs: []uint{7}, Status: "resolved"})
	if err != nil || total != 2 || len(list) != 1 {
		t.Fatalf("filtered pagination list=%#v total=%d err=%v", list, total, err)
	}
	for _, scope := range [][]uint{nil, {}, {8}} {
		list, total, err := repo.ListInspectionIssues(ctx, assetbiz.HostInspectionIssueQuery{Page: 1, PageSize: 20, AccessibleHostIDs: scope})
		if err != nil || total != 0 || len(list) != 0 {
			t.Fatalf("unauthorized scope exposed issues: %#v %d %v", list, total, err)
		}
	}
}

func TestInspectionLegacyIssuesMySQLReconciliationRollbackKeepsEvidenceAtomic(t *testing.T) {
	repo := newInspectionIssueTestRepo(t)
	report := issueTestReport(t, repo, time.Now().Add(-time.Hour), "policy", "v2", assetbiz.HostInspectionCheckResult{CheckKey: "cpu_usage", ResourceKey: "cpu", Status: "failed", Trustworthy: true})
	const callback = "inspection_test_occurrence_failure"
	if err := repo.db.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.Table == (assetbiz.HostInspectionIssueOccurrence{}).TableName() {
			tx.AddError(errors.New("injected issue history failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.db.Callback().Create().Remove(callback) })
	finished := time.Now()
	report.Status, report.GeneratedAt, report.FinishedAt = "success", &finished, &finished
	ok, err := finalizeLegacyIssueReport(context.Background(), repo, report)
	if err == nil || ok {
		t.Fatalf("injected failure must reject finalize: %v %v", ok, err)
	}
	var saved assetbiz.HostInspectionReport
	if err := repo.db.First(&saved, report.ID).Error; err != nil || saved.Status != "running" || saved.GeneratedAt != nil {
		t.Fatalf("report escaped rollback: %#v %v", saved, err)
	}
	for _, model := range []any{&assetbiz.HostInspectionIssue{}, &assetbiz.HostInspectionIssueEvent{}, &assetbiz.HostInspectionIssueOccurrence{}, &assetbiz.HostInspectionIssueHostState{}} {
		var count int64
		if err := repo.db.Model(model).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("issue state escaped rollback: %T count=%d err=%v", model, count, err)
		}
	}
}

func TestInspectionReportCompletionDoesNotAutomaticallyReconcileLegacyIssues(t *testing.T) {
	repo := newInspectionIssueTestRepo(t)
	ctx := context.Background()
	report := issueTestReport(t, repo, time.Now().Add(-time.Hour), "policy", "v2", assetbiz.HostInspectionCheckResult{CheckKey: "cpu_usage", ResourceKey: "cpu", Status: "failed", Trustworthy: true})
	originalChecks := report.CheckResultsJSON
	finished := time.Now()
	report.Status, report.GeneratedAt, report.FinishedAt = "success", &finished, &finished
	finding := &assetbiz.HostInspectionFinding{ReportID: report.ID, HostID: report.HostID, Category: "resource", Severity: "high", Title: "CPU usage"}
	ok, err := repo.FinalizeReport(ctx, report, []*assetbiz.HostInspectionFinding{finding})
	if err != nil || !ok {
		t.Fatalf("finalize=%v error=%v", ok, err)
	}
	var saved assetbiz.HostInspectionReport
	if err := repo.db.First(&saved, report.ID).Error; err != nil || saved.Status != "success" || saved.CheckResultsJSON != originalChecks {
		t.Fatalf("report evidence changed: %v", err)
	}
	var findingCount int64
	if err := repo.db.Model(&assetbiz.HostInspectionFinding{}).Where("report_id=?", report.ID).Count(&findingCount).Error; err != nil || findingCount != 1 {
		t.Fatalf("finding not published: %d %v", findingCount, err)
	}
	for _, model := range []any{&assetbiz.HostInspectionIssue{}, &assetbiz.HostInspectionIssueEvent{}, &assetbiz.HostInspectionIssueOccurrence{}, &assetbiz.HostInspectionIssueHostState{}} {
		var count int64
		if err := repo.db.Model(model).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("current completion unexpectedly wrote legacy issue state: %T %d %v", model, count, err)
		}
	}
}
