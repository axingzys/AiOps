package lifecycle

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

func TestGuardedRoundTripperRechecksAndRejectsMutationWithoutSignedPolicy(t *testing.T) {
	next := &recordingRoundTripper{}
	checks := 0
	transport := guardedRoundTripper{next: next, guard: func(request *http.Request) error {
		checks++
		if request.Method == http.MethodDelete {
			return errors.New("lease lost")
		}
		return nil
	}}
	request, _ := http.NewRequest(http.MethodGet, "https://cluster.example/apis/apps/v1/deployments", nil)
	if _, err := transport.RoundTrip(request); err != nil {
		t.Fatalf("GET failed: %v", err)
	}
	request, _ = http.NewRequest(http.MethodPost, "https://cluster.example/apis/apps/v1/deployments", nil)
	if _, err := transport.RoundTrip(request); !errors.Is(err, errHelmMutationTransportDenied) {
		t.Fatalf("unsigned POST got %v", err)
	}
	request, _ = http.NewRequest(http.MethodDelete, "https://cluster.example/apis/apps/v1/deployments/sample", nil)
	if _, err := transport.RoundTrip(request); err == nil || !strings.Contains(err.Error(), "lease lost") {
		t.Fatalf("rejected DELETE got %v", err)
	}
	if checks != 2 {
		t.Fatalf("guard checks = %d, want 2", checks)
	}
	if next.calls != 1 {
		t.Fatalf("underlying transport calls = %d, want 1", next.calls)
	}
}

func TestGuardedRoundTripperRejectsWrongSealedTargetBeforeGuardAndNetwork(t *testing.T) {
	next := &recordingRoundTripper{}
	targetChecks := 0
	mutationChecks := 0
	transport := guardedRoundTripper{
		next: next,
		verifyTarget: func(*http.Request) error {
			targetChecks++
			return errors.New("wrong cluster")
		},
		guard: func(*http.Request) error {
			mutationChecks++
			return nil
		},
	}
	request, err := http.NewRequest(http.MethodPost, "https://wrong-cluster.example/apis/apps/v1/deployments", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transport.RoundTrip(request); err == nil || !strings.Contains(err.Error(), "wrong cluster") {
		t.Fatalf("wrong sealed target error = %v", err)
	}
	if targetChecks != 1 || mutationChecks != 0 || next.calls != 0 {
		t.Fatalf("target checks=%d mutation checks=%d network calls=%d, want 1/0/0", targetChecks, mutationChecks, next.calls)
	}
}

func TestGuardedHelmConfigurationFactoryCertifiesExactCredentialVersion(t *testing.T) {
	base := staticRESTClientGetter{configuration: &rest.Config{Host: "https://cluster.example"}}
	guard := &recordingMutationGuard{}
	factory := GuardedHelmConfigurationFactory{
		Resolver: staticRESTResolver{getter: base, version: "cred-7"},
		Guard:    guard,
	}
	configuration, evidence, err := factory.ForExecutor(context.Background(), "cluster-1", "executor-1", "cred-7", "logging")
	if err != nil {
		t.Fatal(err)
	}
	if !evidence.MutationsGuarded || configuration.Releases.Driver.Name() != "Secret" {
		t.Fatalf("unexpected configuration evidence: %#v", evidence)
	}
	if _, _, err := (GuardedHelmConfigurationFactory{
		Resolver: staticRESTResolver{getter: base, version: "cred-8"}, Guard: guard,
	}).ForExecutor(context.Background(), "cluster-1", "executor-1", "cred-7", "logging"); err == nil {
		t.Fatal("credential version mismatch must fail")
	}
}

func TestGuardedRESTClientGetterPinsHelmTargetNamespace(t *testing.T) {
	current := "default"
	flags := genericclioptions.NewConfigFlags(false)
	flags.Namespace = &current
	getter := &guardedRESTClientGetter{base: flags, namespace: "logging", guard: func(*http.Request) error { return nil }}
	loader := getter.ToRawKubeConfigLoader()
	if loader == nil {
		t.Fatal("raw kube config loader is nil")
	}
	namespace, explicit, err := loader.Namespace()
	if err != nil || namespace != "logging" || !explicit {
		t.Fatalf("namespace=%q explicit=%v err=%v", namespace, explicit, err)
	}
}

type recordingRoundTripper struct{ calls int }

func (transport *recordingRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	transport.calls++
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}")), Header: make(http.Header)}, nil
}

type recordingMutationGuard struct{ requests []KubernetesMutationRequest }

func (guard *recordingMutationGuard) CheckKubernetesMutation(_ context.Context, request KubernetesMutationRequest) error {
	guard.requests = append(guard.requests, request)
	return nil
}

type staticRESTResolver struct {
	getter  genericclioptions.RESTClientGetter
	version string
}

func (resolver staticRESTResolver) Resolve(context.Context, string, string, string) (genericclioptions.RESTClientGetter, string, error) {
	return resolver.getter, resolver.version, nil
}

type staticRESTClientGetter struct{ configuration *rest.Config }

func (getter staticRESTClientGetter) ToRESTConfig() (*rest.Config, error) {
	return rest.CopyConfig(getter.configuration), nil
}

func (staticRESTClientGetter) ToDiscoveryClient() (discovery.CachedDiscoveryInterface, error) {
	return nil, errors.New("not used")
}

func (staticRESTClientGetter) ToRESTMapper() (meta.RESTMapper, error) {
	return nil, errors.New("not used")
}

func (staticRESTClientGetter) ToRawKubeConfigLoader() clientcmd.ClientConfig { return nil }
