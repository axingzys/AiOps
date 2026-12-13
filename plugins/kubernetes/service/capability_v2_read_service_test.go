package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

type operationReadStoreStub struct {
	CapabilityV2ReadStore
	operations []model.Operation
	total      int64
}

func (s *operationReadStoreStub) ListOperations(
	context.Context,
	uint64,
	capability.ListQuery,
) ([]model.Operation, int64, error) {
	return s.operations, s.total, nil
}

func (s *operationReadStoreStub) InstallationTargetsByUID(
	context.Context,
	uint64,
	[]string,
) (map[string]model.Installation, error) {
	return map[string]model.Installation{}, nil
}

func TestCapabilityV2ReadServiceProjectsLegacyOperationExplicitly(t *testing.T) {
	legacyTaskID := uint64(9123)
	clusterID := uint64(20)
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	store := &operationReadStoreStub{
		operations: []model.Operation{{
			CapabilityV2Identity: model.CapabilityV2Identity{ID: 77, UID: "01ARZ3NDEKTSV4RRFFQ69G5FAV"},
			TargetType:           "repository", TargetUID: "01ARZ3NDEKTSV4RRFFQ69G5FAW",
			ClusterID: &clusterID, Action: string(capability.ActionRepositorySync),
			Status: model.OperationStatusRunning, OperatorID: 42, OperatorName: "operator",
			RequestID: "request-1", LegacyTaskID: &legacyTaskID,
			CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
		}},
		total: 1,
	}
	reader := NewCapabilityV2ReadService(store)

	payload, err := reader.ListOperations(context.Background(), clusterID, capability.ListQuery{Page: 1, PageSize: 20})
	if err != nil {
		t.Fatalf("ListOperations: %v", err)
	}
	if payload.SchemaVersion != capability.SchemaVersion || payload.Total != 1 || len(payload.Items) != 1 {
		t.Fatalf("unexpected payload: %#v", payload)
	}
	operation := payload.Items[0]
	if !operation.Legacy || operation.LegacyRecoverable {
		t.Fatalf("legacy operation flags must be explicit and fail closed: %#v", operation)
	}
	if operation.CanCancel {
		t.Fatal("P2 operation must not be cancellable")
	}
	if operation.Error == nil || operation.Error.Code != "LEGACY_OPERATION_NOT_RECOVERABLE" {
		t.Fatalf("active legacy task must explain why it cannot recover: %#v", operation.Error)
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"legacyTaskId", `"id":77`, `"id":9123`} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("internal bigint leaked through operation payload (%s): %s", forbidden, encoded)
		}
	}
}

func TestProjectIntegrationRedactsSecretsAndUsesOpaqueBodyETag(t *testing.T) {
	endpoint := "https://reader:super-secret@example.test/loki/api?token=query-secret#fragment"
	secretRef := "opshub-secret://tenant/loki?version=7"
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	lastTested := now.Add(-time.Minute)
	binding := model.IntegrationBinding{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 88, UID: "01ARZ3NDEKTSV4RRFFQ69G5FAX"},
		ClusterID:            20, IntegrationKey: "loki", EndpointURL: &endpoint, AuthSecretRef: &secretRef,
		TLSConfigJSON: `{"mode":"custom-ca","caSecretRef":"kubernetes-secret://ns/ca","serverName":"loki.example.test"}`,
		ConfigJSON:    `{"tenant":"ops","password":"plain-secret","nested":{"api_key":"key-secret"}}`,
		BindingStatus: "Bound", Generation: 3, ObservedGeneration: 3,
		HealthStatus: "Healthy", CapabilitiesJSON: `{"query":true,"tail":false}`,
		LastTestedAt:           &lastTested,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now.Add(-time.Hour), UpdatedAt: now},
	}

	projected, err := projectIntegration(binding, nil, now)
	if err != nil {
		t.Fatalf("projectIntegration: %v", err)
	}
	if projected.Endpoint == nil || projected.Endpoint.Type != "externalUrl" ||
		projected.Endpoint.LogicalURL != "https://example.test/loki/api" {
		t.Fatalf("unsafe or malformed endpoint projection: %#v", projected.Endpoint)
	}
	if !projected.Auth.Configured || projected.Auth.SecretRef != nil {
		t.Fatalf("secret reference metadata/material must not be exposed in P2: %#v", projected.Auth)
	}
	if projected.TLS.Mode != "CustomCA" || !projected.TLS.CustomCAConfigured {
		t.Fatalf("unexpected TLS projection: %#v", projected.TLS)
	}
	if strings.Contains(projected.ETag, `"`) || projected.ETag == "" {
		t.Fatalf("body ETag must be a non-empty unquoted opaque value: %q", projected.ETag)
	}
	encoded, err := json.Marshal(projected)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"super-secret", "query-secret", "plain-secret", "key-secret", "opshub-secret://", "kubernetes-secret://"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("secret material/reference leaked (%s): %s", secret, encoded)
		}
	}
}

func TestProjectRepositoryNeverReturnsCredentialsOrInternalID(t *testing.T) {
	authRef := "opshub-secret://tenant/repository?version=3"
	caRef := "kubernetes-secret://repo/ca?resourceVersion=10"
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	projected := projectRepository(model.Repository{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 99, UID: "01ARZ3NDEKTSV4RRFFQ69G5FAY"},
		RepositoryKey:        "internal", DisplayName: "Internal", RepositoryType: model.RepositoryTypeHelmOCI,
		URL:           "oci://reader:password@registry.example.test/charts?token=secret#fragment",
		AuthSecretRef: &authRef, CASecretRef: &caRef, Enabled: true,
		SyncStatus:             model.RepositorySyncStatusReady,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
	})
	if projected.URL != "oci://registry.example.test/charts" || !projected.AuthConfigured || !projected.CAConfigured {
		t.Fatalf("unsafe repository projection: %#v", projected)
	}
	encoded, err := json.Marshal(projected)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"password", "token=", "opshub-secret://", "kubernetes-secret://", `"id":99`} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("repository payload leaked internal or secret data (%s): %s", forbidden, encoded)
		}
	}
}

func TestValidateOperationScalarFiltersRejectsFutureActions(t *testing.T) {
	err := validateOperationScalarFilters(capability.ListQuery{Filters: map[string][]string{"action": {"operation.future"}}})
	queryError, ok := err.(*capability.QueryError)
	if !ok || queryError.Field != "action" {
		t.Fatalf("expected action QueryError, got %T %v", err, err)
	}
}
