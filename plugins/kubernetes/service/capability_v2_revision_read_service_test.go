package service

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const (
	revisionTestInstallationUID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
	revisionTestRevisionUID     = "01ARZ3NDEKTSV4RRFFQ69G5FAW"
	revisionTestVersionUID      = "01ARZ3NDEKTSV4RRFFQ69G5FAX"
	revisionTestOperationUID    = "01ARZ3NDEKTSV4RRFFQ69G5FAY"
)

type revisionReadStoreStub struct {
	CapabilityV2ReadStore
	installation     model.Installation
	revision         model.Revision
	version          model.PackageVersion
	hold             *model.RecoveryHold
	sourceOperation  model.Operation
	listCalls        int
	revisionGets     int
	revisionByIDGets int
}

func (s *revisionReadStoreStub) GetInstallation(_ context.Context, clusterID uint64, uid string) (model.Installation, error) {
	if s.installation.ClusterID != clusterID || s.installation.UID != uid {
		return model.Installation{}, gorm.ErrRecordNotFound
	}
	return s.installation, nil
}

func (s *revisionReadStoreStub) ListInstallationRevisionsPage(
	_ context.Context,
	installationID uint64,
	_ capability.ListQuery,
) ([]model.Revision, int64, error) {
	s.listCalls++
	return []model.Revision{s.revision}, 1, nil
}

func (s *revisionReadStoreStub) GetInstallationRevision(
	_ context.Context,
	installationID uint64,
	uid string,
) (model.Revision, error) {
	s.revisionGets++
	if s.revision.InstallationID != installationID || s.revision.UID != uid {
		return model.Revision{}, gorm.ErrRecordNotFound
	}
	return s.revision, nil
}

func (s *revisionReadStoreStub) GetInstallationRevisionByID(
	_ context.Context,
	installationID uint64,
	id uint64,
) (model.Revision, error) {
	s.revisionByIDGets++
	if s.revision.InstallationID != installationID || s.revision.ID != id {
		return model.Revision{}, gorm.ErrRecordNotFound
	}
	return s.revision, nil
}

func (s *revisionReadStoreStub) PackageVersionsByIDs(_ context.Context, ids []uint64) (map[uint64]model.PackageVersion, error) {
	result := map[uint64]model.PackageVersion{}
	for _, id := range ids {
		if id == s.version.ID {
			result[id] = s.version
		}
	}
	return result, nil
}

func (s *revisionReadStoreStub) RevisionsByIDs(_ context.Context, _ []uint64) (map[uint64]model.Revision, error) {
	return map[uint64]model.Revision{}, nil
}

func (s *revisionReadStoreStub) GetRecoveryHold(_ context.Context, scopeKey string) (model.RecoveryHold, error) {
	if s.hold == nil || s.hold.ScopeKey != scopeKey {
		return model.RecoveryHold{}, gorm.ErrRecordNotFound
	}
	return *s.hold, nil
}

func (s *revisionReadStoreStub) GetInstallationSourceOperation(
	_ context.Context,
	clusterID uint64,
	installationUID string,
	operationID uint64,
) (model.Operation, error) {
	operation := s.sourceOperation
	if operation.ID != operationID || operation.ClusterID == nil || *operation.ClusterID != clusterID ||
		operation.TargetType != "installation" || operation.TargetUID != installationUID {
		return model.Operation{}, gorm.ErrRecordNotFound
	}
	return operation, nil
}

