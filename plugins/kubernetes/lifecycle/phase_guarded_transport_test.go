package lifecycle

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestIsolatedPhaseTransportRejectsUnboundOrMismatchedMutationModes(t *testing.T) {
	next := &phaseRoundTripperStub{}
	target := &phaseTransportTargetStub{}
	transport := isolatedPhaseGuardedRoundTripper{
		next: next, target: target, clusterUID: "kind-cluster",
		credentialIdentity: "executor", credentialVersion: "cred-1",
	}

	if _, err := transport.RoundTrip(phaseRequest(t, context.Background(), http.MethodPost, "https://kind.invalid/api/v1/namespaces/logging/secrets")); err == nil || !strings.Contains(err.Error(), "no private request binding") {
		t.Fatalf("unbound mutation must fail before transport, got %v", err)
	}
	dryRunTarget := phaseSecretDryRunTarget()
	dryRun := withIsolatedPhaseDryRun(context.Background(), dryRunTarget, "create")
	if _, err := transport.RoundTrip(phaseRequest(t, dryRun, http.MethodPost, "https://kind.invalid/api/v1/namespaces/logging/secrets")); err == nil || !strings.Contains(err.Error(), "cannot authorize a live mutation") {
		t.Fatalf("dry-run binding without dryRun=All must fail, got %v", err)
	}
	if _, err := transport.RoundTrip(phaseRequest(t, dryRun, http.MethodPost, "https://kind.invalid/api/v1/namespaces/logging/secrets?dryRun=All&dryRun=All")); err == nil || !strings.Contains(err.Error(), "cannot authorize a live mutation") {
		t.Fatalf("ambiguous dryRun query must fail, got %v", err)
	}
	execution := withIsolatedPhaseExecution(context.Background(), &phaseTransportGuardStub{}, secretExecutionCheck())
	if _, err := transport.RoundTrip(phaseRequest(t, execution, http.MethodPut, "https://kind.invalid/api/v1/namespaces/logging/secrets/target?dryRun=All")); err == nil || !strings.Contains(err.Error(), "execution binding is invalid") {
		t.Fatalf("execution binding must not authorize dry-run mode, got %v", err)
	}
	if next.calls != 0 {
		t.Fatalf("rejected mutation reached network transport %d times", next.calls)
	}
}

func TestIsolatedPhaseTransportChecksTargetAndClaimBeforeRequiringSignedPolicy(t *testing.T) {
	next := &phaseRoundTripperStub{}
	target := &phaseTransportTargetStub{}
	guard := &phaseTransportGuardStub{failAt: 2}
	transport := isolatedPhaseGuardedRoundTripper{
		next: next, target: target, clusterUID: "kind-cluster",
		credentialIdentity: "executor", credentialVersion: "cred-1",
	}
	ctx := withIsolatedPhaseExecution(context.Background(), guard, secretExecutionCheck())

	if _, err := transport.RoundTrip(phaseRequest(t, ctx, http.MethodPost, "https://kind.invalid/api/v1/namespaces/logging/secrets")); !errors.Is(err, errHelmMutationTransportDenied) {
		t.Fatalf("unsigned phase mutation must fail closed: %v", err)
	}
	if _, err := transport.RoundTrip(phaseRequest(t, ctx, http.MethodPut, "https://kind.invalid/api/v1/namespaces/logging/secrets/target")); err == nil || !strings.Contains(err.Error(), "claim fence rejected mutation") {
		t.Fatalf("second mutation after claim loss must fail, got %v", err)
	}
	if next.calls != 0 || target.calls != 2 || guard.calls != 2 {
		t.Fatalf("guard was not evaluated per RoundTrip: next=%d target=%d guard=%d", next.calls, target.calls, guard.calls)
	}
}

func TestIsolatedPhaseTransportAllowsOnlyExactDryRunAllWithoutExecutionGuard(t *testing.T) {
	next := &phaseRoundTripperStub{}
	target := &phaseTransportTargetStub{}
	transport := isolatedPhaseGuardedRoundTripper{
		next: next, target: target, clusterUID: "kind-cluster",
		credentialIdentity: "executor", credentialVersion: "cred-1",
	}
	dryRunTarget := phaseSecretDryRunTarget()
	dryRun := withIsolatedPhaseDryRun(context.Background(), dryRunTarget, "create")
	if _, err := transport.RoundTrip(phaseSecretRequest(
		t, dryRun, http.MethodPost, "https://kind.invalid/api/v1/namespaces/logging/secrets?dryRun=All&fieldManager=opshub-capability-secret-materializer&fieldValidation=Strict", false,
	)); err != nil {
		t.Fatalf("exact private dry-run binding failed: %v", err)
	}
	if next.calls != 1 || target.calls != 1 {
		t.Fatalf("dry-run did not verify target and reach transport exactly once: next=%d target=%d", next.calls, target.calls)
	}

	if _, err := transport.RoundTrip(phaseRequest(t, context.Background(), http.MethodGet, "https://kind.invalid/api/v1/namespaces/logging/secrets")); err != nil {
		t.Fatalf("read-only request unexpectedly required mutation binding: %v", err)
	}
	if next.calls != 2 || target.calls != 1 {
		t.Fatalf("read-only request crossed a mutation guard: next=%d target=%d", next.calls, target.calls)
	}
}

func phaseSecretDryRunTarget() helmMutationTransportTarget {
	return helmMutationTransportTarget{
		version: "v1", resource: "secrets", namespace: "logging", name: "target",
		kind: "Secret", phase: helmMutationTargetPhaseSecret,
	}
}

func phaseSecretRequest(t *testing.T, ctx context.Context, method, rawURL string, existing bool) *http.Request {
	t.Helper()
	metadata := `"name":"target","namespace":"logging"`
	if existing {
		metadata += `,"uid":"target-uid","resourceVersion":"7"`
	}
	request, err := http.NewRequestWithContext(ctx, method, rawURL, strings.NewReader(
		`{"apiVersion":"v1","kind":"Secret","metadata":{`+metadata+`},"type":"Opaque","data":{"token":"YQ=="}}`,
	))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	return request
}

type phaseRoundTripperStub struct{ calls int }

func (stub *phaseRoundTripperStub) RoundTrip(*http.Request) (*http.Response, error) {
	stub.calls++
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader("{}")),
	}, nil
}

type phaseTransportTargetStub struct {
	calls  int
	failAt int
}

func (stub *phaseTransportTargetStub) Verify(context.Context, string, string, string) error {
	stub.calls++
	if stub.failAt > 0 && stub.calls >= stub.failAt {
		return errors.New("target seal changed")
	}
	return nil
}

type phaseTransportGuardStub struct {
	calls  int
	failAt int
}

func (stub *phaseTransportGuardStub) Check(context.Context, ExecutionCheck) error {
	stub.calls++
	if stub.failAt > 0 && stub.calls >= stub.failAt {
		return errors.New("claim lost")
	}
	return nil
}

func phaseRequest(t *testing.T, ctx context.Context, method, rawURL string) *http.Request {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	return request
}
