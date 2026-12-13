package logpolicy

import (
	"fmt"

	"gorm.io/gorm"
)

// ApplicationChecksLatestOnlyKey authorizes pruning this one snapshot table.
// It is independent of the global gate and never prunes incidents or reports.
const ApplicationChecksLatestOnlyKey = "log_retention_application_checks_latest_only"

func ApplicationChecksLatestOnlyEnabled(db *gorm.DB) bool {
	if db == nil {
		return false
	}
	var value string
	err := db.Table("sys_config").Select("value").Where("`key` = ? AND deleted_at IS NULL", ApplicationChecksLatestOnlyKey).Limit(1).Scan(&value).Error
	return err == nil && value == "true"
}

// Select current keepers by checked_at and ID, not MAX(id): live evaluation
// overwrites its retained row. A new revision replaces the same rule's result.
// The correlated lookup uses (rule_id,checked_at); it does not group all history
// again for every small deletion batch. Include the fixed leading rule_id in
// ORDER BY: MySQL otherwise filesorts each correlated lookup despite this index.
// Frozen ID limits protect later inserts.
func latestApplicationCheckQuery(db *gorm.DB, maxID uint64) (*gorm.DB, error) {
	var keep []uint64
	err := db.Raw(`SELECT c.id FROM application_log_rules r
 JOIN application_log_checks c ON c.id=(SELECT newest.id FROM application_log_checks newest
 WHERE newest.rule_id=r.id AND newest.id<=? ORDER BY newest.rule_id DESC,newest.checked_at DESC,newest.id DESC LIMIT 1)
 WHERE r.deleted_at IS NULL`, maxID).Scan(&keep).Error
	if err != nil {
		return nil, err
	}
	q := db.Table("application_log_checks AS c").Where("c.id<=?", maxID)
	if len(keep) > 0 {
		q = q.Where("c.id NOT IN ?", keep)
	}
	return q, nil
}

// Recheck at DELETE execution too: an operator or a mixed-version writer may
// promote a previously selected row after the fast candidate scan. Keep the
// lookup bounded to this plan's IDs and use ID to break equal-time ties.
func guardLatestApplicationCheckDelete(q *gorm.DB, maxID uint64) *gorm.DB {
	return q.Where(`(NOT EXISTS (SELECT 1 FROM application_log_rules r WHERE r.id=c.rule_id AND r.deleted_at IS NULL)
 OR c.id<>COALESCE((SELECT newest.id FROM application_log_checks newest
 WHERE newest.rule_id=c.rule_id AND newest.id<=? ORDER BY newest.rule_id DESC,newest.checked_at DESC,newest.id DESC LIMIT 1),0))`, maxID)
}

// PruneLatestApplicationChecks is bounded and restartable. Recheck the dedicated
// gate and live keepers for every batch; selected IDs alone never authorize a
// later DELETE. Evaluation only updates the newest row while holding its rule
// lock, so it never turns an older deletion candidate into the current result.
func PruneLatestApplicationChecks(db *gorm.DB, batchSize, maxBatches int) (int64, error) {
	if batchSize < 1 || batchSize > 5000 || maxBatches < 1 || maxBatches > 20 {
		return 0, fmt.Errorf("invalid application check retention budget")
	}
	if err := db.Statement.Context.Err(); err != nil {
		return 0, err
	}
	if !ApplicationChecksLatestOnlyEnabled(db) {
		return 0, nil
	}
	var maxID uint64
	if err := db.Table("application_log_checks").Select("COALESCE(MAX(id),0)").Scan(&maxID).Error; err != nil {
		return 0, err
	}
	var deleted int64
	for i := 0; i < maxBatches; i++ {
		if err := db.Statement.Context.Err(); err != nil {
			return deleted, err
		}
		if !ApplicationChecksLatestOnlyEnabled(db) {
			return deleted, db.Statement.Context.Err()
		}
		q, err := latestApplicationCheckQuery(db, maxID)
		if err != nil {
			return deleted, err
		}
		var ids []uint64
		if err := q.Select("c.id").Order("c.id").Limit(batchSize).Scan(&ids).Error; err != nil {
			return deleted, err
		}
		if len(ids) == 0 {
			break
		}
		q, err = latestApplicationCheckQuery(db, maxID)
		if err != nil {
			return deleted, err
		}
		if !ApplicationChecksLatestOnlyEnabled(db) {
			return deleted, db.Statement.Context.Err()
		}
		stmt := guardLatestApplicationCheckDelete(q, maxID).Where("c.id IN ?", ids).Session(&gorm.Session{DryRun: true}).Select("c.id").Find(&[]uint64{}).Statement
		result := db.Exec("DELETE FROM application_log_checks WHERE id IN (SELECT id FROM ("+stmt.SQL.String()+") latest_check_candidates)", stmt.Vars...)
		if result.Error != nil {
			return deleted, result.Error
		}
		deleted += result.RowsAffected
	}
	return deleted, nil
}