func newRevisionReadStoreFixture(now time.Time) *revisionReadStoreStub {
	clusterID := uint64(20)
	return &revisionReadStoreStub{
		installation: model.Installation{
			CapabilityV2Identity: model.CapabilityV2Identity{ID: 10, UID: revisionTestInstallationUID},
			ClusterID:            clusterID,
			PackageID:            30,
			LifecycleStatus:      model.InstallationLifecycleStatusInstalled,
			SyncStatus:           string(capability.SyncSynced),
			OwnershipKey:         "cluster/20/namespace/logging/release/loki",
			LastReconciledAt:     revisionTimePointer(now.Add(-time.Minute)),
		},
		revision: model.Revision{
			CapabilityV2Identity:        model.CapabilityV2Identity{ID: 40, UID: revisionTestRevisionUID},
			InstallationID:              10,
			RevisionNumber:              1,
			PackageVersionID:            50,
			ArtifactDigest:              strings.Repeat("a", 64),
			EffectiveValuesRedactedJSON: `{"replicas":1}`,
			SecretRefsJSON:              `[]`,
			DisplayManifestDigest:       strings.Repeat("b", 64),
			ResourceInventoryJSON:       `[{"apiVersion":"v1","kind":"ConfigMap","namespace":"logging","name":"loki","uid":"must-not-leak"}]`,
			CreatedAt:                   now.Add(-time.Hour),
		},
		version: model.PackageVersion{
			CapabilityV2Identity: model.CapabilityV2Identity{ID: 50, UID: revisionTestVersionUID},
			PackageID:            30,
			Version:              "0.1.0",
			ArtifactDigest:       strings.Repeat("a", 64),
		},
		sourceOperation: model.Operation{
			CapabilityV2Identity: model.CapabilityV2Identity{ID: 60, UID: revisionTestOperationUID},
			ClusterID:            &clusterID,
			TargetType:           "installation",
			TargetUID:            revisionTestInstallationUID,
		},
	}
}

func TestRevisionReadServiceScopesInstallationBeforeHistoryLookup(t *testing.T) {
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	store := newRevisionReadStoreFixture(now)
	reader := NewCapabilityV2ReadService(store)

	_, err := reader.ListInstallationRevisions(
		context.Background(),
		21,
		revisionTestInstallationUID,
		capability.ListQuery{Page: 1, PageSize: 20},
	)
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("wrong-cluster read error = %v, want record not found", err)
	}
	if store.listCalls != 0 {
		t.Fatalf("revision history queried before cluster scope passed: %d", store.listCalls)
	}
	_, err = reader.ListInstallationRevisions(
		context.Background(),
		20,
		"01ARZ3NDEKTSV4RRFFQ69G5FAZ",
		capability.ListQuery{Page: 1, PageSize: 20},
	)
	if !errors.Is(err, gorm.ErrRecordNotFound) || store.listCalls != 0 {
		t.Fatalf("unknown installation was not rejected before revision lookup: err=%v calls=%d", err, store.listCalls)
	}

	payload, err := reader.ListInstallationRevisions(
		context.Background(),
		20,
		revisionTestInstallationUID,
		capability.ListQuery{Page: 1, PageSize: 20},
	)
	if err != nil {
		t.Fatalf("ListInstallationRevisions: %v", err)
	}
	if payload.SchemaVersion != capability.SchemaVersion || payload.Total != 1 || len(payload.Items) != 1 {
		t.Fatalf("unexpected revision page: %#v", payload)
	}
	if _, err := reader.GetInstallationRevision(context.Background(), 20, revisionTestInstallationUID, "01ARZ3NDEKTSV4RRFFQ69G5FAZ"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("unknown revision error = %v, want record not found", err)
	}

	poisoned := newRevisionReadStoreFixture(now)
	poisoned.revision.InstallationID = 999
	_, err = NewCapabilityV2ReadService(poisoned).ListInstallationRevisions(
		context.Background(), 20, revisionTestInstallationUID, capability.ListQuery{Page: 1, PageSize: 20},
	)
	if !errors.Is(err, ErrCapabilityV2ProjectionInvalid) {
		t.Fatalf("cross-installation revision error = %v, want projection invalid", err)
	}
}

