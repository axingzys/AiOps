package database

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestReplicationCheckRetentionClassification(t *testing.T) {
	base := &DatabaseReplicationCheck{
		InstanceID:        7,
		Engine:            DBTypeMySQL,
		RoleDetected:      DatabaseReplicationRoleReplica,
		HealthStatus:      DatabaseReplicaHealthHealthy,
		ReplicaIORunning:  "Yes",
		ReplicaSQLRunning: "Yes",
		RiskFlagsJSON:     "[]",
		TriggerSource:     DatabaseReplicationCheckTriggerScheduler,
	}

	tests := []struct {
		name       string
		previous   *DatabaseReplicationCheck
		current    *DatabaseReplicationCheck
		wantClass  string
		wantChange bool
		wantAudit  bool
	}{
		{
			name:       "first automated sample is a state change without human query audit",
			current:    cloneReplicationCheck(base),
			wantClass:  DatabaseReplicationCheckRetentionStateChange,
			wantChange: true,
			wantAudit:  false,
		},
		{
			name:      "stable scheduler sample is routine",
			previous:  cloneReplicationCheck(base),
			current:   cloneReplicationCheck(base),
			wantClass: DatabaseReplicationCheckRetentionRoutine,
		},
		{
			name: "changing lag alone remains routine",
			previous: func() *DatabaseReplicationCheck {
				item := cloneReplicationCheck(base)
				item.SecondsBehindSource = 1
				return item
			}(),
			current: func() *DatabaseReplicationCheck {
				item := cloneReplicationCheck(base)
				item.SecondsBehindSource = 2
				return item
			}(),
			wantClass: DatabaseReplicationCheckRetentionRoutine,
		},
		{
			name:     "stable topology auto refresh is routine",
			previous: cloneReplicationCheck(base),
			current: func() *DatabaseReplicationCheck {
				item := cloneReplicationCheck(base)
				item.TriggerSource = DatabaseReplicationCheckTriggerTopologyAutoRefresh
				return item
			}(),
			wantClass: DatabaseReplicationCheckRetentionRoutine,
		},
		{
			name:     "batch collection is manual evidence",
			previous: cloneReplicationCheck(base),
			current: func() *DatabaseReplicationCheck {
				item := cloneReplicationCheck(base)
				item.TriggerSource = DatabaseReplicationCheckTriggerBatch
				return item
			}(),
			wantClass: DatabaseReplicationCheckRetentionManual,
			wantAudit: true,
		},
		{
			name:     "manual collection is manual evidence",
			previous: cloneReplicationCheck(base),
			current: func() *DatabaseReplicationCheck {
				item := cloneReplicationCheck(base)
				item.TriggerSource = DatabaseReplicationCheckTriggerManual
				return item
			}(),
			wantClass: DatabaseReplicationCheckRetentionManual,
			wantAudit: true,
		},
		{
			name:      "repeated abnormal sample stays retained without human audit",
			previous:  warningReplicationCheck(base),
			current:   warningReplicationCheck(base),
			wantClass: DatabaseReplicationCheckRetentionAbnormal,
			wantAudit: false,
		},
		{
			name:       "new abnormal state stays in replication evidence",
			previous:   cloneReplicationCheck(base),
			current:    warningReplicationCheck(base),
			wantClass:  DatabaseReplicationCheckRetentionAbnormal,
			wantChange: true,
			wantAudit:  false,
		},
	}
	userCheck := cloneReplicationCheck(base)
	userCheck.OperatorID = 7
	if replicationCheckRetentionClass(userCheck) != DatabaseReplicationCheckRetentionManual || !shouldAuditReplicationCheck(userCheck) {
		t.Fatal("a user-provided automatic trigger suppressed human evidence")
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.current.StateChanged = replicationCheckStateChanged(tc.previous, tc.current)
			tc.current.RetentionClass = replicationCheckRetentionClass(tc.current)
			if tc.current.RetentionClass != tc.wantClass {
				t.Fatalf("retention class = %q, want %q", tc.current.RetentionClass, tc.wantClass)
			}
			if tc.current.StateChanged != tc.wantChange {
				t.Fatalf("state changed = %t, want %t", tc.current.StateChanged, tc.wantChange)
			}
			if got := shouldAuditReplicationCheck(tc.current); got != tc.wantAudit {
				t.Fatalf("should audit = %t, want %t", got, tc.wantAudit)
			}
		})
	}
}

