//go:build mysqlintegration

package service

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestCapabilityShadowImportMapsKnownExternalDomainsMySQL(t *testing.T) {
	dsn := os.Getenv("OPSHUB_CAPABILITY_MYSQL_DSN")
	if dsn == "" {
		t.Skip("OPSHUB_CAPABILITY_MYSQL_DSN is required")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open MySQL: %v", err)
	}
	if err := db.AutoMigrate(
		&model.ClusterAddon{},
		&model.ClusterAddonTask{},
		&model.MigrationMapping{},
		&model.MigrationIssue{},
		&model.MigrationCheckpoint{},
	); err != nil {
		t.Fatalf("migrate test schema: %v", err)
	}

	now := time.Date(2026, time.September, 5, 7, 0, 0, 0, time.UTC)
	addons := []model.ClusterAddon{
		{ID: 1, ClusterID: 20, AddonKey: "traffic-gateway", DisplayName: "Traffic", Mode: "readonly", Status: "Ready", CreatedAt: now, UpdatedAt: now},
		{ID: 2, ClusterID: 20, AddonKey: "volume-browser", DisplayName: "Volume Browser", Mode: "readwrite", Status: "Ready", CreatedAt: now, UpdatedAt: now},
	}
	if err := db.Create(&addons).Error; err != nil {
		t.Fatalf("seed legacy add-ons: %v", err)
	}
	issues := []model.MigrationIssue{
		shadowImporterIntegrationIssue(now, 1, "MOVED_TO_NETWORK_DOMAIN"),
		shadowImporterIntegrationIssue(now, 2, "UNKNOWN_LEGACY_ADDON"),
	}
	if err := db.Create(&issues).Error; err != nil {
		t.Fatalf("seed superseded issues: %v", err)
	}

	for attempt := 0; attempt < 2; attempt++ {
		report, err := RunCapabilityV2ShadowImport(context.Background(), db)
		if err != nil {
			t.Fatalf("shadow import attempt %d: %v", attempt+1, err)
		}
		if report.Processed != 2 || report.Mapped != 2 || report.Issues != 0 {
			t.Fatalf("shadow import report attempt %d = %#v", attempt+1, report)
		}
	}

	var mappings []model.MigrationMapping
	if err := db.Order("source_pk ASC").Find(&mappings).Error; err != nil {
		t.Fatalf("list mappings: %v", err)
	}
	if len(mappings) != 2 || mappings[0].TargetType != "networkWorkbench" || mappings[1].TargetType != "storageWorkbench" {
		t.Fatalf("domain mappings = %#v", mappings)
	}
	for _, mapping := range mappings {
		if mapping.MigrationVersion != capabilityShadowImportVersion || mapping.TargetUID == "" {
			t.Fatalf("invalid mapping = %#v", mapping)
		}
	}

	var unresolved int64
	if err := db.Model(&model.MigrationIssue{}).Where("resolution_status = ?", "Unresolved").Count(&unresolved).Error; err != nil {
		t.Fatalf("count unresolved issues: %v", err)
	}
	if unresolved != 0 {
		t.Fatalf("unresolved issues = %d", unresolved)
	}
	var resolved []model.MigrationIssue
	if err := db.Where("resolution_status = ?", "Resolved").Order("source_pk ASC").Find(&resolved).Error; err != nil {
		t.Fatalf("list resolved issues: %v", err)
	}
	if len(resolved) != 2 {
		t.Fatalf("resolved issues = %#v", resolved)
	}
	for _, issue := range resolved {
		if issue.ResolvedAt == nil || issue.ResolutionNote == nil || *issue.ResolutionNote == "" {
			t.Fatalf("issue resolution is not auditable: %#v", issue)
		}
	}

	databaseEvidence, err := CollectLegacyDatabaseRetirementEvidence(context.Background(), db)
	if err != nil {
		t.Fatalf("collect retirement evidence: %v", err)
	}
	if databaseEvidence.LegacyAddons != 2 || databaseEvidence.LegacyTasks != 0 || databaseEvidence.MappedLegacyIDs != 2 ||
		databaseEvidence.UnmappedLegacyIDs != 0 || databaseEvidence.OpenMigrationIssues != 0 ||
		databaseEvidence.ResolvedMigrationIssues != 2 || databaseEvidence.PendingOrRunningTasks != 0 {
		t.Fatalf("retirement database evidence = %#v", databaseEvidence)
	}
}

func shadowImporterIntegrationIssue(now time.Time, sourceID uint64, reason string) model.MigrationIssue {
	sourcePK := strconv.FormatUint(sourceID, 10)
	return model.MigrationIssue{
		CapabilityV2Identity: model.CapabilityV2Identity{
			UID: capability.DeterministicUID(now, "shadow-import-integration-issue", sourcePK+"/"+reason),
		},
		SourceTable:          "k8s_cluster_addons",
		SourcePK:             sourcePK,
		SourceFragment:       "record",
		ReasonCode:           reason,
		EvidenceJSONRedacted: `{}`,
		Severity:             "Warning",
		ResolutionStatus:     "Unresolved",
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{
			CreatedAt: now,
			UpdatedAt: now,
		},
	}
}