func TestRevisionDetailRedactsValuesSecretIdentifiersAndInternalFields(t *testing.T) {
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	store := newRevisionReadStoreFixture(now)
	store.revision.EffectiveValuesRedactedJSON = `{
		"safe":"visible",
		"password":"hunter2",
		"reference":"opshub-secret://tenants/tenant-sensitive/secrets/secret-sensitive?version=7"
	}`
	store.revision.SecretRefsJSON = `[
		{"provider":"opshub-secret","tenantUid":"tenant-sensitive","secretUid":"secret-sensitive","version":"7"},
		{"provider":"k8s-secret","clusterUid":"cluster-sensitive","namespace":"secret-space","name":"secret-name","resourceVersion":"812"}
	]`
	reader := NewCapabilityV2ReadService(store)

	payload, err := reader.GetInstallationRevision(context.Background(), 20, revisionTestInstallationUID, revisionTestRevisionUID)
	if err != nil {
		t.Fatalf("GetInstallationRevision: %v", err)
	}
	if payload.SchemaVersion != capability.SchemaVersion || len(payload.Revision.SecretRefs) != 2 || len(payload.Revision.Resources) != 1 {
		t.Fatalf("unexpected revision detail: %#v", payload)
	}
	if payload.Revision.SecretRefs[0].Provider != "k8s-secret" || payload.Revision.SecretRefs[0].Version != "812" ||
		payload.Revision.SecretRefs[0].Scope != "clusterNamespace" {
		t.Fatalf("unexpected Kubernetes secret metadata: %#v", payload.Revision.SecretRefs[0])
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{
		"hunter2", "opshub-secret://", "tenant-sensitive", "secret-sensitive", "cluster-sensitive",
		"secret-space", "secret-name", "must-not-leak", "executionBundle", "macKeyVersion", "storageRef",
	} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("revision response leaked %q: %s", forbidden, encoded)
		}
	}
	if !strings.Contains(string(encoded), `"password":"[REDACTED]"`) ||
		!strings.Contains(string(encoded), `"reference":"[REDACTED]"`) {
		t.Fatalf("stored values were not defensively redacted: %s", encoded)
	}
}

func TestRevisionDetailFailsClosedForInvalidStoredJSON(t *testing.T) {
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		mutate func(*model.Revision)
	}{
		{name: "values", mutate: func(row *model.Revision) { row.EffectiveValuesRedactedJSON = `{` }},
		{name: "secret refs", mutate: func(row *model.Revision) { row.SecretRefsJSON = `{"x":42}` }},
		{name: "resources", mutate: func(row *model.Revision) { row.ResourceInventoryJSON = `not-json` }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := newRevisionReadStoreFixture(now)
			test.mutate(&store.revision)
			_, err := NewCapabilityV2ReadService(store).GetInstallationRevision(
				context.Background(), 20, revisionTestInstallationUID, revisionTestRevisionUID,
			)
			if !errors.Is(err, ErrCapabilityV2ProjectionInvalid) {
				t.Fatalf("error = %v, want projection invalid", err)
			}
		})
	}
}

func TestRecoveryHoldProjectionIsScopedAndRedacted(t *testing.T) {
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	store := newRevisionReadStoreFixture(now)
	store.hold = &model.RecoveryHold{
		ScopeKey:             store.installation.OwnershipKey,
		Status:               model.RecoveryHoldStatusActive,
		Generation:           2,
		ReasonCode:           "RECOVERY_REQUIRED",
		EvidenceJSONRedacted: `{"password":"hidden","ref":"k8s-secret://clusters/c/namespaces/n/secrets/s?resourceVersion=9","safe":"kept"}`,
		SourceOperationID:    store.sourceOperation.ID,
		HeldAt:               now.Add(-time.Minute),
	}
	reader := NewCapabilityV2ReadService(store)
	payload, err := reader.GetInstallationRecoveryHold(context.Background(), 20, revisionTestInstallationUID)
	if err != nil {
		t.Fatalf("GetInstallationRecoveryHold: %v", err)
	}
	if payload.RecoveryHold == nil || payload.RecoveryHold.SourceOperationID != revisionTestOperationUID {
		t.Fatalf("unexpected hold payload: %#v", payload)
	}
	encoded, _ := json.Marshal(payload)
	for _, forbidden := range []string{"hidden", "k8s-secret://", "clusters/c", `"sourceOperationId":"60"`} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("recovery hold leaked %q: %s", forbidden, encoded)
		}
	}

	wrongCluster := uint64(99)
	store.sourceOperation.ClusterID = &wrongCluster
	_, err = reader.GetInstallationRecoveryHold(context.Background(), 20, revisionTestInstallationUID)
	if !errors.Is(err, ErrCapabilityV2ProjectionInvalid) {
		t.Fatalf("cross-scope source operation error = %v, want projection invalid", err)
	}

	store.sourceOperation.ClusterID = revisionUint64Pointer(20)
	store.hold.EvidenceJSONRedacted = `{`
	_, err = reader.GetInstallationRecoveryHold(context.Background(), 20, revisionTestInstallationUID)
	if !errors.Is(err, ErrCapabilityV2ProjectionInvalid) {
		t.Fatalf("invalid recovery evidence error = %v, want projection invalid", err)
	}
}

