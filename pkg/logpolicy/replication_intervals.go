package logpolicy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Interval plans carry IDs and hashes, never copies of raw database evidence.
// The first sample is immutable; the last sample folds only the interior tail.
type ReplicationInterval struct {
	InstanceID uint64   `json:"instanceId"`
	IDs        []uint64 `json:"ids"`
	BeforeHash string   `json:"beforeHash"`
	AfterHash  string   `json:"afterHash"`
}

type replicationIntervalSample struct {
	ID                     uint64
	InstanceID             uint64
	ReplicaID              uint64
	Engine                 string
	RoleDetected           string
	SourceInstanceID       uint64
	ReplicaIORunning       string
	ReplicaSQLRunning      string
	ConfiguredDelaySeconds int
	HealthStatus           string
	RiskFlagsJSON          string
	RawStatusJSON          string
	CheckedAt              *time.Time
	ErrorMessage           string
	TriggerSource          string
	OperatorID             uint64
	OperatorName           string
	RetentionClass         string
	StateChanged           bool
	FirstCheckedAt         *time.Time
	RepeatCount            uint64
	FirstRawStatusJSON     string
	UpdatedAt              time.Time
	DeletedAt              *time.Time
}

func (replicationIntervalSample) TableName() string { return "database_replication_checks" }

