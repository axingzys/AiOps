package asset

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"gorm.io/gorm"
)

func (s *AgentService) SiteGatewayRelay(c *gin.Context) {
	values := c.Request.Header.Values(agentgateway.RelayTokenHeader)
	if len(values) == 0 {
		c.Next()
		return
	}
	if len(values) != 1 || !agentgateway.IsRelayRoute(c.Request.Method, c.Request.URL.Path) {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	if strings.HasPrefix(c.Request.URL.Path, "/api/v1/public/application-logs/") &&
		strings.Count(extractBearerToken(c.GetHeader("Authorization")), ".") != 2 {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	gateway, err := s.useCase.AuthenticateSiteGateway(c.Request.Context(), values[0])
	if err != nil {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	c.Request = c.Request.WithContext(assetbiz.ContextWithSiteGateway(c.Request.Context(), gateway))
	c.Next()
}

func (s *AgentService) SiteGatewayList(c *gin.Context) {
	items, err := s.useCase.ListSiteGateways(c.Request.Context())
	if err == nil {
		release, _, key, _ := agentgateway.ReadWindowsGatewayRelease(s.cfg.Agent.GetBundleDir())
		err = s.useCase.SiteGatewayUpgradeViews(c.Request.Context(), items, key, release.Version, s.cfg.Agent.SiteGatewayWindowsOnlineUpgradeEnabled)
	}
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "读取站点网关失败")
		return
	}
	response.Success(c, items)
}

func (s *AgentService) SiteGatewayOptions(c *gin.Context) {
	accessibleHostIDs, ok := listVisibleHostIDs(c, s.assetPermissionUseCase)
	if !ok {
		return
	}
	items, err := s.useCase.ListSiteGatewayOptions(c.Request.Context(), accessibleHostIDs)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "读取站点网关选项失败")
		return
	}
	response.Success(c, items)
}

func (s *AgentService) SiteGatewayCreate(c *gin.Context) {
	var req assetbiz.SiteGatewaySaveRequest
	if c.ShouldBindJSON(&req) != nil {
		response.ErrorCode(c, http.StatusBadRequest, "请输入网关名称和内网 HTTPS 地址")
		return
	}
	ctx := c.Request.Context()
	if req.AutoCreateGroup && req.ParentGroupID != 0 && s.assetPermissionUseCase != nil {
		allowed, err := s.assetPermissionUseCase.CanChangeGroupParent(ctx, rbacService.GetUserID(c), 0, req.ParentGroupID)
		if err != nil || !allowed {
			response.ErrorCode(c, http.StatusForbidden, "在包含子分组继承授权的分组下新建站点分组仅限管理员")
			return
		}
	}
	gateway, token, err := s.useCase.CreateSiteGatewayWithGroup(ctx, req)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "创建站点网关失败: "+err.Error())
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, gin.H{"gateway": gateway, "enrollmentToken": token, "expiresAt": gateway.EnrollmentUntil})
}

