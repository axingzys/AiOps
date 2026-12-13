// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	cryptorand "crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

type WorkerConfig struct {
	Environment        string
	WorkerID           string
	IsolatedKindTarget *IsolatedKindTargetGate
	BatchSize          int
	LeaseTTL           time.Duration
	HeartbeatInterval  time.Duration
	MaxAttempts        uint32
	BusyDelayMin       time.Duration
	BusyDelayMax       time.Duration
	PollInterval       time.Duration
	RecoveryInterval   time.Duration
	CleanupTimeout     time.Duration
	Clock              Clock
	Tokens             TokenSource
	BusyDelay          BusyDelaySource
	Logger             *slog.Logger
	productionReady    bool
}

const (
	WorkerEnvironmentIsolated   = "isolated"
	WorkerEnvironmentProduction = "production"
)

type Worker struct {
	config         WorkerConfig
	store          Store
	registry       *ExecutorRegistry
	leases         ExecutionLeaseManager
	guard          ExecutionGuard
	isolatedTarget *IsolatedKindTargetGate
}

func NewWorker(
	config WorkerConfig,
	store Store,
	registry *ExecutorRegistry,
	leases ExecutionLeaseManager,
	guard ExecutionGuard,
) (*Worker, error) {
	config.Environment = strings.ToLower(strings.TrimSpace(config.Environment))
	if config.Environment != WorkerEnvironmentIsolated && config.Environment != WorkerEnvironmentProduction {
		return nil, errors.New("operation worker: environment must explicitly be isolated or production")
	}
	if config.Environment == WorkerEnvironmentProduction && !config.productionReady {
		return nil, errors.New("operation worker: production requires the readiness constructor")
	}
	if config.Environment == WorkerEnvironmentProduction && config.IsolatedKindTarget != nil {
		return nil, errors.New("operation worker: production cannot use an isolated kind target seal")
	}
	if config.Environment == WorkerEnvironmentIsolated && config.IsolatedKindTarget == nil {
		return nil, errors.New("operation worker: isolated kind target seal is required")
	}
	if store == nil {
		return nil, errors.New("operation worker: store is required")
	}
	if registry == nil {
		return nil, errors.New("operation worker: executor registry is required")
	}
	if leases == nil {
		return nil, errors.New("operation worker: kubernetes execution lease manager is required")
	}
	if guard == nil {
		return nil, errors.New("operation worker: execution guard is required")
	}
	var sealedBase sealedVerifiedExecutionGuard
	if config.Environment == WorkerEnvironmentIsolated {
		var err error
		sealedBase, err = requireIsolatedVerifiedExecutionGuard(guard, config.IsolatedKindTarget)
		if err != nil {
			return nil, err
		}
	} else {
		productionGuard, ok := guard.(productionReadinessExecutionGuard)
		if !ok || productionGuard.readiness == nil {
			return nil, ErrUnverifiedExecutionGuard
		}
		var err error
		sealedBase, err = requireSealedVerifiedExecutionGuard(productionGuard.base)
		if err != nil {
			return nil, err
		}
		productionGuard.base = sealedBase
		guard = productionGuard
	}
	config.WorkerID = strings.TrimSpace(config.WorkerID)
	if config.WorkerID == "" {
		return nil, errors.New("operation worker: worker id is required")
	}
	applyWorkerDefaults(&config)
	if config.HeartbeatInterval >= config.LeaseTTL {
		return nil, errors.New("operation worker: heartbeat interval must be shorter than lease ttl")
	}
	if config.BusyDelayMax < config.BusyDelayMin {
		return nil, errors.New("operation worker: busy delay maximum must not be less than minimum")
	}
	isolatedTarget := config.IsolatedKindTarget
	if config.Environment == WorkerEnvironmentIsolated {
		if err := registry.verifyIsolatedKindTargetBinding(isolatedTarget); err != nil {
			return nil, fmt.Errorf("operation worker: executor target binding: %w", err)
		}
		boundLeases, ok := leases.(IsolatedKindTargetBoundLeaseManager)
		if !ok || boundLeases.VerifyIsolatedKindTargetBinding(isolatedTarget) != nil {
			return nil, fmt.Errorf("operation worker: lease target binding: %w", ErrIsolatedKindTargetNotTrusted)
		}
		validationCtx, cancel := context.WithTimeout(context.Background(), defaultIsolatedTargetProbeTimeout)
		defer cancel()
		if err := isolatedTarget.claim(validationCtx, store, config.WorkerID); err != nil {
			return nil, fmt.Errorf("operation worker: claim isolated kind target seal: %w", err)
		}
		guard = isolatedKindTargetExecutionGuard{base: sealedBase, target: isolatedTarget}
	}
	return &Worker{
		config:         config,
		store:          store,
		registry:       registry,
		leases:         leases,
		guard:          guard,
		isolatedTarget: isolatedTarget,
	}, nil
}