func TestReplicationCheckStateDetectsPostgreSQLReplayPauseWithoutTrackingWALProgress(t *testing.T) {
	previous := &DatabaseReplicationCheck{
		Engine:             DBTypePostgreSQL,
		RoleDetected:       DatabaseReplicationRoleStandby,
		HealthStatus:       DatabaseReplicaHealthHealthy,
		RawStatusJSON:      `{"pg_is_wal_replay_paused":false,"pg_last_wal_replay_lsn":"0/100"}`,
		PGLastWALReplayLSN: "0/100",
	}
	progressed := cloneReplicationCheck(previous)
	progressed.RawStatusJSON = `{"pg_is_wal_replay_paused":false,"pg_last_wal_replay_lsn":"0/200"}`
	progressed.PGLastWALReplayLSN = "0/200"
	if replicationCheckStateChanged(previous, progressed) {
		t.Fatalf("WAL progress alone must not be classified as a state change")
	}
	paused := cloneReplicationCheck(progressed)
	paused.RawStatusJSON = `{"pg_is_wal_replay_paused":true,"pg_last_wal_replay_lsn":"0/200"}`
	if !replicationCheckStateChanged(progressed, paused) {
		t.Fatalf("replay pause must be classified as a state change")
	}
}

func TestCleanupReplicationChecksIsOptInAndBounded(t *testing.T) {
	repo := &retentionTestReplicationCheckRepo{deleteResults: []int64{2, 2, 1}}
	uc := &UseCase{replicationCheckRepo: repo}
	now := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)

	disabled, err := uc.CleanupReplicationChecks(context.Background(), now, ReplicationCheckRetentionPolicy{})
	if err != nil {
		t.Fatalf("disabled cleanup error = %v", err)
	}
	if !disabled.Disabled || len(repo.cleanupRequests) != 0 {
		t.Fatalf("default policy must be disabled: result=%+v calls=%d", disabled, len(repo.cleanupRequests))
	}

	result, err := uc.CleanupReplicationChecks(context.Background(), now, ReplicationCheckRetentionPolicy{
		Enabled:          true,
		RoutineRetention: 48 * time.Hour,
		BatchSize:        2,
		MaxBatches:       3,
	})
	if err != nil {
		t.Fatalf("enabled cleanup error = %v", err)
	}
	if result.ChecksDeleted != 5 || result.CheckBatches != 3 {
		t.Fatalf("result = %+v, want 5 rows across 3 bounded batches", result)
	}
	if len(repo.cleanupRequests) != 3 {
		t.Fatalf("cleanup calls = %d, want 3", len(repo.cleanupRequests))
	}
	wantBefore := now.Add(-48 * time.Hour)
	if !repo.cleanupRequests[0].RoutineBefore.Equal(wantBefore) || repo.cleanupRequests[0].BatchSize != 2 {
		t.Fatalf("cleanup request = %+v, want before=%s batch=2", repo.cleanupRequests[0], wantBefore)
	}
}

func TestReplicationAndRetentionSchedulesAreIndependent(t *testing.T) {
	scheduler := NewReplicationCheckScheduler(&UseCase{}, ReplicationCheckSchedulerOptions{})
	if scheduler.interval != 5*time.Minute || scheduler.staleAfter != 5*time.Minute {
		t.Fatal("replication collection cadence changed")
	}
	capacity := NewCapacityScheduler(&UseCase{}, CapacitySchedulerOptions{})
	if capacity.interval != 6*time.Hour || capacity.retentionInterval != 30*time.Minute {
		t.Fatal("capacity/retention cadence not independent")
	}
}

func cloneReplicationCheck(item *DatabaseReplicationCheck) *DatabaseReplicationCheck {
	copy := *item
	return &copy
}

func warningReplicationCheck(base *DatabaseReplicationCheck) *DatabaseReplicationCheck {
	item := cloneReplicationCheck(base)
	item.HealthStatus = DatabaseReplicaHealthWarning
	item.RiskFlagsJSON = `["复制延迟过大"]`
	return item
}