func replicaIntervalHash(rows []replicationIntervalSample) string {
	raw, _ := json.Marshal(rows)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

func replicaIntervalState(s replicationIntervalSample) (string, bool) {
	if s.DeletedAt != nil || s.CheckedAt == nil || s.OperatorID != 0 || (s.TriggerSource != "scheduler" && s.TriggerSource != "topology_auto_refresh") {
		return "", false
	}
	if s.RetentionClass != "legacy" && s.RetentionClass != "abnormal" && s.RetentionClass != "state_change" {
		return "", false
	}
	if s.HealthStatus == "healthy" && s.ErrorMessage == "" && (s.RiskFlagsJSON == "" || s.RiskFlagsJSON == "[]" || s.RiskFlagsJSON == "{}" || s.RiskFlagsJSON == "null") {
		return "", false
	}
	var raw map[string]json.RawMessage
	if s.RawStatusJSON != "" && (json.Unmarshal([]byte(s.RawStatusJSON), &raw) != nil || raw == nil) {
		return "", false
	}
	config := make(map[string]json.RawMessage)
	for _, key := range []string{"Source_Host", "Master_Host", "Source_Port", "Master_Port", "Source_UUID", "Master_UUID", "Channel_Name", "channel_name", "server_id", "server_uuid", "read_only", "super_read_only", "gtid_mode", "log_bin", "recovery_min_apply_delay", "pg_system_identifier", "pg_is_wal_replay_paused", "pg_stat_wal_receiver"} {
		if v, ok := raw[key]; ok {
			config[key] = v
		}
	}
	// Preserve exact error and risk identities. A changed error is a boundary;
	// continuously advancing lag/LSN counters are not a new incident by themselves.
	key, _ := json.Marshal([]any{s.Engine, s.RoleDetected, s.ReplicaID, s.SourceInstanceID, s.ReplicaIORunning, s.ReplicaSQLRunning, s.ConfiguredDelaySeconds, s.HealthStatus, s.ErrorMessage, s.RiskFlagsJSON, config})
	return string(key), true
}

const replicaIntervalEvidenceGuard = `NOT EXISTS (SELECT 1 FROM database_instance_replicas r WHERE r.last_check_id=database_replication_checks.id)
 AND NOT EXISTS (SELECT 1 FROM database_replica_incident_guides g WHERE g.preferred_check_id=database_replication_checks.id)
 AND NOT EXISTS (SELECT 1 FROM database_replica_actions a WHERE a.before_check_id=database_replication_checks.id OR a.after_check_id=database_replication_checks.id)`

func replicaIntervalProtectedIDs(db *gorm.DB) (map[uint64]bool, error) {
	ids := make(map[uint64]bool)
	// Include deleted governance rows: historical references remain evidence.
	for _, query := range []string{
		"SELECT last_check_id FROM database_instance_replicas WHERE last_check_id>0",
		"SELECT preferred_check_id FROM database_replica_incident_guides WHERE preferred_check_id>0",
		"SELECT before_check_id FROM database_replica_actions WHERE before_check_id>0 UNION SELECT after_check_id FROM database_replica_actions WHERE after_check_id>0",
		`SELECT id FROM (SELECT id,ROW_NUMBER() OVER(PARTITION BY instance_id ORDER BY checked_at DESC,id DESC) rank_no FROM database_replication_checks WHERE deleted_at IS NULL) latest WHERE rank_no=1`,
	} {
		var found []uint64
		if err := db.Raw(query).Scan(&found).Error; err != nil {
			return nil, err
		}
		for _, id := range found {
			ids[id] = true
		}
	}
	return ids, nil
}

func foldedReplicaTail(rows []replicationIntervalSample) replicationIntervalSample {
	last := rows[len(rows)-1]
	first := rows[1] // rows[0] stays unchanged as the original incident boundary.
	last.FirstCheckedAt = first.FirstCheckedAt
	if last.FirstCheckedAt == nil {
		last.FirstCheckedAt = first.CheckedAt
	}
	last.FirstRawStatusJSON = first.FirstRawStatusJSON
	if last.FirstRawStatusJSON == "" {
		last.FirstRawStatusJSON = first.RawStatusJSON
	}
	last.RepeatCount = 0
	for _, s := range rows[1:] {
		last.RepeatCount += max(uint64(1), s.RepeatCount)
	}
	return last
}

func previewReplicationIntervals(db *gorm.DB, p *MaintenancePlan) error {
	protected, err := replicaIntervalProtectedIDs(db)
	if err != nil {
		return err
	}
	var stats struct {
		MaxID      uint64
		StoredRows int64
	}
	if err := db.Table("database_replication_checks").Select("COALESCE(MAX(id),0) max_id,COUNT(*) stored_rows").Scan(&stats).Error; err != nil {
		return err
	}
	b := MaintenanceBucket{Kind: "replica_intervals", Table: "database_replication_checks", MaxID: stats.MaxID, StoredRows: stats.StoredRows}
	cutoff := p.GeneratedAt.Add(-30 * time.Minute)
	var run []replicationIntervalSample
	var key string
	flush := func() {
		if len(run) >= 3 {
			after := []replicationIntervalSample{run[0], foldedReplicaTail(run)}
			part := ReplicationInterval{InstanceID: run[0].InstanceID, BeforeHash: replicaIntervalHash(run), AfterHash: replicaIntervalHash(after)}
			for _, s := range run {
				part.IDs = append(part.IDs, s.ID)
			}
			p.ReplicaIntervals = append(p.ReplicaIntervals, part)
			b.EligibleRows += int64(len(run) - 2)
		}
		run = nil
		key = ""
	}
	// Stream the historical scan; at most 500 samples/raw payloads stay in memory.
	rows, err := db.Model(&replicationIntervalSample{}).Where("id<=?", stats.MaxID).Order("instance_id,checked_at,id").Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var s replicationIntervalSample
		if err := db.ScanRows(rows, &s); err != nil {
			return err
		}
		state, eligible := replicaIntervalState(s)
		if !eligible || protected[s.ID] || !s.CheckedAt.Before(cutoff) {
			flush()
			continue
		}
		if len(run) > 0 {
			previous := run[len(run)-1]
			start := s.FirstCheckedAt
			if start == nil {
				start = s.CheckedAt
			}
			if s.InstanceID != previous.InstanceID || state != key || s.StateChanged || start.Before(*previous.CheckedAt) {
				flush()
			}
		}
		key = state
		run = append(run, s)
		if len(run) == 500 {
			flush()
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	flush()
	p.Buckets = []MaintenanceBucket{b}
	return nil
}

func PreviewReplicationIntervalMaintenance(db *gorm.DB, now time.Time) (*MaintenancePlan, error) {
	return previewMaintenance(db, now, "replica_intervals")
}

func runReplicationIntervalMaintenance(db *gorm.DB, p MaintenancePlan, maxBatches int, pause time.Duration) (r MaintenanceResult, runErr error) {
	r.Kind = "replica_intervals"
	for _, part := range p.ReplicaIntervals {
		if r.Batches >= maxBatches {
			break
		}
		if len(part.IDs) < 3 || len(part.IDs) > 500 {
			return r, fmt.Errorf("invalid replication interval size")
		}
		for _, id := range part.IDs {
			if id > p.Buckets[0].MaxID {
				return r, fmt.Errorf("interval exceeds frozen boundary")
			}
		}
		var committed int64
		err := db.Transaction(func(tx *gorm.DB) error {
			var current []replicationIntervalSample
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id IN ?", part.IDs).Order("instance_id,checked_at,id").Find(&current).Error; err != nil {
				return err
			}
			if len(current) == 2 && replicaIntervalHash(current) == part.AfterHash {
				return nil
			}
			if len(current) != len(part.IDs) || replicaIntervalHash(current) != part.BeforeHash {
				return fmt.Errorf("replication interval changed; create a new plan")
			}
			protected, err := replicaIntervalProtectedIDs(tx)
			if err != nil {
				return err
			}
			for _, s := range current {
				if protected[s.ID] {
					return nil
				}
			}
			first, last := current[0], current[len(current)-1]
			var inserted int64
			if err := tx.Model(&replicationIntervalSample{}).Where("instance_id=? AND deleted_at IS NULL AND (checked_at,id)>=(?,?) AND (checked_at,id)<=(?,?) AND id NOT IN ?", part.InstanceID, first.CheckedAt, first.ID, last.CheckedAt, last.ID, part.IDs).Count(&inserted).Error; err != nil {
				return err
			}
			if inserted > 0 {
				return fmt.Errorf("replication interval gained a sample; create a new plan")
			}
			folded := foldedReplicaTail(current)
			update := tx.Model(&replicationIntervalSample{}).Where("id=?", last.ID).Where(replicaIntervalEvidenceGuard).UpdateColumns(map[string]any{"first_checked_at": folded.FirstCheckedAt, "first_raw_status_json": folded.FirstRawStatusJSON, "repeat_count": folded.RepeatCount})
			if update.Error != nil {
				return update.Error
			}
			if update.RowsAffected != 1 {
				return fmt.Errorf("replication interval keeper acquired a reference")
			}
			interior := part.IDs[1 : len(part.IDs)-1]
			deleted := tx.Where("id IN ?", interior).Where(replicaIntervalEvidenceGuard).Delete(&replicationIntervalSample{})
			if deleted.Error != nil {
				return deleted.Error
			}
			if deleted.RowsAffected != int64(len(interior)) {
				return fmt.Errorf("replication interval acquired a reference")
			}
			// Assert the surviving endpoints are exactly what the frozen plan
			// promised; a failure rolls back both the fold and every deletion.
			var kept []replicationIntervalSample
			if err := tx.Where("id IN ?", []uint64{first.ID, last.ID}).Order("instance_id,checked_at,id").Find(&kept).Error; err != nil {
				return err
			}
			if replicaIntervalHash(kept) != part.AfterHash {
				return fmt.Errorf("replication interval evidence mismatch")
			}
			committed = deleted.RowsAffected
			return nil
		})
		if err != nil {
			return r, err
		}
		r.DeletedRows += committed
		r.Batches++
		if pause > 0 {
			select {
			case <-db.Statement.Context.Done():
				return r, db.Statement.Context.Err()
			case <-time.After(pause):
			}
		}
	}
	return r, nil
}
