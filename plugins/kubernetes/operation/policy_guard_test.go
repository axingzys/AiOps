// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestVerifiedExecutionGuardRevalidatesEveryInvariantAtEveryBoundary(t *testing.T) {
	called := make(map[string]int)
	check := func(name string) OperationInvariant {
		return OperationInvariantFunc(func(_ context.Context, request GuardRequest) error {
			if request.Stage != GuardStageBeforeMutation {
				t.Fatalf("stage = %q", request.Stage)
			}
			called[name]++
			return nil
		})
	}
	guard := VerifiedExecutionGuard{
		Gate: check("gate"), ActorPermission: check("actor"), ExecutorSAR: check("sar"),
		ArtifactDigest: check("artifact"), SecretRefs: check("secrets"), RenderAndMAC: check("render"),
		Ownership: check("ownership"), Baseline: check("baseline"), Risk: check("risk"),
		Generation: check("generation"), Revision: check("revision"),
	}
	request := GuardRequest{Stage: GuardStageBeforeMutation, Claim: Claim{Operation: model.Operation{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 41, UID: "01ARZ3NDEKTSV4RRFFQ69G5FAV"},
		ScopeKey:             "cluster/20/installation/example",
	}}}
	if err := guard.Check(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"gate", "actor", "sar", "artifact", "secrets", "render", "ownership", "baseline", "risk", "generation", "revision"} {
		if called[name] != 1 {
			t.Fatalf("%s checks = %d, want 1", name, called[name])
		}
	}
}

func TestVerifiedExecutionGuardFailsClosedWhenAnyVerifierIsMissing(t *testing.T) {
	guard := completeVerifiedExecutionGuard()
	guard.ExecutorSAR = nil
	err := guard.Validate()
	if err == nil || !strings.Contains(err.Error(), "executor SAR") {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestVerifiedExecutionGuardRejectsTypedNilInvariant(t *testing.T) {
	guard := completeVerifiedExecutionGuard()
	var typedNil OperationInvariantFunc
	guard.ExecutorSAR = typedNil
	if err := guard.Validate(); err == nil || !strings.Contains(err.Error(), "executor SAR") {
		t.Fatalf("Validate() typed-nil error = %v", err)
	}
	if _, err := requireSealedVerifiedExecutionGuard(sealedVerifiedExecutionGuard{guard: guard}); !errors.Is(err, ErrUnverifiedExecutionGuard) {
		t.Fatalf("requireSealedVerifiedExecutionGuard() typed-nil error = %v", err)
	}
}

func TestVerifiedExecutionGuardNilContextFailsClosed(t *testing.T) {
	if err := completeVerifiedExecutionGuard().Check(nil, GuardRequest{}); err == nil {
		t.Fatal("VerifiedExecutionGuard.Check(nil) did not fail closed")
	}
}

func TestGuardFuncNilFailsClosed(t *testing.T) {
	var guard GuardFunc
	if err := guard.Check(context.Background(), GuardRequest{}); err == nil {
		t.Fatal("GuardFunc(nil) allowed execution")
	}
}

func TestWorkerGuardSealRejectsArbitraryExecutionGuard(t *testing.T) {
	customAllowAll := GuardFunc(func(context.Context, GuardRequest) error { return nil })
	if _, err := requireSealedVerifiedExecutionGuard(customAllowAll); !errors.Is(err, ErrUnverifiedExecutionGuard) {
		t.Fatalf("arbitrary allow-all guard error = %v", err)
	}

	var typedNil GuardFunc
	if _, err := requireSealedVerifiedExecutionGuard(typedNil); !errors.Is(err, ErrUnverifiedExecutionGuard) {
		t.Fatalf("typed-nil guard error = %v", err)
	}

	sealed := sealedVerifiedExecutionGuard{guard: completeVerifiedExecutionGuard()}
	if _, err := requireSealedVerifiedExecutionGuard(sealed); err != nil {
		t.Fatalf("sealed guard rejected: %v", err)
	}
}

func TestVerifiedExecutionGuardStopsBeforeLaterChecksAfterRevocation(t *testing.T) {
	want := errors.New("gate revoked")
	guard := completeVerifiedExecutionGuard()
	guard.Gate = OperationInvariantFunc(func(context.Context, GuardRequest) error { return want })
	guard.ActorPermission = OperationInvariantFunc(func(context.Context, GuardRequest) error {
		t.Fatal("actor check ran after gate rejection")
		return nil
	})
	err := guard.Check(context.Background(), GuardRequest{
		Stage: GuardStageClaimed,
		Claim: Claim{Operation: model.Operation{
			CapabilityV2Identity: model.CapabilityV2Identity{ID: 1, UID: "01ARZ3NDEKTSV4RRFFQ69G5FAV"},
			ScopeKey:             "scope",
		}},
	})
	if !errors.Is(err, want) {
		t.Fatalf("Check() error = %v", err)
	}
}

func completeVerifiedExecutionGuard() VerifiedExecutionGuard {
	allow := OperationInvariantFunc(func(context.Context, GuardRequest) error { return nil })
	return VerifiedExecutionGuard{
		Gate: allow, ActorPermission: allow, ExecutorSAR: allow, ArtifactDigest: allow,
		SecretRefs: allow, RenderAndMAC: allow, Ownership: allow, Baseline: allow,
		Risk: allow, Generation: allow, Revision: allow,
	}
}