func (s *AgentService) SiteGatewayUpdate(c *gin.Context) {
	id, ok := siteGatewayID(c)
	if !ok {
		return
	}
	var req struct {
		assetbiz.SiteGatewaySaveRequest
		SyncHosts     bool `json:"syncHosts"`
		OnlyUngrouped bool `json:"onlyUngrouped"`
	}
	if c.ShouldBindJSON(&req) != nil {
		response.ErrorCode(c, http.StatusBadRequest, "更新参数无效")
		return
	}
	ctx := c.Request.Context()
	userID := rbacService.GetUserID(c)
	if req.AutoCreateGroup && req.ParentGroupID != 0 && s.assetPermissionUseCase != nil {
		allowed, err := s.assetPermissionUseCase.CanChangeGroupParent(ctx, userID, 0, req.ParentGroupID)
		if err != nil || !allowed {
			response.ErrorCode(c, http.StatusForbidden, "在包含子分组继承授权的分组下新建站点分组仅限管理员")
			return
		}
	}
	gateway, err := s.useCase.UpdateSiteGateway(ctx, id, req.SiteGatewaySaveRequest)
	if err != nil {
		if errors.Is(err, assetbiz.ErrSiteGatewayNotFound) {
			response.ErrorCode(c, http.StatusNotFound, err.Error())
			return
		}
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	moved := 0
	total := 0
	if req.SyncHosts && gateway.DefaultGroupID > 0 {
		moved, total, err = s.useCase.SyncSiteGatewayHostsToDefaultGroup(ctx, id, req.OnlyUngrouped, s.authorizeGatewayHostGroupMove(ctx, userID))
		if err != nil {
			response.ErrorCode(c, http.StatusForbidden, err.Error())
			return
		}
	}
	response.Success(c, gin.H{"gateway": gateway, "movedCount": moved, "totalCount": total})
}

func (s *AgentService) SiteGatewaySyncGroup(c *gin.Context) {
	id, ok := siteGatewayID(c)
	if !ok {
		return
	}
	var req struct {
		OnlyUngrouped bool `json:"onlyUngrouped"`
	}
	_ = c.ShouldBindJSON(&req)
	ctx := c.Request.Context()
	userID := rbacService.GetUserID(c)
	moved, total, err := s.useCase.SyncSiteGatewayHostsToDefaultGroup(ctx, id, req.OnlyUngrouped, s.authorizeGatewayHostGroupMove(ctx, userID))
	if err != nil {
		if errors.Is(err, assetbiz.ErrSiteGatewayNotFound) {
			response.ErrorCode(c, http.StatusNotFound, err.Error())
			return
		}
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	response.Success(c, gin.H{"movedCount": moved, "totalCount": total})
}

func (s *AgentService) authorizeGatewayHostGroupMove(ctx context.Context, userID uint) func(hostID, targetGroupID uint) error {
	return func(hostID, targetGroupID uint) error {
		if s.assetPermissionUseCase == nil {
			return nil
		}
		canEdit, err := s.assetPermissionUseCase.CheckHostOperationPermission(ctx, userID, hostID, rbacbiz.PermissionEdit)
		if err != nil || !canEdit {
			return errors.New("权限不足：缺少站点关联主机的编辑权限")
		}
		canMove, err := s.assetPermissionUseCase.CanMoveHostToGroup(ctx, userID, hostID, targetGroupID)
		if err != nil || !canMove {
			return errors.New("权限不足：无法将站点主机移至目标分组")
		}
		return nil
	}
}

func (s *AgentService) SiteGatewayRotate(c *gin.Context) {
	id, ok := siteGatewayID(c)
	if !ok {
		return
	}
	token, expiresAt, err := s.useCase.RotateSiteGateway(c.Request.Context(), id)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "站点网关不存在或已停用")
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, gin.H{"enrollmentToken": token, "expiresAt": expiresAt})
}

func (s *AgentService) SiteGatewaySetEnabled(c *gin.Context) {
	id, ok := siteGatewayID(c)
	if !ok {
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if c.ShouldBindJSON(&req) != nil || req.Enabled == nil {
		response.ErrorCode(c, http.StatusBadRequest, "请选择网关状态")
		return
	}
	if err := s.useCase.EnableSiteGateway(c.Request.Context(), id, *req.Enabled); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "更新网关状态失败")
		return
	}
	response.Success(c, nil)
}

func (s *AgentService) SiteGatewayDelete(c *gin.Context) {
	id, ok := siteGatewayID(c)
	if !ok {
		return
	}
	err := s.useCase.DeleteSiteGateway(c.Request.Context(), id)
	switch {
	case err == nil:
		response.Success(c, nil)
	case errors.Is(err, assetbiz.ErrSiteGatewayNotFound):
		response.ErrorCode(c, http.StatusNotFound, err.Error())
	case errors.Is(err, assetbiz.ErrSiteGatewayEnabled),
		errors.Is(err, assetbiz.ErrSiteGatewayHasHosts),
		errors.Is(err, assetbiz.ErrSiteGatewayHasSelfHost),
		errors.Is(err, assetbiz.ErrSiteGatewayUpgradeActive):
		response.ErrorCode(c, http.StatusConflict, err.Error())
	default:
		response.ErrorCode(c, http.StatusInternalServerError, "删除站点网关失败")
	}
}

