package asset

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/conf"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
	"github.com/ydcloud-dy/opshub/pkg/logger"
	"github.com/ydcloud-dy/opshub/pkg/response"
	monitorservice "github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type NetworkDeviceMonitorService struct {
	repo        asset.NetworkDeviceMonitorRepo
	credentials asset.CredentialRepo
	prometheus  conf.PrometheusConfig
	auth        *rbacservice.AuthMiddleware
	alerts      *monitorservice.AlertDispatcher
	portal      func(context.Context, uint, uint) (*monitorservice.AvailabilityPortalView, error)
	cancel      context.CancelFunc
	stopped     chan struct{}
}

func NewNetworkDeviceMonitorService(repo asset.NetworkDeviceMonitorRepo, credentials asset.CredentialRepo, prometheus conf.PrometheusConfig, auth *rbacservice.AuthMiddleware, alerts *monitorservice.AlertDispatcher, portal func(context.Context, uint, uint) (*monitorservice.AvailabilityPortalView, error)) *NetworkDeviceMonitorService {
	return &NetworkDeviceMonitorService{repo: repo, credentials: credentials, prometheus: prometheus, auth: auth, alerts: alerts, portal: portal}
}

func (s *NetworkDeviceMonitorService) Start(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	s.cancel, s.stopped = cancel, make(chan struct{})
	go func() {
		defer close(s.stopped)
		var workers sync.WaitGroup
		for _, poll := range []func(context.Context){s.pollDue, s.pollVPNDue, s.pollLinkNotifications, s.pollDeviceAlertNotifications} {
			workers.Go(func() {
				ticker := time.NewTicker(10 * time.Second)
				defer ticker.Stop()
				for ctx.Err() == nil {
					poll(ctx)
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
					}
				}
			})
		}
		workers.Wait()
	}()
}

