package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func TestTrafficGovernanceCanonicalOverviewReadsVerifiedSnapshotWithoutKubernetes(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)
	database, mock, closeDatabase := newTrafficSnapshotMockDatabase(t)
	defer closeDatabase()
	state, payload, digest := trafficSnapshotFixture(t)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `k8s_traffic_governance_snapshots` WHERE cluster_id = ? ORDER BY observed_at DESC,id DESC,`k8s_traffic_governance_snapshots`.`id` LIMIT ?")).
		WithArgs(uint(20), 1).
		WillReturnRows(trafficSnapshotRows(payload, digest))

	resolver := &trafficSnapshotExecutorResolver{}
	handler := &AddonHandler{db: database, capabilityObserver: resolver}
	engine := gin.New()
	engine.GET("/clusters/:id/network/traffic-governance/overview", handler.GetTrafficGatewayWorkbenchOverview)
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/clusters/20/network/traffic-governance/overview", nil))

	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), state.ScanID) {
		t.Fatalf("response=%d %s", response.Code, response.Body.String())
	}
	if resolver.calls != 0 {
		t.Fatalf("GET unexpectedly resolved a Kubernetes executor %d times", resolver.calls)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestTrafficGovernanceSnapshotRejectsCorruptPayload(t *testing.T) {
	t.Parallel()
	_, payload, _ := trafficSnapshotFixture(t)
	_, err := decodeTrafficGovernanceSnapshot(trafficSnapshotRecord(payload, strings.Repeat("0", 64)), 20)
	if err == nil || !strings.Contains(err.Error(), "digest mismatch") {
		t.Fatalf("corrupt payload accepted: err=%v", err)
	}
}

func TestTrafficGovernanceSnapshotRejectsNonReadonlyPayload(t *testing.T) {
	t.Parallel()
	state, _, _ := trafficSnapshotFixture(t)
	state.Mode = "managed"
	payload, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(payload)
	_, err = decodeTrafficGovernanceSnapshot(trafficSnapshotRecord(string(payload), hex.EncodeToString(digest[:])), 20)
	if err == nil || !strings.Contains(err.Error(), "identity binding mismatch") {
		t.Fatalf("non-readonly payload accepted: err=%v", err)
	}
}

func TestTrafficGovernanceDiagnosticsReadsOneExactSnapshotAndValidatesFilters(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)
	database, mock, closeDatabase := newTrafficSnapshotMockDatabase(t)
	defer closeDatabase()
	state, payload, digest := trafficSnapshotFixture(t)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `k8s_traffic_governance_snapshots` WHERE cluster_id = ? AND scan_id = ? ORDER BY `k8s_traffic_governance_snapshots`.`id` LIMIT ?")).
		WithArgs(uint(20), state.ScanID, 1).
		WillReturnRows(trafficSnapshotRows(payload, digest))

	handler := &AddonHandler{db: database}
	engine := gin.New()
	engine.GET("/clusters/:id/network/traffic-governance/diagnostics", handler.GetTrafficGatewayWorkbenchDiagnostics)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodGet,
		"/clusters/20/network/traffic-governance/diagnostics?scanId="+state.ScanID+"&severity=high&page=1&pageSize=1",
		nil,
	)
	engine.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"scanId":"`+state.ScanID+`"`) ||
		!strings.Contains(response.Body.String(), `"ruleId":"TG-HIGH"`) || strings.Contains(response.Body.String(), `"ruleId":"TG-LOW"`) {
		t.Fatalf("response=%d %s", response.Code, response.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestTrafficGovernanceCanonicalQueriesRejectInvalidFiltersBeforeDatabaseRead(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)
	handler := &AddonHandler{}
	engine := gin.New()
	engine.GET("/clusters/:id/network/traffic-governance/diagnostics", handler.GetTrafficGatewayWorkbenchDiagnostics)
	engine.GET("/clusters/:id/network/traffic-governance/topology", handler.GetTrafficGatewayWorkbenchTopology)

	for _, path := range []string{
		"/clusters/20/network/traffic-governance/diagnostics?pageSize=201",
		"/clusters/20/network/traffic-governance/diagnostics?severity=future",
		"/clusters/20/network/traffic-governance/topology?kind=Secret&namespace=apps&name=credential",
		"/clusters/20/network/traffic-governance/topology?kind=Ingress&namespace=apps",
	} {
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "INVALID_QUERY_FILTER") {
			t.Fatalf("path=%s response=%d %s", path, response.Code, response.Body.String())
		}
	}
}

func TestTrafficGovernanceTopologyUsesRequestedSnapshotAndBoundedFocus(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)
	database, mock, closeDatabase := newTrafficSnapshotMockDatabase(t)
	defer closeDatabase()
	state, payload, digest := trafficSnapshotFixture(t)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `k8s_traffic_governance_snapshots` WHERE cluster_id = ? AND scan_id = ? ORDER BY `k8s_traffic_governance_snapshots`.`id` LIMIT ?")).
		WithArgs(uint(20), state.ScanID, 1).
		WillReturnRows(trafficSnapshotRows(payload, digest))

	resolver := &trafficSnapshotExecutorResolver{}
	handler := &AddonHandler{db: database, capabilityObserver: resolver}
	engine := gin.New()
	engine.GET("/clusters/:id/network/traffic-governance/topology", handler.GetTrafficGatewayWorkbenchTopology)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodGet,
		"/clusters/20/network/traffic-governance/topology?scanId="+state.ScanID+"&kind=ingress&namespace=apps&name=api",
		nil,
	)
	engine.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"scanId":"`+state.ScanID+`"`) ||
		!strings.Contains(response.Body.String(), `"root":{"kind":"Ingress","namespace":"apps","name":"api"}`) {
		t.Fatalf("response=%d %s", response.Code, response.Body.String())
	}
	if resolver.calls != 0 {
		t.Fatalf("topology GET unexpectedly resolved a Kubernetes executor %d times", resolver.calls)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestTrafficGovernanceScanFailsClosedWithoutIsolatedGate(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)
	handler := &AddonHandler{}
	engine := gin.New()
	engine.Use(func(c *gin.Context) { c.Set("user_id", uint(7)); c.Next() })
	engine.POST("/clusters/:id/network/traffic-governance/scans", handler.CreateTrafficGatewayWorkbenchScan)
	request := httptest.NewRequest(http.MethodPost, "/clusters/20/network/traffic-governance/scans", nil)
	request.Header.Set("Idempotency-Key", "traffic-scan-test-0001")
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), "MANAGED_WRITES_DISABLED") {
		t.Fatalf("response=%d %s", response.Code, response.Body.String())
	}
}

