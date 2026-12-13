//go:build kind

package lifecycle

import (
	"context"
	"crypto/ed25519"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// TestKindIsolatedSecretMaterialization exercises the real Kubernetes
// create-only and UID/resourceVersion-fenced update boundary. It refuses every target except the exact
// loopback-backed disposable kind context used by capability CI.
func TestKindIsolatedSecretMaterialization(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	target, claims, client := newKindSecretMaterializationTarget(t, ctx)
	suffixBytes := make([]byte, 4)
	if _, err := cryptorand.Read(suffixBytes); err != nil {
		t.Fatalf("generate isolated namespace suffix: %v", err)
	}
	namespace := "opshub-secret-phase-" + hex.EncodeToString(suffixBytes)
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: namespace},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create isolated Secret phase namespace: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		err := client.CoreV1().Namespaces().Delete(cleanupCtx, namespace, metav1.DeleteOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			t.Errorf("delete isolated Secret phase namespace: %v", err)
		}
	})

	source, err := client.CoreV1().Secrets(namespace).Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "source-fixed-version"},
		Type:       corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			"username": []byte("stage5-user"),
			"password": []byte("stage5-password-material"),
		},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create source Secret: %v", err)
	}
	if source.ResourceVersion == "" {
		t.Fatal("source Secret lacks an immutable resourceVersion")
	}

	ref, err := capability.ParseSecretRef(fmt.Sprintf(
		"k8s-secret://clusters/%s/namespaces/%s/secrets/%s?resourceVersion=%s",
		url.PathEscape(claims.ClusterUID), url.PathEscape(namespace), source.Name, url.QueryEscape(source.ResourceVersion),
	))
	if err != nil {
		t.Fatalf("build fixed Kubernetes SecretRef: %v", err)
	}
	scope := capability.SecretScope{TenantUID: "isolated-tenant", ClusterUID: claims.ClusterUID, Namespace: namespace}
	executor := capability.ExecutorIdentity{Ref: claims.CredentialIdentity, CredentialVersion: claims.CredentialVersion}
	materializer, err := NewIsolatedKindSecretMaterializer(
		ctx, target, claims.ClusterUID, claims.CredentialIdentity, claims.CredentialVersion,
		kindUnusedOpsHubSecretProvider{}, phaseTestAuthenticator(),
	)
	if err != nil {
		t.Fatalf("construct signed isolated Secret materializer: %v", err)
	}

	installationUID := "01K47Y3P8M0000000000000001"
	bindingKey := "objectStorage"
	targetName := MaterializedSecretName(claims.ClusterUID, namespace, installationUID, bindingKey)
	targetObject := map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "Secret",
		"type":       "Opaque",
		"immutable":  true,
		"metadata": map[string]interface{}{
			"name": targetName, "namespace": namespace,
			"annotations": map[string]interface{}{
				AnnotationInstallationUID: installationUID,
				AnnotationOwnershipEpoch:  "1",
				AnnotationResourcePolicy:  ResourcePolicyKeep,
			},
		},
	}
	canonicalTarget, err := json.Marshal(targetObject)
	if err != nil {
		t.Fatalf("canonicalize materialized Secret target: %v", err)
	}
	spec := SecretMaterializationSpec{
		BindingKey: bindingKey, InstallationUID: installationUID, Reference: ref,
		RequiredKeys: []string{"username", "password"},
		Target: RenderedObject{
			Source:     "server-private/secret-materialization/" + bindingKey,
			APIVersion: "v1", Kind: "Secret", Namespace: namespace, Name: targetName,
			Object: targetObject, Canonical: canonicalTarget,
		},
	}

	approval, err := materializer.Preflight(ctx, scope, executor, []SecretMaterializationSpec{spec})
	if err != nil {
		t.Fatalf("preflight materialized Secret: %v", err)
	}
	publicApproval, err := json.Marshal(approval)
	if err != nil {
		t.Fatalf("marshal public approval: %v", err)
	}
	for _, forbidden := range []string{"stage5-user", "stage5-password-material", approval.ExecutionMAC, approval.MACKeyVersion} {
		if forbidden != "" && strings.Contains(string(publicApproval), forbidden) {
			t.Fatalf("Secret material or private approval evidence leaked into JSON")
		}
	}

	guard := &kindSecretExecutionGuard{
		clusterUID: claims.ClusterUID, credentialVersion: claims.CredentialVersion,
	}
	createCtx := kindSecretPhaseExecutionContext(t, ctx, spec, false, "", "")
	result, err := materializer.MaterializeApproved(createCtx, guard, ExecutionCheck{
		Phase: PhaseBeforeSecretResourceMutation, Command: HelmInstall,
		ClusterUID: claims.ClusterUID, InstallationUID: installationUID,
		OperationUID: "01K47Y3P8M0000000000000002", ExecutorCredentialVersion: claims.CredentialVersion,
		OwnershipEpoch: 1, ApprovedManifestDigest: strings.Repeat("a", 64),
	}, scope, executor, []SecretMaterializationSpec{spec}, approval)
	if err != nil {
		t.Fatalf("materialize approved Secret: %v", err)
	}
	// One guard check occurs at the phase boundary and another immediately at
	// the Kubernetes RoundTrip. Both are required for a live mutation.
	if result.Applied != 1 || result.DisplayDigest != approval.DisplayDigest || guard.calls != 2 {
		t.Fatalf("unexpected Secret phase result: applied=%d guardCalls=%d", result.Applied, guard.calls)
	}
	stored, err := client.CoreV1().Secrets(namespace).Get(ctx, targetName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("read materialized Secret: %v", err)
	}
	if string(stored.Data["username"]) != "stage5-user" || string(stored.Data["password"]) != "stage5-password-material" ||
		stored.Annotations[AnnotationInstallationUID] != installationUID || stored.Annotations[AnnotationOwnershipEpoch] != "1" ||
		stored.Annotations[AnnotationResourcePolicy] != ResourcePolicyKeep {
		t.Fatal("materialized Secret content or ownership metadata differs from approved fixed source")
	}
	updateCtx := kindSecretPhaseExecutionContext(
		t, ctx, spec, true, string(stored.UID), stored.ResourceVersion,
	)
	updatedResult, err := materializer.MaterializeApproved(updateCtx, guard, ExecutionCheck{
		Phase: PhaseBeforeSecretResourceMutation, Command: HelmInstall,
		ClusterUID: claims.ClusterUID, InstallationUID: installationUID,
		OperationUID: "01K47Y3P8M0000000000000004", ExecutorCredentialVersion: claims.CredentialVersion,
		OwnershipEpoch: 1, ApprovedManifestDigest: strings.Repeat("c", 64),
	}, scope, executor, []SecretMaterializationSpec{spec}, approval)
	if err != nil {
		t.Fatalf("repeat materialization through fenced update: %v", err)
	}
	updated, err := client.CoreV1().Secrets(namespace).Get(ctx, targetName, metav1.GetOptions{})
	if err != nil || updatedResult.Applied != 1 || updated.UID != stored.UID || guard.calls != 4 {
		t.Fatalf("fenced update did not preserve target identity: result=%+v guardCalls=%d err=%v", updatedResult, guard.calls, err)
	}

	changed := source.DeepCopy()
	changed.Data["password"] = []byte("changed-after-approval")
	if _, err := client.CoreV1().Secrets(namespace).Update(ctx, changed, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("advance source Secret resourceVersion: %v", err)
	}
	_, staleVersionErr := materializer.MaterializeApproved(ctx, guard, ExecutionCheck{
		Phase: PhaseBeforeSecretResourceMutation, Command: HelmInstall,
		ClusterUID: claims.ClusterUID, InstallationUID: installationUID,
		OperationUID: "01K47Y3P8M0000000000000003", ExecutorCredentialVersion: claims.CredentialVersion,
		OwnershipEpoch: 1, ApprovedManifestDigest: strings.Repeat("b", 64),
	}, scope, executor, []SecretMaterializationSpec{spec}, approval)
	if staleVersionErr == nil || staleVersionErr.Error() != "fixed SecretRef version could not be resolved" {
		t.Fatalf("changed source Secret version must fail closed with a sanitized error, got %v", staleVersionErr)
	}
	if strings.Contains(staleVersionErr.Error(), "stage5-password-material") || guard.calls != 4 {
		t.Fatal("changed SecretRef leaked material or reached the execution guard")
	}
	unchanged, err := client.CoreV1().Secrets(namespace).Get(ctx, targetName, metav1.GetOptions{})
	if err != nil || unchanged.ResourceVersion != updated.ResourceVersion || string(unchanged.Data["password"]) != "stage5-password-material" {
		t.Fatal("stale SecretRef changed the already approved materialized target")
	}
}

