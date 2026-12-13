package server

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

type capabilityV2ReadUseCaseStub struct {
	capabilityV2ReadUseCase
	listInstallationsCalls int
	listRevisionsCalls     int
	listInstallations      func(context.Context, uint64, capability.ListQuery) (capability.PagedInstallationPayload, error)
	getInstallation        func(context.Context, uint64, string) (capability.InstallationDetailPayload, error)
	listRevisions          func(context.Context, uint64, string, capability.ListQuery) (capability.PagedRevisionPayload, error)
	getRevision            func(context.Context, uint64, string, string) (capability.RevisionDetailPayload, error)
	getRecoveryHold        func(context.Context, uint64, string) (capability.RecoveryHoldPayload, error)
	getDiff                func(context.Context, uint64, string) (capability.InstallationDiffPayload, error)
	listPackages           func(context.Context, capability.ListQuery) (k8sservice.PagedPackagePayload, error)
}

func (s *capabilityV2ReadUseCaseStub) ListInstallations(
	ctx context.Context,
	clusterID uint64,
	query capability.ListQuery,
) (capability.PagedInstallationPayload, error) {
	s.listInstallationsCalls++
	if s.listInstallations == nil {
		return capability.PagedInstallationPayload{}, nil
	}
	return s.listInstallations(ctx, clusterID, query)
}

func (s *capabilityV2ReadUseCaseStub) GetInstallation(
	ctx context.Context,
	clusterID uint64,
	uid string,
) (capability.InstallationDetailPayload, error) {
	return s.getInstallation(ctx, clusterID, uid)
}

func (s *capabilityV2ReadUseCaseStub) ListInstallationRevisions(
	ctx context.Context,
	clusterID uint64,
	installationUID string,
	query capability.ListQuery,
) (capability.PagedRevisionPayload, error) {
	s.listRevisionsCalls++
	if s.listRevisions == nil {
		return capability.PagedRevisionPayload{}, nil
	}
	return s.listRevisions(ctx, clusterID, installationUID, query)
}

func (s *capabilityV2ReadUseCaseStub) GetInstallationRevision(
	ctx context.Context,
	clusterID uint64,
	installationUID string,
	revisionUID string,
) (capability.RevisionDetailPayload, error) {
	return s.getRevision(ctx, clusterID, installationUID, revisionUID)
}

func (s *capabilityV2ReadUseCaseStub) GetInstallationRecoveryHold(
	ctx context.Context,
	clusterID uint64,
	installationUID string,
) (capability.RecoveryHoldPayload, error) {
	return s.getRecoveryHold(ctx, clusterID, installationUID)
}

func (s *capabilityV2ReadUseCaseStub) GetInstallationDiff(
	ctx context.Context,
	clusterID uint64,
	installationUID string,
) (capability.InstallationDiffPayload, error) {
	return s.getDiff(ctx, clusterID, installationUID)
}

func (s *capabilityV2ReadUseCaseStub) ListPackages(
	ctx context.Context,
	query capability.ListQuery,
) (k8sservice.PagedPackagePayload, error) {
	return s.listPackages(ctx, query)
}

func TestCapabilityV2ReadHandlerDeniesClusterBeforeReadingDomainData(t *testing.T) {
	reader := &capabilityV2ReadUseCaseStub{}
	accessCalls := 0
	handler := newCapabilityV2ReadHandlerForTest(reader, func(context.Context, uint, uint) error {
		accessCalls++
		return errCapabilityV2ClusterReadDenied
	})

	recorder := serveCapabilityV2ReadRequest(http.MethodGet, "/clusters/20/installations", func(c *gin.Context) {
		handler.ListInstallations(c)
	})
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", recorder.Code, recorder.Body.String())
	}
	if accessCalls != 1 || reader.listInstallationsCalls != 0 {
		t.Fatalf("access calls=%d, repository reads=%d; authorization must run first", accessCalls, reader.listInstallationsCalls)
	}
	if !strings.Contains(recorder.Body.String(), `"code":"CLUSTER_ACCESS_DENIED"`) {
		t.Fatalf("missing stable access error: %s", recorder.Body.String())
	}
}

