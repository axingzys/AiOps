// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package server

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	datarepository "github.com/ydcloud-dy/opshub/plugins/kubernetes/data/repository"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

type capabilityV2ReadUseCase interface {
	ListInstallations(context.Context, uint64, capability.ListQuery) (capability.PagedInstallationPayload, error)
	GetInstallation(context.Context, uint64, string) (capability.InstallationDetailPayload, error)
	ListInstallationRevisions(context.Context, uint64, string, capability.ListQuery) (capability.PagedRevisionPayload, error)
	GetInstallationRevision(context.Context, uint64, string, string) (capability.RevisionDetailPayload, error)
	GetInstallationRecoveryHold(context.Context, uint64, string) (capability.RecoveryHoldPayload, error)
	GetInstallationDiff(context.Context, uint64, string) (capability.InstallationDiffPayload, error)
	ListOperations(context.Context, uint64, capability.ListQuery) (capability.PagedOperationPayload, error)
	GetOperation(context.Context, uint64, string) (capability.OperationDetail, error)
	ListIntegrations(context.Context, uint64, capability.ListQuery) (capability.PagedIntegrationPayload, error)
	GetIntegration(context.Context, uint64, string) (capability.IntegrationDetailPayload, error)
	ListPackages(context.Context, capability.ListQuery) (k8sservice.PagedPackagePayload, error)
	GetPackage(context.Context, string) (k8sservice.PackageDetailPayload, error)
	ListPackageVersions(context.Context, string, capability.ListQuery) (k8sservice.PagedPackageVersionPayload, error)
	GetPackageVersion(context.Context, string, string) (k8sservice.PackageVersionDetailPayload, error)
	ListRepositories(context.Context, capability.ListQuery) (k8sservice.PagedRepositoryPayload, error)
}

type CapabilityV2ReadHandler struct {
	reader             capabilityV2ReadUseCase
	checkClusterAccess func(context.Context, uint, uint) error
	checkProductAccess func(context.Context, uint) error
}

var errCapabilityV2ClusterReadDenied = errors.New("capability-v2 cluster read access denied")

func NewCapabilityV2ReadHandler(db *gorm.DB, clusterService *k8sservice.ClusterService) *CapabilityV2ReadHandler {
	store := datarepository.NewCapabilityV2ReadRepository(db)
	reader := k8sservice.NewCapabilityV2ReadService(store)
	return &CapabilityV2ReadHandler{
		reader: reader,
		checkClusterAccess: func(ctx context.Context, clusterID, userID uint) error {
			return checkCapabilityV2ClusterReadAccess(ctx, db, clusterID, userID)
		},
		checkProductAccess: func(ctx context.Context, userID uint) error {
			return checkCapabilityV2ProductReadAccess(ctx, db, userID)
		},
	}
}

func newCapabilityV2ReadHandlerForTest(
	reader capabilityV2ReadUseCase,
	checkClusterAccess func(context.Context, uint, uint) error,
) *CapabilityV2ReadHandler {
	return &CapabilityV2ReadHandler{
		reader: reader, checkClusterAccess: checkClusterAccess,
		checkProductAccess: func(context.Context, uint) error { return nil },
	}
}

func (h *CapabilityV2ReadHandler) ListInstallations(c *gin.Context) {
	clusterID, ok := h.authorizeClusterRequest(c)
	if !ok {
		return
	}
	query, ok := parseCapabilityV2ReadQuery(c, capability.InstallationQuerySpec)
	if !ok {
		return
	}
	payload, err := h.reader.ListInstallations(c.Request.Context(), uint64(clusterID), query)
	if err != nil {
		writeCapabilityV2ReadServiceError(c, err, "INSTALLATIONS_UNAVAILABLE", "安装实例暂时无法读取")
		return
	}
	response.Success(c, payload)
}

