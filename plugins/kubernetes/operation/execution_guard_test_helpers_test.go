// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"testing"
)

// sealVerifiedExecutionGuardForTest is deliberately test-only. Production has
// no generic callback-based factory for sealed Worker guards.
func sealVerifiedExecutionGuardForTest(t testing.TB, delegate ExecutionGuard) ExecutionGuard {
	t.Helper()
	allow := OperationInvariantFunc(func(context.Context, GuardRequest) error { return nil })
	guard := VerifiedExecutionGuard{
		Gate: allow, ActorPermission: allow, ExecutorSAR: allow, ArtifactDigest: allow,
		SecretRefs: allow, RenderAndMAC: allow, Ownership: allow, Baseline: allow,
		Risk: allow, Generation: allow, Revision: allow,
	}
	if delegate != nil {
		guard.Gate = OperationInvariantFunc(func(ctx context.Context, request GuardRequest) error {
			return delegate.Check(ctx, request)
		})
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("test verified execution guard is invalid: %v", err)
	}
	return sealedVerifiedExecutionGuard{guard: guard}
}
