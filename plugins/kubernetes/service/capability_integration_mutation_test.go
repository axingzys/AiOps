// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

type capabilityIntegrationDNSResolverStub struct{}

func (capabilityIntegrationDNSResolverStub) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	return []net.IPAddr{{IP: net.ParseIP("203.0.113.20")}}, nil
}

type capabilityIntegrationSecurityResolverStub struct {
	value CapabilityIntegrationSecurityContext
	err   error
	calls atomic.Int64
}

func (resolver *capabilityIntegrationSecurityResolverStub) ResolveIntegrationSecurity(context.Context, uint64, uint64) (CapabilityIntegrationSecurityContext, error) {
	resolver.calls.Add(1)
	return resolver.value, resolver.err
}

type capabilityIntegrationAuthorizationCall struct {
	action   capability.ActionName
	actor    capability.ActorIdentity
	executor capability.ExecutorIdentity
	accesses []capability.KubernetesAccess
}

type capabilityIntegrationAuthorizerStub struct {
	mu    sync.Mutex
	err   error
	calls []capabilityIntegrationAuthorizationCall
}

func (authorizer *capabilityIntegrationAuthorizerStub) Authorize(
	_ context.Context,
	actor capability.ActorIdentity,
	executor capability.ExecutorIdentity,
	action capability.ActionName,
	_ capability.AuthorizationScope,
	accesses []capability.KubernetesAccess,
) error {
	authorizer.mu.Lock()
	defer authorizer.mu.Unlock()
	authorizer.calls = append(authorizer.calls, capabilityIntegrationAuthorizationCall{
		action: action, actor: actor, executor: executor, accesses: append([]capability.KubernetesAccess(nil), accesses...),
	})
	return authorizer.err
}

type capabilityIntegrationDriverStub struct {
	mu            sync.Mutex
	validateCalls int
	testCalls     int
	validateErr   error
	testErr       error
	probe         CapabilityIntegrationProbeResult
}

func (driver *capabilityIntegrationDriverStub) ValidateConfig(_ context.Context, config CapabilityIntegrationDriverConfig) error {
	driver.mu.Lock()
	defer driver.mu.Unlock()
	driver.validateCalls++
	if config.EndpointURL == "" || len(config.NonSensitiveConfig) == 0 {
		return errors.New("configuration was not canonicalized")
	}
	return driver.validateErr
}

func (driver *capabilityIntegrationDriverStub) TestConnection(_ context.Context, request CapabilityIntegrationConnectionTest) (CapabilityIntegrationProbeResult, error) {
	driver.mu.Lock()
	defer driver.mu.Unlock()
	driver.testCalls++
	if request.HTTPClient == nil {
		return CapabilityIntegrationProbeResult{}, errors.New("SSRF-safe HTTP client was not supplied")
	}
	return driver.probe, driver.testErr
}

type capabilityIntegrationHarness struct {
	service    *CapabilityIntegrationService
	repository *MemoryCapabilityIntegrationRepository
	security   *capabilityIntegrationSecurityResolverStub
	authorizer *capabilityIntegrationAuthorizerStub
	driver     *capabilityIntegrationDriverStub
	now        *time.Time
}

func newCapabilityIntegrationHarness(t *testing.T, gate CapabilityIntegrationMutationGate) capabilityIntegrationHarness {
	t.Helper()
	now := time.Date(2026, time.September, 5, 8, 0, 0, 123000000, time.UTC)
	repository := NewMemoryCapabilityIntegrationRepository()
	security := &capabilityIntegrationSecurityResolverStub{value: CapabilityIntegrationSecurityContext{
		Actor:      capability.ActorIdentity{UID: "user-7", TenantUID: "tenant-a", Roles: []capability.ProductRole{capability.RoleOperator}},
		Executor:   capability.ExecutorIdentity{Ref: "kubeconfig://cluster-kind/operator", CredentialVersion: "rv-17"},
		ClusterUID: "cluster-kind",
	}}
	authorizer := &capabilityIntegrationAuthorizerStub{}
	driver := &capabilityIntegrationDriverStub{probe: CapabilityIntegrationProbeResult{
		Health: capability.HealthHealthy, Capabilities: map[string]bool{"query": true, "tail": true},
	}}
	codec, err := NewVersionedHMACCapabilityIntegrationTokenCodec("integration-test-v1", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("NewVersionedHMACCapabilityIntegrationTokenCodec: %v", err)
	}
	policy := lifecycle.DefaultIntegrationEndpointPolicy()
	policy.DNSResolver = capabilityIntegrationDNSResolverStub{}
	service, err := NewCapabilityIntegrationServiceWithRepository(
		repository, security, authorizer, gate,
		StaticCapabilityIntegrationDriverRegistry{"loki": driver}, policy, codec, 5*time.Minute,
	)
	if err != nil {
		t.Fatalf("NewCapabilityIntegrationServiceWithRepository: %v", err)
	}
	service.now = func() time.Time { return now }
	var sequence atomic.Uint64
	service.newUID = func() (string, error) {
		value := sequence.Add(1)
		return capability.DeterministicUID(now.Add(time.Duration(value)*time.Millisecond), "integration-test", string(rune(value))), nil
	}
	return capabilityIntegrationHarness{
		service: service, repository: repository, security: security, authorizer: authorizer, driver: driver, now: &now,
	}
}

