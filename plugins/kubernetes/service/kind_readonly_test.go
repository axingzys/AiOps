//go:build kindreadonly

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

func TestKindCapabilityCatalogUsesConfiguredReadOnlyExecutor(t *testing.T) {
	kubeconfig := requiredReadonlyIdentity(t, "KUBECONFIG")
	registry := capabilityReadOnlyExecutorFile{
		SchemaVersion: capabilityReadOnlyExecutorSchemaVersion,
		Executors: []capabilityReadOnlyExecutorFileEntry{{
			ClusterID:         20,
			ClusterUID:        requiredReadonlyIdentity(t, "OPSHUB_READONLY_CLUSTER_UID"),
			ExecutorRef:       "kubeconfig://kind/opshub-capability-observer",
			CredentialVersion: "kind-readonly-v1",
			KubeconfigPath:    kubeconfig,
			Context:           "kind-opshub-capability-ci",
			APIServer:         requiredReadonlyIdentity(t, "OPSHUB_READONLY_API_HOST"),
			CASHA256:          requiredReadonlyIdentity(t, "OPSHUB_READONLY_CA_SHA256"),
		}},
	}
	content, err := json.Marshal(registry)
	if err != nil {
		t.Fatal(err)
	}
	registryPath := t.TempDir() + "/capability-readonly-executors.json"
	if err := os.WriteFile(registryPath, content, 0o600); err != nil {
		t.Fatal(err)
	}
	resolver := NewConfiguredCapabilityReadOnlyExecutorResolver(registryPath)
	executor, err := resolver.ResolveCapabilityReadOnlyExecutor(context.Background(), 20)
	if err != nil {
		t.Fatalf("resolve capability observer: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	namespace, err := executor.Kubernetes.CoreV1().Namespaces().Get(ctx, "kube-system", metav1.GetOptions{})
	if err != nil || string(namespace.UID) != executor.ClusterUID {
		t.Fatalf("positive cluster identity check failed: uid=%q err=%v", namespace.UID, err)
	}
	// These calls exercise the exact catalog client families. A missing Metrics
	// API is acceptable; the request itself must remain a GET.
	_, _ = executor.APIRegistration.ApiregistrationV1().APIServices().Get(ctx, "v1beta1.metrics.k8s.io", metav1.GetOptions{})
	_, _ = executor.Metrics.MetricsV1beta1().NodeMetricses().List(ctx, metav1.ListOptions{Limit: 1})
	if _, err := executor.Kubernetes.CoreV1().Secrets("default").Get(ctx, "blocked", metav1.GetOptions{}); err == nil {
		t.Fatal("capability observer allowed a Secret read")
	}
	if _, err := executor.Kubernetes.CoreV1().ServiceAccounts("default").CreateToken(ctx, "observer", &authenticationv1.TokenRequest{}, metav1.CreateOptions{}); err == nil {
		t.Fatal("capability observer allowed a TokenRequest")
	}
}

func TestKindObserverPerformsOnlyReadAndSARRequests(t *testing.T) {
	kubeconfig := os.Getenv("KUBECONFIG")
	if kubeconfig == "" {
		t.Fatal("KUBECONFIG is required")
	}
	raw, err := clientcmd.LoadFromFile(kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	if raw.CurrentContext != "kind-opshub-capability-ci" {
		t.Fatalf("refusing readonly test against non-kind context %q", raw.CurrentContext)
	}
	current := raw.Contexts[raw.CurrentContext]
	if current == nil || current.AuthInfo == "" || current.Cluster == "" {
		t.Fatal("readonly kubeconfig has no complete current context")
	}
	auth := raw.AuthInfos[current.AuthInfo]
	if auth == nil || strings.TrimSpace(auth.Token) == "" || len(auth.ClientCertificateData) != 0 || len(auth.ClientKeyData) != 0 || auth.Impersonate != "" {
		t.Fatal("readonly test requires a direct short-lived bearer token without admin certificates or impersonation")
	}
	cluster := raw.Clusters[current.Cluster]
	if cluster == nil || cluster.Server != requiredReadonlyIdentity(t, "OPSHUB_READONLY_API_HOST") {
		t.Fatalf("API host is outside the positive allowlist: %q", cluster.Server)
	}
	caHash := sha256.Sum256(cluster.CertificateAuthorityData)
	if got, want := hex.EncodeToString(caHash[:]), requiredReadonlyIdentity(t, "OPSHUB_READONLY_CA_SHA256"); got != want {
		t.Fatalf("cluster CA hash is outside the positive allowlist: %q", got)
	}
	configuration, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	configuration = rest.CopyConfig(configuration)
	if configuration.Impersonate.UserName != "" || len(configuration.Impersonate.Groups) != 0 {
		t.Fatal("readonly REST config must not use impersonation")
	}
	recorder := &readonlyRequestRecorder{}
	configuration.Wrap(func(next http.RoundTripper) http.RoundTripper {
		recorder.next = next
		return recorder
	})
	client, err := kubernetes.NewForConfig(configuration)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	namespace, err := client.CoreV1().Namespaces().Get(ctx, "kube-system", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get namespace: %v", err)
	}
	if got, want := string(namespace.UID), requiredReadonlyIdentity(t, "OPSHUB_READONLY_CLUSTER_UID"); got != want {
		t.Fatalf("cluster UID is outside the positive allowlist: %q", got)
	}
	if _, err := client.CoreV1().Pods("").List(ctx, metav1.ListOptions{Limit: 20}); err != nil {
		t.Fatalf("list pods: %v", err)
	}
	timeout := int64(1)
	watcher, err := client.CoreV1().Pods("").Watch(ctx, metav1.ListOptions{TimeoutSeconds: &timeout})
	if err != nil {
		t.Fatalf("watch pods: %v", err)
	}
	for range watcher.ResultChan() {
	}
	decision, err := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{
		Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authorizationv1.ResourceAttributes{
			Namespace: "default", Verb: "create", Resource: "configmaps",
		}},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("self subject access review: %v", err)
	}
	if decision.Status.Allowed {
		t.Fatal("readonly observer unexpectedly has create permission")
	}
	if err := recorder.Validate(); err != nil {
		t.Fatal(err)
	}
}

func requiredReadonlyIdentity(t *testing.T, key string) string {
	t.Helper()
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		t.Fatalf("%s is required", key)
	}
	return value
}

type recordedKubernetesRequest struct {
	method string
	path   string
	query  string
}

type readonlyRequestRecorder struct {
	mu       sync.Mutex
	next     http.RoundTripper
	requests []recordedKubernetesRequest
}

func (recorder *readonlyRequestRecorder) RoundTrip(request *http.Request) (*http.Response, error) {
	recorded := recordedKubernetesRequest{method: request.Method, path: request.URL.EscapedPath(), query: request.URL.RawQuery}
	if request.Method != http.MethodGet && !(request.Method == http.MethodPost && strings.HasSuffix(recorded.path, "/selfsubjectaccessreviews")) {
		return nil, fmt.Errorf("readonly transport blocked unexpected %s %s", recorded.method, recorded.path)
	}
	recorder.mu.Lock()
	recorder.requests = append(recorder.requests, recorded)
	recorder.mu.Unlock()
	return recorder.next.RoundTrip(request)
}

func (recorder *readonlyRequestRecorder) Validate() error {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if len(recorder.requests) < 4 {
		return fmt.Errorf("recorded only %d Kubernetes requests: %#v", len(recorder.requests), recorder.requests)
	}
	foundWatch, foundSAR := false, false
	for _, request := range recorder.requests {
		if request.method == http.MethodGet && strings.Contains(request.query, "watch=true") {
			foundWatch = true
		}
		if request.method == http.MethodPost && strings.HasSuffix(request.path, "/selfsubjectaccessreviews") {
			foundSAR = true
		}
	}
	if !foundWatch || !foundSAR {
		return fmt.Errorf("read-only request proof lacks watch or SAR: %#v", recorder.requests)
	}
	return nil
}
