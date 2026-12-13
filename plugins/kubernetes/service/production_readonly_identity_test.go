//go:build productionreadonly

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// TestProductionOpsHubViewerReadOnlyAccess is intentionally excluded from the
// default suite. It must be run with a dedicated k8s-viewer bearer token and an
// explicit target allowlist. The transport refuses every state-changing HTTP
// method before a request can leave the process.
func TestProductionOpsHubViewerReadOnlyAccess(t *testing.T) {
	baseURL := productionReadOnlyURL(t, "OPSHUB_PRODUCTION_VIEWER_BASE_URL")
	token := productionReadOnlyEnv(t, "OPSHUB_PRODUCTION_VIEWER_TOKEN")
	clusterID := productionReadOnlyPositiveID(t, "OPSHUB_PRODUCTION_VIEWER_CLUSTER_ID")

	transport := &productionOpsHubReadOnlyTransport{
		base:   http.DefaultTransport,
		scheme: baseURL.Scheme,
		host:   baseURL.Host,
		token:  token,
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   20 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return errorsWithoutSensitiveContext("redirects are disabled for the readonly identity probe")
		},
	}

	profile := productionReadOnlyGET(t, client, baseURL, "/api/v1/profile")
	roles := productionProfileRoles(t, profile)
	if _, ok := roles["k8s-viewer"]; !ok {
		t.Fatalf("dedicated actor lacks required k8s-viewer role; role codes=%v", sortedStringKeys(roles))
	}
	for _, forbidden := range []string{"admin", "platform-admin", "k8s-platform-admin", "k8s-installer", "k8s-operator", "k8s-catalog-admin"} {
		if _, ok := roles[forbidden]; ok {
			t.Fatalf("dedicated viewer has privileged role %q", forbidden)
		}
	}

	meta := productionReadOnlyGET(t, client, baseURL, "/api/v1/plugins/kubernetes/capability-center/meta")
	metaData := productionResponseData(t, meta)
	features, ok := metaData["features"].(map[string]any)
	if !ok {
		t.Fatal("production capability meta omits features")
	}
	managedWrites, ok := requiredBoolField(features, "managedWrites")
	if !ok {
		t.Fatal("production capability meta omits managedWrites")
	}
	if managedWrites {
		t.Fatal("production capability meta unexpectedly enables managed writes")
	}
	operationEventsSSE, ok := requiredBoolField(features, "operationEventsSSE")
	if !ok {
		t.Fatal("production capability meta omits operationEventsSSE")
	}
	if operationEventsSSE {
		t.Fatal("production capability meta unexpectedly enables operation event SSE")
	}

	clusters := productionReadOnlyGET(t, client, baseURL, "/api/v1/plugins/kubernetes/clusters")
	if !responseContainsClusterID(t, clusters, clusterID) {
		t.Fatalf("dedicated viewer cannot see allowlisted cluster id %d", clusterID)
	}

	root := fmt.Sprintf("/api/v1/plugins/kubernetes/clusters/%d", clusterID)
	for _, path := range []string{
		root + "/capabilities",
		root + "/installations",
		root + "/operations",
		root + "/integrations",
		fmt.Sprintf("/api/v1/plugins/kubernetes/capability-catalog/packages?clusterId=%d", clusterID),
	} {
		response := productionReadOnlyGET(t, client, baseURL, path)
		data := productionResponseData(t, response)
		if schema, _ := data["schemaVersion"].(string); schema != "capability-v2" {
			t.Fatalf("GET %s returned schemaVersion %q", path, schema)
		}
	}

	requests := transport.snapshot()
	if len(requests) != 8 {
		t.Fatalf("expected 8 read-only OpsHub requests, got %d", len(requests))
	}
	t.Logf("readonly OpsHub actor proof passed: cluster_id=%d roles=%v requests=%d methods=GET managed_writes=false", clusterID, sortedStringKeys(roles), len(requests))
}

