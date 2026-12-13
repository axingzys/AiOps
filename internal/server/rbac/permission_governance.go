package rbac

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	biz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	data "github.com/ydcloud-dy/opshub/internal/data/rbac"
	service "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"gorm.io/gorm"
)

type DatabasePermissionOverview func(context.Context, uint, bool, map[uint]string, []uint) (string, []biz.PermissionOverviewRow, error)

type permissionGovernance struct {
	db               *gorm.DB
	databaseOverview DatabasePermissionOverview
	kubernetesOn     func() bool
	pluginEnabled    func(string) bool
}

// RegisterPermissionGovernanceRoutes is called on the authenticated API group.
func RegisterPermissionGovernanceRoutes(r *gin.RouterGroup, auth *service.AuthMiddleware, db *gorm.DB, databaseOverview DatabasePermissionOverview, kubernetesOn func() bool, pluginEnabled ...func(string) bool) {
	var checkPlugin func(string) bool
	if len(pluginEnabled) > 0 {
		checkPlugin = pluginEnabled[0]
	}
	h := permissionGovernance{db: db, databaseOverview: databaseOverview, kubernetesOn: kubernetesOn, pluginEnabled: checkPlugin}
	r.GET("/permissions/current", h.current)
	r.GET("/users/:id/effective-permissions", auth.RequirePlatformAction(biz.ActionPlatformPermissionsManage), h.effective)
}

func pluginNameForMenuPermission(item data.MenuPermissionSource) string {
	code := strings.TrimSpace(item.Code)
	switch {
	case code == "_kubernetes" || strings.HasPrefix(code, "_kubernetes_") || strings.HasPrefix(code, "kubernetes:"):
		return "kubernetes"
	case strings.HasPrefix(code, "_monitor_"):
		return "monitor"
	case code == "_nginx" || strings.HasPrefix(code, "_nginx_") || strings.HasPrefix(code, "nginx:"):
		return "nginx"
	case code == "_task" || strings.HasPrefix(code, "_task_") || strings.HasPrefix(code, "task:"):
		return "task"
	case code == "_ssl_cert" || strings.HasPrefix(code, "_ssl_cert_") || strings.HasPrefix(code, "_ssl-cert") || strings.HasPrefix(code, "ssl:"):
		return "ssl-cert"
	case code == "_test" || strings.HasPrefix(code, "_test_"):
		return "test"
	default:
		return ""
	}
}

func (h permissionGovernance) usablePermission(item data.MenuPermissionSource) bool {
	if !usableMenuPermission(item) {
		return false
	}
	if pluginName := pluginNameForMenuPermission(item); pluginName != "" {
		if pluginName == "kubernetes" && h.kubernetesOn != nil && !h.kubernetesOn() {
			return false
		}
		if h.pluginEnabled != nil && !h.pluginEnabled(pluginName) {
			return false
		}
	}
	return true
}

func (h permissionGovernance) current(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	userID := service.GetUserID(c)
	ctx := c.Request.Context()
	roles, err := data.NewRoleRepo(h.db).GetByUserID(ctx, userID)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "读取当前权限失败")
		return
	}
	admin := biz.HasPlatformAction(roles, biz.ActionPlatformAdminister)
	rows, err := data.ListMenuPermissionSources(ctx, h.db, userID, admin)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "读取当前权限失败")
		return
	}
	codes, navigation := []string{}, []string{}
	for _, item := range rows {
		if !h.usablePermission(item) {
			continue
		}
		codes = append(codes, item.Code)
		if item.Visible == 1 && (item.Type == 1 || item.Type == 2) && strings.HasPrefix(item.Path, "/") && !strings.HasPrefix(item.Path, "//") {
			navigation = append(navigation, item.Path)
		}
	}
	if admin {
		codes = append(codes, biz.PlatformActions()...)
	}
	slices.Sort(codes)
	slices.Sort(navigation)
	response.Success(c, gin.H{"codes": slices.Compact(codes), "navigation": slices.Compact(navigation)})
}

func usableMenuPermission(item data.MenuPermissionSource) bool {
	return item.Code != "" && !biz.IsPlatformAction(item.Code) &&
		item.Code != "asset_message_queues" && !strings.HasPrefix(item.Code, "messagequeue:") &&
		item.Path != "/asset/message-queues" && !strings.HasPrefix(item.Path, "/asset/message-queues/")
}

