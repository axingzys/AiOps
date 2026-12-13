package asset

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
)

const NetworkDeviceAlertResource = "network_device"

type NetworkAlertPolicy struct {
	ChannelID             uint    `json:"channelId"`
	CPUThreshold          int64   `json:"cpuThreshold"`
	MemoryThreshold       int64   `json:"memoryThreshold"`
	TemperatureThreshold  int64   `json:"temperatureThreshold"`
	UtilizationThreshold  float64 `json:"utilizationThreshold"`
	VPNPoolThreshold      float64 `json:"vpnPoolThreshold"`
	CertExpireDays        int     `json:"certExpireDays"`
	ErrorRateEnabled      bool    `json:"errorRateEnabled"`
	RebootEnabled         bool    `json:"rebootEnabled"`
	HardwareEnabled       bool    `json:"hardwareEnabled"`
	UnsavedConfigEnabled  bool    `json:"unsavedConfigEnabled"`
	PPPoEDownEnabled      bool    `json:"pppoeDownEnabled"`
	PublicIPChangeEnabled bool    `json:"publicIpChangeEnabled"`
	IPsecDownEnabled      bool    `json:"ipsecDownEnabled"`
}

func DefaultNetworkAlertPolicy() NetworkAlertPolicy {
	return NetworkAlertPolicy{
		CPUThreshold:          85,
		MemoryThreshold:       85,
		TemperatureThreshold:  70,
		UtilizationThreshold:  85,
		VPNPoolThreshold:      85,
		CertExpireDays:        30,
		ErrorRateEnabled:      true,
		RebootEnabled:         true,
		HardwareEnabled:       true,
		UnsavedConfigEnabled:  true,
		PPPoEDownEnabled:      true,
		PublicIPChangeEnabled: true,
		IPsecDownEnabled:      true,
	}
}

func (m NetworkDeviceMonitor) EffectiveAlertPolicy() NetworkAlertPolicy {
	policy := DefaultNetworkAlertPolicy()
	if m.AlertPolicy != nil {
		policy = *m.AlertPolicy
	}
	if policy.ChannelID == 0 && m.LinkChannelID != 0 {
		policy.ChannelID = m.LinkChannelID
	}
	return policy
}

type NetworkAlertState struct {
	Key       string `json:"key"`
	AlertType string `json:"alertType,omitempty"`
	Observed  bool   `json:"observed,omitempty"`
	Firing    bool   `json:"firing,omitempty"`
	Target    string `json:"target,omitempty"`
}

type NetworkDeviceAlertEvent struct {
	ID            uint       `gorm:"primaryKey" json:"id"`
	DeviceID      uint       `gorm:"index:idx_network_alert_device_time,priority:1" json:"-"`
	DeviceName    string     `gorm:"size:100" json:"-"`
	DeviceAddress string     `gorm:"size:255" json:"-"`
	Generation    uint64     `json:"-"`
	AlertKey      string     `gorm:"size:128" json:"alertKey"`
	AlertType     string     `gorm:"size:48" json:"alertType"`
	Kind          string     `gorm:"size:12" json:"kind"`
	Severity      string     `gorm:"size:16" json:"severity"`
	Target        string     `gorm:"size:128" json:"target"`
	Summary       string     `gorm:"size:255" json:"summary"`
	Detail        string     `gorm:"size:500" json:"detail"`
	OccurredAt    time.Time  `gorm:"type:datetime(3);index:idx_network_alert_device_time,priority:2" json:"occurredAt"`
	ChannelID     uint       `json:"-"`
	Delivery      string     `gorm:"size:12;index:idx_network_alert_delivery,priority:1" json:"delivery,omitempty"`
	NextDelivery  *time.Time `gorm:"type:datetime(3);index:idx_network_alert_delivery,priority:2" json:"-"`
}

func (NetworkDeviceAlertEvent) TableName() string { return "asset_network_device_alerts" }

func (e NetworkDeviceAlertEvent) DetailPath() string {
	return fmt.Sprintf("/monitor/network-devices?deviceId=%d&at=%d", e.DeviceID, e.OccurredAt.UnixMilli())
}

