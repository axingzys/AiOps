package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

const tracingHTTPTestID = "863ac2e631d154f8928f12fafca6076f"
const tracingHTTPTestBody = `{"batches":[{"resource":{"attributes":[{"key":"k8s.namespace.name","value":{"stringValue":"apps"}},{"key":"service.name","value":{"stringValue":"orders"}}]},"scopeSpans":[{"spans":[{"traceId":"863ac2e631d154f8928f12fafca6076f","spanId":"1111111111111111","name":"GET /orders","startTimeUnixNano":"1770000000000000001","endTimeUnixNano":"1770000000000000031"}]}]}]}`

func tracingHTTPConnection() tracingConnection {
	return tracingConnection{Namespace: "obs", ServiceName: "tempo", Port: 3200, DataScope: service.TraceDataScope{Mode: "dedicated"}}
}

func tracingReadonlyFixture(t *testing.T, serve http.HandlerFunc, additional ...service.TempoReadOnlyService) (*AddonHandler, *atomic.Int32) {
	t.Helper()
	calls := &atomic.Int32{}
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer tracing-test-reader" {
			t.Error("request did not use the dedicated readonly identity")
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/namespaces/kube-system" {
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"kube-system","uid":"cluster-a"}}`)
			return
		}
		serve(w, r)
	}))
	t.Cleanup(upstream.Close)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: upstream.Certificate().Raw})
	hash := sha256.Sum256(ca)
	dir := t.TempDir()
	kubeconfig := filepath.Join(dir, "reader.yaml")
	raw := clientcmdapi.Config{CurrentContext: "readonly", Contexts: map[string]*clientcmdapi.Context{"readonly": {Cluster: "target", AuthInfo: "reader"}}, Clusters: map[string]*clientcmdapi.Cluster{"target": {Server: upstream.URL, CertificateAuthorityData: ca}}, AuthInfos: map[string]*clientcmdapi.AuthInfo{"reader": {Token: "tracing-test-reader"}}}
	if err := clientcmd.WriteToFile(raw, kubeconfig); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(kubeconfig, 0600); err != nil {
		t.Fatal(err)
	}
	targets := append([]service.TempoReadOnlyService{{Namespace: "obs", Name: "tempo", Port: "3200"}}, additional...)
	registry, _ := json.Marshal(map[string]any{"schemaVersion": "capability-readonly-executors/v1", "executors": []any{map[string]any{"clusterId": 20, "clusterUid": "cluster-a", "executorRef": "tracing-reader", "credentialVersion": "v1", "kubeconfigPath": kubeconfig, "context": "readonly", "apiServer": upstream.URL, "caSha256": hex.EncodeToString(hash[:]), "tempoServices": targets}}})
	path := filepath.Join(dir, "executors.json")
	if err := os.WriteFile(path, registry, 0600); err != nil {
		t.Fatal(err)
	}
	return &AddonHandler{capabilityObserver: service.NewConfiguredCapabilityReadOnlyExecutorResolver(path)}, calls
}

func TestTracingAPMSignalUsesDeclaredSourceScope(t *testing.T) {
	h, _ := tracingReadonlyFixture(t, func(http.ResponseWriter, *http.Request) {
		t.Fatal("target selection should not fetch a trace")
	}, service.TempoReadOnlyService{
		Namespace: "obs", Name: "signal-tempo", Port: "3200", APMSignals: true,
		APMSignalsDataScope: &service.TraceDataScope{Mode: "dedicated"},
	})
	configured := tracingHTTPConnection()
	configured.DataScope = service.TraceDataScope{Mode: "shared", ClusterAttribute: "k8s.cluster.uid", ClusterValue: "cluster-a"}
	alternate, err := h.apmTraceConnection(context.Background(), 20, &configured, "browser")
	if err != nil || alternate.ServiceName != "signal-tempo" || alternate.DataScope.Mode != "dedicated" {
		t.Fatalf("declared signal source was ignored: %+v %v", alternate, err)
	}
	primary, err := h.apmTraceConnection(context.Background(), 20, &configured, "")
	if err != nil || primary.ServiceName != "tempo" || primary.DataScope.Mode != "shared" {
		t.Fatalf("normal source binding changed: %+v %v", primary, err)
	}
}

func expectTracingConnection(mock sqlmock.Sqlmock, connection *tracingConnection, generation uint64) {
	config, _ := json.Marshal(map[string]any{"tracingWorkbench": connection})
	status := "Bound"
	if connection == nil {
		status = "Unbound"
	}
	mock.ExpectQuery("SELECT \\* FROM `k8s_integration_bindings` WHERE cluster_id = \\? AND integration_key = \\? LIMIT \\?").WithArgs(uint(20), "tempo", 1).WillReturnRows(sqlmock.NewRows([]string{"id", "uid", "cluster_id", "integration_key", "config_json", "binding_status", "generation"}).AddRow(9, "01JTESTTRACING00000000000000", 20, "tempo", string(config), status, generation))
}

func TestTracingTraceHandlerReturnsExactDataAndSafeContext(t *testing.T) {
	h, _ := tracingReadonlyFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/api/traces/"+tracingHTTPTestID) || r.URL.Query().Get("start") != "1770000000" || r.Header.Get("Accept") != "application/json" {
			t.Errorf("unexpected query %s", r.URL)
		}
		fmt.Fprint(w, tracingHTTPTestBody)
	})
	db, mock, closeDB := newLoggingHistoryMockDatabase(t)
	defer closeDB()
	h.db = db
	connection := tracingHTTPConnection()
	expectTracingConnection(mock, &connection, 3)
	expectTracingConnection(mock, &connection, 3)
	c, w := loggingScopedRequest("GET", "/?start=2026-02-02T02:40:00Z&end=2026-02-02T02:41:00Z&namespace=apps", "", &loggingAccessScope{Namespaces: []string{"apps"}})
	c.Params = append(c.Params, gin.Param{Key: "traceId", Value: tracingHTTPTestID})
	h.GetTracingTrace(c)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"durationNs":"30"`) || !strings.Contains(w.Body.String(), `"logsContext":{"namespace":"apps"`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestTracingTraceDetailReadsBeyondPreviousTwentySecondBudget(t *testing.T) {
	for _, kind := range []string{"kubernetes", "external"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			body := tracingHTTPTestBody
			if kind == "external" {
				body = tracingExternalHTTPBody()
			}
			serve := func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/api/traces/"+tracingHTTPTestID) {
					t.Errorf("unexpected historical trace request: %s", r.URL.Path)
					return
				}
				select {
				case <-time.After(21 * time.Second):
					fmt.Fprint(w, body)
				case <-r.Context().Done():
				}
			}
			var h *AddonHandler
			connection := tracingHTTPConnection()
			if kind == "external" {
				h, _, _, _ = tracingExternalHTTPFixture(t, serve)
				connection = tracingExternalHTTPConnection()
			} else {
				h, _ = tracingReadonlyFixture(t, serve)
			}
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			h.db = db
			expectTracingConnection(mock, &connection, 3)
			expectTracingConnection(mock, &connection, 3)
			c, w := loggingScopedRequest("GET", "/?start=2026-02-02T02:40:00Z&end=2026-02-02T02:41:00Z&namespace=apps", "", &loggingAccessScope{Namespaces: []string{"apps"}})
			c.Params = append(c.Params, gin.Param{Key: "traceId", Value: tracingHTTPTestID})
			h.GetTracingTrace(c)
			if w.Code != 200 || !strings.Contains(w.Body.String(), `"spanCount":1`) {
				t.Fatalf("historical detail timed out: status=%d body=%s", w.Code, w.Body)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTracingTraceDetailStillStopsWhenCallerCancels(t *testing.T) {
	started := make(chan struct{})
	h, _ := tracingReadonlyFixture(t, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	})
	db, mock, closeDB := newLoggingHistoryMockDatabase(t)
	defer closeDB()
	h.db = db
	connection := tracingHTTPConnection()
	expectTracingConnection(mock, &connection, 3)
	c, w := loggingScopedRequest("GET", "/?start=2026-02-02T02:40:00Z&end=2026-02-02T02:41:00Z&namespace=apps", "", &loggingAccessScope{Namespaces: []string{"apps"}})
	c.Params = append(c.Params, gin.Param{Key: "traceId", Value: tracingHTTPTestID})
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	c.Request = c.Request.WithContext(ctx)
	go func() {
		select {
		case <-started:
			cancel()
		case <-ctx.Done():
		}
	}()
	h.GetTracingTrace(c)
	if w.Code != 499 || !strings.Contains(w.Body.String(), "TRACING_QUERY_CANCELED") {
		t.Fatalf("caller cancellation was lost: status=%d body=%s", w.Code, w.Body)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestTracingQueryDistinguishesMissingTraceFromMissingService(t *testing.T) {
	for _, missingService := range []bool{false, true} {
		t.Run(fmt.Sprint(missingService), func(t *testing.T) {
			h, _ := tracingReadonlyFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if missingService || strings.Contains(r.URL.Path, "/api/traces/") {
					if !missingService {
						w.Header().Set("Content-Type", "text/plain")
						w.WriteHeader(404)
						fmt.Fprint(w, "trace not found")
						return
					}
					w.WriteHeader(404)
					fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","reason":"NotFound","message":"UPSTREAM_SECRET","code":404}`)
					return
				}
				fmt.Fprint(w, "ready")
			})
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			h.db = db
			connection := tracingHTTPConnection()
			expectTracingConnection(mock, &connection, 1)
			c, w := loggingScopedRequest("GET", "/?start=2026-02-02T02:40:00Z&end=2026-02-02T02:41:00Z", "", &loggingAccessScope{Namespaces: []string{"apps"}})
			c.Params = append(c.Params, gin.Param{Key: "traceId", Value: tracingHTTPTestID})
			h.GetTracingTrace(c)
			want := 404
			code := "TRACE_NOT_FOUND"
			if missingService {
				want = 502
				code = "TRACING_UPSTREAM_UNAVAILABLE"
			}
			if w.Code != want || !strings.Contains(w.Body.String(), code) || strings.Contains(w.Body.String(), "UPSTREAM_SECRET") {
				t.Fatalf("status=%d body=%s", w.Code, w.Body)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTracingQueryRejectsConcurrentDisconnectAndPartialResponse(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(fmt.Sprint(partial), func(t *testing.T) {
			h, _ := tracingReadonlyFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if partial {
					w.WriteHeader(206)
				}
				fmt.Fprint(w, tracingHTTPTestBody)
			})
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			h.db = db
			connection := tracingHTTPConnection()
			expectTracingConnection(mock, &connection, 1)
			if !partial {
				expectTracingConnection(mock, nil, 2)
			}
			c, w := loggingScopedRequest("GET", "/?start=2026-02-02T02:40:00Z&end=2026-02-02T02:41:00Z", "", &loggingAccessScope{Namespaces: []string{"apps"}})
			c.Params = append(c.Params, gin.Param{Key: "traceId", Value: tracingHTTPTestID})
			h.GetTracingTrace(c)
			want := 409
			if partial {
				want = 502
			}
			if w.Code != want || strings.Contains(w.Body.String(), "GET /orders") {
				t.Fatalf("unsafe response=%d %s", w.Code, w.Body)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTracingRequestsFailBeforeDatabaseOrUpstreamWithoutScope(t *testing.T) {
	h := &AddonHandler{}
	for name, handler := range map[string]gin.HandlerFunc{"status": h.GetTracingStatus, "query": h.GetTracingTrace, "search": h.SearchTracingTraces, "diagnostics": h.GetTracingDiagnostics, "test": h.TestTracingConnection, "save": h.SaveTracingConnection, "delete": h.DeleteTracingConnection} {
		t.Run(name, func(t *testing.T) {
			c, w := loggingScopedRequest("POST", "/", `{}`, nil)
			handler(c)
			if w.Code != 403 {
				t.Fatalf("status=%d %s", w.Code, w.Body)
			}
		})
	}
	for _, handler := range []gin.HandlerFunc{h.TestTracingConnection, h.SaveTracingConnection, h.DeleteTracingConnection} {
		c, w := loggingScopedRequest("POST", "/", `{}`, &loggingAccessScope{Namespaces: []string{"apps"}})
		handler(c)
		if w.Code != 403 {
			t.Fatalf("viewer managed connection: %d", w.Code)
		}
	}
	for _, query := range []string{"?start=invalid", "?namespace=payments&start=2026-02-02T02:40:00Z&end=2026-02-02T02:41:00Z"} {
		c, w := loggingScopedRequest("GET", "/"+query, "", &loggingAccessScope{Namespaces: []string{"apps"}})
		c.Params = append(c.Params, gin.Param{Key: "traceId", Value: tracingHTTPTestID})
		h.GetTracingTrace(c)
		if w.Code != 400 && w.Code != 403 {
			t.Fatalf("invalid request status=%d", w.Code)
		}
	}
	c, w := loggingScopedRequest("GET", "/", "", &loggingAccessScope{Namespaces: []string{"apps"}})
	c.Params = append(c.Params, gin.Param{Key: "traceId", Value: "../credentials"})
	h.GetTracingTrace(c)
	if w.Code != 400 {
		t.Fatal("invalid trace id accepted")
	}
}

func TestTracingRoutesRequireAuthentication(t *testing.T) {
	engine := gin.New()
	registerTracingWorkbenchRoutes(engine.Group("/kubernetes"), &AddonHandler{})
	for _, route := range []struct{ method, path string }{{"GET", "/status"}, {"POST", "/connection/test"}, {"PUT", "/connection"}, {"DELETE", "/connection"}, {"GET", "/traces/" + tracingHTTPTestID}, {"GET", "/search"}, {"GET", "/diagnostics"}} {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(route.method, "/kubernetes/clusters/20/tracing-workbench"+route.path, strings.NewReader(`{}`)))
		if w.Code != 401 {
			t.Fatalf("%s %s status=%d", route.method, route.path, w.Code)
		}
	}
}

func TestTracingStatusDoesNotExposeTargetsOrTrustSavedHealth(t *testing.T) {
	h, calls := tracingReadonlyFixture(t, func(http.ResponseWriter, *http.Request) { t.Fatal("status must not contact upstream") })
	connection := tracingHTTPConnection()
	for _, admin := range []bool{false, true} {
		status := h.tracingStatus(context.Background(), 20, &connection, 4, &loggingAccessScope{PlatformAdmin: admin, Namespaces: []string{"apps"}})
		if status.State != "configured" || !status.ReadOnlyConfigured || (status.Connection != nil) != admin || len(status.AllowedNamespaces) != 1 {
			t.Fatalf("invalid status: %+v", status)
		}
		if (len(status.AvailableServices) > 0) != admin {
			t.Fatalf("available Tempo targets must only be returned to administrators: %+v", status)
		}
		connection.ServiceName = "removed-tempo"
		changed := h.tracingStatus(context.Background(), 20, &connection, 4, &loggingAccessScope{PlatformAdmin: admin})
		if changed.State != "unavailable" || changed.ReadOnlyConfigured || (len(changed.AvailableServices) > 0) != admin {
			t.Fatalf("replacement target was unavailable to the administrator: %+v", changed)
		}
		connection = tracingHTTPConnection()
		status = h.tracingStatus(context.Background(), 99, &connection, 4, &loggingAccessScope{PlatformAdmin: admin})
		if status.State != "unavailable" || status.ReadOnlyConfigured {
			t.Fatalf("missing observer hidden by stored connection: %+v", status)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("status performed a live request")
	}
}

func TestTracingStreamLimitsAndCancellation(t *testing.T) {
	h, _ := tracingReadonlyFixture(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, strings.Repeat("x", 100)) })
	executor, err := h.tracingExecutor(context.Background(), 20, tracingHTTPConnection())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tracingServiceGET(context.Background(), executor, tracingHTTPConnection(), "ready", nil, 16); !errors.Is(err, service.ErrTraceTooLarge) {
		t.Fatalf("oversized response=%v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := tracingServiceGET(ctx, executor, tracingHTTPConnection(), "ready", nil, 16); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled request=%v", err)
	}
}

func TestTracingConnectionGenerationConflictAndProtectedProvider(t *testing.T) {
	for _, foreign := range []bool{false, true} {
		t.Run(fmt.Sprint(foreign), func(t *testing.T) {
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			h := &AddonHandler{db: db}
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT `id` FROM `k8s_clusters`.*FOR UPDATE").WithArgs(uint(20), 1).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(20))
			if foreign {
				mock.ExpectQuery("SELECT \\* FROM `k8s_integration_bindings`").WillReturnRows(sqlmock.NewRows([]string{"id", "generation", "config_json"}).AddRow(9, 3, `{"provider":"external"}`))
			} else {
				connection := tracingHTTPConnection()
				expectTracingConnection(mock, &connection, 3)
			}
			mock.ExpectRollback()
			expected := uint64(2)
			if foreign {
				expected = 3
			}
			if _, err := h.persistTracingConnection(context.Background(), 20, 77, nil, expected); err == nil {
				t.Fatal("stale or foreign connection was overwritten")
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTracingDeletePersistsGenerationWithoutClusterMutation(t *testing.T) {
	db, mock, closeDB := newLoggingHistoryMockDatabase(t)
	defer closeDB()
	h := &AddonHandler{db: db}
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT `id` FROM `k8s_clusters`.*FOR UPDATE").WithArgs(uint(20), 1).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(20))
	connection := tracingHTTPConnection()
	expectTracingConnection(mock, &connection, 3)
	mock.ExpectExec("UPDATE `k8s_integration_bindings` SET").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if generation, err := h.persistTracingConnection(context.Background(), 20, 77, nil, 3); err != nil || generation != 4 {
		t.Fatalf("generation=%d err=%v", generation, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestTracingFirstConnectionUsesExistingIntegrationTable(t *testing.T) {
	db, mock, closeDB := newLoggingHistoryMockDatabase(t)
	defer closeDB()
	h := &AddonHandler{db: db}
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT `id` FROM `k8s_clusters`.*FOR UPDATE").WithArgs(uint(20), 1).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(20))
	mock.ExpectQuery("SELECT \\* FROM `k8s_integration_bindings`").WithArgs(uint(20), "tempo", 1).WillReturnRows(sqlmock.NewRows([]string{"id", "generation"}))
	mock.ExpectExec("INSERT INTO `k8s_integration_bindings`").WillReturnResult(sqlmock.NewResult(9, 1))
	mock.ExpectCommit()
	connection := tracingHTTPConnection()
	if generation, err := h.persistTracingConnection(context.Background(), 20, 77, &connection, 0); err != nil || generation != 1 {
		t.Fatalf("first connection generation=%d error=%v", generation, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestTracingConnectionRejectsUnsafeInput(t *testing.T) {
	for _, body := range []string{`{"namespace":"obs","serviceName":"tempo","port":3200,"dataScope":{"mode":"dedicated"},"url":"http://attacker"}`, `{"namespace":"obs","serviceName":"tempo","port":3200,"dataScope":{"mode":"dedicated"}} {}`, `{"namespace":"../obs","serviceName":"tempo","port":3200,"dataScope":{"mode":"dedicated"}}`, `{"namespace":"obs","serviceName":"tempo","port":0,"dataScope":{"mode":"dedicated"}}`, `{"namespace":"obs","serviceName":"tempo","port":3200,"dataScope":{"mode":"shared"}}`} {
		c, _ := loggingScopedRequest("POST", "/", body, nil)
		var request tracingConnectionRequest
		if err := decodeTracingJSON(c, &request); err == nil && validTracingConnection(request.tracingConnection) {
			t.Fatalf("unsafe connection accepted: %s", body)
		}
	}
}

func TestTracingConnectionTestAndSaveUseDedicatedObserverAndCurrentAdmin(t *testing.T) {
	for _, save := range []bool{false, true} {
		t.Run(fmt.Sprint(save), func(t *testing.T) {
			h, calls := tracingReadonlyFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/ready") && !strings.HasSuffix(r.URL.Path, "/api/echo") {
					t.Errorf("unexpected probe %s", r.URL.Path)
				}
				fmt.Fprint(w, "ready")
			})
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			h.db = db
			mock.ExpectQuery("SELECT count\\(\\*\\) FROM `sys_user`").WithArgs(uint(77)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
			mock.ExpectQuery("SELECT count\\(\\*\\) FROM sys_role AS roles").WithArgs(uint(77), "admin").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
			connection := tracingHTTPConnection()
			expectTracingConnection(mock, &connection, 3)
			if save {
				mock.ExpectBegin()
				mock.ExpectQuery("SELECT `id` FROM `k8s_clusters`.*FOR UPDATE").WithArgs(uint(20), 1).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(20))
				expectTracingConnection(mock, &connection, 3)
				mock.ExpectExec("UPDATE `k8s_integration_bindings` SET").WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectCommit()
			}
			c, w := loggingScopedRequest("PUT", "/", `{"namespace":"obs","serviceName":"tempo","port":3200,"dataScope":{"mode":"dedicated"},"expectedGeneration":3}`, &loggingAccessScope{PlatformAdmin: true, AllNamespaces: true})
			h.configureTracingConnection(c, save)
			generation := 3
			if save {
				generation = 4
			}
			if w.Code != 200 || !strings.Contains(w.Body.String(), fmt.Sprintf(`"generation":%d`, generation)) || !strings.Contains(w.Body.String(), `"tested":true`) || calls.Load() != 3 {
				t.Fatalf("status=%d calls=%d body=%s", w.Code, calls.Load(), w.Body)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
	// An admin bit captured before account deactivation cannot grant a mutation.
	db, mock, closeDB := newLoggingHistoryMockDatabase(t)
	defer closeDB()
	mock.ExpectQuery("SELECT count\\(\\*\\) FROM `sys_user`").WithArgs(uint(77)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	h := &AddonHandler{db: db}
	c, w := loggingScopedRequest("DELETE", "/", `{"expectedGeneration":3}`, &loggingAccessScope{PlatformAdmin: true, AllNamespaces: true})
	h.DeleteTracingConnection(c)
	if w.Code != 403 {
		t.Fatalf("inactive admin mutated connection: %d %s", w.Code, w.Body)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
