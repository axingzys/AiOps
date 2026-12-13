// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"testing"

	authorizationv1 "k8s.io/api/authorization/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	authorizationclient "k8s.io/client-go/kubernetes/typed/authorization/v1"
	clienttesting "k8s.io/client-go/testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

type staticAuthorizationResolver struct {
	client authorizationclient.AuthorizationV1Interface
}

func (resolver staticAuthorizationResolver) ResolveExecutorAuthorization(context.Context, capability.ExecutorIdentity, string) (authorizationclient.AuthorizationV1Interface, error) {
	return resolver.client, nil
}

func TestCapabilityProductRoleMappingIsExplicit(t *testing.T) {
	roles := capabilityProductRoles([]string{"admin", "k8s-viewer", "unrelated", "k8s-viewer"})
	if len(roles) != 2 || roles[0] != capability.RolePlatformAdmin || roles[1] != capability.RoleViewer {
		t.Fatalf("mapped roles = %#v", roles)
	}
	if err := (ResolvedProductAuthorizer{}).Authorize(context.Background(), capability.ActorIdentity{
		UID: "7", TenantUID: "tenant", Roles: []capability.ProductRole{capability.RoleViewer},
	}, capability.PermissionCatalogManage, capability.AuthorizationScope{ClusterUID: "kind"}); err == nil {
		t.Fatal("viewer unexpectedly received catalog administration permission")
	}
}

func TestExecutorKubernetesSARAuthorizerUsesResolvedExecutor(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("create", "selfsubjectaccessreviews", func(action clienttesting.Action) (bool, runtime.Object, error) {
		create := action.(clienttesting.CreateAction)
		review := create.GetObject().(*authorizationv1.SelfSubjectAccessReview)
		allowed := review.Spec.ResourceAttributes != nil && review.Spec.ResourceAttributes.Verb == "get" && review.Spec.ResourceAttributes.Resource == "secrets"
		return true, &authorizationv1.SelfSubjectAccessReview{Status: authorizationv1.SubjectAccessReviewStatus{Allowed: allowed, Reason: "kind policy"}}, nil
	})
	authorizer := ExecutorKubernetesSARAuthorizer{Clients: staticAuthorizationResolver{client: client.AuthorizationV1()}}
	allowed, reason, err := authorizer.Review(context.Background(), capability.ExecutorIdentity{Ref: "serviceaccount:default:worker", CredentialVersion: "rv-7"}, capability.AuthorizationScope{ClusterUID: "kind", Namespace: "observability"}, capability.KubernetesAccess{Verb: "get", Resource: "secrets", Namespace: "observability"})
	if err != nil || !allowed || reason != "kind policy" {
		t.Fatalf("SAR = allowed:%v reason:%q err:%v", allowed, reason, err)
	}
	allowed, _, err = authorizer.Review(context.Background(), capability.ExecutorIdentity{Ref: "serviceaccount:default:worker", CredentialVersion: "rv-7"}, capability.AuthorizationScope{ClusterUID: "kind", Namespace: "observability"}, capability.KubernetesAccess{Verb: "get", Resource: "secrets", Namespace: "other"})
	if err != nil || allowed {
		t.Fatalf("cross-namespace SAR = allowed:%v err:%v", allowed, err)
	}
}
