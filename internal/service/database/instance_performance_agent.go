package database

import (
	"context"
	"errors"
	"net/http"

	"strings"
	"time"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/agentdb"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"gorm.io/gorm"
)

type instancePerformanceAgentAccess struct {
	hosts       assetbiz.HostRepo
	agents      assetbiz.AssetAgentRepo
	permissions rbacbiz.AssetPermissionRepo
}

func (s *Service) WithInstancePerformanceAgents(hosts assetbiz.HostRepo, agents assetbiz.AssetAgentRepo, permissions rbacbiz.AssetPermissionRepo) {
	s.performanceAgents = &instancePerformanceAgentAccess{hosts: hosts, agents: agents, permissions: permissions}
}

func (s *Service) ListInstancePerformanceAgents(c *gin.Context) {
	instance, _, ok := s.performanceAccess(c, dbbiz.DatabasePermissionDiagnosis|dbbiz.DatabasePermissionManage, false)
	if !ok {
		return
	}
	access := s.performanceAgents
	if access == nil {
		response.ErrorCode(c, http.StatusServiceUnavailable, "Agent 采集服务尚未配置")
		return
	}
	ctx := c.Request.Context()
	ids, err := access.permissions.GetUserAccessibleHostIDsWithPermission(ctx, rbacservice.GetUserID(c), rbacbiz.PermissionCollect)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "Agent 主机权限检查失败")
		return
	}
	result := make([]gin.H, 0)
	if len(ids) > 0 {
		items, _, err := access.agents.List(ctx, assetbiz.AgentListQuery{
			Keyword: c.Query("keyword"), AccessibleHostIDs: ids, Status: assetbiz.AgentStatusRunning,
			HeartbeatCutoff: time.Now().Add(-3 * time.Minute), Page: 1, PageSize: 30,
		})
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "查询 Agent 主机失败")
			return
		}
		for _, item := range items {
			host, err := access.hosts.GetByID(ctx, item.HostID)
			if err != nil || host == nil || host.AgentID == "" || host.AgentID != item.AgentID {
				continue
			}
			result = append(result, gin.H{
				"hostId": host.ID, "name": host.Name, "address": host.IP, "version": item.Version,
				"supported":         agentdb.SupportsVersion(item.Version, agentdb.RequiredVersion(instance.DBType, false)),
				"capacitySupported": agentdb.SupportsVersion(item.Version, agentdb.RequiredVersion(instance.DBType, true)),
			})
		}
	}
	response.Success(c, result)
}

func (s *Service) performanceAgentHost(c *gin.Context, hostID uint, minimumVersion string) (*assetbiz.Host, bool) {
	access := s.performanceAgents
	if access == nil {
		response.ErrorCode(c, http.StatusServiceUnavailable, "Agent 采集服务尚未配置")
		return nil, false
	}
	ctx := c.Request.Context()
	allowed, err := access.permissions.CheckHostOperationPermission(ctx, rbacservice.GetUserID(c), hostID, rbacbiz.PermissionCollect)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "Agent 主机权限检查失败")
		return nil, false
	}
	if !allowed {
		response.ErrorCode(c, http.StatusForbidden, "无权在此主机执行采集")
		return nil, false
	}
	host, err := access.hosts.GetByID(ctx, hostID)
	if err != nil || host == nil {
		response.ErrorCode(c, http.StatusNotFound, "Agent 主机不存在")
		return nil, false
	}
	agent, err := access.agents.GetByHostID(ctx, hostID)
	if err != nil || agent == nil || host.AgentID == "" || host.AgentID != agent.AgentID ||
		agent.Status != assetbiz.AgentStatusRunning || agent.LastHeartbeatAt == nil || time.Since(*agent.LastHeartbeatAt) > 3*time.Minute {
		response.ErrorCode(c, http.StatusConflict, "Agent 当前未在线")
		return nil, false
	}
	if !agentdb.SupportsVersion(agent.Version, minimumVersion) {
		response.ErrorCode(c, http.StatusConflict, "数据库采集需要升级到 "+minimumVersion)
		return nil, false
	}
	return host, true
}