// TestProductionKubernetesExecutorReadOnlyAccess validates a separately
// provisioned Kubernetes executor. It requires an embedded-CA kubeconfig with a
// direct bearer token, positive cluster identity allowlists, explicit read SAR
// grants and explicit high-risk denial checks. Secret material is never logged.
func TestProductionKubernetesExecutorReadOnlyAccess(t *testing.T) {
	kubeconfig := productionReadOnlyEnv(t, "OPSHUB_PRODUCTION_EXECUTOR_KUBECONFIG")
	expectedContext := productionReadOnlyEnv(t, "OPSHUB_PRODUCTION_EXECUTOR_CONTEXT")
	expectedHost := productionReadOnlyEnv(t, "OPSHUB_PRODUCTION_EXECUTOR_API_HOST")
	expectedCAHash := strings.ToLower(productionReadOnlyEnv(t, "OPSHUB_PRODUCTION_EXECUTOR_CA_SHA256"))
	expectedClusterUID := productionReadOnlyEnv(t, "OPSHUB_PRODUCTION_EXECUTOR_CLUSTER_UID")

	raw, err := clientcmd.LoadFromFile(kubeconfig)
	if err != nil {
		t.Fatalf("load readonly executor kubeconfig: %v", errorsWithoutSensitiveContext(err.Error()))
	}
	if raw.CurrentContext != expectedContext {
		t.Fatalf("current context does not match the positive allowlist: got %q", raw.CurrentContext)
	}
	current := raw.Contexts[raw.CurrentContext]
	if current == nil || current.AuthInfo == "" || current.Cluster == "" {
		t.Fatal("readonly executor kubeconfig has no complete current context")
	}
	auth := raw.AuthInfos[current.AuthInfo]
	if err := validateProductionReadOnlyAuthInfo(auth); err != nil {
		t.Fatal(err)
	}
	cluster := raw.Clusters[current.Cluster]
	if cluster == nil || cluster.Server != expectedHost {
		t.Fatal("Kubernetes API host does not match the positive allowlist")
	}
	if cluster.InsecureSkipTLSVerify || len(cluster.CertificateAuthorityData) == 0 || cluster.CertificateAuthority != "" {
		t.Fatal("readonly executor must use an embedded CA and TLS verification")
	}
	caHash := sha256.Sum256(cluster.CertificateAuthorityData)
	if got := hex.EncodeToString(caHash[:]); got != expectedCAHash {
		t.Fatalf("cluster CA hash does not match the positive allowlist: got %q", got)
	}

	configuration, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		t.Fatalf("build readonly executor REST config: %v", errorsWithoutSensitiveContext(err.Error()))
	}
	configuration = rest.CopyConfig(configuration)
	if configuration.Impersonate.UserName != "" || len(configuration.Impersonate.Groups) != 0 || len(configuration.Impersonate.Extra) != 0 {
		t.Fatal("readonly executor REST config must not use impersonation")
	}
	recorder := &productionKubernetesReadOnlyTransport{}
	configuration.Wrap(func(next http.RoundTripper) http.RoundTripper {
		recorder.next = next
		return recorder
	})
	client, err := kubernetes.NewForConfig(configuration)
	if err != nil {
		t.Fatalf("create readonly executor client: %v", errorsWithoutSensitiveContext(err.Error()))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	namespace, err := client.CoreV1().Namespaces().Get(ctx, "kube-system", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get kube-system namespace: %v", errorsWithoutSensitiveContext(err.Error()))
	}
	if string(namespace.UID) != expectedClusterUID {
		t.Fatal("kube-system UID does not match the positive cluster allowlist")
	}
	if _, err := client.CoreV1().Pods("").List(ctx, metav1.ListOptions{Limit: 20}); err != nil {
		t.Fatalf("list pods: %v", errorsWithoutSensitiveContext(err.Error()))
	}
	namespaces, err := client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list namespaces: %v", errorsWithoutSensitiveContext(err.Error()))
	}
	if len(namespaces.Items) == 0 {
		t.Fatal("readonly executor returned no namespaces")
	}
	watchSeconds := int64(1)
	watcher, err := client.CoreV1().Pods("").Watch(ctx, metav1.ListOptions{TimeoutSeconds: &watchSeconds})
	if err != nil {
		t.Fatalf("watch pods: %v", errorsWithoutSensitiveContext(err.Error()))
	}
	for range watcher.ResultChan() {
	}

	allowed := productionExpectedReadAccesses()
	for _, access := range allowed {
		productionAssertSelfSAR(t, ctx, client, access, true)
	}
	denied := productionExpectedDeniedAccesses()
	for _, access := range denied {
		if access.namespace == productionEveryNamespace {
			for _, namespace := range namespaces.Items {
				check := access
				check.namespace = namespace.Name
				productionAssertSelfSAR(t, ctx, client, check, false)
			}
			continue
		}
		productionAssertSelfSAR(t, ctx, client, access, false)
	}
	ruleReviewNamespaces := make([]string, 0, len(namespaces.Items)+1)
	ruleReviewNamespaces = append(ruleReviewNamespaces, "")
	for _, namespace := range namespaces.Items {
		ruleReviewNamespaces = append(ruleReviewNamespaces, namespace.Name)
	}
	for _, namespace := range ruleReviewNamespaces {
		productionAssertSelfRulesReadOnly(t, ctx, client, namespace)
	}
	proof, err := recorder.validate()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("readonly Kubernetes executor proof passed: context=%s cluster_uid=%s ca_sha256=%s namespaces=%d get=%d watch=%d sar=%d allowed_checks=%d denied_templates=%d", expectedContext, expectedClusterUID, expectedCAHash, len(namespaces.Items), proof.gets, proof.watches, proof.sars, len(allowed), len(denied))
}

