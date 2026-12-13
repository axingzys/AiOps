package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func tracingExternalHTTPConnection() tracingConnection {
	return tracingConnection{Kind: "external", ExternalSourceID: "central", DataScope: service.TraceDataScope{Mode: "shared", ClusterAttribute: "k8s.cluster.name", ClusterValue: "production"}}
}

func tracingExternalHTTPFixture(t *testing.T, serve http.HandlerFunc) (*AddonHandler, string, string, *atomic.Int32) {
	t.Helper()
	calls := &atomic.Int32{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer external-handler-private" || r.Header.Get("X-Scope-OrgID") != "private-tenant" || r.Method != "GET" {
			t.Error("external request lost registered credentials")
		}
		serve(w, r)
	}))
	t.Cleanup(upstream.Close)
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenPath, []byte("external-handler-private"), 0600); err != nil {
		t.Fatal(err)
	}
	connection := tracingExternalHTTPConnection()
	raw, _ := json.Marshal(map[string]any{
		"schemaVersion": "tracing-external-sources/v1",
		"sources": []any{map[string]any{
			"id": "central", "name": "Shared Tempo", "url": upstream.URL, "allowHttp": true,
			"tenantId": "private-tenant", "auth": map[string]any{"type": "bearer", "tokenFile": tokenPath},
			"clusters": []any{map[string]any{"clusterId": 20, "clusterUid": "cluster-a", "dataScope": connection.DataScope}},
		}},
	})
	path := filepath.Join(dir, "sources.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return &AddonHandler{tracingExternalSources: service.NewExternalTraceSources(path)}, path, tokenPath, calls
}

func tracingExternalHTTPBody() string {
	return strings.Replace(tracingHTTPTestBody, `"attributes":[`, `"attributes":[{"key":"k8s.cluster.name","value":{"stringValue":"production"}},`, 1)
}

func TestTracingExternalStatusDoesNotRequireObserverOrExposeAdminSummary(t *testing.T) {
	h, registryPath, tokenPath, calls := tracingExternalHTTPFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("status made a network call") })
	connection := tracingExternalHTTPConnection()
	for _, admin := range []bool{true, false} {
		status := h.tracingStatus(context.Background(), 20, &connection, 4, &loggingAccessScope{PlatformAdmin: admin, Namespaces: []string{"apps"}})
		if !status.ReadOnlyConfigured || !status.Capabilities.TraceByID || !status.Capabilities.Search || status.State != "configured" || len(status.AllowedNamespaces) != 1 {
			t.Fatalf("external binding incorrectly depends on Kubernetes observer: %+v", status)
		}
		if (len(status.ExternalSources) > 0) != admin || (status.ExternalSourcesState != "") != admin || (status.Connection != nil) != admin {
			t.Fatalf("external source information exposed to wrong role: %+v", status)
		}
		raw, _ := json.Marshal(status)
		for _, secret := range []string{registryPath, tokenPath, "external-handler-private", "private-tenant"} {
			if strings.Contains(string(raw), secret) {
				t.Fatal("status leaked server credentials")
			}
		}
	}
	invalid := connection
	invalid.DataScope.ClusterValue = "changed"
	status := h.tracingStatus(context.Background(), 20, &invalid, 4, &loggingAccessScope{PlatformAdmin: true})
	if status.ReadOnlyConfigured || status.State != "unavailable" {
		t.Fatal("changed registry scope was hidden by a saved binding")
	}
	if calls.Load() != 0 {
		t.Fatal("status reached upstream")
	}
	// A cluster can offer both a service target and a centrally registered source.
	kube, _ := tracingReadonlyFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("status contacted Kubernetes") })
	h.capabilityObserver = kube.capabilityObserver
	status = h.tracingStatus(context.Background(), 20, &connection, 4, &loggingAccessScope{PlatformAdmin: true})
	if len(status.AvailableServices) != 1 || len(status.ExternalSources) != 1 {
		t.Fatal("external source support removed existing service selections")
	}
}

