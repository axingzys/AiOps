//go:build mysqlintegration

// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
)

// TestMySQLIntegrationLegacyToNewOwnershipHandoff proves the property which a
// SQL mock cannot: the ownership CAS participates in the caller's transaction.
// A later submission failure rolls the epoch back; a committed handoff advances
// it once and immediately fences the legacy bridge.
func TestMySQLIntegrationLegacyToNewOwnershipHandoff(t *testing.T) {
	db, sqlDB := openMySQLIntegrationDatabase(t)
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Errorf("close MySQL integration connection: %v", err)
		}
	})
	applyEngineOwnershipIntegrationDDL(t, db)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	now := time.Now().UTC().Truncate(time.Millisecond)
	clusterResult, err := sqlDB.ExecContext(ctx, "INSERT INTO k8s_clusters () VALUES ()")
	if err != nil {
		t.Fatalf("create ownership integration cluster: %v", err)
	}
	clusterID, err := clusterResult.LastInsertId()
	if err != nil || clusterID <= 0 {
		t.Fatalf("read ownership integration cluster id: id=%d err=%v", clusterID, err)
	}

	repository := model.Repository{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: mustMySQLIntegrationUID(t)},
		RepositoryKey:        "ownership-" + mustMySQLIntegrationUID(t),
		DisplayName:          "Ownership integration fixture",
		RepositoryType:       model.RepositoryTypeHelmOCI,
		URL:                  "oci://invalid.example.test/ownership-fixture",
		TrustPolicyJSON:      `{}`,
		Enabled:              true,
		SyncStatus:           model.RepositorySyncStatusNeverSynced,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{
			CreatedAt: now, UpdatedAt: now,
		},
	}
	if err := db.WithContext(ctx).Create(&repository).Error; err != nil {
		t.Fatalf("create ownership integration repository: %v", err)
	}
	packageKey := "ownership-" + strings.ToLower(mustMySQLIntegrationUID(t))
	packageRecord := model.Package{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: mustMySQLIntegrationUID(t)},
		PackageKey:           packageKey,
		RepositoryID:         repository.ID,
		SourceName:           "ownership-fixture",
		DisplayName:          "Ownership fixture",
		Description:          "transaction fencing integration fixture",
		Category:             "integration-test",
		PackageKind:          model.CapabilityCatalogKindSuite,
		DeliveryType:         "helm",
		MaintainersJSON:      `[]`,
		LifecycleStatus:      model.PackageLifecycleStatusActive,
		RiskLevel:            "Low",
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{
			CreatedAt: now, UpdatedAt: now,
		},
	}
	if err := db.WithContext(ctx).Create(&packageRecord).Error; err != nil {
		t.Fatalf("create ownership integration package: %v", err)
	}
	installationUID := mustMySQLIntegrationUID(t)
	scopeDigest := sha256.Sum256([]byte(installationUID))
	scope := "installation:" + hex.EncodeToString(scopeDigest[:])
	installation := model.Installation{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: installationUID},
		ClusterID:            uint64(clusterID),
		PackageID:            packageRecord.ID,
		ReleaseName:          "ownership-fixture",
		Namespace:            "ownership-integration",
		ManagementMode:       model.InstallationManagementModeLegacyManaged,
		LifecycleStatus:      model.InstallationLifecycleStatusInstalled,
		NextRevisionNumber:   1,
		Generation:           1,
		ObservedGeneration:   1,
		SyncStatus:           "Synced",
		HealthStatus:         "Healthy",
		OwnershipKey:         scope,
		CreatedBy:            1,
		UpdatedBy:            1,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{
			CreatedAt: now, UpdatedAt: now,
		},
	}
	if err := db.WithContext(ctx).Create(&installation).Error; err != nil {
		t.Fatalf("create ownership integration installation: %v", err)
	}
	ownership := model.EngineOwnership{
		ScopeKey: scope, Owner: model.EngineOwnerLegacy, OwnershipEpoch: 7,
		UpdatedAt: now, UpdatedBy: 1,
	}
	if err := db.WithContext(ctx).Create(&ownership).Error; err != nil {
		t.Fatalf("create ownership integration row: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		if cleanupErr := db.WithContext(cleanupCtx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("id = ?", installation.ID).Delete(&model.Installation{}).Error; err != nil {
				return err
			}
			if err := tx.Where("scope_key = ?", scope).Delete(&model.EngineOwnership{}).Error; err != nil {
				return err
			}
			if err := tx.Where("id = ?", packageRecord.ID).Delete(&model.Package{}).Error; err != nil {
				return err
			}
			if err := tx.Where("id = ?", repository.ID).Delete(&model.Repository{}).Error; err != nil {
				return err
			}
			return tx.Exec("DELETE FROM k8s_clusters WHERE id = ?", clusterID).Error
		}); cleanupErr != nil {
			t.Errorf("clean ownership integration fixture: %v", cleanupErr)
		}
	})

	request := LegacyToNewOwnershipTransition{
		ScopeKey: scope, ClusterID: uint64(clusterID), PackageKey: packageRecord.PackageKey,
		LegacyAddonKey: "ownership-fixture", ExpectedEpoch: 7, ActorID: 42,
	}
	forcedRollback := errors.New("force operation submission rollback")
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, transitionErr := TransitionLegacyToNew(ctx, tx, request); transitionErr != nil {
			return transitionErr
		}
		return forcedRollback
	})
	if !errors.Is(err, forcedRollback) {
		t.Fatalf("rolled-back handoff error = %v", err)
	}
	assertOwnershipIntegrationState(t, db, scope, model.EngineOwnerLegacy, 7)

	var transitioned model.EngineOwnership
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var transitionErr error
		transitioned, transitionErr = TransitionLegacyToNew(ctx, tx, request)
		if transitionErr != nil {
			return transitionErr
		}
		return nil
	})
	if err != nil {
		t.Fatalf("commit ownership handoff: %v", err)
	}
	if transitioned.Owner != model.EngineOwnerNew || transitioned.OwnershipEpoch != 8 {
		t.Fatalf("transitioned ownership = %#v", transitioned)
	}
	assertOwnershipIntegrationState(t, db, scope, model.EngineOwnerNew, 8)

	coordinator, err := NewEngineOwnershipCoordinator(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.CaptureLegacyMutationFence(ctx, uint64(clusterID), packageRecord.PackageKey); !errors.Is(err, ErrInstallationManagedByNewEngine) {
		t.Fatalf("legacy bridge after handoff error = %v", err)
	}
}

