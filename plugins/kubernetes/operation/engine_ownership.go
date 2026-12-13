// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrEngineOwnershipInvalid            = errors.New("engine ownership request is invalid")
	ErrInstallationManagedByNewEngine    = errors.New("installation is managed by the new engine")
	ErrLegacyEngineOwnershipRequired     = errors.New("legacy engine ownership is required")
	ErrEngineOwnershipFenceLost          = errors.New("engine ownership fence was lost")
	ErrEngineOwnershipMigrationBusy      = errors.New("engine ownership migration has active work")
	ErrEngineOwnershipMigrationExhausted = errors.New("engine ownership epoch is exhausted")
)

var engineOwnershipPackageKeyPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,119}$`)

// LegacyMutationFence is captured immediately before a bridge-aware legacy
// mutation starts. The exact owner and epoch must be revalidated at every
// logical mutation boundary. A package/cluster lookup is deliberately resolved
// through the persisted Installation; legacy callers cannot choose a scope key.
type LegacyMutationFence struct {
	ScopeKey       string
	OwnershipEpoch uint64
}

// EngineOwnershipCoordinator is the production MySQL boundary shared by the
// bridge-aware legacy engine and the capability-v2 ownership handoff. It does
// not enable any write route by itself.
type EngineOwnershipCoordinator struct{ db *gorm.DB }

func NewEngineOwnershipCoordinator(db *gorm.DB) (*EngineOwnershipCoordinator, error) {
	if db == nil || db.Config == nil || db.Dialector == nil || db.Dialector.Name() != "mysql" {
		return nil, errors.New("engine ownership coordination requires MySQL 8")
	}
	return &EngineOwnershipCoordinator{db: db}, nil
}

type legacyOwnershipLookup struct {
	ScopeKey       string            `gorm:"column:scope_key"`
	Owner          model.EngineOwner `gorm:"column:owner"`
	OwnershipEpoch uint64            `gorm:"column:ownership_epoch"`
}

// CaptureLegacyMutationFence fails closed for missing/ambiguous ownership and
// returns the existing public handoff condition when the new engine owns the
// scope. Call VerifyLegacyMutationFence again immediately before each external
// mutation batch so a handoff can fence an already prepared legacy request.
func (coordinator *EngineOwnershipCoordinator) CaptureLegacyMutationFence(
	ctx context.Context,
	clusterID uint64,
	packageKey string,
) (LegacyMutationFence, error) {
	if coordinator == nil || coordinator.db == nil || ctx == nil || clusterID == 0 {
		return LegacyMutationFence{}, ErrEngineOwnershipInvalid
	}
	packageKey = strings.TrimSpace(packageKey)
	if !engineOwnershipPackageKeyPattern.MatchString(packageKey) {
		return LegacyMutationFence{}, ErrEngineOwnershipInvalid
	}

	var rows []legacyOwnershipLookup
	err := coordinator.db.WithContext(ctx).Raw(`
