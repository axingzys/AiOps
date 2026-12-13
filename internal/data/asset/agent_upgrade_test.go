package asset

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Use a disposable database, e.g. a separate mysql:8.0 container. Never use an
// application database: this suite creates and removes its own tables.
func TestAgentUpgradeRepository(t *testing.T) {
	dsn := os.Getenv("OPSHUB_AGENT_UPGRADE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPSHUB_AGENT_UPGRADE_TEST_DSN is not set")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil || cfg.DBName != "agent_upgrade_test" {
		t.Fatal("requires the disposable agent_upgrade_test database")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.Exec("CREATE TABLE IF NOT EXISTS hosts (id BIGINT UNSIGNED PRIMARY KEY, deleted_at DATETIME(3) NULL)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&assetbiz.AgentUpgradeBatch{}, &assetbiz.AgentUpgradeItem{}, &assetbiz.AgentOperationLock{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	reset := func() {
		for _, table := range []string{"asset_agent_operation_locks", "asset_agent_upgrade_items", "asset_agent_upgrade_batches", "hosts"} {
			if err := db.Exec("DELETE FROM " + table).Error; err != nil {
				t.Fatal(err)
			}
		}
		for id := 1; id <= 16; id++ {
			if err := db.Exec("INSERT INTO hosts (id) VALUES (?)", id).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	makeBatch := func(key string, ids ...uint) (*assetbiz.AgentUpgradeBatch, []*assetbiz.AgentUpgradeItem) {
		items := make([]*assetbiz.AgentUpgradeItem, 0, len(ids))
		for _, id := range ids {
			items = append(items, &assetbiz.AgentUpgradeItem{HostID: id, HostName: fmt.Sprint(id), Owner: uuid.NewString(), Status: assetbiz.AgentUpgradePending, Stage: "queued"})
		}
		return &assetbiz.AgentUpgradeBatch{OperatorID: 7, RequestID: key, RequestHash: "same-payload", CurrentVersion: assetbiz.AgentCurrentVersion(), BaseURL: "http://example.test"}, items
	}
	count := func(model any) int64 {
		var n int64
		if err := db.Model(model).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}

	t.Run("concurrent retries share durable IDs and reserve every queued host", func(t *testing.T) {
		reset()
		var wg sync.WaitGroup
		ids := make(chan uint, 8)
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				batch, items := makeBatch("retry", 1, 2)
				got, err := NewAgentUpgradeRepo(db).CreateBatch(ctx, batch, items)
				if err != nil {
					t.Error(err)
					return
				}
				ids <- got.ID
			}()
		}
		wg.Wait()
		close(ids)
		var first uint
		for id := range ids {
			if first == 0 {
				first = id
			}
			if first != id {
				t.Fatalf("retry created different batch IDs: %d != %d", first, id)
			}
		}
		if count(&assetbiz.AgentUpgradeBatch{}) != 1 || count(&assetbiz.AgentUpgradeItem{}) != 2 || count(&assetbiz.AgentOperationLock{}) != 2 {
			t.Fatal("retry duplicated persisted work")
		}
		repo := NewAgentUpgradeRepo(db)
		if err := repo.AcquireHost(ctx, 2, "manual-reinstall", time.Now().Add(time.Minute)); !errors.Is(err, assetbiz.ErrAgentOperationBusy) {
			t.Fatalf("queued host was not reserved: %v", err)
		}
		other, items := makeBatch("other-tab", 1, 2)
		other, err = repo.CreateBatch(ctx, other, items)
		if err != nil {
			t.Fatal(err)
		}
		_, saved, err := repo.GetBatch(ctx, other.ID, 7)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range saved {
			if item.Status != assetbiz.AgentUpgradeSkipped || !strings.Contains(item.Message, "排队") {
				t.Fatalf("duplicate not recorded as skipped: %+v", item)
			}
		}
		conflict, items := makeBatch("retry", 3)
		conflict.RequestHash = "different"
		if _, err := repo.CreateBatch(ctx, conflict, items); !errors.Is(err, assetbiz.ErrAgentUpgradeRequestConflict) {
			t.Fatalf("request ID reuse was accepted: %v", err)
		}
		if _, _, err := repo.GetBatch(ctx, first, 8); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("another operator could read batch: %v", err)
		}
	})

	t.Run("different submissions serialize host reservation across processes", func(t *testing.T) {
		reset()
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				batch, items := makeBatch(fmt.Sprint(i), 1, 2, 3)
				if _, err := NewAgentUpgradeRepo(db).CreateBatch(ctx, batch, items); err != nil {
					t.Error(err)
				}
			}(i)
		}
		wg.Wait()
		var pending, skipped int64
		db.Model(&assetbiz.AgentUpgradeItem{}).Where("status = ?", assetbiz.AgentUpgradePending).Count(&pending)
		db.Model(&assetbiz.AgentUpgradeItem{}).Where("status = ?", assetbiz.AgentUpgradeSkipped).Count(&skipped)
		if pending != 3 || skipped != 21 || count(&assetbiz.AgentOperationLock{}) != 3 {
			t.Fatalf("pending=%d skipped=%d", pending, skipped)
		}
	})

	t.Run("new workers resume pending work and claim it only once", func(t *testing.T) {
		reset()
		batch, items := makeBatch("resume", 1, 2, 3, 4, 5, 6, 7, 8)
		if _, err := NewAgentUpgradeRepo(db).CreateBatch(ctx, batch, items); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		claimed := make(chan *assetbiz.AgentUpgradeItem, 8)
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				repo := NewAgentUpgradeRepo(db)
				for {
					_, item, err := repo.ClaimNext(ctx)
					if err != nil {
						t.Error(err)
						return
					}
					if item == nil {
						return
					}
					claimed <- item
				}
			}()
		}
		wg.Wait()
		close(claimed)
		seen := map[uint]bool{}
		for item := range claimed {
			if seen[item.ID] {
				t.Fatalf("item %d claimed twice", item.ID)
			}
			seen[item.ID] = true
			item.Status, item.Stage, item.Message = assetbiz.AgentUpgradeSuccess, "completed", "done"
			now := time.Now()
			item.FinishedAt = &now
			if err := NewAgentUpgradeRepo(db).UpdateItem(ctx, item); err != nil {
				t.Fatal(err)
			}
		}
		if len(seen) != 8 || count(&assetbiz.AgentOperationLock{}) != 0 {
			t.Fatal("work missing or locks retained after completion")
		}
	})

	t.Run("interrupted tasks fail without replaying destructive operations", func(t *testing.T) {
		reset()
		repo := NewAgentUpgradeRepo(db)
		batch, items := makeBatch("interrupted", 1, 2)
		if _, err := repo.CreateBatch(ctx, batch, items); err != nil {
			t.Fatal(err)
		}
		_, item, err := repo.ClaimNext(ctx)
		if err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-20 * time.Minute)
		if err := db.Model(item).Update("started_at", old).Error; err != nil {
			t.Fatal(err)
		}
		if err := repo.RecoverInterrupted(ctx, time.Now().Add(-assetbiz.AgentOperationLeaseDuration)); err != nil {
			t.Fatal(err)
		}
		_, saved, _ := repo.GetBatch(ctx, batch.ID, 7)
		if saved[0].Status != assetbiz.AgentUpgradeFailed || saved[1].Status != assetbiz.AgentUpgradePending {
			t.Fatalf("bad recovery: %+v", saved)
		}
		if err := repo.AcquireHost(ctx, item.HostID, "new-operation", time.Now().Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		item.Status = assetbiz.AgentUpgradeSuccess
		if err := repo.UpdateItem(ctx, item); err == nil {
			t.Fatal("stale worker overwrote recovered terminal result")
		}
		if err := repo.ReleaseHost(ctx, item.HostID, item.Owner); err != nil {
			t.Fatal(err)
		}
		if err := repo.AcquireHost(ctx, item.HostID, "third-operation", time.Now().Add(time.Minute)); !errors.Is(err, assetbiz.ErrAgentOperationBusy) {
			t.Fatal("stale owner released someone else's lock")
		}
	})

	t.Run("failed submission rolls back its host reservations", func(t *testing.T) {
		reset()
		batch, items := makeBatch("rollback", 1)
		items[0].Stage = strings.Repeat("x", 1000)
		if _, err := NewAgentUpgradeRepo(db).CreateBatch(ctx, batch, items); err == nil {
			t.Fatal("expected database constraint failure")
		}
		if count(&assetbiz.AgentUpgradeBatch{}) != 0 || count(&assetbiz.AgentUpgradeItem{}) != 0 || count(&assetbiz.AgentOperationLock{}) != 0 {
			t.Fatal("failed transaction left partial work")
		}
	})

	t.Run("deleted hosts keep a durable skipped result", func(t *testing.T) {
		reset()
		batch, items := makeBatch("deleted-host", 1, 999)
		repo := NewAgentUpgradeRepo(db)
		batch, err := repo.CreateBatch(ctx, batch, items)
		if err != nil {
			t.Fatal(err)
		}
		_, saved, err := repo.GetBatch(ctx, batch.ID, 7)
		if err != nil {
			t.Fatal(err)
		}
		if len(saved) != 2 || saved[1].Status != assetbiz.AgentUpgradeSkipped || saved[1].Message != "主机不存在" {
			t.Fatalf("deleted host result: %+v", saved)
		}
	})
}
