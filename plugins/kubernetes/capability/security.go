package capability

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

type ProductRole string

const (
	RoleViewer        ProductRole = "Viewer"
	RoleInstaller     ProductRole = "Installer"
	RoleOperator      ProductRole = "Operator"
	RoleCatalogAdmin  ProductRole = "CatalogAdmin"
	RolePlatformAdmin ProductRole = "PlatformAdmin"
)

type ProductPermission string

const (
	PermissionCapabilitiesRead         ProductPermission = "k8s.capabilities.read"
	PermissionIntegrationsManage       ProductPermission = "k8s.integrations.manage"
	PermissionInstallationsInstall     ProductPermission = "k8s.installations.install"
	PermissionInstallationsUpgrade     ProductPermission = "k8s.installations.upgrade"
	PermissionInstallationsRollback    ProductPermission = "k8s.installations.rollback"
	PermissionInstallationsUninstall   ProductPermission = "k8s.installations.uninstall"
	PermissionOperationsCancel         ProductPermission = "k8s.operations.cancel"
	PermissionRecoveryResolve          ProductPermission = "k8s.recovery.resolve"
	PermissionCatalogManage            ProductPermission = "k8s.catalog.manage"
	PermissionClusterScopedRiskApprove ProductPermission = "k8s.risk.clusterScoped.approve"
)

var rolePermissions = map[ProductRole]map[ProductPermission]struct{}{
	RoleViewer: permissionSet(PermissionCapabilitiesRead),
	RoleInstaller: permissionSet(
		PermissionCapabilitiesRead,
		PermissionIntegrationsManage,
		PermissionInstallationsInstall,
		PermissionInstallationsUpgrade,
	),
	RoleOperator: permissionSet(
		PermissionCapabilitiesRead,
		PermissionIntegrationsManage,
		PermissionInstallationsInstall,
		PermissionInstallationsUpgrade,
		PermissionInstallationsRollback,
		PermissionInstallationsUninstall,
		PermissionOperationsCancel,
		PermissionRecoveryResolve,
	),
	RoleCatalogAdmin: permissionSet(
		PermissionCapabilitiesRead,
		PermissionCatalogManage,
	),
	RolePlatformAdmin: permissionSet(
		PermissionCapabilitiesRead,
		PermissionIntegrationsManage,
		PermissionInstallationsInstall,
		PermissionInstallationsUpgrade,
		PermissionInstallationsRollback,
		PermissionInstallationsUninstall,
		PermissionOperationsCancel,
		PermissionRecoveryResolve,
		PermissionCatalogManage,
		PermissionClusterScopedRiskApprove,
	),
}

var actionPermissions = map[ActionName]ProductPermission{
	ActionCapabilityOpen:              PermissionCapabilitiesRead,
	ActionInstallationInstall:         PermissionInstallationsInstall,
	ActionInstallationUpgrade:         PermissionInstallationsUpgrade,
	ActionInstallationRollback:        PermissionInstallationsRollback,
	ActionInstallationUninstall:       PermissionInstallationsUninstall,
	ActionInstallationReconcile:       PermissionInstallationsRollback,
	ActionInstallationExport:          PermissionCapabilitiesRead,
	ActionInstallationDetach:          PermissionInstallationsUninstall,
	ActionInstallationMigrate:         PermissionInstallationsRollback,
	ActionInstallationResolveRecovery: PermissionRecoveryResolve,
	ActionIntegrationBind:             PermissionIntegrationsManage,
	ActionIntegrationUnbind:           PermissionIntegrationsManage,
	ActionIntegrationTest:             PermissionIntegrationsManage,
	ActionIntegrationDiscover:         PermissionIntegrationsManage,
	ActionComponentObserve:            PermissionCapabilitiesRead,
	ActionOperationCancel:             PermissionOperationsCancel,
	ActionRepositorySync:              PermissionCatalogManage,
	ActionPackageVersionBlock:         PermissionCatalogManage,
	ActionPackageVersionUnblock:       PermissionCatalogManage,
}

func permissionSet(values ...ProductPermission) map[ProductPermission]struct{} {
	result := make(map[ProductPermission]struct{}, len(values))
	for _, value := range values {
		result[value] = struct{}{}
	}
	return result
}

