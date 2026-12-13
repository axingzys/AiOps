package asset

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func configureGovernanceTestKeyring(t *testing.T) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "keyring.json")
	writeTestCredentialKeyring(t, path, "fixture-key", map[string][]byte{"fixture-key": bytes.Repeat([]byte{11}, 32)})
	t.Setenv("OPSHUB_CREDENTIAL_KEYRING_FILE", path)
}

func TestGovernanceSecretCompatibility(t *testing.T) {
	configureGovernanceTestKeyring(t)
	const legacy = `{"smtpPassword":"fixture-password"}`
	for _, namespace := range []string{SSLCertificatePrivateKeyScope, SSLDNSProviderConfigScope, AlertChannelConfigScope, AlertReceiverChannelConfigScope, CloudAccountSecretKeyScope} {
		plaintext, err := ReadCompatibleResourceSecret(t.Context(), nil, namespace, 31, legacy)
		if err != nil || plaintext != legacy {
			t.Fatal("legacy component no longer readable")
		}
		first, err := EncryptCompatibleResourceSecret(t.Context(), nil, namespace, 31, legacy)
		if err != nil || !strings.HasPrefix(first, credentialEnvelopePrefixV2) || strings.Contains(first, legacy) {
			t.Fatal("write did not seal the stored value")
		}
		second, err := EncryptCompatibleResourceSecret(t.Context(), nil, namespace, 31, legacy)
		if err != nil || first == second {
			t.Fatal("independent writes reused the envelope")
		}
		if _, err := ReadCompatibleResourceSecret(t.Context(), nil, namespace, 32, first); err == nil {
			t.Fatal("ciphertext was accepted for a different row")
		}
		if _, err := ReadCompatibleResourceSecret(t.Context(), nil, "different_scope", 31, first); err == nil {
			t.Fatal("ciphertext was accepted for a different purpose")
		}
		if _, err := ReadCompatibleResourceSecret(t.Context(), nil, namespace, 31, "opshub:enc:damaged"); err == nil {
			t.Fatal("invalid envelope was returned as plaintext")
		}
	}
}

func inspectionChannelFixture(t *testing.T, cfg string) string {
	t.Helper()
	dispatch, err := json.Marshal(map[string]any{
		"channel":   map[string]any{"id": 7, "config": cfg, "unknownChannelField": "keep"},
		"receivers": []string{"fixture@localhost"},
	})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{
		"schedule": "original schedule",
		"channels": []map[string]any{{"id": 7, "snapshot": string(dispatch), "keeper": "keep"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(payload)
}

func TestInspectionSnapshotResourceRollback(t *testing.T) {
	configureGovernanceTestKeyring(t)
	legacy := inspectionChannelFixture(t, `{"smtpPassword":"fixture-password"}`)
	transform := func(value string, restore bool) (string, bool, error) {
		return transformInspectionChannelConfigs(value, func(id uint, namespace, stored string) (string, bool, error) {
			return convertGovernanceSecret(t.Context(), nil, namespace, id, stored, restore)
		})
	}
	ciphertext, changed, err := transform(legacy, false)
	if err != nil || !changed || strings.Contains(ciphertext, "fixture-password") || !strings.Contains(ciphertext, credentialEnvelopePrefixV2) {
		t.Fatal("inspection snapshot config was not encrypted")
	}
	if same, changed, err := transform(ciphertext, false); err != nil || changed || same != ciphertext {
		t.Fatal("rerunning the inspection conversion changed a current envelope")
	}
	if restored, changed, err := transform(ciphertext, true); err != nil || !changed || restored != legacy {
		t.Fatal("rollback did not restore the original snapshot")
	}
}

func TestMySQLGovernanceSecretMigration(t *testing.T) {
	dsn := os.Getenv("OPSHUB_RESOURCE_SECRET_TEST_DSN")
	if dsn == "" {
		t.Skip("OPSHUB_RESOURCE_SECRET_TEST_DSN is not configured")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil || !strings.HasPrefix(cfg.DBName, "opshub_secret_test_") {
		t.Fatal("migration fixture requires a disposable opshub_secret_test_ database")
	}
	configureGovernanceTestKeyring(t)
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("open migration fixture database")
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal("open migration fixture connection")
	}
	t.Cleanup(func() { _ = conn.Close() })
	values := []string{"fixture private key", `{"api_token":"fixture-token"}`, `{"smtpPassword":"fixture-password"}`, `{"smtpPassword":"fixture-password"}`, "fixture-password-cloud-secret"}
	snapshot := inspectionChannelFixture(t, values[2])
	values = append(values, snapshot, snapshot)
	for i, field := range governanceSecretFields {
		if err := db.Exec("CREATE TABLE " + field.table + " (id bigint unsigned PRIMARY KEY, " + field.column + " LONGTEXT)").Error; err != nil {
			t.Fatalf("create fixture table %s", field.table)
		}
		t.Cleanup(func() { _ = db.Migrator().DropTable(field.table) })
		if err := db.Exec("INSERT INTO "+field.table+" (id,"+field.column+") VALUES (1, ?)", values[i]).Error; err != nil {
			t.Fatalf("populate fixture table %s", field.table)
		}
	}
	assertStored := func(encrypted bool) {
		t.Helper()
		for i, field := range governanceSecretFields {
			var got string
			if err := db.Table(field.table).Select(field.column).Where("id = 1").Scan(&got).Error; err != nil {
				t.Fatalf("read %s", field.table)
			}
			if encrypted {
				if strings.Contains(got, "fixture-password") || !strings.Contains(got, credentialEnvelopePrefixV2) {
					t.Fatalf("%s did not receive a sealed value", field.table)
				}
			} else if got != values[i] {
				t.Fatalf("%s failed to retain the legacy format", field.table)
			}
		}
	}
	convert := func(restore, apply bool, expected int) {
		t.Helper()
		items, err := ConvertGovernanceSecrets(context.Background(), db, restore, apply)
		if err != nil || len(items) != len(governanceSecretFields) {
			t.Fatalf("migration: %v", err)
		}
		for _, item := range items {
			if item.Changes != expected {
				t.Fatalf("changes in %s: %d", item.Table, item.Changes)
			}
		}
	}
	convert(false, false, 1)
	assertStored(false)
	convert(false, true, 1)
	assertStored(true)
	convert(false, true, 0)
	convert(true, true, 1)
	assertStored(false)
	convert(true, true, 0)
}
