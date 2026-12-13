// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

func TestIsolatedWorkerRequiresSignedLiveKindTargetAndScopesClaims(t *testing.T) {
	fixture := newIsolatedKindFileFixture(t)
	gate, err := NewIsolatedKindTargetGate(context.Background(), fixture.config())
	if err != nil {
		t.Fatalf("NewIsolatedKindTargetGate() error = %v", err)
	}
	store := &fakeStore{}
	manager := &fakeLeaseManager{isolatedTarget: gate}
	worker, err := NewWorker(WorkerConfig{
		Environment: WorkerEnvironmentIsolated, WorkerID: fixture.claims.WorkerID, IsolatedKindTarget: gate,
	}, store, NewExecutorRegistry(), manager, newTestSealedExecutionGuard(t, nil))
	if err != nil {
		t.Fatalf("NewWorker() error = %v", err)
	}
	if err := worker.PendingCycle(context.Background()); err != nil {
		t.Fatalf("PendingCycle() error = %v", err)
	}
	request := store.lastPendingRequest()
	if request.ClusterID == nil || *request.ClusterID != fixture.claims.ClusterID {
		t.Fatalf("claim cluster = %v, want %d", request.ClusterID, fixture.claims.ClusterID)
	}
	if fixture.requests.Load() < 3 {
		t.Fatalf("live cluster UID probes = %d, want at least constructor, claim, and cycle probes", fixture.requests.Load())
	}
}

func TestIsolatedWorkerRejectsEnvironmentStringWithoutConcreteGate(t *testing.T) {
	_, err := NewWorker(
		WorkerConfig{Environment: WorkerEnvironmentIsolated, WorkerID: "kind-worker"},
		&fakeStore{}, NewExecutorRegistry(), &fakeLeaseManager{}, newTestSealedExecutionGuard(t, nil),
	)
	if err == nil || !strings.Contains(err.Error(), "target seal is required") {
		t.Fatalf("isolated environment without concrete gate error = %v", err)
	}
}

func TestIsolatedWorkerRejectsExecutorAndLeaseManagerBoundToAnotherGate(t *testing.T) {
	t.Run("executor registry", func(t *testing.T) {
		target := newTestIsolatedKindTargetGate(t, "worker-test")
		otherTarget := newTestIsolatedKindTargetGate(t, "worker-test")
		registry := NewExecutorRegistry()
		if err := registry.Register("install", &fakeExecutor{isolateTarget: otherTarget}); err != nil {
			t.Fatal(err)
		}
		store := &fakeStore{}
		_, err := NewWorker(WorkerConfig{
			Environment: WorkerEnvironmentIsolated, WorkerID: "worker-test", IsolatedKindTarget: target,
		}, store, registry, &fakeLeaseManager{isolatedTarget: target}, newTestSealedExecutionGuard(t, nil))
		if !errors.Is(err, ErrIsolatedKindTargetNotTrusted) {
			t.Fatalf("wrong executor target error = %v, want ErrIsolatedKindTargetNotTrusted", err)
		}
		if store.isolateSeal != nil {
			t.Fatal("worker consumed seal before executor target binding passed")
		}
	})

	t.Run("execution lease manager", func(t *testing.T) {
		target := newTestIsolatedKindTargetGate(t, "worker-test")
		otherTarget := newTestIsolatedKindTargetGate(t, "worker-test")
		store := &fakeStore{}
		_, err := NewWorker(WorkerConfig{
			Environment: WorkerEnvironmentIsolated, WorkerID: "worker-test", IsolatedKindTarget: target,
		}, store, NewExecutorRegistry(), &fakeLeaseManager{isolatedTarget: otherTarget}, newTestSealedExecutionGuard(t, nil))
		if !errors.Is(err, ErrIsolatedKindTargetNotTrusted) {
			t.Fatalf("wrong lease target error = %v, want ErrIsolatedKindTargetNotTrusted", err)
		}
		if store.isolateSeal != nil {
			t.Fatal("worker consumed seal before lease target binding passed")
		}
	})
}

