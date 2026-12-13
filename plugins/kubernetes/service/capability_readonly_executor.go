// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	kubeaggregator "k8s.io/kube-aggregator/pkg/client/clientset_generated/clientset"
	metricsv "k8s.io/metrics/pkg/client/clientset/versioned"
)

const (
	CapabilityReadOnlyExecutorConfigPathEnv = "OPSHUB_CAPABILITY_READONLY_EXECUTOR_CONFIG"
	capabilityReadOnlyExecutorSchemaVersion = "capability-readonly-executors/v1"
)

var (
	ErrCapabilityReadOnlyExecutorUnavailable   = errors.New("capability readonly executor is unavailable")
	ErrCapabilityReadOnlyExecutorNotConfigured = fmt.Errorf("%w: cluster is not configured", ErrCapabilityReadOnlyExecutorUnavailable)
	ErrCapabilityReadOnlyExecutorConfigInvalid = fmt.Errorf("%w: registry or credential configuration is invalid", ErrCapabilityReadOnlyExecutorUnavailable)
	ErrLokiReadOnlyServiceNotAllowed           = fmt.Errorf("%w: Loki Service or request is not allowlisted", ErrCapabilityReadOnlyExecutorUnavailable)
)

var (
	capabilityReadOnlyIdentityPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,255}$`)
	capabilityCredentialVersionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,159}$`)
)

// CapabilityReadOnlyExecutor contains only clients bound to a pre-provisioned,
// immutable observer credential. It deliberately exposes neither REST config
// nor credential material to the server package.
type CapabilityReadOnlyExecutor struct {
	ClusterUID      string
	Executor        capability.ExecutorIdentity
	Kubernetes      *kubernetes.Clientset
	APIRegistration *kubeaggregator.Clientset
	Metrics         *metricsv.Clientset
	Dynamic         dynamic.Interface
	lokiServices    []LokiReadOnlyService
	tempoServices   []TempoReadOnlyService
}

// LokiReadOnlyServices exposes only authorized targets, never credentials.
// The copy keeps the startup registry immutable.
func (executor CapabilityReadOnlyExecutor) LokiReadOnlyServices() []LokiReadOnlyService {
	return append([]LokiReadOnlyService(nil), executor.lokiServices...)
}

// CapabilityReadOnlyExecutorResolver is the only Kubernetes-client boundary
// allowed by capability-v2 catalog observations. Implementations must not mint
// credentials, use an actor credential, or fall back to a cluster admin client.
type CapabilityReadOnlyExecutorResolver interface {
	ResolveCapabilityReadOnlyExecutor(context.Context, uint64) (CapabilityReadOnlyExecutor, error)
}

type configuredCapabilityReadOnlyExecutorResolver struct {
	executors map[uint64]CapabilityReadOnlyExecutor
	loadErr   error
}

type capabilityReadOnlyExecutorFile struct {
	SchemaVersion string                                `json:"schemaVersion"`
	Executors     []capabilityReadOnlyExecutorFileEntry `json:"executors"`
}

type capabilityReadOnlyExecutorFileEntry struct {
	ClusterID         uint64                 `json:"clusterId"`
	ClusterUID        string                 `json:"clusterUid"`
	ExecutorRef       string                 `json:"executorRef"`
	CredentialVersion string                 `json:"credentialVersion"`
	KubeconfigPath    string                 `json:"kubeconfigPath"`
	Context           string                 `json:"context"`
	APIServer         string                 `json:"apiServer"`
	CASHA256          string                 `json:"caSha256"`
	LokiServices      []LokiReadOnlyService  `json:"lokiServices,omitempty"`
	TempoServices     []TempoReadOnlyService `json:"tempoServices,omitempty"`
}

// NewConfiguredCapabilityReadOnlyExecutorResolver loads an explicit observer
// registry once. An empty path is a valid fail-closed production state.
func NewConfiguredCapabilityReadOnlyExecutorResolver(path string) CapabilityReadOnlyExecutorResolver {
	path = strings.TrimSpace(path)
	if path == "" {
		return &configuredCapabilityReadOnlyExecutorResolver{loadErr: ErrCapabilityReadOnlyExecutorNotConfigured}
	}
	executors, err := loadCapabilityReadOnlyExecutors(path)
	return &configuredCapabilityReadOnlyExecutorResolver{executors: executors, loadErr: err}
}