SELECT ownership.scope_key, ownership.owner, ownership.ownership_epoch
  FROM k8s_addon_installations AS installation
  INNER JOIN k8s_addon_packages AS package_record
    ON package_record.id = installation.package_id
  INNER JOIN k8s_addon_engine_ownership AS ownership
    ON ownership.scope_key = installation.ownership_key
 WHERE installation.cluster_id = ?
   AND package_record.package_key = ?
 ORDER BY installation.id ASC
 LIMIT 2`, clusterID, packageKey).Scan(&rows).Error
	if err != nil {
		return LegacyMutationFence{}, fmt.Errorf("capture legacy ownership fence: %w", err)
	}
	if len(rows) != 1 || !validOwnershipScope(rows[0].ScopeKey) {
		return LegacyMutationFence{}, ErrLegacyEngineOwnershipRequired
	}
	row := rows[0]
	switch row.Owner {
	case model.EngineOwnerNew:
		return LegacyMutationFence{}, ErrInstallationManagedByNewEngine
	case model.EngineOwnerLegacy:
		return LegacyMutationFence{ScopeKey: row.ScopeKey, OwnershipEpoch: row.OwnershipEpoch}, nil
	default:
		return LegacyMutationFence{}, ErrLegacyEngineOwnershipRequired
	}
}

// VerifyLegacyMutationFence performs a single exact owner+epoch comparison.
// It never treats a missing row, unknown owner, or changed epoch as permission.
func (coordinator *EngineOwnershipCoordinator) VerifyLegacyMutationFence(ctx context.Context, fence LegacyMutationFence) error {
	if coordinator == nil || coordinator.db == nil || ctx == nil || !validOwnershipScope(fence.ScopeKey) {
		return ErrEngineOwnershipInvalid
	}
	var current model.EngineOwnership
	err := coordinator.db.WithContext(ctx).Where("scope_key = ?", fence.ScopeKey).Take(&current).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrEngineOwnershipFenceLost
		}
		return fmt.Errorf("verify legacy ownership fence: %w", err)
	}
	if current.Owner == model.EngineOwnerNew {
		return ErrInstallationManagedByNewEngine
	}
	if current.Owner != model.EngineOwnerLegacy || current.OwnershipEpoch != fence.OwnershipEpoch {
		return ErrEngineOwnershipFenceLost
	}
	return nil
}

// LegacyToNewOwnershipTransition is intentionally usable only with the
// caller's existing transaction. The operation-submission transaction must
// create the migration Operation/Event/outbox after this call; any later error
// rolls the ownership update back with those records.
type LegacyToNewOwnershipTransition struct {
	ScopeKey       string
	ClusterID      uint64
	PackageKey     string
	LegacyAddonKey string
	ExpectedEpoch  uint64
	ActorID        uint64
}

// TransitionLegacyToNew atomically drains both legacy tasks and new-engine
// operations, then changes Legacy -> New and increments the epoch exactly once.
// Callers must lock ownership before any Operation/Installation row, matching
// the global lifecycle lock order.
func TransitionLegacyToNew(
	ctx context.Context,
	tx *gorm.DB,
	request LegacyToNewOwnershipTransition,
) (model.EngineOwnership, error) {
	if ctx == nil || tx == nil || tx.Config == nil || tx.Dialector == nil || tx.Dialector.Name() != "mysql" ||
		!engineOwnershipTransactionActive(tx) || !validOwnershipScope(request.ScopeKey) || request.ClusterID == 0 || request.ActorID == 0 {
		return model.EngineOwnership{}, ErrEngineOwnershipInvalid
	}
	request.PackageKey = strings.TrimSpace(request.PackageKey)
	request.LegacyAddonKey = strings.TrimSpace(request.LegacyAddonKey)
	if !engineOwnershipPackageKeyPattern.MatchString(request.PackageKey) || !engineOwnershipPackageKeyPattern.MatchString(request.LegacyAddonKey) {
		return model.EngineOwnership{}, ErrEngineOwnershipInvalid
	}

	db := tx.WithContext(ctx).Session(&gorm.Session{SkipDefaultTransaction: true})
	var ownership model.EngineOwnership
	if err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("scope_key = ?", request.ScopeKey).Take(&ownership).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.EngineOwnership{}, ErrLegacyEngineOwnershipRequired
		}
		return model.EngineOwnership{}, err
	}
	if ownership.Owner == model.EngineOwnerNew {
		return model.EngineOwnership{}, ErrInstallationManagedByNewEngine
	}
	if ownership.Owner != model.EngineOwnerLegacy || ownership.OwnershipEpoch != request.ExpectedEpoch {
		return model.EngineOwnership{}, ErrEngineOwnershipFenceLost
	}
	if ownership.OwnershipEpoch == math.MaxUint64 {
		return model.EngineOwnership{}, ErrEngineOwnershipMigrationExhausted
	}

	var targetCount int64
	if err := db.Raw(`
