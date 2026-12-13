package lifecycle

import (
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

func TestBuildSecretMaterializationSpecsUsesExactExplicitMappings(t *testing.T) {
	scope := capability.SecretScope{TenantUID: "tenant-a", ClusterUID: "kind-a", Namespace: "logging"}
	first := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/first?version=7")
	second := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/second?version=8")
	bindings := []SecretRefBinding{
		{BindingKey: "second", SecretRef: second.String(), RequiredKeys: []string{"password", "username"}},
		{BindingKey: "first", SecretRef: first.String(), RequiredKeys: []string{"password", "username"}},
	}
	specs, err := BuildSecretMaterializationSpecs(
		scope, "01K47Y3P8M0000000000000001", 3, []capability.CanonicalSecretRef{first, second}, bindings,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 2 || specs[0].BindingKey != "first" || specs[0].Reference != first ||
		specs[1].BindingKey != "second" || specs[1].Reference != second {
		t.Fatalf("bindings were inferred by input order instead of exact URI: %#v", specs)
	}
	for _, spec := range specs {
		encoded := string(spec.Target.Canonical)
		if strings.Contains(encoded, "password") || strings.Contains(encoded, "username") || strings.Contains(encoded, spec.Reference.String()) {
			t.Fatalf("material/reference leaked into deterministic target: %s", encoded)
		}
		metadata := spec.Target.Object["metadata"].(map[string]interface{})
		annotations := metadata["annotations"].(map[string]interface{})
		if annotations[AnnotationResourcePolicy] != ResourcePolicyKeep || annotations[AnnotationOwnershipEpoch] != "3" {
			t.Fatalf("target retention/ownership is incomplete: %#v", annotations)
		}
	}
}

func TestBuildSecretMaterializationSpecsRejectsMissingDuplicateOrPositionalBinding(t *testing.T) {
	scope := capability.SecretScope{TenantUID: "tenant-a", ClusterUID: "kind-a", Namespace: "logging"}
	first := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/first?version=7")
	second := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/second?version=8")
	tests := [][]SecretRefBinding{
		{{BindingKey: "first", SecretRef: first.String(), RequiredKeys: []string{"password"}}},
		{
			{BindingKey: "same", SecretRef: first.String(), RequiredKeys: []string{"password"}},
			{BindingKey: "same", SecretRef: second.String(), RequiredKeys: []string{"password"}},
		},
		{
			{BindingKey: "first", SecretRef: first.String(), RequiredKeys: []string{"password"}},
			{BindingKey: "second", SecretRef: first.String(), RequiredKeys: []string{"password"}},
		},
		{
			{BindingKey: "first", SecretRef: first.String(), RequiredKeys: []string{"username", "password"}},
			{BindingKey: "second", SecretRef: second.String(), RequiredKeys: []string{"password"}},
		},
	}
	for index, bindings := range tests {
		if _, err := BuildSecretMaterializationSpecs(
			scope, "01K47Y3P8M0000000000000001", 1,
			[]capability.CanonicalSecretRef{first, second}, bindings,
		); err == nil {
			t.Fatalf("unsafe binding case %d was accepted: %#v", index, bindings)
		}
	}
}

func TestSecretBindingsAreSchemaDerivedConditionalAndServerInjected(t *testing.T) {
	schemaRaw := strings.Replace(testUISchema, `["target-kubernetes","platform-vault"]`, `["platform-vault"]`, 1)
	schema, err := ParseAndValidateUISchema(
		[]byte(schemaRaw), []byte(testValuesSchema), ManagedLifecycleUISchemaPolicy(),
	)
	if err != nil {
		t.Fatal(err)
	}
	scope := capability.SecretScope{TenantUID: "tenant-a", ClusterUID: "kind-a", Namespace: "logging"}
	ref := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/object-store?version=7")
	externalValues := map[string]interface{}{"storage": map[string]interface{}{"mode": "s3"}}

	if _, err := NormalizeSecretRefBindingsAgainstSchema(schema, nil, nil, externalValues, scope); err == nil || !strings.Contains(err.Error(), "SECRET_BINDING_REQUIRED") {
		t.Fatalf("requiredWhen did not require its binding: %v", err)
	}
	wrongProvider := mustSecretRef(t, "k8s-secret://clusters/kind-a/namespaces/logging/secrets/source?resourceVersion=7")
	if _, err := NormalizeSecretRefBindingsAgainstSchema(schema, []SecretRefBinding{{
		BindingKey: "objectStorage", SecretRef: wrongProvider.String(),
	}}, []capability.CanonicalSecretRef{wrongProvider}, externalValues, scope); err == nil || !strings.Contains(err.Error(), "SECRET_PROVIDER_DENIED") {
		t.Fatalf("schema provider restriction was bypassed: %v", err)
	}
	if _, err := NormalizeSecretRefBindingsAgainstSchema(schema, []SecretRefBinding{{
		BindingKey: "objectStorage", SecretRef: ref.String(), RequiredKeys: []string{"accessKeyId"},
	}}, []capability.CanonicalSecretRef{ref}, externalValues, scope); err == nil || !strings.Contains(err.Error(), "differ from verified uiSchema") {
		t.Fatalf("client-derived requiredKeys were accepted: %v", err)
	}
	prefilled := map[string]interface{}{"storage": map[string]interface{}{"mode": "s3", "existingSecret": "client-chosen"}}
	if _, err := NormalizeSecretRefBindingsAgainstSchema(schema, []SecretRefBinding{{
		BindingKey: "objectStorage", SecretRef: ref.String(),
	}}, []capability.CanonicalSecretRef{ref}, prefilled, scope); err == nil || !strings.Contains(err.Error(), "RESERVED_VALUE_PATH") {
		t.Fatalf("client-controlled reserved Secret name was accepted: %v", err)
	}

	bindings, err := NormalizeSecretRefBindingsAgainstSchema(schema, []SecretRefBinding{{
		BindingKey: "objectStorage", SecretRef: ref.String(),
	}}, []capability.CanonicalSecretRef{ref}, externalValues, scope)
	if err != nil || len(bindings) != 1 || !equalStringSlices(bindings[0].RequiredKeys, []string{"accessKeyId", "secretAccessKey"}) {
		t.Fatalf("schema-derived bindings = %#v, %v", bindings, err)
	}
	specs, err := BuildSecretMaterializationSpecs(scope, "01K47Y3P8M0000000000000001", 1, []capability.CanonicalSecretRef{ref}, bindings)
	if err != nil {
		t.Fatal(err)
	}
	injected, err := InjectSecretBindingNames(externalValues, schema, map[string]string{"objectStorage": specs[0].Target.Name})
	if err != nil {
		t.Fatal(err)
	}
	actual, present := resolveValuePointer(injected, "/storage/existingSecret")
	if !present || actual != specs[0].Target.Name {
		t.Fatalf("deterministic Secret name was not injected: values=%#v target=%s", injected, specs[0].Target.Name)
	}
	stripped, err := RemoveInjectedSecretBindingNames(injected, schema, map[string]string{"objectStorage": specs[0].Target.Name})
	if err != nil {
		t.Fatal(err)
	}
	if _, present := resolveValuePointer(stripped, "/storage/existingSecret"); present {
		t.Fatal("Worker-side injected-name verification did not reconstruct user values")
	}

	filesystemValues := map[string]interface{}{"storage": map[string]interface{}{"mode": "filesystem"}}
	if bindings, err := NormalizeSecretRefBindingsAgainstSchema(schema, nil, nil, filesystemValues, scope); err != nil || len(bindings) != 0 {
		t.Fatalf("non-applicable requiredWhen unexpectedly required a Secret: %#v, %v", bindings, err)
	}
}
