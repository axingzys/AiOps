package aiops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	biz "github.com/ydcloud-dy/opshub/internal/biz/aiops"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/gorm"
)

// Lightweight GORM projections for cross-plugin monitor & task tables to keep DAG cycle-free
type alertIncidentRow struct {
	ID             uint       `gorm:"column:id"`
	RuleID         uint       `gorm:"column:rule_id"`
	HostID         uint       `gorm:"column:host_id"`
	Metric         string     `gorm:"column:metric"`
	DimensionValue string     `gorm:"column:dimension_value"`
	Severity       string     `gorm:"column:severity"`
	Status         string     `gorm:"column:status"`
	CurrentValue   *float64   `gorm:"column:current_value"`
	ThresholdValue *float64   `gorm:"column:threshold_value"`
	StartsAt       *time.Time `gorm:"column:starts_at"`
	ResolvedAt     *time.Time `gorm:"column:resolved_at"`
	Summary        string     `gorm:"column:summary"`
	UpdatedAt      time.Time  `gorm:"column:updated_at"`
}

type appLogIncidentRow struct {
	ID          uint      `gorm:"column:id"`
	SourceID    uint      `gorm:"column:source_id"`
	HostID      uint      `gorm:"column:host_id"`
	RuleName    string    `gorm:"column:rule_name"`
	Application string    `gorm:"column:application"`
	Severity    string    `gorm:"column:severity"`
	Status      string    `gorm:"column:status"`
	StartedAt   time.Time `gorm:"column:started_at"`
	SamplesJSON string    `gorm:"column:samples"`
}

type availIncidentRow struct {
	ID          uint      `gorm:"column:id"`
	MonitorID   uint      `gorm:"column:monitor_id"`
	HostID      uint      `gorm:"column:host_id"`
	MonitorName string    `gorm:"column:monitor_name"`
	Target      string    `gorm:"column:target"`
	Status      string    `gorm:"column:status"`
	Reason      string    `gorm:"column:reason"`
	StartedAt   time.Time `gorm:"column:started_at"`
}

type jobTaskRow struct {
	ID           uint       `gorm:"column:id"`
	Name         string     `gorm:"column:name"`
	TaskType     string     `gorm:"column:task_type"`
	Status       string     `gorm:"column:status"`
	TargetHosts  string     `gorm:"column:target_hosts"`
	ExecuteTime  *time.Time `gorm:"column:execute_time"`
	Result       string     `gorm:"column:result"`
	ErrorMessage string     `gorm:"column:error_message"`
	CreatedAt    time.Time  `gorm:"column:created_at"`
}

type ansibleTaskRow struct {
	ID            uint       `gorm:"column:id"`
	Name          string     `gorm:"column:name"`
	Status        string     `gorm:"column:status"`
	Inventory     string     `gorm:"column:inventory"`
	LastRunTime   *time.Time `gorm:"column:last_run_time"`
	LastRunResult string     `gorm:"column:last_run_result"`
	UpdatedAt     time.Time  `gorm:"column:updated_at"`
}