func (s *Service) StartInstancePerformanceAgentTrial(c *gin.Context) {
	instance, _, ok := s.performanceAccess(c, dbbiz.DatabasePermissionDiagnosis|dbbiz.DatabasePermissionManage, false)
	if !ok {
		return
	}
	var req struct {
		HostID        uint   `json:"hostId" binding:"required"`
		Address       string `json:"address" binding:"max=255"`
		CredentialRef string `json:"credentialRef" binding:"required,max=64"`
	}
	if c.ShouldBindJSON(&req) != nil {
		response.ErrorCode(c, http.StatusBadRequest, "请选择 Agent 主机并填写本机凭据名称")
		return
	}
	host, ok := s.performanceAgentHost(c, req.HostID, agentdb.RequiredVersion(instance.DBType, false))
	if !ok {
		return
	}
	label := strings.TrimSpace(host.Name)
	if host.IP != "" && label != host.IP {
		label += " (" + host.IP + ")"
	}
	trial, err := s.useCase.StartInstancePerformanceAgentTrial(c.Request.Context(), instance.ID, host.ID, label, req.Address, req.CredentialRef)
	if err != nil {
		writeDatabaseError(c, "启动 Agent 试采失败: ", err)
		return
	}
	response.Success(c, trial)
}

// RegisterInstancePerformanceAgentRoutes authenticates the installed host Agent,
// using the same token and revocation checks as application log collection.
func (s *Service) RegisterInstancePerformanceAgentRoutes(group *gin.RouterGroup, authenticate func(context.Context, string) (uint, error)) {
	agentHost := func(c *gin.Context) (uint, bool) {
		c.Header("Cache-Control", "no-store")
		token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !ok || token == "" || authenticate == nil {
			c.AbortWithStatus(http.StatusUnauthorized)
			return 0, false
		}
		hostID, err := authenticate(c.Request.Context(), token)
		if err != nil || hostID == 0 {
			c.AbortWithStatus(http.StatusUnauthorized)
			return 0, false
		}
		return hostID, true
	}
	group.GET("/database-monitor-agent/config", func(c *gin.Context) {
		hostID, ok := agentHost(c)
		if !ok {
			return
		}
		result, err := s.useCase.InstancePerformanceAgentAssignments(c.Request.Context(), hostID, c.Request.UserAgent())
		if err != nil {
			c.AbortWithStatus(http.StatusInternalServerError)
			return
		}
		response.Success(c, result)
	})
	group.POST("/database-monitor-agent/capacity", func(c *gin.Context) {
		hostID, ok := agentHost(c)
		if !ok {
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, agentdb.CapacityRequestLimit)
		var report agentdb.CapacityReport
		if c.ShouldBindJSON(&report) != nil {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		replyAgentMonitorResult(c, s.useCase.ReportAgentCapacity(c.Request.Context(), hostID, report))
	})
	group.POST("/database-monitor-agent/performance", func(c *gin.Context) {
		hostID, ok := agentHost(c)
		if !ok {
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
		var report agentdb.PerformanceReport
		if c.ShouldBindJSON(&report) != nil {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		replyAgentMonitorResult(c, s.useCase.ReportInstancePerformanceAgent(c.Request.Context(), hostID, report))
	})
}

func replyAgentMonitorResult(c *gin.Context, err error) {
	switch {
	case err == nil:
		response.Success(c, nil)
	case errors.Is(err, dbbiz.ErrPerformanceAgentPayload):
		c.AbortWithStatus(http.StatusBadRequest)
	case errors.Is(err, dbbiz.ErrPerformanceAgentAssignment), errors.Is(err, gorm.ErrRecordNotFound):
		c.AbortWithStatus(http.StatusConflict)
	default:
		c.AbortWithStatus(http.StatusInternalServerError)
	}
}