func TestTrafficGovernanceScanIdempotencyReturnsExistingSnapshotWithoutCollection(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)
	database, mock, closeDatabase := newTrafficSnapshotMockDatabase(t)
	defer closeDatabase()
	state, payload, digest := trafficSnapshotFixture(t)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `k8s_traffic_governance_snapshots` WHERE cluster_id = ? AND idempotency_key = ? ORDER BY `k8s_traffic_governance_snapshots`.`id` LIMIT ?")).
		WithArgs(uint(20), "traffic-scan-test-0001", 1).
		WillReturnRows(trafficSnapshotRows(payload, digest))
	resolver := &trafficSnapshotExecutorResolver{}
	handler := &AddonHandler{
		db: database, capabilityObserver: resolver,
		trafficGovernanceScanAccess: func(context.Context, uint, uint) error { return nil },
	}
	engine := gin.New()
	engine.Use(func(c *gin.Context) { c.Set("user_id", uint(7)); c.Next() })
	engine.POST("/clusters/:id/network/traffic-governance/scans", handler.CreateTrafficGatewayWorkbenchScan)
	request := httptest.NewRequest(http.MethodPost, "/clusters/20/network/traffic-governance/scans", nil)
	request.Header.Set("Idempotency-Key", "traffic-scan-test-0001")
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), state.ScanID) {
		t.Fatalf("response=%d %s", response.Code, response.Body.String())
	}
	if resolver.calls != 0 {
		t.Fatalf("idempotent replay unexpectedly collected Kubernetes state")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func trafficSnapshotFixture(t *testing.T) (*trafficGatewayState, string, string) {
	t.Helper()
	scanID := "tg-06F8Z7YQ1ST2A3BC4DE5FG6H7J"
	state := &trafficGatewayState{
		SchemaVersion: capability.SchemaVersion,
		ClusterID:     20, ScanID: scanID, SnapshotTime: "2026-09-05T05:00:00Z",
		Status: "Ready", Mode: trafficGatewayModeReadonly,
		LastScan:    trafficGatewayScan{ScanID: scanID, Status: "Completed"},
		RiskSummary: map[string]int{"High": 1, "Low": 1},
		Ingresses: []trafficGatewayIngress{{
			Namespace: "apps", Name: "api", Hosts: []string{"api.example.test"},
			Health: "Ready", RiskLevel: "Low",
		}},
		Diagnostics: []trafficGatewayDiagnostic{
			{ID: "diag-high", ScanID: scanID, RuleID: "TG-HIGH", Severity: "High", Category: "TLS", Title: "High risk", ActionState: "active"},
			{ID: "diag-low", ScanID: scanID, RuleID: "TG-LOW", Severity: "Low", Category: "Routing", Title: "Low risk", ActionState: "active"},
		},
	}
	payload, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(payload)
	return state, string(payload), hex.EncodeToString(digest[:])
}

func trafficSnapshotRecord(payload, digest string) k8smodel.TrafficGovernanceSnapshot {
	return k8smodel.TrafficGovernanceSnapshot{
		ID: 1, UID: "06F8Z7YQ1ST2A3BC4DE5FG6H7K", ClusterID: 20,
		ScanID: "tg-06F8Z7YQ1ST2A3BC4DE5FG6H7J", IdempotencyKey: "traffic-scan-test-0001",
		PayloadJSON: payload, PayloadSHA256: digest,
		ObservedAt: time.Date(2026, 9, 5, 5, 0, 0, 0, time.UTC), CreatedAt: time.Date(2026, 9, 5, 5, 0, 1, 0, time.UTC),
	}
}

func trafficSnapshotRows(payload, digest string) *sqlmock.Rows {
	record := trafficSnapshotRecord(payload, digest)
	return sqlmock.NewRows([]string{
		"id", "uid", "cluster_id", "scan_id", "idempotency_key", "payload_json", "payload_sha256", "observed_at", "created_at",
	}).AddRow(
		record.ID, record.UID, record.ClusterID, record.ScanID, record.IdempotencyKey,
		record.PayloadJSON, record.PayloadSHA256, record.ObservedAt, record.CreatedAt,
	)
}

func newTrafficSnapshotMockDatabase(t *testing.T) (*gorm.DB, sqlmock.Sqlmock, func()) {
	t.Helper()
	sqlDatabase, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatal(err)
	}
	database, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDatabase, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		_ = sqlDatabase.Close()
		t.Fatal(err)
	}
	return database, mock, func() { _ = sqlDatabase.Close() }
}

type trafficSnapshotExecutorResolver struct{ calls int }

func (resolver *trafficSnapshotExecutorResolver) ResolveCapabilityReadOnlyExecutor(context.Context, uint64) (service.CapabilityReadOnlyExecutor, error) {
	resolver.calls++
	return service.CapabilityReadOnlyExecutor{}, service.ErrCapabilityReadOnlyExecutorUnavailable
}
