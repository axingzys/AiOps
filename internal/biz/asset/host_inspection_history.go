package asset

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/inspection"
)

type HostInspectionAlertRecord = inspection.AlertRecord
type HostInspectionAlertHistory struct {
	PeriodStart   time.Time                   `json:"periodStart"`
	PeriodEnd     time.Time                   `json:"periodEnd"`
	UpdatedAt     time.Time                   `json:"updatedAt"`
	RecordedSince *time.Time                  `json:"recordedSince,omitempty"`
	DataStatus    string                      `json:"dataStatus"`
	Items         []HostInspectionAlertRecord `json:"items"`
	Total         int                         `json:"total"`
	Firing        int                         `json:"firing"`
	Recovered     int                         `json:"recovered"`
	Closed        int                         `json:"closed"`
	Unknown       int                         `json:"unknown"`
}

// History is optional for older repositories. It never changes frozen checks.
type HostInspectionAlertHistoryRepo interface {
	ListInspectionAlertHistory(context.Context, uint, time.Time, time.Time) ([]HostInspectionAlertRecord, *time.Time, error)
	GetInspectionAlertRecords(context.Context, uint, []uint) ([]HostInspectionAlertRecord, error)
}

func inspectionReportWindow(window string) time.Duration {
	switch window {
	case "1h":
		return time.Hour
	case "7d":
		return 7 * 24 * time.Hour
	case "15d":
		return 15 * 24 * time.Hour
	case "30d":
		return 30 * 24 * time.Hour
	default:
		return 24 * time.Hour
	}
}
func (uc *HostInspectionUseCase) readInspectionAlertHistory(ctx context.Context, report *HostInspectionReport) HostInspectionAlertHistory {
	snapshot, _ := DecodeHostInspectionTemplateSnapshot(report.TemplateSnapshotJSON)
	end := report.CreatedAt
	if report.GeneratedAt != nil {
		end = *report.GeneratedAt
	}
	if end.IsZero() {
		end = time.Now()
	}
	h := HostInspectionAlertHistory{PeriodStart: end.Add(-inspectionReportWindow(snapshot.ReportWindow)), PeriodEnd: end, UpdatedAt: time.Now(), Items: []HostInspectionAlertRecord{}, DataStatus: "unavailable"}
	repo, ok := uc.repo.(HostInspectionAlertHistoryRepo)
	if !ok {
		return h
	}
	rows, since, err := repo.ListInspectionAlertHistory(ctx, report.HostID, h.PeriodStart, h.PeriodEnd)
	if err != nil {
		return h
	}
	h.DataStatus, h.RecordedSince = "complete", since
	if since == nil || h.PeriodStart.Before(*since) {
		h.DataStatus = "partial"
	}
	selected := map[uint]bool{}
	for _, rule := range snapshot.MonitorRules {
		selected[rule.ID] = true
	}
	// Retain the host-wide alert category for legacy templates without a rule
	// manifest. Newer reports are restricted to their frozen rules below.
	all := snapshot.MonitorMode == "auto"
	for _, category := range snapshot.Categories {
		if category == "alert" {
			all = true
		}
	}
	for _, row := range rows {
		if all || selected[row.RuleID] {
			h.Items = append(h.Items, row)
		}
	}
	h.scopeToReportRules(report)
	h.summarize()
	return h
}
func (uc *HostInspectionUseCase) reportAlertHistory(ctx context.Context, report *HostInspectionReport) HostInspectionAlertHistory {
	var h HostInspectionAlertHistory
	frozen := report.AlertHistoryJSON != "" && json.Unmarshal([]byte(report.AlertHistoryJSON), &h) == nil
	if !frozen {
		h = uc.readInspectionAlertHistory(ctx, report)
		if h.DataStatus == "complete" {
			h.DataStatus = "partial"
		}
	}
	h.UpdatedAt = time.Now()
	if repo, ok := uc.repo.(HostInspectionAlertHistoryRepo); ok && frozen {
		ids := []uint{}
		for _, row := range h.Items {
			// Pending legacy classifications may acquire verified closure evidence.
			if row.ID != 0 && (row.Source == "" || row.Source == "host") && (row.Status == "firing" || row.Status == "unknown") {
				ids = append(ids, row.ID)
			}
		}
		if len(ids) > 0 {
			rows, err := repo.GetInspectionAlertRecords(ctx, report.HostID, ids)
			if err != nil {
				h.DataStatus = "unavailable"
			} else {
				byID := map[uint]HostInspectionAlertRecord{}
				for _, row := range rows {
					byID[row.ID] = row
				}
				for i := range h.Items {
					row := &h.Items[i]
					if row.Source != "" && row.Source != "host" {
						continue
					}
					if live, found := byID[row.ID]; found && live.EpisodeKey == row.EpisodeKey {
						row.Status, row.RecoveredAt, row.ClosedAt, row.RecoveryValue, row.CloseReason, row.EndsAt = live.Status, live.RecoveredAt, live.ClosedAt, live.RecoveryValue, live.CloseReason, live.EndsAt
					}
				}
			}
		}
	}
	if frozen {
		uc.refreshInspectionSourceAlerts(ctx, report, &h)
	}
	// Legacy reports retain their original evidence, even when an old incident
	// has already been overwritten or removed. Do not invent its recovery.
	if !frozen {
		for _, old := range decodeInspectionAlerts(report.AlertSummaryJSON) {
			found := false
			for _, row := range h.Items {
				if row.IncidentID == old.ID && row.StartsAt != nil && old.StartsAt != nil && row.StartsAt.UnixMilli() == old.StartsAt.UnixMilli() {
					found = true
					break
				}
			}
			if !found {
				h.Items = append(h.Items, HostInspectionAlertRecord{EpisodeKey: fmt.Sprintf("legacy:%d:%d", report.ID, old.ID), IncidentID: old.ID, HostID: report.HostID, HostName: report.HostNameSnapshot, HostIP: report.HostIPSnapshot, RuleName: inspectionMetricName(old.Metric), MonitorObject: inspectionMetricName(old.Metric), Metric: old.Metric, Severity: old.Severity, Status: "unknown", CurrentValue: old.CurrentValue, Threshold: old.ThresholdValue, StartsAt: old.StartsAt, HistorySource: "legacy"})
			}
		}
	}
	h.scopeToReportRules(report)
	h.summarize()
	return h
}