func TestProductionReadOnlyProbeTransportsFailClosed(t *testing.T) {
	const token = "unit-test-sensitive-token"
	baseCalls := 0
	opsHubTransport := &productionOpsHubReadOnlyTransport{
		base: productionRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
			baseCalls++
			if request.Header.Get("Authorization") != "Bearer "+token {
				t.Fatal("the probe did not bind the configured actor token")
			}
			return productionProbeHTTPResponse(request, http.StatusOK), nil
		}),
		scheme: "https",
		host:   "opshub.example.test",
		token:  token,
	}
	allowedRequest, _ := http.NewRequest(http.MethodGet, "https://opshub.example.test/api/v1/profile", nil)
	if _, err := opsHubTransport.RoundTrip(allowedRequest); err != nil {
		t.Fatalf("allowlisted GET was blocked: %v", err)
	}
	postRequest, _ := http.NewRequest(http.MethodPost, "https://opshub.example.test/api/v1/profile", nil)
	if _, err := opsHubTransport.RoundTrip(postRequest); err == nil {
		t.Fatal("state-changing OpsHub method escaped the readonly transport")
	}
	crossOriginRequest, _ := http.NewRequest(http.MethodGet, "https://other.example.test/api/v1/profile", nil)
	if _, err := opsHubTransport.RoundTrip(crossOriginRequest); err == nil {
		t.Fatal("cross-origin request escaped the positive origin allowlist")
	}
	if baseCalls != 1 {
		t.Fatalf("blocked requests reached the underlying OpsHub transport: calls=%d", baseCalls)
	}

	kubernetesCalls := 0
	kubernetesTransport := &productionKubernetesReadOnlyTransport{next: productionRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
		kubernetesCalls++
		return productionProbeHTTPResponse(request, http.StatusOK), nil
	})}
	for _, rawURL := range []string{
		"https://kubernetes.example.test/api/v1/namespaces/kube-system",
		"https://kubernetes.example.test/api/v1/nodes?limit=20",
		"https://kubernetes.example.test/api/v1/pods?watch=true",
	} {
		request, _ := http.NewRequest(http.MethodGet, rawURL, nil)
		if _, err := kubernetesTransport.RoundTrip(request); err != nil {
			t.Fatalf("allowlisted Kubernetes GET was blocked: %v", err)
		}
	}
	for _, path := range []string{
		"/apis/authorization.k8s.io/v1/selfsubjectaccessreviews",
		"/apis/authorization.k8s.io/v1/selfsubjectrulesreviews",
	} {
		sarRequest, _ := http.NewRequest(http.MethodPost, "https://kubernetes.example.test"+path, nil)
		if _, err := kubernetesTransport.RoundTrip(sarRequest); err != nil {
			t.Fatalf("exact self review was blocked: %v", err)
		}
	}
	writeRequest, _ := http.NewRequest(http.MethodPost, "https://kubernetes.example.test/api/v1/namespaces/default/configmaps", nil)
	if _, err := kubernetesTransport.RoundTrip(writeRequest); err == nil {
		t.Fatal("Kubernetes mutation escaped the readonly transport")
	}
	if kubernetesCalls != 5 {
		t.Fatalf("blocked Kubernetes request reached the underlying transport: calls=%d", kubernetesCalls)
	}
	proof, err := kubernetesTransport.validate()
	if err != nil {
		t.Fatalf("valid GET/watch/SAR proof was rejected: %v", err)
	}
	if proof.gets != 2 || proof.watches != 1 || proof.sars != 2 {
		t.Fatalf("unexpected request proof: %+v", proof)
	}
}

