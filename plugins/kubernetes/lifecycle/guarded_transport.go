package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
)

const defaultKubernetesMutationRoundTripTimeout = 30 * time.Second

type KubernetesMutationRequest struct {
	ClusterUID                string
	CredentialIdentity        string
	ExecutorCredentialVersion string
	Method                    string
	Path                      string
}

type KubernetesMutationTransportGuard interface {
	CheckKubernetesMutation(ctx context.Context, request KubernetesMutationRequest) error
}

type ExecutorRESTClientResolver interface {
	Resolve(ctx context.Context, clusterUID, credentialIdentity, executorCredentialVersion string) (genericclioptions.RESTClientGetter, string, error)
}

// GuardedHelmConfigurationFactory is the only production factory that may set
// MutationsGuarded=true. Its REST client wrapper checks every mutating HTTP
// request, including late retries performed inside Helm or client-go.
type GuardedHelmConfigurationFactory struct {
	Resolver           ExecutorRESTClientResolver
	Guard              KubernetesMutationTransportGuard
	IsolatedKindTarget *operation.IsolatedKindTargetGate
	Log                func(string, ...interface{})
}

func (factory GuardedHelmConfigurationFactory) ForExecutor(
	ctx context.Context,
	clusterUID, credentialIdentity, executorCredentialVersion, namespace string,
) (*action.Configuration, HelmConfigurationEvidence, error) {
	if factory.Resolver == nil || factory.Guard == nil {
		return nil, HelmConfigurationEvidence{}, errors.New("guarded helm configuration dependencies are incomplete")
	}
	return factory.forExecutor(ctx, clusterUID, credentialIdentity, executorCredentialVersion, namespace, func(request *http.Request) error {
		return factory.Guard.CheckKubernetesMutation(request.Context(), KubernetesMutationRequest{
			ClusterUID: clusterUID, CredentialIdentity: credentialIdentity, ExecutorCredentialVersion: executorCredentialVersion,
			Method: request.Method, Path: request.URL.EscapedPath(),
		})
	})
}

func (factory GuardedHelmConfigurationFactory) ForExecutorWithMutationGuard(
	ctx context.Context,
	clusterUID, credentialIdentity, executorCredentialVersion, namespace string,
	guard ExecutionGuard,
	check ExecutionCheck,
) (*action.Configuration, HelmConfigurationEvidence, error) {
	if factory.Resolver == nil || guard == nil || check.Phase != PhaseBeforeHelmTransportMutation ||
		check.ClusterUID != clusterUID || check.ExecutorCredentialVersion != executorCredentialVersion ||
		check.InstallationUID == "" || check.OperationUID == "" || check.OwnershipEpoch <= 0 || check.ApprovedManifestDigest == "" ||
		check.mutationPolicy == nil {
		return nil, HelmConfigurationEvidence{}, errors.New("operation-scoped helm mutation guard is incomplete")
	}
	return factory.forExecutorWithPolicy(ctx, clusterUID, credentialIdentity, executorCredentialVersion, namespace, check.mutationPolicy, func(request *http.Request) error {
		return guard.Check(request.Context(), check)
	})
}

func (factory GuardedHelmConfigurationFactory) ForExecutorReadOnly(
	ctx context.Context,
	clusterUID, credentialIdentity, executorCredentialVersion, namespace string,
) (*action.Configuration, HelmConfigurationEvidence, error) {
	if factory.Resolver == nil {
		return nil, HelmConfigurationEvidence{}, errors.New("read-only helm configuration dependencies are incomplete")
	}
	return factory.forExecutor(ctx, clusterUID, credentialIdentity, executorCredentialVersion, namespace, func(*http.Request) error {
		return errors.New("recovery Helm client is read-only")
	})
}

func (factory GuardedHelmConfigurationFactory) forExecutor(
	ctx context.Context,
	clusterUID, credentialIdentity, executorCredentialVersion, namespace string,
	mutationGuard func(*http.Request) error,
) (*action.Configuration, HelmConfigurationEvidence, error) {
	return factory.forExecutorWithPolicy(ctx, clusterUID, credentialIdentity, executorCredentialVersion, namespace, nil, mutationGuard)
}

