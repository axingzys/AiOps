package model

import (
	"reflect"
	"strings"
	"testing"
)

func TestResourceYAMLTargetHashIsStableAndScoped(t *testing.T) {
	first := ResourceYAMLTargetHash(1, "", "v1", "Services", "kube-system", "kube-dns")
	second := ResourceYAMLTargetHash(1, "", "v1", "services", "kube-system", "kube-dns")
	if first == "" || len(first) != 64 {
		t.Fatalf("expected sha256 hex hash, got %q", first)
	}
	if first != second {
		t.Fatalf("resource case should not change target hash: %q != %q", first, second)
	}

	otherNamespace := ResourceYAMLTargetHash(1, "", "v1", "services", "default", "kube-dns")
	if first == otherNamespace {
		t.Fatal("namespace must scope resource YAML history target hash")
	}
}

func TestResourceYAMLHistoryDoesNotUseLongCompositeTargetIndex(t *testing.T) {
	resourceType := reflect.TypeOf(ResourceYAMLHistory{})
	for _, fieldName := range []string{"APIGroup", "APIVersion", "Resource", "Namespace", "ResourceName"} {
		field, ok := resourceType.FieldByName(fieldName)
		if !ok {
			t.Fatalf("missing field %s", fieldName)
		}
		if strings.Contains(field.Tag.Get("gorm"), "idx_k8s_resource_yaml_target") {
			t.Fatalf("%s must not participate in the long target composite index: %s", fieldName, field.Tag.Get("gorm"))
		}
	}

	targetHashField, ok := resourceType.FieldByName("TargetHash")
	if !ok {
		t.Fatal("missing TargetHash field")
	}
	if !strings.Contains(targetHashField.Tag.Get("gorm"), "idx_k8s_resource_yaml_target_hash") {
		t.Fatalf("TargetHash must be indexed for history lookup: %s", targetHashField.Tag.Get("gorm"))
	}
}
