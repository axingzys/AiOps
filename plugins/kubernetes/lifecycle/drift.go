package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"reflect"
)

type DriftState string

const (
	DriftClean     DriftState = "Clean"
	DriftModified  DriftState = "Modified"
	DriftMissing   DriftState = "Missing"
	DriftUnmanaged DriftState = "Unmanaged"
	DriftUnknown   DriftState = "Unknown"
)

var ErrLiveObjectNotFound = errors.New("live Kubernetes object not found")

type LiveObjectReader interface {
	Get(ctx context.Context, expected RenderedObject) (map[string]interface{}, error)
}

type ResourceDrift struct {
	Identity string     `json:"identity"`
	State    DriftState `json:"state"`
	Reason   string     `json:"reason,omitempty"`
}

type DriftReport struct {
	State     DriftState      `json:"state"`
	Resources []ResourceDrift `json:"resources"`
}

func DetectDrift(ctx context.Context, reader LiveObjectReader, expected []RenderedObject, installationUID, ownershipEpoch string) DriftReport {
	if reader == nil || installationUID == "" || ownershipEpoch == "" {
		return DriftReport{State: DriftUnknown, Resources: []ResourceDrift{{State: DriftUnknown, Reason: "DRIFT_READER_OR_OWNERSHIP_MISSING"}}}
	}
	report := DriftReport{State: DriftClean, Resources: make([]ResourceDrift, 0, len(expected))}
	for _, object := range expected {
		item := ResourceDrift{Identity: object.Identity(), State: DriftClean}
		live, err := reader.Get(ctx, object)
		switch {
		case errors.Is(err, ErrLiveObjectNotFound):
			item.State = DriftMissing
			item.Reason = "RESOURCE_MISSING"
		case err != nil:
			item.State = DriftUnknown
			item.Reason = "LIVE_READ_FAILED"
		case !hasExpectedOwnership(live, installationUID, ownershipEpoch):
			item.State = DriftUnmanaged
			item.Reason = "OWNERSHIP_MISMATCH"
		case !containsDesiredValue(live, object.Object):
			item.State = DriftModified
			item.Reason = "DESIRED_FIELDS_CHANGED"
		}
		report.Resources = append(report.Resources, item)
		report.State = mergeDriftState(report.State, item.State)
	}
	return report
}

func (report DriftReport) ReconcileAllowed() error {
	for _, resource := range report.Resources {
		switch resource.State {
		case DriftClean, DriftMissing, DriftModified:
		case DriftUnmanaged, DriftUnknown:
			return fmt.Errorf("DRIFT_RECONCILE_FORBIDDEN: %s is %s", resource.Identity, resource.State)
		default:
			return fmt.Errorf("DRIFT_RECONCILE_FORBIDDEN: %s has unknown state %q", resource.Identity, resource.State)
		}
	}
	return nil
}

func hasExpectedOwnership(object map[string]interface{}, installationUID, ownershipEpoch string) bool {
	metadata, ok := object["metadata"].(map[string]interface{})
	if !ok {
		return false
	}
	annotations, ok := metadata["annotations"].(map[string]interface{})
	if !ok {
		return false
	}
	return annotations[AnnotationInstallationUID] == installationUID && annotations[AnnotationOwnershipEpoch] == ownershipEpoch
}

func containsDesiredValue(live, desired interface{}) bool {
	switch desiredValue := desired.(type) {
	case map[string]interface{}:
		liveValue, ok := live.(map[string]interface{})
		if !ok {
			return false
		}
		for key, value := range desiredValue {
			if key == "status" {
				continue
			}
			actual, found := liveValue[key]
			if !found || !containsDesiredValue(actual, value) {
				return false
			}
		}
		return true
	case []interface{}:
		// Kubernetes typed encoders may round-trip an explicitly empty list as
		// JSON null (for example, rbac.authorization.k8s.io/v1 ClusterRole
		// rules). Both values contain zero elements. Keep this compatibility
		// deliberately one-way and empty-only: null can never satisfy an
		// approved non-empty list, and a non-empty live list can never satisfy
		// an approved empty list.
		if live == nil && len(desiredValue) == 0 {
			return true
		}
		liveValue, ok := live.([]interface{})
		if !ok || len(liveValue) != len(desiredValue) {
			return false
		}
		for index := range desiredValue {
			if !containsDesiredValue(liveValue[index], desiredValue[index]) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(live, desired)
	}
}

func mergeDriftState(current, next DriftState) DriftState {
	priority := map[DriftState]int{DriftClean: 0, DriftModified: 1, DriftMissing: 2, DriftUnmanaged: 3, DriftUnknown: 4}
	if priority[next] > priority[current] {
		return next
	}
	return current
}
