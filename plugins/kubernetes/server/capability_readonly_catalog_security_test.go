// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"k8s.io/client-go/kubernetes"
)

func TestCapabilityV2CatalogDeniesActorBeforeResolvingObserver(t *testing.T) {
	observer := &capabilityReadOnlyExecutorResolverStub{}
	handler := &AddonHandler{
		capabilityObserver: observer,
		checkCapabilityAccess: func(context.Context, uint, uint) error {
			return errCapabilityV2ClusterReadDenied
		},
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", uint(77))
		c.Next()
	})
	router.GET("/clusters/:id/capabilities", handler.ListCapabilitiesV2)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/clusters/20/capabilities", nil))
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if observer.calls != 0 {
		t.Fatalf("denied actor reached observer resolver: calls=%d", observer.calls)
	}
}

func TestLegacyAddonCatalogDeniesActorBeforeResolvingObserver(t *testing.T) {
	observer := &capabilityReadOnlyExecutorResolverStub{}
	handler := &AddonHandler{
		capabilityObserver: observer,
		checkCapabilityAccess: func(context.Context, uint, uint) error {
			return errCapabilityV2ClusterReadDenied
		},
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", uint(77))
		c.Next()
	})
	router.GET("/clusters/:id/addons", handler.ListAddons)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/clusters/20/addons", nil))
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if observer.calls != 0 {
		t.Fatalf("denied legacy catalog actor reached observer resolver: calls=%d", observer.calls)
	}
}

func TestCanonicalWorkbenchMiddlewareEnforcesProductAndClusterAccess(t *testing.T) {
	handler := &AddonHandler{checkWorkbenchAccess: func(context.Context, uint, uint) error {
		return errCapabilityV2ClusterReadDenied
	}}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", uint(77))
		c.Next()
	})
	handled := false
	group := router.Group("/clusters/:id/logging-workbench")
	group.Use(handler.requireCapabilityWorkbenchReadAccess)
	group.GET("/status", func(c *gin.Context) { handled = true; c.Status(http.StatusOK) })
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/clusters/20/logging-workbench/status", nil))
	if recorder.Code != http.StatusForbidden || handled {
		t.Fatalf("status=%d handled=%t body=%s", recorder.Code, handled, recorder.Body.String())
	}
}

func TestRejectedLegacyAddonMiddlewareUsesDBAccessBeforeHandler(t *testing.T) {
	observer := &capabilityReadOnlyExecutorResolverStub{}
	handler := &AddonHandler{
		capabilityObserver: observer,
		checkCapabilityAccess: func(context.Context, uint, uint) error {
			return errCapabilityV2ClusterReadDenied
		},
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", uint(77))
		c.Next()
	})
	handled := false
	group := router.Group("/clusters/:id/addons")
	group.Use(handler.requireLegacyAddonCatalogAccess)
	group.POST("/logging/install", func(c *gin.Context) { handled = true; c.Status(http.StatusNotFound) })
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/clusters/20/addons/logging/install", nil))
	if recorder.Code != http.StatusForbidden || handled {
		t.Fatalf("status=%d handled=%t body=%s", recorder.Code, handled, recorder.Body.String())
	}
	if observer.calls != 0 {
		t.Fatalf("rejected legacy route resolved observer: calls=%d", observer.calls)
	}
}

func TestLoggingReadClientNeverFallsBackToActorCredential(t *testing.T) {
	observer := &capabilityReadOnlyExecutorResolverStub{}
	handler := &AddonHandler{capabilityObserver: observer}
	contexts := []context.Context{
		context.Background(),
		context.WithValue(context.Background(), capabilityWorkbenchReadContextKey{}, true),
	}
	for _, ctx := range contexts {
		clientset, err := handler.loggingReadClientset(ctx, 20, 77)
		if clientset != nil || !errors.Is(err, service.ErrCapabilityReadOnlyExecutorUnavailable) {
			t.Fatalf("logging read did not fail closed: clientset=%v err=%v", clientset, err)
		}
	}
	if observer.calls != len(contexts) {
		t.Fatalf("logging read observer calls=%d, want %d", observer.calls, len(contexts))
	}
}