// NewProductionWorker is the only constructor that can set the private
// productionReady bit. It wraps the supplied execution guard so readiness is
// revalidated at worker boundaries and before every executor mutation batch.
func NewProductionWorker(
	ctx context.Context,
	config WorkerConfig,
	store Store,
	registry *ExecutorRegistry,
	leases ExecutionLeaseManager,
	guard ExecutionGuard,
	readiness *capability.ProductionReadinessGate,
) (*Worker, error) {
	// Production writes remain deliberately unavailable. This repository has no
	// independently rooted attestor that can bind the selected registry executor
	// to the live cluster UID/API origin/CA/credential at construction and every
	// mutation transport boundary. It also has no DB-external monotonic/KMS
	// receipt that survives an application-database rollback, and the current
	// application DB identity cannot prove SELECT-only access to the evidence
	// ledger. Caller-supplied digests or a signed row must not weaken this block.
	return nil, fmt.Errorf("operation worker: %w", capability.ErrProductionRuntimeAttestationUnavailable)
}

type productionReadinessExecutionGuard struct {
	base      ExecutionGuard
	readiness *capability.ProductionReadinessGate
}

type isolatedKindTargetExecutionGuard struct {
	base   ExecutionGuard
	target *IsolatedKindTargetGate
}

func (guard isolatedKindTargetExecutionGuard) Check(ctx context.Context, request GuardRequest) error {
	if guard.base == nil || guard.target == nil {
		return ErrIsolatedKindTargetNotTrusted
	}
	if err := guard.target.Revalidate(ctx); err != nil {
		return fmt.Errorf("isolated kind target revalidation failed: %w", err)
	}
	if err := guard.target.validateClaim(request.Claim); err != nil {
		return err
	}
	return guard.base.Check(ctx, request)
}

func (guard productionReadinessExecutionGuard) Check(ctx context.Context, request GuardRequest) error {
	if guard.base == nil || guard.readiness == nil {
		return errors.New("production execution guard is incomplete")
	}
	if err := guard.readiness.Revalidate(ctx); err != nil {
		return fmt.Errorf("production readiness revalidation failed: %w", err)
	}
	return guard.base.Check(ctx, request)
}

