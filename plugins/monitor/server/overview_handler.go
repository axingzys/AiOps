package server

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"gorm.io/gorm"
)

const (
	monitorOverviewMenuPermission        = "_monitor_monitor_overview"
	applicationLogMonitorMenuPermission  = "_monitor_monitor_application_logs"
	databaseInstanceViewPermission       = "database:instance:view"
	databaseDiagnosisViewPermission      = "database:diagnosis:view"
	hostManagementMenuPermission         = "host-management"
	agentManagementMenuPermission        = "asset-agents"
	kubernetesClustersMenuPermission     = "_kubernetes_kubernetes_clusters"
	kubernetesApplicationsMenuPermission = "_kubernetes_kubernetes_applications"
)

type OverviewHandler struct {
	svc         *service.MonitorOverviewService
	permissions rbacbiz.AssetPermissionRepo
	roles       rbacbiz.RoleRepo
	menuChecker monitorMenuPermissionChecker
	db          *gorm.DB
}

func NewOverviewHandler(db *gorm.DB, checker monitorMenuPermissionChecker) *OverviewHandler {
	return NewOverviewHandlerWithService(db, service.SharedMonitorOverviewService(db), checker)
}

func NewOverviewHandlerWithService(db *gorm.DB, svc *service.MonitorOverviewService, checker monitorMenuPermissionChecker) *OverviewHandler {
	if checker == nil {
		checker = newMonitorMenuPermissionChecker(db)
	}
	if svc == nil {
		svc = service.SharedMonitorOverviewService(db)
	}
	return &OverviewHandler{
		svc:         svc,
		permissions: rbacdata.NewAssetPermissionRepo(db),
		roles:       rbacdata.NewRoleRepo(db),
		menuChecker: checker,
		db:          db,
	}
}

func (h *OverviewHandler) resolveActor(c *gin.Context) (service.OverviewActor, bool) {
	userID := rbacservice.GetUserID(c)
	if userID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"code": http.StatusUnauthorized, "message": "未登录"})
		return service.OverviewActor{}, false
	}
	ctx := c.Request.Context()
	active, err := rbacdata.IsActiveUser(ctx, h.db, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": http.StatusInternalServerError, "message": "账号状态校验失败"})
		return service.OverviewActor{}, false
	}
	if !active {
		c.JSON(http.StatusForbidden, gin.H{"code": http.StatusForbidden, "message": "账号已禁用"})
		return service.OverviewActor{}, false
	}

	roles, err := h.roles.GetByUserID(ctx, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": http.StatusInternalServerError, "message": "角色权限读取失败"})
		return service.OverviewActor{}, false
	}

	isPlatformAdmin := rbacbiz.HasPlatformAction(roles, rbacbiz.ActionPlatformAdminister)
	canManageAllHosts := isPlatformAdmin || rbacbiz.HasPlatformAction(roles, rbacbiz.ActionHostManageAll)

	var allowedHostIDs []uint
	var editableHostIDs []uint
	if !canManageAllHosts {
		allowedHostIDs, err = h.permissions.GetUserAccessibleHostIDsWithPermission(ctx, userID, rbacbiz.PermissionView)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": http.StatusInternalServerError, "message": "资产访问范围读取失败"})
			return service.OverviewActor{}, false
		}
		if allowedHostIDs == nil {
			allowedHostIDs = []uint{}
		}
		editableHostIDs, err = h.permissions.GetUserAccessibleHostIDsWithPermission(ctx, userID, rbacbiz.PermissionEdit)
		if err != nil {
			editableHostIDs = []uint{}
		}
	}

	hasPerm := func(code string) bool {
		if isPlatformAdmin {
			return true
		}
		if h.menuChecker == nil {
			return false
		}
		ok, checkErr := h.menuChecker(ctx, userID, code)
		return checkErr == nil && ok
	}

	canHostManage := hasPerm(hostManagementMenuPermission)
	canAgentManage := hasPerm(agentManagementMenuPermission)

	return service.OverviewActor{
		UserID:            userID,
		IsPlatformAdmin:   isPlatformAdmin,
		CanManageAllHosts: canManageAllHosts,
		AllowedHostIDs:    allowedHostIDs,
		EditableHostIDs:   editableHostIDs,
		CanOverview:       hasPerm(monitorOverviewMenuPermission),
		CanHosts:          hasPerm(hostMonitorMenuPermission),
		CanHostAlerts:     hasPerm(hostAlertMenuPermission),
		CanAvailability:   hasPerm(AvailabilityMenuPermission),
		CanNetworkDevices: hasPerm(assetbiz.NetworkDeviceMonitorMenuCode),
		CanDatabases:      hasPerm(databaseInstanceViewPermission) && hasPerm(databaseDiagnosisViewPermission),
		CanAppLogs:        hasPerm(applicationLogMonitorMenuPermission),
		CanFileBackups:    hasPerm(fileBackupMenuPermission),
		CanHostInspection: hasPerm(hostInspectionMenuPermission),
		CanSiteGateways:   canHostManage || canAgentManage,
		CanHostManage:     canHostManage,
		CanKubernetes:     hasPerm(kubernetesClustersMenuPermission) || hasPerm(kubernetesApplicationsMenuPermission),
	}, true
}

func (h *OverviewHandler) GetOverview(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	var scopeID uint
	if rawID := strings.TrimSpace(c.Query("scopeId")); rawID != "" {
		if parsed, err := strconv.ParseUint(rawID, 10, 32); err == nil {
			scopeID = uint(parsed)
		}
	}
	rawRefresh := strings.ToLower(strings.TrimSpace(c.Query("refresh")))
	refresh := rawRefresh == "1" || rawRefresh == "true"

	data, err := h.svc.GetOverview(c.Request.Context(), actor, service.OverviewQuery{
		ScopeType: c.DefaultQuery("scopeType", service.OverviewScopeAll),
		ScopeID:   scopeID,
		Range:     c.DefaultQuery("range", service.OverviewRange1H),
		Refresh:   refresh,
	})
	if err != nil {
		if c.Request.Context().Err() == context.Canceled {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取监控大盘数据失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *OverviewHandler) GetPulse(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	data, err := h.svc.GetPulse(c.Request.Context(), actor)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取监控健康态势失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": data})
}