func validCapabilityIntegrationConfiguration() CapabilityIntegrationConfiguration {
	authRef := "opshub-secret://tenants/tenant-a/secrets/loki-auth?version=7"
	serverName := "loki.example.test"
	return CapabilityIntegrationConfiguration{
		EndpointURL:   "https://loki.example.test/loki",
		AuthSecretRef: &authRef,
		TLS:           CapabilityIntegrationTLSInput{Mode: "SystemCA", ServerName: &serverName},
		Config:        json.RawMessage(`{"tenant":"ops","timeoutSeconds":10}`),
	}
}

func capabilityIntegrationTestRequest(intent CapabilityIntegrationIntent, idempotencyKey string) CapabilityIntegrationTestRequest {
	return CapabilityIntegrationTestRequest{
		ClusterID: 20, ActorID: 7, ActorName: "operator", IdempotencyKey: idempotencyKey,
		IntegrationKey: "loki", Intent: intent, Configuration: validCapabilityIntegrationConfiguration(),
	}
}

func capabilityIntegrationMutationRequest(
	receipt CapabilityIntegrationTestReceiptPayload,
	idempotencyKey string,
) CapabilityIntegrationMutationRequest {
	return CapabilityIntegrationMutationRequest{
		ClusterID: 20, ActorID: 7, ActorName: "operator", IdempotencyKey: idempotencyKey,
		RequestID: "request-integration-001", IntegrationKey: "loki", IfNoneMatch: true,
		TestToken: receipt.TestToken, RequestHash: receipt.RequestHash, Configuration: validCapabilityIntegrationConfiguration(),
	}
}

func TestCapabilityIntegrationTokenRejectsTamperingAndCrossScopeUse(t *testing.T) {
	codec, err := NewVersionedHMACCapabilityIntegrationTokenCodec(
		"integration-test-v1",
		[]byte("0123456789abcdef0123456789abcdef"),
	)
	if err != nil {
		t.Fatal(err)
	}
	expiresAt := time.Date(2026, time.September, 5, 8, 5, 0, 0, time.UTC)
	token, err := codec.Mint("01ARZ3NDEKTSV4RRFFQ69G5FAV", 20, 7, expiresAt)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := codec.Verify(token, 21, 7, expiresAt.Add(-time.Minute)); !errors.Is(err, ErrCapabilityIntegrationTestNotFound) {
		t.Fatalf("cross-cluster token error = %v", err)
	}
	if _, _, err := codec.Verify(token, 20, 8, expiresAt.Add(-time.Minute)); !errors.Is(err, ErrCapabilityIntegrationTestNotFound) {
		t.Fatalf("cross-actor token error = %v", err)
	}
	replacement := byte('A')
	if token[len(token)-1] == replacement {
		replacement = 'B'
	}
	tampered := token[:len(token)-1] + string(replacement)
	if _, _, err := codec.Verify(tampered, 20, 7, expiresAt.Add(-time.Minute)); !errors.Is(err, ErrCapabilityIntegrationTestNotFound) {
		t.Fatalf("tampered token error = %v", err)
	}
}

func TestCapabilityIntegrationGateFailsClosedBeforeSecurityOrDriver(t *testing.T) {
	harness := newCapabilityIntegrationHarness(t, NewStaticKindCapabilityIntegrationGate())
	_, err := harness.service.Test(context.Background(), capabilityIntegrationTestRequest(CapabilityIntegrationIntentCreate, "test-create-0001"))
	if !errors.Is(err, ErrCapabilityIntegrationDisabled) {
		t.Fatalf("Test error = %v, want disabled", err)
	}
	if harness.security.calls.Load() != 0 || harness.driver.testCalls != 0 {
		t.Fatal("disabled integration target reached security or driver")
	}
}