func (h *CapabilityV2ReadHandler) GetInstallation(c *gin.Context) {
	clusterID, ok := h.authorizeClusterRequest(c)
	if !ok {
		return
	}
	uid, ok := requireCapabilityV2UID(c, "installationId", "INSTALLATION_NOT_FOUND", "未找到该安装实例")
	if !ok {
		return
	}
	payload, err := h.reader.GetInstallation(c.Request.Context(), uint64(clusterID), uid)
	if err != nil {
		writeCapabilityV2ReadServiceError(c, err, "INSTALLATION_NOT_FOUND", "未找到该安装实例")
		return
	}
	setCapabilityV2ETag(c, payload.Installation.ETag)
	response.Success(c, payload)
}

func (h *CapabilityV2ReadHandler) ListInstallationRevisions(c *gin.Context) {
	clusterID, ok := h.authorizeClusterRequest(c)
	if !ok {
		return
	}
	installationUID, ok := requireCapabilityV2UID(c, "installationId", "INSTALLATION_NOT_FOUND", "未找到该安装实例")
	if !ok {
		return
	}
	query, ok := parseCapabilityV2ReadQuery(c, capability.RevisionQuerySpec)
	if !ok {
		return
	}
	payload, err := h.reader.ListInstallationRevisions(c.Request.Context(), uint64(clusterID), installationUID, query)
	if err != nil {
		writeCapabilityV2ReadServiceError(c, err, "INSTALLATION_NOT_FOUND", "未找到该安装实例")
		return
	}
	response.Success(c, payload)
}

func (h *CapabilityV2ReadHandler) GetInstallationRevision(c *gin.Context) {
	clusterID, ok := h.authorizeClusterRequest(c)
	if !ok {
		return
	}
	installationUID, ok := requireCapabilityV2UID(c, "installationId", "INSTALLATION_NOT_FOUND", "未找到该安装实例")
	if !ok {
		return
	}
	revisionUID, ok := requireCapabilityV2UID(c, "revisionId", "REVISION_NOT_FOUND", "未找到该安装修订")
	if !ok {
		return
	}
	payload, err := h.reader.GetInstallationRevision(c.Request.Context(), uint64(clusterID), installationUID, revisionUID)
	if err != nil {
		writeCapabilityV2ReadServiceError(c, err, "REVISION_NOT_FOUND", "未找到该安装修订")
		return
	}
	response.Success(c, payload)
}

func (h *CapabilityV2ReadHandler) GetInstallationRecoveryHold(c *gin.Context) {
	clusterID, ok := h.authorizeClusterRequest(c)
	if !ok {
		return
	}
	installationUID, ok := requireCapabilityV2UID(c, "installationId", "INSTALLATION_NOT_FOUND", "未找到该安装实例")
	if !ok {
		return
	}
	payload, err := h.reader.GetInstallationRecoveryHold(c.Request.Context(), uint64(clusterID), installationUID)
	if err != nil {
		writeCapabilityV2ReadServiceError(c, err, "INSTALLATION_NOT_FOUND", "未找到该安装实例")
		return
	}
	response.Success(c, payload)
}

func (h *CapabilityV2ReadHandler) GetInstallationDiff(c *gin.Context) {
	clusterID, ok := h.authorizeClusterRequest(c)
	if !ok {
		return
	}
	installationUID, ok := requireCapabilityV2UID(c, "installationId", "INSTALLATION_NOT_FOUND", "未找到该安装实例")
	if !ok {
		return
	}
	payload, err := h.reader.GetInstallationDiff(c.Request.Context(), uint64(clusterID), installationUID)
	if err != nil {
		writeCapabilityV2ReadServiceError(c, err, "INSTALLATION_NOT_FOUND", "未找到该安装实例")
		return
	}
	response.Success(c, payload)
}

func (h *CapabilityV2ReadHandler) ListOperations(c *gin.Context) {
	clusterID, ok := h.authorizeClusterRequest(c)
	if !ok {
		return
	}
	query, ok := parseCapabilityV2ReadQuery(c, capability.OperationQuerySpec)
	if !ok {
		return
	}
	payload, err := h.reader.ListOperations(c.Request.Context(), uint64(clusterID), query)
	if err != nil {
		writeCapabilityV2ReadServiceError(c, err, "OPERATIONS_UNAVAILABLE", "操作记录暂时无法读取")
		return
	}
	response.Success(c, payload)
}