func TestCapabilityObserverFailureProducesTrustworthyUnknown(t *testing.T) {
	now := time.Date(2026, time.September, 5, 9, 0, 0, 0, time.UTC)
	addons := []addonItem{
		{Key: addonKeyMonitoring, Status: addonStatusReady, Configured: true, Health: "Healthy", Freshness: "Fresh", LastDetectedAt: now.Format(time.RFC3339), Actions: p0AllAddonActions()},
		{Key: addonKeyMetricsAPI, Status: addonStatusReady, Configured: true, Health: "Healthy", Freshness: "Fresh", LastDetectedAt: now.Format(time.RFC3339), Actions: p0AllAddonActions()},
	}
	markCapabilityObserverUnavailable(addons, "READONLY_EXECUTOR_UNAVAILABLE", "observer unavailable", now)
	for _, item := range addons {
		if item.Status != "Unknown" || item.Configured || item.Health != "Unknown" || item.Freshness != "Unknown" || item.LastDetectedAt != "" {
			t.Fatalf("observer failure was presented as trusted state: %+v", item)
		}
		p0AssertLegacyWritesDisabled(t, item.Actions)
		if len(item.Conditions) != 1 || item.Conditions[0].Reason != "READONLY_EXECUTOR_UNAVAILABLE" {
			t.Fatalf("missing explicit observer condition: %+v", item.Conditions)
		}
	}
}

func TestCapabilityObserverRejectsIncompleteClientFamiliesBeforeUse(t *testing.T) {
	handler := &AddonHandler{capabilityObserver: incompleteCapabilityReadOnlyExecutorResolverStub{}}
	_, err := handler.resolveCapabilityReadOnlyExecutor(context.Background(), 20)
	if !errors.Is(err, service.ErrCapabilityReadOnlyExecutorUnavailable) {
		t.Fatalf("incomplete observer clients did not fail closed: %v", err)
	}
}

func TestCapabilityCatalogCallGraphCannotEnterLegacyCredentialCreation(t *testing.T) {
	assertFunctionsAvoidSelectors(t, "addon_catalog_snapshot.go", []string{"buildCapabilityCatalogSnapshot"}, map[string]struct{}{
		"GetClientsetForUser": {}, "GetRESTConfigForUser": {}, "GetCachedClientset": {},
		"metricsAPIClients": {}, "buildAddonCatalogSnapshot": {}, "CreateToken": {}, "Secrets": {},
	})
	assertFunctionsAvoidSelectors(t, "metrics_api_addon_handler.go", []string{
		"collectMetricsAPIAddonStatusWithClients", "collectMetricsProviderService", "collectMetricsServerWorkload", "queryMetricsAPI",
	}, map[string]struct{}{
		"Create": {}, "Update": {}, "Patch": {}, "Delete": {}, "CreateToken": {}, "Secrets": {}, "Exec": {},
	})

	parsed, err := parser.ParseFile(token.NewFileSet(), "capability_v2_handler.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	foundSharedProjection := false
	ast.Inspect(parsed, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		switch selector.Sel.Name {
		case "buildCapabilityCatalogProjection":
			foundSharedProjection = true
		case "buildCapabilityCatalogSnapshot", "projectCapabilityDomain":
			t.Error("capability-v2 handler bypasses the shared application projection")
		case "buildAddonCatalogSnapshot":
			t.Error("capability-v2 handler calls the legacy credential-backed snapshot")
		}
		return true
	})
	if !foundSharedProjection {
		t.Fatal("capability-v2 handler does not call the shared application projection")
	}

	assertFunctionsAvoidSelectors(t, "addon_handler.go", []string{"ListAddons"}, map[string]struct{}{
		"GetClientsetForUser": {}, "GetRESTConfigForUser": {}, "GetCachedClientset": {},
		"metricsAPIClients": {}, "collectMetricsAPIAddonStatus": {}, "CreateToken": {}, "Secrets": {},
	})
	parsedLegacy, err := parser.ParseFile(token.NewFileSet(), "addon_handler.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	foundLegacySharedProjection := false
	ast.Inspect(parsedLegacy, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if selector.Sel.Name == "buildCapabilityCatalogProjection" {
			foundLegacySharedProjection = true
		}
		if selector.Sel.Name == "buildCapabilityCatalogSnapshot" || selector.Sel.Name == "projectCapabilityDomain" {
			t.Error("legacy catalog handler bypasses the shared application projection")
		}
		if selector.Sel.Name == "buildAddonCatalogSnapshot" {
			t.Error("legacy catalog handler calls the credential-minting snapshot")
		}
		return true
	})
	if !foundLegacySharedProjection {
		t.Fatal("legacy catalog does not adapt through the shared application projection")
	}
}

