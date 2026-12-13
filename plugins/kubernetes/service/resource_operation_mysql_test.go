package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Opt in only with a disposable MySQL 8 database. The database name is checked
// before connecting and again before DDL; no business database is accepted.
func resourceOperationMySQLDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("OPSHUB_RESOURCE_OPERATION_MYSQL_DSN")
	if dsn == "" {
		t.Skip("OPSHUB_RESOURCE_OPERATION_MYSQL_DSN not set")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil || cfg.DBName != "opshub_roadmap_test" {
		t.Fatal("refusing any database except disposable opshub_roadmap_test")
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.ClientFoundRows = true
	db, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("could not connect to disposable MySQL")
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	var database string
	if err := db.Raw("SELECT DATABASE()").Scan(&database).Error; err != nil || database != "opshub_roadmap_test" {
		t.Fatal("database identity check failed")
	}
	if err := MigrateResourceOperations(db); err != nil {
		t.Fatal(err)
	}
	for _, ddl := range []string{
		"CREATE TABLE IF NOT EXISTS sys_user (id BIGINT UNSIGNED PRIMARY KEY, status INT NOT NULL, deleted_at DATETIME NULL)",
		"CREATE TABLE IF NOT EXISTS sys_role (id BIGINT UNSIGNED PRIMARY KEY, code VARCHAR(50), status INT NOT NULL, deleted_at DATETIME NULL)",
		"CREATE TABLE IF NOT EXISTS sys_user_role (user_id BIGINT UNSIGNED, role_id BIGINT UNSIGNED, PRIMARY KEY(user_id,role_id))",
		"CREATE TABLE IF NOT EXISTS k8s_clusters (id BIGINT UNSIGNED PRIMARY KEY, is_deleted INT NOT NULL)",
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestResourceOperationMySQLConcurrencyRecoveryAndResolution(t *testing.T) {
	db := resourceOperationMySQLDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const actorID uint = 987654321
	const recoveryAdminID uint = 987654322
	const clusterID uint = 987654321
	for _, query := range []string{
		"INSERT INTO sys_user(id,status) VALUES (987654321,1),(987654322,1) ON DUPLICATE KEY UPDATE status=1,deleted_at=NULL",
		"INSERT INTO sys_role(id,code,status) VALUES (987654321,'admin',1) ON DUPLICATE KEY UPDATE code='admin',status=1,deleted_at=NULL",
		"INSERT IGNORE INTO sys_user_role(user_id,role_id) VALUES (987654321,987654321),(987654322,987654321)",
		"INSERT INTO k8s_clusters(id,is_deleted) VALUES (987654321,0) ON DUPLICATE KEY UPDATE is_deleted=0",
	} {
		if err := db.Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}
	prefix := uuid.NewString()
	var ids []string
	var batchIDs []string
	t.Cleanup(func() {
		if len(batchIDs) > 0 {
			_ = db.Where("batch_id IN ?", batchIDs).Delete(&model.ResourceOperationInspectionChild{}).Error
			_ = db.Where("id IN ?", batchIDs).Delete(&model.ResourceOperationInspectionBatch{}).Error
		}
		if len(ids) > 0 {
			_ = db.Where("operation_id IN ?", ids).Delete(&model.ResourceOperationEvent{}).Error
			_ = db.Where("operation_id IN ?", ids).Delete(&model.ResourceOperationLock{}).Error
			_ = db.Where("id IN ?", ids).Delete(&model.ResourceOperation{}).Error
		}
		_ = db.Exec("DELETE FROM sys_user_role WHERE user_id IN (987654321,987654322)").Error
		_ = db.Exec("DELETE FROM sys_user WHERE id IN (987654321,987654322)").Error
		_ = db.Exec("DELETE FROM sys_role WHERE id=987654321").Error
		_ = db.Exec("DELETE FROM k8s_clusters WHERE id=987654321").Error
	})
	a := NewResourceOperationService(db, nil)
	b := NewResourceOperationService(db.Session(&gorm.Session{NewDB: true}), nil)
	kind := "mysql." + prefix
	for _, s := range []*ResourceOperationService{a, b} {
		if err := s.Register(kind, ClusterGovernanceManage, operationTestExecutor{}); err != nil {
			t.Fatal(err)
		}
	}
	req := ResourceOperationRequest{ActorID: actorID, Kind: kind, IdempotencyKey: prefix, Target: model.ResourceRef{ClusterID: clusterID, APIGroup: "apps", Resource: "deployments", Namespace: "test", Name: prefix, UID: "original-uid"}}
	type submitted struct {
		op  *model.ResourceOperation
		err error
	}
	results := make(chan submitted, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, s := range []*ResourceOperationService{a, b} {
		wg.Add(1)
		go func(s *ResourceOperationService) {
			defer wg.Done()
			<-start
			op, err := s.Submit(ctx, req)
			results <- submitted{op, err}
		}(s)
	}
	close(start)
	wg.Wait()
	close(results)
	var operationID string
	for result := range results {
		if result.err != nil {
			t.Fatal("concurrent idempotent submit", result.err)
		}
		if operationID != "" && operationID != result.op.ID {
			t.Fatal("same request created two operations")
		}
		operationID = result.op.ID
	}
	ids = append(ids, operationID)
	changed := req
	changed.Payload = []byte(`{"different":true}`)
	if _, err := a.Submit(ctx, changed); !errors.Is(err, ErrResourceOperationConflict) {
		t.Fatalf("changed request did not conflict: %v", err)
	}
	competitor := req
	competitor.IdempotencyKey = prefix + "-another"
	competitor.Target.UID = "replacement-uid"
	if _, err := b.Submit(ctx, competitor); !errors.Is(err, ErrResourceOperationTargetBusy) {
		t.Fatalf("same logical target escaped lock: %v", err)
	}
	claims := make(chan submitted, 2)
	start = make(chan struct{})
	for _, s := range []*ResourceOperationService{a, b} {
		wg.Add(1)
		go func(s *ResourceOperationService) {
			defer wg.Done()
			<-start
			op, err := s.claim(ctx)
			claims <- submitted{op, err}
		}(s)
	}
	close(start)
	wg.Wait()
	close(claims)
	var claimed *model.ResourceOperation
	claimCount := 0
	for result := range claims {
		if result.err != nil {
			t.Fatal(result.err)
		}
		if result.op != nil {
			claimed = result.op
			claimCount++
		}
	}
	if claimCount != 1 || claimed.ID != operationID || claimed.WorkerToken == "" {
		t.Fatal("operation was not claimed exactly once")
	}
	if err := db.Model(&model.ResourceOperation{}).Where("id = ?", operationID).Update("lease_until", gorm.Expr("DATE_SUB(UTC_TIMESTAMP(3), INTERVAL 1 SECOND)")).Error; err != nil {
		t.Fatal(err)
	}
	if err := b.RecoverExpired(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.finish(ctx, claimed, []byte(`{"ok":true}`), nil, false); !errors.Is(err, ErrResourceOperationLeaseLost) {
		t.Fatalf("expired worker published outcome: %v", err)
	}
	stored, err := a.Get(ctx, actorID, operationID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != model.ResourceOperationNeedsAttention {
		t.Fatalf("expired operation was replayed/finished: %s", stored.Status)
	}
	if op, err := a.claim(ctx); err != nil || op != nil {
		t.Fatalf("uncertain operation was reclaimed: %+v %v", op, err)
	}
	events, err := a.Events(ctx, actorID, operationID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 {
		t.Fatalf("missing ordered events: %+v", events)
	}
	for i, event := range events {
		if event.Sequence != uint64(i+1) {
			t.Fatal("event sequence is not contiguous")
		}
	}
	if _, err := b.Submit(ctx, competitor); !errors.Is(err, ErrResourceOperationTargetBusy) {
		t.Fatal("recovery released uncertain target", err)
	}
	// Another active platform admin can recover a disabled actor's operation.
	if err := db.Exec("UPDATE sys_user SET status=0 WHERE id=?", actorID).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := a.Get(ctx, actorID, operationID); !errors.Is(err, ErrClusterAccessDenied) {
		t.Fatal("disabled actor retained access", err)
	}
	resolved, err := b.Resolve(ctx, recoveryAdminID, operationID, ResourceOperationResolutionRequest{Acknowledgement: "I_VERIFIED_EXTERNAL_STATE", ExecutionStopped: true, ExpectedTargetUID: "original-uid", ObservedUID: "replacement-uid", ObservedResourceVersion: "456"})
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Status != model.ResourceOperationNeedsAttention || resolved.ResolvedAt == nil || resolved.ResolvedBy != recoveryAdminID {
		t.Fatal("resolution rewrote uncertainty as success")
	}
	var held int64
	if err := db.Model(&model.ResourceOperationLock{}).Where("operation_id = ?", operationID).Count(&held).Error; err != nil || held != 0 {
		t.Fatal("manual resolution did not release reservation", err)
	}
	var audit model.ResourceOperationEvent
	if err := db.Where("operation_id = ? AND sequence = ?", operationID, 4).First(&audit).Error; err != nil || audit.Type != "resolved" || !strings.Contains(audit.Message, "人工") {
		t.Fatal("manual resolution lacks ordered audit event", err)
	}
	competitor.ActorID = recoveryAdminID
	next, err := b.Submit(ctx, competitor)
	if err != nil {
		t.Fatal("verified target remained stuck", err)
	}
	ids = append(ids, next.ID)
	// A completed HTTP submission is not the worker lifetime. Recreate a service
	// and execute the saved request, then read its persisted terminal result.
	claimedNext, err := a.claim(ctx)
	if err != nil || claimedNext == nil || claimedNext.ID != next.ID {
		t.Fatal("durable pending task was not claimable", err)
	}
	a.execute(ctx, claimedNext)
	completed, err := b.Get(ctx, recoveryAdminID, next.ID)
	if err != nil {
		t.Fatal(err)
	}
	if completed.Status != model.ResourceOperationSucceeded || string(completed.Result) != "{\"ok\": true}" && string(completed.Result) != "{\"ok\":true}" {
		t.Fatalf("background terminal result not persisted: %+v", completed)
	}
	competitor.IdempotencyKey = prefix + "-cancel-pending"
	pending, err := b.Submit(ctx, competitor)
	if err != nil {
		t.Fatal(err)
	}
	ids = append(ids, pending.ID)
	cancelled, err := a.Cancel(ctx, recoveryAdminID, pending.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != model.ResourceOperationCancelled || !cancelled.CancelRequested {
		t.Fatal("pending cancellation did not persist")
	}
	competitor.IdempotencyKey = prefix + "-cancel-running"
	running, err := a.Submit(ctx, competitor)
	if err != nil {
		t.Fatal(err)
	}
	ids = append(ids, running.ID)
	claimedRunning, err := b.claim(ctx)
	if err != nil || claimedRunning == nil {
		t.Fatal(err)
	}
	requested, err := a.Cancel(ctx, recoveryAdminID, running.ID)
	if err != nil {
		t.Fatal(err)
	}
	if requested.Status != model.ResourceOperationRunning || !requested.CancelRequested {
		t.Fatal("running cancellation falsely claimed rollback or terminal result")
	}
	if err := b.heartbeat(ctx, claimedRunning); !errors.Is(err, ErrResourceOperationCancelled) {
		t.Fatal("running worker ignored cancellation", err)
	}
	b.execute(ctx, claimedRunning)
	stopped, err := a.Get(ctx, recoveryAdminID, running.ID)
	if err != nil || stopped.Status != model.ResourceOperationCancelled {
		t.Fatal("pre-execution cancellation left target uncertain", err)
	}
	// Multicluster submission is atomic and preserves the inaccessible child.
	inspections := NewInspectionService(db, nil)
	if err := RegisterInspectionOperationExecutor(a, inspections); err != nil {
		t.Fatal(err)
	}
	batchReq := InspectionBatchRequest{ClusterIDs: []uint64{uint64(clusterID), uint64(clusterID + 1)}, IdempotencyKey: prefix + "-batch"}
	batch, err := inspections.StartInspectionBatch(ctx, a, recoveryAdminID, batchReq)
	if err != nil {
		t.Fatal(err)
	}
	batchIDs = append(batchIDs, batch.ID)
	if len(batch.Children) != 2 || batch.Children[0].OperationID == "" || batch.Children[1].Status != model.ResourceOperationFailed || batch.Children[1].OperationID != "" {
		t.Fatalf("batch omitted or accepted denied target: %+v", batch)
	}
	ids = append(ids, batch.Children[0].OperationID)
	retried, err := inspections.StartInspectionBatch(ctx, a, recoveryAdminID, batchReq)
	if err != nil || retried.ID != batch.ID {
		t.Fatal("batch retry duplicated submission", err)
	}
	batchReq.ClusterIDs = []uint64{uint64(clusterID)}
	if _, err := inspections.StartInspectionBatch(ctx, a, recoveryAdminID, batchReq); !errors.Is(err, ErrResourceOperationConflict) {
		t.Fatal("changed batch key did not conflict", err)
	}
	if err := db.Model(&model.ResourceOperation{}).Where("id = ?", batch.Children[0].OperationID).Update("status", model.ResourceOperationSucceeded).Error; err != nil {
		t.Fatal(err)
	}
	partial, err := inspections.GetInspectionBatch(ctx, a, recoveryAdminID, batch.ID)
	if err != nil || partial.Status != "PartialFailed" || len(partial.Children) != 2 {
		t.Fatal("mixed batch reported success or lost denied child", err)
	}
}
