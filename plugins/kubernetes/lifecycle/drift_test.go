package lifecycle

import (
	"context"
	"errors"
	"testing"
)

func TestDetectDriftClassifiesAndGatesRepair(t *testing.T) {
	expected := []RenderedObject{{
		APIVersion: "v1", Kind: "ConfigMap", Namespace: "logging", Name: "settings",
		Object: map[string]interface{}{
			"apiVersion": "v1", "kind": "ConfigMap",
			"metadata": map[string]interface{}{"name": "settings", "namespace": "logging", "annotations": map[string]interface{}{
				AnnotationInstallationUID: "install-1", AnnotationOwnershipEpoch: "2",
			}},
			"data": map[string]interface{}{"message": "expected"},
		},
	}}

	modified := cloneObject(expected[0].Object)
	modified["data"].(map[string]interface{})["message"] = "changed"
	report := DetectDrift(context.Background(), staticLiveReader{object: modified}, expected, "install-1", "2")
	if report.State != DriftModified || report.ReconcileAllowed() != nil {
		t.Fatalf("modified owned object must be repairable: %#v", report)
	}

	unmanaged := cloneObject(modified)
	unmanaged["metadata"].(map[string]interface{})["annotations"].(map[string]interface{})[AnnotationOwnershipEpoch] = "3"
	report = DetectDrift(context.Background(), staticLiveReader{object: unmanaged}, expected, "install-1", "2")
	if report.State != DriftUnmanaged || report.ReconcileAllowed() == nil {
		t.Fatalf("unmanaged object must not be repaired: %#v", report)
	}

	report = DetectDrift(context.Background(), staticLiveReader{err: ErrLiveObjectNotFound}, expected, "install-1", "2")
	if report.State != DriftMissing || report.ReconcileAllowed() != nil {
		t.Fatalf("missing owned object must be repairable: %#v", report)
	}

	report = DetectDrift(context.Background(), staticLiveReader{err: errors.New("timeout")}, expected, "install-1", "2")
	if report.State != DriftUnknown || report.ReconcileAllowed() == nil {
		t.Fatalf("unknown object must fail closed: %#v", report)
	}
}

func TestContainsDesiredValueAcceptsServerNullOnlyForApprovedEmptyList(t *testing.T) {
	if !containsDesiredValue(nil, []interface{}{}) {
		t.Fatal("Kubernetes null response must be equivalent to an approved empty list")
	}
	if containsDesiredValue(nil, []interface{}{"get"}) {
		t.Fatal("Kubernetes null response satisfied an approved non-empty list")
	}
	if containsDesiredValue([]interface{}{"get"}, []interface{}{}) {
		t.Fatal("a non-empty live list satisfied an approved empty list")
	}
	if containsDesiredValue([]interface{}{}, []interface{}{"get"}) {
		t.Fatal("an empty live list satisfied an approved non-empty list")
	}
}

func cloneObject(source map[string]interface{}) map[string]interface{} {
	result := map[string]interface{}{}
	for key, value := range source {
		switch nested := value.(type) {
		case map[string]interface{}:
			result[key] = cloneObject(nested)
		default:
			result[key] = nested
		}
	}
	return result
}

type staticLiveReader struct {
	object map[string]interface{}
	err    error
}

func (reader staticLiveReader) Get(context.Context, RenderedObject) (map[string]interface{}, error) {
	return reader.object, reader.err
}
