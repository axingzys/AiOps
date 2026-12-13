package database

import (
	"strings"
	"testing"
)

func TestBuildPostgresSourceAccessManagedBlock(t *testing.T) {
	block := buildPostgresSourceAccessManagedBlock(postgresSourceAccessPlanInput{
		InstanceID:      47,
		RunnerHostID:    45,
		BackupUsername:  "opshub_barman",
		RunnerCIDR:      "192.168.1.15/32",
		AuthMethod:      "scram-sha-256",
		ManagedBlockKey: "instance-47-runner-45",
	})

	for _, want := range []string{
		"# BEGIN OPSHUB MANAGED POSTGRES BARMAN instance-47-runner-45",
		"host    all             opshub_barman    192.168.1.15/32    scram-sha-256",
		"host    replication     opshub_barman    192.168.1.15/32    scram-sha-256",
		"# END OPSHUB MANAGED POSTGRES BARMAN instance-47-runner-45",
	} {
		if !strings.Contains(block, want) {
			t.Fatalf("managed block missing %q:\n%s", want, block)
		}
	}
}

func TestBuildPostgresSourceAccessApplyScriptSupportsHostAndDocker(t *testing.T) {
	plan := postgresSourceAccessPlan{
		InstanceID:      47,
		RunnerHostID:    45,
		BackupUsername:  "postgres",
		RunnerCIDR:      "192.168.1.15/32",
		AuthMethod:      "scram-sha-256",
		HBAFile:         "/var/lib/postgresql/data/pg_hba.conf",
		DataDirectory:   "/var/lib/postgresql/data",
		SourcePort:      5432,
		ManagedBlockKey: "instance-47-runner-45",
		ManagedBlock: buildPostgresSourceAccessManagedBlock(postgresSourceAccessPlanInput{
			BackupUsername:  "postgres",
			RunnerCIDR:      "192.168.1.15/32",
			AuthMethod:      "scram-sha-256",
			ManagedBlockKey: "instance-47-runner-45",
		}),
	}
	script := buildPostgresSourceAccessApplyScript(plan)

	for _, want := range []string{
		"OPSHUB_PG_HBA_FILE=/var/lib/postgresql/data/pg_hba.conf",
		"opshub-pg-hba-backups",
		"cleanup_legacy_opshub_hba_backups \"$target\"",
		"docker ps",
		"docker exec -i \"$cid\" sh -s",
		"OPSHUB_PG_SOURCE_ACCESS_APPLIED=1",
		"kill -HUP 1",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("apply script missing %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, "cp \"$target\" \"$target.opshub-") {
		t.Fatalf("apply script must not leave backup files beside pg_hba.conf in PGDATA:\n%s", script)
	}
	if strings.Contains(script, "PASSWORD") || strings.Contains(script, "PGPASSWORD") {
		t.Fatalf("apply script must not contain database secrets:\n%s", script)
	}
}

func TestBuildPostgresSourceAccessRollbackScriptRemovesManagedBlock(t *testing.T) {
	plan := postgresSourceAccessPlan{
		HBAFile:         "/etc/postgresql/14/main/pg_hba.conf",
		DataDirectory:   "/var/lib/postgresql/14/main",
		SourcePort:      5432,
		ManagedBlockKey: "instance-47-runner-45",
	}
	script := buildPostgresSourceAccessRollbackScript(plan)

	for _, want := range []string{
		"OPSHUB_PG_HBA_FILE=/etc/postgresql/14/main/pg_hba.conf",
		"remove_opshub_block",
		"OPSHUB_PG_SOURCE_ACCESS_ROLLED_BACK=1",
		"docker exec -i \"$cid\" sh -s",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("rollback script missing %q:\n%s", want, script)
		}
	}
}
