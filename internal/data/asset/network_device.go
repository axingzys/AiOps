package asset

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type networkDeviceRepo struct {
	db *gorm.DB
}

func NewNetworkDeviceRepo(db *gorm.DB) asset.NetworkDeviceRepo {
	return &networkDeviceRepo{db: db}
}

func (r *networkDeviceRepo) List(ctx context.Context, query asset.NetworkDeviceQuery) ([]asset.NetworkDevice, int64, error) {
	rows := make([]asset.NetworkDevice, 0)
	db := r.db.WithContext(ctx).Model(&asset.NetworkDevice{})
	if keyword := strings.TrimSpace(query.Keyword); keyword != "" {
		escaped := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(keyword)
		pattern := "%" + escaped + "%"
		db = db.Where("(asset_network_devices.name LIKE ? ESCAPE '!' OR asset_network_devices.address LIKE ? ESCAPE '!')", pattern, pattern)
	}
	if query.DeviceType != "" {
		db = db.Where("asset_network_devices.device_type = ?", query.DeviceType)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 || int64(query.Page-1) > (total-1)/int64(query.PageSize) {
		return rows, total, nil
	}
	err := db.Select("asset_network_devices.*, COALESCE(credentials.name, '') AS credential_name").
		Joins("LEFT JOIN credentials ON credentials.id = asset_network_devices.credential_id AND credentials.deleted_at IS NULL").
		Order("asset_network_devices.id DESC").
		Offset((query.Page - 1) * query.PageSize).
		Limit(query.PageSize).
		Find(&rows).Error
	return rows, total, err
}

func (r *networkDeviceRepo) Get(ctx context.Context, id uint) (*asset.NetworkDevice, error) {
	var row asset.NetworkDevice
	err := r.db.WithContext(ctx).Model(&asset.NetworkDevice{}).
		Select("asset_network_devices.*, COALESCE(credentials.name, '') AS credential_name").
		Joins("LEFT JOIN credentials ON credentials.id = asset_network_devices.credential_id AND credentials.deleted_at IS NULL").
		Where("asset_network_devices.id = ?", id).
		First(&row).Error
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *networkDeviceRepo) Save(ctx context.Context, device *asset.NetworkDevice) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var credential asset.Credential
		// Serialize new bindings with deletion of the referenced credential.
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "name", "status", "expires_at", "category", "target_type", "protocol", "auth_method", "type").
			First(&credential, device.CredentialID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w，凭据不存在", asset.ErrNetworkDeviceCredential)
		}
		if err != nil {
			return err
		}

		var current asset.NetworkDevice
		if device.ID != 0 {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Select("id", "address", "device_type", "credential_id").First(&current, device.ID).Error; err != nil {
				return err
			}
		}
		if current.CredentialID != device.CredentialID {
			if err := asset.ValidateCredentialForBinding(&credential, asset.CredentialOptionQuery{Purpose: asset.NetworkDeviceCredentialPurpose}); err != nil {
				return fmt.Errorf("%w，%s", asset.ErrNetworkDeviceCredential, err)
			}
		}
		if device.ID == 0 {
			err = tx.Create(device).Error
		} else {
			addressChanged := asset.NetworkDeviceHost(current.Address) != asset.NetworkDeviceHost(device.Address)
			err = tx.Model(&current).Select("name", "device_type", "address", "credential_id", "remark", "updated_at").Updates(device).Error
			if err == nil && addressChanged {
				err = tx.Model(&asset.NetworkDeviceMonitor{}).Where("device_id = ?", device.ID).
					Updates(map[string]any{"enabled": false, "generation": gorm.Expr("generation + 1"), "snapshot": nil, "key_interfaces": nil, "link_states": nil, "alert_states": nil,
						"last_success_at": nil, "last_attempt_at": nil, "last_error": ""}).Error
			}
			if err == nil && (addressChanged || current.DeviceType == "firewall" && device.DeviceType != "firewall") {
				if err := tx.Model(&current).Update("vpn_portal_monitor_id", 0).Error; err != nil {
					return err
				}
				err = tx.Model(&asset.NetworkDeviceVPN{}).Where("device_id = ?", device.ID).
					Updates(map[string]any{"enabled": false, "generation": gorm.Expr("generation + 1"), "snapshot": nil,
						"last_success_at": nil, "last_attempt_at": nil, "last_inspect_at": nil, "last_error": "", "online_count": nil}).Error
			}
		}
		device.CredentialName = credential.Name
		return err
	})
}

func (r *networkDeviceRepo) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Delete(&asset.NetworkDevice{}, id)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		if err := tx.Delete(&asset.NetworkDeviceMonitor{}, "device_id = ?", id).Error; err != nil {
			return err
		}
		if err := tx.Delete(&asset.NetworkLinkEvent{}, "device_id = ?", id).Error; err != nil {
			return err
		}
		if err := tx.Delete(&asset.NetworkDeviceAlertEvent{}, "device_id = ?", id).Error; err != nil {
			return err
		}
		return tx.Delete(&asset.NetworkDeviceVPN{}, "device_id = ?", id).Error
	})
}