func TestProductionReadOnlyProbeRejectsPrivilegedAuthInfo(t *testing.T) {
	if err := validateProductionReadOnlyAuthInfo(&clientcmdapi.AuthInfo{Token: "opaque"}); err != nil {
		t.Fatalf("direct bearer token was rejected: %v", err)
	}
	for name, auth := range map[string]*clientcmdapi.AuthInfo{
		"missing":         {},
		"multiple":        {Token: "opaque", TokenFile: "/run/token"},
		"password":        {Token: "opaque", Username: "user", Password: "secret"},
		"client cert":     {Token: "opaque", ClientCertificateData: []byte("cert")},
		"impersonation":   {Token: "opaque", Impersonate: "admin"},
		"exec credential": {Exec: &clientcmdapi.ExecConfig{Command: "credential-plugin"}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := validateProductionReadOnlyAuthInfo(auth); err == nil {
				t.Fatal("privileged or ambiguous auth info was accepted")
			}
		})
	}
	if got := errorsWithoutSensitiveContext("request failed: Authorization: Bearer should-not-leak").Error(); strings.Contains(got, "should-not-leak") {
		t.Fatal("sensitive error context was not redacted")
	}
}

type productionOpsHubReadOnlyTransport struct {
	mu     sync.Mutex
	base   http.RoundTripper
	scheme string
	host   string
	token  string
	paths  []string
}

type productionRoundTripperFunc func(*http.Request) (*http.Response, error)

func (roundTrip productionRoundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTrip(request)
}

func productionProbeHTTPResponse(request *http.Request, status int) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader("")),
		Request:    request,
	}
}

func (transport *productionOpsHubReadOnlyTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Method != http.MethodGet {
		return nil, fmt.Errorf("readonly OpsHub transport blocked method %s", request.Method)
	}
	if request.URL.Scheme != transport.scheme || request.URL.Host != transport.host || request.URL.User != nil {
		return nil, errorsWithoutSensitiveContext("readonly OpsHub transport blocked a request outside the positive origin allowlist")
	}
	clone := request.Clone(request.Context())
	clone.Header = request.Header.Clone()
	clone.Header.Set("Authorization", "Bearer "+transport.token)
	transport.mu.Lock()
	transport.paths = append(transport.paths, clone.URL.EscapedPath())
	transport.mu.Unlock()
	return transport.base.RoundTrip(clone)
}

func (transport *productionOpsHubReadOnlyTransport) snapshot() []string {
	transport.mu.Lock()
	defer transport.mu.Unlock()
	return append([]string(nil), transport.paths...)
}

type productionKubernetesRequestProof struct {
	gets    int
	watches int
	sars    int
}

type productionKubernetesReadOnlyTransport struct {
	mu       sync.Mutex
	next     http.RoundTripper
	requests []struct {
		method string
		path   string
		query  string
	}
}

func (transport *productionKubernetesReadOnlyTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	path := request.URL.EscapedPath()
	allowedSAR := request.Method == http.MethodPost && (path == "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews" || path == "/apis/authorization.k8s.io/v1/selfsubjectrulesreviews")
	if request.Method != http.MethodGet && !allowedSAR {
		return nil, fmt.Errorf("readonly Kubernetes transport blocked unexpected %s %s", request.Method, path)
	}
	transport.mu.Lock()
	transport.requests = append(transport.requests, struct {
		method string
		path   string
		query  string
	}{method: request.Method, path: path, query: request.URL.RawQuery})
	transport.mu.Unlock()
	return transport.next.RoundTrip(request)
}

