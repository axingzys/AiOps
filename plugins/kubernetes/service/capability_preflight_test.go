// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"crypto/sha256"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

const capabilityPreflightTestPackageVersion = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

func TestCapabilityPreflightPermissionProjectionKeepsPrivatePersistenceStable(t *testing.T) {
	internal := capability.KubernetesAccess{
		Group: "apps", Resource: "deployments", Subresource: "status", Verb: "patch",
		Namespace: "logging", Name: "loki",
	}
	persisted, err := json.Marshal(internal)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(persisted), `"Group":"apps"`) {
		t.Fatalf("private persisted wire shape changed: %s", persisted)
	}
	public, err := json.Marshal(projectCapabilityPreflightPermissions([]capability.KubernetesAccess{internal}))
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"group":"apps","resource":"deployments","subresource":"status","verb":"patch","namespace":"logging","name":"loki"}]`
	if string(public) != want {
		t.Fatalf("public permissions JSON = %s, want %s", public, want)
	}

	privateSummary, err := json.Marshal(CapabilityPreflightDiffSummary{
		Create: 1, Update: 2, Unchanged: 3, Conflict: 4, Unknown: 5, Total: 15,
	})
	if err != nil {
		t.Fatal(err)
	}
	oldWire := `{"create":1,"update":2,"unchanged":3,"conflict":4,"unknown":5,"total":15}`
	if string(privateSummary) != oldWire {
		t.Fatalf("private diff summary wire shape changed: %s", privateSummary)
	}
	publicSummary, err := json.Marshal(projectCapabilityPreflightDiffSummary(CapabilityPreflightDiffSummary{}))
	if err != nil {
		t.Fatal(err)
	}
	if string(publicSummary) != `{"create":0,"update":0,"delete":0,"retain":0,"unchanged":0,"conflict":0,"unknown":0,"total":0}` {
		t.Fatalf("public diff summary omitted closed counters: %s", publicSummary)
	}
}

func TestCapabilityPreflightFailsClosedWithoutKindAllowlist(t *testing.T) {
	resolver := &capabilityPreflightResolverStub{}
	runner := &capabilityPreflightRunnerStub{}
	service := newCapabilityPreflightTestService(t, resolver, runner, nil)

	_, err := service.Create(context.Background(), capabilityPreflightTestCreateRequest())
	if !errors.Is(err, ErrCapabilityPreflightDisabled) {
		t.Fatalf("Create error = %v, want disabled", err)
	}
	if resolver.callCount() != 0 || runner.callCount() != 0 {
		t.Fatal("disabled target reached resolver or lifecycle preflight")
	}
}

func TestCapabilityPreflightPersistsScopedReceiptAndRedactsEvidence(t *testing.T) {
	resolver := &capabilityPreflightResolverStub{resolved: capabilityPreflightTestResolved()}
	runner := &capabilityPreflightRunnerStub{result: capabilityPreflightTestRunResult()}
	gate := NewStaticKindCapabilityPreflightGate(CapabilityPreflightTarget{ClusterID: 20, PackageKey: "opshub-logging"})
	service := newCapabilityPreflightTestService(t, resolver, runner, gate)

	receipt, err := service.Create(context.Background(), capabilityPreflightTestCreateRequest())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if receipt.SchemaVersion != capability.SchemaVersion || receipt.PreflightToken == "" || receipt.Replayed {
		t.Fatalf("unexpected receipt: %+v", receipt)
	}
	if !receipt.HMACProtected {
		t.Fatalf("execution HMAC protection marker missing: %+v", receipt)
	}
	if !receipt.ReceiptHMACProtected {
		t.Fatalf("receipt binding metadata missing: %+v", receipt)
	}
	if receipt.DiffSummary.Create != 1 || receipt.DiffSummary.Total != 1 || receipt.RiskSummary.High != 1 {
		t.Fatalf("summary mismatch: diff=%+v risk=%+v", receipt.DiffSummary, receipt.RiskSummary)
	}

	manifest, err := service.GetRenderedManifest(context.Background(), 20, 7, receipt.PreflightToken)
	if err != nil {
		t.Fatalf("GetRenderedManifest: %v", err)
	}
	if !manifest.Redacted || !strings.Contains(manifest.Manifest, `"value": "[REDACTED]"`) {
		t.Fatalf("manifest was not structurally redacted: %s", manifest.Manifest)
	}
	for _, forbidden := range []string{"p@ssw0rd-value", strings.Repeat("e", 64), "chart archive"} {
		if strings.Contains(manifest.Manifest, forbidden) {
			t.Fatalf("manifest leaked %q: %s", forbidden, manifest.Manifest)
		}
	}
	changes, err := service.GetResourceChanges(context.Background(), 20, 7, receipt.PreflightToken)
	if err != nil || len(changes.Items) != 1 || changes.Items[0].Name != "loki" {
		t.Fatalf("resource changes = %+v, err=%v", changes, err)
	}
	if encoded, _ := json.Marshal(receipt); strings.Contains(string(encoded), strings.Repeat("e", 64)) ||
		strings.Contains(string(encoded), "executorCredentialVersion") ||
		strings.Contains(string(encoded), "macKeyVersion") || strings.Contains(string(encoded), "receiptHmacKeyVersion") {
		t.Fatalf("execution MAC or internal key version leaked in API receipt: %s", encoded)
	}
	binding, err := service.GetExecutionBinding(context.Background(), 20, 7, receipt.PreflightToken)
	if err != nil {
		t.Fatalf("GetExecutionBinding: %v", err)
	}
	if binding.ExecutorRef != "kind-executor" || binding.ExecutorCredentialVersion != "v1" || binding.ExecutionBundleMAC != strings.Repeat("e", 64) {
		t.Fatalf("unexpected internal execution binding: %+v", binding)
	}
	repository := service.repository.(*MemoryCapabilityPreflightRepository)
	uid, _, err := service.tokens.Verify(receipt.PreflightToken, 20, 7, service.now())
	if err != nil {
		t.Fatal(err)
	}
	repository.mu.Lock()
	stored := repository.byUID[uid]
	if !strings.Contains(stored.CanonicalCommandJSONRedacted, `"credentialVersion":"v1"`) || strings.Contains(stored.CanonicalCommandJSONRedacted, "chart archive") {
		repository.mu.Unlock()
		t.Fatalf("canonical command did not bind safe executor metadata: %s", stored.CanonicalCommandJSONRedacted)
	}
	repository.mu.Unlock()
}

func TestCapabilityPreflightReceiptBindingSurvivesMySQLJSONFormatting(t *testing.T) {
	resolver := &capabilityPreflightResolverStub{resolved: capabilityPreflightTestResolved()}
	runner := &capabilityPreflightRunnerStub{result: capabilityPreflightTestRunResult()}
	gate := NewStaticKindCapabilityPreflightGate(CapabilityPreflightTarget{ClusterID: 20, PackageKey: "opshub-logging"})
	service := newCapabilityPreflightTestService(t, resolver, runner, gate)

	receipt, err := service.Create(context.Background(), capabilityPreflightTestCreateRequest())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	uid, _, err := service.tokens.Verify(receipt.PreflightToken, 20, 7, service.now())
	if err != nil {
		t.Fatal(err)
	}
	repository := service.repository.(*MemoryCapabilityPreflightRepository)
	repository.mu.Lock()
	stored := repository.byUID[uid]
	// Native MySQL JSON columns may return an equivalent document with a
	// different object-key order and whitespace than the bytes inserted.
	stored.TargetJSON = "{\n  \"releaseName\": \"loki\",\n  \"namespace\": \"logging\"\n}"
	stored.CanonicalCommandJSONRedacted = mysqlFormattedJSONForPreflightTest(t, stored.CanonicalCommandJSONRedacted)
	stored.EffectiveValuesRedactedJSON = "{ \"existingSecretName\" : \"loki-storage\" }"
	stored.SecretRefVersionsJSON = "[ ]"
	repository.byUID[uid] = stored
	repository.mu.Unlock()

	if _, err := service.GetExecutionBinding(context.Background(), 20, 7, receipt.PreflightToken); err != nil {
		t.Fatalf("GetExecutionBinding after JSON-column rewrite: %v", err)
	}
}

func TestCapabilityPreflightRejectsTamperedExecutorCredentialBinding(t *testing.T) {
	repository := NewMemoryCapabilityPreflightRepository()
	codec, err := NewHMACCapabilityPreflightTokenCodec([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	resolver := &capabilityPreflightResolverStub{resolved: capabilityPreflightTestResolved()}
	runner := &capabilityPreflightRunnerStub{result: capabilityPreflightTestRunResult()}
	service, err := NewCapabilityPreflightService(repository, resolver, runner,
		NewStaticKindCapabilityPreflightGate(CapabilityPreflightTarget{ClusterID: 20, PackageKey: "opshub-logging"}), codec, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC) }
	receipt, err := service.Create(context.Background(), capabilityPreflightTestCreateRequest())
	if err != nil {
		t.Fatal(err)
	}
	uid, _, err := codec.Verify(receipt.PreflightToken, 20, 7, service.now())
	if err != nil {
		t.Fatal(err)
	}
	repository.mu.Lock()
	stored := repository.byUID[uid]
	var result map[string]any
	if err := json.Unmarshal([]byte(stored.ResultJSON), &result); err != nil {
		repository.mu.Unlock()
		t.Fatal(err)
	}
	result["executorCredentialVersion"] = "attacker-version"
	tampered, _ := json.Marshal(result)
	stored.ResultJSON = string(tampered)
	repository.byUID[uid] = stored
	repository.mu.Unlock()

	_, err = service.GetExecutionBinding(context.Background(), 20, 7, receipt.PreflightToken)
	if !errors.Is(err, ErrCapabilityPreflightEvidenceUnsafe) {
		t.Fatalf("tampered credential binding error = %v", err)
	}
}

func TestCapabilityPreflightIdempotentReplaySkipsResolverAndRunner(t *testing.T) {
	resolver := &capabilityPreflightResolverStub{resolved: capabilityPreflightTestResolved()}
	runner := &capabilityPreflightRunnerStub{result: capabilityPreflightTestRunResult()}
	gate := NewStaticKindCapabilityPreflightGate(CapabilityPreflightTarget{ClusterID: 20, PackageKey: "opshub-logging"})
	service := newCapabilityPreflightTestService(t, resolver, runner, gate)
	request := capabilityPreflightTestCreateRequest()

	first, err := service.Create(context.Background(), request)
	if err != nil {
		t.Fatalf("first Create: %v", err)
	}
	second, err := service.Create(context.Background(), request)
	if err != nil {
		t.Fatalf("second Create: %v", err)
	}
	if !second.Replayed || second.PreflightToken != first.PreflightToken {
		t.Fatalf("idempotent replay mismatch: first=%+v second=%+v", first, second)
	}
	if resolver.callCount() != 1 || runner.callCount() != 1 {
		t.Fatalf("replay performed work: resolver=%d runner=%d", resolver.callCount(), runner.callCount())
	}

	request.Intent.Target = json.RawMessage(`{"releaseName":"different"}`)
	_, err = service.Create(context.Background(), request)
	if !errors.Is(err, ErrCapabilityPreflightIdempotencyConflict) {
		t.Fatalf("conflicting replay error = %v", err)
	}
	if resolver.callCount() != 1 || runner.callCount() != 1 {
		t.Fatal("conflicting replay reached resolver or runner")
	}
}

func TestCapabilityPreflightTokenIsActorClusterScopedAndExpires(t *testing.T) {
	resolver := &capabilityPreflightResolverStub{resolved: capabilityPreflightTestResolved()}
	runner := &capabilityPreflightRunnerStub{result: capabilityPreflightTestRunResult()}
	gate := NewStaticKindCapabilityPreflightGate(CapabilityPreflightTarget{ClusterID: 20, PackageKey: "opshub-logging"})
	service := newCapabilityPreflightTestService(t, resolver, runner, gate)
	receipt, err := service.Create(context.Background(), capabilityPreflightTestCreateRequest())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if _, err := service.GetResourceChanges(context.Background(), 21, 7, receipt.PreflightToken); !errors.Is(err, ErrCapabilityPreflightNotFound) {
		t.Fatalf("cross-cluster token error = %v", err)
	}
	if _, err := service.GetResourceChanges(context.Background(), 20, 8, receipt.PreflightToken); !errors.Is(err, ErrCapabilityPreflightNotFound) {
		t.Fatalf("cross-actor token error = %v", err)
	}
	tamperedSuffix := "A"
	if strings.HasSuffix(receipt.PreflightToken, tamperedSuffix) {
		tamperedSuffix = "B"
	}
	tampered := receipt.PreflightToken[:len(receipt.PreflightToken)-1] + tamperedSuffix
	if _, err := service.GetResourceChanges(context.Background(), 20, 7, tampered); !errors.Is(err, ErrCapabilityPreflightNotFound) {
		t.Fatalf("tampered token error = %v", err)
	}
	service.now = func() time.Time { return time.Date(2026, 9, 5, 10, 11, 0, 0, time.UTC) }
	if _, err := service.GetResourceChanges(context.Background(), 20, 7, receipt.PreflightToken); !errors.Is(err, ErrCapabilityPreflightExpired) {
		t.Fatalf("expired token error = %v", err)
	}
}

func TestCapabilityPreflightRejectsInlineSecretBeforeGateOrResolve(t *testing.T) {
	resolver := &capabilityPreflightResolverStub{resolved: capabilityPreflightTestResolved()}
	runner := &capabilityPreflightRunnerStub{result: capabilityPreflightTestRunResult()}
	gate := NewStaticKindCapabilityPreflightGate(CapabilityPreflightTarget{ClusterID: 20, PackageKey: "opshub-logging"})
	service := newCapabilityPreflightTestService(t, resolver, runner, gate)
	request := capabilityPreflightTestCreateRequest()
	request.Intent.Values = json.RawMessage(`{"adminPassword":"do-not-store"}`)

	_, err := service.Create(context.Background(), request)
	if !errors.Is(err, ErrCapabilityPreflightInlineSecret) {
		t.Fatalf("Create error = %v, want inline-secret rejection", err)
	}
	if resolver.callCount() != 0 || runner.callCount() != 0 {
		t.Fatal("inline secret reached preflight dependencies")
	}
}

func TestMemoryCapabilityPreflightRepositoryIsRaceSafeAndIdempotent(t *testing.T) {
	repository := NewMemoryCapabilityPreflightRepository()
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	base := capabilityPreflightStoredRow(now)
	const workers = 32
	results := make(chan string, workers)
	errorsFound := make(chan error, workers)
	var wait sync.WaitGroup
	for index := 0; index < workers; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			row := base
			uid, err := capability.NewUID()
			if err != nil {
				errorsFound <- err
				return
			}
			row.UID = uid
			stored, _, err := repository.SaveIdempotent(context.Background(), row, now)
			if err != nil {
				errorsFound <- err
				return
			}
			results <- stored.UID
		}()
	}
	wait.Wait()
	close(results)
	close(errorsFound)
	for err := range errorsFound {
		t.Fatalf("SaveIdempotent: %v", err)
	}
	var first string
	for uid := range results {
		if first == "" {
			first = uid
		}
		if uid != first {
			t.Fatalf("idempotent insert returned multiple UIDs: %s and %s", first, uid)
		}
	}
}

func TestCapabilityPreflightConstructorRejectsUnsafeTTLAndWeakTokenKey(t *testing.T) {
	if _, err := NewHMACCapabilityPreflightTokenCodec([]byte("short")); err == nil {
		t.Fatal("weak token key was accepted")
	}
	codec, _ := NewHMACCapabilityPreflightTokenCodec([]byte("0123456789abcdef0123456789abcdef"))
	_, err := NewCapabilityPreflightService(NewMemoryCapabilityPreflightRepository(), &capabilityPreflightResolverStub{}, &capabilityPreflightRunnerStub{}, nil, codec, 31*time.Minute)
	if err == nil {
		t.Fatal("TTL above the maximum was accepted")
	}
}

func TestLifecycleCapabilityPreflightRunnerUsesEngineAndDigestBoundDisplayRender(t *testing.T) {
	run := capabilityPreflightTestRunResult()
	renderer := &capabilityPreflightRendererStub{bundle: run.Bundle}
	engine := &lifecycle.PreflightEngine{
		Renderer:   renderer,
		Authorizer: capability.DualAuthorizer{Product: allowCapabilityPreflightProductAuthorizer{}, Kubernetes: allowCapabilityPreflightKubernetesAuthorizer{}},
		Ownership:  allowCapabilityPreflightOwnership{}, DryRunner: allowCapabilityPreflightDryRun{},
		Baseline:  fixedCapabilityPreflightBaseline(strings.Repeat("b", 64)),
		Signer:    lifecycle.HMACBundleSigner{KeyVersion: "preflight-key-v1", Key: []byte("abcdef0123456789abcdef0123456789")},
		Resources: fixedCapabilityPreflightResourceResolver{},
		Mutations: fixedCapabilityPreflightMutationPlanner{},
	}
	runner := LifecycleCapabilityPreflightRunner{Engine: engine, Changes: createCapabilityPreflightChangeSummarizer{}}
	result, err := runner.Run(context.Background(), capabilityPreflightTestResolved().Request)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if renderer.callCount() != 3 {
		t.Fatalf("render count = %d, want lifecycle double render plus bound display render", renderer.callCount())
	}
	if result.Bundle.Digest() != result.Result.DisplayManifestDigest || len(result.Changes) != 1 {
		t.Fatalf("runner returned unbound display evidence: %+v", result)
	}
}

func TestGormCapabilityPreflightRepositorySerializesIdempotentInsertWithMySQLAdvisoryLock(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	receipt := capabilityPreflightStoredRow(now)
	receipt.UID = "01ARZ3NDEKTSV4RRFFQ69G5FAW"
	existingUID := "01ARZ3NDEKTSV4RRFFQ69G5FAX"

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT GET_LOCK\(\?, \?\)`).WithArgs(sqlmock.AnyArg(), 5).
		WillReturnRows(sqlmock.NewRows([]string{"GET_LOCK"}).AddRow(1))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_preflights`").
		WithArgs(receipt.ClusterID, receipt.OperatorID, receipt.RequestHash, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "uid", "cluster_id", "operator_id", "request_hash", "render_context_hash", "expires_at"}).
			AddRow(99, existingUID, receipt.ClusterID, receipt.OperatorID, receipt.RequestHash, receipt.RenderContextHash, receipt.ExpiresAt))
	mock.ExpectExec(`SELECT RELEASE_LOCK\(\?\)`).WithArgs(sqlmock.AnyArg()).WillReturnResult(driver.RowsAffected(1))
	mock.ExpectCommit()

	stored, created, err := NewGormCapabilityPreflightRepository(db).SaveIdempotent(context.Background(), receipt, now)
	if err != nil {
		t.Fatalf("SaveIdempotent: %v", err)
	}
	if created || stored.UID != existingUID {
		t.Fatalf("stored=%+v created=%v", stored, created)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func newCapabilityPreflightTestService(t *testing.T, resolver CapabilityPreflightResolver, runner CapabilityPreflightRunner, gate CapabilityPreflightGate) *CapabilityPreflightService {
	t.Helper()
	codec, err := NewHMACCapabilityPreflightTokenCodec([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewCapabilityPreflightService(NewMemoryCapabilityPreflightRepository(), resolver, runner, gate, codec, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC) }
	return service
}

func capabilityPreflightTestCreateRequest() CapabilityPreflightCreateRequest {
	return CapabilityPreflightCreateRequest{
		ClusterID: 20, ActorID: 7, ActorName: "operator", IdempotencyKey: "preflight-request-001",
		Intent: CapabilityPreflightIntent{
			PackageKey: "opshub-logging", PackageVersion: capabilityPreflightTestPackageVersion,
			Action: capability.ActionInstallationInstall, Target: json.RawMessage(`{"namespace":"logging","releaseName":"loki"}`),
			Values: json.RawMessage(`{"existingSecretName":"loki-storage"}`), SecretReferences: []string{},
		},
	}
}

func capabilityPreflightTestResolved() ResolvedCapabilityPreflight {
	return ResolvedCapabilityPreflight{
		PackageKey: "opshub-logging", PackageVersionID: 11, PackageVersionUID: capabilityPreflightTestPackageVersion,
		ArtifactDigest: strings.Repeat("a", 64),
		Request: lifecycle.PreflightRequest{
			Action:   capability.ActionInstallationInstall,
			Actor:    capability.ActorIdentity{UID: "user-7", TenantUID: "tenant-1", Roles: []capability.ProductRole{capability.RoleInstaller}},
			Executor: capability.ExecutorIdentity{Ref: "kind-executor", CredentialVersion: "v1"},
			Scope:    capability.AuthorizationScope{ClusterUID: "kind-cluster-uid", Namespace: "logging"},
			Render: lifecycle.RenderCommand{
				ChartArchive: []byte("chart archive"), ReleaseName: "loki", Namespace: "logging", Revision: 1,
				Values: map[string]any{"existingSecretName": "loki-storage"},
				OwnershipAnnotations: map[string]string{
					lifecycle.AnnotationInstallationUID: capabilityPreflightTestPackageVersion,
					lifecycle.AnnotationOwnershipEpoch:  "1",
				},
			},
			SecretRefs: []capability.CanonicalSecretRef{},
		},
	}
}

func capabilityPreflightTestRunResult() CapabilityPreflightRunResult {
	object := lifecycle.RenderedObject{
		Source: "templates/deployment.yaml", APIVersion: "apps/v1", Kind: "Deployment", Namespace: "logging", Name: "loki",
		Object: map[string]any{
			"apiVersion": "apps/v1", "kind": "Deployment",
			"metadata": map[string]any{"name": "loki", "namespace": "logging"},
			"spec": map[string]any{"template": map[string]any{"spec": map[string]any{"containers": []any{
				map[string]any{"name": "loki", "env": []any{map[string]any{"name": "DB_PASSWORD", "value": "p@ssw0rd-value"}}},
			}}}},
		},
	}
	canonical, _ := json.Marshal(object.Object)
	object.Canonical = canonical
	bundle := lifecycle.RenderedBundle{RendererVersion: lifecycle.RendererVersion, Regular: []lifecycle.RenderedObject{object}}
	risks := []lifecycle.Risk{{Code: "CLUSTER_SCOPED_RESOURCE", Severity: "High", ResourceIdentity: object.Identity(), Message: "approval required", RequiresApproval: true}}
	return CapabilityPreflightRunResult{
		Result: lifecycle.PreflightResult{
			RendererVersion: bundle.RendererVersion, DisplayManifestDigest: bundle.Digest(),
			ExecutionBundleMAC: strings.Repeat("e", 64), MACKeyVersion: "preflight-key-v1",
			ResourceBaselineHash: strings.Repeat("b", 64),
			CRDBaselineHash:      strings.Repeat("c", 64),
			RegularBaselineHash:  strings.Repeat("d", 64),
			SecretBaselineHash:   strings.Repeat("f", 64),
			RiskSetHash:          lifecycle.RiskSetHash(risks),
			Risks:                risks, RegularCount: 1,
			Accesses: []capability.KubernetesAccess{{Group: "apps", Resource: "deployments", Verb: "create", Namespace: "logging", Name: "loki"}},
		},
		Bundle:  bundle,
		Changes: []CapabilityPreflightChangeDecision{{ResourceIdentity: object.Identity(), ChangeType: CapabilityPreflightChangeCreate, Summary: "new workload"}},
	}
}

func mysqlFormattedJSONForPreflightTest(t *testing.T, raw string) string {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		t.Fatal(err)
	}
	formatted, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(formatted)
}

func capabilityPreflightStoredRow(now time.Time) model.Preflight {
	return model.Preflight{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: capabilityPreflightTestPackageVersion},
		ClusterID:            20, OperatorID: 7, RequestHash: strings.Repeat("a", 64), RenderContextHash: strings.Repeat("b", 64),
		ExpiresAt: now.Add(10 * time.Minute),
	}
}

type capabilityPreflightResolverStub struct {
	mu       sync.Mutex
	calls    int
	resolved ResolvedCapabilityPreflight
	err      error
}

func (stub *capabilityPreflightResolverStub) Resolve(context.Context, CapabilityPreflightResolveRequest) (ResolvedCapabilityPreflight, error) {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	stub.calls++
	return stub.resolved, stub.err
}

func (stub *capabilityPreflightResolverStub) callCount() int {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return stub.calls
}

type capabilityPreflightRunnerStub struct {
	mu     sync.Mutex
	calls  int
	result CapabilityPreflightRunResult
	err    error
}

func (stub *capabilityPreflightRunnerStub) Run(context.Context, lifecycle.PreflightRequest) (CapabilityPreflightRunResult, error) {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	stub.calls++
	return stub.result, stub.err
}

func (stub *capabilityPreflightRunnerStub) callCount() int {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return stub.calls
}

type capabilityPreflightRendererStub struct {
	mu     sync.Mutex
	calls  int
	bundle lifecycle.RenderedBundle
}

func (stub *capabilityPreflightRendererStub) Render(context.Context, lifecycle.RenderCommand) (lifecycle.RenderedBundle, error) {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	stub.calls++
	return stub.bundle, nil
}

func (stub *capabilityPreflightRendererStub) callCount() int {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return stub.calls
}

type allowCapabilityPreflightProductAuthorizer struct{}

func (allowCapabilityPreflightProductAuthorizer) Authorize(context.Context, capability.ActorIdentity, capability.ProductPermission, capability.AuthorizationScope) error {
	return nil
}

type allowCapabilityPreflightKubernetesAuthorizer struct{}

func (allowCapabilityPreflightKubernetesAuthorizer) Review(context.Context, capability.ExecutorIdentity, capability.AuthorizationScope, capability.KubernetesAccess) (bool, string, error) {
	return true, "", nil
}

type allowCapabilityPreflightOwnership struct{}

func (allowCapabilityPreflightOwnership) Check(_ context.Context, object lifecycle.RenderedObject) (lifecycle.ObjectCheckResult, error) {
	return lifecycle.ObjectCheckResult{Identity: object.Identity(), Allowed: true}, nil
}

type allowCapabilityPreflightDryRun struct{}

func (allowCapabilityPreflightDryRun) DryRun(context.Context, string, lifecycle.RenderedObject) error {
	return nil
}

type fixedCapabilityPreflightBaseline string

func (baseline fixedCapabilityPreflightBaseline) Hash(context.Context, []lifecycle.RenderedObject) (string, error) {
	return string(baseline), nil
}

type fixedCapabilityPreflightResourceResolver struct{}

func (fixedCapabilityPreflightResourceResolver) Resolve(context.Context, string, string) (lifecycle.ResourceMapping, error) {
	return lifecycle.ResourceMapping{Group: "apps", Resource: "deployments", Namespaced: true}, nil
}

type fixedCapabilityPreflightMutationPlanner struct{}

func (fixedCapabilityPreflightMutationPlanner) PlanHelmMutation(_ context.Context, request lifecycle.HelmMutationPlanRequest) (lifecycle.HelmMutationPlan, error) {
	empty := sha256.Sum256([]byte("null"))
	plan := lifecycle.HelmMutationPlan{
		SchemaVersion: "opshub-helm-mutation-plan/v1", Action: capability.ActionInstallationInstall,
		Namespace: request.Namespace, ReleaseName: request.ReleaseName, ReleaseStorageState: "absent",
		ReleaseStorageSecretName:   "sh.helm.release.v1." + request.ReleaseName + ".v1",
		ReleaseStorageBaselineHash: strings.Repeat("a", 64),
		TargetLiveBaselineHash:     fmt.Sprintf("%x", empty[:]),
		LiveRemovalBaselineHash:    fmt.Sprintf("%x", empty[:]),
	}
	encoded, err := json.Marshal(plan)
	if err != nil {
		return lifecycle.HelmMutationPlan{}, err
	}
	digest := sha256.Sum256(encoded)
	plan.PlanHash = fmt.Sprintf("%x", digest[:])
	return plan, lifecycle.ValidateHelmMutationPlan(plan)
}

func (fixedCapabilityPreflightMutationPlanner) VerifyHelmMutation(ctx context.Context, request lifecycle.HelmMutationPlanRequest, expected lifecycle.HelmMutationPlan) error {
	actual, err := (fixedCapabilityPreflightMutationPlanner{}).PlanHelmMutation(ctx, request)
	if err != nil || actual.PlanHash != expected.PlanHash {
		return lifecycle.ErrHelmMutationPlanChanged
	}
	return nil
}

type createCapabilityPreflightChangeSummarizer struct{}

func (createCapabilityPreflightChangeSummarizer) Summarize(_ context.Context, objects []lifecycle.RenderedObject) ([]CapabilityPreflightChangeDecision, error) {
	result := make([]CapabilityPreflightChangeDecision, 0, len(objects))
	for _, object := range objects {
		result = append(result, CapabilityPreflightChangeDecision{ResourceIdentity: object.Identity(), ChangeType: CapabilityPreflightChangeCreate})
	}
	return result, nil
}
