// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

// Package operation contains the persistent capability-v2 operation worker.
//
// It intentionally has no dependency on an HTTP handler. A process integration
// starts Worker.Run as a supervised background service and supplies concrete
// executors and a Kubernetes Lease implementation.
package operation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
)

const (
	DefaultBatchSize         = 32
	MaximumBatchSize         = 32
	DefaultLeaseTTL          = 30 * time.Second
	DefaultHeartbeatInterval = 10 * time.Second
	DefaultMaxAttempts       = uint32(3)
	DefaultBusyDelayMin      = time.Second
	DefaultBusyDelayMax      = 30 * time.Second
	DefaultPollInterval      = time.Second
	DefaultRecoveryInterval  = 10 * time.Second
	DefaultCleanupTimeout    = 5 * time.Second
)

var (
	ErrLeaseLost             = errors.New("operation lease lost")
	ErrScopeBusy             = errors.New("operation scope is busy")
	ErrCancellationRequested = errors.New("operation cancellation requested")
	ErrUnsupportedAction     = errors.New("unsupported operation action")
	ErrInvalidDisposition    = errors.New("invalid recovery disposition")
)

// Clock and TokenSource make claim timestamps and fencing identities
// deterministic in unit tests.
type Clock interface {
	Now() time.Time
}

type TokenSource interface {
	NewToken() (string, error)
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }

type uuidTokenSource struct{}

func (uuidTokenSource) NewToken() (string, error) { return uuid.NewString(), nil }

// BusyDelaySource returns a bounded delay used when another operation owns a
// scope. Scope contention is scheduling, not an execution attempt.
type BusyDelaySource interface {
	Delay(minimum, maximum time.Duration) time.Duration
}

// LeaseIdentity is the complete DB fencing identity. Every state-changing
// store call must compare all of these fields, including FencingToken.
type LeaseIdentity struct {
	OperationID    uint64
	ScopeKey       string
	WorkerID       string
	LeaseToken     string
	FencingToken   uint64
	LeaseExpiresAt time.Time
}

// Claim is an immutable snapshot handed to one worker execution. Operation is
// a value copy so heartbeats cannot race with executor reads.
type Claim struct {
	Operation model.Operation
	Lease     LeaseIdentity
	Recovery  bool
}

type ClaimRequest struct {
	WorkerID string
	// ClusterID scopes an isolated Worker to the single cluster authorized by
	// its signed target seal. A nil value is reserved for production workers,
	// whose per-operation allowlist is enforced by the execution guard.
	ClusterID          *uint64
	Limit              int
	Now                time.Time
	LeaseTTL           time.Duration
	DefaultMaxAttempts uint32
	NewLeaseToken      func() (string, error)
	BusyDelay          func() time.Duration
}

type isolatedKindSealReplayClaim struct {
	SealID             string
	SealDigest         string
	WorkerID           string
	ClusterID          uint64
	ClusterUID         string
	CredentialIdentity string
	CredentialVersion  string
	CredentialSHA256   string
	KubeconfigSHA256   string
	ClaimedAt          time.Time
	ExpiresAt          time.Time
}

// RenewRequest carries the next expiry chosen by the worker. GormStore still
// checks current expiry against database NOW(3), so an already-expired owner
// cannot resurrect itself using a future application timestamp.
type RenewRequest struct {
	Claim Claim
	TTL   time.Duration
}

// DBTX lets target finalizers participate in the worker's terminal transaction.
// Finalizer implementations must only perform DB persistence through this
// handle; they must never commit, roll back, or make a network call.
type DBTX interface {
	GormDB() *gorm.DB
}

type AtomicFinalizer func(ctx context.Context, tx DBTX, operation model.Operation) error

type ExecutionResult struct {
	// SummaryJSONRedacted is safe for operation events. Invalid JSON is replaced
	// by an empty object by the store.
	SummaryJSONRedacted string
	// Value is process-local executor data consumed only by its DB finalizer.
	// The generic store never serializes it.
	Value any
}

