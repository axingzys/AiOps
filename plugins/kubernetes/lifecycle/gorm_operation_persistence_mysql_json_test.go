// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestSamePersistentRevisionSurvivesMySQLJSONNormalization(t *testing.T) {
	artifactID := uint64(11)
	helmRevision := uint32(2)
	rollbackFrom := uint64(7)
	wanted := model.Revision{
		InstallationID: 3, RevisionNumber: 4, HelmRevision: &helmRevision,
		PackageVersionID: 9, ArtifactID: &artifactID, ArtifactDigest: repeatedForMySQLJSONTest("a", 64),
		EffectiveValuesRedactedJSON: `{"longer":{"z":2,"a":1},"a":1}`,
		SecretRefsJSON:              `[{"provider":"kubernetes","name":"loki","namespace":"logging"}]`,
		DisplayManifestDigest:       repeatedForMySQLJSONTest("b", 64),
		ExecutionBundleMAC:          repeatedForMySQLJSONTest("c", 64),
		MACKeyVersion:               "bundle-v1",
		ResourceInventoryJSON:       `[{"apiVersion":"v1","kind":"ConfigMap","namespace":"logging","name":"loki"}]`,
		SourceOperationID:           12, RollbackFromRevisionID: &rollbackFrom,
	}
	existing := wanted
	existing.EffectiveValuesRedactedJSON = `{ "a": 1, "longer": { "a": 1, "z": 2 } }`
	existing.SecretRefsJSON = `[ { "name": "loki", "namespace": "logging", "provider": "kubernetes" } ]`
	existing.ResourceInventoryJSON = `[ { "kind": "ConfigMap", "name": "loki", "namespace": "logging", "apiVersion": "v1" } ]`
	if !samePersistentRevision(existing, wanted) {
		t.Fatal("same revision was rejected after native MySQL JSON normalization")
	}
}

func TestPersistentRevisionJSONComparisonFailsClosed(t *testing.T) {
	if canonicalJSONEqual(`{"a":1}`, `{`) {
		t.Fatal("invalid right JSON unexpectedly compared equal")
	}
	if canonicalJSONEqual(`{`, `{`) {
		t.Fatal("two invalid JSON values unexpectedly compared equal")
	}
	if canonicalJSONEqual(`{"a":1}`, `{"a":2}`) {
		t.Fatal("different JSON values unexpectedly compared equal")
	}
}

func TestPersistentRollbackRevisionMatchSurvivesMySQLJSONNormalization(t *testing.T) {
	preflight := model.Preflight{
		PackageVersionID: 9, ArtifactDigest: repeatedForMySQLJSONTest("a", 64),
		EffectiveValuesRedactedJSON: `{"a":1,"longer":{"a":1,"z":2}}`,
		SecretRefVersionsJSON:       `[{"name":"loki","namespace":"logging","provider":"kubernetes"}]`,
	}
	target := &model.Revision{
		InstallationID: 3, PackageVersionID: preflight.PackageVersionID, ArtifactDigest: preflight.ArtifactDigest,
		EffectiveValuesRedactedJSON: `{ "longer": { "z": 2, "a": 1 }, "a": 1 }`,
		SecretRefsJSON:              `[ { "provider": "kubernetes", "namespace": "logging", "name": "loki" } ]`,
	}
	if !persistentRollbackRevisionMatches(target, 3, preflight) {
		t.Fatal("rollback target was rejected after native MySQL JSON normalization")
	}
	target.SecretRefsJSON = `{`
	if persistentRollbackRevisionMatches(target, 3, preflight) {
		t.Fatal("rollback target with invalid stored JSON unexpectedly matched")
	}
}

func repeatedForMySQLJSONTest(value string, count int) string {
	result := ""
	for len(result) < count {
		result += value
	}
	return result[:count]
}
