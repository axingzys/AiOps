package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"helm.sh/helm/v3/pkg/action"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

type helmRESTClientGetter struct {
	config    *rest.Config
	namespace string
}

func (g helmRESTClientGetter) ToRESTConfig() (*rest.Config, error) {
	return rest.CopyConfig(g.config), nil
}
func (g helmRESTClientGetter) ToDiscoveryClient() (discovery.CachedDiscoveryInterface, error) {
	client, err := discovery.NewDiscoveryClientForConfig(g.config)
	if err != nil {
		return nil, err
	}
	return memory.NewMemCacheClient(client), nil
}
func (g helmRESTClientGetter) ToRESTMapper() (meta.RESTMapper, error) {
	client, err := g.ToDiscoveryClient()
	if err != nil {
		return nil, err
	}
	return restmapper.NewDeferredDiscoveryRESTMapper(client), nil
}
func (g helmRESTClientGetter) ToRawKubeConfigLoader() clientcmd.ClientConfig {
	return helmStaticClientConfig{g}
}

type helmStaticClientConfig struct{ helmRESTClientGetter }

func (g helmStaticClientConfig) RawConfig() (clientcmdapi.Config, error) {
	return clientcmdapi.Config{CurrentContext: "opshub-actor", Contexts: map[string]*clientcmdapi.Context{"opshub-actor": {Namespace: g.namespace}}}, nil
}
func (g helmStaticClientConfig) ClientConfig() (*rest.Config, error)  { return g.ToRESTConfig() }
func (g helmStaticClientConfig) Namespace() (string, bool, error)     { return g.namespace, true, nil }
func (g helmStaticClientConfig) ConfigAccess() clientcmd.ConfigAccess { return nil }

func helmActionConfiguration(config *rest.Config, namespace string) (*action.Configuration, error) {
	configuration := new(action.Configuration)
	err := configuration.Init(helmRESTClientGetter{config, namespace}, namespace, "secret", func(string, ...interface{}) {})
	return configuration, err
}

type helmReadOnlyRoundTripper struct {
	base      http.RoundTripper
	ctx       context.Context
	namespace string
}

func (t helmReadOnlyRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(t.ctx)
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		if request.Method == http.MethodPost && request.URL.Path == "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews" {
			return t.base.RoundTrip(request)
		}
		target, ok := helmRequestObject(request.URL.Path)
		if !ok || target.Namespace != t.namespace || request.URL.Query().Get("dryRun") != "All" {
			return nil, errors.New("Helm 预检查禁止非 dry-run 写请求")
		}
	}
	return t.base.RoundTrip(request)
}

func helmReadOnlyConfig(ctx context.Context, config *rest.Config, namespace string) *rest.Config {
	copy := rest.CopyConfig(config)
	previous := copy.WrapTransport
	copy.WrapTransport = func(base http.RoundTripper) http.RoundTripper {
		if previous != nil {
			base = previous(base)
		}
		return helmReadOnlyRoundTripper{base, ctx, namespace}
	}
	return copy
}

type helmPlanTransportGuard struct {
	ctx     context.Context
	plan    *model.HelmReleasePlan
	check   func(context.Context) error
	mu      sync.Mutex
	targets map[string]helmPlanObject
	pinned  map[string]helmPlanBaseline
	mutated bool
	failed  bool
}

func newHelmPlanTransportGuard(ctx context.Context, plan *model.HelmReleasePlan, material helmPlanMaterial, check func(context.Context) error) *helmPlanTransportGuard {
	guard := &helmPlanTransportGuard{ctx: ctx, plan: plan, check: check, targets: map[string]helmPlanObject{}, pinned: map[string]helmPlanBaseline{}}
	for _, object := range material.Objects {
		guard.targets[object.key()] = object
	}
	for _, baseline := range []helmPlanBaseline{material.Baseline, material.RollbackBaseline} {
		if baseline.Revision == 0 {
			continue
		}
		object := helmPlanObject{Version: "v1", Resource: "secrets", Namespace: plan.Namespace, Name: baseline.StorageName, Exists: true, UID: baseline.UID, ResourceVersion: baseline.ResourceVersion, Change: "update"}
		guard.pinned[object.key()] = baseline
		if baseline == material.Baseline {
			guard.targets[object.key()] = object
		}
	}
	next := helmPlanObject{Version: "v1", Resource: "secrets", Namespace: plan.Namespace, Name: fmt.Sprintf("sh.helm.release.v1.%s.v%d", plan.ReleaseName, material.Baseline.Revision+1), Change: "create"}
	guard.targets[next.key()] = next
	return guard
}