// penetrateHostAndDependencies builds L4 (Node / Asset Host / Hypervisor) and L5 (NIC / Site Gateway / Downstream Endpoints)
// for K8s Pod/Workload/Node scenarios AND database scenarios.
func penetrateHostAndDependencies(
	ctx context.Context,
	db *gorm.DB,
	actor biz.ActorContext,
	nodeLink *biz.K8sNodeLink,
	directHost *assetbiz.Host,
	extraL5 []biz.EvidenceFact,
	windowStart, windowEnd time.Time,
) (l4 biz.LayerSummary, l5 biz.LayerSummary, topo []biz.TopologyNode, actions []biz.ActionLink) {
	tStart := time.Now()
	l4 = biz.LayerSummary{Key: biz.LayerL4InfraNode, Title: biz.LayerTitle(biz.LayerL4InfraNode), Status: biz.LayerStatusHealthy}
	l5 = biz.LayerSummary{Key: biz.LayerL5NetDep, Title: biz.LayerTitle(biz.LayerL5NetDep), Status: biz.LayerStatusHealthy, Facts: append([]biz.EvidenceFact{}, extraL5...)}

	var targetHost *assetbiz.Host
	if directHost != nil {
		targetHost = directHost
	} else if nodeLink != nil && nodeLink.NodeInternalIP != "" && db != nil {
		var h assetbiz.Host
		if err := db.WithContext(ctx).
			Where("(ip = ? OR primary_private_ip = ?) AND deleted_at IS NULL", nodeLink.NodeInternalIP, nodeLink.NodeInternalIP).
			Limit(1).Find(&h).Error; err == nil && h.ID != 0 {
			targetHost = &h
		}
	} else if nodeLink != nil && nodeLink.NodeName == "" && len(nodeLink.APMDownstreamTargets) == 1 && db != nil {
		// External middleware peer diagnosis without a K8s worker node: promote its linked Host directly to primary L4 target
		dt := nodeLink.APMDownstreamTargets[0]
		var h assetbiz.Host
		if dt.LinkedHostID > 0 {
			if err := db.WithContext(ctx).Where("id = ? AND deleted_at IS NULL", dt.LinkedHostID).Limit(1).Find(&h).Error; err == nil && h.ID != 0 {
				targetHost = &h
			}
		} else if dt.ResolvedIP != "" {
			if err := db.WithContext(ctx).Where("(ip = ? OR primary_private_ip = ?) AND deleted_at IS NULL", dt.ResolvedIP, dt.ResolvedIP).Limit(1).Find(&h).Error; err == nil && h.ID != 0 {
				targetHost = &h
			}
		}
	}

	// K8s Node condition evidence first
	if nodeLink != nil && nodeLink.NodeName != "" {
		hasNodeCondErr := !nodeLink.NodeReady || nodeLink.MemoryPressure || nodeLink.DiskPressure || nodeLink.PIDPressure || nodeLink.NetworkUnavail
		sev := "normal"
		if hasNodeCondErr {
			sev = "critical"
			l4.Status = biz.LayerStatusAnomaly
		}
		l4.Facts = append(l4.Facts, biz.EvidenceFact{
			Layer:    biz.LayerL4InfraNode,
			Category: "K8s节点Conditions",
			Severity: sev,
			Title: fmt.Sprintf("K8s 节点 %s (%s): Ready=%v, MemoryPressure=%v, DiskPressure=%v, PIDPressure=%v, NetworkUnavailable=%v",
				nodeLink.NodeName, nodeLink.NodeInternalIP, nodeLink.NodeReady, nodeLink.MemoryPressure, nodeLink.DiskPressure, nodeLink.PIDPressure, nodeLink.NetworkUnavail),
		})
	}

	var promSum biz.HostPromMetricsSummary
	if targetHost != nil {
		canReadHostDetail := actor.CanReadHost(targetHost.ID)
		if mon := biz.GetMonitorProvider(); mon != nil {
			promSum = mon.QueryHostPromSummary(ctx, targetHost.ID, targetHost.IP, windowStart, windowEnd)
		}

		cpuCur := targetHost.CPUUsage
		if promSum.CPUPercent != nil {
			cpuCur = *promSum.CPUPercent
		}
		memCur := targetHost.MemoryUsage
		if promSum.MemPercent != nil {
			memCur = *promSum.MemPercent
		}
		diskCur := targetHost.DiskUsage

		metrics := []biz.FormattedMetric{
			{Label: "CPU 使用率", ValueText: formatPctWithPeak(cpuCur, promSum.CPUPeakPercent), State: classifyPct(cpuCur, 75, 90)},
			{Label: "内存使用率", ValueText: formatPctWithPeak(memCur, promSum.MemPeakPercent), State: classifyPct(memCur, 80, 92)},
			{Label: "磁盘使用率", ValueText: fmt.Sprintf("%.1f%%", diskCur), State: classifyPct(diskCur, 80, 92)},
		}
		if promSum.DiskIOBusyPeak != nil || promSum.DiskIOAwaitPeak != nil {
			busy := valOrZero(promSum.DiskIOBusyPeak)
			await := valOrZero(promSum.DiskIOAwaitPeak)
			st := "normal"
			if busy >= 80 || await >= 40 {
				st = "critical"
			} else if busy >= 60 || await >= 20 {
				st = "elevated"
			}
			metrics = append(metrics, biz.FormattedMetric{
				Label:     "磁盘 IO 峰值",
				ValueText: fmt.Sprintf("busy %.1f%% / await %.1f ms", busy, await),
				State:     st,
			})
		}
		if promSum.Load1 != nil {
			metrics = append(metrics, biz.FormattedMetric{
				Label:     "系统 Load1",
				ValueText: fmt.Sprintf("%.2f", *promSum.Load1),
				State:     "normal",
			})
		}

		hostAnom := cpuCur >= 85 || memCur >= 85 || diskCur >= 82 || len(promSum.AnomalyNotes) > 0 ||
			targetHost.CollectStatus == assetbiz.CollectStatusOffline || strings.EqualFold(targetHost.CollectStatus, "unknown")
		sev := "normal"
		if hostAnom {
			sev = "warning"
			if cpuCur >= 95 || memCur >= 95 || diskCur >= 95 {
				sev = "critical"
			}
			l4.Status = biz.LayerStatusAnomaly
		}

		hostDisplay := targetHost.Name
		if canReadHostDetail {
			hostDisplay = fmt.Sprintf("%s (%s, 资产#%d)", targetHost.Name, targetHost.IP, targetHost.ID)
			actions = append(actions, biz.ActionLink{
				Type:     "webssh",
				Label:    "直连宿主机 WebSSH",
				HostID:   targetHost.ID,
				HostName: targetHost.Name,
				HostIP:   targetHost.IP,
			})
		} else {
			hostDisplay = fmt.Sprintf("关联宿主机资产 (权限受限已隐藏SSH详情)")
		}

		var localAnomNotes []string
		localAnomNotes = append(localAnomNotes, promSum.AnomalyNotes...)
		if cpuCur >= 85 {
			localAnomNotes = append(localAnomNotes, fmt.Sprintf("当前 CPU 高水位 (%.1f%%)", cpuCur))
		}
		if memCur >= 85 {
			localAnomNotes = append(localAnomNotes, fmt.Sprintf("当前内存高水位 (%.1f%%)", memCur))
		}
		if diskCur >= 82 {
			localAnomNotes = append(localAnomNotes, fmt.Sprintf("当前磁盘高水位 (%.1f%%)", diskCur))
		}
		noteSuffix := "资源水位平稳，未见宿主机瓶颈"
		if len(localAnomNotes) > 0 {
			noteSuffix = strings.Join(localAnomNotes, "；")
		}
		l4.Facts = append(l4.Facts, biz.EvidenceFact{
			Layer:    biz.LayerL4InfraNode,
			Category: "穿透宿主机资源指标",
			Severity: sev,
			Title:    fmt.Sprintf("宿主机 %s 采集状态=%s：%s", hostDisplay, targetHost.CollectStatus, noteSuffix),
			Metrics:  metrics,
		})

		// Disk mountpoints, Top processes & Listening ports on host (only expose details if user has host read permission)
		if canReadHostDetail && db != nil {
			var inv assetbiz.AssetHostInventory
			if db.WithContext(ctx).Where("host_id = ?", targetHost.ID).Limit(1).Find(&inv).Error == nil && inv.ID != 0 {
				// 1. Per-mountpoint disk breakdown so AI sees exact partition (e.g. /home 97%) on round 0!
				type diskEntry struct {
					Device     string  `json:"device"`
					MountPoint string  `json:"mountPoint"`
					FSType     string  `json:"fstype"`
					Total      uint64  `json:"total"`
					Used       uint64  `json:"used"`
					Free       uint64  `json:"free"`
					Usage      float64 `json:"usage"`
					InodeUsage float64 `json:"inodeUsage"`
				}
				var disks []diskEntry
				_ = json.Unmarshal([]byte(inv.DisksJSON), &disks)
				if len(disks) > 0 {
					sort.SliceStable(disks, func(i, j int) bool {
						return disks[i].Usage > disks[j].Usage
					})
					var diskLines []string
					diskSev := "info"
					for i := 0; i < len(disks) && i < 12; i++ {
						dk := disks[i]
						if dk.MountPoint == "" || dk.Total == 0 {
							continue
						}
						flag := ""
						if dk.Usage >= 90 {
							flag = " [严重高水位]"
							diskSev = "critical"
							l4.Status = biz.LayerStatusAnomaly
						} else if dk.Usage >= 82 {
							flag = " [高水位]"
							if diskSev != "critical" {
								diskSev = "warning"
							}
							l4.Status = biz.LayerStatusAnomaly
						}
						diskLines = append(diskLines, fmt.Sprintf("挂载点=%-16s 类型=%-6s 容量=%-9s 已用=%-9s 可用=%-9s 使用率=%.1f%% Inode=%.1f%%%s",
							dk.MountPoint, dk.FSType, formatByteSize(dk.Total), formatByteSize(dk.Used), formatByteSize(dk.Free), dk.Usage, dk.InodeUsage, flag))
					}
					if len(diskLines) > 0 {
						l4.Facts = append(l4.Facts, biz.EvidenceFact{
							Layer:       biz.LayerL4InfraNode,
							Category:    "各挂载点磁盘容量快照",
							Severity:    diskSev,
							Title:       fmt.Sprintf("宿主机 %d 个文件系统挂载点容量明细（按使用率降序）", len(diskLines)),
							DetailBlock: strings.Join(diskLines, "\n"),
							BlockLang:   "text",
						})
					}
				}

				// 2. Top processes
				var procs []assetbiz.AgentProcessInfo
				_ = json.Unmarshal([]byte(inv.TopProcessesJSON), &procs)
				if len(procs) > 0 {
					sort.SliceStable(procs, func(i, j int) bool {
						return (procs[i].CPUPercent + procs[i].MemoryPercent) > (procs[j].CPUPercent + procs[j].MemoryPercent)
					})
					var lines []string
					for i := 0; i < len(procs) && i < 8; i++ {
						pr := procs[i]
						lines = append(lines, fmt.Sprintf("PID=%d %-20s CPU=%.1f%% MEM=%.1f%% CMD=%s",
							pr.PID, pr.Name, pr.CPUPercent, pr.MemoryPercent, biz.SafeTruncateUTF8(biz.RedactText(pr.Command), 120)))
					}
					l4.Facts = append(l4.Facts, biz.EvidenceFact{
						Layer:       biz.LayerL4InfraNode,
						Category:    "宿主机Top活跃进程",
						Severity:    "info",
						Title:       fmt.Sprintf("宿主机当前资源占用前 %d 进程快照", len(lines)),
						DetailBlock: strings.Join(lines, "\n"),
						BlockLang:   "text",
					})
				}

				// 3. Key listening ports
				var ports []assetbiz.AgentPortInfo
				_ = json.Unmarshal([]byte(inv.ListeningPortsJSON), &ports)
				if len(ports) > 0 {
					seenPort := map[string]bool{}
					var portLines []string
					for _, pt := range ports {
						if pt.Port <= 0 {
							continue
						}
						key := fmt.Sprintf("%s/%d/%d", pt.Protocol, pt.Port, pt.PID)
						if seenPort[key] {
							continue
						}
						seenPort[key] = true
						disp := pt.ProcessName
						if pt.DisplayName != "" && pt.DisplayName != pt.ProcessName {
							disp = fmt.Sprintf("%s (%s)", pt.ProcessName, pt.DisplayName)
						}
						portLines = append(portLines, fmt.Sprintf("%s/%-5d 监听=%-15s PID=%-6d 进程=%s",
							nonEmptyVal(pt.Protocol, "tcp"), pt.Port, pt.ListenAddr, pt.PID, biz.SafeTruncateUTF8(biz.RedactText(disp), 60)))
						if len(portLines) >= 20 {
							break
						}
					}
					if len(portLines) > 0 {
						l4.Facts = append(l4.Facts, biz.EvidenceFact{
							Layer:       biz.LayerL4InfraNode,
							Category:    "宿主机主要监听端口快照",
							Severity:    "info",
							Title:       fmt.Sprintf("宿主机当前活跃监听端口快照（前 %d 项）", len(portLines)),
							DetailBlock: strings.Join(portLines, "\n"),
							BlockLang:   "text",
						})
					}
				}
			}

			// Check parent ESXi/PVE hypervisor if virtual machine
			if targetHost.ParentHostID > 0 {
				var parent assetbiz.Host
				if db.WithContext(ctx).Where("id = ? AND deleted_at IS NULL", targetHost.ParentHostID).Limit(1).Find(&parent).Error == nil && parent.ID != 0 {
					pSev := "normal"
					if parent.CollectStatus == assetbiz.CollectStatusOffline || parent.CPUUsage >= 90 || parent.MemoryUsage >= 92 {
						pSev = "warning"
						l4.Status = biz.LayerStatusAnomaly
					}
					l4.Facts = append(l4.Facts, biz.EvidenceFact{
						Layer:    biz.LayerL4InfraNode,
						Category: "虚拟化物理母机状态",
						Severity: pSev,
						Title:    fmt.Sprintf("所属虚拟化宿主机 %s (%s): 状态=%s, CPU=%.1f%%, 内存=%.1f%%", parent.Name, parent.IP, parent.CollectStatus, parent.CPUUsage, parent.MemoryUsage),
					})
					topo = append(topo, biz.TopologyNode{
						Role:     "hypervisor",
						ID:       fmt.Sprintf("host:%d", parent.ID),
						Name:     parent.Name,
						Subtitle: "虚拟化母机 · " + parent.IP,
						Status:   mapSevToNodeStatus(pSev),
						Layer:    biz.LayerL4InfraNode,
					})
				}
			}
		}

		topoStatus := "healthy"
		if hostAnom {
			topoStatus = "warning"
		}
		topo = append(topo, biz.TopologyNode{
			Role:     "asset_host",
			ID:       fmt.Sprintf("host:%d", targetHost.ID),
			Name:     targetHost.Name,
			Subtitle: map[bool]string{true: targetHost.IP, false: "节点宿主机"}[canReadHostDetail],
			Status:   topoStatus,
			Layer:    biz.LayerL4InfraNode,
		})

		// L5 NIC drop/error & Site Gateway check
		dropRate := valOrZero(promSum.NetDropRatePeak)
		errRate := valOrZero(promSum.NetErrRatePeak)
		nicSev := "normal"
		if dropRate > 1 || errRate > 0.5 {
			nicSev = "warning"
			l5.Status = biz.LayerStatusAnomaly
		}
		l5.Facts = append(l5.Facts, biz.EvidenceFact{
			Layer:    biz.LayerL5NetDep,
			Category: "宿主机网卡传输质量",
			Severity: nicSev,
			Title:    fmt.Sprintf("宿主机主网卡丢包率 %.2f pkt/s，错包率 %.2f pkt/s", dropRate, errRate),
		})

		if targetHost.AgentSiteGatewayID > 0 && db != nil {
			var gw assetbiz.AgentSiteGateway
			if db.WithContext(ctx).Where("id = ?", targetHost.AgentSiteGatewayID).Limit(1).Find(&gw).Error == nil && gw.ID != 0 {
				gwOnline := gw.Online(time.Now())
				gwSev := "normal"
				if !gwOnline {
					gwSev = "critical"
					l5.Status = biz.LayerStatusAnomaly
				}
				l5.Facts = append(l5.Facts, biz.EvidenceFact{
					Layer:    biz.LayerL5NetDep,
					Category: "跨网段站点网关链路",
					Severity: gwSev,
					Title:    fmt.Sprintf("归属站点网关 [%s] 在线=%v (版本=%s)", gw.Name, gwOnline, gw.Version),
				})
			}
		}
	} else if len(l4.Facts) == 0 {
		l4.Status = biz.LayerStatusNotConfigured
		l4.Headline = "未在资产库匹配到对应 IP 的纳管宿主机"
	}

	if l4.Headline == "" {
		if l4.Status == biz.LayerStatusAnomaly {
			for _, f := range l4.Facts {
				if f.Severity == "critical" || f.Severity == "warning" {
					l4.Headline = f.Title
					break
				}
			}
		} else if len(l4.Facts) > 0 {
			l4.Headline = "所在节点与宿主机 CPU、内存、磁盘及 IO 指标已核查正常，排除资源瓶颈"
		}
	}

	// L5 & L4: APM External Middleware Asset Penetration (LinkedHost telemetry + LinkedDatabase live slow SQL/locks)
	if nodeLink != nil && len(nodeLink.APMDownstreamTargets) > 0 && db != nil {
		primaryHostID := uint(0)
		if targetHost != nil {
			primaryHostID = targetHost.ID
		}
		extL4, extL5, extActions := penetrateAPMExternalAssets(ctx, db, actor, nodeLink.APMDownstreamTargets, primaryHostID, windowStart, windowEnd)
		if len(extL4) > 0 {
			l4.Facts = append(l4.Facts, extL4...)
			for _, f := range extL4 {
				if f.Severity == "critical" || f.Severity == "warning" {
					l4.Status = biz.LayerStatusAnomaly
					l4.Headline = f.Title
					break
				}
			}
			if l4.Status == biz.LayerStatusNotConfigured {
				l4.Status = biz.LayerStatusHealthy
				l4.Headline = extL4[0].Title
			}
		}
		l5.Facts = append(l5.Facts, extL5...)
		actions = append(actions, extActions...)
	}

	// L5: Smart Downstream Endpoint Collision against `database_instances` & `hosts`!
	if nodeLink != nil && len(nodeLink.CandidateEndpoints) > 0 && db != nil {
		depFacts, depNodes := crossCheckCandidateEndpoints(ctx, db, nodeLink.CandidateEndpoints)
		l5.Facts = append(l5.Facts, depFacts...)
		topo = append(topo, depNodes...)
	}

	for _, f := range l5.Facts {
		if f.Severity == "critical" || f.Severity == "warning" {
			l5.Status = biz.LayerStatusAnomaly
			if l5.Headline == "" {
				l5.Headline = f.Title
			}
		}
	}
	if l5.Headline == "" {
		if len(l5.Facts) > 0 {
			l5.Headline = "网络传输与已识别下游依赖端点对账正常"
		} else {
			l5.Headline = "未检测到网卡丢包或下游连接拒绝信号"
		}
	}

	elapsed := time.Since(tStart).Milliseconds()
	l4.DurationMs = elapsed
	l5.DurationMs = elapsed
	return l4, l5, topo, actions
}

