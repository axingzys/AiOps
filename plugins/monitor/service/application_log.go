package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ApplicationLogService struct {
	db   *gorm.DB
	Loki *ApplicationLogLoki
}

func NewApplicationLogService(db *gorm.DB) *ApplicationLogService {
	return &ApplicationLogService{db: db, Loki: NewApplicationLogLoki()}
}
func applicationLogNow() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

var appLogName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,119}$`)
var appLogFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,119}\.log$`)
var appLogSecret = regexp.MustCompile(`(?i)(["']?(?:password|passwd|secret|access[_-]?token|authorization|api[_-]?key)["']?\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;]+)`)
var appLogBearer = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9_.~+/=-]+`)
var appLogURLSecret = regexp.MustCompile(`(https?://)[^/@\s]+:[^/@\s]+@`)

func RedactApplicationLog(s string) string {
	s = appLogBearer.ReplaceAllString(s, "Bearer [REDACTED]")
	s = appLogSecret.ReplaceAllString(s, "${1}[REDACTED]")
	s = appLogURLSecret.ReplaceAllString(s, "${1}[REDACTED]@")
	if len(s) > 128<<10 {
		s = s[:128<<10]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		s += "\n[记录过长，已截断]"
	}
	return s
}
func ApplicationLogHealthy(s model.ApplicationLogSource, at time.Time) bool {
	if s.Backfilling {
		return false
	}
	if s.CollectorMode == "agent" && (s.AppliedRevision != ApplicationLogAgentSource(s).Revision || (s.ControlRevision > 0 && s.AppliedControlRevision != s.ControlRevision)) {
		return false
	}
	return s.Enabled && s.DeletedAt == nil && s.LastHeartbeatAt != nil && !s.LastHeartbeatAt.After(at.Add(10*time.Second)) && at.Sub(*s.LastHeartbeatAt) <= 100*time.Second && s.CollectorError == "" && s.LastPushError == ""
}
func ApplicationLogHealth(s model.ApplicationLogSource, at time.Time) string {
	if !s.Enabled {
		return "disabled"
	}
	if s.LastHeartbeatAt == nil || (s.CollectorMode == "agent" && ApplicationLogControlStatus(s) == "pending") {
		return "waiting"
	}
	if s.CollectorError != "" || s.LastPushError != "" {
		return "error"
	}
	if s.LastHeartbeatAt.After(at.Add(10*time.Second)) || at.Sub(*s.LastHeartbeatAt) > 100*time.Second {
		return "stale"
	}
	if s.Backfilling {
		return "backfilling"
	}
	if !ApplicationLogHealthy(s, at) {
		if s.CollectorError != "" || s.LastPushError != "" {
			return "error"
		}
		return "stale"
	}
	return "healthy"
}
func (s *ApplicationLogService) GetSource(ctx context.Context, id uint) (model.ApplicationLogSource, error) {
	var out model.ApplicationLogSource
	err := s.db.WithContext(ctx).Where("deleted_at IS NULL").First(&out, id).Error
	return out, err
}
func (s *ApplicationLogService) Sources(ctx context.Context) ([]model.ApplicationLogSource, error) {
	out := []model.ApplicationLogSource{}
	err := s.db.WithContext(ctx).Where("deleted_at IS NULL").Order("id DESC").Find(&out).Error
	return out, err
}
func (s *ApplicationLogService) SaveSource(ctx context.Context, id, owner uint, in model.ApplicationLogSource) (model.ApplicationLogSource, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Application = strings.TrimSpace(in.Application)
	in.Directory = strings.TrimRight(strings.TrimSpace(in.Directory), "/")
	if in.Format != "" && in.Format != "line" {
		return in, errors.New("日志格式无效")
	}
	if in.CollectorMode != "" && in.CollectorMode != "agent" && in.CollectorMode != "alloy" {
		return in, errors.New("采集方式无效")
	}
	if in.HostID == 0 || in.Name == "" || len(in.Name) > 120 || !appLogName.MatchString(in.Application) {
		return in, errors.New("请填写名称、主机和有效应用标识")
	}
	if !path.IsAbs(in.Directory) || path.Clean(in.Directory) != in.Directory || len(in.Directory) < 5 || len(in.Directory) > 1000 || strings.ContainsAny(in.Directory, "\r\n\x00") || len(in.Files) == 0 || len(in.Files) > 8 {
		return in, errors.New("请填写绝对日志目录和 1 至 8 个日志文件名")
	}
	seen := map[string]bool{}
	for _, f := range in.Files {
		if !appLogFile.MatchString(f) || seen[f] {
			return in, errors.New("日志文件名无效或重复，只支持目录内的 .log 文件")
		}
		seen[f] = true
	}
	var out model.ApplicationLogSource
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		at := applicationLogNow()
		var lockedHost assetbiz.Host
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id,agent_version").First(&lockedHost, in.HostID).Error; err != nil {
			return err
		}
		checkCapacity := func(mode string) error {
			if mode != "agent" || !in.Enabled {
				return nil
			}
			var count int64
			if err := tx.Model(&model.ApplicationLogSource{}).Where("host_id = ? AND id <> ? AND collector_mode = ? AND enabled = ? AND deleted_at IS NULL", in.HostID, id, "agent", true).Count(&count).Error; err != nil {
				return err
			}
			capacity := 16
			if ApplicationLogBulkCapable(lockedHost.AgentVersion) {
				capacity = agentlogs.MaxSources
			}
			if in.Format != "" && !ApplicationLogBulkCapable(lockedHost.AgentVersion) {
				return errors.New("此日志格式需要升级 Agent 至 0.2.16 或更高版本")
			}
			if count >= int64(capacity) {
				return fmt.Errorf("每台主机最多同时启用 %d 个 Agent 日志源；批量接入需要 Agent 0.2.16 或更高版本", capacity)
			}
			return nil
		}
		if id == 0 {
			if in.CollectorMode == "" {
				in.CollectorMode = "agent"
			}
			if err := checkCapacity(in.CollectorMode); err != nil {
				return err
			}
			var existing int64
			if err := tx.Model(&model.ApplicationLogSource{}).Where("host_id = ? AND application = ? AND deleted_at IS NULL", in.HostID, in.Application).Count(&existing).Error; err != nil {
				return err
			}
			if existing > 0 {
				return errors.New("该主机的应用日志源已存在")
			}
			out = model.ApplicationLogSource{OwnerID: owner, HostID: in.HostID, Name: in.Name, Application: in.Application, Directory: in.Directory, Files: in.Files, Enabled: in.Enabled, CollectorMode: in.CollectorMode, Format: in.Format, ControlRevision: 1}
			if in.Enabled {
				out.EnabledAt = &at
			}
			return tx.Create(&out).Error
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND deleted_at IS NULL", id).First(&out).Error; err != nil {
			return err
		}
		if out.HostID != in.HostID || out.Application != in.Application {
			return errors.New("主机和应用标识创建后不可更改，请新增日志源")
		}
		if in.CollectorMode == "" {
			in.CollectorMode = out.CollectorMode
		}
		if err := checkCapacity(in.CollectorMode); err != nil {
			return err
		}
		changed := out.Directory != in.Directory || strings.Join(out.Files, "\x00") != strings.Join(in.Files, "\x00") || out.CollectorMode != in.CollectorMode || out.Format != in.Format
		if changed {
			out.TokenHash = ""
			out.LastHeartbeatAt = nil
			out.CollectorError = "采集路径已变更，请重新生成采集配置"
			out.AppliedRevision = ""
			if in.CollectorMode == "agent" {
				out.CollectorError = "等待 Agent 应用采集配置"
			}
		}
		stateChanged := out.Enabled != in.Enabled
		if changed || stateChanged {
			out.ControlRevision++
			out.ControlError = ""
		}
		if stateChanged {
			if in.Enabled {
				out.EnabledAt = &at
				out.LastHeartbeatAt = nil
				out.LastPushError = ""
			} else {
				out.TokenHash = ""
				out.LastHeartbeatAt = nil
			}
		}
		out.Name = in.Name
		out.Directory = in.Directory
		out.Files = in.Files
		out.Enabled = in.Enabled
		out.CollectorMode = in.CollectorMode
		out.Format = in.Format
		if err := tx.Save(&out).Error; err != nil {
			return err
		}
		if !out.Enabled {
			if err := closeApplicationLogSource(tx, out.ID, "采集暂停", at); err != nil {
				return err
			}
		}
		var rules []model.ApplicationLogRule
		if err := tx.Where("source_id = ? AND deleted_at IS NULL", out.ID).Find(&rules).Error; err != nil {
			return err
		}
		for _, r := range rules {
			if err := tx.Create(&model.ApplicationLogRuleEvent{RuleID: r.ID, SourceID: out.ID, Action: "source_updated", Enabled: out.Enabled && r.Enabled, Revision: r.Revision, Condition: ApplicationLogCondition(r), OccurredAt: at}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}
func closeApplicationLogSource(tx *gorm.DB, sourceID uint, reason string, at time.Time) error {
	var rules []model.ApplicationLogRule
	if err := tx.Where("source_id = ? AND deleted_at IS NULL", sourceID).Find(&rules).Error; err != nil {
		return err
	}
	for _, r := range rules {
		if err := closeApplicationLogIncident(tx, &r, reason, at); err != nil {
			return err
		}
		if err := tx.Model(&r).Updates(map[string]any{"status": "paused", "current_count": nil, "trigger_streak": 0, "recover_streak": 0, "active_incident_id": nil, "last_evaluated_at": nil, "last_error": ""}).Error; err != nil {
			return err
		}
	}
	return tx.Model(&model.ApplicationLogNotification{}).Where("rule_id IN (?) AND status IN ?", tx.Model(&model.ApplicationLogRule{}).Select("id").Where("source_id = ?", sourceID), []string{"pending", "sending"}).Updates(map[string]any{"status": "cancelled", "lease_token": "", "lease_until": nil}).Error
}
func (s *ApplicationLogService) DeleteSource(ctx context.Context, id uint) error {
	_, _, err := s.ControlSource(ctx, id, "delete")
	return err
}
func (s *ApplicationLogService) RotateCollector(ctx context.Context, id uint) (model.ApplicationLogSource, string, error) {
	src, err := s.GetSource(ctx, id)
	if err != nil {
		return src, "", err
	}
	if !src.Enabled {
		return src, "", errors.New("请先启用日志源")
	}
	if src.CollectorMode == "agent" {
		return src, "", errors.New("日志由 Agent 自动采集，无需下载采集配置")
	}
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return src, "", errors.New("生成采集身份失败")
	}
	token := hex.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	err = s.db.WithContext(ctx).Model(&model.ApplicationLogSource{}).Where("id = ? AND enabled = ? AND deleted_at IS NULL", id, true).Updates(map[string]any{"token_hash": hex.EncodeToString(sum[:]), "last_heartbeat_at": nil, "collector_error": ""}).Error
	return src, token, err
}
func (s *ApplicationLogService) Collector(ctx context.Context, id uint, token string) (model.ApplicationLogSource, error) {
	if len(token) != 64 {
		return model.ApplicationLogSource{}, errors.New("采集身份无效")
	}
	sum := sha256.Sum256([]byte(token))
	var src model.ApplicationLogSource
	err := s.db.WithContext(ctx).Where("id = ? AND enabled = ? AND deleted_at IS NULL AND collector_mode = ? AND token_hash = ?", id, true, "alloy", hex.EncodeToString(sum[:])).First(&src).Error
	if err != nil {
		return src, errors.New("采集身份无效或日志源已停用")
	}
	return src, nil
}

func ApplicationLogAgentSource(src model.ApplicationLogSource) agentlogs.Source {
	out := agentlogs.Source{ID: src.ID, Application: src.Application, Directory: src.Directory, Files: src.Files, Format: src.Format}
	out.Revision = agentlogs.Revision(out)
	return out
}

func (s *ApplicationLogService) AgentSources(ctx context.Context, hostID uint) (agentlogs.Assignment, error) {
	rows := []model.ApplicationLogSource{}
	err := s.db.WithContext(ctx).Where("host_id = ? AND collector_mode = ? AND enabled = ? AND deleted_at IS NULL", hostID, "agent", true).Order("id").Find(&rows).Error
	out := agentlogs.Assignment{Sources: []agentlogs.Source{}, MinimumTimestamp: applicationLogNow().Add(-14*24*time.Hour + time.Minute).UnixNano()}
	for _, src := range rows {
		out.Sources = append(out.Sources, ApplicationLogAgentSource(src))
	}
	if err == nil {
		out.Controls, err = s.AgentControls(ctx, hostID)
	}
	return out, err
}

func (s *ApplicationLogService) AgentHeartbeat(ctx context.Context, src model.ApplicationLogSource, health agentlogs.Health) error {
	if health.Revision != ApplicationLogAgentSource(src).Revision || health.ActiveFiles < 0 || health.ActiveFiles > len(src.Files) || health.PendingBytes < 0 || health.PendingBatches < 0 || health.UnreadBytes < 0 {
		return errors.New("Agent 采集配置版本或状态无效")
	}
	at := applicationLogNow()
	issue := ""
	if !health.Healthy {
		issue = strings.TrimSpace(RedactApplicationLog(health.Error))
		if issue == "" {
			issue = "Agent 日志采集未就绪"
		}
		issue = string([]rune(issue)[:min(250, len([]rune(issue)))])
	}
	warning := []rune(RedactApplicationLog(health.Warning))
	changes := map[string]any{"last_heartbeat_at": at, "collector_error": issue, "applied_revision": health.Revision, "active_files": health.ActiveFiles, "pending_bytes": health.PendingBytes, "uploaded_lines": health.UploadedLines, "collector_warning": string(warning[:min(250, len(warning))]), "pending_batches": health.PendingBatches, "unread_bytes": health.UnreadBytes, "backfilling": health.Backfilling, "oldest_pending_at": health.OldestPendingAt}

	if health.ControlRevision == src.ControlRevision {
		changes["runtime_state"] = "running"
		changes["applied_control_revision"] = health.ControlRevision
		changes["runtime_seen_at"] = at
		changes["control_error"] = ""
	}
	if health.Healthy && !health.Backfilling && src.RecordingStartedAt == nil {
		changes["recording_started_at"] = at
	}
	return s.db.WithContext(ctx).Model(&model.ApplicationLogSource{}).Where("id = ? AND control_revision = ? AND collector_mode = ? AND enabled = ? AND deleted_at IS NULL", src.ID, src.ControlRevision, "agent", true).Updates(changes).Error
}
func (s *ApplicationLogService) Heartbeat(ctx context.Context, id uint, healthy bool) error {
	at := applicationLogNow()
	issue := ""
	if !healthy {
		issue = "采集器未就绪或日志文件不可读"
	}
	changes := map[string]any{"last_heartbeat_at": at, "collector_error": issue}
	if healthy {
		if err := s.db.WithContext(ctx).Model(&model.ApplicationLogSource{}).Where("id = ? AND recording_started_at IS NULL", id).Update("recording_started_at", at).Error; err != nil {
			return err
		}
	}
	return s.db.WithContext(ctx).Model(&model.ApplicationLogSource{}).Where("id = ? AND enabled = ? AND deleted_at IS NULL", id, true).Updates(changes).Error
}
func (s *ApplicationLogService) Rules(ctx context.Context, sourceID uint) ([]model.ApplicationLogRule, error) {
	out := []model.ApplicationLogRule{}
	err := s.db.WithContext(ctx).Where("source_id = ? AND deleted_at IS NULL", sourceID).Order("id").Find(&out).Error
	return out, err
}
func ValidateApplicationLogRule(r *model.ApplicationLogRule) error {
	r.Name = strings.TrimSpace(r.Name)
	r.Level = strings.ToUpper(strings.TrimSpace(r.Level))
	if r.Name == "" || len(r.Name) > 120 || len(r.Pattern) > 500 || len(r.Exclude) > 500 {
		return errors.New("规则名称或匹配条件无效")
	}
	if r.Level != "" && r.Level != "ERROR" && r.Level != "WARN" && r.Level != "INFO" && r.Level != "DEBUG" {
		return errors.New("日志级别无效")
	}
	if r.Level == "" && r.Pattern == "" {
		return errors.New("请至少选择日志级别或匹配内容")
	}
	if r.Regex {
		if _, err := regexp.Compile(r.Pattern); err != nil {
			return errors.New("正则表达式无效")
		}
	}
	if r.WindowSeconds < 60 || r.WindowSeconds > 3600 || r.Threshold < 1 || r.Threshold > 1000000 || r.TriggerCount < 1 || r.TriggerCount > 20 || r.RecoverCount < 1 || r.RecoverCount > 20 || r.RecoverThreshold < 0 || r.RecoverThreshold >= r.Threshold {
		return errors.New("统计窗口、触发或恢复条件无效")
	}
	if r.RepeatSeconds < 60 || r.RepeatSeconds > 86400 {
		return errors.New("重复通知间隔应为 60 至 86400 秒")
	}
	if r.Severity != "warning" && r.Severity != "critical" {
		return errors.New("告警级别无效")
	}
	if r.Threshold == 1 {
		r.RecoverThreshold = 0
	}
	if len(r.ChannelIDs) > 20 {
		return errors.New("告警通道过多")
	}
	return nil
}
func ApplicationLogCondition(r model.ApplicationLogRule) string {
	parts := []string{}
	if r.Level != "" {
		parts = append(parts, r.Level)
	}
	if r.Pattern != "" {
		label := "包含 "
		if r.Regex {
			label = "匹配 "
		}
		parts = append(parts, label+r.Pattern)
	}
	if r.Exclude != "" {
		parts = append(parts, "排除 "+r.Exclude)
	}
	text := fmt.Sprintf("%s；%d 秒内 ≥ %d 次，连续 %d 次", strings.Join(parts, "，"), r.WindowSeconds, r.Threshold, r.TriggerCount)
	if r.ManualRecovery {
		return text + "；手动确认恢复"
	}
	return text + fmt.Sprintf("；恢复 ≤ %d 次，连续 %d 次", r.RecoverThreshold, r.RecoverCount)
}
func (s *ApplicationLogService) SaveRule(ctx context.Context, sourceID, id uint, in model.ApplicationLogRule) (model.ApplicationLogRule, error) {
	return s.saveRule(ctx, sourceID, id, in, nil)
}
func (s *ApplicationLogService) saveRule(ctx context.Context, sourceID, id uint, in model.ApplicationLogRule, binding *model.ApplicationLogRule) (model.ApplicationLogRule, error) {
	if err := ValidateApplicationLogRule(&in); err != nil {
		return in, err
	}
	channels := []uint{}
	seen := map[uint]bool{}
	for _, ch := range in.ChannelIDs {
		if ch == 0 || seen[ch] {
			continue
		}
		var count int64
		if err := s.db.WithContext(ctx).Model(&model.AlertChannel{}).Where("id = ? AND enabled = ?", ch, true).Count(&count).Error; err != nil || count != 1 {
			return in, errors.New("请选择已启用的告警通道")
		}
		seen[ch] = true
		channels = append(channels, ch)
	}
	in.ChannelIDs = channels
	var out model.ApplicationLogRule
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var src model.ApplicationLogSource
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND deleted_at IS NULL", sourceID).First(&src).Error; err != nil {
			return err
		}
		at := applicationLogNow()
		action := "created"
		if id != 0 {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND source_id = ? AND deleted_at IS NULL", id, sourceID).First(&out).Error; err != nil {
				return err
			}
			if in.Revision != out.Revision {
				return errors.New("规则已被修改，请刷新后重试")
			}
			if err := closeApplicationLogIncident(tx, &out, "规则配置已更新", at); err != nil {
				return err
			}
			action = "updated"
		}
		enabledAt := out.EnabledAt
		if in.Enabled && (id == 0 || !out.Enabled) {
			enabledAt = &at
		}
		created := out.CreatedAt
		templateID, templateKey, templateRevision := out.TemplateID, out.TemplateKey, out.TemplateRevision
		if binding != nil {
			templateID, templateKey, templateRevision = binding.TemplateID, binding.TemplateKey, binding.TemplateRevision
		}
		out = model.ApplicationLogRule{TemplateID: templateID, TemplateKey: templateKey, TemplateRevision: templateRevision, ID: id, SourceID: sourceID, Name: in.Name, Level: in.Level, Pattern: in.Pattern, Regex: in.Regex, Exclude: in.Exclude, WindowSeconds: in.WindowSeconds, Threshold: in.Threshold, TriggerCount: in.TriggerCount, RecoverThreshold: in.RecoverThreshold, RecoverCount: in.RecoverCount, Severity: in.Severity, ChannelIDs: channels, RepeatSeconds: in.RepeatSeconds, ManualRecovery: in.ManualRecovery, Enabled: in.Enabled, EnabledAt: enabledAt, Revision: out.Revision + 1, Status: "waiting", CreatedAt: created}
		if !in.Enabled || !src.Enabled {
			out.Status = "paused"
		}
		if err := tx.Save(&out).Error; err != nil {
			return err
		}
		return tx.Create(&model.ApplicationLogRuleEvent{RuleID: out.ID, SourceID: sourceID, Action: action, Enabled: out.Enabled && src.Enabled, Revision: out.Revision, Condition: ApplicationLogCondition(out), OccurredAt: at}).Error
	})
	return out, err
}
func (s *ApplicationLogService) DeleteRule(ctx context.Context, sourceID, id uint) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var r model.ApplicationLogRule
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND source_id = ? AND deleted_at IS NULL", id, sourceID).First(&r).Error; err != nil {
			return err
		}
		at := applicationLogNow()
		if err := closeApplicationLogIncident(tx, &r, "规则已删除", at); err != nil {
			return err
		}
		if err := tx.Model(&r).Updates(map[string]any{"enabled": false, "deleted_at": at, "active_incident_id": nil, "revision": r.Revision + 1}).Error; err != nil {
			return err
		}
		return tx.Create(&model.ApplicationLogRuleEvent{RuleID: r.ID, SourceID: sourceID, Action: "deleted", Revision: r.Revision + 1, OccurredAt: at}).Error
	})
}
func closeApplicationLogIncident(tx *gorm.DB, r *model.ApplicationLogRule, reason string, at time.Time) error {
	if r.ActiveIncidentID == nil {
		return nil
	}
	if err := tx.Model(&model.ApplicationLogIncident{}).Where("id = ? AND status = ?", *r.ActiveIncidentID, "firing").Updates(map[string]any{"status": "closed", "closed_at": at, "ended_at": at, "close_reason": reason}).Error; err != nil {
		return err
	}
	return tx.Model(&model.ApplicationLogNotification{}).Where("incident_id = ? AND kind IN ? AND status = ?", *r.ActiveIncidentID, []string{"firing", "repeat"}, "pending").Update("status", "cancelled").Error
}
func (s *ApplicationLogService) CloseIncident(ctx context.Context, sourceID, id uint) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var incident model.ApplicationLogIncident
		if err := tx.Where("id = ? AND source_id = ?", id, sourceID).First(&incident).Error; err != nil {
			return err
		}
		var r model.ApplicationLogRule
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&r, incident.RuleID).Error; err != nil {
			return err
		}
		if r.ActiveIncidentID == nil || *r.ActiveIncidentID != id {
			return errors.New("该事件已结束")
		}
		at := applicationLogNow()
		if err := closeApplicationLogIncident(tx, &r, "人工关闭", at); err != nil {
			return err
		}
		return tx.Model(&r).Updates(map[string]any{"active_incident_id": nil, "trigger_streak": 0, "recover_streak": 0, "status": "waiting"}).Error
	})
}
func (s *ApplicationLogService) Incidents(ctx context.Context, sourceID uint, page int) ([]model.ApplicationLogIncident, int64, error) {
	if page < 1 {
		page = 1
	}
	if page > 10000 {
		return nil, 0, errors.New("页码超出范围")
	}
	q := s.db.WithContext(ctx).Model(&model.ApplicationLogIncident{}).Where("source_id = ?", sourceID)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	out := []model.ApplicationLogIncident{}
	err := q.Order("started_at DESC,id DESC").Offset((page - 1) * 20).Limit(20).Find(&out).Error
	return out, total, err
}
func (s *ApplicationLogService) Preview(ctx context.Context, src model.ApplicationLogSource, r model.ApplicationLogRule) (map[string]any, error) {
	if err := ValidateApplicationLogRule(&r); err != nil {
		return nil, err
	}
	at := applicationLogNow()
	count, err := s.Loki.Count(ctx, src.ID, r, at, r.WindowSeconds)
	if err != nil {
		return nil, err
	}
	lines, _, err := s.Loki.Lines(ctx, src.ID, r, at.Add(-time.Duration(r.WindowSeconds)*time.Second), at, 5)
	if err != nil {
		return nil, err
	}
	return map[string]any{"count": count, "lines": lines, "collectorHealth": ApplicationLogHealth(src, at), "condition": ApplicationLogCondition(r)}, nil
}
func applicationLogMessageJSON(m AlertMessage) string { raw, _ := json.Marshal(m); return string(raw) }
