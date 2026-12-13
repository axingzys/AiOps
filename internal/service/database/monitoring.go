package database

import (
	"context"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

func (s *Service) ListMonitoringInstances(c *gin.Context) {
	var req dbbiz.DatabaseInstanceListRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的数据库筛选条件")
		return
	}
	scope, ok := s.databasePermissionScope(c, dbbiz.DatabasePermissionDiagnosis)
	if !ok {
		return
	}
	applyInstancePermissionScope(&req, scope)
	ctx := c.Request.Context()

	checkMenu := func(code string) (bool, error) {
		if scope.admin {
			return true, nil
		}
		if s.menuPermissionChecker == nil {
			return false, nil
		}
		return s.menuPermissionChecker(ctx, scope.userID, code)
	}

	canReadReplication, err := checkMenu("database:replica:view")
	if err != nil {
		writeDatabaseError(c, "复制权限检查失败: ", err)
		return
	}
	canViewTopology, _ := checkMenu("database:topology:view")
	canViewCapacity, _ := checkMenu("database:capacity:view")
	canUpdateInstance, _ := checkMenu("database:instance:update")

	rows, err := s.useCase.ListMonitoringInstances(ctx, req, func(instance *dbbiz.DatabaseInstance) (dbbiz.DatabaseMonitoringAccess, error) {
		permissions := dbbiz.DatabasePermissionAll
		if instance.DBType == dbbiz.DBTypePostgreSQL {
			var err error
			permissions, err = s.wholeInstancePermissions(ctx, scope, instance.ID)
			if err != nil {
				return dbbiz.DatabaseMonitoringAccess{}, err
			}
		} else if scope.enforced && !scope.admin && s.permissionRepo != nil {
			var err error
			permissions, err = s.permissionRepo.GetUserInstancePermissions(ctx, scope.userID, instance.ID)
			if err != nil {
				return dbbiz.DatabaseMonitoringAccess{}, err
			}
		}
		return dbbiz.DatabaseMonitoringAccess{
			InstanceMetrics: permissions&dbbiz.DatabasePermissionDiagnosis != 0,
			Replication:     canReadReplication && permissions&dbbiz.DatabasePermissionTopology != 0,
			Topology:        canViewTopology && permissions&dbbiz.DatabasePermissionTopology != 0,
			Capacity:        canViewCapacity && permissions&dbbiz.DatabasePermissionDiagnosis != 0,
			CanConfigure:    canUpdateInstance && permissions&dbbiz.DatabasePermissionManage != 0,
		}, nil
	})
	if err != nil {
		writeDatabaseError(c, "读取数据库监控失败: ", err)
		return
	}

	s.correlateMonitoringHosts(ctx, scope, rows)
	response.Success(c, rows)
}

func (s *Service) correlateMonitoringHosts(ctx context.Context, scope *databasePermissionScope, rows []dbbiz.DatabaseMonitoringInstance) {
	if len(rows) == 0 || s.performanceAgents == nil || s.performanceAgents.hosts == nil {
		return
	}
	var allowedSet map[uint]bool
	if !scope.admin {
		if s.performanceAgents.permissions == nil {
			return
		}
		ids, err := s.performanceAgents.permissions.GetUserAccessibleHostIDsWithPermission(ctx, scope.userID, rbacbiz.PermissionView)
		if err != nil || len(ids) == 0 {
			return
		}
		allowedSet = make(map[uint]bool, len(ids))
		for _, id := range ids {
			allowedSet[id] = true
		}
	}

	hostByID := make(map[uint]*assetbiz.Host)
	hostByIP := make(map[string]*assetbiz.Host)
	now := time.Now()

	resolveByID := func(id uint) *assetbiz.Host {
		if id == 0 {
			return nil
		}
		if !scope.admin && !allowedSet[id] {
			return nil
		}
		if h, ok := hostByID[id]; ok {
			return h
		}
		h, err := s.performanceAgents.hosts.GetByID(ctx, id)
		if err != nil || h == nil {
			hostByID[id] = nil
			return nil
		}
		hostByID[id] = h
		return h
	}

	resolveByIP := func(ip string) *assetbiz.Host {
		ip = strings.TrimSpace(ip)
		if ip == "" || ip == "127.0.0.1" || ip == "localhost" {
			return nil
		}
		if h, ok := hostByIP[ip]; ok {
			return h
		}
		h, err := s.performanceAgents.hosts.GetByIP(ctx, ip)
		if err != nil || h == nil || (!scope.admin && !allowedSet[h.ID]) {
			hostByIP[ip] = nil
			return nil
		}
		hostByIP[ip] = h
		return h
	}

	for i := range rows {
		var host *assetbiz.Host
		if rows[i].AgentHostID > 0 {
			host = resolveByID(rows[i].AgentHostID)
		}
		if host == nil && rows[i].HostIP != "" {
			host = resolveByIP(rows[i].HostIP)
		}
		if host == nil {
			continue
		}
		ip := strings.TrimSpace(host.PrimaryPrivateIP)
		if ip == "" {
			ip = strings.TrimSpace(host.IP)
		}
		online := evaluateCorrelatedHostOnline(host, now)
		health := "offline"
		if online {
			maxUsage := math.Max(host.CPUUsage, math.Max(host.MemoryUsage, host.DiskUsage))
			switch {
			case maxUsage >= 90:
				health = "critical"
			case maxUsage >= 75:
				health = "warning"
			default:
				health = "healthy"
			}
		}
		rows[i].Host = &dbbiz.DatabaseMonitoringHostBrief{
			HostID:       host.ID,
			Name:         host.Name,
			IP:           ip,
			OSType:       strings.ToLower(strings.TrimSpace(host.OSType)),
			Online:       online,
			HealthStatus: health,
			CPUUsage:     math.Round(host.CPUUsage*10) / 10,
			MemoryUsage:  math.Round(host.MemoryUsage*10) / 10,
			DiskUsage:    math.Round(host.DiskUsage*10) / 10,
		}
	}
}

func evaluateCorrelatedHostOnline(host *assetbiz.Host, now time.Time) bool {
	if host == nil {
		return false
	}
	if strings.TrimSpace(host.AgentID) != "" || host.ManagementMode == assetbiz.ManagementModeAgent {
		if host.AgentLastHeartbeatAt != nil && now.Sub(*host.AgentLastHeartbeatAt) <= 3*time.Minute {
			return true
		}
		if host.AgentLastReportAt != nil && now.Sub(*host.AgentLastReportAt) <= 3*time.Minute {
			return true
		}
		return false
	}
	return host.Status == 1
}

func (s *Service) wholeInstancePermissions(ctx context.Context, scope *databasePermissionScope, id uint) (uint, error) {
	if s.permissionRepo == nil || scope.admin {
		return dbbiz.DatabasePermissionAll, nil
	}
	if scope.permissionMode == dbbiz.DatabasePermissionModeOpenCompat {
		return dbbiz.DatabasePermissionCompatibility, nil
	}
	if repo, ok := s.permissionRepo.(dbbiz.DatabaseScopePermissionRepo); ok && scope.enforced {
		grants, err := repo.GetUserDatabaseGrants(ctx, scope.userID, id)
		if err != nil {
			return 0, err
		}
		return wholeInstancePerformancePermissions(grants), nil
	}
	return 0, nil
}
