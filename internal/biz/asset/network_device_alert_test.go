package asset

import (
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
)

func TestBuildNetworkMonitorSnapshotNonUnicastAndSpeedDowngrade(t *testing.T) {
	at := time.Unix(1000, 0)
	b1, m1 := uint64(100), uint64(200)
	b2, m2 := uint64(160), uint64(260)
	p1 := availabilityprobe.SNMPInterface{
		Index: 27, Name: "GE0/0/11", Admin: 1, Oper: 1, Speed: 100_000_000,
		InBroadcastPkts: &b1, OutBroadcastPkts: &b1, InMulticastPkts: &m1, OutMulticastPkts: &m1,
	}
	first := BuildNetworkMonitorSnapshot(nil, availabilityprobe.SNMPInterfaceSnapshot{Uptime: 1000, Interfaces: []availabilityprobe.SNMPInterface{p1}}, at)
	p1.InBroadcastPkts, p1.OutBroadcastPkts = &b2, &b2
	p1.InMulticastPkts, p1.OutMulticastPkts = &m2, &m2
	second := BuildNetworkMonitorSnapshot(&first, availabilityprobe.SNMPInterfaceSnapshot{Uptime: 7000, Interfaces: []availabilityprobe.SNMPInterface{p1}}, at.Add(time.Minute))
	got := second.Ports[0]
	if !got.SpeedDowngraded {
		t.Fatal("expected GE0/0/11 at 100Mbps to be flagged SpeedDowngraded")
	}
	if got.BroadcastRate == nil || *got.BroadcastRate != 2 {
		t.Fatalf("expected broadcast rate 2 pkt/s, got %v", got.BroadcastRate)
	}
	if got.MulticastRate == nil || *got.MulticastRate != 2 {
		t.Fatalf("expected multicast rate 2 pkt/s, got %v", got.MulticastRate)
	}
}

func TestBuildNetworkVPNSnapshotCarryForwardDiscardsAndIPChange(t *testing.T) {
	t1 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	prev := &availabilityprobe.VPNUsers{
		Count: 2,
		SystemDiscards: []availabilityprobe.FirewallDiscardCounter{
			{Reason: "TTL exceed packets discarded", Count: 1000},
			{Reason: "CAR - UDP", Count: 500},
		},
		Inspection: &availabilityprobe.FirewallInspection{
			InspectedAt:    t1.Format(time.RFC3339),
			InterfaceZones: map[string]string{"Dialer0": "untrust", "GE0/0/0": "untrust"},
			InterfaceIPs: []availabilityprobe.InterfaceIPBrief{
				{Interface: "Dialer0", IPMask: "183.23.191.153/32", Physical: "up", Protocol: "up"},
			},
		},
	}
	cur := &availabilityprobe.VPNUsers{
		Count: 3,
		Certificate: &availabilityprobe.DeviceCertificate{
			Subject:  "CN=fw",
			NotAfter: t2.Add(15 * 24 * time.Hour).Format(time.RFC3339),
		},
		SystemDiscards: []availabilityprobe.FirewallDiscardCounter{
			{Reason: "TTL exceed packets discarded", Count: 1120},
			{Reason: "CAR - UDP", Count: 560},
		},
	}
	// Cycle without inspection should carry forward previous Inspection
	res := BuildNetworkVPNSnapshot(prev, &t1, cur, t2)
	if res.Inspection == nil || len(res.Inspection.InterfaceIPs) != 1 {
		t.Fatalf("expected prior inspection to be carried forward, got %+v", res.Inspection)
	}
	if res.Certificate.DaysRemaining == nil || *res.Certificate.DaysRemaining != 15 {
		t.Fatalf("expected 15 cert days remaining, got %v", res.Certificate.DaysRemaining)
	}
	if res.TotalDiscardRate == nil || *res.TotalDiscardRate != 3 {
		t.Fatalf("expected total discard rate 3/s, got %v", res.TotalDiscardRate)
	}
	if res.CategoryDiscardRates["ttl_exceed"] != 2 || res.CategoryDiscardRates["car"] != 1 {
		t.Fatalf("unexpected discard category rates: %+v", res.CategoryDiscardRates)
	}

	// Cycle with new inspection detecting Dialer0 IP change
	curWithInspect := &availabilityprobe.VPNUsers{
		Count: 3,
		Inspection: &availabilityprobe.FirewallInspection{
			InspectedAt:    t2.Format(time.RFC3339),
			InterfaceZones: map[string]string{"Dialer0": "untrust"},
			InterfaceIPs: []availabilityprobe.InterfaceIPBrief{
				{Interface: "Dialer0", IPMask: "183.23.199.10/32", Physical: "up", Protocol: "up"},
			},
		},
	}
	res2 := BuildNetworkVPNSnapshot(prev, &t1, curWithInspect, t2)
	if len(res2.Inspection.PublicIPChanges) != 1 || res2.Inspection.PublicIPChanges[0].NewIP != "183.23.199.10/32" {
		t.Fatalf("expected public IP change recorded, got %+v", res2.Inspection.PublicIPChanges)
	}
}