func TestCapabilityIntegrationCreateUnbindRebindUpdateRetainsUIDAndReplays(t *testing.T) {
	harness := newCapabilityIntegrationHarness(t, NewStaticKindCapabilityIntegrationGate(CapabilityIntegrationTarget{ClusterID: 20, IntegrationKey: "loki"}))
	ctx := context.Background()

	createReceipt, err := harness.service.Test(ctx, capabilityIntegrationTestRequest(CapabilityIntegrationIntentCreate, "test-create-0001"))
	if err != nil {
		t.Fatalf("Test(create): %v", err)
	}
	if createReceipt.SchemaVersion != capability.SchemaVersion || createReceipt.Base.BindingID != nil || createReceipt.Base.Generation != 0 || createReceipt.Base.ETag != nil {
		t.Fatalf("unexpected create receipt base: %+v", createReceipt)
	}
	createRequest := capabilityIntegrationMutationRequest(createReceipt, "mutate-create-0001")
	created, err := harness.service.Create(ctx, createRequest)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !created.Created || created.Replayed || created.Payload.Binding.BindingStatus != "Bound" || created.Payload.Binding.Generation != 1 {
		t.Fatalf("unexpected create result: %+v", created)
	}
	bindingUID := created.Payload.Binding.ID
	if bindingUID == "" || created.Payload.Binding.ETag == "" {
		t.Fatal("create did not return stable UID and opaque ETag")
	}

	replayedCreate, err := harness.service.Create(ctx, createRequest)
	if err != nil {
		t.Fatalf("Create replay: %v", err)
	}
	if !replayedCreate.Replayed || replayedCreate.Payload.Binding.ID != bindingUID || replayedCreate.Payload.Binding.ETag != created.Payload.Binding.ETag {
		t.Fatalf("create replay changed result: %+v", replayedCreate)
	}
	conflictingCreate := createRequest
	conflictingCreate.IdempotencyKey = "mutate-create-0002"
	if _, err := harness.service.Create(ctx, conflictingCreate); !errors.Is(err, ErrCapabilityIntegrationTestAlreadyConsumed) {
		t.Fatalf("Create with consumed receipt error = %v", err)
	}

	unbound, err := harness.service.Unbind(ctx, CapabilityIntegrationMutationRequest{
		ClusterID: 20, ActorID: 7, ActorName: "operator", IdempotencyKey: "mutate-unbind-0001",
		IntegrationKey: "loki", IfMatch: created.Payload.Binding.ETag, RequestID: "request-unbind-001",
	})
	if err != nil {
		t.Fatalf("Unbind: %v", err)
	}
	if unbound.Payload.Binding.ID != bindingUID || unbound.Payload.Binding.BindingStatus != "Unbound" ||
		unbound.Payload.Binding.Generation != 2 || unbound.Payload.Binding.Endpoint != nil || unbound.Payload.Binding.Auth.Configured ||
		string(unbound.Payload.Binding.NonSensitiveConfig) != `{}` {
		t.Fatalf("logical unbind did not clear reusable config and retain UID: %+v", unbound.Payload.Binding)
	}
	replayedUnbind, err := harness.service.Unbind(ctx, CapabilityIntegrationMutationRequest{
		ClusterID: 20, ActorID: 7, ActorName: "operator", IdempotencyKey: "mutate-unbind-0001",
		IntegrationKey: "loki", IfMatch: created.Payload.Binding.ETag,
	})
	if err != nil || !replayedUnbind.Replayed || replayedUnbind.Payload.Binding.ETag != unbound.Payload.Binding.ETag {
		t.Fatalf("Unbind replay = %+v, %v", replayedUnbind, err)
	}
	if _, err := harness.service.Unbind(ctx, CapabilityIntegrationMutationRequest{
		ClusterID: 20, ActorID: 7, ActorName: "operator", IdempotencyKey: "mutate-unbind-0002",
		IntegrationKey: "loki", IfMatch: unbound.Payload.Binding.ETag,
	}); !errors.Is(err, ErrCapabilityIntegrationNotBound) {
		t.Fatalf("new-key unbind error = %v, want not bound", err)
	}

	rebindReceipt, err := harness.service.Test(ctx, capabilityIntegrationTestRequest(CapabilityIntegrationIntentRebind, "test-rebind-0001"))
	if err != nil {
		t.Fatalf("Test(rebind): %v", err)
	}
	if rebindReceipt.Base.BindingID == nil || *rebindReceipt.Base.BindingID != bindingUID || rebindReceipt.Base.Generation != 2 ||
		rebindReceipt.Base.ETag == nil || *rebindReceipt.Base.ETag != unbound.Payload.Binding.ETag {
		t.Fatalf("rebind receipt did not bind current baseline: %+v", rebindReceipt.Base)
	}
	rebindRequest := capabilityIntegrationMutationRequest(rebindReceipt, "mutate-rebind-0001")
	rebindRequest.IfNoneMatch = false
	rebindRequest.IfMatch = unbound.Payload.Binding.ETag
	rebound, err := harness.service.Rebind(ctx, rebindRequest)
	if err != nil {
		t.Fatalf("Rebind: %v", err)
	}
	if rebound.Payload.Binding.ID != bindingUID || rebound.Payload.Binding.Generation != 3 || rebound.Payload.Binding.BindingStatus != "Bound" {
		t.Fatalf("rebind created a new identity or wrong generation: %+v", rebound.Payload.Binding)
	}

	updateReceipt, err := harness.service.Test(ctx, capabilityIntegrationTestRequest(CapabilityIntegrationIntentUpdate, "test-update-0001"))
	if err != nil {
		t.Fatalf("Test(update): %v", err)
	}
	updateRequest := capabilityIntegrationMutationRequest(updateReceipt, "mutate-update-0001")
	updateRequest.IfNoneMatch = false
	updateRequest.IfMatch = rebound.Payload.Binding.ETag
	updated, err := harness.service.Update(ctx, updateRequest)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Payload.Binding.ID != bindingUID || updated.Payload.Binding.Generation != 4 {
		t.Fatalf("update result = %+v", updated.Payload.Binding)
	}
}

