package asset

import (
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
)

func TestNetworkLinkAlertsRequireConsecutiveKnownSamples(t *testing.T) {
	key := NetworkInterfaceKey{Index: 1, Name: "GE0/0/0"}
	monitor := NetworkDeviceMonitor{DeviceID: 4, KeyInterfaces: []NetworkInterfaceKey{key}, LinkChannelID: 8}
	now := time.Date(2026, time.November, 29, 12, 0, 0, 0, time.UTC)
	uptime := uint64(10000)
	advance := func(ports []NetworkPortSample, want string) {
		t.Helper()
		now = now.Add(time.Minute)
		uptime += 6000
		var next *NetworkMonitorSnapshot
		if ports != nil {
			next = &NetworkMonitorSnapshot{At: now, Uptime: uptime, Ports: ports}
		}
		states, events := EvaluateNetworkLinks(monitor, next)
		if want == "" && len(events) != 0 {
			t.Fatalf("unexpected events %+v", events)
		}
		if want != "" && (len(events) != 1 || events[0].Kind != want || events[0].InterfaceIndex != key.Index ||
			events[0].ChannelID != 8 || events[0].Delivery != "pending" || !events[0].OccurredAt.Equal(now)) {
			t.Fatalf("wanted %s event, got %+v", want, events)
		}
		monitor.LinkStates = states
		if next != nil {
			monitor.Snapshot, monitor.LastError = next, ""
		} else {
			monitor.LastError = "SNMP timeout"
		}
	}
	port := func(admin, oper uint64) []NetworkPortSample {
		return []NetworkPortSample{{SNMPInterface: availabilityprobe.SNMPInterface{Index: 1, Name: key.Name, Admin: admin, Oper: oper}},
			{SNMPInterface: availabilityprobe.SNMPInterface{Index: 2, Name: "非关键口", Admin: 1, Oper: 2}}}
	}
	advance(port(1, 1), "")
	advance(port(1, 2), "")
	advance(nil, "")
	advance(port(1, 2), "")
	advance(port(1, 2), NetworkLinkDown)
	advance(port(1, 2), "")
	advance(port(1, 1), "")
	advance(port(1, 3), "")
	advance(port(1, 1), "")
	advance(port(1, 1), NetworkLinkRecovered)
	advance(port(1, 1), "")
	advance(port(1, 2), "")
	advance(port(1, 2), NetworkLinkDown)
	advance(port(2, 2), "")
	advance(port(1, 1), "")
	advance(port(1, 1), "")
}