func TestCapabilityV2ReadHandlerRejectsUnknownEnum(t *testing.T) {
	reader := &capabilityV2ReadUseCaseStub{}
	handler := newCapabilityV2ReadHandlerForTest(reader, func(context.Context, uint, uint) error { return nil })

	recorder := serveCapabilityV2ReadRequest(
		http.MethodGet,
		"/clusters/20/installations?lifecycleStatus=FutureState",
		func(c *gin.Context) { handler.ListInstallations(c) },
	)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", recorder.Code, recorder.Body.String())
	}
	if reader.listInstallationsCalls != 0 || !strings.Contains(recorder.Body.String(), `"code":"INVALID_QUERY_FILTER"`) {
		t.Fatalf("unknown enum reached service or lacked stable error: %s", recorder.Body.String())
	}
}

func TestCapabilityV2RevisionHandlerRejectsUnknownQueryBeforeReading(t *testing.T) {
	reader := &capabilityV2ReadUseCaseStub{}
	handler := newCapabilityV2ReadHandlerForTest(reader, func(context.Context, uint, uint) error { return nil })
	target := "/clusters/20/installations/01ARZ3NDEKTSV4RRFFQ69G5FAV/revisions?state=Future"
	recorder := serveCapabilityV2ReadRequest(http.MethodGet, target, func(c *gin.Context) {
		handler.ListInstallationRevisions(c)
	})
	if recorder.Code != http.StatusBadRequest || reader.listRevisionsCalls != 0 {
		t.Fatalf("status=%d reads=%d body=%s", recorder.Code, reader.listRevisionsCalls, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"code":"INVALID_QUERY_FILTER"`) {
		t.Fatalf("missing stable query error: %s", recorder.Body.String())
	}
}

func TestCapabilityV2RevisionHandlerValidatesBothPublicUIDs(t *testing.T) {
	reader := &capabilityV2ReadUseCaseStub{}
	handler := newCapabilityV2ReadHandlerForTest(reader, func(context.Context, uint, uint) error { return nil })
	target := "/clusters/20/installations/01ARZ3NDEKTSV4RRFFQ69G5FAV/revisions/not-a-uid"
	recorder := serveCapabilityV2ReadRequest(http.MethodGet, target, func(c *gin.Context) {
		handler.GetInstallationRevision(c)
	})
	if recorder.Code != http.StatusNotFound || !strings.Contains(recorder.Body.String(), `"code":"REVISION_NOT_FOUND"`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestCapabilityV2RevisionHandlerReturnsVersionedPage(t *testing.T) {
	reader := &capabilityV2ReadUseCaseStub{
		listRevisions: func(_ context.Context, clusterID uint64, installationUID string, query capability.ListQuery) (capability.PagedRevisionPayload, error) {
			if clusterID != 20 || installationUID != "01ARZ3NDEKTSV4RRFFQ69G5FAV" || query.Page != 2 || query.PageSize != 5 {
				t.Fatalf("unexpected scoped query: cluster=%d installation=%s query=%#v", clusterID, installationUID, query)
			}
			return capability.PagedRevisionPayload{
				SchemaVersion: capability.SchemaVersion,
				Items:         []capability.RevisionSummary{},
				Page:          query.Page,
				PageSize:      query.PageSize,
			}, nil
		},
	}
	handler := newCapabilityV2ReadHandlerForTest(reader, func(context.Context, uint, uint) error { return nil })
	target := "/clusters/20/installations/01ARZ3NDEKTSV4RRFFQ69G5FAV/revisions?page=2&pageSize=5"
	recorder := serveCapabilityV2ReadRequest(http.MethodGet, target, func(c *gin.Context) {
		handler.ListInstallationRevisions(c)
	})
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"schemaVersion":"capability-v2"`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestCapabilityV2ReadHandlerReturnsQuotedHeaderAndUnquotedBodyETag(t *testing.T) {
	const uid = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
	const etag = "opaque_etag_token"
	reader := &capabilityV2ReadUseCaseStub{
		getInstallation: func(context.Context, uint64, string) (capability.InstallationDetailPayload, error) {
			return capability.InstallationDetailPayload{
				SchemaVersion: capability.SchemaVersion,
				Installation:  capability.InstallationDetail{InstallationSummary: capability.InstallationSummary{ID: uid, ETag: etag}},
			}, nil
		},
	}
	handler := newCapabilityV2ReadHandlerForTest(reader, func(context.Context, uint, uint) error { return nil })
	recorder := serveCapabilityV2ReadRequest(http.MethodGet, "/clusters/20/installations/"+uid, func(c *gin.Context) {
		handler.GetInstallation(c)
	})

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("ETag"); got != `"`+etag+`"` {
		t.Fatalf("ETag header = %q", got)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	var envelope struct {
		Data struct {
			SchemaVersion string `json:"schemaVersion"`
			Installation  struct {
				ETag string `json:"etag"`
			} `json:"installation"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Data.SchemaVersion != capability.SchemaVersion || envelope.Data.Installation.ETag != etag {
		t.Fatalf("unexpected response contract: %#v", envelope.Data)
	}
}

func TestCapabilityV2ReadHandlerGlobalPackageListDoesNotRequireClusterClient(t *testing.T) {
	reader := &capabilityV2ReadUseCaseStub{
		listPackages: func(_ context.Context, query capability.ListQuery) (k8sservice.PagedPackagePayload, error) {
			return k8sservice.PagedPackagePayload{
				SchemaVersion: capability.SchemaVersion,
				Items:         []k8sservice.PackageSummary{},
				Page:          query.Page,
				PageSize:      query.PageSize,
			}, nil
		},
	}
	accessCalls := 0
	handler := newCapabilityV2ReadHandlerForTest(reader, func(context.Context, uint, uint) error {
		accessCalls++
		return nil
	})
	recorder := serveCapabilityV2ReadRequest(http.MethodGet, "/capability-catalog/packages", func(c *gin.Context) {
		handler.ListPackages(c)
	})
	if recorder.Code != http.StatusOK || accessCalls != 0 {
		t.Fatalf("status=%d accessCalls=%d body=%s", recorder.Code, accessCalls, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"schemaVersion":"capability-v2"`) {
		t.Fatalf("missing schemaVersion: %s", recorder.Body.String())
	}
}

func TestCapabilityV2ReadHandlerGlobalCatalogRequiresProductRole(t *testing.T) {
	readerCalled := false
	reader := &capabilityV2ReadUseCaseStub{
		listPackages: func(_ context.Context, query capability.ListQuery) (k8sservice.PagedPackagePayload, error) {
			readerCalled = true
			return k8sservice.PagedPackagePayload{}, nil
		},
	}
	handler := newCapabilityV2ReadHandlerForTest(reader, func(context.Context, uint, uint) error { return nil })
	handler.checkProductAccess = func(context.Context, uint) error { return errCapabilityV2ClusterReadDenied }
	recorder := serveCapabilityV2ReadRequest(http.MethodGet, "/capability-catalog/packages", handler.ListPackages)
	if recorder.Code != http.StatusForbidden || readerCalled {
		t.Fatalf("status=%d readerCalled=%t body=%s", recorder.Code, readerCalled, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"code":"PRODUCT_ACCESS_DENIED"`) {
		t.Fatalf("missing product access denial: %s", recorder.Body.String())
	}
}

func TestCapabilityV2ReadHandlerSourceCannotInvokeKubernetesCredentialOrWriteClients(t *testing.T) {
	parsed, err := parser.ParseFile(token.NewFileSet(), "capability_v2_read_handler.go", nil, 0)
	if err != nil {
		t.Fatalf("parse handler source: %v", err)
	}
	forbidden := map[string]struct{}{
		"GetClientsetForUser": {},
		"GetCachedClientset":  {},
		"CreateToken":         {},
		"Create":              {},
		"Update":              {},
		"Patch":               {},
		"Delete":              {},
	}
	ast.Inspect(parsed, func(node ast.Node) bool {
		selector, ok := node.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if _, blocked := forbidden[selector.Sel.Name]; blocked {
			t.Errorf("read handler must not invoke Kubernetes credential/write method %s", selector.Sel.Name)
		}
		return true
	})
}

func serveCapabilityV2ReadRequest(method, target string, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", uint(7))
		c.Next()
	})
	router.Handle(method, "/clusters/:id/installations", handler)
	router.Handle(method, "/clusters/:id/installations/:installationId", handler)
	router.Handle(method, "/clusters/:id/installations/:installationId/revisions", handler)
	router.Handle(method, "/clusters/:id/installations/:installationId/revisions/:revisionId", handler)
	router.Handle(method, "/clusters/:id/installations/:installationId/recovery-hold", handler)
	router.Handle(method, "/clusters/:id/installations/:installationId/diff", handler)
	router.Handle(method, "/capability-catalog/packages", handler)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(method, target, nil)
	router.ServeHTTP(recorder, request)
	return recorder
}