func applyWorkerDefaults(config *WorkerConfig) {
	if config.BatchSize <= 0 {
		config.BatchSize = DefaultBatchSize
	}
	if config.BatchSize > MaximumBatchSize {
		config.BatchSize = MaximumBatchSize
	}
	if config.LeaseTTL <= 0 {
		config.LeaseTTL = DefaultLeaseTTL
	}
	if config.HeartbeatInterval <= 0 {
		config.HeartbeatInterval = DefaultHeartbeatInterval
	}
	if config.MaxAttempts == 0 {
		config.MaxAttempts = DefaultMaxAttempts
	}
	if config.BusyDelayMin <= 0 {
		config.BusyDelayMin = DefaultBusyDelayMin
	}
	if config.BusyDelayMax <= 0 {
		config.BusyDelayMax = DefaultBusyDelayMax
	}
	if config.PollInterval <= 0 {
		config.PollInterval = DefaultPollInterval
	}
	if config.RecoveryInterval <= 0 {
		config.RecoveryInterval = DefaultRecoveryInterval
	}
	if config.CleanupTimeout <= 0 {
		config.CleanupTimeout = DefaultCleanupTimeout
	}
	if config.Clock == nil {
		config.Clock = systemClock{}
	}
	if config.Tokens == nil {
		config.Tokens = uuidTokenSource{}
	}
	if config.BusyDelay == nil {
		config.BusyDelay = cryptoBusyDelay{}
	}
	if config.Logger == nil {
		config.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
}

// Run is the independently supervised service loop. It first recovers expired
// Running operations, then starts normal claims. No HTTP request should invoke
// this method or own its goroutines.
func (w *Worker) Run(ctx context.Context) error {
	if ctx == nil {
		return errors.New("operation worker: run context is required")
	}
	if err := w.revalidateTarget(ctx); err != nil {
		return err
	}
	if err := w.RecoverCycle(ctx); err != nil && ctx.Err() == nil {
		if errors.Is(err, ErrIsolatedKindTargetNotTrusted) {
			return err
		}
		w.config.Logger.ErrorContext(ctx, "initial operation recovery cycle failed", "error", err)
	}
	if err := w.PendingCycle(ctx); err != nil && ctx.Err() == nil {
		if errors.Is(err, ErrIsolatedKindTargetNotTrusted) {
			return err
		}
		w.config.Logger.ErrorContext(ctx, "initial operation claim cycle failed", "error", err)
	}

	pollTicker := time.NewTicker(w.config.PollInterval)
	recoveryTicker := time.NewTicker(w.config.RecoveryInterval)
	defer pollTicker.Stop()
	defer recoveryTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-pollTicker.C:
			if err := revalidateWorkerTickerBoundary(ctx, w.revalidateTarget); err != nil {
				return err
			}
			if err := w.PendingCycle(ctx); err != nil && ctx.Err() == nil {
				w.config.Logger.ErrorContext(ctx, "operation claim cycle failed", "error", err)
			}
		case <-recoveryTicker.C:
			if err := revalidateWorkerTickerBoundary(ctx, w.revalidateTarget); err != nil {
				return err
			}
			if err := w.RecoverCycle(ctx); err != nil && ctx.Err() == nil {
				w.config.Logger.ErrorContext(ctx, "operation recovery cycle failed", "error", err)
			}
		}
	}
}

// revalidateWorkerTickerBoundary gives shutdown priority when a ticker and
// cancellation become ready together. A target probe may report a transport
// or trust error because its context was cancelled; that must not turn a clean
// supervised shutdown into a false target-attestation failure.
func revalidateWorkerTickerBoundary(ctx context.Context, revalidate func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := revalidate(ctx)
	if contextErr := ctx.Err(); contextErr != nil {
		return contextErr
	}
	return err
}

func (w *Worker) PendingCycle(ctx context.Context) error {
	if err := w.revalidateTarget(ctx); err != nil {
		return err
	}
	claims, err := w.store.ClaimPending(ctx, w.claimRequest())
	if err != nil {
		return fmt.Errorf("claim pending operations: %w", err)
	}
	return w.runClaims(ctx, claims)
}

func (w *Worker) RecoverCycle(ctx context.Context) error {
	if err := w.revalidateTarget(ctx); err != nil {
		return err
	}
	claims, err := w.store.ClaimExpired(ctx, w.claimRequest())
	if err != nil {
		return fmt.Errorf("claim expired operations: %w", err)
	}
	return w.runClaims(ctx, claims)
}

func (w *Worker) claimRequest() ClaimRequest {
	now := w.config.Clock.Now().UTC()
	var clusterID *uint64
	if sealedClusterID, ok := w.isolatedTarget.clusterID(); ok {
		clusterID = &sealedClusterID
	}
	return ClaimRequest{
		WorkerID:           w.config.WorkerID,
		ClusterID:          clusterID,
		Limit:              w.config.BatchSize,
		Now:                now,
		LeaseTTL:           w.config.LeaseTTL,
		DefaultMaxAttempts: w.config.MaxAttempts,
		NewLeaseToken:      w.config.Tokens.NewToken,
		BusyDelay: func() time.Duration {
			return boundedDelay(w.config.BusyDelay.Delay(w.config.BusyDelayMin, w.config.BusyDelayMax), w.config.BusyDelayMin, w.config.BusyDelayMax)
		},
	}
}

func (w *Worker) runClaims(ctx context.Context, claims []Claim) error {
	if len(claims) == 0 {
		return nil
	}
	if len(claims) > MaximumBatchSize {
		claims = claims[:MaximumBatchSize]
	}

	var wait sync.WaitGroup
	errorsByClaim := make(chan error, len(claims))
	for _, claimed := range claims {
		claim := claimed
		wait.Add(1)
		go func() {
			defer wait.Done()
			if err := w.runClaim(ctx, claim); err != nil {
				errorsByClaim <- fmt.Errorf("operation %d: %w", claim.Operation.ID, err)
			}
		}()
	}
	wait.Wait()
	close(errorsByClaim)

	var joined []error
	for err := range errorsByClaim {
		joined = append(joined, err)
	}
	return errors.Join(joined...)
}