func (s *NetworkDeviceMonitorService) Stop(ctx context.Context) error {
	if s.cancel == nil {
		return nil
	}
	s.cancel()
	select {
	case <-s.stopped:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *NetworkDeviceMonitorService) pollDue(ctx context.Context) {
	rows, err := s.repo.Due(ctx, time.Now(), 24)
	if err != nil {
		if ctx.Err() == nil {
			logger.Warn("读取待采集网络设备失败", zap.Error(err))
		}
		return
	}
	workers := make(chan struct{}, 4)
	var running sync.WaitGroup
	for _, row := range rows {
		if ctx.Err() != nil {
			break
		}
		workers <- struct{}{}
		running.Go(func() {
			defer func() { <-workers }()
			now := time.Now().Truncate(time.Second)
			row.NextPollAt = now.Add(asset.NetworkMonitorInterval)
			claimed, err := s.repo.Claim(ctx, row, now)
			if err == nil && claimed {
				s.poll(ctx, row)
			}
		})
	}
	running.Wait()
}

func (s *NetworkDeviceMonitorService) poll(ctx context.Context, row asset.NetworkDeviceMonitor) {
	snapshot, err := s.collect(ctx, row)
	message := ""
	if err != nil {
		message = err.Error()
	}
	if err := s.repo.Record(ctx, row, time.Now(), snapshot, message); err != nil && ctx.Err() == nil {
		logger.Warn("保存网络设备采集结果失败", zap.Uint("deviceID", row.DeviceID), zap.Error(err))
	}
}

func (s *NetworkDeviceMonitorService) collect(ctx context.Context, row asset.NetworkDeviceMonitor) (*asset.NetworkMonitorSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	device, current, err := s.repo.Device(ctx, row.DeviceID)
	if err != nil || current == nil || !current.Enabled || current.Generation != row.Generation {
		return nil, errors.New("网络设备采集配置已变化")
	}
	host := asset.NetworkDeviceHost(device.Address)
	if host == "" {
		return nil, errors.New("网络设备管理地址无效")
	}
	credential, err := s.credentials.GetByIDDecrypted(ctx, row.CredentialID)
	if err != nil {
		return nil, asset.ErrNetworkMonitorCredential
	}
	probe, err := row.ProbeConfig(host, credential)
	if err != nil {
		return nil, err
	}
	sample, err := availabilityprobe.ReadSNMPInterfaces(ctx, probe)
	if err != nil {
		var networkError net.Error
		if errors.Is(err, availabilityprobe.ErrSNMPInterfacesUnavailable) {
			return nil, err
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) ||
			(errors.As(err, &networkError) && networkError.Timeout()) {
			return nil, errors.New("SNMP 读取超时，请检查 UDP 连通性和认证配置")
		}
		return nil, errors.New("SNMP 认证或读取失败，请检查凭据、认证算法和 IF-MIB 权限")
	}
	result := asset.BuildNetworkMonitorSnapshot(row.Snapshot, sample, sample.SampledAt)
	return &result, nil
}

const (
	networkActiveSessionsMetric    = "opshub_network_firewall_active_sessions"
	networkSessionRateMetric       = "opshub_network_firewall_session_creations_per_second"
	networkProtocolSessionsMetric  = "opshub_network_firewall_protocol_sessions"
	networkCPUUsageMetric          = "opshub_network_device_cpu_percent"
	networkMemoryUsageMetric       = "opshub_network_device_memory_percent"
	networkTemperatureMetric       = "opshub_network_device_temperature_celsius"
	networkComponentAbnormalMetric = "opshub_network_device_component_abnormal"
	networkUptimeSecondsMetric     = "opshub_network_device_uptime_seconds"
)

// AppendMetrics adds network device and interface samples to the existing internal scrape.
func (s *NetworkDeviceMonitorService) AppendMetrics(ctx context.Context, writer io.Writer) {
	ctx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	s.appendVPNMetrics(ctx, writer)
	rows, err := s.repo.Fresh(ctx, time.Now().Add(-asset.NetworkMonitorFreshness))
	if err != nil || len(rows) == 0 {
		return
	}
	_, _ = io.WriteString(writer, "# TYPE opshub_network_interface_bps gauge\n")
	_, _ = io.WriteString(writer, "# TYPE opshub_network_interface_utilization_percent gauge\n"+
		"# TYPE opshub_network_interface_errors_per_second gauge\n# TYPE opshub_network_interface_discards_per_second gauge\n"+
		"# TYPE opshub_network_interface_broadcast_per_second gauge\n# TYPE opshub_network_interface_multicast_per_second gauge\n")
	_, _ = fmt.Fprintf(writer, "# TYPE %s gauge\n# TYPE %s gauge\n# TYPE %s gauge\n",
		networkActiveSessionsMetric, networkSessionRateMetric, networkProtocolSessionsMetric)
	_, _ = fmt.Fprintf(writer, "# TYPE %s gauge\n# TYPE %s gauge\n# TYPE %s gauge\n# TYPE %s gauge\n# TYPE %s gauge\n",
		networkCPUUsageMetric, networkMemoryUsageMetric, networkTemperatureMetric, networkComponentAbnormalMetric, networkUptimeSecondsMetric)
	for _, row := range rows {
		if row.Snapshot == nil {
			continue
		}
		stamp := row.Snapshot.At.UnixMilli()
		deviceID := strconv.FormatUint(uint64(row.DeviceID), 10)
		generation := strconv.FormatUint(row.Generation, 10)
		_, _ = fmt.Fprintf(writer, "%s{network_device_id=%q,monitor_generation=%q} %g %d\n",
			networkUptimeSecondsMetric, deviceID, generation, float64(row.Snapshot.Uptime)/100, stamp)
		if health := row.Snapshot.Health; health != nil {
			if health.CPUPercent != nil {
				_, _ = fmt.Fprintf(writer, "%s{network_device_id=%q,monitor_generation=%q,health_stat=\"cpu\"} %d %d\n",
					networkCPUUsageMetric, deviceID, generation, *health.CPUPercent, stamp)
			}
			if health.MemPercent != nil {
				_, _ = fmt.Fprintf(writer, "%s{network_device_id=%q,monitor_generation=%q,health_stat=\"memory\"} %d %d\n",
					networkMemoryUsageMetric, deviceID, generation, *health.MemPercent, stamp)
			}
			if health.Temperature != nil {
				_, _ = fmt.Fprintf(writer, "%s{network_device_id=%q,monitor_generation=%q,health_stat=\"temperature\"} %d %d\n",
					networkTemperatureMetric, deviceID, generation, *health.Temperature, stamp)
			}
			if health.Fans != nil {
				_, _ = fmt.Fprintf(writer, "%s{network_device_id=%q,monitor_generation=%q,component=\"fan\"} %d %d\n",
					networkComponentAbnormalMetric, deviceID, generation, health.Fans.Abnormal, stamp)
			}
			if health.Power != nil {
				_, _ = fmt.Fprintf(writer, "%s{network_device_id=%q,monitor_generation=%q,component=\"power\"} %d %d\n",
					networkComponentAbnormalMetric, deviceID, generation, health.Power.Abnormal, stamp)
			}
			if health.ActiveSessions != nil {
				_, _ = fmt.Fprintf(writer, "%s{network_device_id=%q,monitor_generation=%q,session_stat=\"active\"} %d %d\n",
					networkActiveSessionsMetric, deviceID, generation, *health.ActiveSessions, stamp)
			}
			if health.NewSessionsPerSecond != nil {
				_, _ = fmt.Fprintf(writer, "%s{network_device_id=%q,monitor_generation=%q,session_stat=\"creation_rate\"} %d %d\n",
					networkSessionRateMetric, deviceID, generation, *health.NewSessionsPerSecond, stamp)
			}
			for proto, val := range map[string]*uint64{"tcp": health.TCPSessions, "udp": health.UDPSessions, "icmp": health.ICMPSessions} {
				if val != nil {
					_, _ = fmt.Fprintf(writer, "%s{network_device_id=%q,monitor_generation=%q,protocol=%q} %d %d\n",
						networkProtocolSessionsMetric, deviceID, generation, proto, *val, stamp)
				}
			}
		}
		for _, port := range row.Snapshot.Ports {
			labels := fmt.Sprintf("network_device_id=%q,interface_index=%q,monitor_generation=%q",
				deviceID, strconv.FormatUint(uint64(port.Index), 10), generation)
			isKey := slices.Contains(row.KeyInterfaces, asset.NetworkInterfaceKey{Index: port.Index, Name: port.Name})
			for i, rate := range []*float64{port.InBPS, port.OutBPS} {
				if rate != nil {
					direction := [2]string{"in", "out"}[i]
					_, _ = fmt.Fprintf(writer, "opshub_network_interface_bps{%s,direction=%q} %g %d\n", labels, direction, *rate, stamp)
					if isKey && port.Speed > 0 {
						_, _ = fmt.Fprintf(writer, "opshub_network_interface_utilization_percent{%s,interface_stat=%q} %g %d\n",
							labels, direction+"_utilization", *rate/float64(port.Speed)*100, stamp)
					}
				}
			}
			if isKey && port.ErrorRate != nil {
				_, _ = fmt.Fprintf(writer, "opshub_network_interface_errors_per_second{%s,interface_stat=\"errors\"} %g %d\n", labels, *port.ErrorRate, stamp)
			}
			if isKey && port.DiscardRate != nil {
				_, _ = fmt.Fprintf(writer, "opshub_network_interface_discards_per_second{%s,interface_stat=\"discards\"} %g %d\n", labels, *port.DiscardRate, stamp)
			}
			if isKey && port.BroadcastRate != nil {
				_, _ = fmt.Fprintf(writer, "opshub_network_interface_broadcast_per_second{%s,interface_stat=\"broadcast\"} %g %d\n", labels, *port.BroadcastRate, stamp)
			}
			if isKey && port.MulticastRate != nil {
				_, _ = fmt.Fprintf(writer, "opshub_network_interface_multicast_per_second{%s,interface_stat=\"multicast\"} %g %d\n", labels, *port.MulticastRate, stamp)
			}
		}
	}
}

type networkInterfaceView struct {
	Index              uint32   `json:"index"`
	Name               string   `json:"name"`
	Alias              string   `json:"alias"`
	Type               uint64   `json:"interfaceType,omitempty"`
	Key                bool     `json:"key"`
	State              string   `json:"state"`
	Speed              uint64   `json:"speed"`
	SpeedDowngraded    bool     `json:"speedDowngraded,omitempty"`
	IPAddresses        []string `json:"ipAddresses,omitempty"`
	Zone               string   `json:"zone,omitempty"`
	TrunkName          string   `json:"trunkName,omitempty"`
	TrunkStatus        string   `json:"trunkStatus,omitempty"`
	PPPoEDialer        string   `json:"pppoeDialer,omitempty"`
	InBPS              *float64 `json:"inBps"`
	OutBPS             *float64 `json:"outBps"`
	ErrorRate          *float64 `json:"errorRate"`
	DiscardRate        *float64 `json:"discardRate"`
	BroadcastRate      *float64 `json:"broadcastRate,omitempty"`
	MulticastRate      *float64 `json:"multicastRate,omitempty"`
	InErrorsTotal      *uint64  `json:"inErrorsTotal,omitempty"`
	OutErrorsTotal     *uint64  `json:"outErrorsTotal,omitempty"`
	InDiscardsTotal    *uint64  `json:"inDiscardsTotal,omitempty"`
	OutDiscardsTotal   *uint64  `json:"outDiscardsTotal,omitempty"`
	PeakUtilization24h *float64 `json:"peakUtilization24h,omitempty"`
}

type networkDeviceHealthView struct {
	availabilityprobe.SNMPDeviceHealth
	UptimeTicks      uint64    `json:"uptimeTicks"`
	SampledAt        time.Time `json:"sampledAt"`
	Stale            bool      `json:"stale"`
	WaitingForHealth bool      `json:"waitingForHealth"`
}

type networkMonitorView struct {
	ID            uint                     `json:"id"`
	Name          string                   `json:"name"`
	Address       string                   `json:"address"`
	DeviceType    string                   `json:"deviceType"`
	Status        string                   `json:"status"`
	LastError     string                   `json:"lastError"`
	LastSuccessAt *time.Time               `json:"lastSuccessAt"`
	LastAttemptAt *time.Time               `json:"lastAttemptAt"`
	KeyCount      int                      `json:"keyCount"`
	KeyAbnormal   int                      `json:"keyAbnormal"`
	Truncated     bool                     `json:"truncated"`
	Ports         []networkInterfaceView   `json:"ports"`
	Health        *networkDeviceHealthView `json:"health,omitempty"`
}

func monitorView(device asset.NetworkDevice, monitor *asset.NetworkDeviceMonitor, detail bool, now time.Time) networkMonitorView {
	view := networkMonitorView{ID: device.ID, Name: device.Name, Address: device.Address, DeviceType: device.DeviceType, Status: "disabled", Ports: make([]networkInterfaceView, 0)}
	if monitor == nil {
		return view
	}
	view.Status = monitor.Status(now)
	view.LastSuccessAt, view.LastAttemptAt, view.LastError = monitor.LastSuccessAt, monitor.LastAttemptAt, monitor.LastError
	view.KeyCount = len(monitor.KeyInterfaces)
	if monitor.Snapshot == nil {
		return view
	}
	view.Truncated = monitor.Snapshot.Truncated
	if detail {
		view.Health = &networkDeviceHealthView{
			UptimeTicks: monitor.Snapshot.Uptime, SampledAt: monitor.Snapshot.At,
			Stale: view.Status != "ok", WaitingForHealth: monitor.Snapshot.Health == nil,
		}
		if monitor.Snapshot.Health != nil {
			view.Health.SNMPDeviceHealth = *monitor.Snapshot.Health
		}
	}
	matched := make(map[asset.NetworkInterfaceKey]bool)
	for _, port := range monitor.Snapshot.Ports {
		key := asset.NetworkInterfaceKey{Index: port.Index, Name: port.Name}
		isKey := slices.Contains(monitor.KeyInterfaces, key)
		if isKey {
			matched[key] = true
		} else if !detail {
			continue
		}
		row := networkInterfaceView{
			Index: port.Index, Name: port.Name, Alias: port.Alias, Type: port.Type,
			Key: isKey, Speed: port.Speed, SpeedDowngraded: port.SpeedDowngraded,
			IPAddresses: port.IPAddresses, State: "unknown",
			InErrorsTotal: port.InErrors, OutErrorsTotal: port.OutErrors,
			InDiscardsTotal: port.InDiscards, OutDiscardsTotal: port.OutDiscards,
		}
		if view.Status == "ok" {
			row.State = asset.NetworkLinkStatus(port.SNMPInterface)
			if row.State == "down" && isKey {
				view.KeyAbnormal++
			}
			row.InBPS, row.OutBPS, row.ErrorRate, row.DiscardRate = port.InBPS, port.OutBPS, port.ErrorRate, port.DiscardRate
			row.BroadcastRate, row.MulticastRate = port.BroadcastRate, port.MulticastRate
		}
		view.Ports = append(view.Ports, row)
	}
	for _, key := range monitor.KeyInterfaces {
		if matched[key] {
			continue
		}
		state := "unknown"
		if view.Status == "ok" && !view.Truncated {
			state = "missing"
			view.KeyAbnormal++
		}
		view.Ports = append(view.Ports, networkInterfaceView{Index: key.Index, Name: key.Name, Key: true, State: state})
	}
	return view
}

func (s *NetworkDeviceMonitorService) List(c *gin.Context) {
	devices, monitors, err := s.repo.Inventory(c.Request.Context())
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "加载网络设备监控失败")
		return
	}
	configs := make(map[uint]*asset.NetworkDeviceMonitor, len(monitors))
	for i := range monitors {
		configs[monitors[i].DeviceID] = &monitors[i]
	}
	now := time.Now()
	views := make([]networkMonitorView, 0, len(devices))
	for _, device := range devices {
		views = append(views, monitorView(device, configs[device.ID], false, now))
	}
	response.Success(c, views)
}

