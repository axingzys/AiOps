// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	pendingCandidateSQL = `SELECT id
FROM k8s_addon_operations
WHERE status = 'Pending' AND not_before <= NOW(3)
ORDER BY created_at, id
LIMIT 1
FOR UPDATE SKIP LOCKED`
	pendingCandidateForClusterSQL = `SELECT id
FROM k8s_addon_operations
WHERE status = 'Pending' AND not_before <= NOW(3) AND cluster_id = ?
ORDER BY created_at, id
LIMIT 1
FOR UPDATE SKIP LOCKED`

	expiredCandidateSQL = `SELECT id
FROM k8s_addon_operations
WHERE status = 'Running'
  AND (lease_expires_at IS NULL OR lease_expires_at <= NOW(3))
ORDER BY COALESCE(lease_expires_at, created_at), id
LIMIT 1
FOR UPDATE SKIP LOCKED`
	expiredCandidateForClusterSQL = `SELECT id
FROM k8s_addon_operations
WHERE status = 'Running'
  AND (lease_expires_at IS NULL OR lease_expires_at <= NOW(3))
  AND cluster_id = ?
ORDER BY COALESCE(lease_expires_at, created_at), id
LIMIT 1
FOR UPDATE SKIP LOCKED`

	leaseCheckSQL = `SELECT COUNT(*)
FROM k8s_addon_operations AS operation_row
INNER JOIN k8s_addon_operation_locks AS lock_row
  ON lock_row.scope_key = operation_row.scope_key
WHERE operation_row.id = ?
  AND operation_row.status = 'Running'
  AND operation_row.lease_owner = ?
  AND operation_row.lease_token = ?
  AND operation_row.lease_expires_at > NOW(3)
  AND lock_row.operation_id = operation_row.id
  AND lock_row.lease_owner = ?
  AND lock_row.lease_token = ?
  AND lock_row.fencing_token = ?
  AND lock_row.lease_expires_at > NOW(3)`

	cancellationCheckSQL = `SELECT operation_row.cancel_requested_at IS NOT NULL AS requested
FROM k8s_addon_operations AS operation_row
INNER JOIN k8s_addon_operation_locks AS lock_row
  ON lock_row.scope_key = operation_row.scope_key
WHERE operation_row.id = ?
  AND operation_row.status = 'Running'
  AND operation_row.lease_owner = ?
  AND operation_row.lease_token = ?
  AND operation_row.lease_expires_at > NOW(3)
  AND lock_row.operation_id = operation_row.id
  AND lock_row.lease_owner = ?
  AND lock_row.lease_token = ?
  AND lock_row.fencing_token = ?
  AND lock_row.lease_expires_at > NOW(3)`
)

var errNoCandidate = errors.New("no claim candidate")

type GormStore struct {
	db *gorm.DB
}

func NewGormStore(db *gorm.DB) (*GormStore, error) {
	if db == nil {
		return nil, errors.New("operation gorm store: database is required")
	}
	if db.Config == nil || db.Dialector == nil || db.Dialector.Name() != "mysql" {
		return nil, errors.New("operation gorm store: MySQL 8 is required")
	}
	return &GormStore{db: db}, nil
}

type gormIsolatedKindSealClaim struct {
	SealID             string    `gorm:"column:seal_id;primaryKey"`
	SealDigest         string    `gorm:"column:seal_digest"`
	WorkerID           string    `gorm:"column:worker_id"`
	ClusterID          uint64    `gorm:"column:cluster_id"`
	ClusterUID         string    `gorm:"column:cluster_uid"`
	CredentialIdentity string    `gorm:"column:credential_identity"`
	CredentialVersion  string    `gorm:"column:credential_version"`
	CredentialSHA256   string    `gorm:"column:credential_sha256"`
	KubeconfigSHA256   string    `gorm:"column:kubeconfig_sha256"`
	ClaimedAt          time.Time `gorm:"column:claimed_at"`
	ExpiresAt          time.Time `gorm:"column:expires_at"`
}

func (gormIsolatedKindSealClaim) TableName() string {
	return "k8s_addon_isolated_kind_seal_claims"
}

func (s *GormStore) claimIsolatedKindSeal(ctx context.Context, claim isolatedKindSealReplayClaim) error {
	if s == nil || s.db == nil || validateIsolatedKindReplayClaim(claim, true) != nil {
		return fmt.Errorf("%w: durable replay claim is invalid", ErrIsolatedKindTargetNotTrusted)
	}
	result := s.db.WithContext(ctx).Exec(`INSERT INTO k8s_addon_isolated_kind_seal_claims