func (w *Worker) runClaim(ctx context.Context, claim Claim) error {
	executor, resolveErr := w.registry.Resolve(claim.Operation.Action)
	if !claim.Recovery {
		// ClaimPending read this marker while holding the Operation row lock and
		// established the fencing lease in the same transaction. Trust that
		// immutable snapshot so a cancellation never depends on another read.
		if claim.Operation.CancelRequestedAt != nil {
			return w.persistCancelled(ctx, claim, executor)
		}
		requested, err := w.store.CancellationRequested(ctx, claim)
		if err != nil {
			failure := SanitizedFailure{
				Code:      "CANCELLATION_CHECK_FAILED",
				Message:   "The cancellation state could not be verified before execution.",
				Retryable: true,
				Cause:     err,
			}
			return w.retryOrFail(ctx, claim, executor, failure, nil)
		}
		if requested {
			return w.persistCancelled(ctx, claim, executor)
		}
	}
	if resolveErr != nil {
		failure := SanitizedFailure{
			Code:             "UNSUPPORTED_OPERATION_ACTION",
			Message:          "The requested operation action is not supported by this worker.",
			OutcomeUncertain: claim.Recovery,
			Cause:            resolveErr,
		}
		return w.persistFailure(ctx, claim, nil, failure)
	}

	if err := w.guard.Check(ctx, GuardRequest{Claim: claim, Stage: GuardStageClaimed}); err != nil {
		if !claim.Recovery {
			if requested, checkErr := w.store.CancellationRequested(ctx, claim); checkErr == nil && requested {
				return w.persistCancelled(ctx, claim, executor)
			}
		}
		failure := classifyError(err, "EXECUTION_GUARD_REJECTED", "Execution authorization or invariants were rejected.", claim.Recovery)
		return w.persistFailure(ctx, claim, executor, failure)
	}

	kubeLease, err := w.leases.Acquire(ctx, ExecutionLeaseRequest{
		OperationUID: claim.Operation.UID,
		OperationID:  claim.Operation.ID,
		ClusterID:    claim.Operation.ClusterID,
		ScopeKey:     claim.Operation.ScopeKey,
		WorkerID:     claim.Lease.WorkerID,
		LeaseToken:   claim.Lease.LeaseToken,
		FencingToken: claim.Lease.FencingToken,
		TTL:          w.config.LeaseTTL,
	})
	if err != nil || kubeLease == nil {
		if err == nil {
			err = errors.New("lease manager returned a nil execution lease")
		}
		return w.handleLeaseAcquireFailure(ctx, claim, executor, err)
	}
	defer w.releaseExecutionLease(kubeLease)

	fencedGuard := newFencedExecutionGuard(w.store, w.guard, claim, kubeLease)
	if err := fencedGuard.Check(ctx, GuardRequest{Stage: GuardStageExecutionLeaseAcquired}); err != nil {
		if errors.Is(err, ErrCancellationRequested) {
			return w.persistCancelled(ctx, claim, executor)
		}
		failure := classifyError(err, "EXECUTION_LEASE_CHECK_FAILED", "The execution lease could not be verified.", false)
		failure.Retryable = true
		return w.retryOrFail(ctx, claim, executor, failure, nil)
	}

	if claim.Recovery {
		return w.recoverClaim(ctx, claim, executor, kubeLease, fencedGuard)
	}
	return w.executeClaim(ctx, claim, executor, kubeLease, fencedGuard)
}

