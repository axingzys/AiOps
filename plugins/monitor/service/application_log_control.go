package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func ApplicationLogControlCapable(version string) bool {
	var major, minor, patch int
	if n, _ := fmt.Sscanf(strings.TrimSpace(version), "opshub-agent/%d.%d.%d", &major, &minor, &patch); n != 3 {
		return false
	}
	return major > 0 || minor > 2 || (minor == 2 && patch >= 17)
}

func applicationLogDesiredState(src model.ApplicationLogSource) string {
	if src.DeletedAt != nil {
		return "deleted"
	}
	if src.Enabled {
		return "running"
	}
	return "paused"
}
func ApplicationLogControlStatus(src model.ApplicationLogSource) string {
	if src.CollectorMode != "agent" {
		return "legacy"
	}
	if src.ControlError != "" {
		return "error"
	}
	if src.AppliedControlRevision == src.ControlRevision && src.RuntimeState == applicationLogDesiredState(src) {
		return "applied"
	}
	// Rows predating the control protocol can keep reporting healthy until their
	// first operation. New operations always require an explicit generation ack.
	if src.ControlRevision == 0 && src.Enabled && src.RuntimeState == "" && src.LastHeartbeatAt != nil {
		return "applied"
	}
	return "pending"
}

// Only lifecycle fields are updated here; a stale list cannot overwrite paths,
// file selections, template bindings, or another person's configuration edit.
func (s *ApplicationLogService) ControlSource(ctx context.Context, id uint, action string) (model.ApplicationLogSource, bool, error) {
	var src model.ApplicationLogSource
	if action != "start" && action != "pause" && action != "delete" {
		return src, false, errors.New("日志源操作无效")
	}
	if err := s.db.WithContext(ctx).First(&src, id).Error; err != nil {
		return src, false, err
	}
	changed := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var host assetbiz.Host
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&host, src.HostID).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&src, id).Error; err != nil {
			return err
		}
		if src.DeletedAt != nil {
			if action == "delete" {
				return nil
			}
			return errors.New("日志源已删除")
		}
		if (action == "start" && src.Enabled) || (action == "pause" && !src.Enabled) {
			return nil
		}
		if action == "start" && src.CollectorMode == "agent" {
			if src.Format != "" && !ApplicationLogBulkCapable(host.AgentVersion) {
				return errors.New("此日志格式需要升级 Agent")
			}
			var count int64
			if err := tx.Model(&model.ApplicationLogSource{}).Where("host_id = ? AND collector_mode = ? AND enabled = ? AND deleted_at IS NULL", src.HostID, "agent", true).Count(&count).Error; err != nil {
				return err
			}
			capacity := int64(16)
			if ApplicationLogBulkCapable(host.AgentVersion) {
				capacity = agentlogs.MaxSources
			}
			if count >= capacity {
				return errors.New("该主机启用的日志源已达到上限")
			}
		}
		at := applicationLogNow()
		src.Enabled = action == "start"
		src.ControlRevision++
		src.ControlError = ""
		src.LastHeartbeatAt = nil
		src.LastPushError = ""
		src.Backfilling = false
		if src.Enabled {
			src.EnabledAt = &at
		} else {
			src.TokenHash = ""
		}
		if action == "delete" {
			src.DeletedAt = &at
		}
		if err := tx.Save(&src).Error; err != nil {
			return err
		}
		if !src.Enabled {
			reason := "采集暂停"
			if action == "delete" {
				reason = "日志源已删除"
			}
			if err := closeApplicationLogSource(tx, id, reason, at); err != nil {
				return err
			}

		} else {
			if err := tx.Model(&model.ApplicationLogRule{}).Where("source_id = ? AND enabled = ? AND deleted_at IS NULL", id, true).Updates(map[string]any{"status": "waiting", "current_count": nil, "last_error": "", "last_evaluated_at": nil, "trigger_streak": 0, "recover_streak": 0}).Error; err != nil {
				return err
			}
		}
		var rules []model.ApplicationLogRule
		if err := tx.Where("source_id = ? AND deleted_at IS NULL", id).Order("id").Find(&rules).Error; err != nil {
			return err
		}
		for _, rule := range rules {
			if err := tx.Create(&model.ApplicationLogRuleEvent{RuleID: rule.ID, SourceID: id, Action: "source_" + action, Enabled: src.Enabled && rule.Enabled, Revision: rule.Revision, Condition: ApplicationLogCondition(rule), OccurredAt: at}).Error; err != nil {
				return err
			}
		}
		changed = true
		return nil
	})
	return src, changed, err
}

func (s *ApplicationLogService) AgentControls(ctx context.Context, hostID uint) ([]agentlogs.Control, error) {
	var rows []model.ApplicationLogSource
	err := s.db.WithContext(ctx).Where("host_id = ? AND collector_mode = ? AND (deleted_at IS NULL OR applied_control_revision <> control_revision OR runtime_state <> ? OR runtime_state IS NULL)", hostID, "agent", "deleted").Order("id").Find(&rows).Error
	out := []agentlogs.Control{}
	for _, src := range rows {
		control := agentlogs.Control{SourceID: src.ID, Revision: src.ControlRevision, State: applicationLogDesiredState(src)}
		if src.Enabled && src.DeletedAt == nil {
			control.ConfigRevision = ApplicationLogAgentSource(src).Revision
		}
		out = append(out, control)
	}
	return out, err
}
func (s *ApplicationLogService) AcknowledgeControl(ctx context.Context, hostID uint, result agentlogs.ControlResult) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var src model.ApplicationLogSource
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND host_id = ? AND collector_mode = ?", result.SourceID, hostID, "agent").First(&src).Error; err != nil {
			return err
		}
		if src.ControlRevision != result.Revision || result.State != applicationLogDesiredState(src) {
			return errors.New("启停状态已变更，请同步最新配置")
		}
		if result.State == "running" && result.ConfigRevision != ApplicationLogAgentSource(src).Revision {
			return errors.New("采集配置已变更")
		}
		issue := strings.TrimSpace(RedactApplicationLog(result.Error))
		issue = string([]rune(issue)[:min(250, len([]rune(issue)))])
		changes := map[string]any{"runtime_seen_at": applicationLogNow(), "control_error": issue}
		if issue == "" {
			changes["runtime_state"] = result.State
			changes["applied_control_revision"] = result.Revision
			if result.State != "running" {
				changes["active_files"] = 0
			}
			if result.State == "deleted" {
				changes["pending_bytes"] = 0
				changes["pending_batches"] = 0
				changes["unread_bytes"] = 0
				changes["oldest_pending_at"] = nil
				changes["backfilling"] = false
			}
		}
		return tx.Model(&src).Updates(changes).Error
	})
}
