package conf

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDesktopDefaultsAndEnvironmentBindings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("server:\n  http_port: 9876\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// New keys must be registered with Viper so environment-only configuration
	// works even when an upgraded deployment still mounts an old YAML file.
	t.Setenv("OPSHUB_DESKTOP_ENABLED", "true")
	t.Setenv("OPSHUB_DESKTOP_GATEWAY_URL", "https://gateway.internal:7171")
	t.Setenv("OPSHUB_DESKTOP_GATEWAY_PROVISIONER_PRIVATE_KEY_FILE", "/secrets/signing.key")
	t.Setenv("OPSHUB_DESKTOP_GATEWAY_TLS_CA_FILE", "/secrets/gateway-ca.pem")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Desktop.Enabled || cfg.Desktop.Provider != "ironrdp" || cfg.Desktop.TokenTTLSeconds != 60 {
		t.Fatalf("desktop defaults: %+v", cfg.Desktop)
	}
	if cfg.Desktop.GatewayURL != "https://gateway.internal:7171" || cfg.Desktop.GatewayProvisionerPrivateKeyFile != "/secrets/signing.key" || cfg.Desktop.GatewayTLSCAFile != "/secrets/gateway-ca.pem" {
		t.Fatalf("desktop environment ignored: %+v", cfg.Desktop)
	}
}
