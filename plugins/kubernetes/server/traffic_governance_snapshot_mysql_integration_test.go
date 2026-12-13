//go:build mysqlintegration

package server

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestMySQLIntegrationTrafficGovernanceSnapshotPersistenceIsIdempotentAndRejectsTamper(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("OPSHUB_CAPABILITY_MYSQL_DSN"))
	if dsn == "" {
		t.Skip("OPSHUB_CAPABILITY_MYSQL_DSN is not configured")
	}
	parsed, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse isolated MySQL DSN: %v", err)
	}
	databaseName := strings.ToLower(strings.TrimSpace(parsed.DBName))
	if !strings.HasSuffix(databaseName, "_ci") && !strings.HasSuffix(databaseName, "_test") {
		t.Fatalf("refuse traffic snapshot test outside an isolated *_ci/*_test database: %q", parsed.DBName)
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open isolated MySQL: %v", err)
	}
	if err := prepareTrafficSnapshotMySQLSchema(db); err != nil {
		t.Fatalf("prepare M13 traffic snapshot schema: %v", err)
	}

	clusterID := uint64(time.Now().UTC().UnixNano())
	if err := db.Exec(`INSERT INTO k8s_clusters (id) VALUES (?)`, clusterID).Error; err != nil {
		t.Fatalf("create traffic snapshot cluster fixture: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Where("cluster_id = ?", clusterID).Delete(&k8smodel.TrafficGovernanceSnapshot{}).Error
		_ = db.Exec(`DELETE FROM k8s_clusters WHERE id = ?`, clusterID).Error
	})

	scanUID, err := capability.NewUID()
	if err != nil {
		t.Fatalf("create traffic snapshot scan UID: %v", err)
	}
	scanID := "tg-" + scanUID
	now := time.Now().UTC().Truncate(time.Millisecond)
	state := &trafficGatewayState{
		SchemaVersion: capability.SchemaVersion,
		ClusterID:     clusterID, ScanID: scanID, SnapshotTime: now.Format(time.RFC3339),
		Status: "Ready", Mode: trafficGatewayModeReadonly,
		LastScan:    trafficGatewayScan{ScanID: scanID, Status: "Completed"},
		RiskSummary: map[string]int{},
	}
	handler := &AddonHandler{db: db}
	idempotencyKey := "m13-idempotency-" + strings.ToLower(scanUID)
	createdState, created, err := handler.persistTrafficGovernanceSnapshot(t.Context(), uint(clusterID), idempotencyKey, state)
	if err != nil || !created || createdState.ScanID != scanID {
		t.Fatalf("persist first traffic snapshot: created=%v state=%#v err=%v", created, createdState, err)
	}
	replayedState, replayCreated, err := handler.persistTrafficGovernanceSnapshot(t.Context(), uint(clusterID), idempotencyKey, state)
	if err != nil || replayCreated || replayedState.ScanID != scanID {
		t.Fatalf("idempotent traffic snapshot replay: created=%v state=%#v err=%v", replayCreated, replayedState, err)
	}
	var rowCount int64
	if err := db.Model(&k8smodel.TrafficGovernanceSnapshot{}).
		Where("cluster_id = ?", clusterID).Count(&rowCount).Error; err != nil {
		t.Fatalf("count traffic snapshot rows: %v", err)
	}
	if rowCount != 1 {
		t.Fatalf("idempotent replay created %d rows, want 1", rowCount)
	}

	var stored k8smodel.TrafficGovernanceSnapshot
	if err := db.Where("cluster_id = ? AND idempotency_key = ?", clusterID, idempotencyKey).First(&stored).Error; err != nil {
		t.Fatalf("load persisted traffic snapshot fixture: %v", err)
	}
	if err := db.Exec(`UPDATE k8s_traffic_governance_snapshots
		SET payload_json = JSON_SET(payload_json, '$.status', 'Tampered')
		WHERE id = ?`, stored.ID).Error; err != nil {
		t.Fatalf("tamper traffic snapshot payload fixture: %v", err)
	}
	if _, err := handler.loadTrafficGovernanceSnapshotByIdempotency(t.Context(), uint(clusterID), idempotencyKey); !errors.Is(err, errTrafficGovernanceSnapshotInvalid) {
		t.Fatalf("tampered payload error=%v, want fail-closed invalid snapshot", err)
	}
	if err := db.Model(&k8smodel.TrafficGovernanceSnapshot{}).Where("id = ?", stored.ID).
		Updates(map[string]any{"payload_json": stored.PayloadJSON, "payload_sha256": strings.Repeat("0", 64)}).Error; err != nil {
		t.Fatalf("tamper traffic snapshot digest fixture: %v", err)
	}
	if _, err := handler.loadTrafficGovernanceSnapshot(t.Context(), uint(clusterID), scanID); !errors.Is(err, errTrafficGovernanceSnapshotInvalid) {
		t.Fatalf("tampered digest error=%v, want fail-closed invalid snapshot", err)
	}
}

func prepareTrafficSnapshotMySQLSchema(db *gorm.DB) error {
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS k8s_clusters (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		PRIMARY KEY (id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`).Error; err != nil {
		return err
	}
	if db.Migrator().HasTable(&k8smodel.TrafficGovernanceSnapshot{}) {
		return nil
	}
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		return errors.New("cannot locate M13 integration test source")
	}
	contents, err := os.ReadFile(filepath.Join(filepath.Dir(currentFile), "..", "migrations", "20260905_13_create_traffic_governance_snapshots.sql"))
	if err != nil {
		return err
	}
	return db.Exec(string(contents)).Error
}