func (transport *productionKubernetesReadOnlyTransport) validate() (productionKubernetesRequestProof, error) {
	transport.mu.Lock()
	defer transport.mu.Unlock()
	proof := productionKubernetesRequestProof{}
	for _, request := range transport.requests {
		switch {
		case request.method == http.MethodGet && strings.Contains(request.query, "watch=true"):
			proof.watches++
		case request.method == http.MethodGet:
			proof.gets++
		case request.method == http.MethodPost && (request.path == "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews" || request.path == "/apis/authorization.k8s.io/v1/selfsubjectrulesreviews"):
			proof.sars++
		default:
			return proof, fmt.Errorf("unexpected request escaped readonly transport: %s %s", request.method, request.path)
		}
	}
	if proof.gets < 2 || proof.watches < 1 || proof.sars < 1 {
		return proof, fmt.Errorf("incomplete readonly request proof: get=%d watch=%d sar=%d", proof.gets, proof.watches, proof.sars)
	}
	return proof, nil
}

type productionSARAccess struct {
	group       string
	resource    string
	subresource string
	verb        string
	namespace   string
}

const productionEveryNamespace = "*all-observed-namespaces*"

func productionExpectedReadAccesses() []productionSARAccess {
	resources := []productionSARAccess{
		{resource: "namespaces"}, {resource: "nodes"},
		{resource: "pods", namespace: "default"}, {resource: "services", namespace: "default"},
		{resource: "endpoints", namespace: "default"}, {resource: "events", namespace: "default"},
		{group: "apps", resource: "deployments", namespace: "default"},
		{group: "apps", resource: "daemonsets", namespace: "default"},
		{group: "apps", resource: "statefulsets", namespace: "default"},
		{group: "apiextensions.k8s.io", resource: "customresourcedefinitions"},
	}
	result := make([]productionSARAccess, 0, len(resources)*3)
	for _, resource := range resources {
		for _, verb := range []string{"get", "list", "watch"} {
			access := resource
			access.verb = verb
			result = append(result, access)
		}
	}
	return result
}

func productionExpectedDeniedAccesses() []productionSARAccess {
	return []productionSARAccess{
		{resource: "secrets", verb: "get", namespace: productionEveryNamespace},
		{resource: "secrets", verb: "list", namespace: productionEveryNamespace},
		{resource: "configmaps", verb: "create", namespace: productionEveryNamespace},
		{resource: "configmaps", verb: "update", namespace: productionEveryNamespace},
		{resource: "configmaps", verb: "patch", namespace: productionEveryNamespace},
		{resource: "configmaps", verb: "delete", namespace: productionEveryNamespace},
		{resource: "configmaps", verb: "deletecollection", namespace: productionEveryNamespace},
		{resource: "pods", subresource: "exec", verb: "create", namespace: productionEveryNamespace},
		{resource: "pods", subresource: "attach", verb: "create", namespace: productionEveryNamespace},
		{resource: "pods", subresource: "portforward", verb: "create", namespace: productionEveryNamespace},
		{resource: "serviceaccounts", subresource: "token", verb: "create", namespace: productionEveryNamespace},
		{resource: "namespaces", verb: "delete"},
		{group: "apps", resource: "deployments", verb: "create", namespace: productionEveryNamespace},
		{group: "apps", resource: "deployments", verb: "update", namespace: productionEveryNamespace},
		{group: "apps", resource: "deployments", verb: "patch", namespace: productionEveryNamespace},
		{group: "apps", resource: "deployments", verb: "delete", namespace: productionEveryNamespace},
		{group: "rbac.authorization.k8s.io", resource: "roles", verb: "create", namespace: productionEveryNamespace},
		{group: "rbac.authorization.k8s.io", resource: "roles", verb: "bind", namespace: productionEveryNamespace},
		{group: "rbac.authorization.k8s.io", resource: "roles", verb: "escalate", namespace: productionEveryNamespace},
		{group: "rbac.authorization.k8s.io", resource: "clusterrolebindings", verb: "create"},
		{group: "", resource: "users", verb: "impersonate"},
		{group: "", resource: "groups", verb: "impersonate"},
		{group: "", resource: "serviceaccounts", verb: "impersonate"},
	}
}