// Use the task's frozen membership for both saved and newly captured history.
// A replaced rule cannot enter a newer report; older reports keep their scope.
func (h *HostInspectionAlertHistory) scopeToReportRules(report *HostInspectionReport) {
	var manifest struct {
		MonitorRules json.RawMessage `json:"monitorRules"`
	}
	if json.Unmarshal([]byte(report.TemplateSnapshotJSON), &manifest) != nil || len(manifest.MonitorRules) == 0 {
		return
	}
	snapshot, err := DecodeHostInspectionTemplateSnapshot(report.TemplateSnapshotJSON)
	if err != nil {
		return
	}
	snapshot = inspectionSnapshotForHost(snapshot, report.HostID)
	selected := make(map[uint]bool, len(snapshot.MonitorRules))
	for _, rule := range snapshot.MonitorRules {
		selected[rule.ID] = true
	}
	items := make([]HostInspectionAlertRecord, 0, len(h.Items))
	for _, row := range h.Items {
		if (row.Source != "" && row.Source != "host") || selected[row.RuleID] {
			items = append(items, row)
		}
	}
	h.Items = items
}

func (h *HostInspectionAlertHistory) summarize() {
	if h.Items == nil {
		h.Items = []HostInspectionAlertRecord{}
	}
	h.Total, h.Firing, h.Recovered, h.Closed, h.Unknown = len(h.Items), 0, 0, 0, 0
	for i := range h.Items {
		row := &h.Items[i]
		if row.Source == "" {
			row.Source = "host"
		}
		if row.Source == "host" && row.SourceName == "" {
			row.SourceName = "主机告警"
		}
		switch row.Status {
		case "firing":
			h.Firing++
		case "resolved":
			h.Recovered++
		case "closed":
			h.Closed++
		default:
			h.Unknown++
		}
		end := h.UpdatedAt
		if row.RecoveredAt != nil {
			end = *row.RecoveredAt
		}
		if row.ClosedAt != nil {
			end = *row.ClosedAt
		}
		if row.StartsAt != nil && row.Status != "unknown" {
			seconds := int64(end.Sub(*row.StartsAt).Seconds())
			if seconds < 0 {
				seconds = 0
			}
			row.DurationSeconds = &seconds
			periodSeconds := int64(0)
			if span, ok := clipMonitorRange(*row.StartsAt, end, h.PeriodStart, h.PeriodEnd); ok {
				periodSeconds = int64(span.End.Sub(span.Start).Seconds())
			}
			row.PeriodDurationSeconds = &periodSeconds
		}
		row.RecoveredAfterPeriod = row.RecoveredAt != nil && row.RecoveredAt.After(h.PeriodEnd)
		row.ClosedAfterPeriod = row.ClosedAt != nil && row.ClosedAt.After(h.PeriodEnd)
	}
	sort.SliceStable(h.Items, func(i, j int) bool {
		a, b := h.Items[i], h.Items[j]
		if (a.Status == "firing") != (b.Status == "firing") {
			return a.Status == "firing"
		}
		if a.StartsAt == nil {
			return false
		}
		return b.StartsAt == nil || a.StartsAt.After(*b.StartsAt)
	})
}
func inspectionMetricName(metric string) string {
	names := map[string]string{"cpu_usage": "CPU 使用率", "memory_usage": "内存使用率", "memory_available_percent": "可用内存", "disk_usage": "磁盘使用率", "disk_io_await": "磁盘 IO 等待", "disk_io_pressure": "磁盘 IO 压力", "inode_usage": "inode 使用率", "filesystem_readonly": "文件系统只读", "cpu_iowait": "CPU IO 等待", "load_per_core": "每核负载", "network_errors_rate": "网络错误率", "network_drops_rate": "网络丢包率", "agent_offline": "Agent 离线", "agent_report_stale": "Agent 上报延迟", "agent_metrics_stale": "Agent 指标延迟", "prometheus_target_down": "监控目标不可达", "process_missing": "进程存活", "process_cpu_usage": "进程 CPU", "process_memory_usage": "进程内存", "process_restarted": "进程重启", "port_listen": "端口监听", "http_health": "HTTP 健康", "smart_health": "磁盘健康", "disk_temperature": "磁盘温度", "jvm_heap_usage": "JVM 堆使用率", "jvm_thread_count": "JVM 线程数", "jvm_gc_time_rate": "JVM GC 耗时"}
	if name, ok := names[metric]; ok {
		return name
	}
	return metric
}

