package database

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type decliningMergeRepo struct {
	retentionTestReplicationCheckRepo
	previous *DatabaseReplicationCheck
	saved    *DatabaseReplicationCheck
	mergeErr error
}

func (r *decliningMergeRepo) LatestByInstanceID(context.Context, uint) (*DatabaseReplicationCheck, error) {
	return r.previous, nil
}
func (r *decliningMergeRepo) MergeAutomatic(context.Context, *DatabaseReplicationCheck, *DatabaseReplicationCheck) (bool, error) {
	return false, r.mergeErr
}
func (r *decliningMergeRepo) Create(_ context.Context, check *DatabaseReplicationCheck) error {
	r.saved = cloneReplicationCheck(check)
	return nil
}

func TestDeclinedMergeRetainsFullTransitionEvidence(t *testing.T) {
	for _, mergeErr := range []error{nil, errors.New("temporary merge failure")} {
		now := time.Now()
		earlier := now.Add(-time.Minute)
		previous := &DatabaseReplicationCheck{InstanceID: 1, Engine: DBTypeMySQL, RoleDetected: DatabaseReplicationRolePrimary, HealthStatus: DatabaseReplicaHealthHealthy, TriggerSource: DatabaseReplicationCheckTriggerScheduler, CheckedAt: &earlier, RetentionClass: DatabaseReplicationCheckRetentionRoutine}
		repo := &decliningMergeRepo{previous: previous, mergeErr: mergeErr}
		current := *previous
		current.CheckedAt = &now
		current.RawStatusJSON = `{"server_id":1,"diagnostic":"` + strings.Repeat("x", 3000) + `"}`
		uc := &UseCase{replicationCheckRepo: repo}
		if err := uc.persistReplicationCheck(context.Background(), &current); err != nil {
			t.Fatal(err)
		}
		if repo.saved == nil || !repo.saved.StateChanged || repo.saved.RetentionClass != DatabaseReplicationCheckRetentionStateChange || repo.saved.RawStatusJSON != current.RawStatusJSON || repo.saved.FirstRawStatusJSON != current.RawStatusJSON || !strings.Contains(repo.saved.RawStatusJSON, "diagnostic") {
			t.Fatal("a concurrent reference/change or merge error lost full evidence")
		}
	}
}
