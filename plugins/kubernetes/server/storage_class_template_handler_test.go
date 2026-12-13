package server

import (
	"strings"
	"testing"
)

func TestRenderStorageClassTemplateYAMLDefaultNFS(t *testing.T) {
	allowExpansion := true
	yamlText, warnings, err := renderStorageClassTemplateYAML(storageClassTemplateRequest{
		Template:             "nfs",
		Name:                 "nfs-client",
		AllowVolumeExpansion: &allowExpansion,
		Parameters:           map[string]string{"archiveOnDelete": "true"},
	})
	if err != nil {
		t.Fatalf("render template failed: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("expected no warnings, got %v", warnings)
	}
	for _, want := range []string{
		"apiVersion: storage.k8s.io/v1",
		"kind: StorageClass",
		"name: nfs-client",
		"provisioner: cluster.local/nfs-subdir-external-provisioner",
		"archiveOnDelete: \"true\"",
	} {
		if !strings.Contains(yamlText, want) {
			t.Fatalf("rendered YAML missing %q:\n%s", want, yamlText)
		}
	}
}

func TestRenderStorageClassTemplateRejectsSensitiveParameters(t *testing.T) {
	_, _, err := renderStorageClassTemplateYAML(storageClassTemplateRequest{
		Template:    "csi-generic",
		Name:        "fast-csi",
		Provisioner: "ebs.csi.aws.com",
		Parameters: map[string]string{
			"csi.storage.k8s.io/provisioner-secret-name": "leak",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "敏感字段") {
		t.Fatalf("expected sensitive parameter rejection, got %v", err)
	}
}

func TestRenderStorageClassTemplateRequiresGenericCSIProvisioner(t *testing.T) {
	_, _, err := renderStorageClassTemplateYAML(storageClassTemplateRequest{
		Template: "csi-generic",
		Name:     "fast-csi",
	})
	if err == nil || !strings.Contains(err.Error(), "provisioner") {
		t.Fatalf("expected provisioner requirement, got %v", err)
	}
}

func TestParseStorageClassTemplateYAMLRejectsWrongKindAndNamespace(t *testing.T) {
	_, _, err := parseStorageClassTemplateYAML(`apiVersion: storage.k8s.io/v1
kind: PersistentVolumeClaim
metadata:
  name: demo
`)
	if err == nil || !strings.Contains(err.Error(), "kind") {
		t.Fatalf("expected kind rejection, got %v", err)
	}

	_, _, err = parseStorageClassTemplateYAML(`apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata:
  name: demo
  namespace: default
provisioner: example.com/storage
`)
	if err == nil || !strings.Contains(err.Error(), "metadata.namespace") {
		t.Fatalf("expected namespace rejection, got %v", err)
	}
}

func TestStorageClassApplyFlagDefaultFalse(t *testing.T) {
	t.Setenv(envStorageClassApplyEnabled, "")
	if storageClassApplyEnabled() {
		t.Fatal("StorageClass apply flag must default to false")
	}
	t.Setenv(envStorageClassApplyEnabled, "true")
	if !storageClassApplyEnabled() {
		t.Fatal("StorageClass apply flag should respect true env value")
	}
}