func TestIsolatedKindTargetSealRejectsTamperingAndNonKindTargets(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*isolatedKindFileFixture)
	}{
		{
			name: "signature does not cover modified UID",
			mutate: func(fixture *isolatedKindFileFixture) {
				fixture.seal.Claims.ClusterUID = "attacker-cluster-uid"
				fixture.writeEnvelope()
			},
		},
		{
			name: "valid signature cannot label a non-kind target",
			mutate: func(fixture *isolatedKindFileFixture) {
				fixture.claims.TargetProvider = "kubernetes"
				fixture.signAndWrite()
			},
		},
		{
			name: "valid signature cannot use a non-kind context",
			mutate: func(fixture *isolatedKindFileFixture) {
				fixture.claims.Context = "production"
				fixture.signAndWrite()
			},
		},
		{
			name: "valid signature remains bound to the live cluster UID",
			mutate: func(fixture *isolatedKindFileFixture) {
				fixture.claims.ClusterUID = "different-kind-cluster-uid"
				fixture.signAndWrite()
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newIsolatedKindFileFixture(t)
			test.mutate(fixture)
			if _, err := NewIsolatedKindTargetGate(context.Background(), fixture.config()); !errors.Is(err, ErrIsolatedKindTargetNotTrusted) {
				t.Fatalf("unsafe seal error = %v, want ErrIsolatedKindTargetNotTrusted", err)
			}
		})
	}
}

func TestIsolatedKindTargetSealRejectsFutureExpiredAndLongLivedClaims(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*IsolatedKindTargetSealClaims, time.Time)
	}{
		{
			name: "future",
			mutate: func(claims *IsolatedKindTargetSealClaims, now time.Time) {
				claims.IssuedAt = now.Add(DefaultIsolatedKindSealClockSkew + time.Second)
				claims.ExpiresAt = claims.IssuedAt.Add(time.Minute)
			},
		},
		{
			name: "expired",
			mutate: func(claims *IsolatedKindTargetSealClaims, now time.Time) {
				claims.IssuedAt = now.Add(-2 * time.Minute)
				claims.ExpiresAt = now.Add(-time.Minute)
			},
		},
		{
			name: "excessive lifetime",
			mutate: func(claims *IsolatedKindTargetSealClaims, now time.Time) {
				claims.IssuedAt = now.Add(-time.Minute)
				claims.ExpiresAt = claims.IssuedAt.Add(DefaultIsolatedKindSealMaximumAge + time.Second)
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newIsolatedKindFileFixture(t)
			test.mutate(&fixture.claims, fixture.now)
			fixture.signAndWrite()
			if _, err := NewIsolatedKindTargetGate(context.Background(), fixture.config()); !errors.Is(err, ErrIsolatedKindTargetNotTrusted) {
				t.Fatalf("invalid temporal seal error = %v", err)
			}
		})
	}
}

func TestIsolatedKindTargetSealIsDurablyOneShotAcrossGates(t *testing.T) {
	fixture := newIsolatedKindFileFixture(t)
	firstGate, err := NewIsolatedKindTargetGate(context.Background(), fixture.config())
	if err != nil {
		t.Fatal(err)
	}
	secondGate, err := NewIsolatedKindTargetGate(context.Background(), fixture.config())
	if err != nil {
		t.Fatal(err)
	}
	workerConfig := WorkerConfig{
		Environment: WorkerEnvironmentIsolated, WorkerID: fixture.claims.WorkerID, IsolatedKindTarget: firstGate,
	}
	store := &fakeStore{}
	if _, err := NewWorker(workerConfig, store, NewExecutorRegistry(), &fakeLeaseManager{isolatedTarget: firstGate}, newTestSealedExecutionGuard(t, nil)); err != nil {
		t.Fatalf("first seal consumption failed: %v", err)
	}
	workerConfig.IsolatedKindTarget = secondGate
	if _, err := NewWorker(workerConfig, store, NewExecutorRegistry(), &fakeLeaseManager{isolatedTarget: secondGate}, newTestSealedExecutionGuard(t, nil)); !errors.Is(err, ErrIsolatedKindTargetNotTrusted) {
		t.Fatalf("replayed seal error = %v, want ErrIsolatedKindTargetNotTrusted", err)
	}
}

