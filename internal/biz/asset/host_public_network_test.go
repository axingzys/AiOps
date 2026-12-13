package asset

import (
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/publicip"
)

func TestHostNetworkConnectionIsNotAnEgressObservation(t *testing.T) {
	view := hostNetworkView(&Host{IP: "103.137.215.79"}, time.Now())
	if view.ConnectionKind != "public_ipv4" || view.IPv4.Address != "" || view.IPv4.State != "unknown" {
		t.Fatalf("connection promoted to egress: %+v", view)
	}
}

func TestHostNetworkFailedProbeRetainsSuccessTime(t *testing.T) {
	host := &Host{IP: "10.0.0.1"}
	now := time.Now().UTC()
	updateHostPublicNetwork(host, &publicip.Observation{IPv4: publicip.Sample{Address: "8.8.8.8", State: "ready", Source: "egress_probe"}}, nil, now)
	later := now.Add(time.Minute)
	updateHostPublicNetwork(host, &publicip.Observation{IPv4: publicip.Sample{State: "failed"}}, nil, later)
	sample := hostNetworkView(host, later).IPv4
	if sample.Address != "8.8.8.8" || sample.State != "failed" || !sample.ObservedAt.Equal(now) || !sample.CheckedAt.Equal(later) {
		t.Fatalf("failed observation replaced success: %+v", sample)
	}
}

func TestHostNetworkLegacyAndStaleDoNotClaimFreshEgress(t *testing.T) {
	host := &Host{PrimaryPublicIP: "8.8.8.8"}
	now := time.Now().UTC()
	view := hostNetworkView(host, now)
	if view.IPv4.ObservedAt != nil || view.IPv4.Source != "legacy_record" {
		t.Fatalf("fabricated timestamp: %+v", view)
	}
	updateHostPublicNetwork(host, nil, []string{"2606:4700::1111"}, now)
	view = hostNetworkView(host, now)
	if view.IPv4.State != "unsupported" || view.IPv6.Source != "agent_legacy" || view.IPv6.State != "unverified" {
		t.Fatalf("legacy source mislabeled: %+v", view)
	}
	view = hostNetworkView(host, now.Add(6*time.Minute))
	if view.IPv6.State != "stale" {
		t.Fatalf("old sample presented as fresh: %+v", view)
	}
}

func TestHostNetworkRejectsMismatchedAddressFamily(t *testing.T) {
	host := &Host{}
	updateHostPublicNetwork(host, &publicip.Observation{IPv4: publicip.Sample{Address: "2606:4700::1111", State: "ready", Source: "egress_probe"}}, nil, time.Now())
	if sample := hostNetworkView(host, time.Now()).IPv4; sample.Address != "" || sample.State != "failed" {
		t.Fatalf("wrong address family accepted: %+v", sample)
	}
}
