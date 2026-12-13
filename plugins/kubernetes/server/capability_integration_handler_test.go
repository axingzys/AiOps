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
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

type capabilityIntegrationUseCaseStub struct {
	testFn    func(k8sservice.CapabilityIntegrationTestRequest) (k8sservice.CapabilityIntegrationTestReceiptPayload, error)
	createFn  func(k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error)
	updateFn  func(k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error)
	rebindFn  func(k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error)
	unbindFn  func(k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error)
	testCalls int
	mutations []k8sservice.CapabilityIntegrationMutationRequest
}

func (stub *capabilityIntegrationUseCaseStub) Test(_ context.Context, request k8sservice.CapabilityIntegrationTestRequest) (k8sservice.CapabilityIntegrationTestReceiptPayload, error) {
	stub.testCalls++
	if stub.testFn == nil {
		return k8sservice.CapabilityIntegrationTestReceiptPayload{}, errors.New("unexpected Test call")
	}
	return stub.testFn(request)
}

func (stub *capabilityIntegrationUseCaseStub) Create(_ context.Context, request k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error) {
	stub.mutations = append(stub.mutations, request)
	if stub.createFn == nil {
		return k8sservice.CapabilityIntegrationMutationResult{}, errors.New("unexpected Create call")
	}
	return stub.createFn(request)
}

func (stub *capabilityIntegrationUseCaseStub) Update(_ context.Context, request k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error) {
	stub.mutations = append(stub.mutations, request)
	if stub.updateFn == nil {
		return k8sservice.CapabilityIntegrationMutationResult{}, errors.New("unexpected Update call")
	}
	return stub.updateFn(request)
}

func (stub *capabilityIntegrationUseCaseStub) Rebind(_ context.Context, request k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error) {
	stub.mutations = append(stub.mutations, request)
	if stub.rebindFn == nil {
		return k8sservice.CapabilityIntegrationMutationResult{}, errors.New("unexpected Rebind call")
	}
	return stub.rebindFn(request)
}

func (stub *capabilityIntegrationUseCaseStub) Unbind(_ context.Context, request k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error) {
	stub.mutations = append(stub.mutations, request)
	if stub.unbindFn == nil {
		return k8sservice.CapabilityIntegrationMutationResult{}, errors.New("unexpected Unbind call")
	}
	return stub.unbindFn(request)
}

func capabilityIntegrationHandlerResult() k8sservice.CapabilityIntegrationMutationResult {
	return k8sservice.CapabilityIntegrationMutationResult{Payload: capability.IntegrationDetailPayload{
		SchemaVersion: capability.SchemaVersion,
		Binding: capability.IntegrationBinding{
			ID: "01JTEST0000000000000000000", ClusterID: "20", IntegrationKey: "loki",
			BindingStatus: "Bound", Generation: 1, ETag: "opaque_etag_token",
			Auth: capability.IntegrationAuth{Configured: true}, TLS: capability.IntegrationTLS{Mode: "SystemCA"},
			NonSensitiveConfig: []byte(`{"tenant":"ops"}`), Health: capability.HealthHealthy,
		},
	}}
}

func newCapabilityIntegrationHandlerRouter(stub capabilityIntegrationUseCase) *gin.Engine {
	gin.SetMode(gin.TestMode)
	handler := newCapabilityIntegrationHandlerForTest(stub, func(context.Context, uint, uint) error { return nil }, func() time.Time {
		return time.Unix(1_787_000_000, 0).UTC()
	})
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", uint(7))
		c.Set("username", "operator")
		c.Next()
	})
	router.POST("/clusters/:clusterId/integration-tests", handler.TestConnection)
	router.POST("/clusters/:clusterId/integrations", handler.Create)
	router.PATCH("/clusters/:clusterId/integrations/:integrationKey", handler.Update)
	router.POST("/clusters/:clusterId/integrations/:integrationKey/actions/rebind", handler.Rebind)
	router.POST("/clusters/:clusterId/integrations/:integrationKey/actions/test", handler.TestExisting)
	router.DELETE("/clusters/:clusterId/integrations/:integrationKey", handler.Unbind)
	return router
}

const capabilityIntegrationHandlerConfig = `{"endpointUrl":"https://loki.example.test/loki","tls":{"mode":"SystemCA"},"config":{"tenant":"ops"}}`

