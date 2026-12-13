package service

import "testing"

func TestDNSConfigurationRedactsAllAuthenticationFields(t *testing.T) {
	values := map[string]interface{}{"access_key_id": "dummy", "api_token": "abc", "region": "region-a", "custom": map[string]interface{}{"key": "test"}}
	maskDNSConfig(values)
	if values["api_token"] != maskedDNSConfig || values["access_key_id"] != maskedDNSConfig ||
		values["custom"] != maskedDNSConfig || values["region"] != "region-a" {
		t.Fatalf("unexpected DNS field masking")
	}
}
