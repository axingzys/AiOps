package publicip

import (
	"net/netip"
	"strings"
	"time"
)

// Sample keeps a successful observation separate from the latest probe status.
// A connection address is never promoted to an observed egress address.
type Sample struct {
	Address    string     `json:"address,omitempty"`
	State      string     `json:"state"`
	Source     string     `json:"source,omitempty"`
	CheckedAt  *time.Time `json:"checkedAt,omitempty"`
	ObservedAt *time.Time `json:"observedAt,omitempty"`
}

type Observation struct {
	IPv4 Sample `json:"ipv4"`
	IPv6 Sample `json:"ipv6"`
}

func Parse(address string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(strings.TrimSpace(address))
	if err != nil || ip.Zone() != "" {
		return netip.Addr{}, false
	}
	ip = ip.Unmap()
	return ip, true
}

func Public(address string) (netip.Addr, bool) {
	ip, ok := Parse(address)
	if !ok || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return netip.Addr{}, false
	}
	for _, prefix := range []string{"100.64.0.0/10", "0.0.0.0/8", "198.18.0.0/15", "240.0.0.0/4", "192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", "2001:db8::/32", "100::/64", "2001:2::/48"} {
		if netip.MustParsePrefix(prefix).Contains(ip) {
			return netip.Addr{}, false
		}
	}
	return ip, true
}
