// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

const maximumCapabilityCatalogAdminRequestBytes int64 = 64 << 10

type capabilityCatalogAdminUseCase interface {
	CreateRepository(context.Context, k8sservice.CapabilityRepositoryCreateRequest) (k8sservice.CapabilityCatalogRepositoryPayload, error)
	UpdateRepository(context.Context, k8sservice.CapabilityRepositoryUpdateRequest) (k8sservice.CapabilityCatalogRepositoryPayload, error)
	BlockPackageVersion(context.Context, k8sservice.CapabilityPackageVersionStatusRequest) (k8sservice.CapabilityCatalogPackageVersionStatusPayload, error)
	UnblockPackageVersion(context.Context, k8sservice.CapabilityPackageVersionStatusRequest) (k8sservice.CapabilityCatalogPackageVersionStatusPayload, error)
}

type capabilitySecretReferenceOptionsUseCase interface {
	List(context.Context, k8sservice.CapabilitySecretReferenceOptionsQuery) (k8sservice.CapabilitySecretReferenceOptionsPayload, error)
}

// CapabilityCatalogAdminHandler is inert unless both a kind-gated service and
// its dependencies are explicitly injected. The production router may safely
// construct this handler with nil services to expose deterministic fail-closed
// responses without enabling catalog writes.
type CapabilityCatalogAdminHandler struct {
	catalog            capabilityCatalogAdminUseCase
	secretOptions      capabilitySecretReferenceOptionsUseCase
	checkClusterAccess func(context.Context, uint, uint) error
	now                func() time.Time
}

func NewCapabilityCatalogAdminHandler(db *gorm.DB, catalog *k8sservice.CapabilityCatalogAdminService, secretOptions *k8sservice.CapabilitySecretReferenceOptionsService) *CapabilityCatalogAdminHandler {
	return &CapabilityCatalogAdminHandler{
		catalog: catalog, secretOptions: secretOptions,
		checkClusterAccess: func(ctx context.Context, clusterID, userID uint) error {
			return checkCapabilityV2ClusterReadAccess(ctx, db, clusterID, userID)
		},
		now: func() time.Time { return time.Now().UTC() },
	}
}

func newCapabilityCatalogAdminHandlerForTest(catalog capabilityCatalogAdminUseCase, secretOptions capabilitySecretReferenceOptionsUseCase, checkClusterAccess func(context.Context, uint, uint) error, now func() time.Time) *CapabilityCatalogAdminHandler {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &CapabilityCatalogAdminHandler{catalog: catalog, secretOptions: secretOptions, checkClusterAccess: checkClusterAccess, now: now}
}

// CreateRepository handles POST /capability-catalog/repositories?clusterId=.
func (handler *CapabilityCatalogAdminHandler) CreateRepository(c *gin.Context) {
	clusterID, actorID, ok := handler.authorizeCatalogCluster(c, false)
	if !ok {
		return
	}
	if !requireCapabilityCatalogIfNoneMatch(c) {
		return
	}
	var wire capabilityRepositoryCreateTransport
	if err := decodeCapabilityCatalogJSON(c, &wire); err != nil {
		writeCapabilityCatalogDecodeError(c, err)
		return
	}
	input, err := wire.domain()
	if err != nil {
		writeCapabilityCatalogDecodeError(c, err)
		return
	}
	if handler.catalog == nil {
		writeCapabilityCatalogAdminError(c, k8sservice.ErrCapabilityCatalogAdminDisabled)
		return
	}
	request := k8sservice.CapabilityRepositoryCreateRequest{
		CapabilityCatalogAdminMutationRequest: handler.catalogMutationRequest(c, clusterID, actorID),
		IfNoneMatch:                           true, Input: input,
	}
	payload, err := handler.catalog.CreateRepository(c.Request.Context(), request)
	if err != nil {
		writeCapabilityCatalogAdminError(c, err)
		return
	}
	setCapabilityCatalogHeaders(c)
	setCapabilityV2ETag(c, payload.Repository.ETag)
	c.JSON(http.StatusCreated, response.Response{Code: 0, Message: "success", Data: payload, Timestamp: handler.now().Unix()})
}

