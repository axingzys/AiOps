// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

const capabilityPreflightHandlerTestToken = "01ARZ3NDEKTSV4RRFFQ69G5FAV.something.signature"

func TestCapabilityPreflightHandlerChecksClusterScopeBeforeRequestBody(t *testing.T) {
	useCase := &capabilityPreflightUseCaseStub{}
	handler := newCapabilityPreflightHandlerForTest(useCase, func(context.Context, uint, uint) error {
		return errCapabilityV2ClusterReadDenied
	}, nil)
	recorder := serveCapabilityPreflightRequest(t, http.MethodPost, "/clusters/20/installation-preflights", `{not-json`, http.Header{
		"Idempotency-Key": []string{"preflight-request-001"},
	}, handler.Create)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", recorder.Code, recorder.Body.String())
	}
	if useCase.createCount() != 0 {
		t.Fatal("request reached service before cluster DB scope authorization")
	}
}

func TestCapabilityPreflightHandlerRequiresIdempotencyKey(t *testing.T) {
	useCase := &capabilityPreflightUseCaseStub{}
	handler := newCapabilityPreflightHandlerForTest(useCase, allowCapabilityPreflightCluster, nil)
	recorder := serveCapabilityPreflightRequest(t, http.MethodPost, "/clusters/20/installation-preflights", capabilityPreflightHandlerBody(), nil, handler.Create)

	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"code":"INVALID_PREFLIGHT_REQUEST"`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if useCase.createCount() != 0 {
		t.Fatal("missing idempotency key reached service")
	}
}

func TestCapabilityPreflightHandlerRejectsUnknownBodyFields(t *testing.T) {
	useCase := &capabilityPreflightUseCaseStub{}
	handler := newCapabilityPreflightHandlerForTest(useCase, allowCapabilityPreflightCluster, nil)
	body := strings.TrimSuffix(capabilityPreflightHandlerBody(), "}") + `,"executorCredentialVersion":"client-controlled"}`
	recorder := serveCapabilityPreflightRequest(t, http.MethodPost, "/clusters/20/installation-preflights", body, http.Header{
		"Idempotency-Key": []string{"preflight-request-001"},
	}, handler.Create)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if useCase.createCount() != 0 {
		t.Fatal("client-supplied executor metadata reached service")
	}
}

func TestCapabilityPreflightHandlerCreatesAndReplaysReceiptWithoutSecretMaterial(t *testing.T) {
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	useCase := &capabilityPreflightUseCaseStub{createFn: func(_ context.Context, request k8sservice.CapabilityPreflightCreateRequest) (k8sservice.CapabilityPreflightReceipt, error) {
		if request.ClusterID != 20 || request.ActorID != 7 || request.ActorName != "alice" || request.IdempotencyKey != "preflight-request-001" {
			t.Fatalf("unexpected request scope: %+v", request)
		}
		if request.Intent.PackageKey != "opshub-logging" || request.Intent.Action != capability.ActionInstallationInstall {
			t.Fatalf("unexpected intent: %+v", request.Intent)
		}
		return k8sservice.CapabilityPreflightReceipt{
			SchemaVersion: capability.SchemaVersion, PreflightToken: capabilityPreflightHandlerTestToken,
			PackageKey:            "opshub-logging",
			DisplayManifestDigest: strings.Repeat("a", 64), HMACProtected: true, ReceiptHMACProtected: true,
		}, nil
	}}
	handler := newCapabilityPreflightHandlerForTest(useCase, allowCapabilityPreflightCluster, func() time.Time { return now })
	recorder := serveCapabilityPreflightRequest(t, http.MethodPost, "/clusters/20/installation-preflights", capabilityPreflightHandlerBody(), http.Header{
		"Idempotency-Key": []string{"preflight-request-001"}, "Authorization": []string{"Bearer middleware-owned-token"},
	}, handler.Create)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "middleware-owned-token") || strings.Contains(recorder.Body.String(), "execution-bundle-mac") {
		t.Fatalf("response leaked request or internal proof: %s", recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "executorCredentialVersion") {
		t.Fatalf("receipt leaked internal executor credential metadata: %s", recorder.Body.String())
	}
	if recorder.Header().Get("Cache-Control") != "no-store" || recorder.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing security headers: %v", recorder.Header())
	}

	useCase.createFn = func(context.Context, k8sservice.CapabilityPreflightCreateRequest) (k8sservice.CapabilityPreflightReceipt, error) {
		return k8sservice.CapabilityPreflightReceipt{SchemaVersion: capability.SchemaVersion, Replayed: true}, nil
	}
	replayed := serveCapabilityPreflightRequest(t, http.MethodPost, "/clusters/20/installation-preflights", capabilityPreflightHandlerBody(), http.Header{
		"Idempotency-Key": []string{"preflight-request-001"},
	}, handler.Create)
	if replayed.Code != http.StatusOK {
		t.Fatalf("replay status=%d body=%s", replayed.Code, replayed.Body.String())
	}
}

func TestCapabilityPreflightHandlerReadsScopedRedactedEvidence(t *testing.T) {
	useCase := &capabilityPreflightUseCaseStub{
		changesFn: func(_ context.Context, clusterID, actorID uint64, token string) (k8sservice.CapabilityPreflightResourceChangesPayload, error) {
			if clusterID != 20 || actorID != 7 || token != capabilityPreflightHandlerTestToken {
				t.Fatalf("unexpected change scope: cluster=%d actor=%d token=%q", clusterID, actorID, token)
			}
			return k8sservice.CapabilityPreflightResourceChangesPayload{SchemaVersion: capability.SchemaVersion, PackageKey: "opshub-logging"}, nil
		},
		manifestFn: func(_ context.Context, clusterID, actorID uint64, token string) (k8sservice.CapabilityPreflightRenderedManifestPayload, error) {
			if clusterID != 20 || actorID != 7 || token != capabilityPreflightHandlerTestToken {
				t.Fatalf("unexpected manifest scope: cluster=%d actor=%d token=%q", clusterID, actorID, token)
			}
			return k8sservice.CapabilityPreflightRenderedManifestPayload{
				SchemaVersion: capability.SchemaVersion, PackageKey: "opshub-logging", Manifest: `{"data":"[REDACTED]"}`, Redacted: true,
			}, nil
		},
	}
	handler := newCapabilityPreflightHandlerForTest(useCase, allowCapabilityPreflightCluster, nil)

	changes := serveCapabilityPreflightRequest(t, http.MethodGet, "/clusters/20/installation-preflights/"+capabilityPreflightHandlerTestToken+"/resource-changes", "", nil, handler.GetResourceChanges)
	if changes.Code != http.StatusOK || !strings.Contains(changes.Body.String(), `"schemaVersion":"capability-v2"`) {
		t.Fatalf("changes status=%d body=%s", changes.Code, changes.Body.String())
	}
	manifest := serveCapabilityPreflightRequest(t, http.MethodGet, "/clusters/20/installation-preflights/"+capabilityPreflightHandlerTestToken+"/rendered-manifest", "", nil, handler.GetRenderedManifest)
	if manifest.Code != http.StatusOK || !strings.Contains(manifest.Body.String(), `"redacted":true`) {
		t.Fatalf("manifest status=%d body=%s", manifest.Code, manifest.Body.String())
	}
}

func TestCapabilityPreflightHandlerMapsSafetyErrors(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"real target denied", k8sservice.ErrCapabilityPreflightDisabled, http.StatusForbidden, "MANAGED_WRITES_DISABLED"},
		{"inline secret", k8sservice.ErrCapabilityPreflightInlineSecret, http.StatusBadRequest, "INLINE_SECRET_MATERIAL_FORBIDDEN"},
		{"conflicting idempotency", k8sservice.ErrCapabilityPreflightIdempotencyConflict, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED"},
		{"exceptional state conflict", k8sservice.ErrCapabilityExceptionalPreflightConflict, http.StatusConflict, "PREFLIGHT_STATE_CONFLICT"},
		{"expired receipt", k8sservice.ErrCapabilityPreflightExpired, http.StatusGone, "PREFLIGHT_EXPIRED"},
		{"unknown receipt", k8sservice.ErrCapabilityPreflightNotFound, http.StatusNotFound, "PREFLIGHT_NOT_FOUND"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			useCase := &capabilityPreflightUseCaseStub{changesFn: func(context.Context, uint64, uint64, string) (k8sservice.CapabilityPreflightResourceChangesPayload, error) {
				return k8sservice.CapabilityPreflightResourceChangesPayload{}, test.err
			}}
			handler := newCapabilityPreflightHandlerForTest(useCase, allowCapabilityPreflightCluster, nil)
			recorder := serveCapabilityPreflightRequest(t, http.MethodGet, "/clusters/20/installation-preflights/token/resource-changes", "", nil, handler.GetResourceChanges)
			if recorder.Code != test.status || !strings.Contains(recorder.Body.String(), `"code":"`+test.code+`"`) {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func capabilityPreflightHandlerBody() string {
	return `{"schemaVersion":"capability-v2","packageKey":"opshub-logging","packageVersionId":"01ARZ3NDEKTSV4RRFFQ69G5FAV","action":"installation.install","target":{"namespace":"logging","releaseName":"loki"},"values":{},"secretRefs":[]}`
}

func serveCapabilityPreflightRequest(t *testing.T, method, path, body string, headers http.Header, endpoint gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", uint(7))
		c.Set("username", "alice")
		c.Next()
	})
	switch {
	case method == http.MethodPost:
		router.POST("/clusters/:clusterId/installation-preflights", endpoint)
	case strings.HasSuffix(path, "/resource-changes"):
		router.GET("/clusters/:clusterId/installation-preflights/:preflightToken/resource-changes", endpoint)
	default:
		router.GET("/clusters/:clusterId/installation-preflights/:preflightToken/rendered-manifest", endpoint)
	}
	request := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if headers != nil {
		request.Header = headers.Clone()
	}
	if method == http.MethodPost {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func allowCapabilityPreflightCluster(context.Context, uint, uint) error { return nil }

type capabilityPreflightUseCaseStub struct {
	mu          sync.Mutex
	createCalls int
	createFn    func(context.Context, k8sservice.CapabilityPreflightCreateRequest) (k8sservice.CapabilityPreflightReceipt, error)
	changesFn   func(context.Context, uint64, uint64, string) (k8sservice.CapabilityPreflightResourceChangesPayload, error)
	manifestFn  func(context.Context, uint64, uint64, string) (k8sservice.CapabilityPreflightRenderedManifestPayload, error)
}

func (stub *capabilityPreflightUseCaseStub) Create(ctx context.Context, request k8sservice.CapabilityPreflightCreateRequest) (k8sservice.CapabilityPreflightReceipt, error) {
	stub.mu.Lock()
	stub.createCalls++
	fn := stub.createFn
	stub.mu.Unlock()
	if fn == nil {
		return k8sservice.CapabilityPreflightReceipt{}, errors.New("unexpected Create")
	}
	return fn(ctx, request)
}

func (stub *capabilityPreflightUseCaseStub) GetResourceChanges(ctx context.Context, clusterID, actorID uint64, token string) (k8sservice.CapabilityPreflightResourceChangesPayload, error) {
	if stub.changesFn == nil {
		return k8sservice.CapabilityPreflightResourceChangesPayload{}, errors.New("unexpected GetResourceChanges")
	}
	return stub.changesFn(ctx, clusterID, actorID, token)
}

func (stub *capabilityPreflightUseCaseStub) GetRenderedManifest(ctx context.Context, clusterID, actorID uint64, token string) (k8sservice.CapabilityPreflightRenderedManifestPayload, error) {
	if stub.manifestFn == nil {
		return k8sservice.CapabilityPreflightRenderedManifestPayload{}, errors.New("unexpected GetRenderedManifest")
	}
	return stub.manifestFn(ctx, clusterID, actorID, token)
}

func (stub *capabilityPreflightUseCaseStub) createCount() int {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return stub.createCalls
}

func TestCapabilityPreflightHandlerRejectsOversizedBody(t *testing.T) {
	useCase := &capabilityPreflightUseCaseStub{}
	handler := newCapabilityPreflightHandlerForTest(useCase, allowCapabilityPreflightCluster, nil)
	body, _ := json.Marshal(map[string]any{"packageKey": "opshub-logging", "padding": strings.Repeat("x", int(maximumCapabilityPreflightRequestBytes))})
	recorder := serveCapabilityPreflightRequest(t, http.MethodPost, "/clusters/20/installation-preflights", string(body), http.Header{
		"Idempotency-Key": []string{"preflight-request-001"},
	}, handler.Create)
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
