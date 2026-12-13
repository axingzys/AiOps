package database

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	defaultReplicationCheckRoutineRetention  = 3 * 24 * time.Hour
	defaultReplicationCheckCleanupBatchSize  = 500
	defaultReplicationCheckCleanupMaxBatches = 20
)

// ReplicationCheckRetentionPolicy bounds one cleanup run. Routine healthy
// samples are intentionally short-lived. Manual, abnormal, state-change, and
// legacy samples are not automatic cleanup candidates.
type ReplicationCheckRetentionPolicy struct {
	Enabled          bool
	RoutineRetention time.Duration
	BatchSize        int
	MaxBatches       int
}

type ReplicationCheckCleanupResult struct {
	ChecksDeleted int
	CheckBatches  int
	Disabled      bool
}

func DefaultReplicationCheckRetentionPolicy() ReplicationCheckRetentionPolicy {
	return ReplicationCheckRetentionPolicy{
		Enabled:          false,
		RoutineRetention: defaultReplicationCheckRoutineRetention,
		BatchSize:        defaultReplicationCheckCleanupBatchSize,
		MaxBatches:       defaultReplicationCheckCleanupMaxBatches,
	}
}

func normalizeReplicationCheckRetentionPolicy(policy ReplicationCheckRetentionPolicy) ReplicationCheckRetentionPolicy {
	defaults := DefaultReplicationCheckRetentionPolicy()
	if policy.RoutineRetention <= 0 {
		policy.RoutineRetention = defaults.RoutineRetention
	}
	if policy.BatchSize <= 0 {
		policy.BatchSize = defaults.BatchSize
	}
	if policy.BatchSize > 5000 {
		policy.BatchSize = 5000
	}
	if policy.MaxBatches <= 0 {
		policy.MaxBatches = defaults.MaxBatches
	}
	if policy.MaxBatches > 100 {
		policy.MaxBatches = 100
	}
	return policy
}