// SanitizedFailure is the only error material allowed into operations, events,
// holds, and the audit outbox. Cause is process-local and is never persisted.
type SanitizedFailure struct {
	Code                string
	Message             string
	DetailsJSONRedacted string
	Retryable           bool
	OutcomeUncertain    bool
	Cause               error
}

func (f SanitizedFailure) Error() string {
	if f.Code == "" {
		return "operation failed"
	}
	if f.Message == "" {
		return f.Code
	}
	return fmt.Sprintf("%s: %s", f.Code, f.Message)
}

func (f SanitizedFailure) Unwrap() error { return f.Cause }

// ExecutionError lets an executor explicitly classify a safe, determinate
// failure. Unclassified executor errors are treated as outcome-uncertain.
type ExecutionError struct {
	Failure SanitizedFailure
}

func (e *ExecutionError) Error() string {
	if e == nil {
		return "operation failed"
	}
	return e.Failure.Error()
}

func (e *ExecutionError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Failure.Cause
}

type RecoveryDisposition string

const (
	RecoverySucceeded        RecoveryDisposition = "Succeeded"
	RecoveryRetry            RecoveryDisposition = "Retry"
	RecoveryFailed           RecoveryDisposition = "Failed"
	RecoveryRequiresOperator RecoveryDisposition = "RecoveryRequired"
	RecoveryWait             RecoveryDisposition = "Wait"
)

type RecoveryDecision struct {
	Disposition RecoveryDisposition
	Result      ExecutionResult
	Failure     SanitizedFailure
	RetryAfter  time.Duration
}

type GuardStage string

const (
	GuardStageClaimed                      GuardStage = "claimed"
	GuardStageExecutionLeaseAcquired       GuardStage = "execution-lease-acquired"
	GuardStageBeforeExecute                GuardStage = "before-execute"
	GuardStageBeforeRecover                GuardStage = "before-recover"
	GuardStageBeforeMutation               GuardStage = "before-mutation"
	GuardStageBeforeCRDMutation            GuardStage = "before-crd-mutation"
	GuardStageBeforeCRDResourceMutation    GuardStage = "before-crd-resource-mutation"
	GuardStageBeforeSecretMutation         GuardStage = "before-secret-mutation"
	GuardStageBeforeSecretResourceMutation GuardStage = "before-secret-resource-mutation"
	GuardStageBeforeHelmMutation           GuardStage = "before-helm-mutation"
	GuardStageBeforeHelmTransportMutation  GuardStage = "before-helm-transport-mutation"
	GuardStageBeforeFinalizeSuccess        GuardStage = "before-finalize-success"
	GuardStageBeforeFinalizeFailure        GuardStage = "before-finalize-failure"
)

type GuardRequest struct {
	Claim Claim
	Stage GuardStage
}

// ExecutionGuard must fail closed. Executors call it immediately before every
// logical mutation phase or resource batch using GuardStageBeforeMutation.
// The worker also invokes it at each lifecycle boundary.
type ExecutionGuard interface {
	Check(ctx context.Context, request GuardRequest) error
}

type GuardFunc func(ctx context.Context, request GuardRequest) error

func (f GuardFunc) Check(ctx context.Context, request GuardRequest) error {
	if f == nil {
		return errors.New("operation execution guard is not configured")
	}
	return f(ctx, request)
}

// OperationExecutor owns action-specific external execution and target-row
// finalization. FinalizeSuccess/Failure may update DB state only; network calls
// belong in Execute/Recover and must never run inside the terminal transaction.
type OperationExecutor interface {
	Execute(ctx context.Context, guard ExecutionGuard, operation model.Operation) (ExecutionResult, error)
	Recover(ctx context.Context, guard ExecutionGuard, operation model.Operation) (RecoveryDecision, error)
	FinalizeSuccess(ctx context.Context, tx DBTX, operation model.Operation, result ExecutionResult) error
	FinalizeFailure(ctx context.Context, tx DBTX, operation model.Operation, failure SanitizedFailure) error
}

