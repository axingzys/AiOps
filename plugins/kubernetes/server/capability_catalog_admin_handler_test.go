// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

const capabilityCatalogHandlerUID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

type capabilityCatalogAdminUseCaseStub struct {
	createFn     func(k8sservice.CapabilityRepositoryCreateRequest) (k8sservice.CapabilityCatalogRepositoryPayload, error)
	updateFn     func(k8sservice.CapabilityRepositoryUpdateRequest) (k8sservice.CapabilityCatalogRepositoryPayload, error)
	blockFn      func(k8sservice.CapabilityPackageVersionStatusRequest) (k8sservice.CapabilityCatalogPackageVersionStatusPayload, error)
	unblockFn    func(k8sservice.CapabilityPackageVersionStatusRequest) (k8sservice.CapabilityCatalogPackageVersionStatusPayload, error)
	createCalls  int
	updateCalls  int
	blockCalls   int
	unblockCalls int
}

func (stub *capabilityCatalogAdminUseCaseStub) CreateRepository(_ context.Context, request k8sservice.CapabilityRepositoryCreateRequest) (k8sservice.CapabilityCatalogRepositoryPayload, error) {
	stub.createCalls++
	if stub.createFn == nil {
		return k8sservice.CapabilityCatalogRepositoryPayload{}, errors.New("unexpected create")
	}
	return stub.createFn(request)
}

func (stub *capabilityCatalogAdminUseCaseStub) UpdateRepository(_ context.Context, request k8sservice.CapabilityRepositoryUpdateRequest) (k8sservice.CapabilityCatalogRepositoryPayload, error) {
	stub.updateCalls++
	if stub.updateFn == nil {
		return k8sservice.CapabilityCatalogRepositoryPayload{}, errors.New("unexpected update")
	}
	return stub.updateFn(request)
}

func (stub *capabilityCatalogAdminUseCaseStub) BlockPackageVersion(_ context.Context, request k8sservice.CapabilityPackageVersionStatusRequest) (k8sservice.CapabilityCatalogPackageVersionStatusPayload, error) {
	stub.blockCalls++
	if stub.blockFn == nil {
		return k8sservice.CapabilityCatalogPackageVersionStatusPayload{}, errors.New("unexpected block")
	}
	return stub.blockFn(request)
}

func (stub *capabilityCatalogAdminUseCaseStub) UnblockPackageVersion(_ context.Context, request k8sservice.CapabilityPackageVersionStatusRequest) (k8sservice.CapabilityCatalogPackageVersionStatusPayload, error) {
	stub.unblockCalls++
	if stub.unblockFn == nil {
		return k8sservice.CapabilityCatalogPackageVersionStatusPayload{}, errors.New("unexpected unblock")
	}
	return stub.unblockFn(request)
}

type capabilitySecretOptionsUseCaseStub struct {
	fn    func(k8sservice.CapabilitySecretReferenceOptionsQuery) (k8sservice.CapabilitySecretReferenceOptionsPayload, error)
	calls int
}

func (stub *capabilitySecretOptionsUseCaseStub) List(_ context.Context, query k8sservice.CapabilitySecretReferenceOptionsQuery) (k8sservice.CapabilitySecretReferenceOptionsPayload, error) {
	stub.calls++
	if stub.fn == nil {
		return k8sservice.CapabilitySecretReferenceOptionsPayload{}, errors.New("unexpected secret option list")
	}
	return stub.fn(query)
}

