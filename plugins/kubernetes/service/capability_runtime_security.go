// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gorm.io/gorm"
	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	authorizationclient "k8s.io/client-go/kubernetes/typed/authorization/v1"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

var ErrCapabilityRuntimeSecurityUnavailable = errors.New("capability runtime security is unavailable")

// CapabilityExecutorSecurityProvider resolves an independently configured
// executor and a positively identified cluster. Implementations must never
// derive the executor from the current Actor and must return an immutable
// credential version rather than credential material.
type CapabilityExecutorSecurityProvider interface {
	ResolveCapabilityExecutor(context.Context, uint64) (string, capability.ExecutorIdentity, error)
}

// GormCapabilitySecurityResolver resolves product roles from OpsHub and the
// executor from a separate provider. TenantUID is explicit because the current
// OpsHub user table is single-tenant and has no trustworthy tenant column.
type GormCapabilitySecurityResolver struct {
	DB        *gorm.DB
	TenantUID string
	Executors CapabilityExecutorSecurityProvider
}

type CapabilityPreflightSecurityContext struct {
	Actor      capability.ActorIdentity
	ClusterUID string
	Executor   capability.ExecutorIdentity
}

// ResolvePreflightSecurity resolves the Actor and independently configured
// Executor for lifecycle preflight. It shares the exact role mapping used by
// catalog and integration mutations; the HTTP request can supply neither the
// executor reference nor its credential version.
func (resolver GormCapabilitySecurityResolver) ResolvePreflightSecurity(
	ctx context.Context,
	clusterID, actorID uint64,
) (CapabilityPreflightSecurityContext, error) {
	actor, clusterUID, executor, err := resolver.resolve(ctx, clusterID, actorID)
	return CapabilityPreflightSecurityContext{Actor: actor, ClusterUID: clusterUID, Executor: executor}, err
}

func (resolver GormCapabilitySecurityResolver) ResolveCatalogAdminSecurity(ctx context.Context, clusterID, actorID uint64) (CapabilityCatalogAdminSecurityContext, error) {
	actor, clusterUID, executor, err := resolver.resolve(ctx, clusterID, actorID)
	return CapabilityCatalogAdminSecurityContext{Actor: actor, ClusterUID: clusterUID, Executor: executor}, err
}

func (resolver GormCapabilitySecurityResolver) ResolveIntegrationSecurity(ctx context.Context, clusterID, actorID uint64) (CapabilityIntegrationSecurityContext, error) {
	actor, clusterUID, executor, err := resolver.resolve(ctx, clusterID, actorID)
	return CapabilityIntegrationSecurityContext{Actor: actor, ClusterUID: clusterUID, Executor: executor}, err
}

func (resolver GormCapabilitySecurityResolver) resolve(ctx context.Context, clusterID, actorID uint64) (capability.ActorIdentity, string, capability.ExecutorIdentity, error) {
	if resolver.DB == nil || resolver.Executors == nil || clusterID == 0 || actorID == 0 || strings.TrimSpace(resolver.TenantUID) == "" {
		return capability.ActorIdentity{}, "", capability.ExecutorIdentity{}, ErrCapabilityRuntimeSecurityUnavailable
	}
	var activeUsers int64
	if err := resolver.DB.WithContext(ctx).Table("sys_user").Where("id = ? AND status = 1 AND deleted_at IS NULL", actorID).Count(&activeUsers).Error; err != nil {
		return capability.ActorIdentity{}, "", capability.ExecutorIdentity{}, err
	}
	if activeUsers != 1 {
		return capability.ActorIdentity{}, "", capability.ExecutorIdentity{}, capability.ErrProductAccessDenied
	}
	var codes []string
	if err := resolver.DB.WithContext(ctx).Table("sys_role AS roles").
		Select("roles.code").
		Joins("JOIN sys_user_role AS memberships ON memberships.role_id = roles.id").
		Where("memberships.user_id = ? AND roles.status = 1 AND roles.deleted_at IS NULL", actorID).
		Order("roles.code ASC").Pluck("roles.code", &codes).Error; err != nil {
		return capability.ActorIdentity{}, "", capability.ExecutorIdentity{}, err
	}
	roles := capabilityProductRoles(codes)
	if len(roles) == 0 {
		return capability.ActorIdentity{}, "", capability.ExecutorIdentity{}, capability.ErrProductAccessDenied
	}
	clusterUID, executor, err := resolver.Executors.ResolveCapabilityExecutor(ctx, clusterID)
	if err != nil || strings.TrimSpace(clusterUID) == "" || strings.TrimSpace(executor.Ref) == "" || strings.TrimSpace(executor.CredentialVersion) == "" {
		if err == nil {
			err = ErrCapabilityRuntimeSecurityUnavailable
		}
		return capability.ActorIdentity{}, "", capability.ExecutorIdentity{}, err
	}
	return capability.ActorIdentity{
		UID: strconv.FormatUint(actorID, 10), TenantUID: strings.TrimSpace(resolver.TenantUID), Roles: roles,
	}, strings.TrimSpace(clusterUID), executor, nil
}

