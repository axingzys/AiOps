package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/logpolicy"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *ApplicationLogService) Run(ctx context.Context) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	pruned := time.Time{}
	checksPruned := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			now := applicationLogNow()
			due := []model.ApplicationLogRule{}
			if s.db.WithContext(ctx).Model(&model.ApplicationLogRule{}).Select("application_log_rules.*").Joins("JOIN application_log_sources AS log_source ON log_source.id = application_log_rules.source_id AND log_source.enabled = ? AND log_source.deleted_at IS NULL", true).Where("application_log_rules.enabled = ? AND application_log_rules.deleted_at IS NULL AND (application_log_rules.last_evaluated_at IS NULL OR application_log_rules.last_evaluated_at < ?)", true, now.Truncate(time.Minute)).Order("application_log_rules.last_evaluated_at,application_log_rules.id").Limit(64).Find(&due).Error == nil {
				var wg sync.WaitGroup
				slots := make(chan struct{}, 4)
				for _, r := range due {
					if ctx.Err() != nil {
						break
					}
					slots <- struct{}{}
					wg.Add(1)
					go func(id uint) { defer wg.Done(); defer func() { <-slots }(); _ = s.Evaluate(ctx, id) }(r.ID)
				}
				wg.Wait()
			}
			tasks := []model.ApplicationLogNotification{}
			if s.db.WithContext(ctx).Where("(status = ? AND next_attempt <= ?) OR (status = ? AND lease_until < ?)", "pending", now, "sending", now).Order("id").Limit(12).Find(&tasks).Error == nil {
				for _, t := range tasks {
					if ctx.Err() != nil {
						break
					}
					s.deliverApplicationLog(ctx, t.ID)
				}
			}
			if now.Sub(pruned) > time.Hour {
				pruned = now
				s.pruneApplicationLogs(ctx, now)
			}
			if now.Sub(checksPruned) >= 5*time.Minute {
				checksPruned = now
				// This opt-in policy applies only to evaluation snapshots. It must
				// not enable deletion of alert incidents, notifications or reports.
				cleanupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				_, err := logpolicy.PruneLatestApplicationChecks(s.db.WithContext(cleanupCtx), 1000, 5)
				cancel()
				if err != nil && ctx.Err() == nil {
					s.db.Logger.Error(ctx, "application check snapshot retention: %v", err)
				}
			}
		}
	}
}
func (s *ApplicationLogService) Evaluate(ctx context.Context, id uint) error {
	var rule model.ApplicationLogRule
	if err := s.db.WithContext(ctx).Where("id = ? AND enabled = ? AND deleted_at IS NULL", id, true).First(&rule).Error; err != nil {
		return err
	}
	now := applicationLogNow()
	slot := now.Truncate(time.Minute)
	if rule.LastEvaluatedAt != nil && !rule.LastEvaluatedAt.Before(slot) {
		return nil
	}
	src, err := s.GetSource(ctx, rule.SourceID)
	if err != nil || !src.Enabled {
		return err
	}
	at := now.Add(-5 * time.Second)
	var count *int64
	issue := ""
	samples := []model.ApplicationLogLine{}
	if !ApplicationLogHealthy(src, now) {
		issue = "采集未就绪，保留原告警状态"
		if src.Backfilling {
			issue = "日志积压补传中，暂缓告警评估"
		}
	} else {
		start := at.Add(-time.Duration(rule.WindowSeconds) * time.Second)
		for _, boundary := range []*time.Time{rule.EnabledAt, src.EnabledAt, src.RecordingStartedAt} {
			if boundary != nil && boundary.After(start) {
				start = *boundary
			}
		}
		window := int(at.Sub(start).Seconds())
		if window < 1 {
			issue = "等待首轮有效采集"
		} else {
			n, e := s.Loki.Count(ctx, src.ID, rule, at, window)
			if e != nil {
				issue = e.Error()
			} else {
				count = &n
				if n > 0 {
					lines, _, e := s.Loki.Lines(ctx, src.ID, rule, start, at, 3)
					if e != nil {
						issue = e.Error()
						count = nil
					} else {
						for _, line := range lines {
							if len(line.Message) > 4000 {
								line.Message = string([]rune(line.Message)[:min(1000, len([]rune(line.Message)))])
							}
							samples = append(samples, line)
						}
					}
				}
			}
		}
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var liveSource model.ApplicationLogSource
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND enabled = ? AND deleted_at IS NULL", src.ID, true).First(&liveSource).Error; err != nil {
			return err
		}
		var r model.ApplicationLogRule
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND enabled = ? AND deleted_at IS NULL", id, true).First(&r).Error; err != nil {
			return err
		}
		if liveSource.ControlRevision != src.ControlRevision || r.Revision != rule.Revision || (r.LastEvaluatedAt != nil && !r.LastEvaluatedAt.Before(slot)) {
			return nil
		}
		if !ApplicationLogHealthy(liveSource, now) {
			count = nil
			issue = "采集未就绪，保留原告警状态"
			if liveSource.Backfilling {
				issue = "日志积压补传中，暂缓告警评估"
			}
		}
		r.LastEvaluatedAt = &now
		r.CurrentCount = count
		r.LastError = issue
		if count == nil {
			r.TriggerStreak = 0
			r.RecoverStreak = 0
			r.Status = "no_data"
			if r.ActiveIncidentID != nil {
				r.Status = "firing"
			}
		} else {
			var active model.ApplicationLogIncident
			if r.ActiveIncidentID != nil {
				if err := tx.First(&active, *r.ActiveIncidentID).Error; err != nil {
					return err
				}
			}
			if *count >= r.Threshold {
				r.TriggerStreak++
				r.RecoverStreak = 0
			} else {
				r.TriggerStreak = 0
				if *count <= r.RecoverThreshold {
					r.RecoverStreak++
				} else {
					r.RecoverStreak = 0
				}
			}
			if r.ActiveIncidentID == nil {
				r.Status = "normal"
				if r.TriggerStreak > 0 {
					r.Status = "pending"
				}
				if r.TriggerStreak >= r.TriggerCount {
					matched := at
					if len(samples) > 0 {
						if t, e := time.Parse(time.RFC3339Nano, samples[0].Timestamp); e == nil {
							matched = t
						}
					}
					active = model.ApplicationLogIncident{RuleID: r.ID, SourceID: src.ID, HostID: src.HostID, RuleName: r.Name, Application: src.Application, Condition: ApplicationLogCondition(r), Severity: r.Severity, Status: "firing", TriggerCount: *count, StartedAt: now, LastMatchedAt: matched, Samples: samples}
					if err := tx.Create(&active).Error; err != nil {
						return err
					}
					r.ActiveIncidentID = &active.ID
					r.Status = "firing"
					if err := s.enqueueApplicationLog(tx, src, &r, active, "firing", now); err != nil {
						return err
					}
				}
			} else {
				r.Status = "firing"
				if *count > 0 && len(samples) > 0 {
					if t, e := time.Parse(time.RFC3339Nano, samples[0].Timestamp); e == nil && t.After(active.LastMatchedAt) {
						active.LastMatchedAt = t
					}
				}
				if !r.ManualRecovery && r.RecoverStreak >= r.RecoverCount {
					active.Status = "recovered"
					active.EndedAt = &now
					active.RecoveredAt = &now
					active.RecoveryCount = count
					r.ActiveIncidentID = nil
					r.Status = "normal"
					r.TriggerStreak = 0
					r.RecoverStreak = 0
					if err := s.enqueueApplicationLog(tx, src, &r, active, "recovered", now); err != nil {
						return err
					}
				} else if *count >= r.Threshold && (r.LastNotifiedAt == nil || now.Sub(*r.LastNotifiedAt) >= time.Duration(r.RepeatSeconds)*time.Second) {
					if err := s.enqueueApplicationLog(tx, src, &r, active, "repeat", now); err != nil {
						return err
					}
				}
				if err := tx.Save(&active).Error; err != nil {
					return err
				}
			}
		}
		if err := tx.Save(&r).Error; err != nil {
			return err
		}
		return saveLatestApplicationLogCheck(tx, r)
	})
}

