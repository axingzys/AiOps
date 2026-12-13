package database

import (
	"testing"

	"github.com/gin-gonic/gin"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
)

func TestRegisterRoutesRetiresReplicaGovernanceEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	server := &HTTPServer{authMiddleware: rbacservice.NewAuthMiddleware(nil)}
	server.RegisterRoutes(router.Group("/api/v1"))

	routes := make(map[string]struct{})
	for _, route := range router.Routes() {
		routes[route.Method+" "+route.Path] = struct{}{}
	}

	retired := []string{
		"GET /api/v1/databases/replica-protections",
		"POST /api/v1/databases/replica-incident-guides",
		"GET /api/v1/databases/replica-incident-guides",
		"GET /api/v1/databases/replica-incident-guides/:id",
		"DELETE /api/v1/databases/replica-incident-guides/:id",
		"GET /api/v1/databases/replica-actions",
		"DELETE /api/v1/databases/replica-actions/:id",
		"POST /api/v1/databases/replicas/:id/pause-apply",
		"POST /api/v1/databases/replicas/:id/resume-apply",
		"GET /api/v1/databases/backup-tasks",
		"POST /api/v1/databases/backup-policies/:id/run-full",
		"POST /api/v1/databases/restore-plans/:id/run",
		"GET /api/v1/databases/inspection-reports",
		"POST /api/v1/databases/inspection-reports",
	}
	for _, route := range retired {
		if _, ok := routes[route]; ok {
			t.Errorf("retired route is still registered: %s", route)
		}
	}

	retained := []string{
		"GET /api/v1/databases/overview",
		"GET /api/v1/databases/monitoring",
		"GET /api/v1/databases/replicas",
		"POST /api/v1/databases/replicas/mark",
		"DELETE /api/v1/databases/replicas/:id",
		"POST /api/v1/databases/replication-checks/batch",
		"GET /api/v1/databases/replication-checks",
		"GET /api/v1/databases/instances/:id/replicas",
		"GET /api/v1/databases/instances/:id/replication-status",
		"POST /api/v1/databases/instances/:id/replication-check",
		"GET /api/v1/databases/instances/:id/workbench",
	}
	for _, route := range retained {
		if _, ok := routes[route]; !ok {
			t.Errorf("required database route is not registered: %s", route)
		}
	}
}

func TestDatabaseUIPermissionsOmitRetiredReplicaActions(t *testing.T) {
	for _, key := range []string{"replicaIncidentGuide", "replicaPauseApply", "replicaResumeApply", "tabBackup", "tabInspection", "backupRun", "restoreRun", "inspectionRun"} {
		if _, ok := databaseUIPermissionCodes[key]; ok {
			t.Errorf("retired UI permission is still exposed: %s", key)
		}
	}
}

func TestDatabaseUIPermissionsExposeTabViewPermissions(t *testing.T) {
	expected := map[string]string{
		"tabInstances":   permDatabaseInstanceView,
		"tabPermissions": rbacbiz.ActionDatabasePermissionsManage,
		"tabSchemas":     permDatabaseMetadataView,
		"tabQuery":       permDatabaseQueryExecute,
		"tabDiagnosis":   permDatabaseDiagnosisView,
		"tabTopology":    permDatabaseTopologyView,
		"tabAudit":       permDatabaseAuditView,
	}
	for key, code := range expected {
		if got := databaseUIPermissionCodes[key]; got != code {
			t.Errorf("unexpected permission for %s: got %q want %q", key, got, code)
		}
	}
	for _, key := range []string{"instancePermissionView", "instancePermissionManage", "instanceObjectPermissionUI"} {
		if got := databaseUIPermissionCodes[key]; got != rbacbiz.ActionDatabasePermissionsManage {
			t.Errorf("unexpected database permission for %s: %q", key, got)
		}
	}
	if got := databaseUIPermissionCodes["systemConfigManage"]; got != rbacbiz.ActionPlatformAdminister {
		t.Errorf("unexpected database configuration write permission: %q", got)
	}
}