func crossCheckCandidateEndpoints(ctx context.Context, db *gorm.DB, endpoints []string) ([]biz.EvidenceFact, []biz.TopologyNode) {
	var facts []biz.EvidenceFact
	var nodes []biz.TopologyNode

	var allDBs []dbbiz.DatabaseInstance
	_ = db.WithContext(ctx).Select("id, name, db_type, host, port, status").Where("deleted_at IS NULL").Find(&allDBs).Error

	for _, ep := range endpoints {
		h, pStr, err := net.SplitHostPort(ep)
		if err != nil {
			continue
		}
		portNum, _ := strconv.Atoi(pStr)
		matchedDB := false
		for _, inst := range allDBs {
			if strings.EqualFold(inst.Host, h) && inst.Port == portNum {
				matchedDB = true
				sev := "normal"
				st := "healthy"
				if inst.Status != dbbiz.DatabaseInstanceStatusEnabled {
					sev = "warning"
					st = "warning"
				}
				facts = append(facts, biz.EvidenceFact{
					Layer:    biz.LayerL5NetDep,
					Category: "下游数据库资产对账",
					Severity: sev,
					Title:    fmt.Sprintf("报错/配置涉及端点 %s 匹配平台纳管 %s 实例 [%s]，平台登记状态=%s", ep, strings.ToUpper(inst.DBType), inst.Name, inst.Status),
				})
				nodes = append(nodes, biz.TopologyNode{
					Role:     "downstream_db",
					ID:       fmt.Sprintf("db:%d", inst.ID),
					Name:     inst.Name,
					Subtitle: fmt.Sprintf("%s · %s", strings.ToUpper(inst.DBType), ep),
					Status:   st,
					Layer:    biz.LayerL5NetDep,
				})
				break
			}
		}
		if !matchedDB && net.ParseIP(h) != nil && (portNum == 3306 || portNum == 5432 || portNum == 6379 || portNum == 1433 || portNum == 27017 || portNum == 9200) {
			// Check if another DB instance on the same /24 subnet & same port exists in OpsCenter!
			ipParts := strings.Split(h, ".")
			prefix24 := ""
			if len(ipParts) == 4 {
				prefix24 = strings.Join(ipParts[:3], ".") + "."
			}
			var hints []string
			for _, inst := range allDBs {
				if inst.Port == portNum && prefix24 != "" && strings.HasPrefix(inst.Host, prefix24) {
					hints = append(hints, fmt.Sprintf("%s(%s:%d)", inst.Name, inst.Host, inst.Port))
				}
			}
			hintText := "平台资产库中不存在该 IP:Port 的数据库实例"
			if len(hints) > 0 {
				hintText += fmt.Sprintf("（同网段真实已纳管同端口实例为: %s，高度疑似连接地址配置有误！）", strings.Join(hints, ", "))
			}
			facts = append(facts, biz.EvidenceFact{
				Layer:    biz.LayerL5NetDep,
				Category: "下游依赖资产碰撞预警",
				Severity: "warning",
				Title:    fmt.Sprintf("目标端点 %s 对账结果：%s", ep, hintText),
			})
			nodes = append(nodes, biz.TopologyNode{
				Role:     "downstream_db",
				ID:       "ep:" + ep,
				Name:     ep,
				Subtitle: "资产库未登记该地址",
				Status:   "critical",
				Layer:    biz.LayerL5NetDep,
			})
		}
	}
	return facts, nodes
}

// ============================================================================
// Host Incident & Alert Scene Full-Chain Collector
// ============================================================================

