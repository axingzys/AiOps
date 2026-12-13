package logpolicy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

const DatabaseHistoryPolicyKey = "database_history_retention_policy"

type DatabaseHistoryPolicy struct {
	CapacityAutoCleanup bool `json:"capacityAutoCleanup"`
	ReplicaAutoCleanup  bool `json:"replicaAutoCleanup"`
	CapacityTrendDays   int  `json:"capacityTrendDays"`
	CapacityDetailDays  int  `json:"capacityDetailDays"`
	ReplicaRoutineDays  int  `json:"replicaRoutineDays"`
	ReplicaEventDays    int  `json:"replicaEventDays"`
	ReplicaLegacyDays   int  `json:"replicaLegacyDays"`
	BatchSize           int  `json:"batchSize"`
	MaxBatches          int  `json:"maxBatches"`
}

func DefaultDatabaseHistoryPolicy() DatabaseHistoryPolicy {
	return DatabaseHistoryPolicy{CapacityTrendDays: 180, CapacityDetailDays: 7, ReplicaRoutineDays: 3, ReplicaEventDays: 90, ReplicaLegacyDays: 30, BatchSize: 500, MaxBatches: 20}
}

func (p DatabaseHistoryPolicy) Validate() error {
	if p.CapacityDetailDays < 1 || p.CapacityTrendDays < p.CapacityDetailDays || p.CapacityTrendDays > 3650 {
		return fmt.Errorf("容量明细保留期应为1天以上，趋势保留期应不少于明细且不超过3650天")
	}
	if p.ReplicaRoutineDays < 1 || p.ReplicaLegacyDays < p.ReplicaRoutineDays || p.ReplicaEventDays < p.ReplicaLegacyDays || p.ReplicaEventDays > 3650 {
		return fmt.Errorf("复制检查保留期应满足1天≤正常样本≤旧健康样本≤事件，最长3650天")
	}
	if p.BatchSize < 100 || p.BatchSize > 5000 || p.MaxBatches < 1 || p.MaxBatches > 100 {
		return fmt.Errorf("清理批大小应为100–5000，单轮批数应为1–100")
	}
	return nil
}

func LoadDatabaseHistoryPolicy(db *gorm.DB) (DatabaseHistoryPolicy, error) {
	p := DefaultDatabaseHistoryPolicy()
	var value string
	if err := db.Table("sys_config").Select("value").Where("`key`=? AND deleted_at IS NULL", DatabaseHistoryPolicyKey).Limit(1).Scan(&value).Error; err != nil {
		return p, err
	}
	if value != "" {
		if err := json.Unmarshal([]byte(value), &p); err != nil {
			return p, fmt.Errorf("数据库历史策略格式错误")
		}
	}
	return p, p.Validate()
}

type HistoryRetentionBucket struct {
	Kind          string    `json:"kind"`
	Table         string    `json:"table"`
	Days          int       `json:"days"`
	Cutoff        time.Time `json:"cutoff"`
	Rows          int64     `json:"rows"`
	ProtectedRows int64     `json:"protectedRows"`
	AutoCleanup   bool      `json:"autoCleanup"`
}

type DatabaseHistoryPreview struct {
	DryRun                   bool                     `json:"dryRun"`
	DeletionExecutionEnabled bool                     `json:"deletionExecutionEnabled"`
	CapacityDeletionEnabled  bool                     `json:"capacityDeletionEnabled"`
	ReplicaDeletionEnabled   bool                     `json:"replicaDeletionEnabled"`
	Policy                   DatabaseHistoryPolicy    `json:"policy"`
	Buckets                  []HistoryRetentionBucket `json:"buckets"`
	TotalRows                int64                    `json:"totalRows"`
	GeneratedAt              time.Time                `json:"generatedAt"`
}

type historyCandidate struct {
	HistoryRetentionBucket
	base  string
	args  []any
	guard string
	join  string
}

const latestCapacityJoin = `JOIN (
 SELECT instance_id, CAST(COALESCE(database_name,'') AS BINARY) AS database_name, MAX(collected_at) AS latest_at
 FROM database_capacity_snapshots WHERE object_type='instance' AND deleted_at IS NULL
 GROUP BY instance_id, CAST(COALESCE(database_name,'') AS BINARY)
) AS latest_complete ON latest_complete.instance_id=c.instance_id AND latest_complete.database_name=CAST(COALESCE(c.database_name,'') AS BINARY)`

