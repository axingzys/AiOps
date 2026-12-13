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

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

func loggingReadonlyFixture(t *testing.T, failPath string, failStatus int) (*AddonHandler, *atomic.Int32) {
	t.Helper()
	calls := &atomic.Int32{}
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer logging-dedicated-test-token" {
			t.Error("request did not use the dedicated read-only identity")
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == failPath {
			w.WriteHeader(failStatus)
			fmt.Fprintf(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":%q,"code":%d,"message":"UPSTREAM-SECRET-MUST-NOT-LEAK"}`, http.StatusText(failStatus), failStatus)
			return
		}
		switch r.URL.Path {
		case "/api/v1/namespaces/kube-system":
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"kube-system","uid":"development-uid"}}`)
		case "/api/v1/namespaces/logs/services/loki-stack:3100/proxy/ready":
			fmt.Fprint(w, "ready")
		case "/api/v1/namespaces/logs/services/loki-stack:3100/proxy/loki/api/v1/labels":
			fmt.Fprint(w, `{"status":"success","data":["namespace","pod","container"]}`)
		default:
			t.Errorf("unexpected upstream request: %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(upstream.Close)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: upstream.Certificate().Raw})
	hash := sha256.Sum256(ca)
	dir := t.TempDir()
	kubeconfig := filepath.Join(dir, "readonly.yaml")
	raw := clientcmdapi.Config{CurrentContext: "readonly",
		Contexts:  map[string]*clientcmdapi.Context{"readonly": {Cluster: "target", AuthInfo: "reader"}},
		Clusters:  map[string]*clientcmdapi.Cluster{"target": {Server: upstream.URL, CertificateAuthorityData: ca}},
		AuthInfos: map[string]*clientcmdapi.AuthInfo{"reader": {Token: "logging-dedicated-test-token"}},
	}
	if err := clientcmd.WriteToFile(raw, kubeconfig); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(kubeconfig, 0o600); err != nil {
		t.Fatal(err)
	}
	registry, err := json.Marshal(map[string]any{"schemaVersion": "capability-readonly-executors/v1", "executors": []any{map[string]any{
		"clusterId": 1, "clusterUid": "development-uid", "executorRef": "readonly-development", "credentialVersion": "v1",
		"kubeconfigPath": kubeconfig, "context": "readonly", "apiServer": upstream.URL, "caSha256": hex.EncodeToString(hash[:]),
		"lokiServices": []any{map[string]string{"namespace": "logs", "name": "loki-stack", "port": "3100"}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "executors.json")
	if err := os.WriteFile(path, registry, 0o600); err != nil {
		t.Fatal(err)
	}
	return &AddonHandler{capabilityObserver: service.NewConfiguredCapabilityReadOnlyExecutorResolver(path)}, calls
}

func runLoggingConnectionTest(t *testing.T, handler *AddonHandler, clusterID uint, target string, save bool) *httptest.ResponseRecorder {
	t.Helper()
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	handler.db = db
	mock.ExpectQuery("SELECT .*sys_role").WithArgs(uint(77)).WillReturnRows(sqlmock.NewRows([]string{"id", "code", "status"}).AddRow(1, "admin", 1))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("user_id", uint(77))
	c.Params = gin.Params{{Key: "clusterId", Value: fmt.Sprint(clusterID)}}
	body := fmt.Sprintf(`{"dataScope":{"mode":"dedicated"},"endpoint":{"type":"cluster_service","namespace":"logs","serviceName":%q,"servicePort":3100,"scheme":"http"},"expectedGeneration":0}`, target)
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	handler.configureLoggingConnection(c, save)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestLoggingConnectionPrerequisitesAreClusterScoped(t *testing.T) {
	h, calls := loggingReadonlyFixture(t, "", 0)
	development := h.loggingReadOnlyStatus(context.Background(), 1)
	production := h.loggingReadOnlyStatus(context.Background(), 2)
	if !development.Configured || len(development.Services) != 1 || development.Services[0].Name != "loki-stack" {
		t.Fatalf("configured development cluster: %+v", development)
	}
	if production.Configured || production.ErrorCode != "LOGGING_READONLY_NOT_CONFIGURED" || len(production.Services) != 0 || !strings.Contains(production.Message, "ID 2") {
		t.Fatalf("missing production cluster: %+v", production)
	}
	for _, save := range []bool{false, true} {
		w := runLoggingConnectionTest(t, h, 2, "loki-stack", save)
		if w.Code != 503 || !strings.Contains(w.Body.String(), "LOGGING_READONLY_NOT_CONFIGURED") {
			t.Fatalf("missing production config was hidden: %d %s", w.Code, w.Body.String())
		}
	}
	w := runLoggingConnectionTest(t, h, 1, "loki", false)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "LOGGING_SERVICE_NOT_ALLOWED") || calls.Load() != 0 {
		t.Fatalf("unconfigured target reached upstream: calls=%d, %d %s", calls.Load(), w.Code, w.Body.String())
	}
	w = runLoggingConnectionTest(t, h, 1, "loki-stack", false)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ready":true`) || calls.Load() == 0 {
		t.Fatalf("existing development connection regressed: %d %s", w.Code, w.Body.String())
	}
	for _, secret := range []string{"logging-dedicated-test-token", "readonly.yaml", "caSha256"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("response leaked %s", secret)
		}
	}
}

