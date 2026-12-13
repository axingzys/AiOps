package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestNamespaceAccessAdvertisedIdentityFailureCannotDowngrade(t *testing.T) {
	resource := schema.GroupResource{Group: authenticationv1.GroupName, Resource: "selfsubjectreviews"}
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"forbidden", k8serrors.NewForbidden(resource, "", errors.New("PRIVATE KEY")), "SelfSubjectReview 权限"},
		{"unauthenticated", k8serrors.NewUnauthorized("PRIVATE KEY"), "未通过集群身份认证"},
		{"disappeared", k8serrors.NewNotFound(resource, "PRIVATE KEY"), "目标资源不存在"},
		{"unavailable", k8serrors.NewServiceUnavailable("PRIVATE KEY"), "集群请求失败"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewClientset()
			client.Resources = []*metav1.APIResourceList{{GroupVersion: "authentication.k8s.io/v1", APIResources: []metav1.APIResource{{Name: "selfsubjectreviews", Verbs: metav1.Verbs{"create"}}}}}
			client.PrependReactor("create", "selfsubjectreviews", func(ktesting.Action) (bool, runtime.Object, error) {
				return true, nil, tc.err
			})
			err := verifyAccessClient(context.Background(), client, accessTestGrant(), "view")
			if err == nil || !strings.Contains(accessFailureMessage(err), tc.want) || strings.Contains(accessFailureMessage(err), "PRIVATE KEY") {
				t.Fatal("identity failure was skipped or exposed upstream content", err)
			}
			for _, action := range client.Actions() {
				if action.GetResource().Resource == "selfsubjectaccessreviews" {
					t.Fatal("identity failure fell back to permission-only verification")
				}
			}
		})
	}
}

func TestNamespaceAccessDiscoveryFailureCannotDowngrade(t *testing.T) {
	client := fake.NewClientset()
	client.PrependReactor("get", "resource", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, k8serrors.NewForbidden(schema.GroupResource{Resource: "resource"}, "", errors.New("PRIVATE KEY"))
	})
	err := verifyAccessClient(context.Background(), client, accessTestGrant(), "view")
	if err == nil || !strings.Contains(accessFailureMessage(err), "读取集群身份校验能力失败") || strings.Contains(accessFailureMessage(err), "PRIVATE KEY") {
		t.Fatal("discovery failure was skipped or exposed upstream content", err)
	}
	for _, action := range client.Actions() {
		if action.GetVerb() == "create" {
			t.Fatal("verification continued after failed API discovery")
		}
	}
}

func TestNamespaceAccessLegacyVerifierStillChecksEffectivePermissions(t *testing.T) {
	for _, tc := range []struct {
		name          string
		readSecrets   bool
		unauthorized  bool
		missingAccess bool
	}{
		{name: "valid"},
		{name: "extra-secret-access", readSecrets: true},
		{name: "authentication-rejected", unauthorized: true},
		{name: "missing-namespace-access", missingAccess: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := accessTestGrant()
			client := fake.NewClientset()
			client.Resources = []*metav1.APIResourceList{{GroupVersion: "authentication.k8s.io/v1", APIResources: []metav1.APIResource{{Name: "tokenreviews"}}}}
			checks := 0
			client.PrependReactor("create", "selfsubjectaccessreviews", func(action ktesting.Action) (bool, runtime.Object, error) {
				checks++
				if tc.unauthorized {
					return true, nil, k8serrors.NewUnauthorized("PRIVATE KEY")
				}
				review := action.(ktesting.CreateAction).GetObject().(*authorizationv1.SelfSubjectAccessReview)
				a := review.Spec.ResourceAttributes
				review.Status.Allowed = !tc.missingAccess && a.Namespace == g.Namespace && a.Resource == "pods" && a.Subresource == "" && a.Verb == "list"
				if tc.readSecrets && a.Resource == "secrets" {
					review.Status.Allowed = true
				}
				return true, review, nil
			})
			err := verifyAccessClient(context.Background(), client, g, "view")
			wantFailure := tc.readSecrets || tc.unauthorized || tc.missingAccess
			if (err != nil) != wantFailure || checks == 0 || (!wantFailure && checks != 9) {
				t.Fatalf("effective permission checks failed: checks=%d err=%v", checks, err)
			}
			if err != nil && strings.Contains(accessFailureMessage(err), "PRIVATE KEY") {
				t.Fatal("upstream authentication error leaked")
			}
			for _, action := range client.Actions() {
				if action.GetResource().Resource == "selfsubjectreviews" {
					t.Fatal("legacy cluster received an unsupported identity request")
				}
			}
		})
	}
}