func NewEnvironmentCapabilityReadOnlyExecutorResolver() CapabilityReadOnlyExecutorResolver {
	return NewConfiguredCapabilityReadOnlyExecutorResolver(os.Getenv(CapabilityReadOnlyExecutorConfigPathEnv))
}

func (resolver *configuredCapabilityReadOnlyExecutorResolver) ResolveCapabilityReadOnlyExecutor(ctx context.Context, clusterID uint64) (CapabilityReadOnlyExecutor, error) {
	if err := ctx.Err(); err != nil {
		return CapabilityReadOnlyExecutor{}, err
	}
	if resolver == nil || errors.Is(resolver.loadErr, ErrCapabilityReadOnlyExecutorNotConfigured) {
		return CapabilityReadOnlyExecutor{}, fmt.Errorf("clusterId=%d: %w", clusterID, ErrCapabilityReadOnlyExecutorNotConfigured)
	}
	if resolver.loadErr != nil || clusterID == 0 {
		return CapabilityReadOnlyExecutor{}, ErrCapabilityReadOnlyExecutorConfigInvalid
	}
	executor, ok := resolver.executors[clusterID]
	if !ok {
		return CapabilityReadOnlyExecutor{}, fmt.Errorf("clusterId=%d: %w", clusterID, ErrCapabilityReadOnlyExecutorNotConfigured)
	}
	return executor, nil
}

func loadCapabilityReadOnlyExecutors(path string) (map[uint64]CapabilityReadOnlyExecutor, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("%w: registry path must be absolute", ErrCapabilityReadOnlyExecutorUnavailable)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w: read registry", ErrCapabilityReadOnlyExecutorUnavailable)
	}
	var registry capabilityReadOnlyExecutorFile
	decoder := json.NewDecoder(strings.NewReader(string(content)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&registry); err != nil {
		return nil, fmt.Errorf("%w: decode registry", ErrCapabilityReadOnlyExecutorUnavailable)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: registry contains trailing data", ErrCapabilityReadOnlyExecutorUnavailable)
	}
	if registry.SchemaVersion != capabilityReadOnlyExecutorSchemaVersion || len(registry.Executors) == 0 {
		return nil, fmt.Errorf("%w: invalid registry schema", ErrCapabilityReadOnlyExecutorUnavailable)
	}
	executors := make(map[uint64]CapabilityReadOnlyExecutor, len(registry.Executors))
	for index, entry := range registry.Executors {
		if _, exists := executors[entry.ClusterID]; exists {
			return nil, fmt.Errorf("%w: duplicate cluster id", ErrCapabilityReadOnlyExecutorUnavailable)
		}
		executor, err := buildCapabilityReadOnlyExecutor(entry)
		if err != nil {
			return nil, fmt.Errorf("executor entry %d: %w", index, err)
		}
		executors[entry.ClusterID] = executor
	}
	return executors, nil
}