func TestCapabilityIntegrationReceiptPinsBaseConfigSecretRefsAndExecutorVersion(t *testing.T) {
	harness := newCapabilityIntegrationHarness(t, NewStaticKindCapabilityIntegrationGate(CapabilityIntegrationTarget{ClusterID: 20, IntegrationKey: "loki"}))
	receipt, err := harness.service.Test(context.Background(), capabilityIntegrationTestRequest(CapabilityIntegrationIntentCreate, "test-create-0001"))
	if err != nil {
		t.Fatalf("Test: %v", err)
	}
	uid, _, err := harness.service.tokens.Verify(receipt.TestToken, 20, 7, *harness.now)
	if err != nil {
		t.Fatalf("Verify token: %v", err)
	}
	harness.repository.mu.Lock()
	stored := harness.repository.receipts[uid]
	harness.repository.mu.Unlock()
	if stored.Intent != "create" || stored.RequestHash != receipt.RequestHash || stored.SecretRefVersion == nil ||
		!strings.Contains(*stored.SecretRefVersion, "version=7") || strings.Contains(stored.CanonicalConfigRedacted, "loki-auth") {
		t.Fatalf("receipt did not separate redacted config and fixed SecretRef metadata: %+v", stored)
	}
	persisted, err := decodePersistedCapabilityIntegrationResult(stored.ResultJSON)
	if err != nil || persisted.ExecutorCredentialVersion != "rv-17" || persisted.ExecutorRef == "" ||
		!verifyCapabilityIntegrationReceipt(stored, persisted, harness.service.tokens) {
		t.Fatalf("receipt executor binding/HMAC invalid: %+v, %v", persisted, err)
	}

	harness.security.value.Executor.CredentialVersion = "rv-18"
	request := capabilityIntegrationMutationRequest(receipt, "mutate-create-0001")
	if _, err := harness.service.Create(context.Background(), request); !errors.Is(err, ErrCapabilityIntegrationTestBaseChanged) {
		t.Fatalf("rotated executor credential error = %v", err)
	}
}