func TestInstallationDiffUsesOnlyFreshPersistedObservation(t *testing.T) {
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	store := newRevisionReadStoreFixture(now)
	store.installation.CurrentRevisionID = revisionUint64Pointer(store.revision.ID)
	store.installation.SyncStatus = string(capability.SyncOutOfSync)
	reader := NewCapabilityV2ReadService(store)
	reader.now = func() time.Time { return now }

	payload, err := reader.GetInstallationDiff(context.Background(), 20, revisionTestInstallationUID)
	if err != nil {
		t.Fatalf("GetInstallationDiff: %v", err)
	}
	if payload.State != capability.DriftModified || payload.ReasonCode != "PERSISTED_OBSERVATION_OUT_OF_SYNC" ||
		payload.LiveReadPerformed || payload.DetailAvailable || len(payload.DesiredResources) != 1 {
		t.Fatalf("unexpected persisted diff: %#v", payload)
	}
	if store.revisionByIDGets != 1 {
		t.Fatalf("expected one scoped database revision read, got %d", store.revisionByIDGets)
	}

	stale := now.Add(-11 * time.Minute)
	store.installation.LastReconciledAt = &stale
	payload, err = reader.GetInstallationDiff(context.Background(), 20, revisionTestInstallationUID)
	if err != nil {
		t.Fatal(err)
	}
	if payload.State != capability.DriftUnknown || payload.ReasonCode != "PERSISTED_OBSERVATION_STALE" {
		t.Fatalf("stale observation did not fail closed: %#v", payload)
	}
}

func TestRevisionReadServiceCannotInvokeKubernetesOrMutationMethods(t *testing.T) {
	parsed, err := parser.ParseFile(token.NewFileSet(), "capability_v2_revision_read_service.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("parse revision service imports: %v", err)
	}
	for _, imported := range parsed.Imports {
		path := strings.Trim(imported.Path.Value, `"`)
		if strings.Contains(path, "k8s.io/client-go") || strings.Contains(path, "plugins/kubernetes/lifecycle") {
			t.Fatalf("GET projection must not acquire a live Kubernetes reader: %s", path)
		}
	}
	parsed, err = parser.ParseFile(token.NewFileSet(), "capability_v2_revision_read_service.go", nil, 0)
	if err != nil {
		t.Fatalf("parse revision service source: %v", err)
	}
	forbidden := map[string]struct{}{"Create": {}, "Update": {}, "Patch": {}, "Delete": {}, "DetectDrift": {}}
	ast.Inspect(parsed, func(node ast.Node) bool {
		selector, ok := node.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if _, blocked := forbidden[selector.Sel.Name]; blocked {
			t.Errorf("read service must not invoke %s", selector.Sel.Name)
		}
		return true
	})
}

func revisionTimePointer(value time.Time) *time.Time { return &value }
func revisionUint64Pointer(value uint64) *uint64     { return &value }
