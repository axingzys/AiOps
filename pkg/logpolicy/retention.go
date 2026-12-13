package logpolicy

import (
	"gorm.io/gorm"
	"time"
)

type AuditRetention struct{ StandardDays, CriticalDays, TransportDays int }
type AuditBucket struct {
	Class  string    `json:"class"`
	Days   int       `json:"days"`
	Cutoff time.Time `json:"cutoff"`
	Rows   int64     `json:"rows"`
}

// Legacy records are classified at read time: no historical payload rewrite.
// An error always wins over a routine route. Unknown historical reads keep the
// ordinary policy and sensitive reads/writes keep the critical policy.
const auditRoutineSQL = `((status=200 AND method='POST' AND (
 path IN ('/api/v1/public/agents/report','/api/v1/public/agents/heartbeat')
 OR path REGEXP '^/api/v1/(desktop-sessions|terminal-sessions)/[1-9][0-9]*/(heartbeat|recording/chunks)$'))
 OR (status=204 AND method='POST' AND path REGEXP '^/api/v1/public/application-logs/[1-9][0-9]*/(push|heartbeat)$')
 OR (status=200 AND method='GET' AND path IN ('/api/v1/public/application-log-agent/config','/api/v1/hosts/resource-summaries','/api/v1/plugins/monitor/domains/stats','/api/v1/plugins/monitor/availability/stats')))
 AND COALESCE(error_msg,'')=''`

const AuditClassSQL = `(CASE
 WHEN status>=400 OR COALESCE(error_msg,'')<>'' THEN 'critical'
 WHEN retention_class='critical' THEN 'critical'
 WHEN retention_class IN ('standard','transport') THEN retention_class
 WHEN status=204 AND method='POST' AND path REGEXP '^/api/v1/public/application-logs/[1-9][0-9]*/(push|heartbeat)$' THEN 'transport'
 WHEN ` + auditRoutineSQL + ` THEN 'standard' 
 WHEN method NOT IN ('GET','HEAD') OR LOWER(path) REGEXP '(credential|download|export|kubeconfig|/terminal|/sql|/query/|/backup|/restore|/secret)' THEN 'critical'
 ELSE 'standard' END)`

func AuditBuckets(policy AuditRetention, now time.Time) []AuditBucket {
	norm := func(n, d int) int {
		if n < 1 {
			return d
		}
		return min(n, 3650)
	}
	standard := norm(policy.StandardDays, 30)
	critical := max(standard, norm(policy.CriticalDays, 90))
	transport := norm(policy.TransportDays, 7)
	buckets := []AuditBucket{{Class: "transport", Days: transport}, {Class: "standard", Days: standard}, {Class: "critical", Days: critical}}
	for i := range buckets {
		buckets[i].Cutoff = now.AddDate(0, 0, -buckets[i].Days)
	}
	return buckets
}

func PreviewAudit(db *gorm.DB, policy AuditRetention, now time.Time) ([]AuditBucket, error) {
	buckets := AuditBuckets(policy, now)
	for i := range buckets {
		if err := db.Table("sys_operation_log").Where("created_at < ? AND "+AuditClassSQL+" = ?", buckets[i].Cutoff, buckets[i].Class).Count(&buckets[i].Rows).Error; err != nil {
			return nil, err
		}
	}
	return buckets, nil
}