// CleanupReplicationChecks performs bounded hard-delete batches. It only
// delegates database_replication_checks candidates to the repository; incident
// guides and Apply history are never cleanup targets.
func (uc *UseCase) CleanupReplicationChecks(ctx context.Context, now time.Time, policy ReplicationCheckRetentionPolicy) (*ReplicationCheckCleanupResult, error) {
	if uc == nil || uc.replicationCheckRepo == nil {
		return nil, errors.New("复制状态仓储未配置")
	}
	if now.IsZero() {
		now = time.Now()
	}
	policy = normalizeReplicationCheckRetentionPolicy(policy)
	if !policy.Enabled {
		return &ReplicationCheckCleanupResult{Disabled: true}, nil
	}
	request := DatabaseReplicationCheckCleanupRequest{
		RoutineBefore: now.Add(-policy.RoutineRetention),
		BatchSize:     policy.BatchSize,
	}
	result := &ReplicationCheckCleanupResult{}
	for result.CheckBatches < policy.MaxBatches {
		deleted, err := uc.replicationCheckRepo.DeleteExpiredBatch(ctx, request)
		if err != nil {
			return result, err
		}
		result.CheckBatches++
		result.ChecksDeleted += int(deleted)
		if deleted < int64(policy.BatchSize) {
			break
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
	}
	return result, nil
}

func (uc *UseCase) prepareReplicationCheckRetention(ctx context.Context, check *DatabaseReplicationCheck) *DatabaseReplicationCheck {
	if check == nil {
		return nil
	}
	var previous *DatabaseReplicationCheck
	if uc != nil && uc.replicationCheckRepo != nil && check.InstanceID > 0 {
		item, err := uc.replicationCheckRepo.LatestByInstanceID(ctx, check.InstanceID)
		if err == nil {
			previous = item
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			// A lookup failure must bias toward retention, never toward deletion.
			check.StateChanged = true
		}
	}
	if !check.StateChanged {
		check.StateChanged = replicationCheckStateChanged(previous, check)
	}
	check.RetentionClass = replicationCheckRetentionClass(check)
	compactRoutineReplicationStatus(check)
	return previous
}

// Repositories without atomic coalescing keep the conservative append behavior.
type automaticReplicationCheckMerger interface {
	MergeAutomatic(context.Context, *DatabaseReplicationCheck, *DatabaseReplicationCheck) (bool, error)
}

func automaticReplicationCheck(check *DatabaseReplicationCheck) bool {
	return check != nil && check.OperatorID == 0 && (check.TriggerSource == DatabaseReplicationCheckTriggerScheduler || check.TriggerSource == DatabaseReplicationCheckTriggerTopologyAutoRefresh)
}

func firstCheckTime(check *DatabaseReplicationCheck) *time.Time {
	if check.FirstCheckedAt != nil {
		return check.FirstCheckedAt
	}
	return check.CheckedAt
}

func (uc *UseCase) persistReplicationCheck(ctx context.Context, check *DatabaseReplicationCheck) error {
	fullRaw := check.RawStatusJSON
	previous := uc.prepareReplicationCheckRetention(ctx, check)
	check.FirstCheckedAt = check.CheckedAt
	check.RepeatCount = 1
	if automaticReplicationCheck(check) && check.RetentionClass != DatabaseReplicationCheckRetentionRoutine {
		check.FirstRawStatusJSON = fullRaw
	}
	if automaticReplicationCheck(check) && automaticReplicationCheck(previous) && !check.StateChanged && previous.RetentionClass != DatabaseReplicationCheckRetentionLegacy {
		if merger, ok := uc.replicationCheckRepo.(automaticReplicationCheckMerger); ok {
			merged, err := merger.MergeAutomatic(ctx, previous, check)
			if err == nil && merged {
				return nil
			}
			check.StateChanged = true
			check.RetentionClass = replicationCheckRetentionClass(check)
			check.RawStatusJSON = fullRaw
			check.FirstRawStatusJSON = fullRaw
			// Concurrent changes or lookup failures retain a new sample rather
			// than risking the loss of a transition or immutable evidence.
		}
	}
	return uc.replicationCheckRepo.Create(ctx, check)
}

// Only newly collected stable healthy automatic checks are compacted. Keep the
// exact keys used by topology discovery and replay-state detection; unknown raw
// formats, manual checks, errors and state changes retain their full payload.
func compactRoutineReplicationStatus(check *DatabaseReplicationCheck) {
	if check == nil || check.RetentionClass != DatabaseReplicationCheckRetentionRoutine {
		return
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal([]byte(check.RawStatusJSON), &raw) != nil || raw == nil {
		return
	}
	keys := []string{"Source_Host", "Master_Host", "Source_Port", "Master_Port", "Source_UUID", "Master_UUID", "pg_stat_wal_receiver", "pg_system_identifier", "pg_is_wal_replay_paused", "reported_replicas", "pg_stat_replication", "recovery_min_apply_delay", "Seconds_Behind_Source", "Seconds_Behind_Master", "SQL_Remaining_Delay", "server_id", "server_uuid", "version", "read_only", "super_read_only", "log_bin", "gtid_mode", "binlog_format", "binlog_row_image"}
	compact := make(map[string]json.RawMessage)
	for _, key := range keys {
		if value, ok := raw[key]; ok {
			compact[key] = value
		}
	}
	compact["_opshub_compacted"] = json.RawMessage("true")
	encoded, err := json.Marshal(compact)
	if err == nil && len(encoded) < len(check.RawStatusJSON) {
		check.RawStatusJSON = string(encoded)
	}
}

func replicationCheckRetentionClass(check *DatabaseReplicationCheck) string {
	if check == nil {
		return DatabaseReplicationCheckRetentionLegacy
	}
	if check.OperatorID > 0 {
		return DatabaseReplicationCheckRetentionManual
	}
	switch normalizeReplicationCheckTriggerSource(check.TriggerSource) {
	case DatabaseReplicationCheckTriggerManual, DatabaseReplicationCheckTriggerBatch:
		return DatabaseReplicationCheckRetentionManual
	}
	if replicationCheckIsAbnormal(check) {
		return DatabaseReplicationCheckRetentionAbnormal
	}
	if check.StateChanged {
		return DatabaseReplicationCheckRetentionStateChange
	}
	return DatabaseReplicationCheckRetentionRoutine
}

func replicationCheckIsAbnormal(check *DatabaseReplicationCheck) bool {
	if check == nil {
		return true
	}
	if !strings.EqualFold(strings.TrimSpace(check.HealthStatus), DatabaseReplicaHealthHealthy) {
		return true
	}
	if strings.TrimSpace(check.ErrorMessage) != "" {
		return true
	}
	switch strings.TrimSpace(check.RiskFlagsJSON) {
	case "", "[]", "{}", "null", "NULL":
		return false
	default:
		return true
	}
}

func replicationCheckStateChanged(previous, current *DatabaseReplicationCheck) bool {
	if current == nil || previous == nil {
		return true
	}
	return normalizedReplicationState(previous) != normalizedReplicationState(current)
}

func normalizedReplicationState(check *DatabaseReplicationCheck) string {
	if check == nil {
		return ""
	}
	parts := []string{
		strings.ToLower(strings.TrimSpace(check.Engine)),
		strings.ToLower(strings.TrimSpace(check.RoleDetected)),
		strings.ToLower(strings.TrimSpace(check.HealthStatus)),
		strings.ToLower(strings.TrimSpace(check.ReplicaIORunning)),
		strings.ToLower(strings.TrimSpace(check.ReplicaSQLRunning)),
		strings.ToLower(strings.TrimSpace(check.ErrorMessage)),
		strings.TrimSpace(check.RiskFlagsJSON),
		replicationCheckApplyState(check),
	}
	// Lag, LSN, and raw status advance continuously and deliberately do not take
	// part in the fingerprint; only stable control-plane dimensions belong here.
	return strings.Join(parts, "\x00") +
		"\x00source=" + strconv.FormatUint(uint64(check.SourceInstanceID), 10) +
		"\x00delay=" + strconv.Itoa(check.ConfiguredDelaySeconds)
}

func replicationCheckApplyState(check *DatabaseReplicationCheck) string {
	if check == nil {
		return DatabaseReplicaApplyStateUnknown
	}
	switch strings.TrimSpace(check.RoleDetected) {
	case DatabaseReplicationRoleReplica:
		status := strings.TrimSpace(check.ReplicaSQLRunning)
		if strings.EqualFold(status, "No") || strings.EqualFold(status, "Stopped") {
			return DatabaseReplicaApplyStatePaused
		}
		if strings.EqualFold(status, "Yes") || strings.EqualFold(status, "Running") {
			return DatabaseReplicaApplyStateRunning
		}
	case DatabaseReplicationRoleStandby:
		if toBool(decodeReplicaRawMap(check.RawStatusJSON)["pg_is_wal_replay_paused"]) {
			return DatabaseReplicaApplyStatePaused
		}
		return DatabaseReplicaApplyStateRunning
	}
	return DatabaseReplicaApplyStateUnknown
}

func shouldAuditReplicationCheck(check *DatabaseReplicationCheck) bool {
	if check == nil {
		return false
	}
	if check.OperatorID > 0 {
		return true
	}
	switch normalizeReplicationCheckTriggerSource(check.TriggerSource) {
	case DatabaseReplicationCheckTriggerManual, DatabaseReplicationCheckTriggerBatch:
		return true
	default:
		// Automated state changes and failures are retained by replication
		// checks themselves; query audit records human-triggered operations.
		return false
	}
}