func (factory GuardedHelmConfigurationFactory) forExecutorWithPolicy(
	ctx context.Context,
	clusterUID, credentialIdentity, executorCredentialVersion, namespace string,
	policy *helmMutationTransportPolicy,
	mutationGuard func(*http.Request) error,
) (*action.Configuration, HelmConfigurationEvidence, error) {
	if factory.Resolver == nil || mutationGuard == nil {
		return nil, HelmConfigurationEvidence{}, errors.New("guarded helm configuration dependencies are incomplete")
	}
	getter, resolvedVersion, err := factory.Resolver.Resolve(ctx, clusterUID, credentialIdentity, executorCredentialVersion)
	if err != nil {
		return nil, HelmConfigurationEvidence{}, err
	}
	if getter == nil || resolvedVersion == "" || resolvedVersion != executorCredentialVersion {
		return nil, HelmConfigurationEvidence{}, errors.New("executor credential version changed while building helm client")
	}
	guarded := &guardedRESTClientGetter{
		base: getter, namespace: namespace, clusterUID: clusterUID,
		credentialIdentity: credentialIdentity, credentialVersion: resolvedVersion,
		isolatedKindTarget: factory.IsolatedKindTarget,
		guard:              mutationGuard,
		mutationPolicy:     policy,
	}
	configuration := &action.Configuration{}
	logger := factory.Log
	if logger == nil {
		logger = func(string, ...interface{}) {}
	}
	if err := configuration.Init(guarded, namespace, "secret", logger); err != nil {
		return nil, HelmConfigurationEvidence{}, fmt.Errorf("initialize guarded helm configuration: %w", err)
	}
	if configuration.Releases == nil || configuration.Releases.Driver == nil {
		return nil, HelmConfigurationEvidence{}, errors.New("guarded helm storage driver is incomplete")
	}
	configuration.Releases.Driver = &systemLabelFilteringHelmDriver{next: configuration.Releases.Driver}
	return configuration, HelmConfigurationEvidence{
		MutationsGuarded: true, ClusterUID: clusterUID, ExecutorCredentialVersion: resolvedVersion,
	}, nil
}

// Helm v3.19.5's Secrets.Query/List return storage system labels on the
// decoded Release even though Secrets.Get removes them. Upgrade then copies
// those labels into the next Secret, widening the wire envelope over time.
// Normalize every read/write boundary and reject custom labels (the managed
// product does not expose Helm release labels) so storage requests remain a
// deterministic closed set.
type systemLabelFilteringHelmDriver struct {
	next driver.Driver
}

func (storage *systemLabelFilteringHelmDriver) Name() string {
	if storage == nil || storage.next == nil {
		return ""
	}
	return storage.next.Name()
}

func (storage *systemLabelFilteringHelmDriver) Get(key string) (*release.Release, error) {
	if storage == nil || storage.next == nil {
		return nil, errHelmMutationTransportDenied
	}
	record, err := storage.next.Get(key)
	if err != nil || normalizeManagedHelmReleaseLabels(record) != nil {
		return nil, coalesceHelmStorageError(err)
	}
	return record, nil
}

func (storage *systemLabelFilteringHelmDriver) List(filter func(*release.Release) bool) ([]*release.Release, error) {
	if storage == nil || storage.next == nil || filter == nil {
		return nil, errHelmMutationTransportDenied
	}
	var normalizationErr error
	var mu sync.Mutex
	records, err := storage.next.List(func(record *release.Release) bool {
		if normalizeManagedHelmReleaseLabels(record) != nil {
			mu.Lock()
			normalizationErr = errHelmMutationTransportDenied
			mu.Unlock()
			return false
		}
		return filter(record)
	})
	mu.Lock()
	defer mu.Unlock()
	if err != nil || normalizationErr != nil {
		return nil, coalesceHelmStorageError(err)
	}
	return records, nil
}

