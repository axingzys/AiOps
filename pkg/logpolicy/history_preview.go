package logpolicy

import (
	"context"
	"gorm.io/gorm"
	"time"
)

type HistoricalLogBucket struct {
	Kind           string `json:"kind"`
	Table          string `json:"table"`
	Rows           *int64 `json:"rows"`
	StoredRows     *int64 `json:"storedRows,omitempty"`
	ProtectedRows  *int64 `json:"protectedRows,omitempty"`
	Complete       bool   `json:"complete"`
	ReviewRequired bool   `json:"reviewRequired"`
	Note           string `json:"note"`
}

// HistoricalLogPreview never feeds an automatic deletion path. HTTP 200 with
// an unknown historical business outcome is not proof of success.
func HistoricalLogPreview(db *gorm.DB) []HistoricalLogBucket {
	result := make([]HistoricalLogBucket, 0, 3)
	kinds := []string{"audit_transport", "security_generic"}
	if db.Migrator().HasTable("nginx_access_logs") {
		kinds = append([]string{"legacy_covered"}, kinds...)
	}
	if db.Migrator().HasTable("application_log_checks") {
		kinds = append(kinds, "application_checks")
	}
	for _, kind := range kinds {
		budget := 8 * time.Second
		if kind == "security_generic" {
			budget = 18 * time.Second
		}
		ctx, cancel := context.WithTimeout(db.Statement.Context, budget)
		conn := db.WithContext(ctx)
		bucket := HistoricalLogBucket{Kind: kind, ReviewRequired: kind == "security_generic"}
		var count int64
		var err error
		switch kind {
		case "application_checks":
			bucket.Table = "application_log_checks"
			if ApplicationChecksLatestOnlyEnabled(conn) {
				var maxID uint64
				err = conn.Table(bucket.Table).Select("COALESCE(MAX(id),0)").Scan(&maxID).Error
				if err == nil {
					var q *gorm.DB
					q, err = latestApplicationCheckQuery(conn, maxID)
					if err == nil {
						err = q.Count(&count).Error
					}
				}
				bucket.Note = "应用日志仅保留每条现存规则的最新检查；其余检查流水可清理，真实告警事件、通知、规则修订和巡检报告快照不在本项范围。"
			} else {
				err = conn.Raw(`SELECT COUNT(*) FROM application_log_checks c
 JOIN (SELECT rule_id,revision,MAX(checked_at) AS latest_at FROM application_log_checks GROUP BY rule_id,revision) latest
 ON latest.rule_id=c.rule_id AND latest.revision=c.revision
			WHERE c.checked_at < ? AND c.checked_at < latest.latest_at AND COALESCE(c.error,'')='' AND c.status='normal'`, time.Now().AddDate(0, 0, -7)).Scan(&count).Error
				bucket.Note = "应用日志旧正常流水只读候选：超过7天且不是该修订的最新快照；错误证据保留，当前评估改存规则快照，告警事件另行保留。"
			}
		case "legacy_covered":
			bucket.Table = "nginx_access_logs"
			var total int64
			err = conn.Table(bucket.Table).Count(&total).Error
			if err == nil {
				bucket.StoredRows = &total
				legacyHint, factHint := "", ""
				if conn.Migrator().HasIndex("nginx_access_logs", "idx_nginx_legacy_source_rawhash") {
					legacyHint = " FORCE INDEX (idx_nginx_legacy_source_rawhash)"
				}
				if conn.Migrator().HasIndex("nginx_fact_access_logs", "idx_nginx_fact_source_rawhash") {
					factHint = " FORCE INDEX (idx_nginx_fact_source_rawhash)"
				}
				err = conn.Raw("SELECT COUNT(*) FROM nginx_access_logs AS old" + legacyHint + " WHERE old.raw_hash<>'' AND EXISTS (SELECT 1 FROM nginx_fact_access_logs AS fact" + factHint + " WHERE fact.source_id=old.source_id AND fact.raw_hash=old.raw_hash)").Scan(&count).Error
				if err == nil {
					protected := total - count
					bucket.ProtectedRows = &protected
				}
			}
			bucket.Note = "按相同数据源及原始指纹核对事实表覆盖；空指纹及未覆盖记录保留，当前仅预览。"
		case "audit_transport":
			bucket.Table = "sys_operation_log"
			err = conn.Table(bucket.Table).Where("method='POST' AND status=204 AND COALESCE(error_msg,'')='' AND retention_class<>'critical' AND path REGEXP '^/api/v1/public/application-logs/[1-9][0-9]*/(push|heartbeat)$'").Count(&count).Error
			bucket.Note = "仅明确成功的 HTTP 204 日志推送与心跳历史；HTTP 200 未知业务结果、错误和敏感操作不计入候选。"
		case "security_generic":
			bucket.Table = "nginx_security_events"
			query := conn.Table(bucket.Table).Where("event_type='security_relevant_request' AND status IN (200,206,301,302,304) AND severity IN ('low','info','warning') AND method IN ('GET','HEAD','POST')")
			for _, term := range []string{".env", ".git", "/admin", "wp-admin", "phpmyadmin", "/config", "/actuator", "..", "%2e", "%2f", "http://", "https://"} {
				query = query.Where("INSTR(LOWER(uri),?)=0", term)
			}
			for _, term := range []string{"sqlmap", "nikto", "nmap", "masscan", "zgrab", "acunetix", "nessus", "wpscan", "dirbuster", "gobuster"} {
				query = query.Where("INSTR(LOWER(user_agent),?)=0", term)
			}
			err = query.Count(&count).Error

			bucket.Note = "旧版泛化事件的待复核范围，排除已知扫描及敏感路径特征；数量不代表已确认可以删除。"
		}
		if err == nil {
			bucket.Rows = &count
			bucket.Complete = true
		} else {
			bucket.Note = "预览未完成，尚未确认候选数量，请稍后重试；没有执行删除。"
		}
		cancel()
		result = append(result, bucket)
	}
	return result
}