func (w *Worker) executeClaim(
	ctx context.Context,
	claim Claim,
	executor OperationExecutor,
	kubeLease ExecutionLease,
	guard *fencedExecutionGuard,
) error {
	driverCtx, cancelDriver := context.WithCancel(ctx)
	stopHeartbeat := w.startHeartbeat(driverCtx, cancelDriver, claim, kubeLease, guard)

	if err := guard.Check(driverCtx, GuardRequest{Stage: GuardStageBeforeExecute}); err != nil {
		cancelDriver()
		heartbeatFailure := stopHeartbeat()
		if heartbeatFailure != nil {
			if errors.Is(heartbeatFailure, ErrCancellationRequested) && !guard.mutationMayHaveStarted() {
				return w.persistCancelled(ctx, claim, executor)
			}
			return w.persistUncertain(ctx, claim, executor, heartbeatFailure)
		}
		if errors.Is(err, ErrCancellationRequested) {
			return w.persistCancelled(ctx, claim, executor)
		}
		failure := classifyError(err, "EXECUTION_GUARD_REJECTED", "Execution authorization or invariants were rejected.", false)
		return w.retryOrFail(ctx, claim, executor, failure, nil)
	}

	result, executeErr := executor.Execute(driverCtx, guard, claim.Operation)
	cancelDriver()
	heartbeatFailure := stopHeartbeat()
	if heartbeatFailure != nil {
		if errors.Is(heartbeatFailure, ErrCancellationRequested) && !guard.mutationMayHaveStarted() {
			return w.persistCancelled(ctx, claim, executor)
		}
		return w.persistUncertain(ctx, claim, executor, heartbeatFailure)
	}
	if ctx.Err() != nil {
		return w.releaseForRecovery(claim, w.config.Clock.Now(), "WORKER_SHUTDOWN", "Worker stopped before the outcome was committed.")
	}
	if executeErr != nil {
		if errors.Is(executeErr, ErrCancellationRequested) {
			if !guard.mutationMayHaveStarted() {
				return w.persistCancelled(ctx, claim, executor)
			}
			return w.persistUncertain(ctx, claim, executor, executeErr)
		}
		failure := classifyError(executeErr, "EXECUTION_OUTCOME_UNKNOWN", "The executor returned an unclassified result; operator recovery is required.", true)
		return w.retryOrFail(ctx, claim, executor, failure, guard)
	}
	if err := guard.Check(ctx, GuardRequest{Stage: GuardStageBeforeFinalizeSuccess}); err != nil {
		return w.persistUncertain(ctx, claim, executor, err)
	}

	return w.store.Finalize(ctx, claim, TerminalState{
		Status:       model.OperationStatusSucceeded,
		Phase:        "Completed",
		EventCode:    "OPERATION_SUCCEEDED",
		EventMessage: "Operation completed successfully.",
		Result:       result,
	}, func(finalizeCtx context.Context, tx DBTX, operation model.Operation) error {
		return executor.FinalizeSuccess(finalizeCtx, tx, operation, result)
	})
}