func collectHostIncidentContext(
	ctx context.Context,
	db *gorm.DB,
	actor biz.ActorContext,
	target biz.DiagnosisTarget,
	windowStart, windowEnd time.Time,
) (*biz.ContextBundle, error) {
	if target.HostID == 0 && target.IncidentID > 0 {
		var inc alertIncidentRow
		if db.WithContext(ctx).Table("alert_incidents").Where("id = ?", target.IncidentID).Limit(1).Find(&inc).Error == nil && inc.HostID > 0 {
			target.HostID = inc.HostID
		}
	}
	if target.HostID == 0 {
		return nil, errors.New("缺少目标主机 ID")
	}
	if !actor.CanReadHost(target.HostID) {
		return nil, errors.New("当前账号无该主机的查看权限")
	}

	var host assetbiz.Host
	if err := db.WithContext(ctx).Where("id = ? AND deleted_at IS NULL", target.HostID).Limit(1).Find(&host).Error; err != nil || host.ID == 0 {
		return nil, errors.New("目标主机不存在")
	}

	b := &biz.ContextBundle{
		Scenario:      biz.ScenarioHostIncident,
		ScenarioLabel: biz.ScenarioLabel(biz.ScenarioHostIncident),
		TargetKey:     biz.TargetKey(target),
		TargetScope:   biz.TargetScopeKey(target),
		SubjectTitle:  fmt.Sprintf("主机 · %s (%s)", host.Name, host.IP),
		SubjectStatus: "healthy",
		SubjectMeta: map[string]string{
			"主机名称": host.Name,
			"IP地址": host.IP,
			"操作系统": nonEmptyVal(host.OS, host.OSType),
			"采集方式": host.ManagementMode,
			"采集状态": host.CollectStatus,
		},
		QuickActions: []biz.ActionLink{
			{Type: "webssh", Label: "直连主机 WebSSH", HostID: host.ID, HostName: host.Name, HostIP: host.IP},
			{Type: "host_detail", Label: "打开主机详情", RoutePath: fmt.Sprintf("/asset/hosts?hostId=%d", host.ID), HostID: host.ID},
		},
		WindowStart: windowStart,
		WindowEnd:   windowEnd,
	}

	// L1: Active Alerts + First-Scene Frozen Snapshots (`aiops_scene_snapshots`)
	tL1 := time.Now()
	l1 := biz.LayerSummary{Key: biz.LayerL1Instance, Title: biz.LayerTitle(biz.LayerL1Instance), Status: biz.LayerStatusHealthy}
	var candidateTexts []string

	var activeAlerts []alertIncidentRow
	_ = db.WithContext(ctx).Table("alert_incidents").
		Where(
			"host_id = ? AND ((status = 'firing' AND rule_id IN (SELECT id FROM host_alert_rules WHERE enabled = ?)) OR (status <> 'firing' AND updated_at >= ?))",
			host.ID, true, windowStart,
		).
		Order("status ASC, updated_at DESC").Limit(10).Find(&activeAlerts).Error
	for _, a := range activeAlerts {
		sev := "warning"
		if a.Status == "firing" {
			l1.Status = biz.LayerStatusAnomaly
			if a.Severity == "critical" {
				sev = "critical"
				b.SubjectStatus = "critical"
			} else if b.SubjectStatus == "healthy" {
				b.SubjectStatus = "warning"
			}
		} else {
			sev = "info"
		}
		ts := a.UpdatedAt.Local().Format("15:04:05")
		if a.StartsAt != nil {
			ts = a.StartsAt.Local().Format("15:04:05")
		}
		candidateTexts = append(candidateTexts, a.Summary)
		l1.Facts = append(l1.Facts, biz.EvidenceFact{
			Layer:     biz.LayerL1Instance,
			Timestamp: ts,
			Category:  fmt.Sprintf("主机告警(%s)", a.Status),
			Severity:  sev,
			Title:     fmt.Sprintf("[%s] %s", strings.ToUpper(a.Severity), nonEmptyVal(a.Summary, a.Metric+" 阈值告警")),
		})
	}

	// Load First-Scene Frozen Snapshots
	var snaps []biz.SceneSnapshot
	snapQuery := db.WithContext(ctx).Where("host_id = ?", host.ID)
	if target.OccurrenceKey != "" {
		snapQuery = snapQuery.Where("occurrence_key = ? OR trigger_at >= ?", target.OccurrenceKey, windowStart)
	} else {
		snapQuery = snapQuery.Where("trigger_at >= ?", windowStart.Add(-2*time.Hour))
	}
	_ = snapQuery.Order("trigger_at DESC").Limit(2).Find(&snaps).Error
	for _, sn := range snaps {
		var pl biz.SceneSnapshotPayload
		if json.Unmarshal([]byte(sn.PayloadJSON), &pl) != nil {
			continue
		}
		lagNote := "实时定格"
		if sn.LagSeconds != nil {
			if *sn.LagSeconds < 0 {
				lagNote = fmt.Sprintf("告警触发前 %d 秒采样快照", -*sn.LagSeconds)
			} else {
				lagNote = fmt.Sprintf("告警触发后 %d 秒采样快照", *sn.LagSeconds)
			}
		}
		var detailLines []string
		for _, pr := range pl.TopProcesses {
			detailLines = append(detailLines, fmt.Sprintf("PID=%d %-18s CPU=%.1f%% MEM=%.1f%% R=%dB W=%dB %s",
				pr.PID, pr.Name, pr.CPUPercent, pr.MemoryPercent, pr.ReadBytes, pr.WriteBytes, pr.Command))
		}
		l1.Status = biz.LayerStatusAnomaly
		l1.Facts = append(l1.Facts, biz.EvidenceFact{
			Layer:       biz.LayerL1Instance,
			Timestamp:   sn.TriggerAt.Local().Format("15:04:05"),
			Category:    "第一现场定格快照(" + sn.CaptureStage + ")",
			Severity:    "warning",
			Title:       fmt.Sprintf("已保存故障第一现场 (%s): %s 当前值 %s (阈值 %.1f)", lagNote, pl.MetricLabel, pl.ValueText, pl.Threshold),
			DetailBlock: strings.Join(detailLines, "\n"),
			BlockLang:   "text",
		})
	}
	if len(l1.Facts) == 0 {
		if host.CollectStatus == assetbiz.CollectStatusOffline {
			l1.Status = biz.LayerStatusAnomaly
			b.SubjectStatus = "critical"
			l1.Headline = fmt.Sprintf("主机当前采集离线 (最近错误: %s)", nonEmptyVal(host.AgentLastError, host.CollectError))
			l1.Facts = append(l1.Facts, biz.EvidenceFact{Layer: biz.LayerL1Instance, Category: "主机连通状态", Severity: "critical", Title: l1.Headline})
		} else {
			l1.Headline = "当前无活跃主机阈值告警，实例在线"
			l1.Facts = append(l1.Facts, biz.EvidenceFact{Layer: biz.LayerL1Instance, Category: "告警基线", Severity: "normal", Title: l1.Headline})
		}
	} else {
		l1.Headline = l1.Facts[0].Title
	}
	l1.DurationMs = time.Since(tL1).Milliseconds()

	// L2: Pre-Incident 30~45m Change & Human Activity Timeline (SSH Sessions + Risk Commands with .cast replay jump + Tasks)
	tL2 := time.Now()
	l2 := collectHostChangesL2(ctx, db, actor, host.ID, host.IP, windowStart, windowEnd)
	l2.DurationMs = time.Since(tL2).Milliseconds()

	// L3: Host Application Log Errors (Loki + Log Alerts)
	tL3 := time.Now()
	l3 := biz.LayerSummary{Key: biz.LayerL3LogTrace, Title: biz.LayerTitle(biz.LayerL3LogTrace), Status: biz.LayerStatusHealthy}
	var logIncs []appLogIncidentRow
	_ = db.WithContext(ctx).Table("application_log_incidents").
		Where("host_id = ? AND (status = 'firing' OR started_at >= ?)", host.ID, windowStart).
		Order("started_at DESC").Limit(5).Find(&logIncs).Error
	for _, li := range logIncs {
		l3.Status = biz.LayerStatusAnomaly
		if b.SubjectStatus == "healthy" {
			b.SubjectStatus = "warning"
		}
		l3.Facts = append(l3.Facts, biz.EvidenceFact{
			Layer:     biz.LayerL3LogTrace,
			Timestamp: li.StartedAt.Local().Format("15:04:05"),
			Category:  "应用日志告警",
			Severity:  "warning",
			Title:     fmt.Sprintf("应用 [%s] 触发日志规则 [%s] (%s)", li.Application, li.RuleName, li.Status),
		})
	}
	if mon := biz.GetMonitorProvider(); mon != nil {
		srcCnt, errLines := mon.QueryHostAppLogErrors(ctx, host.ID, windowStart, windowEnd, 12)
		if len(errLines) > 0 {
			l3.Status = biz.LayerStatusAnomaly
			joined := strings.Join(errLines, "\n")
			candidateTexts = append(candidateTexts, joined)
			l3.Facts = append(l3.Facts, biz.EvidenceFact{
				Layer:       biz.LayerL3LogTrace,
				Category:    "Loki应用错误日志样本",
				Severity:    "warning",
				Title:       fmt.Sprintf("主机关联 %d 个日志源，窗口期内检索到 %d 条错误/异常日志", srcCnt, len(errLines)),
				DetailBlock: joined,
				BlockLang:   "log",
			})
		} else if srcCnt > 0 {
			l3.Facts = append(l3.Facts, biz.EvidenceFact{
				Layer:    biz.LayerL3LogTrace,
				Category: "Loki日志核查",
				Severity: "normal",
				Title:    fmt.Sprintf("已核查该主机关联的 %d 个应用日志源，窗口期内无 ERROR/Exception 异常", srcCnt),
			})
		} else if len(l3.Facts) == 0 {
			l3.Status = biz.LayerStatusNotConfigured
			l3.Headline = "该主机尚未绑定应用日志源"
		}
	}
	if l3.Headline == "" {
		if len(l3.Facts) > 0 {
			l3.Headline = l3.Facts[0].Title
		} else {
			l3.Headline = "未发现应用日志异常"
		}
	}
	l3.DurationMs = time.Since(tL3).Milliseconds()

	// L4 & L5 via unified penetrator + Availability probe check
	var extraL5 []biz.EvidenceFact
	var availRows []availIncidentRow
	_ = db.WithContext(ctx).Table("availability_incidents").
		Where("(host_id = ? OR target LIKE ?) AND (status IN ('open','firing','down') OR started_at >= ?)", host.ID, "%"+host.IP+"%", windowStart).
		Order("started_at DESC").Limit(5).Find(&availRows).Error
	for _, av := range availRows {
		extraL5 = append(extraL5, biz.EvidenceFact{
			Layer:     biz.LayerL5NetDep,
			Timestamp: av.StartedAt.Local().Format("15:04:05"),
			Category:  "业务可用性拨测",
			Severity:  "critical",
			Title:     fmt.Sprintf("拨测任务 [%s] (%s) 异常: %s", av.MonitorName, av.Target, av.Reason),
		})
	}

	revFacts, revNodes, revActions := buildReverseAPMBlastRadiusFacts(ctx, actor, biz.ReverseAPMQuery{
		HostID:  host.ID,
		HostIPs: []string{host.IP, host.PrimaryPrivateIP},
	}, windowStart, windowEnd)
	extraL5 = append(extraL5, revFacts...)
	b.QuickActions = append(b.QuickActions, revActions...)

	nl := &biz.K8sNodeLink{CandidateEndpoints: biz.ExtractEndpoints(candidateTexts...)}
	l4, l5, topo, _ := penetrateHostAndDependencies(ctx, db, actor, nl, &host, extraL5, windowStart, windowEnd)
	b.TopologyChain = append(revNodes, topo...)
	b.Layers = []biz.LayerSummary{l1, l2, l3, l4, l5}
	return b, nil
}