func TestCapabilityIntegrationRejectsInlineSecretsInvalidRefsDuplicateJSONAndUnsafeEndpoints(t *testing.T) {
	harness := newCapabilityIntegrationHarness(t, NewStaticKindCapabilityIntegrationGate(CapabilityIntegrationTarget{ClusterID: 20, IntegrationKey: "loki"}))
	tests := []struct {
		name   string
		mutate func(*CapabilityIntegrationConfiguration)
		want   error
	}{
		{name: "inline password", mutate: func(config *CapabilityIntegrationConfiguration) {
			config.Config = json.RawMessage(`{"password":"canary-secret"}`)
		}, want: ErrCapabilityIntegrationInlineSecret},
		{name: "nested secret ref bypass", mutate: func(config *CapabilityIntegrationConfiguration) {
			config.Config = json.RawMessage(`{"nested":{"secretRef":"opshub-secret://tenants/other/secrets/x?version=1"}}`)
		}, want: ErrCapabilityIntegrationInlineSecret},
		{name: "duplicate json", mutate: func(config *CapabilityIntegrationConfiguration) {
			config.Config = json.RawMessage(`{"tenant":"a","tenant":"b"}`)
		}, want: ErrCapabilityIntegrationInvalid},
		{name: "cross tenant ref", mutate: func(config *CapabilityIntegrationConfiguration) {
			value := "opshub-secret://tenants/other/secrets/loki?version=1"
			config.AuthSecretRef = &value
		}, want: ErrCapabilityIntegrationInvalid},
		{name: "query-bearing endpoint", mutate: func(config *CapabilityIntegrationConfiguration) {
			config.EndpointURL = "https://loki.example.test/loki?token=canary"
		}, want: ErrCapabilityIntegrationInvalid},
		{name: "http endpoint", mutate: func(config *CapabilityIntegrationConfiguration) { config.EndpointURL = "http://loki.example.test/loki" }, want: ErrCapabilityIntegrationInvalid},
	}
	for index, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := capabilityIntegrationTestRequest(CapabilityIntegrationIntentCreate, "test-invalid-000"+string(rune('0'+index)))
			test.mutate(&request.Configuration)
			_, err := harness.service.Test(context.Background(), request)
			if !errors.Is(err, test.want) {
				t.Fatalf("Test error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestCapabilityIntegrationKubernetesSecretRequiresExactSARAndNeverLeaksFromDTOOrAudit(t *testing.T) {
	harness := newCapabilityIntegrationHarness(t, NewStaticKindCapabilityIntegrationGate(CapabilityIntegrationTarget{ClusterID: 20, IntegrationKey: "loki"}))
	secretRef := "k8s-secret://clusters/cluster-kind/namespaces/observability/secrets/loki-auth?resourceVersion=44"
	configuration := validCapabilityIntegrationConfiguration()
	configuration.AuthSecretRef = &secretRef
	testRequest := capabilityIntegrationTestRequest(CapabilityIntegrationIntentCreate, "test-create-0001")
	testRequest.Configuration = configuration
	receipt, err := harness.service.Test(context.Background(), testRequest)
	if err != nil {
		t.Fatalf("Test: %v", err)
	}
	mutation := capabilityIntegrationMutationRequest(receipt, "mutate-create-0001")
	mutation.Configuration = configuration
	created, err := harness.service.Create(context.Background(), mutation)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	harness.authorizer.mu.Lock()
	calls := append([]capabilityIntegrationAuthorizationCall(nil), harness.authorizer.calls...)
	harness.authorizer.mu.Unlock()
	if len(calls) != 2 || calls[0].action != capability.ActionIntegrationTest || calls[1].action != capability.ActionIntegrationBind {
		t.Fatalf("authorization calls = %+v", calls)
	}
	for _, call := range calls {
		if call.actor.UID == call.executor.Ref || len(call.accesses) != 1 || call.accesses[0].Resource != "secrets" ||
			call.accesses[0].Verb != "get" || call.accesses[0].Namespace != "observability" || call.accesses[0].Name != "loki-auth" {
			t.Fatalf("actor/executor or exact Secret SAR was not preserved: %+v", call)
		}
	}
	encodedReceipt, _ := json.Marshal(receipt)
	encodedBinding, _ := json.Marshal(created.Payload)
	for _, encoded := range [][]byte{encodedReceipt, encodedBinding} {
		if strings.Contains(string(encoded), secretRef) || strings.Contains(string(encoded), "resourceVersion=44") || strings.Contains(string(encoded), "loki-auth") {
			t.Fatalf("API DTO leaked SecretRef identity/version: %s", encoded)
		}
	}
	harness.repository.mu.Lock()
	defer harness.repository.mu.Unlock()
	for _, outbox := range harness.repository.outboxes {
		if strings.Contains(outbox.PayloadRedactedJSON, secretRef) || strings.Contains(outbox.PayloadRedactedJSON, "loki-auth") ||
			strings.Contains(outbox.PayloadRedactedJSON, "resourceVersion") {
			t.Fatalf("audit outbox leaked SecretRef: %s", outbox.PayloadRedactedJSON)
		}
	}
}

func TestCapabilityIntegrationCASDetectsBaseChangeWithoutConsumingReceipt(t *testing.T) {
	harness := newCapabilityIntegrationHarness(t, NewStaticKindCapabilityIntegrationGate(CapabilityIntegrationTarget{ClusterID: 20, IntegrationKey: "loki"}))
	ctx := context.Background()
	createReceipt, err := harness.service.Test(ctx, capabilityIntegrationTestRequest(CapabilityIntegrationIntentCreate, "test-create-0001"))
	if err != nil {
		t.Fatal(err)
	}
	created, err := harness.service.Create(ctx, capabilityIntegrationMutationRequest(createReceipt, "mutate-create-0001"))
	if err != nil {
		t.Fatal(err)
	}
	updateReceipt, err := harness.service.Test(ctx, capabilityIntegrationTestRequest(CapabilityIntegrationIntentUpdate, "test-update-0001"))
	if err != nil {
		t.Fatal(err)
	}

	harness.repository.mu.Lock()
	key := capabilityIntegrationTargetKey(20, "loki")
	changed := harness.repository.bindings[key]
	changed.Generation++
	changed.UpdatedAt = changed.UpdatedAt.Add(time.Millisecond)
	harness.repository.bindings[key] = changed
	harness.repository.mu.Unlock()
	currentETag := capability.ETag(changed.UID, changed.Generation, changed.UpdatedAt)
	request := capabilityIntegrationMutationRequest(updateReceipt, "mutate-update-0001")
	request.IfNoneMatch = false
	request.IfMatch = currentETag
	if _, err := harness.service.Update(ctx, request); !errors.Is(err, ErrCapabilityIntegrationTestBaseChanged) {
		t.Fatalf("Update error = %v, want test base changed", err)
	}

	harness.repository.mu.Lock()
	uid, _, _ := harness.service.tokens.Verify(updateReceipt.TestToken, 20, 7, *harness.now)
	storedReceipt := harness.repository.receipts[uid]
	harness.repository.mu.Unlock()
	if storedReceipt.ConsumedAt != nil || storedReceipt.ConsumedBindingID != nil {
		t.Fatal("base-conflicted receipt was partially consumed")
	}
	if created.Payload.Binding.ID != changed.UID {
		t.Fatal("test setup changed binding identity")
	}
}

func TestCapabilityIntegrationConsumedReceiptReplaysAfterExpiryButUnconsumedReceiptDoesNot(t *testing.T) {
	harness := newCapabilityIntegrationHarness(t, NewStaticKindCapabilityIntegrationGate(CapabilityIntegrationTarget{ClusterID: 20, IntegrationKey: "loki"}))
	ctx := context.Background()
	receipt, err := harness.service.Test(ctx, capabilityIntegrationTestRequest(CapabilityIntegrationIntentCreate, "test-create-0001"))
	if err != nil {
		t.Fatal(err)
	}
	request := capabilityIntegrationMutationRequest(receipt, "mutate-create-0001")
	if _, err := harness.service.Create(ctx, request); err != nil {
		t.Fatal(err)
	}
	*harness.now = harness.now.Add(10 * time.Minute)
	replayed, err := harness.service.Create(ctx, request)
	if err != nil || !replayed.Replayed {
		t.Fatalf("consumed receipt replay after expiry = %+v, %v", replayed, err)
	}

	second := newCapabilityIntegrationHarness(t, NewStaticKindCapabilityIntegrationGate(CapabilityIntegrationTarget{ClusterID: 20, IntegrationKey: "loki"}))
	unconsumed, err := second.service.Test(ctx, capabilityIntegrationTestRequest(CapabilityIntegrationIntentCreate, "test-create-0002"))
	if err != nil {
		t.Fatal(err)
	}
	*second.now = second.now.Add(10 * time.Minute)
	if _, err := second.service.Create(ctx, capabilityIntegrationMutationRequest(unconsumed, "mutate-create-0002")); !errors.Is(err, ErrCapabilityIntegrationTestExpired) {
		t.Fatalf("unconsumed expired receipt error = %v", err)
	}
}

func TestCapabilityIntegrationConcurrentReceiptConsumptionIsAtomic(t *testing.T) {
	harness := newCapabilityIntegrationHarness(t, NewStaticKindCapabilityIntegrationGate(CapabilityIntegrationTarget{ClusterID: 20, IntegrationKey: "loki"}))
	receipt, err := harness.service.Test(context.Background(), capabilityIntegrationTestRequest(CapabilityIntegrationIntentCreate, "test-create-0001"))
	if err != nil {
		t.Fatal(err)
	}
	request := capabilityIntegrationMutationRequest(receipt, "mutate-create-0001")
	results := make(chan CapabilityIntegrationMutationResult, 2)
	errorsChannel := make(chan error, 2)
	var wait sync.WaitGroup
	for range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			result, err := harness.service.Create(context.Background(), request)
			results <- result
			errorsChannel <- err
		}()
	}
	wait.Wait()
	close(results)
	close(errorsChannel)
	for err := range errorsChannel {
		if err != nil {
			t.Fatalf("concurrent Create: %v", err)
		}
	}
	created, replayed := 0, 0
	uid := ""
	for result := range results {
		if result.Replayed {
			replayed++
		} else {
			created++
		}
		if uid == "" {
			uid = result.Payload.Binding.ID
		} else if uid != result.Payload.Binding.ID {
			t.Fatalf("concurrent consumption created multiple identities: %s != %s", uid, result.Payload.Binding.ID)
		}
	}
	if created != 1 || replayed != 1 {
		t.Fatalf("created=%d replayed=%d, want 1/1", created, replayed)
	}
}