func (s *NetworkDeviceMonitorService) Detail(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	device, monitor, err := s.repo.Device(ctx, id)
	if err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	user := rbacservice.GetUserID(c)
	canManage, err := s.auth.HasMenuPermission(ctx, user, asset.NetworkDeviceManagePermission)
	if err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	canConfigure := false
	if canManage {
		canConfigure, err = s.auth.HasMenuPermission(ctx, user, "credential:bind")
		if err != nil {
			writeNetworkMonitorError(c, err)
			return
		}
	}
	var input *asset.NetworkMonitorInput
	if monitor != nil && canConfigure {
		input = &asset.NetworkMonitorInput{Enabled: monitor.Enabled, CredentialID: monitor.CredentialID, Port: monitor.Port,
			Auth: monitor.Auth, Privacy: monitor.Privacy, Context: monitor.Context}
	}
	events, err := s.repo.LinkEvents(ctx, id)
	if err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	var linkChannelID uint
	if canManage && monitor != nil {
		linkChannelID = monitor.LinkChannelID
	}
	view := monitorView(*device, monitor, true, time.Now())
	var vpnSnapshot *availabilityprobe.VPNUsers
	var vpnLastInspectAt *time.Time
	if device.DeviceType == "firewall" {
		if _, vpnMonitor, vpnErr := s.repo.VPN(ctx, id); vpnErr == nil && vpnMonitor != nil && vpnMonitor.Snapshot != nil {
			vpnSnapshot = vpnMonitor.Snapshot
			vpnLastInspectAt = vpnMonitor.LastInspectAt
			enrichPortsWithInspection(view.Ports, vpnSnapshot)
		}
	}
	if monitor != nil && len(monitor.KeyInterfaces) > 0 {
		s.attach24hPeakUtilization(ctx, id, monitor.Generation, view.Ports)
	}
	deviceAlerts, err := s.repo.DeviceAlerts(ctx, id)
	if err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	var alertPolicy *asset.NetworkAlertPolicy
	if canManage && monitor != nil {
		p := monitor.EffectiveAlertPolicy()
		alertPolicy = &p
	}
	result := gin.H{
		"device": view, "settings": input,
		"canManage": canManage, "canConfigure": canConfigure, "linkEvents": events,
		"canConfigureLinkAlerts": canManage && monitor != nil, "linkChannelId": linkChannelID,
		"deviceAlerts": deviceAlerts, "alertPolicy": alertPolicy,
		"telemetry": buildFirewallTelemetryView(vpnSnapshot, vpnLastInspectAt),
	}
	s.addVPNPortal(ctx, user, device, canManage, result)
	response.Success(c, result)
}

