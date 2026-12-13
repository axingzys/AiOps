package asset

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
)

type HostInspectionProcess struct {
	agentprocess.Process
	RawCPUPercent   *float64 `json:"rawCpuPercent,omitempty"`
	CPUCoresUsed    *float64 `json:"cpuCoresUsed,omitempty"`
	ObservationOnly bool     `json:"observationOnly,omitempty"`
	Status          string   `json:"status"`
	Threshold       string   `json:"threshold"`
}

type HostInspectionProcessSnapshot struct {
	Version         int                     `json:"version"`
	CPUPercentBasis string                  `json:"cpuPercentBasis,omitempty"`
	LogicalCPUCount int                     `json:"logicalCpuCount,omitempty"`
	CPUCountSource  string                  `json:"cpuCountSource,omitempty"`
	StartedAt       time.Time               `json:"startedAt,omitempty"`
	CollectedAt     time.Time               `json:"collectedAt"`
	Total           int                     `json:"total"`
	Complete        bool                    `json:"complete"`
	Items           []HostInspectionProcess `json:"items"`
	Error           string                  `json:"error,omitempty"`
	FailedCount     int                     `json:"failedCount,omitempty"`
	Failures        []agentprocess.Failure  `json:"failures,omitempty"`
	ExitedCount     int                     `json:"exitedCount,omitempty"`
}

type inspectionProcessSnapshotRepo interface {
	SaveProcessSnapshot(context.Context, uint, string) error
}

func (uc *HostInspectionUseCase) inspectionProcesses(ctx context.Context, host *Host, inventory *AssetHostInventory, mode string, policy HostInspectionTemplateSnapshot, selfGateway *AgentSiteGateway) *agentprocess.Snapshot {
	enabled := false
	for _, category := range policy.Categories {
		enabled = enabled || category == "process"
	}
	if !enabled {
		return nil
	}
	result := &agentprocess.Snapshot{Version: agentprocess.SnapshotVersion, Items: []agentprocess.Process{}}
	if mode != HostInspectionModeLive && inventory != nil && inventory.ProcessSnapshotJSON != "" {
		var cached agentprocess.Snapshot
		now := time.Now()
		if json.Unmarshal([]byte(inventory.ProcessSnapshotJSON), &cached) == nil && cached.Version == agentprocess.SnapshotVersion && cached.Complete && cached.Valid(now) && inspectionCurrentFresh(&cached.CollectedAt, now, inspectionCurrentMaxAge(policy.Thresholds)) {
			freezeInspectionProcessCPUCount(&cached, host, policy.Thresholds, now)
			return &cached
		}
	}
	// Quick runs reuse a fresh scan; a missing or expired cache is refreshed on
	// demand so scheduled and batch reports also receive a full process list.
	if uc.hostUseCase == nil || (selfGateway == nil && uc.hostUseCase.effectiveManagementMode(host) != ManagementModeAgent) {
		result.Error = "全量进程采集需要可访问的 Agent"
		return result
	}
	captured, err := uc.hostUseCase.CollectProcessSnapshot(ctx, host)
	if err != nil {
		result.Error = humanizeInspectionError(sanitizeInspectionText(err.Error()))
		return result
	}
	freezeInspectionProcessCPUCount(&captured, host, policy.Thresholds, time.Now())
	if repo, ok := uc.inventoryRepo.(inspectionProcessSnapshotRepo); ok && captured.Complete && captured.Valid(time.Now()) {
		// The report retains this scan even if updating the latest cache fails.
		if err := repo.SaveProcessSnapshot(ctx, host.ID, encodeInspectionJSON(captured)); err != nil {
			log.Printf("保存主机 %d 全量进程缓存失败", host.ID)
		}
	}
	return &captured
}

// New Agents record capacity with the scan. Older Agents can use the current
// host sample; freeze its provenance before caching or evaluating the report.
func freezeInspectionProcessCPUCount(scan *agentprocess.Snapshot, host *Host, thresholds HostInspectionThresholds, now time.Time) {
	if scan.LogicalCPUCount > 0 {
		if scan.CPUCountSource == "" {
			scan.CPUCountSource = "agent"
		}
		return
	}
	if host.CPUCores > 0 && host.CollectStatus == CollectStatusOnline && inspectionCurrentFresh(host.LastCollectAt, now, inspectionCurrentMaxAge(thresholds)) {
		scan.LogicalCPUCount, scan.CPUCountSource = host.CPUCores, "hostSnapshot"
	}
}