func PermissionForAction(action ActionName) (ProductPermission, bool) {
	permission, ok := actionPermissions[action]
	return permission, ok
}

func RoleAllows(role ProductRole, permission ProductPermission) bool {
	permissions, knownRole := rolePermissions[role]
	if !knownRole {
		return false
	}
	_, allowed := permissions[permission]
	return allowed
}

func RolesAllow(roles []ProductRole, permission ProductPermission) bool {
	for _, role := range roles {
		if RoleAllows(role, permission) {
			return true
		}
	}
	return false
}

type ActorIdentity struct {
	UID       string
	TenantUID string
	Roles     []ProductRole
}

type ExecutorIdentity struct {
	Ref               string
	CredentialVersion string
}

type AuthorizationScope struct {
	ClusterUID string
	Namespace  string
}

type KubernetesAccess struct {
	Group       string
	Resource    string
	Subresource string
	Verb        string
	Namespace   string
	Name        string
}

type ProductAuthorizer interface {
	Authorize(ctx context.Context, actor ActorIdentity, permission ProductPermission, scope AuthorizationScope) error
}

type KubernetesAuthorizer interface {
	Review(ctx context.Context, executor ExecutorIdentity, scope AuthorizationScope, access KubernetesAccess) (bool, string, error)
}

type DualAuthorizer struct {
	Product    ProductAuthorizer
	Kubernetes KubernetesAuthorizer
}

var (
	ErrUnknownAction          = errors.New("unknown capability action")
	ErrProductAccessDenied    = errors.New("product authorization denied")
	ErrKubernetesAccessDenied = errors.New("kubernetes authorization denied")
)

// Authorize requires both the actor's product permission and the executor's
// actual Kubernetes permission. The executor identity is never inferred from
// the actor identity.
func (a DualAuthorizer) Authorize(
	ctx context.Context,
	actor ActorIdentity,
	executor ExecutorIdentity,
	action ActionName,
	scope AuthorizationScope,
	accesses []KubernetesAccess,
) error {
	permission, ok := PermissionForAction(action)
	if !ok {
		return ErrUnknownAction
	}
	if a.Product == nil || a.Kubernetes == nil {
		return errors.New("dual authorizer is not configured")
	}
	if err := a.Product.Authorize(ctx, actor, permission, scope); err != nil {
		return fmt.Errorf("%w: %v", ErrProductAccessDenied, err)
	}
	for _, access := range canonicalAccesses(accesses) {
		allowed, reason, err := a.Kubernetes.Review(ctx, executor, scope, access)
		if err != nil {
			return fmt.Errorf("kubernetes access review failed: %w", err)
		}
		if !allowed {
			if reason == "" {
				reason = "access review denied"
			}
			return fmt.Errorf("%w: %s", ErrKubernetesAccessDenied, reason)
		}
	}
	return nil
}

func canonicalAccesses(values []KubernetesAccess) []KubernetesAccess {
	result := append([]KubernetesAccess(nil), values...)
	sort.Slice(result, func(i, j int) bool {
		left := strings.Join([]string{result[i].Group, result[i].Resource, result[i].Subresource, result[i].Verb, result[i].Namespace, result[i].Name}, "\x00")
		right := strings.Join([]string{result[j].Group, result[j].Resource, result[j].Subresource, result[j].Verb, result[j].Namespace, result[j].Name}, "\x00")
		return left < right
	})
	return result
}

type SecretRefProvider string

const (
	SecretProviderOpsHub     SecretRefProvider = "opshub-secret"
	SecretProviderKubernetes SecretRefProvider = "k8s-secret"
)

type CanonicalSecretRef struct {
	Provider        SecretRefProvider
	TenantUID       string
	SecretUID       string
	Version         string
	ClusterUID      string
	Namespace       string
	Name            string
	ResourceVersion string
}

type SecretScope struct {
	TenantUID  string
	ClusterUID string
	Namespace  string
}