func (h *CapabilityV2ReadHandler) GetOperation(c *gin.Context) {
	clusterID, ok := h.authorizeClusterRequest(c)
	if !ok {
		return
	}
	uid, ok := requireCapabilityV2UID(c, "operationId", "OPERATION_NOT_FOUND", "未找到该操作记录")
	if !ok {
		return
	}
	payload, err := h.reader.GetOperation(c.Request.Context(), uint64(clusterID), uid)
	if err != nil {
		writeCapabilityV2ReadServiceError(c, err, "OPERATION_NOT_FOUND", "未找到该操作记录")
		return
	}
	response.Success(c, payload)
}

func (h *CapabilityV2ReadHandler) ListIntegrations(c *gin.Context) {
	clusterID, ok := h.authorizeClusterRequest(c)
	if !ok {
		return
	}
	query, ok := parseCapabilityV2ReadQuery(c, integrationReadQuerySpec)
	if !ok {
		return
	}
	payload, err := h.reader.ListIntegrations(c.Request.Context(), uint64(clusterID), query)
	if err != nil {
		writeCapabilityV2ReadServiceError(c, err, "INTEGRATIONS_UNAVAILABLE", "外部集成暂时无法读取")
		return
	}
	response.Success(c, payload)
}

func (h *CapabilityV2ReadHandler) GetIntegration(c *gin.Context) {
	clusterID, ok := h.authorizeClusterRequest(c)
	if !ok {
		return
	}
	key := strings.ToLower(strings.TrimSpace(c.Param("integrationKey")))
	if !capabilityV2KeyPattern.MatchString(key) {
		writeCapabilityV2Error(c, http.StatusNotFound, "INTEGRATION_NOT_FOUND", "未找到该外部集成", nil)
		return
	}
	payload, err := h.reader.GetIntegration(c.Request.Context(), uint64(clusterID), key)
	if err != nil {
		writeCapabilityV2ReadServiceError(c, err, "INTEGRATION_NOT_FOUND", "未找到该外部集成")
		return
	}
	setCapabilityV2ETag(c, payload.Binding.ETag)
	response.Success(c, payload)
}

func (h *CapabilityV2ReadHandler) ListPackages(c *gin.Context) {
	if !h.authorizeProductRequest(c) {
		return
	}
	setCapabilityV2ReadHeaders(c)
	query, ok := parseCapabilityV2ReadQuery(c, packageReadQuerySpec)
	if !ok {
		return
	}
	if !h.authorizeOptionalPackageCluster(c, query) {
		return
	}
	payload, err := h.reader.ListPackages(c.Request.Context(), query)
	if err != nil {
		writeCapabilityV2ReadServiceError(c, err, "PACKAGES_UNAVAILABLE", "套件目录暂时无法读取")
		return
	}
	response.Success(c, payload)
}

func (h *CapabilityV2ReadHandler) GetPackage(c *gin.Context) {
	if !h.authorizeProductRequest(c) {
		return
	}
	setCapabilityV2ReadHeaders(c)
	packageKey, ok := requireCapabilityV2Key(c, "packageKey", "PACKAGE_NOT_FOUND", "未找到该套件")
	if !ok {
		return
	}
	payload, err := h.reader.GetPackage(c.Request.Context(), packageKey)
	if err != nil {
		writeCapabilityV2ReadServiceError(c, err, "PACKAGE_NOT_FOUND", "未找到该套件")
		return
	}
	response.Success(c, payload)
}

func (h *CapabilityV2ReadHandler) ListPackageVersions(c *gin.Context) {
	if !h.authorizeProductRequest(c) {
		return
	}
	setCapabilityV2ReadHeaders(c)
	packageKey, ok := requireCapabilityV2Key(c, "packageKey", "PACKAGE_NOT_FOUND", "未找到该套件")
	if !ok {
		return
	}
	query, ok := parseCapabilityV2ReadQuery(c, packageVersionReadQuerySpec)
	if !ok {
		return
	}
	payload, err := h.reader.ListPackageVersions(c.Request.Context(), packageKey, query)
	if err != nil {
		writeCapabilityV2ReadServiceError(c, err, "PACKAGE_NOT_FOUND", "未找到该套件或版本目录")
		return
	}
	response.Success(c, payload)
}