func TestIsolatedKindTargetBindsActualExecutorRESTTargetAndRejectsWrongCluster(t *testing.T) {
	fixture := newIsolatedKindFileFixture(t)
	gate, err := NewIsolatedKindTargetGate(context.Background(), fixture.config())
	if err != nil {
		t.Fatal(err)
	}
	if err := gate.claim(context.Background(), &fakeStore{}, fixture.claims.WorkerID); err != nil {
		t.Fatal(err)
	}
	kubeconfig, err := os.ReadFile(fixture.kubeconfigPath)
	if err != nil {
		t.Fatal(err)
	}
	configuration, err := clientcmd.RESTConfigFromKubeConfig(kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	verify := func(config *rest.Config, clusterUID, identity, version, digest string) error {
		return gate.VerifyExecutorRESTTarget(context.Background(), clusterUID, identity, version, digest, config)
	}
	if err := verify(configuration, fixture.claims.ClusterUID, fixture.claims.CredentialIdentity,
		fixture.claims.CredentialVersion, fixture.claims.KubeconfigSHA256); err != nil {
		t.Fatalf("exact executor REST target rejected: %v", err)
	}

	wrongTargetRequests := atomic.Int32{}
	wrongTarget := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		wrongTargetRequests.Add(1)
	}))
	t.Cleanup(wrongTarget.Close)
	wrongCluster := rest.CopyConfig(configuration)
	wrongCluster.Host = wrongTarget.URL
	if err := verify(wrongCluster, fixture.claims.ClusterUID, fixture.claims.CredentialIdentity,
		fixture.claims.CredentialVersion, fixture.claims.KubeconfigSHA256); !errors.Is(err, ErrIsolatedKindTargetNotTrusted) {
		t.Fatalf("wrong API origin error = %v, want ErrIsolatedKindTargetNotTrusted", err)
	}
	if wrongTargetRequests.Load() != 0 {
		t.Fatalf("wrong cluster received %d requests", wrongTargetRequests.Load())
	}

	tests := []struct {
		name       string
		clusterUID string
		identity   string
		version    string
		digest     string
		configure  func(*rest.Config)
	}{
		{name: "durable cluster UID", clusterUID: "different-kind-cluster", identity: fixture.claims.CredentialIdentity, version: fixture.claims.CredentialVersion, digest: fixture.claims.KubeconfigSHA256},
		{name: "credential identity", clusterUID: fixture.claims.ClusterUID, identity: "different-writer", version: fixture.claims.CredentialVersion, digest: fixture.claims.KubeconfigSHA256},
		{name: "credential version", clusterUID: fixture.claims.ClusterUID, identity: fixture.claims.CredentialIdentity, version: "kind-writer-v2", digest: fixture.claims.KubeconfigSHA256},
		{name: "kubeconfig digest", clusterUID: fixture.claims.ClusterUID, identity: fixture.claims.CredentialIdentity, version: fixture.claims.CredentialVersion, digest: strings.Repeat("e", 64)},
		{name: "CA digest", clusterUID: fixture.claims.ClusterUID, identity: fixture.claims.CredentialIdentity, version: fixture.claims.CredentialVersion, digest: fixture.claims.KubeconfigSHA256, configure: func(config *rest.Config) { config.CAData = []byte("different-ca") }},
		{name: "credential material", clusterUID: fixture.claims.ClusterUID, identity: fixture.claims.CredentialIdentity, version: fixture.claims.CredentialVersion, digest: fixture.claims.KubeconfigSHA256, configure: func(config *rest.Config) { config.BearerToken = "different-token" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidate := rest.CopyConfig(configuration)
			if test.configure != nil {
				test.configure(candidate)
			}
			if err := verify(candidate, test.clusterUID, test.identity, test.version, test.digest); !errors.Is(err, ErrIsolatedKindTargetNotTrusted) {
				t.Fatalf("changed executor binding error = %v, want ErrIsolatedKindTargetNotTrusted", err)
			}
		})
	}

	request, err := http.NewRequest(http.MethodPost, "https://wrong-cluster.example/apis/apps/v1/deployments", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := gate.VerifyKubernetesMutationRequest(request); !errors.Is(err, ErrIsolatedKindTargetNotTrusted) {
		t.Fatalf("wrong mutation origin error = %v, want ErrIsolatedKindTargetNotTrusted", err)
	}
}

func TestWorkerRunFailsBeforeClaimWhenConsumedSealChanges(t *testing.T) {
	fixture := newIsolatedKindFileFixture(t)
	gate, err := NewIsolatedKindTargetGate(context.Background(), fixture.config())
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeStore{}
	worker, err := NewWorker(WorkerConfig{
		Environment: WorkerEnvironmentIsolated, WorkerID: fixture.claims.WorkerID, IsolatedKindTarget: gate,
	}, store, NewExecutorRegistry(), &fakeLeaseManager{isolatedTarget: gate}, newTestSealedExecutionGuard(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	fixture.seal.Signature = base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))
	fixture.writeEnvelope()
	if err := worker.Run(context.Background()); !errors.Is(err, ErrIsolatedKindTargetNotTrusted) {
		t.Fatalf("Run() after seal tamper error = %v", err)
	}
	if request := store.lastPendingRequest(); request.WorkerID != "" {
		t.Fatalf("tampered worker reached operation store: %+v", request)
	}
}