type effectivePermissions struct {
	UserID            uint                        `json:"userId"`
	Username          string                      `json:"username"`
	Enabled           bool                        `json:"enabled"`
	PlatformAdmin     bool                        `json:"platformAdmin"`
	DatabaseMode      string                      `json:"databaseMode"`
	KubernetesEnabled bool                        `json:"kubernetesEnabled"`
	Menus             []biz.PermissionOverviewRow `json:"menus"`
	Hosts             []biz.PermissionOverviewRow `json:"hosts"`
	Databases         []biz.PermissionOverviewRow `json:"databases"`
	Kubernetes        []biz.PermissionOverviewRow `json:"kubernetes"`
}

func (h permissionGovernance) effective(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	rawID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || rawID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的用户 ID")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	result, err := h.readEffective(ctx, uint(rawID))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		response.ErrorCode(c, http.StatusNotFound, "用户不存在")
		return
	}
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "读取生效权限失败")
		return
	}
	response.Success(c, result)
}

func (h permissionGovernance) readEffective(ctx context.Context, userID uint) (*effectivePermissions, error) {
	var user struct {
		Username string
		Status   int
	}
	if err := h.db.WithContext(ctx).Model(&biz.SysUser{}).Where("id = ?", userID).Select("username", "status").Take(&user).Error; err != nil {
		return nil, err
	}
	result := &effectivePermissions{
		UserID: userID, Username: user.Username, Enabled: user.Status == 1,
		KubernetesEnabled: h.kubernetesOn(),
		Menus:             []biz.PermissionOverviewRow{}, Hosts: []biz.PermissionOverviewRow{},
		Databases: []biz.PermissionOverviewRow{}, Kubernetes: []biz.PermissionOverviewRow{},
	}
	if !result.Enabled {
		mode, _, err := h.databaseOverview(ctx, 0, false, nil, nil)
		result.DatabaseMode = mode
		return result, err
	}

	roles, err := data.NewRoleRepo(h.db).GetByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	roleNames := make(map[uint]string, len(roles))
	for _, role := range roles {
		roleNames[role.ID] = role.Name
	}
	admin := biz.HasPlatformAction(roles, biz.ActionPlatformAdminister)
	result.PlatformAdmin = admin
	menuGrants, err := data.ListMenuPermissionSources(ctx, h.db, userID, admin)
	if err != nil {
		return nil, err
	}
	result.Menus = h.describeMenuGrants(menuGrants, admin)
	result.Hosts, err = h.describeHostGrants(ctx, userID, admin)
	if err != nil {
		return nil, err
	}
	var instances []uint
	canManageDisabledDB := admin || slices.ContainsFunc(menuGrants, func(g data.MenuPermissionSource) bool {
		return usableMenuPermission(g) && (g.Code == "database:instance:update" || g.Code == "database:instance:status" || g.Code == "database:instance:delete")
	})
	instanceQuery := h.db.WithContext(ctx).Model(&dbbiz.DatabaseInstance{})
	if !canManageDisabledDB {
		instanceQuery = instanceQuery.Where("status = ?", dbbiz.DatabaseInstanceStatusEnabled)
	}
	if err := instanceQuery.Order("id").Pluck("id", &instances).Error; err != nil {
		return nil, err
	}
	result.DatabaseMode, result.Databases, err = h.databaseOverview(ctx, userID, admin, roleNames, instances)
	if err != nil {
		return nil, err
	}
	if result.KubernetesEnabled {
		result.Kubernetes, err = h.describeKubernetesGrants(ctx, userID, admin, roleNames)
	}
	return result, err
}

func (h permissionGovernance) describeMenuGrants(grants []data.MenuPermissionSource, admin bool) []biz.PermissionOverviewRow {
	rows := []biz.PermissionOverviewRow{}
	positions := make(map[string]int)
	for _, grant := range grants {
		if !h.usablePermission(grant) {
			continue
		}
		position, known := positions[grant.Code]
		if !known {
			action := "访问"
			if grant.Type == 3 {
				action = "执行"
			}
			position = len(rows)
			rows = append(rows, biz.PermissionOverviewRow{Resource: grant.Name, Scope: grant.Code, Actions: []string{action}, Sources: []string{}})
			positions[grant.Code] = position
		}
		source := grant.RoleName
		if admin {
			source = "平台管理员"
		}
		if !slices.Contains(rows[position].Sources, source) {
			rows[position].Sources = append(rows[position].Sources, source)
		}
	}
	if admin {
		rows = append(rows, biz.PermissionOverviewRow{
			Resource: "权限治理", Scope: biz.ActionPlatformPermissionsManage,
			Actions: []string{"管理授权", "反查用户权限"}, Sources: []string{"平台管理员"},
		})
	}
	return rows
}

