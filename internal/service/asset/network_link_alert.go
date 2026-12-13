package asset

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/logger"
	"github.com/ydcloud-dy/opshub/pkg/response"
	monitorservice "github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func (s *NetworkDeviceMonitorService) LinkChannels(c *gin.Context) {
	rows, err := s.repo.LinkChannels(c.Request.Context())
	if err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	response.Success(c, rows)
}

func (s *NetworkDeviceMonitorService) ConfigureLinkAlerts(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	var input struct {
		ChannelID *uint `json:"channelId" binding:"required"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorCode(c, http.StatusBadRequest, "告警通道配置无效")
		return
	}
	if err := s.repo.SetLinkChannel(c.Request.Context(), id, *input.ChannelID); err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	response.Success(c, nil)
}

func (s *NetworkDeviceMonitorService) pollLinkNotifications(ctx context.Context) {
	rows, err := s.repo.DueLinkNotifications(ctx, time.Now())
	if err != nil {
		if ctx.Err() == nil {
			logger.Warn("读取待发送链路告警失败", zap.Error(err))
		}
		return
	}
	for _, event := range rows {
		if ctx.Err() != nil {
			return
		}
		s.sendLinkNotification(ctx, event)
	}
}

func (s *NetworkDeviceMonitorService) sendLinkNotification(ctx context.Context, event asset.NetworkLinkEvent) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	lease := now.Add(2 * time.Minute)
	claimed, err := s.repo.ClaimLinkNotification(ctx, event.ID, now, lease)
	if err != nil || !claimed {
		return
	}
	_, monitor, err := s.repo.Device(ctx, event.DeviceID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return
	}
	message := networkLinkAlertMessage(event)
	status, channel := "cancelled", ""
	if monitor != nil && monitor.Enabled && monitor.LinkChannelID == event.ChannelID && event.ChannelID != 0 &&
		monitor.Generation == event.Generation && slices.Contains(monitor.KeyInterfaces, asset.NetworkInterfaceKey{Index: event.InterfaceIndex, Name: event.InterfaceName}) {
		channel, err = s.alerts.Dispatch(message, event.ChannelID)
		status = "success"
		if err != nil {
			status = "failed"
		}
	}
	done, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.repo.FinishLinkNotification(done, event, lease, status, channel, message.Message); err != nil {
		logger.Warn("保存链路告警投递结果失败", zap.Uint("eventID", event.ID), zap.Error(err))
	}
}

func networkLinkAlertMessage(event asset.NetworkLinkEvent) monitorservice.AlertMessage {
	label, severity, status := "关键接口掉线", "warning", "abnormal"
	if event.Kind == asset.NetworkLinkRecovered {
		label, severity, status = "关键接口恢复", "info", "normal"
	}
	host := asset.NetworkDeviceHost(event.DeviceAddress)
	interfaceName := event.InterfaceName
	if interfaceName == "" {
		interfaceName = fmt.Sprintf("接口 %d", event.InterfaceIndex)
	}
	timestamp := event.OccurredAt.In(time.Local).Format("2006-01-02 15:04:05")
	return monitorservice.AlertMessage{
		IdempotencyKey: fmt.Sprintf("network-link:%d", event.ID), AlertType: "network_link_" + event.Kind,
		ResourceType: asset.NetworkLinkResource, ResourceID: event.DeviceID, ResourceName: event.DeviceName,
		ResourceTarget: host, Domain: host, Metric: "interface_link", Severity: severity, Status: status, Timestamp: timestamp,
		SubjectText: label + " · " + event.DeviceName,
		Message:     fmt.Sprintf("%s · %s\n确认时间 %s\n%s", label, interfaceName, timestamp, event.DetailPath()),
	}
}
