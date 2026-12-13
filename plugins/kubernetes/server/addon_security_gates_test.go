// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package server

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestRetiredAddonRoutesAreUnavailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("user_id", uint(77))
		c.Next()
	})
	RegisterRoutes(engine.Group("/api/v1/plugins"), db)

	const addonsBase = "/api/v1/plugins/kubernetes/clusters/1/addons"
	type dangerousRoute struct {
		method string
		path   string
	}
	tests := []dangerousRoute{
		{http.MethodPost, addonsBase + "/monitoring/detect"},
		{http.MethodPost, addonsBase + "/grafana/detect"},
		{http.MethodPost, addonsBase + "/grafana/test"},
		{http.MethodPost, addonsBase + "/grafana/bind"},
		{http.MethodPost, addonsBase + "/grafana/unbind"},
		{http.MethodPost, addonsBase + "/grafana/dashboards/sync"},
		{http.MethodPost, addonsBase + "/grafana/dashboards/drift"},
		{http.MethodPost, addonsBase + "/prometheus-datasource/test"},
		{http.MethodPost, addonsBase + "/prometheus-datasource/detect"},
		{http.MethodPost, addonsBase + "/prometheus-datasource/bind"},
		{http.MethodPost, addonsBase + "/prometheus-datasource/unbind"},
		{http.MethodPost, addonsBase + "/monitoring/prometheus/test"},
		{http.MethodPost, addonsBase + "/monitoring/prometheus/bind"},
		{http.MethodPost, addonsBase + "/monitoring/prometheus/unbind"},
		{http.MethodPost, addonsBase + "/logging/test"},
		{http.MethodPost, addonsBase + "/logging/bind"},
		{http.MethodPost, addonsBase + "/logging/unbind"},

		{http.MethodPost, addonsBase + "/logging/preflight"},
		{http.MethodPost, addonsBase + "/logging/install/preview"},
		{http.MethodPost, addonsBase + "/logging/install"},
		{http.MethodPost, addonsBase + "/logging/upgrade/preview"},
		{http.MethodPost, addonsBase + "/logging/upgrade"},
		{http.MethodPost, addonsBase + "/logging/rollback"},
		{http.MethodPost, addonsBase + "/logging/uninstall/preview"},
		{http.MethodPost, addonsBase + "/logging/uninstall"},
		{http.MethodPost, addonsBase + "/logging/production/policy"},
		{http.MethodPost, addonsBase + "/logging/federation/plan"},
		{http.MethodPost, addonsBase + "/logging/grafana/datasource/sync"},
		{http.MethodPost, addonsBase + "/logging/drift/detect"},

		{http.MethodPost, addonsBase + "/traffic-gateway/detect"},
		{http.MethodPost, addonsBase + "/traffic-gateway/scan"},
		{http.MethodPost, addonsBase + "/traffic-gateway/diagnostic-actions"},
		{http.MethodPatch, addonsBase + "/traffic-gateway/diagnostic-actions/7"},
		{http.MethodDelete, addonsBase + "/traffic-gateway/diagnostic-actions/7"},
		{http.MethodPost, addonsBase + "/traffic-gateway/managed/preflight"},
		{http.MethodPost, addonsBase + "/traffic-gateway/managed/plan"},
		{http.MethodPost, addonsBase + "/traffic-gateway/managed/dry-run"},
		{http.MethodPost, addonsBase + "/traffic-gateway/managed/install"},
		{http.MethodPost, addonsBase + "/traffic-gateway/managed/upgrade"},
		{http.MethodPost, addonsBase + "/traffic-gateway/managed/uninstall"},
		{http.MethodPost, addonsBase + "/traffic-gateway/managed/rollback"},

		{http.MethodPost, addonsBase + "/monitoring/kube-state-metrics/preview"},
		{http.MethodPost, addonsBase + "/monitoring/kube-state-metrics/install"},
		{http.MethodPost, addonsBase + "/monitoring/kube-state-metrics/uninstall"},
		{http.MethodPost, addonsBase + "/monitoring/managed/preflight"},
		{http.MethodPost, addonsBase + "/monitoring/managed/preview"},
		{http.MethodPost, addonsBase + "/monitoring/managed/install"},
		{http.MethodPost, addonsBase + "/monitoring/managed/drift/detect"},
		{http.MethodPost, addonsBase + "/monitoring/managed/rollback"},
		{http.MethodPost, addonsBase + "/monitoring/managed/uninstall/preview"},
		{http.MethodPost, addonsBase + "/monitoring/managed/uninstall"},

		{http.MethodPost, addonsBase + "/metrics-api/preview"},
		{http.MethodPost, addonsBase + "/metrics-api/install"},
		{http.MethodPost, addonsBase + "/metrics-api/adopt"},
		{http.MethodPost, addonsBase + "/metrics-api/uninstall"},
	}
	for _, method := range []string{
		http.MethodGet,
		http.MethodPost,
		http.MethodPut,
		http.MethodPatch,
		http.MethodDelete,
	} {
		tests = append(tests,
			dangerousRoute{method: method, path: addonsBase + "/grafana/proxy"},
			dangerousRoute{method: method, path: addonsBase + "/grafana/proxy/api/search"},
		)
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(tt.method, tt.path, strings.NewReader(`{}`))
			request.Header.Set("Content-Type", "application/json")
			engine.ServeHTTP(recorder, request)
			wantStatus := http.StatusNotFound
			if recorder.Code != wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, wantStatus, recorder.Body.String())
			}

		})
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRetiredAddonRouteIsUnavailableWithoutAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	RegisterRoutes(engine.Group("/api/v1/plugins"), nil)
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(
		http.MethodPost,
		"/api/v1/plugins/kubernetes/clusters/20/addons/grafana/detect",
		nil,
	))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func expectLegacyAddonCatalogAccess(mock sqlmock.Sqlmock, clusterID, userID uint) {
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `k8s_clusters` WHERE id = ? AND is_deleted = 0")).
		WithArgs(clusterID).WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(1))
	mock.ExpectQuery("SELECT username FROM `sys_user` WHERE id = \\? AND status = 1 AND deleted_at IS NULL LIMIT \\?").
		WithArgs(userID, 1).WillReturnRows(sqlmock.NewRows([]string{"username"}).AddRow("admin"))
	mock.ExpectQuery("SELECT roles.code FROM sys_role AS roles JOIN sys_user_role AS memberships ON memberships.role_id = roles.id WHERE memberships.user_id = \\? AND roles.status = 1 AND roles.deleted_at IS NULL ORDER BY roles.code ASC").
		WithArgs(userID).WillReturnRows(sqlmock.NewRows([]string{"code"}).AddRow("admin"))
}

func TestProxyGrafanaDirectInvocationCannotBypassGate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	(&AddonHandler{featureGates: addonFeatureGates{GrafanaProxy: false}}).ProxyGrafana(context)

	if recorder.Code != http.StatusNotFound || !strings.Contains(recorder.Body.String(), "FEATURE_DISABLED") {
		t.Fatalf("direct proxy call must fail closed; status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestGrafanaBackendProxyConfigurationIsRejected(t *testing.T) {
	err := validateGrafanaConfigForSave(grafanaAddonConfig{
		Bound:             true,
		AccessMode:        grafanaAccessModeExternalLink,
		OpenMode:          grafanaOpenModeBackendProxy,
		ExternalURL:       "https://grafana.example.com",
		Datasource:        grafanaDatasourceConfig{UID: "prometheus"},
		DashboardMappings: defaultGrafanaDashboardMappings(),
	})
	if err == nil || grafanaConfigErrorCode(err) != errorCodeGrafanaProxyDisabled {
		t.Fatalf("backend_proxy must be rejected with %s, got %v (%s)", errorCodeGrafanaProxyDisabled, err, grafanaConfigErrorCode(err))
	}
}
