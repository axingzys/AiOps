package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	biz "github.com/ydcloud-dy/opshub/internal/biz/aiops"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/conf"
	"github.com/ydcloud-dy/opshub/pkg/collector"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const sceneSnapshotMaxBytes = 32 << 10

type AIOpsMonitorProvider struct {
	db      *gorm.DB
	promCfg conf.PrometheusConfig
	client  *http.Client
	loki    *ApplicationLogLoki
}

func NewAIOpsMonitorProvider(db *gorm.DB) *AIOpsMonitorProvider {
	var promCfg conf.PrometheusConfig
	if cfg := conf.Get(); cfg != nil {
		promCfg = cfg.Monitoring.Prometheus
	}
	timeout := time.Duration(promCfg.GetQueryTimeoutSeconds()) * time.Second
	if timeout < 3*time.Second || timeout > 8*time.Second {
		timeout = 4 * time.Second
	}
	return &AIOpsMonitorProvider{
		db:      db,
		promCfg: promCfg,
		client:  &http.Client{Timeout: timeout},
		loki:    NewApplicationLogLoki(),
	}
}

func (p *AIOpsMonitorProvider) QueryHostPromSummary(ctx context.Context, hostID uint, _ string, start, end time.Time) biz.HostPromMetricsSummary {
	var sum biz.HostPromMetricsSummary
	baseURL := strings.TrimRight(strings.TrimSpace(p.promCfg.GetBaseURL()), "/")
	if !p.promCfg.Enabled || baseURL == "" || hostID == 0 {
		return sum
	}
	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	hid := strconv.FormatUint(uint64(hostID), 10)
	diskFilter := fmt.Sprintf(`host_id=%q,device!~"^(loop|ram|fd|sr|dm-|overlay|tmpfs|shm).*"`, hid)
	nicFilter := fmt.Sprintf(`host_id=%q,interface!~"^(lo|docker0|veth|br-|cali|flannel|cni).*"`, hid)
	winMin := int(math.Max(5, math.Ceil(end.Sub(start).Minutes())))
	winStr := fmt.Sprintf("%dm", winMin)

	queryScalar := func(expr string) *float64 {
		u, err := url.Parse(baseURL + "/api/v1/query")
		if err != nil {
			return nil
		}
		vals := url.Values{"query": {expr}, "time": {strconv.FormatInt(end.Unix(), 10)}}
		u.RawQuery = vals.Encode()
		req, err := http.NewRequestWithContext(qCtx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil
		}
		resp, err := p.client.Do(req)
		if err != nil {
			return nil
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil
		}
		var body struct {
			Status string `json:"status"`
			Data   struct {
				Result []struct {
					Value [2]any `json:"value"`
				} `json:"result"`
			} `json:"data"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&body) != nil || body.Status != "success" || len(body.Data.Result) == 0 {
			return nil
		}
		strVal, _ := body.Data.Result[0].Value[1].(string)
		f, err := strconv.ParseFloat(strVal, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil
		}
		return &f
	}

	sum.CPUPercent = queryScalar(fmt.Sprintf(`max(opshub_agent_cpu_usage_percent{host_id=%q})`, hid))
	sum.CPUPeakPercent = queryScalar(fmt.Sprintf(`max(max_over_time(opshub_agent_cpu_usage_percent{host_id=%q}[%s]))`, hid, winStr))
	sum.MemPercent = queryScalar(fmt.Sprintf(`max(opshub_agent_memory_usage_percent{host_id=%q})`, hid))
	sum.MemPeakPercent = queryScalar(fmt.Sprintf(`max(max_over_time(opshub_agent_memory_usage_percent{host_id=%q}[%s]))`, hid, winStr))
	sum.Load1 = queryScalar(fmt.Sprintf(`max(opshub_agent_load1{host_id=%q})`, hid))
	sum.DiskIOBusyPeak = queryScalar(fmt.Sprintf(`max(clamp_max(rate(opshub_agent_disk_io_time_seconds_total{%s}[5m]) * 100, 100))`, diskFilter))
	sum.DiskIOAwaitPeak = queryScalar(fmt.Sprintf(`max(((rate(opshub_agent_disk_read_time_seconds_total{%s}[5m]) + rate(opshub_agent_disk_write_time_seconds_total{%s}[5m])) / clamp_min(rate(opshub_agent_disk_reads_completed_total{%s}[5m]) + rate(opshub_agent_disk_writes_completed_total{%s}[5m]), 0.1)) * 1000)`, diskFilter, diskFilter, diskFilter, diskFilter))
	sum.NetDropRatePeak = queryScalar(fmt.Sprintf(`sum(rate(opshub_agent_network_receive_drop_total{%s}[5m]) + rate(opshub_agent_network_transmit_drop_total{%s}[5m]))`, nicFilter, nicFilter))
	sum.NetErrRatePeak = queryScalar(fmt.Sprintf(`sum(rate(opshub_agent_network_receive_errs_total{%s}[5m]) + rate(opshub_agent_network_transmit_errs_total{%s}[5m]))`, nicFilter, nicFilter))
	sum.UpStatus = queryScalar(fmt.Sprintf(`max(up{host_id=%q})`, hid))

	sum.Available = sum.CPUPercent != nil || sum.MemPercent != nil || sum.DiskIOBusyPeak != nil || sum.UpStatus != nil
	if sum.CPUPeakPercent != nil && *sum.CPUPeakPercent >= 85 {
		sum.AnomalyNotes = append(sum.AnomalyNotes, fmt.Sprintf("窗口期内 CPU 峰值达 %.1f%%", *sum.CPUPeakPercent))
	}
	if sum.MemPeakPercent != nil && *sum.MemPeakPercent >= 88 {
		sum.AnomalyNotes = append(sum.AnomalyNotes, fmt.Sprintf("窗口期内内存峰值达 %.1f%%", *sum.MemPeakPercent))
	}
	if sum.DiskIOBusyPeak != nil && *sum.DiskIOBusyPeak >= 75 {
		sum.AnomalyNotes = append(sum.AnomalyNotes, fmt.Sprintf("磁盘 IO busy 偏高 (%.1f%%)", *sum.DiskIOBusyPeak))
	}
	if sum.DiskIOAwaitPeak != nil && *sum.DiskIOAwaitPeak >= 35 {
		sum.AnomalyNotes = append(sum.AnomalyNotes, fmt.Sprintf("磁盘 IO await 延迟偏高 (%.1f ms)", *sum.DiskIOAwaitPeak))
	}
	if sum.NetDropRatePeak != nil && *sum.NetDropRatePeak > 1 {
		sum.AnomalyNotes = append(sum.AnomalyNotes, fmt.Sprintf("检测到网卡丢包 (%.2f pkt/s)", *sum.NetDropRatePeak))
	}
	return sum
}

func (p *AIOpsMonitorProvider) QueryHostAppLogErrors(ctx context.Context, hostID uint, start, end time.Time, limit int) (int, []string) {
	if p.db == nil || hostID == 0 {
		return 0, nil
	}
	if limit <= 0 || limit > 25 {
		limit = 12
	}
	var sources []model.ApplicationLogSource
	if err := p.db.WithContext(ctx).
		Omit("token_hash").
		Where("host_id = ? AND enabled = ? AND deleted_at IS NULL", hostID, true).
		Limit(10).
		Find(&sources).Error; err != nil || len(sources) == 0 {
		return 0, nil
	}

	var linesOut []string
	lCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	rule := model.ApplicationLogRule{
		Regex:   true,
		Pattern: "(?i)(error|exception|fatal|panic|timed out|timeout|refused|oom|outofmemory)",
	}
	for _, src := range sources {
		if p.loki == nil {
			break
		}
		lines, _, err := p.loki.Lines(lCtx, src.ID, rule, start, end, 6)
		if err != nil {
			continue
		}
		for _, ln := range lines {
			ts := ln.Timestamp
			if t, tErr := time.Parse(time.RFC3339Nano, ln.Timestamp); tErr == nil {
				ts = t.Local().Format("15:04:05")
			}
			appLabel := src.Application
			if appLabel == "" {
				appLabel = src.Name
			}
			linesOut = append(linesOut, fmt.Sprintf("[%s] (%s) %s", ts, appLabel, biz.SafeTruncateUTF8(biz.RedactText(ln.Message), 280)))
			if len(linesOut) >= limit {
				return len(sources), linesOut
			}
		}
	}
	return len(sources), linesOut
}

// FreezeHostAlertSceneSnapshotAsync captures a bounded <=32KB first-scene snapshot in the
// background on initial firing or warning->critical escalation without delaying notifications.
func FreezeHostAlertSceneSnapshotAsync(
	db *gorm.DB,
	host *assetbiz.Host,
	rule *model.HostAlertRule,
	incident *model.AlertIncident,
	prevSeverity string,
	isInitialTrigger bool,
	triggerAt time.Time,
) {
	if db == nil || host == nil || incident == nil || incident.Status != model.AlertIncidentStatusFiring {
		return
	}
	stage := ""
	if isInitialTrigger {
		stage = "initial"
	} else if prevSeverity == "warning" && incident.Severity == "critical" {
		stage = "peak_critical"
	}
	if stage == "" {
		return
	}

	hostCopy := *host
	incCopy := *incident
	var ruleName string
	if rule != nil {
		ruleName = rule.Name
	}
	occKey := fmt.Sprintf("host_alert:%d:%d", incCopy.ID, triggerAt.Unix())
	if incCopy.StartsAt != nil && !incCopy.StartsAt.IsZero() {
		occKey = fmt.Sprintf("host_alert:%d:%d", incCopy.ID, incCopy.StartsAt.Unix())
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cfg := biz.LoadConfig(ctx, db)
		if !cfg.EnableSceneSnapshot {
			return
		}

		val := 0.0
		if incCopy.CurrentValue != nil {
			val = *incCopy.CurrentValue
		}
		th := 0.0
		if incCopy.ThresholdValue != nil {
			th = *incCopy.ThresholdValue
		}

		payload := biz.SceneSnapshotPayload{
			RuleName:    ruleName,
			MetricKey:   incCopy.Metric,
			MetricLabel: humanizeMetricKey(incCopy.Metric),
			Dimension:   incCopy.DimensionValue,
			Value:       val,
			ValueText:   formatAlertMetricValue(incCopy.Metric, val),
			Threshold:   th,
			Severity:    incCopy.Severity,
			Summary:     biz.SafeTruncateUTF8(biz.RedactText(incCopy.Summary), 320),
			Measurements: map[string]string{
				"主机 CPU": fmt.Sprintf("%.1f%%", hostCopy.CPUUsage),
				"主机内存": fmt.Sprintf("%.1f%%", hostCopy.MemoryUsage),
				"主机磁盘": fmt.Sprintf("%.1f%%", hostCopy.DiskUsage),
			},
		}

		var sampledAt *time.Time
		var lagSec *int
		var inv assetbiz.AssetHostInventory
		if err := db.WithContext(ctx).Where("host_id = ?", hostCopy.ID).Limit(1).Find(&inv).Error; err == nil && inv.ID != 0 {
			if inv.CollectedAt != nil && !inv.CollectedAt.IsZero() {
				t := *inv.CollectedAt
				sampledAt = &t
				diff := int(t.Sub(triggerAt).Seconds())
				lagSec = &diff
			}
			var procs []assetbiz.AgentProcessInfo
			_ = json.Unmarshal([]byte(inv.TopProcessesJSON), &procs)
			if strings.Contains(incCopy.Metric, "memory") {
				sort.SliceStable(procs, func(i, j int) bool { return procs[i].MemoryPercent > procs[j].MemoryPercent })
			} else if strings.Contains(incCopy.Metric, "io") || strings.Contains(incCopy.Metric, "disk_io") {
				procs = assetbiz.DeriveTopIOProcesses(procs, 8)
			} else {
				sort.SliceStable(procs, func(i, j int) bool { return procs[i].CPUPercent > procs[j].CPUPercent })
			}
			for i := 0; i < len(procs) && i < 8; i++ {
				pr := procs[i]
				payload.TopProcesses = append(payload.TopProcesses, biz.SnapshotProcessItem{
					PID:           pr.PID,
					Name:          biz.SafeTruncateUTF8(pr.Name, 80),
					CPUPercent:    pr.CPUPercent,
					MemoryPercent: pr.MemoryPercent,
					ReadBytes:     uint64(pr.ReadBytesRate),
					WriteBytes:    uint64(pr.WriteBytesRate),
					Command:       biz.SafeTruncateUTF8(biz.RedactText(pr.Command), 180),
				})
			}

			var ports []assetbiz.AgentPortInfo
			_ = json.Unmarshal([]byte(inv.ListeningPortsJSON), &ports)
			for i := 0; i < len(ports) && i < 16; i++ {
				pt := ports[i]
				payload.Ports = append(payload.Ports, biz.SnapshotPortItem{
					Protocol:    pt.Protocol,
					Address:     pt.ListenAddr,
					Port:        pt.Port,
					ProcessName: biz.SafeTruncateUTF8(pt.ProcessName, 64),
					PID:         pt.PID,
				})
			}

			var disks []collector.DiskInfo
			_ = json.Unmarshal([]byte(inv.DisksJSON), &disks)
			for i := 0; i < len(disks) && i < 8; i++ {
				dk := disks[i]
				payload.Disks = append(payload.Disks, biz.SnapshotDiskItem{
					MountPoint:  dk.MountPoint,
					UsedPercent: dk.Usage,
					TotalBytes:  dk.Total,
					FreeBytes:   dk.Free,
				})
			}
		}

		// Attach up to 8 error log lines from Loki around triggerAt
		prov := NewAIOpsMonitorProvider(db)
		_, logLines := prov.QueryHostAppLogErrors(ctx, hostCopy.ID, triggerAt.Add(-10*time.Minute), triggerAt.Add(1*time.Minute), 8)
		for _, ln := range logLines {
			payload.RecentLogs = append(payload.RecentLogs, biz.SnapshotLogItem{
				Timestamp: triggerAt.Local().Format("15:04:05"),
				Level:     "ERROR",
				Message:   ln,
			})
		}

		encoded, encErr := encodeBoundedSnapshot(payload)
		if encErr != nil {
			return
		}

		row := biz.SceneSnapshot{
			SourceType:    "host_alert",
			OccurrenceKey: occKey,
			CaptureStage:  stage,
			HostID:        hostCopy.ID,
			SiteGatewayID: hostCopy.AgentSiteGatewayID,
			MetricKey:     incCopy.Metric,
			Severity:      incCopy.Severity,
			TriggerAt:     triggerAt,
			SampledAt:     sampledAt,
			LagSeconds:    lagSec,
			PayloadJSON:   encoded,
			CreatedAt:     time.Now(),
		}
		_ = db.WithContext(ctx).Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "occurrence_key"}, {Name: "capture_stage"}},
			DoNothing: true,
		}).Create(&row).Error
	}()
}

func encodeBoundedSnapshot(p biz.SceneSnapshotPayload) (string, error) {
	for {
		raw, err := json.Marshal(p)
		if err != nil {
			return "", err
		}
		if len(raw) <= sceneSnapshotMaxBytes {
			return string(raw), nil
		}
		p.Truncated = true
		switch {
		case len(p.Ports) > 4:
			p.Ports = p.Ports[:len(p.Ports)/2]
		case len(p.RecentLogs) > 2:
			p.RecentLogs = p.RecentLogs[:len(p.RecentLogs)-1]
		case len(p.TopProcesses) > 2:
			p.TopProcesses = p.TopProcesses[:len(p.TopProcesses)-1]
		case len(p.Disks) > 2:
			p.Disks = p.Disks[:len(p.Disks)/2]
		default:
			return "", fmt.Errorf("snapshot exceeds 32KB ceiling")
		}
	}
}

func humanizeMetricKey(m string) string {
	switch m {
	case "cpu_usage":
		return "CPU 使用率"
	case "memory_usage":
		return "内存使用率"
	case "memory_available":
		return "可用内存"
	case "disk_usage":
		return "磁盘空间使用率"
	case "disk_io_pressure":
		return "磁盘 IO 综合压力"
	case "disk_io_await":
		return "磁盘 IO 响应延迟(await)"
	case "cpu_iowait":
		return "CPU IO 等待(iowait)"
	case "load1", "load5", "load15":
		return "系统平均负载(" + m + ")"
	case "agent_offline", "host_offline":
		return "Agent / 主机连通状态"
	default:
		return m
	}
}

func formatAlertMetricValue(metric string, v float64) string {
	if strings.Contains(metric, "usage") || strings.Contains(metric, "percent") || strings.Contains(metric, "iowait") || strings.Contains(metric, "pressure") {
		return fmt.Sprintf("%.1f%%", v)
	}
	if strings.Contains(metric, "await") {
		return fmt.Sprintf("%.1f ms", v)
	}
	return fmt.Sprintf("%.2f", v)
}

// ============================================================================
// Non-Intrusive Online Topology Incident Clustering & Recovery Verification
// ============================================================================

type TopologyClusterMember struct {
	Source         string `json:"source"` // host_alert | app_log | availability | agent_offline
	RecordID       uint   `json:"recordId"`
	HostID         uint   `json:"hostId,omitempty"`
	HostName       string `json:"hostName,omitempty"`
	HostIP         string `json:"hostIp,omitempty"`
	Title          string `json:"title"`
	Severity       string `json:"severity"`
	RelationType   string `json:"relationType"` // strong_causal | concurrent_independent
	StartedAt      string `json:"startedAt"`
	OccurrenceKey  string `json:"occurrenceKey,omitempty"`
}

type TopologyIncidentCluster struct {
	ClusterKey        string                  `json:"clusterKey"`
	PatternType       string                  `json:"patternType"` // site_gateway_outage | hypervisor_cascade | host_multi_signal
	PatternLabel      string                  `json:"patternLabel"`
	Severity          string                  `json:"severity"`
	Title             string                  `json:"title"`
	Summary           string                  `json:"summary"`
	StartedAt         string                  `json:"startedAt"`
	StrongCount       int                     `json:"strongCount"`
	IndependentCount  int                     `json:"independentCount"`
	DiagnosisTarget   biz.DiagnosisTarget     `json:"diagnosisTarget"`
	Members           []TopologyClusterMember `json:"members"`
}

type RecoveryResidualItem struct {
	HostID   uint   `json:"hostId"`
	HostName string `json:"hostName"`
	HostIP   string `json:"hostIp"`
	Reason   string `json:"reason"`
}

type RecoveryCompletenessCard struct {
	SiteGatewayID   uint                   `json:"siteGatewayId"`
	SiteGatewayName string                 `json:"siteGatewayName"`
	TotalHosts      int                    `json:"totalHosts"`
	HealthyHosts    int                    `json:"healthyHosts"`
	ResidualCount   int                    `json:"residualCount"`
	Summary         string                 `json:"summary"`
	DiagnosisTarget biz.DiagnosisTarget    `json:"diagnosisTarget"`
	Residuals       []RecoveryResidualItem `json:"residuals"`
}

type SubHealthRiskItem struct {
	RiskKey         string              `json:"riskKey"`
	Category        string              `json:"category"` // high_resource | telemetry_blind_spot | task_failure
	CategoryLabel   string              `json:"categoryLabel"`
	Severity        string              `json:"severity"` // critical | warning
	Title           string              `json:"title"`
	Detail          string              `json:"detail"`
	MetricBadge     string              `json:"metricBadge"`
	UpdatedAt       string              `json:"updatedAt,omitempty"`
	DiagnosisTarget biz.DiagnosisTarget `json:"diagnosisTarget"`
	ChatPrompt      string              `json:"chatPrompt"`
}

type TopologyClustersResponse struct {
	GeneratedAt       string                     `json:"generatedAt"`
	RawIncidentTotal  int                        `json:"rawIncidentTotal"`
	ClusterCount      int                        `json:"clusterCount"`
	Clusters          []TopologyIncidentCluster  `json:"clusters"`
	RecoveryCheckList []RecoveryCompletenessCard `json:"recoveryCheckList"`
	SubHealthTotal    int                        `json:"subHealthTotal"`
	SubHealthRisks    []SubHealthRiskItem        `json:"subHealthRisks"`
}

func BuildTopologyClusters(ctx context.Context, db *gorm.DB, allowedHosts map[uint]bool, unrestricted bool) TopologyClustersResponse {
	now := time.Now()
	resp := TopologyClustersResponse{
		GeneratedAt:       now.Format(time.RFC3339),
		Clusters:          []TopologyIncidentCluster{},
		RecoveryCheckList: []RecoveryCompletenessCard{},
		SubHealthRisks:    []SubHealthRiskItem{},
	}
	if db == nil {
		return resp
	}

	canSeeHost := func(id uint) bool {
		if unrestricted {
			return true
		}
		if id == 0 {
			return false
		}
		return allowedHosts[id]
	}

	var hosts []assetbiz.Host
	_ = db.WithContext(ctx).
		Select("id, name, ip, primary_private_ip, os_type, status, cpu_usage, memory_usage, disk_usage, management_mode, collect_status, parent_host_id, host_role, agent_id, agent_site_gateway_id, agent_last_report_at, agent_last_heartbeat_at").
		Where("deleted_at IS NULL").
		Find(&hosts).Error

	hostByID := map[uint]assetbiz.Host{}
	hostsBySite := map[uint][]assetbiz.Host{}
	childrenByParent := map[uint][]assetbiz.Host{}
	for _, h := range hosts {
		if !canSeeHost(h.ID) {
			continue
		}
		hostByID[h.ID] = h
		if h.AgentSiteGatewayID > 0 {
			hostsBySite[h.AgentSiteGatewayID] = append(hostsBySite[h.AgentSiteGatewayID], h)
		}
		if h.ParentHostID > 0 {
			childrenByParent[h.ParentHostID] = append(childrenByParent[h.ParentHostID], h)
		}
	}

	var gateways []assetbiz.AgentSiteGateway
	_ = db.WithContext(ctx).Where("enabled = ?", true).Find(&gateways).Error

	var hostAlerts []model.AlertIncident
	_ = applyActiveFiringHostAlertFilter(
		db.WithContext(ctx).Where("status = ?", model.AlertIncidentStatusFiring),
	).Order("id DESC").Limit(300).Find(&hostAlerts).Error

	var logAlerts []model.ApplicationLogIncident
	_ = db.WithContext(ctx).Where("status = ?", "firing").Order("id DESC").Limit(150).Find(&logAlerts).Error

	var availAlerts []model.AvailabilityIncident
	_ = db.WithContext(ctx).Where("status IN ?", []string{"open", "firing", "down"}).Order("id DESC").Limit(150).Find(&availAlerts).Error

	// Index active alerts per host
	membersByHost := map[uint][]TopologyClusterMember{}
	for _, a := range hostAlerts {
		if !canSeeHost(a.HostID) {
			continue
		}
		h := hostByID[a.HostID]
		occ := ""
		stStr := a.UpdatedAt.Local().Format("15:04:05")
		if a.StartsAt != nil {
			occ = fmt.Sprintf("host_alert:%d:%d", a.ID, a.StartsAt.Unix())
			stStr = a.StartsAt.Local().Format("15:04:05")
		}
		rel := "strong_causal"
		if strings.Contains(a.Metric, "disk_usage") || strings.Contains(a.Metric, "cpu_usage") || strings.Contains(a.Metric, "memory_usage") {
			rel = "concurrent_independent"
		}
		membersByHost[a.HostID] = append(membersByHost[a.HostID], TopologyClusterMember{
			Source:        "host_alert",
			RecordID:      a.ID,
			HostID:        a.HostID,
			HostName:      h.Name,
			HostIP:        h.IP,
			Title:         nonEmptyStr(a.Summary, humanizeMetricKey(a.Metric)+" 告警"),
			Severity:      a.Severity,
			RelationType:  rel,
			StartedAt:     stStr,
			OccurrenceKey: occ,
		})
		resp.RawIncidentTotal++
	}
	for _, la := range logAlerts {
		if !canSeeHost(la.HostID) {
			continue
		}
		h := hostByID[la.HostID]
		membersByHost[la.HostID] = append(membersByHost[la.HostID], TopologyClusterMember{
			Source:       "app_log",
			RecordID:     la.ID,
			HostID:       la.HostID,
			HostName:     h.Name,
			HostIP:       h.IP,
			Title:        fmt.Sprintf("应用日志告警: %s (%s)", la.RuleName, la.Application),
			Severity:     nonEmptyStr(la.Severity, "warning"),
			RelationType: "strong_causal",
			StartedAt:    la.StartedAt.Local().Format("15:04:05"),
		})
		resp.RawIncidentTotal++
	}
	for _, av := range availAlerts {
		if av.HostID > 0 && !canSeeHost(av.HostID) {
			continue
		}
		h := hostByID[av.HostID]
		membersByHost[av.HostID] = append(membersByHost[av.HostID], TopologyClusterMember{
			Source:       "availability",
			RecordID:     av.ID,
			HostID:       av.HostID,
			HostName:     h.Name,
			HostIP:       h.IP,
			Title:        fmt.Sprintf("可用性拨测异常: %s (%s)", av.MonitorName, av.Reason),
			Severity:     "critical",
			RelationType: "strong_causal",
			StartedAt:    av.StartedAt.Local().Format("15:04:05"),
		})
		resp.RawIncidentTotal++
	}

	clusteredHosts := map[uint]bool{}

	// 1. Site Gateway Outage & Partial Recovery Completeness Verification
	for _, gw := range gateways {
		boundHosts := hostsBySite[gw.ID]
		if len(boundHosts) == 0 && gw.SelfHostID == nil {
			continue
		}
		gwOnline := gw.Online(now)
		if !gwOnline {
			var members []TopologyClusterMember
			strongCnt, indepCnt := 0, 0
			for _, bh := range boundHosts {
				clusteredHosts[bh.ID] = true
				agentStale := bh.AgentLastHeartbeatAt == nil || now.Sub(*bh.AgentLastHeartbeatAt) > 3*time.Minute
				if agentStale {
					strongCnt++
					members = append(members, TopologyClusterMember{
						Source:       "agent_offline",
						RecordID:     bh.ID,
						HostID:       bh.ID,
						HostName:     bh.Name,
						HostIP:       bh.IP,
						Title:        "站点下辖主机 Agent 上报随网关同步中断",
						Severity:     "warning",
						RelationType: "strong_causal",
						StartedAt:    formatPtrTime(bh.AgentLastHeartbeatAt),
					})
				}
				for _, m := range membersByHost[bh.ID] {
					if m.RelationType == "concurrent_independent" {
						indepCnt++
					} else {
						strongCnt++
					}
					members = append(members, m)
				}
			}
			resp.Clusters = append(resp.Clusters, TopologyIncidentCluster{
				ClusterKey:       fmt.Sprintf("site:%d", gw.ID),
				PatternType:      "site_gateway_outage",
				PatternLabel:     "站点采集链路事件簇",
				Severity:         "critical",
				Title:            fmt.Sprintf("站点网关 [%s] 离线 · 关联 %d 台站点主机", gw.Name, len(boundHosts)),
				Summary:          fmt.Sprintf("网关心跳中断（最后在线 %s），收敛 %d 项强关联采集中断；另有 %d 项独立资源告警已单独保留不掩盖", formatPtrTime(gw.LastSeenAt), strongCnt, indepCnt),
				StartedAt:        formatPtrTime(gw.LastSeenAt),
				StrongCount:      strongCnt,
				IndependentCount: indepCnt,
				DiagnosisTarget: biz.DiagnosisTarget{
					Scenario:      biz.ScenarioSiteTopology,
					SiteGatewayID: gw.ID,
				},
				Members: members,
			})
		} else {
			// Gateway IS online -> check if any Agent-managed host under this site failed to recover!
			var residuals []RecoveryResidualItem
			healthyCnt := 0
			agentManagedTotal := 0
			for _, bh := range boundHosts {
				if bh.ManagementMode != assetbiz.ManagementModeAgent && bh.AgentID == "" {
					continue
				}
				agentManagedTotal++
				stale := bh.AgentLastReportAt == nil || now.Sub(*bh.AgentLastReportAt) > 4*time.Minute
				if stale {
					residuals = append(residuals, RecoveryResidualItem{
						HostID:   bh.ID,
						HostName: bh.Name,
						HostIP:   bh.IP,
						Reason:   fmt.Sprintf("网关心跳正常，但该主机 Agent 上报超时（最后上报 %s）", formatPtrTime(bh.AgentLastReportAt)),
					})
				} else {
					healthyCnt++
				}
			}
			if len(residuals) > 0 {
				resp.RecoveryCheckList = append(resp.RecoveryCheckList, RecoveryCompletenessCard{
					SiteGatewayID:   gw.ID,
					SiteGatewayName: gw.Name,
					TotalHosts:      agentManagedTotal,
					HealthyHosts:    healthyCnt,
					ResidualCount:   len(residuals),
					Summary:         fmt.Sprintf("站点网关 [%s] 在线，下辖 %d/%d 台 Agent 正常，仍有 %d 台主机采集未恢复", gw.Name, healthyCnt, agentManagedTotal, len(residuals)),
					DiagnosisTarget: biz.DiagnosisTarget{
						Scenario:      biz.ScenarioSiteTopology,
						SiteGatewayID: gw.ID,
					},
					Residuals: residuals,
				})
			}
		}
	}

	// 2. Hypervisor (ESXi/PVE/KVM) Parent -> Guest VM Cascade Clustering
	for parentID, vms := range childrenByParent {
		parent, ok := hostByID[parentID]
		if !ok {
			continue
		}
		var cascadeMembers []TopologyClusterMember
		for _, m := range membersByHost[parentID] {
			m.RelationType = "strong_causal"
			cascadeMembers = append(cascadeMembers, m)
		}
		affectedVMs := 0
		for _, vm := range vms {
			if clusteredHosts[vm.ID] {
				continue
			}
			if vmAlerts := membersByHost[vm.ID]; len(vmAlerts) > 0 {
				affectedVMs++
				cascadeMembers = append(cascadeMembers, vmAlerts...)
			}
		}
		if (len(membersByHost[parentID]) > 0 && affectedVMs >= 1) || affectedVMs >= 2 {
			clusteredHosts[parentID] = true
			for _, vm := range vms {
				if len(membersByHost[vm.ID]) > 0 {
					clusteredHosts[vm.ID] = true
				}
			}
			resp.Clusters = append(resp.Clusters, TopologyIncidentCluster{
				ClusterKey:   fmt.Sprintf("hypervisor:%d", parentID),
				PatternType:  "hypervisor_cascade",
				PatternLabel: "虚拟化宿主机关联簇",
				Severity:     "critical",
				Title:        fmt.Sprintf("虚拟化母机 [%s] 及其 %d 台关联虚拟机并发异常", parent.Name, affectedVMs),
				Summary:      fmt.Sprintf("同一物理宿主机 (%s) 拓扑域内共聚合 %d 条并发异常，建议优先核查宿主机硬件与存储 IO", parent.IP, len(cascadeMembers)),
				StartedAt:    cascadeMembers[0].StartedAt,
				StrongCount:  len(cascadeMembers),
				DiagnosisTarget: biz.DiagnosisTarget{
					Scenario: biz.ScenarioHostIncident,
					HostID:   parentID,
				},
				Members: cascadeMembers,
			})
		}
	}

	// 3. Single-Host Multi-Signal or Active Incident Clusters
	for hostID, list := range membersByHost {
		if clusteredHosts[hostID] || len(list) == 0 {
			continue
		}
		h := hostByID[hostID]
		sev := "warning"
		occKey := ""
		for i := range list {
			list[i].RelationType = "strong_causal"
			if list[i].Severity == "critical" {
				sev = "critical"
			}
			if occKey == "" && list[i].OccurrenceKey != "" {
				occKey = list[i].OccurrenceKey
			}
		}
		label := "单机告警事件"
		if len(list) > 1 {
			label = "单机多源并发簇"
		}
		resp.Clusters = append(resp.Clusters, TopologyIncidentCluster{
			ClusterKey:   fmt.Sprintf("host:%d", hostID),
			PatternType:  "host_multi_signal",
			PatternLabel: label,
			Severity:     sev,
			Title:        fmt.Sprintf("%s (%s) · %d 项活跃异常", nonEmptyStr(h.Name, fmt.Sprintf("Host#%d", hostID)), h.IP, len(list)),
			Summary:      list[0].Title,
			StartedAt:    list[0].StartedAt,
			StrongCount:  len(list),
			DiagnosisTarget: biz.DiagnosisTarget{
				Scenario:      biz.ScenarioHostIncident,
				HostID:        hostID,
				OccurrenceKey: occKey,
			},
			Members: list,
		})
	}

	sort.SliceStable(resp.Clusters, func(i, j int) bool {
		if resp.Clusters[i].Severity != resp.Clusters[j].Severity {
			return resp.Clusters[i].Severity == "critical"
		}
		return resp.Clusters[i].StrongCount > resp.Clusters[j].StrongCount
	})
	resp.ClusterCount = len(resp.Clusters)

	// 4. Proactive Sub-Health & Unalerted Blind-Spot Cruise (always valuable even when 0 alerts fire!)
	var subRisks []SubHealthRiskItem
	for _, h := range hosts {
		if !canSeeHost(h.ID) || len(membersByHost[h.ID]) > 0 {
			continue
		}
		hTitle := fmt.Sprintf("%s (%s)", nonEmptyStr(h.Name, h.IP), h.IP)
		isWin := strings.EqualFold(strings.TrimSpace(h.OSType), assetbiz.OSTypeWindows)

		// 4a. High resource saturation without an active alert
		if h.CPUUsage >= 85 || h.MemoryUsage >= 85 || h.DiskUsage >= 82 {
			sev := "warning"
			var badges []string
			if h.CPUUsage >= 85 {
				badges = append(badges, fmt.Sprintf("CPU %.1f%%", h.CPUUsage))
				if h.CPUUsage >= 92 {
					sev = "critical"
				}
			}
			if h.MemoryUsage >= 85 {
				badges = append(badges, fmt.Sprintf("内存 %.1f%%", h.MemoryUsage))
				if h.MemoryUsage >= 90 {
					sev = "critical"
				}
			}
			if h.DiskUsage >= 82 {
				badges = append(badges, fmt.Sprintf("磁盘 %.1f%%", h.DiskUsage))
				if h.DiskUsage >= 90 {
					sev = "critical"
				}
			}
			prompt := fmt.Sprintf("请帮我深潜排查主机 %s 当前高水位（%s）的原因，查看 Top 资源占用进程与目录/负载变化", hTitle, strings.Join(badges, " / "))
			if isWin {
				prompt = fmt.Sprintf("请读取 Windows 主机 %s 的实时监控指标与最新 Agent 进程/磁盘快照，分析 %s 偏高的具体原因", hTitle, strings.Join(badges, " / "))
			}
			subRisks = append(subRisks, SubHealthRiskItem{
				RiskKey:       fmt.Sprintf("sub:res:%d", h.ID),
				Category:      "high_resource",
				CategoryLabel: "高水位未告警盲区",
				Severity:      sev,
				Title:         hTitle,
				Detail:        fmt.Sprintf("当前 CPU %.1f%% · 内存 %.1f%% · 磁盘 %.1f%%（%s，当前无活跃告警覆盖）", h.CPUUsage, h.MemoryUsage, h.DiskUsage, strings.ToUpper(nonEmptyStr(h.OSType, "linux"))),
				MetricBadge:   strings.Join(badges, " · "),
				DiagnosisTarget: biz.DiagnosisTarget{
					Scenario: biz.ScenarioHostIncident,
					HostID:   h.ID,
				},
				ChatPrompt: prompt,
			})
			continue
		}

		// 4b. Telemetry / collection blind spot
		if !clusteredHosts[h.ID] && (h.Status == 0 || strings.EqualFold(h.CollectStatus, "offline") || strings.EqualFold(h.CollectStatus, "unknown")) {
			stLabel := nonEmptyStr(h.CollectStatus, "offline")
			subRisks = append(subRisks, SubHealthRiskItem{
				RiskKey:       fmt.Sprintf("sub:col:%d", h.ID),
				Category:      "telemetry_blind_spot",
				CategoryLabel: "采集盲区待核查",
				Severity:      "warning",
				Title:         hTitle,
				Detail:        fmt.Sprintf("监控采集状态为 %s（接入方式：%s），可能存在 Agent 未运行或凭据未就绪", stLabel, nonEmptyStr(h.ManagementMode, "ssh")),
				MetricBadge:   "采集 " + stLabel,
				DiagnosisTarget: biz.DiagnosisTarget{
					Scenario: biz.ScenarioHostIncident,
					HostID:   h.ID,
				},
				ChatPrompt: fmt.Sprintf("请帮我核查主机 %s 采集状态为 %s 的原因，并检查该主机已有的监控快照与近期变更记录", hTitle, stLabel),
			})
		}
	}

	// 4c. Recent 24h failed tasks (visible to platform/host managers)
	if unrestricted {
		type failedTaskBrief struct {
			ID           uint      `gorm:"column:id"`
			Name         string    `gorm:"column:name"`
			TaskType     string    `gorm:"column:task_type"`
			ErrorMessage string    `gorm:"column:error_msg"`
			CreatedAt    time.Time `gorm:"column:created_at"`
		}
		var failedJobs []failedTaskBrief
		_ = db.WithContext(ctx).Table("job_tasks").
			Select("id, name, task_type, error_msg, created_at").
			Where("status = 'failed' AND created_at >= ? AND deleted_at IS NULL", now.Add(-24*time.Hour)).
			Order("id DESC").Limit(4).Scan(&failedJobs).Error
		for _, fj := range failedJobs {
			subRisks = append(subRisks, SubHealthRiskItem{
				RiskKey:       fmt.Sprintf("sub:task:%d", fj.ID),
				Category:      "task_failure",
				CategoryLabel: "近24h失败作业",
				Severity:      "warning",
				Title:         fmt.Sprintf("任务执行失败 · %s", fj.Name),
				Detail:        biz.SafeTruncateUTF8(nonEmptyStr(fj.ErrorMessage, "作业状态为 failed，点击一键提取目标机 stderr 报错"), 120),
				MetricBadge:   fj.CreatedAt.Local().Format("15:04") + " 失败",
				UpdatedAt:     fj.CreatedAt.Local().Format("01-02 15:04"),
				DiagnosisTarget: biz.DiagnosisTarget{
					Scenario: biz.ScenarioTaskFailure,
					TaskID:   fj.ID,
				},
				ChatPrompt: fmt.Sprintf("请帮我排查近期执行失败的平台作业 [%s]（ID=%d），分析报错原因与目标主机状态", fj.Name, fj.ID),
			})
		}
	}

	catRank := map[string]int{"apm_gray_failure": 0, "high_resource": 1, "task_failure": 2, "telemetry_blind_spot": 3}
	sort.SliceStable(subRisks, func(i, j int) bool {
		if subRisks[i].Severity != subRisks[j].Severity {
			return subRisks[i].Severity == "critical"
		}
		if catRank[subRisks[i].Category] != catRank[subRisks[j].Category] {
			return catRank[subRisks[i].Category] < catRank[subRisks[j].Category]
		}
		return subRisks[i].RiskKey < subRisks[j].RiskKey
	})
	resp.SubHealthTotal = len(subRisks)
	if len(subRisks) > 16 {
		subRisks = subRisks[:16]
	}
	resp.SubHealthRisks = subRisks
	return resp
}

// EnrichTopologyClustersWithAPMGrayFailures prepends K8s APM "process alive, business degraded"
// gray-failure risks discovered via Spanmetrics / Service-Graph for the current actor.
func EnrichTopologyClustersWithAPMGrayFailures(ctx context.Context, resp *TopologyClustersResponse, userID uint, isPlatformAdmin bool) {
	if resp == nil || userID == 0 {
		return
	}
	k8sProv := biz.GetKubernetesProvider()
	if k8sProv == nil {
		return
	}
	grayItems, err := k8sProv.ScanAPMGrayFailures(ctx, userID, isPlatformAdmin)
	if err != nil || len(grayItems) == 0 {
		return
	}
	var added []SubHealthRiskItem
	for _, g := range grayItems {
		prompt := fmt.Sprintf("请调用 APM 拓扑与调用链工具深潜排查集群 #%d 命名空间 %s 中的 [%s]（%s），抽样慢/错 Trace 解包瓶颈 Span 并联动核查下游外部依赖或宿主机状态",
			g.ClusterID, g.Namespace, g.Title, g.MetricLabel)
		added = append(added, SubHealthRiskItem{
			RiskKey:         "sub:" + g.ID,
			Category:        "apm_gray_failure",
			CategoryLabel:   "调用链灰故障劣化",
			Severity:        g.Severity,
			Title:           g.Title,
			Detail:          g.Summary,
			MetricBadge:     g.MetricLabel,
			DiagnosisTarget: g.DiagnosisTarget,
			ChatPrompt:      prompt,
		})
	}
	combined := append(added, resp.SubHealthRisks...)
	sort.SliceStable(combined, func(i, j int) bool {
		if combined[i].Severity != combined[j].Severity {
			return combined[i].Severity == "critical"
		}
		return combined[i].Category == "apm_gray_failure" && combined[j].Category != "apm_gray_failure"
	})
	resp.SubHealthTotal = len(combined)
	if len(combined) > 16 {
		combined = combined[:16]
	}
	resp.SubHealthRisks = combined
}

func formatPtrTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "无记录"
	}
	return t.Local().Format("01-02 15:04:05")
}

func nonEmptyStr(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}