func (storage *systemLabelFilteringHelmDriver) Query(labels map[string]string) ([]*release.Release, error) {
	if storage == nil || storage.next == nil {
		return nil, errHelmMutationTransportDenied
	}
	records, err := storage.next.Query(labels)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		if normalizeManagedHelmReleaseLabels(record) != nil {
			return nil, errHelmMutationTransportDenied
		}
	}
	return records, nil
}

func (storage *systemLabelFilteringHelmDriver) Create(key string, record *release.Release) error {
	if storage == nil || storage.next == nil || normalizeManagedHelmReleaseLabels(record) != nil {
		return errHelmMutationTransportDenied
	}
	return storage.next.Create(key, record)
}

func (storage *systemLabelFilteringHelmDriver) Update(key string, record *release.Release) error {
	if storage == nil || storage.next == nil || normalizeManagedHelmReleaseLabels(record) != nil {
		return errHelmMutationTransportDenied
	}
	return storage.next.Update(key, record)
}

func (storage *systemLabelFilteringHelmDriver) Delete(key string) (*release.Release, error) {
	if storage == nil || storage.next == nil {
		return nil, errHelmMutationTransportDenied
	}
	return storage.next.Delete(key)
}

func normalizeManagedHelmReleaseLabels(record *release.Release) error {
	if record == nil {
		return errHelmMutationTransportDenied
	}
	for key := range record.Labels {
		switch key {
		case "name", "owner", "status", "version", "createdAt", "modifiedAt":
		default:
			return errHelmMutationTransportDenied
		}
	}
	record.Labels = nil
	return nil
}

func coalesceHelmStorageError(err error) error {
	if err != nil {
		return err
	}
	return errHelmMutationTransportDenied
}

func (factory GuardedHelmConfigurationFactory) VerifyIsolatedKindTargetBinding(target *operation.IsolatedKindTargetGate) error {
	if target == nil || factory.IsolatedKindTarget == nil || factory.IsolatedKindTarget != target || factory.Resolver == nil {
		return operation.ErrIsolatedKindTargetNotTrusted
	}
	return nil
}

// VerifyOperationScopedMutationGuardBinding is consumed by the isolated
// runtime. It rejects a RegistryFactory-supplied static guard: only the guard
// passed from the active Worker claim may authorize transport mutations.
func (factory GuardedHelmConfigurationFactory) VerifyOperationScopedMutationGuardBinding(target *operation.IsolatedKindTargetGate) error {
	if err := factory.VerifyIsolatedKindTargetBinding(target); err != nil || factory.Guard != nil {
		return operation.ErrIsolatedKindTargetNotTrusted
	}
	return nil
}

type guardedRESTClientGetter struct {
	base               genericclioptions.RESTClientGetter
	namespace          string
	guard              func(*http.Request) error
	clusterUID         string
	credentialIdentity string
	credentialVersion  string
	isolatedKindTarget *operation.IsolatedKindTargetGate
	mutationPolicy     *helmMutationTransportPolicy
}

