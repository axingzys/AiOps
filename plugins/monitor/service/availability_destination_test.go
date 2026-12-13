package service

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

func TestAvailabilityDestinationPolicy(t *testing.T) {
	asset := netip.MustParseAddr("10.10.20.30")
	for _, fixture := range []struct {
		address string
		allowed bool
	}{
		{"8.8.8.8", true},
		{"2606:4700:4700::1111", true},
		{"10.10.20.30", true},
		{"::ffff:10.10.20.30", true},
		{"10.10.20.31", false},
		{"127.0.0.1", false},
		{"::ffff:127.0.0.1", false},
		{"::1", false},
		{"169.254.169.254", false},
		{"168.63.129.16", false},
		{"100.100.100.200", false},
		{"fd00:ec2::254", false},
		{"64:ff9b::a00:1", false},
	} {
		t.Run(fixture.address, func(t *testing.T) {
			address := netip.MustParseAddr(fixture.address)
			if allowedAvailabilityIP(address, asset) != fixture.allowed {
				t.Fatalf("unexpected permission for %s", address)
			}
		})
	}
}

func TestAvailabilityDestinationMixedResolutionDenied(t *testing.T) {
	asset := netip.MustParseAddr("10.10.20.30")
	public := netip.MustParseAddr("8.8.8.8")
	ctx := context.Background()
	for _, fixture := range []struct {
		name    string
		results []netip.Addr
		allowed bool
	}{
		{"asset", []netip.Addr{asset}, true},
		{"public", []netip.Addr{public}, true},
		{"mixed", []netip.Addr{public, asset}, false},
		{"unresolved", nil, false},
		{"blocked secondary", []netip.Addr{public, netip.MustParseAddr("127.0.0.1")}, false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			lookup := func(context.Context, string, string) ([]netip.Addr, error) { return fixture.results, nil }
			ips, err := resolveAvailabilityHost(ctx, "monitor.fixture", asset, lookup)
			if fixture.allowed && (err != nil || len(ips) != 1 || ips[0] != fixture.results[0]) {
				t.Fatalf("unexpected pinned addresses %v, error %v", ips, err)
			}
			if !fixture.allowed && !errors.Is(err, errAvailabilityDestination) {
				t.Fatalf("expected destination denial, got %v", err)
			}
		})
	}
}

func TestAvailabilityCredentialDestinationIsExact(t *testing.T) {
	t.Setenv("OPSHUB_AVAILABILITY_CREDENTIAL_ENDPOINTS", `{"3":["https://probe.example:443","https://token.example"],"4":["https://other.example"]}`)
	ctx := context.Background()
	service := NewAvailabilityService(nil)
	c := availabilityprobe.Config{
		Type: "http", Target: "https://PROBE.EXAMPLE/path",
		Options: availabilityprobe.Options{OAuthURL: "https://token.example/token"},
	}
	if err := service.validateAvailabilityCredentialScope(ctx, c, 0, 3, 0); err != nil {
		t.Fatalf("approved credential scope: %v", err)
	}
	for _, fixture := range []struct {
		target string
		token  string
		node   uint
	}{
		{"https://probe.example:444/path", c.Options.OAuthURL, 0},
		{"http://probe.example/path", c.Options.OAuthURL, 0},
		{"https://other.example/path", c.Options.OAuthURL, 0},
		{c.Target, "https://other.example/token", 0},
		{c.Target, c.Options.OAuthURL, 7},
	} {
		probe := c
		probe.Target, probe.Options.OAuthURL = fixture.target, fixture.token
		if err := service.validateAvailabilityCredentialScope(ctx, probe, 0, 3, fixture.node); !errors.Is(err, ErrAvailabilityCredentialScope) {
			t.Fatalf("expected binding refusal for %v, got %v", fixture, err)
		}
	}
}

func TestApprovedPrivateMonitorIsExactAndHasNoSecondaryDestinations(t *testing.T) {
	t.Setenv("OPSHUB_AVAILABILITY_PRIVATE_MONITORS", `{"10":{"type":"rabbitmq","target":"http://10.10.20.30:15672"},"11":{"type":"ping","target":"fd00:ec2::254"},"12":{"type":"ping","target":"10.10.20.31"}}`)
	monitor := model.AvailabilityMonitor{ID: 10, Type: "rabbitmq", Target: "http://10.10.20.30:15672", Enabled: true}
	if ip := approvedAvailabilityPrivateTarget(&monitor); ip.String() != "10.10.20.30" {
		t.Fatalf("expected approved monitor to pin 10.10.20.30, got %v", ip)
	}
	for _, change := range []func(*model.AvailabilityMonitor){
		func(m *model.AvailabilityMonitor) { m.ID = 9 },
		func(m *model.AvailabilityMonitor) { m.Type = "rabbitmq_queue" },
		func(m *model.AvailabilityMonitor) { m.Target = "http://10.10.20.30:15673" },
		func(m *model.AvailabilityMonitor) { m.Target = "http://10.10.20.30:15672/other" },
		func(m *model.AvailabilityMonitor) { m.ProbeNodeID = 3 },
		func(m *model.AvailabilityMonitor) { m.Enabled = false },
		func(m *model.AvailabilityMonitor) { m.Options.RabbitNodes = []string{m.Target} },
		func(m *model.AvailabilityMonitor) { m.Options.OAuthURL = m.Target },
		func(m *model.AvailabilityMonitor) { m.Options.ProxyURL = m.Target },
		func(m *model.AvailabilityMonitor) { m.ID, m.Type, m.Target = 11, "ping", "fd00:ec2::254" },
	} {
		changed := monitor
		change(&changed)
		if ip := approvedAvailabilityPrivateTarget(&changed); ip.IsValid() {
			t.Fatalf("unapproved monitor resolved to %v: %+v", ip, changed)
		}
	}
	ping := model.AvailabilityMonitor{ID: 12, Type: "ping", Target: "10.10.20.31", Enabled: true}
	if ip := approvedAvailabilityPrivateTarget(&ping); ip.String() != "10.10.20.31" {
		t.Fatalf("expected approved ICMP target, got %v", ip)
	}
	t.Setenv("OPSHUB_AVAILABILITY_PRIVATE_MONITORS", "")
	if ip := approvedAvailabilityPrivateTarget(&monitor); ip.IsValid() {
		t.Fatalf("empty policy granted private egress to %v", ip)
	}
}
