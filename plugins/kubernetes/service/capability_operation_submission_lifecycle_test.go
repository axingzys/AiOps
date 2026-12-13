// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const capabilityOperationSubmissionAlternateUID = "01ARZ3NDEKTSV4RRFFQ69G5FAZ"

func TestCapabilityOperationSubmissionQueuesEveryManagedHelmMutation(t *testing.T) {
	tests := []struct {
		name   string
		action capability.ActionName
		spec   map[string]any
		setup  func(*capabilityOperationSubmissionMemoryTx)
	}{
		{
			name:   "upgrade",
			action: capability.ActionInstallationUpgrade,
			spec:   map[string]any{"targetPackageVersionId": capabilityOperationSubmissionTestUID},
		},
		{
			name:   "rollback",
			action: capability.ActionInstallationRollback,
			spec:   map[string]any{"targetRevisionId": capabilityOperationSubmissionRollbackUID},
			setup: func(tx *capabilityOperationSubmissionMemoryTx) {
				tx.revisions = append(tx.revisions, capabilityOperationSubmissionRollbackRevision(tx))
			},
		},
		{
			name:   "reconcile",
			action: capability.ActionInstallationReconcile,
			spec: map[string]any{
				"strategy":                      "apply",
				"expectedDisplayManifestDigest": strings.Repeat("d", 64),
			},
		},
		{
			name:   "uninstall",
			action: capability.ActionInstallationUninstall,
			spec: map[string]any{
				"mode":                 "workloads",
				"confirmedReleaseName": "loki",
				"retention": map[string]any{
					"pvc": true, "crd": true, "namespace": true, "sharedRbac": true,
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store, request, binding := capabilityOperationSubmissionLifecycleFixture(t, test.action, test.spec)
			if test.setup != nil {
				test.setup(store.tx)
			}
			service := newCapabilityOperationSubmissionServiceForTest(
				&capabilityOperationSubmissionBindingStub{binding: binding}, store,
				NewStaticKindCapabilityOperationSubmissionGate(CapabilityOperationSubmissionTarget{ClusterID: 20, PackageKey: "opshub-logging"}),
			)

			result, err := service.Submit(context.Background(), request)
			if err != nil {
				t.Fatalf("Submit: %v", err)
			}
			if result.Status != model.OperationStatusPending || len(store.tx.operations) != 1 {
				t.Fatalf("result=%+v operations=%+v", result, store.tx.operations)
			}
			operation := store.tx.operations[0]
			if operation.Action != string(test.action) || operation.DesiredGeneration != 5 || operation.OwnershipEpoch != 5 {
				t.Fatalf("operation did not preserve action/CAS/owner epoch: %+v", operation)
			}
			if store.tx.installations[0].Generation != 5 || store.tx.installations[0].DesiredPackageVersionID == nil ||
				*store.tx.installations[0].DesiredPackageVersionID != store.tx.version.ID {
				t.Fatalf("installation state not atomically advanced: %+v", store.tx.installations[0])
			}
			var command struct {
				Action     capability.ActionName `json:"action"`
				ActionSpec map[string]any        `json:"actionSpec"`
			}
			if err := json.Unmarshal([]byte(operation.CommandJSONRedacted), &command); err != nil || command.Action != test.action {
				t.Fatalf("operation command=%s error=%v", operation.CommandJSONRedacted, err)
			}
			wantSpec, _ := json.Marshal(test.spec)
			gotSpec, _ := json.Marshal(command.ActionSpec)
			if string(gotSpec) != string(wantSpec) {
				t.Fatalf("operation actionSpec=%s, want %s", gotSpec, wantSpec)
			}
		})
	}
}

func TestCapabilityOperationSubmissionRejectsStaleOrUnboundLifecycleState(t *testing.T) {
	tests := []struct {
		name   string
		action capability.ActionName
		spec   map[string]any
		mutate func(*capabilityOperationSubmissionMemoryTx, *CapabilityOperationSubmissionRequest)
		want   error
	}{
		{
			name: "receipt base revision changed", action: capability.ActionInstallationUpgrade,
			spec: map[string]any{"targetPackageVersionId": capabilityOperationSubmissionTestUID},
			mutate: func(tx *capabilityOperationSubmissionMemoryTx, _ *CapabilityOperationSubmissionRequest) {
				other := uint64(92)
				tx.preflight.BaseRevisionID = &other
			},
			want: ErrCapabilityOperationSubmissionPreconditionFailed,
		},
		{
			name: "installation detached", action: capability.ActionInstallationUpgrade,
			spec: map[string]any{"targetPackageVersionId": capabilityOperationSubmissionTestUID},
			mutate: func(tx *capabilityOperationSubmissionMemoryTx, _ *CapabilityOperationSubmissionRequest) {
				tx.installations[0].ManagementMode = model.InstallationManagementModeDetached
			},
			want: ErrCapabilityOperationSubmissionPreconditionFailed,
		},
		{
			name: "worker observation behind generation", action: capability.ActionInstallationUpgrade,
			spec: map[string]any{"targetPackageVersionId": capabilityOperationSubmissionTestUID},
			mutate: func(tx *capabilityOperationSubmissionMemoryTx, _ *CapabilityOperationSubmissionRequest) {
				tx.installations[0].ObservedGeneration--
			},
			want: ErrCapabilityOperationSubmissionPreconditionFailed,
		},
		{
			name: "current revision artifact changed", action: capability.ActionInstallationReconcile,
			spec: map[string]any{"strategy": "apply", "expectedDisplayManifestDigest": strings.Repeat("d", 64)},
			mutate: func(tx *capabilityOperationSubmissionMemoryTx, _ *CapabilityOperationSubmissionRequest) {
				tx.revisions[0].ArtifactDigest = strings.Repeat("c", 64)
			},
			want: ErrCapabilityOperationSubmissionPreflightMismatch,
		},
		{
			name: "reconcile manifest digest changed", action: capability.ActionInstallationReconcile,
			spec: map[string]any{"strategy": "apply", "expectedDisplayManifestDigest": strings.Repeat("c", 64)},
			want: ErrCapabilityOperationSubmissionPreflightMismatch,
		},
		{
			name: "rollback target missing", action: capability.ActionInstallationRollback,
			spec: map[string]any{"targetRevisionId": capabilityOperationSubmissionRollbackUID},
			want: ErrCapabilityOperationSubmissionPreconditionFailed,
		},
		{
			name: "rollback target is current", action: capability.ActionInstallationRollback,
			spec: map[string]any{"targetRevisionId": capabilityOperationSubmissionRevisionUID},
			want: ErrCapabilityOperationSubmissionPreconditionFailed,
		},
		{
			name: "uninstall release confirmation changed", action: capability.ActionInstallationUninstall,
			spec: map[string]any{
				"mode": "workloads", "confirmedReleaseName": "other",
				"retention": map[string]any{"pvc": true, "crd": true, "namespace": true, "sharedRbac": true},
			},
			want: ErrCapabilityOperationSubmissionPreflightMismatch,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store, request, binding := capabilityOperationSubmissionLifecycleFixture(t, test.action, test.spec)
			if test.mutate != nil {
				test.mutate(store.tx, &request)
			}
			service := newCapabilityOperationSubmissionServiceForTest(
				&capabilityOperationSubmissionBindingStub{binding: binding}, store,
				NewStaticKindCapabilityOperationSubmissionGate(CapabilityOperationSubmissionTarget{ClusterID: 20, PackageKey: "opshub-logging"}),
			)
			_, err := service.Submit(context.Background(), request)
			if !errors.Is(err, test.want) {
				t.Fatalf("Submit error=%v, want %v", err, test.want)
			}
			if len(store.tx.operations) != 0 || len(store.tx.events) != 0 || len(store.tx.outboxes) != 0 {
				t.Fatalf("rejected lifecycle mutation persisted rows: %+v", store.tx.operations)
			}
		})
	}
}

