package asset

import "testing"

func TestNetworkDeviceAddress(t *testing.T) {
	for _, address := range []string{"192.0.2.15", "fd00::2", "[fd00::2]:8443", "router.example.test:8443", "https://192.0.2.15:8443/login.html"} {
		if !validNetworkDeviceAddress(address) {
			t.Errorf("valid address rejected: %q", address)
		}
	}
	for _, address := range []string{"", "bad host", "https:///login", "https://example.test:65536", "https://user:secret@example.test"} {
		if validNetworkDeviceAddress(address) {
			t.Errorf("invalid address accepted: %q", address)
		}
	}
}

func TestNetworkDeviceCredentialCompatibility(t *testing.T) {
	query := CredentialOptionQuery{Purpose: NetworkDeviceCredentialPurpose}
	for _, target := range []string{"generic", "http", "snmp"} {
		if !IsCredentialCompatible(&Credential{TargetType: target}, query) {
			t.Errorf("network device options excluded target %q", target)
		}
	}
	for _, target := range []string{"legacy", "windows", "mysql"} {
		if IsCredentialCompatible(&Credential{TargetType: target}, query) {
			t.Errorf("network device options exposed unrelated target %q", target)
		}
	}
}