SELECT COUNT(*)
  FROM k8s_addon_installations AS installation
  INNER JOIN k8s_addon_packages AS package_record
    ON package_record.id = installation.package_id
 WHERE installation.ownership_key = ?
   AND installation.cluster_id = ?
   AND package_record.package_key = ?
   AND installation.management_mode IN (?, ?)`,
		request.ScopeKey, request.ClusterID, request.PackageKey,
		model.InstallationManagementModeLegacyManaged, model.InstallationManagementModeDetached,
	).Scan(&targetCount).Error; err != nil {
		return model.EngineOwnership{}, err
	}
	if targetCount != 1 {
		return model.EngineOwnership{}, ErrLegacyEngineOwnershipRequired
	}

	var activeLegacyTasks int64
	if err := db.Model(&model.ClusterAddonTask{}).
		Where("cluster_id = ? AND addon_key = ? AND LOWER(status) IN ? AND deleted_at IS NULL",
			request.ClusterID, request.LegacyAddonKey, []string{"pending", "running"}).
		Count(&activeLegacyTasks).Error; err != nil {
		return model.EngineOwnership{}, err
	}
	var activeNewOperations int64
	if err := db.Model(&model.Operation{}).
		Where("scope_key = ? AND status IN ?", request.ScopeKey, []model.OperationStatus{model.OperationStatusPending, model.OperationStatusRunning}).
		Count(&activeNewOperations).Error; err != nil {
		return model.EngineOwnership{}, err
	}
	if activeLegacyTasks != 0 || activeNewOperations != 0 {
		return model.EngineOwnership{}, ErrEngineOwnershipMigrationBusy
	}

	now, err := engineOwnershipDatabaseTime(db)
	if err != nil {
		return model.EngineOwnership{}, err
	}
	nextEpoch := ownership.OwnershipEpoch + 1
	result := db.Model(&model.EngineOwnership{}).
		Where("scope_key = ? AND owner = ? AND ownership_epoch = ?", request.ScopeKey, model.EngineOwnerLegacy, request.ExpectedEpoch).
		Updates(map[string]any{
			"owner": model.EngineOwnerNew, "ownership_epoch": nextEpoch,
			"updated_at": now, "updated_by": request.ActorID,
		})
	if result.Error != nil {
		return model.EngineOwnership{}, result.Error
	}
	if result.RowsAffected != 1 {
		return model.EngineOwnership{}, ErrEngineOwnershipFenceLost
	}
	ownership.Owner = model.EngineOwnerNew
	ownership.OwnershipEpoch = nextEpoch
	ownership.UpdatedAt = now
	ownership.UpdatedBy = request.ActorID
	return ownership, nil
}

// engineOwnershipTransactionActive prevents a handoff from being accidentally
// autocommitted before its migration Operation/Event/outbox is durable. GORM's
// MySQL transaction pool implements TxCommitter; a root *sql.DB does not.
func engineOwnershipTransactionActive(tx *gorm.DB) bool {
	if tx == nil || tx.Statement == nil || tx.Statement.ConnPool == nil {
		return false
	}
	_, ok := tx.Statement.ConnPool.(gorm.TxCommitter)
	return ok
}

func validOwnershipScope(scopeKey string) bool {
	return strings.TrimSpace(scopeKey) == scopeKey && strings.HasPrefix(scopeKey, "installation:") && len(scopeKey) > len("installation:") && len(scopeKey) <= 512
}

func engineOwnershipDatabaseTime(db *gorm.DB) (time.Time, error) {
	var now time.Time
	if err := db.Raw("SELECT NOW(3)").Scan(&now).Error; err != nil {
		return time.Time{}, err
	}
	if now.IsZero() {
		return time.Time{}, errors.New("engine ownership database time is empty")
	}
	return now.UTC(), nil
}
