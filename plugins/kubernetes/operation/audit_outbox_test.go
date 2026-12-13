// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
)

func TestAuditOutboxDispatcherPublishesAndPersistsBoundedRetry(t *testing.T) {
	clock := &mutableOperationClock{now: time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)}
	store := &auditOutboxStoreStub{claims: []AuditOutboxClaim{
		{Record: model.AuditOutbox{CapabilityV2Identity: model.CapabilityV2Identity{ID: 1, UID: "01ARZ3NDEKTSV4RRFFQ69G5FAV"}, Attempt: 1}},
		{Record: model.AuditOutbox{CapabilityV2Identity: model.CapabilityV2Identity{ID: 2, UID: "01ARZ3NDEKTSV4RRFFQ69G5FAW"}, Attempt: 8}},
	}}
	store.publishErrID = 2
	dispatcher, err := NewAuditOutboxDispatcher(AuditOutboxDispatcherConfig{WorkerID: "audit-a", BatchSize: 200, Clock: clock}, store, auditOutboxSinkFunc(func(context.Context, *gorm.DB, model.AuditOutbox) error { return nil }))
	if err != nil {
		t.Fatal(err)
	}
	if dispatcher.config.BatchSize != MaximumAuditOutboxBatchSize || dispatcher.config.LeaseTTL != DefaultAuditOutboxLeaseTTL {
		t.Fatalf("unsafe dispatcher defaults: %#v", dispatcher.config)
	}
	if err := dispatcher.Cycle(context.Background()); err == nil {
		t.Fatal("Cycle() must report the failed delivery")
	}
	if len(store.published) != 2 || len(store.retried) != 1 {
		t.Fatalf("published=%d retried=%d", len(store.published), len(store.retried))
	}
	if got := store.retried[0].availableAt.Sub(clock.now); got != 30*time.Second {
		t.Fatalf("retry delay = %s", got)
	}
	if strings.Contains(store.retried[0].message, "sink exploded") {
		t.Fatal("raw sink error leaked into durable retry state")
	}
}

func TestCapabilityAuditLogDefensivelyRedactsSensitiveNestedFields(t *testing.T) {
	record := model.AuditOutbox{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: "01ARZ3NDEKTSV4RRFFQ69G5FAV"},
		AggregateType:        "installation", AggregateUID: "01ARZ3NDEKTSV4RRFFQ69G5FAW",
		EventType: "OperationFailed", PayloadRedactedJSON: `{"safe":"kept","nested":{"password":"hunter2","secretRef":"opshub-secret://tenants/t/secrets/s?version=1"}}`,
		RequestID: "request-1", ActorID: 7, ActorName: "operator", DedupeKey: "dedupe-1",
	}
	entry, err := capabilityAuditLog(record)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Status != 500 || !strings.Contains(entry.Params, `"safe":"kept"`) || !strings.Contains(entry.Params, `"password":"[REDACTED]"`) {
		t.Fatalf("unexpected audit entry: %#v", entry)
	}
	if strings.Contains(entry.Params, "hunter2") || !strings.Contains(entry.Params, "secretRef") {
		t.Fatalf("redaction lost safe reference or leaked material: %s", entry.Params)
	}
}

type auditOutboxSinkFunc func(context.Context, *gorm.DB, model.AuditOutbox) error

func (sink auditOutboxSinkFunc) Publish(ctx context.Context, tx *gorm.DB, record model.AuditOutbox) error {
	return sink(ctx, tx, record)
}

type auditOutboxRetry struct {
	claim       AuditOutboxClaim
	availableAt time.Time
	code        string
	message     string
}

type auditOutboxStoreStub struct {
	claims       []AuditOutboxClaim
	published    []AuditOutboxClaim
	retried      []auditOutboxRetry
	publishErrID uint64
}

func (store *auditOutboxStoreStub) Claim(context.Context, string, int, time.Duration) ([]AuditOutboxClaim, error) {
	return append([]AuditOutboxClaim(nil), store.claims...), nil
}

func (store *auditOutboxStoreStub) Publish(_ context.Context, claim AuditOutboxClaim, _ AuditOutboxSink) error {
	store.published = append(store.published, claim)
	if claim.Record.ID == store.publishErrID {
		return errors.New("sink exploded with sensitive details")
	}
	return nil
}

func (store *auditOutboxStoreStub) Retry(_ context.Context, claim AuditOutboxClaim, availableAt time.Time, code, message string) error {
	store.retried = append(store.retried, auditOutboxRetry{claim: claim, availableAt: availableAt, code: code, message: message})
	return nil
}
