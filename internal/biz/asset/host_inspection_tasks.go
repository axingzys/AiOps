package asset

import (
	"context"
	"fmt"
	"strings"
)

const (
	HostInspectionTaskResultActive       = "active"
	HostInspectionTaskResultRisk         = "risk"
	HostInspectionTaskResultInsufficient = "insufficient"
	HostInspectionTaskResultFailed       = "failed"
	HostInspectionTaskResultClean        = "clean"
)

// HostInspectionTaskQuery uses the existing visibility rules: standalone reports
// are scoped to accessible hosts, while batches are scoped to their operator.
type HostInspectionTaskQuery struct {
	Page              int
	PageSize          int
	Keyword           string
	Status            string
	Result            string
	TriggerType       string
	Kind              string
	HostID            uint
	OperatorID        uint
	AccessibleHostIDs []uint
}

type HostInspectionTaskSummary struct {
	Total        int64 `json:"total"`
	Active       int64 `json:"active"`
	Risk         int64 `json:"risk"`
	Insufficient int64 `json:"insufficient"`
	Failed       int64 `json:"failed"`
	Clean        int64 `json:"clean"`
}

type HostInspectionTaskVO struct {
	Kind            string `json:"kind"`
	ID              uint   `json:"id"`
	No              string `json:"no"`
	Name            string `json:"name"`
	Status          string `json:"status"`
	TriggerType     string `json:"triggerType"`
	TotalHosts      int    `json:"totalHosts"`
	CompletedHosts  int    `json:"completedHosts"`
	FailedHosts     int    `json:"failedHosts"`
	RiskHosts       int    `json:"riskHosts"`
	UnknownHosts    int    `json:"unknownHosts"`
	HostID          uint   `json:"hostId"`
	HostName        string `json:"hostName"`
	HostIP          string `json:"hostIp"`
	CollectMode     string `json:"collectMode"`
	MetricWindow    string `json:"metricWindow"`
	TemplateID      uint   `json:"templateId"`
	TemplateVersion int    `json:"templateVersion"`
	TemplateName    string `json:"templateName"`
	ScheduleID      uint   `json:"scheduleId"`
	OperatorName    string `json:"operatorName"`
	CreatedAt       string `json:"createdAt"`
	StartedAt       string `json:"startedAt"`
	FinishedAt      string `json:"finishedAt"`
	GeneratedAt     string `json:"generatedAt"`
}

// HostInspectionTaskCounts counts execution outcomes separately from risks.
// RiskHosts and UnknownHosts only include generated, usable reports; they can
// overlap and never imply that pending or failed hosts have been assessed.
type HostInspectionTaskCounts struct {
	CompletedHosts int
	FailedHosts    int
	RiskHosts      int
	UnknownHosts   int
}

func NormalizeHostInspectionTaskQuery(query HostInspectionTaskQuery) (HostInspectionTaskQuery, error) {
	if query.Page < 1 {
		query.Page = 1
	}
	if query.PageSize < 1 {
		query.PageSize = 10
	}
	if query.PageSize > 100 {
		query.PageSize = 100
	}
	query.Keyword = strings.TrimSpace(query.Keyword)
	query.Kind = strings.TrimSpace(query.Kind)
	query.TriggerType = strings.TrimSpace(query.TriggerType)
	query.Status = strings.TrimSpace(query.Status)
	query.Result = strings.TrimSpace(query.Result)
	if query.Kind != "" && query.Kind != "report" && query.Kind != "batch" {
		return query, fmt.Errorf("不支持的巡检任务类型")
	}
	if query.TriggerType != "" && query.TriggerType != HostInspectionTriggerTypeManual && query.TriggerType != HostInspectionTriggerTypeSchedule {
		return query, fmt.Errorf("不支持的巡检触发方式")
	}
	switch query.Status {
	case "", HostInspectionStatusPending, HostInspectionStatusRunning, HostInspectionStatusSuccess, HostInspectionStatusPartialFailed, HostInspectionStatusFailed, HostInspectionStatusTimeout, HostInspectionStatusCanceled:
	default:
		return query, fmt.Errorf("不支持的巡检任务状态")
	}
	switch query.Result {
	case "", HostInspectionTaskResultActive, HostInspectionTaskResultRisk, HostInspectionTaskResultInsufficient, HostInspectionTaskResultFailed, HostInspectionTaskResultClean:
	default:
		return query, fmt.Errorf("不支持的巡检结论筛选")
	}
	return query, nil
}

