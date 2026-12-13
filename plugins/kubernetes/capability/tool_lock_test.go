package capability

import (
	"strings"
	"testing"
)

func TestEmbeddedVerificationToolLockIsCompleteAndPinned(t *testing.T) {
	lock, err := LoadVerificationToolLock()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, tool := range lock.Tools {
		seen[tool.Name] = true
		if strings.Contains(tool.URL, "latest") {
			t.Fatalf("tool %s uses a mutable latest URL", tool.Name)
		}
	}
	for _, required := range []string{"helm", "trivy", "cosign", "syft", "kind", "kubectl"} {
		if !seen[required] {
			t.Fatalf("required verification tool %s is not pinned", required)
		}
	}
	if lock.Fingerprint() == "" {
		t.Fatal("tool lock fingerprint is empty")
	}
}

func TestVerificationToolLockRejectsMutableOrUntrustedInputs(t *testing.T) {
	base := VerificationToolLock{SchemaVersion: SupplyChainToolLockSchema, Target: "linux-amd64", Tools: []VerificationTool{{
		Name: "scanner", Version: "1.2.3", URL: "https://github.com/example/scanner/releases/download/v1.2.3/scanner", SHA256: strings.Repeat("a", 64), ExecutableSHA256: strings.Repeat("b", 64),
	}}}
	if err := base.Validate(); err != nil {
		t.Fatal(err)
	}
	changed := base
	changed.Tools = append([]VerificationTool(nil), base.Tools...)
	changed.Tools[0].URL = "http://github.com/example/scanner"
	if err := changed.Validate(); err == nil {
		t.Fatal("plain HTTP download must be rejected")
	}
	changed.Tools[0].URL = "https://downloads.example.invalid/scanner"
	if err := changed.Validate(); err == nil {
		t.Fatal("unapproved download host must be rejected")
	}
	changed.Tools[0].URL = base.Tools[0].URL
	changed.Tools[0].SHA256 = "sha256:abc"
	if err := changed.Validate(); err == nil {
		t.Fatal("non-canonical checksum must be rejected")
	}
}
