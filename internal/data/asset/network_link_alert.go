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

func (r *networkDeviceMonitorRepo) LinkEvents(ctx context.Context, id uint) ([]asset.NetworkLinkEvent, error) {
	rows := make([]asset.NetworkLinkEvent, 0)
	err := r.db.WithContext(ctx).Where("device_id = ?", id).Order("occurred_at DESC, id DESC").Limit(30).Find(&rows).Error
	return rows, err
}

func (r *networkDeviceMonitorRepo) LinkEvent(ctx context.Context, deviceID, id uint) (*asset.NetworkLinkEvent, error) {
	var row asset.NetworkLinkEvent
	err := r.db.WithContext(ctx).Where("device_id = ?", deviceID).First(&row, id).Error
	return &row, err
}

func (r *networkDeviceMonitorRepo) LinkChannels(ctx context.Context) ([]asset.NetworkLinkChannel, error) {
	rows := make([]asset.NetworkLinkChannel, 0)
	err := r.db.WithContext(ctx).Model(&model.AlertChannel{}).Select("id", "name", "channel_type").
		Where("enabled = ?", true).Order("name, id").Find(&rows).Error
	return rows, err
}

func (r *networkDeviceMonitorRepo) SetLinkChannel(ctx context.Context, id, channelID uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var m asset.NetworkDeviceMonitor
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("device_id").First(&m, "device_id = ?", id).Error; err != nil {
			return err
		}
		if channelID != 0 {
			var channel model.AlertChannel
			err := tx.Select("id").Where("enabled = ?", true).First(&channel, channelID).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return asset.ErrNetworkLinkChannel
			}
			if err != nil {
				return err
			}
		}
		return tx.Model(&m).Update("link_channel_id", channelID).Error
	})
}

func (r *networkDeviceMonitorRepo) DueLinkNotifications(ctx context.Context, now time.Time) ([]asset.NetworkLinkEvent, error) {
	var rows []asset.NetworkLinkEvent
	err := r.db.WithContext(ctx).Where("delivery = ? AND next_delivery <= ?", "pending", now).
		Order("next_delivery, id").Limit(8).Find(&rows).Error
	return rows, err
}

func (r *networkDeviceMonitorRepo) ClaimLinkNotification(ctx context.Context, id uint, now, leaseUntil time.Time) (bool, error) {
	result := r.db.WithContext(ctx).Model(&asset.NetworkLinkEvent{}).
		Where("id = ? AND delivery = ? AND next_delivery <= ?", id, "pending", now).Update("next_delivery", leaseUntil)
	return result.RowsAffected == 1, result.Error
}

func (r *networkDeviceMonitorRepo) FinishLinkNotification(ctx context.Context, event asset.NetworkLinkEvent, leaseUntil time.Time, status, channel, message string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&event).Where("delivery = ? AND next_delivery = ?", "pending", leaseUntil).
			Updates(map[string]any{"delivery": status, "next_delivery": nil})
		if result.Error != nil || result.RowsAffected == 0 || status == "cancelled" {
			return result.Error
		}
		severity, errorMsg := "warning", ""
		if event.Kind == asset.NetworkLinkRecovered {
			severity = "info"
		}
		if status == "failed" {
			errorMsg = "告警投递失败，请检查通道配置"
		}
		return tx.Create(&model.AlertLog{AlertType: "network_link_" + event.Kind,
			ResourceType: asset.NetworkLinkResource, ResourceID: event.DeviceID, ResourceName: event.DeviceName,
			ResourceTarget: event.DeviceAddress, Metric: "interface_link", Severity: severity, Status: status,
			Message: message, ChannelType: channel, ErrorMsg: errorMsg, SentAt: time.Now(), DetailPath: event.DetailPath()}).Error
	})
}

func (r *networkDeviceMonitorRepo) SetVPNPortalMonitor(ctx context.Context, id, monitorID uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var device asset.NetworkDevice
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "device_type").First(&device, id).Error; err != nil {
			return err
		}
		if device.DeviceType != "firewall" {
			return asset.ErrNetworkVPNDevice
		}
		return tx.Model(&device).Update("vpn_portal_monitor_id", monitorID).Error
	})
}
