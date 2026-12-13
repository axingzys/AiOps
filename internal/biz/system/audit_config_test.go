package system

import "testing"

func TestAuditRetentionKeysHaveIndependentPersistedGroups(t *testing.T) {
	for _, key := range []string{ConfigKeyAuditLogCriticalRetentionDays, ConfigKeyAuditLogTransportRetentionDays, "log_retention_deletion_enabled"} {
		cfg, ok := DefaultConfigs[key]
		if !ok || cfg.Group != ConfigGroupAuditLog {
			t.Fatalf("audit key %s would not round-trip in its config group", key)
		}
	}
	if DefaultConfigs["log_retention_deletion_enabled"].Value != "false" {
		t.Fatal("historical deletion must default closed")
	}
}