func TestEvaluateNetworkSNMPAlertsHysteresisRebootAndNamespaceIsolation(t *testing.T) {
	t0 := time.Unix(1000, 0)
	cpuHigh := int64(90)
	cpuLow := int64(40)
	monitor := NetworkDeviceMonitor{
		DeviceID:      4,
		Generation:    1,
		LinkChannelID: 7,
		AlertStates: []NetworkAlertState{
			{Key: "ssh:cert", AlertType: "network_cert_expiring", Observed: true, Firing: true, Target: "设备证书"},
		},
		Snapshot: &NetworkMonitorSnapshot{At: t0, Uptime: 50000},
	}

	snap1 := &NetworkMonitorSnapshot{
		At: t0.Add(time.Minute), Uptime: 56000,
		Health: &availabilityprobe.SNMPDeviceHealth{CPUPercent: &cpuHigh},
	}
	states1, ev1 := EvaluateNetworkSNMPAlerts(monitor, snap1)
	if len(ev1) != 0 {
		t.Fatalf("first high sample must not fire immediately, got %+v", ev1)
	}
	monitor.AlertStates = states1
	monitor.Snapshot = snap1

	snap2 := &NetworkMonitorSnapshot{
		At: t0.Add(2 * time.Minute), Uptime: 62000,
		Health: &availabilityprobe.SNMPDeviceHealth{CPUPercent: &cpuHigh},
	}
	states2, ev2 := EvaluateNetworkSNMPAlerts(monitor, snap2)
	if len(ev2) != 1 || ev2[0].AlertType != "network_device_cpu_high" || ev2[0].Kind != "firing" || ev2[0].ChannelID != 7 {
		t.Fatalf("expected cpu firing event on second consecutive sample, got %+v", ev2)
	}
	// Ensure SSH state was preserved
	hasSSH := false
	for _, s := range states2 {
		if s.Key == "ssh:cert" {
			hasSSH = true
		}
	}
	if !hasSSH {
		t.Fatal("SNMP evaluation dropped SSH alert state")
	}

	monitor.AlertStates = states2
	monitor.Snapshot = snap2
	// Reboot + CPU recovered (requires 2 normal samples for CPU, immediate 1-shot for reboot)
	snap3 := &NetworkMonitorSnapshot{
		At: t0.Add(3 * time.Minute), Uptime: 100,
		Health: &availabilityprobe.SNMPDeviceHealth{CPUPercent: &cpuLow},
	}
	states3, ev3 := EvaluateNetworkSNMPAlerts(monitor, snap3)
	if len(ev3) != 1 || ev3[0].AlertType != "network_device_reboot" {
		t.Fatalf("expected reboot event, got %+v", ev3)
	}
	monitor.AlertStates = states3
	monitor.Snapshot = snap3

	snap4 := &NetworkMonitorSnapshot{
		At: t0.Add(4 * time.Minute), Uptime: 6100,
		Health: &availabilityprobe.SNMPDeviceHealth{CPUPercent: &cpuLow},
	}
	_, ev4 := EvaluateNetworkSNMPAlerts(monitor, snap4)
	if len(ev4) != 1 || ev4[0].AlertType != "network_device_cpu_high" || ev4[0].Kind != "recovered" {
		t.Fatalf("expected cpu recovery on second consecutive normal sample, got %+v", ev4)
	}
}

func TestEvaluateNetworkSSHAlerts(t *testing.T) {
	now := time.Now()
	days := 5
	consistentFalse := false
	monitor := NetworkDeviceMonitor{
		DeviceID: 4, Generation: 1, LinkChannelID: 3,
		AlertStates: []NetworkAlertState{{Key: "snmp:cpu", Observed: true, Firing: false}},
	}
	prev := &availabilityprobe.VPNUsers{
		IPPools:     []availabilityprobe.VPNIPPool{{Name: "pool1", Total: 10, Used: 9}},
		Certificate: &availabilityprobe.DeviceCertificate{DaysRemaining: &days, NotAfter: "2026-12-07T00:00:00Z"},
		Inspection: &availabilityprobe.FirewallInspection{
			InterfaceZones: map[string]string{"Dialer0": "untrust"},
			InterfaceIPs:   []availabilityprobe.InterfaceIPBrief{{Interface: "Dialer0", IPMask: "1.1.1.1/32"}},
			ConfigStatus:   &availabilityprobe.ConfigSaveStatus{Consistent: &consistentFalse},
		},
	}
	states1, ev1 := EvaluateNetworkSSHAlerts(monitor, nil, prev, now)
	if len(ev1) != 0 {
		t.Fatalf("first SSH poll without baseline must not fire, got %+v", ev1)
	}
	monitor.AlertStates = states1

	cur := &availabilityprobe.VPNUsers{
		IPPools:     []availabilityprobe.VPNIPPool{{Name: "pool1", Total: 10, Used: 9}},
		Certificate: &availabilityprobe.DeviceCertificate{DaysRemaining: &days, NotAfter: "2026-12-07T00:00:00Z"},
		Inspection: &availabilityprobe.FirewallInspection{
			InterfaceZones: map[string]string{"Dialer0": "untrust"},
			InterfaceIPs:   []availabilityprobe.InterfaceIPBrief{{Interface: "Dialer0", IPMask: "2.2.2.2/32"}},
			ConfigStatus:   &availabilityprobe.ConfigSaveStatus{Consistent: &consistentFalse},
		},
	}
	states2, ev2 := EvaluateNetworkSSHAlerts(monitor, prev, cur, now.Add(time.Minute))
	if len(ev2) != 4 {
		t.Fatalf("expected 4 alerts (pool, cert, unsaved config, public IP change), got %d: %+v", len(ev2), ev2)
	}
	hasSNMP := false
	for _, s := range states2 {
		if s.Key == "snmp:cpu" {
			hasSNMP = true
		}
	}
	if !hasSNMP {
		t.Fatal("SSH evaluation dropped SNMP alert state")
	}
}