func TestCapabilityCatalogAdminHandlerCreateAndUpdateEnforceCASAndStrictJSON(t *testing.T) {
	stub := &capabilityCatalogAdminUseCaseStub{}
	stub.createFn = func(request k8sservice.CapabilityRepositoryCreateRequest) (k8sservice.CapabilityCatalogRepositoryPayload, error) {
		if request.ClusterID != 20 || request.ActorID != 7 || request.ActorName != "catalog-admin" || !request.IfNoneMatch || request.Input.RepositoryKey != "internal-loki" {
			t.Fatalf("create request=%+v", request)
		}
		return catalogHandlerRepositoryPayload(), nil
	}
	stub.updateFn = func(request k8sservice.CapabilityRepositoryUpdateRequest) (k8sservice.CapabilityCatalogRepositoryPayload, error) {
		if request.RepositoryUID != capabilityCatalogHandlerUID || request.IfMatch != "opaque_catalog_etag" || request.Input.DisplayName == nil || *request.Input.DisplayName != "Internal Loki 2" {
			t.Fatalf("update request=%+v", request)
		}
		return catalogHandlerRepositoryPayload(), nil
	}
	router := newCapabilityCatalogAdminHandlerRouter(stub, nil)
	createBody := `{"schemaVersion":"capability-v2","repositoryKey":"internal-loki","displayName":"Internal Loki","repositoryType":"helm-oci","url":"oci://registry.kind.test/opshub","trustPolicy":{"requireDigest":true,"requireProvenance":false,"requireOciSignature":true,"requireSbom":true,"blockUnknownSeverity":true,"allowedSignerIdentities":[]}}`
	request := httptest.NewRequest(http.MethodPost, "/capability-catalog/repositories?clusterId=20", strings.NewReader(createBody))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("If-None-Match", "*")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated || recorder.Header().Get("ETag") != `"opaque_catalog_etag"` || recorder.Header().Get("Cache-Control") != "no-store" || !strings.Contains(recorder.Body.String(), `"schemaVersion":"capability-v2"`) {
		t.Fatalf("create status=%d headers=%v body=%s", recorder.Code, recorder.Header(), recorder.Body.String())
	}

	request = httptest.NewRequest(http.MethodPatch, "/capability-catalog/repositories/"+capabilityCatalogHandlerUID+"?clusterId=20", strings.NewReader(`{"schemaVersion":"capability-v2","displayName":"Internal Loki 2"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("If-Match", `"opaque_catalog_etag"`)
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || stub.updateCalls != 1 {
		t.Fatalf("update status=%d calls=%d body=%s", recorder.Code, stub.updateCalls, recorder.Body.String())
	}

	request = httptest.NewRequest(http.MethodPatch, "/capability-catalog/repositories/"+capabilityCatalogHandlerUID+"?clusterId=20", strings.NewReader(`{"unknown":true}`))
	request.Header.Set("If-Match", `"opaque_catalog_etag"`)
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"code":"INVALID_CATALOG_REQUEST"`) || stub.updateCalls != 1 {
		t.Fatalf("strict JSON status=%d calls=%d body=%s", recorder.Code, stub.updateCalls, recorder.Body.String())
	}
}

func TestCapabilityCatalogAdminHandlerBlockAndUnblockAreBothWired(t *testing.T) {
	stub := &capabilityCatalogAdminUseCaseStub{}
	stub.blockFn = func(request k8sservice.CapabilityPackageVersionStatusRequest) (k8sservice.CapabilityCatalogPackageVersionStatusPayload, error) {
		if request.VersionUID != capabilityCatalogHandlerUID || request.IfMatch != "opaque_catalog_etag" {
			t.Fatalf("block request=%+v", request)
		}
		return catalogHandlerVersionPayload(model.PackageLifecycleStatusBlocked), nil
	}
	stub.unblockFn = func(request k8sservice.CapabilityPackageVersionStatusRequest) (k8sservice.CapabilityCatalogPackageVersionStatusPayload, error) {
		if request.VersionUID != capabilityCatalogHandlerUID || request.IfMatch != "opaque_catalog_etag" {
			t.Fatalf("unblock request=%+v", request)
		}
		return catalogHandlerVersionPayload(model.PackageLifecycleStatusActive), nil
	}
	router := newCapabilityCatalogAdminHandlerRouter(stub, nil)
	for _, test := range []struct {
		path   string
		status model.PackageLifecycleStatus
	}{
		{path: "/capability-catalog/versions/" + capabilityCatalogHandlerUID + "/actions/block?clusterId=20", status: model.PackageLifecycleStatusBlocked},
		{path: "/capability-catalog/versions/" + capabilityCatalogHandlerUID + "/actions/unblock?clusterId=20", status: model.PackageLifecycleStatusActive},
	} {
		request := httptest.NewRequest(http.MethodPost, test.path, nil)
		request.Header.Set("If-Match", `"opaque_catalog_etag"`)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"status":"`+string(test.status)+`"`) {
			t.Fatalf("%s status=%d body=%s", test.path, recorder.Code, recorder.Body.String())
		}
	}
	if stub.blockCalls != 1 || stub.unblockCalls != 1 {
		t.Fatalf("block=%d unblock=%d", stub.blockCalls, stub.unblockCalls)
	}
}

func TestCapabilityCatalogAdminHandlerMapsPreconditionsConflictsAndFailClosed(t *testing.T) {
	stub := &capabilityCatalogAdminUseCaseStub{blockFn: func(k8sservice.CapabilityPackageVersionStatusRequest) (k8sservice.CapabilityCatalogPackageVersionStatusPayload, error) {
		return k8sservice.CapabilityCatalogPackageVersionStatusPayload{}, k8sservice.ErrCapabilityCatalogAdminStateConflict
	}}
	router := newCapabilityCatalogAdminHandlerRouter(stub, nil)
	tests := []struct {
		name       string
		header     string
		wantStatus int
		wantCode   string
	}{
		{name: "missing", wantStatus: http.StatusPreconditionRequired, wantCode: "ETAG_REQUIRED"},
		{name: "unquoted", header: "opaque_catalog_etag", wantStatus: http.StatusBadRequest, wantCode: "INVALID_ETAG"},
		{name: "state conflict", header: `"opaque_catalog_etag"`, wantStatus: http.StatusConflict, wantCode: "CATALOG_STATE_CONFLICT"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/capability-catalog/versions/"+capabilityCatalogHandlerUID+"/actions/block?clusterId=20", nil)
			if test.header != "" {
				request.Header.Set("If-Match", test.header)
			}
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)
			if recorder.Code != test.wantStatus || !strings.Contains(recorder.Body.String(), `"code":"`+test.wantCode+`"`) {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}

	nilRouter := newCapabilityCatalogAdminHandlerRouter(nil, nil)
	request := httptest.NewRequest(http.MethodPost, "/capability-catalog/versions/"+capabilityCatalogHandlerUID+"/actions/block?clusterId=20", nil)
	request.Header.Set("If-Match", `"opaque_catalog_etag"`)
	recorder := httptest.NewRecorder()
	nilRouter.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden || !strings.Contains(recorder.Body.String(), `"code":"MANAGED_WRITES_DISABLED"`) {
		t.Fatalf("fail closed status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestCapabilityCatalogAdminHandlerListsRepeatedProviderQueryWithoutSecretMaterial(t *testing.T) {
	secretStub := &capabilitySecretOptionsUseCaseStub{fn: func(query k8sservice.CapabilitySecretReferenceOptionsQuery) (k8sservice.CapabilitySecretReferenceOptionsPayload, error) {
		if query.ClusterID != 20 || query.ActorID != 7 || query.RepositoryKey != "internal-loki" || query.PackageKey != "opshub-logging" || query.Namespace != "observability" || query.Purpose != "installation.object-storage" || len(query.Providers) != 2 {
			t.Fatalf("query=%+v", query)
		}
		return k8sservice.CapabilitySecretReferenceOptionsPayload{
			SchemaVersion: capability.SchemaVersion,
			Items: []k8sservice.CapabilitySecretReferenceOption{{
				Reference: "opshub-secret://tenants/tenant-a/secrets/loki?version=7", DisplayName: "lo••••ki",
				Provider: capability.SecretProviderOpsHub, Purpose: query.Purpose,
				Scope: k8sservice.CapabilitySecretReferenceScope{Type: "tenant"},
			}},
		}, nil
	}}
	router := newCapabilityCatalogAdminHandlerRouter(nil, secretStub)
	path := "/clusters/20/secret-reference-options?repositoryKey=internal-loki&packageKey=opshub-logging&namespace=observability&purpose=installation.object-storage&provider=opshub-secret&provider=k8s-secret"
	request := httptest.NewRequest(http.MethodGet, path, nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || recorder.Header().Get("Cache-Control") != "no-store" || !strings.Contains(recorder.Body.String(), `"schemaVersion":"capability-v2"`) || strings.Contains(recorder.Body.String(), "password") {
		t.Fatalf("status=%d headers=%v body=%s", recorder.Code, recorder.Header(), recorder.Body.String())
	}
}

func TestCapabilityCatalogAdminHandlerRejectsAmbiguousClusterAndUnknownSecretQuery(t *testing.T) {
	router := newCapabilityCatalogAdminHandlerRouter(&capabilityCatalogAdminUseCaseStub{}, &capabilitySecretOptionsUseCaseStub{})
	request := httptest.NewRequest(http.MethodPost, "/capability-catalog/repositories?clusterId=20&clusterId=21", strings.NewReader(`{}`))
	request.Header.Set("If-None-Match", "*")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"code":"INVALID_CLUSTER_SCOPE"`) {
		t.Fatalf("ambiguous cluster status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/clusters/20/secret-reference-options?unknown=true", nil)
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"code":"INVALID_CATALOG_REQUEST"`) {
		t.Fatalf("unknown query status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func newCapabilityCatalogAdminHandlerRouter(catalog capabilityCatalogAdminUseCase, secrets capabilitySecretReferenceOptionsUseCase) *gin.Engine {
	gin.SetMode(gin.TestMode)
	handler := newCapabilityCatalogAdminHandlerForTest(catalog, secrets, func(context.Context, uint, uint) error { return nil }, func() time.Time {
		return time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	})
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", uint(7))
		c.Set("username", "catalog-admin")
		c.Next()
	})
	router.POST("/capability-catalog/repositories", handler.CreateRepository)
	router.PATCH("/capability-catalog/repositories/:id", handler.UpdateRepository)
	router.POST("/capability-catalog/versions/:versionId/actions/block", handler.BlockPackageVersion)
	router.POST("/capability-catalog/versions/:versionId/actions/unblock", handler.UnblockPackageVersion)
	router.GET("/clusters/:clusterId/secret-reference-options", handler.ListSecretReferenceOptions)
	return router
}

func catalogHandlerRepositoryPayload() k8sservice.CapabilityCatalogRepositoryPayload {
	return k8sservice.CapabilityCatalogRepositoryPayload{SchemaVersion: capability.SchemaVersion, Repository: k8sservice.CapabilityCatalogRepositoryView{
		ID: capabilityCatalogHandlerUID, Key: "internal-loki", DisplayName: "Internal Loki", Type: model.RepositoryTypeHelmOCI,
		URL: "oci://registry.kind.test/opshub", Enabled: true, SyncStatus: model.RepositorySyncStatusNeverSynced, ETag: "opaque_catalog_etag", UpdatedAt: "2026-09-05T12:00:00Z",
	}}
}

func catalogHandlerVersionPayload(status model.PackageLifecycleStatus) k8sservice.CapabilityCatalogPackageVersionStatusPayload {
	return k8sservice.CapabilityCatalogPackageVersionStatusPayload{SchemaVersion: capability.SchemaVersion, Version: k8sservice.CapabilityCatalogPackageVersionStatus{
		ID: capabilityCatalogHandlerUID, PackageKey: "opshub-logging", RepositoryKey: "internal-loki", Version: "0.2.0",
		ArtifactDigest: strings.Repeat("a", 64), Status: status, ETag: "opaque_catalog_etag", UpdatedAt: "2026-09-05T12:00:00Z",
	}}
}
