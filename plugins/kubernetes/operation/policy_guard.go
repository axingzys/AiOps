// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

var ErrUnverifiedExecutionGuard = errors.New("operation execution guard is not a sealed verified guard")

// OperationInvariant is a read-only, fail-closed revalidation performed from
// durable operation state. Implementations must not rely on authorization or
// discovery results cached by the original HTTP request.
type OperationInvariant interface {
	CheckOperation(ctx context.Context, request GuardRequest) error
}

type OperationInvariantFunc func(context.Context, GuardRequest) error

func (check OperationInvariantFunc) CheckOperation(ctx context.Context, request GuardRequest) error {
	if check == nil {
		return errors.New("operation invariant is not configured")
	}
	return check(ctx, request)
}

// VerifiedExecutionGuard is the P4 execution guard. Every field is mandatory,
// including at recovery time, so revoking a gate, credential, artifact or
// authorization immediately fences a pending mutation.
type VerifiedExecutionGuard struct {
	Gate            OperationInvariant
	ActorPermission OperationInvariant
	ExecutorSAR     OperationInvariant
	ArtifactDigest  OperationInvariant
	SecretRefs      OperationInvariant
	RenderAndMAC    OperationInvariant
	Ownership       OperationInvariant
	Baseline        OperationInvariant
	Risk            OperationInvariant
	Generation      OperationInvariant
	Revision        OperationInvariant
}

func (guard VerifiedExecutionGuard) Validate() error {
	checks := guard.namedChecks()
	for _, check := range checks {
		if nilOperationInvariant(check.invariant) {
			return fmt.Errorf("operation execution guard is missing %s verification", check.name)
		}
	}
	return nil
}

func (guard VerifiedExecutionGuard) Check(ctx context.Context, request GuardRequest) error {
	if ctx == nil {
		return errors.New("operation execution guard context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := guard.Validate(); err != nil {
		return err
	}
	if request.Claim.Operation.ID == 0 || strings.TrimSpace(request.Claim.Operation.UID) == "" || strings.TrimSpace(request.Claim.Operation.ScopeKey) == "" {
		return errors.New("operation execution guard received an incomplete durable operation")
	}
	if request.Stage == "" {
		return errors.New("operation execution guard stage is required")
	}
	for _, check := range guard.namedChecks() {
		if err := check.invariant.CheckOperation(ctx, request); err != nil {
			return fmt.Errorf("%s verification failed at %s: %w", check.name, request.Stage, err)
		}
	}
	return nil
}

type namedOperationInvariant struct {
	name      string
	invariant OperationInvariant
}

func (guard VerifiedExecutionGuard) namedChecks() []namedOperationInvariant {
	return []namedOperationInvariant{
		{name: "managed-write gate", invariant: guard.Gate},
		{name: "actor permission", invariant: guard.ActorPermission},
		{name: "executor SAR", invariant: guard.ExecutorSAR},
		{name: "artifact digest", invariant: guard.ArtifactDigest},
		{name: "SecretRef versions", invariant: guard.SecretRefs},
		{name: "deterministic render and HMAC", invariant: guard.RenderAndMAC},
		{name: "resource ownership", invariant: guard.Ownership},
		{name: "resource baseline", invariant: guard.Baseline},
		{name: "risk approval", invariant: guard.Risk},
		{name: "target generation", invariant: guard.Generation},
		{name: "revision", invariant: guard.Revision},
	}
}

// sealedVerifiedExecutionGuard is the only base guard accepted by a Worker.
// Its concrete type is private, so callers cannot replace the eleven mandatory
// invariant checks with a custom allow-all ExecutionGuard implementation. No
// production factory exists until every invariant has a trusted concrete
// provider; isolated lifecycle tests construct it from test-only helpers.
type sealedVerifiedExecutionGuard struct {
	guard VerifiedExecutionGuard
}

// isolatedVerifiedExecutionGuard can only be constructed after a concrete,
// signed kind target has passed live validation. The target pointer is retained
// so NewWorker can reject a guard prepared for a different disposable cluster.
type isolatedVerifiedExecutionGuard struct {
	base   sealedVerifiedExecutionGuard
	target *IsolatedKindTargetGate
}

func (guard isolatedVerifiedExecutionGuard) Check(ctx context.Context, request GuardRequest) error {
	if guard.target == nil {
		return ErrIsolatedKindTargetNotTrusted
	}
	if err := guard.target.Revalidate(ctx); err != nil {
		return err
	}
	return guard.base.Check(ctx, request)
}

// NewIsolatedVerifiedExecutionGuard is the formal non-test sealing boundary
// for an isolated Worker. It deliberately has no production counterpart: a
// caller must first present a signed, live kind target, and NewWorker will bind
// the returned opaque guard to that same target before consuming the seal.
func NewIsolatedVerifiedExecutionGuard(
	ctx context.Context,
	target *IsolatedKindTargetGate,
	guard VerifiedExecutionGuard,
) (ExecutionGuard, error) {
	if ctx == nil || target == nil {
		return nil, ErrIsolatedKindTargetNotTrusted
	}
	if err := target.Revalidate(ctx); err != nil {
		return nil, err
	}
	if err := guard.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnverifiedExecutionGuard, err)
	}
	return isolatedVerifiedExecutionGuard{
		base: sealedVerifiedExecutionGuard{guard: guard}, target: target,
	}, nil
}

func (guard sealedVerifiedExecutionGuard) Check(ctx context.Context, request GuardRequest) error {
	if err := guard.guard.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrUnverifiedExecutionGuard, err)
	}
	return guard.guard.Check(ctx, request)
}

func requireSealedVerifiedExecutionGuard(guard ExecutionGuard) (sealedVerifiedExecutionGuard, error) {
	sealed, ok := guard.(sealedVerifiedExecutionGuard)
	if !ok {
		return sealedVerifiedExecutionGuard{}, ErrUnverifiedExecutionGuard
	}
	if err := sealed.guard.Validate(); err != nil {
		return sealedVerifiedExecutionGuard{}, fmt.Errorf("%w: %v", ErrUnverifiedExecutionGuard, err)
	}
	return sealed, nil
}

func requireIsolatedVerifiedExecutionGuard(
	guard ExecutionGuard,
	target *IsolatedKindTargetGate,
) (sealedVerifiedExecutionGuard, error) {
	if isolated, ok := guard.(isolatedVerifiedExecutionGuard); ok {
		if isolated.target == nil || isolated.target != target {
			return sealedVerifiedExecutionGuard{}, ErrIsolatedKindTargetNotTrusted
		}
		if err := isolated.base.guard.Validate(); err != nil {
			return sealedVerifiedExecutionGuard{}, fmt.Errorf("%w: %v", ErrUnverifiedExecutionGuard, err)
		}
		return isolated.base, nil
	}
	// Package-local tests retain a test-only constructor for the private base
	// seal. External runtime code cannot name or instantiate this type.
	return requireSealedVerifiedExecutionGuard(guard)
}

func nilOperationInvariant(invariant OperationInvariant) bool {
	if invariant == nil {
		return true
	}
	value := reflect.ValueOf(invariant)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}