func (g *helmPlanTransportGuard) attemptedMutation() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.mutated
}

func (g *helmPlanTransportGuard) failedRequest() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.failed
}

func (g *helmPlanTransportGuard) reject() error {
	g.mu.Lock()
	g.failed = true
	g.mu.Unlock()
	return ErrHelmPlanRejected
}

type helmGuardedRoundTripper struct {
	base  http.RoundTripper
	guard *helmPlanTransportGuard
}

func helmGuardedExecutionConfig(config *rest.Config, guard *helmPlanTransportGuard) *rest.Config {
	copy := rest.CopyConfig(config)
	// The CAS guard inspects metadata in Release Secret responses. Never permit
	// protobuf negotiation to bypass or break that inspection.
	copy.ContentType, copy.AcceptContentTypes = "application/json", "application/json"
	previous := copy.WrapTransport
	copy.WrapTransport = func(base http.RoundTripper) http.RoundTripper {
		if previous != nil {
			base = previous(base)
		}
		return helmGuardedRoundTripper{base, guard}
	}
	return copy
}

func helmRequestObject(path string) (helmPlanObject, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	object := helmPlanObject{}
	var tail []string
	if len(parts) >= 5 && parts[0] == "api" {
		object.Version = parts[1]
		tail = parts[2:]
	} else if len(parts) >= 6 && parts[0] == "apis" {
		object.APIGroup, object.Version = parts[1], parts[2]
		tail = parts[3:]
	} else {
		return object, false
	}
	if len(tail) < 3 || len(tail) > 4 || tail[0] != "namespaces" {
		return object, false
	}
	object.Namespace, object.Resource = tail[1], tail[2]
	if len(tail) == 4 {
		object.Name = tail[3]
	}
	return object, true
}

