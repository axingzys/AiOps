package repository

import (
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
	"strings"
	"sync"
	"time"
)

const FlatAccessHistoryTable = "nginx_fact_access_view_v1"

func historyFilters(query *gorm.DB, prefix string, sourceID uint, start, end *time.Time, filters map[string]interface{}) *gorm.DB {
	query = query.Where(prefix+"source_id = ?", sourceID)
	if start != nil {
		query = query.Where(prefix+"timestamp >= ?", *start)
	}
	if end != nil {
		query = query.Where(prefix+"timestamp <= ?", *end)
	}
	for _, item := range []struct{ key, column string }{{"remoteAddr", "remote_addr"}, {"uri", "uri"}, {"host", "host"}} {
		if v, ok := filters[item.key].(string); ok && v != "" {
			query = query.Where(prefix+item.column+" LIKE ?", "%"+v+"%")
		}
	}
	if method, ok := filters["method"].(string); ok && method != "" {
		query = query.Where(prefix+"method = ?", method)
	}
	if status, ok := filters["status"].(int); ok && status != 0 {
		if status > 0 && status < 10 {
			query = query.Where(prefix+"status >= ? AND "+prefix+"status < ?", status*100, (status+1)*100)
		} else {
			query = query.Where(prefix+"status = ?", status)
		}
	}
	return query
}

// Count narrow physical rows and bound each page branch before UNION. A wide
// unbounded UNION view otherwise materializes the complete history before LIMIT.
func (r *NginxRepository) listUnifiedAccessLogs(sourceID uint, page, size int, start, end *time.Time, filters map[string]interface{}) ([]model.NginxAccessLog, int64, bool, error) {
	page = max(page, 1)
	size = max(size, 1)
	facts := historyFilters(r.db.Table(FlatAccessHistoryTable), "", sourceID, start, end, filters)
	legacyEnabled, err := LegacyHistoryReadable(r.db)
	if err != nil {
		return nil, 0, false, err
	}
	if !legacyEnabled {
		countFacts := historyFilters(r.db.Table("nginx_fact_access_logs"), "", sourceID, start, end, filters)
		for _, key := range []string{"remoteAddr", "uri", "host"} {
			if v, ok := filters[key].(string); ok && v != "" {
				countFacts = facts
				break
			}
		}
		var total int64
		if err := countFacts.Session(&gorm.Session{}).Count(&total).Error; err != nil {
			return nil, 0, false, err
		}
		timing, err := queryHasPositiveRequestTime(countFacts, "id", "request_time")
		if err != nil {
			return nil, 0, false, err
		}
		logs := make([]model.NginxAccessLog, 0, min(size, 50000))
		err = facts.Session(&gorm.Session{}).Order("timestamp DESC,id DESC").Offset((page - 1) * size).Limit(size).Find(&logs).Error
		return logs, total, timing, err
	}
	legacy := historyFilters(r.db.Table("nginx_access_logs AS a"), "a.", sourceID, start, end, filters).
		Where("NOT EXISTS (SELECT 1 FROM nginx_fact_access_logs n WHERE n.source_id=a.source_id AND a.raw_hash<>'' AND n.raw_hash=a.raw_hash)")
	countFacts := historyFilters(r.db.Table("nginx_fact_access_logs"), "", sourceID, start, end, filters)
	for _, key := range []string{"remoteAddr", "uri", "host"} {
		if v, ok := filters[key].(string); ok && v != "" {
			countFacts = facts
			break
		}
	}
	var factCount, legacyCount int64
	if err := countFacts.Session(&gorm.Session{}).Count(&factCount).Error; err != nil {
		return nil, 0, false, err
	}
	if err := legacy.Session(&gorm.Session{}).Count(&legacyCount).Error; err != nil {
		return nil, 0, false, err
	}
	timing, err := queryHasPositiveRequestTime(countFacts, "id", "request_time")
	if err != nil {
		return nil, 0, false, err
	}
	if !timing && legacyCount > 0 {
		timing, err = queryHasPositiveRequestTime(legacy, "a.id", "a.request_time")
		if err != nil {
			return nil, 0, false, err
		}
	}
	if legacyCount == 0 {
		logs := make([]model.NginxAccessLog, 0, min(size, 50000))
		err := facts.Session(&gorm.Session{}).Order("timestamp DESC,id DESC").Offset((page - 1) * size).Limit(size).Find(&logs).Error
		return logs, factCount, timing, err
	}
	if factCount == 0 {
		logs := make([]model.NginxAccessLog, 0, min(size, 50000))
		err := legacy.Session(&gorm.Session{}).Select("a.*").Order("a.timestamp DESC,a.id DESC").Offset((page - 1) * size).Limit(size).Find(&logs).Error
		return logs, legacyCount, timing, err
	}

	old, err := schema.Parse(&model.NginxAccessLog{}, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		return nil, 0, false, err
	}
	columns, oldColumns := make([]string, 0, len(old.DBNames)), make([]string, 0, len(old.DBNames))
	for _, col := range old.DBNames {
		columns = append(columns, "`"+col+"`")
		oldColumns = append(oldColumns, "a.`"+col+"`")
	}
	offset := (page - 1) * size
	take := offset + size
	factPage := facts.Session(&gorm.Session{}).Select(strings.Join(columns, ",") + ",0 AS history_origin").Order("timestamp DESC,id DESC").Limit(take)
	legacyPage := legacy.Session(&gorm.Session{}).Select(strings.Join(oldColumns, ",") + ",1 AS history_origin").Order("a.timestamp DESC,a.id DESC").Limit(take)
	logs := make([]model.NginxAccessLog, 0, min(size, 50000))
	err = r.db.Raw("SELECT * FROM ((?) UNION ALL (?)) AS history_page ORDER BY timestamp DESC,id DESC,history_origin ASC LIMIT ? OFFSET ?", factPage, legacyPage, size, offset).Scan(&logs).Error
	return logs, factCount + legacyCount, timing, err
}