func penetrateAPMExternalAssets(
	ctx context.Context,
	db *gorm.DB,
	actor biz.ActorContext,
	targets []biz.APMDownstreamTarget,
	alreadyInspectedHostID uint,
	windowStart, windowEnd time.Time,
) (l4Facts []biz.EvidenceFact, l5Facts []biz.EvidenceFact, actions []biz.ActionLink) {
	seenHost := map[uint]bool{}
	if alreadyInspectedHostID > 0 {
		seenHost[alreadyInspectedHostID] = true
	}
	seenDB := map[uint]bool{}

	for idx, dt := range targets {
		if idx >= 2 {
			break
		}
		disp := dt.DisplayName
		if dt.Alias != "" {
			disp = dt.Alias
		}
		if disp == "" {
			disp = dt.Canonical
		}

		// 1. Penetrate external middleware's linked Host if different from K8s worker node
		if dt.LinkedHostID > 0 && !seenHost[dt.LinkedHostID] && actor.CanReadHost(dt.LinkedHostID) {
			seenHost[dt.LinkedHostID] = true
			var extHost assetbiz.Host
			if err := db.WithContext(ctx).Where("id = ? AND deleted_at IS NULL", dt.LinkedHostID).Limit(1).Find(&extHost).Error; err == nil && extHost.ID != 0 {
				var prom biz.HostPromMetricsSummary
				if mon := biz.GetMonitorProvider(); mon != nil {
					prom = mon.QueryHostPromSummary(ctx, extHost.ID, extHost.IP, windowStart, windowEnd)
				}
				cpu := extHost.CPUUsage
				if prom.CPUPercent != nil {
					cpu = *prom.CPUPercent
				}
				mem := extHost.MemoryUsage
				if prom.MemPercent != nil {
					mem = *prom.MemPercent
				}
				disk := extHost.DiskUsage
				if prom.DiskPercent != nil {
					disk = *prom.DiskPercent
				}
				ioAwait := valOrZero(prom.DiskIOAwaitPeak)
				sev := "normal"
				if extHost.CollectStatus == assetbiz.CollectStatusOffline || cpu >= 90 || mem >= 90 || disk >= 90 || ioAwait >= 40 {
					sev = "critical"
				} else if cpu >= 80 || mem >= 82 || disk >= 82 || ioAwait >= 18 {
					sev = "warning"
				}
				l4Facts = append(l4Facts, biz.EvidenceFact{
					Layer:    biz.LayerL4InfraNode,
					Category: "外部中间件承载宿主机穿透",
					Severity: sev,
					Title: fmt.Sprintf("外部依赖 [%s] 所在宿主机 %s (%s): 状态=%s, CPU=%.1f%%, 内存=%.1f%%, 磁盘=%.1f%%, 峰值IO等待=%.1fms",
						disp, extHost.Name, extHost.IP, extHost.CollectStatus, cpu, mem, disk, ioAwait),
					JumpLink: &biz.ActionLink{
						Type:      "host_detail",
						Label:     "查看依赖宿主机监控",
						RoutePath: fmt.Sprintf("/monitor/hosts?hostId=%d", extHost.ID),
						HostID:    extHost.ID,
						HostName:  extHost.Name,
						HostIP:    extHost.IP,
					},
				})
				actions = append(actions, biz.ActionLink{
					Type:      "host_detail",
					Label:     "外部依赖主机 · " + extHost.Name,
					RoutePath: fmt.Sprintf("/monitor/hosts?hostId=%d", extHost.ID),
					HostID:    extHost.ID,
					HostName:  extHost.Name,
					HostIP:    extHost.IP,
				})
			}
		}

		// 2. Penetrate external middleware's linked DatabaseInstance for live lock waits & slow SQL!
		if (actor.IsPlatformAdmin || actor.CanDatabaseDiag) && len(dt.LinkedDBIDs) > 0 {
			dbProv := biz.GetDatabaseProvider()
			if dbProv == nil {
				continue
			}
			for _, dbID := range dt.LinkedDBIDs {
				if dbID == 0 || seenDB[dbID] || len(seenDB) >= 2 {
					continue
				}
				seenDB[dbID] = true
				var inst dbbiz.DatabaseInstance
				if err := db.WithContext(ctx).Where("id = ? AND deleted_at IS NULL", dbID).Limit(1).Find(&inst).Error; err != nil || inst.ID == 0 {
					continue
				}
				liveEv, evErr := dbProv.CollectLiveDatabaseEvidence(ctx, actor, inst.ID)
				if evErr != nil {
					continue
				}
				sev := "normal"
				var detailParts []string
				if len(liveEv.LockWaits) > 0 {
					sev = "critical"
					detailParts = append(detailParts, "[活跃锁阻塞与长事务]:\n"+strings.Join(liveEv.LockWaits, "\n"))
				}
				if len(liveEv.SlowQueries) > 0 {
					if sev == "normal" {
						sev = "warning"
					}
					maxSlow := len(liveEv.SlowQueries)
					if maxSlow > 4 {
						maxSlow = 4
					}
					detailParts = append(detailParts, "[Top 参数化慢 SQL]:\n"+strings.Join(liveEv.SlowQueries[:maxSlow], "\n"))
				}
				l5Facts = append(l5Facts, biz.EvidenceFact{
					Layer:       biz.LayerL5NetDep,
					Category:    "外部关联数据库实时现场穿透",
					Severity:    sev,
					Title:       fmt.Sprintf("外部依赖 [%s] 关联 %s 实例 [%s] 实时采样：活跃会话=%d，锁等待=%d，Top慢SQL=%d", disp, strings.ToUpper(inst.DBType), inst.Name, liveEv.ActiveConns, len(liveEv.LockWaits), len(liveEv.SlowQueries)),
					DetailBlock: strings.Join(detailParts, "\n\n"),
					BlockLang:   "sql",
					Metrics:     liveEv.MetricsCards,
					JumpLink: &biz.ActionLink{
						Type:      "database_workbench",
						Label:     "打开数据库诊断台",
						RoutePath: fmt.Sprintf("/asset/databases?instanceId=%d&tab=diagnosis", inst.ID),
					},
				})
				actions = append(actions, biz.ActionLink{
					Type:      "database_workbench",
					Label:     "关联数据库 · " + inst.Name,
					RoutePath: fmt.Sprintf("/asset/databases?instanceId=%d&tab=diagnosis", inst.ID),
				})
			}
		}
	}
	return
}

func buildReverseAPMBlastRadiusFacts(
	ctx context.Context,
	actor biz.ActorContext,
	query biz.ReverseAPMQuery,
	start, end time.Time,
) (facts []biz.EvidenceFact, nodes []biz.TopologyNode, actions []biz.ActionLink) {
	k8sProv := biz.GetKubernetesProvider()
	if k8sProv == nil {
		return nil, nil, nil
	}
	hits, err := k8sProv.FindReverseAPMCallers(ctx, actor, query, start, end)
	if err != nil || len(hits) == 0 {
		return nil, nil, nil
	}
	for idx, hit := range hits {
		if idx >= 4 {
			break
		}
		sev := "info"
		nodeSt := "healthy"
		if hit.MaxErrorRate >= 5.0 {
			sev, nodeSt = "critical", "critical"
		} else if hit.MaxErrorRate > 0 || hit.MaxP95Ms >= 1000 {
			sev, nodeSt = "warning", "warning"
		}
		var lines []string
		for _, c := range hit.Callers {
			p95Txt := "-"
			if c.P95Ms != nil {
				p95Txt = fmt.Sprintf("%.1fms", *c.P95Ms)
			}
			lines = append(lines, fmt.Sprintf("K8s调用方=%-26s | 请求=%.0f (%.2f RPM) | 失败=%.0f (%.2f%%) | P95=%s",
				c.ServiceName, c.Requests, c.RPM, c.FailedRequests, c.ErrorRate, p95Txt))
		}
		route := fmt.Sprintf("/kubernetes/tracing?clusterId=%d&namespace=%s&mode=services&apmView=topology",
			hit.ClusterID, hit.Namespace)
		link := biz.ActionLink{
			Type:      "k8s_tracing",
			Label:     fmt.Sprintf("查看 %s/%s 调用拓扑", hit.ClusterName, hit.Namespace),
			RoutePath: route,
			ClusterID: hit.ClusterID,
			Namespace: hit.Namespace,
		}
		facts = append(facts, biz.EvidenceFact{
			Layer:       biz.LayerL5NetDep,
			Category:    "上游K8s业务调用爆炸半径(APM)",
			Severity:    sev,
			Title:       fmt.Sprintf("集群 [%s/%s] 中有 %d 个 K8s 微服务正通过链路调用 [%s]（总计 %.2f RPM，最高错误率 %.2f%%，峰值 P95=%.1fms）", hit.ClusterName, hit.Namespace, len(hit.Callers), hit.DisplayName, hit.TotalRPM, hit.MaxErrorRate, hit.MaxP95Ms),
			DetailBlock: strings.Join(lines, "\n"),
			BlockLang:   "text",
			JumpLink:    &link,
		})
		if idx == 0 {
			actions = append(actions, link)
		}
		for cIdx, c := range hit.Callers {
			if cIdx >= 2 || len(nodes) >= 3 {
				break
			}
			nodes = append(nodes, biz.TopologyNode{
				Role:     "upstream",
				ID:       fmt.Sprintf("k8s-caller:%d:%s:%s", hit.ClusterID, hit.Namespace, c.ServiceName),
				Name:     c.ServiceName,
				Subtitle: fmt.Sprintf("K8s %s · %.1f RPM · 错 %.1f%%", hit.Namespace, c.RPM, c.ErrorRate),
				Status:   nodeSt,
				Layer:    biz.LayerL5NetDep,
				Action:   &link,
			})
		}
	}
	return
}