func TestCapabilityIntegrationHandlerConnectionTestUsesAuthenticatedActorAndNoStore(t *testing.T) {
	stub := &capabilityIntegrationUseCaseStub{}
	stub.testFn = func(request k8sservice.CapabilityIntegrationTestRequest) (k8sservice.CapabilityIntegrationTestReceiptPayload, error) {
		if request.ClusterID != 20 || request.ActorID != 7 || request.ActorName != "operator" || request.IdempotencyKey != "test-request-0001" ||
			request.IntegrationKey != "loki" || request.Intent != k8sservice.CapabilityIntegrationIntentCreate {
			t.Fatalf("unexpected service request: %+v", request)
		}
		return k8sservice.CapabilityIntegrationTestReceiptPayload{
			SchemaVersion: capability.SchemaVersion, TestToken: "signed-token", RequestHash: strings.Repeat("a", 64),
			Intent: k8sservice.CapabilityIntegrationIntentCreate, ExpiresAt: "2026-09-05T08:05:00Z",
		}, nil
	}
	body := `{"schemaVersion":"capability-v2","integrationKey":"loki","intent":"create","configuration":` + capabilityIntegrationHandlerConfig + `}`
	request := httptest.NewRequest(http.MethodPost, "/clusters/20/integration-tests", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "test-request-0001")
	recorder := httptest.NewRecorder()
	newCapabilityIntegrationHandlerRouter(stub).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("Cache-Control") != "no-store" || recorder.Header().Get("Pragma") != "no-cache" {
		t.Fatalf("missing no-store headers: %v", recorder.Header())
	}
	if !strings.Contains(recorder.Body.String(), `"schemaVersion":"capability-v2"`) || strings.Contains(recorder.Body.String(), `"replayed"`) {
		t.Fatalf("unexpected receipt contract: %s", recorder.Body.String())
	}
}

func TestCapabilityIntegrationHandlerExistingTestPinsRouteKey(t *testing.T) {
	stub := &capabilityIntegrationUseCaseStub{}
	stub.testFn = func(request k8sservice.CapabilityIntegrationTestRequest) (k8sservice.CapabilityIntegrationTestReceiptPayload, error) {
		if request.IntegrationKey != "loki" || request.Intent != k8sservice.CapabilityIntegrationIntentUpdate {
			t.Fatalf("unexpected existing-test request: %+v", request)
		}
		return k8sservice.CapabilityIntegrationTestReceiptPayload{
			SchemaVersion: capability.SchemaVersion, TestToken: "signed-token", RequestHash: strings.Repeat("a", 64),
			Intent: k8sservice.CapabilityIntegrationIntentUpdate, ExpiresAt: "2026-09-05T08:05:00Z",
		}, nil
	}
	body := `{"schemaVersion":"capability-v2","intent":"update","configuration":` + capabilityIntegrationHandlerConfig + `}`
	request := httptest.NewRequest(http.MethodPost, "/clusters/20/integrations/loki/actions/test", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "test-request-0002")
	recorder := httptest.NewRecorder()
	newCapabilityIntegrationHandlerRouter(stub).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated || stub.testCalls != 1 {
		t.Fatalf("status=%d body=%s calls=%d", recorder.Code, recorder.Body.String(), stub.testCalls)
	}
}

