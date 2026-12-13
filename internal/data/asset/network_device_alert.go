package asset

import (
	"context"
	"errors"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *networkDeviceMonitorRepo) DeviceAlerts(ctx context.Context, id uint) ([]asset.NetworkDeviceAlertEvent, error) {
	rows := make([]asset.NetworkDeviceAlertEvent, 0)
	err := r.db.WithContext(ctx).Where("device_id = ?", id).Order("occurred_at DESC, id DESC").Limit(30).Find(&rows).Error
	return rows, err
}

func (r *networkDeviceMonitorRepo) SetAlertPolicy(ctx context.Context, id uint, policy asset.NetworkAlertPolicy) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var m asset.NetworkDeviceMonitor
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("device_id", "link_channel_id").First(&m, "device_id = ?", id).Error; err != nil {
			return err
		}
		if policy.ChannelID != 0 {
			var channel model.AlertChannel
			err := tx.Select("id").Where("enabled = ?", true).First(&channel, policy.ChannelID).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return asset.ErrNetworkLinkChannel
			}
			if err != nil {
				return err
			}
		}
		return tx.Model(&m).Select("alert_policy", "link_channel_id").Updates(&asset.NetworkDeviceMonitor{
			AlertPolicy:   &policy,
			LinkChannelID: policy.ChannelID,
		}).Error
	})
}

func (r *networkDeviceMonitorRepo) TriggerInspect(ctx context.Context, id uint, now time.Time) error {
	result := r.db.WithContext(ctx).Model(&asset.NetworkDeviceVPN{}).
		Where("device_id = ? AND enabled = ?", id, true).
		Updates(map[string]any{"last_inspect_at": nil, "next_poll_at": now})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *networkDeviceMonitorRepo) DueDeviceAlertNotifications(ctx context.Context, now time.Time) ([]asset.NetworkDeviceAlertEvent, error) {
	var rows []asset.NetworkDeviceAlertEvent
	err := r.db.WithContext(ctx).Where("delivery = ? AND next_delivery <= ?", "pending", now).
		Order("next_delivery, id").Limit(8).Find(&rows).Error
	return rows, err
}

func (r *networkDeviceMonitorRepo) ClaimDeviceAlertNotification(ctx context.Context, id uint, now, leaseUntil time.Time) (bool, error) {
	result := r.db.WithContext(ctx).Model(&asset.NetworkDeviceAlertEvent{}).
		Where("id = ? AND delivery = ? AND next_delivery <= ?", id, "pending", now).Update("next_delivery", leaseUntil)
	return result.RowsAffected == 1, result.Error
}

func (r *networkDeviceMonitorRepo) FinishDeviceAlertNotification(ctx context.Context, event asset.NetworkDeviceAlertEvent, leaseUntil time.Time, status, channel, message string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&event).Where("delivery = ? AND next_delivery = ?", "pending", leaseUntil).
			Updates(map[string]any{"delivery": status, "next_delivery": nil})
		if result.Error != nil || result.RowsAffected == 0 || status == "cancelled" {
			return result.Error
		}
		severity := event.Severity
		if event.Kind == "recovered" {
			severity = "info"
		} else if severity == "" {
			severity = "warning"
		}
		errorMsg := ""
		if status == "failed" {
			errorMsg = "告警投递失败，请检查通道配置"
		}
		return tx.Create(&model.AlertLog{
			AlertType:      event.AlertType,
			ResourceType:   asset.NetworkDeviceAlertResource,
			ResourceID:     event.DeviceID,
			ResourceName:   event.DeviceName,
			ResourceTarget: event.DeviceAddress,
			Metric:         "network_device_health",
			Severity:       severity,
			Status:         status,
			Message:        message,
			ChannelType:    channel,
			ErrorMsg:       errorMsg,
			SentAt:         time.Now(),
			DetailPath:     event.DetailPath(),
		}).Error
	})
}