func kindSecretPhaseExecutionContext(
	t *testing.T,
	ctx context.Context,
	spec SecretMaterializationSpec,
	exists bool,
	uid, resourceVersion string,
) context.Context {
	t.Helper()
	anchorObject := map[string]interface{}{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]interface{}{
			"name": "secret-phase-policy-anchor", "namespace": spec.Target.Namespace,
			"annotations": map[string]interface{}{
				AnnotationInstallationUID: spec.InstallationUID,
				AnnotationOwnershipEpoch:  "1",
			},
		},
	}
	anchorCanonical, err := json.Marshal(anchorObject)
	if err != nil {
		t.Fatal(err)
	}
	approved := RenderedBundle{RendererVersion: RendererVersion, Regular: []RenderedObject{{
		Source: "kind-secret-policy-anchor", APIVersion: "v1", Kind: "ConfigMap",
		Namespace: spec.Target.Namespace, Name: "secret-phase-policy-anchor",
		Object: anchorObject, Canonical: anchorCanonical,
	}}}
	display, err := CombinedDisplayBundle(approved, []SecretMaterializationSpec{spec})
	if err != nil {
		t.Fatalf("build Secret phase display bundle: %v", err)
	}
	plan := testInstallHelmMutationPlan(t, display, spec.Target.Namespace, "secret-phase-policy")
	action := capability.ActionInstallationInstall
	var current *CurrentHelmReleaseEvidence
	if exists {
		action = capability.ActionInstallationUpgrade
		plan.Action = action
		plan.ReleaseRevision = 1
		plan.ReleaseStorageState = helmMutationStoragePresent
		plan.ReleaseStorageSecretUID = "test-storage-uid"
		plan.ReleaseStorageSecretRV = "test-storage-rv"
		plan.CurrentManifestDigest, err = helmStorageExpectedManifestDigest(approved)
		if err != nil {
			t.Fatalf("bind Secret phase current manifest: %v", err)
		}
		plan.CurrentReleaseImmutableDigest, err = helmReleaseImmutableComponentsDigest(nil, nil, "")
		if err != nil {
			t.Fatalf("bind Secret phase current release: %v", err)
		}
		for index := range plan.Targets {
			if plan.Targets[index].Phase == helmMutationTargetPhaseSecret && plan.Targets[index].Name == spec.Target.Name {
				plan.Targets[index].Exists = true
				plan.Targets[index].UID = uid
				plan.Targets[index].ResourceVersion = resourceVersion
			}
		}
		plan.TargetLiveBaselineHash, err = helmMutationTargetBaselineHash(plan.Targets)
		if err != nil {
			t.Fatal(err)
		}
		current = &CurrentHelmReleaseEvidence{Revision: 1, Bundle: approved, DisplayBundle: approved}
	}
	plan.PlanHash = ""
	plan.PlanHash, err = helmMutationPlanHash(plan)
	if err != nil || ValidateHelmMutationPlan(plan) != nil {
		t.Fatalf("sign Secret phase mutation plan: %v", err)
	}
	request := HelmMutationRequest{
		Command: HelmInstall, Action: action, Namespace: spec.Target.Namespace, ReleaseName: plan.ReleaseName,
		InstallationUID: spec.InstallationUID, OwnershipEpoch: 1, ApprovedBundle: approved,
		CurrentRelease: current, HelmMutationPlan: &plan, SecretMaterializationSpecs: []SecretMaterializationSpec{spec},
	}
	if exists {
		request.Command = HelmUpgrade
	}
	policy, err := buildHelmMutationTransportPolicy(request)
	if err != nil {
		t.Fatalf("build Secret phase transport policy: %v", err)
	}
	return withHelmMutationTransportPolicy(ctx, policy)
}

