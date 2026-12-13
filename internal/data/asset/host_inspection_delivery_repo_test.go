package asset

import (
	"context"
	"encoding/json"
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

func TestHostInspectionDeliveryRepository(t *testing.T) {
	dsn := os.Getenv("OPSHUB_INSPECTION_DELIVERY_TEST_DSN")
	if dsn == "" {
		t.Skip("OPSHUB_INSPECTION_DELIVERY_TEST_DSN is not set")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil || cfg.DBName != "host_inspection_delivery_test" {
		t.Fatal("requires disposable host_inspection_delivery_test database")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	models := []any{&assetbiz.HostInspectionDelivery{}, &assetbiz.HostInspectionBatch{}, &assetbiz.HostInspectionBatchItem{}, &assetbiz.HostInspectionSchedule{}}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	repo := &hostInspectionRepo{db: db}
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	reset := func() {
		for _, model := range models {
			if err := db.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(model).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	makeRow := func() *assetbiz.HostInspectionDelivery {
		batch := &assetbiz.HostInspectionBatch{BatchNo: fmt.Sprintf("delivery-%d", time.Now().UnixNano()), OperatorID: 42, Status: assetbiz.HostInspectionStatusSuccess}
		if err := db.Create(batch).Error; err != nil {
			t.Fatal(err)
		}
		row := &assetbiz.HostInspectionDelivery{BatchID: batch.ID, OperatorID: 42, ChannelID: 1, Purpose: "notification", Status: assetbiz.HostInspectionDeliveryPending, MaxAttempts: 5, NextAttemptAt: &now, IdempotencyKey: fmt.Sprintf("delivery-%d", batch.ID), PayloadJSON: `{"private":"secret"}`}
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
		return row
	}
	t.Run("single owner under concurrent claims, immutable retry and successful delivery", func(t *testing.T) {
		reset()
		row := makeRow()
		var wg sync.WaitGroup
		claims := make(chan *assetbiz.HostInspectionDelivery, 8)
		errs := make(chan error, 8)
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				claimed, ok, err := repo.ClaimDelivery(ctx, now)
				errs <- err
				if ok {
					claims <- claimed
				}
			}()
		}
		wg.Wait()
		close(claims)
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		if len(claims) != 1 {
			t.Fatalf("claims=%d", len(claims))
		}
		claimed := <-claims
		next := now.Add(time.Minute)
		updated, err := repo.FinishDelivery(ctx, row.ID, claimed.ClaimToken, now, "safe failure", &next)
		if err != nil || !updated {
			t.Fatalf("finish=%v %v", updated, err)
		}
		_, ok, err := repo.ClaimDelivery(ctx, now)
		if err != nil || ok {
			t.Fatalf("claimed before retry due: %v %v", ok, err)
		}
		if ok, err := repo.RetryDelivery(ctx, row.ID, 99, now); err != nil || ok {
			t.Fatalf("foreign retry=%v %v", ok, err)
		}
		if ok, err := repo.RetryDelivery(ctx, row.ID, 42, now); err != nil || !ok {
			t.Fatalf("owner retry=%v %v", ok, err)
		}
		retried, ok, err := repo.ClaimDelivery(ctx, now)
		if err != nil || !ok {
			t.Fatal(err)
		}
		if retried.Attempts != 2 || retried.PayloadJSON != row.PayloadJSON || retried.IdempotencyKey != row.IdempotencyKey {
			t.Fatal("retry modified immutable payload/key or attempt history")
		}
		if ok, err := repo.FinishDelivery(ctx, row.ID, retried.ClaimToken, now, "", nil); err != nil || !ok {
			t.Fatalf("success=%v %v", ok, err)
		}
		if ok, err := repo.RetryDelivery(ctx, row.ID, 42, now); err != nil || ok {
			t.Fatalf("success replay allowed=%v %v", ok, err)
		}
		rows, total, err := repo.ListDeliveries(ctx, assetbiz.HostInspectionDeliveryQuery{OperatorID: 99})
		if err != nil || total != 0 || len(rows) != 0 {
			t.Fatal("foreign list exposed delivery")
		}
	})
	t.Run("lease recovery rejects stale tokens and final attempt expires visibly", func(t *testing.T) {
		reset()
		row := makeRow()
		first, _, err := repo.ClaimDelivery(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		later := now.Add(assetbiz.HostInspectionDeliveryLease + time.Second)
		second, ok, err := repo.ClaimDelivery(ctx, later)
		if err != nil || !ok || second.ClaimToken == first.ClaimToken {
			t.Fatalf("reclaim=%v %v", ok, err)
		}
		if ok, err := repo.FinishDelivery(ctx, row.ID, first.ClaimToken, later, "", nil); err != nil || ok {
			t.Fatalf("stale finish=%v %v", ok, err)
		}
		if ok, err := repo.RenewDeliveryLease(ctx, row.ID, first.ClaimToken, later); err != nil || ok {
			t.Fatalf("stale renew=%v %v", ok, err)
		}
		if ok, err := repo.RenewDeliveryLease(ctx, row.ID, second.ClaimToken, later); err != nil || !ok {
			t.Fatalf("live renew=%v %v", ok, err)
		}
		if err := db.Model(row).Update("attempts", 5).Error; err != nil {
			t.Fatal(err)
		}
		_, ok, err = repo.ClaimDelivery(ctx, later.Add(assetbiz.HostInspectionDeliveryLease+time.Second))
		if err != nil || ok {
			t.Fatalf("exhausted claim=%v %v", ok, err)
		}
		actual, err := repo.GetDelivery(ctx, row.ID)
		if err != nil || actual.Status != assetbiz.HostInspectionDeliveryFailed || actual.NextAttemptAt != nil {
			t.Fatalf("exhausted=%+v %v", actual, err)
		}
	})
	t.Run("all completed batches enqueue atomically independently of schedule last batch", func(t *testing.T) {
		reset()
		schedule := &assetbiz.HostInspectionSchedule{Name: "schedule", CronExpr: "0 2 * * *", NotifyEnabled: true, NotifyStatusesJSON: `["success"]`}
		if err := db.Create(schedule).Error; err != nil {
			t.Fatal(err)
		}
		snapshot, _ := json.Marshal(map[string]any{"schedule": schedule, "notifyStatuses": `["success"]`, "channels": []map[string]any{{"id": 1, "name": "saved", "type": "webhook", "snapshot": "private"}}})
		for i := 0; i < 2; i++ {
			batch := &assetbiz.HostInspectionBatch{BatchNo: fmt.Sprintf("outbox-%d", i), ScheduleID: schedule.ID, OperatorID: 42, Status: assetbiz.HostInspectionStatusPending, NotificationSnapshotJSON: string(snapshot)}
			if err := db.Create(batch).Error; err != nil {
				t.Fatal(err)
			}
			item := &assetbiz.HostInspectionBatchItem{BatchID: batch.ID, HostID: 1, Status: assetbiz.HostInspectionStatusSuccess}
			if err := db.Create(item).Error; err != nil {
				t.Fatal(err)
			}
			for n := 0; n < 2; n++ {
				if _, err := repo.RefreshBatchStatus(ctx, batch.ID); err != nil {
					t.Fatal(err)
				}
			}
			if err := repo.UpdateScheduleRunResult(ctx, schedule.ID, batch.ID, now, nil, assetbiz.HostInspectionStatusPending, ""); err != nil {
				t.Fatal(err)
			}
			current, err := repo.GetScheduleByID(ctx, schedule.ID)
			if err != nil || current.LastStatus != assetbiz.HostInspectionStatusSuccess {
				t.Fatal("late scheduler write reverted completed status")
			}

		}
		var count int64
		db.Model(&assetbiz.HostInspectionDelivery{}).Count(&count)
		if count != 2 {
			t.Fatalf("deliveries=%d", count)
		}
		// Invalid snapshot makes the transaction fail: completion cannot commit while
		// silently losing the delivery intent.
		broken := &assetbiz.HostInspectionBatch{BatchNo: "broken", Status: assetbiz.HostInspectionStatusPending, NotificationSnapshotJSON: "not-json"}
		db.Create(broken)
		db.Create(&assetbiz.HostInspectionBatchItem{BatchID: broken.ID, HostID: 1, Status: assetbiz.HostInspectionStatusSuccess})
		if _, err := repo.RefreshBatchStatus(ctx, broken.ID); err == nil {
			t.Fatal("expected transaction failure")
		}
		db.First(broken, broken.ID)
		if broken.Status != assetbiz.HostInspectionStatusPending {
			t.Fatal("completion committed without outbox")
		}
	})
}
