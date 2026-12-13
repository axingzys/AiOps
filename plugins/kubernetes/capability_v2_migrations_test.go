package kubernetes

import (
	"io/fs"
	"strings"
	"testing"
)

func TestEmbeddedCapabilityV2MigrationsAreOrderedAndParseable(t *testing.T) {
	files, err := fs.Glob(capabilityV2MigrationFiles, "migrations/20260905_*.sql")
	if err != nil || len(files) != 13 {
		t.Fatalf("embedded migrations = %#v, %v", files, err)
	}
	for _, filename := range files {
		contents, readErr := capabilityV2MigrationFiles.ReadFile(filename)
		if readErr != nil {
			t.Fatal(readErr)
		}
		statements, splitErr := splitMySQLMigration(string(contents))
		if splitErr != nil || len(statements) == 0 {
			t.Fatalf("%s statements=%d err=%v", filename, len(statements), splitErr)
		}
		for _, statement := range statements {
			if strings.HasPrefix(strings.TrimSpace(statement), "--") {
				t.Fatalf("comment leaked into statement for %s", filename)
			}
		}
	}
}

func TestSplitMySQLMigrationPreservesQuotedSemicolons(t *testing.T) {
	statements, err := splitMySQLMigration("-- comment\nSELECT 'a;b'; /* ignored */ SELECT `semi;colon`; # final\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(statements) != 2 || statements[0] != "SELECT 'a;b'" || statements[1] != "SELECT `semi;colon`" {
		t.Fatalf("unexpected statements: %#v", statements)
	}
}
