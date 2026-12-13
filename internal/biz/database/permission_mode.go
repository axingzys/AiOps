package database

import "strings"

const (
	DatabasePermissionModeOpenCompat = "open_compat"
	DatabasePermissionModeAutoCompat = "auto_compat"
	DatabasePermissionModeWhitelist  = "whitelist"

	DatabasePermissionElevated      = DatabasePermissionQueryUnlimited | DatabasePermissionWriteExplain | DatabasePermissionDDL
	DatabasePermissionCompatibility = DatabasePermissionAll &^ DatabasePermissionElevated
)

func ParseDatabasePermissionMode(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "compat", DatabasePermissionModeAutoCompat:
		return DatabasePermissionModeAutoCompat, true
	case DatabasePermissionModeOpenCompat:
		return DatabasePermissionModeOpenCompat, true
	case DatabasePermissionModeWhitelist:
		return DatabasePermissionModeWhitelist, true
	default:
		return DatabasePermissionModeAutoCompat, false
	}
}

func DatabasePermissionsEnforced(mode string, hasRules bool) bool {
	return mode == DatabasePermissionModeWhitelist || (mode != DatabasePermissionModeOpenCompat && hasRules)
}