func applyEngineOwnershipIntegrationDDL(t *testing.T, db *gorm.DB) {
	t.Helper()
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve ownership integration test source path")
	}
	for _, migrationName := range []string{
		"20260905_02_create_capability_v2_catalog_tables.sql",
		"20260905_03_create_capability_v2_runtime_tables.sql",
	} {
		migration, err := os.ReadFile(filepath.Join(filepath.Dir(currentFile), "..", "migrations", migrationName))
		if err != nil {
			t.Fatalf("read %s: %v", migrationName, err)
		}
		if err := db.Exec(string(migration)).Error; err != nil {
			t.Fatalf("apply %s: %v", migrationName, err)
		}
	}
	if err := db.AutoMigrate(&model.ClusterAddonTask{}); err != nil {
		t.Fatalf("create legacy task integration fixture table: %v", err)
	}
}

func assertOwnershipIntegrationState(t *testing.T, db *gorm.DB, scope string, owner model.EngineOwner, epoch uint64) {
	t.Helper()
	var actual model.EngineOwnership
	if err := db.Where("scope_key = ?", scope).Take(&actual).Error; err != nil {
		t.Fatalf("load ownership integration state: %v", err)
	}
	if actual.Owner != owner || actual.OwnershipEpoch != epoch {
		t.Fatalf("ownership state = %s/%d, want %s/%d", actual.Owner, actual.OwnershipEpoch, owner, epoch)
	}
}
