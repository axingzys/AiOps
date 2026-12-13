// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

func TestCapabilityOperationSubmissionDispatcherUsesExactActionOwner(t *testing.T) {
	ordinary := &capabilityOperationSubmitterStub{}
	migration := &capabilityOperationSubmitterStub{}
	recovery := &capabilityOperationSubmitterStub{}
	dispatcher, err := newCapabilityOperationSubmissionDispatcher(ordinary, migration, recovery)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		action capability.ActionName
		want   *capabilityOperationSubmitterStub
	}{
		{capability.ActionInstallationInstall, ordinary},
		{capability.ActionInstallationUpgrade, ordinary},
		{capability.ActionInstallationRollback, ordinary},
		{capability.ActionInstallationReconcile, ordinary},
		{capability.ActionInstallationUninstall, ordinary},
		{capability.ActionInstallationMigrate, migration},
		{capability.ActionInstallationResolveRecovery, recovery},
	}
	for _, test := range tests {
		before := test.want.calls
		_, submitErr := dispatcher.Submit(context.Background(), CapabilityOperationSubmissionRequest{
			Body: CapabilityOperationSubmissionBody{Action: test.action},
		})
		if submitErr != nil {
			t.Fatalf("action %q: %v", test.action, submitErr)
		}
		if test.want.calls != before+1 || test.want.lastAction != test.action {
			t.Fatalf("action %q reached wrong submitter: %+v", test.action, test.want)
		}
	}
	if ordinary.calls != 5 || migration.calls != 1 || recovery.calls != 1 {
		t.Fatalf("dispatch counts ordinary=%d migration=%d recovery=%d", ordinary.calls, migration.calls, recovery.calls)
	}
}

func TestCapabilityOperationSubmissionDispatcherRejectsUnknownAction(t *testing.T) {
	ordinary := &capabilityOperationSubmitterStub{}
	migration := &capabilityOperationSubmitterStub{}
	recovery := &capabilityOperationSubmitterStub{}
	dispatcher, err := newCapabilityOperationSubmissionDispatcher(ordinary, migration, recovery)
	if err != nil {
		t.Fatal(err)
	}

	_, err = dispatcher.Submit(context.Background(), CapabilityOperationSubmissionRequest{
		Body: CapabilityOperationSubmissionBody{Action: capability.ActionName("installation.future")},
	})
	if !errors.Is(err, ErrCapabilityOperationSubmissionInvalid) {
		t.Fatalf("unknown action error = %v", err)
	}
	if ordinary.calls != 0 || migration.calls != 0 || recovery.calls != 0 {
		t.Fatal("unknown action reached an action owner")
	}
}

type capabilityOperationSubmitterStub struct {
	calls      int
	lastAction capability.ActionName
}

func (stub *capabilityOperationSubmitterStub) Submit(
	_ context.Context,
	request CapabilityOperationSubmissionRequest,
) (CapabilityOperationSubmissionResult, error) {
	stub.calls++
	stub.lastAction = request.Body.Action
	return CapabilityOperationSubmissionResult{SchemaVersion: capability.SchemaVersion}, nil
}
