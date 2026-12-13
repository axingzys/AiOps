package logpolicy

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// NginxEventEvidenceGuard preserves the context of operator security decisions.
// Aliases are internal SQL identifiers, never request input.
func NginxEventEvidenceGuard(db *gorm.DB, alias string) string {
	guards := []string{"1=1"}
	for _, table := range []string{"nginx_security_action_rules", "nginx_security_action_executions"} {
		if db.Migrator().HasTable(table) {
			guards = append(guards, fmt.Sprintf(`NOT EXISTS (SELECT 1 FROM %s decision
 WHERE (decision.source_id IS NULL OR decision.source_id=%s.source_id)
 AND ((decision.scope='ip' AND decision.value=%s.client_ip)
 OR (decision.scope='uri' AND decision.value=%s.uri)
 OR (decision.scope='feature' AND decision.value=%s.event_type)))`, table, alias, alias, alias, alias))
		}
	}
	return strings.Join(guards, " AND ")
}

// GenericSecurityQuery identifies historical broad classifications, not actual
// attack categories. Each execution rechecks the same exclusions and evidence.
func GenericSecurityQuery(db *gorm.DB) *gorm.DB {
	q := db.Table("nginx_security_events AS c").Where("c.event_type='security_relevant_request' AND c.status IN (200,206,301,302,304) AND c.severity IN ('low','info','warning') AND c.method IN ('GET','HEAD','POST')")
	for _, term := range []string{".env", ".git", "/admin", "wp-admin", "phpmyadmin", "/config", "/actuator", "..", "%2e", "%2f", "http://", "https://"} {
		q = q.Where("INSTR(LOWER(c.uri),?)=0", term)
	}
	for _, term := range []string{"sqlmap", "nikto", "nmap", "masscan", "zgrab", "acunetix", "nessus", "wpscan", "dirbuster", "gobuster"} {
		q = q.Where("INSTR(LOWER(c.user_agent),?)=0", term)
	}
	return q.Where(NginxEventEvidenceGuard(db, "c"))
}
