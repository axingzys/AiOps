package asset

import (
	"encoding/json"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/publicip"
)

type HostNetworkVO struct {
	ConnectionKind string `json:"connectionKind"`
	publicip.Observation
}

func updateHostPublicNetwork(host *Host, incoming *publicip.Observation, addresses []string, now time.Time) {
	previous := hostNetworkView(host, now).Observation
	if incoming == nil {
		incoming = &publicip.Observation{IPv4: publicip.Sample{State: "unsupported"}, IPv6: publicip.Sample{State: "unsupported"}}
		for _, address := range addresses {
			ip, ok := publicip.Public(address)
			if !ok {
				continue
			}
			sample := &incoming.IPv6
			if ip.Is4() {
				sample = &incoming.IPv4
			}
			if sample.Address == "" {
				*sample = publicip.Sample{Address: ip.String(), State: "unverified", Source: "agent_legacy"}
			}
		}
	}
	merge := func(old, next publicip.Sample, ipv4 bool) publicip.Sample {
		ip, valid := publicip.Public(next.Address)
		if valid && ip.Is4() == ipv4 && (next.State == "ready" || next.State == "unverified") {
			source := next.Source
			switch source {
			case "egress_probe", "opshub_echo", "interface", "agent_legacy":
			default:
				source = "agent_legacy"
			}
			state := "ready"
			if source == "agent_legacy" {
				state = "unverified"
			}
			return publicip.Sample{Address: ip.String(), State: state, Source: source, CheckedAt: &now, ObservedAt: &now}
		}
		old.CheckedAt = &now
		old.State = "failed"
		if next.State == "unsupported" {
			old.State = "unsupported"
		}
		return old
	}
	result := publicip.Observation{IPv4: merge(previous.IPv4, incoming.IPv4, true), IPv6: merge(previous.IPv6, incoming.IPv6, false)}
	data, _ := json.Marshal(result)
	host.PublicNetworkJSON = string(data)
}

func hostNetworkView(host *Host, now time.Time) HostNetworkVO {
	view := HostNetworkVO{ConnectionKind: "hostname", Observation: publicip.Observation{IPv4: publicip.Sample{State: "unknown"}, IPv6: publicip.Sample{State: "unknown"}}}
	if ip, ok := publicip.Parse(host.IP); ok {
		_, isPublic := publicip.Public(host.IP)
		view.ConnectionKind = "private_ipv6"
		if ip.Is4() {
			view.ConnectionKind = "private_ipv4"
		}
		if isPublic {
			if ip.Is4() {
				view.ConnectionKind = "public_ipv4"
			} else {
				view.ConnectionKind = "public_ipv6"
			}
		}
	}
	_ = json.Unmarshal([]byte(host.PublicNetworkJSON), &view.Observation)
	if ip, ok := publicip.Public(host.PrimaryPublicIP); ok {
		sample := &view.IPv6
		if ip.Is4() {
			sample = &view.IPv4
		}
		if sample.Address == "" {
			sample.Address = ip.String()
			sample.Source = "legacy_record"
		}
	}
	for _, sample := range []*publicip.Sample{&view.IPv4, &view.IPv6} {
		if sample.State == "" {
			sample.State = "unknown"
		}
		if (sample.State == "ready" || sample.State == "unverified") && (sample.CheckedAt == nil || now.Sub(*sample.CheckedAt) > 5*time.Minute) {
			sample.State = "stale"
		}
	}
	return view
}
