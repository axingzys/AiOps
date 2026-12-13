// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestPersistentHelmLoaderRebuildsAndVerifiesImmutableBundle(t *testing.T) {
	fixture := newPersistentHelmFixture(t)
	request, err := fixture.persistence.LoadHelmMutation(context.Background(), fixture.evidence.Operation)
	if err != nil {
		t.Fatalf("LoadHelmMutation() error = %v", err)
	}
	if request.Command != HelmInstall || request.OperationUID != fixture.evidence.Operation.UID ||
		request.InstallationUID != fixture.evidence.Installation.UID || request.ClusterUID != "kind-cluster-uid" ||
		request.ExecutorCredentialVersion != "executor-v7" || request.OwnershipEpoch != 7 ||
		request.ReleaseName != "sample" || request.Namespace != "logging" || request.Timeout != DefaultHelmMutationTimeout {
		t.Fatalf("loaded request = %#v", request)
	}
	if request.ApprovedBundle.Digest() != fixture.evidence.Preflight.DisplayManifestDigest {
		t.Fatalf("approved bundle digest = %s", request.ApprovedBundle.Digest())
	}
	if fixture.artifacts.calls != 1 || fixture.secretRefs.calls != 1 {
		t.Fatalf("artifact calls=%d SecretRef calls=%d", fixture.artifacts.calls, fixture.secretRefs.calls)
	}
	if fixture.secretRefs.executor.Ref != "kind-executor" || fixture.secretRefs.executor.CredentialVersion != "executor-v7" {
		t.Fatalf("SecretRef executor = %#v", fixture.secretRefs.executor)
	}
}

func TestValidateActionRenderMode(t *testing.T) {
	tests := []struct {
		name      string
		action    capability.ActionName
		isUpgrade bool
		allowed   bool
	}{
		{name: "install uses install render", action: capability.ActionInstallationInstall, allowed: true},
		{name: "install rejects upgrade render", action: capability.ActionInstallationInstall, isUpgrade: true},
		{name: "upgrade rejects install render", action: capability.ActionInstallationUpgrade},
		{name: "upgrade uses upgrade render", action: capability.ActionInstallationUpgrade, isUpgrade: true, allowed: true},
		{name: "reconcile rejects install render", action: capability.ActionInstallationReconcile},
		{name: "reconcile uses upgrade render", action: capability.ActionInstallationReconcile, isUpgrade: true, allowed: true},
		{name: "rollback rejects install render", action: capability.ActionInstallationRollback},
		{name: "rollback uses upgrade render", action: capability.ActionInstallationRollback, isUpgrade: true, allowed: true},
		{name: "migrate rejects install render", action: capability.ActionInstallationMigrate},
		{name: "migrate uses upgrade render", action: capability.ActionInstallationMigrate, isUpgrade: true, allowed: true},
		{name: "uninstall accepts revision one install render", action: capability.ActionInstallationUninstall, allowed: true},
		{name: "uninstall accepts later upgrade render", action: capability.ActionInstallationUninstall, isUpgrade: true, allowed: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateActionRenderMode(test.action, test.isUpgrade)
			if test.allowed && err != nil {
				t.Fatalf("validateActionRenderMode() error = %v", err)
			}
			if !test.allowed && err == nil {
				t.Fatal("validateActionRenderMode() unexpectedly allowed unsafe render mode")
			}
		})
	}
}

func TestValidateUninstallCurrentReleaseBinding(t *testing.T) {
	first := RenderedBundle{RendererVersion: RendererVersion, Regular: []RenderedObject{helmTransportObject("current")}}
	other := RenderedBundle{RendererVersion: RendererVersion, Regular: []RenderedObject{helmTransportObject("other")}}
	current := CurrentHelmReleaseEvidence{Revision: 1, Bundle: first, Uninstall: true}
	plan := &HelmMutationPlan{ReleaseRevision: 1}

	if err := validateUninstallCurrentReleaseBinding(
		capability.ActionInstallationUninstall, 1, first, current, plan,
	); err != nil {
		t.Fatalf("valid revision-one uninstall binding rejected: %v", err)
	}
	if err := validateUninstallCurrentReleaseBinding(
		capability.ActionInstallationUpgrade, 0, other, CurrentHelmReleaseEvidence{}, nil,
	); err != nil {
		t.Fatalf("non-uninstall binding was unexpectedly evaluated: %v", err)
	}

	tests := []struct {
		name     string
		revision int
		approved RenderedBundle
		current  CurrentHelmReleaseEvidence
		plan     *HelmMutationPlan
	}{
		{name: "missing plan", revision: 1, approved: first, current: current},
		{name: "current release not marked uninstall", revision: 1, approved: first, current: CurrentHelmReleaseEvidence{Revision: 1, Bundle: first}, plan: plan},
		{name: "preflight revision mismatch", revision: 2, approved: first, current: current, plan: plan},
		{name: "plan revision mismatch", revision: 1, approved: first, current: current, plan: &HelmMutationPlan{ReleaseRevision: 2}},
		{name: "renderer mismatch", revision: 1, approved: RenderedBundle{RendererVersion: "other-renderer", Regular: first.Regular}, current: current, plan: plan},
		{name: "canonical bundle mismatch", revision: 1, approved: other, current: current, plan: plan},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := validateUninstallCurrentReleaseBinding(
				capability.ActionInstallationUninstall, test.revision, test.approved, test.current, test.plan,
			); err == nil {
				t.Fatal("validateUninstallCurrentReleaseBinding() accepted unbound evidence")
			}
		})
	}
}