func TestCapabilityIntegrationHandlerRequiresExactCreateAndMutationPreconditions(t *testing.T) {
	stub := &capabilityIntegrationUseCaseStub{createFn: func(request k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error) {
		if !request.IfNoneMatch || request.IfMatch != "" || request.Intent != k8sservice.CapabilityIntegrationIntentCreate || request.RequestID != "req-integration-001" {
			t.Fatalf("unexpected create request: %+v", request)
		}
		return capabilityIntegrationHandlerResult(), nil
	}}
	body := `{"schemaVersion":"capability-v2","integrationKey":"loki","testToken":"signed-token","requestHash":"` + strings.Repeat("a", 64) + `","configuration":` + capabilityIntegrationHandlerConfig + `}`
	tests := []struct {
		name       string
		ifNone     string
		ifMatch    string
		wantStatus int
		wantCode   string
	}{
		{name: "missing", wantStatus: http.StatusPreconditionRequired, wantCode: "ETAG_REQUIRED"},
		{name: "malformed", ifNone: `"*"`, wantStatus: http.StatusBadRequest, wantCode: "INVALID_ETAG"},
		{name: "conflicting header", ifNone: "*", ifMatch: `"opaque_etag_token"`, wantStatus: http.StatusBadRequest, wantCode: "INVALID_ETAG"},
		{name: "valid", ifNone: "*", wantStatus: http.StatusCreated},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/clusters/20/integrations", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Idempotency-Key", "create-request-0001")
			request.Header.Set("X-Request-ID", "req-integration-001")
			if test.ifNone != "" {
				request.Header.Set("If-None-Match", test.ifNone)
			}
			if test.ifMatch != "" {
				request.Header.Set("If-Match", test.ifMatch)
			}
			recorder := httptest.NewRecorder()
			newCapabilityIntegrationHandlerRouter(stub).ServeHTTP(recorder, request)
			if recorder.Code != test.wantStatus || (test.wantCode != "" && !strings.Contains(recorder.Body.String(), test.wantCode)) {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if test.wantStatus == http.StatusCreated && recorder.Header().Get("ETag") != `"opaque_etag_token"` {
				t.Fatalf("ETag header=%q", recorder.Header().Get("ETag"))
			}
		})
	}
	if len(stub.mutations) != 1 {
		t.Fatalf("Create calls=%d, want exactly valid request", len(stub.mutations))
	}
}

func TestCapabilityIntegrationHandlerParsesQuotedIfMatchForUpdateRebindAndUnbind(t *testing.T) {
	stub := &capabilityIntegrationUseCaseStub{}
	assertRequest := func(request k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error) {
		if request.ClusterID != 20 || request.ActorID != 7 || request.IntegrationKey != "loki" || request.IfMatch != "opaque_etag_token" ||
			request.IdempotencyKey == "" {
			t.Fatalf("unexpected mutation request: %+v", request)
		}
		return capabilityIntegrationHandlerResult(), nil
	}
	stub.updateFn, stub.rebindFn, stub.unbindFn = assertRequest, assertRequest, assertRequest
	mutationBody := `{"schemaVersion":"capability-v2","testToken":"signed-token","requestHash":"` + strings.Repeat("b", 64) + `","configuration":` + capabilityIntegrationHandlerConfig + `}`
	tests := []struct {
		method string
		path   string
		body   string
	}{
		{method: http.MethodPatch, path: "/clusters/20/integrations/loki", body: mutationBody},
		{method: http.MethodPost, path: "/clusters/20/integrations/loki/actions/rebind", body: mutationBody},
		{method: http.MethodDelete, path: "/clusters/20/integrations/loki"},
	}
	for _, test := range tests {
		request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Idempotency-Key", "mutation-request-0001")
		request.Header.Set("If-Match", `"opaque_etag_token"`)
		recorder := httptest.NewRecorder()
		newCapabilityIntegrationHandlerRouter(stub).ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s %s status=%d body=%s", test.method, test.path, recorder.Code, recorder.Body.String())
		}
	}
	if len(stub.mutations) != 3 {
		t.Fatalf("mutation calls=%d", len(stub.mutations))
	}
}

