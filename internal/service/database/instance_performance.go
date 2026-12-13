package database

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/agentdb"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

func (s *Service) GetInstancePerformance(c *gin.Context) {
	s.getInstancePerformance(c, false)
}

func (s *Service) GetMySQLPerformance(c *gin.Context) {
	s.getInstancePerformance(c, true)
}

func (s *Service) getInstancePerformance(c *gin.Context, mysqlOnly bool) {
	instance, permissions, ok := s.performanceAccess(c, dbbiz.DatabasePermissionDiagnosis, mysqlOnly)
	if !ok {
		return
	}
	var window time.Duration
	switch c.DefaultQuery("range", "1h") {
	case "15m":
		window = 15 * time.Minute
	case "1h":
		window = time.Hour
	case "24h":
		window = 24 * time.Hour
	case "7d":
		window = 7 * 24 * time.Hour
	case "15d":
		window = 15 * 24 * time.Hour
	default:
		response.ErrorCode(c, http.StatusBadRequest, "无效的性能趋势范围")
		return
	}

	ctx, userID := c.Request.Context(), rbacservice.GetUserID(c)
	includeCapacity, canConfigure, canConfigureCapacity := false, false, false
	if s.menuPermissionChecker != nil {
		var err error
		includeCapacity, err = s.menuPermissionChecker(ctx, userID, menuDatabaseCapacityView)
		if err == nil && permissions&dbbiz.DatabasePermissionManage != 0 {
			canConfigure, err = s.menuPermissionChecker(ctx, userID, menuDatabaseInstanceUpdate)
		}
		if err == nil && canConfigure && agentdb.EngineSupported(instance.DBType) {
			canConfigureCapacity, err = s.menuPermissionChecker(ctx, userID, "database:capacity:collect")
		}
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "实例性能权限检查失败")
			return
		}
	}
	result, err := s.useCase.GetInstancePerformance(ctx, instance.ID, instance.DBType, window, includeCapacity)
	if err != nil {
		writeDatabaseError(c, "读取实例性能失败: ", err)
		return
	}
	if !canConfigure {
		result.AgentTarget, result.AgentTrial = nil, nil
	}
	result.CanConfigure, result.CanConfigureCapacity = canConfigure, canConfigureCapacity
	response.Success(c, result)
}

func (s *Service) ConfigureInstancePerformance(c *gin.Context) {
	s.configureInstancePerformance(c, false)
}

func (s *Service) ConfigureMySQLPerformance(c *gin.Context) {
	s.configureInstancePerformance(c, true)
}

