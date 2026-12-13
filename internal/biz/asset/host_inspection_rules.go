package asset

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	HostInspectionCheckPassed        = "passed"
	HostInspectionCheckFailed        = "failed"
	HostInspectionCheckSkipped       = "skipped"
	HostInspectionCheckNotApplicable = "not_applicable"
)

type inspectionRuleEvaluation struct {
	checks     []HostInspectionCheckResult
	findings   []*HostInspectionFinding
	hostID     uint
	now        time.Time
	thresholds HostInspectionThresholds
}

func (e *inspectionRuleEvaluation) add(c HostInspectionCheckResult, suggestion string) {
	completeInspectionCheck(&c, e.thresholds)
	if c.Evidence == nil {
		c.Evidence = map[string]any{}
	}
	if c.Status == "" {
		c.Status = HostInspectionCheckSkipped
	}
	if c.Status == HostInspectionCheckFailed && c.Severity == "" {
		c.Severity = HostInspectionSeverityWarning
	}
	c.Evidence["source"] = c.Source
	c.Evidence["reason"] = c.Reason
	c.Evidence["resourceKey"] = c.ResourceKey
	if c.MonitorRuleID > 0 {
		c.Evidence["monitorRuleId"] = c.MonitorRuleID
		c.Evidence["monitorObject"] = c.MonitorObject
	}
	if c.CollectedAt != nil {
		c.Evidence["collectedAt"] = c.CollectedAt.Format(time.RFC3339)
	}
	e.checks = append(e.checks, c)
	if c.Status != HostInspectionCheckFailed {
		return
	}
	severity := c.Severity
	if severity == "" {
		severity = HostInspectionSeverityWarning
	}
	finding := newFinding(e.hostID, c.Category, c.CheckKey, c.Title, severity, HostInspectionFindingStatusFailed, 0, c.CurrentValue, c.Threshold, c.Evidence, suggestion, len(e.findings)+1)
	finding.ResourceKey = c.ResourceKey
	e.findings = append(e.findings, finding)
}
func inspectionFresh(at *time.Time, now time.Time, maxAge time.Duration) bool {
	return at != nil && !at.After(now.Add(5*time.Minute)) && now.Sub(*at) <= maxAge
}
func inspectionSeverityForValue(value, warning, high float64) string {
	if value >= high {
		return HostInspectionSeverityHigh
	}
	if value >= warning {
		return HostInspectionSeverityWarning
	}
	return ""
}
func inspectionHighestSeverity(a, b string) string {
	if findingSeverityWeight(a) > findingSeverityWeight(b) {
		return a
	}
	return b
}

// evaluateHostInspectionRules emits every applicable configured check. Missing or
// stale evidence can establish a failure, but can never establish a pass.
func evaluateHostInspectionRules(snapshot HostInspectionTemplateSnapshot, host *Host, inventory *HostInventoryVO, trend *HostMetricTrendVO, alerts []HostInspectionAlert, inventoryModel *AssetHostInventory, now time.Time, liveErr, alertErr error, liveMode bool) ([]HostInspectionCheckResult, []*HostInspectionFinding) {
	return evaluateHostInspectionRulesWithSelfGateway(snapshot, host, inventory, trend, alerts, inventoryModel, nil, now, liveErr, alertErr, liveMode)
}

