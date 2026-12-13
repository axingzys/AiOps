package gateway

import (
	"bytes"
	"encoding/asn1"
	"errors"
	"testing"
)

// Encode the official protocol's EXPLICIT context tags, keeping test fields
// separate so malformed/duplicate fields cannot be normalized by a struct decoder.
func cleanPathTestField(t *testing.T, tag int, value any) []byte {
	t.Helper()
	var encoded []byte
	var err error
	if text, ok := value.(string); ok {
		encoded, err = asn1.MarshalWithParams(text, "utf8")
	} else {
		encoded, err = asn1.Marshal(value)
	}
	if err != nil {
		t.Fatal(err)
	}
	result, err := asn1.Marshal(asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: tag, IsCompound: true, Bytes: encoded})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func cleanPathTestPDU(t *testing.T, fields ...[]byte) []byte {
	t.Helper()
	result, err := asn1.Marshal(asn1.RawValue{Tag: asn1.TagSequence, IsCompound: true, Bytes: bytes.Join(fields, nil)})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestValidateCleanPathRequestBindsSession(t *testing.T) {
	const token = "session-A-token"
	const destination = "192.0.2.1:3389"
	version := cleanPathTestField(t, 0, 3390)
	dst := cleanPathTestField(t, 2, destination)
	auth := cleanPathTestField(t, 3, token)
	x224 := cleanPathTestField(t, 6, []byte{3, 0, 0, 19, 14, 224, 0, 0, 0, 0, 0, 1, 0, 8, 0, 3, 0, 0, 0})
	valid := cleanPathTestPDU(t, version, dst, auth, x224)
	if err := ValidateCleanPathRequest(valid, token, destination); err != nil {
		t.Fatal(err)
	}
	withOptional := cleanPathTestPDU(t, version, dst, auth, cleanPathTestField(t, 4, ""), cleanPathTestField(t, 5, ""), x224)
	if err := ValidateCleanPathRequest(withOptional, token, destination); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		frame       []byte
		token, dest string
	}{
		"other session token":        {valid, "session-B-token", destination},
		"other destination":          {valid, token, "192.0.2.2:3389"},
		"empty expected token":       {valid, "", destination},
		"empty expected destination": {valid, token, ""},
		"missing token":              {cleanPathTestPDU(t, version, dst, x224), token, destination},
		"missing destination":        {cleanPathTestPDU(t, version, auth, x224), token, destination},
		"missing version":            {cleanPathTestPDU(t, dst, auth, x224), token, destination},
		"wrong version":              {cleanPathTestPDU(t, cleanPathTestField(t, 0, 3389), dst, auth, x224), token, destination},
		"missing x224":               {cleanPathTestPDU(t, version, dst, auth), token, destination},
		"empty x224":                 {cleanPathTestPDU(t, version, dst, auth, cleanPathTestField(t, 6, []byte{})), token, destination},
		"duplicate token":            {cleanPathTestPDU(t, version, dst, auth, cleanPathTestField(t, 3, "session-B-token"), x224), token, destination},
		"out of order":               {cleanPathTestPDU(t, version, auth, dst, x224), token, destination},
		"response field":             {cleanPathTestPDU(t, version, dst, auth, x224, cleanPathTestField(t, 9, destination)), token, destination},
		"wrong auth type":            {cleanPathTestPDU(t, version, dst, cleanPathTestField(t, 3, []byte(token)), x224), token, destination},
		"invalid utf8":               {cleanPathTestPDU(t, version, dst, auth, []byte{0xa4, 3, 0x0c, 1, 0xff}, x224), token, destination},
		"extra explicit value":       {cleanPathTestPDU(t, version, dst, []byte{0xa3, 6, 0x0c, 1, 'a', 0x0c, 1, 'b'}, x224), token, destination},
		"trailing data":              {append(append([]byte(nil), valid...), 0), token, destination},
		"multiple pdus":              {append(append([]byte(nil), valid...), valid...), token, destination},
		"truncated":                  {valid[:len(valid)-1], token, destination},
		"non sequence":               {auth, token, destination},
		"indefinite length":          {[]byte{0x30, 0x80, 0, 0}, token, destination},
		"oversized":                  {make([]byte, MaxCleanPathRequestBytes+1), token, destination},
		"empty":                      {nil, token, destination},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if err := ValidateCleanPathRequest(tc.frame, tc.token, tc.dest); !errors.Is(err, ErrInvalidRequest) || err.Error() != ErrInvalidRequest.Error() {
				t.Fatalf("expected sanitized invalid request, got %v", err)
			}
		})
	}
}

func FuzzValidateCleanPathRequest(f *testing.F) {
	f.Add([]byte{0x30, 0})
	f.Add([]byte{0x30, 0x06, 0xa0, 0x04, 0x02, 0x02, 0x0d, 0x3e})
	f.Fuzz(func(t *testing.T, frame []byte) {
		err := ValidateCleanPathRequest(frame, "test-token", "192.0.2.1:3389")
		if err != nil && !errors.Is(err, ErrInvalidRequest) {
			t.Fatal("unexpected error class")
		}
	})
}