type kindUnusedOpsHubSecretProvider struct{}

func (kindUnusedOpsHubSecretProvider) ResolveOpsHubSecretVersion(
	context.Context,
	capability.ExecutorIdentity,
	capability.CanonicalSecretRef,
	[]string,
) (capability.CanonicalSecretRef, *SecretMaterial, error) {
	return capability.CanonicalSecretRef{}, nil, errors.New("OpsHub Secret provider is outside this Kubernetes SecretRef test")
}

type kindSecretExecutionGuard struct {
	clusterUID        string
	credentialVersion string
	calls             int
}

func (guard *kindSecretExecutionGuard) Check(_ context.Context, check ExecutionCheck) error {
	if guard == nil || check.Phase != PhaseBeforeSecretResourceMutation || check.ClusterUID != guard.clusterUID ||
		check.ExecutorCredentialVersion != guard.credentialVersion || check.Command != HelmInstall ||
		check.InstallationUID == "" || check.OperationUID == "" || check.OwnershipEpoch != 1 || check.ApprovedManifestDigest == "" {
		return errors.New("unexpected isolated Secret execution check")
	}
	guard.calls++
	return nil
}

func newKindSecretMaterializationTarget(
	t *testing.T,
	ctx context.Context,
) (*operation.IsolatedKindTargetGate, operation.IsolatedKindTargetSealClaims, kubernetes.Interface) {
	t.Helper()
	kubeconfigPath := strings.TrimSpace(os.Getenv("KUBECONFIG"))
	if kubeconfigPath == "" {
		t.Fatal("KUBECONFIG is required for the kind Secret materialization test")
	}
	raw, err := clientcmd.LoadFromFile(kubeconfigPath)
	if err != nil {
		t.Fatalf("load kind kubeconfig: %v", err)
	}
	contextName := raw.CurrentContext
	contextConfig := raw.Contexts[contextName]
	if contextName != "kind-opshub-capability-ci" || contextConfig == nil ||
		contextConfig.Cluster != contextName || contextConfig.AuthInfo != contextName {
		t.Fatalf("refuse Kubernetes context %q; want disposable kind-opshub-capability-ci", contextName)
	}
	cluster := raw.Clusters[contextConfig.Cluster]
	authInfo := raw.AuthInfos[contextConfig.AuthInfo]
	if cluster == nil || authInfo == nil || len(cluster.CertificateAuthorityData) == 0 ||
		len(authInfo.ClientCertificateData) == 0 || len(authInfo.ClientKeyData) == 0 {
		t.Fatal("kind kubeconfig must be self-contained")
	}
	serverURL, err := url.Parse(cluster.Server)
	if err != nil || serverURL.Scheme != "https" || serverURL.Port() == "" {
		t.Fatalf("refuse malformed kind API server %q", cluster.Server)
	}
	serverIP := net.ParseIP(serverURL.Hostname())
	if serverIP == nil || !serverIP.IsLoopback() {
		t.Fatalf("refuse non-loopback kind API server %q", cluster.Server)
	}
	minified := clientcmdapi.Config{
		CurrentContext: contextName,
		Contexts:       map[string]*clientcmdapi.Context{contextName: contextConfig.DeepCopy()},
		Clusters:       map[string]*clientcmdapi.Cluster{contextConfig.Cluster: cluster.DeepCopy()},
		AuthInfos:      map[string]*clientcmdapi.AuthInfo{contextConfig.AuthInfo: authInfo.DeepCopy()},
	}
	kubeconfigContent, err := clientcmd.Write(minified)
	if err != nil {
		t.Fatalf("encode exact kind kubeconfig: %v", err)
	}
	restConfig, err := clientcmd.RESTConfigFromKubeConfig(kubeconfigContent)
	if err != nil {
		t.Fatalf("resolve exact kind REST config: %v", err)
	}
	client, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		t.Fatalf("construct exact kind client: %v", err)
	}
	kubeSystem, err := client.CoreV1().Namespaces().Get(ctx, "kube-system", metav1.GetOptions{})
	if err != nil || kubeSystem.UID == "" {
		t.Fatalf("read exact kind cluster UID: %v", err)
	}

	publicKey, privateKey, err := ed25519.GenerateKey(cryptorand.Reader)
	if err != nil {
		t.Fatalf("generate isolated target signing key: %v", err)
	}
	sealID := make([]byte, sha256.Size)
	if _, err := cryptorand.Read(sealID); err != nil {
		t.Fatalf("generate isolated target seal ID: %v", err)
	}
	caDigest := sha256.Sum256(cluster.CertificateAuthorityData)
	now := time.Now().UTC().Truncate(time.Second)
	claims := operation.IsolatedKindTargetSealClaims{
		SchemaVersion: operation.IsolatedKindTargetSealSchema,
		Issuer:        operation.IsolatedKindTargetSealIssuer, Audience: operation.IsolatedKindTargetSealAudience,
		TargetProvider: operation.IsolatedKindTargetProvider,
		SealID:         hex.EncodeToString(sealID), TrustedKeyID: operation.IsolatedKindTargetTrustedKeyID(publicKey),
		WorkerID: "kind-secret-phase-worker", ClusterID: 9202,
		ClusterUID: string(kubeSystem.UID), APIServer: cluster.Server,
		CASHA256: hex.EncodeToString(caDigest[:]), Context: contextName,
		CredentialIdentity: contextConfig.AuthInfo, CredentialVersion: "kind-secret-phase-v1",
		CredentialSHA256: operation.IsolatedKindTargetCredentialSHA256(restConfig),
		KubeconfigSHA256: operation.IsolatedKindTargetKubeconfigSHA256(kubeconfigContent),
		IssuedAt:         now.Add(-time.Minute), ExpiresAt: now.Add(10 * time.Minute),
	}
	payload, err := operation.IsolatedKindTargetSealPayload(claims)
	if err != nil {
		t.Fatalf("encode isolated target seal payload: %v", err)
	}
	sealJSON, err := json.Marshal(operation.SignedIsolatedKindTargetSeal{
		Claims: claims, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, payload)),
	})
	if err != nil {
		t.Fatalf("encode isolated target seal: %v", err)
	}
	directory := t.TempDir()
	writePrivate := func(name string, content []byte) string {
		t.Helper()
		path := filepath.Join(directory, name)
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatalf("write isolated target %s: %v", name, err)
		}
		return path
	}
	target, err := operation.NewIsolatedKindTargetGate(ctx, operation.IsolatedKindTargetGateConfig{
		SealPath:             writePrivate("target-seal.json", sealJSON),
		TrustedPublicKeyPath: writePrivate("issuer.pub", []byte(base64.StdEncoding.EncodeToString(publicKey))),
		KubeconfigPath:       writePrivate("writer.kubeconfig", kubeconfigContent),
	})
	if err != nil {
		t.Fatalf("verify signed isolated kind target: %v", err)
	}
	return target, claims, client
}
