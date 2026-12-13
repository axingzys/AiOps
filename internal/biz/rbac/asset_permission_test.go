package rbac

import "testing"

func TestUintArrayValueNormalizesNilToEmptyJSONArray(t *testing.T) {
	value, err := UintArray(nil).Value()
	if err != nil {
		t.Fatalf("Value() error = %v", err)
	}
	if value != "[]" {
		t.Fatalf("Value() = %q, want []", value)
	}
}