func collectHostChangesL2(ctx context.Context, db *gorm.DB, actor biz.ActorContext, hostID uint, hostIP string, start, end time.Time) biz.LayerSummary {
	l2 := biz.LayerSummary{Key: biz.LayerL2Change, Title: biz.LayerTitle(biz.LayerL2Change), Status: biz.LayerStatusHealthy}
	if db == nil {
		return l2
	}

	// 1. SSH Terminal Sessions & High-Risk Command Events (with exact .cast replay offset!)
	var sessions []assetbiz.TerminalSession
	_ = db.WithContext(ctx).
		Where("host_id = ? AND created_at <= ? AND (ended_at IS NULL OR ended_at >= ? OR created_at >= ?)", hostID, end, start, start).
		Order("created_at DESC").Limit(6).Find(&sessions).Error

	sessionStartByID := map[uint]time.Time{}
	for _, s := range sessions {
		st := s.CreatedAt
		if s.StartedAt != nil && !s.StartedAt.IsZero() {
			st = *s.StartedAt
		}
		sessionStartByID[s.ID] = st
	}

	var riskEvents []assetbiz.TerminalCommandEvent
	_ = db.WithContext(ctx).
		Where("host_id = ? AND executed_at >= ? AND executed_at <= ?", hostID, start, end).
		Order("executed_at DESC").Limit(8).Find(&riskEvents).Error

	for _, ev := range riskEvents {
		l2.Status = biz.LayerStatusAnomaly
		if actor.CanTerminalAudit || actor.IsPlatformAdmin {
			offset := 0
			if st, ok := sessionStartByID[ev.SessionID]; ok {
				offset = int(ev.ExecutedAt.Sub(st).Seconds()) - 5
				if offset < 0 {
					offset = 0
				}
			}
			l2.Facts = append(l2.Facts, biz.EvidenceFact{
				Layer:       biz.LayerL2Change,
				Timestamp:   ev.ExecutedAt.Local().Format("15:04:05"),
				Category:    "SSH风险命令审计",
				Severity:    "warning",
				Title:       fmt.Sprintf("会话#%d 用户 %s 触发 [%s] 规则 (%s风险) — 时间重合线索，需结合上下文核实", ev.SessionID, ev.Username, ev.RuleName, ev.RiskLevel),
				DetailBlock: "$ " + biz.SafeTruncateUTF8(biz.RedactText(ev.CommandText), 240),
				BlockLang:   "text",
				JumpLink: &biz.ActionLink{
					Type:          "terminal_replay",
					Label:         fmt.Sprintf("回放录屏 (%02d:%02d)", offset/60, offset%60),
					RoutePath:     fmt.Sprintf("/asset/terminal-audit?sessionId=%d&offset=%d", ev.SessionID, offset),
					SessionID:     ev.SessionID,
					OffsetSeconds: offset,
				},
			})
		} else {
			l2.Facts = append(l2.Facts, biz.EvidenceFact{
				Layer:     biz.LayerL2Change,
				Timestamp: ev.ExecutedAt.Local().Format("15:04:05"),
				Category:  "终端变更线索(脱敏)",
				Severity:  "warning",
				Title:     "该时段主机存在命中风险规则的终端维护活动（命令详情与录屏受会话审计权限保护）",
			})
		}
	}

	if len(riskEvents) == 0 && len(sessions) > 0 {
		s := sessions[0]
		ts := sessionStartByID[s.ID].Local().Format("15:04:05")
		if actor.CanTerminalAudit || actor.IsPlatformAdmin {
			l2.Facts = append(l2.Facts, biz.EvidenceFact{
				Layer:     biz.LayerL2Change,
				Timestamp: ts,
				Category:  "同期SSH登录活动",
				Severity:  "info",
				Title:     fmt.Sprintf("同期存在 %d 次 SSH 登录会话（最近一次：用户 %s，状态 %s，未命中高危命令规则）", len(sessions), s.Username, s.Status),
			})
		} else {
			l2.Facts = append(l2.Facts, biz.EvidenceFact{
				Layer:     biz.LayerL2Change,
				Timestamp: ts,
				Category:  "同期SSH登录活动",
				Severity:  "info",
				Title:     fmt.Sprintf("同期存在 %d 次授权 SSH 维护会话（未命中高危命令规则）", len(sessions)),
			})
		}
	}

	// 2. Task Center executions targeting this host
	var jobs []jobTaskRow
	_ = db.WithContext(ctx).Table("job_tasks").
		Where("created_at >= ? AND created_at <= ? AND deleted_at IS NULL", start, end).
		Order("id DESC").Limit(25).Find(&jobs).Error
	hostIDToken1 := fmt.Sprintf("%d", hostID)
	for _, j := range jobs {
		if strings.Contains(j.TargetHosts, hostIDToken1) || (hostIP != "" && strings.Contains(j.TargetHosts, hostIP)) {
			l2.Status = biz.LayerStatusAnomaly
			l2.Facts = append(l2.Facts, biz.EvidenceFact{
				Layer:     biz.LayerL2Change,
				Timestamp: j.CreatedAt.Local().Format("15:04:05"),
				Category:  "任务中心作业执行",
				Severity:  "warning",
				Title:     fmt.Sprintf("故障时间窗内执行了平台任务 [%s] (类型=%s, 状态=%s)", j.Name, j.TaskType, j.Status),
			})
		}
	}

	if len(l2.Facts) == 0 {
		l2.Headline = fmt.Sprintf("故障前 %d 分钟至当前未检测到 SSH 维护会话、风险命令或平台任务变更", int(end.Sub(start).Minutes()))
		l2.Facts = append(l2.Facts, biz.EvidenceFact{
			Layer:    biz.LayerL2Change,
			Category: "变更基线核查",
			Severity: "normal",
			Title:    l2.Headline,
		})
	} else {
		l2.Headline = l2.Facts[0].Title
	}
	return l2
}

// ============================================================================
// Site Gateway Topology Scenario Collector
// ============================================================================

func collectSiteTopologyContext(
	ctx context.Context,
	db *gorm.DB,
	actor biz.ActorContext,
	target biz.DiagnosisTarget,
	windowStart, windowEnd time.Time,
) (*biz.ContextBundle, error) {
	if target.SiteGatewayID == 0 {
		return nil, errors.New("缺少站点网关 ID")
	}
	var gw assetbiz.AgentSiteGateway
	if err := db.WithContext(ctx).Where("id = ?", target.SiteGatewayID).Limit(1).Find(&gw).Error; err != nil || gw.ID == 0 {
		return nil, errors.New("站点网关不存在")
	}

	now := time.Now()
	gwOnline := gw.Online(now)
	var siteHosts []assetbiz.Host
	_ = db.WithContext(ctx).Where("agent_site_gateway_id = ? AND deleted_at IS NULL", gw.ID).Find(&siteHosts).Error

	visibleHosts := make([]assetbiz.Host, 0, len(siteHosts))
	for _, h := range siteHosts {
		if actor.CanReadHost(h.ID) {
			visibleHosts = append(visibleHosts, h)
		}
	}
	if len(siteHosts) > 0 && len(visibleHosts) == 0 && !actor.IsPlatformAdmin {
		return nil, errors.New("当前账号无该站点下辖主机的查看权限")
	}

	st := "healthy"
	if !gwOnline {
		st = "critical"
	}
	b := &biz.ContextBundle{
		Scenario:      biz.ScenarioSiteTopology,
		ScenarioLabel: biz.ScenarioLabel(biz.ScenarioSiteTopology),
		TargetKey:     biz.TargetKey(target),
		TargetScope:   biz.TargetScopeKey(target),
		SubjectTitle:  fmt.Sprintf("跨网段站点网关 · %s", gw.Name),
		SubjectStatus: st,
		SubjectMeta: map[string]string{
			"站点名称":   gw.Name,
			"站点地址":   gw.URL,
			"网关版本":   nonEmptyVal(gw.Version, "未知"),
			"网关状态":   map[bool]string{true: "在线", false: "离线"}[gwOnline],
			"纳管主机数": strconv.Itoa(len(visibleHosts)),
		},
		WindowStart: windowStart,
		WindowEnd:   windowEnd,
	}

	onlineAgents, staleAgents := 0, 0
	var staleNames []string
	var hostIDs []uint
	for _, h := range visibleHosts {
		hostIDs = append(hostIDs, h.ID)
		if h.AgentLastReportAt != nil && now.Sub(*h.AgentLastReportAt) <= 4*time.Minute {
			onlineAgents++
		} else if h.ManagementMode == assetbiz.ManagementModeAgent || h.AgentID != "" {
			staleAgents++
			staleNames = append(staleNames, fmt.Sprintf("%s(%s)", h.Name, h.IP))
		}
	}
	if staleAgents > 0 && b.SubjectStatus == "healthy" {
		b.SubjectStatus = "warning"
	}

	l1 := biz.LayerSummary{
		Key:    biz.LayerL1Instance,
		Title:  biz.LayerTitle(biz.LayerL1Instance),
		Status: map[bool]biz.LayerCollectionStatus{true: biz.LayerStatusAnomaly, false: biz.LayerStatusHealthy}[!gwOnline || staleAgents > 0],
	}
	lastSeenTxt := "无记录"
	if gw.LastSeenAt != nil {
		lastSeenTxt = gw.LastSeenAt.Local().Format("2006-01-02 15:04:05")
	}
	l1.Facts = append(l1.Facts, biz.EvidenceFact{
		Layer:    biz.LayerL1Instance,
		Category: "网关心跳与下辖Agent态势",
		Severity: map[bool]string{true: "critical", false: "normal"}[!gwOnline],
		Title:    fmt.Sprintf("网关 [%s] 在线=%v (最后心跳 %s)；下辖 Agent 上报正常 %d 台，上报超时/未恢复 %d 台", gw.Name, gwOnline, lastSeenTxt, onlineAgents, staleAgents),
	})
	if len(staleNames) > 0 {
		l1.Facts = append(l1.Facts, biz.EvidenceFact{
			Layer:       biz.LayerL1Instance,
			Category:    "未恢复/失联主机清单",
			Severity:    "warning",
			Title:       fmt.Sprintf("当前上报超时的站点主机 (%d 台)", len(staleNames)),
			DetailBlock: strings.Join(staleNames, "\n"),
			BlockLang:   "text",
		})
	}
	l1.Headline = l1.Facts[0].Title

	l2 := biz.LayerSummary{Key: biz.LayerL2Change, Title: biz.LayerTitle(biz.LayerL2Change), Status: biz.LayerStatusHealthy, Headline: "窗口期内未检测到网关配置禁用操作"}
	l2.Facts = append(l2.Facts, biz.EvidenceFact{Layer: biz.LayerL2Change, Category: "网关启用配置", Severity: "normal", Title: fmt.Sprintf("网关 Enabled=%v，创建时间 %s", gw.Enabled, gw.CreatedAt.Local().Format("2006-01-02"))})

	l3 := biz.LayerSummary{Key: biz.LayerL3LogTrace, Title: biz.LayerTitle(biz.LayerL3LogTrace), Status: biz.LayerStatusHealthy}
	if len(hostIDs) > 0 {
		var incs []alertIncidentRow
		_ = db.WithContext(ctx).Table("alert_incidents").
			Where(
				"host_id IN ? AND status = 'firing' AND rule_id IN (SELECT id FROM host_alert_rules WHERE enabled = ?)",
				hostIDs, true,
			).
			Order("updated_at DESC").Limit(15).Find(&incs).Error
		for _, inc := range incs {
			l3.Status = biz.LayerStatusAnomaly
			l3.Facts = append(l3.Facts, biz.EvidenceFact{
				Layer:    biz.LayerL3LogTrace,
				Category: "站点内并发独立告警",
				Severity: inc.Severity,
				Title:    fmt.Sprintf("主机#%d 活跃告警 [%s]: %s", inc.HostID, inc.Metric, inc.Summary),
			})
		}
	}
	if len(l3.Facts) == 0 {
		l3.Headline = "站点下辖主机当前无其他独立资源阈值告警"
		l3.Facts = append(l3.Facts, biz.EvidenceFact{Layer: biz.LayerL3LogTrace, Category: "站点独立告警核查", Severity: "normal", Title: l3.Headline})
	} else {
		l3.Headline = fmt.Sprintf("站点内同时存在 %d 条活跃主机告警，需区分链路中断与单机真实故障", len(l3.Facts))
	}

	var selfHost *assetbiz.Host
	if gw.SelfHostID != nil && actor.CanReadHost(*gw.SelfHostID) {
		var sh assetbiz.Host
		if db.WithContext(ctx).Where("id = ? AND deleted_at IS NULL", *gw.SelfHostID).Limit(1).Find(&sh).Error == nil && sh.ID != 0 {
			selfHost = &sh
		}
	}
	l4, l5, topo, actions := penetrateHostAndDependencies(ctx, db, actor, nil, selfHost, nil, windowStart, windowEnd)
	b.QuickActions = append(b.QuickActions, actions...)
	b.TopologyChain = append([]biz.TopologyNode{{
		Role:     "site_gateway",
		ID:       fmt.Sprintf("site:%d", gw.ID),
		Name:     gw.Name,
		Subtitle: gw.URL,
		Status:   st,
		Layer:    biz.LayerL1Instance,
	}}, topo...)
	b.Layers = []biz.LayerSummary{l1, l2, l3, l4, l5}
	return b, nil
}