func TestTracingExternalTraceAuthorizesResourcesAndRejectsCredentialRotation(t *testing.T) {
	for _, scenario := range []string{"allowed", "wrong namespace", "wrong cluster", "no cluster", "rotation"} {
		t.Run(scenario, func(t *testing.T) {
			var tokenPath string
			h, _, token, calls := tracingExternalHTTPFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/traces/"+tracingHTTPTestID {
					t.Errorf("unexpected trace path %s", r.URL.Path)
				}
				body := tracingExternalHTTPBody()
				switch scenario {
				case "wrong namespace":
					body = strings.ReplaceAll(body, `"apps"`, `"payments"`)
				case "wrong cluster":
					body = strings.ReplaceAll(body, `"production"`, `"staging"`)
				case "no cluster":
					body = tracingHTTPTestBody
				case "rotation":
					if err := os.WriteFile(tokenPath, []byte("rotated-secret"), 0600); err != nil {
						t.Error(err)
					}
				}
				fmt.Fprint(w, body)
			})
			tokenPath = token
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			h.db = db
			connection := tracingExternalHTTPConnection()
			expectTracingConnection(mock, &connection, 3)
			if scenario == "allowed" || scenario == "rotation" {
				expectTracingConnection(mock, &connection, 3)
			}
			c, w := loggingScopedRequest("GET", "/?start=2026-02-02T02:40:00Z&end=2026-02-02T02:41:00Z&namespace=apps", "", &loggingAccessScope{Namespaces: []string{"apps"}})
			c.Params = append(c.Params, gin.Param{Key: "traceId", Value: tracingHTTPTestID})
			h.GetTracingTrace(c)
			wantStatus := 403
			if scenario == "allowed" {
				wantStatus = 200
			} else if scenario == "rotation" {
				wantStatus = 409
				if !strings.Contains(w.Body.String(), "TRACING_SOURCE_CHANGED") {
					t.Fatal("credential rotation did not invalidate the result")
				}
			}
			if w.Code != wantStatus || calls.Load() != 1 || (strings.Contains(w.Body.String(), "GET /orders") != (scenario == "allowed")) {
				t.Fatalf("unsafe response status=%d body=%s", w.Code, w.Body)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTracingExternalConnectionTestSaveAndScopeMismatch(t *testing.T) {
	for _, scenario := range []string{"test", "save", "scope mismatch"} {
		t.Run(scenario, func(t *testing.T) {
			h, _, _, calls := tracingExternalHTTPFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/ready" && r.URL.Path != "/api/echo" {
					t.Error("connection test called a data endpoint")
				}
				fmt.Fprint(w, "ready")
			})
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			h.db = db
			mock.ExpectQuery("SELECT count\\(\\*\\) FROM `sys_user`").WithArgs(uint(77)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
			mock.ExpectQuery("SELECT count\\(\\*\\) FROM sys_role AS roles").WithArgs(uint(77), "admin").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
			connection := tracingExternalHTTPConnection()
			expectTracingConnection(mock, nil, 3)
			if scenario == "save" {
				mock.ExpectBegin()
				mock.ExpectQuery("SELECT `id` FROM `k8s_clusters`.*FOR UPDATE").WithArgs(uint(20), 1).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(20))
				expectTracingConnection(mock, nil, 3)
				mock.ExpectExec("UPDATE `k8s_integration_bindings` SET").WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectCommit()
			}
			if scenario == "scope mismatch" {
				connection.DataScope.ClusterValue = "another-cluster"
			}
			generation := uint64(3)
			raw, _ := json.Marshal(tracingConnectionRequest{tracingConnection: connection, ExpectedGeneration: &generation})
			c, w := loggingScopedRequest("PUT", "/", string(raw), &loggingAccessScope{PlatformAdmin: true, AllNamespaces: true})
			h.configureTracingConnection(c, scenario == "save")
			if scenario == "scope mismatch" {
				if w.Code != 403 || calls.Load() != 0 || !strings.Contains(w.Body.String(), "TRACING_SOURCE_SCOPE_DENIED") {
					t.Fatalf("scope override was accepted: %d %s", w.Code, w.Body)
				}
			} else if w.Code != 200 || calls.Load() != 2 || !strings.Contains(w.Body.String(), `"tested":true`) || !strings.Contains(w.Body.String(), `"readOnlyConfigured":true`) {
				t.Fatalf("external connection failed: %d %s", w.Code, w.Body)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, body := range []string{
		`{"kind":"external","externalSourceId":"central","dataScope":{"mode":"dedicated"}}`,
		`{"kind":"external","externalSourceId":"central","namespace":"obs","dataScope":{"mode":"shared","clusterAttribute":"k8s.cluster.name","clusterValue":"production"}}`,
		`{"kind":"external","externalSourceId":"central","url":"https://attacker","dataScope":{"mode":"shared","clusterAttribute":"k8s.cluster.name","clusterValue":"production"}}`,
		`{"kind":"external","externalSourceId":"central","headers":{"Authorization":"secret"},"dataScope":{"mode":"shared","clusterAttribute":"k8s.cluster.name","clusterValue":"production"}}`,
	} {
		c, _ := loggingScopedRequest("POST", "/", body, nil)
		var request tracingConnectionRequest
		if err := decodeTracingJSON(c, &request); err == nil && validTracingConnection(request.tracingConnection) {
			t.Fatalf("unsafe external request accepted: %s", body)
		}
	}
}

func TestTracingDiagnosticsBoundsQueriesAndAvoidsInstrumentationInference(t *testing.T) {
	for _, scenario := range []string{"empty", "unsupported", "connection failure", "no namespace", "rotation"} {
		t.Run(scenario, func(t *testing.T) {
			var tokenPath string
			h, _, token, calls := tracingExternalHTTPFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if scenario == "connection failure" {
					http.Error(w, "PRIVATE_UPSTREAM_RESPONSE", 403)
					return
				}
				if r.URL.Path == "/api/search" {
					query := r.URL.Query()
					if !strings.Contains(query.Get("q"), `resource."k8s.cluster.name" = "production"`) || !strings.Contains(query.Get("q"), `resource.k8s.namespace.name = "apps"`) || query.Get("limit") != "1" || query.Get("start") != "1770085500" {
						t.Errorf("unbounded or unscoped search probe: %s", r.URL)
					}
					if scenario == "unsupported" {
						http.Error(w, "PRIVATE_UPSTREAM_RESPONSE", 501)
						return
					}
					if scenario == "rotation" {
						if err := os.WriteFile(tokenPath, []byte("rotated"), 0600); err != nil {
							t.Error(err)
						}
					}
					fmt.Fprint(w, `{"traces":[],"metrics":{}}`)
					return
				}
				fmt.Fprint(w, "ready")
			})
			tokenPath = token
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			h.db = db
			connection := tracingExternalHTTPConnection()
			expectTracingConnection(mock, &connection, 3)
			expectTracingConnection(mock, &connection, 3)
			namespace := "&namespace=apps"
			if scenario == "no namespace" {
				namespace = ""
			}
			c, w := loggingScopedRequest("GET", "/?start=2026-02-02T02:40:00Z&end=2026-02-03T02:40:00Z"+namespace, "", &loggingAccessScope{Namespaces: []string{"apps"}})
			h.GetTracingDiagnostics(c)
			if scenario == "rotation" {
				if w.Code != 409 || !strings.Contains(w.Body.String(), "TRACING_SOURCE_CHANGED") {
					t.Fatalf("stale diagnostics returned: %d %s", w.Code, w.Body)
				}
			} else {
				var envelope struct {
					Data tracingDiagnostics `json:"data"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
					t.Fatal(err)
				}
				checks := map[string]tracingDiagnosticCheck{}
				for _, check := range envelope.Data.Checks {
					checks[check.Key] = check
				}
				if w.Code != 200 || checks["instrumentation"].Status != "unknown" || strings.Contains(w.Body.String(), "PRIVATE_UPSTREAM_RESPONSE") {
					t.Fatalf("unsafe diagnostics: %d %s", w.Code, w.Body)
				}
				wantSearch := "pass"
				switch scenario {
				case "unsupported":
					wantSearch = "warning"
					if envelope.Data.Capabilities.Search {
						t.Fatal("unsupported search reported supported")
					}
				case "connection failure", "no namespace":
					wantSearch = "unknown"
				}
				if checks["searchApi"].Status != wantSearch {
					t.Fatalf("unexpected search diagnostic %s", w.Body)
				}
			}
			wantCalls := int32(3)
			if scenario == "connection failure" || scenario == "no namespace" {
				wantCalls = 2
			}
			if calls.Load() != wantCalls {
				t.Fatalf("diagnostic exceeded expected bounded probes: %d", calls.Load())
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTracingDiagnosticsRejectsScopeBeforeDatabaseAndHandlesUnconfigured(t *testing.T) {
	h := &AddonHandler{}
	for _, query := range []string{"?namespace=payments&start=2026-02-02T02:40:00Z&end=2026-02-03T02:40:00Z", "?namespace=apps&start=invalid"} {
		c, w := loggingScopedRequest("GET", "/"+query, "", &loggingAccessScope{Namespaces: []string{"apps"}})
		h.GetTracingDiagnostics(c)
		if w.Code != 400 && w.Code != 403 {
			t.Fatalf("unsafe diagnostic accepted: %d", w.Code)
		}
	}
	db, mock, closeDB := newLoggingHistoryMockDatabase(t)
	defer closeDB()
	h.db = db
	expectTracingConnection(mock, nil, 3)
	c, w := loggingScopedRequest("GET", "/?namespace=apps&start=2026-02-02T02:40:00Z&end=2026-02-03T02:40:00Z", "", &loggingAccessScope{Namespaces: []string{"apps"}})
	h.GetTracingDiagnostics(c)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"unconfigured"`) {
		t.Fatalf("unconfigured diagnostic failed: %d %s", w.Code, w.Body)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestTracingExternalSearchAuthorizesAndRevalidatesRegistry(t *testing.T) {
	for _, rotate := range []bool{false, true} {
		t.Run(fmt.Sprint(rotate), func(t *testing.T) {
			var tokenPath string
			h, _, token, calls := tracingExternalHTTPFixture(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/search":
					if !strings.Contains(r.URL.Query().Get("q"), `resource."k8s.cluster.name" = "production"`) {
						t.Error("search omitted registered cluster scope")
					}
					fmt.Fprintf(w, `{"traces":[{"traceID":%q,"rootServiceName":"PRIVATE_UPSTREAM_METADATA"}]}`, tracingHTTPTestID)
				case "/api/traces/" + tracingHTTPTestID:
					if rotate {
						if err := os.WriteFile(tokenPath, []byte("rotated"), 0600); err != nil {
							t.Error(err)
						}
					}
					fmt.Fprint(w, tracingExternalHTTPBody())
				default:
					t.Errorf("unexpected query path %s", r.URL.Path)
				}
			})
			tokenPath = token
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			h.db = db
			connection := tracingExternalHTTPConnection()
			expectTracingConnection(mock, &connection, 3)
			expectTracingConnection(mock, &connection, 3)
			c, w := loggingScopedRequest("GET", "/?namespace=apps&start=2026-02-02T02:40:00Z&end=2026-02-02T02:41:00Z&limit=1", "", &loggingAccessScope{Namespaces: []string{"apps"}})
			h.SearchTracingTraces(c)
			wantStatus := 200
			if rotate {
				wantStatus = 409
			}
			if w.Code != wantStatus || calls.Load() != 2 || strings.Contains(w.Body.String(), "PRIVATE_UPSTREAM_METADATA") || strings.Contains(w.Body.String(), "GET /orders") == rotate {
				t.Fatalf("unsafe external search response: %d %s", w.Code, w.Body)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
