package server

import (
	"context"
	"errors"
	"testing"

	authorizationv1 "k8s.io/api/authorization/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestSharedWorkbenchRequiresCurrentGlobalResourcePermissions(t *testing.T) {
	for _, condition := range []string{"allowed", "namespaced-only", "revoked-namespace-list", "revoked-ingress-list", "review-error"} {
		t.Run(condition, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			checks := 0
			client.PrependReactor("create", "selfsubjectaccessreviews", func(action ktesting.Action) (bool, runtime.Object, error) {
				checks++
				review := action.(ktesting.CreateAction).GetObject().(*authorizationv1.SelfSubjectAccessReview)
				attrs := review.Spec.ResourceAttributes
				if attrs.Namespace != "" || attrs.Name != "" || attrs.Verb != "list" {
					t.Fatalf("cluster observer authorized from a narrow permission: %#v", attrs)
				}
				if condition == "review-error" {
					return true, nil, errors.New("authorization unavailable")
				}
				allowed := condition != "namespaced-only"
				if (condition == "revoked-namespace-list" && attrs.Resource == "namespaces") || (condition == "revoked-ingress-list" && attrs.Resource == "ingresses") {
					allowed = false
				}
				return true, &authorizationv1.SelfSubjectAccessReview{Status: authorizationv1.SubjectAccessReviewStatus{Allowed: allowed}}, nil
			})
			err := confirmWorkbenchClusterRead(context.Background(), client)
			if (err == nil) != (condition == "allowed") || checks == 0 {
				t.Fatalf("unconfirmed workbench access accepted: %v; reviews=%d", err, checks)
			}
		})
	}
}

func TestTrafficSnapshotCannotWidenBuiltInReaderToSensitiveCustomResources(t *testing.T) {
	for _, tc := range []struct {
		name     string
		wildcard bool
	}{
		{"v2 cluster viewer has no arbitrary CRD access", false},
		{"actual global wildcard reader", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			wildcardChecks := 0
			client.PrependReactor("create", "selfsubjectaccessreviews", func(action ktesting.Action) (bool, runtime.Object, error) {
				review := action.(ktesting.CreateAction).GetObject().(*authorizationv1.SelfSubjectAccessReview)
				attrs := review.Spec.ResourceAttributes
				allowed := true // This identity can read every checked built-in resource.
				if attrs.Group == "*" || attrs.Resource == "*" {
					wildcardChecks++
					if attrs.Group != "*" || attrs.Resource != "*" || attrs.Namespace != "" || attrs.Name != "" || attrs.Verb != "list" {
						t.Fatalf("incomplete snapshot authorization: %#v", attrs)
					}
					allowed = tc.wildcard
				}
				return true, &authorizationv1.SelfSubjectAccessReview{Status: authorizationv1.SubjectAccessReviewStatus{Allowed: allowed}}, nil
			})
			if err := confirmWorkbenchClusterRead(context.Background(), client); err != nil {
				t.Fatalf("monitoring built-in read was unnecessarily restricted: %v", err)
			}
			err := confirmTrafficGovernanceFullRead(context.Background(), client)
			if (err == nil) != tc.wildcard || wildcardChecks != 1 {
				t.Fatalf("network snapshot bypassed CRD permission: %v; reviews=%d", err, wildcardChecks)
			}
		})
	}
}