func (h *CapabilityV2ReadHandler) GetPackageVersion(c *gin.Context) {
	if !h.authorizeProductRequest(c) {
		return
	}
	setCapabilityV2ReadHeaders(c)
	packageKey, ok := requireCapabilityV2Key(c, "packageKey", "PACKAGE_NOT_FOUND", "未找到该套件")
	if !ok {
		return
	}
	version := strings.TrimSpace(c.Param("version"))
	if version == "" || len(version) > 128 || strings.ContainsAny(version, "\x00\r\n") {
		writeCapabilityV2Error(c, http.StatusNotFound, "PACKAGE_VERSION_NOT_FOUND", "未找到该套件版本", nil)
		return
	}
	payload, err := h.reader.GetPackageVersion(c.Request.Context(), packageKey, version)
	if err != nil {
		writeCapabilityV2ReadServiceError(c, err, "PACKAGE_VERSION_NOT_FOUND", "未找到该套件版本")
		return
	}
	setCapabilityV2ETag(c, payload.Version.ETag)
	response.Success(c, payload)
}

func (h *CapabilityV2ReadHandler) ListRepositories(c *gin.Context) {
	if !h.authorizeProductRequest(c) {
		return
	}
	setCapabilityV2ReadHeaders(c)
	query, ok := parseCapabilityV2ReadQuery(c, repositoryReadQuerySpec)
	if !ok {
		return
	}
	payload, err := h.reader.ListRepositories(c.Request.Context(), query)
	if err != nil {
		writeCapabilityV2ReadServiceError(c, err, "REPOSITORIES_UNAVAILABLE", "仓库目录暂时无法读取")
		return
	}
	response.Success(c, payload)
}

