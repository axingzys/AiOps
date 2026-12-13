package model

import "testing"

func TestClusterAddonBeforeSaveNormalizesEmptyJSONColumns(t *testing.T) {
	addon := &ClusterAddon{}

	if err := addon.BeforeSave(nil); err != nil {
		t.Fatalf("BeforeSave returned error: %v", err)
	}

	if addon.ComponentVersionsJSON != "{}" {
		t.Fatalf("ComponentVersionsJSON = %q, want {}", addon.ComponentVersionsJSON)
	}
	if addon.ConfigJSON != "{}" {
		t.Fatalf("ConfigJSON = %q, want {}", addon.ConfigJSON)
	}
	if addon.SummaryJSON != "{}" {
		t.Fatalf("SummaryJSON = %q, want {}", addon.SummaryJSON)
	}
	if addon.AppliedResourcesJSON != "[]" {
		t.Fatalf("AppliedResourcesJSON = %q, want []", addon.AppliedResourcesJSON)
	}
}

func TestClusterAddonBeforeSaveRejectsInvalidJSONColumns(t *testing.T) {
	addon := &ClusterAddon{ComponentVersionsJSON: "not-json"}

	if err := addon.BeforeSave(nil); err == nil {
		t.Fatal("BeforeSave returned nil error for invalid JSON")
	}
}

func TestClusterAddonTaskBeforeSaveNormalizesEmptyJSONColumns(t *testing.T) {
	task := &ClusterAddonTask{}

	if err := task.BeforeSave(nil); err != nil {
		t.Fatalf("BeforeSave returned error: %v", err)
	}

	if task.StepsJSON != "[]" {
		t.Fatalf("StepsJSON = %q, want []", task.StepsJSON)
	}
	if task.LogsSummaryJSON != "[]" {
		t.Fatalf("LogsSummaryJSON = %q, want []", task.LogsSummaryJSON)
	}
}