func (w *Worker) recoverClaim(
	ctx context.Context,
	claim Claim,
	executor OperationExecutor,
	kubeLease ExecutionLease,
	guard *fencedExecutionGuard,
) error {
	driverCtx, cancelDriver := context.WithCancel(ctx)
	stopHeartbeat := w.startHeartbeat(driverCtx, cancelDriver, claim, kubeLease, guard)

	if err := guard.Check(driverCtx, GuardRequest{Stage: GuardStageBeforeRecover}); err != nil {
		cancelDriver()
		heartbeatFailure := stopHeartbeat()
		if heartbeatFailure != nil {
			return w.persistUncertain(ctx, claim, executor, heartbeatFailure)
		}
		return w.persistUncertain(ctx, claim, executor, err)
	}

	decision, recoverErr := executor.Recover(driverCtx, guard, claim.Operation)
	cancelDriver()
	heartbeatFailure := stopHeartbeat()
	if heartbeatFailure != nil {
		return w.persistUncertain(ctx, claim, executor, heartbeatFailure)
	}
	if ctx.Err() != nil {
		return w.releaseForRecovery(claim, w.config.Clock.Now(), "WORKER_SHUTDOWN", "Worker stopped before recovery was committed.")
	}
	if recoverErr != nil {
		failure := classifyError(recoverErr, "RECOVERY_REQUIRED", "The recovery result is uncertain; operator recovery is required.", true)
		return w.retryOrFail(ctx, claim, executor, failure, guard)
	}

	switch decision.Disposition {
	case RecoverySucceeded:
		if err := guard.Check(ctx, GuardRequest{Stage: GuardStageBeforeFinalizeSuccess}); err != nil {
			return w.persistUncertain(ctx, claim, executor, err)
		}
		finalizeErr := w.store.Finalize(ctx, claim, TerminalState{
			Status:       model.OperationStatusSucceeded,
			Phase:        "Recovered",
			EventCode:    "RECOVERY_CONFIRMED_SUCCESS",
			EventMessage: "Recovery confirmed the operation succeeded.",
			Result:       decision.Result,
		}, func(finalizeCtx context.Context, tx DBTX, operation model.Operation) error {
			return executor.FinalizeSuccess(finalizeCtx, tx, operation, decision.Result)
		})
		if finalizeErr != nil {
			// The target outcome is known but it could not be committed with the
			// durable pointer/Event/outbox. Do not leave a recovery-confirmed
			// operation in an endless Running loop; a fenced second transaction
			// records the uncertainty and persistent operator hold.
			return w.persistUncertain(ctx, claim, executor, finalizeErr)
		}
		return nil
	case RecoveryRetry:
		requested, err := w.store.CancellationRequested(ctx, claim)
		if err != nil {
			return w.releaseForRecovery(claim, w.config.Clock.Now().Add(w.busyDelay()), "CANCELLATION_CHECK_FAILED", "Recovery confirmed a safe retry, but cancellation state could not be verified.")
		}
		if requested {
			return w.persistCancelled(ctx, claim, executor)
		}
		failure := normalizeFailure(decision.Failure, "RECOVERY_RETRY", "Recovery confirmed the operation can be retried safely.")
		failure.OutcomeUncertain = false
		failure.Retryable = true
		return w.retryOrFail(ctx, claim, executor, failure, guard)
	case RecoveryFailed:
		failure := normalizeFailure(decision.Failure, "RECOVERY_CONFIRMED_FAILURE", "Recovery confirmed the operation failed.")
		failure.OutcomeUncertain = false
		return w.retryOrFail(ctx, claim, executor, failure, guard)
	case RecoveryRequiresOperator:
		failure := normalizeFailure(decision.Failure, "RECOVERY_REQUIRED", "The operation outcome requires operator recovery.")
		failure.OutcomeUncertain = true
		return w.retryOrFail(ctx, claim, executor, failure, guard)
	case RecoveryWait:
		delay := decision.RetryAfter
		if delay <= 0 {
			delay = w.busyDelay()
		}
		return w.releaseForRecovery(claim, w.config.Clock.Now().Add(delay), "RECOVERY_DEFERRED", "Recovery is waiting for more evidence.")
	default:
		failure := classifyError(fmt.Errorf("%w: %q", ErrInvalidDisposition, decision.Disposition), "RECOVERY_REQUIRED", "The recovery decision is invalid; operator recovery is required.", true)
		return w.retryOrFail(ctx, claim, executor, failure, guard)
	}
}

func (w *Worker) handleLeaseAcquireFailure(ctx context.Context, claim Claim, executor OperationExecutor, cause error) error {
	if claim.Recovery {
		return w.releaseForRecovery(claim, w.config.Clock.Now().Add(w.busyDelay()), "EXECUTION_LEASE_UNAVAILABLE", "Kubernetes execution lease is unavailable; recovery was deferred.")
	}
	failure := SanitizedFailure{
		Code:      "EXECUTION_LEASE_UNAVAILABLE",
		Message:   "Kubernetes execution lease is unavailable.",
		Retryable: true,
		Cause:     cause,
	}
	return w.retryOrFail(ctx, claim, executor, failure, nil)
}

func (w *Worker) retryOrFail(
	ctx context.Context,
	claim Claim,
	executor OperationExecutor,
	failure SanitizedFailure,
	guard *fencedExecutionGuard,
) error {
	failure = normalizeFailure(failure, "EXECUTION_FAILED", "Operation execution failed.")
	if guard != nil {
		if err := guard.Check(ctx, GuardRequest{Stage: GuardStageBeforeFinalizeFailure}); err != nil {
			return w.persistUncertain(ctx, claim, executor, err)
		}
	}
	if failure.OutcomeUncertain {
		return w.persistFailure(ctx, claim, executor, failure)
	}
	maximum := claim.Operation.MaxAttempts
	if maximum == 0 {
		maximum = w.config.MaxAttempts
	}
	if failure.Retryable && claim.Operation.Attempt < maximum {
		return w.store.Requeue(ctx, claim, RequeueState{
			NotBefore:    w.config.Clock.Now().Add(w.busyDelay()),
			Phase:        "WaitingRetry",
			EventCode:    failure.Code,
			EventMessage: failure.Message,
			Failure:      failure,
		})
	}
	return w.persistFailure(ctx, claim, executor, failure)
}

