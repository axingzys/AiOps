package asset

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
)

func TestNetworkSessionPointsPreserveZeroAndGaps(t *testing.T) {
	start := time.Unix(120, 0)
	series := []asset.PrometheusMatrixSeries{
		{
			Metric: map[string]string{"session_stat": "active"},
			Values: [][]any{{float64(120), "7414"}, {float64(180), "NaN"}},
		},
		{
			Metric: map[string]string{"session_stat": "creation_rate"},
			Values: [][]any{{float64(120), "0"}, {float64(240), "22.5"}},
		},
	}
	points := networkSessionPoints(series, start, start.Add(2*time.Minute), time.Minute)
	if len(points) != 3 || points[0].Time != start.UnixMilli() {
		t.Fatalf("unexpected sample grid: %+v", points)
	}
	if points[0].ActiveSessions == nil || *points[0].ActiveSessions != 7414 ||
		points[0].NewSessionsPerSecond == nil || *points[0].NewSessionsPerSecond != 0 {
		t.Fatalf("first sample lost a reading: %+v", points[0])
	}
	if points[1].ActiveSessions != nil || points[1].NewSessionsPerSecond != nil {
		t.Fatalf("missing samples should be empty: %+v", points[1])
	}
	if points[2].ActiveSessions != nil || points[2].NewSessionsPerSecond == nil || *points[2].NewSessionsPerSecond != 22.5 {
		t.Fatalf("last sample lost the aggregated rate: %+v", points[2])
	}
}

func TestNetworkInterfaceTrendPreservesZeroAndIndependentFields(t *testing.T) {
	start := time.Unix(120, 0)
	series := []asset.PrometheusMatrixSeries{
		{Metric: map[string]string{"direction": "in"}, Values: [][]any{{float64(120), "4000000"}}},
		{Metric: map[string]string{"interface_stat": "in_utilization"}, Values: [][]any{{float64(120), "4"}}},
		{Metric: map[string]string{"interface_stat": "out_utilization"}, Values: [][]any{{float64(180), "0"}}},
		{Metric: map[string]string{"interface_stat": "errors"}, Values: [][]any{{float64(120), "0"}}},
		{Metric: map[string]string{"interface_stat": "discards"}, Values: [][]any{{float64(120), "1.5"}, {float64(180), "NaN"}}},
	}
	points := networkMonitorPoints(series, start, start.Add(time.Minute), time.Minute)
	first, second := points[0], points[1]
	if first.InBPS == nil || *first.InBPS != 4000000 || first.InUtilization == nil || *first.InUtilization != 4 ||
		first.ErrorRate == nil || *first.ErrorRate != 0 || first.DiscardRate == nil || *first.DiscardRate != 1.5 {
		t.Fatalf("missing or mixed trend readings: %+v", first)
	}
	if first.OutUtilization != nil || second.InBPS != nil || second.InUtilization != nil || second.ErrorRate != nil ||
		second.DiscardRate != nil || second.OutUtilization == nil || *second.OutUtilization != 0 {
		t.Fatalf("zero and missing samples conflated: %+v", second)
	}
}

func TestNetworkHealthPointsAndProtocolSessions(t *testing.T) {
	start := time.Unix(120, 0)
	healthSeries := []asset.PrometheusMatrixSeries{
		{Metric: map[string]string{"health_stat": "cpu"}, Values: [][]any{{float64(120), "15"}}},
		{Metric: map[string]string{"health_stat": "memory"}, Values: [][]any{{float64(120), "59"}}},
		{Metric: map[string]string{"health_stat": "temperature"}, Values: [][]any{{float64(120), "20"}}},
	}
	hp := networkHealthPoints(healthSeries, start, start, time.Minute)
	if len(hp) != 1 || *hp[0].CPUPercent != 15 || *hp[0].MemoryPercent != 59 || *hp[0].TemperatureC != 20 {
		t.Fatalf("unexpected health points: %+v", hp)
	}

	sessSeries := []asset.PrometheusMatrixSeries{
		{Metric: map[string]string{"session_stat": "active"}, Values: [][]any{{float64(120), "8000"}}},
		{Metric: map[string]string{"protocol": "tcp"}, Values: [][]any{{float64(120), "5000"}}},
		{Metric: map[string]string{"protocol": "udp"}, Values: [][]any{{float64(120), "2500"}}},
		{Metric: map[string]string{"protocol": "icmp"}, Values: [][]any{{float64(120), "500"}}},
	}
	sp := networkSessionPoints(sessSeries, start, start, time.Minute)
	if len(sp) != 1 || *sp[0].TCPSessions != 5000 || *sp[0].UDPSessions != 2500 || *sp[0].ICMPSessions != 500 {
		t.Fatalf("unexpected protocol session points: %+v", sp)
	}
}

