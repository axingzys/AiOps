package lifecycle

import (
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

const testValuesSchema = `{
  "type":"object",
  "properties":{
    "storage":{"type":"object","properties":{
      "mode":{"type":"string","enum":["filesystem","s3"]},
      "existingSecret":{"type":"string"}
    }},
    "loki":{"type":"object","properties":{"retentionPeriod":{"type":"string"}}}
  }
}`

const testUISchema = `{
  "schemaVersion":"opshub-ui/v1",
  "valueFields":{
    "/storage/mode":{"control":"enum","label":"存储模式"},
    "/loki/retentionPeriod":{"control":"duration","label":"日志保留时间"}
  },
  "secretBindings":{
    "objectStorage":{
      "label":"对象存储凭据",
      "required":false,
      "requiredWhen":{"valuePath":"/storage/mode","equals":"s3"},
      "secretPurpose":"s3-credentials",
      "allowedProviders":["target-kubernetes","platform-vault"],
      "valueMapping":{"mode":"existingSecret","nameValuePath":"/storage/existingSecret","requiredKeys":["accessKeyId","secretAccessKey"]}
    }
  }
}`

func TestUISchemaAndConditionalSecretBinding(t *testing.T) {
	schema, err := ParseAndValidateUISchema([]byte(testUISchema), []byte(testValuesSchema), UISchemaPolicy{AllowedSecretPurposes: map[string]struct{}{"s3-credentials": {}}})
	if err != nil {
		t.Fatal(err)
	}
	document := ValuesDocument{APIVersion: "capability.opshub.io/v1", Values: map[string]interface{}{"storage": map[string]interface{}{"mode": "s3"}}, SecretRefs: map[string]string{}}
	if _, err := ValidateValuesDocument(document, schema, capability.SecretScope{TenantUID: "t"}); err == nil || !strings.Contains(err.Error(), "SECRET_BINDING_REQUIRED") {
		t.Fatalf("missing conditional secret error = %v", err)
	}
	document.SecretRefs["objectStorage"] = "opshub-secret://tenants/t/secrets/s?version=7"
	refs, err := ValidateValuesDocument(document, schema, capability.SecretScope{TenantUID: "t"})
	if err != nil || refs["objectStorage"].SecretUID != "s" {
		t.Fatalf("validated refs = %#v, %v", refs, err)
	}
	document.Values["storage"].(map[string]interface{})["existingSecret"] = "bypass"
	if _, err := ValidateValuesDocument(document, schema, capability.SecretScope{TenantUID: "t"}); err == nil || !strings.Contains(err.Error(), "RESERVED_VALUE_PATH") {
		t.Fatalf("reserved path error = %v", err)
	}
}

func TestUISchemaRejectsUnknownControlAndSecretCandidate(t *testing.T) {
	unknown := strings.Replace(testUISchema, `"control":"duration"`, `"control":"javascript"`, 1)
	if _, err := ParseAndValidateUISchema([]byte(unknown), []byte(testValuesSchema), UISchemaPolicy{AllowedSecretPurposes: map[string]struct{}{"s3-credentials": {}}}); err == nil {
		t.Fatal("unknown control must fail")
	}
	valuesWithPassword := strings.Replace(testValuesSchema, `"existingSecret":{"type":"string"}`, `"existingSecret":{"type":"string"},"password":{"type":"string"}`, 1)
	if _, err := ParseAndValidateUISchema([]byte(testUISchema), []byte(valuesWithPassword), UISchemaPolicy{AllowedSecretPurposes: map[string]struct{}{"s3-credentials": {}}}); err == nil || !strings.Contains(err.Error(), "/storage/password") {
		t.Fatalf("secret candidate lint error = %v", err)
	}
}

func TestAdvancedValuesYAMLRejectsDuplicatesTagsAndNonFiniteNumbers(t *testing.T) {
	valid := []byte("apiVersion: capability.opshub.io/v1\nvalues:\n  storage:\n    mode: s3\nsecretRefs:\n  objectStorage: opshub-secret://tenants/t/secrets/s?version=7\n")
	document, err := ParseAdvancedValuesYAML(valid)
	if err != nil || document.Values["storage"] == nil {
		t.Fatalf("valid document = %#v, %v", document, err)
	}
	invalid := []string{
		"apiVersion: capability.opshub.io/v1\nvalues: {a: 1, a: 2}\nsecretRefs: {}\n",
		"apiVersion: capability.opshub.io/v1\nvalues: {a: !custom value}\nsecretRefs: {}\n",
		"apiVersion: capability.opshub.io/v1\nvalues: {a: .nan}\nsecretRefs: {}\n",
		"apiVersion: capability.opshub.io/v1\nvalues: {? [a, b]: value}\nsecretRefs: {}\n",
	}
	for _, raw := range invalid {
		if _, err := ParseAdvancedValuesYAML([]byte(raw)); err == nil {
			t.Fatalf("unsafe YAML accepted: %s", raw)
		}
	}
}

func TestCanonicalValuesRequestHashIsOrderIndependent(t *testing.T) {
	left := ValuesDocument{APIVersion: "capability.opshub.io/v1", Values: map[string]interface{}{"b": 2, "a": 1}, SecretRefs: map[string]string{"x": "opshub-secret://tenants/t/secrets/s?version=1"}}
	right := ValuesDocument{APIVersion: "capability.opshub.io/v1", Values: map[string]interface{}{"a": 1, "b": 2}, SecretRefs: map[string]string{"x": "opshub-secret://tenants/t/secrets/s?version=1"}}
	leftHash, err := CanonicalValuesRequestHash(left, map[string]interface{}{"packageVersion": "v1"})
	if err != nil {
		t.Fatal(err)
	}
	rightHash, _ := CanonicalValuesRequestHash(right, map[string]interface{}{"packageVersion": "v1"})
	if leftHash != rightHash || len(leftHash) != 64 {
		t.Fatalf("hashes = %q %q", leftHash, rightHash)
	}
}
