package asset

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
	monitorserver "github.com/ydcloud-dy/opshub/plugins/monitor/server"
	"gorm.io/gorm"
)

func (s *NetworkDeviceMonitorService) addVPNPortal(ctx context.Context, userID uint, device *asset.NetworkDevice, canManage bool, result gin.H) {
	if device.DeviceType != "firewall" {
		return
	}
	allowed, err := s.auth.HasMenuPermission(ctx, userID, monitorserver.AvailabilityMenuPermission)
	if err != nil || !allowed {
		return
	}
	result["canConfigurePortal"] = canManage
	if device.VPNPortalMonitorID != 0 {
		portal, err := s.portal(ctx, userID, device.VPNPortalMonitorID)
		if err != nil {
			result["portalUnavailable"] = true
			return
		}
		result["vpnPortal"] = portal
	}
}

func (s *NetworkDeviceMonitorService) ConfigureVPNPortal(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	var input struct {
		MonitorID *uint `json:"monitorId" binding:"required"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorCode(c, http.StatusBadRequest, "入口探测配置无效")
		return
	}
	ctx := c.Request.Context()
	if *input.MonitorID != 0 {
		if _, err := s.portal(ctx, rbacservice.GetUserID(c), *input.MonitorID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				response.ErrorCode(c, http.StatusBadRequest, "请选择有权限查看的 HTTPS 可用性监控")
			} else {
				writeNetworkMonitorError(c, err)
			}
			return
		}
	}
	if err := s.repo.SetVPNPortalMonitor(ctx, id, *input.MonitorID); err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	response.Success(c, nil)
}