func (uc *HostInspectionUseCase) ListTasks(ctx context.Context, query HostInspectionTaskQuery) ([]*HostInspectionTaskVO, int64, error) {
	query, err := NormalizeHostInspectionTaskQuery(query)
	if err != nil {
		return nil, 0, err
	}
	return uc.repo.ListTasks(ctx, query)
}

func (uc *HostInspectionUseCase) SummarizeTasks(ctx context.Context, query HostInspectionTaskQuery) (HostInspectionTaskSummary, error) {
	query, err := NormalizeHostInspectionTaskQuery(query)
	if err != nil {
		return HostInspectionTaskSummary{}, err
	}
	query.Result = ""
	return uc.repo.SummarizeTasks(ctx, query)
}

func HostInspectionReportTask(report *HostInspectionReport) *HostInspectionTaskVO {
	task := &HostInspectionTaskVO{
		Kind: "report", ID: report.ID, No: report.ReportNo,
		Name:   firstNonEmptyString(report.HostNameSnapshot, report.ReportNo),
		Status: report.Status, TriggerType: firstNonEmptyString(report.TriggerType, HostInspectionTriggerTypeManual),
		TotalHosts: 1, HostID: report.HostID, HostName: report.HostNameSnapshot, HostIP: report.HostIPSnapshot,
		CollectMode: report.CollectMode, MetricWindow: report.MetricWindow,
		TemplateID: report.TemplateID, TemplateVersion: report.TemplateVersion, TemplateName: report.TemplateNameSnapshot,
		ScheduleID: report.ScheduleID, OperatorName: report.OperatorName,
		CreatedAt: formatInspectionTime(report.CreatedAt), StartedAt: formatTimePtr(report.StartedAt),
		FinishedAt: formatTimePtr(report.FinishedAt), GeneratedAt: formatTimePtr(report.GeneratedAt),
	}
	switch report.Status {
	case HostInspectionStatusSuccess, HostInspectionStatusPartialFailed:
		task.CompletedHosts = 1
		if report.GeneratedAt != nil {
			if report.CriticalCount+report.HighCount+report.WarningCount > 0 {
				task.RiskHosts = 1
			}
			freshness, _ := decodeInspectionJSON(report.DataFreshnessJSON).(map[string]any)
			confidence, _ := freshness["confidenceLevel"].(string)
			if report.Status != HostInspectionStatusSuccess || report.DataSourceStatus != "ok" || confidence != "high" {
				task.UnknownHosts = 1
			}
		}
	case HostInspectionStatusFailed, HostInspectionStatusTimeout, HostInspectionStatusCanceled:
		task.CompletedHosts = 1
		task.FailedHosts = 1
	}
	return task
}

func HostInspectionBatchTask(batch *HostInspectionBatch, counts HostInspectionTaskCounts) *HostInspectionTaskVO {
	return &HostInspectionTaskVO{
		Kind: "batch", ID: batch.ID, No: batch.BatchNo, Name: firstNonEmptyString(batch.BatchName, batch.BatchNo),
		Status: batch.Status, TriggerType: firstNonEmptyString(batch.TriggerType, HostInspectionTriggerTypeManual),
		TotalHosts: batch.TotalHosts, CompletedHosts: counts.CompletedHosts, FailedHosts: counts.FailedHosts,
		RiskHosts: counts.RiskHosts, UnknownHosts: counts.UnknownHosts,
		CollectMode: batch.CollectMode, MetricWindow: batch.MetricWindow,
		TemplateID: batch.TemplateID, TemplateVersion: batch.TemplateVersion, TemplateName: batch.TemplateNameSnapshot,
		ScheduleID: batch.ScheduleID, OperatorName: batch.OperatorName,
		CreatedAt: formatInspectionTime(batch.CreatedAt), StartedAt: formatTimePtr(batch.StartedAt), FinishedAt: formatTimePtr(batch.FinishedAt),
	}
}