// UpdateRepository handles PATCH /capability-catalog/repositories/:id?clusterId=.
func (handler *CapabilityCatalogAdminHandler) UpdateRepository(c *gin.Context) {
	clusterID, actorID, ok := handler.authorizeCatalogCluster(c, false)
	if !ok {
		return
	}
	repositoryUID, ok := requireCapabilityV2UID(c, "id", "REPOSITORY_NOT_FOUND", "未找到该能力仓库")
	if !ok {
		return
	}
	etag, ok := requireCapabilityCatalogIfMatch(c)
	if !ok {
		return
	}
	var wire capabilityRepositoryPatchTransport
	if err := decodeCapabilityCatalogJSON(c, &wire); err != nil {
		writeCapabilityCatalogDecodeError(c, err)
		return
	}
	input, err := wire.domain()
	if err != nil {
		writeCapabilityCatalogDecodeError(c, err)
		return
	}
	if handler.catalog == nil {
		writeCapabilityCatalogAdminError(c, k8sservice.ErrCapabilityCatalogAdminDisabled)
		return
	}
	request := k8sservice.CapabilityRepositoryUpdateRequest{
		CapabilityCatalogAdminMutationRequest: handler.catalogMutationRequest(c, clusterID, actorID),
		RepositoryUID:                         repositoryUID, Input: input,
	}
	request.IfMatch = etag
	payload, err := handler.catalog.UpdateRepository(c.Request.Context(), request)
	if err != nil {
		writeCapabilityCatalogAdminError(c, err)
		return
	}
	setCapabilityCatalogHeaders(c)
	setCapabilityV2ETag(c, payload.Repository.ETag)
	c.JSON(http.StatusOK, response.Response{Code: 0, Message: "success", Data: payload, Timestamp: handler.now().Unix()})
}

func (handler *CapabilityCatalogAdminHandler) BlockPackageVersion(c *gin.Context) {
	handler.updatePackageVersionStatus(c, false)
}

func (handler *CapabilityCatalogAdminHandler) UnblockPackageVersion(c *gin.Context) {
	handler.updatePackageVersionStatus(c, true)
}

func (handler *CapabilityCatalogAdminHandler) updatePackageVersionStatus(c *gin.Context, unblock bool) {
	clusterID, actorID, ok := handler.authorizeCatalogCluster(c, false)
	if !ok {
		return
	}
	versionUID, ok := requireCapabilityV2UID(c, "versionId", "PACKAGE_VERSION_NOT_FOUND", "未找到该套件版本")
	if !ok {
		return
	}
	if !requireCapabilityCatalogEmptyBody(c) {
		return
	}
	etag, ok := requireCapabilityCatalogIfMatch(c)
	if !ok {
		return
	}
	if handler.catalog == nil {
		writeCapabilityCatalogAdminError(c, k8sservice.ErrCapabilityCatalogAdminDisabled)
		return
	}
	request := k8sservice.CapabilityPackageVersionStatusRequest{
		CapabilityCatalogAdminMutationRequest: handler.catalogMutationRequest(c, clusterID, actorID), VersionUID: versionUID,
	}
	request.IfMatch = etag
	var payload k8sservice.CapabilityCatalogPackageVersionStatusPayload
	var err error
	if unblock {
		payload, err = handler.catalog.UnblockPackageVersion(c.Request.Context(), request)
	} else {
		payload, err = handler.catalog.BlockPackageVersion(c.Request.Context(), request)
	}
	if err != nil {
		writeCapabilityCatalogAdminError(c, err)
		return
	}
	setCapabilityCatalogHeaders(c)
	setCapabilityV2ETag(c, payload.Version.ETag)
	c.JSON(http.StatusOK, response.Response{Code: 0, Message: "success", Data: payload, Timestamp: handler.now().Unix()})
}

// ListSecretReferenceOptions handles GET /clusters/:clusterId/secret-reference-options.
func (handler *CapabilityCatalogAdminHandler) ListSecretReferenceOptions(c *gin.Context) {
	clusterID, actorID, ok := handler.authorizeCatalogCluster(c, true)
	if !ok {
		return
	}
	if !validateCapabilitySecretOptionQueryKeys(c) {
		writeCapabilityCatalogAdminError(c, k8sservice.ErrCapabilitySecretReferenceOptionsInvalid)
		return
	}
	pageSize := 0
	if raw := strings.TrimSpace(c.Query("pageSize")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			writeCapabilityCatalogAdminError(c, k8sservice.ErrCapabilitySecretReferenceOptionsInvalid)
			return
		}
		pageSize = parsed
	}
	providers := make([]capability.SecretRefProvider, 0, len(c.QueryArray("provider")))
	for _, value := range c.QueryArray("provider") {
		providers = append(providers, capability.SecretRefProvider(strings.TrimSpace(value)))
	}
	if handler.secretOptions == nil {
		writeCapabilityCatalogAdminError(c, k8sservice.ErrCapabilitySecretReferenceOptionsDisabled)
		return
	}
	payload, err := handler.secretOptions.List(c.Request.Context(), k8sservice.CapabilitySecretReferenceOptionsQuery{
		ClusterID: uint64(clusterID), ActorID: uint64(actorID), RepositoryKey: c.Query("repositoryKey"), PackageKey: c.Query("packageKey"),
		Namespace: c.Query("namespace"), Purpose: c.Query("purpose"), Providers: providers, Cursor: c.Query("cursor"), PageSize: pageSize,
	})
	if err != nil {
		writeCapabilityCatalogAdminError(c, err)
		return
	}
	setCapabilityCatalogHeaders(c)
	response.Success(c, payload)
}