func (getter *guardedRESTClientGetter) ToRESTConfig() (*rest.Config, error) {
	if getter == nil || getter.base == nil || getter.guard == nil {
		return nil, errors.New("guarded REST client getter is incomplete")
	}
	configuration, err := getter.base.ToRESTConfig()
	if err != nil {
		return nil, err
	}
	configuration = rest.CopyConfig(configuration)
	requestTimeout := queryNeutralRequestTimeout(configuration.Timeout)
	// Exact body identity/CAS enforcement requires a deterministic, inspectable
	// wire envelope. client-go otherwise prefers protobuf for core resources
	// (including Helm storage Secrets), which cannot be matched to the signed
	// plan by the generic HTTP boundary.
	configuration.ContentType = "application/json"
	configuration.AcceptContentTypes = "application/json"
	// client-go serializes rest.Config.Timeout into the request URL. Keep the
	// signed mutation query closed and rely on the operation context deadline.
	configuration.Timeout = 0
	var verifyTarget func(*http.Request) error
	if getter.isolatedKindTarget != nil {
		identity, kubeconfigDigest, err := restGetterIdentity(getter.base)
		if err != nil || identity != getter.credentialIdentity {
			return nil, operation.ErrIsolatedKindTargetNotTrusted
		}
		if err := getter.isolatedKindTarget.VerifyExecutorRESTTarget(
			context.Background(), getter.clusterUID, identity, getter.credentialVersion, kubeconfigDigest, configuration,
		); err != nil {
			return nil, err
		}
		configuration.Proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
		actualConfiguration := rest.CopyConfig(configuration)
		verifyTarget = func(request *http.Request) error {
			if err := getter.isolatedKindTarget.VerifyExecutorRESTTarget(
				request.Context(), getter.clusterUID, identity, getter.credentialVersion, kubeconfigDigest, actualConfiguration,
			); err != nil {
				return err
			}
			return getter.isolatedKindTarget.VerifyKubernetesMutationRequest(request)
		}
	}
	configuration.Wrap(func(next http.RoundTripper) http.RoundTripper {
		guarded := guardedRoundTripper{
			next: next, guard: getter.guard, verifyTarget: verifyTarget, policy: getter.mutationPolicy,
		}
		return queryNeutralTimeoutRoundTripper{next: guarded, timeout: requestTimeout}
	})
	return configuration, nil
}

func queryNeutralRequestTimeout(configured time.Duration) time.Duration {
	if configured <= 0 || configured > defaultKubernetesMutationRoundTripTimeout {
		return defaultKubernetesMutationRoundTripTimeout
	}
	return configured
}

// queryNeutralTimeoutRoundTripper supplies a real request deadline without
// asking client-go to serialize rest.Config.Timeout as an ambient `timeout`
// query parameter. The cancel function remains live until the response body is
// consumed or closed, matching net/http's request-context lifetime.
type queryNeutralTimeoutRoundTripper struct {
	next    http.RoundTripper
	timeout time.Duration
}

func (transport queryNeutralTimeoutRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	if transport.next == nil || request == nil || transport.timeout <= 0 {
		return nil, errors.New("bounded Kubernetes transport is incomplete")
	}
	ctx, cancel := context.WithTimeout(request.Context(), transport.timeout)
	response, err := transport.next.RoundTrip(request.Clone(ctx))
	if err != nil || response == nil {
		cancel()
		return response, err
	}
	if response.Body == nil {
		cancel()
		return response, nil
	}
	response.Body = &cancelOnCloseResponseBody{ReadCloser: response.Body, cancel: cancel}
	return response, nil
}

type cancelOnCloseResponseBody struct {
	io.ReadCloser
	cancel context.CancelFunc
	once   sync.Once
}

func (body *cancelOnCloseResponseBody) Read(buffer []byte) (int, error) {
	if body == nil || body.ReadCloser == nil {
		return 0, io.EOF
	}
	read, err := body.ReadCloser.Read(buffer)
	if err == io.EOF {
		body.cancelOnce()
	}
	return read, err
}

func (body *cancelOnCloseResponseBody) Close() error {
	if body == nil {
		return nil
	}
	var err error
	if body.ReadCloser != nil {
		err = body.ReadCloser.Close()
	}
	body.cancelOnce()
	return err
}

func (body *cancelOnCloseResponseBody) cancelOnce() {
	if body == nil {
		return
	}
	body.once.Do(func() {
		if body.cancel != nil {
			body.cancel()
		}
	})
}

func (getter *guardedRESTClientGetter) ToDiscoveryClient() (discovery.CachedDiscoveryInterface, error) {
	configuration, err := getter.ToRESTConfig()
	if err != nil {
		return nil, err
	}
	client, err := discovery.NewDiscoveryClientForConfig(configuration)
	if err != nil {
		return nil, err
	}
	return memory.NewMemCacheClient(client), nil
}

func (getter *guardedRESTClientGetter) ToRESTMapper() (meta.RESTMapper, error) {
	client, err := getter.ToDiscoveryClient()
	if err != nil {
		return nil, err
	}
	deferred := restmapper.NewDeferredDiscoveryRESTMapper(client)
	return restmapper.NewShortcutExpander(deferred, client, func(string) {}), nil
}