func TestPersistentHelmLoaderAcceptsSecretBackedRevisionOneUninstallInstallRender(t *testing.T) {
	fixture := newPersistentHelmFixture(t)
	configureSecretBackedRevisionOneUninstallFixture(t, fixture)

	request, err := fixture.persistence.LoadHelmMutation(context.Background(), fixture.evidence.Operation)
	if err != nil {
		t.Fatalf("LoadHelmMutation() rejected revision-one uninstall: %v", err)
	}
	if request.Command != HelmUninstall || request.Action != capability.ActionInstallationUninstall ||
		request.CurrentRelease == nil || request.CurrentRelease.Revision != 1 || !request.CurrentRelease.Uninstall {
		t.Fatalf("loaded uninstall request = %#v", request)
	}
	if len(request.SecretMaterializationSpecs) != 0 || request.SecretMaterializationApproval != nil {
		t.Fatalf("uninstall attempted to rematerialize Secret evidence: specs=%d approval=%#v", len(request.SecretMaterializationSpecs), request.SecretMaterializationApproval)
	}
	if len(request.CurrentRelease.DisplayBundle.Objects()) != len(request.CurrentRelease.Bundle.Objects())+1 {
		t.Fatalf("current display did not retain material-free Secret metadata: chart=%d display=%d",
			len(request.CurrentRelease.Bundle.Objects()), len(request.CurrentRelease.DisplayBundle.Objects()))
	}
	if request.HelmMutationPlan == nil || len(request.HelmMutationPlan.Targets) != 0 || len(request.HelmMutationPlan.Entries) != 2 {
		t.Fatalf("loaded uninstall retention plan = %#v", request.HelmMutationPlan)
	}
	retainedSecret := false
	for _, entry := range request.HelmMutationPlan.Entries {
		retainedSecret = retainedSecret || entry.Kind == "Secret" && entry.Disposition == HelmMutationDispositionRetain
	}
	if !retainedSecret {
		t.Fatalf("loaded uninstall plan did not retain the materialized Secret: %#v", request.HelmMutationPlan)
	}
}

func TestPersistentHelmLoaderAcceptsMySQLJSONColumnFormatting(t *testing.T) {
	fixture := newPersistentHelmFixture(t)
	fixture.evidence.Preflight.TargetJSON = "{\n  \"releaseName\": \"sample\",\n  \"namespace\": \"logging\"\n}"
	fixture.evidence.Preflight.CanonicalCommandJSONRedacted = mysqlFormattedPersistentJSON(t, fixture.evidence.Preflight.CanonicalCommandJSONRedacted)
	fixture.evidence.Preflight.EffectiveValuesRedactedJSON = "{ \"replicas\" : 1 }"
	fixture.evidence.Preflight.SecretRefVersionsJSON = "[ ]"
	fixture.store.evidence = fixture.evidence

	if _, err := fixture.persistence.LoadHelmMutation(context.Background(), fixture.evidence.Operation); err != nil {
		t.Fatalf("LoadHelmMutation after JSON-column rewrite: %v", err)
	}
}

func TestPersistentHelmLoaderAcceptsServiceSignedDiffSummaryVersions(t *testing.T) {
	tests := []struct {
		name           string
		delete, retain int
	}{
		{name: "legacy receipt omits additive counters"},
		{name: "current receipt includes delete and retain", delete: 1, retain: 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newPersistentHelmFixture(t)
			var result persistentPreflightResult
			mustStrictDecode(t, fixture.evidence.Preflight.ResultJSON, &result)
			result.DiffSummary.Delete = test.delete
			result.DiffSummary.Retain = test.retain
			result.DiffSummary.Total = test.delete + test.retain
			resignPersistentPreflightResult(t, fixture, &result)

			if (test.delete == 0) != !strings.Contains(fixture.evidence.Preflight.ResultJSON, `"delete"`) ||
				(test.retain == 0) != !strings.Contains(fixture.evidence.Preflight.ResultJSON, `"retain"`) {
				t.Fatalf("additive diff fields do not follow rolling-compatible omission: %s", fixture.evidence.Preflight.ResultJSON)
			}
			request, err := fixture.persistence.LoadHelmMutation(context.Background(), fixture.evidence.Operation)
			if err != nil {
				t.Fatalf("LoadHelmMutation with service-signed diff summary: %v", err)
			}
			if request.HelmMutationPlan == nil {
				t.Fatal("LoadHelmMutation dropped the signed Helm mutation plan")
			}
		})
	}
}

func TestPersistentHelmLoaderStillRejectsUnknownDiffSummaryField(t *testing.T) {
	fixture := newPersistentHelmFixture(t)
	var result map[string]interface{}
	if err := json.Unmarshal([]byte(fixture.evidence.Preflight.ResultJSON), &result); err != nil {
		t.Fatal(err)
	}
	diff, ok := result["diffSummary"].(map[string]interface{})
	if !ok {
		diff = map[string]interface{}{}
		result["diffSummary"] = diff
	}
	diff["deleteEverything"] = true
	fixture.evidence.Preflight.ResultJSON = mustJSON(t, result)
	fixture.store.evidence = fixture.evidence

	if _, err := fixture.persistence.LoadHelmMutation(context.Background(), fixture.evidence.Operation); err == nil ||
		!strings.Contains(err.Error(), `unknown field "deleteEverything"`) {
		t.Fatalf("LoadHelmMutation unknown diff field error = %v", err)
	}
}

func TestPersistentHelmLoaderFailsClosedBeforeMutation(t *testing.T) {
	tests := map[string]func(*persistentHelmFixture){
		"expired consumed preflight": func(fixture *persistentHelmFixture) {
			fixture.evidence.Preflight.ExpiresAt = fixture.now.Add(-time.Second)
		},
		"active recovery hold": func(fixture *persistentHelmFixture) {
			fixture.evidence.RecoveryHold = &model.RecoveryHold{ScopeKey: fixture.evidence.Operation.ScopeKey, Status: model.RecoveryHoldStatusActive}
		},
		"changed ownership epoch": func(fixture *persistentHelmFixture) {
			fixture.evidence.Ownership.OwnershipEpoch++
		},
		"unverified package": func(fixture *persistentHelmFixture) {
			fixture.evidence.PackageVersion.SignatureStatus = "Unknown"
		},
		"missing consumed relation": func(fixture *persistentHelmFixture) {
			fixture.evidence.Preflight.ConsumedOperationID = nil
		},
		"redacted value": func(fixture *persistentHelmFixture) {
			fixture.evidence.Preflight.EffectiveValuesRedactedJSON = `{"password":"[REDACTED]"}`
		},
		"tampered receipt": func(fixture *persistentHelmFixture) {
			var result persistentPreflightResult
			mustStrictDecode(t, fixture.evidence.Preflight.ResultJSON, &result)
			result.ReceiptBindingMAC = strings.Repeat("0", 64)
			fixture.evidence.Preflight.ResultJSON = mustJSON(t, result)
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			fixture := newPersistentHelmFixture(t)
			mutate(fixture)
			fixture.store.evidence = fixture.evidence
			if _, err := fixture.persistence.LoadHelmMutation(context.Background(), fixture.evidence.Operation); err == nil {
				t.Fatal("LoadHelmMutation() unexpectedly accepted unsafe evidence")
			}
		})
	}
}