func (s *AgentService) SiteGatewayMembers(c *gin.Context) {
	id, ok := siteGatewayID(c)
	if !ok {
		return
	}
	hosts, err := s.useCase.SiteGatewayHosts(c.Request.Context(), id)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取网关关联主机失败")
		return
	}
	preflights, _ := s.useCase.SiteGatewayHostPreflights(c.Request.Context(), id)
	items := make([]gin.H, 0, len(hosts))
	for _, host := range hosts {
		item := gin.H{
			"id":             host.ID,
			"name":           host.Name,
			"ip":             host.IP,
			"osType":         host.OSType,
			"desktopEnabled": host.DesktopEnabled,
			"lastReportAt":   host.AgentLastReportAt,
		}
		if byKind := preflights[host.ID]; byKind != nil {
			if maintenance := byKind[assetbiz.SitePreflightKindMaintenance]; maintenance != nil {
				item["maintenancePreflight"] = maintenance
			}
			if desktop := byKind[assetbiz.SitePreflightKindDesktop]; desktop != nil {
				item["desktopPreflight"] = desktop
			}
		}
		items = append(items, item)
	}
	response.Success(c, items)
}

func (s *AgentService) SiteGatewaySetSelfHost(c *gin.Context) {
	id, ok := siteGatewayID(c)
	if !ok {
		return
	}
	var req struct {
		HostID *uint `json:"hostId"`
	}
	if c.ShouldBindJSON(&req) != nil || req.HostID == nil {
		response.ErrorCode(c, http.StatusBadRequest, "请选择网关本机资产")
		return
	}
	err := s.useCase.SetSiteGatewaySelfHost(c.Request.Context(), id, *req.HostID)
	switch {
	case err == nil:
		if *req.HostID > 0 {
			ctx := c.Request.Context()
			userID := rbacService.GetUserID(c)
			check := s.authorizeGatewayHostGroupMove(ctx, userID)
			s.useCase.AutoAssignGatewayDefaultGroupIfUngrouped(ctx, id, *req.HostID, func(targetGroupID uint) bool {
				return check(*req.HostID, targetGroupID) == nil
			})
		}
		response.Success(c, nil)
	case errors.Is(err, gorm.ErrRecordNotFound):
		response.ErrorCode(c, http.StatusNotFound, "网关或主机资产不存在")
	case errors.Is(err, assetbiz.ErrGatewaySelfHostInUse), errors.Is(err, assetbiz.ErrSiteGatewayUnauthorized):
		response.ErrorCode(c, http.StatusConflict, err.Error())
	default:
		response.ErrorCode(c, http.StatusConflict, "保存本机资产关联失败，请刷新后重试")
	}
}

func (s *AgentService) SiteGatewayBindHost(c *gin.Context) {
	id, ok := siteGatewayID(c)
	if !ok {
		return
	}
	var req struct {
		GatewayID *uint `json:"gatewayId"`
	}
	if c.ShouldBindJSON(&req) != nil || req.GatewayID == nil {
		response.ErrorCode(c, http.StatusBadRequest, "请选择直连或已有站点网关")
		return
	}
	if err := s.useCase.BindSiteGatewayHost(c.Request.Context(), id, *req.GatewayID); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	response.Success(c, nil)
}