func (getter *guardedRESTClientGetter) ToRawKubeConfigLoader() clientcmd.ClientConfig {
	if getter == nil || getter.base == nil {
		return nil
	}
	base := getter.base.ToRawKubeConfigLoader()
	if base == nil {
		return nil
	}
	return namespacedClientConfig{base: base, namespace: getter.namespace}
}

// Helm's kube client asks the RESTClientGetter for its namespace separately
// from action.Configuration.Init. Pinning it here prevents a manifest without
// metadata.namespace from silently falling back to the kubeconfig's current
// namespace (often "default").
type namespacedClientConfig struct {
	base      clientcmd.ClientConfig
	namespace string
}

func (config namespacedClientConfig) RawConfig() (clientcmdapi.Config, error) {
	return config.base.RawConfig()
}

func (config namespacedClientConfig) ClientConfig() (*rest.Config, error) {
	return config.base.ClientConfig()
}

func (config namespacedClientConfig) ConfigAccess() clientcmd.ConfigAccess {
	return config.base.ConfigAccess()
}

func (config namespacedClientConfig) Namespace() (string, bool, error) {
	if strings.TrimSpace(config.namespace) == "" {
		return "", false, errors.New("helm target namespace is empty")
	}
	return config.namespace, true, nil
}

type guardedRoundTripper struct {
	next         http.RoundTripper
	guard        func(*http.Request) error
	verifyTarget func(*http.Request) error
	policy       *helmMutationTransportPolicy
}

func (transport guardedRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	if request == nil || transport.next == nil || transport.guard == nil {
		return nil, errors.New("guarded Kubernetes transport is incomplete")
	}
	if isKubernetesMutationMethod(request.Method) {
		if transport.verifyTarget != nil {
			if err := transport.verifyTarget(request); err != nil {
				return nil, fmt.Errorf("sealed Kubernetes target rejected %s %s: %w", request.Method, request.URL.EscapedPath(), err)
			}
		}
		if err := transport.guard(request); err != nil {
			return nil, fmt.Errorf("kubernetes mutation transport guard rejected %s %s: %w", request.Method, request.URL.EscapedPath(), err)
		}
		if transport.policy == nil {
			return nil, errHelmMutationTransportDenied
		}
		mutation, err := transport.policy.authorize(request)
		if err != nil {
			return nil, err
		}
		defer zeroBytes(mutation.body)
		response, roundTripErr := transport.next.RoundTrip(request)
		return transport.policy.complete(mutation, response, roundTripErr)
	}
	return transport.next.RoundTrip(request)
}

func restGetterIdentity(getter genericclioptions.RESTClientGetter) (string, string, error) {
	if getter == nil || getter.ToRawKubeConfigLoader() == nil {
		return "", "", operation.ErrIsolatedKindTargetNotTrusted
	}
	raw, err := getter.ToRawKubeConfigLoader().RawConfig()
	if err != nil || raw.CurrentContext == "" || raw.Contexts[raw.CurrentContext] == nil {
		return "", "", operation.ErrIsolatedKindTargetNotTrusted
	}
	content, err := clientcmd.Write(raw)
	if err != nil {
		return "", "", operation.ErrIsolatedKindTargetNotTrusted
	}
	identity := raw.Contexts[raw.CurrentContext].AuthInfo
	digest := operation.IsolatedKindTargetKubeconfigSHA256(content)
	if identity == "" || digest == "" {
		return "", "", operation.ErrIsolatedKindTargetNotTrusted
	}
	return identity, digest, nil
}

func isKubernetesMutationMethod(method string) bool {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	default:
		return true
	}
}

var _ HelmConfigurationFactory = GuardedHelmConfigurationFactory{}
var _ OperationScopedHelmConfigurationFactory = GuardedHelmConfigurationFactory{}
var _ ReadOnlyHelmConfigurationFactory = GuardedHelmConfigurationFactory{}
var _ genericclioptions.RESTClientGetter = (*guardedRESTClientGetter)(nil)