const latestReplicaJoin = `JOIN (
 SELECT latest_time.instance_id, latest_time.latest_at, MAX(sample.id) AS latest_id
 FROM (SELECT instance_id, MAX(checked_at) AS latest_at FROM database_replication_checks WHERE deleted_at IS NULL GROUP BY instance_id) latest_time
 JOIN database_replication_checks sample ON sample.instance_id=latest_time.instance_id AND sample.checked_at=latest_time.latest_at AND sample.deleted_at IS NULL
 GROUP BY latest_time.instance_id,latest_time.latest_at
) latest_check ON latest_check.instance_id=c.instance_id`

const recoveredReplicaJoin = `JOIN (
 SELECT instance_id,MAX(checked_at) AS recovered_at FROM database_replication_checks
 WHERE deleted_at IS NULL AND health_status='healthy' AND COALESCE(error_message,'')=''
 AND TRIM(COALESCE(risk_flags_json,'')) IN ('','[]','{}','null') GROUP BY instance_id
) recovered_check ON recovered_check.instance_id=c.instance_id`

const replicaEvidenceGuard = `(latest_check.latest_at>c.checked_at OR (latest_check.latest_at=c.checked_at AND latest_check.latest_id>c.id))
 AND NOT EXISTS (SELECT 1 FROM database_instance_replicas r WHERE r.last_check_id=c.id)
 AND NOT EXISTS (SELECT 1 FROM database_replica_incident_guides g WHERE g.preferred_check_id=c.id)
 AND NOT EXISTS (SELECT 1 FROM database_replica_actions a WHERE a.before_check_id=c.id OR a.after_check_id=c.id)`

// A newer healthy sample proves an old incident has ended. Samples in the
// current unresolved incident, manual/unknown records and live references stay.
const recoveredReplicaGuard = `recovered_check.recovered_at>c.checked_at`

func databaseHistoryCandidates(p DatabaseHistoryPolicy, now time.Time) []historyCandidate {
	makeCandidate := func(kind, table, base, guard, join string, days int, enabled bool) historyCandidate {
		return historyCandidate{HistoryRetentionBucket: HistoryRetentionBucket{Kind: kind, Table: table, Days: days, Cutoff: now.AddDate(0, 0, -days), AutoCleanup: enabled}, base: base, guard: guard, join: join}
	}
	return []historyCandidate{
		makeCandidate("capacity_trend", "database_capacity_snapshots", "c.object_type='instance'", "c.collected_at < latest_complete.latest_at AND NOT EXISTS (SELECT 1 FROM database_instances legacy_scope WHERE legacy_scope.id=c.instance_id AND legacy_scope.db_type IN ('postgresql','opengauss','kingbase') AND COALESCE(c.database_name,'')='')", latestCapacityJoin, p.CapacityTrendDays, p.CapacityAutoCleanup),
		makeCandidate("capacity_detail", "database_capacity_snapshots", "c.object_type IN ('table','schema')", "c.collected_at < latest_complete.latest_at AND NOT EXISTS (SELECT 1 FROM database_instances legacy_scope WHERE legacy_scope.id=c.instance_id AND legacy_scope.db_type IN ('postgresql','opengauss','kingbase') AND COALESCE(c.database_name,'')='')", latestCapacityJoin, p.CapacityDetailDays, p.CapacityAutoCleanup),
		makeCandidate("replica_routine", "database_replication_checks", "c.retention_class='routine'", replicaEvidenceGuard, latestReplicaJoin, p.ReplicaRoutineDays, p.ReplicaAutoCleanup),
		makeCandidate("replica_events", "database_replication_checks", "c.retention_class IN ('abnormal','state_change')", replicaEvidenceGuard+" AND "+recoveredReplicaGuard, latestReplicaJoin+" "+recoveredReplicaJoin, p.ReplicaEventDays, p.ReplicaAutoCleanup),
		makeCandidate("replica_legacy_healthy", "database_replication_checks", `c.retention_class='legacy' AND c.health_status='healthy' AND c.state_changed=0 AND c.operator_id=0
 AND c.trigger_source IN ('scheduler','topology_auto_refresh') AND c.role_detected IN ('primary','replica','standby')
 AND COALESCE(c.error_message,'')='' AND TRIM(COALESCE(c.risk_flags_json,'')) IN ('','[]','{}','null')`, replicaEvidenceGuard, latestReplicaJoin, p.ReplicaLegacyDays, p.ReplicaAutoCleanup),
	}
}

func (b historyCandidate) query(db *gorm.DB, protected bool) *gorm.DB {
	timeColumn := "c.checked_at"
	if b.Table == "database_capacity_snapshots" {
		timeColumn = "c.collected_at"
	}
	q := db.Table(b.Table+" AS c").Where("c.deleted_at IS NULL").Where(b.base).Where(timeColumn+" < ?", b.Cutoff)
	if protected {
		if b.join != "" {
			q = q.Joins(b.join)
		}
		q = q.Where(b.guard)
	}
	return q
}