// The caller holds the rule row lock. Concurrent evaluations and revisions
// therefore share one existing check row, including the first evaluation.
func saveLatestApplicationLogCheck(tx *gorm.DB, rule model.ApplicationLogRule) error {
	var latest model.ApplicationLogCheck
	err := tx.Select("id").Where("rule_id = ?", rule.ID).Order("checked_at DESC,id DESC").Take(&latest).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return tx.Create(&model.ApplicationLogCheck{RuleID: rule.ID, Revision: rule.Revision, Count: rule.CurrentCount, Status: rule.Status, Error: rule.LastError, CheckedAt: *rule.LastEvaluatedAt}).Error
	}
	if err != nil {
		return err
	}
	// A map deliberately writes zero, NULL and empty error values on recovery.
	return tx.Model(&latest).Updates(map[string]any{"revision": rule.Revision, "count": rule.CurrentCount, "status": rule.Status, "error": rule.LastError, "checked_at": *rule.LastEvaluatedAt}).Error
}
func (s *ApplicationLogService) enqueueApplicationLog(tx *gorm.DB, src model.ApplicationLogSource, r *model.ApplicationLogRule, i model.ApplicationLogIncident, kind string, at time.Time) error {
	if len(r.ChannelIDs) == 0 {
		return nil
	}
	var host assetbiz.Host
	if err := tx.Select("id,name,ip").First(&host, src.HostID).Error; err != nil {
		return err
	}
	label := "日志告警"
	if kind == "recovered" {
		label = "日志规则已恢复"
	}
	if kind == "repeat" {
		label = "日志规则持续告警"
	}
	count := i.TriggerCount
	if r.CurrentCount != nil {
		count = *r.CurrentCount
	}
	value := float64(count)
	threshold := float64(r.Threshold)
	message := AlertMessage{IdempotencyKey: fmt.Sprintf("application-logs:%d:%s:%d", i.ID, kind, at.Unix()/60), AlertType: "application_log_" + kind, ResourceType: "application_logs", ResourceID: src.ID, ResourceName: src.Application, ResourceTarget: host.IP, Metric: "log_matches", Severity: r.Severity, CurrentValue: &value, ThresholdValue: &threshold, AlertRuleID: &r.ID, Status: kind, Timestamp: at.Format(time.RFC3339), SubjectText: label + "：" + r.Name, Message: fmt.Sprintf("%s\n主机：%s\n应用：%s\n规则：%s\n统计窗口：%d 秒\n匹配记录：%d 次\n条件：%s\n发生时间：%s", label, host.IP, src.Application, r.Name, r.WindowSeconds, count, ApplicationLogCondition(*r), i.StartedAt.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04:05"))}
	if kind == "recovered" {
		message.Message += "\n恢复时间：" + at.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04:05")
	}
	message.Message = RedactApplicationLog(message.Message)
	task := model.ApplicationLogNotification{Key: message.IdempotencyKey, IncidentID: i.ID, RuleID: r.ID, Kind: kind, Channels: append([]uint{}, r.ChannelIDs...), Message: applicationLogMessageJSON(message), Status: "pending", NextAttempt: at}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&task).Error; err != nil {
		return err
	}
	r.LastNotifiedAt = &at
	return nil
}
func (s *ApplicationLogService) deliverApplicationLog(ctx context.Context, id uint) {
	now := applicationLogNow()
	token := availabilityToken()
	until := now.Add(2 * time.Minute)
	claimed := s.db.WithContext(ctx).Model(&model.ApplicationLogNotification{}).Where("id = ? AND ((status = ? AND next_attempt <= ?) OR (status = ? AND lease_until < ?))", id, "pending", now, "sending", now).Updates(map[string]any{"status": "sending", "lease_until": until, "lease_token": token})
	if claimed.Error != nil || claimed.RowsAffected != 1 {
		return
	}
	var task model.ApplicationLogNotification
	if s.db.WithContext(ctx).First(&task, id).Error != nil {
		return
	}
	var message AlertMessage
	err := json.Unmarshal([]byte(task.Message), &message)
	var liveSource model.ApplicationLogSource
	var liveRule model.ApplicationLogRule
	validSource := s.db.WithContext(ctx).Where("id = ? AND enabled = ? AND deleted_at IS NULL", message.ResourceID, true).First(&liveSource).Error == nil
	validRule := s.db.WithContext(ctx).Where("id = ? AND enabled = ? AND deleted_at IS NULL", task.RuleID, true).First(&liveRule).Error == nil
	if !validSource || !validRule || (liveSource.EnabledAt != nil && task.CreatedAt.Before(*liveSource.EnabledAt)) {
		s.db.WithContext(ctx).Model(&task).Where("lease_token = ?", token).Updates(map[string]any{"status": "cancelled", "lease_token": "", "lease_until": nil})
		return
	}
	if task.Kind != "recovered" {
		var i model.ApplicationLogIncident
		if s.db.WithContext(ctx).First(&i, task.IncidentID).Error != nil || i.Status != "firing" {
			s.db.WithContext(ctx).Model(&task).Where("lease_token = ?", token).Updates(map[string]any{"status": "cancelled", "lease_token": "", "lease_until": nil})
			return
		}
	}
	summary := ""
	if err == nil {
		if len(task.Channels) == 0 {
			err = errors.New("未配置通知通道")
		} else {
			summary, err = NewAlertDispatcher(s.db).Dispatch(message, task.Channels...)
		}
	}
	task.Attempts++
	status := "sent"
	issue := ""
	next := now
	if err != nil {
		issue = "通知发送失败，请检查告警通道"
		status = "pending"
		if task.Attempts >= 6 {
			status = "failed"
		}
		next = now.Add(time.Duration(min(1800, 30*(1<<min(task.Attempts, 6)))) * time.Second)
	}
	_ = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := tx.Model(&model.ApplicationLogNotification{}).Where("id = ? AND lease_token = ?", id, token).Updates(map[string]any{"status": status, "attempts": task.Attempts, "last_error": issue, "next_attempt": next, "lease_token": "", "lease_until": nil})
		if r.Error != nil || r.RowsAffected != 1 {
			return r.Error
		}
		state := "success"
		if err != nil {
			state = "failed"
		}
		return tx.Create(&model.AlertLog{AlertType: message.AlertType, ResourceType: "application_logs", ResourceID: message.ResourceID, ResourceName: message.ResourceName, ResourceTarget: message.ResourceTarget, Metric: message.Metric, Severity: message.Severity, AlertRuleID: message.AlertRuleID, Status: state, Message: message.Message, ChannelType: summary, ErrorMsg: issue, SentAt: now}).Error
	})
}
func (s *ApplicationLogService) pruneApplicationLogs(ctx context.Context, at time.Time) {
	s.db.WithContext(ctx).Where("expires_at < ?", at.Add(-time.Hour)).Limit(1000).Delete(&model.ApplicationLogDiscovery{})
	if !logpolicy.DeletionEnabled(s.db.WithContext(ctx)) {
		return
	}
	cutoff := at.AddDate(0, 0, -90)
	// Legacy evaluation history is previewed separately before any cleanup.
	s.db.WithContext(ctx).Where("ended_at < ?", cutoff).Limit(1000).Delete(&model.ApplicationLogIncident{})
	s.db.WithContext(ctx).Where("created_at < ? AND status IN ?", cutoff, []string{"sent", "cancelled", "failed"}).Limit(1000).Delete(&model.ApplicationLogNotification{})
}
func applicationLogError(err error) string {
	if err == nil {
		return ""
	}
	if strings.Contains(err.Error(), "sql:") {
		return "日志数据读取失败"
	}
	return err.Error()
}
