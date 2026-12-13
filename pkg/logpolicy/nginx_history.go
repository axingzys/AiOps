package logpolicy

import (
	"fmt"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentdb"
	"gorm.io/gorm"
)

const (
	NginxConfigEvents = "nginx_config_false_positive"
	NginxConfigFlags  = "nginx_config_correction"
	NginxMachineFacts = "nginx_machine_success"
)

// These operator-only repairs intentionally require the original URI to equal
// an implemented route. Queries, encoded paths and unknown endpoints remain
// evidence, even when a request received a successful response.
func normalConfigHistory(q *gorm.DB, method, uri, status string) *gorm.DB {
	prefix := "/api/v1/system/config"
	reads := []string{prefix, prefix + "/basic", prefix + "/security", prefix + "/monitoring", prefix + "/audit-log", prefix + "/audit-log/preview", prefix + "/storage-usage", prefix + "/database-history", prefix + "/database-history/preview", prefix + "/log-history-preview", prefix + "/database", prefix + "/ldap", "/api/v1/public/application-log-agent/config", agentdb.ConfigPath}
	writes := []string{prefix + "/basic", prefix + "/security", prefix + "/monitoring", prefix + "/audit-log", prefix + "/database-history", prefix + "/database", prefix + "/ldap"}
	return q.Where(status+">=200 AND "+status+"<300").Where("("+method+"='GET' AND BINARY "+uri+" IN ?) OR ("+method+"='PUT' AND BINARY "+uri+" IN ?) OR ("+method+"='POST' AND BINARY "+uri+" IN ?)", reads, writes, []string{prefix + "/logo", prefix + "/ldap/test"})
}

func withoutScanner(q *gorm.DB, column string) *gorm.DB {
	for _, term := range []string{"sqlmap", "nikto", "nmap", "masscan", "zgrab", "acunetix", "nessus", "wpscan", "dirbuster", "gobuster"} {
		q = q.Where("INSTR(LOWER(COALESCE("+column+",'')),?)=0", term)
	}
	return q
}

func nginxHistoricalQuery(db *gorm.DB, kind string) (*gorm.DB, error) {
	if kind == NginxConfigEvents {
		q := db.Table("nginx_security_events AS c").Where("c.event_type='sensitive_path_probe'")
		q = normalConfigHistory(q, "c.method", "c.uri", "c.status")
		return withoutScanner(q, "c.user_agent").Where(NginxEventEvidenceGuard(db, "c")), nil
	}
	if kind != NginxConfigFlags && kind != NginxMachineFacts {
		return nil, fmt.Errorf("unknown Nginx history category: %s", kind)
	}
	q := db.Table("nginx_fact_access_logs AS c").
		Joins("JOIN nginx_dim_url u ON u.id=c.url_id").
		Joins("JOIN nginx_dim_user_agent ua ON ua.id=c.ua_id").
		Where("NOT EXISTS (SELECT 1 FROM nginx_security_events evidence WHERE evidence.fact_id=c.id)")
	q = withoutScanner(q, "ua.user_agent")
	// Preserve both direct event evidence and source/IP/URI/feature decisions.
	for _, table := range []string{"nginx_security_action_rules", "nginx_security_action_executions"} {
		if db.Migrator().HasTable(table) {
			q = q.Where(fmt.Sprintf(`NOT EXISTS (SELECT 1 FROM %s decision
 WHERE (decision.source_id IS NULL OR decision.source_id=c.source_id)
 AND ((decision.scope='ip' AND EXISTS (SELECT 1 FROM nginx_dim_ip ip WHERE ip.id=c.ip_id AND ip.ip_address=decision.value))
 OR (decision.scope='uri' AND decision.value=u.url_path)
 OR (decision.scope='feature' AND decision.value=c.security_event_type)))`, table))
		}
	}
	if kind == NginxConfigFlags {
		return normalConfigHistory(q.Where("c.security_event_type='sensitive_path_probe' OR (COALESCE(c.security_event_type,'')='' AND c.include_in_security_stats=1)"), "c.method", "u.url_path", "c.status"), nil
	}
	// The historical cleanup is narrower than the live transport filter: no
	// query strings, desktop recordings or arbitrary successful API requests.
	q = q.Where(`(c.method='POST' AND c.status=204 AND REGEXP_LIKE(u.url_path,'^/api/v1/public/application-logs/[1-9][0-9]*/(push|heartbeat)$','c'))
 OR (c.method='GET' AND c.status=200 AND BINARY u.url_path IN ?)
 OR (c.method='POST' AND c.status=200 AND BINARY u.url_path IN ?)`,
		[]string{"/api/v1/public/application-log-agent/config", "/api/v1/public/agents/echo-ip", agentdb.ConfigPath},
		[]string{"/api/v1/public/agents/report", "/api/v1/public/agents/heartbeat", agentdb.SamplePath, agentdb.CapacityPath})
	// Old broad events were already retired independently; their coarse flag
	// can remain set. The exact protocol and live event references decide here.
	q = q.Where("COALESCE(c.security_event_type,'') IN ('','security_relevant_request') AND COALESCE(c.include_in_error_stats,0)=0 AND COALESCE(c.session_id,'')=''")
	q = q.Where("NOT REGEXP_LIKE(u.url_path,'[[:cntrl:]]')")
	if db.Migrator().HasTable("nginx_sessions") {
		q = q.Where("NOT EXISTS (SELECT 1 FROM nginx_sessions boundary WHERE boundary.first_fact_id=c.id)").
			Where("NOT EXISTS (SELECT 1 FROM nginx_sessions boundary WHERE boundary.last_fact_id=c.id)")
	}
	return q, nil
}

// PreviewNginxHistoryMaintenance is scoped to one correction/retirement step.
// Re-preview the facts after correcting events and flags so evidence checks are
// made against the current database, never against predicted future deletes.
func PreviewNginxHistoryMaintenance(db *gorm.DB, now time.Time, kind string) (*MaintenancePlan, error) {
	switch kind {
	case NginxConfigEvents, NginxConfigFlags, NginxMachineFacts:
		return previewMaintenance(db, now, kind)
	default:
		return nil, fmt.Errorf("unknown Nginx history category: %s", strings.TrimSpace(kind))
	}
}