func (handler *CapabilityCatalogAdminHandler) authorizeCatalogCluster(c *gin.Context, pathParameter bool) (uint, uint, bool) {
	raw := ""
	if pathParameter {
		raw = strings.TrimSpace(c.Param("clusterId"))
		if raw == "" {
			raw = strings.TrimSpace(c.Param("id"))
		}
	} else {
		query := c.Request.URL.Query()
		values, exists := query["clusterId"]
		if !exists || len(values) != 1 || len(query) != 1 {
			writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_CLUSTER_SCOPE", "目录写操作需要唯一的隔离集群范围", nil)
			return 0, 0, false
		}
		raw = strings.TrimSpace(values[0])
	}
	parsed, ok := parseCapabilityV2ClusterIDValue(c, raw)
	if !ok {
		return 0, 0, false
	}
	actorID, ok := GetCurrentUserID(c)
	if !ok {
		return 0, 0, false
	}
	if handler.checkClusterAccess == nil {
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "CLUSTER_ACCESS_UNAVAILABLE", "暂时无法验证集群读取权限", nil)
		return 0, 0, false
	}
	if err := handler.checkClusterAccess(c.Request.Context(), parsed, actorID); err != nil {
		writeCapabilityV2ClusterAccessError(c, err)
		return 0, 0, false
	}
	setCapabilityCatalogHeaders(c)
	return parsed, actorID, true
}

func (handler *CapabilityCatalogAdminHandler) catalogMutationRequest(c *gin.Context, clusterID, actorID uint) k8sservice.CapabilityCatalogAdminMutationRequest {
	requestID := capabilityCatalogHeaderValue(c, "X-Request-ID")
	if requestID == "" {
		requestID, _ = capability.NewUID()
	}
	trace := capabilityCatalogHeaderValue(c, "X-Trace-ID")
	var traceID *string
	if trace != "" {
		traceID = &trace
	}
	return k8sservice.CapabilityCatalogAdminMutationRequest{
		ClusterID: uint64(clusterID), ActorID: uint64(actorID), ActorName: capabilityCatalogActorName(c, actorID), RequestID: requestID, TraceID: traceID,
	}
}

func decodeCapabilityCatalogJSON(c *gin.Context, target any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maximumCapabilityCatalogAdminRequestBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("catalog request must contain exactly one JSON object")
	}
	return nil
}

func requireCapabilityCatalogIfNoneMatch(c *gin.Context) bool {
	if strings.TrimSpace(c.GetHeader("If-Match")) != "" {
		writeCapabilityCatalogAdminError(c, k8sservice.ErrCapabilityCatalogAdminInvalidETag)
		return false
	}
	value := strings.TrimSpace(c.GetHeader("If-None-Match"))
	if value == "" {
		writeCapabilityCatalogAdminError(c, k8sservice.ErrCapabilityCatalogAdminETagRequired)
		return false
	}
	if value != "*" {
		writeCapabilityCatalogAdminError(c, k8sservice.ErrCapabilityCatalogAdminInvalidETag)
		return false
	}
	return true
}

func requireCapabilityCatalogIfMatch(c *gin.Context) (string, bool) {
	if strings.TrimSpace(c.GetHeader("If-None-Match")) != "" {
		writeCapabilityCatalogAdminError(c, k8sservice.ErrCapabilityCatalogAdminInvalidETag)
		return "", false
	}
	header := strings.TrimSpace(c.GetHeader("If-Match"))
	if header == "" {
		writeCapabilityCatalogAdminError(c, k8sservice.ErrCapabilityCatalogAdminETagRequired)
		return "", false
	}
	value, err := capability.ParseIfMatch(header)
	if err != nil {
		writeCapabilityCatalogAdminError(c, k8sservice.ErrCapabilityCatalogAdminInvalidETag)
		return "", false
	}
	return value, true
}

func requireCapabilityCatalogEmptyBody(c *gin.Context) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16)
	data, err := io.ReadAll(c.Request.Body)
	if err != nil {
		writeCapabilityCatalogDecodeError(c, err)
		return false
	}
	if strings.TrimSpace(string(data)) != "" {
		writeCapabilityCatalogAdminError(c, k8sservice.ErrCapabilityCatalogAdminInvalid)
		return false
	}
	return true
}