func TestPersistentHelmLoaderRejectsArtifactDigestMismatch(t *testing.T) {
	fixture := newPersistentHelmFixture(t)
	fixture.artifacts.content = append([]byte(nil), fixture.artifacts.content...)
	fixture.artifacts.content[len(fixture.artifacts.content)-1] ^= 1
	if _, err := fixture.persistence.LoadHelmMutation(context.Background(), fixture.evidence.Operation); err == nil || !strings.Contains(err.Error(), "artifact digest mismatch") {
		t.Fatalf("LoadHelmMutation() error = %v", err)
	}
}

func TestPersistentHelmLoaderRejectsUnknownCommandFields(t *testing.T) {
	fixture := newPersistentHelmFixture(t)
	fixture.evidence.Operation.CommandJSONRedacted = strings.TrimSuffix(fixture.evidence.Operation.CommandJSONRedacted, "}") + `,"rawKubeconfig":"forbidden"}`
	fixture.store.evidence = fixture.evidence
	if _, err := fixture.persistence.LoadHelmMutation(context.Background(), fixture.evidence.Operation); err == nil {
		t.Fatal("LoadHelmMutation() accepted an unknown command field")
	}
}

func TestBoundedImmutableArtifactReaderEnforcesLimit(t *testing.T) {
	reader := BoundedImmutableArtifactReader{Opener: artifactOpenerFunc(func(context.Context, string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("12345")), nil
	})}
	if _, err := reader.ReadImmutableArtifact(context.Background(), "oci://internal/digest", 4); err == nil {
		t.Fatal("ReadImmutableArtifact() accepted an oversized artifact")
	}
	content, err := reader.ReadImmutableArtifact(context.Background(), "oci://internal/digest", 5)
	if err != nil || string(content) != "12345" {
		t.Fatalf("ReadImmutableArtifact() content=%q err=%v", content, err)
	}
}

func TestHelmResourceInventoryIsStableAndExcludesPayloads(t *testing.T) {
	request := validLifecycleRequest(t)
	first, err := helmResourceInventory(request.ApprovedBundle)
	if err != nil {
		t.Fatal(err)
	}
	reversed := request.ApprovedBundle
	for left, right := 0, len(reversed.Regular)-1; left < right; left, right = left+1, right-1 {
		reversed.Regular[left], reversed.Regular[right] = reversed.Regular[right], reversed.Regular[left]
	}
	second, err := helmResourceInventory(reversed)
	if err != nil {
		t.Fatal(err)
	}
	if first != second || strings.Contains(first, "containers") || strings.Contains(first, "sha256:aaaa") {
		t.Fatalf("resource inventory is unstable or contains manifest data: %s / %s", first, second)
	}
}

