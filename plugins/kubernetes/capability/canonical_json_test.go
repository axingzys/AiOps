// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package capability

import "testing"

func TestCanonicalizeStoredJSONIgnoresMySQLFormatting(t *testing.T) {
	left, err := CanonicalizeStoredJSON(` { "longer": [ { "z": 2, "a": 1.2300 } ], "a": 1e3, "zero": -0.0 } `, 1024)
	if err != nil {
		t.Fatal(err)
	}
	right, err := CanonicalizeStoredJSON(`{"zero":0,"a":1000.0,"longer":[{"a":1.23,"z":2.0}]}`, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if left != right || left != `{"a":1e3,"longer":[{"a":123e-2,"z":2}],"zero":0}` {
		t.Fatalf("canonical JSON differs: %q != %q", left, right)
	}
}

func TestCanonicalizeStoredJSONPreservesLargeIntegerPrecision(t *testing.T) {
	canonical, err := CanonicalizeStoredJSON(`{"large":9007199254740993,"small":0.001}`, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if canonical != `{"large":9007199254740993,"small":1e-3}` {
		t.Fatalf("canonical JSON lost exact decimal precision: %s", canonical)
	}
}

func TestCanonicalizeStoredJSONRejectsUnsafeInput(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		maximum int
	}{
		{name: "empty", raw: "", maximum: 1024},
		{name: "too large", raw: `{}`, maximum: 1},
		{name: "trailing", raw: `{} true`, maximum: 1024},
		{name: "malformed", raw: `{`, maximum: 1024},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := CanonicalizeStoredJSON(test.raw, test.maximum); err == nil {
				t.Fatalf("CanonicalizeStoredJSON(%q, %d) unexpectedly succeeded", test.raw, test.maximum)
			}
		})
	}
}