func (w *Worker) persistUncertain(ctx context.Context, claim Claim, executor OperationExecutor, cause error) error {
	failure := classifyError(cause, "RECOVERY_REQUIRED", "The operation outcome is uncertain; operator recovery is required.", true)
	if errors.Is(cause, ErrCancellationRequested) {
		failure.DetailsJSONRedacted = `{"trigger":"cancelRequested"}`
	}
	failure.OutcomeUncertain = true
	failure.Retryable = false
	return w.persistFailure(ctx, claim, executor, failure)
}

// persistCancelled is only called before any mutation boundary has passed, or
// after recovery has positively established that retrying would be safe. It is
// DB-only bookkeeping, so revoking a write gate cannot strand the operation in
// Running. The executor finalizer restores the target's last durable intent.
func (w *Worker) persistCancelled(ctx context.Context, claim Claim, executor OperationExecutor) error {
	// Submission of these two actions already advances an irreversible safety
	// boundary in the database: migrate fences the legacy engine, while
	// resolveRecovery reserves the active Hold and advances the Installation
	// generation. Even a cancellation observed before an external write must
	// therefore remain an explicit recovery decision rather than silently
	// leaving New ownership or a reserved Hold without a retry path.
	if exceptionalOperationRequiresHold(claim.Operation.Action) {
		return w.persistUncertain(ctx, claim, executor, ErrCancellationRequested)
	}
	failure := SanitizedFailure{
		Code:    "OPERATION_CANCELLED",
		Message: "Operation cancellation was accepted at a safe execution boundary.",
	}
	var finalizer AtomicFinalizer
	if executor != nil {
		finalizer = func(finalizeCtx context.Context, tx DBTX, operation model.Operation) error {
			return executor.FinalizeFailure(finalizeCtx, tx, operation, failure)
		}
	}
	return w.store.Finalize(ctx, claim, TerminalState{
		Status:       model.OperationStatusCancelled,
		Phase:        "Cancelled",
		EventCode:    failure.Code,
		EventMessage: failure.Message,
		Failure:      failure,
	}, finalizer)
}

func (w *Worker) persistFailure(ctx context.Context, claim Claim, executor OperationExecutor, failure SanitizedFailure) error {
	failure = normalizeFailure(failure, "EXECUTION_FAILED", "Operation execution failed.")
	// Failure bookkeeping is DB-only and must still be attempted when the policy
	// guard is revoked. The check is nevertheless mandatory; rejection upgrades
	// the result to an operator hold instead of allowing a normal failure path.
	if err := w.guard.Check(ctx, GuardRequest{Claim: claim, Stage: GuardStageBeforeFinalizeFailure}); err != nil {
		failure.OutcomeUncertain = true
		failure.Retryable = false
		failure.Cause = errors.Join(failure.Cause, err)
	}
	// A migration has already committed Legacy -> New ownership and a recovery
	// resolution has already reserved an active Hold. No deterministic worker
	// error is sufficient evidence to undo those transitions. Force both action
	// classes through Failed(RECOVERY_REQUIRED), allowing their atomic target
	// finalizers to preserve or rotate the Hold before the terminal commit.
	if exceptionalOperationRequiresHold(claim.Operation.Action) {
		failure.OutcomeUncertain = true
		failure.Retryable = false
	}
	if failure.OutcomeUncertain {
		failure.Code = "RECOVERY_REQUIRED"
		failure.Message = "The operation outcome is uncertain; operator recovery is required."
	}
	state := TerminalState{
		Status:       model.OperationStatusFailed,
		Phase:        "Failed",
		EventCode:    failure.Code,
		EventMessage: failure.Message,
		Failure:      failure,
		RecoveryHold: failure.OutcomeUncertain,
	}
	if failure.OutcomeUncertain {
		state.Phase = "RecoveryRequired"
	}

	var finalizer AtomicFinalizer
	if executor != nil {
		finalizer = func(finalizeCtx context.Context, tx DBTX, operation model.Operation) error {
			return executor.FinalizeFailure(finalizeCtx, tx, operation, failure)
		}
	}
	return w.store.Finalize(ctx, claim, state, finalizer)
}

