// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestCapabilityOperationEventsResumeAfterCursorAndMarkTerminal(t *testing.T) {
	operation := capabilityOperationTestModel(model.OperationStatusSucceeded)
	store := &capabilityOperationEventStoreStub{
		scope: CapabilityOperationScope{Operation: operation, PackageKey: "opshub-logging"},
		window: capabilityOperationEventWindow{
			Count:          3,
			OldestSequence: 1,
			LatestSequence: 3,
			Events: []model.OperationEvent{
				capabilityOperationTestEvent(2, "STEP_DONE"),
				capabilityOperationTestEvent(3, "OPERATION_SUCCEEDED"),
			},
		},
	}
	service := newCapabilityOperationEventServiceForTest(store, nil, nil)

	batch, err := service.ReadEvents(context.Background(), 20, operation.UID, 1, 100)
	if err != nil {
		t.Fatalf("ReadEvents() error = %v", err)
	}
	if batch.SchemaVersion != "capability-v2" || batch.AfterSequence != 1 || batch.NextSequence != 3 {
		t.Fatalf("unexpected cursor payload: %#v", batch)
	}
	if len(batch.Items) != 2 || batch.Items[0].Sequence != 2 || batch.Items[1].Sequence != 3 {
		t.Fatalf("replayed events = %#v", batch.Items)
	}
	if batch.Items[0].Type != "operation.event" || batch.Items[1].Type != "operation.terminal" || !batch.Terminal {
		t.Fatalf("event typing = %#v terminal=%v", batch.Items, batch.Terminal)
	}
	if store.lastClusterID != 20 || store.lastAfterSequence != 1 {
		t.Fatalf("scope/cursor not passed to store: cluster=%d after=%d", store.lastClusterID, store.lastAfterSequence)
	}
}

