// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"errors"
	"strings"
	"testing"
)

const (
	exceptionalTestInstallationUID = "01J00000000000000000000011"
	exceptionalTestVersionUID      = "01J00000000000000000000012"
	exceptionalTestReportUID       = "01J00000000000000000000013"
)

func TestOwnershipMigrationActionSpecBindsNextEpochAndExactTarget(t *testing.T) {
	binding := CapabilityPreflightExecutionBinding{
		Namespace: "observability", ReleaseName: "opshub-logging", OwnershipEpoch: 8,
	}
	raw := `{"legacyAddonKey":"logging","targetPackageVersionId":"` + exceptionalTestVersionUID + `",` +
		`"expectedLegacyOwnershipEpoch":7,"expectedHelmReleaseBaselineHash":"` + strings.Repeat("a", 64) + `","adoptionPlan":{"strategy":"adoptExistingHelmRelease",` +
		`"expectedNamespace":"observability","expectedReleaseName":"opshub-logging","requireOwnershipAnnotations":true},` +
		`"failurePolicy":{"timeoutSeconds":300}}`
	spec, err := decodeCapabilityOwnershipMigrationActionSpec(raw, binding)
	if err != nil {
		t.Fatal(err)
	}
	if spec.ExpectedLegacyOwnershipEpoch != 7 || spec.TargetPackageVersionID != exceptionalTestVersionUID ||
		spec.AdoptionPlan.ExpectedReleaseName != binding.ReleaseName {
		t.Fatalf("spec = %#v", spec)
	}
}

func TestOwnershipMigrationActionSpecFailsClosed(t *testing.T) {
	binding := CapabilityPreflightExecutionBinding{
		Namespace: "observability", ReleaseName: "opshub-logging", OwnershipEpoch: 8,
	}
	valid := `{"legacyAddonKey":"logging","targetPackageVersionId":"` + exceptionalTestVersionUID + `",` +
		`"expectedLegacyOwnershipEpoch":7,"expectedHelmReleaseBaselineHash":"` + strings.Repeat("a", 64) + `","adoptionPlan":{"strategy":"adoptExistingHelmRelease",` +
		`"expectedNamespace":"observability","expectedReleaseName":"opshub-logging","requireOwnershipAnnotations":true}}`
	tests := map[string]string{
		"unknown field":        strings.TrimSuffix(valid, "}") + `,"unsafe":true}`,
		"wrong next epoch":     valid,
		"target mismatch":      strings.Replace(valid, `"expectedReleaseName":"opshub-logging"`, `"expectedReleaseName":"other"`, 1),
		"annotations optional": strings.Replace(valid, `"requireOwnershipAnnotations":true`, `"requireOwnershipAnnotations":false`, 1),
	}
	for name, raw := range tests {
		t.Run(name, func(t *testing.T) {
			candidate := binding
			if name == "wrong next epoch" {
				candidate.OwnershipEpoch = 9
			}
			_, err := decodeCapabilityOwnershipMigrationActionSpec(raw, candidate)
			if !errors.Is(err, ErrCapabilityOwnershipMigrationInvalid) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}