func addInspectionCoverage(dst *HostInspectionCoverage, src HostInspectionCoverage) {
	dst.Total += src.Total
	dst.Applicable += src.Applicable
	dst.Evaluated += src.Evaluated
	dst.Passed += src.Passed
	dst.Failed += src.Failed
	dst.Skipped += src.Skipped
	dst.NotApplicable += src.NotApplicable
	if dst.Applicable > 0 {
		dst.Percent = float64(dst.Evaluated) * 100 / float64(dst.Applicable)
	}
}
func mergeInspectionAlertHistory(dst *HostInspectionAlertHistory, src HostInspectionAlertHistory) {
	// A batch is fully recorded only after every host's history is available.
	if dst.DataStatus == "" {
		dst.RecordedSince = src.RecordedSince
	} else if dst.RecordedSince == nil || src.RecordedSince == nil {
		dst.RecordedSince = nil
	} else if src.RecordedSince.After(*dst.RecordedSince) {
		dst.RecordedSince = src.RecordedSince
	}
	if dst.PeriodStart.IsZero() || src.PeriodStart.Before(dst.PeriodStart) {
		dst.PeriodStart = src.PeriodStart
	}
	if src.PeriodEnd.After(dst.PeriodEnd) {
		dst.PeriodEnd = src.PeriodEnd
	}
	dst.UpdatedAt = src.UpdatedAt
	if dst.DataStatus == "" {
		dst.DataStatus = src.DataStatus
	}
	if src.DataStatus == "unavailable" || src.DataStatus == "partial" && dst.DataStatus == "complete" {
		dst.DataStatus = src.DataStatus
	}
	keys := map[string]bool{}
	for _, row := range dst.Items {
		keys[firstNonEmptyString(row.Source, "host")+":"+row.EpisodeKey] = true
	}
	for _, row := range src.Items {
		key := firstNonEmptyString(row.Source, "host") + ":" + row.EpisodeKey
		if row.EpisodeKey == "" || !keys[key] {
			dst.Items = append(dst.Items, row)
			keys[key] = true
		}
	}
}

func inspectionReportRiskRank(level string) int {
	switch level {
	case HostInspectionRiskCritical:
		return 4
	case HostInspectionRiskHigh:
		return 3
	case HostInspectionRiskMedium:
		return 2
	case HostInspectionRiskLow:
		return 1
	default:
		return 0
	}
}