type stubNetworkMonitorRepo struct {
	asset.NetworkDeviceMonitorRepo
	monitors []asset.NetworkDeviceMonitor
	vpns     []asset.NetworkDeviceVPN
}

func (r stubNetworkMonitorRepo) Fresh(context.Context, time.Time) ([]asset.NetworkDeviceMonitor, error) {
	return r.monitors, nil
}

func (r stubNetworkMonitorRepo) FreshVPN(context.Context, time.Time) ([]asset.NetworkDeviceVPN, error) {
	return r.vpns, nil
}

func TestAppendMetricsIncludesHealthNonUnicastAndVPNTelemetry(t *testing.T) {
	now := time.Now()
	cpu, mem, temp, tcp := int64(15), int64(59), int64(20), uint64(6000)
	bRate, mRate := 12.5, 4.0
	days := 365
	online := 7
	svc := &NetworkDeviceMonitorService{
		repo: stubNetworkMonitorRepo{
			monitors: []asset.NetworkDeviceMonitor{{
				DeviceID: 4, Generation: 3,
				KeyInterfaces: []asset.NetworkInterfaceKey{{Index: 16, Name: "GE0/0/0"}},
				Snapshot: &asset.NetworkMonitorSnapshot{
					At: now, Uptime: 10000,
					Health: &availabilityprobe.SNMPDeviceHealth{
						CPUPercent: &cpu, MemPercent: &mem, Temperature: &temp,
						Fans: &availabilityprobe.SNMPComponentHealth{Normal: 4, Abnormal: 0},
						Power: &availabilityprobe.SNMPComponentHealth{Normal: 2, Abnormal: 0},
						TCPSessions: &tcp,
					},
					Ports: []asset.NetworkPortSample{{
						SNMPInterface: availabilityprobe.SNMPInterface{Index: 16, Name: "GE0/0/0", Speed: 100_000_000},
						BroadcastRate: &bRate, MulticastRate: &mRate,
					}},
				},
			}},
			vpns: []asset.NetworkDeviceVPN{{
				DeviceID: 4, Generation: 1, LastSuccessAt: &now, OnlineCount: &online,
				Snapshot: &availabilityprobe.VPNUsers{
					Count:                7,
					Gateways:             []availabilityprobe.VPNGateway{{Name: "sslvpn", Count: 4}},
					IPPools:              []availabilityprobe.VPNIPPool{{Name: "sslvpn-v-pool", Total: 11, Used: 7}},
					CategoryDiscardRates: map[string]float64{"total": 3.5, "ttl_exceed": 2.0},
					IPsec:                &availabilityprobe.IPsecSummary{IPsecSACount: 2},
					Certificate:          &availabilityprobe.DeviceCertificate{DaysRemaining: &days},
				},
			}},
		},
	}
	var buf bytes.Buffer
	svc.AppendMetrics(context.Background(), &buf)
	out := buf.String()
	for _, want := range []string{
		networkCPUUsageMetric, networkMemoryUsageMetric, networkTemperatureMetric,
		networkComponentAbnormalMetric, networkUptimeSecondsMetric, networkProtocolSessionsMetric,
		"opshub_network_interface_broadcast_per_second", "opshub_network_interface_multicast_per_second",
		networkVPNGatewayUsersMetric, networkVPNPoolUsedMetric, networkVPNPoolTotalMetric,
		networkSystemDiscardMetric, networkIPsecSAMetric, networkCertDaysMetric,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected metric %s in output:\n%s", want, out)
		}
	}
}