var capabilityV2UIDPattern = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)
var capabilityV2KeyPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]{0,118}[a-z0-9])?$`)

var integrationReadQuerySpec = capability.QuerySpec{
	ArrayEnums: map[string]map[string]struct{}{
		"bindingStatus": enumValues("Bound", "Unbound"),
		"health":        enumValues("Healthy", "Progressing", "Degraded", "Suspended", "Unknown"),
		"freshness":     enumValues("Fresh", "Stale", "Unknown"),
	},
	Scalars:     enumValues("integrationKey"),
	SortFields:  enumValues("integrationKey", "updatedAt", "id"),
	DefaultSort: []capability.SortField{{Field: "integrationKey", Direction: "asc"}, {Field: "id", Direction: "asc"}},
}

var packageReadQuerySpec = capability.QuerySpec{
	ArrayEnums: map[string]map[string]struct{}{
		"status":        enumValues("Active", "Deprecated", "Blocked"),
		"compatibility": enumValues("Compatible", "Incompatible", "Unknown"),
		"stability":     enumValues("stable", "beta", "experimental"),
	},
	Scalars:     enumValues("repositoryId", "clusterId"),
	SortFields:  enumValues("packageKey", "displayName", "updatedAt", "id"),
	DefaultSort: []capability.SortField{{Field: "packageKey", Direction: "asc"}, {Field: "id", Direction: "asc"}},
}

var packageVersionReadQuerySpec = capability.QuerySpec{
	ArrayEnums: map[string]map[string]struct{}{
		"status":          enumValues("Active", "Deprecated", "Blocked"),
		"signatureStatus": enumValues("Verified", "Unverified", "Failed", "Unavailable"),
	},
	SortFields:  enumValues("publishedAt", "version", "id"),
	DefaultSort: []capability.SortField{{Field: "publishedAt", Direction: "desc"}, {Field: "id", Direction: "desc"}},
}

var repositoryReadQuerySpec = capability.QuerySpec{
	ArrayEnums: map[string]map[string]struct{}{
		"repositoryType": enumValues("helm-http", "helm-oci"),
		"syncStatus":     enumValues("NeverSynced", "Syncing", "Ready", "Failed"),
	},
	Booleans:    enumValues("enabled"),
	SortFields:  enumValues("repositoryKey", "updatedAt", "id"),
	DefaultSort: []capability.SortField{{Field: "repositoryKey", Direction: "asc"}, {Field: "id", Direction: "asc"}},
}

func (h *CapabilityV2ReadHandler) authorizeClusterRequest(c *gin.Context) (uint, bool) {
	setCapabilityV2ReadHeaders(c)
	clusterID, ok := parseCapabilityV2ClusterIDParam(c, "id")
	if !ok {
		return 0, false
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return 0, false
	}
	if h.checkClusterAccess == nil {
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "CLUSTER_ACCESS_UNAVAILABLE", "暂时无法验证集群读取权限", nil)
		return 0, false
	}
	if err := h.checkClusterAccess(c.Request.Context(), clusterID, userID); err != nil {
		writeCapabilityV2ClusterAccessError(c, err)
		return 0, false
	}
	return clusterID, true
}

func (h *CapabilityV2ReadHandler) authorizeProductRequest(c *gin.Context) bool {
	setCapabilityV2ReadHeaders(c)
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return false
	}
	if h.checkProductAccess == nil {
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "PRODUCT_ACCESS_UNAVAILABLE", "暂时无法验证套件中心读取权限", nil)
		return false
	}
	if err := h.checkProductAccess(c.Request.Context(), userID); err != nil {
		writeCapabilityV2ProductAccessError(c, err)
		return false
	}
	return true
}

// checkCapabilityV2ClusterReadAccess deliberately uses only the control-plane
// database. GetClientsetForUser can mint a ServiceAccount token on a cache miss;
// invoking it from these read-model endpoints would turn a GET into a hidden
// Kubernetes write.
func checkCapabilityV2ClusterReadAccess(ctx context.Context, db *gorm.DB, clusterID, userID uint) error {
	if db == nil {
		return errors.New("database is not configured")
	}
	var clusterCount int64
	if err := db.WithContext(ctx).Table("k8s_clusters").Where("id = ? AND is_deleted = 0", clusterID).Count(&clusterCount).Error; err != nil {
		return err
	}
	if clusterCount == 0 {
		return errCapabilityV2ClusterReadDenied
	}
	principal, err := resolveCapabilityV2ProductPrincipal(ctx, db, userID)
	if err != nil {
		return err
	}
	if principal.platformAdmin {
		return nil
	}

	var credentialCount int64
	if err := db.WithContext(ctx).Table("k8s_user_kube_configs").
		Where("cluster_id = ? AND user_id = ? AND is_active = 1", clusterID, userID).
		Count(&credentialCount).Error; err != nil {
		return err
	}
	if credentialCount > 0 {
		return nil
	}

	var roleBindingCount int64
	if err := db.WithContext(ctx).Table("k8s_user_role_bindings").
		Where("cluster_id = ? AND user_id = ?", clusterID, userID).
		Count(&roleBindingCount).Error; err != nil {
		return err
	}
	if roleBindingCount > 0 {
		return nil
	}
	return errCapabilityV2ClusterReadDenied
}

// checkCapabilityWorkbenchClusterWideReadAccess is intentionally stricter than catalog
// access. The workbenches execute through a shared cluster-wide observer, so an
// actor kubeconfig or a namespaced Role/RoleBinding must never be treated as
// authority to see every namespace. Non-platform administrators need one of the
// exact, controlled cluster-wide ClusterRole grants below.
func checkCapabilityWorkbenchClusterWideReadAccess(ctx context.Context, db *gorm.DB, clusterID, userID uint) error {
	if db == nil {
		return errors.New("database is not configured")
	}
	var clusterCount int64
	if err := db.WithContext(ctx).Table("k8s_clusters").Where("id = ? AND is_deleted = 0", clusterID).Count(&clusterCount).Error; err != nil {
		return err
	}
	if clusterCount == 0 {
		return errCapabilityV2ClusterReadDenied
	}
	principal, err := resolveCapabilityV2ProductPrincipal(ctx, db, userID)
	if err != nil {
		return err
	}
	if principal.platformAdmin {
		return nil
	}

	var grants []struct {
		RoleType string `gorm:"column:role_type"`
		RoleName string `gorm:"column:role_name"`
	}
	var credentialCount int64
	if err := db.WithContext(ctx).Table("k8s_user_kube_configs").
		Where("cluster_id = ? AND user_id = ? AND is_active = 1 AND revoked_at IS NULL AND service_account <> ''", clusterID, userID).
		Count(&credentialCount).Error; err != nil {
		return err
	}
	if credentialCount != 1 {
		return errCapabilityV2ClusterReadDenied
	}
	if err := db.WithContext(ctx).Table("k8s_user_role_bindings").
		Select("role_type, role_name").
		Where("cluster_id = ? AND user_id = ? AND role_namespace = ''", clusterID, userID).
		Find(&grants).Error; err != nil {
		return err
	}
	allowedClusterRoles := map[string]struct{}{
		"cluster-viewer":           {},
		"cluster-owner":            {},
		"cluster-admin":            {},
		"opshub-v2-cluster-admin":  {},
		"opshub-v2-cluster-viewer": {},
	}
	for _, grant := range grants {
		if grant.RoleType != "ClusterRole" {
			continue
		}
		if _, allowed := allowedClusterRoles[grant.RoleName]; allowed {
			return nil
		}
	}
	return errCapabilityV2ClusterReadDenied
}

func checkCapabilityV2ProductReadAccess(ctx context.Context, db *gorm.DB, userID uint) error {
	if db == nil {
		return errors.New("database is not configured")
	}
	_, err := resolveCapabilityV2ProductPrincipal(ctx, db, userID)
	return err
}

type capabilityV2ProductPrincipal struct {
	platformAdmin bool
}

func resolveCapabilityV2ProductPrincipal(ctx context.Context, db *gorm.DB, userID uint) (capabilityV2ProductPrincipal, error) {
	if db == nil || userID == 0 {
		return capabilityV2ProductPrincipal{}, errCapabilityV2ClusterReadDenied
	}

	var principal struct {
		Username string `gorm:"column:username"`
	}
	result := db.WithContext(ctx).Table("sys_user").
		Select("username").
		Where("id = ? AND status = 1 AND deleted_at IS NULL", userID).
		Limit(1).
		Scan(&principal)
	if result.Error != nil {
		return capabilityV2ProductPrincipal{}, result.Error
	}
	if result.RowsAffected != 1 {
		return capabilityV2ProductPrincipal{}, errCapabilityV2ClusterReadDenied
	}

	var roleCodes []string
	if err := db.WithContext(ctx).Table("sys_role AS roles").
		Select("roles.code").
		Joins("JOIN sys_user_role AS memberships ON memberships.role_id = roles.id").
		Where("memberships.user_id = ? AND roles.status = 1 AND roles.deleted_at IS NULL", userID).
		Order("roles.code ASC").
		Pluck("roles.code", &roleCodes).Error; err != nil {
		return capabilityV2ProductPrincipal{}, err
	}
	productRole := false
	platformAdmin := false
	for _, roleCode := range roleCodes {
		switch strings.ToLower(strings.TrimSpace(roleCode)) {
		case "admin", "platform-admin", "k8s-platform-admin":
			productRole = true
			platformAdmin = true
		case "k8s-viewer", "k8s-installer", "k8s-operator", "k8s-catalog-admin":
			productRole = true
		}
	}
	if platformAdmin {
		productRole = true
	}
	if !productRole {
		return capabilityV2ProductPrincipal{}, errCapabilityV2ClusterReadDenied
	}
	return capabilityV2ProductPrincipal{platformAdmin: platformAdmin}, nil
}

func (h *CapabilityV2ReadHandler) authorizeOptionalPackageCluster(c *gin.Context, query capability.ListQuery) bool {
	values := query.Filters["clusterId"]
	if len(values) == 0 {
		return true
	}
	if len(values) != 1 {
		writeCapabilityV2QueryError(c, &capability.QueryError{Field: "clusterId", Value: strings.Join(values, ",")})
		return false
	}
	parsed, err := strconv.ParseUint(values[0], 10, 64)
	if err != nil || parsed == 0 || parsed > uint64(^uint(0)) {
		writeCapabilityV2QueryError(c, &capability.QueryError{Field: "clusterId", Value: values[0]})
		return false
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return false
	}
	if h.checkClusterAccess == nil {
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "CLUSTER_ACCESS_UNAVAILABLE", "暂时无法验证集群读取权限", nil)
		return false
	}
	if err := h.checkClusterAccess(c.Request.Context(), uint(parsed), userID); err != nil {
		writeCapabilityV2ClusterAccessError(c, err)
		return false
	}
	return true
}

func parseCapabilityV2ReadQuery(c *gin.Context, spec capability.QuerySpec) (capability.ListQuery, bool) {
	setCapabilityV2ReadHeaders(c)
	query, err := capability.ParseListQuery(c.Request.URL.Query(), spec)
	if err != nil {
		writeCapabilityV2QueryError(c, err)
		return capability.ListQuery{}, false
	}
	return query, true
}

func requireCapabilityV2UID(c *gin.Context, param, code, message string) (string, bool) {
	value := strings.ToUpper(strings.TrimSpace(c.Param(param)))
	if !capabilityV2UIDPattern.MatchString(value) {
		writeCapabilityV2Error(c, http.StatusNotFound, code, message, nil)
		return "", false
	}
	return value, true
}

func requireCapabilityV2Key(c *gin.Context, param, code, message string) (string, bool) {
	value := strings.ToLower(strings.TrimSpace(c.Param(param)))
	if !capabilityV2KeyPattern.MatchString(value) {
		writeCapabilityV2Error(c, http.StatusNotFound, code, message, nil)
		return "", false
	}
	return value, true
}

func writeCapabilityV2ReadServiceError(c *gin.Context, err error, notFoundCode, notFoundMessage string) {
	switch {
	case errors.As(err, new(*capability.QueryError)):
		writeCapabilityV2QueryError(c, err)
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeCapabilityV2Error(c, http.StatusNotFound, notFoundCode, notFoundMessage, nil)
	case errors.Is(err, k8sservice.ErrCapabilityV2ProjectionInvalid):
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "CAPABILITY_PROJECTION_INVALID", "只读数据暂时无法安全展示", nil)
	default:
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "CAPABILITY_READ_UNAVAILABLE", "集群能力数据暂时无法读取", nil)
	}
}

func writeCapabilityV2ClusterAccessError(c *gin.Context, err error) {
	if errors.Is(err, errCapabilityV2ClusterReadDenied) {
		writeCapabilityV2Error(c, http.StatusForbidden, "CLUSTER_ACCESS_DENIED", "当前用户无权读取该集群的能力数据", nil)
		return
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "尚未申请") || strings.Contains(lower, "forbidden") ||
		strings.Contains(lower, "unauthorized") || strings.Contains(lower, "permission") || strings.Contains(lower, "权限") {
		writeCapabilityV2Error(c, http.StatusForbidden, "CLUSTER_ACCESS_DENIED", "当前用户无权读取该集群的能力数据", nil)
		return
	}
	writeCapabilityV2Error(c, http.StatusServiceUnavailable, "CLUSTER_ACCESS_UNAVAILABLE", "暂时无法验证集群读取权限", nil)
}

func writeCapabilityV2ProductAccessError(c *gin.Context, err error) {
	if errors.Is(err, errCapabilityV2ClusterReadDenied) {
		writeCapabilityV2Error(c, http.StatusForbidden, "PRODUCT_ACCESS_DENIED", "当前用户无权读取套件中心数据", nil)
		return
	}
	writeCapabilityV2Error(c, http.StatusServiceUnavailable, "PRODUCT_ACCESS_UNAVAILABLE", "暂时无法验证套件中心读取权限", nil)
}

func setCapabilityV2ReadHeaders(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
}

func setCapabilityV2ETag(c *gin.Context, token string) {
	if quoted, err := capability.QuoteETag(token); err == nil {
		c.Header("ETag", quoted)
	}
}

func enumValues(values ...string) map[string]struct{} {
	result := make(map[string]struct{}, len(values))
	for _, value := range values {
		result[value] = struct{}{}
	}
	return result
}