func enrichPortsWithInspection(ports []networkInterfaceView, vpn *availabilityprobe.VPNUsers) {
	if vpn == nil || len(ports) == 0 {
		return
	}
	pppoeByIntf := make(map[string]string)
	for _, s := range vpn.PPPoESessions {
		if s.Interface != "" && s.Dialer != "" {
			pppoeByIntf[strings.ToLower(s.Interface)] = s.Dialer + " (" + s.State + ")"
		}
		if s.Dialer != "" && s.Interface != "" {
			pppoeByIntf[strings.ToLower(s.Dialer)] = s.Interface + " (" + s.State + ")"
		}
	}
	var zones map[string]string
	ipByIntf := make(map[string]string)
	trunkByMember := make(map[string][2]string)
	if insp := vpn.Inspection; insp != nil {
		zones = insp.InterfaceZones
		for _, brief := range insp.InterfaceIPs {
			if brief.IPMask != "" {
				ipByIntf[strings.ToLower(brief.Interface)] = brief.IPMask
			}
		}
		for _, trunk := range insp.EthTrunks {
			for _, member := range trunk.Members {
				trunkByMember[strings.ToLower(member.Name)] = [2]string{trunk.Name, member.Status}
			}
		}
	}
	for i := range ports {
		lowerName := strings.ToLower(ports[i].Name)
		if zones != nil {
			if zone := zones[ports[i].Name]; zone != "" {
				ports[i].Zone = zone
			}
		}
		if len(ports[i].IPAddresses) == 0 {
			if ipMask := ipByIntf[lowerName]; ipMask != "" {
				ports[i].IPAddresses = []string{ipMask}
			}
		}
		if trunk, ok := trunkByMember[lowerName]; ok {
			ports[i].TrunkName, ports[i].TrunkStatus = trunk[0], trunk[1]
		}
		if dialer, ok := pppoeByIntf[lowerName]; ok {
			ports[i].PPPoEDialer = dialer
		}
	}
}