func TestCapabilityOperationEventsRejectExpiredAndAheadCursors(t *testing.T) {
	operation := capabilityOperationTestModel(model.OperationStatusRunning)
	tests := []struct {
		name   string
		after  uint64
		window capabilityOperationEventWindow
		want   error
	}{
		{
			name:  "retained prefix was cleaned",
			after: 2,
			window: capabilityOperationEventWindow{
				Count: 4, OldestSequence: 5, LatestSequence: 8,
			},
			want: ErrCapabilityOperationCursorExpired,
		},
		{
			name:  "all retained events were cleaned",
			after: 2,
			window: capabilityOperationEventWindow{
				Count: 0,
			},
			want: ErrCapabilityOperationCursorExpired,
		},
		{
			name:  "cursor is ahead",
			after: 20,
			window: capabilityOperationEventWindow{
				Count: 4, OldestSequence: 5, LatestSequence: 8,
			},
			want: ErrCapabilityOperationCursorAhead,
		},
		{
			name:  "maximum cursor cannot overflow",
			after: ^uint64(0),
			window: capabilityOperationEventWindow{
				Count: 4, OldestSequence: 5, LatestSequence: 8,
			},
			want: ErrCapabilityOperationCursorAhead,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &capabilityOperationEventStoreStub{
				scope:  CapabilityOperationScope{Operation: operation},
				window: test.window,
			}
			service := newCapabilityOperationEventServiceForTest(store, nil, nil)
			_, err := service.ReadEvents(context.Background(), 20, operation.UID, test.after, 100)
			if !errors.Is(err, test.want) {
				t.Fatalf("ReadEvents() error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestCapabilityOperationEventsRejectCrossClusterStoreResult(t *testing.T) {
	operation := capabilityOperationTestModel(model.OperationStatusRunning)
	wrongCluster := uint64(21)
	operation.ClusterID = &wrongCluster
	store := &capabilityOperationEventStoreStub{
		scope: CapabilityOperationScope{Operation: operation},
	}
	service := newCapabilityOperationEventServiceForTest(store, nil, nil)

	_, err := service.ReadEvents(context.Background(), 20, operation.UID, 0, 100)
	if !errors.Is(err, ErrCapabilityOperationNotFound) {
		t.Fatalf("ReadEvents() error = %v, want scoped not found", err)
	}
	if store.windowCallCount() != 0 {
		t.Fatal("cross-cluster operation reached event query")
	}
}

func TestCapabilityOperationEventsDefensivelyRedactSecretMaterial(t *testing.T) {
	operation := capabilityOperationTestModel(model.OperationStatusRunning)
	event := capabilityOperationTestEvent(1, "RENDERED")
	event.Message = "Authorization: Bearer super-secret-token"
	event.DetailsJSON = `{
        "namespace":"observability",
        "password":"hunter2",
        "nested":{"accessToken":"abc123","note":"safe"},
        "lines":["safe", "client_secret=do-not-return"]
    }`
	store := &capabilityOperationEventStoreStub{
		scope: CapabilityOperationScope{Operation: operation},
		window: capabilityOperationEventWindow{
			Count: 1, OldestSequence: 1, LatestSequence: 1, Events: []model.OperationEvent{event},
		},
	}
	service := newCapabilityOperationEventServiceForTest(store, nil, nil)

	batch, err := service.ReadEvents(context.Background(), 20, operation.UID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	encoded := strings.ToLower(capabilityOperationJSON(t, batch))
	for _, secret := range []string{"hunter2", "abc123", "super-secret-token", "do-not-return"} {
		if strings.Contains(encoded, secret) {
			t.Fatalf("secret %q leaked in payload: %s", secret, encoded)
		}
	}
	if !strings.Contains(encoded, "observability") || !strings.Contains(encoded, "safe") {
		t.Fatalf("safe event context was lost: %s", encoded)
	}
}

func TestCapabilityOperationCancellationRequiresExactKindClusterPackagePair(t *testing.T) {
	operation := capabilityOperationTestModel(model.OperationStatusRunning)
	store := &capabilityOperationEventStoreStub{
		scope: CapabilityOperationScope{Operation: operation, PackageKey: "opshub-logging"},
	}
	gate := NewStaticKindOperationCancellationGate(CapabilityOperationCancellationTarget{ClusterID: 99, PackageKey: "opshub-logging"})
	service := newCapabilityOperationEventServiceForTest(store, gate, nil)

	_, err := service.RequestCancellation(context.Background(), CapabilityOperationCancellationRequest{
		ClusterID: 20, OperationUID: operation.UID, IdempotencyKey: "cancel-key-0001", ActorID: 7,
	})
	if !errors.Is(err, ErrCapabilityOperationCancellationDisabled) {
		t.Fatalf("RequestCancellation() error = %v, want cancellation disabled", err)
	}
	if store.cancelCalls != 0 {
		t.Fatal("disabled gate reached cancellation mutation")
	}
}

func TestCapabilityOperationLiveStreamRequiresExactKindClusterPackagePair(t *testing.T) {
	operation := capabilityOperationTestModel(model.OperationStatusRunning)
	store := &capabilityOperationEventStoreStub{
		scope: CapabilityOperationScope{Operation: operation, PackageKey: "opshub-logging"},
	}
	denied := newCapabilityOperationEventServiceForTest(store, NewStaticKindOperationCancellationGate(
		CapabilityOperationCancellationTarget{ClusterID: 99, PackageKey: "opshub-logging"},
	), nil)
	if err := denied.AuthorizeLiveStream(context.Background(), 20, operation.UID); !errors.Is(err, ErrCapabilityOperationLiveStreamDisabled) {
		t.Fatalf("AuthorizeLiveStream() error = %v, want stream disabled", err)
	}

	allowed := newCapabilityOperationEventServiceForTest(store, NewStaticKindOperationCancellationGate(
		CapabilityOperationCancellationTarget{ClusterID: 20, PackageKey: "opshub-logging"},
	), nil)
	if err := allowed.AuthorizeLiveStream(context.Background(), 20, operation.UID); err != nil {
		t.Fatalf("AuthorizeLiveStream() error = %v", err)
	}
}

func TestCapabilityOperationCancellationHashesKeyAndIsIdempotent(t *testing.T) {
	requestedAt := time.Date(2026, 9, 5, 12, 0, 0, 123000000, time.UTC)
	operation := capabilityOperationTestModel(model.OperationStatusRunning)
	store := &capabilityOperationEventStoreStub{
		scope: CapabilityOperationScope{Operation: operation, PackageKey: "opshub-logging"},
	}
	store.cancelFn = func(request CapabilityOperationCancellationMutation) (CapabilityOperationCancellationMutationResult, error) {
		operationWithCancel := operation
		operationWithCancel.CancelRequestedAt = &requestedAt
		return CapabilityOperationCancellationMutationResult{
			Operation:        operationWithCancel,
			AlreadyRequested: store.cancelCalls > 1,
		}, nil
	}
	gate := NewStaticKindOperationCancellationGate(CapabilityOperationCancellationTarget{ClusterID: 20, PackageKey: "opshub-logging"})
	service := newCapabilityOperationEventServiceForTest(store, gate, func() time.Time { return requestedAt })
	request := CapabilityOperationCancellationRequest{
		ClusterID: 20, OperationUID: operation.UID, IdempotencyKey: "cancel-key-0001", ActorID: 7, ActorName: "operator",
	}

	first, err := service.RequestCancellation(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.RequestCancellation(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Accepted || first.AlreadyRequested || !second.Accepted || !second.AlreadyRequested {
		t.Fatalf("idempotent results first=%#v second=%#v", first, second)
	}
	mutations := store.cancelMutationSnapshot()
	if len(mutations) != 2 {
		t.Fatalf("mutations = %d, want 2 idempotent calls", len(mutations))
	}
	for _, mutation := range mutations {
		if mutation.IdempotencyKeyHash == request.IdempotencyKey || len(mutation.IdempotencyKeyHash) != 64 {
			t.Fatalf("idempotency key was not one-way hashed: %#v", mutation)
		}
		if mutation.PackageKey != "opshub-logging" || mutation.ClusterID != 20 {
			t.Fatalf("mutation lost allowlist scope: %#v", mutation)
		}
	}
}

func TestCapabilityOperationCancellationWakesOnlyPendingOperations(t *testing.T) {
	now := time.Date(2026, 9, 5, 12, 0, 0, 123000000, time.UTC)
	pending := capabilityOperationCancellationUpdates(model.OperationStatusPending, now)
	if got, exists := pending["not_before"]; !exists || got != now {
		t.Fatalf("Pending cancellation not_before=%v exists=%v, want database now", got, exists)
	}
	if pending["cancel_requested_at"] != now || pending["execution_phase"] != "CancellationRequested" {
		t.Fatalf("Pending cancellation update = %#v", pending)
	}

	running := capabilityOperationCancellationUpdates(model.OperationStatusRunning, now)
	if got, exists := running["not_before"]; exists {
		t.Fatalf("Running cancellation changed not_before to %v", got)
	}
	if running["cancel_requested_at"] != now || running["execution_phase"] != "CancellationRequested" {
		t.Fatalf("Running cancellation update = %#v", running)
	}
}

func TestCapabilityOperationCancellationRejectsMissingIdempotencyKeyBeforeStoreRead(t *testing.T) {
	store := &capabilityOperationEventStoreStub{}
	service := newCapabilityOperationEventServiceForTest(store, NewStaticKindOperationCancellationGate(), nil)
	_, err := service.RequestCancellation(context.Background(), CapabilityOperationCancellationRequest{
		ClusterID: 20, OperationUID: capabilityOperationTestModel(model.OperationStatusRunning).UID, ActorID: 7,
	})
	if !errors.Is(err, ErrCapabilityOperationInvalidIdempotencyKey) {
		t.Fatalf("RequestCancellation() error = %v", err)
	}
	if store.scopeCalls != 0 || store.cancelCalls != 0 {
		t.Fatal("invalid idempotency key reached persistent store")
	}
}

func TestCapabilityOperationEventLimitIsBounded(t *testing.T) {
	if got := normalizeCapabilityOperationEventLimit(0); got != DefaultCapabilityOperationEventLimit {
		t.Fatalf("default limit = %d", got)
	}
	if got := normalizeCapabilityOperationEventLimit(1000); got != MaximumCapabilityOperationEventLimit {
		t.Fatalf("maximum limit = %d", got)
	}
}

func capabilityOperationTestModel(status model.OperationStatus) model.Operation {
	clusterID := uint64(20)
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	return model.Operation{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 41, UID: "01ARZ3NDEKTSV4RRFFQ69G5FAV"},
		TargetType:           "installation",
		TargetUID:            "01ARZ3NDEKTSV4RRFFQ69G5FAW",
		ClusterID:            &clusterID,
		Action:               "installation.upgrade",
		Status:               status,
		ExecutionPhase:       "Executing",
		Attempt:              1,
		MaxAttempts:          3,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{
			CreatedAt: now,
			UpdatedAt: now,
		},
	}
}

func capabilityOperationTestEvent(sequence uint64, code string) model.OperationEvent {
	return model.OperationEvent{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: sequence, UID: "01ARZ3NDEKTSV4RRFFQ69G5FAX"},
		OperationID:          41,
		Sequence:             sequence,
		StepKey:              "helm",
		Level:                "info",
		Code:                 code,
		Message:              "Safe event message.",
		DetailsJSON:          `{"safe":true}`,
		CreatedAt:            time.Date(2026, 9, 5, 10, 0, int(sequence), 0, time.UTC),
	}
}

func capabilityOperationJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

type capabilityOperationEventStoreStub struct {
	mu sync.Mutex

	scope     CapabilityOperationScope
	scopeErr  error
	window    capabilityOperationEventWindow
	windowErr error
	cancelFn  func(CapabilityOperationCancellationMutation) (CapabilityOperationCancellationMutationResult, error)

	scopeCalls        int
	windowCalls       int
	cancelCalls       int
	lastClusterID     uint64
	lastAfterSequence uint64
	cancelMutations   []CapabilityOperationCancellationMutation
}

func (store *capabilityOperationEventStoreStub) GetOperationScope(_ context.Context, clusterID uint64, _ string) (CapabilityOperationScope, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.scopeCalls++
	store.lastClusterID = clusterID
	return store.scope, store.scopeErr
}

func (store *capabilityOperationEventStoreStub) ReadEventWindow(_ context.Context, _ uint64, afterSequence uint64, _ int) (capabilityOperationEventWindow, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.windowCalls++
	store.lastAfterSequence = afterSequence
	return store.window, store.windowErr
}

func (store *capabilityOperationEventStoreStub) RequestCancellation(_ context.Context, request CapabilityOperationCancellationMutation) (CapabilityOperationCancellationMutationResult, error) {
	store.mu.Lock()
	store.cancelCalls++
	store.cancelMutations = append(store.cancelMutations, request)
	fn := store.cancelFn
	store.mu.Unlock()
	if fn != nil {
		return fn(request)
	}
	return CapabilityOperationCancellationMutationResult{}, nil
}

func (store *capabilityOperationEventStoreStub) cancelMutationSnapshot() []CapabilityOperationCancellationMutation {
	store.mu.Lock()
	defer store.mu.Unlock()
	return append([]CapabilityOperationCancellationMutation(nil), store.cancelMutations...)
}

func (store *capabilityOperationEventStoreStub) windowCallCount() int {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.windowCalls
}