func (s *AgentService) SiteGatewayPreflight(c *gin.Context) {
	id, ok := siteGatewayID(c)
	if !ok {
		return
	}
	if err := s.useCase.RunSiteGatewayPreflight(c.Request.Context(), id); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	response.SuccessWithMessage(c, "站点网关维护连接和目标回连预检通过", nil)
}

func (s *AgentService) SiteGatewayEnroll(c *gin.Context) {
	var req struct {
		Token   string `json:"enrollmentToken"`
		SiteURL string `json:"siteUrl"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
	if c.ShouldBindJSON(&req) != nil {
		siteProtocolError(c, http.StatusBadRequest, "登记参数无效")
		return
	}
	identity, err := s.useCase.EnrollSiteGateway(c.Request.Context(), req.Token, req.SiteURL)
	if errors.Is(err, assetbiz.ErrSiteGatewayAddressMismatch) {
		siteProtocolError(c, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		siteProtocolError(c, http.StatusUnauthorized, "网关登记令牌无效或已使用")
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, identity)
}

func (s *AgentService) SiteGatewayHealth(c *gin.Context) {
	if _, ok := s.siteGatewayIdentity(c); ok {
		response.Success(c, nil)
	}
}

func (s *AgentService) SiteGatewayHeartbeat(c *gin.Context) {
	gateway, ok := s.siteGatewayIdentity(c)
	if !ok {
		return
	}
	var capabilities agentgateway.Heartbeat
	if c.Request.ContentLength != 0 && c.ShouldBindJSON(&capabilities) != nil {
		siteProtocolError(c, http.StatusBadRequest, "站点网关心跳格式无效")
		return
	}
	if capabilities.Version != "" && !agentgateway.ValidGatewayVersion(capabilities.Version) {
		siteProtocolError(c, http.StatusBadRequest, "站点网关版本格式无效")
		return
	}
	if err := s.useCase.TouchSiteGateway(c.Request.Context(), gateway, capabilities.Version); err != nil {
		siteProtocolError(c, http.StatusConflict, "站点网关心跳未保存")
		return
	}
	s.useCase.SetSiteRDPCapability(gateway, capabilities.RDP)
	s.useCase.SetSiteFileCapability(gateway, capabilities.WindowsFiles)
	s.useCase.SetSiteSelfProcessCapability(gateway, capabilities.SelfProcessSnapshot)
	response.Success(c, gateway.SelfCollection())
}

func (s *AgentService) SiteGatewaySelfReport(c *gin.Context) {
	gateway, ok := s.siteGatewayIdentity(c)
	if !ok {
		return
	}
	var report assetbiz.SiteGatewaySelfReport
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, agentgateway.MaxSelfReportBytes)
	if c.ShouldBindJSON(&report) != nil || report.HostID == 0 {
		siteProtocolError(c, http.StatusBadRequest, "网关本机采集格式无效")
		return
	}
	err := s.useCase.ReportSiteGatewaySelf(c.Request.Context(), gateway, report)
	switch {
	case err == nil:
		response.Success(c, nil)
	case errors.Is(err, assetbiz.ErrGatewaySelfSnapshot):
		siteProtocolError(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, assetbiz.ErrSiteGatewayUnauthorized):
		siteProtocolError(c, http.StatusUnauthorized, err.Error())
	case errors.Is(err, assetbiz.ErrGatewaySelfHost), errors.Is(err, gorm.ErrRecordNotFound):
		siteProtocolError(c, http.StatusConflict, "网关本机资产关联已变更")
	default:
		siteProtocolError(c, http.StatusInternalServerError, "网关本机采集未保存")
	}
}

func (s *AgentService) SiteGatewayClaim(c *gin.Context) {
	gateway, ok := s.siteGatewayIdentity(c)
	if !ok {
		return
	}
	assignment, err := s.useCase.ClaimSiteGatewayTask(c.Request.Context(), gateway)
	if err != nil {
		siteProtocolError(c, http.StatusConflict, "领取网关任务失败")
		return
	}
	if assignment == nil && c.Query("terminal") == "1" {
		assignment = s.useCase.ClaimSiteTerminal(gateway)
	}
	if assignment == nil && c.Query("rdp") == "1" {
		assignment = s.useCase.ClaimSiteRDP(gateway)
	}
	if assignment == nil && c.Query("files") == "1" {
		assignment = s.useCase.ClaimSiteFiles(gateway)
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, assignment)
}

func (s *AgentService) SiteGatewayResult(c *gin.Context) {
	gateway, ok := s.siteGatewayIdentity(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		siteProtocolError(c, http.StatusBadRequest, "无效的任务标识")
		return
	}
	var result agentgateway.Result
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, agentgateway.MaxSnapshotBytes+4096)
	if c.ShouldBindJSON(&result) != nil {
		siteProtocolError(c, http.StatusBadRequest, "网关任务回执格式无效")
		return
	}
	if err := s.useCase.CompleteSiteGatewayTask(c.Request.Context(), gateway.ID, uint(id), result); err != nil {
		siteProtocolError(c, http.StatusConflict, "无法接受该网关任务回执")
		return
	}
	response.Success(c, nil)
}

func (s *AgentService) SiteGatewayBinary(c *gin.Context) {
	arch := c.Param("arch")
	var name, contentType string
	dir := s.cfg.Agent.GetBundleDir()
	switch arch {
	case "amd64", "arm64":
		name, contentType = "opshub-site-gateway-linux-"+arch, "application/octet-stream"
	case "windows-amd64":
		name, contentType = "opshub-site-gateway-windows-amd64.zip", "application/zip"
		file, release, err := agentgateway.OpenWindowsGatewayInstaller(dir)
		if err == nil {
			defer file.Close()
			if version := c.Query("version"); version != "" && version != release.Version {
				siteProtocolError(c, http.StatusConflict, "发布版本已更新，请刷新安装包列表")
				return
			}
			info, err := file.Stat()
			if err != nil {
				siteProtocolError(c, http.StatusServiceUnavailable, "暂时无法读取网关安装包")
				return
			}
			c.Header("Cache-Control", "no-store")
			c.Header("Content-Type", contentType)
			c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="opshub-site-gateway-windows-amd64-%s.zip"`, release.Version))
			http.ServeContent(c.Writer, c.Request, name, info.ModTime(), file)
			return
		}
		// Manual-only builds have no signed release and keep their legacy download.
		_, manifestErr := os.Stat(filepath.Join(dir, agentgateway.WindowsGatewayReleaseFile))
		if c.Query("version") != "" || !errors.Is(manifestErr, os.ErrNotExist) {
			siteProtocolError(c, http.StatusServiceUnavailable, "已签名的 Windows 网关安装包未发布或校验失败")
			return
		}
	default:
		siteProtocolError(c, http.StatusNotFound, "该平台没有站点网关制品")
		return
	}
	file := filepath.Join(dir, name)
	if _, err := os.Stat(file); err != nil {
		siteProtocolError(c, http.StatusNotFound, "站点网关制品尚未构建")
		return
	}
	c.Header("Content-Type", contentType)
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	c.File(file)
}

func siteGatewayID(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的标识")
		return 0, false
	}
	return uint(id), true
}

func (s *AgentService) siteGatewayIdentity(c *gin.Context) (*assetbiz.AgentSiteGateway, bool) {
	gateway, err := s.useCase.AuthenticateSiteGateway(c.Request.Context(), extractBearerToken(c.GetHeader("Authorization")))
	if err != nil {
		status := http.StatusServiceUnavailable
		if errors.Is(err, assetbiz.ErrSiteGatewayUnauthorized) || errors.Is(err, gorm.ErrRecordNotFound) {
			status = http.StatusUnauthorized
		}
		siteProtocolError(c, status, "站点网关身份校验失败")
		return nil, false
	}
	return gateway, true
}

func siteProtocolError(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"code": status, "message": message})
}
