package server

import (
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/logpolicy"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"github.com/ydcloud-dy/opshub/plugins/nginx/repository"
)

func TestMySQLAutomaticNginxRetentionKeepsSecuritySessionAndGovernanceEvidence(t *testing.T) {
	db := historyGovernanceDB(t)
	models := []interface{}{&model.NginxSecurityActionRule{}, &model.NginxSecurityActionExecution{}, &model.NginxReportTask{}}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Migrator().DropTable(models...) })
	if err := db.Exec("UPDATE sys_config SET value='false' WHERE `key`=?", logpolicy.DeletionKey).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("REPLACE INTO sys_config(`key`,value) VALUES(?,'true')", logpolicy.NginxDeletionKey).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	old := now.AddDate(0, 0, -100)
	source := model.NginxSource{ID: 1, Name: "retention mock", Status: 1, RetentionDays: 7, SecurityRetentionDays: 30, SecurityHighRetentionDays: 90, RetentionAutoCleanupEnabled: true}
	if err := db.Create(&source).Error; err != nil {
		t.Fatal(err)
	}
	for id := 1; id <= 7; id++ {
		at, sourceID := old, uint(1)
		if id == 5 {
			at = now
		}
		if id == 7 {
			sourceID = 2
		}
		if err := db.Create(&model.NginxFactAccessLog{ID: uint64(id), SourceID: sourceID, Timestamp: at}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&model.NginxSession{SourceID: 1, SessionKey: "active", FirstFactID: 3, LastFactID: 4, StartedAt: old, LastSeenAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	events := []model.NginxSecurityEvent{{ID: 1, SourceID: 1, FactID: 2, EventType: "sensitive_path_probe", Severity: "high", DetectedAt: now.AddDate(0, 0, -40)}, {ID: 2, SourceID: 1, FactID: 6, EventType: "security_relevant_request", Severity: "warning", ClientIP: "10.0.0.6", DetectedAt: old}}
	if err := db.Create(&events).Error; err != nil {
		t.Fatal(err)
	}
	id := uint(1)
	if err := db.Create(&model.NginxSecurityActionRule{ID: 1, SourceID: &id, Scope: "ip", Value: "10.0.0.6", Action: "blacklist", ExpiresAt: &old}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.NginxSecurityActionExecution{ID: 1, SourceID: &id, Scope: "ip", Value: "10.0.0.6", Action: "blacklist", Provider: "mock", Mode: "manual", Status: "success", StartedAt: old}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.NginxReportTask{ID: 1, SourceID: 1, Status: "success", StartedAt: old}).Error; err != nil {
		t.Fatal(err)
	}
	h := &Handler{db: db, repo: repository.NewNginxRepository(db)}
	if err := h.RunDueRetentionCleanups(t.Context()); err != nil {
		t.Fatal(err)
	}
	var facts []uint64
	db.Model(&model.NginxFactAccessLog{}).Order("id").Pluck("id", &facts)
	if len(facts) != 6 || facts[0] != 2 || facts[len(facts)-1] != 7 {
		t.Fatalf("protected evidence or other source lost: %v", facts)
	}
	for _, m := range []interface{}{&model.NginxSecurityActionRule{}, &model.NginxSecurityActionExecution{}, &model.NginxReportTask{}} {
		var n int64
		if err := db.Model(m).Count(&n).Error; err != nil || n != 1 {
			t.Fatalf("governance evidence deleted: %T %d %v", m, n, err)
		}
	}
	var n int64
	db.Model(&model.NginxSecurityEvent{}).Count(&n)
	if n != 2 {
		t.Fatal("security context deleted")
	}
	var audit model.NginxRetentionCleanupAudit
	if err := db.Where("mode='auto'").First(&audit).Error; err != nil || audit.Status != "success" || audit.RowsDeleted != 1 {
		t.Fatalf("automatic cleanup did not execute: %+v %v", audit, err)
	}
	db.First(&source, 1)
	if source.NextRetentionCleanupAt == nil || !source.NextRetentionCleanupAt.After(now) {
		t.Fatal("automatic retention was not rescheduled")
	}
	if logpolicy.DeletionEnabled(db) {
		t.Fatal("Nginx cleanup enabled global deletion")
	}
}