func evaluateHostInspectionRulesWithSelfGateway(snapshot HostInspectionTemplateSnapshot, host *Host, inventory *HostInventoryVO, trend *HostMetricTrendVO, alerts []HostInspectionAlert, inventoryModel *AssetHostInventory, selfGateway *AgentSiteGateway, now time.Time, liveErr, alertErr error, liveMode bool) ([]HostInspectionCheckResult, []*HostInspectionFinding) {
	e := &inspectionRuleEvaluation{hostID: host.ID, now: now, thresholds: snapshot.Thresholds}
	if inventory == nil {
		inventory = &HostInventoryVO{}
	}
	enabled := map[string]bool{}
	for _, c := range snapshot.Categories {
		enabled[c] = true
	}
	t := snapshot.Thresholds
	maxAge := inspectionCurrentMaxAge(t)
	hostCollectAt := host.LastCollectAt
	if selfGateway != nil && selfGateway.SelfReportAt != nil && (hostCollectAt == nil || selfGateway.SelfReportAt.After(*hostCollectAt)) {
		hostCollectAt = selfGateway.SelfReportAt
	}
	hostFresh := inspectionCurrentFresh(hostCollectAt, now, maxAge) && host.CollectStatus == CollectStatusOnline && (!liveMode || liveErr == nil)
	if selfGateway != nil && !selfGateway.Enabled {
		hostFresh = false
	}
	var inventoryAt *time.Time
	if inventoryModel != nil {
		inventoryAt = inventoryModel.CollectedAt
	}
	inventoryFresh := inventoryModel != nil && inspectionCurrentFresh(inventoryAt, now, maxAge)
	latest, metricAt := inspectionLatestMetricSample(trend, now, maxAge)
	summary := metricSummary(&HostMetricTrendVO{Points: []*HostMetricTrendPoint{latest}})
	addState := func(category, key, resource, title, source string, at *time.Time, status, reason string, trustworthy bool) {
		check := HostInspectionCheckResult{Category: category, CheckKey: key, ResourceKey: resource, Title: title, Source: source, CollectedAt: at, Status: status, Reason: reason, Trustworthy: trustworthy}
		if key == "collect_freshness" {
			check.Threshold = fmt.Sprintf("%.0f 秒内更新", maxAge.Seconds())
		}
		e.add(check, "检查采集配置、数据源与主机状态")
	}
	if enabled["connectivity"] {
		if selfGateway != nil {
			channelStatus, channelReason, channelVal := HostInspectionCheckPassed, "已配置站点网关自采集通道", fmt.Sprintf("站点网关自采集（%s）", firstNonEmptyString(selfGateway.Name, fmt.Sprintf("#%d", selfGateway.ID)))
			if !selfGateway.Enabled {
				channelStatus, channelReason, channelVal = HostInspectionCheckFailed, "站点网关已停用，暂停本机采集", fmt.Sprintf("站点网关已停用（%s）", firstNonEmptyString(selfGateway.Name, fmt.Sprintf("#%d", selfGateway.ID)))
			}
			e.add(HostInspectionCheckResult{
				Category: "connectivity", CheckKey: "collect_channel", ResourceKey: "host", Title: "采集通道配置",
				Source: "siteGateway", CollectedAt: &now, Status: channelStatus, Trustworthy: true,
				CurrentValue: channelVal, Threshold: "已配置采集通道", Reason: channelReason,
			}, "检查站点网关启用状态与本机资产关联")

			status, reason := HostInspectionCheckPassed, "站点网关本机采集正常"
			if !selfGateway.Enabled {
				status, reason = HostInspectionCheckFailed, "站点网关已停用"
			} else if selfGateway.SelfReportAt == nil {
				status, reason = HostInspectionCheckSkipped, "等待站点网关本机采集上报"
			} else if now.Sub(*selfGateway.SelfReportAt) > SiteGatewaySelfReportTimeout {
				status, reason = HostInspectionCheckFailed, "站点网关本机数据上报超时"
			}
			addState("connectivity", "collect_status", "host", "最近采集状态", "siteGateway", hostCollectAt, status, reason, status != HostInspectionCheckSkipped)
		} else {
			status, reason := HostInspectionCheckPassed, "采集通道已配置"
			if host.ManagementMode == ManagementModeNone {
				status, reason = HostInspectionCheckFailed, "主机未配置采集通道"
			} else if strings.TrimSpace(host.ManagementMode) == "" {
				status, reason = HostInspectionCheckSkipped, "缺少采集通道配置"
			}
			addState("connectivity", "collect_channel", "host", "采集通道配置", "hostConfig", &now, status, reason, status != HostInspectionCheckSkipped)
			status, reason = HostInspectionCheckPassed, "最近采集成功"
			if host.CollectStatus == CollectStatusOffline || host.CollectStatus == CollectStatusNotConfigured {
				status, reason = HostInspectionCheckFailed, sanitizeInspectionText(host.CollectError)
			} else if host.CollectStatus != CollectStatusOnline {
				status, reason = HostInspectionCheckSkipped, "尚无明确的采集结果"
			}
			addState("connectivity", "collect_status", "host", "最近采集状态", "hostSnapshot", host.LastCollectAt, status, reason, status != HostInspectionCheckSkipped)
		}
		status, reason := HostInspectionCheckPassed, "主机数据处于有效期内"
		if hostCollectAt == nil {
			status, reason = HostInspectionCheckSkipped, "尚无主机采集时间"
		} else if !inspectionCurrentFresh(hostCollectAt, now, maxAge) {
			status, reason = HostInspectionCheckSkipped, "主机采样已过期或时间异常"
		}
		addState("connectivity", "collect_freshness", "host", "主机数据时效性", "hostSnapshot", hostCollectAt, status, reason, status != HostInspectionCheckSkipped)
		if liveErr != nil || liveMode {
			status, reason := HostInspectionCheckPassed, "本次实时采集成功"
			if liveErr != nil {
				status, reason = HostInspectionCheckFailed, sanitizeInspectionText(liveErr.Error())
			}
			addState("connectivity", "live_collect", "host", "实时采集", "liveCollect", &now, status, reason, true)
		}
	}
	// Current resource checks never take their verdict from historical peaks or
	// alert occurrences. Configured monitor rules are reconciled separately.
	type usageRule struct {
		category, key, resource, title, metric string
		current, warning, high                 float64
		currentEnabled                         bool
	}
	rules := []usageRule{
		{"resource", "cpu_usage", "cpu", "CPU 使用率", "cpuMax", host.CPUUsage, t.CPUWarning, t.CPUHigh, enabled["resource"]},
		{"resource", "memory_usage", "memory", "内存使用率", "memoryMax", host.MemoryUsage, t.MemoryWarning, t.MemoryHigh, enabled["resource"]},
		{"disk", "disk_usage", "disk:all", "本地磁盘使用率", "diskMax", host.DiskUsage, t.DiskWarning, t.DiskHigh, enabled["disk"]},
	}
	for _, rule := range rules {
		if !rule.currentEnabled && !enabled["metric"] {
			continue
		}
		category := rule.category
		if !rule.currentEnabled {
			category = "metric"
		}
		c := HostInspectionCheckResult{Category: category, CheckKey: rule.key, ResourceKey: rule.resource, Title: rule.title, Threshold: fmt.Sprintf("warning %.2f%% / high %.2f%%", rule.warning, rule.high), Source: "hostSnapshot", CollectedAt: host.LastCollectAt, CurrentValue: "—", Status: HostInspectionCheckSkipped, Reason: "最新主机采样缺失、过期或本次采集失败", Evidence: map[string]any{}}
		value, valid := rule.current, hostFresh
		if rule.currentEnabled {
			c.Evidence["currentCollectedAt"] = host.LastCollectAt
		} else {
			value, valid = summary[rule.metric].(float64)
			c.Source, c.CollectedAt = "prometheus", metricAt
			c.Reason = "最新指标采样缺失或已过期"
		}
		if valid {
			c.CurrentValue = fmt.Sprintf("%.2f%%", value)
			c.Evidence["currentValue"] = value
			c.Status, c.Severity, c.Reason = inspectionUsageCheckState(value, rule.warning, rule.high)
			c.Trustworthy = true
		}
		e.add(c, "结合本次资源使用情况排查，持续性由主机告警规则判定")
	}
	if enabled["disk"] {
		if !inventoryFresh || !inspectionInventorySliceAvailable(inventoryModel.DisksJSON, &[]collectorDiskVO{}) {
			addState("disk", "mount_usage", "mount:*", "挂载点容量", "inventory", inventoryAt, HostInspectionCheckSkipped, "库存缺失或已过期，无法评估挂载点", false)
		} else if len(inventory.Disks) == 0 {
			addState("disk", "mount_usage", "mount:*", "挂载点容量", "inventory", inventoryAt, HostInspectionCheckNotApplicable, "当前库存未包含挂载点", false)
		} else {
			for _, disk := range inventory.Disks {
				if disk.SummaryMountPoint != "" || isPseudoMountPoint(disk.MountPoint, disk.Fstype) {
					continue
				}
				title := "挂载点容量 "
				if disk.StorageType == "network" {
					title = "网络文件系统容量 "
				}
				status, severity, reason := inspectionUsageCheckState(disk.Usage, t.DiskWarning, t.DiskHigh)
				e.add(HostInspectionCheckResult{Category: "disk", CheckKey: "mount_usage", ResourceKey: "mount:" + disk.MountPoint, Title: title + disk.MountPoint, Status: status, Severity: severity, Trustworthy: true, Source: "inventory", CollectedAt: inventoryAt, CurrentValue: fmt.Sprintf("%.2f%%", disk.Usage), Threshold: fmt.Sprintf("warning %.2f%% / high %.2f%%", t.DiskWarning, t.DiskHigh), Reason: reason, Evidence: map[string]any{"mountPoint": disk.MountPoint, "usage": disk.Usage, "storageType": disk.StorageType}}, "清理无用文件或扩容该挂载点")
			}
		}
	}
	if enabled["agent"] {
		if selfGateway != nil {
			gwLabel := firstNonEmptyString(selfGateway.Name, fmt.Sprintf("#%d", selfGateway.ID))
			regStatus, regReason, regVal := HostInspectionCheckPassed, "主机通过站点网关自采集上报，无需单独安装普通 Agent", fmt.Sprintf("站点网关自采集（%s）", gwLabel)
			if !selfGateway.Enabled {
				regStatus, regReason, regVal = HostInspectionCheckFailed, "站点网关已停用，本机自采集已暂停", fmt.Sprintf("站点网关已停用（%s）", gwLabel)
			} else if selfGateway.LastSeenAt == nil && selfGateway.SelfReportAt == nil {
				regStatus, regReason, regVal = HostInspectionCheckFailed, "站点网关尚未完成登记联系", fmt.Sprintf("站点网关待登记（%s）", gwLabel)
			}
			e.add(HostInspectionCheckResult{
				Category: "agent", CheckKey: "agent_registered", ResourceKey: "agent", Title: "站点网关本机采集状态",
				Source: "siteGateway", CollectedAt: &now, Status: regStatus, Trustworthy: true,
				CurrentValue: regVal, Threshold: "站点网关已完成登记并启用", Reason: regReason,
			}, "检查站点网关在线状态与本机资产关联")

			reportAt := selfGateway.SelfReportAt
			if reportAt == nil {
				reportAt = inventoryAt
			}
			for _, rule := range []struct {
				key, title string
				at         *time.Time
				seconds    float64
			}{
				{"agent_heartbeat", "站点网关在线心跳", selfGateway.LastSeenAt, t.AgentHeartbeatStaleSeconds},
				{"agent_inventory", "网关本机自采集上报", reportAt, t.AgentInventoryStaleSeconds},
			} {
				status, reason := HostInspectionCheckPassed, "最近上报处于有效期内"
				if rule.at == nil {
					status, reason = HostInspectionCheckSkipped, "尚无上报时间"
				} else if !inspectionFresh(rule.at, now, time.Duration(rule.seconds*float64(time.Second))) {
					status, reason = HostInspectionCheckFailed, fmt.Sprintf("上报超过 %.0f 秒未更新或时间异常", rule.seconds)
				}
				addState("agent", rule.key, "agent", rule.title, "siteGateway", rule.at, status, reason, status != HostInspectionCheckSkipped)
			}
		} else if host.ManagementMode != ManagementModeAgent {
			for _, key := range []string{"agent_registered", "agent_heartbeat", "agent_inventory"} {
				addState("agent", key, "agent", "Agent 状态", "hostConfig", &now, HostInspectionCheckNotApplicable, "主机未采用 Agent 管理", false)
			}
		} else {
			status, reason := HostInspectionCheckPassed, "Agent 已注册"
			if strings.TrimSpace(host.AgentID) == "" {
				status, reason = HostInspectionCheckFailed, "Agent 模式但尚未注册"
			}
			addState("agent", "agent_registered", "agent", "Agent 注册状态", "hostConfig", &now, status, reason, true)
			for _, rule := range []struct {
				key, title string
				at         *time.Time
				seconds    float64
			}{{"agent_heartbeat", "Agent 心跳", host.AgentLastHeartbeatAt, t.AgentHeartbeatStaleSeconds}, {"agent_inventory", "Agent 库存上报", host.AgentLastReportAt, t.AgentInventoryStaleSeconds}} {
				status, reason := HostInspectionCheckPassed, "最近上报处于有效期内"
				if rule.at == nil {
					status, reason = HostInspectionCheckSkipped, "尚无上报时间"
				} else if !inspectionFresh(rule.at, now, time.Duration(rule.seconds*float64(time.Second))) {
					status, reason = HostInspectionCheckFailed, fmt.Sprintf("上报超过 %.0f 秒未更新或时间异常", rule.seconds)
				}
				addState("agent", rule.key, "agent", rule.title, "agent", rule.at, status, reason, status != HostInspectionCheckSkipped)
			}
		}
	}
	if enabled["network"] {
		if !inventoryFresh || !inspectionInventorySliceAvailable(inventoryModel.ListeningPortsJSON, &[]AgentPortInfo{}) {
			srcReason, portReason := "完整监听端口列表缺失或已过期", "库存缺失或已过期"
			if selfGateway != nil && inventoryFresh {
				srcReason = "站点网关当前版本暂未上报监听端口，请升级站点网关"
				portReason = srcReason
			}
			addState("network", "network_source", "ports:all", "监听端口数据源", "inventory", inventoryAt, HostInspectionCheckSkipped, srcReason, false)
			addState("network", "sensitive_port_exposed", "port:*", "敏感端口监听", "inventory", inventoryAt, HostInspectionCheckSkipped, portReason, false)
		} else {
			addState("network", "network_source", "ports:all", "监听端口数据源", "inventory", inventoryAt, HostInspectionCheckPassed, "本次完整监听端口列表可用，空列表表示没有监听端口", true)
			allowedPorts := inspectionAllowedExposedPortSet(snapshot.AllowedExposedPorts)
			failures := map[string]*HostInspectionFinding{}
			for _, finding := range networkPortFindings(host, inventory) {
				ev, _ := decodeInspectionJSON(finding.EvidenceJSON).(map[string]any)
				portNum := int(floatFromAny(ev["port"]))
				if allowedPorts[portNum] {
					continue
				}
				key := inspectionPortResource(mapString(ev, "protocol"), portNum)
				if old := failures[key]; old == nil || findingSeverityWeight(finding.Severity) > findingSeverityWeight(old.Severity) {
					failures[key] = finding
				}
			}
			sensitive := map[int]bool{22: true, 3389: true, 3306: true, 5432: true, 6379: true, 9200: true, 9300: true, 27017: true, 15672: true, 5672: true, 8080: true, 9090: true, 3000: true}
			seen := map[string]HostInspectionCheckResult{}
			for _, port := range inventory.ListeningPorts {
				if !sensitive[port.Port] {
					continue
				}
				key := inspectionPortResource(port.Protocol, port.Port)
				if previous, ok := seen[key]; ok {
					previous.Evidence["listenAddresses"] = append(previous.Evidence["listenAddresses"].([]string), port.ListenAddr)
					seen[key] = previous
					continue
				}
				c := HostInspectionCheckResult{Category: "network", CheckKey: "sensitive_port_exposed", ResourceKey: key, Title: "敏感端口监听", Status: HostInspectionCheckPassed, Trustworthy: true, Source: "inventory", CollectedAt: inventoryAt, CurrentValue: fmt.Sprintf("%s/%d", port.Protocol, port.Port), Threshold: "仅监听必要地址", Reason: "该端口的所有监听地址均已限定为本机", Evidence: map[string]any{"protocol": port.Protocol, "port": port.Port, "listenAddresses": []string{port.ListenAddr}}}
				if f := failures[key]; f != nil {
					c.Status = HostInspectionCheckFailed
					c.Severity = f.Severity
					c.Title = f.Title
					c.Reason = "该端口存在非回环监听地址；多个监听地址按最严重风险合并"
				}
				seen[key] = c
			}
			keys := make([]string, 0, len(seen))
			for key := range seen {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				check := seen[key]
				addresses := check.Evidence["listenAddresses"].([]string)
				check.CurrentValue += " " + strings.Join(addresses, "、")
				check.Evidence["listenAddr"] = addresses[0]
				portNum, _ := check.Evidence["port"].(int)
				hasNonLoopback := false
				for _, addr := range addresses {
					if !isLoopbackListenAddr(addr) {
						hasNonLoopback = true
						break
					}
				}
				if failure := failures[key]; failure != nil {
					ev, _ := decodeInspectionJSON(failure.EvidenceJSON).(map[string]any)
					check.Evidence["listenAddr"] = mapString(ev, "listenAddr")
				} else if hasNonLoopback && allowedPorts[portNum] {
					check.Threshold = "模板已放行非回环监听"
					check.Reason = "该端口已在巡检模板中放行内网监听，按正常处理"
					check.Evidence["allowedByTemplate"] = true
				}
				e.add(check, "收敛监听地址，限制安全组或配置访问控制")
			}

			if len(seen) == 0 {
				addState("network", "sensitive_port_exposed", "port:*", "敏感端口监听", "inventory", inventoryAt, HostInspectionCheckNotApplicable, "当前库存没有配置范围内的敏感端口", false)
			}
		}
	}
	if enabled["process"] {
		if !inventoryFresh || !inspectionInventorySliceAvailable(inventoryModel.TopProcessesJSON, &[]AgentProcessInfo{}) {
			addState("process", "top_process_high_usage", "process:*", "进程资源使用", "inventory", inventoryAt, HostInspectionCheckSkipped, "库存缺失或已过期", false)
		} else if len(inventory.TopProcesses) == 0 {
			addState("process", "top_process_high_usage", "process:*", "进程资源使用", "inventory", inventoryAt, HostInspectionCheckNotApplicable, "库存未包含进程样本", false)
		} else {
			groups := map[string]HostInspectionCheckResult{}
			for _, p := range inventory.TopProcesses {
				_, memoryManaged := inspectionProcessOverrides(snapshot, p.Name, p.Command)
				if memoryManaged {
					continue
				}
				key := fmt.Sprintf("process:%s:%d", strings.TrimSpace(p.Name), p.PID)
				severity := ""
				if p.MemoryPercent >= t.ProcessMemoryWarning {
					severity = HostInspectionSeverityWarning
				}
				status := HostInspectionCheckPassed
				logicalCPUCount := 0
				if hostFresh {
					logicalCPUCount = host.CPUCores
				}
				cpuPercent, coresUsed := inspectionProcessCPUValue(&p.CPUPercent, logicalCPUCount)
				if cpuPercent == nil {
					status = HostInspectionCheckSkipped
				}
				if severity != "" {
					status = HostInspectionCheckFailed
				}
				c := HostInspectionCheckResult{Category: "process", CheckKey: "top_process_high_usage", ResourceKey: key, Title: "进程资源使用 " + p.Name, Status: status, Severity: severity, Trustworthy: status != HostInspectionCheckSkipped, Source: "inventory", CollectedAt: inventoryAt, CurrentValue: "CPU（整机） " + inspectionProcessPercent(cpuPercent) + fmt.Sprintf(" / 内存 %.2f%%", p.MemoryPercent), Threshold: fmt.Sprintf("内存 < %.2f%%", t.ProcessMemoryWarning), Reason: "进程 CPU 仅展示本次整机占比，按内存快照判定", Evidence: map[string]any{"name": p.Name, "pid": p.PID, "cpuPercent": cpuPercent, "rawCpuPercent": p.CPUPercent, "cpuCoresUsed": coresUsed, "logicalCpuCount": logicalCPUCount, "cpuPercentBasis": "host", "cpuCountSource": "hostSnapshot", "memoryPercent": p.MemoryPercent}}
				c.MonitorObject = fmt.Sprintf("%s (PID %d)", p.Name, p.PID)
				if old, ok := groups[key]; !ok || old.Status != HostInspectionCheckFailed {
					groups[key] = c
				}
			}
			keys := make([]string, 0, len(groups))
			for key := range groups {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				e.add(groups[key], "确认进程资源占用是否符合业务预期")
			}
		}
	}
	if enabled["metric"] {
		winHost := isWindowsOSType(host.OSType) || isWindowsOSType(host.OS)
		for _, rule := range []struct {
			key, resource, title, metric string
			warning, high                float64
		}{{"inode_usage", "filesystem:all", "inode 使用率", "inodeUsageMax", t.InodeWarning, t.InodeHigh}, {"filesystem_readonly", "filesystem:all", "文件系统只读状态", "filesystemReadonlyCountMax", 1, 1}} {
			if winHost {
				e.add(HostInspectionCheckResult{
					Category:     "metric",
					CheckKey:     rule.key,
					ResourceKey:  rule.resource,
					Title:        rule.title,
					Source:       "prometheus",
					CollectedAt:  metricAt,
					Status:       HostInspectionCheckNotApplicable,
					CurrentValue: "—",
					Threshold:    "Windows 主机不适用",
					Reason:       "Windows 主机不适用 Linux inode/只读文件系统检查",
					Evidence:     map[string]any{},
				}, "Windows 主机无需排查此项")
				continue
			}
			value, ok := summary[rule.metric].(float64)
			threshold := fmt.Sprintf("warning %.2f%% / high %.2f%%", rule.warning, rule.high)
			if rule.key == "filesystem_readonly" {
				threshold = "不允许存在只读挂载"
			}
			c := HostInspectionCheckResult{Category: "metric", CheckKey: rule.key, ResourceKey: rule.resource, Title: rule.title, Source: "prometheus", CollectedAt: metricAt, Threshold: threshold, Evidence: map[string]any{}}
			if !ok {
				c.Status = HostInspectionCheckSkipped
				c.Reason = "最新指标采样缺失或已过期"
				c.CurrentValue = "—"
			} else {
				if rule.key == "filesystem_readonly" {
					if value <= 0 {
						c.CurrentValue = "无只读挂载（0 个）"
					} else {
						c.CurrentValue = fmt.Sprintf("发现 %.0f 个只读挂载", value)
					}
				} else {
					c.CurrentValue = fmt.Sprintf("%.2f%%", value)
				}
				c.Trustworthy = true
				c.Status = HostInspectionCheckPassed
				c.Reason = "最新采样未达到阈值"
				c.Severity = inspectionSeverityForValue(value, rule.warning, rule.high)
				if c.Severity != "" {
					c.Status = HostInspectionCheckFailed
					c.Reason = "最新采样达到阈值"
					if rule.key == "filesystem_readonly" {
						c.Severity = HostInspectionSeverityCritical
					}
				}
				c.Evidence["currentValue"] = value
			}
			e.add(c, "检查文件系统容量、inode 与存储链路状态")
		}
		ioSample, ioAt, partialBusy := inspectionLatestDiskIOSample(trend, now, maxAge)
		collectedIOAt := ioAt
		if collectedIOAt == nil {
			collectedIOAt = metricAt
		}
		c := HostInspectionCheckResult{Category: "metric", CheckKey: "disk_io_pressure", ResourceKey: "disk:all", Title: "磁盘 IO 压力", Source: "prometheus", CollectedAt: collectedIOAt, Threshold: fmt.Sprintf("同采样点 busy >= %.2f%% 且 await >= %.2fms", t.DiskBusyWarning, t.DiskAwaitWarningMS), Evidence: map[string]any{}}
		paired := 0
		maxSeverity := ""
		idleZeroOps := false
		if ioSample != nil && ioSample.AwaitSeconds != nil {
			paired = 1
			c.Evidence["busyPercent"] = ioSample.BusyPercent
			c.Evidence["awaitMs"] = *ioSample.AwaitSeconds * 1000
			c.Evidence["sampleTime"] = ioSample.Timestamp
			if ioSample.SlowDisk != "" {
				c.Evidence["slowDisk"] = ioSample.SlowDisk
			}
			if ioSample.QueueDepth != nil {
				c.Evidence["diskQueue"] = *ioSample.QueueDepth
			}
			if ioSample.ReadLatencyMs != nil {
				c.Evidence["readLatencyMs"] = *ioSample.ReadLatencyMs
			}
			if ioSample.WriteLatencyMs != nil {
				c.Evidence["writeLatencyMs"] = *ioSample.WriteLatencyMs
			}
			if ioSample.BusyPercent >= t.DiskBusyWarning && *ioSample.AwaitSeconds*1000 >= t.DiskAwaitWarningMS {
				maxSeverity = HostInspectionSeverityWarning
				if ioSample.BusyPercent >= t.DiskBusyHigh || *ioSample.AwaitSeconds*1000 >= t.DiskAwaitHighMS {
					maxSeverity = HostInspectionSeverityHigh
				}
			}
		} else if ioSample != nil && ioSample.IdleZeroOps && ioSample.BusyPercent < t.DiskBusyWarning {
			paired = 1
			idleZeroOps = true
			c.Evidence["busyPercent"] = ioSample.BusyPercent
			c.Evidence["awaitMs"] = 0.0
			c.Evidence["sampleTime"] = ioSample.Timestamp
			c.Evidence["idleZeroOps"] = true
			if ioSample.QueueDepth != nil {
				c.Evidence["diskQueue"] = *ioSample.QueueDepth
			}
		}
		c.Evidence["pairedSamples"] = paired
		c.Severity = maxSeverity
		if paired == 0 {
			c.Status = HostInspectionCheckSkipped
			switch {
			case partialBusy != nil:
				c.Reason = fmt.Sprintf("仅采集到忙碌率 %.2f%%，缺少有效读写延迟采样", *partialBusy)
				c.CurrentValue = c.Reason
			case metricAt != nil:
				if selfGateway != nil {
					c.Reason = "站点网关当前版本暂未上报磁盘 IO 压力指标，请升级站点网关"
				} else {
					c.Reason = "未采集到磁盘 IO 计数器指标（请核查 Agent 版本或 LVM/DM 设备映射）"
				}
				c.CurrentValue = c.Reason
			default:
				c.Reason = "最新有效采样未同时包含磁盘忙碌率和延迟"
				c.CurrentValue = "—"
			}
		} else if idleZeroOps {
			c.CurrentValue = fmt.Sprintf("busy %.2f%% / await 0.00 ms（空闲无读写）", ioSample.BusyPercent)
			c.Trustworthy = true
			c.Status = HostInspectionCheckPassed
			c.Reason = "采样期内无读写请求，磁盘处于空闲状态"
		} else {
			c.CurrentValue = fmt.Sprintf("busy %.2f%% / await %.2f ms", ioSample.BusyPercent, *ioSample.AwaitSeconds*1000)
			c.Trustworthy = true
			c.Status = HostInspectionCheckPassed
			c.Reason = "同时刻的忙碌率和延迟未共同达到阈值"
			if maxSeverity != "" {
				c.Status = HostInspectionCheckFailed
				c.Reason = "同采样点的忙碌率和延迟均达到阈值"
			}
		}
		e.add(c, "结合 Top IO 进程与存储层排查延迟")
	}
	if enabled["alert"] {
		if alertErr != nil {
			addState("alert", "alert_source", "alerts:all", "当前告警数据源", "alerts", &now, HostInspectionCheckSkipped, sanitizeInspectionText(alertErr.Error()), false)
		} else {
			addState("alert", "alert_source", "alerts:all", "当前告警数据源", "alerts", &now, HostInspectionCheckPassed, "当前告警查询成功；相同资源告警并入资源检查", true)
			grouped := map[string]HostInspectionCheckResult{}
			for _, a := range alerts {
				key := "alert:" + strings.TrimSpace(a.Metric)
				c := HostInspectionCheckResult{Category: "alert", CheckKey: "active_alert", ResourceKey: key, Title: "存在当前告警 " + a.Metric, Status: HostInspectionCheckFailed, Severity: normalizeAlertSeverity(a.Severity), Trustworthy: true, Source: "alerts", CollectedAt: &now, CurrentValue: a.CurrentValue, Threshold: a.ThresholdValue, Reason: a.Summary, Evidence: map[string]any{"metric": a.Metric, "alerts": []HostInspectionAlert{a}}}
				if old, ok := grouped[key]; ok {
					c.Severity = inspectionHighestSeverity(old.Severity, c.Severity)
					c.Evidence["alerts"] = append(old.Evidence["alerts"].([]HostInspectionAlert), a)
				}
				grouped[key] = c
			}
			keys := make([]string, 0, len(grouped))
			for k := range grouped {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, key := range keys {
				e.add(grouped[key], "处理当前告警后复检")
			}
		}
	}
	// The host disk percentage is an aggregate of mounted filesystems. When a
	// current mount risk already explains an equal/worse aggregate failure,
	// keep the aggregate evidence but emit only the actionable mount findings.
	mountResources := []string{}
	mountSeverity := ""
	for _, finding := range e.findings {
		if finding.CheckKey == "mount_usage" {
			mountResources = append(mountResources, finding.ResourceKey)
			mountSeverity = inspectionHighestSeverity(mountSeverity, finding.Severity)
		}
	}
	currentDiskSeverity := inspectionSeverityForValue(host.DiskUsage, t.DiskWarning, t.DiskHigh)
	if len(mountResources) > 0 && hostFresh && currentDiskSeverity != "" {
		filtered := make([]*HostInspectionFinding, 0, len(e.findings))
		for _, finding := range e.findings {
			if finding.CheckKey == "disk_usage" && findingSeverityWeight(mountSeverity) >= findingSeverityWeight(finding.Severity) && findingSeverityWeight(currentDiskSeverity) >= findingSeverityWeight(finding.Severity) {
				for i := range e.checks {
					if e.checks[i].CheckKey == finding.CheckKey {
						e.checks[i].Evidence["mergedInto"] = mountResources
						delete(e.checks[i].Evidence, "scoreDeduct")
						e.checks[i].Reason += "；详见对应挂载点"
					}
				}
				continue
			}
			filtered = append(filtered, finding)
		}
		e.findings = filtered
	}
	return e.checks, e.findings
}
func inspectionAlertUsageKey(metric string) string {
	switch strings.ToLower(strings.TrimSpace(metric)) {
	case "cpu_usage", "cpu":
		return "cpu_usage"
	case "memory_usage", "memory":
		return "memory_usage"
	case "disk_usage", "disk":
		return "disk_usage"
	}
	return ""
}
func inspectionPortResource(protocol string, port int) string {
	return fmt.Sprintf("port:%s:%d", strings.ToLower(strings.TrimSpace(protocol)), port)
}

func inspectionInventorySliceAvailable(raw string, target any) bool {
	raw = strings.TrimSpace(raw)
	return strings.HasPrefix(raw, "[") && json.Unmarshal([]byte(raw), target) == nil
}

func BuildHostInspectionCoverage(checks []HostInspectionCheckResult) HostInspectionCoverage {
	c := HostInspectionCoverage{}
	for _, check := range checks {
		if check.ObservationOnly {
			continue
		}
		c.Total++
		switch check.Status {
		case HostInspectionCheckPassed:
			c.Passed++
		case HostInspectionCheckFailed:
			c.Failed++
		case HostInspectionCheckNotApplicable:
			c.NotApplicable++
		default:
			c.Skipped++
		}
	}
	c.Applicable = c.Total - c.NotApplicable
	c.Evaluated = c.Passed + c.Failed
	if c.Applicable > 0 {
		c.Percent = roundInspection(float64(c.Evaluated) * 100 / float64(c.Applicable))
	}
	return c
}

func applyInspectionCoverageConfidence(report *HostInspectionReport, snapshot HostInspectionTemplateSnapshot, checks []HostInspectionCheckResult, coverage HostInspectionCoverage) {
	freshness, _ := decodeInspectionJSON(report.DataFreshnessJSON).(map[string]any)
	if freshness == nil {
		freshness = map[string]any{}
	}
	level := "high"
	switch {
	case coverage.Applicable == 0 || coverage.Evaluated == 0:
		level = "unknown"
	case coverage.Percent < 60:
		level = "low"
	case coverage.Skipped > 0:
		level = "medium"
	}
	if report.Status == HostInspectionStatusPartialFailed && level == "high" {
		level = "medium"
	}
	freshness["confidenceLevel"] = level
	freshness["confidenceScore"] = coverage.Percent
	freshness["coverage"] = coverage
	freshness["message"] = fmt.Sprintf("所选模板共 %d 项适用检查，已评估 %d 项；缺失数据不计为通过", coverage.Applicable, coverage.Evaluated)
	missing := map[string]bool{}
	for _, c := range checks {
		if c.Status == HostInspectionCheckSkipped {
			if sources, ok := c.Evidence["missingSources"].([]string); ok {
				for _, source := range sources {
					missing[source] = true
				}
			} else {
				missing[c.Source] = true
			}
		}
	}
	missingList := []string{}
	for key := range missing {
		missingList = append(missingList, key)
	}
	sort.Strings(missingList)
	freshness["missingSources"] = missingList
	selected := map[string]bool{}
	for _, category := range snapshot.Categories {
		switch category {
		case "connectivity", "resource":
			selected["hostSnapshot"] = true
		case "disk":
			selected["hostSnapshot"] = true
			selected["inventory"] = true
		case "network", "process", "agent":
			selected["inventory"] = true
		case "metric":
			selected["prometheus"] = true
		case "alert":
			selected["alerts"] = true
		}
	}
	for _, check := range checks {
		if check.MonitorRuleID > 0 {
			if check.Source == "prometheus" {
				selected["prometheus"] = true
			} else {
				selected["inventory"] = true
				selected["hostSnapshot"] = true
			}
		}
	}
	for _, source := range []string{"hostSnapshot", "inventory", "prometheus", "alerts"} {
		if !selected[source] {
			freshness[source] = map[string]any{"status": "skipped", "message": "此模板未选择该数据源"}
		} else if missing[source] {
			entry, _ := freshness[source].(map[string]any)
			if entry == nil {
				entry = map[string]any{}
			}
			entry["status"] = "missing"
			entry["message"] = "所选检查需要的数据缺失、过期或不完整"
			freshness[source] = entry
		}
	}
	report.DataFreshnessJSON = encodeInspectionJSON(freshness)
	report.DataSourceStatus = "ok"
	if coverage.Skipped > 0 || coverage.Applicable == 0 || report.Status == HostInspectionStatusPartialFailed {
		report.DataSourceStatus = "partial"
	}
}

// ApplyHostInspectionCheckResults persists one coherent projection after an
// explicit source-completeness proof adds a check (for example a closed port).
func ApplyHostInspectionCheckResults(report *HostInspectionReport, checks []HostInspectionCheckResult) error {
	snapshot, err := DecodeHostInspectionTemplateSnapshot(report.TemplateSnapshotJSON)
	if err != nil {
		return err
	}
	coverage := BuildHostInspectionCoverage(checks)
	var monitoring HostInspectionMonitoringSummary
	if json.Unmarshal([]byte(report.MonitoringSummaryJSON), &monitoring) == nil && monitoring.Version == 1 {
		coverage = inspectionPeriodCoverage(checks, monitoring)
	}
	report.CheckResultsJSON = encodeInspectionJSON(checks)
	report.CoverageJSON = encodeInspectionJSON(coverage)
	applyInspectionCoverageConfidence(report, snapshot, checks, coverage)
	if coverage.Skipped > 0 || coverage.Evaluated == 0 {
		report.Summary = fmt.Sprintf("检查覆盖率 %.1f%%（%d/%d）；%d 项缺少有效数据，发现 %d 项风险。未评估项目不代表健康。", coverage.Percent, coverage.Evaluated, coverage.Applicable, coverage.Skipped, report.FindingTotal)
	}
	return nil
}

func isWindowsOSType(osText string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(osText)), "windows")
}

func isPseudoMountPoint(mountPoint, fsType string) bool {
	mp := strings.TrimSpace(mountPoint)
	fs := strings.ToLower(strings.TrimSpace(fsType))
	switch fs {
	case "nfsd", "fuse.gvfsd-fuse", "tmpfs", "devtmpfs", "proc", "sysfs", "autofs", "cgroup", "cgroup2", "overlay", "squashfs":
		return true
	}
	if mp == "" {
		return false
	}
	for _, prefix := range []string{"/proc", "/sys", "/dev", "/run/user/", "/run/docker/", "/var/lib/docker/overlay2/", "/snap/"} {
		if mp == prefix || strings.HasPrefix(mp, prefix) {
			if prefix == "/dev" && strings.HasPrefix(mp, "/dev/") && mp != "/dev/shm" && !strings.HasPrefix(mp, "/dev/pts") && !strings.HasPrefix(mp, "/dev/hugepages") && !strings.HasPrefix(mp, "/dev/mqueue") {
				continue
			}
			if mp == prefix || strings.HasPrefix(mp, strings.TrimSuffix(prefix, "/")+"/") {
				return true
			}
		}
	}
	return false
}