func exceptionalOperationRequiresHold(action string) bool {
	switch capability.ActionName(action) {
	case capability.ActionInstallationMigrate, capability.ActionInstallationResolveRecovery:
		return true
	default:
		return false
	}
}

func (w *Worker) releaseForRecovery(claim Claim, retryAt time.Time, code, message string) error {
	cleanupCtx, cancel := context.WithTimeout(context.Background(), w.config.CleanupTimeout)
	defer cancel()
	return w.store.ReleaseForRecovery(cleanupCtx, claim, retryAt.UTC(), code, message)
}

func (w *Worker) startHeartbeat(
	ctx context.Context,
	cancelDriver context.CancelFunc,
	claim Claim,
	kubeLease ExecutionLease,
	guard *fencedExecutionGuard,
) func() error {
	heartbeatCtx, cancelHeartbeat := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(w.config.HeartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-heartbeatCtx.Done():
				return
			case <-ticker.C:
				if err := w.revalidateTargetForClaim(heartbeatCtx, claim); err != nil {
					if heartbeatCtx.Err() == nil {
						guard.markLeaseFailure(fmt.Errorf("isolated target heartbeat failed: %w", err))
						cancelDriver()
					}
					return
				}
				if err := w.store.Renew(heartbeatCtx, RenewRequest{
					Claim: claim,
					TTL:   w.config.LeaseTTL,
				}); err != nil {
					if heartbeatCtx.Err() == nil {
						guard.markLeaseFailure(fmt.Errorf("database lease renewal failed: %w", err))
						cancelDriver()
					}
					return
				}
				if err := kubeLease.Renew(heartbeatCtx, w.config.LeaseTTL); err != nil {
					if heartbeatCtx.Err() == nil {
						guard.markLeaseFailure(fmt.Errorf("kubernetes lease renewal failed: %w", err))
						cancelDriver()
					}
					return
				}
				if !claim.Recovery {
					requested, err := w.store.CancellationRequested(heartbeatCtx, claim)
					if err != nil {
						if heartbeatCtx.Err() == nil {
							guard.markLeaseFailure(fmt.Errorf("cancellation heartbeat check failed: %w", err))
							cancelDriver()
						}
						return
					}
					if requested {
						guard.markLeaseFailure(ErrCancellationRequested)
						cancelDriver()
						return
					}
				}
			}
		}
	}()

	var once sync.Once
	return func() error {
		once.Do(func() {
			cancelHeartbeat()
			<-done
		})
		return guard.failure()
	}
}

func (w *Worker) releaseExecutionLease(lease ExecutionLease) {
	ctx, cancel := context.WithTimeout(context.Background(), w.config.CleanupTimeout)
	defer cancel()
	if err := lease.Release(ctx); err != nil {
		w.config.Logger.Warn("failed to release kubernetes execution lease", "error", err)
	}
}

func (w *Worker) busyDelay() time.Duration {
	return boundedDelay(w.config.BusyDelay.Delay(w.config.BusyDelayMin, w.config.BusyDelayMax), w.config.BusyDelayMin, w.config.BusyDelayMax)
}

func (w *Worker) revalidateTarget(ctx context.Context) error {
	if w == nil {
		return errors.New("operation worker is nil")
	}
	if w.isolatedTarget == nil {
		return nil
	}
	if err := w.isolatedTarget.Revalidate(ctx); err != nil {
		return fmt.Errorf("operation worker isolated target: %w", err)
	}
	return nil
}

func (w *Worker) revalidateTargetForClaim(ctx context.Context, claim Claim) error {
	if err := w.revalidateTarget(ctx); err != nil {
		return err
	}
	if w.isolatedTarget != nil {
		return w.isolatedTarget.validateClaim(claim)
	}
	return nil
}

func boundedDelay(value, minimum, maximum time.Duration) time.Duration {
	if value < minimum {
		return minimum
	}
	if value > maximum {
		return maximum
	}
	return value
}

type cryptoBusyDelay struct{}

func (cryptoBusyDelay) Delay(minimum, maximum time.Duration) time.Duration {
	if maximum <= minimum {
		return minimum
	}
	span := int64(maximum - minimum)
	random, err := cryptorand.Int(cryptorand.Reader, big.NewInt(span+1))
	if err != nil {
		return minimum
	}
	return minimum + time.Duration(random.Int64())
}
