package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	"github.com/ydcloud-dy/opshub/internal/plugin"
	"github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
)

const (
	nginxPermSourceManage   = "nginx:source:manage"
	nginxPermCollectRun     = "nginx:collect:run"
	nginxPermParserManage   = "nginx:parser:manage"
	nginxPermReportManage   = "nginx:report:manage"
	nginxPermAlertManage    = "nginx:alert:manage"
	nginxPermCleanupRun     = "nginx:cleanup:run"
	nginxPermAggregationRun = "nginx:aggregation:run"
)

var nginxBaseAccessCodes = []string{
	"_nginx",
	"_nginx_nginx_overview",
	"_nginx_nginx_top_analysis",
	"_nginx_nginx_daily_report",
	"_nginx_nginx_access_logs",
	"_nginx_nginx_config",
	nginxPermSourceManage,
	nginxPermCollectRun,
	nginxPermParserManage,
	nginxPermReportManage,
	nginxPermAlertManage,
	nginxPermCleanupRun,
	nginxPermAggregationRun,
}

func (h *Handler) requireNginxBaseAccess() gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := rbac.GetUserID(c)
		if userID == 0 {
			response.ErrorCode(c, http.StatusUnauthorized, "未登录")
			c.Abort()
			return
		}
		if h.db == nil {
			response.ErrorCode(c, http.StatusInternalServerError, "校验权限失败")
			c.Abort()
			return
		}
		if h.currentUserIsAdmin(c) {
			c.Next()
			return
		}
		now := time.Now()
		var count int64
		err := h.db.WithContext(c.Request.Context()).
			Table("sys_menu AS m").
			Where(`m.status = 1 AND m.deleted_at IS NULL AND m.code IN ? AND (
				EXISTS (
					SELECT 1 FROM sys_role_menu AS rm
					JOIN sys_user_role AS ur ON ur.role_id = rm.role_id
					JOIN sys_role AS r ON r.id = ur.role_id AND r.status = 1 AND r.deleted_at IS NULL
					JOIN sys_user AS u ON u.id = ur.user_id AND u.status = 1 AND u.deleted_at IS NULL
					WHERE rm.menu_id = m.id AND ur.user_id = ?
				) OR EXISTS (
					SELECT 1 FROM sys_user_menu AS um
					JOIN sys_user AS u ON u.id = um.user_id AND u.status = 1 AND u.deleted_at IS NULL
					WHERE um.menu_id = m.id AND um.user_id = ? AND (um.expires_at IS NULL OR um.expires_at > ?)
				)
			)`, nginxBaseAccessCodes, userID, userID, now).
			Limit(1).
			Count(&count).Error
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "校验权限失败")
			c.Abort()
			return
		}
		if count == 0 {
			response.ErrorCode(c, http.StatusForbidden, "权限不足")
			c.Abort()
			return
		}
		c.Next()
	}
}

func (h *Handler) userCanViewK8sSource(ctx context.Context, userID, clusterID uint, namespace string) (bool, error) {
	if clusterID == 0 {
		return false, nil
	}
	if err := k8sservice.NewClusterService(h.db).CheckUserResourceMembership(ctx, clusterID, userID); err != nil {
		if err == k8sservice.ErrClusterAccessDenied {
			return false, nil
		}
		return false, err
	}
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		return true, nil
	}
	var count int64
	if err := h.db.WithContext(ctx).Table("k8s_user_role_bindings").
		Where("user_id = ? AND cluster_id = ? AND (role_namespace = '' OR role_namespace = ?)", userID, clusterID, ns).
		Limit(1).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (h *Handler) requireSourceReadAccess(c *gin.Context, source *model.NginxSource) bool {
	userID := rbac.GetUserID(c)
	if userID == 0 {
		response.ErrorCode(c, http.StatusUnauthorized, "未登录")
		return false
	}
	if h.currentUserIsAdmin(c) {
		return true
	}
	ctx := c.Request.Context()
	var allowed bool
	var err error
	switch source.Type {
	case model.SourceTypeHost:
		if source.HostID != nil && *source.HostID > 0 {
			allowed, err = rbacdata.NewAssetPermissionRepo(h.db).CheckHostOperationPermission(ctx, userID, *source.HostID, rbacbiz.PermissionView)
		}
	case model.SourceTypeK8sIngress:
		if source.ClusterID != nil && *source.ClusterID > 0 {
			allowed, err = h.userCanViewK8sSource(ctx, userID, *source.ClusterID, source.Namespace)
		}
	}
	if err != nil || !allowed {
		response.ErrorCode(c, http.StatusForbidden, "无权访问该日志数据源")
		return false
	}
	return true
}

