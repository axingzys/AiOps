// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
)

func TestOwnershipMigrationPreflightRejectsClientControlledLineageAndDerivesEffectiveTarget(t *testing.T) {
	const versionUID = "01K4A000000000000000000001"
	target := capabilityPreflightTargetDocument{
		Namespace: "logging", ReleaseName: "loki", InstallationID: "01K4A000000000000000000002",
	}
	public := json.RawMessage(`{
      "targetPackageVersionId":"01K4A000000000000000000001",
      "expectedLegacyOwnershipEpoch":7,
      "adoptionPlan":{"strategy":"adoptExistingHelmRelease","expectedNamespace":"logging","expectedReleaseName":"loki","requireOwnershipAnnotations":true}
    }`)
	intent, err := decodeCapabilityOwnershipMigrationPreflightIntent(public, target, versionUID)
	if err != nil || intent.ExpectedLegacyOwnershipEpoch != 7 {
		t.Fatalf("public migration intent = %#v, error = %v", intent, err)
	}
	for name, raw := range map[string]json.RawMessage{
		"fake legacy key": json.RawMessage(`{
        "legacyAddonKey":"fake-key",
        "targetPackageVersionId":"01K4A000000000000000000001",
        "expectedLegacyOwnershipEpoch":7,
        "adoptionPlan":{"strategy":"adoptExistingHelmRelease","expectedNamespace":"logging","expectedReleaseName":"loki","requireOwnershipAnnotations":true}
      }`),
		"fake live baseline": json.RawMessage(`{
        "expectedHelmReleaseBaselineHash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
        "targetPackageVersionId":"01K4A000000000000000000001",
        "expectedLegacyOwnershipEpoch":7,
        "adoptionPlan":{"strategy":"adoptExistingHelmRelease","expectedNamespace":"logging","expectedReleaseName":"loki","requireOwnershipAnnotations":true}
      }`),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeCapabilityOwnershipMigrationPreflightIntent(raw, target, versionUID); !errors.Is(err, ErrCapabilityPreflightInvalid) {
				t.Fatalf("client lineage field error = %v", err)
			}
		})
	}

	effective, err := encodeCapabilityExceptionalPreflightTarget(target, CapabilityOwnershipMigrationActionSpec{
		LegacyAddonKey: "logging", TargetPackageVersionID: versionUID, ExpectedLegacyOwnershipEpoch: 7,
		ExpectedHelmReleaseBaseline: strings.Repeat("b", 64),
		AdoptionPlan:                intent.AdoptionPlan,
	})
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(effective, &document); err != nil {
		t.Fatal(err)
	}
	spec, ok := document["actionSpec"].(map[string]any)
	if !ok || spec["legacyAddonKey"] != "logging" {
		t.Fatalf("server-derived actionSpec = %#v", document["actionSpec"])
	}
}

func TestOwnershipMigrationPreflightRequiresOneConsistentSecureHelmBaseline(t *testing.T) {
	const baseline = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	target, err := encodeCapabilityExceptionalPreflightTarget(capabilityPreflightTargetDocument{
		Namespace: "logging", ReleaseName: "loki", InstallationID: "01K4A000000000000000000002",
	}, CapabilityOwnershipMigrationActionSpec{
		LegacyAddonKey: "logging", TargetPackageVersionID: "01K4A000000000000000000001",
		ExpectedLegacyOwnershipEpoch: 7, ExpectedHelmReleaseBaseline: baseline,
		AdoptionPlan: CapabilityOwnershipMigrationAdoptionPlan{
			Strategy: capabilityOwnershipMigrationAdoptionStrategy, ExpectedNamespace: "logging",
			ExpectedReleaseName: "loki", RequireOwnershipAnnotations: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	current := &lifecycle.CurrentHelmReleaseEvidence{Revision: 3, LegacyOwnership: true}
	resolved := ResolvedCapabilityPreflight{
		EffectiveTarget: target,
		Request: lifecycle.PreflightRequest{
			Action: capability.ActionInstallationMigrate, CurrentRelease: current,
		},
	}
	run := CapabilityPreflightRunResult{Result: lifecycle.PreflightResult{HelmMutationPlan: &lifecycle.HelmMutationPlan{
		Action: capability.ActionInstallationMigrate, ReleaseRevision: 3, ReleaseStorageBaselineHash: baseline,
	}}}
	if err := validateCapabilityExceptionalPreflightRun(resolved, run); err != nil {
		t.Fatalf("matching secure baseline rejected: %v", err)
	}
	run.Result.HelmMutationPlan.ReleaseStorageBaselineHash = strings.Repeat("c", 64)
	if err := validateCapabilityExceptionalPreflightRun(resolved, run); !errors.Is(err, ErrCapabilityPreflightEvidenceUnsafe) {
		t.Fatalf("changed secure baseline error = %v", err)
	}
	resolved.Request.CurrentRelease = nil
	if err := validateCapabilityExceptionalPreflightRun(resolved, run); !errors.Is(err, ErrCapabilityPreflightEvidenceUnsafe) {
		t.Fatalf("missing current release error = %v", err)
	}
}
