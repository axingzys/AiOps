// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"fmt"
	"sync"
)

// fencedExecutionGuard joins the policy guard with both live lease checks.
// Every executor-visible check therefore revalidates DB fencing and the target
// cluster Lease rather than trusting the state observed at claim time.
type fencedExecutionGuard struct {
	store  Store
	policy ExecutionGuard
	claim  Claim
	kube   ExecutionLease

	mu           sync.RWMutex
	leaseFailure error
	// mutationBoundaryPassed becomes true only after a complete, successful
	// BeforeMutation check. It lets the worker distinguish a cancellation that
	// is provably pre-mutation from one that may follow an earlier write.
	mutationBoundaryPassed bool
}

func newFencedExecutionGuard(store Store, policy ExecutionGuard, claim Claim, kube ExecutionLease) *fencedExecutionGuard {
	return &fencedExecutionGuard{
		store:  store,
		policy: policy,
		claim:  claim,
		kube:   kube,
	}
}

func (g *fencedExecutionGuard) Check(ctx context.Context, request GuardRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	g.mu.RLock()
	leaseFailure := g.leaseFailure
	g.mu.RUnlock()
	if leaseFailure != nil {
		return fmt.Errorf("%w: %v", ErrLeaseLost, leaseFailure)
	}
	if err := g.store.CheckLease(ctx, g.claim); err != nil {
		return fmt.Errorf("%w: database fencing check: %v", ErrLeaseLost, err)
	}
	if err := g.kube.Check(ctx); err != nil {
		return fmt.Errorf("%w: kubernetes execution lease check: %v", ErrLeaseLost, err)
	}
	request.Claim = g.claim
	if err := g.policy.Check(ctx, request); err != nil {
		return fmt.Errorf("execution guard rejected %s: %w", request.Stage, err)
	}
	if shouldCheckCancellation(g.claim, request.Stage) {
		requested, err := g.store.CancellationRequested(ctx, g.claim)
		if err != nil {
			return fmt.Errorf("check operation cancellation at %s: %w", request.Stage, err)
		}
		if requested {
			return fmt.Errorf("%w at %s", ErrCancellationRequested, request.Stage)
		}
	}
	if isMutationGuardStage(request.Stage) {
		g.mu.Lock()
		g.mutationBoundaryPassed = true
		g.mu.Unlock()
	}
	return nil
}

func shouldCheckCancellation(claim Claim, stage GuardStage) bool {
	if claim.Recovery {
		// Recovery is read-only evidence gathering. Interrupting it would hide
		// whether an earlier mutation committed and could incorrectly turn an
		// uncertain operation into a harmless cancellation.
		return false
	}
	switch stage {
	case GuardStageExecutionLeaseAcquired, GuardStageBeforeExecute, GuardStageBeforeMutation,
		GuardStageBeforeCRDMutation, GuardStageBeforeCRDResourceMutation,
		GuardStageBeforeSecretMutation, GuardStageBeforeSecretResourceMutation,
		GuardStageBeforeHelmMutation, GuardStageBeforeHelmTransportMutation:
		return true
	default:
		return false
	}
}

func isMutationGuardStage(stage GuardStage) bool {
	switch stage {
	case GuardStageBeforeMutation, GuardStageBeforeCRDMutation, GuardStageBeforeCRDResourceMutation,
		GuardStageBeforeSecretMutation, GuardStageBeforeSecretResourceMutation,
		GuardStageBeforeHelmMutation, GuardStageBeforeHelmTransportMutation:
		return true
	default:
		return false
	}
}

func (g *fencedExecutionGuard) markLeaseFailure(err error) {
	if err == nil {
		return
	}
	g.mu.Lock()
	if g.leaseFailure == nil {
		g.leaseFailure = err
	}
	g.mu.Unlock()
}

func (g *fencedExecutionGuard) failure() error {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.leaseFailure
}

func (g *fencedExecutionGuard) mutationMayHaveStarted() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.mutationBoundaryPassed
}