func productionAssertSelfSAR(t *testing.T, ctx context.Context, client kubernetes.Interface, access productionSARAccess, expected bool) {
	t.Helper()
	review, err := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{
		Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authorizationv1.ResourceAttributes{
			Group: access.group, Resource: access.resource, Subresource: access.subresource,
			Verb: access.verb, Namespace: access.namespace,
		}},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("self subject access review for %s %s: %v", access.verb, access.resource, errorsWithoutSensitiveContext(err.Error()))
	}
	if review.Status.Allowed != expected {
		t.Fatalf("unexpected SAR result for %s %s/%s: allowed=%t expected=%t", access.verb, access.resource, access.subresource, review.Status.Allowed, expected)
	}
}

func productionAssertSelfRulesReadOnly(t *testing.T, ctx context.Context, client kubernetes.Interface, namespace string) {
	t.Helper()
	review, err := client.AuthorizationV1().SelfSubjectRulesReviews().Create(ctx, &authorizationv1.SelfSubjectRulesReview{
		Spec: authorizationv1.SelfSubjectRulesReviewSpec{Namespace: namespace},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("self subject rules review: %v", errorsWithoutSensitiveContext(err.Error()))
	}
	if review.Status.Incomplete || strings.TrimSpace(review.Status.EvaluationError) != "" {
		t.Fatalf("self subject rules review is incomplete for namespace %q", namespace)
	}
	for _, rule := range review.Status.ResourceRules {
		for _, verb := range rule.Verbs {
			if verb == "get" || verb == "list" || verb == "watch" {
				continue
			}
			if verb == "create" && productionIsExactSelfReviewRule(rule.APIGroups, rule.Resources) {
				continue
			}
			t.Fatalf("executor has non-read Kubernetes rule in namespace %q: verb=%q apiGroups=%v resources=%v", namespace, verb, rule.APIGroups, rule.Resources)
		}
	}
	for _, rule := range review.Status.NonResourceRules {
		for _, verb := range rule.Verbs {
			if verb != "get" {
				t.Fatalf("executor has non-read non-resource rule in namespace %q: verb=%q urls=%v", namespace, verb, rule.NonResourceURLs)
			}
		}
	}
}

func productionIsExactSelfReviewRule(groups, resources []string) bool {
	if len(groups) != 1 || len(resources) == 0 {
		return false
	}
	allowed := map[string]map[string]struct{}{
		"authorization.k8s.io": {
			"selfsubjectaccessreviews": {},
			"selfsubjectrulesreviews":  {},
		},
		"authentication.k8s.io": {
			"selfsubjectreviews": {},
		},
	}
	allowedResources, ok := allowed[groups[0]]
	if !ok {
		return false
	}
	for _, resource := range resources {
		if _, ok := allowedResources[resource]; !ok {
			return false
		}
	}
	return true
}

func productionReadOnlyEnv(t *testing.T, key string) string {
	t.Helper()
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		t.Fatalf("%s is required", key)
	}
	return value
}

func productionReadOnlyPositiveID(t *testing.T, key string) uint64 {
	t.Helper()
	value := productionReadOnlyEnv(t, key)
	id, err := strconv.ParseUint(value, 10, 64)
	if err != nil || id == 0 {
		t.Fatalf("%s must be a positive integer", key)
	}
	return id
}

func productionReadOnlyURL(t *testing.T, key string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(productionReadOnlyEnv(t, key))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		t.Fatalf("%s must be an http(s) origin without credentials, path, query or fragment", key)
	}
	if parsed.Scheme == "http" && !strings.EqualFold(strings.TrimSpace(os.Getenv("OPSHUB_PRODUCTION_VIEWER_ALLOW_PLAINTEXT_HTTP")), "true") {
		t.Fatal("plaintext HTTP is refused for the viewer token; set OPSHUB_PRODUCTION_VIEWER_ALLOW_PLAINTEXT_HTTP=true only after accepting the network exposure")
	}
	parsed.Path = ""
	return parsed
}

