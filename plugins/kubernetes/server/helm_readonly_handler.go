package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"gorm.io/gorm"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/kubernetes"
)

type HelmReadonlyHandler struct {
	resolveClient func(context.Context, uint, uint) (kubernetes.Interface, error)
	service       *service.HelmReadonlyService
}

func NewHelmReadonlyHandler(clusters *service.ClusterService) *HelmReadonlyHandler {
	return &HelmReadonlyHandler{
		resolveClient: func(ctx context.Context, clusterID, userID uint) (kubernetes.Interface, error) {
			return clusters.GetClientsetForUser(ctx, clusterID, userID)
		},
		service: service.NewHelmReadonlyService(),
	}
}

// registerHelmReadonlyRoutes exposes existing business Releases independently of
// the retired capability center. No installation or lifecycle writes are wired.
func registerHelmReadonlyRoutes(router *gin.RouterGroup, clusters *service.ClusterService, _ ...*gorm.DB) {
	handler := NewHelmReadonlyHandler(clusters)
	releases := router.Group("/clusters/:id/helm/releases")
	releases.GET("", handler.List)
	releases.GET("/:namespace/:name", handler.Detail)
	releases.GET("/:namespace/:name/history", handler.History)
}

func (h *HelmReadonlyHandler) List(c *gin.Context)    { h.read(c, "list") }
func (h *HelmReadonlyHandler) Detail(c *gin.Context)  { h.read(c, "detail") }
func (h *HelmReadonlyHandler) History(c *gin.Context) { h.read(c, "history") }

func (h *HelmReadonlyHandler) read(c *gin.Context, mode string) {
	c.Header("Cache-Control", "no-store")
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	query := service.HelmReadonlyQuery{Namespace: c.Query("namespace"), Storage: c.Query("storage")}
	if mode != "list" {
		query.Namespace, query.Name = c.Param("namespace"), c.Param("name")
	}
	if raw := c.Query("revision"); raw != "" {
		revision, err := strconv.Atoi(raw)
		if err != nil || revision <= 0 || mode != "detail" {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "修订号仅支持详情查询中的正整数"})
			return
		}
		query.Revision = revision
	}
	if err := query.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	// User clients are resolved for every request. Kubernetes list permissions
	// remain authoritative, including for explicitly scoped namespace readers.
	client, err := h.resolveClient(ctx, clusterID, userID)
	if err != nil {
		if errors.Is(err, service.ErrClusterAccessDenied) {
			c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "没有目标集群的有效访问授权"})
		} else {
			c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "无法取得目标集群的用户凭据，请检查授权与凭据状态"})
		}
		return
	}
	var data any
	switch mode {
	case "list":
		data, err = h.service.List(ctx, client, query)
	case "detail":
		data, err = h.service.Detail(ctx, client, query)
	case "history":
		data, err = h.service.History(ctx, client, query)
	}
	if err != nil {
		writeHelmReadonlyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": data})
}

func writeHelmReadonlyError(c *gin.Context, err error) {
	status, message := http.StatusBadGateway, "读取 Helm 记录失败，请检查集群连接与存储状态"
	switch {
	case apierrors.IsForbidden(err):
		status, message = http.StatusForbidden, "无权读取 Helm 存储记录，请选择具有 Secret/ConfigMap 读取权限的命名空间"
	case apierrors.IsUnauthorized(err):
		status, message = http.StatusUnauthorized, "集群用户凭据无效，请重新申请访问凭据"
	case errors.Is(err, service.ErrHelmReleaseNotFound):
		status, message = http.StatusNotFound, service.ErrHelmReleaseNotFound.Error()
	case errors.Is(err, service.ErrHelmReadLimit):
		status, message = http.StatusUnprocessableEntity, service.ErrHelmReadLimit.Error()
	case errors.Is(err, service.ErrHelmRecordInvalid):
		status, message = http.StatusUnprocessableEntity, service.ErrHelmRecordInvalid.Error()
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		status, message = http.StatusGatewayTimeout, "Helm 读取超时或请求已取消"
	}
	// Upstream error strings can contain storage bodies; never reflect them.
	c.JSON(status, gin.H{"code": status, "message": message})
}
