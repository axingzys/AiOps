package asset

import (
	"context"
	"errors"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *networkDeviceMonitorRepo) VPN(ctx context.Context, id uint) (*asset.NetworkDevice, *asset.NetworkDeviceVPN, error) {
	db := r.db.WithContext(ctx)
	var device asset.NetworkDevice
	if err := db.First(&device, id).Error; err != nil {
		return nil, nil, err
	}
	var monitor asset.NetworkDeviceVPN
	err := db.First(&monitor, "device_id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &device, nil, nil
	}
	return &device, &monitor, err
}

func (r *networkDeviceMonitorRepo) ConfigureVPN(ctx context.Context, id uint, input asset.NetworkDeviceVPN) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		locked := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Session(&gorm.Session{})
		if input.Enabled {
			var credential asset.Credential
			err := locked.Select("id", "category", "target_type", "auth_method", "protocol", "type", "status", "expires_at").First(&credential, input.CredentialID).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return asset.ErrNetworkVPNCredential
			}
			if err != nil {
				return err
			}
			if asset.ValidateCredentialForBinding(&credential, asset.CredentialOptionQuery{Purpose: asset.NetworkDeviceVPNPurpose}) != nil {
				return asset.ErrNetworkVPNCredential
			}
		}
		var device asset.NetworkDevice
		if err := locked.Select("id", "device_type").First(&device, id).Error; err != nil {
			return err
		}
		if device.DeviceType != "firewall" {
			return asset.ErrNetworkVPNDevice
		}
		var current asset.NetworkDeviceVPN
		err := locked.First(&current, "device_id = ?", id).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if !input.Enabled {
				return nil
			}
			input.DeviceID, input.Generation, input.NextPollAt = id, 1, time.Now()
			return tx.Create(&input).Error
		}
		if err != nil {
			return err
		}
		if current.Enabled == input.Enabled && (!input.Enabled ||
			current.CredentialID == input.CredentialID && current.Port == input.Port && current.Fingerprint == input.Fingerprint) {
			return nil
		}
		if !input.Enabled {
			input.CredentialID, input.Port, input.Fingerprint = current.CredentialID, current.Port, current.Fingerprint
		}
		input.Generation, input.NextPollAt = current.Generation+1, time.Now()
		return tx.Model(&current).Select("enabled", "credential_id", "port", "fingerprint", "generation", "next_poll_at",
			"last_attempt_at", "last_success_at", "last_inspect_at", "last_error", "online_count", "snapshot").Updates(&input).Error
	})
}

func (r *networkDeviceMonitorRepo) DueVPN(ctx context.Context, now time.Time, limit int) ([]asset.NetworkDeviceVPN, error) {
	var rows []asset.NetworkDeviceVPN
	err := r.db.WithContext(ctx).Select("device_id", "generation").Where("enabled = ? AND next_poll_at <= ?", true, now).
		Order("next_poll_at, device_id").Limit(limit).Find(&rows).Error
	return rows, err
}

func (r *networkDeviceMonitorRepo) ClaimVPN(ctx context.Context, row asset.NetworkDeviceVPN, now time.Time) (bool, error) {
	result := r.db.WithContext(ctx).Model(&asset.NetworkDeviceVPN{}).
		Where("device_id = ? AND enabled = ? AND generation = ? AND next_poll_at <= ?", row.DeviceID, true, row.Generation, now).
		Update("next_poll_at", row.NextPollAt)
	return result.RowsAffected == 1, result.Error
}

func (r *networkDeviceMonitorRepo) RecordVPN(ctx context.Context, row asset.NetworkDeviceVPN, now time.Time, snapshot *availabilityprobe.VPNUsers, message string) error {
	if snapshot == nil {
		return r.db.WithContext(ctx).Model(&asset.NetworkDeviceVPN{}).
			Where("device_id = ? AND enabled = ? AND generation = ? AND next_poll_at = ?", row.DeviceID, true, row.Generation, row.NextPollAt).
			Updates(map[string]any{"last_attempt_at": now, "last_error": message}).Error
	}
	didInspect := snapshot.Inspection != nil
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current asset.NetworkDeviceVPN
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("device_id = ? AND enabled = ? AND generation = ? AND next_poll_at = ?", row.DeviceID, true, row.Generation, row.NextPollAt).
			First(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		prevSnapshot := current.Snapshot
		enriched := asset.BuildNetworkVPNSnapshot(prevSnapshot, current.LastSuccessAt, snapshot, now)
		updates := &asset.NetworkDeviceVPN{
			LastAttemptAt: &now,
			LastSuccessAt: &now,
			OnlineCount:   &enriched.Count,
			Snapshot:      enriched,
		}
		fields := []string{"last_attempt_at", "last_success_at", "last_error", "online_count", "snapshot"}
		if didInspect {
			updates.LastInspectAt = &now
			fields = append(fields, "last_inspect_at")
		}
		if err := tx.Model(&current).Select(fields).Updates(updates).Error; err != nil {
			return err
		}

		var monitor asset.NetworkDeviceMonitor
		mErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&monitor, "device_id = ?", row.DeviceID).Error
		if errors.Is(mErr, gorm.ErrRecordNotFound) {
			return nil
		}
		if mErr != nil {
			return mErr
		}
		alertStates, deviceAlerts := asset.EvaluateNetworkSSHAlerts(monitor, prevSnapshot, enriched, now)
		if err := tx.Model(&monitor).Select("alert_states").Updates(&asset.NetworkDeviceMonitor{AlertStates: alertStates}).Error; err != nil {
			return err
		}
		if len(deviceAlerts) == 0 {
			return nil
		}
		var device asset.NetworkDevice
		if err := tx.Select("name", "address").First(&device, row.DeviceID).Error; err != nil {
			return err
		}
		for i := range deviceAlerts {
			deviceAlerts[i].DeviceName, deviceAlerts[i].DeviceAddress = device.Name, device.Address
		}
		return tx.Create(&deviceAlerts).Error
	})
}

func (r *networkDeviceMonitorRepo) FreshVPN(ctx context.Context, after time.Time) ([]asset.NetworkDeviceVPN, error) {
	var rows []asset.NetworkDeviceVPN
	err := r.db.WithContext(ctx).Select("device_id", "generation", "last_success_at", "online_count", "snapshot").
		Where("enabled = ? AND last_error = '' AND last_success_at >= ?", true, after).Find(&rows).Error
	return rows, err
}