func validateCapabilitySecretOptionQueryKeys(c *gin.Context) bool {
	allowed := map[string]struct{}{"repositoryKey": {}, "packageKey": {}, "namespace": {}, "purpose": {}, "provider": {}, "cursor": {}, "pageSize": {}}
	for key, values := range c.Request.URL.Query() {
		if _, ok := allowed[key]; !ok || key != "provider" && len(values) != 1 {
			return false
		}
	}
	return true
}

func writeCapabilityCatalogDecodeError(c *gin.Context, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeCapabilityV2Error(c, http.StatusRequestEntityTooLarge, "CATALOG_REQUEST_TOO_LARGE", "目录管理请求超过大小限制", nil)
		return
	}
	writeCapabilityCatalogAdminError(c, k8sservice.ErrCapabilityCatalogAdminInvalid)
}

func writeCapabilityCatalogAdminError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, k8sservice.ErrCapabilityCatalogAdminDisabled), errors.Is(err, k8sservice.ErrCapabilitySecretReferenceOptionsDisabled):
		writeCapabilityV2Error(c, http.StatusForbidden, "MANAGED_WRITES_DISABLED", "目录管理仅对隔离 kind 集群的精确允许范围开放", nil)
	case errors.Is(err, k8sservice.ErrCapabilityCatalogAdminInlineSecret):
		writeCapabilityV2Error(c, http.StatusBadRequest, "INLINE_SECRET_MATERIAL_FORBIDDEN", "请求中不得包含 Secret 明文，请使用版本固定的 SecretRef", nil)
	case errors.Is(err, k8sservice.ErrCapabilityCatalogAdminInvalid), errors.Is(err, k8sservice.ErrCapabilitySecretReferenceOptionsInvalid):
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_CATALOG_REQUEST", "目录管理请求无效", nil)
	case errors.Is(err, k8sservice.ErrCapabilityCatalogAdminETagRequired):
		writeCapabilityV2Error(c, http.StatusPreconditionRequired, "ETAG_REQUIRED", "该操作需要资源版本前置条件", nil)
	case errors.Is(err, k8sservice.ErrCapabilityCatalogAdminInvalidETag):
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_ETAG", "资源版本 Header 格式无效", nil)
	case errors.Is(err, k8sservice.ErrCapabilityCatalogAdminETagMismatch):
		writeCapabilityV2Error(c, http.StatusPreconditionFailed, "ETAG_MISMATCH", "目录资源已变化，请刷新后重试", nil)
	case errors.Is(err, k8sservice.ErrCapabilityCatalogAdminAlreadyExists):
		writeCapabilityV2Error(c, http.StatusPreconditionFailed, "RESOURCE_ALREADY_EXISTS", "该目录资源已存在", nil)
	case errors.Is(err, k8sservice.ErrCapabilityCatalogAdminStateConflict), errors.Is(err, k8sservice.ErrCapabilityCatalogAdminRepositorySyncActive):
		writeCapabilityV2Error(c, http.StatusConflict, "CATALOG_STATE_CONFLICT", "目录资源当前状态不允许该操作", nil)
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeCapabilityV2Error(c, http.StatusNotFound, "CATALOG_RESOURCE_NOT_FOUND", "未找到该目录资源", nil)
	case errors.Is(err, capability.ErrProductAccessDenied), errors.Is(err, capability.ErrKubernetesAccessDenied):
		writeCapabilityV2Error(c, http.StatusForbidden, "CATALOG_ACCESS_DENIED", "当前 Actor 或 Executor 无权执行该目录操作", nil)
	case errors.Is(err, k8sservice.ErrCapabilitySecretReferenceOptionsUnavailable), errors.Is(err, k8sservice.ErrCapabilityV2ProjectionInvalid):
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "CATALOG_RESPONSE_UNSAFE", "目录数据暂时无法安全展示", nil)
	default:
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "CATALOG_ADMIN_UNAVAILABLE", "目录管理服务暂时不可用", nil)
	}
}

func setCapabilityCatalogHeaders(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Header("X-Content-Type-Options", "nosniff")
}

func capabilityCatalogActorName(c *gin.Context, actorID uint) string {
	for _, key := range []string{"username", "user_name", "display_name"} {
		if value, exists := c.Get(key); exists {
			if name, ok := value.(string); ok && strings.TrimSpace(name) != "" {
				return strings.TrimSpace(name)
			}
		}
	}
	return strconv.FormatUint(uint64(actorID), 10)
}

func capabilityCatalogHeaderValue(c *gin.Context, name string) string {
	value := strings.TrimSpace(c.GetHeader(name))
	if len(value) > 120 || strings.ContainsAny(value, "\x00\r\n") {
		return ""
	}
	return value
}