(seal_id, seal_digest, worker_id, cluster_id, cluster_uid, credential_identity, credential_version,
 credential_sha256, kubeconfig_sha256, claimed_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NOW(3), ?)`,
		claim.SealID, claim.SealDigest, claim.WorkerID, claim.ClusterID, claim.ClusterUID,
		claim.CredentialIdentity, claim.CredentialVersion, claim.CredentialSHA256, claim.KubeconfigSHA256, claim.ExpiresAt.UTC(),
	)
	if result.Error != nil || result.RowsAffected != 1 {
		return fmt.Errorf("%w: seal replay or durable ledger unavailable", ErrIsolatedKindTargetNotTrusted)
	}
	return nil
}

func (s *GormStore) verifyIsolatedKindSealClaim(ctx context.Context, claim isolatedKindSealReplayClaim) error {
	if s == nil || s.db == nil || validateIsolatedKindReplayClaim(claim, false) != nil {
		return fmt.Errorf("%w: durable replay verification is invalid", ErrIsolatedKindTargetNotTrusted)
	}
	var persisted gormIsolatedKindSealClaim
	result := s.db.WithContext(ctx).Raw(`SELECT seal_id, seal_digest, worker_id, cluster_id, cluster_uid,
credential_identity, credential_version, credential_sha256, kubeconfig_sha256, claimed_at, expires_at
FROM k8s_addon_isolated_kind_seal_claims
WHERE seal_id = ? AND expires_at > NOW(3)`, claim.SealID).Scan(&persisted)
	if result.Error != nil || result.RowsAffected != 1 || persisted.SealID != claim.SealID ||
		!equalIsolatedSealDigest(persisted.SealDigest, claim.SealDigest) || persisted.WorkerID != claim.WorkerID ||
		persisted.ClusterID != claim.ClusterID || persisted.ClusterUID != claim.ClusterUID ||
		persisted.CredentialIdentity != claim.CredentialIdentity || persisted.CredentialVersion != claim.CredentialVersion ||
		!equalIsolatedSealDigest(persisted.CredentialSHA256, claim.CredentialSHA256) ||
		!equalIsolatedSealDigest(persisted.KubeconfigSHA256, claim.KubeconfigSHA256) ||
		persisted.ClaimedAt.IsZero() || !persisted.ExpiresAt.UTC().Equal(claim.ExpiresAt.UTC()) {
		return fmt.Errorf("%w: durable replay claim is missing or changed", ErrIsolatedKindTargetNotTrusted)
	}
	return nil
}

func validateIsolatedKindReplayClaim(claim isolatedKindSealReplayClaim, requireClaimedAt bool) error {
	if !isolatedKindHexSHA256Pattern.MatchString(claim.SealID) || !isolatedKindHexSHA256Pattern.MatchString(claim.SealDigest) ||
		!isolatedKindIdentityPattern.MatchString(claim.WorkerID) || claim.ClusterID == 0 ||
		!isolatedKindIdentityPattern.MatchString(claim.ClusterUID) || !isolatedKindIdentityPattern.MatchString(claim.CredentialIdentity) ||
		!isolatedKindIdentityPattern.MatchString(claim.CredentialVersion) || !isolatedKindHexSHA256Pattern.MatchString(claim.CredentialSHA256) ||
		!isolatedKindHexSHA256Pattern.MatchString(claim.KubeconfigSHA256) || claim.ExpiresAt.IsZero() ||
		(requireClaimedAt && claim.ClaimedAt.IsZero()) {
		return ErrIsolatedKindTargetNotTrusted
	}
	return nil
}

func (s *GormStore) ClaimPending(ctx context.Context, request ClaimRequest) ([]Claim, error) {
	request, err := normalizeClaimRequest(request)
	if err != nil {
		return nil, err
	}
	claims := make([]Claim, 0, request.Limit)
	for inspected := 0; inspected < request.Limit; inspected++ {
		claim, candidateFound, err := s.claimPendingOne(ctx, request)
		if errors.Is(err, errNoCandidate) || !candidateFound {
			break
		}
		if err != nil {
			return claims, err
		}
		if claim != nil {
			claims = append(claims, *claim)
		}
	}
	return claims, nil
}

func (s *GormStore) claimPendingOne(ctx context.Context, request ClaimRequest) (*Claim, bool, error) {
	var claimed *Claim
	var candidateID uint64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		candidateSQL, candidateArgs := scopedCandidateSQL(pendingCandidateSQL, pendingCandidateForClusterSQL, request.ClusterID)
		found, err := selectCandidateID(tx, candidateSQL, &candidateID, candidateArgs...)
		if err != nil {
			return err
		}
		if !found {
			return errNoCandidate
		}

		var operation model.Operation
		if err := tx.Where("id = ? AND status = ?", candidateID, model.OperationStatusPending).Take(&operation).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		databaseTime, err := currentDatabaseTime(tx)
		if err != nil {
			return err
		}
		request.Now = databaseTime
		token, err := request.NewLeaseToken()
		if err != nil {
			return fmt.Errorf("generate operation lease token: %w", err)
		}
		fencingToken, busy, err := acquireScopeLock(tx, operation, request, token)
		if err != nil {
			return err
		}
		if busy {
			return deferPendingInTransaction(tx, operation.ID, request)
		}

		maximumAttempts := operation.MaxAttempts
		if maximumAttempts == 0 {
			maximumAttempts = request.DefaultMaxAttempts
		}
		expiresAt := request.Now.Add(request.LeaseTTL)
		phase := "Claimed"
		attemptUpdate := any(gorm.Expr("attempt + 1"))
		if operation.CancelRequestedAt != nil {
			// A cancellation wake-up still takes both leases so terminalization is
			// single-flight, but it is not an execution attempt and must never
			// consume the retry budget.
			phase = "Cancelling"
			attemptUpdate = operation.Attempt
		}
		updates := map[string]any{
			"status":             model.OperationStatusRunning,
			"execution_phase":    phase,
			"attempt":            attemptUpdate,
			"max_attempts":       maximumAttempts,
			"lease_owner":        request.WorkerID,
			"lease_token":        token,
			"lease_expires_at":   expiresAt,
			"heartbeat_at":       request.Now,
			"error_code":         nil,
			"error_message":      nil,
			"error_details_json": "{}",
			"updated_at":         request.Now,
		}
		if operation.CancelRequestedAt == nil {
			updates["started_at"] = gorm.Expr("COALESCE(started_at, ?)", request.Now)
		}
		result := tx.Model(&model.Operation{}).
			Where("id = ? AND status = ?", operation.ID, model.OperationStatusPending).
			Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrLeaseLost
		}

		operation.Status = model.OperationStatusRunning
		operation.ExecutionPhase = phase
		if operation.CancelRequestedAt == nil {
			operation.Attempt++
		}
		operation.MaxAttempts = maximumAttempts
		operation.LeaseOwner = stringPointer(request.WorkerID)
		operation.LeaseToken = stringPointer(token)
		operation.LeaseExpiresAt = timePointer(expiresAt)
		operation.HeartbeatAt = timePointer(request.Now)
		if operation.CancelRequestedAt == nil && operation.StartedAt == nil {
			operation.StartedAt = timePointer(request.Now)
		}
		claimed = &Claim{
			Operation: operation,
			Lease: LeaseIdentity{
				OperationID:    operation.ID,
				ScopeKey:       operation.ScopeKey,
				WorkerID:       request.WorkerID,
				LeaseToken:     token,
				FencingToken:   fencingToken,
				LeaseExpiresAt: expiresAt,
			},
		}
		return nil
	})
	if errors.Is(err, errNoCandidate) {
		return nil, false, errNoCandidate
	}
	if errors.Is(err, ErrScopeBusy) {
		if candidateID != 0 {
			if deferErr := s.deferPending(ctx, candidateID, request); deferErr != nil {
				return nil, true, deferErr
			}
		}
		return nil, true, nil
	}
	return claimed, candidateID != 0, err
}

func (s *GormStore) ClaimExpired(ctx context.Context, request ClaimRequest) ([]Claim, error) {
	request, err := normalizeClaimRequest(request)
	if err != nil {
		return nil, err
	}
	claims := make([]Claim, 0, request.Limit)
	for inspected := 0; inspected < request.Limit; inspected++ {
		claim, candidateFound, err := s.claimExpiredOne(ctx, request)
		if errors.Is(err, errNoCandidate) || !candidateFound {
			break
		}
		if err != nil {
			return claims, err
		}
		if claim != nil {
			claims = append(claims, *claim)
		}
	}
	return claims, nil
}

func (s *GormStore) claimExpiredOne(ctx context.Context, request ClaimRequest) (*Claim, bool, error) {
	var claimed *Claim
	var candidateID uint64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		candidateSQL, candidateArgs := scopedCandidateSQL(expiredCandidateSQL, expiredCandidateForClusterSQL, request.ClusterID)
		found, err := selectCandidateID(tx, candidateSQL, &candidateID, candidateArgs...)
		if err != nil {
			return err
		}
		if !found {
			return errNoCandidate
		}

		var operation model.Operation
		if err := tx.Where("id = ? AND status = ?", candidateID, model.OperationStatusRunning).Take(&operation).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		databaseTime, err := currentDatabaseTime(tx)
		if err != nil {
			return err
		}
		request.Now = databaseTime
		token, err := request.NewLeaseToken()
		if err != nil {
			return fmt.Errorf("generate recovery lease token: %w", err)
		}
		fencingToken, busy, err := acquireScopeLock(tx, operation, request, token)
		if err != nil {
			return err
		}
		if busy {
			return deferExpiredInTransaction(tx, operation.ID, request)
		}

		expiresAt := request.Now.Add(request.LeaseTTL)
		result := tx.Model(&model.Operation{}).
			Where("id = ? AND status = ? AND (lease_expires_at IS NULL OR lease_expires_at <= NOW(3))", operation.ID, model.OperationStatusRunning).
			Updates(map[string]any{
				"execution_phase":  "Recovering",
				"lease_owner":      request.WorkerID,
				"lease_token":      token,
				"lease_expires_at": expiresAt,
				"heartbeat_at":     request.Now,
				"updated_at":       request.Now,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrLeaseLost
		}

		operation.ExecutionPhase = "Recovering"
		operation.LeaseOwner = stringPointer(request.WorkerID)
		operation.LeaseToken = stringPointer(token)
		operation.LeaseExpiresAt = timePointer(expiresAt)
		operation.HeartbeatAt = timePointer(request.Now)
		claimed = &Claim{
			Operation: operation,
			Lease: LeaseIdentity{
				OperationID:    operation.ID,
				ScopeKey:       operation.ScopeKey,
				WorkerID:       request.WorkerID,
				LeaseToken:     token,
				FencingToken:   fencingToken,
				LeaseExpiresAt: expiresAt,
			},
			Recovery: true,
		}
		return nil
	})
	if errors.Is(err, errNoCandidate) {
		return nil, false, errNoCandidate
	}
	if errors.Is(err, ErrScopeBusy) {
		if candidateID != 0 {
			if deferErr := s.deferExpired(ctx, candidateID, request); deferErr != nil {
				return nil, true, deferErr
			}
		}
		return nil, true, nil
	}
	return claimed, candidateID != 0, err
}

func (s *GormStore) Renew(ctx context.Context, request RenewRequest) error {
	if request.TTL <= 0 {
		return errors.New("renew operation lease: ttl must be positive")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, _, err := lockClaim(tx, request.Claim); err != nil {
			return err
		}
		now, err := currentDatabaseTime(tx)
		if err != nil {
			return err
		}
		newExpires := now.Add(request.TTL)
		operationResult := tx.Model(&model.Operation{}).
			Where("id = ? AND status = ? AND lease_owner = ? AND lease_token = ? AND lease_expires_at > NOW(3)",
				request.Claim.Operation.ID, model.OperationStatusRunning, request.Claim.Lease.WorkerID, request.Claim.Lease.LeaseToken).
			Updates(map[string]any{
				"lease_expires_at": newExpires,
				"heartbeat_at":     now,
				"updated_at":       now,
			})
		if operationResult.Error != nil {
			return operationResult.Error
		}
		if operationResult.RowsAffected != 1 {
			return ErrLeaseLost
		}
		lockResult := tx.Model(&model.OperationLock{}).
			Where("scope_key = ? AND operation_id = ? AND lease_owner = ? AND lease_token = ? AND fencing_token = ? AND lease_expires_at > NOW(3)",
				request.Claim.Lease.ScopeKey, request.Claim.Operation.ID, request.Claim.Lease.WorkerID,
				request.Claim.Lease.LeaseToken, request.Claim.Lease.FencingToken).
			Updates(map[string]any{
				"lease_expires_at": newExpires,
				"heartbeat_at":     now,
				"updated_at":       now,
			})
		if lockResult.Error != nil {
			return lockResult.Error
		}
		if lockResult.RowsAffected != 1 {
			return ErrLeaseLost
		}
		return nil
	})
}

func (s *GormStore) CheckLease(ctx context.Context, claim Claim) error {
	var count int64
	result := s.db.WithContext(ctx).Raw(leaseCheckSQL,
		claim.Operation.ID,
		claim.Lease.WorkerID,
		claim.Lease.LeaseToken,
		claim.Lease.WorkerID,
		claim.Lease.LeaseToken,
		claim.Lease.FencingToken,
	).Scan(&count)
	if result.Error != nil {
		return result.Error
	}
	if count != 1 {
		return ErrLeaseLost
	}
	return nil
}

func (s *GormStore) CancellationRequested(ctx context.Context, claim Claim) (bool, error) {
	var row struct {
		Requested bool `gorm:"column:requested"`
	}
	result := s.db.WithContext(ctx).Raw(cancellationCheckSQL,
		claim.Operation.ID,
		claim.Lease.WorkerID,
		claim.Lease.LeaseToken,
		claim.Lease.WorkerID,
		claim.Lease.LeaseToken,
		claim.Lease.FencingToken,
	).Scan(&row)
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected != 1 {
		return false, ErrLeaseLost
	}
	return row.Requested, nil
}

func (s *GormStore) Finalize(ctx context.Context, claim Claim, state TerminalState, finalizer AtomicFinalizer) error {
	if err := validateTerminalState(state); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now, err := currentDatabaseTime(tx)
		if err != nil {
			return err
		}
		// Terminal lifecycle transactions take the stable scope row first.
		// Submission must use the same order before locking an Installation or
		// active Operation: ownership -> operation -> operation lock -> target.
		if err := lockTerminalScopeOwnership(tx, claim); err != nil {
			return err
		}
		operation, _, err := lockClaim(tx, claim)
		if err != nil {
			return err
		}
		if finalizer != nil {
			if err := finalizer(ctx, gormDBTX{db: tx}, operation); err != nil {
				return fmt.Errorf("operation target finalizer: %w", err)
			}
		}

		errorDetails := "{}"
		if state.Status != model.OperationStatusSucceeded {
			errorDetails = validJSONObject(state.Failure.DetailsJSONRedacted)
		}
		updates := map[string]any{
			"status":             state.Status,
			"execution_phase":    state.Phase,
			"lease_owner":        nil,
			"lease_token":        nil,
			"lease_expires_at":   nil,
			"heartbeat_at":       now,
			"finished_at":        now,
			"error_details_json": errorDetails,
			"updated_at":         now,
		}
		if state.Status == model.OperationStatusSucceeded {
			updates["error_code"] = nil
			updates["error_message"] = nil
		} else {
			updates["error_code"] = state.Failure.Code
			updates["error_message"] = state.Failure.Message
		}
		result := tx.Model(&model.Operation{}).
			Where("id = ? AND status = ? AND lease_owner = ? AND lease_token = ? AND lease_expires_at > NOW(3)",
				operation.ID, model.OperationStatusRunning, claim.Lease.WorkerID, claim.Lease.LeaseToken).
			Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrLeaseLost
		}

		details := state.Result.SummaryJSONRedacted
		level := "info"
		if state.Status != model.OperationStatusSucceeded {
			details = state.Failure.DetailsJSONRedacted
			level = "error"
		}
		if state.Status == model.OperationStatusCancelled {
			level = "warning"
		}
		if err := appendOperationEvent(tx, operation.ID, state.Phase, level, state.EventCode, state.EventMessage, details, now); err != nil {
			return err
		}
		if state.RecoveryHold {
			if err := upsertRecoveryHold(tx, operation, state.Failure, claim.Lease.WorkerID, now); err != nil {
				return err
			}
		}
		if err := createTerminalOutbox(tx, operation, state, now); err != nil {
			return err
		}
		return releaseScopeLock(tx, claim, now)
	})
}

func lockTerminalScopeOwnership(tx *gorm.DB, claim Claim) error {
	if !strings.EqualFold(strings.TrimSpace(claim.Operation.TargetType), "installation") {
		return nil
	}
	var ownership model.EngineOwnership
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("scope_key = ?", claim.Lease.ScopeKey).
		Take(&ownership).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// capability-v2 operations with an ownership epoch must never create a
		// terminal Event/hold after their ownership row disappeared. Epoch-zero
		// records are pre-bridge compatibility fixtures and remain target-finalizer
		// fenced until the expand migration is complete.
		if claim.Operation.OwnershipEpoch > 0 {
			return ErrLeaseLost
		}
		return nil
	}
	if err != nil {
		return err
	}
	if claim.Operation.OwnershipEpoch > 0 &&
		(ownership.Owner != model.EngineOwnerNew || ownership.OwnershipEpoch != claim.Operation.OwnershipEpoch) {
		return ErrLeaseLost
	}
	return nil
}

func (s *GormStore) Requeue(ctx context.Context, claim Claim, state RequeueState) error {
	if state.NotBefore.IsZero() {
		return errors.New("requeue operation: not-before is required")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now, err := currentDatabaseTime(tx)
		if err != nil {
			return err
		}
		operation, _, err := lockClaim(tx, claim)
		if err != nil {
			return err
		}
		if err := appendOperationEvent(tx, operation.ID, state.Phase, "warning", state.EventCode, state.EventMessage, state.Failure.DetailsJSONRedacted, now); err != nil {
			return err
		}
		result := tx.Model(&model.Operation{}).
			Where("id = ? AND status = ? AND lease_owner = ? AND lease_token = ? AND lease_expires_at > NOW(3)",
				operation.ID, model.OperationStatusRunning, claim.Lease.WorkerID, claim.Lease.LeaseToken).
			Updates(map[string]any{
				"status":             model.OperationStatusPending,
				"execution_phase":    state.Phase,
				"not_before":         state.NotBefore.UTC(),
				"lease_owner":        nil,
				"lease_token":        nil,
				"lease_expires_at":   nil,
				"heartbeat_at":       now,
				"error_code":         nullableString(state.Failure.Code),
				"error_message":      nullableString(state.Failure.Message),
				"error_details_json": validJSONObject(state.Failure.DetailsJSONRedacted),
				"updated_at":         now,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrLeaseLost
		}
		return releaseScopeLock(tx, claim, now)
	})
}

func (s *GormStore) ReleaseForRecovery(ctx context.Context, claim Claim, retryAt time.Time, code, message string) error {
	if retryAt.IsZero() {
		return errors.New("release operation for recovery: retry time is required")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now, err := currentDatabaseTime(tx)
		if err != nil {
			return err
		}
		operation, _, err := lockClaim(tx, claim)
		if err != nil {
			return err
		}
		if err := appendOperationEvent(tx, operation.ID, "RecoveryPending", "warning", code, message, "{}", now); err != nil {
			return err
		}
		result := tx.Model(&model.Operation{}).
			Where("id = ? AND status = ? AND lease_owner = ? AND lease_token = ? AND lease_expires_at > NOW(3)",
				operation.ID, model.OperationStatusRunning, claim.Lease.WorkerID, claim.Lease.LeaseToken).
			Updates(map[string]any{
				"execution_phase":  "RecoveryPending",
				"not_before":       retryAt.UTC(),
				"lease_owner":      nil,
				"lease_token":      nil,
				"lease_expires_at": retryAt.UTC(),
				"heartbeat_at":     now,
				"updated_at":       now,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrLeaseLost
		}
		return releaseScopeLock(tx, claim, now)
	})
}

func normalizeClaimRequest(request ClaimRequest) (ClaimRequest, error) {
	request.WorkerID = strings.TrimSpace(request.WorkerID)
	if request.WorkerID == "" {
		return request, errors.New("claim operations: worker id is required")
	}
	if request.ClusterID != nil && *request.ClusterID == 0 {
		return request, errors.New("claim operations: cluster id must be positive")
	}
	if request.ClusterID != nil {
		clusterID := *request.ClusterID
		request.ClusterID = &clusterID
	}
	if request.Limit <= 0 {
		request.Limit = DefaultBatchSize
	}
	if request.Limit > MaximumBatchSize {
		request.Limit = MaximumBatchSize
	}
	if request.Now.IsZero() {
		request.Now = time.Now().UTC()
	} else {
		request.Now = request.Now.UTC()
	}
	if request.LeaseTTL <= 0 {
		request.LeaseTTL = DefaultLeaseTTL
	}
	if request.DefaultMaxAttempts == 0 {
		request.DefaultMaxAttempts = DefaultMaxAttempts
	}
	if request.NewLeaseToken == nil {
		request.NewLeaseToken = uuidTokenSource{}.NewToken
	}
	if request.BusyDelay == nil {
		request.BusyDelay = func() time.Duration { return DefaultBusyDelayMin }
	}
	return request, nil
}

func selectCandidateID(tx *gorm.DB, query string, candidateID *uint64, args ...any) (bool, error) {
	result := tx.Raw(query, args...).Scan(candidateID)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected == 1 && *candidateID != 0, nil
}

func scopedCandidateSQL(unscoped, scoped string, clusterID *uint64) (string, []any) {
	if clusterID == nil {
		return unscoped, nil
	}
	return scoped, []any{*clusterID}
}

func acquireScopeLock(tx *gorm.DB, operation model.Operation, request ClaimRequest, token string) (uint64, bool, error) {
	var lock model.OperationLock
	err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "NOWAIT"}).
		Where("scope_key = ?", operation.ScopeKey).
		Take(&lock).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		if isNonBlockingLockContention(err) {
			return 0, false, ErrScopeBusy
		}
		return 0, false, err
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		lock = model.OperationLock{
			ScopeKey:       operation.ScopeKey,
			OperationID:    operation.ID,
			LeaseOwner:     request.WorkerID,
			LeaseToken:     token,
			FencingToken:   1,
			LeaseExpiresAt: request.Now.Add(request.LeaseTTL),
			HeartbeatAt:    request.Now,
			UpdatedAt:      request.Now,
		}
		if err := tx.Create(&lock).Error; err != nil {
			if isNonBlockingLockContention(err) {
				return 0, false, ErrScopeBusy
			}
			return 0, false, err
		}
		return lock.FencingToken, false, nil
	}
	if lock.LeaseToken != "" && lock.LeaseExpiresAt.After(request.Now) {
		return lock.FencingToken, true, nil
	}
	if lock.FencingToken == math.MaxUint64 {
		return 0, false, errors.New("operation fencing token exhausted")
	}
	nextFencingToken := lock.FencingToken + 1
	result := tx.Model(&model.OperationLock{}).
		Where("scope_key = ? AND fencing_token = ?", lock.ScopeKey, lock.FencingToken).
		Updates(map[string]any{
			"operation_id":     operation.ID,
			"lease_owner":      request.WorkerID,
			"lease_token":      token,
			"fencing_token":    nextFencingToken,
			"lease_expires_at": request.Now.Add(request.LeaseTTL),
			"heartbeat_at":     request.Now,
			"updated_at":       request.Now,
		})
	if result.Error != nil {
		return 0, false, result.Error
	}
	if result.RowsAffected != 1 {
		return 0, false, ErrScopeBusy
	}
	return nextFencingToken, false, nil
}

func deferPendingInTransaction(tx *gorm.DB, operationID uint64, request ClaimRequest) error {
	delay := boundedDelay(request.BusyDelay(), DefaultBusyDelayMin, DefaultBusyDelayMax)
	return tx.Model(&model.Operation{}).
		Where("id = ? AND status = ?", operationID, model.OperationStatusPending).
		Updates(map[string]any{
			"execution_phase": "WaitingForScope",
			"not_before":      request.Now.Add(delay),
			"updated_at":      request.Now,
		}).Error
}

func deferExpiredInTransaction(tx *gorm.DB, operationID uint64, request ClaimRequest) error {
	delay := boundedDelay(request.BusyDelay(), DefaultBusyDelayMin, DefaultBusyDelayMax)
	return tx.Model(&model.Operation{}).
		Where("id = ? AND status = ? AND (lease_expires_at IS NULL OR lease_expires_at <= NOW(3))", operationID, model.OperationStatusRunning).
		Updates(map[string]any{
			"execution_phase":  "RecoveryDeferred",
			"lease_owner":      nil,
			"lease_token":      nil,
			"lease_expires_at": request.Now.Add(delay),
			"updated_at":       request.Now,
		}).Error
}

func (s *GormStore) deferPending(ctx context.Context, operationID uint64, request ClaimRequest) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now, err := currentDatabaseTime(tx)
		if err != nil {
			return err
		}
		request.Now = now
		return deferPendingInTransaction(tx, operationID, request)
	})
}

func (s *GormStore) deferExpired(ctx context.Context, operationID uint64, request ClaimRequest) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now, err := currentDatabaseTime(tx)
		if err != nil {
			return err
		}
		request.Now = now
		return deferExpiredInTransaction(tx, operationID, request)
	})
}

func currentDatabaseTime(tx *gorm.DB) (time.Time, error) {
	var now time.Time
	result := tx.Raw("SELECT NOW(3)").Scan(&now)
	if result.Error != nil {
		return time.Time{}, result.Error
	}
	if now.IsZero() {
		return time.Time{}, errors.New("operation store: database returned an empty timestamp")
	}
	return now.UTC(), nil
}

func lockClaim(tx *gorm.DB, claim Claim) (model.Operation, model.OperationLock, error) {
	var operation model.Operation
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND status = ? AND lease_owner = ? AND lease_token = ? AND lease_expires_at > NOW(3)",
			claim.Operation.ID, model.OperationStatusRunning, claim.Lease.WorkerID, claim.Lease.LeaseToken).
		Take(&operation).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return operation, model.OperationLock{}, ErrLeaseLost
		}
		return operation, model.OperationLock{}, err
	}
	var lock model.OperationLock
	err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("scope_key = ? AND operation_id = ? AND lease_owner = ? AND lease_token = ? AND fencing_token = ? AND lease_expires_at > NOW(3)",
			claim.Lease.ScopeKey, claim.Operation.ID, claim.Lease.WorkerID, claim.Lease.LeaseToken, claim.Lease.FencingToken).
		Take(&lock).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return operation, lock, ErrLeaseLost
		}
		return operation, lock, err
	}
	return operation, lock, nil
}

func validateTerminalState(state TerminalState) error {
	switch state.Status {
	case model.OperationStatusSucceeded, model.OperationStatusFailed, model.OperationStatusCancelled:
	default:
		return fmt.Errorf("finalize operation: invalid terminal status %q", state.Status)
	}
	if strings.TrimSpace(state.Phase) == "" || strings.TrimSpace(state.EventCode) == "" || strings.TrimSpace(state.EventMessage) == "" {
		return errors.New("finalize operation: phase, event code, and event message are required")
	}
	if state.RecoveryHold && (state.Status != model.OperationStatusFailed || state.Failure.Code != "RECOVERY_REQUIRED") {
		return errors.New("finalize operation: recovery hold requires Failed(RECOVERY_REQUIRED)")
	}
	return nil
}

func appendOperationEvent(tx *gorm.DB, operationID uint64, step, level, code, message, details string, now time.Time) error {
	var currentSequence uint64
	if err := tx.Model(&model.OperationEvent{}).
		Where("operation_id = ?", operationID).
		Select("COALESCE(MAX(sequence), 0)").
		Scan(&currentSequence).Error; err != nil {
		return err
	}
	uid, err := capability.NewUID()
	if err != nil {
		return err
	}
	event := model.OperationEvent{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: uid},
		OperationID:          operationID,
		Sequence:             currentSequence + 1,
		StepKey:              step,
		Level:                level,
		Code:                 code,
		Message:              message,
		DetailsJSON:          validJSONObject(details),
		CreatedAt:            now,
	}
	return tx.Create(&event).Error
}

func upsertRecoveryHold(tx *gorm.DB, operation model.Operation, failure SanitizedFailure, workerID string, now time.Time) error {
	evidence, err := json.Marshal(map[string]any{
		"action":         operation.Action,
		"failureCode":    failure.Code,
		"operationUid":   operation.UID,
		"ownershipEpoch": operation.OwnershipEpoch,
		"targetType":     operation.TargetType,
		"targetUid":      operation.TargetUID,
	})
	if err != nil {
		return err
	}
	hold := model.RecoveryHold{
		ScopeKey:             operation.ScopeKey,
		Status:               model.RecoveryHoldStatusActive,
		Generation:           1,
		ReasonCode:           "RECOVERY_REQUIRED",
		EvidenceJSONRedacted: string(evidence),
		SourceOperationID:    operation.ID,
		HeldAt:               now,
		HeldBy:               workerID,
		UpdatedAt:            now,
	}
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "scope_key"}},
		DoUpdates: clause.Assignments(map[string]any{
			"status":                  model.RecoveryHoldStatusActive,
			"generation":              gorm.Expr("generation + 1"),
			"reason_code":             hold.ReasonCode,
			"evidence_json_redacted":  hold.EvidenceJSONRedacted,
			"source_operation_id":     hold.SourceOperationID,
			"held_at":                 hold.HeldAt,
			"held_by":                 hold.HeldBy,
			"released_at":             nil,
			"released_by":             nil,
			"resolution_operation_id": nil,
			"resolution_note":         nil,
			"updated_at":              hold.UpdatedAt,
		}),
	}).Create(&hold).Error
}

func createTerminalOutbox(tx *gorm.DB, operation model.Operation, state TerminalState, now time.Time) error {
	uid, err := capability.NewUID()
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{
		"code":         state.EventCode,
		"operationUid": operation.UID,
		"status":       state.Status,
		"targetType":   operation.TargetType,
		"targetUid":    operation.TargetUID,
	})
	if err != nil {
		return err
	}
	operationID := operation.ID
	outbox := model.AuditOutbox{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: uid},
		AggregateType:        operation.TargetType,
		AggregateUID:         operation.TargetUID,
		EventType:            "Operation" + string(state.Status),
		PayloadRedactedJSON:  string(payload),
		RequestID:            operation.RequestID,
		TraceID:              operation.TraceID,
		ActorID:              operation.OperatorID,
		ActorName:            operation.OperatorName,
		OperationID:          &operationID,
		DedupeKey:            fmt.Sprintf("operation:%s:terminal:%s", operation.UID, state.Status),
		DeliveryStatus:       "Pending",
		AvailableAt:          now,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{
			CreatedAt: now,
			UpdatedAt: now,
		},
	}
	return tx.Create(&outbox).Error
}

func releaseScopeLock(tx *gorm.DB, claim Claim, now time.Time) error {
	result := tx.Model(&model.OperationLock{}).
		Where("scope_key = ? AND operation_id = ? AND lease_owner = ? AND lease_token = ? AND fencing_token = ?",
			claim.Lease.ScopeKey, claim.Operation.ID, claim.Lease.WorkerID, claim.Lease.LeaseToken, claim.Lease.FencingToken).
		Updates(map[string]any{
			"lease_owner":      "",
			"lease_token":      "",
			"lease_expires_at": now,
			"heartbeat_at":     now,
			"updated_at":       now,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrLeaseLost
	}
	return nil
}

func validJSONObject(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || !json.Valid([]byte(value)) || value[0] != '{' {
		return "{}"
	}
	return value
}

func nullableString(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}

func stringPointer(value string) *string { return &value }

func timePointer(value time.Time) *time.Time { return &value }

func isNonBlockingLockContention(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "3572") ||
		strings.Contains(message, "lock nowait") ||
		strings.Contains(message, "lock wait timeout") ||
		strings.Contains(message, "duplicate entry")
}

type gormDBTX struct {
	db *gorm.DB
}

func (tx gormDBTX) GormDB() *gorm.DB { return tx.db }