func (s *NetworkDeviceMonitorService) attach24hPeakUtilization(ctx context.Context, id uint, generation uint64, ports []networkInterfaceView) {
	qCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	end := time.Now().Truncate(time.Minute)
	expr := fmt.Sprintf(`max_over_time(opshub_network_interface_utilization_percent{network_device_id="%d",monitor_generation="%d"}[24h])`, id, generation)
	series, err := asset.QueryPrometheusMetricRange(qCtx, s.prometheus, expr, end, end, time.Minute)
	if err != nil || len(series) == 0 {
		return
	}
	peaks := make(map[uint32]float64)
	for _, stream := range series {
		idx, parseErr := strconv.ParseUint(stream.Metric["interface_index"], 10, 32)
		if parseErr != nil || len(stream.Values) == 0 || len(stream.Values[0]) != 2 {
			continue
		}
		raw, ok := stream.Values[0][1].(string)
		if !ok {
			continue
		}
		val, err := strconv.ParseFloat(raw, 64)
		if err != nil || val < 0 || val > 1000 {
			continue
		}
		if cur, exists := peaks[uint32(idx)]; !exists || val > cur {
			peaks[uint32(idx)] = val
		}
	}
	for i := range ports {
		if peak, ok := peaks[ports[i].Index]; ok {
			p := peak
			ports[i].PeakUtilization24h = &p
		}
	}
}

