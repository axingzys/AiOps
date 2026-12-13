// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

func TestCapabilityPreflightSubmissionBindingMayReadExpiredSignedReceiptWithoutRelaxingPublicRead(t *testing.T) {
	resolver := &capabilityPreflightResolverStub{resolved: capabilityPreflightTestResolved()}
	runner := &capabilityPreflightRunnerStub{result: capabilityPreflightTestRunResult()}
	gate := NewStaticKindCapabilityPreflightGate(CapabilityPreflightTarget{ClusterID: 20, PackageKey: "opshub-logging"})
	service := newCapabilityPreflightTestService(t, resolver, runner, gate)
	receipt, err := service.Create(context.Background(), capabilityPreflightTestCreateRequest())
	if err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return time.Date(2026, 9, 5, 10, 11, 0, 0, time.UTC) }

	if _, err := service.GetExecutionBinding(context.Background(), 20, 7, receipt.PreflightToken); !errors.Is(err, ErrCapabilityPreflightExpired) {
		t.Fatalf("public binding read error=%v, want expired", err)
	}
	binding, err := service.GetExecutionBindingForOperationSubmission(context.Background(), 20, 7, receipt.PreflightToken)
	if err != nil {
		t.Fatalf("submission binding read: %v", err)
	}
	if binding.Action != capability.ActionInstallationInstall || binding.ActorID != 7 || binding.ClusterID != 20 ||
		binding.PreflightUID == "" || binding.ExpiresAt.Format(time.RFC3339) != receipt.ExpiresAt {
		t.Fatalf("unexpected submission binding: %+v", binding)
	}
}

func TestCapabilityPreflightSubmissionBindingStillRejectsCrossActorAndTamperedToken(t *testing.T) {
	resolver := &capabilityPreflightResolverStub{resolved: capabilityPreflightTestResolved()}
	runner := &capabilityPreflightRunnerStub{result: capabilityPreflightTestRunResult()}
	gate := NewStaticKindCapabilityPreflightGate(CapabilityPreflightTarget{ClusterID: 20, PackageKey: "opshub-logging"})
	service := newCapabilityPreflightTestService(t, resolver, runner, gate)
	receipt, err := service.Create(context.Background(), capabilityPreflightTestCreateRequest())
	if err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return time.Date(2026, 9, 5, 10, 11, 0, 0, time.UTC) }

	if _, err := service.GetExecutionBindingForOperationSubmission(context.Background(), 20, 8, receipt.PreflightToken); !errors.Is(err, ErrCapabilityPreflightNotFound) {
		t.Fatalf("cross-actor submission binding error=%v", err)
	}
	tampered := receipt.PreflightToken[:len(receipt.PreflightToken)-1] + "A"
	if tampered == receipt.PreflightToken {
		tampered = receipt.PreflightToken[:len(receipt.PreflightToken)-1] + "B"
	}
	if _, err := service.GetExecutionBindingForOperationSubmission(context.Background(), 20, 7, tampered); !errors.Is(err, ErrCapabilityPreflightNotFound) {
		t.Fatalf("tampered submission binding error=%v", err)
	}
}
