package main

import (
	"context"
	"errors"
	"testing"
)

func TestDiscoverPublicNetworkSeparatesFamiliesAndSources(t *testing.T) {
	addresses, result := discoverPublicNetwork(context.Background(), "echo", []string{"2606:4700::2222"}, func(_ context.Context, endpoint string) (string, error) {
		switch endpoint {
		case publicIPv4Endpoint:
			return "8.8.8.8", nil
		case publicIPv6Endpoint:
			return "2606:4700::1111", nil
		default:
			return "2606:4700::3333", nil
		}
	})
	if result.IPv4.Address != "8.8.8.8" || result.IPv6.Address != "2606:4700::1111" || len(addresses) != 4 {
		t.Fatalf("unexpected observations: %+v, %v", result, addresses)
	}
	if result.IPv4.Source != "egress_probe" || result.IPv6.State != "ready" {
		t.Fatalf("missing provenance: %+v", result)
	}
}

func TestDiscoverPublicNetworkFailureKeepsInterfaceDistinctFromEgress(t *testing.T) {
	_, result := discoverPublicNetwork(context.Background(), "echo", []string{"192.168.1.2", "100.64.0.1", "2606:4700::1111"}, func(context.Context, string) (string, error) { return "", errors.New("timeout") })
	if result.IPv4.State != "failed" || result.IPv4.Address != "" {
		t.Fatalf("unexpected IPv4: %+v", result.IPv4)
	}
	if result.IPv6.Source != "interface" || result.IPv6.State != "ready" {
		t.Fatalf("interface mislabeled: %+v", result.IPv6)
	}
}

func TestDiscoverPublicNetworkUsesIndependentIPv4Fallback(t *testing.T) {
	addresses, result := discoverPublicNetwork(context.Background(), "echo", nil, func(_ context.Context, endpoint string) (string, error) {
		if endpoint == publicIPv4FallbackEndpoint {
			return "8.8.4.4", nil
		}
		return "", errors.New("connection refused")
	})
	if len(addresses) != 1 || addresses[0] != "8.8.4.4" || result.IPv4.Address != "8.8.4.4" || result.IPv4.State != "ready" || result.IPv4.Source != "egress_probe" {
		t.Fatalf("fallback did not produce an observed IPv4: %+v, %v", result, addresses)
	}
	if result.IPv4.CheckedAt == nil || result.IPv4.ObservedAt == nil || result.IPv6.State != "failed" {
		t.Fatalf("fallback lost observation time or changed IPv6 status: %+v", result)
	}
}

func TestDiscoverPublicNetworkRejectsWrongFamilyAndPrivateEcho(t *testing.T) {
	addresses, result := discoverPublicNetwork(context.Background(), "echo", nil, func(_ context.Context, endpoint string) (string, error) {
		if endpoint == publicIPv4Endpoint {
			return "2606:4700::1111", nil
		}
		if endpoint == publicIPv6Endpoint {
			return "8.8.8.8", nil
		}
		return "10.0.0.1", nil
	})
	if len(addresses) != 0 || result.IPv4.State != "failed" || result.IPv6.State != "failed" {
		t.Fatalf("invalid response accepted: %+v, %v", result, addresses)
	}
}
