package capability

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestRolesAndUnknownActionsFailClosed(t *testing.T) {
	if !RoleAllows(RoleViewer, PermissionCapabilitiesRead) {
		t.Fatal("viewer should read capabilities")
	}
	if RoleAllows(RoleViewer, PermissionInstallationsInstall) {
		t.Fatal("viewer must not install")
	}
	if _, ok := PermissionForAction(ActionName("future.action")); ok {
		t.Fatal("unknown actions must not receive a permission")
	}
}

type productAuthorizerStub struct{ err error }

func (s productAuthorizerStub) Authorize(context.Context, ActorIdentity, ProductPermission, AuthorizationScope) error {
	return s.err
}

type kubernetesAuthorizerStub struct {
	allowed bool
	calls   *[]KubernetesAccess
}

func (s kubernetesAuthorizerStub) Review(_ context.Context, _ ExecutorIdentity, _ AuthorizationScope, access KubernetesAccess) (bool, string, error) {
	*s.calls = append(*s.calls, access)
	return s.allowed, "denied by test", nil
}

func TestDualAuthorizerRequiresBothDecisions(t *testing.T) {
	calls := []KubernetesAccess{}
	authorizer := DualAuthorizer{
		Product:    productAuthorizerStub{},
		Kubernetes: kubernetesAuthorizerStub{allowed: false, calls: &calls},
	}
	err := authorizer.Authorize(context.Background(), ActorIdentity{}, ExecutorIdentity{}, ActionInstallationInstall, AuthorizationScope{}, []KubernetesAccess{{Verb: "create", Resource: "deployments"}})
	if !errors.Is(err, ErrKubernetesAccessDenied) || len(calls) != 1 {
		t.Fatalf("expected Kubernetes denial, got %v calls=%d", err, len(calls))
	}

	calls = nil
	authorizer.Product = productAuthorizerStub{err: errors.New("no product scope")}
	err = authorizer.Authorize(context.Background(), ActorIdentity{}, ExecutorIdentity{}, ActionInstallationInstall, AuthorizationScope{}, []KubernetesAccess{{Verb: "create"}})
	if !errors.Is(err, ErrProductAccessDenied) || len(calls) != 0 {
		t.Fatalf("product denial must stop before SAR, got %v calls=%d", err, len(calls))
	}
}

func TestParseSecretRefCanonicalFormsAndScope(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want CanonicalSecretRef
	}{
		{
			name: "OpsHub immutable version",
			raw:  "opshub-secret://tenants/tenant-1/secrets/secret-2?version=01JVERSION",
			want: CanonicalSecretRef{Provider: SecretProviderOpsHub, TenantUID: "tenant-1", SecretUID: "secret-2", Version: "01JVERSION"},
		},
		{
			name: "same cluster Kubernetes resourceVersion",
			raw:  "k8s-secret://clusters/cluster-a/namespaces/logging/secrets/loki?resourceVersion=12345",
			want: CanonicalSecretRef{Provider: SecretProviderKubernetes, ClusterUID: "cluster-a", Namespace: "logging", Name: "loki", ResourceVersion: "12345"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := ParseSecretRef(test.raw)
			if err != nil || !reflect.DeepEqual(got, test.want) {
				t.Fatalf("ParseSecretRef = %#v, %v", got, err)
			}
			if got.String() != test.raw {
				t.Fatalf("canonical round trip = %q", got.String())
			}
		})
	}

	platform, _ := ParseSecretRef(tests[0].raw)
	if err := platform.ValidateScope(SecretScope{TenantUID: "other"}); err == nil {
		t.Fatal("cross-tenant reference must fail")
	}
	kubernetes, _ := ParseSecretRef(tests[1].raw)
	if err := kubernetes.ValidateScope(SecretScope{ClusterUID: "cluster-a", Namespace: "other"}); err == nil {
		t.Fatal("cross-namespace reference must fail")
	}
}

func TestParseSecretRefRejectsAmbiguousOrUnsafeForms(t *testing.T) {
	values := []string{
		"opshub-secret://tenants/t/secrets/s?version=1&version=2",
		"opshub-secret://tenants/t/secrets/s?version=1&unknown=x",
		"opshub-secret://user@tenants/t/secrets/s?version=1",
		"opshub-secret://tenants/t/secrets/..?version=1",
		"opshub-secret://tenants/t/secrets/s?version=1#fragment",
		"k8s-secret://clusters/c/namespaces/n/secrets/s",
		"https://tenants/t/secrets/s?version=1",
	}
	for _, value := range values {
		if _, err := ParseSecretRef(value); err == nil {
			t.Fatalf("expected rejection for %q", value)
		}
	}
}