func TestIsolatedTargetExecutionGuardRejectsForeignClusterBeforeBaseGuard(t *testing.T) {
	gate := newTestIsolatedKindTargetGate(t, "worker-test")
	store := &fakeStore{}
	if err := gate.claim(context.Background(), store, "worker-test"); err != nil {
		t.Fatal(err)
	}
	var baseCalls atomic.Int32
	guard := isolatedKindTargetExecutionGuard{
		target: gate,
		base: newTestSealedExecutionGuard(t, GuardFunc(func(context.Context, GuardRequest) error {
			baseCalls.Add(1)
			return nil
		})),
	}
	claim := testClaim(99, "install", false)
	foreignCluster := uint64(21)
	claim.Operation.ClusterID = &foreignCluster
	if err := guard.Check(context.Background(), GuardRequest{Claim: claim, Stage: GuardStageClaimed}); !errors.Is(err, ErrIsolatedKindTargetNotTrusted) {
		t.Fatalf("foreign cluster error = %v", err)
	}
	if baseCalls.Load() != 0 {
		t.Fatalf("foreign cluster reached base guard %d times", baseCalls.Load())
	}
}

type isolatedKindFileFixture struct {
	now            time.Time
	clusterUID     string
	privateKey     ed25519.PrivateKey
	claims         IsolatedKindTargetSealClaims
	seal           SignedIsolatedKindTargetSeal
	sealPath       string
	publicKeyPath  string
	kubeconfigPath string
	server         *httptest.Server
	requests       atomic.Int32
}

func newIsolatedKindFileFixture(t *testing.T) *isolatedKindFileFixture {
	t.Helper()
	fixture := &isolatedKindFileFixture{
		now:        time.Now().UTC().Truncate(time.Second),
		clusterUID: "2c434a67-89d7-4a58-aec0-54d89f394f13",
	}
	fixture.server = httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		fixture.requests.Add(1)
		if request.Method != http.MethodGet || request.URL.Path != "/api/v1/namespaces/kube-system" {
			t.Errorf("unexpected target probe: %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer isolated-writer-token" {
			t.Errorf("unexpected target credential")
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(response, `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"kube-system","uid":"`+fixture.clusterUID+`"}}`)
	}))
	t.Cleanup(fixture.server.Close)

	directory := t.TempDir()
	certificatePEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: fixture.server.Certificate().Raw})
	raw := clientcmdapi.Config{
		CurrentContext: "kind-opshub-capability-ci",
		Contexts: map[string]*clientcmdapi.Context{
			"kind-opshub-capability-ci": {Cluster: "opshub-capability-ci", AuthInfo: "capability-writer"},
		},
		Clusters: map[string]*clientcmdapi.Cluster{
			"opshub-capability-ci": {Server: fixture.server.URL, CertificateAuthorityData: certificatePEM},
		},
		AuthInfos: map[string]*clientcmdapi.AuthInfo{
			"capability-writer": {Token: "isolated-writer-token"},
		},
	}
	kubeconfigContent, err := clientcmd.Write(raw)
	if err != nil {
		t.Fatal(err)
	}
	fixture.kubeconfigPath = filepath.Join(directory, "writer.kubeconfig")
	if err := os.WriteFile(fixture.kubeconfigPath, kubeconfigContent, 0o600); err != nil {
		t.Fatal(err)
	}
	restConfig, err := clientcmd.RESTConfigFromKubeConfig(kubeconfigContent)
	if err != nil {
		t.Fatal(err)
	}
	seed := sha256.Sum256([]byte(t.Name() + directory))
	fixture.privateKey = ed25519.NewKeyFromSeed(seed[:])
	publicKey := fixture.privateKey.Public().(ed25519.PublicKey)
	fixture.publicKeyPath = filepath.Join(directory, "issuer.pub")
	if err := os.WriteFile(fixture.publicKeyPath, []byte(base64.StdEncoding.EncodeToString(publicKey)), 0o600); err != nil {
		t.Fatal(err)
	}
	caDigest := sha256.Sum256(certificatePEM)
	sealID := sha256.Sum256([]byte("seal:" + t.Name() + directory))
	fixture.claims = IsolatedKindTargetSealClaims{
		SchemaVersion: IsolatedKindTargetSealSchema, Issuer: IsolatedKindTargetSealIssuer,
		Audience: IsolatedKindTargetSealAudience, TargetProvider: IsolatedKindTargetProvider,
		SealID: hex.EncodeToString(sealID[:]), TrustedKeyID: IsolatedKindTargetTrustedKeyID(publicKey),
		WorkerID: "kind-worker-01", ClusterID: 20, ClusterUID: fixture.clusterUID, APIServer: fixture.server.URL,
		CASHA256: hex.EncodeToString(caDigest[:]), Context: raw.CurrentContext, CredentialIdentity: "capability-writer",
		CredentialVersion: "kind-writer-v1", CredentialSHA256: IsolatedKindTargetCredentialSHA256(restConfig),
		KubeconfigSHA256: IsolatedKindTargetKubeconfigSHA256(kubeconfigContent),
		IssuedAt:         fixture.now.Add(-time.Minute), ExpiresAt: fixture.now.Add(10 * time.Minute),
	}
	fixture.sealPath = filepath.Join(directory, "target-seal.json")
	fixture.signAndWrite()
	return fixture
}

