package database

import (
	"strings"
	"testing"
)

func TestTrimVersionText(t *testing.T) {
	raw := "Release Version: v7.5.0\nEdition: Community\nGit Commit Hash: abc123\n"
	got := trimVersionText(raw)
	if strings.Contains(got, "\n") {
		t.Fatalf("trimVersionText should flatten newlines, got %q", got)
	}
	if !strings.Contains(got, "Release Version") || !strings.Contains(got, "Git Commit Hash") {
		t.Fatalf("trimVersionText lost content: %q", got)
	}
}

func TestJoinVersionParts(t *testing.T) {
	got := joinVersionParts("OceanBase MySQL", "5.7.25", "OceanBase 4.3.0")
	for _, expected := range []string{"OceanBase MySQL", "5.7.25", "OceanBase 4.3.0"} {
		if !strings.Contains(got, expected) {
			t.Fatalf("joinVersionParts missing %q in %q", expected, got)
		}
	}
}

func TestJoinVersionPartsDeduplicates(t *testing.T) {
	got := joinVersionParts("TiDB", "TiDB")
	if got != "TiDB" {
		t.Fatalf("joinVersionParts duplicate result = %q", got)
	}
}

func TestNormalizePostgreSQLVersionInfoUsesShortServerVersion(t *testing.T) {
	detail := "PostgreSQL 14.19 (Debian 14.19-1.pgdg12+1) on x86_64-pc-linux-gnu, compiled by gcc (Debian 12.2.0-14+deb12u1) 12.2.0, 64-bit"
	version, versionDetail := normalizePostgreSQLVersionInfo("14.19", detail)
	if version != "14.19" {
		t.Fatalf("version = %q, want 14.19", version)
	}
	if versionDetail != detail {
		t.Fatalf("versionDetail was not preserved: %q", versionDetail)
	}
	if len([]rune(versionDetail)) <= 120 {
		t.Fatalf("test fixture should exceed old varchar(120) limit, got len=%d", len([]rune(versionDetail)))
	}
}

func TestNormalizePostgreSQLVersionInfoExtractsFallbackShortVersion(t *testing.T) {
	detail := "PostgreSQL 16.11 (Debian 16.11-1.pgdg13+1) on x86_64-pc-linux-gnu"
	version, versionDetail := normalizePostgreSQLVersionInfo("", detail)
	if version != "16.11" {
		t.Fatalf("version = %q, want 16.11", version)
	}
	if versionDetail != detail {
		t.Fatalf("versionDetail = %q, want %q", versionDetail, detail)
	}
}