func TestCanonicalTrafficWorkbenchUsesReadOnlyObserverWithoutSecretInventory(t *testing.T) {
	forbidden := map[string]struct{}{
		"GetClientsetForUser": {}, "GetRESTConfigForUser": {}, "GetCachedClientset": {},
		"GetCachedMetricsClientset": {}, "GetClusterClientset": {}, "GetClusterRESTConfig": {},
		"NewForConfig": {}, "Secrets": {}, "CreateToken": {},
	}
	assertFunctionsAvoidSelectors(t, "traffic_gateway_addon_handler.go", []string{
		"GetTrafficGatewayWorkbenchOverview", "GetTrafficGatewayWorkbenchTopology",
		"collectTrafficGatewayStateForCapabilityWorkbench", "collectTrafficGatewayState",
		"collectTrafficGatewayStateWithClients",
	}, forbidden)

	routerAST, err := parser.ParseFile(token.NewFileSet(), "router.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	wantRouteHandlers := map[string]string{
		"/overview": "GetTrafficGatewayWorkbenchOverview",
		"/topology": "GetTrafficGatewayWorkbenchTopology",
	}
	foundRouteHandlers := map[string]bool{}
	ast.Inspect(routerAST, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) != 2 {
			return true
		}
		method, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || method.Sel.Name != "GET" {
			return true
		}
		receiver, ok := method.X.(*ast.Ident)
		if !ok || receiver.Name != "trafficGovernanceWorkbench" {
			return true
		}
		path, ok := call.Args[0].(*ast.BasicLit)
		handler, handlerOK := call.Args[1].(*ast.SelectorExpr)
		if !ok || !handlerOK {
			return true
		}
		want := wantRouteHandlers[strings.Trim(path.Value, `"`)]
		if want != "" {
			if handler.Sel.Name != want {
				t.Errorf("canonical route %s uses %s, want %s", path.Value, handler.Sel.Name, want)
			} else {
				foundRouteHandlers[want] = true
			}
		}
		return true
	})
	for _, handler := range wantRouteHandlers {
		if !foundRouteHandlers[handler] {
			t.Errorf("canonical traffic route does not use %s", handler)
		}
	}
}

func TestCanonicalLoggingWorkbenchGETsAvoidActorCredentialResolver(t *testing.T) {
	assertFunctionsAvoidSelectors(t, "logging_addon_handler.go", []string{"GetLoggingStatus"}, map[string]struct{}{
		"GetClientsetForUser": {}, "GetRESTConfigForUser": {}, "GetCachedClientset": {}, "CreateToken": {}, "Secrets": {},
	})
	assertFunctionsAvoidSelectors(t, "logging_addon_p02_handler.go", []string{
		"GetLoggingShare", "ListLoggingHistory", "StreamLoggingTailSession",
	}, map[string]struct{}{
		"GetClientsetForUser": {}, "GetRESTConfigForUser": {}, "GetCachedClientset": {}, "CreateToken": {}, "Secrets": {},
	})
}