func PreviewDatabaseHistory(db *gorm.DB, p DatabaseHistoryPolicy, now time.Time) (*DatabaseHistoryPreview, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	r := &DatabaseHistoryPreview{DryRun: true, Policy: p, GeneratedAt: now, DeletionExecutionEnabled: CapacityDeletionEnabled(db) || DeletionEnabled(db), CapacityDeletionEnabled: CapacityDeletionEnabled(db), ReplicaDeletionEnabled: DeletionEnabled(db), Buckets: []HistoryRetentionBucket{}}
	for _, b := range databaseHistoryCandidates(p, now) {
		var expired int64
		if err := b.query(db, false).Count(&expired).Error; err != nil {
			return nil, err
		}
		if expired > 0 {
			if err := b.query(db, true).Count(&b.Rows).Error; err != nil {
				return nil, err
			}
		}
		b.ProtectedRows = expired - b.Rows
		r.TotalRows += b.Rows
		r.Buckets = append(r.Buckets, b.HistoryRetentionBucket)
	}
	return r, nil
}

// RunDatabaseHistoryRetention is scheduler-only. Merely saving days, requesting
// a preview or starting a new release never authorizes deletion.
func RunDatabaseHistoryRetention(db *gorm.DB, now time.Time) (total int64, runErr error) {
	p, err := LoadDatabaseHistoryPolicy(db)
	if err != nil {
		return 0, err
	}
	if (!p.CapacityAutoCleanup || !CapacityDeletionEnabled(db)) && (!p.ReplicaAutoCleanup || !DeletionEnabled(db)) {
		return 0, nil
	}
	defer func() {
		if total == 0 {
			return
		}
		status := 200
		if runErr != nil {
			status = 500
		}
		payload, _ := json.Marshal(map[string]any{"deletedRows": total, "policy": p})
		entry := map[string]any{"created_at": time.Now(), "updated_at": time.Now(), "retention_class": "critical", "module": "database-history", "action": "cleanup", "method": "MAINT", "path": "/internal/retention/database-history", "params": string(payload), "status": status}
		auditCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := db.WithContext(auditCtx).Table("sys_operation_log").Create(entry).Error; err != nil && runErr == nil {
			runErr = fmt.Errorf("清理完成但审计写入失败: %w", err)
		}
	}()
	budget := p.MaxBatches
	for _, b := range databaseHistoryCandidates(p, now) {
		if !b.AutoCleanup || !historyCategoryDeletionEnabled(db, b.Table) {
			continue
		}
		for budget > 0 {
			current, loadErr := LoadDatabaseHistoryPolicy(db)
			if loadErr != nil {
				return total, loadErr
			}
			if current != p || !historyCategoryDeletionEnabled(db, b.Table) {
				return total, nil
			}
			var ids []uint64
			if err := b.query(db, true).Select("c.id").Order("c.id").Limit(p.BatchSize).Scan(&ids).Error; err != nil {
				return total, err
			}
			if len(ids) == 0 {
				break
			}
			if !historyCategoryDeletionEnabled(db, b.Table) {
				return total, nil
			}
			// Re-check all eligibility/evidence conditions in the DELETE. A new
			// reference or reclassification between selection and deletion wins.
			q := b.query(db, true).Where("c.id IN ?", ids)
			stmt := q.Session(&gorm.Session{DryRun: true}).Distinct("c.id").Find(&[]uint64{}).Statement
			// DISTINCT forces materialization of this derived table, avoiding
			// MySQL error 1093 while rechecking guards in the DELETE statement.
			sqlText := stmt.SQL.String()
			if !strings.HasPrefix(sqlText, "SELECT DISTINCT") {
				return total, fmt.Errorf("清理候选SQL格式异常")
			}
			result := db.Exec("DELETE FROM "+b.Table+" WHERE id IN (SELECT id FROM ("+sqlText+") AS eligible_history)", stmt.Vars...)
			if result.Error != nil {
				return total, result.Error
			}
			total += result.RowsAffected
			budget--
			if len(ids) < p.BatchSize {
				break
			}
		}
	}
	return total, nil
}

func historyCategoryDeletionEnabled(db *gorm.DB, table string) bool {
	if table == "database_capacity_snapshots" {
		return CapacityDeletionEnabled(db)
	}
	return DeletionEnabled(db)
}
