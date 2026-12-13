package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
)

// RepairLegacyHostAlertClosures only classifies an imported end boundary when
// a successful operation on that exact rule corroborates it. Metric recovery
// is never inferred from a later sample or from the legacy resolved status.
func RepairLegacyHostAlertClosures(ctx context.Context, db *gorm.DB) error {
	if !db.Migrator().HasTable("sys_operation_log") {
		return nil
	}
	var rows []model.AlertOccurrence
	return db.WithContext(ctx).Where("history_source = ? AND status = ? AND ends_at IS NOT NULL", "legacy", "unknown").FindInBatches(&rows, 200, func(_ *gorm.DB, _ int) error {
		for _, row := range rows {
			var operations []struct {
				Method string
				Params string
			}
			// The audit entry is written as the HTTP request completes. Use a
			// narrow interval around the recorded transition, not the latest edit.
			err := db.WithContext(ctx).Table("sys_operation_log").Select("method, params").
				Where("path = ? AND method IN ? AND status >= ? AND status < ?", fmt.Sprintf("/api/v1/plugins/monitor/host-alert-rules/%d", row.RuleID), []string{"PUT", "DELETE"}, 200, 300).
				Where("created_at >= ? AND created_at <= ?", row.EndsAt.Add(-2*time.Second), row.EndsAt.Add(2*time.Second)).
				Order("created_at ASC, id ASC").Find(&operations).Error
			if err != nil {
				return err
			}
			reason := ""
			for _, operation := range operations {
				if operation.Method == "DELETE" {
					reason = "告警规则已删除"
					break
				}
				var params struct {
					Enabled *bool `json:"enabled"`
				}
				if json.Unmarshal([]byte(operation.Params), &params) == nil && params.Enabled != nil && !*params.Enabled {
					reason = "告警规则已停用"
					break
				}
			}
			if reason == "" {
				continue
			}
			if err := db.WithContext(ctx).Model(&model.AlertOccurrence{}).Where("id = ? AND status = ?", row.ID, "unknown").Updates(map[string]any{
				"status": "closed", "closed_at": row.EndsAt, "recovered_at": nil, "recovery_value": "", "close_reason": reason,
			}).Error; err != nil {
				return err
			}
		}
		return nil
	}).Error
}
