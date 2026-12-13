package capability

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

const SupplyChainToolLockSchema = "opshub-supply-chain-tools/v1"

//go:embed supply-chain-tools.lock.json
var embeddedSupplyChainToolLock []byte

type VerificationTool struct {
	Name             string `json:"name"`
	Version          string `json:"version"`
	URL              string `json:"url"`
	SHA256           string `json:"sha256"`
	ExecutableSHA256 string `json:"executableSha256"`
}

type VerificationToolLock struct {
	SchemaVersion string             `json:"schemaVersion"`
	Target        string             `json:"target"`
	Tools         []VerificationTool `json:"tools"`
}

var toolVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:[-+][A-Za-z0-9.-]+)?$`)

func LoadVerificationToolLock() (VerificationToolLock, error) {
	var lock VerificationToolLock
	decoder := json.NewDecoder(strings.NewReader(string(embeddedSupplyChainToolLock)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&lock); err != nil {
		return VerificationToolLock{}, fmt.Errorf("decode supply-chain tool lock: %w", err)
	}
	if err := lock.Validate(); err != nil {
		return VerificationToolLock{}, err
	}
	return lock, nil
}

func (lock VerificationToolLock) Validate() error {
	if lock.SchemaVersion != SupplyChainToolLockSchema || lock.Target != "linux-amd64" {
		return errors.New("unsupported supply-chain tool lock schema or target")
	}
	if len(lock.Tools) == 0 {
		return errors.New("supply-chain tool lock is empty")
	}
	seen := make(map[string]struct{}, len(lock.Tools))
	for _, tool := range lock.Tools {
		if tool.Name == "" || !toolVersionPattern.MatchString(tool.Version) {
			return fmt.Errorf("invalid locked tool identity %q", tool.Name)
		}
		if _, duplicate := seen[tool.Name]; duplicate {
			return fmt.Errorf("duplicate locked tool %q", tool.Name)
		}
		seen[tool.Name] = struct{}{}
		if !sha256Pattern.MatchString(tool.SHA256) {
			return fmt.Errorf("locked tool %q has invalid sha256", tool.Name)
		}
		if !sha256Pattern.MatchString(tool.ExecutableSHA256) {
			return fmt.Errorf("locked tool %q has invalid executable sha256", tool.Name)
		}
		parsed, err := url.Parse(tool.URL)
		if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" {
			return fmt.Errorf("locked tool %q has unsafe download URL", tool.Name)
		}
		if !allowedToolHost(parsed.Hostname()) {
			return fmt.Errorf("locked tool %q uses unapproved download host", tool.Name)
		}
	}
	return nil
}

func (lock VerificationToolLock) Fingerprint() string {
	values := make([]string, 0, len(lock.Tools))
	for _, tool := range lock.Tools {
		values = append(values, strings.Join([]string{tool.Name, tool.Version, tool.SHA256, tool.ExecutableSHA256}, "@"))
	}
	sort.Strings(values)
	return strings.Join(values, ";")
}

func allowedToolHost(host string) bool {
	switch strings.ToLower(host) {
	case "github.com", "get.helm.sh", "dl.k8s.io":
		return true
	default:
		return false
	}
}