func TestCapabilityOperationSubmissionRejectsUnsafeUninstallRetentionBeforeTransaction(t *testing.T) {
	store, request, binding := capabilityOperationSubmissionLifecycleFixture(t, capability.ActionInstallationUninstall, map[string]any{
		"mode": "workloads", "confirmedReleaseName": "loki",
		"retention": map[string]any{"pvc": false, "crd": true, "namespace": true, "sharedRbac": true},
	})
	service := newCapabilityOperationSubmissionServiceForTest(
		&capabilityOperationSubmissionBindingStub{binding: binding}, store,
		NewStaticKindCapabilityOperationSubmissionGate(CapabilityOperationSubmissionTarget{ClusterID: 20, PackageKey: "opshub-logging"}),
	)
	_, err := service.Submit(context.Background(), request)
	if !errors.Is(err, ErrCapabilityOperationSubmissionInvalid) || store.transactions != 0 {
		t.Fatalf("unsafe uninstall error=%v transactions=%d", err, store.transactions)
	}
}

func TestCapabilityOperationSubmissionRequiresExactActionSpecReceiptBinding(t *testing.T) {
	store, request, binding := capabilityOperationSubmissionLifecycleFixture(t, capability.ActionInstallationUpgrade, map[string]any{
		"targetPackageVersionId": capabilityOperationSubmissionTestUID,
	})
	request.Body.ActionSpec = json.RawMessage(`{"targetPackageVersionId":"` + capabilityOperationSubmissionAlternateUID + `"}`)
	service := newCapabilityOperationSubmissionServiceForTest(
		&capabilityOperationSubmissionBindingStub{binding: binding}, store,
		NewStaticKindCapabilityOperationSubmissionGate(CapabilityOperationSubmissionTarget{ClusterID: 20, PackageKey: "opshub-logging"}),
	)
	_, err := service.Submit(context.Background(), request)
	if !errors.Is(err, ErrCapabilityOperationSubmissionPreflightMismatch) {
		t.Fatalf("action spec substitution error=%v", err)
	}
}