func (h *Handler) accessibleSourceIDs(c *gin.Context) ([]uint, bool, error) {
	if h.currentUserIsAdmin(c) {
		return nil, true, nil
	}
	userID := rbac.GetUserID(c)
	if userID == 0 {
		return []uint{}, false, nil
	}
	ctx := c.Request.Context()
	hostIDs, err := rbacdata.NewAssetPermissionRepo(h.db).GetUserAccessibleHostIDsWithPermission(ctx, userID, rbacbiz.PermissionView)
	if err != nil {
		return nil, false, err
	}
	hostSet := make(map[uint]struct{}, len(hostIDs))
	for _, id := range hostIDs {
		hostSet[id] = struct{}{}
	}
	var sources []model.NginxSource
	if err := h.db.WithContext(ctx).Model(&model.NginxSource{}).
		Select("id", "type", "host_id", "cluster_id", "namespace").
		Find(&sources).Error; err != nil {
		return nil, false, err
	}
	allowedIDs := make([]uint, 0, len(sources))
	for i := range sources {
		s := &sources[i]
		switch s.Type {
		case model.SourceTypeHost:
			if s.HostID != nil && *s.HostID > 0 {
				if _, ok := hostSet[*s.HostID]; ok {
					allowedIDs = append(allowedIDs, s.ID)
				}
			}
		case model.SourceTypeK8sIngress:
			if s.ClusterID != nil && *s.ClusterID > 0 {
				ok, k8sErr := h.userCanViewK8sSource(ctx, userID, *s.ClusterID, s.Namespace)
				if k8sErr != nil {
					return nil, false, k8sErr
				}
				if ok {
					allowedIDs = append(allowedIDs, s.ID)
				}
			}
		}
	}
	return allowedIDs, false, nil
}

// ActionMenus registers operations separately from the pages that expose them.
func ActionMenus() []plugin.MenuConfig {
	return []plugin.MenuConfig{
		{Name: "管理 Nginx 数据源", ParentPath: "/nginx/config", Permission: nginxPermSourceManage},
		{Name: "采集与导入 Nginx 日志", ParentPath: "/nginx/config", Permission: nginxPermCollectRun},
		{Name: "管理 Nginx 日志解析", ParentPath: "/nginx/config", Permission: nginxPermParserManage},
		{Name: "管理 Nginx 报告", ParentPath: "/nginx/daily-report", Permission: nginxPermReportManage},
		{Name: "管理 Nginx 告警", ParentPath: "/nginx/config", Permission: nginxPermAlertManage},
		{Name: "清理 Nginx 日志", ParentPath: "/nginx/config", Permission: nginxPermCleanupRun},
		{Name: "重建 Nginx 聚合", ParentPath: "/nginx/config", Permission: nginxPermAggregationRun},
	}
}

func (h *Handler) requireNginxPermission(c *gin.Context, code string) bool {
	userID := rbac.GetUserID(c)
	if userID == 0 {
		response.ErrorCode(c, http.StatusUnauthorized, "未登录")
		return false
	}
	ctx := c.Request.Context()
	var menuID uint
	if err := h.db.WithContext(ctx).Table("sys_menu").Select("id").
		Where("code = ? AND status = 1 AND deleted_at IS NULL", code).Limit(1).Scan(&menuID).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "校验权限失败")
		return false
	}
	if menuID == 0 || strings.TrimSpace(code) == "" {
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		return false
	}
	if h.currentUserIsAdmin(c) {
		return true
	}

	allowed, err := rbacdata.NewMenuRepo(h.db).HasUserMenuCode(ctx, userID, code)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "校验权限失败")
		return false
	}
	if !allowed {
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		return false
	}
	return true
}

// requireSourceAccess checks the actual host or Kubernetes logging target before
// an interactive operation can alter a source or use its stored connection.
func (h *Handler) requireSourceAccess(c *gin.Context, source *model.NginxSource) bool {
	userID := rbac.GetUserID(c)
	if userID == 0 {
		response.ErrorCode(c, http.StatusUnauthorized, "未登录")
		return false
	}
	ctx := c.Request.Context()
	var allowed bool
	var err error
	switch source.Type {
	case model.SourceTypeHost:
		if source.HostID == nil || *source.HostID == 0 {
			response.ErrorCode(c, http.StatusBadRequest, "数据源必须指定资产主机")
			return false
		}
		allowed, err = rbacdata.NewAssetPermissionRepo(h.db).CheckHostOperationPermission(ctx, userID, *source.HostID, rbacbiz.PermissionFile)
	case model.SourceTypeK8sIngress:
		if source.ClusterID == nil || *source.ClusterID == 0 {
			response.ErrorCode(c, http.StatusBadRequest, "数据源必须指定 Kubernetes 集群")
			return false
		}
		cluster := k8sservice.NewClusterService(h.db)
		client, clientErr := cluster.GetClientsetForUser(ctx, *source.ClusterID, userID)
		if clientErr == nil {
			namespace := strings.TrimSpace(source.Namespace)
			allowed, err = k8sservice.UserCanResource(ctx, client, "list", "", "pods", namespace, "")
			if err == nil && allowed {
				allowed, err = k8sservice.UserCanResource(ctx, client, "get", "", "pods/log", namespace, "")
			}
		}
	default:
		response.ErrorCode(c, http.StatusBadRequest, "不支持的数据源类型")
		return false
	}
	if err != nil || !allowed {
		response.ErrorCode(c, http.StatusForbidden, "无权访问该日志数据源的目标资源")
		return false
	}
	return true
}
