package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/inspection"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
)

type ApplicationLogInspectionSource struct{ db *gorm.DB }

func NewApplicationLogInspectionSource(db *gorm.DB) *ApplicationLogInspectionSource {
	return &ApplicationLogInspectionSource{db: db}
}
func (*ApplicationLogInspectionSource) Key() string  { return "application_logs" }
func (*ApplicationLogInspectionSource) Name() string { return "应用日志监控" }
func (s *ApplicationLogInspectionSource) authorize(ctx context.Context, req inspection.CaptureRequest) (uint, error) {
	id, err := strconv.ParseUint(req.Resource.ID, 10, 32)
	if err != nil || id == 0 || req.Resource.Type != "host" {
		return 0, errors.New("巡检主机无效")
	}
	allowed, err := rbacdata.NewAssetPermissionRepo(s.db).CheckHostOperationPermission(ctx, req.OperatorID, uint(id), rbacbiz.PermissionView)
	if err != nil || !allowed {
		return 0, errors.New("无权读取该主机的日志监控")
	}
	return uint(id), nil
}
func (s *ApplicationLogInspectionSource) Capture(ctx context.Context, req inspection.CaptureRequest) (inspection.SourceReport, error) {
	out := inspection.SourceReport{Rules: []inspection.RuleReport{}, Alerts: []inspection.AlertRecord{}, HistoryStatus: "complete"}
	host, err := s.authorize(ctx, req)
	if err != nil {
		return out, err
	}
	if !s.db.Migrator().HasTable(&model.ApplicationLogSource{}) {
		return out, nil
	}
	sources := []model.ApplicationLogSource{}
	if err := s.db.WithContext(ctx).Where("host_id = ? AND deleted_at IS NULL AND created_at <= ?", host, req.End).Find(&sources).Error; err != nil {
		return out, err
	}
	for _, src := range sources {
		rules := []model.ApplicationLogRule{}
		if err := s.db.WithContext(ctx).Where("source_id = ? AND enabled = ? AND deleted_at IS NULL AND created_at <= ?", src.ID, true, req.End).Order("id").Find(&rules).Error; err != nil {
			return out, err
		}
		for _, rule := range rules {
			row := inspection.RuleReport{Resource: req.Resource, HostID: host, RuleID: rule.ID, RuleName: rule.Name, MonitorObject: src.Application, Condition: ApplicationLogCondition(rule), Severity: rule.Severity, RuleState: "enabled", EnabledAt: rule.EnabledAt, Revision: rule.Revision, LifecycleRecorded: true, ActivePeriods: []inspection.ActivePeriod{}, EnabledPeriods: []inspection.EnabledPeriod{}, Missing: []inspection.Range{}, Revisions: []inspection.Revision{}, Status: "skipped", SnapshotStatus: "skipped", CheckStatus: "skipped", CurrentValue: "等待有效检查", SnapshotSource: "应用日志监控", AlertCountKnown: true, AlertDurationKnown: true}
			events := []model.ApplicationLogRuleEvent{}
			if err := s.db.WithContext(ctx).Where("rule_id = ? AND occurred_at <= ?", rule.ID, req.End).Order("occurred_at,id").Find(&events).Error; err != nil {
				return out, err
			}
			var from *time.Time
			var seconds int64
			appendPeriod := func(until time.Time) {
				if from == nil || !until.After(*from) {
					return
				}
				n := int64(until.Sub(*from).Seconds())
				seconds += n
				at := *from
				row.EnabledPeriods = append(row.EnabledPeriods, inspection.EnabledPeriod{Start: &at, End: until, DurationSeconds: &n})
				row.ActivePeriods = append(row.ActivePeriods, inspection.ActivePeriod{Start: at, End: until, Confirmed: true})
			}
			for _, event := range events {
				if row.RecordedSince == nil {
					at := event.OccurredAt
					row.RecordedSince = &at
				}
				if !event.OccurredAt.Before(req.Start) {
					row.Lifecycle = append(row.Lifecycle, inspection.RuleEvent{ID: event.ID, RuleID: rule.ID, Source: "application_logs", Action: event.Action, OccurredAt: event.OccurredAt, Enabled: event.Enabled, Revision: event.Revision, Name: rule.Name, Target: src.Application, Condition: event.Condition})
				}
				if event.Enabled && from == nil {
					at := event.OccurredAt
					if at.Before(req.Start) {
						at = req.Start
					}
					from = &at
				}
				if !event.Enabled && from != nil {
					if event.OccurredAt.After(req.Start) {
						appendPeriod(event.OccurredAt)
					}
					from = nil
				}
			}
			appendPeriod(req.End)
			row.EnabledDurationSeconds = &seconds
			row.ActiveSeconds = seconds
			row.InactiveSeconds = max(0, int64(req.End.Sub(req.Start).Seconds())-seconds)
			if row.RecordedSince != nil && (out.RecordedSince == nil || row.RecordedSince.Before(*out.RecordedSince)) {
				out.RecordedSince = row.RecordedSince
			}
			var check model.ApplicationLogCheck
			if current, ok := currentApplicationLogCheck(rule, req.End); ok {
				check = current
			}
			// Completed reports retain their own frozen evidence. Check rows are
			// latest-only, so they cannot establish a historical point-in-time
			// result or fill a missing snapshot with today's healthy state.
			if check.ID != 0 && req.End.Sub(check.CheckedAt) <= 2*time.Minute && check.Count != nil && check.Error == "" {
				row.SnapshotAt = &check.CheckedAt
				row.CurrentValue = fmt.Sprintf("%d 秒内 %d 次", rule.WindowSeconds, *check.Count)
				row.CheckStatus = "passed"
				if check.Status == "firing" {
					row.CheckStatus = "failed"
				}
				row.SnapshotStatus = row.CheckStatus
				row.Status = "passed"
				row.CoveredSeconds = max(1, min(seconds, int64(rule.WindowSeconds)))
			} else if check.Error != "" {
				row.EvaluationReason = check.Error
				row.CurrentValue = "采集待核实"
			}
			incidents := []model.ApplicationLogIncident{}
			if err := s.db.WithContext(ctx).Where("rule_id = ? AND source_id = ? AND host_id = ? AND started_at < ? AND (ended_at IS NULL OR ended_at > ?)", rule.ID, src.ID, host, req.End, req.Start).Order("started_at,id").Find(&incidents).Error; err != nil {
				return out, err
			}
			row.AlertCount = len(incidents)
			if len(incidents) > 0 {
				row.Status = "failed"
			}
			for _, incident := range incidents {
				event := applicationLogInspectionAlert(incident, req.Start, req.End)
				out.Alerts = append(out.Alerts, event)
				row.AlertDurationSeconds += *event.PeriodDurationSeconds
				if event.Status == "firing" {
					row.FiringAtEnd++
				}
				if incident.RecoveredAt != nil && !incident.RecoveredAt.Before(req.Start) && !incident.RecoveredAt.After(req.End) {
					row.RecoveredInPeriod++
				}
				if incident.ClosedAt != nil && !incident.ClosedAt.Before(req.Start) && !incident.ClosedAt.After(req.End) {
					row.ClosedInPeriod++
				}
			}
			if src.Backfilling {
				row.Status = "skipped"
				if row.AlertCount > 0 {
					row.Status = "failed"
				}
				row.SnapshotStatus = "skipped"
				row.CheckStatus = "skipped"
				row.CurrentValue = "积压补传中"
				row.EvaluationReason = "日志尚未追上当前文件，暂缓告警评估"
				row.CoveredSeconds = 0
			}
			if !src.Enabled {
				row.RuleState = "paused"
				row.Status = "not_applicable"
				row.SnapshotStatus = "not_applicable"
				row.CheckStatus = "not_applicable"
				row.CurrentValue = "已暂停"
				row.EvaluationReason = "采集暂停"
				row.CoveredSeconds = 0
			}
			out.Rules = append(out.Rules, row)
		}
	}
	return out, nil
}