func TestLoggingConnectionReportsCredentialRBACAndServiceFailures(t *testing.T) {
	for _, tc := range []struct {
		name, path, code string
		upstream, status int
	}{
		{"expired credential", "/api/v1/namespaces/kube-system", "LOGGING_READONLY_CREDENTIAL_INVALID", 401, 503},
		{"UID read forbidden", "/api/v1/namespaces/kube-system", "LOGGING_READONLY_PERMISSION_DENIED", 403, 503},
		{"proxy forbidden", "/api/v1/namespaces/logs/services/loki-stack:3100/proxy/ready", "LOGGING_READONLY_PERMISSION_DENIED", 403, 503},
		{"missing Service", "/api/v1/namespaces/logs/services/loki-stack:3100/proxy/ready", "LOGGING_SERVICE_NOT_FOUND", 404, 422},
		{"Loki unavailable", "/api/v1/namespaces/logs/services/loki-stack:3100/proxy/ready", "LOGGING_LOKI_UNAVAILABLE", 503, 502},
		{"labels denied", "/api/v1/namespaces/logs/services/loki-stack:3100/proxy/loki/api/v1/labels", "LOGGING_READONLY_PERMISSION_DENIED", 403, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := loggingReadonlyFixture(t, tc.path, tc.upstream)
			w := runLoggingConnectionTest(t, h, 1, "loki-stack", false)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.code) || strings.Contains(w.Body.String(), "UPSTREAM-SECRET") {
				t.Fatalf("incorrect or unsafe connection error: %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestLoggingReadOnlyConfigurationErrorsAreDistinct(t *testing.T) {
	for _, tc := range []struct{ path, code string }{{"", "LOGGING_READONLY_NOT_CONFIGURED"}, {filepath.Join(t.TempDir(), "missing"), "LOGGING_READONLY_CONFIG_INVALID"}} {
		h := &AddonHandler{capabilityObserver: service.NewConfiguredCapabilityReadOnlyExecutorResolver(tc.path)}
		status := h.loggingReadOnlyStatus(context.Background(), 2)
		if status.Configured || status.ErrorCode != tc.code || (tc.path != "" && strings.Contains(status.Message, tc.path)) {
			t.Fatalf("unexpected prerequisite state: %+v", status)
		}
	}
	for _, tc := range []struct {
		err  error
		code string
	}{
		{fmt.Errorf("wrapped: %w", context.DeadlineExceeded), errorCodeLoggingLokiTimeout},
		{errCapabilityReadOnlyExecutorClusterMismatch, "LOGGING_READONLY_CLUSTER_MISMATCH"},
	} {
		failure := classifyLoggingConnectionError(tc.err)
		if failure.code != tc.code || !errors.Is(failure, tc.err) {
			t.Fatalf("lost error identity: %+v", failure)
		}
	}
}

func TestLoggingStatusDoesNotTrustSavedHealthOrExposeOtherTargets(t *testing.T) {
	h, calls := loggingReadonlyFixture(t, "", 0)
	cfg := defaultLoggingConfig()
	cfg.Bound = true
	cfg.Endpoint = loggingEndpointConfig{Type: loggingEndpointClusterService, Namespace: "logs", ServiceName: "loki-stack", ServicePort: 3100, Scheme: "http"}
	cfg.Health = loggingHealthStatus{Status: "ready", Ready: true}
	for _, admin := range []bool{false, true} {
		status := h.withLoggingReadOnlyStatus(context.Background(), 2, h.loggingStatusFromConfig(cfg, nil), admin)
		if !status.Bound || status.Health.Ready || status.Config.Health.Ready || status.Health.ErrorCode != "LOGGING_READONLY_NOT_CONFIGURED" {
			t.Fatalf("saved health hid missing credentials: %+v", status)
		}
		if (status.ReadOnlyAccess != nil) != admin {
			t.Fatal("readonly setup details must be admin-only")
		}
		if !admin && !strings.Contains(status.Message, "联系平台管理员") {
			t.Fatal("member did not receive an actionable message")
		}
		configured := h.withLoggingReadOnlyStatus(context.Background(), 1, h.loggingStatusFromConfig(cfg, nil), admin)
		if !configured.Health.Ready || (configured.ReadOnlyAccess != nil) != admin {
			t.Fatal("configured status or role boundary regressed")
		}
	}
	if calls.Load() != 0 {
		t.Fatal("GET status configuration checks must not probe Kubernetes")
	}
}
