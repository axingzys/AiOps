package asset

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestInspectionTaskQueryScopesBothUnionBranches(t *testing.T) {
	db, err := gorm.Open(mysql.New(mysql.Config{DSN: "gorm:gorm@tcp(localhost:9910)/gorm?parseTime=True", SkipInitializeWithVersion: true}), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	repo := &hostInspectionRepo{db: db}
	query := assetbiz.HostInspectionTaskQuery{OperatorID: 42, AccessibleHostIDs: []uint{7}, HostID: 7, Status: "running", TriggerType: "schedule", Keyword: "prod"}
	var refs []hostInspectionTaskRef
	stmt := repo.inspectionTaskQuery(context.Background(), query).Select("kind, id").Order("created_at DESC, kind ASC, id DESC").Offset(10).Limit(10).Find(&refs).Statement
	sql := stmt.SQL.String()
	for _, required := range []string{"UNION ALL", "batch_id = ?", "host_id IN", "operator_id = ?", "id IN (SELECT", "status = ?", "trigger_type", "deleted_at", "ORDER BY created_at DESC, kind ASC, id DESC LIMIT ? OFFSET ?"} {
		if !strings.Contains(sql, required) {
			t.Fatalf("missing %q in task query: %s", required, sql)
		}
	}
	if strings.Count(sql, "`asset_host_inspection_reports`.`deleted_at` IS NULL") != 1 || strings.Count(sql, "`asset_host_inspection_batches`.`deleted_at` IS NULL") != 1 || strings.Count(sql, "`asset_host_inspection_batch_items`.`deleted_at` IS NULL") != 1 {
		t.Fatalf("all union/host filter branches must exclude deleted records: %s", sql)
	}
	stmt = repo.inspectionTaskQuery(context.Background(), assetbiz.HostInspectionTaskQuery{AccessibleHostIDs: []uint{}}).Find(&refs).Statement
	if strings.Count(stmt.SQL.String(), "1 = 0") != 2 {
		t.Fatalf("empty host visibility and missing operator must close both branches: %s", stmt.SQL.String())
	}
	riskStmt := repo.inspectionTaskQuery(context.Background(), assetbiz.HostInspectionTaskQuery{
		OperatorID: 42, AccessibleHostIDs: []uint{7}, Result: assetbiz.HostInspectionTaskResultRisk,
	}).Select("kind, id").Find(&refs).Statement
	if !strings.Contains(riskStmt.SQL.String(), "has_risk = 1") || !strings.Contains(riskStmt.SQL.String(), "child_reports.deleted_at IS NULL") {
		t.Fatalf("risk result filter must inspect outcome union with soft-delete filter: %s", riskStmt.SQL.String())
	}
	var summary assetbiz.HostInspectionTaskSummary
	sumStmt := repo.inspectionTaskOutcomeQuery(context.Background(), assetbiz.HostInspectionTaskQuery{
		OperatorID: 42, AccessibleHostIDs: []uint{7},
	}).Select("COUNT(*) AS total").Find(&summary).Statement
	if !strings.Contains(sumStmt.SQL.String(), "UNION ALL") || !strings.Contains(sumStmt.SQL.String(), "has_unknown") {
		t.Fatalf("summary query must project outcome flags across union: %s", sumStmt.SQL.String())
	}
}

// Set OPSHUB_INSPECTION_TEST_DSN to a MySQL account allowed to create temporary
// test databases. Existing application tables are never modified.
func newInspectionTaskIntegrationRepo(t *testing.T) *hostInspectionRepo {
	t.Helper()
	dsn := os.Getenv("OPSHUB_INSPECTION_TEST_DSN")
	if dsn == "" {
		t.Skip("set OPSHUB_INSPECTION_TEST_DSN to run MySQL pagination/visibility regression")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid inspection test DSN")
	}
	cfg.DBName = ""
	cfg.ParseTime = true
	db, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	databaseName := fmt.Sprintf("test_inspection_tasks_%d_%d", os.Getpid(), time.Now().UnixNano())
	if err := db.Exec("CREATE DATABASE " + databaseName).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Exec("DROP DATABASE " + databaseName).Error; err != nil {
			t.Errorf("cleanup test database: %v", err)
		}
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	cfg.DBName = databaseName
	testDB, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := testDB.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if err := testDB.AutoMigrate(&assetbiz.HostInspectionReport{}, &assetbiz.HostInspectionBatch{}, &assetbiz.HostInspectionBatchItem{}); err != nil {
		t.Fatal(err)
	}
	return &hostInspectionRepo{db: testDB}
}

func TestListInspectionTasksMySQLPaginationVisibilityAndCounts(t *testing.T) {
	repo := newInspectionTaskIntegrationRepo(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	created := now.Add(-time.Hour)
	reports := []*assetbiz.HostInspectionReport{
		{Model: gorm.Model{ID: 1, CreatedAt: created}, ReportNo: "single-visible", HostID: 7, HostNameSnapshot: "prod", Status: "success", GeneratedAt: &now, DataSourceStatus: "ok", ReportType: "manual"},
		{Model: gorm.Model{ID: 2, CreatedAt: created}, ReportNo: "single-hidden", HostID: 8, Status: "success", GeneratedAt: &now, DataSourceStatus: "ok", ReportType: "manual"},
		{Model: gorm.Model{ID: 3, CreatedAt: created}, ReportNo: "child-risk", HostID: 7, BatchID: 1, Status: "partial_failed", GeneratedAt: &now, DataSourceStatus: "partial", WarningCount: 1, ReportType: "batch"},
		{Model: gorm.Model{ID: 4, CreatedAt: created}, ReportNo: "child-failed", HostID: 9, BatchID: 1, Status: "failed", ReportType: "batch"},
		{Model: gorm.Model{ID: 5, CreatedAt: created}, ReportNo: "child-pending", HostID: 10, BatchID: 1, Status: "pending", ReportType: "batch"},
	}
	for _, report := range reports {
		if err := repo.db.Create(report).Error; err != nil {
			t.Fatal(err)
		}
	}
	batches := []*assetbiz.HostInspectionBatch{
		{Model: gorm.Model{ID: 1, CreatedAt: created}, BatchNo: "owned-scheduled", BatchName: "prod", OperatorID: 42, TriggerType: "schedule", ScheduleID: 5, TotalHosts: 3, Status: "running"},
		{Model: gorm.Model{ID: 2, CreatedAt: created}, BatchNo: "other-owned", OperatorID: 99, TotalHosts: 1, Status: "success"},
		{Model: gorm.Model{ID: 3, CreatedAt: created}, BatchNo: "owned-manual", OperatorID: 42, TotalHosts: 1, Status: "pending"},
	}
	for _, batch := range batches {
		if err := repo.db.Create(batch).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i, batchID := range []uint{1, 2, 3} {
		if err := repo.db.Create(&assetbiz.HostInspectionBatchItem{BatchID: batchID, HostID: uint(7 + i)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	query := assetbiz.HostInspectionTaskQuery{OperatorID: 42, AccessibleHostIDs: []uint{7}, PageSize: 2, Page: 1}
	first, total, err := repo.ListTasks(ctx, query)
	if err != nil || total != 3 || len(first) != 2 || first[0].Kind != "batch" || first[0].ID != 3 || first[1].ID != 1 {
		t.Fatalf("first page: %#v total=%d error=%v", first, total, err)
	}
	if first[1].CompletedHosts != 2 || first[1].FailedHosts != 1 || first[1].RiskHosts != 1 || first[1].UnknownHosts != 1 {
		t.Fatalf("batch counts: %#v", first[1])
	}
	sum, err := repo.SummarizeTasks(ctx, query)
	if err != nil || sum.Total != 3 || sum.Active != 2 || sum.Risk != 1 || sum.Failed != 1 {
		t.Fatalf("unexpected summary: %#v err=%v", sum, err)
	}
	riskOnly, riskTotal, err := repo.ListTasks(ctx, assetbiz.HostInspectionTaskQuery{
		OperatorID: 42, AccessibleHostIDs: []uint{7}, Result: assetbiz.HostInspectionTaskResultRisk, PageSize: 10,
	})
	if err != nil || riskTotal != 1 || len(riskOnly) != 1 || riskOnly[0].Kind != "batch" || riskOnly[0].ID != 1 {
		t.Fatalf("risk result filter: %#v total=%d err=%v", riskOnly, riskTotal, err)
	}
	query.Page = 2
	second, total, err := repo.ListTasks(ctx, query)
	if err != nil || total != 3 || len(second) != 1 || second[0].Kind != "report" || second[0].ID != 1 {
		t.Fatalf("second page: %#v total=%d error=%v", second, total, err)
	}
	query.Page = 1
	query.HostID = 7
	filtered, total, err := repo.ListTasks(ctx, query)
	if err != nil || total != 2 || len(filtered) != 2 || filtered[0].ID != 1 || filtered[0].Kind != "batch" {
		t.Fatalf("host filter should return whole owned batch plus standalone report: %#v total=%d error=%v", filtered, total, err)
	}
	query.Kind, query.TriggerType, query.Status, query.Keyword = "batch", "schedule", "running", "prod"
	filtered, total, err = repo.ListTasks(ctx, query)
	if err != nil || total != 1 || len(filtered) != 1 || filtered[0].No != "owned-scheduled" {
		t.Fatalf("combined filters: %#v total=%d error=%v", filtered, total, err)
	}
	query = assetbiz.HostInspectionTaskQuery{OperatorID: 42, AccessibleHostIDs: []uint{}, PageSize: 10}
	filtered, total, err = repo.ListTasks(ctx, query)
	var kinds []string
	for _, task := range filtered {
		kinds = append(kinds, task.Kind)
	}
	if err != nil || total != 2 || !reflect.DeepEqual(kinds, []string{"batch", "batch"}) {
		t.Fatalf("empty host permission must preserve owned batches only: %#v total=%d error=%v", filtered, total, err)
	}
	if err := repo.db.Delete(reports[0]).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.db.Delete(batches[0]).Error; err != nil {
		t.Fatal(err)
	}
	query.AccessibleHostIDs = []uint{7}
	filtered, total, err = repo.ListTasks(ctx, query)
	if err != nil || total != 1 || len(filtered) != 1 || filtered[0].No != "owned-manual" {
		t.Fatalf("deleted tasks must be excluded: %#v total=%d error=%v", filtered, total, err)
	}
}

func TestInspectionTasksMySQLCompletenessMatchesStandaloneReports(t *testing.T) {
	repo := newInspectionTaskIntegrationRepo(t)
	now := time.Now().Truncate(time.Second)
	tests := []struct {
		name       string
		status     string
		source     string
		freshness  string
		generated  bool
		wantReview int
	}{
		{name: "complete", status: "success", source: "ok", freshness: `{"confidenceLevel":"high"}`, generated: true},
		{name: "available but medium confidence", status: "success", source: "ok", freshness: `{"confidenceLevel":"medium"}`, generated: true, wantReview: 1},
		{name: "available without confidence", status: "success", source: "ok", generated: true, wantReview: 1},
		{name: "invalid historical JSON", status: "success", source: "ok", freshness: "invalid{", generated: true, wantReview: 1},
		{name: "null historical JSON", status: "success", source: "ok", freshness: "null", generated: true, wantReview: 1},
		{name: "confidence has unexpected type", status: "success", source: "ok", freshness: `{"confidenceLevel":3}`, generated: true, wantReview: 1},
		{name: "partial execution", status: "partial_failed", source: "ok", freshness: `{"confidenceLevel":"high"}`, generated: true, wantReview: 1},
		{name: "partial sources", status: "success", source: "partial", freshness: `{"confidenceLevel":"high"}`, generated: true, wantReview: 1},
		{name: "failed execution remains separate", status: "failed", source: "ok", freshness: "invalid{", generated: true},
		{name: "pending remains unassessed", status: "pending"},
		{name: "no generated report remains unassessed", status: "success", source: "ok"},
	}
	batchIDs := make([]uint, 0, len(tests))
	for i, tt := range tests {
		id := uint(i + 1)
		report := &assetbiz.HostInspectionReport{
			ReportNo: fmt.Sprintf("completeness-%d", id), HostID: id, BatchID: id,
			Status: tt.status, DataSourceStatus: tt.source, DataFreshnessJSON: tt.freshness,
		}
		if tt.generated {
			report.GeneratedAt = &now
		}
		if err := repo.db.Create(report).Error; err != nil {
			t.Fatal(err)
		}
		batchIDs = append(batchIDs, id)
	}
	counts, err := repo.inspectionTaskBatchCounts(context.Background(), batchIDs)
	if err != nil {
		t.Fatal(err)
	}
	var reports []*assetbiz.HostInspectionReport
	if err := repo.db.Order("id ASC").Find(&reports).Error; err != nil {
		t.Fatal(err)
	}
	for i, report := range reports {
		t.Run(tests[i].name, func(t *testing.T) {
			single := assetbiz.HostInspectionReportTask(report)
			want := assetbiz.HostInspectionTaskCounts{CompletedHosts: single.CompletedHosts, FailedHosts: single.FailedHosts, RiskHosts: single.RiskHosts, UnknownHosts: single.UnknownHosts}
			if counts[report.BatchID] != want || single.UnknownHosts != tests[i].wantReview {
				t.Fatalf("batch=%#v standalone=%#v, expected unknown=%d", counts[report.BatchID], want, tests[i].wantReview)
			}
		})
	}
}
