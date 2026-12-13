package asset

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type networkDeviceMonitorRepo struct {
	db *gorm.DB
}

func NewNetworkDeviceMonitorRepo(db *gorm.DB) asset.NetworkDeviceMonitorRepo {
	return &networkDeviceMonitorRepo{db: db}
}

func (r *networkDeviceMonitorRepo) Inventory(ctx context.Context) ([]asset.NetworkDevice, []asset.NetworkDeviceMonitor, error) {
	var devices []asset.NetworkDevice
	var monitors []asset.NetworkDeviceMonitor
	db := r.db.WithContext(ctx)
	if err := db.Order("id DESC").Find(&devices).Error; err != nil {
		return nil, nil, err
	}
	err := db.Find(&monitors).Error
	return devices, monitors, err
}

func (r *networkDeviceMonitorRepo) Device(ctx context.Context, id uint) (*asset.NetworkDevice, *asset.NetworkDeviceMonitor, error) {
	db := r.db.WithContext(ctx)
	var device asset.NetworkDevice
	if err := db.First(&device, id).Error; err != nil {
		return nil, nil, err
	}
	var monitor asset.NetworkDeviceMonitor
	err := db.First(&monitor, "device_id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &device, nil, nil
	}
	return &device, &monitor, err
}

func (r *networkDeviceMonitorRepo) Configure(ctx context.Context, id uint, input asset.NetworkDeviceMonitor) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		locked := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Session(&gorm.Session{})
		if input.Enabled {
			if input.CredentialID == 0 {
				return asset.ErrNetworkMonitorCredential
			}
			var credential asset.Credential
			err := locked.Select("id", "category", "target_type", "auth_method", "protocol", "type", "status", "expires_at").
				First(&credential, input.CredentialID).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return asset.ErrNetworkMonitorCredential
			}
			if err != nil {
				return err
			}
			if err := asset.ValidateCredentialForBinding(&credential, asset.CredentialOptionQuery{Purpose: asset.NetworkDeviceSNMPPurpose}); err != nil {
				return asset.ErrNetworkMonitorCredential
			}
		}
		var device asset.NetworkDevice
		if err := locked.Select("id").First(&device, id).Error; err != nil {
			return err
		}
		var current asset.NetworkDeviceMonitor
		err := locked.First(&current, "device_id = ?", id).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if !input.Enabled {
				return nil
			}
			input.DeviceID, input.Generation = id, 1
			input.NextPollAt = time.Now()
			return tx.Create(&input).Error
		}
		if err != nil {
			return err
		}
		if !input.Enabled {
			return tx.Model(&current).Updates(map[string]any{"enabled": false, "last_error": "", "link_states": nil, "alert_states": nil}).Error
		}
		if !current.Enabled || input.CredentialID != current.CredentialID || input.Port != current.Port || input.Auth != current.Auth || input.Privacy != current.Privacy || input.Context != current.Context {
			input.Generation = current.Generation + 1
		} else {
			input.Generation = current.Generation
		}
		if input.Generation == current.Generation && current.Enabled {
			return nil
		}
		input.NextPollAt = time.Now()
		return tx.Model(&current).Select("enabled", "credential_id", "port", "auth", "privacy", "context", "generation", "next_poll_at",
			"last_attempt_at", "last_success_at", "last_error", "snapshot", "link_states", "alert_states").Updates(&input).Error
	})
}

func (r *networkDeviceMonitorRepo) SetKeyInterface(ctx context.Context, id uint, key asset.NetworkInterfaceKey, enabled bool) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var monitor asset.NetworkDeviceMonitor
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&monitor, "device_id = ?", id).Error; err != nil {
			return err
		}
		if enabled && (monitor.Snapshot == nil || !slices.ContainsFunc(monitor.Snapshot.Ports, func(port asset.NetworkPortSample) bool {
			return port.Index == key.Index && port.Name == key.Name
		})) {
			return asset.ErrNetworkMonitorInterface
		}
		if enabled && slices.Contains(monitor.KeyInterfaces, key) {
			return nil
		}
		keys := slices.DeleteFunc(monitor.KeyInterfaces, func(current asset.NetworkInterfaceKey) bool { return current.Index == key.Index })
		if enabled {
			keys = append(keys, key)
		}
		states := slices.DeleteFunc(monitor.LinkStates, func(current asset.NetworkLinkState) bool { return current.Index == key.Index })
		return tx.Model(&monitor).Select("key_interfaces", "link_states").Updates(&asset.NetworkDeviceMonitor{KeyInterfaces: keys, LinkStates: states}).Error
	})
}

func (r *networkDeviceMonitorRepo) Due(ctx context.Context, now time.Time, limit int) ([]asset.NetworkDeviceMonitor, error) {
	var rows []asset.NetworkDeviceMonitor
	err := r.db.WithContext(ctx).Where("enabled = ? AND next_poll_at <= ?", true, now).Order("next_poll_at, device_id").Limit(limit).Find(&rows).Error
	return rows, err
}

func (r *networkDeviceMonitorRepo) Claim(ctx context.Context, row asset.NetworkDeviceMonitor, now time.Time) (bool, error) {
	result := r.db.WithContext(ctx).Model(&asset.NetworkDeviceMonitor{}).
		Where("device_id = ? AND enabled = ? AND generation = ? AND next_poll_at <= ?", row.DeviceID, true, row.Generation, now).
		Update("next_poll_at", row.NextPollAt)
	return result.RowsAffected == 1, result.Error
}

func (r *networkDeviceMonitorRepo) Record(ctx context.Context, row asset.NetworkDeviceMonitor, now time.Time, snapshot *asset.NetworkMonitorSnapshot, message string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current asset.NetworkDeviceMonitor
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("device_id = ? AND enabled = ? AND generation = ? AND next_poll_at = ?", row.DeviceID, true, row.Generation, row.NextPollAt).
			First(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		states, events := asset.EvaluateNetworkLinks(current, snapshot)
		alertStates, deviceAlerts := asset.EvaluateNetworkSNMPAlerts(current, snapshot)
		updates := &asset.NetworkDeviceMonitor{LastAttemptAt: &now, LastError: message, LinkStates: states, AlertStates: alertStates}
		fields := []string{"last_attempt_at", "last_error", "link_states", "alert_states"}
		if snapshot != nil {
			updates.LastSuccessAt, updates.Snapshot = &now, snapshot
			fields = append(fields, "last_success_at", "snapshot")
		}
		if err := tx.Model(&current).Select(fields).Updates(updates).Error; err != nil {
			return err
		}
		if len(events) == 0 && len(deviceAlerts) == 0 {
			return nil
		}
		var device asset.NetworkDevice
		if err := tx.Select("name", "address").First(&device, row.DeviceID).Error; err != nil {
			return err
		}
		for i := range events {
			events[i].DeviceName, events[i].DeviceAddress = device.Name, device.Address
		}
		if len(events) > 0 {
			if err := tx.Create(&events).Error; err != nil {
				return err
			}
		}
		for i := range deviceAlerts {
			deviceAlerts[i].DeviceName, deviceAlerts[i].DeviceAddress = device.Name, device.Address
		}
		if len(deviceAlerts) > 0 {
			if err := tx.Create(&deviceAlerts).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *networkDeviceMonitorRepo) Fresh(ctx context.Context, after time.Time) ([]asset.NetworkDeviceMonitor, error) {
	var rows []asset.NetworkDeviceMonitor
	err := r.db.WithContext(ctx).Select("device_id", "generation", "snapshot", "key_interfaces").
		Where("enabled = ? AND last_error = '' AND last_success_at >= ?", true, after).Find(&rows).Error
	return rows, err
}