func buildCapabilityReadOnlyExecutor(entry capabilityReadOnlyExecutorFileEntry) (CapabilityReadOnlyExecutor, error) {
	entry.ClusterUID = strings.TrimSpace(entry.ClusterUID)
	entry.ExecutorRef = strings.TrimSpace(entry.ExecutorRef)
	entry.CredentialVersion = strings.TrimSpace(entry.CredentialVersion)
	entry.KubeconfigPath = strings.TrimSpace(entry.KubeconfigPath)
	entry.Context = strings.TrimSpace(entry.Context)
	entry.APIServer = strings.TrimSpace(entry.APIServer)
	entry.CASHA256 = strings.ToLower(strings.TrimSpace(entry.CASHA256))
	if entry.ClusterID == 0 || !capabilityReadOnlyIdentityPattern.MatchString(entry.ClusterUID) ||
		!capabilityReadOnlyIdentityPattern.MatchString(entry.ExecutorRef) || !capabilityCredentialVersionPattern.MatchString(entry.CredentialVersion) ||
		entry.Context == "" || !filepath.IsAbs(entry.KubeconfigPath) || entry.APIServer == "" || len(entry.CASHA256) != sha256.Size*2 {
		return CapabilityReadOnlyExecutor{}, ErrCapabilityReadOnlyExecutorUnavailable
	}
	parsedServer, err := url.Parse(entry.APIServer)
	if err != nil || parsedServer.Scheme != "https" || parsedServer.Host == "" || parsedServer.User != nil ||
		(parsedServer.Path != "" && parsedServer.Path != "/") || parsedServer.RawQuery != "" || parsedServer.Fragment != "" {
		return CapabilityReadOnlyExecutor{}, ErrCapabilityReadOnlyExecutorUnavailable
	}
	fileInfo, err := os.Stat(entry.KubeconfigPath)
	if err != nil || !fileInfo.Mode().IsRegular() || fileInfo.Mode().Perm()&0o077 != 0 {
		return CapabilityReadOnlyExecutor{}, fmt.Errorf("%w: kubeconfig must exist as a private regular file (0600) inside the container", ErrCapabilityReadOnlyExecutorUnavailable)
	}
	raw, err := clientcmd.LoadFromFile(entry.KubeconfigPath)
	if err != nil || raw.CurrentContext != entry.Context {
		return CapabilityReadOnlyExecutor{}, fmt.Errorf("%w: invalid kubeconfig or current context mismatch", ErrCapabilityReadOnlyExecutorUnavailable)
	}
	contextConfig := raw.Contexts[entry.Context]
	if contextConfig == nil || contextConfig.AuthInfo == "" || contextConfig.Cluster == "" {
		return CapabilityReadOnlyExecutor{}, ErrCapabilityReadOnlyExecutorUnavailable
	}
	authInfo := raw.AuthInfos[contextConfig.AuthInfo]
	if !validCapabilityReadOnlyAuthInfo(authInfo) {
		return CapabilityReadOnlyExecutor{}, fmt.Errorf("%w: a dedicated direct bearer token is required; certificate, exec and impersonation credentials are not supported", ErrCapabilityReadOnlyExecutorUnavailable)
	}
	cluster := raw.Clusters[contextConfig.Cluster]
	if cluster == nil || cluster.Server != entry.APIServer || cluster.InsecureSkipTLSVerify || cluster.ProxyURL != "" ||
		cluster.CertificateAuthority != "" || len(cluster.CertificateAuthorityData) == 0 {
		return CapabilityReadOnlyExecutor{}, fmt.Errorf("%w: API server or embedded CA configuration does not match the registry", ErrCapabilityReadOnlyExecutorUnavailable)
	}
	caHash := sha256.Sum256(cluster.CertificateAuthorityData)
	if hex.EncodeToString(caHash[:]) != entry.CASHA256 {
		return CapabilityReadOnlyExecutor{}, fmt.Errorf("%w: CA SHA-256 does not match the registry", ErrCapabilityReadOnlyExecutorUnavailable)
	}
	overrides := &clientcmd.ConfigOverrides{CurrentContext: entry.Context}
	restConfig, err := clientcmd.NewNonInteractiveClientConfig(*raw, entry.Context, overrides, nil).ClientConfig()
	if err != nil {
		return CapabilityReadOnlyExecutor{}, ErrCapabilityReadOnlyExecutorUnavailable
	}
	restConfig = rest.CopyConfig(restConfig)
	if !validCapabilityReadOnlyRESTConfig(restConfig) {
		return CapabilityReadOnlyExecutor{}, ErrCapabilityReadOnlyExecutorUnavailable
	}
	for _, service := range entry.LokiServices {
		if !service.valid() {
			return CapabilityReadOnlyExecutor{}, ErrCapabilityReadOnlyExecutorUnavailable
		}
	}
	signalTargets := 0
	for _, service := range entry.TempoServices {
		if service.APMSignals {
			signalTargets++
		}
		if !service.valid() || signalTargets > 1 {
			return CapabilityReadOnlyExecutor{}, ErrCapabilityReadOnlyExecutorUnavailable
		}
	}
	restConfig.UserAgent = "opshub-capability-readonly-observer/" + entry.CredentialVersion
	restConfig.Wrap(func(next http.RoundTripper) http.RoundTripper {
		return capabilityReadOnlyRoundTripper{next: next, scheme: parsedServer.Scheme, host: parsedServer.Host, lokiServices: entry.LokiServices, tempoServices: entry.TempoServices}
	})
	kubernetesClient, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return CapabilityReadOnlyExecutor{}, ErrCapabilityReadOnlyExecutorUnavailable
	}
	apiRegistrationClient, err := kubeaggregator.NewForConfig(restConfig)
	if err != nil {
		return CapabilityReadOnlyExecutor{}, ErrCapabilityReadOnlyExecutorUnavailable
	}
	metricsClient, err := metricsv.NewForConfig(restConfig)
	if err != nil {
		return CapabilityReadOnlyExecutor{}, ErrCapabilityReadOnlyExecutorUnavailable
	}
	dynamicClient, err := dynamic.NewForConfig(restConfig)
	if err != nil {
		return CapabilityReadOnlyExecutor{}, ErrCapabilityReadOnlyExecutorUnavailable
	}
	return CapabilityReadOnlyExecutor{
		ClusterUID: entry.ClusterUID,
		Executor: capability.ExecutorIdentity{
			Ref: entry.ExecutorRef, CredentialVersion: entry.CredentialVersion,
		},
		Kubernetes: kubernetesClient, APIRegistration: apiRegistrationClient, Metrics: metricsClient, Dynamic: dynamicClient,
		lokiServices:  append([]LokiReadOnlyService(nil), entry.LokiServices...),
		tempoServices: append([]TempoReadOnlyService(nil), entry.TempoServices...),
	}, nil
}