func capabilityProductRoles(codes []string) []capability.ProductRole {
	seen := map[capability.ProductRole]struct{}{}
	roles := make([]capability.ProductRole, 0, len(codes))
	for _, code := range codes {
		var role capability.ProductRole
		switch strings.ToLower(strings.TrimSpace(code)) {
		case "admin", "platform-admin", "k8s-platform-admin":
			role = capability.RolePlatformAdmin
		case "k8s-viewer":
			role = capability.RoleViewer
		case "k8s-installer":
			role = capability.RoleInstaller
		case "k8s-operator":
			role = capability.RoleOperator
		case "k8s-catalog-admin":
			role = capability.RoleCatalogAdmin
		default:
			continue
		}
		if _, ok := seen[role]; ok {
			continue
		}
		seen[role] = struct{}{}
		roles = append(roles, role)
	}
	return roles
}

// ResolvedProductAuthorizer accepts only roles already resolved from OpsHub by
// GormCapabilitySecurityResolver. Unknown roles and permissions fail closed.
type ResolvedProductAuthorizer struct{}

func (ResolvedProductAuthorizer) Authorize(_ context.Context, actor capability.ActorIdentity, permission capability.ProductPermission, scope capability.AuthorizationScope) error {
	if actor.UID == "" || actor.TenantUID == "" || scope.ClusterUID == "" || !capability.RolesAllow(actor.Roles, permission) {
		return capability.ErrProductAccessDenied
	}
	return nil
}

// ExecutorAuthorizationClientResolver binds the immutable executor identity to
// its Authorization client without exposing its bearer token to callers.
type ExecutorAuthorizationClientResolver interface {
	ResolveExecutorAuthorization(context.Context, capability.ExecutorIdentity, string) (authorizationclient.AuthorizationV1Interface, error)
}

// ExecutorKubernetesSARAuthorizer asks the API server as the actual executor.
// It intentionally uses SelfSubjectAccessReview; no Actor impersonation occurs.
type ExecutorKubernetesSARAuthorizer struct {
	Clients ExecutorAuthorizationClientResolver
}

func (authorizer ExecutorKubernetesSARAuthorizer) Review(
	ctx context.Context,
	executor capability.ExecutorIdentity,
	scope capability.AuthorizationScope,
	access capability.KubernetesAccess,
) (bool, string, error) {
	if authorizer.Clients == nil || executor.Ref == "" || executor.CredentialVersion == "" || scope.ClusterUID == "" {
		return false, "", ErrCapabilityRuntimeSecurityUnavailable
	}
	if access.Namespace != "" && scope.Namespace != "" && access.Namespace != scope.Namespace {
		return false, "namespace is outside the authorized scope", nil
	}
	client, err := authorizer.Clients.ResolveExecutorAuthorization(ctx, executor, scope.ClusterUID)
	if err != nil || client == nil {
		if err == nil {
			err = ErrCapabilityRuntimeSecurityUnavailable
		}
		return false, "", err
	}
	review, err := client.SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{
		Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authorizationv1.ResourceAttributes{
			Namespace: access.Namespace, Verb: access.Verb, Group: access.Group,
			Resource: access.Resource, Subresource: access.Subresource, Name: access.Name,
		}},
	}, metav1.CreateOptions{})
	if err != nil {
		return false, "", fmt.Errorf("executor self subject access review: %w", err)
	}
	return review.Status.Allowed, strings.TrimSpace(review.Status.Reason), nil
}