func (h permissionGovernance) describeHostGrants(ctx context.Context, userID uint, admin bool) ([]biz.PermissionOverviewRow, error) {
	if admin {
		return []biz.PermissionOverviewRow{{
			Resource: "全部主机", Actions: biz.GetAllPermissionNames(biz.PermissionAll), Sources: []string{"平台管理员"},
		}}, nil
	}
	grants, err := data.ListHostPermissionSources(ctx, h.db, userID)
	if err != nil {
		return nil, err
	}
	rows := []biz.PermissionOverviewRow{}
	positions := make(map[uint]int)
	masks := make(map[uint]uint)
	for _, grant := range grants {
		position, exists := positions[grant.HostID]
		if !exists {
			position = len(rows)
			positions[grant.HostID] = position
			rows = append(rows, biz.PermissionOverviewRow{Resource: grant.HostName, Scope: grant.IP, Sources: []string{}})
		}
		var scopeLabel string
		if grant.DirectHosts {
			scopeLabel = "指定主机"
		} else {
			scopeLabel = grant.GroupName
			if scopeLabel == "" {
				scopeLabel = "未分组"
			}
			if grant.IncludesChildren {
				scopeLabel += "及子分组"
			}
		}
		if grant.ExpiresAt != nil {
			scopeLabel += " · 至 " + grant.ExpiresAt.In(time.Local).Format("2006-01-02 15:04")
		}
		source := grant.RoleName + "（" + scopeLabel + "）"
		if !slices.Contains(rows[position].Sources, source) {
			rows[position].Sources = append(rows[position].Sources, source)
		}
		masks[grant.HostID] |= grant.Permissions
	}
	for id, index := range positions {
		rows[index].Actions = biz.GetAllPermissionNames(masks[id])
	}
	return rows, nil
}

func (h permissionGovernance) describeKubernetesGrants(ctx context.Context, userID uint, admin bool, roles map[uint]string) ([]biz.PermissionOverviewRow, error) {
	if admin {
		return []biz.PermissionOverviewRow{{
			Resource: "全部集群", Scope: "平台管理", Actions: []string{"集群与成员管理"}, Sources: []string{"平台管理员"},
		}}, nil
	}
	var grants []struct {
		ClusterID    uint
		ClusterName  string
		Namespace    string
		RoleName     string
		SourceRoleID uint
	}
	err := h.db.WithContext(ctx).Table("k8s_user_role_bindings AS b").
		Select("b.cluster_id, c.name AS cluster_name, b.role_namespace AS namespace, b.role_name, b.source_role_id").
		Joins("JOIN k8s_clusters AS c ON c.id = b.cluster_id AND c.is_deleted = 0").
		Where("b.user_id = ?", userID).
		Where(`EXISTS (SELECT 1 FROM k8s_user_kube_configs AS k
			WHERE k.cluster_id = b.cluster_id AND k.user_id = b.user_id
			AND k.is_active = 1 AND k.revoked_at IS NULL AND k.service_account <> '')`).
		Order("c.name, b.role_namespace, b.role_name, b.id").Scan(&grants).Error
	if err != nil {
		return nil, err
	}
	rows := []biz.PermissionOverviewRow{}
	type grantKey struct {
		cluster   uint
		namespace string
		role      string
	}
	positions := make(map[grantKey]int)
	for _, grant := range grants {
		source := "个人授权"
		if grant.SourceRoleID != 0 {
			role, valid := roles[grant.SourceRoleID]
			if !valid {
				continue
			}
			source = role
		}
		key := grantKey{cluster: grant.ClusterID, namespace: grant.Namespace, role: grant.RoleName}
		position, exists := positions[key]
		if !exists {
			scope := grant.Namespace
			if scope == "" {
				scope = "整个集群"
			}
			action := grant.RoleName
			if template, ok := k8sservice.FindMemberRoleTemplate(grant.RoleName); ok {
				action = template.DisplayName
			}
			position = len(rows)
			positions[key] = position
			rows = append(rows, biz.PermissionOverviewRow{Resource: grant.ClusterName, Scope: scope, Actions: []string{action}, Sources: []string{}})
		}
		if !slices.Contains(rows[position].Sources, source) {
			rows[position].Sources = append(rows[position].Sources, source)
		}
	}
	return rows, nil
}