func inspectionProcessCPUValue(raw *float64, logicalCPUCount int) (*float64, *float64) {
	if raw == nil {
		return nil, nil
	}
	cores := *raw / 100
	if logicalCPUCount <= 0 {
		return nil, &cores
	}
	percent := math.Min(100, *raw/float64(logicalCPUCount))
	return &percent, &cores
}

func evaluateInspectionProcesses(policy HostInspectionTemplateSnapshot, hostID uint, scan *agentprocess.Snapshot, now time.Time) ([]HostInspectionCheckResult, []*HostInspectionFinding, *HostInspectionProcessSnapshot) {
	if scan == nil {
		return nil, nil, nil
	}
	result := &HostInspectionProcessSnapshot{Version: scan.Version, StartedAt: scan.StartedAt, CollectedAt: scan.CollectedAt, Total: scan.Total, Complete: scan.Complete, Error: scan.Error, Items: []HostInspectionProcess{}, Failures: append([]agentprocess.Failure(nil), scan.Failures...), ExitedCount: scan.ExitedCount}
	result.CPUPercentBasis, result.LogicalCPUCount, result.CPUCountSource = "host", scan.LogicalCPUCount, scan.CPUCountSource
	e := &inspectionRuleEvaluation{hostID: hostID, now: now, thresholds: policy.Thresholds}
	fresh := !scan.CollectedAt.IsZero() && inspectionCurrentFresh(&scan.CollectedAt, now, inspectionCurrentMaxAge(policy.Thresholds))
	for _, item := range scan.Items {
		if !fresh {
			break
		}
		if !item.Measured() {
			result.Failures = append(result.Failures, agentprocess.Failure{PID: item.PID, Name: item.Name, Reason: "进程采样不完整"})
			continue
		}
		rawCPU := item.CPUPercent
		cpuPercent, coresUsed := inspectionProcessCPUValue(rawCPU, scan.LogicalCPUCount)
		item.CPUPercent = cpuPercent
		_, memoryManaged := inspectionProcessOverrides(policy, item.Name, item.Command)
		status, severity := HostInspectionCheckPassed, ""
		reason := "进程 CPU 仅展示本次整机占比，按内存快照判定"
		if cpuPercent == nil {
			status = HostInspectionCheckSkipped
			reason = "缺少主机逻辑核数，无法换算整机 CPU 占比"
		}
		if !memoryManaged && *item.MemoryPercent >= policy.Thresholds.ProcessMemoryWarning {
			status, severity = HostInspectionCheckFailed, HostInspectionSeverityWarning
			reason = "本次进程内存采样达到模板阈值"
		}
		if memoryManaged && cpuPercent != nil {
			status = HostInspectionCheckNotApplicable
			reason = "保留本次进程资源采样，检查结论由主机告警规则判定"
		}
		threshold := fmt.Sprintf("内存 < %.2f%%", policy.Thresholds.ProcessMemoryWarning)
		if memoryManaged {
			threshold = "按主机告警规则"
		}
		observationOnly := status == HostInspectionCheckNotApplicable
		result.Items = append(result.Items, HostInspectionProcess{Process: item, RawCPUPercent: rawCPU, CPUCoresUsed: coresUsed, ObservationOnly: observationOnly, Status: status, Threshold: threshold})
		e.add(HostInspectionCheckResult{Category: "process", CheckKey: "process_resource_usage", ResourceKey: fmt.Sprintf("process:%s:%d", item.Name, item.PID), Title: "进程资源使用 " + item.Name, MonitorObject: fmt.Sprintf("%s (PID %d)", item.Name, item.PID), Source: "processSnapshot", CollectedAt: &scan.CollectedAt, Status: status, Severity: severity, ObservationOnly: observationOnly, Trustworthy: status != HostInspectionCheckSkipped, CurrentValue: "CPU（整机） " + inspectionProcessPercent(item.CPUPercent) + " / 内存 " + inspectionProcessPercent(item.MemoryPercent), Threshold: threshold, Reason: reason, Evidence: map[string]any{"pid": item.PID, "name": item.Name, "cpuPercent": item.CPUPercent, "rawCpuPercent": rawCPU, "cpuCoresUsed": coresUsed, "logicalCpuCount": scan.LogicalCPUCount, "cpuPercentBasis": "host", "cpuCountSource": scan.CPUCountSource, "memoryPercent": item.MemoryPercent}}, "持续进程 CPU 异常使用主机告警规则判定，核对进程内存及采集状态")
	}
	result.FailedCount = len(result.Failures)
	result.Total = max(scan.Total, len(result.Items)+result.FailedCount)
	result.Complete = scan.Complete && fresh && result.FailedCount == 0 && result.Total == len(result.Items) && len(result.Items) > 0
	if !result.Complete {
		result.Error = firstNonEmptyString(scan.Error, "进程快照不完整或已过期，请重新采集")
		if result.FailedCount > 0 && scan.Error == "" {
			result.Error = fmt.Sprintf("%d 个进程补采后仍读取失败", result.FailedCount)
		}
		e.add(HostInspectionCheckResult{Category: "process", CheckKey: "process_collection", ResourceKey: "process:all", Title: "全量进程采集", MonitorObject: "全部进程", Source: "processSnapshot", CollectedAt: &scan.CollectedAt, Status: HostInspectionCheckSkipped, Reason: result.Error, CurrentValue: fmt.Sprintf("进程采集失败，已读取 %d / %d 个进程", len(result.Items), result.Total), Threshold: "完整采集全部进程", Evidence: map[string]any{"failedCount": result.FailedCount, "failures": result.Failures}}, "重新采集全量进程")
	}
	rank := map[string]int{HostInspectionCheckFailed: 0, HostInspectionCheckSkipped: 1, HostInspectionCheckPassed: 2, HostInspectionCheckNotApplicable: 3}
	sort.SliceStable(result.Items, func(i, j int) bool {
		a, b := result.Items[i], result.Items[j]
		if rank[a.Status] != rank[b.Status] {
			return rank[a.Status] < rank[b.Status]
		}
		if (a.CPUPercent == nil) != (b.CPUPercent == nil) {
			return a.CPUPercent != nil
		}
		if a.CPUPercent != nil && b.CPUPercent != nil && *a.CPUPercent != *b.CPUPercent {
			return *a.CPUPercent > *b.CPUPercent
		}
		return a.PID < b.PID
	})
	return e.checks, e.findings, result
}