type retentionTestReplicationCheckRepo struct {
	deleteResults   []int64
	cleanupRequests []DatabaseReplicationCheckCleanupRequest
}

func (r *retentionTestReplicationCheckRepo) Create(context.Context, *DatabaseReplicationCheck) error {
	return nil
}

func (r *retentionTestReplicationCheckRepo) Update(context.Context, *DatabaseReplicationCheck) error {
	return nil
}

func (r *retentionTestReplicationCheckRepo) GetByID(context.Context, uint) (*DatabaseReplicationCheck, error) {
	return nil, gorm.ErrRecordNotFound
}

func (r *retentionTestReplicationCheckRepo) LatestByInstanceID(context.Context, uint) (*DatabaseReplicationCheck, error) {
	return nil, gorm.ErrRecordNotFound
}

func (r *retentionTestReplicationCheckRepo) List(context.Context, *DatabaseReplicationCheckListRequest) ([]*DatabaseReplicationCheck, int64, error) {
	return nil, 0, nil
}

func (r *retentionTestReplicationCheckRepo) DeleteExpiredBatch(_ context.Context, req DatabaseReplicationCheckCleanupRequest) (int64, error) {
	r.cleanupRequests = append(r.cleanupRequests, req)
	if len(r.deleteResults) == 0 {
		return 0, nil
	}
	result := r.deleteResults[0]
	r.deleteResults = r.deleteResults[1:]
	return result, nil
}

func TestRoutinePayloadCompactionPreservesTopologyAndReplay(t *testing.T) {
	raw := map[string]any{"Source_Host": "primary.local", "Source_Port": "3306", "Source_UUID": "source-uuid", "server_uuid": "replica-uuid", "reported_replicas": []any{map[string]any{"Host": "child.local", "Port": 3306}}, "pg_stat_replication": []any{map[string]any{"client_addr": "standby.local"}}, "pg_stat_wal_receiver": map[string]any{"conninfo": "host=primary.local port=5432", "status": "streaming"}, "pg_is_wal_replay_paused": true, "pg_system_identifier": "system-id", "recovery_min_apply_delay": "60s", "Executed_Gtid_Set": strings.Repeat("unneeded-gtid:", 1000)}
	encoded, _ := json.Marshal(raw)
	for _, role := range []string{DatabaseReplicationRoleReplica, DatabaseReplicationRoleStandby} {
		check := &DatabaseReplicationCheck{RetentionClass: DatabaseReplicationCheckRetentionRoutine, RoleDetected: role, RawStatusJSON: string(encoded)}
		before := (&UseCase{}).buildReplicaRelationFromCheck(context.Background(), &DatabaseInstance{}, check)
		apply := replicationCheckApplyState(check)
		compactRoutineReplicationStatus(check)
		after := (&UseCase{}).buildReplicaRelationFromCheck(context.Background(), &DatabaseInstance{}, check)
		if !reflect.DeepEqual(before, after) || apply != replicationCheckApplyState(check) {
			t.Fatalf("compaction changed topology/replay: %+v %+v", before, after)
		}
		if len(check.RawStatusJSON) >= len(encoded) || !strings.Contains(check.RawStatusJSON, "_opshub_compacted") {
			t.Fatal("stable payload not compacted")
		}
		parsed := decodeReplicaRawMap(check.RawStatusJSON)
		if len(topologyRawRows(parsed["reported_replicas"])) != 1 || len(topologyRawRows(parsed["pg_stat_replication"])) != 1 || toString(parsed["server_uuid"]) != "replica-uuid" {
			t.Fatal("topology metrics lost")
		}
	}
	for _, class := range []string{DatabaseReplicationCheckRetentionManual, DatabaseReplicationCheckRetentionAbnormal, DatabaseReplicationCheckRetentionStateChange, DatabaseReplicationCheckRetentionLegacy} {
		check := &DatabaseReplicationCheck{RetentionClass: class, RawStatusJSON: string(encoded)}
		compactRoutineReplicationStatus(check)
		if check.RawStatusJSON != string(encoded) {
			t.Fatalf("changed evidence class %s", class)
		}
	}
}
