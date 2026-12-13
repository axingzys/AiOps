package capability

import (
	"strings"
	"testing"
	"time"
)

func TestNewUIDUsesULIDShape(t *testing.T) {
	first, err := NewUID()
	if err != nil {
		t.Fatalf("NewUID: %v", err)
	}
	second, err := NewUID()
	if err != nil {
		t.Fatalf("NewUID: %v", err)
	}
	if len(first) != 26 || strings.ToUpper(first) != first || first == second {
		t.Fatalf("unexpected UIDs: %q %q", first, second)
	}
}

func TestETagRoundTrip(t *testing.T) {
	token := ETag("01JTEST", 7, time.Unix(1, 2))
	quoted, err := QuoteETag(token)
	if err != nil {
		t.Fatalf("QuoteETag: %v", err)
	}
	parsed, err := ParseIfMatch(quoted)
	if err != nil || parsed != token {
		t.Fatalf("ParseIfMatch = %q, %v", parsed, err)
	}
	if _, err := ParseIfMatch(token); err == nil {
		t.Fatal("unquoted If-Match must fail")
	}
}

func TestDeterministicUIDIsStableAndNamespaced(t *testing.T) {
	timestamp := time.Unix(123, 456)
	first := DeterministicUID(timestamp, "legacy-addon", "42")
	if first != DeterministicUID(timestamp, "legacy-addon", "42") || len(first) != 26 {
		t.Fatalf("deterministic UID is not stable: %q", first)
	}
	if first == DeterministicUID(timestamp, "legacy-task", "42") {
		t.Fatal("deterministic UID namespace must affect output")
	}
}

func TestRequestHashIsDeterministic(t *testing.T) {
	left, err := RequestHash(map[string]interface{}{"b": 2, "a": 1})
	if err != nil {
		t.Fatal(err)
	}
	right, err := RequestHash(map[string]interface{}{"a": 1, "b": 2})
	if err != nil {
		t.Fatal(err)
	}
	if left != right {
		t.Fatalf("hashes differ: %s != %s", left, right)
	}
}

func TestValidateIdempotencyKey(t *testing.T) {
	if err := ValidateIdempotencyKey("install:01JTEST"); err != nil {
		t.Fatalf("valid key: %v", err)
	}
	if err := ValidateIdempotencyKey("short"); err == nil {
		t.Fatal("short key must fail")
	}
}
