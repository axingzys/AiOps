package asset

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// ResourceSecretMigrationResult contains counts only. Never return the stored
// value or an SQL error that might include it.
type ResourceSecretMigrationResult struct {
	Table   string
	Column  string
	Changes int
}

// ConvertGovernanceSecrets scans all supported rows, including soft-deleted
// rows, for the operator's explicit migration or rollback. An applying pass
// locks each batch and commits only after all three fields were checked.
func ConvertGovernanceSecrets(ctx context.Context, db *gorm.DB, restorePlaintext, apply bool) ([]ResourceSecretMigrationResult, error) {
	var result []ResourceSecretMigrationResult
	db = db.WithContext(ctx).Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	err := db.Transaction(func(tx *gorm.DB) error {
		for _, field := range governanceSecretFields {
			if !tx.Migrator().HasTable(field.table) {
				continue
			}
			item, err := convertGovernanceSecretField(ctx, tx, field, restorePlaintext, apply)
			if err != nil {
				return err
			}
			result = append(result, item)
		}
		return nil
	})
	if err != nil {
		var rowError *resourceSecretMigrationError
		if errors.As(err, &rowError) {
			return nil, rowError
		}
		return nil, errors.New("资源密文转换事务未提交")
	}
	return result, nil
}

type resourceSecretMigrationError struct {
	field resourceSecretField
	id    uint
}

func (e *resourceSecretMigrationError) Error() string {
	return fmt.Sprintf("无法转换资源密文 %s.%s，记录 ID %d", e.field.table, e.field.column, e.id)
}

func convertGovernanceSecretField(ctx context.Context, tx *gorm.DB, field resourceSecretField, restorePlaintext, apply bool) (ResourceSecretMigrationResult, error) {
	result := ResourceSecretMigrationResult{Table: field.table, Column: field.column}
	cursor := uint(0)
	for {
		var rows []struct {
			ID          uint
			SecretValue string
		}
		query := tx.Table(field.table).Select("id, "+field.column+" AS secret_value").
			Where("id > ? AND LENGTH("+field.column+") > 0", cursor).Order("id").Limit(100)
		if restorePlaintext {
			query = query.Where("INSTR("+field.column+", ?) > 0", resourceSecretEnvelopeMarker)
		}
		if apply {
			query = query.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := query.Find(&rows).Error; err != nil {
			return result, &resourceSecretMigrationError{field: field, id: cursor}
		}
		if len(rows) == 0 {
			return result, nil
		}
		for _, row := range rows {
			cursor = row.ID
			next, changed, err := field.transform(row.ID, row.SecretValue, func(id uint, namespace, value string) (string, bool, error) {
				return convertGovernanceSecret(ctx, tx, namespace, id, value, restorePlaintext)
			})
			if err != nil {
				return result, &resourceSecretMigrationError{field: field, id: row.ID}
			}
			if !changed {
				continue
			}
			if apply {
				update := tx.Table(field.table).Where("id = ?", row.ID).UpdateColumn(field.column, next)
				if update.Error != nil || update.RowsAffected != 1 {
					return result, &resourceSecretMigrationError{field: field, id: row.ID}
				}
			}
			result.Changes++
		}
	}
}

func convertGovernanceSecret(ctx context.Context, db *gorm.DB, namespace string, id uint, stored string, restorePlaintext bool) (string, bool, error) {
	if strings.HasPrefix(stored, resourceSecretEnvelopeMarker) {
		plaintext, err := DecryptResourceSecret(ctx, db, namespace, id, stored)
		if err != nil || !restorePlaintext {
			return stored, false, err
		}
		if len(plaintext) > legacyResourceSecretMaxBytes {
			return "", false, errors.New("资源配置超过兼容存储上限")
		}
		return plaintext, true, nil
	}
	if restorePlaintext || stored == "" {
		return stored, false, nil
	}
	ciphertext, err := EncryptCompatibleResourceSecret(ctx, db, namespace, id, stored)
	return ciphertext, err == nil, err
}
