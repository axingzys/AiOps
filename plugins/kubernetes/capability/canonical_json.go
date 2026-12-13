// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package capability

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// CanonicalizeStoredJSON decodes one complete JSON value and re-encodes it in
// the deterministic representation used by encoding/json. This is required
// before signing values stored in native MySQL JSON columns: MySQL is allowed
// to rewrite insignificant whitespace and object-key order when a row is read
// back. Signing the canonical value keeps the attestation bound to JSON
// semantics instead of a database-specific byte representation.
func CanonicalizeStoredJSON(raw string, maximumBytes int) (string, error) {
	if maximumBytes <= 0 || len(raw) == 0 || len(raw) > maximumBytes {
		return "", errors.New("JSON value is empty or too large")
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", fmt.Errorf("decode JSON value: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return "", errors.New("JSON value contains trailing data")
	}
	value, err := canonicalizeStoredJSONValue(value)
	if err != nil {
		return "", err
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode canonical JSON value: %w", err)
	}
	if len(canonical) == 0 || len(canonical) > maximumBytes {
		return "", errors.New("canonical JSON value is empty or too large")
	}
	return string(canonical), nil
}

func canonicalizeStoredJSONValue(value any) (any, error) {
	switch typed := value.(type) {
	case json.Number:
		canonical, err := canonicalStoredJSONNumber(typed.String())
		if err != nil {
			return nil, err
		}
		return json.RawMessage(canonical), nil
	case map[string]any:
		for key, child := range typed {
			canonical, err := canonicalizeStoredJSONValue(child)
			if err != nil {
				return nil, err
			}
			typed[key] = canonical
		}
		return typed, nil
	case []any:
		for index, child := range typed {
			canonical, err := canonicalizeStoredJSONValue(child)
			if err != nil {
				return nil, err
			}
			typed[index] = canonical
		}
		return typed, nil
	default:
		return value, nil
	}
}

// canonicalStoredJSONNumber returns one exact decimal representation for all
// lexically different JSON numbers with the same mathematical value. MySQL's
// binary JSON is allowed to turn 1e3 into 1000.0 and 1.2300 into 1.23. Using a
// decimal coefficient and exponent avoids float64 precision loss while making
// both forms attest to the same bytes.
func canonicalStoredJSONNumber(raw string) (string, error) {
	negative := strings.HasPrefix(raw, "-")
	if negative {
		raw = strings.TrimPrefix(raw, "-")
	}
	mantissa, exponentText, hasExponent := raw, "", false
	if index := strings.IndexAny(raw, "eE"); index >= 0 {
		mantissa, exponentText, hasExponent = raw[:index], raw[index+1:], true
	}
	exponent := int64(0)
	var err error
	if hasExponent {
		exponent, err = strconv.ParseInt(exponentText, 10, 64)
		if err != nil {
			return "", errors.New("JSON number exponent is outside the supported range")
		}
	}
	integer, fraction := mantissa, ""
	if index := strings.IndexByte(mantissa, '.'); index >= 0 {
		integer, fraction = mantissa[:index], mantissa[index+1:]
	}
	if integer == "" || int64(len(fraction)) > math.MaxInt64 || exponent < math.MinInt64+int64(len(fraction)) {
		return "", errors.New("JSON number is outside the supported range")
	}
	digits := strings.TrimLeft(integer+fraction, "0")
	if digits == "" {
		return "0", nil
	}
	scale := exponent - int64(len(fraction))
	for len(digits) > 1 && digits[len(digits)-1] == '0' {
		if scale == math.MaxInt64 {
			return "", errors.New("JSON number is outside the supported range")
		}
		digits = digits[:len(digits)-1]
		scale++
	}
	prefix := ""
	if negative {
		prefix = "-"
	}
	if scale == 0 {
		return prefix + digits, nil
	}
	return prefix + digits + "e" + strconv.FormatInt(scale, 10), nil
}