func ParseSecretRef(raw string) (CanonicalSecretRef, error) {
	if strings.TrimSpace(raw) != raw || raw == "" {
		return CanonicalSecretRef{}, errors.New("invalid secret reference")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Opaque != "" || parsed.User != nil || parsed.Fragment != "" {
		return CanonicalSecretRef{}, errors.New("invalid secret reference")
	}
	if parsed.Host != "tenants" && parsed.Host != "clusters" {
		return CanonicalSecretRef{}, errors.New("invalid secret reference authority")
	}
	segments, err := canonicalPathSegments(parsed)
	if err != nil {
		return CanonicalSecretRef{}, err
	}
	query, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return CanonicalSecretRef{}, errors.New("invalid secret reference query")
	}
	switch parsed.Scheme {
	case string(SecretProviderOpsHub):
		if parsed.Host != "tenants" || len(segments) != 3 || segments[1] != "secrets" {
			return CanonicalSecretRef{}, errors.New("invalid opshub secret reference path")
		}
		version, err := oneQueryValue(query, "version")
		if err != nil || len(query) != 1 {
			return CanonicalSecretRef{}, errors.New("opshub secret reference requires one immutable version")
		}
		return CanonicalSecretRef{Provider: SecretProviderOpsHub, TenantUID: segments[0], SecretUID: segments[2], Version: version}, nil
	case string(SecretProviderKubernetes):
		if parsed.Host != "clusters" || len(segments) != 5 || segments[1] != "namespaces" || segments[3] != "secrets" {
			return CanonicalSecretRef{}, errors.New("invalid kubernetes secret reference path")
		}
		resourceVersion, err := oneQueryValue(query, "resourceVersion")
		if err != nil || len(query) != 1 {
			return CanonicalSecretRef{}, errors.New("kubernetes secret reference requires one resourceVersion")
		}
		return CanonicalSecretRef{
			Provider: SecretProviderKubernetes, ClusterUID: segments[0], Namespace: segments[2],
			Name: segments[4], ResourceVersion: resourceVersion,
		}, nil
	default:
		return CanonicalSecretRef{}, errors.New("unsupported secret reference provider")
	}
}

func canonicalPathSegments(parsed *url.URL) ([]string, error) {
	escaped := strings.TrimPrefix(parsed.EscapedPath(), "/")
	if escaped == "" || strings.HasSuffix(escaped, "/") {
		return nil, errors.New("invalid secret reference path")
	}
	parts := strings.Split(escaped, "/")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		decoded, err := url.PathUnescape(part)
		if err != nil || decoded == "" || decoded == "." || decoded == ".." || strings.ContainsAny(decoded, "/\\") {
			return nil, errors.New("invalid secret reference path segment")
		}
		if url.PathEscape(decoded) != part {
			return nil, errors.New("secret reference path is not canonical")
		}
		result = append(result, decoded)
	}
	return result, nil
}

func oneQueryValue(query url.Values, key string) (string, error) {
	values, ok := query[key]
	if !ok || len(values) != 1 || values[0] == "" {
		return "", errors.New("missing or repeated secret reference version")
	}
	return values[0], nil
}

func (ref CanonicalSecretRef) ValidateScope(scope SecretScope) error {
	switch ref.Provider {
	case SecretProviderOpsHub:
		if ref.TenantUID == "" || ref.TenantUID != scope.TenantUID {
			return errors.New("secret reference tenant is outside the authorized scope")
		}
	case SecretProviderKubernetes:
		if ref.ClusterUID == "" || ref.ClusterUID != scope.ClusterUID || ref.Namespace != scope.Namespace {
			return errors.New("secret reference cluster or namespace is outside the authorized scope")
		}
	default:
		return errors.New("unsupported secret reference provider")
	}
	return nil
}

func (ref CanonicalSecretRef) String() string {
	switch ref.Provider {
	case SecretProviderOpsHub:
		return "opshub-secret://tenants/" + url.PathEscape(ref.TenantUID) + "/secrets/" + url.PathEscape(ref.SecretUID) + "?version=" + url.QueryEscape(ref.Version)
	case SecretProviderKubernetes:
		return "k8s-secret://clusters/" + url.PathEscape(ref.ClusterUID) + "/namespaces/" + url.PathEscape(ref.Namespace) + "/secrets/" + url.PathEscape(ref.Name) + "?resourceVersion=" + url.QueryEscape(ref.ResourceVersion)
	default:
		return ""
	}
}