type alertCondition struct {
	Key       string
	AlertType string
	Severity  string
	Target    string
	Active    bool
	Summary   string
	Detail    string
	Recovery  string
}

func EvaluateNetworkSNMPAlerts(m NetworkDeviceMonitor, snapshot *NetworkMonitorSnapshot) ([]NetworkAlertState, []NetworkDeviceAlertEvent) {
	if snapshot == nil {
		return m.AlertStates, nil
	}
	policy := m.EffectiveAlertPolicy()
	continuous := m.Snapshot != nil && m.LastError == "" && snapshot.Uptime >= m.Snapshot.Uptime &&
		snapshot.At.After(m.Snapshot.At) && snapshot.At.Sub(m.Snapshot.At) <= NetworkMonitorFreshness

	var events []NetworkDeviceAlertEvent
	// Guard against 32-bit TimeTicks (~497.1 days) rollover.
	if policy.RebootEnabled && m.Snapshot != nil && m.LastError == "" &&
		snapshot.Uptime < m.Snapshot.Uptime && m.Snapshot.Uptime < 4_200_000_000 {
		events = append(events, newNetworkAlertEvent(
			m.DeviceID, m.Generation, policy.ChannelID, snapshot.At,
			"snmp:reboot", "network_device_reboot", "event", "critical", "设备",
			"检测到设备重启",
			fmt.Sprintf("SNMP 运行时长从 %s 重置为 %s", formatTicks(m.Snapshot.Uptime), formatTicks(snapshot.Uptime)),
		))
	}

	var conditions []alertCondition
	if h := snapshot.Health; h != nil {
		if policy.CPUThreshold > 0 && h.CPUPercent != nil {
			conditions = append(conditions, alertCondition{
				Key: "snmp:cpu", AlertType: "network_device_cpu_high", Severity: "warning", Target: "CPU",
				Active:   *h.CPUPercent >= policy.CPUThreshold,
				Summary:  fmt.Sprintf("CPU 使用率过高 (%d%%)", *h.CPUPercent),
				Detail:   fmt.Sprintf("当前最高 CPU 使用率为 %d%%，已达到告警阈值 %d%%", *h.CPUPercent, policy.CPUThreshold),
				Recovery: fmt.Sprintf("CPU 使用率恢复正常 (%d%%)", *h.CPUPercent),
			})
		}
		if policy.MemoryThreshold > 0 && h.MemPercent != nil {
			conditions = append(conditions, alertCondition{
				Key: "snmp:memory", AlertType: "network_device_memory_high", Severity: "warning", Target: "内存",
				Active:   *h.MemPercent >= policy.MemoryThreshold,
				Summary:  fmt.Sprintf("内存使用率过高 (%d%%)", *h.MemPercent),
				Detail:   fmt.Sprintf("当前最高内存使用率为 %d%%，已达到告警阈值 %d%%", *h.MemPercent, policy.MemoryThreshold),
				Recovery: fmt.Sprintf("内存使用率恢复正常 (%d%%)", *h.MemPercent),
			})
		}
		if policy.TemperatureThreshold > 0 && h.Temperature != nil {
			conditions = append(conditions, alertCondition{
				Key: "snmp:temperature", AlertType: "network_device_temp_high", Severity: "warning", Target: "温度",
				Active:   *h.Temperature >= policy.TemperatureThreshold,
				Summary:  fmt.Sprintf("设备温度过高 (%d °C)", *h.Temperature),
				Detail:   fmt.Sprintf("当前最高温度为 %d °C，已达到告警阈值 %d °C", *h.Temperature, policy.TemperatureThreshold),
				Recovery: fmt.Sprintf("设备温度恢复正常 (%d °C)", *h.Temperature),
			})
		}
		if policy.HardwareEnabled {
			if h.Fans != nil {
				conditions = append(conditions, alertCondition{
					Key: "snmp:hardware:fan", AlertType: "network_device_hardware_abnormal", Severity: "critical", Target: "风扇",
					Active:   h.Fans.Abnormal > 0,
					Summary:  fmt.Sprintf("风扇异常 (%d 个)", h.Fans.Abnormal),
					Detail:   fmt.Sprintf("检测到 %d 个风扇状态异常（正常 %d 个）", h.Fans.Abnormal, h.Fans.Normal),
					Recovery: "风扇状态已恢复正常",
				})
			}
			if h.Power != nil {
				conditions = append(conditions, alertCondition{
					Key: "snmp:hardware:power", AlertType: "network_device_hardware_abnormal", Severity: "critical", Target: "电源",
					Active:   h.Power.Abnormal > 0,
					Summary:  fmt.Sprintf("电源异常 (%d 路)", h.Power.Abnormal),
					Detail:   fmt.Sprintf("检测到 %d 路电源未正常供电（正常 %d 路）", h.Power.Abnormal, h.Power.Normal),
					Recovery: "电源供电已恢复正常",
				})
			}
		}
	}

	keySet := make(map[uint32]bool, len(m.KeyInterfaces))
	for _, key := range m.KeyInterfaces {
		keySet[key.Index] = true
	}
	for _, port := range snapshot.Ports {
		if !keySet[port.Index] || port.Admin != 1 || port.Oper != 1 {
			continue
		}
		if policy.UtilizationThreshold > 0 && port.Speed > 0 && (port.InBPS != nil || port.OutBPS != nil) {
			peak := math.Max(derefFloat(port.InBPS), derefFloat(port.OutBPS))
			util := peak / float64(port.Speed) * 100
			conditions = append(conditions, alertCondition{
				Key:       fmt.Sprintf("snmp:port_util:%d", port.Index),
				AlertType: "network_port_utilization_high",
				Severity:  "warning",
				Target:    port.Name,
				Active:    util >= policy.UtilizationThreshold,
				Summary:   fmt.Sprintf("%s 带宽利用率过高 (%.1f%%)", port.Name, util),
				Detail:    fmt.Sprintf("关键接口 %s 当前利用率 %.1f%%，达到阈值 %.0f%%", port.Name, util, policy.UtilizationThreshold),
				Recovery:  fmt.Sprintf("%s 带宽利用率已回落 (%.1f%%)", port.Name, util),
			})
		}
		if policy.ErrorRateEnabled && (port.ErrorRate != nil || port.DiscardRate != nil) {
			errRate := derefFloat(port.ErrorRate)
			discRate := derefFloat(port.DiscardRate)
			conditions = append(conditions, alertCondition{
				Key:       fmt.Sprintf("snmp:port_err:%d", port.Index),
				AlertType: "network_port_errors_high",
				Severity:  "warning",
				Target:    port.Name,
				Active:    errRate > 0 || discRate > 0,
				Summary:   fmt.Sprintf("%s 持续存在错包/丢包", port.Name),
				Detail:    fmt.Sprintf("关键接口 %s 错误包 %.2f/秒，丢弃包 %.2f/秒", port.Name, errRate, discRate),
				Recovery:  fmt.Sprintf("%s 错包与丢包已清零", port.Name),
			})
		}
	}

	states, evalEvents := applyAlertConditions("snmp:", m.AlertStates, conditions, continuous, m.DeviceID, m.Generation, policy.ChannelID, snapshot.At)
	events = append(events, evalEvents...)
	return states, events
}