func TestCapabilityIntegrationHandlerRejectsMalformedETagUnknownFieldsAndUnbindBody(t *testing.T) {
	stub := &capabilityIntegrationUseCaseStub{}
	tests := []struct {
		name       string
		method     string
		path       string
		body       string
		ifMatch    string
		wantStatus int
		wantCode   string
	}{
		{name: "missing etag precedes malformed body", method: http.MethodPatch, path: "/clusters/20/integrations/loki", body: `not-json`, wantStatus: 428, wantCode: "ETAG_REQUIRED"},
		{name: "unquoted etag", method: http.MethodPatch, path: "/clusters/20/integrations/loki", body: `{}`, ifMatch: "opaque_etag_token", wantStatus: 400, wantCode: "INVALID_ETAG"},
		{name: "unknown field", method: http.MethodPatch, path: "/clusters/20/integrations/loki", body: `{"unknown":true}`, ifMatch: `"opaque_etag_token"`, wantStatus: 400, wantCode: "INVALID_INTEGRATION_REQUEST"},
		{name: "unbind body", method: http.MethodDelete, path: "/clusters/20/integrations/loki", body: `{}`, ifMatch: `"opaque_etag_token"`, wantStatus: 413, wantCode: "INTEGRATION_REQUEST_TOO_LARGE"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Idempotency-Key", "mutation-request-0001")
			if test.ifMatch != "" {
				request.Header.Set("If-Match", test.ifMatch)
			}
			recorder := httptest.NewRecorder()
			newCapabilityIntegrationHandlerRouter(stub).ServeHTTP(recorder, request)
			if recorder.Code != test.wantStatus || !strings.Contains(recorder.Body.String(), test.wantCode) {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}
	if len(stub.mutations) != 0 {
		t.Fatalf("invalid requests reached service: %d", len(stub.mutations))
	}
}

func TestCapabilityIntegrationHandlerMapsCASReceiptAndStateErrors(t *testing.T) {
	tests := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{err: k8sservice.ErrCapabilityIntegrationDisabled, wantStatus: 403, wantCode: "MANAGED_WRITES_DISABLED"},
		{err: k8sservice.ErrCapabilityIntegrationTestRequired, wantStatus: 428, wantCode: "INTEGRATION_TEST_REQUIRED"},
		{err: k8sservice.ErrCapabilityIntegrationTestExpired, wantStatus: 412, wantCode: "INTEGRATION_TEST_EXPIRED"},
		{err: k8sservice.ErrCapabilityIntegrationTestRequestChanged, wantStatus: 412, wantCode: "INTEGRATION_TEST_REQUEST_CHANGED"},
		{err: k8sservice.ErrCapabilityIntegrationTestBaseChanged, wantStatus: 412, wantCode: "INTEGRATION_TEST_BASE_CHANGED"},
		{err: k8sservice.ErrCapabilityIntegrationTestAlreadyConsumed, wantStatus: 409, wantCode: "INTEGRATION_TEST_ALREADY_CONSUMED"},
		{err: k8sservice.ErrCapabilityIntegrationResourceExists, wantStatus: 412, wantCode: "RESOURCE_ALREADY_EXISTS"},
		{err: k8sservice.ErrCapabilityIntegrationAlreadyBound, wantStatus: 409, wantCode: "INTEGRATION_ALREADY_BOUND"},
		{err: k8sservice.ErrCapabilityIntegrationNotBound, wantStatus: 409, wantCode: "INTEGRATION_NOT_BOUND"},
	}
	for _, test := range tests {
		t.Run(test.wantCode, func(t *testing.T) {
			stub := &capabilityIntegrationUseCaseStub{createFn: func(k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error) {
				return k8sservice.CapabilityIntegrationMutationResult{}, test.err
			}}
			body := `{"schemaVersion":"capability-v2","integrationKey":"loki","testToken":"signed-token","requestHash":"` + strings.Repeat("a", 64) + `","configuration":` + capabilityIntegrationHandlerConfig + `}`
			request := httptest.NewRequest(http.MethodPost, "/clusters/20/integrations", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Idempotency-Key", "mutation-request-0001")
			request.Header.Set("If-None-Match", "*")
			recorder := httptest.NewRecorder()
			newCapabilityIntegrationHandlerRouter(stub).ServeHTTP(recorder, request)
			if recorder.Code != test.wantStatus || !strings.Contains(recorder.Body.String(), test.wantCode) {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestCapabilityIntegrationHandlerEnforcesClusterAccessBeforeBodyOrMutation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &capabilityIntegrationUseCaseStub{}
	handler := newCapabilityIntegrationHandlerForTest(stub, func(context.Context, uint, uint) error { return errCapabilityV2ClusterReadDenied }, nil)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("user_id", uint(7)); c.Next() })
	router.POST("/clusters/:clusterId/integrations", handler.Create)
	request := httptest.NewRequest(http.MethodPost, "/clusters/20/integrations", strings.NewReader(`not-json`))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden || !strings.Contains(recorder.Body.String(), "CLUSTER_ACCESS_DENIED") || len(stub.mutations) != 0 {
		t.Fatalf("status=%d body=%s calls=%d", recorder.Code, recorder.Body.String(), len(stub.mutations))
	}
}
