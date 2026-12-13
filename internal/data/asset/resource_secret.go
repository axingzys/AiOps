package asset

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"gorm.io/gorm"
)

const (
	SSLCertificatePrivateKeyScope   = "ssl_certificate_private_key"
	SSLDNSProviderConfigScope       = "ssl_dns_provider_config"
	AlertChannelConfigScope         = "alert_channel_config"
	AlertReceiverChannelConfigScope = "alert_receiver_channel_config"
	CloudAccountSecretKeyScope      = "cloud_account_secret_key"
)

const (
	resourceSecretEnvelopeMarker = "opshub:enc:"
	legacyResourceSecretMaxBytes = 65535
)

var resourceSecretNamespace = regexp.MustCompile(`^[a-z_]{1,40}$`)

// ReadCompatibleResourceSecret accepts values written before at-rest encryption.
// A value marked as ciphertext must be successfully authenticated before use.
func ReadCompatibleResourceSecret(ctx context.Context, db *gorm.DB, namespace string, id uint, stored string) (string, error) {
	if strings.HasPrefix(stored, resourceSecretEnvelopeMarker) {
		return DecryptResourceSecret(ctx, db, namespace, id, stored)
	}
	return stored, nil
}

// EncryptCompatibleResourceSecret keeps new values within the previous TEXT
// capacity, so the rollback command can always restore the previous format.
func EncryptCompatibleResourceSecret(ctx context.Context, db *gorm.DB, namespace string, id uint, plaintext string) (string, error) {
	if len(plaintext) > legacyResourceSecretMaxBytes {
		return "", fmt.Errorf("资源配置超过兼容存储上限")
	}
	return EncryptResourceSecret(ctx, db, namespace, id, plaintext)
}

// Reuse the credential keyring and authenticated envelope format. A separate
// field namespace prevents a resource payload being used as a login secret.
func EncryptResourceSecret(ctx context.Context, db *gorm.DB, namespace string, id uint, plaintext string) (string, error) {
	if id == 0 || !resourceSecretNamespace.MatchString(namespace) {
		return "", fmt.Errorf("资源密文作用域无效")
	}
	return (&credentialRepo{db: db}).encryptEnvelopeV2(ctx, id, "resource_"+namespace, plaintext)
}
func DecryptResourceSecret(ctx context.Context, db *gorm.DB, namespace string, id uint, ciphertext string) (string, error) {
	if id == 0 || !resourceSecretNamespace.MatchString(namespace) {
		return "", fmt.Errorf("资源密文作用域无效")
	}
	return (&credentialRepo{db: db}).decryptWithScope(ctx, id, "resource_"+namespace, ciphertext)
}

type resourceSecretField struct {
	table, column, namespace string
}

var governanceSecretFields = []resourceSecretField{
	{"ssl_certificates", "private_key", SSLCertificatePrivateKeyScope},
	{"ssl_dns_providers", "config", SSLDNSProviderConfigScope},
	{"alert_channels", "config", AlertChannelConfigScope},
	{"alert_receiver_channels", "config", AlertReceiverChannelConfigScope},
	{"cloud_accounts", "secret_key", CloudAccountSecretKeyScope},
	{"asset_host_inspection_batches", "notification_snapshot_json", ""},
	{"asset_host_inspection_deliveries", "payload_json", ""},
}

func (f resourceSecretField) transform(id uint, value string, transform scopedResourceSecretTransform) (string, bool, error) {
	if f.namespace == "" {
		return transformInspectionChannelConfigs(value, transform)
	}
	return transform(id, f.namespace, value)
}

var encryptedResourceFields = []resourceSecretField{
	{"availability_monitors", "request_ciphertext", "availability_request"},
	{"availability_notifications", "snapshot_ciphertext", "availability_notification"},
}

func rewrapResourceSecrets(ctx context.Context, tx *gorm.DB, activeKeyID string, activeKey []byte) (int, error) {
	updated := 0
	// The governance fields may still contain legacy plaintext until the
	// separate migration runs. Rotate only their existing encrypted values.
	for _, field := range governanceSecretFields {
		count, err := rewrapResourceField(ctx, tx, field, true, activeKeyID, activeKey)
		if err != nil {
			return updated, err
		}
		updated += count
	}
	for _, field := range encryptedResourceFields {
		count, err := rewrapResourceField(ctx, tx, field, false, activeKeyID, activeKey)
		if err != nil {
			return updated, err
		}
		updated += count
	}
	return updated, nil
}

func rewrapResourceField(ctx context.Context, tx *gorm.DB, field resourceSecretField, allowLegacy bool, activeKeyID string, activeKey []byte) (int, error) {
	updated := 0

	if !tx.Migrator().HasTable(field.table) {
		return 0, nil
	}
	cursor := uint(0)
	for {
		var rows []struct {
			ID         uint
			Ciphertext string
		}
		query := tx.Table(field.table).Select("id,"+field.column+" AS ciphertext").
			Where("id > ? AND LENGTH("+field.column+") > 0", cursor)
		if allowLegacy {
			query = query.Where("INSTR("+field.column+", ?) > 0", resourceSecretEnvelopeMarker)
		}
		if err := query.Order("id").Limit(200).Find(&rows).Error; err != nil {
			return updated, err
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			cursor = row.ID
			next, changed, err := field.transform(row.ID, row.Ciphertext, func(id uint, namespace, value string) (string, bool, error) {
				if allowLegacy && !strings.HasPrefix(value, resourceSecretEnvelopeMarker) {
					return value, false, nil
				}
				return rewrapCredentialEnvelopeV2(ctx, id, "resource_"+namespace, value, activeKeyID, activeKey)
			})
			if err != nil {
				return updated, fmt.Errorf("资源 %s.%s/%d 密文轮换失败", field.table, field.column, row.ID)
			}
			if changed {
				if err := tx.Table(field.table).Where("id = ?", row.ID).Update(field.column, next).Error; err != nil {
					return updated, err
				}
				updated++
			}
		}
	}
	return updated, nil
}