func currentApplicationLogCheck(rule model.ApplicationLogRule, end time.Time) (model.ApplicationLogCheck, bool) {
	if rule.LastEvaluatedAt == nil || rule.LastEvaluatedAt.After(end) {
		return model.ApplicationLogCheck{}, false
	}
	return model.ApplicationLogCheck{ID: rule.ID, RuleID: rule.ID, Revision: rule.Revision, Count: rule.CurrentCount, Status: rule.Status, Error: rule.LastError, CheckedAt: *rule.LastEvaluatedAt}, true
}
func applicationLogInspectionAlert(i model.ApplicationLogIncident, start, end time.Time) inspection.AlertRecord {
	until := end
	if i.EndedAt != nil && i.EndedAt.Before(until) {
		until = *i.EndedAt
	}
	from := i.StartedAt
	if from.Before(start) {
		from = start
	}
	period := max(0, int64(until.Sub(from).Seconds()))
	duration := max(0, int64(until.Sub(i.StartedAt).Seconds()))
	status := i.Status
	if i.EndedAt == nil || i.EndedAt.After(end) {
		status = "firing"
	}
	recovery := ""
	if i.RecoveryCount != nil {
		recovery = fmt.Sprint(*i.RecoveryCount)
	}
	return inspection.AlertRecord{ID: i.ID, EpisodeKey: fmt.Sprintf("application_logs:%d", i.ID), IncidentID: i.ID, RuleID: i.RuleID, HostID: i.HostID, RuleName: i.RuleName, MonitorObject: i.Application, Metric: "log_matches", Severity: i.Severity, Status: status, TriggerValue: fmt.Sprint(i.TriggerCount), CurrentValue: fmt.Sprint(i.TriggerCount), RecoveryValue: recovery, Threshold: i.Condition, StartsAt: &i.StartedAt, EndsAt: i.EndedAt, RecoveredAt: i.RecoveredAt, ClosedAt: i.ClosedAt, CloseReason: i.CloseReason, HistorySource: "recorded", DurationSeconds: &duration, PeriodDurationSeconds: &period, RecoveredAfterPeriod: i.RecoveredAt != nil && i.RecoveredAt.After(end), ClosedAfterPeriod: i.ClosedAt != nil && i.ClosedAt.After(end)}
}
func (s *ApplicationLogInspectionSource) Refresh(ctx context.Context, req inspection.CaptureRequest, frozen []inspection.AlertRecord) ([]inspection.AlertRecord, error) {
	host, err := s.authorize(ctx, req)
	if err != nil {
		return nil, err
	}
	out := []inspection.AlertRecord{}
	for _, record := range frozen {
		var i model.ApplicationLogIncident
		err := s.db.WithContext(ctx).Where("id = ? AND rule_id = ? AND host_id = ?", record.ID, record.RuleID, host).First(&i).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			out = append(out, record)
			continue
		}
		if err != nil {
			return nil, err
		}
		row := applicationLogInspectionAlert(i, req.Start, req.End)
		row.Status = i.Status
		out = append(out, row)
	}
	return out, nil
}