func TestCapabilityAddonRouteGroupsUseRequiredAccessMiddleware(t *testing.T) {
	parsed, err := parser.ParseFile(token.NewFileSet(), "router.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	wanted := map[string]string{
		"loggingWorkbench":           "requireLoggingWorkbenchReadAccess",
		"trafficGovernanceWorkbench": "requireTrafficGovernanceWorkbenchReadAccess",
		"monitoring":                 "requireCapabilityWorkbenchReadAccess",
	}
	found := map[string]bool{}
	ast.Inspect(parsed, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return true
		}
		method, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || method.Sel.Name != "Use" {
			return true
		}
		receiver, ok := method.X.(*ast.Ident)
		if !ok {
			return true
		}
		expected, tracked := wanted[receiver.Name]
		if !tracked {
			return true
		}
		middleware, ok := call.Args[0].(*ast.SelectorExpr)
		if ok && middleware.Sel.Name == expected {
			found[receiver.Name] = true
		}
		return true
	})
	for group, middleware := range wanted {
		if !found[group] {
			t.Errorf("route group %s lacks %s middleware", group, middleware)
		}
	}
}

func TestCapabilityV2ClusterAccessRequiresProductRoleAndClusterGrant(t *testing.T) {
	tests := []struct {
		name              string
		username          string
		roles             []string
		credentialCount   int64
		bindingCount      int64
		wantAllowed       bool
		expectGrantChecks bool
	}{
		{name: "legacy credential without product role is denied", username: "developer", roles: []string{"developer"}, credentialCount: 1, wantAllowed: false},
		{name: "viewer with active credential is allowed", username: "viewer", roles: []string{"k8s-viewer"}, credentialCount: 1, wantAllowed: true, expectGrantChecks: true},
		{name: "operator with role binding is allowed", username: "operator", roles: []string{"k8s-operator"}, bindingCount: 1, wantAllowed: true, expectGrantChecks: true},
		{name: "viewer without cluster grant is denied", username: "viewer", roles: []string{"k8s-viewer"}, wantAllowed: false, expectGrantChecks: true},
		{name: "admin username without active product role is denied", username: "admin", wantAllowed: false},
		{name: "active platform administrator role has global cluster access", username: "operator", roles: []string{"platform-admin"}, wantAllowed: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			database, mock, closeDatabase := capabilityAccessMockDatabase(t)
			defer closeDatabase()
			mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `k8s_clusters` WHERE id = ? AND is_deleted = 0")).WithArgs(uint(20)).
				WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(1))
			mock.ExpectQuery("SELECT username FROM `sys_user` WHERE id = \\? AND status = 1 AND deleted_at IS NULL LIMIT \\?").
				WithArgs(uint(77), 1).WillReturnRows(sqlmock.NewRows([]string{"username"}).AddRow(test.username))
			roleRows := sqlmock.NewRows([]string{"code"})
			for _, role := range test.roles {
				roleRows.AddRow(role)
			}
			mock.ExpectQuery("SELECT roles.code FROM sys_role AS roles JOIN sys_user_role AS memberships ON memberships.role_id = roles.id WHERE memberships.user_id = \\? AND roles.status = 1 AND roles.deleted_at IS NULL ORDER BY roles.code ASC").
				WithArgs(uint(77)).WillReturnRows(roleRows)
			if test.expectGrantChecks {
				mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `k8s_user_kube_configs` WHERE cluster_id = ? AND user_id = ? AND is_active = 1")).
					WithArgs(uint(20), uint(77)).WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(test.credentialCount))
				if test.credentialCount == 0 {
					mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `k8s_user_role_bindings` WHERE cluster_id = ? AND user_id = ?")).
						WithArgs(uint(20), uint(77)).WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(test.bindingCount))
				}
			}
			err := checkCapabilityV2ClusterReadAccess(context.Background(), database, 20, 77)
			if (err == nil) != test.wantAllowed {
				t.Fatalf("allowed=%t err=%v", err == nil, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCapabilityV2ClusterAccessRejectsDeletedClusterBeforeRoleLookup(t *testing.T) {
	database, mock, closeDatabase := capabilityAccessMockDatabase(t)
	defer closeDatabase()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `k8s_clusters` WHERE id = ? AND is_deleted = 0")).
		WithArgs(uint(20)).WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(0))
	if err := checkCapabilityV2ClusterReadAccess(context.Background(), database, 20, 77); !errors.Is(err, errCapabilityV2ClusterReadDenied) {
		t.Fatalf("deleted cluster was not denied: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCapabilityWorkbenchAccessRequiresExplicitClusterWideGrant(t *testing.T) {
	tests := []struct {
		name              string
		username          string
		productRoles      []string
		grants            [][2]string
		wantAllowed       bool
		expectGrants      bool
		revokedCredential bool
	}{
		{name: "active kubeconfig alone is not authority", username: "viewer", productRoles: []string{"k8s-viewer"}, expectGrants: true},
		{name: "namespaced grant is excluded", username: "viewer", productRoles: []string{"k8s-viewer"}, expectGrants: true},
		{name: "Role type is rejected even with viewer name", username: "viewer", productRoles: []string{"k8s-viewer"}, grants: [][2]string{{"Role", "cluster-viewer"}}, expectGrants: true},
		{name: "uncontrolled ClusterRole is rejected", username: "viewer", productRoles: []string{"k8s-viewer"}, grants: [][2]string{{"ClusterRole", "view-cluster-rbac"}}, expectGrants: true},
		{name: "v2 cluster viewer is allowed", username: "viewer", productRoles: []string{"k8s-viewer"}, grants: [][2]string{{"ClusterRole", "opshub-v2-cluster-viewer"}}, wantAllowed: true, expectGrants: true},
		{name: "v2 cluster admin is allowed", username: "operator", productRoles: []string{"k8s-operator"}, grants: [][2]string{{"ClusterRole", "opshub-v2-cluster-admin"}}, wantAllowed: true, expectGrants: true},
		{name: "revoked credential rejects retained v2 cluster grant", username: "viewer", productRoles: []string{"k8s-viewer"}, grants: [][2]string{{"ClusterRole", "opshub-v2-cluster-viewer"}}, expectGrants: true, revokedCredential: true},
		{name: "v2 namespace role does not grant cluster reports", username: "viewer", productRoles: []string{"k8s-viewer"}, grants: [][2]string{{"ClusterRole", "opshub-v2-namespace-viewer"}}, expectGrants: true},
		{name: "controlled cluster viewer is allowed", username: "viewer", productRoles: []string{"k8s-viewer"}, grants: [][2]string{{"ClusterRole", "cluster-viewer"}}, wantAllowed: true, expectGrants: true},
		{name: "controlled cluster admin is allowed", username: "operator", productRoles: []string{"k8s-operator"}, grants: [][2]string{{"ClusterRole", "cluster-admin"}}, wantAllowed: true, expectGrants: true},
		{name: "admin username without active product role is rejected", username: "admin"},
		{name: "active platform administrator role is allowed without a grant", username: "operator", productRoles: []string{"platform-admin"}, wantAllowed: true},
		{name: "cluster grant without product role is rejected", username: "developer", productRoles: []string{"developer"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			database, mock, closeDatabase := capabilityAccessMockDatabase(t)
			defer closeDatabase()
			mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `k8s_clusters` WHERE id = ? AND is_deleted = 0")).WithArgs(uint(20)).
				WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(1))
			mock.ExpectQuery("SELECT username FROM `sys_user` WHERE id = \\? AND status = 1 AND deleted_at IS NULL LIMIT \\?").
				WithArgs(uint(77), 1).WillReturnRows(sqlmock.NewRows([]string{"username"}).AddRow(test.username))
			roleRows := sqlmock.NewRows([]string{"code"})
			for _, role := range test.productRoles {
				roleRows.AddRow(role)
			}
			mock.ExpectQuery("SELECT roles.code FROM sys_role AS roles JOIN sys_user_role AS memberships ON memberships.role_id = roles.id WHERE memberships.user_id = \\? AND roles.status = 1 AND roles.deleted_at IS NULL ORDER BY roles.code ASC").
				WithArgs(uint(77)).WillReturnRows(roleRows)
			if test.expectGrants {
				credentialCount := 1
				if test.revokedCredential {
					credentialCount = 0
				}
				mock.ExpectQuery("SELECT count.*FROM `k8s_user_kube_configs`.*is_active = 1 AND revoked_at IS NULL AND service_account <> ''").
					WithArgs(uint(20), uint(77)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(credentialCount))
			}
			if test.expectGrants && !test.revokedCredential {
				grantRows := sqlmock.NewRows([]string{"role_type", "role_name"})
				for _, grant := range test.grants {
					grantRows.AddRow(grant[0], grant[1])
				}
				mock.ExpectQuery(regexp.QuoteMeta("SELECT role_type, role_name FROM `k8s_user_role_bindings` WHERE cluster_id = ? AND user_id = ? AND role_namespace = ''")).
					WithArgs(uint(20), uint(77)).WillReturnRows(grantRows)
			}
			err := checkCapabilityWorkbenchClusterWideReadAccess(context.Background(), database, 20, 77)
			if (err == nil) != test.wantAllowed {
				t.Fatalf("allowed=%t err=%v", err == nil, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func assertFunctionsAvoidSelectors(t *testing.T, filename string, names []string, forbidden map[string]struct{}) {
	t.Helper()
	parsed, err := parser.ParseFile(token.NewFileSet(), filename, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	wanted := make(map[string]struct{}, len(names))
	for _, name := range names {
		wanted[name] = struct{}{}
	}
	found := make(map[string]bool, len(names))
	for _, declaration := range parsed.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if _, ok := wanted[function.Name.Name]; !ok {
			continue
		}
		found[function.Name.Name] = true
		ast.Inspect(function.Body, func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if ok {
				if _, blocked := forbidden[selector.Sel.Name]; blocked {
					t.Errorf("%s.%s invokes forbidden selector %s", filename, function.Name.Name, selector.Sel.Name)
				}
			}
			return true
		})
	}
	for _, name := range names {
		if !found[name] {
			t.Errorf("function %s was not found in %s", name, filename)
		}
	}
}

func capabilityAccessMockDatabase(t *testing.T) (*gorm.DB, sqlmock.Sqlmock, func()) {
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

type capabilityReadOnlyExecutorResolverStub struct {
	calls int
}

type legacyAddonFunctionFacts struct {
	file      string
	callees   map[string]struct{}
	forbidden map[string]struct{}
}

type incompleteCapabilityReadOnlyExecutorResolverStub struct{}

func (incompleteCapabilityReadOnlyExecutorResolverStub) ResolveCapabilityReadOnlyExecutor(context.Context, uint64) (service.CapabilityReadOnlyExecutor, error) {
	return service.CapabilityReadOnlyExecutor{
		ClusterUID: "cluster-uid",
		Executor: capability.ExecutorIdentity{
			Ref: "kubeconfig://readonly/test", CredentialVersion: "v1",
		},
		Kubernetes: &kubernetes.Clientset{},
	}, nil
}

func (stub *capabilityReadOnlyExecutorResolverStub) ResolveCapabilityReadOnlyExecutor(context.Context, uint64) (service.CapabilityReadOnlyExecutor, error) {
	stub.calls++
	return service.CapabilityReadOnlyExecutor{}, service.ErrCapabilityReadOnlyExecutorUnavailable
}
