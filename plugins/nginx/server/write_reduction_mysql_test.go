package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	auditbiz "github.com/ydcloud-dy/opshub/internal/biz/audit"
	"github.com/ydcloud-dy/opshub/pkg/middleware"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"gorm.io/gorm"
)

func TestMySQLEmptyPollKeepsCheckpointAndFailuresWithoutSuccessBatches(t *testing.T) {
	db := retentionTestDB(t)
	models := []any{&model.NginxSource{}, &model.NginxCollectCheckpoint{}, &model.NginxSourceHealth{}}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	defer db.Migrator().DropTable(models...)
	src := model.NginxSource{Name: "source", Type: "host", Status: 1}
	if err := db.Create(&src).Error; err != nil {
		t.Fatal(err)
	}
	checkpoint := &model.NginxCollectCheckpoint{SourceID: src.ID, FilePath: "/access.log", FileInode: 1, LastOffset: 10, FileSize: 100}
	if err := db.Create(checkpoint).Error; err != nil {
		t.Fatal(err)
	}
	h := &Handler{db: db}
	for i := 0; i < 3; i++ {
		if err := h.recordNoopCollect(src.ID, checkpoint, 100, 20+int64(i), 1); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		trigger       string
		rows          int
		warning, kept bool
	}{
		{collectTriggerAuto, 0, false, false}, {collectTriggerAuto, 1, false, true}, {collectTriggerAuto, 0, true, true}, {collectTriggerManual, 0, false, true},
	} {
		batch := &model.NginxCollectBatch{SourceID: src.ID, TriggerType: tc.trigger, Status: collectBatchStatusSuccess, StartedAt: time.Now()}
		if err := db.Transaction(func(tx *gorm.DB) error { return persistCollectBatch(tx, batch, tc.rows, tc.warning) }); err != nil {
			t.Fatal(err)
		}
		if (batch.ID > 0) != tc.kept {
			t.Fatalf("batch persistence incorrect: %+v", tc)
		}
	}
	var n int64
	db.Model(&model.NginxCollectBatch{}).Count(&n)
	if n != 3 {
		t.Fatalf("empty automatic polls appended history: %d", n)
	}
	var saved model.NginxCollectCheckpoint
	db.First(&saved, checkpoint.ID)
	if saved.LastOffset != 22 {
		t.Fatal("empty poll lost offset")
	}
	var health model.NginxSourceHealth
	db.Where("source_id=?", src.ID).First(&health)
	if health.Status != sourceHealthHealthy || health.LastCollectAt == nil {
		t.Fatal("empty poll did not refresh health")
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		batch := &model.NginxCollectBatch{SourceID: src.ID, TriggerType: collectTriggerAuto, Status: collectBatchStatusSuccess, StartedAt: time.Now()}
		if err := persistCollectBatch(tx, batch, 1, false); err != nil {
			return err
		}
		if err := tx.Model(&saved).Update("last_offset", 90).Error; err != nil {
			return err
		}
		return errors.New("simulated persistence failure")
	}); err == nil {
		t.Fatal("transaction unexpectedly succeeded")
	}
	db.First(&saved, checkpoint.ID)
	db.Model(&model.NginxCollectBatch{}).Count(&n)
	if n != 3 || saved.LastOffset != 22 {
		t.Fatal("failed batch advanced checkpoint or retained partial history")
	}
}

func TestMySQLMachineErrorAggregationPreservesResponsesAndRecovery(t *testing.T) {
	db := retentionTestDB(t)
	if err := db.AutoMigrate(&auditbiz.SysOperationLog{}); err != nil {
		t.Fatal(err)
	}
	defer db.Migrator().DropTable(&auditbiz.SysOperationLog{})
	r := gin.New()
	r.Use(middleware.AuditLogOperation(db))
	var healthy atomic.Bool
	var called atomic.Int64
	r.POST("/api/v1/public/agents/report", func(c *gin.Context) {
		called.Add(1)
		if !healthy.Load() {
			response.ErrorCode(c, 401, "Agent 身份无效")
			return
		}
		response.Success(c, gin.H{"accepted": true})
	})
	request := func(token string, want string) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/v1/public/agents/report", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("response changed: %d %s", w.Code, w.Body.String())
		}
	}
	for i := 0; i < 8; i++ {
		request("identity-a", `"code":401`)
	}
	request("identity-b", `"code":401`)
	healthy.Store(true)
	request("identity-a", `"accepted":true`)
	deadline := time.Now().Add(3 * time.Second)
	var logs []auditbiz.SysOperationLog
	for {
		db.Order("id").Find(&logs)
		if len(logs) >= 3 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if called.Load() != 10 || len(logs) != 3 {
		t.Fatalf("handler calls=%d audit rows=%d, want 10 / 3", called.Load(), len(logs))
	}
	critical, recovered := 0, 0
	for _, log := range logs {
		if log.RetentionClass == "critical" {
			critical++
		}
		if log.Action == "report_recovered" {
			recovered++
			if !strings.Contains(log.Description, "7 次") {
				t.Fatal("recovery omitted suppressed count")
			}
		}
	}
	if critical != 2 || recovered != 1 {
		t.Fatal("different identities or recovery audit lost")
	}
}