func (t helmGuardedRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	g := t.guard
	request = request.Clone(g.ctx)
	if err := g.ctx.Err(); err != nil {
		return nil, err
	}
	if request.Method == http.MethodGet || request.Method == http.MethodHead {
		response, err := t.base.RoundTrip(request)
		if err != nil || response.StatusCode >= 300 {
			return response, err
		}
		target, ok := helmRequestObject(request.URL.Path)
		if !ok || target.Resource != "secrets" {
			return response, nil
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		if target.Name != "" {
			if _, pinned := g.pinned[target.key()]; !pinned {
				return response, nil
			}
		}
		body, err := helmReadResponseBody(response)
		if err != nil {
			g.failed = true
			return nil, err
		}
		type secretIdentity struct {
			Metadata struct {
				Name            string `json:"name"`
				UID             string `json:"uid"`
				ResourceVersion string `json:"resourceVersion"`
			} `json:"metadata"`
		}
		var entries []secretIdentity
		if target.Name == "" {
			var list struct {
				Items []secretIdentity `json:"items"`
			}
			if json.Unmarshal(body, &list) != nil {
				g.failed = true
				return nil, ErrHelmPlanRejected
			}
			entries = list.Items
		} else {
			var single secretIdentity
			if json.Unmarshal(body, &single) != nil {
				g.failed = true
				return nil, ErrHelmPlanRejected
			}
			entries = append(entries, single)
		}
		for _, entry := range entries {
			target.Name = entry.Metadata.Name
			baseline, pinned := g.pinned[target.key()]
			if !pinned {
				continue
			}
			if current, exists := g.targets[target.key()]; exists {
				baseline.UID, baseline.ResourceVersion = current.UID, current.ResourceVersion
			}
			if entry.Metadata.UID != baseline.UID || entry.Metadata.ResourceVersion != baseline.ResourceVersion {
				g.failed = true
				return nil, ErrHelmPlanRejected
			}
		}
		return response, nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	// Some Helm bookkeeping paths log and swallow errors. Any rejected mutation
	// must therefore remain visible to Execute even if the SDK returns nil.
	accepted := false
	defer func() {
		if !accepted {
			g.failed = true
		}
	}()
	// Acquire the mutation lock before rechecking. A request must not queue
	// behind another network write with a stale authorization or lease result.
	if err := g.check(g.ctx); err != nil {
		return nil, err
	}
	target, ok := helmRequestObject(request.URL.Path)
	if !ok || target.Namespace != g.plan.Namespace || request.Body == nil {
		return nil, ErrHelmPlanRejected
	}
	body, err := io.ReadAll(io.LimitReader(request.Body, 16<<20+1))
	request.Body.Close()
	if err != nil || len(body) > 16<<20 {
		return nil, ErrHelmPlanRejected
	}
	var object map[string]interface{}
	if json.Unmarshal(body, &object) != nil {
		return nil, ErrHelmPlanRejected
	}
	metadata, _ := object["metadata"].(map[string]interface{})
	if request.Method == http.MethodPost {
		if target.Name != "" {
			return nil, ErrHelmPlanRejected
		}
		target.Name, _ = metadata["name"].(string)
	}
	expected, admitted := g.targets[target.key()]
	if !admitted {
		return nil, ErrHelmPlanRejected
	}
	switch request.Method {
	case http.MethodPost:
		if expected.Exists || expected.Change != "create" {
			return nil, ErrHelmPlanRejected
		}
	case http.MethodPut, http.MethodPatch:
		if !expected.Exists || expected.Change == "delete" {
			return nil, ErrHelmPlanRejected
		}
		if metadata == nil {
			metadata = map[string]interface{}{}
			object["metadata"] = metadata
		}
		metadata["uid"], metadata["resourceVersion"] = expected.UID, expected.ResourceVersion
	case http.MethodDelete:
		if !expected.Exists || expected.Change != "delete" {
			return nil, ErrHelmPlanRejected
		}
		object["preconditions"] = map[string]interface{}{"uid": expected.UID, "resourceVersion": expected.ResourceVersion}
	default:
		return nil, ErrHelmPlanRejected
	}
	body, err = json.Marshal(object)
	if err != nil {
		return nil, ErrHelmPlanRejected
	}
	request.Body = io.NopCloser(bytes.NewReader(body))
	request.ContentLength = int64(len(body))
	request.GetBody = nil
	if err := g.ctx.Err(); err != nil {
		return nil, err
	}
	g.mutated = true // A transport error after this point has an uncertain outcome.
	response, err := t.base.RoundTrip(request)
	if err != nil || response.StatusCode >= 300 {
		return response, err
	}
	if request.Method == http.MethodDelete {
		expected.Exists = false
		g.targets[target.key()] = expected
		accepted = true
		return response, nil
	}
	responseBody, err := helmReadResponseBody(response)
	if err != nil {
		return nil, err
	}
	var saved struct {
		Metadata struct {
			UID             string `json:"uid"`
			ResourceVersion string `json:"resourceVersion"`
		} `json:"metadata"`
	}
	if json.Unmarshal(responseBody, &saved) != nil || saved.Metadata.UID == "" || saved.Metadata.ResourceVersion == "" {
		return nil, ErrHelmPlanRejected
	}
	expected.Exists, expected.UID, expected.ResourceVersion = true, saved.Metadata.UID, saved.Metadata.ResourceVersion
	g.targets[target.key()] = expected
	accepted = true
	return response, nil
}

func helmReadResponseBody(response *http.Response) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(response.Body, 16<<20+1))
	response.Body.Close()
	if err != nil || len(body) > 16<<20 {
		return nil, ErrHelmPlanRejected
	}
	response.Body = io.NopCloser(bytes.NewReader(body))
	return body, nil
}
