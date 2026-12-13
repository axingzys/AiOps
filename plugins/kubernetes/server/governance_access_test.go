package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func governanceHandlerDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})
	return db, mock
}

func expectGovernanceHandlerPrincipal(mock sqlmock.Sqlmock) {
	mock.ExpectQuery("SELECT count.*FROM `sys_user`.*status = 1 AND deleted_at IS NULL").WithArgs(uint(77)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery("SELECT count.*FROM sys_role AS roles.*roles.status = 1 AND roles.deleted_at IS NULL").WithArgs(uint(77), "admin").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
}

func governanceHandlerContext(method, body string) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("user_id", uint(77))
	c.Params = gin.Params{{Key: "id", Value: "20"}, {Key: "ruleId", Value: "9"}, {Key: "inspectionId", Value: "9"}}
	c.Request = httptest.NewRequest(method, "/", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	return c, w
}

func TestGovernanceAlertAllEndpointsEnforceClusterScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, name := range []string{"list", "get", "stats", "states", "create", "update", "delete", "scan"} {
		t.Run(name, func(t *testing.T) {
			db, mock := governanceHandlerDB(t)
			h := NewKubernetesAlertHandler(nil, db)
			methods := map[string]gin.HandlerFunc{"list": h.ListRules, "get": h.GetRule, "stats": h.GetStats, "states": h.ListStates,
				"create": h.CreateRule, "update": h.UpdateRule, "delete": h.DeleteRule, "scan": h.RunScan}
			expectGovernanceHandlerPrincipal(mock)
			query := mock.ExpectQuery("SELECT count.*FROM k8s_clusters AS clusters.*credentials.is_active = 1.*grants.role_type = 'ClusterRole' AND grants.role_namespace = ''")
			if name == "create" || name == "update" || name == "delete" || name == "scan" {
				query.WithArgs(uint(77), uint(77), "cluster-owner", "cluster-admin", "opshub-v2-cluster-admin", uint64(20))
			} else {
				query.WithArgs(uint(77), uint(77), "cluster-owner", "cluster-admin", "cluster-viewer", "opshub-v2-cluster-admin", "opshub-v2-cluster-viewer", uint64(20))
			}
			query.WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
			c, w := governanceHandlerContext(http.MethodPost, `{}`)
			methods[name](c)
			if w.Code != http.StatusForbidden {
				t.Fatalf("unauthorized %s status=%d body=%s", name, w.Code, w.Body.String())
			}
			// No alert-table queries/writes or scans are expected after denial.
		})
	}
}

func TestGovernanceAlertViewerCanReadAuthorizedCluster(t *testing.T) {
	db, mock := governanceHandlerDB(t)
	expectGovernanceHandlerPrincipal(mock)
	mock.ExpectQuery("SELECT count.*FROM k8s_clusters AS clusters").
		WithArgs(uint(77), uint(77), "cluster-owner", "cluster-admin", "cluster-viewer", "opshub-v2-cluster-admin", "opshub-v2-cluster-viewer", uint64(20)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery("SELECT count.*FROM `k8s_alert_rules` WHERE cluster_id =").WithArgs(uint64(20)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery("SELECT .*FROM `k8s_alert_rules` WHERE cluster_id =").WithArgs(uint64(20)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	c, w := governanceHandlerContext(http.MethodGet, "")
	NewKubernetesAlertHandler(nil, db).ListRules(c)
	if w.Code != http.StatusOK {
		t.Fatalf("authorized reader rejected: %d %s", w.Code, w.Body.String())
	}
}

func TestGovernanceInspectionRejectsMultipleIDsWithBadRequest(t *testing.T) {
	c, w := governanceHandlerContext(http.MethodPost, `{"clusterIds":[20,30]}`)
	NewInspectionHandler(nil, nil).StartInspection(c)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "一个") {
		t.Fatalf("multi-cluster input was silently accepted: %d %s", w.Code, w.Body.String())
	}
}

func TestGovernanceInspectionReportEndpointsDoNotLeakUnauthorizedReport(t *testing.T) {
	for _, name := range []string{"progress", "result", "export", "delete"} {
		t.Run(name, func(t *testing.T) {
			db, mock := governanceHandlerDB(t)
			h := NewInspectionHandler(nil, db)
			methods := map[string]gin.HandlerFunc{"progress": h.GetInspectionProgress, "result": h.GetInspectionResult, "export": h.ExportInspection, "delete": h.DeleteInspection}
			expectGovernanceHandlerPrincipal(mock)
			mock.ExpectQuery("SELECT `id`,`cluster_id` FROM `k8s_cluster_inspections`").WithArgs(uint64(9), 1).
				WillReturnRows(sqlmock.NewRows([]string{"id", "cluster_id"}).AddRow(9, 20))
			expectGovernanceHandlerPrincipal(mock)
			query := mock.ExpectQuery("SELECT count.*FROM k8s_clusters AS clusters")
			if name == "delete" {
				query.WithArgs(uint(77), uint(77), "cluster-owner", "cluster-admin", "opshub-v2-cluster-admin", uint64(20))
			} else {
				query.WithArgs(uint(77), uint(77), "cluster-owner", "cluster-admin", "cluster-viewer", "opshub-v2-cluster-admin", "opshub-v2-cluster-viewer", uint64(20))
			}
			query.WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
			c, w := governanceHandlerContext(http.MethodGet, "")
			methods[name](c)
			if w.Code != http.StatusForbidden || strings.Contains(w.Header().Get("Content-Type"), "spreadsheet") {
				t.Fatalf("report escaped access check: %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestGovernanceInspectionHistoryRejectsMalformedClusterFilter(t *testing.T) {
	for _, value := range []string{"invalid", "0", "-1"} {
		c, w := governanceHandlerContext(http.MethodGet, "")
		c.Request = httptest.NewRequest(http.MethodGet, "/?clusterId="+value, nil)
		(&InspectionHandler{inspectionService: service.NewInspectionService(nil, nil)}).GetInspectionHistory(c)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("malformed filter became global history: value=%q status=%d", value, w.Code)
		}
	}
}