// IsolatedKindTargetBoundExecutor is required for every executor registered in
// an isolated Worker. Its concrete lifecycle implementation must prove that
// the same Gate is installed at the actual Kubernetes mutation transport.
type IsolatedKindTargetBoundExecutor interface {
	OperationExecutor
	VerifyIsolatedKindTargetBinding(*IsolatedKindTargetGate) error
}

type ExecutionLeaseRequest struct {
	OperationUID string
	OperationID  uint64
	ClusterID    *uint64
	ScopeKey     string
	WorkerID     string
	LeaseToken   string
	FencingToken uint64
	TTL          time.Duration
}

// ExecutionLease represents the target-cluster Kubernetes coordination Lease.
// Check and Renew must verify holder identity and fencing annotations.
type ExecutionLease interface {
	Check(ctx context.Context) error
	Renew(ctx context.Context, ttl time.Duration) error
	Release(ctx context.Context) error
}

type ExecutionLeaseManager interface {
	Acquire(ctx context.Context, request ExecutionLeaseRequest) (ExecutionLease, error)
}

type IsolatedKindTargetBoundLeaseManager interface {
	ExecutionLeaseManager
	VerifyIsolatedKindTargetBinding(*IsolatedKindTargetGate) error
}

type TerminalState struct {
	Status       model.OperationStatus
	Phase        string
	EventCode    string
	EventMessage string
	Result       ExecutionResult
	Failure      SanitizedFailure
	RecoveryHold bool
}

type RequeueState struct {
	NotBefore    time.Time
	Phase        string
	EventCode    string
	EventMessage string
	Failure      SanitizedFailure
}

// Store is the persistent coordination boundary. Its GORM implementation uses
// MySQL row locks, SKIP LOCKED, lease CAS, and atomic terminal transactions.
type Store interface {
	ClaimPending(ctx context.Context, request ClaimRequest) ([]Claim, error)
	ClaimExpired(ctx context.Context, request ClaimRequest) ([]Claim, error)
	Renew(ctx context.Context, request RenewRequest) error
	CheckLease(ctx context.Context, claim Claim) error
	// CancellationRequested is a lease-fenced read. A false result only means
	// "not requested" when the complete DB fencing identity is still current;
	// stale workers receive ErrLeaseLost instead.
	CancellationRequested(ctx context.Context, claim Claim) (bool, error)
	Finalize(ctx context.Context, claim Claim, state TerminalState, finalizer AtomicFinalizer) error
	Requeue(ctx context.Context, claim Claim, state RequeueState) error
	ReleaseForRecovery(ctx context.Context, claim Claim, retryAt time.Time, code, message string) error
	// These private methods make the process/Pod replay ledger part of the same
	// trusted MySQL coordination boundary as operation claims. External packages
	// cannot substitute a process-local always-allow implementation.
	claimIsolatedKindSeal(ctx context.Context, claim isolatedKindSealReplayClaim) error
	verifyIsolatedKindSealClaim(ctx context.Context, claim isolatedKindSealReplayClaim) error
}

func classifyError(err error, defaultCode, defaultMessage string, uncertain bool) SanitizedFailure {
	if err == nil {
		return SanitizedFailure{}
	}
	var executionError *ExecutionError
	if errors.As(err, &executionError) {
		failure := executionError.Failure
		failure.Cause = err
		return normalizeFailure(failure, defaultCode, defaultMessage)
	}
	return normalizeFailure(SanitizedFailure{
		Code:             defaultCode,
		Message:          defaultMessage,
		OutcomeUncertain: uncertain,
		Cause:            err,
	}, defaultCode, defaultMessage)
}

func normalizeFailure(failure SanitizedFailure, defaultCode, defaultMessage string) SanitizedFailure {
	if failure.Code == "" {
		failure.Code = defaultCode
	}
	if failure.Message == "" {
		failure.Message = defaultMessage
	}
	return failure
}
