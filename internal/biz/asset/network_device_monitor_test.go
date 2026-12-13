package asset

import (
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
)

func TestNetworkMonitorBuildsRatesFromConsecutiveSamples(t *testing.T) {
	at := time.Unix(1000, 0)
	oldBytes, currentBytes := uint64(300_000_000_000), uint64(300_000_007_500)
	discontinuity := uint64(4)
	port := availabilityprobe.SNMPInterface{Index: 2, Name: "wan", Admin: 1, Oper: 1, InBytes: &oldBytes, Discontinuity: &discontinuity}
	first := BuildNetworkMonitorSnapshot(nil, availabilityprobe.SNMPInterfaceSnapshot{Uptime: 1000, Interfaces: []availabilityprobe.SNMPInterface{port}}, at)
	port.InBytes = &currentBytes
	second := availabilityprobe.SNMPInterfaceSnapshot{Uptime: 7000, Interfaces: []availabilityprobe.SNMPInterface{port}}
	result := BuildNetworkMonitorSnapshot(&first, second, at.Add(time.Minute))
	if rate := result.Ports[0].InBPS; rate == nil || *rate != 1000 {
		t.Fatalf("expected 1000 bps, got %v", rate)
	}
	reboot := second
	reboot.Uptime = 500
	if got := BuildNetworkMonitorSnapshot(&first, reboot, at.Add(time.Minute)).Ports[0].InBPS; got != nil {
		t.Fatal("uptime reset must produce a gap")
	}
	if got := BuildNetworkMonitorSnapshot(&first, second, at.Add(2*time.Minute)).Ports[0].InBPS; got != nil {
		t.Fatal("stale baseline must produce a gap")
	}
	reset := uint64(5)
	second.Interfaces[0].Discontinuity = &reset
	if got := BuildNetworkMonitorSnapshot(&first, second, at.Add(time.Minute)).Ports[0].InBPS; got != nil {
		t.Fatal("interface discontinuity must produce a gap")
	}
}

func TestNetworkMonitorProbeKeepsWebAndSNMPCredentialsSeparate(t *testing.T) {
	config := (NetworkMonitorInput{Enabled: true}).Config()
	host := NetworkDeviceHost("https://192.0.2.15:8443")
	if _, err := config.ProbeConfig(host, &Credential{TargetType: "generic", Password: "unused"}); err == nil {
		t.Fatal("generic credential should not be accepted for SNMP")
	}
	probe, err := config.ProbeConfig(host, &Credential{
		TargetType: "snmp", AuthMethod: "snmp_v3", Username: "reader", Password: "fake-auth", Passphrase: "fake-privacy",
	})
	if err != nil || probe.Target != "192.0.2.15:161" || probe.Options.SNMPLevel != "authPriv" || probe.Options.SNMPAuth != "SHA" || probe.Options.SNMPPrivacy != "AES" {
		t.Fatal("wrong SNMPv3 target or authentication parameters")
	}
}
