// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

const capabilityOperationSubmissionHandlerTestUID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

func TestCapabilityOperationSubmissionHandlerRejectsClientExecutorFields(t *testing.T) {
	useCase := &capabilityOperationSubmissionUseCaseStub{}
	handler := newCapabilityOperationSubmissionHandlerForTest(useCase, allowCapabilityPreflightCluster, nil)
	body := strings.TrimSuffix(capabilityOperationSubmissionHandlerBody(), "}") + `,"executorCredentialVersion":"client-controlled"}`
	recorder := serveCapabilityOperationSubmissionRequest(t, "/clusters/20/installations", body, nil, handler.CreateInstallation)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"code":"INVALID_OPERATION_SUBMISSION"`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if useCase.callCount() != 0 {
		t.Fatal("unknown executor field reached operation service")
	}
}

func TestCapabilityOperationSubmissionHandlerCreatesAndReplays(t *testing.T) {
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	useCase := &capabilityOperationSubmissionUseCaseStub{submitFn: func(_ context.Context, request k8sservice.CapabilityOperationSubmissionRequest) (k8sservice.CapabilityOperationSubmissionResult, error) {
		if request.ClusterID != 20 || request.ActorID != 7 || request.ActorName != "alice" || request.InstallationUID != "" {
			t.Fatalf("unexpected request scope: %+v", request)
		}
		if request.IdempotencyKey != "install-request-0001" || request.IfNoneMatch != "*" || request.IfMatch != "" {
			t.Fatalf("unexpected request preconditions: %+v", request)
		}
		if request.RequestID != "request-0001" || request.TraceID != "trace-0001" || request.Body.Action != capability.ActionInstallationInstall {
			t.Fatalf("unexpected request metadata/body: %+v", request)
		}
		return k8sservice.CapabilityOperationSubmissionResult{
			SchemaVersion: capability.SchemaVersion, InstallationID: capabilityOperationSubmissionHandlerTestUID,
			OperationID: capabilityOperationSubmissionHandlerTestUID, Status: model.OperationStatusPending,
		}, nil
	}}
	handler := newCapabilityOperationSubmissionHandlerForTest(useCase, allowCapabilityPreflightCluster, func() time.Time { return now })
	recorder := serveCapabilityOperationSubmissionRequest(t, "/clusters/20/installations", capabilityOperationSubmissionHandlerBody(), http.Header{
		"Idempotency-Key": []string{"install-request-0001"}, "If-None-Match": []string{"*"},
		"X-Request-ID": []string{"request-0001"}, "X-Trace-ID": []string{"trace-0001"},
	}, handler.CreateInstallation)
	if recorder.Code != http.StatusAccepted || !strings.Contains(recorder.Body.String(), `"schemaVersion":"capability-v2"`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("Cache-Control") != "no-store" || !strings.HasSuffix(recorder.Header().Get("Location"), "/operations/"+capabilityOperationSubmissionHandlerTestUID) {
		t.Fatalf("missing response headers: %v", recorder.Header())
	}

	useCase.submitFn = func(context.Context, k8sservice.CapabilityOperationSubmissionRequest) (k8sservice.CapabilityOperationSubmissionResult, error) {
		return k8sservice.CapabilityOperationSubmissionResult{SchemaVersion: capability.SchemaVersion, Replayed: true}, nil
	}
	replayed := serveCapabilityOperationSubmissionRequest(t, "/clusters/20/installations", capabilityOperationSubmissionHandlerBody(), http.Header{
		"Idempotency-Key": []string{"install-request-0001"}, "If-None-Match": []string{"*"},
	}, handler.CreateInstallation)
	if replayed.Code != http.StatusOK {
		t.Fatalf("replay status=%d body=%s", replayed.Code, replayed.Body.String())
	}
}

func TestCapabilityOperationSubmissionHandlerPassesQuotedCASForMutation(t *testing.T) {
	useCase := &capabilityOperationSubmissionUseCaseStub{submitFn: func(_ context.Context, request k8sservice.CapabilityOperationSubmissionRequest) (k8sservice.CapabilityOperationSubmissionResult, error) {
		if request.InstallationUID != capabilityOperationSubmissionHandlerTestUID || request.IfMatch != `"opaque_etag_token"` || request.IfNoneMatch != "" {
			t.Fatalf("mutation route/CAS mismatch: %+v", request)
		}
		return k8sservice.CapabilityOperationSubmissionResult{SchemaVersion: capability.SchemaVersion, OperationID: capabilityOperationSubmissionHandlerTestUID}, nil
	}}
	handler := newCapabilityOperationSubmissionHandlerForTest(useCase, allowCapabilityPreflightCluster, nil)
	body := strings.Replace(capabilityOperationSubmissionHandlerBody(), "installation.install", "installation.upgrade", 1)
	recorder := serveCapabilityOperationSubmissionRequest(t, "/clusters/20/installations/"+capabilityOperationSubmissionHandlerTestUID+"/operations", body, http.Header{
		"Idempotency-Key": []string{"upgrade-request-0001"}, "If-Match": []string{`"opaque_etag_token"`},
	}, handler.CreateInstallationOperation)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestCapabilityOperationSubmissionHandlerMapsProtocolErrors(t *testing.T) {
	tests := []struct {
		err    error
		status int
		code   string
	}{
		{k8sservice.ErrCapabilityOperationSubmissionDisabled, http.StatusForbidden, "MANAGED_WRITES_DISABLED"},
		{k8sservice.ErrCapabilityOperationSubmissionPreconditionRequired, http.StatusPreconditionRequired, "PRECONDITION_REQUIRED"},
		{k8sservice.ErrCapabilityOperationSubmissionPreconditionFailed, http.StatusPreconditionFailed, "PRECONDITION_FAILED"},
		{k8sservice.ErrCapabilityOperationSubmissionInstallationExists, http.StatusPreconditionFailed, "INSTALLATION_ALREADY_EXISTS"},
		{k8sservice.ErrCapabilityOperationSubmissionIdempotencyConflict, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED"},
		{k8sservice.ErrCapabilityOperationSubmissionRecoveryHold, http.StatusConflict, "RECOVERY_HOLD_ACTIVE"},
		{k8sservice.ErrCapabilityOperationSubmissionRiskApproval, http.StatusUnprocessableEntity, "RISK_ACKNOWLEDGEMENT_REQUIRED"},
		{k8sservice.ErrCapabilityPreflightExpired, http.StatusGone, "PREFLIGHT_EXPIRED"},
		{k8sservice.ErrCapabilityOwnershipMigrationInvalid, http.StatusBadRequest, "INVALID_OWNERSHIP_MIGRATION"},
		{k8sservice.ErrCapabilityRecoverySubmissionInvalid, http.StatusBadRequest, "INVALID_RECOVERY_SUBMISSION"},
		{fmt.Errorf("wrapped: %w", k8sservice.ErrCapabilityOwnershipMigrationBusy), http.StatusConflict, "OWNERSHIP_MIGRATION_BUSY"},
		{k8sservice.ErrCapabilityOwnershipMigrationLineage, http.StatusConflict, "OWNERSHIP_MIGRATION_LINEAGE_CONFLICT"},
		{operation.ErrInstallationManagedByNewEngine, http.StatusConflict, "INSTALLATION_MANAGED_BY_NEW_ENGINE"},
		{operation.ErrLegacyEngineOwnershipRequired, http.StatusConflict, "LEGACY_OWNERSHIP_REQUIRED"},
		{operation.ErrEngineOwnershipFenceLost, http.StatusConflict, "LEGACY_OWNERSHIP_REQUIRED"},
		{operation.ErrEngineOwnershipMigrationExhausted, http.StatusConflict, "OWNERSHIP_EPOCH_EXHAUSTED"},
	}
	for _, test := range tests {
		useCase := &capabilityOperationSubmissionUseCaseStub{submitFn: func(context.Context, k8sservice.CapabilityOperationSubmissionRequest) (k8sservice.CapabilityOperationSubmissionResult, error) {
			return k8sservice.CapabilityOperationSubmissionResult{}, test.err
		}}
		handler := newCapabilityOperationSubmissionHandlerForTest(useCase, allowCapabilityPreflightCluster, nil)
		recorder := serveCapabilityOperationSubmissionRequest(t, "/clusters/20/installations", capabilityOperationSubmissionHandlerBody(), http.Header{
			"Idempotency-Key": []string{"install-request-0001"}, "If-None-Match": []string{"*"},
		}, handler.CreateInstallation)
		if recorder.Code != test.status || !strings.Contains(recorder.Body.String(), `"code":"`+test.code+`"`) {
			t.Errorf("error=%v status=%d body=%s", test.err, recorder.Code, recorder.Body.String())
		}
	}
}

func capabilityOperationSubmissionHandlerBody() string {
	return `{"schemaVersion":"capability-v2","action":"installation.install","preflightToken":"signed-preflight-token","requestHash":"1111111111111111111111111111111111111111111111111111111111111111","riskSetHash":"2222222222222222222222222222222222222222222222222222222222222222","expectedGeneration":0,"riskAcknowledgements":[],"actionSpec":{}}`
}

func serveCapabilityOperationSubmissionRequest(t *testing.T, path, body string, headers http.Header, endpoint gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", uint(7))
		c.Set("username", "alice")
		c.Next()
	})
	if strings.Contains(path, "/operations") {
		router.POST("/clusters/:clusterId/installations/:installationId/operations", endpoint)
	} else {
		router.POST("/clusters/:clusterId/installations", endpoint)
	}
	request := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	request.Header.Set("Content-Type", "application/json")
	if headers != nil {
		for key, values := range headers {
			for _, value := range values {
				request.Header.Add(key, value)
			}
		}
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

type capabilityOperationSubmissionUseCaseStub struct {
	mu       sync.Mutex
	calls    int
	submitFn func(context.Context, k8sservice.CapabilityOperationSubmissionRequest) (k8sservice.CapabilityOperationSubmissionResult, error)
}

func (stub *capabilityOperationSubmissionUseCaseStub) Submit(ctx context.Context, request k8sservice.CapabilityOperationSubmissionRequest) (k8sservice.CapabilityOperationSubmissionResult, error) {
	stub.mu.Lock()
	stub.calls++
	fn := stub.submitFn
	stub.mu.Unlock()
	if fn == nil {
		return k8sservice.CapabilityOperationSubmissionResult{}, errors.New("unexpected Submit")
	}
	return fn(ctx, request)
}

func (stub *capabilityOperationSubmissionUseCaseStub) callCount() int {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return stub.calls
}