func TestCapabilityOperationSubmissionReplaySurvivesReceiptExpiryAndVersionBlock(t *testing.T) {
	store := newCapabilityOperationSubmissionMemoryStore()
	service := capabilityOperationSubmissionTestService(store)
	request := capabilityOperationSubmissionTestInstallRequest()
	first, err := service.Submit(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	store.tx.now = store.tx.preflight.ExpiresAt.Add(time.Second)
	store.tx.version.Status = model.PackageLifecycleStatusBlocked

	replayed, err := service.Submit(context.Background(), request)
	if err != nil {
		t.Fatalf("expired/blocked replay: %v", err)
	}
	if !replayed.Replayed || replayed.OperationID != first.OperationID || len(store.tx.operations) != 1 {
		t.Fatalf("replay=%+v first=%+v operations=%d", replayed, first, len(store.tx.operations))
	}
}

func TestCapabilityOperationSubmissionExpiredReceiptCannotStartNewOperation(t *testing.T) {
	store := newCapabilityOperationSubmissionMemoryStore()
	store.tx.now = store.tx.preflight.ExpiresAt.Add(time.Second)
	_, err := capabilityOperationSubmissionTestService(store).Submit(context.Background(), capabilityOperationSubmissionTestInstallRequest())
	if !errors.Is(err, ErrCapabilityPreflightExpired) || len(store.tx.operations) != 0 {
		t.Fatalf("expired new submission error=%v operations=%d", err, len(store.tx.operations))
	}
}

func TestCapabilityOperationSubmissionReplayRequiresConsumedReceiptBinding(t *testing.T) {
	store := newCapabilityOperationSubmissionMemoryStore()
	service := capabilityOperationSubmissionTestService(store)
	request := capabilityOperationSubmissionTestInstallRequest()
	if _, err := service.Submit(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	otherOperation := uint64(999)
	store.tx.preflight.ConsumedOperationID = &otherOperation
	store.tx.now = store.tx.preflight.ExpiresAt.Add(time.Second)

	_, err := service.Submit(context.Background(), request)
	if !errors.Is(err, ErrCapabilityOperationSubmissionIdempotencyConflict) {
		t.Fatalf("receipt substitution replay error=%v", err)
	}
}

func capabilityOperationSubmissionLifecycleFixture(
	t *testing.T,
	action capability.ActionName,
	spec map[string]any,
) (*capabilityOperationSubmissionMemoryStore, CapabilityOperationSubmissionRequest, CapabilityPreflightExecutionBinding) {
	t.Helper()
	store, request, binding := capabilityOperationSubmissionMutationFixture()
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	targetJSON, err := json.Marshal(map[string]any{
		"namespace": "logging", "releaseName": "loki", "installationId": capabilityOperationSubmissionTestUID,
		"actionSpec": json.RawMessage(specJSON),
	})
	if err != nil {
		t.Fatal(err)
	}
	store.tx.preflight.Action = string(action)
	store.tx.preflight.TargetJSON = string(targetJSON)
	store.tx.preflight.CanonicalCommandJSONRedacted = `{"action":"` + string(action) + `","releaseName":"loki","namespace":"logging","ownershipAnnotations":{"opshub.io/installation-uid":"` + capabilityOperationSubmissionTestUID + `","opshub.io/ownership-epoch":"5"},"executor":{"ref":"kind-executor","credentialVersion":"kind-credential-v7"}}`
	binding.Action = action
	request.Body.Action = action
	request.Body.ActionSpec = json.RawMessage(specJSON)
	request.IdempotencyKey = "lifecycle-" + strings.TrimPrefix(string(action), "installation.") + "-0001"
	return store, request, binding
}

func capabilityOperationSubmissionRollbackRevision(tx *capabilityOperationSubmissionMemoryTx) model.Revision {
	helmRevision := uint32(1)
	return model.Revision{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 90, UID: capabilityOperationSubmissionRollbackUID},
		InstallationID:       tx.installations[0].ID, RevisionNumber: 1, HelmRevision: &helmRevision,
		PackageVersionID: tx.version.ID, ArtifactDigest: tx.version.ArtifactDigest,
		DisplayManifestDigest: strings.Repeat("d", 64),
	}
}
