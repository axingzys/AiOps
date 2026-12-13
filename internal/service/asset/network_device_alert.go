package asset

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/logger"
	"github.com/ydcloud-dy/opshub/pkg/response"
	monitorservice "github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func (s *NetworkDeviceMonitorService) ConfigureAlertPolicy(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	var input asset.NetworkAlertPolicy
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorCode(c, http.StatusBadRequest, "设备告警策略配置无效")
		return
	}
	if input.CPUThreshold < 0 || input.CPUThreshold > 100 ||
		input.MemoryThreshold < 0 || input.MemoryThreshold > 100 ||
		input.TemperatureThreshold < 0 || input.TemperatureThreshold > 200 ||
		input.UtilizationThreshold < 0 || input.UtilizationThreshold > 100 ||
		input.VPNPoolThreshold < 0 || input.VPNPoolThreshold > 100 ||
		input.CertExpireDays < 0 || input.CertExpireDays > 365 {
		response.ErrorCode(c, http.StatusBadRequest, "告警阈值超出允许范围")
		return
	}
	if err := s.repo.SetAlertPolicy(c.Request.Context(), id, input); err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	response.Success(c, nil)
}

func (s *NetworkDeviceMonitorService) TriggerInspection(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	if err := s.repo.TriggerInspect(c.Request.Context(), id, time.Now()); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.ErrorCode(c, http.StatusBadRequest, "请先启用设备的 SSH/VPN 采集")
			return
		}
		writeNetworkMonitorError(c, err)
		return
	}
	response.Success(c, nil)
}

func (s *NetworkDeviceMonitorService) pollDeviceAlertNotifications(ctx context.Context) {
	rows, err := s.repo.DueDeviceAlertNotifications(ctx, time.Now())
	if err != nil {
		if ctx.Err() == nil {
			logger.Warn("读取待发送网络设备告警失败", zap.Error(err))
		}
		return
	}
	for _, event := range rows {
		if ctx.Err() != nil {
			return
		}
		s.sendDeviceAlertNotification(ctx, event)
	}
}

func (s *NetworkDeviceMonitorService) sendDeviceAlertNotification(ctx context.Context, event asset.NetworkDeviceAlertEvent) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	lease := now.Add(2 * time.Minute)
	claimed, err := s.repo.ClaimDeviceAlertNotification(ctx, event.ID, now, lease)
	if err != nil || !claimed {
		return
	}
	_, monitor, err := s.repo.Device(ctx, event.DeviceID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return
	}
	message := networkDeviceAlertMessage(event)
	status, channel := "cancelled", ""
	if monitor != nil && monitor.Enabled && monitor.EffectiveAlertPolicy().ChannelID == event.ChannelID &&
		event.ChannelID != 0 && monitor.Generation == event.Generation {
		channel, err = s.alerts.Dispatch(message, event.ChannelID)
		status = "success"
		if err != nil {
			status = "failed"
		}
	}
	done, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.repo.FinishDeviceAlertNotification(done, event, lease, status, channel, message.Message); err != nil {
		logger.Warn("保存网络设备告警投递结果失败", zap.Uint("eventID", event.ID), zap.Error(err))
	}
}

func networkDeviceAlertMessage(event asset.NetworkDeviceAlertEvent) monitorservice.AlertMessage {
	host := asset.NetworkDeviceHost(event.DeviceAddress)
	severity := event.Severity
	status := "abnormal"
	if event.Kind == "recovered" {
		severity = "info"
		status = "normal"
	} else if severity == "" {
		severity = "warning"
	}
	timestamp := event.OccurredAt.In(time.Local).Format("2006-01-02 15:04:05")
	detail := event.Detail
	if detail == "" {
		detail = event.Summary
	}
	return monitorservice.AlertMessage{
		IdempotencyKey: fmt.Sprintf("network-device-alert:%d", event.ID),
		AlertType:      event.AlertType,
		ResourceType:   asset.NetworkDeviceAlertResource,
		ResourceID:     event.DeviceID,
		ResourceName:   event.DeviceName,
		ResourceTarget: host,
		Domain:         host,
		Metric:         "network_device_health",
		Severity:       severity,
		Status:         status,
		Timestamp:      timestamp,
		SubjectText:    event.Summary + " · " + event.DeviceName,
		Message:        fmt.Sprintf("%s\n%s\n确认时间 %s\n%s", event.Summary, detail, timestamp, event.DetailPath()),
	}
}