// ============================================================================
// Task Failure & Host/Site Inspection Summary Collectors
// ============================================================================

func collectTaskFailureContext(
	ctx context.Context,
	db *gorm.DB,
	actor biz.ActorContext,
	target biz.DiagnosisTarget,
	windowStart, windowEnd time.Time,
) (*biz.ContextBundle, error) {
	if !actor.IsPlatformAdmin && !actor.CanViewTasks {
		return nil, errors.New("当前账号无任务执行记录访问权限")
	}
	if target.TaskID == 0 {
		return nil, errors.New("缺少任务记录 ID")
	}

	b := &biz.ContextBundle{
		Scenario:      biz.ScenarioTaskFailure,
		ScenarioLabel: biz.ScenarioLabel(biz.ScenarioTaskFailure),
		TargetKey:     biz.TargetKey(target),
		TargetScope:   biz.TargetScopeKey(target),
		SubjectStatus: "critical",
		SubjectMeta:   map[string]string{},
		WindowStart:   windowStart,
		WindowEnd:     windowEnd,
	}

	l1 := biz.LayerSummary{Key: biz.LayerL1Instance, Title: biz.LayerTitle(biz.LayerL1Instance), Status: biz.LayerStatusAnomaly}
	l2 := biz.LayerSummary{Key: biz.LayerL2Change, Title: biz.LayerTitle(biz.LayerL2Change), Status: biz.LayerStatusHealthy, Headline: "任务配置与调度属性核查"}
	l3 := biz.LayerSummary{Key: biz.LayerL3LogTrace, Title: biz.LayerTitle(biz.LayerL3LogTrace), Status: biz.LayerStatusAnomaly}
	var primaryHost *assetbiz.Host

	if strings.EqualFold(target.TaskType, "ansible") {
		var row ansibleTaskRow
		if err := db.WithContext(ctx).Table("ansible_tasks").Where("id = ? AND deleted_at IS NULL", target.TaskID).Limit(1).Find(&row).Error; err != nil || row.ID == 0 {
			return nil, errors.New("Ansible 任务不存在")
		}
		b.SubjectTitle = fmt.Sprintf("Ansible 任务 · %s", row.Name)
		b.SubjectMeta["任务类型"] = "Ansible Playbook"
		b.SubjectMeta["状态"] = row.Status
		l1.Headline = fmt.Sprintf("Ansible 任务 [%s] 执行状态=%s", row.Name, row.Status)
		l1.Facts = append(l1.Facts, biz.EvidenceFact{Layer: biz.LayerL1Instance, Category: "任务执行状态", Severity: "critical", Title: l1.Headline})
		l2.Facts = append(l2.Facts, biz.EvidenceFact{Layer: biz.LayerL2Change, Category: "目标清单摘要", Severity: "info", Title: "Inventory: " + biz.SafeTruncateUTF8(row.Inventory, 200)})
		snippet := biz.SafeTruncateUTF8(biz.RedactText(row.LastRunResult), 2800)
		l3.Headline = "已提取 Ansible Playbook 执行返回结果与失败节点报错输出"
		l3.Facts = append(l3.Facts, biz.EvidenceFact{Layer: biz.LayerL3LogTrace, Category: "Ansible执行报错输出", Severity: "critical", Title: l3.Headline, DetailBlock: nonEmptyVal(snippet, "无详细输出记录"), BlockLang: "log"})
	} else {
		var job jobTaskRow
		if err := db.WithContext(ctx).Table("job_tasks").Where("id = ? AND deleted_at IS NULL", target.TaskID).Limit(1).Find(&job).Error; err != nil || job.ID == 0 {
			return nil, errors.New("作业记录不存在")
		}
		b.SubjectTitle = fmt.Sprintf("作业执行 · %s", job.Name)
		b.SubjectMeta["任务类型"] = job.TaskType
		b.SubjectMeta["状态"] = job.Status
		l1.Headline = fmt.Sprintf("作业 [%s] (%s) 状态=%s：%s", job.Name, job.TaskType, job.Status, nonEmptyVal(job.ErrorMessage, "执行异常"))
		l1.Facts = append(l1.Facts, biz.EvidenceFact{Layer: biz.LayerL1Instance, Category: "作业状态", Severity: "critical", Title: l1.Headline})
		l2.Facts = append(l2.Facts, biz.EvidenceFact{Layer: biz.LayerL2Change, Category: "目标主机范围", Severity: "info", Title: "TargetHosts: " + biz.SafeTruncateUTF8(job.TargetHosts, 200)})

		stderrText, firstHostID := extractJobExecutionOutputs(job.Result, job.ErrorMessage)
		l3.Headline = "已提取失败主机 stdout / stderr 尾部报错与退出码"
		l3.Facts = append(l3.Facts, biz.EvidenceFact{
			Layer:       biz.LayerL3LogTrace,
			Category:    "目标机执行stderr/stdout",
			Severity:    "critical",
			Title:       l3.Headline,
			DetailBlock: stderrText,
			BlockLang:   "log",
		})
		if firstHostID > 0 && actor.CanReadHost(firstHostID) {
			var h assetbiz.Host
			if db.WithContext(ctx).Where("id = ? AND deleted_at IS NULL", firstHostID).Limit(1).Find(&h).Error == nil && h.ID != 0 {
				primaryHost = &h
			}
		}
	}

	l4, l5, topo, actions := penetrateHostAndDependencies(ctx, db, actor, nil, primaryHost, nil, windowStart, windowEnd)
	b.QuickActions = actions
	b.TopologyChain = topo
	b.Layers = []biz.LayerSummary{l1, l2, l3, l4, l5}
	return b, nil
}

func extractJobExecutionOutputs(resultJSON, errMsg string) (string, uint) {
	if strings.TrimSpace(resultJSON) == "" {
		return nonEmptyVal(biz.RedactText(errMsg), "无主机级输出记录"), 0
	}
	var arr []map[string]any
	if json.Unmarshal([]byte(resultJSON), &arr) == nil && len(arr) > 0 {
		var lines []string
		var firstHost uint
		for _, item := range arr {
			hid := uint(toFloat64(item["hostId"]))
			if firstHost == 0 && hid > 0 {
				firstHost = hid
			}
			hostLabel := fmt.Sprintf("Host#%d(%v)", hid, item["ip"])
			st := fmt.Sprintf("%v", item["status"])
			out := fmt.Sprintf("%v %v %v", item["error"], item["stderr"], item["output"])
			lines = append(lines, fmt.Sprintf("[%s 状态=%s] %s", hostLabel, st, biz.SafeTruncateUTF8(biz.RedactText(strings.TrimSpace(out)), 700)))
			if len(lines) >= 6 {
				break
			}
		}
		return strings.Join(lines, "\n"), firstHost
	}
	return biz.SafeTruncateUTF8(biz.RedactText(resultJSON+"\n"+errMsg), 2400), 0
}