func (fixture *isolatedKindFileFixture) config() IsolatedKindTargetGateConfig {
	return IsolatedKindTargetGateConfig{
		SealPath: fixture.sealPath, TrustedPublicKeyPath: fixture.publicKeyPath,
		KubeconfigPath: fixture.kubeconfigPath,
	}
}

func (fixture *isolatedKindFileFixture) signAndWrite() {
	payload, err := IsolatedKindTargetSealPayload(fixture.claims)
	if err != nil {
		panic(err)
	}
	fixture.seal = SignedIsolatedKindTargetSeal{
		Claims: fixture.claims, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(fixture.privateKey, payload)),
	}
	fixture.writeEnvelope()
}

func (fixture *isolatedKindFileFixture) writeEnvelope() {
	content, err := json.Marshal(fixture.seal)
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile(fixture.sealPath, content, 0o600); err != nil {
		panic(err)
	}
}

type memoryIsolatedKindTargetSource struct {
	seal        SignedIsolatedKindTargetSeal
	digest      string
	observation isolatedKindTargetObservation
}

func (source *memoryIsolatedKindTargetSource) loadSeal(context.Context) (SignedIsolatedKindTargetSeal, string, error) {
	return source.seal, source.digest, nil
}

func (source *memoryIsolatedKindTargetSource) observeTarget(context.Context, IsolatedKindTargetSealClaims) (isolatedKindTargetObservation, error) {
	return source.observation, nil
}

func newTestIsolatedKindTargetGate(t *testing.T, workerID string) *IsolatedKindTargetGate {
	t.Helper()
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	seed := sha256.Sum256([]byte("operation-worker-test:" + t.Name() + workerID))
	privateKey := ed25519.NewKeyFromSeed(seed[:])
	publicKey := privateKey.Public().(ed25519.PublicKey)
	sealID := sha256.Sum256([]byte("seal:" + t.Name() + workerID))
	claims := IsolatedKindTargetSealClaims{
		SchemaVersion: IsolatedKindTargetSealSchema, Issuer: IsolatedKindTargetSealIssuer,
		Audience: IsolatedKindTargetSealAudience, TargetProvider: IsolatedKindTargetProvider,
		SealID: hex.EncodeToString(sealID[:]), TrustedKeyID: IsolatedKindTargetTrustedKeyID(publicKey), WorkerID: workerID,
		ClusterID: 20, ClusterUID: "kind-cluster-uid", APIServer: "https://127.0.0.1:6443",
		CASHA256: strings.Repeat("a", 64), Context: "kind-opshub-capability-ci", CredentialIdentity: "kind-writer",
		CredentialVersion: "kind-writer-v1", CredentialSHA256: strings.Repeat("c", 64),
		KubeconfigSHA256: strings.Repeat("b", 64), IssuedAt: now.Add(-time.Minute), ExpiresAt: now.Add(10 * time.Minute),
	}
	payload, err := IsolatedKindTargetSealPayload(claims)
	if err != nil {
		t.Fatal(err)
	}
	seal := SignedIsolatedKindTargetSeal{Claims: claims, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, payload))}
	content, err := json.Marshal(seal)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(content)
	source := &memoryIsolatedKindTargetSource{
		seal: seal, digest: hex.EncodeToString(digest[:]),
		observation: isolatedKindTargetObservation{
			ClusterUID: claims.ClusterUID, APIServer: claims.APIServer, CASHA256: claims.CASHA256,
			Context: claims.Context, CredentialIdentity: claims.CredentialIdentity, CredentialVersion: claims.CredentialVersion,
			CredentialSHA256: claims.CredentialSHA256, KubeconfigSHA256: claims.KubeconfigSHA256,
		},
	}
	return &IsolatedKindTargetGate{
		source: source, trustedKey: publicKey, trustedKeyID: IsolatedKindTargetTrustedKeyID(publicKey), now: func() time.Time { return now },
	}
}
