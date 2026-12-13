package model

// SchemaModels contains only active stores. Legacy row structs remain for upgrade reads and report payloads.
func SchemaModels() []interface{} {
	return []interface{}{
		// 数据源
		&NginxSource{},
		&NginxCollectBatch{},
		&NginxCollectLock{},
		&NginxCollectCheckpoint{},
		&NginxSourceHealth{},
		&NginxParserConfig{},
		&NginxParseFailureSample{},
		&NginxExportAudit{},
		&NginxAlertRule{},
		&NginxSecurityActionRule{},
		&NginxSecurityActionExecution{},
		&NginxImportAudit{},
		&NginxPolicyChangeAudit{},
		&NginxReportSubscription{},
		&NginxReportTask{},
		&NginxReportSubscriptionAudit{},
		&NginxRetentionCleanupAudit{},

		// 维度表
		&NginxDimIP{},
		&NginxDimURL{},
		&NginxDimReferer{},
		&NginxDimUserAgent{},

		// 事实表
		&NginxFactAccessLog{},
		&NginxSecurityEvent{},
		&NginxVisitor{},
		&NginxSession{},
		&NginxSessionRebuildJob{},

		// 新版聚合表
		&NginxAggHourly{},
		&NginxAggDaily{},
		&NginxAggDomainDaily{},
	}

}
