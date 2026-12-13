package asset

import (
	"strings"
	"testing"
)

const configurationNATExample = `Server in private network information:
 server name   : active-dnat
 vsys          : public      zone          : untrust
 interface     : ---
 global-start-addr : 192.0.2.10         global-end-addr : 192.0.2.18
 inside-start-addr : 10.22.0.2          inside-end-addr : ---
 global-start-port : 8440               global-end-port : 8449
 inside-start-port : 443                inside-end-port : ---
 globalvpn     : public       insidevpn    : public
 protocol      : tcp          vrrp         : ---
 no-reverse    : yes
 route         : no
 server name   : office-udp
 vsys          : public      zone          : ---
 interface     : GE0/0/3                mode l2       : 0
 global-start-addr : ---                global-end-addr : ---
 inside-start-addr : 10.22.0.8          inside-end-addr : ---
 global-start-port : 53(dns)            global-end-port : ---
 inside-start-port : 53(dns)            inside-end-port : ---
 globalvpn     : public       insidevpn    : public
 protocol      : udp          vrrp         : ---
 no-reverse    : yes
 route         : no
 Total  2 NAT server(s)
<FIREWALL>`

func TestHuaweiFirewallInventoryRequiresCompleteMappingRows(t *testing.T) {
	mappings, err := ParseHuaweiFirewallMappings(configurationNATExample)
	if err != nil || len(mappings) != 2 {
		t.Fatalf("parse mappings: %v, %v", mappings, err)
	}
	if mappings[0].LastAddress != "192.0.2.18" || mappings[0].LastPort != 8449 || mappings[0].Zone != "untrust" ||
		mappings[1].Interface != "GE0/0/3" || mappings[1].Port != 53 || mappings[1].InsidePort != 53 {
		t.Fatalf("unexpected mapping fields: %v", mappings)
	}
	incomplete := strings.Replace(configurationNATExample, "Total  2", "Total  3", 1)
	if _, err := ParseHuaweiFirewallMappings(incomplete); err == nil {
		t.Fatal("accepted an incomplete physical device response")
	}
	if rows, err := ParseHuaweiFirewallMappings("Total 0 NAT servers\n<FIREWALL>"); err != nil || len(rows) != 0 {
		t.Fatalf("expected explicit empty inventory, got %v, %v", rows, err)
	}
}

func TestFirewallPortPreflightChecksRangesProtocolsAndManagementListener(t *testing.T) {
	mappings, err := ParseHuaweiFirewallMappings(configurationNATExample)
	if err != nil {
		t.Fatal(err)
	}
	input := FirewallPortMappingIntent{
		Name: "01-opshub-pilot", Protocol: "tcp", Address: "192.0.2.12", Port: 8443,
		InsideAddress: "10.22.0.8", InsidePort: 443, Sources: []string{"198.51.100.3/32"},
	}
	reserved := []FirewallPortMapping{{Name: "Web 管理", Protocol: "tcp", Address: "192.0.2.12", Port: 10443}}
	if err := CheckFirewallPortMapping(input, mappings, reserved); err == nil || !strings.Contains(err.Error(), "active-dnat") {
		t.Fatalf("wanted range collision, got %v", err)
	}
	input.Protocol = "udp"
	if err := CheckFirewallPortMapping(input, mappings, reserved); err != nil {
		t.Fatalf("different protocol cannot use available port: %v", err)
	}
	input.Protocol, input.Port = "tcp", 10443
	if err := CheckFirewallPortMapping(input, mappings, reserved); err == nil || !strings.Contains(err.Error(), "Web 管理") {
		t.Fatalf("wanted management port conflict, got %v", err)
	}
	input.Protocol, input.Interface, input.Address, input.Port = "udp", "ge0/0/3", "", 53
	if err := CheckFirewallPortMapping(input, mappings, reserved); err == nil || !strings.Contains(err.Error(), "office-udp") {
		t.Fatalf("wanted interface collision, got %v", err)
	}
}