func collectInspectionSummaryContext(
	ctx context.Context,
	db *gorm.DB,
	actor biz.ActorContext,
	target biz.DiagnosisTarget,
	windowStart, windowEnd time.Time,
) (*biz.ContextBundle, error) {
	if !actor.IsPlatformAdmin && !actor.CanHostInspection {
		return nil, errors.New("当前账号无主机巡检查看权限")
	}
	if target.InspectionID == 0 {
		return nil, errors.New("缺少巡检报告或批次 ID")
	}

	b := &biz.ContextBundle{
		Scenario:      biz.ScenarioInspectionSummary,
		ScenarioLabel: biz.ScenarioLabel(biz.ScenarioInspectionSummary),
		TargetKey:     biz.TargetKey(target),
		TargetScope:   biz.TargetScopeKey(target),
		SubjectStatus: "healthy",
		SubjectMeta:   map[string]string{},
		WindowStart:   windowStart,
		WindowEnd:     windowEnd,
	}

	l1 := biz.LayerSummary{Key: biz.LayerL1Instance, Title: "L1 巡检整体健康态势与评分", Status: biz.LayerStatusHealthy}
	l2 := biz.LayerSummary{Key: biz.LayerL2Change, Title: "L2 较上期巡检增量对比", Status: biz.LayerStatusHealthy}
	l3 := biz.LayerSummary{Key: biz.LayerL3LogTrace, Title: "L3 高中风险检查项聚类明细", Status: biz.LayerStatusHealthy}
	l4 := biz.LayerSummary{Key: biz.LayerL4InfraNode, Title: "L4 重点异常主机与资源瓶颈分布", Status: biz.LayerStatusHealthy}
	l5 := biz.LayerSummary{Key: biz.LayerL5NetDep, Title: "L5 站点网关与数据完整性核查", Status: biz.LayerStatusHealthy}

	if target.IsBatchInspect {
		var batch assetbiz.HostInspectionBatch
		if err := db.WithContext(ctx).Where("id = ?", target.InspectionID).Limit(1).Find(&batch).Error; err != nil || batch.ID == 0 {
			return nil, errors.New("批量巡检批次不存在")
		}
		var items []assetbiz.HostInspectionBatchItem
		_ = db.WithContext(ctx).Where("batch_id = ?", batch.ID).Find(&items).Error

		b.SubjectTitle = fmt.Sprintf("批量/站点巡检 · 批次 #%d (%d 台主机)", batch.ID, len(items))
		b.SubjectMeta["主机总数"] = strconv.Itoa(len(items))

		var reportIDs []uint
		critHosts, warnHosts, failedItems := 0, 0, 0
		var hostLines []string
		for _, it := range items {
			if !actor.CanReadHost(it.HostID) {
				continue
			}
			if it.ReportID > 0 {
				reportIDs = append(reportIDs, it.ReportID)
			}
			if it.Status == "failed" {
				failedItems++
			}
			if it.RiskLevel == "critical" || it.RiskLevel == "high" {
				critHosts++
				hostLines = append(hostLines, fmt.Sprintf("%s (%s): 风险=%s 评分=%d %s", it.HostNameSnapshot, it.HostIPSnapshot, it.RiskLevel, it.HealthScore, it.ErrorMessage))
			} else if it.RiskLevel == "warning" || it.RiskLevel == "medium" {
				warnHosts++
				hostLines = append(hostLines, fmt.Sprintf("%s (%s): 风险=%s 评分=%d", it.HostNameSnapshot, it.HostIPSnapshot, it.RiskLevel, it.HealthScore))
			}
		}
		if critHosts > 0 || failedItems > 0 {
			b.SubjectStatus = "critical"
			l1.Status = biz.LayerStatusAnomaly
		} else if warnHosts > 0 {
			b.SubjectStatus = "warning"
			l1.Status = biz.LayerStatusAnomaly
		}
		l1.Headline = fmt.Sprintf("本次共巡检 %d 台主机：高危 %d 台、预警 %d 台、采集失败 %d 台", len(items), critHosts, warnHosts, failedItems)
		l1.Facts = append(l1.Facts, biz.EvidenceFact{Layer: biz.LayerL1Instance, Category: "批次总体分布", Severity: map[bool]string{true: "warning", false: "normal"}[critHosts+warnHosts > 0], Title: l1.Headline})

		if len(hostLines) > 0 {
			l4.Status = biz.LayerStatusAnomaly
			l4.Headline = fmt.Sprintf("共 %d 台主机存在中高风险或异常", len(hostLines))
			l4.Facts = append(l4.Facts, biz.EvidenceFact{Layer: biz.LayerL4InfraNode, Category: "风险主机排行", Severity: "warning", Title: l4.Headline, DetailBlock: strings.Join(hostLines[:min(15, len(hostLines))], "\n"), BlockLang: "text"})
		} else {
			l4.Headline = "批次内全部主机评分健康"
			l4.Facts = append(l4.Facts, biz.EvidenceFact{Layer: biz.LayerL4InfraNode, Category: "主机分布", Severity: "normal", Title: l4.Headline})
		}

		if len(reportIDs) > 0 {
			var findings []assetbiz.HostInspectionFinding
			_ = db.WithContext(ctx).Where("report_id IN ? AND status <> 'normal' AND status <> 'pass'", reportIDs).Limit(120).Find(&findings).Error
			byTitle := map[string]int{}
			for _, f := range findings {
				byTitle[fmt.Sprintf("[%s] %s", f.Severity, f.Title)]++
			}
			var clusterLines []string
			for k, cnt := range byTitle {
				clusterLines = append(clusterLines, fmt.Sprintf("%s —— 共涉及 %d 台主机", k, cnt))
			}
			sort.Strings(clusterLines)
			if len(clusterLines) > 0 {
				l3.Status = biz.LayerStatusAnomaly
				l3.Headline = fmt.Sprintf("跨主机共性异常聚类（共 %d 类异常检查项）", len(clusterLines))
				l3.Facts = append(l3.Facts, biz.EvidenceFact{Layer: biz.LayerL3LogTrace, Category: "共性风险聚类", Severity: "warning", Title: l3.Headline, DetailBlock: strings.Join(clusterLines, "\n"), BlockLang: "text"})
			}
		}
	} else {
		var rep assetbiz.HostInspectionReport
		if err := db.WithContext(ctx).Where("id = ?", target.InspectionID).Limit(1).Find(&rep).Error; err != nil || rep.ID == 0 {
			return nil, errors.New("单机巡检报告不存在")
		}
		if !actor.CanReadHost(rep.HostID) {
			return nil, errors.New("无该巡检报告对应主机的查看权限")
		}
		b.SubjectTitle = fmt.Sprintf("单机巡检 · %s (%s) 报告#%d", rep.HostNameSnapshot, rep.HostIPSnapshot, rep.ID)
		b.SubjectMeta["健康评分"] = strconv.Itoa(rep.HealthScore)
		b.SubjectMeta["风险等级"] = rep.RiskLevel

		l1.Headline = fmt.Sprintf("主机 %s (%s) 巡检得分 %d，风险等级 %s", rep.HostNameSnapshot, rep.HostIPSnapshot, rep.HealthScore, rep.RiskLevel)
		sev := "normal"
		if rep.HealthScore < 85 {
			sev = "warning"
			b.SubjectStatus = "warning"
			l1.Status = biz.LayerStatusAnomaly
		}
		l1.Facts = append(l1.Facts, biz.EvidenceFact{Layer: biz.LayerL1Instance, Category: "单机巡检评分", Severity: sev, Title: l1.Headline})

		// Compare with previous report on same host
		var prev assetbiz.HostInspectionReport
		if db.WithContext(ctx).Where("host_id = ? AND id < ?", rep.HostID, rep.ID).Order("id DESC").Limit(1).Find(&prev).Error == nil && prev.ID != 0 {
			delta := rep.HealthScore - prev.HealthScore
			l2.Headline = fmt.Sprintf("较上一次巡检(#%d, 得分 %d) 分数变化 %+d", prev.ID, prev.HealthScore, delta)
			l2.Facts = append(l2.Facts, biz.EvidenceFact{Layer: biz.LayerL2Change, Category: "历史评分对比", Severity: "info", Title: l2.Headline})
		} else {
			l2.Headline = "首次巡检记录，暂无历史对比基线"
			l2.Facts = append(l2.Facts, biz.EvidenceFact{Layer: biz.LayerL2Change, Category: "历史对比", Severity: "normal", Title: l2.Headline})
		}

		var findings []assetbiz.HostInspectionFinding
		_ = db.WithContext(ctx).Where("report_id = ? AND status <> 'normal' AND status <> 'pass'", rep.ID).Order("score_deduct DESC").Limit(25).Find(&findings).Error
		if len(findings) > 0 {
			l3.Status = biz.LayerStatusAnomaly
			var fLines []string
			for _, f := range findings {
				fLines = append(fLines, fmt.Sprintf("[%s/%s] %s: 当前=%s (标准=%s) 建议=%s", f.Category, f.Severity, f.Title, f.CurrentValue, f.Threshold, f.Suggestion))
			}
			l3.Headline = fmt.Sprintf("本次巡检共检出 %d 项非正常检查项", len(findings))
			l3.Facts = append(l3.Facts, biz.EvidenceFact{Layer: biz.LayerL3LogTrace, Category: "异常检查项明细", Severity: "warning", Title: l3.Headline, DetailBlock: strings.Join(fLines, "\n"), BlockLang: "text"})
		} else {
			l3.Headline = "全部巡检项均通过标准"
			l3.Facts = append(l3.Facts, biz.EvidenceFact{Layer: biz.LayerL3LogTrace, Category: "检查项结果", Severity: "normal", Title: l3.Headline})
		}
	}

	if l2.Headline == "" {
		l2.Headline = "已完成批次状态汇总"
		l2.Facts = append(l2.Facts, biz.EvidenceFact{Layer: biz.LayerL2Change, Category: "批次变更说明", Severity: "normal", Title: l2.Headline})
	}
	if l3.Headline == "" {
		l3.Headline = "未检出高风险异常项"
		l3.Facts = append(l3.Facts, biz.EvidenceFact{Layer: biz.LayerL3LogTrace, Category: "检查项汇总", Severity: "normal", Title: l3.Headline})
	}
	if l4.Headline == "" {
		l4.Headline = "详细指标已包含于巡检明细中"
		l4.Facts = append(l4.Facts, biz.EvidenceFact{Layer: biz.LayerL4InfraNode, Category: "资源汇总", Severity: "normal", Title: l4.Headline})
	}
	l5.Headline = "巡检数据完整性核查完成"
	l5.Facts = append(l5.Facts, biz.EvidenceFact{Layer: biz.LayerL5NetDep, Category: "采集链路说明", Severity: "normal", Title: l5.Headline})

	b.Layers = []biz.LayerSummary{l1, l2, l3, l4, l5}
	return b, nil
}

func formatPctWithPeak(cur float64, peak *float64) string {
	if peak != nil && *peak > cur+2 {
		return fmt.Sprintf("当前 %.1f%% (峰值 %.1f%%)", cur, *peak)
	}
	return fmt.Sprintf("%.1f%%", cur)
}

func classifyPct(v, warn, crit float64) string {
	if v >= crit {
		return "critical"
	}
	if v >= warn {
		return "elevated"
	}
	return "normal"
}

func valOrZero(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func mapSevToNodeStatus(sev string) string {
	switch sev {
	case "critical":
		return "critical"
	case "warning":
		return "warning"
	default:
		return "healthy"
	}
}

func nonEmptyVal(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}

func formatByteSize(b uint64) string {
	const (
		KiB = 1024
		MiB = 1024 * KiB
		GiB = 1024 * MiB
		TiB = 1024 * GiB
	)
	switch {
	case b >= TiB:
		return fmt.Sprintf("%.2fTiB", float64(b)/float64(TiB))
	case b >= GiB:
		return fmt.Sprintf("%.1fGiB", float64(b)/float64(GiB))
	case b >= MiB:
		return fmt.Sprintf("%.1fMiB", float64(b)/float64(MiB))
	case b >= KiB:
		return fmt.Sprintf("%.1fKiB", float64(b)/float64(KiB))
	default:
		return fmt.Sprintf("%dB", b)
	}
}

func toFloat64(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case uint:
		return float64(n)
	default:
		return 0
	}
}