func TestCapabilityIntegrationMutationIdempotencyCannotBeBypassedWithNewReceipt(t *testing.T) {
	harness := newCapabilityIntegrationHarness(t, NewStaticKindCapabilityIntegrationGate(CapabilityIntegrationTarget{ClusterID: 20, IntegrationKey: "loki"}))
	ctx := context.Background()
	createReceipt, err := harness.service.Test(ctx, capabilityIntegrationTestRequest(CapabilityIntegrationIntentCreate, "test-create-0001"))
	if err != nil {
		t.Fatal(err)
	}
	created, err := harness.service.Create(ctx, capabilityIntegrationMutationRequest(createReceipt, "mutate-create-0001"))
	if err != nil {
		t.Fatal(err)
	}
	firstReceipt, err := harness.service.Test(ctx, capabilityIntegrationTestRequest(CapabilityIntegrationIntentUpdate, "test-update-0001"))
	if err != nil {
		t.Fatal(err)
	}
	first := capabilityIntegrationMutationRequest(firstReceipt, "shared-update-key-0001")
	first.IfNoneMatch = false
	first.IfMatch = created.Payload.Binding.ETag
	updated, err := harness.service.Update(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	secondReceipt, err := harness.service.Test(ctx, capabilityIntegrationTestRequest(CapabilityIntegrationIntentUpdate, "test-update-0002"))
	if err != nil {
		t.Fatal(err)
	}
	second := capabilityIntegrationMutationRequest(secondReceipt, "shared-update-key-0001")
	second.IfNoneMatch = false
	second.IfMatch = updated.Payload.Binding.ETag
	if _, err := harness.service.Update(ctx, second); !errors.Is(err, ErrCapabilityIntegrationIdempotencyConflict) {
		t.Fatalf("same mutation key with a new receipt error = %v", err)
	}
	stored, err := harness.repository.GetBinding(ctx, 20, "loki")
	if err != nil {
		t.Fatal(err)
	}
	if stored.Generation != updated.Payload.Binding.Generation {
		t.Fatalf("idempotency conflict changed generation: %d != %d", stored.Generation, updated.Payload.Binding.Generation)
	}
}

func TestCapabilityIntegrationReceiptLookupReturnsNotFoundForDifferentActor(t *testing.T) {
	harness := newCapabilityIntegrationHarness(t, NewStaticKindCapabilityIntegrationGate(CapabilityIntegrationTarget{ClusterID: 20, IntegrationKey: "loki"}))
	if _, err := harness.repository.FindReceiptByIdempotency(context.Background(), 20, 99, "loki", "not-present-0001"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("FindReceiptByIdempotency error = %v", err)
	}
}

func TestGORMCapabilityIntegrationReceiptInsertUsesMySQLAdvisoryLock(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	repository := &gormCapabilityIntegrationRepository{db: db}
	now := time.Date(2026, time.September, 5, 8, 0, 0, 0, time.UTC)
	receipt := model.IntegrationTestReceipt{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: "01JTEST0000000000000000000"},
		ClusterID:            20, IntegrationKey: "loki", OperatorID: 7, Intent: "create",
		CanonicalConfigRedacted: `{}`, RequestHash: strings.Repeat("a", 64), IdempotencyKey: "test-create-0001",
		ResultJSON: `{}`, ExpiresAt: now.Add(5 * time.Minute), CreatedAt: now,
	}
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT GET_LOCK(?, ?)")).WithArgs(sqlmock.AnyArg(), 5).
		WillReturnRows(sqlmock.NewRows([]string{"GET_LOCK"}).AddRow(1))
	mock.ExpectQuery("SELECT \\* FROM `k8s_integration_test_receipts`.*").
		WithArgs(uint64(7), uint64(20), "loki", "test-create-0001", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectExec("INSERT INTO `k8s_integration_test_receipts`").WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta("SELECT RELEASE_LOCK(?)")).WithArgs(sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	stored, created, err := repository.SaveReceiptIdempotent(context.Background(), receipt)
	if err != nil || !created || stored.ID != 1 {
		t.Fatalf("SaveReceiptIdempotent = %+v, created=%v, err=%v", stored, created, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGORMCapabilityIntegrationMutationLocksReceiptAndBindingBeforeReplayDecision(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	codec, err := NewVersionedHMACCapabilityIntegrationTokenCodec("integration-test-v1", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, time.September, 5, 8, 0, 0, 0, time.UTC)
	bindingID := uint64(19)
	consumedAt := now
	receipt := model.IntegrationTestReceipt{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 11, UID: "01JTEST0000000000000000000"},
		ClusterID:            20, IntegrationKey: "loki", OperatorID: 7, Intent: "create",
		CanonicalConfigRedacted: `{}`, RequestHash: strings.Repeat("a", 64), IdempotencyKey: "test-create-0001",
		ExpiresAt: now.Add(5 * time.Minute), ConsumedBindingID: &bindingID, ConsumedAt: &consumedAt, CreatedAt: now,
	}
	persisted := persistedCapabilityIntegrationReceiptResult{
		Probe:       CapabilityIntegrationProbeResult{Health: capability.HealthHealthy, Capabilities: map[string]bool{}},
		ExecutorRef: "executor", ExecutorCredentialVersion: "rv-1",
		Consumption: &capabilityIntegrationConsumption{
			Intent: CapabilityIntegrationIntentCreate, IdempotencyKeyHash: strings.Repeat("b", 64), RequestHash: receipt.RequestHash,
			Result: capability.IntegrationDetailPayload{SchemaVersion: capability.SchemaVersion, Binding: capability.IntegrationBinding{ID: "01JBIND0000000000000000000", ETag: "opaque_etag_token"}},
		},
	}
	bindingPayload, err := capabilityIntegrationReceiptBindingPayload(receipt, persisted)
	if err != nil {
		t.Fatal(err)
	}
	persisted.ReceiptBindingMAC, persisted.ReceiptBindingKeyVersion, err = codec.SignBinding(bindingPayload)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(persisted)
	receipt.ResultJSON = string(encoded)
	command := capabilityIntegrationMutationCommand{
		ClusterID: 20, ActorID: 7, IntegrationKey: "loki", Intent: CapabilityIntegrationIntentCreate,
		ReceiptUID: receipt.UID, ClientRequestHash: receipt.RequestHash, MutationRequestHash: receipt.RequestHash,
		IdempotencyKeyHash: strings.Repeat("b", 64), IfNoneMatch: true, Now: now,
	}

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT GET_LOCK(?, ?)")).WithArgs(sqlmock.AnyArg(), 5).
		WillReturnRows(sqlmock.NewRows([]string{"GET_LOCK"}).AddRow(1))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_audit_outbox`.*").
		WithArgs(capabilityIntegrationAuditDedupeKey(command), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery("SELECT \\* FROM `k8s_integration_test_receipts`.*FOR UPDATE").
		WithArgs(receipt.UID, uint64(20), uint64(7), 1).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "uid", "cluster_id", "integration_key", "operator_id", "intent", "base_generation",
			"canonical_config_redacted", "request_hash", "idempotency_key", "result_json", "expires_at",
			"consumed_binding_id", "consumed_at", "created_at",
		}).AddRow(
			receipt.ID, receipt.UID, receipt.ClusterID, receipt.IntegrationKey, receipt.OperatorID, receipt.Intent, receipt.BaseGeneration,
			receipt.CanonicalConfigRedacted, receipt.RequestHash, receipt.IdempotencyKey, receipt.ResultJSON, receipt.ExpiresAt,
			*receipt.ConsumedBindingID, *receipt.ConsumedAt, receipt.CreatedAt,
		))
	mock.ExpectQuery("SELECT \\* FROM `k8s_integration_bindings`.*FOR UPDATE").
		WithArgs(uint64(20), "loki", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_audit_outbox`.*").
		WithArgs(capabilityIntegrationAuditDedupeKey(command), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectExec(regexp.QuoteMeta("SELECT RELEASE_LOCK(?)")).WithArgs(sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	repository := &gormCapabilityIntegrationRepository{db: db}
	result, err := repository.ApplyMutation(context.Background(), command, codec)
	if err != nil || !result.Replayed || result.Payload.Binding.ID != "01JBIND0000000000000000000" {
		t.Fatalf("ApplyMutation replay = %+v, err=%v", result, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