func TestHelmSuccessFinalizerUsesLockedTargetAndSingleTransactionHandle(t *testing.T) {
	fixture := newPersistentHelmFixture(t)
	request, err := fixture.persistence.LoadHelmMutation(context.Background(), fixture.evidence.Operation)
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	durable := fixture.evidence.Operation
	installation := fixture.evidence.Installation
	preflight := fixture.evidence.Preflight
	ownership := fixture.evidence.Ownership

	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_engine_ownership`.*FOR UPDATE").
		WithArgs(durable.ScopeKey, 1).
		WillReturnRows(sqlmock.NewRows([]string{"scope_key", "owner", "ownership_epoch"}).
			AddRow(ownership.ScopeKey, ownership.Owner, ownership.OwnershipEpoch))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_installations`.*FOR UPDATE").
		WithArgs(durable.TargetUID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "uid", "cluster_id", "package_id", "release_name", "namespace", "generation", "next_revision_number", "ownership_key"}).
			AddRow(installation.ID, installation.UID, installation.ClusterID, installation.PackageID, installation.ReleaseName, installation.Namespace, installation.Generation, installation.NextRevisionNumber, installation.OwnershipKey))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_preflights`.*FOR SHARE").
		WithArgs(durable.ID, 1).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "uid", "cluster_id", "operator_id", "action", "package_version_id", "artifact_digest",
			"effective_values_redacted_json", "secret_ref_versions_json", "display_manifest_digest",
			"execution_bundle_mac", "mac_key_version", "consumed_operation_id",
		}).AddRow(
			preflight.ID, preflight.UID, preflight.ClusterID, preflight.OperatorID, preflight.Action, preflight.PackageVersionID,
			preflight.ArtifactDigest, preflight.EffectiveValuesRedactedJSON, preflight.SecretRefVersionsJSON,
			preflight.DisplayManifestDigest, preflight.ExecutionBundleMAC, preflight.MACKeyVersion, durable.ID,
		))
	mock.ExpectQuery("SELECT NOW\\(3\\)").WillReturnRows(sqlmock.NewRows([]string{"now"}).AddRow(fixture.now))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_package_versions`.*FOR SHARE").
		WithArgs(preflight.PackageVersionID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "artifact_id", "artifact_digest"}).
			AddRow(preflight.PackageVersionID, *fixture.evidence.PackageVersion.ArtifactID, preflight.ArtifactDigest))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_revisions`.*FOR UPDATE").
		WithArgs(durable.ID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectExec("INSERT INTO `k8s_addon_revisions`").WillReturnResult(sqlmock.NewResult(90, 1))
	mock.ExpectExec("UPDATE `k8s_addon_artifacts` SET `ref_count`=ref_count \\+ 1 WHERE id = .*digest =").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE `k8s_addon_installations`.*`current_revision_id`.*`observed_generation`.*WHERE id = .*generation = .*ownership_key =").
		WillReturnResult(sqlmock.NewResult(0, 1))

	err = fixture.persistence.FinalizeHelmSuccess(context.Background(), finalizerDBTXTest{db: db}, durable, request, HelmMutationResult{
		ReleaseName: request.ReleaseName, Revision: 1, Status: "deployed",
	})
	if err != nil {
		t.Fatalf("FinalizeHelmSuccess() error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHelmFailureFinalizerDoesNotRequirePreflightToCloseCorruptOperation(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	durable := model.Operation{CapabilityV2Identity: model.CapabilityV2Identity{ID: 70, UID: "01K4D7S3NS2AW9E5D0Y4H3V1Q8"}, TargetUID: "missing", ScopeKey: "installation:missing"}
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_engine_ownership`.*FOR UPDATE").WithArgs(durable.ScopeKey, 1).
		WillReturnRows(sqlmock.NewRows([]string{"scope_key", "owner", "ownership_epoch"}).
			AddRow(durable.ScopeKey, model.EngineOwnerNew, 1))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_installations`.*FOR UPDATE").WithArgs("missing", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	if err := (&GormHelmOperationPersistence{}).FinalizeHelmFailure(context.Background(), finalizerDBTXTest{db: db}, durable, operation.SanitizedFailure{Code: "OPERATION_BUNDLE_INVALID"}); err != nil {
		t.Fatalf("FinalizeHelmFailure() kept a corrupt operation Running: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHelmCancellationFinalizerRestoresLastDurableIntent(t *testing.T) {
	tests := []struct {
		name                  string
		currentRevisionID     *uint64
		currentPackageVersion uint64
	}{
		{name: "cancelled initial install remains uninstalled"},
		{name: "cancelled update restores current revision", currentRevisionID: uint64PointerForTest(91), currentPackageVersion: 11},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			sqlDB, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer sqlDB.Close()
			db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 9, 5, 13, 0, 0, 0, time.UTC)
			durable := model.Operation{
				CapabilityV2Identity: model.CapabilityV2Identity{ID: 71, UID: "01K4D7S3NS2AW9E5D0Y4H3V1Q8"},
				TargetUID:            "01K4D7S3NS2AW9E5D0Y4H3V1Q9", ScopeKey: "cluster:20/release:loki",
				DesiredGeneration: 4, OwnershipEpoch: 7, OperatorID: 42,
			}
			mock.ExpectQuery("SELECT \\* FROM `k8s_addon_engine_ownership`.*FOR UPDATE").WithArgs(durable.ScopeKey, 1).
				WillReturnRows(sqlmock.NewRows([]string{"scope_key", "owner", "ownership_epoch"}).
					AddRow(durable.ScopeKey, model.EngineOwnerNew, durable.OwnershipEpoch))
			installationRows := sqlmock.NewRows([]string{"id", "uid", "generation", "ownership_key", "current_revision_id"})
			if test.currentRevisionID == nil {
				installationRows.AddRow(30, durable.TargetUID, durable.DesiredGeneration, durable.ScopeKey, nil)
			} else {
				installationRows.AddRow(30, durable.TargetUID, durable.DesiredGeneration, durable.ScopeKey, *test.currentRevisionID)
			}
			mock.ExpectQuery("SELECT \\* FROM `k8s_addon_installations`.*FOR UPDATE").WithArgs(durable.TargetUID, 1).
				WillReturnRows(installationRows)
			mock.ExpectQuery("SELECT NOW\\(3\\)").WillReturnRows(sqlmock.NewRows([]string{"now"}).AddRow(now))
			if test.currentRevisionID != nil {
				mock.ExpectQuery("SELECT \\* FROM `k8s_addon_revisions`.*FOR SHARE").WithArgs(*test.currentRevisionID, uint64(30), 1).
					WillReturnRows(sqlmock.NewRows([]string{"id", "installation_id", "package_version_id"}).
						AddRow(*test.currentRevisionID, 30, test.currentPackageVersion))
			}
			mock.ExpectExec("UPDATE `k8s_addon_installations` SET .*`observed_generation`=.*WHERE id = .*generation = .*ownership_key =").
				WillReturnResult(sqlmock.NewResult(0, 1))

			err = (&GormHelmOperationPersistence{}).FinalizeHelmFailure(context.Background(), finalizerDBTXTest{db: db}, durable, operation.SanitizedFailure{
				Code: "OPERATION_CANCELLED", Message: "cancelled",
			})
			if err != nil {
				t.Fatalf("FinalizeHelmFailure() error = %v", err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHelmUncertainFailureSkipsChangedTargetSoRecoveryHoldCanCommit(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	durable := model.Operation{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 72, UID: "01K4D7S3NS2AW9E5D0Y4H3V1Q8"},
		TargetUID:            "01K4D7S3NS2AW9E5D0Y4H3V1Q9", ScopeKey: "cluster:20/release:loki",
		DesiredGeneration: 4, OwnershipEpoch: 7, OperatorID: 42,
	}
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_engine_ownership`.*FOR UPDATE").WithArgs(durable.ScopeKey, 1).
		WillReturnRows(sqlmock.NewRows([]string{"scope_key", "owner", "ownership_epoch"}).
			AddRow(durable.ScopeKey, model.EngineOwnerNew, 8))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_installations`.*FOR UPDATE").WithArgs(durable.TargetUID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "uid", "generation", "ownership_key"}).
			AddRow(30, durable.TargetUID, durable.DesiredGeneration, durable.ScopeKey))

	err = (&GormHelmOperationPersistence{}).FinalizeHelmFailure(context.Background(), finalizerDBTXTest{db: db}, durable, operation.SanitizedFailure{
		Code: "RECOVERY_REQUIRED", Message: "uncertain", OutcomeUncertain: true,
	})
	if err != nil {
		t.Fatalf("FinalizeHelmFailure() blocked generic recovery hold: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func uint64PointerForTest(value uint64) *uint64 { return &value }

type persistentHelmFixture struct {
	now         time.Time
	evidence    persistentHelmEvidence
	store       *persistentEvidenceStoreStub
	artifacts   *immutableArtifactReaderStub
	secretRefs  *secretReferenceVerifierStub
	persistence *GormHelmOperationPersistence
}

func newPersistentHelmFixture(t *testing.T) *persistentHelmFixture {
	t.Helper()
	now := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	archive := lifecycleChartArchive(t)
	artifactDigest := sha256.Sum256(archive)
	digest := hex.EncodeToString(artifactDigest[:])
	operationUID := "01K4D7S3NS2AW9E5D0Y4H3V1Q8"
	installationUID := "01K4D7S3NS2AW9E5D0Y4H3V1Q9"
	preflightUID := "01K4D7S3NS2AW9E5D0Y4H3V1QA"
	packageUID := "01K4D7S3NS2AW9E5D0Y4H3V1QB"
	versionUID := "01K4D7S3NS2AW9E5D0Y4H3V1QC"
	artifactUID := "01K4D7S3NS2AW9E5D0Y4H3V1QD"
	operationID, installationID, preflightID := uint64(70), uint64(30), uint64(40)
	clusterID := uint64(20)
	ownershipEpoch := uint64(7)
	annotations := map[string]string{
		AnnotationInstallationUID: installationUID,
		AnnotationOwnershipEpoch:  "7",
	}
	values := map[string]interface{}{"replicas": float64(1)}
	preflightCommand := persistentPreflightCommand{
		Action: capability.ActionInstallationInstall, ReleaseName: "sample", Namespace: "logging",
		Revision: 1, IsUpgrade: false, APIVersions: []string{}, OwnershipAnnotations: annotations,
	}
	preflightCommand.Executor.Ref = "kind-executor"
	preflightCommand.Executor.CredentialVersion = "executor-v7"
	bundle, err := (HelmRenderer{}).Render(context.Background(), RenderCommand{
		ChartArchive: archive, ReleaseName: "sample", Namespace: "logging", Revision: 1,
		Values: values, OwnershipAnnotations: annotations,
	})
	if err != nil {
		t.Fatal(err)
	}
	risks := ScanRisks(bundle)
	riskHash := RiskSetHash(risks)
	baselineHash := strings.Repeat("b", 64)
	mutationPlan := testInstallHelmMutationPlan(t, bundle, "logging", "sample")
	executionKey := []byte("execution-key-012345678901234567890123456789")
	receiptKey := []byte("receipt-key-01234567890123456789012345678901")
	executionPayload, err := executionBundlePayload(bundle, nil, baselineHash, riskHash, &mutationPlan)
	if err != nil {
		t.Fatal(err)
	}
	executionMAC := signTestHMAC(executionKey, "", executionPayload)
	consumedAt := now.Add(-time.Minute)
	artifactID := uint64(12)
	preflight := model.Preflight{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: preflightID, UID: preflightUID},
		ClusterID:            clusterID, OperatorID: 7, Action: string(capability.ActionInstallationInstall),
		PackageVersionID: 11, ArtifactDigest: digest,
		TargetJSON:  `{"namespace":"logging","releaseName":"sample"}`,
		RequestHash: strings.Repeat("a", 64), DisplayManifestDigest: bundle.Digest(),
		ExecutionBundleMAC: executionMAC, MACKeyVersion: "bundle-v1", RendererVersion: bundle.RendererVersion,
		RenderContextHash: strings.Repeat("c", 64), ResourceBaselineHash: baselineHash,
		CanonicalCommandJSONRedacted: mustJSON(t, preflightCommand), EffectiveValuesRedactedJSON: mustJSON(t, values),
		SecretRefVersionsJSON: `[]`, BaseGeneration: 0, RiskSetHash: riskHash,
		ExpiresAt: now.Add(10 * time.Minute), ConsumedOperationID: &operationID, ConsumedAt: &consumedAt,
	}
	persistedResult := persistentPreflightResult{
		PackageKey: "opshub-logging", PackageVersionID: versionUID, Risks: risks,
		Permissions: []capability.KubernetesAccess{}, ResourceChanges: []persistentPreflightResourceChange{},
		RenderedManifest: "display-only", Redacted: true, ExecutorRef: "kind-executor",
		ExecutorCredentialVersion: "executor-v7", ReceiptBindingKeyVersion: "receipt-v1",
		ClusterUID: "kind-cluster-uid", Namespace: "logging", ReleaseName: "sample", ActorUID: "7", ActorTenantUID: "tenant-1",
		HelmMutationPlan: &mutationPlan,
	}
	persistedResult.EvidenceDigest, err = persistentPreflightEvidenceDigest(persistedResult)
	if err != nil {
		t.Fatal(err)
	}
	bindingPayload, err := persistentPreflightReceiptBindingPayload(preflight, persistedResult)
	if err != nil {
		t.Fatal(err)
	}
	persistedResult.ReceiptBindingMAC = signTestHMAC(receiptKey, "receipt-v1", bindingPayload)
	preflight.ResultJSON = mustJSON(t, persistedResult)
	executorVersion := "executor-v7"
	operationCommand := persistentOperationCommand{
		SchemaVersion: capability.SchemaVersion, PreflightUID: preflightUID, PackageKey: "opshub-logging",
		PackageVersionInternalID: 11, Action: capability.ActionInstallationInstall, ActionSpec: json.RawMessage(`{}`),
		RiskAcknowledgements: requiredRiskCodes(risks), ExecutorRef: "kind-executor", ExecutorCredential: executorVersion,
	}
	operationRow := model.Operation{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: operationID, UID: operationUID},
		TargetType:           "installation", TargetUID: installationUID, ClusterID: &clusterID,
		Action: string(capability.ActionInstallationInstall), ScopeKey: "installation:fixture",
		Status: model.OperationStatusRunning, ExecutionPhase: "Claimed", RequestID: "request-1",
		IdempotencyKey: "idempotency-1", RequestHash: preflight.RenderContextHash,
		CommandJSONRedacted: mustJSON(t, operationCommand), DesiredGeneration: 1, OwnershipEpoch: ownershipEpoch,
		Attempt: 1, MaxAttempts: 3, OperatorID: 7, OperatorName: "tester", ExecutorCredentialVersion: &executorVersion,
	}
	evidence := persistentHelmEvidence{
		Operation: operationRow, Preflight: preflight,
		Installation: model.Installation{
			CapabilityV2Identity: model.CapabilityV2Identity{ID: installationID, UID: installationUID},
			ClusterID:            clusterID, PackageID: 10, ReleaseName: "sample", Namespace: "logging",
			Generation: 1, NextRevisionNumber: 1, OwnershipKey: operationRow.ScopeKey,
		},
		Ownership: model.EngineOwnership{ScopeKey: operationRow.ScopeKey, Owner: model.EngineOwnerNew, OwnershipEpoch: ownershipEpoch},
		Package: model.Package{
			CapabilityV2Identity: model.CapabilityV2Identity{ID: 10, UID: packageUID}, PackageKey: "opshub-logging",
			LifecycleStatus: model.PackageLifecycleStatusActive,
		},
		PackageVersion: model.PackageVersion{
			CapabilityV2Identity: model.CapabilityV2Identity{ID: 11, UID: versionUID}, PackageID: 10,
			ArtifactID: &artifactID, ArtifactRef: "oci://internal/opshub-logging@sha256:" + digest,
			ArtifactDigest: digest, SignatureStatus: "Verified", Status: model.PackageLifecycleStatusActive,
		},
		Artifact: model.Artifact{
			CapabilityV2Identity: model.CapabilityV2Identity{ID: artifactID, UID: artifactUID}, Digest: digest,
			Size: uint64(len(archive)), StorageRef: "oci://internal/opshub-logging@sha256:" + digest, VerifiedAt: &consumedAt,
		},
	}
	store := &persistentEvidenceStoreStub{evidence: evidence}
	artifacts := &immutableArtifactReaderStub{content: archive}
	secretRefs := &secretReferenceVerifierStub{}
	keys := versionedKeysStub{keys: map[string][]byte{
		HMACPurposeExecutionBundle + "\x00bundle-v1":   executionKey,
		HMACPurposePreflightReceipt + "\x00receipt-v1": receiptKey,
	}}
	persistence := newHelmOperationPersistence(store, artifacts, keys, secretRefs)
	persistence.now = func() time.Time { return now }
	return &persistentHelmFixture{now: now, evidence: evidence, store: store, artifacts: artifacts, secretRefs: secretRefs, persistence: persistence}
}

func configureSecretBackedRevisionOneUninstallFixture(t *testing.T, fixture *persistentHelmFixture) {
	t.Helper()
	if fixture == nil {
		t.Fatal("persistent Helm fixture is nil")
	}
	evidence := fixture.evidence
	ref := mustSecretRef(t, "opshub-secret://tenants/tenant-1/secrets/revision-one?version=7")
	binding := SecretRefBinding{BindingKey: "storage", SecretRef: ref.String(), RequiredKeys: []string{"password"}}
	specs, err := BuildSecretMaterializationSpecs(
		capability.SecretScope{TenantUID: "tenant-1", ClusterUID: "kind-cluster-uid", Namespace: evidence.Installation.Namespace},
		evidence.Installation.UID, evidence.Ownership.OwnershipEpoch, []capability.CanonicalSecretRef{ref}, []SecretRefBinding{binding},
	)
	if err != nil || len(specs) != 1 {
		t.Fatalf("build current Secret target: specs=%#v err=%v", specs, err)
	}
	values := map[string]interface{}{"replicas": float64(1), "existingSecretName": specs[0].Target.Name}
	bundle, err := (HelmRenderer{}).Render(context.Background(), RenderCommand{
		ChartArchive: fixture.artifacts.content, ReleaseName: evidence.Installation.ReleaseName,
		Namespace: evidence.Installation.Namespace, Revision: 1, IsUpgrade: false, Values: values,
		OwnershipAnnotations: map[string]string{
			AnnotationInstallationUID: evidence.Installation.UID,
			AnnotationOwnershipEpoch:  strconv.FormatUint(evidence.Ownership.OwnershipEpoch, 10),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	display, err := CombinedDisplayBundle(bundle, specs)
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := helmResourceInventory(bundle)
	if err != nil {
		t.Fatal(err)
	}

	refRecord := persistentSecretRef{
		Provider: string(ref.Provider), TenantUID: ref.TenantUID, SecretUID: ref.SecretUID, Version: ref.Version,
		ClusterUID: ref.ClusterUID, Namespace: ref.Namespace, Name: ref.Name, ResourceVersion: ref.ResourceVersion,
	}
	sourceOperationID := evidence.Operation.ID - 1
	sourcePreflight := evidence.Preflight
	sourcePreflight.Action = string(capability.ActionInstallationInstall)
	sourcePreflight.ConsumedOperationID = &sourceOperationID
	sourcePreflight.TargetJSON = mustJSON(t, persistentPreflightTarget{
		Namespace: evidence.Installation.Namespace, ReleaseName: evidence.Installation.ReleaseName,
		SecretRefBindings: []SecretRefBinding{binding},
	})
	sourcePreflight.EffectiveValuesRedactedJSON = mustJSON(t, values)
	sourcePreflight.SecretRefVersionsJSON = mustJSON(t, []persistentSecretRef{refRecord})
	sourcePreflight.DisplayManifestDigest = display.Digest()

	currentRevisionID := uint64(21)
	helmRevision := uint32(1)
	currentRevision := model.Revision{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: currentRevisionID, UID: "01K4D7S3NS2AW9E5D0Y4H3V1QE"},
		InstallationID:       evidence.Installation.ID, RevisionNumber: 1, HelmRevision: &helmRevision,
		PackageVersionID: evidence.PackageVersion.ID, ArtifactID: evidence.PackageVersion.ArtifactID,
		ArtifactDigest: evidence.Artifact.Digest, EffectiveValuesRedactedJSON: mustJSON(t, values),
		SecretRefsJSON: sourcePreflight.SecretRefVersionsJSON, DisplayManifestDigest: display.Digest(),
		ExecutionBundleMAC: sourcePreflight.ExecutionBundleMAC, MACKeyVersion: sourcePreflight.MACKeyVersion,
		ResourceInventoryJSON: inventory, SourceOperationID: sourceOperationID,
	}

	entries := []HelmMutationPlanEntry{
		{
			APIVersion: "v1", Kind: "Secret", Resource: "secrets", Namespace: evidence.Installation.Namespace,
			Name: specs[0].Target.Name, UID: "materialized-secret-uid", ResourceVersion: "11",
			Disposition: HelmMutationDispositionRetain,
		},
		{
			APIVersion: bundle.Regular[0].APIVersion, Kind: bundle.Regular[0].Kind, Group: "apps", Resource: "deployments",
			Namespace: evidence.Installation.Namespace, Name: bundle.Regular[0].Name, UID: "deployment-uid", ResourceVersion: "10",
			Disposition: HelmMutationDispositionDelete,
		},
	}
	plan := HelmMutationPlan{
		SchemaVersion: helmMutationPlanSchema, Action: capability.ActionInstallationUninstall,
		Namespace: evidence.Installation.Namespace, ReleaseName: evidence.Installation.ReleaseName,
		ReleaseRevision: 1, ReleaseStorageState: helmMutationStoragePresent,
		ReleaseStorageSecretName: fmt.Sprintf("sh.helm.release.v1.%s.v1", evidence.Installation.ReleaseName),
		ReleaseStorageSecretUID:  "helm-storage-uid", ReleaseStorageSecretRV: "12",
		ReleaseStorageBaselineHash: strings.Repeat("d", 64), CurrentManifestDigest: strings.Repeat("e", 64),
		CurrentReleaseImmutableDigest: strings.Repeat("f", 64), Entries: entries,
	}
	plan.TargetLiveBaselineHash, err = helmMutationTargetBaselineHash(nil)
	if err == nil {
		plan.LiveRemovalBaselineHash, err = helmMutationLiveBaselineHash(entries)
	}
	if err == nil {
		plan.PlanHash, err = helmMutationPlanHash(plan)
	}
	if err != nil || ValidateHelmMutationPlan(plan) != nil {
		t.Fatalf("build uninstall mutation plan: %#v err=%v", plan, err)
	}

	actionSpec := json.RawMessage(`{"confirmedReleaseName":"sample"}`)
	preflightCommand := persistentPreflightCommand{
		Action: capability.ActionInstallationUninstall, ReleaseName: evidence.Installation.ReleaseName,
		Namespace: evidence.Installation.Namespace, Revision: 1, IsUpgrade: false, APIVersions: []string{},
		OwnershipAnnotations: map[string]string{
			AnnotationInstallationUID: evidence.Installation.UID,
			AnnotationOwnershipEpoch:  strconv.FormatUint(evidence.Ownership.OwnershipEpoch, 10),
		},
	}
	preflightCommand.Executor.Ref = "kind-executor"
	preflightCommand.Executor.CredentialVersion = "executor-v7"
	risks := preflightRiskSet(bundle, &plan, false)
	riskHash := RiskSetHash(risks)
	baselineHash := strings.Repeat("b", 64)
	executionPayload, err := executionBundlePayload(bundle, nil, baselineHash, riskHash, &plan)
	if err != nil {
		t.Fatal(err)
	}
	executionKey := fixture.persistence.keys.(versionedKeysStub).keys[HMACPurposeExecutionBundle+"\x00bundle-v1"]

	installationID := evidence.Installation.ID
	evidence.Preflight.Action = string(capability.ActionInstallationUninstall)
	evidence.Preflight.InstallationID = &installationID
	evidence.Preflight.BaseRevisionID = &currentRevisionID
	evidence.Preflight.BaseGeneration = 1
	evidence.Preflight.TargetJSON = mustJSON(t, persistentPreflightTarget{
		Namespace: evidence.Installation.Namespace, ReleaseName: evidence.Installation.ReleaseName,
		InstallationID: evidence.Installation.UID, ActionSpec: actionSpec,
	})
	evidence.Preflight.DisplayManifestDigest = bundle.Digest()
	evidence.Preflight.ExecutionBundleMAC = signTestHMAC(executionKey, "", executionPayload)
	evidence.Preflight.CanonicalCommandJSONRedacted = mustJSON(t, preflightCommand)
	evidence.Preflight.EffectiveValuesRedactedJSON = mustJSON(t, values)
	evidence.Preflight.SecretRefVersionsJSON = `[]`
	evidence.Preflight.ResourceBaselineHash = baselineHash
	evidence.Preflight.RiskSetHash = riskHash

	var result persistentPreflightResult
	mustStrictDecode(t, evidence.Preflight.ResultJSON, &result)
	result.Risks = risks
	result.HelmMutationPlan = &plan
	result.DiffSummary = persistentPreflightDiffSummary{Delete: 1, Retain: 1, Total: 2}
	result.ResourceChanges = []persistentPreflightResourceChange{}

	var operationCommand persistentOperationCommand
	mustStrictDecode(t, evidence.Operation.CommandJSONRedacted, &operationCommand)
	operationCommand.Action = capability.ActionInstallationUninstall
	operationCommand.ActionSpec = actionSpec
	operationCommand.RiskAcknowledgements = requiredRiskCodes(risks)
	evidence.Operation.Action = string(capability.ActionInstallationUninstall)
	evidence.Operation.CommandJSONRedacted = mustJSON(t, operationCommand)
	evidence.Operation.DesiredGeneration = 2
	evidence.Installation.Generation = 2
	evidence.Installation.CurrentRevisionID = &currentRevisionID
	evidence.Installation.NextRevisionNumber = 2
	evidence.CurrentRevision = &currentRevision
	currentArtifact := evidence.Artifact
	evidence.CurrentArtifact = &currentArtifact
	evidence.CurrentSourcePreflight = &sourcePreflight

	fixture.evidence = evidence
	fixture.store.evidence = evidence
	resignPersistentPreflightResult(t, fixture, &result)
}

func requiredRiskCodes(risks []Risk) []string {
	result := []string{}
	for _, risk := range risks {
		if risk.RequiresApproval {
			result = append(result, risk.Code)
		}
	}
	sortStrings(result)
	return result
}

func sortStrings(values []string) {
	for index := 1; index < len(values); index++ {
		for current := index; current > 0 && values[current] < values[current-1]; current-- {
			values[current], values[current-1] = values[current-1], values[current]
		}
	}
}

func signTestHMAC(key []byte, version string, payload []byte) string {
	mac := hmac.New(sha256.New, key)
	if version != "" {
		_, _ = mac.Write([]byte(version + "\x00"))
	}
	_, _ = mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func mysqlFormattedPersistentJSON(t *testing.T, raw string) string {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		t.Fatal(err)
	}
	formatted, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(formatted)
}

func mustStrictDecode(t *testing.T, raw string, target any) {
	t.Helper()
	if err := decodeStrictJSON(raw, 4<<20, target); err != nil {
		t.Fatal(err)
	}
}

func resignPersistentPreflightResult(t *testing.T, fixture *persistentHelmFixture, result *persistentPreflightResult) {
	t.Helper()
	result.EvidenceDigest = ""
	result.ReceiptBindingMAC = ""
	result.ReceiptBindingKeyVersion = ""
	unsigned := marshalServiceStylePersistentPreflightResult(t, *result)
	digest := sha256.Sum256(unsigned)
	result.EvidenceDigest = hex.EncodeToString(digest[:])
	result.ReceiptBindingKeyVersion = "receipt-v1"
	bindingPayload, err := persistentPreflightReceiptBindingPayload(fixture.evidence.Preflight, *result)
	if err != nil {
		t.Fatal(err)
	}
	result.ReceiptBindingMAC = signTestHMAC(
		fixture.persistence.keys.(versionedKeysStub).keys[HMACPurposePreflightReceipt+"\x00receipt-v1"],
		"receipt-v1",
		bindingPayload,
	)
	signed := marshalServiceStylePersistentPreflightResult(t, *result)
	var stored bytes.Buffer
	if err := json.Indent(&stored, signed, "", "  "); err != nil {
		t.Fatal(err)
	}
	persistenceBytes, err := json.Marshal(*result)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(stored.Bytes(), persistenceBytes) {
		t.Fatal("service-style stored JSON unexpectedly reused persistence DTO bytes")
	}
	fixture.evidence.Preflight.ResultJSON = stored.String()
	fixture.store.evidence = fixture.evidence
}

// marshalServiceStylePersistentPreflightResult builds the nested diff object
// in the service DTO's signed order instead of relying on the persistence DTO
// under test. This catches declaration-order drift despite identical JSON tags
// and decoded values.
func marshalServiceStylePersistentPreflightResult(t *testing.T, result persistentPreflightResult) []byte {
	t.Helper()
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	persistenceDiff, err := json.Marshal(result.DiffSummary)
	if err != nil {
		t.Fatal(err)
	}
	fields := []string{
		`"create":` + strconv.Itoa(result.DiffSummary.Create),
		`"update":` + strconv.Itoa(result.DiffSummary.Update),
	}
	if result.DiffSummary.Delete != 0 {
		fields = append(fields, `"delete":`+strconv.Itoa(result.DiffSummary.Delete))
	}
	if result.DiffSummary.Retain != 0 {
		fields = append(fields, `"retain":`+strconv.Itoa(result.DiffSummary.Retain))
	}
	fields = append(fields,
		`"unchanged":`+strconv.Itoa(result.DiffSummary.Unchanged),
		`"conflict":`+strconv.Itoa(result.DiffSummary.Conflict),
		`"unknown":`+strconv.Itoa(result.DiffSummary.Unknown),
		`"total":`+strconv.Itoa(result.DiffSummary.Total),
	)
	serviceDiff := []byte("{" + strings.Join(fields, ",") + "}")
	needle := append([]byte(`"diffSummary":`), persistenceDiff...)
	replacement := append([]byte(`"diffSummary":`), serviceDiff...)
	if bytes.Count(encoded, needle) != 1 {
		t.Fatal("signed result has an ambiguous diffSummary encoding")
	}
	return bytes.Replace(encoded, needle, replacement, 1)
}

type persistentEvidenceStoreStub struct {
	evidence persistentHelmEvidence
	err      error
}

func (store *persistentEvidenceStoreStub) LoadPersistentHelmEvidence(context.Context, model.Operation) (persistentHelmEvidence, error) {
	return store.evidence, store.err
}

type immutableArtifactReaderStub struct {
	content []byte
	calls   int
}

func (reader *immutableArtifactReaderStub) ReadImmutableArtifact(context.Context, string, uint64) ([]byte, error) {
	reader.calls++
	return append([]byte(nil), reader.content...), nil
}

type versionedKeysStub struct{ keys map[string][]byte }

func (resolver versionedKeysStub) ResolveHMACKey(_ context.Context, purpose, version string) ([]byte, error) {
	key := resolver.keys[purpose+"\x00"+version]
	if len(key) == 0 {
		return nil, errors.New("key unavailable")
	}
	return append([]byte(nil), key...), nil
}

type secretReferenceVerifierStub struct {
	calls    int
	executor capability.ExecutorIdentity
}

func (verifier *secretReferenceVerifierStub) VerifySecretReferences(_ context.Context, _ []capability.CanonicalSecretRef, _ capability.SecretScope, executor capability.ExecutorIdentity) error {
	verifier.calls++
	verifier.executor = executor
	return nil
}

type artifactOpenerFunc func(context.Context, string) (io.ReadCloser, error)

func (open artifactOpenerFunc) OpenImmutableArtifact(ctx context.Context, ref string) (io.ReadCloser, error) {
	return open(ctx, ref)
}

type finalizerDBTXTest struct{ db *gorm.DB }

func (tx finalizerDBTXTest) GormDB() *gorm.DB { return tx.db }
