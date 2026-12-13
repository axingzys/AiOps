package asset

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Run against a disposable MySQL database; real row locks are required to
// verify concurrent claimers and atomic report/batch finalization.
func TestHostInspectionExecutionRepository(t *testing.T) {
	dsn := os.Getenv("OPSHUB_HOST_INSPECTION_TEST_DSN")
	if dsn == "" {
		t.Skip("OPSHUB_HOST_INSPECTION_TEST_DSN is not set")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil || cfg.DBName != "host_inspection_test" {
		t.Fatal("requires the disposable host_inspection_test database")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	models := []any{&assetbiz.HostInspectionFinding{}, &assetbiz.HostInspectionBatchItem{}, &assetbiz.HostInspectionReport{}, &assetbiz.HostInspectionBatch{}}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	repo := &hostInspectionRepo{db: db}
	ctx := context.Background()
	reset := func() {
		t.Helper()
		for _, model := range models {
			if err := db.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(model).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	makeBatch := func(concurrency, count int) (*assetbiz.HostInspectionBatch, []*assetbiz.HostInspectionReport) {
		t.Helper()
		batch := &assetbiz.HostInspectionBatch{BatchNo: fmt.Sprintf("batch-%d", time.Now().UnixNano()), Status: assetbiz.HostInspectionStatusPending, TotalHosts: count, Concurrency: concurrency}
		var reports []*assetbiz.HostInspectionReport
		var items []*assetbiz.HostInspectionBatchItem
		for i := 0; i < count; i++ {
			reports = append(reports, &assetbiz.HostInspectionReport{ReportNo: fmt.Sprintf("report-%d-%d", time.Now().UnixNano(), i), HostID: uint(i + 1), Status: assetbiz.HostInspectionStatusPending, ReportType: "batch", CollectMode: "quick"})
			items = append(items, &assetbiz.HostInspectionBatchItem{HostID: uint(i + 1)})
		}
		if err := repo.CreateBatch(ctx, batch, items, reports); err != nil {
			t.Fatal(err)
		}
		return batch, reports
	}
	claim := func(reportID uint, startedAt time.Time) *assetbiz.HostInspectionReport {
		t.Helper()
		report, claimed, err := repo.ClaimReport(ctx, reportID, startedAt)
		if err != nil || !claimed {
			t.Fatalf("claim = %v, %v", claimed, err)
		}
		return report
	}
	complete := func(report *assetbiz.HostInspectionReport) {
		report.Status = assetbiz.HostInspectionStatusSuccess
		finishedAt := time.Now()
		report.FinishedAt, report.GeneratedAt = &finishedAt, &finishedAt
	}

	t.Run("concurrent instances share the batch limit and skip a full batch", func(t *testing.T) {
		reset()
		batch, reports := makeBatch(2, 6)
		var wg sync.WaitGroup
		results := make(chan bool, len(reports))
		errors := make(chan error, len(reports))
		for _, report := range reports {
			wg.Add(1)
			go func(id uint) {
				defer wg.Done()
				_, claimed, err := (&hostInspectionRepo{db: db.Session(&gorm.Session{})}).ClaimReport(ctx, id, time.Now())
				results <- claimed
				errors <- err
			}(report.ID)
		}
		wg.Wait()
		close(results)
		close(errors)
		claimed := 0
		for result := range results {
			if result {
				claimed++
			}
		}
		for err := range errors {
			if err != nil {
				t.Fatal(err)
			}
		}
		if claimed != batch.Concurrency {
			t.Fatalf("claimed = %d, want %d", claimed, batch.Concurrency)
		}
		other, _ := makeBatch(1, 1)
		next, err := repo.GetPendingReport(ctx)
		if err != nil || next.BatchID != other.ID {
			t.Fatalf("next = %#v, %v; saturated batch blocked unrelated work", next, err)
		}
		items, err := repo.GetBatchItems(ctx, batch.ID)
		if err != nil {
			t.Fatal(err)
		}
		running := 0
		for _, item := range items {
			if item.Status == assetbiz.HostInspectionStatusRunning && item.StartedAt != nil {
				running++
			}
		}
		if running != 2 {
			t.Fatalf("running batch items = %d, want 2", running)
		}
	})

	t.Run("finalization rolls back findings report and batch together", func(t *testing.T) {
		reset()
		batch, reports := makeBatch(1, 2)
		report := claim(reports[0].ID, time.Now().Add(-3*time.Minute))
		complete(report)
		failure := errors.New("batch storage failed")
		callback := "test:fail_inspection_batch_update"
		if err := db.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
			if tx.Statement.Table == "asset_host_inspection_batches" {
				tx.AddError(failure)
			}
		}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Callback().Update().Remove(callback) })
		finding := &assetbiz.HostInspectionFinding{ReportID: report.ID, HostID: report.HostID, CheckKey: "test", Category: "resource", Title: "test", Severity: "warning", Status: "failed"}
		if finalized, err := repo.FinalizeReport(ctx, report, []*assetbiz.HostInspectionFinding{finding}); finalized || !errors.Is(err, failure) {
			t.Fatalf("finalize = %v, %v, want rollback", finalized, err)
		}
		stored, _ := repo.GetReportByID(ctx, report.ID)
		findings, _ := repo.GetFindingsByReportID(ctx, report.ID)
		items, _ := repo.GetBatchItems(ctx, batch.ID)
		if stored.Status != assetbiz.HostInspectionStatusRunning || len(findings) != 0 || items[0].Status != assetbiz.HostInspectionStatusRunning {
			t.Fatal("failed transaction partially published report output")
		}
		if err := db.Callback().Update().Remove(callback); err != nil {
			t.Fatal(err)
		}
		if finalized, err := repo.FinalizeReport(ctx, report, []*assetbiz.HostInspectionFinding{finding}); !finalized || err != nil {
			t.Fatalf("finalize retry = %v, %v", finalized, err)
		}
		storedBatch, _ := repo.GetBatchByID(ctx, batch.ID)
		if storedBatch.Status != assetbiz.HostInspectionStatusRunning || storedBatch.SuccessCount != 1 || storedBatch.FinishedAt != nil {
			t.Fatalf("batch with queued work prematurely finished: %#v", storedBatch)
		}
		second := claim(reports[1].ID, time.Now())
		complete(second)
		if _, err := repo.FinalizeReport(ctx, second, nil); err != nil {
			t.Fatal(err)
		}
		storedBatch, _ = repo.GetBatchByID(ctx, batch.ID)
		if storedBatch.Status != assetbiz.HostInspectionStatusSuccess || storedBatch.SuccessCount != 2 || storedBatch.RunningCount != 0 {
			t.Fatalf("final batch aggregate = %#v", storedBatch)
		}
	})

	t.Run("concurrent finalizers retain every batch result", func(t *testing.T) {
		reset()
		batch, reports := makeBatch(6, 6)
		for i, report := range reports {
			reports[i] = claim(report.ID, time.Now())
			complete(reports[i])
		}
		var wg sync.WaitGroup
		results := make(chan error, len(reports))
		for _, report := range reports {
			wg.Add(1)
			go func(report *assetbiz.HostInspectionReport) {
				defer wg.Done()
				_, err := repo.FinalizeReport(ctx, report, nil)
				results <- err
			}(report)
		}
		wg.Wait()
		close(results)
		for err := range results {
			if err != nil {
				t.Fatal(err)
			}
		}
		stored, err := repo.GetBatchByID(ctx, batch.ID)
		if err != nil || stored.Status != assetbiz.HostInspectionStatusSuccess || stored.SuccessCount != len(reports) || stored.RunningCount != 0 {
			t.Fatalf("batch lost concurrent results: %#v, %v", stored, err)
		}
	})

	t.Run("a late worker cannot replace a timeout or its findings", func(t *testing.T) {
		reset()
		batch, reports := makeBatch(1, 1)
		timedOut := claim(reports[0].ID, time.Now().Add(-3*time.Minute))
		late := *timedOut
		timedOut.Status = assetbiz.HostInspectionStatusTimeout
		finishedAt := time.Now()
		timedOut.FinishedAt = &finishedAt
		if _, err := repo.FinalizeReport(ctx, timedOut, nil); err != nil {
			t.Fatal(err)
		}
		complete(&late)
		if finalized, err := repo.FinalizeReport(ctx, &late, []*assetbiz.HostInspectionFinding{{ReportID: late.ID, HostID: late.HostID}}); finalized || err != nil {
			t.Fatalf("late finalize = %v, %v", finalized, err)
		}
		stored, _ := repo.GetReportByID(ctx, late.ID)
		storedBatch, _ := repo.GetBatchByID(ctx, batch.ID)
		findings, _ := repo.GetFindingsByReportID(ctx, late.ID)
		if stored.Status != assetbiz.HostInspectionStatusTimeout || storedBatch.FailedCount != 1 || len(findings) != 0 {
			t.Fatal("late worker replaced the committed timeout")
		}
	})
}