func EvaluateNetworkSSHAlerts(m NetworkDeviceMonitor, prevVPN, currentVPN *availabilityprobe.VPNUsers, now time.Time) ([]NetworkAlertState, []NetworkDeviceAlertEvent) {
	if currentVPN == nil {
		return m.AlertStates, nil
	}
	policy := m.EffectiveAlertPolicy()
	var events []NetworkDeviceAlertEvent
	var conditions []alertCondition

	if policy.VPNPoolThreshold > 0 {
		for _, pool := range currentVPN.IPPools {
			if pool.Total <= 0 {
				continue
			}
			pct := float64(pool.Used) / float64(pool.Total) * 100
			conditions = append(conditions, alertCondition{
				Key:       "ssh:vpn_pool:" + pool.Name,
				AlertType: "network_vpn_pool_high",
				Severity:  "warning",
				Target:    pool.Name,
				Active:    pct >= policy.VPNPoolThreshold,
				Summary:   fmt.Sprintf("VPN 地址池 %s 占用率过高 (%.1f%%)", pool.Name, pct),
				Detail:    fmt.Sprintf("地址池 %s 已用 %d / %d (%.1f%%)，达到阈值 %.0f%%", pool.Name, pool.Used, pool.Total, pct, policy.VPNPoolThreshold),
				Recovery:  fmt.Sprintf("VPN 地址池 %s 占用率已回落 (%d / %d)", pool.Name, pool.Used, pool.Total),
			})
		}
	}

	if policy.CertExpireDays > 0 && currentVPN.Certificate != nil && currentVPN.Certificate.DaysRemaining != nil {
		days := *currentVPN.Certificate.DaysRemaining
		sev := "warning"
		if days <= 7 {
			sev = "critical"
		}
		conditions = append(conditions, alertCondition{
			Key:       "ssh:cert",
			AlertType: "network_cert_expiring",
			Severity:  sev,
			Target:    "设备证书",
			Active:    days <= policy.CertExpireDays,
			Summary:   fmt.Sprintf("设备/VPN 证书剩余 %d 天到期", days),
			Detail:    fmt.Sprintf("证书 %s 将于 %s 到期（剩余 %d 天）", currentVPN.Certificate.Subject, currentVPN.Certificate.NotAfter, days),
			Recovery:  fmt.Sprintf("设备/VPN 证书已更新（剩余 %d 天）", days),
		})
	}

	if policy.PPPoEDownEnabled {
		for _, pppoe := range currentVPN.PPPoESessions {
			down := strings.ToUpper(strings.TrimSpace(pppoe.State)) != "UP"
			conditions = append(conditions, alertCondition{
				Key:       "ssh:pppoe:" + pppoe.Dialer,
				AlertType: "network_pppoe_down",
				Severity:  "critical",
				Target:    pppoe.Dialer,
				Active:    down,
				Summary:   fmt.Sprintf("PPPoE 拨号链路 %s 中断", pppoe.Dialer),
				Detail:    fmt.Sprintf("%s（绑定物理口 %s）当前状态 %s", pppoe.Dialer, pppoe.Interface, pppoe.State),
				Recovery:  fmt.Sprintf("PPPoE 拨号链路 %s 已恢复上线", pppoe.Dialer),
			})
		}
	}

	if policy.IPsecDownEnabled && currentVPN.IPsec != nil {
		if prevVPN != nil && prevVPN.IPsec != nil && prevVPN.IPsec.IPsecSACount > 0 && currentVPN.IPsec.IPsecSACount == 0 {
			conditions = append(conditions, alertCondition{
				Key:       "ssh:ipsec:global",
				AlertType: "network_ipsec_down",
				Severity:  "critical",
				Target:    "IPsec VPN",
				Active:    true,
				Summary:   "IPsec VPN 隧道全部中断",
				Detail:    fmt.Sprintf("IPsec SA 数量从 %d 降至 0", prevVPN.IPsec.IPsecSACount),
				Recovery:  "IPsec VPN 隧道已恢复",
			})
		} else if currentVPN.IPsec.IPsecSACount > 0 {
			conditions = append(conditions, alertCondition{
				Key:       "ssh:ipsec:global",
				AlertType: "network_ipsec_down",
				Severity:  "critical",
				Target:    "IPsec VPN",
				Active:    false,
				Recovery:  fmt.Sprintf("IPsec VPN 隧道已恢复（活跃 SA %d）", currentVPN.IPsec.IPsecSACount),
			})
		}
	}

	if insp := currentVPN.Inspection; insp != nil {
		if policy.UnsavedConfigEnabled && insp.ConfigStatus != nil && insp.ConfigStatus.Consistent != nil {
			conditions = append(conditions, alertCondition{
				Key:       "ssh:config_unsaved",
				AlertType: "network_config_unsaved",
				Severity:  "warning",
				Target:    "运行配置",
				Active:    !*insp.ConfigStatus.Consistent,
				Summary:   "存在未保存的运行配置变更",
				Detail:    "当前运行配置与下次启动配置文件不一致，请及时执行 save 保存配置",
				Recovery:  "运行配置与启动配置已同步保存",
			})
		}
		if policy.PublicIPChangeEnabled && prevVPN != nil && prevVPN.Inspection != nil {
			prevIPs := externalInterfaceIPs(prevVPN.Inspection)
			curIPs := externalInterfaceIPs(insp)
			for iface, newIP := range curIPs {
				oldIP := prevIPs[iface]
				if oldIP != "" && newIP != "" && oldIP != newIP {
					events = append(events, newNetworkAlertEvent(
						m.DeviceID, m.Generation, policy.ChannelID, now,
						"ssh:ip_change:"+iface, "network_public_ip_changed", "event", "info", iface,
						fmt.Sprintf("%s 公网 IP 发生变更", iface),
						fmt.Sprintf("接口 %s 地址由 %s 变更为 %s", iface, oldIP, newIP),
					))
				}
			}
		}
	}

	// SSH runs on its own 60s cadence; consecutive observations still prevent transient 1-poll glitches.
	continuous := prevVPN != nil
	states, evalEvents := applyAlertConditions("ssh:", m.AlertStates, conditions, continuous, m.DeviceID, m.Generation, policy.ChannelID, now)
	events = append(events, evalEvents...)
	return states, events
}

