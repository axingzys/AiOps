package main

import (
	"context"
	"net/http"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/publicip"
)

const publicIPv4Endpoint = "https://api.ipify.org?format=text"
const publicIPv4FallbackEndpoint = "https://ipv4.icanhazip.com"
const publicIPv6Endpoint = "https://api6.ipify.org?format=text"

func collectPublicNetwork(ctx context.Context, reportURL string, client *http.Client, interfaces []string) ([]string, *publicip.Observation) {
	return discoverPublicNetwork(ctx, resolveAgentEchoURL(reportURL), interfaces, func(ctx context.Context, endpoint string) (string, error) {
		return queryObservedPublicIP(ctx, client, endpoint)
	})
}

func discoverPublicNetwork(ctx context.Context, echo string, interfaces []string, query func(context.Context, string) (string, error)) ([]string, *publicip.Observation) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	type result struct {
		index   int
		address string
	}
	endpoints := []string{publicIPv4Endpoint, publicIPv6Endpoint, echo, publicIPv4FallbackEndpoint}
	results := make(chan result, len(endpoints))
	for index, endpoint := range endpoints {
		go func(index int, endpoint string) {
			address, err := query(ctx, endpoint)
			if err != nil {
				address = ""
			}
			results <- result{index, address}
		}(index, endpoint)
	}
	addresses := make([]string, len(endpoints))
receive:
	for range endpoints {
		select {
		case item := <-results:
			addresses[item.index] = item.address
		case <-ctx.Done():
			// Drain already completed probes before returning on the shared deadline.
			for {
				select {
				case item := <-results:
					addresses[item.index] = item.address
				default:
					break receive
				}
			}
		}
	}
	now := time.Now().UTC()
	observation := &publicip.Observation{
		IPv4: publicip.Sample{State: "failed", CheckedAt: &now},
		IPv6: publicip.Sample{State: "failed", CheckedAt: &now},
	}
	all := []string{}
	add := func(address, source string, expectedFamily int) {
		ip, ok := publicip.Public(address)
		if !ok || (expectedFamily == 4 && !ip.Is4()) || (expectedFamily == 6 && ip.Is4()) {
			return
		}
		all = appendUniquePublicIP(all, ip.String())
		sample := &observation.IPv6
		if ip.Is4() {
			sample = &observation.IPv4
		}
		if sample.State != "ready" {
			*sample = publicip.Sample{Address: ip.String(), Source: source, State: "ready", CheckedAt: &now, ObservedAt: &now}
		}
	}
	add(addresses[0], "egress_probe", 4)
	add(addresses[3], "egress_probe", 4)
	add(addresses[1], "egress_probe", 6)
	add(addresses[2], "opshub_echo", 0)
	for _, address := range interfaces {
		add(address, "interface", 0)
	}
	return all, observation
}