func productionReadOnlyGET(t *testing.T, client *http.Client, baseURL *url.URL, path string) map[string]any {
	t.Helper()
	reference, err := url.Parse(path)
	if err != nil || !strings.HasPrefix(reference.Path, "/") || reference.IsAbs() || reference.Host != "" {
		t.Fatalf("invalid readonly probe path %q", path)
	}
	target := baseURL.ResolveReference(reference)
	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, target.String(), nil)
	if err != nil {
		t.Fatalf("build GET %s: %v", reference.Path, err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("GET %s: %v", reference.Path, errorsWithoutSensitiveContext(err.Error()))
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
		t.Fatalf("GET %s returned HTTP %d", reference.Path, response.StatusCode)
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 4<<20))
	decoder.UseNumber()
	var payload map[string]any
	if err := decoder.Decode(&payload); err != nil {
		t.Fatalf("decode GET %s response: %v", reference.Path, errorsWithoutSensitiveContext(err.Error()))
	}
	if code, ok := payload["code"].(json.Number); !ok || code.String() != "0" {
		t.Fatalf("GET %s returned a non-success application code", reference.Path)
	}
	return payload
}

func productionResponseData(t *testing.T, response map[string]any) map[string]any {
	t.Helper()
	data, ok := response["data"].(map[string]any)
	if !ok {
		t.Fatal("response data is not an object")
	}
	return data
}

func productionProfileRoles(t *testing.T, response map[string]any) map[string]struct{} {
	t.Helper()
	data := productionResponseData(t, response)
	rawRoles, ok := data["roles"].([]any)
	if !ok {
		t.Fatal("profile roles are missing")
	}
	roles := make(map[string]struct{}, len(rawRoles))
	for _, rawRole := range rawRoles {
		role, ok := rawRole.(map[string]any)
		if !ok {
			t.Fatal("profile contains an invalid role entry")
		}
		code, _ := role["code"].(string)
		code = strings.ToLower(strings.TrimSpace(code))
		if code != "" {
			roles[code] = struct{}{}
		}
	}
	return roles
}

func responseContainsClusterID(t *testing.T, response map[string]any, expected uint64) bool {
	t.Helper()
	items, ok := response["data"].([]any)
	if !ok {
		t.Fatal("cluster response data is not an array")
	}
	for _, rawItem := range items {
		item, ok := rawItem.(map[string]any)
		if !ok {
			continue
		}
		id, ok := item["id"].(json.Number)
		if ok && id.String() == strconv.FormatUint(expected, 10) {
			return true
		}
	}
	return false
}

func requiredBoolField(value map[string]any, key string) (bool, bool) {
	result, ok := value[key].(bool)
	return result, ok
}

func validateProductionReadOnlyAuthInfo(info *clientcmdapi.AuthInfo) error {
	if info == nil {
		return errorsWithoutSensitiveContext("readonly executor auth info is missing")
	}
	tokenSources := 0
	if strings.TrimSpace(info.Token) != "" {
		tokenSources++
	}
	if strings.TrimSpace(info.TokenFile) != "" {
		tokenSources++
	}
	if tokenSources != 1 {
		return errorsWithoutSensitiveContext("readonly executor requires exactly one direct bearer-token source")
	}
	if info.Username != "" || info.Password != "" || info.ClientCertificate != "" || len(info.ClientCertificateData) != 0 || info.ClientKey != "" || len(info.ClientKeyData) != 0 || info.AuthProvider != nil || info.Exec != nil || info.Impersonate != "" || len(info.ImpersonateGroups) != 0 || len(info.ImpersonateUserExtra) != 0 {
		return errorsWithoutSensitiveContext("readonly executor must not use password, client certificate, exec/auth-provider or impersonation credentials")
	}
	return nil
}

type sensitiveContextError string

func (err sensitiveContextError) Error() string { return string(err) }

func errorsWithoutSensitiveContext(message string) error {
	lower := strings.ToLower(message)
	for _, marker := range []string{"bearer ", "token=", "authorization:", "client-key-data", "password="} {
		if strings.Contains(lower, marker) {
			return sensitiveContextError("readonly identity probe failed; sensitive error context was redacted")
		}
	}
	return sensitiveContextError(message)
}

func sortedStringKeys(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	slices.Sort(result)
	return result
}
