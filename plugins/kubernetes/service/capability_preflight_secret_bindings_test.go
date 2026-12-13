package service

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestResolveCapabilityPreflightUISchemaRequiresCanonicalDigests(t *testing.T) {
	values := `{"type":"object","properties":{"existingSecretName":{"type":"string"}}}`
	ui := `{"schemaVersion":"opshub-ui/v1","valueFields":{},"secretBindings":{"object-storage":{"label":"Storage","required":true,"secretPurpose":"s3-credentials","allowedProviders":["platform-vault"],"valueMapping":{"mode":"existingSecret","nameValuePath":"/existingSecretName","requiredKeys":["password","username"]}}}}`
	version := model.PackageVersion{
		ValuesSchemaJSON: values, ValuesSchemaDigest: capabilityPreflightTestCanonicalDigest(t, values),
		UISchemaJSON: ui, UISchemaDigest: capabilityPreflightTestCanonicalDigest(t, ui),
	}
	if _, err := resolveCapabilityPreflightUISchema(version); err != nil {
		t.Fatalf("verified schemas rejected: %v", err)
	}
	if version.UISchemaDigest[0] == '0' {
		version.UISchemaDigest = "1" + version.UISchemaDigest[1:]
	} else {
		version.UISchemaDigest = "0" + version.UISchemaDigest[1:]
	}
	if _, err := resolveCapabilityPreflightUISchema(version); err == nil {
		t.Fatal("tampered signed UI schema digest was accepted")
	}
}

func capabilityPreflightTestCanonicalDigest(t *testing.T, raw string) string {
	t.Helper()
	canonical, err := capability.CanonicalizeStoredJSON(raw, 2<<20)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(digest[:])
}