func inspectionProcessPercent(value *float64) string {
	if value == nil {
		return "—"
	}
	return fmt.Sprintf("%.2f%%", *value)
}

func decodeInspectionProcessSnapshot(raw string, checks []HostInspectionCheckResult) *HostInspectionProcessSnapshot {
	var result HostInspectionProcessSnapshot
	if raw == "" || json.Unmarshal([]byte(raw), &result) != nil || (result.Version != 1 && result.Version != agentprocess.SnapshotVersion) {
		return nil
	}
	// Initial full snapshots stored the standard in their frozen checks only.
	thresholds := make(map[int]string)
	for _, check := range checks {
		if check.CheckKey != "process_resource_usage" {
			continue
		}
		var pid int
		switch value := check.Evidence["pid"].(type) {
		case float64:
			pid = int(value)
		case int:
			pid = value
		}
		if pid > 0 {
			thresholds[pid] = check.Threshold
		}
	}
	for i := range result.Items {
		if result.Items[i].Threshold == "" {
			result.Items[i].Threshold = thresholds[result.Items[i].PID]
			if result.Items[i].Status == HostInspectionCheckNotApplicable {
				result.Items[i].Threshold = "主机告警规则"
			}
		}
	}
	return &result
}

func humanizeInspectionError(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "record not found") {
		if strings.Contains(lower, "agent") {
			return "Agent 尚未完成注册，暂无法采集进程库存"
		}
		return strings.ReplaceAll(trimmed, "record not found", "未找到对应记录")
	}
	return trimmed
}