type firewallTelemetryView struct {
	InspectedAt          *time.Time                           `json:"inspectedAt,omitempty"`
	Certificate          *availabilityprobe.DeviceCertificate `json:"certificate,omitempty"`
	IPPools              []availabilityprobe.VPNIPPool        `json:"ipPools,omitempty"`
	SystemDiscards       []availabilityprobe.FirewallDiscardCounter `json:"systemDiscards,omitempty"`
	TotalDiscardRate     *float64                             `json:"totalDiscardRate,omitempty"`
	CategoryDiscardRates map[string]float64                   `json:"categoryDiscardRates,omitempty"`
	PPPoESessions        []availabilityprobe.PPPoESession     `json:"pppoeSessions,omitempty"`
	IPsec                *availabilityprobe.IPsecSummary      `json:"ipsec,omitempty"`
	Inspection           *availabilityprobe.FirewallInspection `json:"inspection,omitempty"`
}

func buildFirewallTelemetryView(vpn *availabilityprobe.VPNUsers, inspectedAt *time.Time) *firewallTelemetryView {
	if vpn == nil {
		return nil
	}
	if vpn.Certificate == nil && len(vpn.IPPools) == 0 && len(vpn.SystemDiscards) == 0 &&
		len(vpn.PPPoESessions) == 0 && vpn.IPsec == nil && vpn.Inspection == nil {
		return nil
	}
	return &firewallTelemetryView{
		InspectedAt:          inspectedAt,
		Certificate:          vpn.Certificate,
		IPPools:              vpn.IPPools,
		SystemDiscards:       vpn.SystemDiscards,
		TotalDiscardRate:     vpn.TotalDiscardRate,
		CategoryDiscardRates: vpn.CategoryDiscardRates,
		PPPoESessions:        vpn.PPPoESessions,
		IPsec:                vpn.IPsec,
		Inspection:           vpn.Inspection,
	}
}

func (s *NetworkDeviceMonitorService) Configure(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	var input asset.NetworkMonitorInput
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorCode(c, http.StatusBadRequest, "SNMP 采集配置无效")
		return
	}
	if err := s.repo.Configure(c.Request.Context(), id, input.Config()); err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	response.Success(c, nil)
}

