package server

import (
	"database/sql/driver"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
)

func TestClusterDatasourceRoutesRejectAnonymousAndNonAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete} {
		for _, anonymous := range []bool{true, false} {
			db, mock, closeDB := capabilityAccessMockDatabase(t)
			h := NewAddonHandler(nil, db)
			engine := gin.New()
			if !anonymous {
				engine.Use(func(c *gin.Context) { c.Set("user_id", uint(77)); c.Next() })
				mock.ExpectQuery("SELECT username FROM `sys_user`").WillReturnRows(sqlmock.NewRows([]string{"username"}).AddRow("viewer"))
				mock.ExpectQuery("SELECT roles.code FROM sys_role AS roles").WillReturnRows(sqlmock.NewRows([]string{"code"}).AddRow("k8s-viewer"))
			}
			registerClusterDatasourceRoutes(engine.Group("/kubernetes"), h)
			path := "/kubernetes/clusters/20/datasources/prometheus"
			if method == http.MethodPost {
				path += "/test"
			}
			r := httptest.NewRecorder()
			engine.ServeHTTP(r, httptest.NewRequest(method, path, strings.NewReader(`{"accessMode":"direct_external","externalUrl":"http://example.com"}`)))
			want := http.StatusForbidden
			if anonymous {
				want = http.StatusUnauthorized
			}
			if r.Code != want {
				t.Fatalf("%s anonymous=%v status=%d body=%s", method, anonymous, r.Code, r.Body.String())
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
			closeDB()
		}
	}
}

type prometheusUnboundJSONArgument struct{}

func (prometheusUnboundJSONArgument) Match(value driver.Value) bool {
	text, ok := value.(string)
	if !ok {
		return false
	}
	var cfg monitoringAddonConfig
	return json.Unmarshal([]byte(text), &cfg) == nil && cfg.Prometheus != nil && !cfg.Prometheus.Bound
}

func TestClusterDatasourceUnbindPersistsTombstoneAndSuppressesLegacyFallback(t *testing.T) {
	db, mock, closeDB := capabilityAccessMockDatabase(t)
	defer closeDB()
	h := NewAddonHandler(nil, db)
	rows := func(config string) *sqlmock.Rows {
		return sqlmock.NewRows([]string{"id", "cluster_id", "addon_key", "config_json"}).AddRow(1, 20, "prometheus-datasource", config)
	}
	bound := `{"prometheus":{"bound":true,"scope":"dedicated","accessMode":"kube_api_proxy","namespace":"m","serviceName":"p","servicePort":9090}}`
	mock.ExpectQuery("SELECT .* FROM `k8s_cluster_addons`").WillReturnRows(rows(bound))
	mock.ExpectQuery("SELECT .* FROM `k8s_cluster_addons`").WillReturnRows(rows(bound))
	mock.ExpectBegin()
	mock.ExpectExec("UPDATE `k8s_cluster_addons` SET").WithArgs(prometheusUnboundJSONArgument{}, sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), uint64(1)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	r := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(r)
	c.Params = gin.Params{{Key: "id", Value: "20"}}
	c.Set("user_id", uint(77))
	c.Request = httptest.NewRequest(http.MethodDelete, "/", nil)
	h.deleteClusterPrometheusDatasource(c)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"bound":false`) {
		t.Fatalf("unbind failed: %d %s", r.Code, r.Body.String())
	}
	// Only the explicit new record may be read. Any attempt to read the old
	// monitoring binding is an unexpected SQL query and fails this test.
	mock.ExpectQuery("SELECT .* FROM `k8s_cluster_addons`").WillReturnRows(rows(`{"prometheus":{"bound":false}}`))
	r = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(r)
	c.Params = gin.Params{{Key: "id", Value: "20"}}
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	h.getClusterPrometheusDatasource(c)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"status":"Unbound"`) {
		t.Fatalf("legacy binding revived: %d %s", r.Code, r.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestClusterDatasourceReadsSavedConfigWithoutObserver(t *testing.T) {
	db, mock, closeDB := capabilityAccessMockDatabase(t)
	defer closeDB()
	h := NewAddonHandler(nil, db)
	// A saved connection remains editable even when the Kubernetes/Prometheus
	// endpoint is down. Reading this form must not resolve the retired observer.
	mock.ExpectQuery("SELECT .* FROM `k8s_cluster_addons`").WillReturnRows(sqlmock.NewRows([]string{"id", "cluster_id", "addon_key", "config_json"}).AddRow(1, 20, "prometheus-datasource", `{"prometheus":{"bound":true,"accessMode":"kube_api_proxy","namespace":"monitoring","serviceName":"prometheus","servicePort":9090}}`))
	r := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(r)
	c.Params = gin.Params{{Key: "id", Value: "20"}}
	c.Request = httptest.NewRequest("GET", "/", nil)
	h.getClusterPrometheusDatasource(c)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"status":"Configured"`) || !strings.Contains(r.Body.String(), `"serviceName":"prometheus"`) {
		t.Fatalf("saved config unavailable: %d %s", r.Code, r.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