func (s *Service) configureInstancePerformance(c *gin.Context, mysqlOnly bool) {
	instance, _, ok := s.performanceAccess(c, dbbiz.DatabasePermissionDiagnosis|dbbiz.DatabasePermissionManage, mysqlOnly)
	if !ok {
		return
	}
	var req struct {
		Enabled              *bool  `json:"enabled" binding:"required"`
		IntervalSeconds      int    `json:"intervalSeconds" binding:"oneof=10 30"`
		Collector            string `json:"collector" binding:"omitempty,oneof=server agent"`
		TrialRevision        string `json:"trialRevision" binding:"omitempty,uuid"`
		AgentCapacityEnabled *bool  `json:"agentCapacityEnabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "请指定采集状态和 10 或 30 秒的采样间隔")
		return
	}
	ctx := c.Request.Context()
	var config *dbbiz.InstancePerformanceConfig
	if req.TrialRevision != "" || req.AgentCapacityEnabled != nil || req.Collector == dbbiz.PerformanceCollectorServer {
		var err error
		config, err = s.useCase.GetInstancePerformanceConfig(ctx, instance.ID)
		if err != nil {
			writeDatabaseError(c, "读取采集设置失败: ", err)
			return
		}
	}
	hostID := uint(0)
	if config != nil {
		hostID = config.AgentHostID
	}
	if req.TrialRevision != "" {
		if req.Collector != dbbiz.PerformanceCollectorAgent || config == nil || config.AgentTrial == nil ||
			config.AgentTrial.Revision != req.TrialRevision {
			response.ErrorCode(c, http.StatusConflict, "需要先完成当前实例的 Agent 试采")
			return
		}
		hostID = config.AgentTrialHostID
		if _, ok := s.performanceAgentHost(c, hostID, agentdb.RequiredVersion(instance.DBType, false)); !ok {
			return
		}
	}
	changingCapacity := req.AgentCapacityEnabled != nil ||
		(config != nil && config.AgentCapacityEnabled && (req.Collector == dbbiz.PerformanceCollectorServer || req.TrialRevision != ""))
	if changingCapacity {
		if s.menuPermissionChecker == nil {
			response.ErrorCode(c, http.StatusInternalServerError, "容量采集权限检查未配置")
			return
		}
		allowed, err := s.menuPermissionChecker(ctx, rbacservice.GetUserID(c), "database:capacity:collect")
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "容量采集权限检查失败")
			return
		}
		if !allowed {
			response.ErrorCode(c, http.StatusForbidden, "无权修改容量采集方式")
			return
		}
		capacityEnabled := config != nil && config.AgentCapacityEnabled && req.Collector != dbbiz.PerformanceCollectorServer
		if req.AgentCapacityEnabled != nil {
			capacityEnabled = *req.AgentCapacityEnabled
		}
		if capacityEnabled {
			if _, ok := s.performanceAgentHost(c, hostID, agentdb.RequiredVersion(instance.DBType, true)); !ok {
				return
			}
		}
	}
	if err := s.useCase.ConfigureInstancePerformanceCollector(c.Request.Context(), instance.ID, instance.DBType, *req.Enabled, req.IntervalSeconds, req.Collector, req.TrialRevision, req.AgentCapacityEnabled); err != nil {
		writeDatabaseError(c, "保存采集设置失败: ", err)
		return
	}
	response.Success(c, gin.H{"enabled": *req.Enabled, "intervalSeconds": req.IntervalSeconds})
}

func (s *Service) performanceAccess(c *gin.Context, required uint, mysqlOnly bool) (*dbbiz.DatabaseInstanceVO, uint, bool) {
	id, ok := parseUintParam(c, "id", "实例ID")
	if !ok {
		return nil, 0, false
	}
	scope, ok := s.databasePermissionScope(c, required)
	if !ok {
		return nil, 0, false
	}
	ctx := c.Request.Context()
	permissions := dbbiz.DatabasePermissionAll
	if scope.enforced && !scope.admin {
		var err error
		permissions, err = s.permissionRepo.GetUserInstancePermissions(ctx, scope.userID, id)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "数据库实例权限检查失败")
			return nil, 0, false
		}
		if permissions&required != required {
			response.ErrorCode(c, http.StatusForbidden, "无权操作该数据库实例的性能采集")
			return nil, 0, false
		}
	}
	instance, err := s.useCase.GetInstance(ctx, id)
	if err != nil {
		writeDatabaseError(c, "查询失败: ", err)
		return nil, 0, false
	}
	if mysqlOnly && instance.DBType != dbbiz.DBTypeMySQL {
		response.ErrorCode(c, http.StatusBadRequest, "此接口仅支持 MySQL")
		return nil, 0, false
	}
	if instance.DBType == dbbiz.DBTypePostgreSQL && s.permissionRepo != nil && !scope.admin {
		wholeInstance, err := s.wholeInstancePermissions(ctx, scope, id)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "数据库权限检查失败")
			return nil, 0, false
		}
		permissions &= wholeInstance
		if permissions&required != required {
			response.ErrorCode(c, http.StatusForbidden, "PostgreSQL 实例概况汇总整个实例，需要全部数据库的相应权限。可在授权库查看会话、慢 SQL 或容量。")
			return nil, 0, false
		}
	}
	return instance, permissions, true
}

func wholeInstancePerformancePermissions(grants []*dbbiz.DatabaseInstancePermission) uint {
	var mask uint
	for _, grant := range grants {
		if grant != nil && grant.DatabaseScope == "all" {
			mask |= grant.Permissions
		}
	}
	return mask
}