func validCapabilityReadOnlyAuthInfo(info *clientcmdapi.AuthInfo) bool {
	return info != nil && validCapabilityBearerToken(info.Token) && info.TokenFile == "" && info.Username == "" && info.Password == "" &&
		info.ClientCertificate == "" && len(info.ClientCertificateData) == 0 && info.ClientKey == "" && len(info.ClientKeyData) == 0 &&
		info.AuthProvider == nil && info.Exec == nil && info.Impersonate == "" && len(info.ImpersonateGroups) == 0 && len(info.ImpersonateUserExtra) == 0
}

func validCapabilityReadOnlyRESTConfig(config *rest.Config) bool {
	return config != nil && validCapabilityBearerToken(config.BearerToken) && config.BearerTokenFile == "" && config.Username == "" && config.Password == "" &&
		config.CertFile == "" && len(config.CertData) == 0 && config.KeyFile == "" && len(config.KeyData) == 0 && config.ExecProvider == nil && config.AuthProvider == nil &&
		config.Impersonate.UserName == "" && len(config.Impersonate.Groups) == 0 && len(config.Impersonate.Extra) == 0
}

func validCapabilityBearerToken(token string) bool {
	return token != "" && token == strings.TrimSpace(token) && !strings.ContainsAny(token, "\r\n") && len(token) <= 16*1024
}

type capabilityReadOnlyRoundTripper struct {
	lokiServices  []LokiReadOnlyService
	tempoServices []TempoReadOnlyService
	next          http.RoundTripper
	scheme        string
	host          string
}

func (transport capabilityReadOnlyRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	if transport.next == nil || request == nil || request.URL == nil {
		return nil, ErrCapabilityReadOnlyExecutorUnavailable
	}
	if request.URL.Scheme != transport.scheme || request.URL.Host != transport.host || request.URL.User != nil {
		return nil, fmt.Errorf("%w: Kubernetes origin is outside the positive allowlist", ErrCapabilityReadOnlyExecutorUnavailable)
	}
	switch request.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
	default:
		return nil, fmt.Errorf("%w: method %s is not read-only", ErrCapabilityReadOnlyExecutorUnavailable, request.Method)
	}
	path, err := url.PathUnescape(request.URL.EscapedPath())
	if err != nil {
		return nil, ErrCapabilityReadOnlyExecutorUnavailable
	}
	if allowedLokiReadOnlyProxy(request, path, transport.lokiServices) {
		return transport.next.RoundTrip(request)
	}
	if allowedTempoReadOnlyProxy(request, path, transport.tempoServices) {
		response, err := transport.next.RoundTrip(request)
		// A partial trace must never be presented as a complete, authorized tree.
		if err == nil && response != nil && response.StatusCode >= 200 && response.StatusCode < 300 && response.StatusCode != http.StatusOK {
			if response.Body != nil {
				response.Body.Close()
			}
			return nil, ErrTraceInvalidResponse
		}
		return response, err
	}
	for _, segment := range strings.Split(strings.ToLower(path), "/") {
		switch segment {
		case "proxy":
			return nil, ErrLokiReadOnlyServiceNotAllowed
		case "..", "secrets", "token", "tokenrequests", "tokenreviews", "exec", "attach", "portforward":
			return nil, fmt.Errorf("%w: forbidden Kubernetes subresource", ErrCapabilityReadOnlyExecutorUnavailable)
		}
	}
	return transport.next.RoundTrip(request)
}
