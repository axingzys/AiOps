package service

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/inspection"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
)

type AvailabilityInspectionSource struct{ db *gorm.DB }

func NewAvailabilityInspectionSource(db *gorm.DB) *AvailabilityInspectionSource {
	return &AvailabilityInspectionSource{db: db}
}
func (*AvailabilityInspectionSource) Key() string  { return "availability" }
func (*AvailabilityInspectionSource) Name() string { return "可用性监控" }
func (s *AvailabilityInspectionSource) authorize(ctx context.Context, req inspection.CaptureRequest) (uint, error) {
	id, err := strconv.ParseUint(req.Resource.ID, 10, 32)
	if err != nil || id == 0 || req.Resource.Type != "host" {
		return 0, fmt.Errorf("巡检资源无效")
	}
	allowed, err := rbacdata.NewAssetPermissionRepo(s.db).CheckHostOperationPermission(ctx, req.OperatorID, uint(id), rbacbiz.PermissionView)
	if err != nil {
		return 0, err
	}
	if !allowed {
		return 0, fmt.Errorf("无权读取该主机的可用性监控")
	}
	return uint(id), nil
}
func (s *AvailabilityInspectionSource) Capture(ctx context.Context, req inspection.CaptureRequest) (inspection.SourceReport, error) {
	out := inspection.SourceReport{Rules: []inspection.RuleReport{}, Alerts: []inspection.AlertRecord{}, HistoryStatus: "complete"}
	hostID, err := s.authorize(ctx, req)
	if err != nil {
		return out, err
	}
	if !s.db.Migrator().HasTable(&model.AvailabilityMonitor{}) {
		return out, nil
	}
	var monitors []model.AvailabilityMonitor
	if err := s.db.WithContext(ctx).Where("host_id = ? AND enabled = ? AND created_at <= ?", hostID, true, req.End).Order("id").Find(&monitors).Error; err != nil {
		return out, err
	}
	for _, m := range monitors {
		checks := []model.AvailabilityCheck{}
		if err := s.db.WithContext(ctx).Where("monitor_id = ? AND host_id = ? AND checked_at < ? AND valid_until > ?", m.ID, hostID, req.End, req.Start).Order("checked_at,id").Find(&checks).Error; err != nil {
			return out, err
		}
		stats, _ := availabilitySummarize(checks, req.Start, req.End, 1)
		events := []model.AvailabilityEvent{}
		if err := s.db.WithContext(ctx).Where("monitor_id = ? AND occurred_at <= ?", m.ID, req.End).Order("occurred_at,id").Find(&events).Error; err != nil {
			return out, err
		}
		periods := availabilityInspectionPeriods(events, hostID, req.Start, req.End)
		enabled := int64(0)
		for _, p := range periods {
			if p.DurationSeconds != nil {
				enabled += *p.DurationSeconds
			}
		}
		row := inspection.RuleReport{Resource: req.Resource, RuleID: m.ID, RuleName: m.Name, MonitorObject: availabilityprobe.Object(availabilityprobe.Config{Type: m.Type, Target: availabilitySafeTarget(m.Target), Options: m.Options}), Condition: availabilityInspectionCondition(m), Severity: "warning", RuleState: "enabled", EnabledAt: m.EnabledAt, Revision: m.Revision, LifecycleRecorded: true, EnabledPeriods: periods, EnabledDurationSeconds: &enabled, AlertCountKnown: true, AlertDurationKnown: true, CoveredSeconds: int64(math.Ceil(stats.ObservedSeconds)), Status: "skipped", SnapshotStatus: "skipped", CheckStatus: "skipped", CurrentValue: "等待检测"}
		// Explicit, recorded intervals prevent generic report normalization from
		// substituting the entire month for a newly imported monitor's lifetime.
		row.ActivePeriods = []inspection.ActivePeriod{}
		for _, period := range periods {
			if period.Start != nil {
				row.ActivePeriods = append(row.ActivePeriods, inspection.ActivePeriod{Start: *period.Start, End: period.End, Confirmed: true})
			}
		}
		row.ActiveSeconds = enabled
		row.InactiveSeconds = max(0, int64(req.End.Sub(req.Start).Seconds())-enabled)
		if availabilityInMaintenance(&m, req.End) {
			row.CheckStatus = "not_applicable"
			row.SnapshotStatus = "not_applicable"
			row.CurrentValue = "维护中"
		}
		if len(events) > 0 {
			recorded := events[0].OccurredAt
			row.RecordedSince = &recorded
			if out.RecordedSince == nil || recorded.Before(*out.RecordedSince) {
				out.RecordedSince = &recorded
			}
		}
		// Use the last sample available at the frozen report boundary. Historical
		// peaks do not turn a healthy current endpoint into an abnormal check.
		var latest model.AvailabilityCheck
		if err := s.db.WithContext(ctx).Where("monitor_id = ? AND host_id = ? AND checked_at <= ?", m.ID, hostID, req.End).Order("checked_at DESC,id DESC").Limit(1).Find(&latest).Error; err != nil {
			return out, err
		}
		if latest.ID != 0 && latest.ValidUntil.After(req.End) && !availabilityInMaintenance(&m, req.End) {
			row.SnapshotAt = &latest.CheckedAt
			row.SnapshotSource = "可用性监控"
			if latest.Location != "" {
				row.SnapshotSource += " · " + latest.Location
			}
			row.CurrentValue = latest.Message
			if latest.Observed != "" {
				row.CurrentValue = latest.Observed
			} else if latest.Value != nil {
				row.CurrentValue = fmt.Sprintf("%g %s", *latest.Value, availabilityprobe.Unit(m.Type))
			} else if latest.ResponseTime != nil {
				row.CurrentValue = fmt.Sprintf("%.2f ms", *latest.ResponseTime)
			}
			if latest.EngineStatus == "normal" || latest.EngineStatus == "pending" {
				row.CheckStatus = "passed"
			} else if latest.EngineStatus == "abnormal" {
				row.CheckStatus = "failed"
			}
			row.SnapshotStatus = row.CheckStatus
		}
		incidents := []model.AvailabilityIncident{}
		if err := s.db.WithContext(ctx).Where("monitor_id = ? AND host_id = ? AND started_at < ? AND (ended_at IS NULL OR ended_at > ?)", m.ID, hostID, req.End, req.Start).Order("started_at,id").Find(&incidents).Error; err != nil {
			return out, err
		}
		row.AlertCount = len(incidents)
		if stats.ObservedSeconds > 0 {
			row.Status = "passed"
		}
		if len(incidents) > 0 {
			row.Status = "failed"
		}
		for _, incident := range incidents {
			event := availabilityInspectionAlert(incident, req.Start, req.End)
			out.Alerts = append(out.Alerts, event)
			if event.PeriodDurationSeconds != nil {
				row.AlertDurationSeconds += *event.PeriodDurationSeconds
			}
			if incident.EndedAt == nil || incident.EndedAt.After(req.End) {
				row.FiringAtEnd++
			}
			if incident.RecoveredAt != nil && !incident.RecoveredAt.Before(req.Start) && !incident.RecoveredAt.After(req.End) {
				row.RecoveredInPeriod++
			}
			if incident.ClosedAt != nil && !incident.ClosedAt.Before(req.Start) && !incident.ClosedAt.After(req.End) {
				row.ClosedInPeriod++
			}
		}
		out.Rules = append(out.Rules, row)
	}
	return out, nil
}
func availabilityInspectionPeriods(events []model.AvailabilityEvent, hostID uint, start, end time.Time) []inspection.EnabledPeriod {
	out := []inspection.EnabledPeriod{}
	var from *time.Time
	for _, e := range events {
		if e.OccurredAt.After(end) {
			break
		}
		active := e.Enabled && e.HostID == hostID && e.Action != "deleted"
		if active && from == nil {
			at := e.OccurredAt
			if at.Before(start) {
				at = start
			}
			from = &at
		}
		if !active && from != nil {
			until := e.OccurredAt
			if until.After(start) && until.After(*from) {
				seconds := int64(until.Sub(*from).Seconds())
				out = append(out, inspection.EnabledPeriod{Start: from, End: until, DurationSeconds: &seconds})
			}
			from = nil
		}
	}
	if from != nil && end.After(*from) {
		seconds := int64(end.Sub(*from).Seconds())
		out = append(out, inspection.EnabledPeriod{Start: from, End: end, DurationSeconds: &seconds})
	}
	return out
}
func availabilityInspectionAlert(i model.AvailabilityIncident, start, end time.Time) inspection.AlertRecord {
	until := end
	if i.EndedAt != nil && i.EndedAt.Before(until) {
		until = *i.EndedAt
	}
	from := i.StartedAt
	if from.Before(start) {
		from = start
	}
	period := max(0, int64(until.Sub(from).Seconds()))
	total := max(0, int64(until.Sub(i.StartedAt).Seconds()))
	status := i.Status
	if i.EndedAt == nil || i.EndedAt.After(end) {
		status = "firing"
	}
	return inspection.AlertRecord{ID: i.ID, EpisodeKey: fmt.Sprintf("availability:%d", i.ID), IncidentID: i.ID, RuleID: i.MonitorID, HostID: i.HostID, RuleName: i.MonitorName, MonitorObject: i.MonitorName, Metric: "availability", Severity: "warning", Status: status, StartsAt: &i.StartedAt, EndsAt: i.EndedAt, RecoveredAt: i.RecoveredAt, ClosedAt: i.ClosedAt, CloseReason: i.CloseReason, HistorySource: "recorded", DurationSeconds: &total, PeriodDurationSeconds: &period, RecoveredAfterPeriod: i.RecoveredAt != nil && i.RecoveredAt.After(end), ClosedAfterPeriod: i.ClosedAt != nil && i.ClosedAt.After(end)}
}
func (s *AvailabilityInspectionSource) Refresh(ctx context.Context, req inspection.CaptureRequest, frozen []inspection.AlertRecord) ([]inspection.AlertRecord, error) {
	hostID, err := s.authorize(ctx, req)
	if err != nil {
		return nil, err
	}
	out := []inspection.AlertRecord{}
	for _, event := range frozen {
		var row model.AvailabilityIncident
		if err := s.db.WithContext(ctx).Where("id = ? AND monitor_id = ? AND host_id = ?", event.ID, event.RuleID, hostID).First(&row).Error; err != nil {
			return nil, err
		}
		updated := availabilityInspectionAlert(row, req.Start, req.End)
		updated.Status = row.Status
		out = append(out, updated)
	}
	return out, nil
}

func availabilityInspectionCondition(m model.AvailabilityMonitor) string {
	condition := availabilityprobe.Describe(availabilityprobe.Config{Type: m.Type, Target: m.Target, AcceptedCodes: m.AcceptedCodes, Options: m.Options})
	if m.Type == "push" {
		condition = fmt.Sprintf("每 %d 秒内收到心跳", m.Interval)
	}
	if m.Type == "manual" {
		return condition
	}
	return fmt.Sprintf("%s；连续 %d 次失败告警，连续 %d 次成功恢复", condition, m.FailureThreshold, m.RecoveryThreshold)
}