func (s *NetworkDeviceMonitorService) KeyInterface(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	var input struct {
		Index   uint32 `json:"index" binding:"required"`
		Name    string `json:"name" binding:"max=128"`
		Enabled *bool  `json:"enabled" binding:"required"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorCode(c, http.StatusBadRequest, "接口参数无效")
		return
	}
	if err := s.repo.SetKeyInterface(c.Request.Context(), id, asset.NetworkInterfaceKey{Index: input.Index, Name: input.Name}, *input.Enabled); err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	response.Success(c, nil)
}

func (s *NetworkDeviceMonitorService) Trend(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	port, err := strconv.ParseUint(c.Query("interface"), 10, 32)
	if err != nil || port == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请选择有效的接口")
		return
	}
	ctx := c.Request.Context()
	_, monitor, err := s.repo.Device(ctx, id)
	if err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	rangeKey := c.DefaultQuery("range", "1h")
	duration, step := networkTrendWindow(rangeKey)
	if duration == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的时间范围")
		return
	}
	end := time.Now().Truncate(time.Minute)
	var event *asset.NetworkLinkEvent
	if raw := c.Query("event"); raw != "" {
		eventID, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || eventID == 0 {
			response.ErrorCode(c, http.StatusBadRequest, "无效的接口事件")
			return
		}
		event, err = s.repo.LinkEvent(ctx, id, uint(eventID))
		if err != nil {
			writeNetworkMonitorError(c, err)
			return
		}
		port = uint64(event.InterfaceIndex)
		anchor := event.OccurredAt.Add(duration / 2).Truncate(time.Minute)
		if anchor.Before(end) {
			end = anchor
		}
	}
	points := make([]networkMonitorPoint, 0)
	if monitor != nil || event != nil {
		var generation uint64
		if event != nil {
			generation = event.Generation
		} else {
			generation = monitor.Generation
		}
		selector := asset.NetworkMonitorMetricSelector(id, uint32(port), generation)
		start := end.Add(-duration)
		series, err := s.queryTrend(ctx, selector, start, end, step)
		if err != nil {
			response.ErrorCode(c, http.StatusServiceUnavailable, "接口趋势暂不可用，请检查 Prometheus")
			return
		}
		points = networkMonitorPoints(series, start, end, step)
	}
	response.Success(c, gin.H{"range": rangeKey, "points": points, "event": event})
}

func (s *NetworkDeviceMonitorService) SessionTrend(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	rangeKey := c.DefaultQuery("range", "1h")
	duration, step := networkTrendWindow(rangeKey)
	if duration == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的时间范围")
		return
	}
	ctx := c.Request.Context()
	_, monitor, err := s.repo.Device(ctx, id)
	if err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	points := make([]networkSessionPoint, 0)
	if monitor != nil {
		end := time.Now().Truncate(time.Minute)
		start := end.Add(-duration)
		selector := fmt.Sprintf(
			`{__name__=~"%s|%s|%s",network_device_id="%d",monitor_generation="%d"}`,
			networkActiveSessionsMetric, networkSessionRateMetric, networkProtocolSessionsMetric, id, monitor.Generation)
		series, err := s.queryTrend(ctx, selector, start, end, step)
		if err != nil {
			response.ErrorCode(c, http.StatusServiceUnavailable, "会话趋势暂不可用，请检查 Prometheus")
			return
		}
		points = networkSessionPoints(series, start, end, step)
	}
	response.Success(c, gin.H{"range": rangeKey, "points": points})
}

func (s *NetworkDeviceMonitorService) HealthTrend(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	rangeKey := c.DefaultQuery("range", "1h")
	duration, step := networkTrendWindow(rangeKey)
	if duration == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的时间范围")
		return
	}
	ctx := c.Request.Context()
	_, monitor, err := s.repo.Device(ctx, id)
	if err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	points := make([]networkHealthPoint, 0)
	if monitor != nil {
		end := time.Now().Truncate(time.Minute)
		start := end.Add(-duration)
		selector := fmt.Sprintf(
			`{__name__=~"%s|%s|%s",network_device_id="%d",monitor_generation="%d"}`,
			networkCPUUsageMetric, networkMemoryUsageMetric, networkTemperatureMetric, id, monitor.Generation)
		series, err := s.queryTrend(ctx, selector, start, end, step)
		if err != nil {
			response.ErrorCode(c, http.StatusServiceUnavailable, "设备健康趋势暂不可用，请检查 Prometheus")
			return
		}
		points = networkHealthPoints(series, start, end, step)
	}
	response.Success(c, gin.H{"range": rangeKey, "points": points})
}

func networkTrendWindow(rangeKey string) (time.Duration, time.Duration) {
	switch rangeKey {
	case "1h":
		return time.Hour, time.Minute
	case "24h":
		return 24 * time.Hour, 5 * time.Minute
	case "7d":
		return 7 * 24 * time.Hour, 30 * time.Minute
	default:
		return 0, 0
	}
}

func (s *NetworkDeviceMonitorService) queryTrend(ctx context.Context, selector string, start, end time.Time, step time.Duration) ([]asset.PrometheusMatrixSeries, error) {
	expr := fmt.Sprintf("(%s) and ((time() - timestamp(%s)) < %d)", selector, selector, int(asset.NetworkMonitorFreshness.Seconds()))
	if step > time.Minute {
		expr = fmt.Sprintf("avg_over_time((%s)[%dm:1m])", expr, step/time.Minute)
	}
	return asset.QueryPrometheusMetricRange(ctx, s.prometheus, expr, start, end, step)
}

type networkMonitorPoint struct {
	Time           int64    `json:"time"`
	InBPS          *float64 `json:"inBps"`
	OutBPS         *float64 `json:"outBps"`
	InUtilization  *float64 `json:"inUtilization"`
	OutUtilization *float64 `json:"outUtilization"`
	ErrorRate      *float64 `json:"errorRate"`
	DiscardRate    *float64 `json:"discardRate"`
	BroadcastRate  *float64 `json:"broadcastRate"`
	MulticastRate  *float64 `json:"multicastRate"`
}

func networkMonitorPoints(series []asset.PrometheusMatrixSeries, start, end time.Time, step time.Duration) []networkMonitorPoint {
	values := networkTrendValues(series, "interface_stat", "direction")
	points := make([]networkMonitorPoint, 0, int(end.Sub(start)/step)+1)
	for at := start; !at.After(end); at = at.Add(step) {
		points = append(points, networkMonitorPoint{
			Time: at.UnixMilli(), InBPS: values["in"][at.Unix()], OutBPS: values["out"][at.Unix()],
			InUtilization: values["in_utilization"][at.Unix()], OutUtilization: values["out_utilization"][at.Unix()],
			ErrorRate: values["errors"][at.Unix()], DiscardRate: values["discards"][at.Unix()],
			BroadcastRate: values["broadcast"][at.Unix()], MulticastRate: values["multicast"][at.Unix()],
		})
	}
	return points
}

type networkHealthPoint struct {
	Time          int64    `json:"time"`
	CPUPercent    *float64 `json:"cpuPercent"`
	MemoryPercent *float64 `json:"memoryPercent"`
	TemperatureC  *float64 `json:"temperatureC"`
}

func networkHealthPoints(series []asset.PrometheusMatrixSeries, start, end time.Time, step time.Duration) []networkHealthPoint {
	values := networkTrendValues(series, "health_stat")
	points := make([]networkHealthPoint, 0, int(end.Sub(start)/step)+1)
	for at := start; !at.After(end); at = at.Add(step) {
		points = append(points, networkHealthPoint{
			Time:          at.UnixMilli(),
			CPUPercent:    values["cpu"][at.Unix()],
			MemoryPercent: values["memory"][at.Unix()],
			TemperatureC:  values["temperature"][at.Unix()],
		})
	}
	return points
}

type networkSessionPoint struct {
	Time                 int64    `json:"time"`
	ActiveSessions       *float64 `json:"activeSessions"`
	NewSessionsPerSecond *float64 `json:"newSessionsPerSecond"`
	TCPSessions          *float64 `json:"tcpSessions"`
	UDPSessions          *float64 `json:"udpSessions"`
	ICMPSessions         *float64 `json:"icmpSessions"`
}

func networkSessionPoints(series []asset.PrometheusMatrixSeries, start, end time.Time, step time.Duration) []networkSessionPoint {
	values := networkTrendValues(series, "session_stat", "protocol")
	points := make([]networkSessionPoint, 0, int(end.Sub(start)/step)+1)
	for at := start; !at.After(end); at = at.Add(step) {
		points = append(points, networkSessionPoint{
			Time:                 at.UnixMilli(),
			ActiveSessions:       values["active"][at.Unix()],
			NewSessionsPerSecond: values["creation_rate"][at.Unix()],
			TCPSessions:          values["tcp"][at.Unix()],
			UDPSessions:          values["udp"][at.Unix()],
			ICMPSessions:         values["icmp"][at.Unix()],
		})
	}
	return points
}

func networkTrendValues(series []asset.PrometheusMatrixSeries, labels ...string) map[string]map[int64]*float64 {
	values := make(map[string]map[int64]*float64)
	for _, stream := range series {
		key := ""
		for _, label := range labels {
			if key = stream.Metric[label]; key != "" {
				break
			}
		}
		if values[key] == nil {
			values[key] = make(map[int64]*float64, len(stream.Values))
		}
		for _, sample := range stream.Values {
			if len(sample) != 2 {
				continue
			}
			ts, ok := sample[0].(float64)
			number, valid := sample[1].(string)
			if !ok || !valid {
				continue
			}
			value, err := strconv.ParseFloat(number, 64)
			if err == nil && value >= 0 && value < 1e18 {
				values[key][int64(ts)] = &value
			}
		}
	}
	return values
}

func writeNetworkMonitorError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		response.ErrorCode(c, http.StatusNotFound, "网络设备或监控配置不存在")
	case errors.Is(err, asset.ErrNetworkMonitorCredential), errors.Is(err, asset.ErrNetworkVPNCredential),
		errors.Is(err, asset.ErrNetworkVPNFingerprint), errors.Is(err, asset.ErrNetworkVPNDevice), errors.Is(err, asset.ErrNetworkLinkChannel):
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, asset.ErrNetworkMonitorInterface):
		response.ErrorCode(c, http.StatusConflict, err.Error())
	default:
		response.ErrorCode(c, http.StatusInternalServerError, "网络设备监控操作失败")
	}
}