func applyAlertConditions(
	prefix string,
	existing []NetworkAlertState,
	conditions []alertCondition,
	continuous bool,
	deviceID uint,
	generation uint64,
	channelID uint,
	occurredAt time.Time,
) ([]NetworkAlertState, []NetworkDeviceAlertEvent) {
	byKey := make(map[string]NetworkAlertState, len(existing))
	var preserved []NetworkAlertState
	for _, state := range existing {
		if strings.HasPrefix(state.Key, prefix) {
			byKey[state.Key] = state
		} else {
			preserved = append(preserved, state)
		}
	}

	var updated []NetworkAlertState
	updated = append(updated, preserved...)
	var events []NetworkDeviceAlertEvent

	for _, cond := range conditions {
		prev := byKey[cond.Key]
		next := NetworkAlertState{
			Key:       cond.Key,
			AlertType: cond.AlertType,
			Observed:  cond.Active,
			Firing:    prev.Firing,
			Target:    cond.Target,
		}
		if continuous && prev.Key != "" && prev.Observed == cond.Active && prev.Firing != cond.Active {
			next.Firing = cond.Active
			kind, severity, summary, detail := "recovered", "info", cond.Recovery, cond.Recovery
			if cond.Active {
				kind, severity, summary, detail = "firing", cond.Severity, cond.Summary, cond.Detail
			}
			events = append(events, newNetworkAlertEvent(
				deviceID, generation, channelID, occurredAt,
				cond.Key, cond.AlertType, kind, severity, cond.Target, summary, detail,
			))
		}
		if next.Observed || next.Firing {
			updated = append(updated, next)
		}
	}
	return updated, events
}

func newNetworkAlertEvent(
	deviceID uint,
	generation uint64,
	channelID uint,
	occurredAt time.Time,
	alertKey, alertType, kind, severity, target, summary, detail string,
) NetworkDeviceAlertEvent {
	event := NetworkDeviceAlertEvent{
		DeviceID:   deviceID,
		Generation: generation,
		AlertKey:   alertKey,
		AlertType:  alertType,
		Kind:       kind,
		Severity:   severity,
		Target:     target,
		Summary:    summary,
		Detail:     detail,
		OccurredAt: occurredAt,
		ChannelID:  channelID,
	}
	if channelID != 0 {
		event.Delivery = "pending"
		ts := occurredAt
		event.NextDelivery = &ts
	}
	return event
}

func formatTicks(ticks uint64) string {
	sec := ticks / 100
	days := sec / 86400
	hours := (sec % 86400) / 3600
	mins := (sec % 3600) / 60
	if days > 0 {
		return fmt.Sprintf("%d天%d小时", days, hours)
	}
	if hours > 0 {
		return fmt.Sprintf("%d小时%d分", hours, mins)
	}
	return fmt.Sprintf("%d分%d秒", mins, sec%60)
}

func derefFloat(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}
