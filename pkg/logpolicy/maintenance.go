package logpolicy

// Explicit operator maintenance is separate from scheduled retention. A frozen
// preview authorizes one kind at a time; it never changes the automatic gates.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

type MaintenanceBucket struct {
	Kind         string `json:"kind"`
	Table        string `json:"table"`
	MaxID        uint64 `json:"maxId"`
	StoredRows   int64  `json:"storedRows"`
	EligibleRows int64  `json:"eligibleRows"`
}

type MaintenancePlan struct {
	Version                     int                   `json:"version"`
	Database                    string                `json:"database"`
	ServerUUID                  string                `json:"serverUuid"`
	GeneratedAt                 time.Time             `json:"generatedAt"`
	Policy                      DatabaseHistoryPolicy `json:"policy"`
	Buckets                     []MaintenanceBucket   `json:"buckets"`
	ApplicationChecksLatestOnly bool                  `json:"applicationChecksLatestOnly,omitempty"`
	ReplicaIntervals            []ReplicationInterval `json:"replicaIntervals,omitempty"`
}

func (p MaintenancePlan) Digest() string {
	b, _ := json.Marshal(p)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

const successfulTransportAudit = `c.method='POST' AND c.status=204 AND COALESCE(c.error_msg,'')='' AND c.retention_class<>'critical'
 AND c.path REGEXP '^/api/v1/public/application-logs/[1-9][0-9]*/(push|heartbeat)$'`

const successfulAutomaticQuery = `c.deleted_at IS NULL AND c.operator_id=0
 AND BINARY c.operator_name='system-replication-scheduler' AND c.audit_action='replica_check_run'
 AND c.sql_type='REPLICATION_CHECK' AND c.sql_text='replication status check'
 AND c.risk_level='low' AND c.status='success' AND COALESCE(c.error_message,'')=''
 AND (COALESCE(c.reason,'')='' OR c.reason='trigger=scheduler retention=routine state_changed=false')`

func maintenanceQuery(db *gorm.DB, p MaintenancePlan, b MaintenanceBucket) (*gorm.DB, error) {
	for _, h := range databaseHistoryCandidates(p.Policy, p.GeneratedAt) {
		if h.Kind == b.Kind && h.Table == b.Table {
			q := h.query(db, true).Where("c.id<=?", b.MaxID)
			if b.Table == "database_replication_checks" {
				q = q.Where("c.operator_id=0 AND c.trigger_source IN ('scheduler','topology_auto_refresh')")
			}
			return q, nil
		}
	}
	q := db.Table(b.Table+" AS c").Where("c.id<=?", b.MaxID)
	switch {
	case b.Kind == NginxConfigEvents && b.Table == "nginx_security_events",
		(b.Kind == NginxConfigFlags || b.Kind == NginxMachineFacts) && b.Table == "nginx_fact_access_logs":
		q, err := nginxHistoricalQuery(db, b.Kind)
		if err != nil {
			return nil, err
		}
		return q.Where("c.id<=?", b.MaxID), nil
	case b.Kind == "security_generic" && b.Table == "nginx_security_events":
		return GenericSecurityQuery(db).Where("c.id<=?", b.MaxID), nil
	case b.Kind == "legacy_covered" && b.Table == "nginx_access_logs":
		return q.Where(`c.raw_hash<>'' AND EXISTS (SELECT 1 FROM nginx_fact_access_logs f
 WHERE f.source_id=c.source_id AND f.raw_hash=c.raw_hash)`), nil
	case b.Kind == "audit_transport" && b.Table == "sys_operation_log":
		return q.Where(successfulTransportAudit), nil
	case b.Kind == "application_checks" && b.Table == "application_log_checks":
		if p.ApplicationChecksLatestOnly {
			return latestApplicationCheckQuery(db, b.MaxID)
		}
		return q.Joins(`JOIN (SELECT rule_id,revision,MAX(checked_at) latest_at FROM application_log_checks
 WHERE id<=? GROUP BY rule_id,revision) latest ON latest.rule_id=c.rule_id AND latest.revision=c.revision`, b.MaxID).
			Where("c.checked_at<? AND c.checked_at<latest.latest_at AND c.status='normal' AND COALESCE(c.error,'')=''", p.GeneratedAt.AddDate(0, 0, -7)), nil
	case b.Kind == "automatic_query_success" && b.Table == "database_query_audits":
		// Keep all failed/unknown/manual queries and state-change evidence. Keep
		// the first and last success per instance as well as the recent window.
		join := strings.ReplaceAll(successfulAutomaticQuery, "c.", "a.")
		return q.Joins(`JOIN (SELECT a.instance_id,MIN(a.id) first_id,MAX(a.id) last_id
 FROM database_query_audits a WHERE `+join+` AND a.id<=? GROUP BY a.instance_id) boundary ON boundary.instance_id=c.instance_id`, b.MaxID).
			Where(successfulAutomaticQuery).Where("c.created_at<? AND c.id<>boundary.first_id AND c.id<>boundary.last_id", p.GeneratedAt.AddDate(0, 0, -7)), nil
	default:
		return nil, fmt.Errorf("unknown maintenance kind/table: %s/%s", b.Kind, b.Table)
	}
}

func PreviewMaintenance(db *gorm.DB, now time.Time) (*MaintenancePlan, error) {
	return previewMaintenance(db, now, "")
}

// PreviewLatestApplicationCheckMaintenance is explicitly scoped to the one
// snapshot table. It neither enables scheduling nor previews other log tables.
func PreviewLatestApplicationCheckMaintenance(db *gorm.DB, now time.Time) (*MaintenancePlan, error) {
	return previewMaintenance(db, now, "application_checks")
}

func PreviewGenericSecurityMaintenance(db *gorm.DB, now time.Time) (*MaintenancePlan, error) {
	return previewMaintenance(db, now, "security_generic")
}

func previewMaintenance(db *gorm.DB, now time.Time, scope string) (*MaintenancePlan, error) {
	db = db.Session(&gorm.Session{NewDB: true})
	p := &MaintenancePlan{Version: 1, GeneratedAt: now.UTC(), ApplicationChecksLatestOnly: scope == "application_checks"}
	var identity struct{ Database, ServerUUID string }
	if err := db.Raw("SELECT DATABASE() AS `database`,@@server_uuid AS server_uuid").Scan(&identity).Error; err != nil {
		return nil, err
	}
	p.Database = identity.Database
	p.ServerUUID = identity.ServerUUID
	var err error
	p.Policy, err = LoadDatabaseHistoryPolicy(db)
	if err != nil {
		return nil, err
	}
	if scope == "replica_intervals" {
		if err := previewReplicationIntervals(db, p); err != nil {
			return nil, err
		}
		return p, nil
	} else if scope == "application_checks" {
		p.Buckets = []MaintenanceBucket{{Kind: "application_checks", Table: "application_log_checks"}}
	} else if scope == "security_generic" {
		p.Buckets = []MaintenanceBucket{{Kind: "security_generic", Table: "nginx_security_events"}}
	} else if scope == NginxConfigEvents {
		p.Buckets = []MaintenanceBucket{{Kind: scope, Table: "nginx_security_events"}}
	} else if scope == NginxConfigFlags || scope == NginxMachineFacts {
		p.Buckets = []MaintenanceBucket{{Kind: scope, Table: "nginx_fact_access_logs"}}
	} else {
		for _, h := range databaseHistoryCandidates(p.Policy, p.GeneratedAt) {
			p.Buckets = append(p.Buckets, MaintenanceBucket{Kind: h.Kind, Table: h.Table})
		}
		if db.Migrator().HasTable("nginx_access_logs") {
			p.Buckets = append(p.Buckets, MaintenanceBucket{Kind: "legacy_covered", Table: "nginx_access_logs"})
		}
		p.Buckets = append(p.Buckets,
			MaintenanceBucket{Kind: "audit_transport", Table: "sys_operation_log"},
			MaintenanceBucket{Kind: "application_checks", Table: "application_log_checks"},
			MaintenanceBucket{Kind: "automatic_query_success", Table: "database_query_audits"})
	}
	for i := range p.Buckets {
		b := &p.Buckets[i]
		var stats struct {
			MaxID      uint64
			StoredRows int64
		}
		if err := db.Table(b.Table).Select("COALESCE(MAX(id),0) AS max_id,COUNT(*) AS stored_rows").Scan(&stats).Error; err != nil {
			return nil, err
		}
		b.MaxID = stats.MaxID
		b.StoredRows = stats.StoredRows
		q, err := maintenanceQuery(db, *p, *b)
		if err != nil {
			return nil, err
		}
		if err = q.Count(&b.EligibleRows).Error; err != nil {
			return nil, err
		}
	}
	return p, nil
}

type MaintenanceResult struct {
	Kind          string `json:"kind"`
	DeletedRows   int64  `json:"deletedRows"`
	CorrectedRows int64  `json:"correctedRows,omitempty"`
	Batches       int    `json:"batches"`
	RemainingRows *int64 `json:"remainingRows"`
}

// RunMaintenance must only be invoked by the standalone operator CLI, after an
// explicit digest approval. It is intentionally not registered as an HTTP API
// or scheduler. Each DELETE rechecks live evidence and the frozen ID boundary.
func RunMaintenance(db, auditDB *gorm.DB, p MaintenancePlan, kind, digest string, batchSize, maxBatches int, pause time.Duration) (r MaintenanceResult, runErr error) {
	db = db.Session(&gorm.Session{NewDB: true})
	r.Kind = kind
	if auditDB == nil {
		return r, fmt.Errorf("independent audit database required")
	}
	if p.Version != 1 || digest == "" || digest != p.Digest() {
		return r, fmt.Errorf("maintenance preview digest mismatch")
	}
	if err := p.Policy.Validate(); err != nil {
		return r, err
	}
	if batchSize < 100 || batchSize > 5000 || maxBatches < 1 || maxBatches > 10000 || pause < 0 {
		return r, fmt.Errorf("invalid maintenance budget")
	}
	if time.Since(p.GeneratedAt) > 24*time.Hour || p.GeneratedAt.After(time.Now().Add(time.Minute)) {
		return r, fmt.Errorf("preview expired or in future")
	}
	var identity struct{ Database, ServerUUID string }
	if err := db.Raw("SELECT DATABASE() AS `database`,@@server_uuid AS server_uuid").Scan(&identity).Error; err != nil {
		return r, err
	}
	if identity.Database != p.Database || identity.ServerUUID != p.ServerUUID {
		return r, fmt.Errorf("preview database identity mismatch")
	}
	current, err := LoadDatabaseHistoryPolicy(db)
	if err != nil {
		return r, err
	}
	if current != p.Policy {
		return r, fmt.Errorf("retention policy changed; create a new preview")
	}
	var bucket *MaintenanceBucket
	for i := range p.Buckets {
		if p.Buckets[i].Kind == kind {
			if bucket != nil {
				return r, fmt.Errorf("duplicate maintenance kind")
			}
			bucket = &p.Buckets[i]
		}
	}
	if bucket == nil {
		return r, fmt.Errorf("kind absent from preview")
	}
	if p.ApplicationChecksLatestOnly && (kind != "application_checks" || len(p.Buckets) != 1) {
		return r, fmt.Errorf("latest application check plan must target only application_checks")
	}
	if kind == "legacy_covered" {
		return r, fmt.Errorf("legacy retirement requires separate coverage and reader verification; bounded executor does not truncate")
	}
	if bucket.EligibleRows < 0 {
		return r, fmt.Errorf("invalid preview row budget")
	}
	if kind == "replica_intervals" {
		if len(p.Buckets) != 1 || bucket.Table != "database_replication_checks" {
			return r, fmt.Errorf("replication compression must be scoped to one table")
		}
		var expected int64
		seen := make(map[uint64]bool)
		for _, part := range p.ReplicaIntervals {
			expected += int64(len(part.IDs) - 2)
			for _, id := range part.IDs {
				if seen[id] {
					return r, fmt.Errorf("overlapping replication intervals")
				}
				seen[id] = true
			}
		}
		if expected != bucket.EligibleRows {
			return r, fmt.Errorf("replication compression budget mismatch")
		}
	} else if _, err := maintenanceQuery(db, p, *bucket); err != nil {
		return r, err
	}
	defer func() {
		if r.DeletedRows == 0 && r.CorrectedRows == 0 {
			return
		}
		status := 200
		if runErr != nil {
			status = 500
		}
		payload, _ := json.Marshal(map[string]any{"planDigest": digest, "kind": kind, "deletedRows": r.DeletedRows, "correctedRows": r.CorrectedRows, "maxId": bucket.MaxID, "cutoffBase": p.GeneratedAt})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// A canceled SQL driver closes its dedicated work connection. Use a
		// separate pool connection to record already committed batches.
		err := auditDB.WithContext(ctx).Table("sys_operation_log").Create(map[string]any{"created_at": time.Now(), "updated_at": time.Now(), "retention_class": "critical", "module": "storage-maintenance", "action": "cleanup", "method": "MAINT", "path": "/internal/maintenance/storage", "params": string(payload), "status": status}).Error
		if err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("cleanup committed but audit failed: %w", err))
		}
	}()
	if kind == "replica_intervals" {
		return runReplicationIntervalMaintenance(db, p, maxBatches, pause)
	}
	var lastID uint64
	for r.Batches < maxBatches && r.DeletedRows+r.CorrectedRows < bucket.EligibleRows {
		current, err = LoadDatabaseHistoryPolicy(db)
		if err != nil {
			return r, err
		}
		if current != p.Policy {
			return r, fmt.Errorf("retention policy changed during maintenance")
		}
		q, err := maintenanceQuery(db, p, *bucket)
		if err != nil {
			return r, err
		}
		var ids []uint64
		limit := min(batchSize, int(bucket.EligibleRows-r.DeletedRows-r.CorrectedRows))
		pageEnd := uint64(0)
		if kind == NginxMachineFacts || kind == NginxConfigFlags {
			// Anti-joins can force MySQL to sort the entire remaining table
			// before LIMIT. Bound the primary-key page before applying evidence
			// checks, so each pass scans at most batchSize physical rows.
			var page []uint64
			if err = db.Table(bucket.Table).Where("id>? AND id<=?", lastID, bucket.MaxID).Order("id").Limit(batchSize).Pluck("id", &page).Error; err != nil {
				return r, err
			}
			if len(page) == 0 {
				break
			}
			pageEnd = page[len(page)-1]
			if err = q.Where("c.id IN ?", page).Select("c.id").Order("c.id").Limit(limit).Scan(&ids).Error; err != nil {
				return r, err
			}
			if len(ids) == 0 {
				lastID = pageEnd
				continue
			}
		} else if err = q.Where("c.id>?", lastID).Select("c.id").Order("c.id").Limit(limit).Scan(&ids).Error; err != nil {
			return r, err
		}
		if len(ids) == 0 {
			break
		}
		q, err = maintenanceQuery(db, p, *bucket)
		if err != nil {
			return r, err
		}
		if p.ApplicationChecksLatestOnly {
			q = guardLatestApplicationCheckDelete(q, bucket.MaxID)
		}
		stmt := q.Where("c.id IN ?", ids).Session(&gorm.Session{DryRun: true}).Distinct("c.id").Find(&[]uint64{}).Statement
		if !strings.HasPrefix(stmt.SQL.String(), "SELECT DISTINCT") {
			return r, fmt.Errorf("unexpected candidate statement")
		}
		operation := "DELETE FROM " + bucket.Table
		if kind == NginxConfigFlags {
			operation = "UPDATE " + bucket.Table + " SET security_event_type='',include_in_security_stats=0"
		}
		result := db.Exec(operation+" WHERE id IN (SELECT id FROM ("+stmt.SQL.String()+") eligible_maintenance)", stmt.Vars...)
		if result.Error != nil {
			return r, result.Error
		}
		if kind == NginxConfigFlags {
			r.CorrectedRows += result.RowsAffected
		} else {
			r.DeletedRows += result.RowsAffected
		}
		r.Batches++
		lastID = ids[len(ids)-1]
		if pageEnd > lastID {
			lastID = pageEnd
		}
		if pause > 0 {
			select {
			case <-db.Statement.Context.Done():
				return r, db.Statement.Context.Err()
			case <-time.After(pause):
			}
		}
	}
	q, err := maintenanceQuery(db, p, *bucket)
	if err != nil {
		return r, err
	}
	var remaining int64
	err = q.Count(&remaining).Error
	if err == nil {
		r.RemainingRows = &remaining
	}
	return r, err
}
