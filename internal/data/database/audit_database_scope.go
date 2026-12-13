package database

import (
	"context"
	"strings"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/gorm"
)

// AuditDatabaseScope applies the current database catalogue visibility to audit rows.
func AuditDatabaseScope(ctx context.Context) func(*gorm.DB) *gorm.DB {
	return resourceDatabaseScope(ctx, "database_query_audits")
}

func resourceDatabaseScope(ctx context.Context, table string) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		access, restricted := dbbiz.DatabaseAuditAccessFromContext(ctx)
		if !restricted {
			return db
		}
		// Compatibility preserves access to historical rows without a database.
		// In whitelist mode those PostgreSQL rows require a whole-instance grant.
		// Filter before COUNT, pagination and CSV export.
		initial := `COALESCE(NULLIF(TRIM(i.default_database), ''), TRIM(c.username)) COLLATE utf8mb4_0900_bin`
		predicate := ""
		if !access.Strict {
			predicate = `database_query_audits.database_name = '' OR `
		}
		predicate += `EXISTS (
SELECT 1 FROM database_instances i LEFT JOIN credentials c ON c.id = i.credential_id
WHERE i.id = database_query_audits.instance_id AND i.deleted_at IS NULL AND (i.db_type <> 'postgresql' OR `
		if access.Compatibility {
			predicate += `database_query_audits.database_name = ` + initial + "))"
			return db.Where("(" + strings.ReplaceAll(predicate, "database_query_audits", table) + ")")
		}
		predicate += `EXISTS (SELECT 1 FROM database_instance_permissions p
JOIN sys_user_role ur ON ur.role_id = p.role_id
JOIN sys_role r ON r.id = ur.role_id
WHERE p.instance_id = i.id AND p.deleted_at IS NULL AND r.deleted_at IS NULL AND r.status = 1
AND ur.user_id = ? AND (p.permissions & ?) > 0 AND (
p.database_scope = 'all' OR `
		if access.Strict {
			predicate += `database_query_audits.database_name <> '' AND (`
		}
		predicate += `(p.database_scope = 'selected' AND JSON_CONTAINS(IF(JSON_VALID(p.database_names), p.database_names, '[]'), JSON_QUOTE(database_query_audits.database_name))) OR
(p.database_scope IN ('', 'default') AND database_query_audits.database_name = ` + initial + `)))))`
		if access.Strict {
			predicate += ")"
		}
		predicate = strings.ReplaceAll(predicate, "database_query_audits", table)
		return db.Where("("+predicate+")", access.UserID, access.Required)
	}
}
