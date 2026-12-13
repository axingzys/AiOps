// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
)

func TestRepositoryJSONNormalizationSurvivesMySQLKeyAndWhitespaceRewrite(t *testing.T) {
	original := json.RawMessage(`{
		"type":"object",
		"properties":{
			"longerName":{"description":"value","type":"string"},
			"a":{"minimum":9007199254740993,"type":"integer"}
		}
	}`)
	mysqlStyle := json.RawMessage(`{ "properties": { "a": { "type": "integer", "minimum": 9007199254740993 }, "longerName": { "type": "string", "description": "value" } }, "type": "object" }`)

	left, err := normalizeJSON(original)
	if err != nil {
		t.Fatalf("normalize original: %v", err)
	}
	right, err := normalizeJSON(mysqlStyle)
	if err != nil {
		t.Fatalf("normalize MySQL-style value: %v", err)
	}
	if !bytes.Equal(left, right) {
		t.Fatalf("canonical repository JSON changed after MySQL rewrite:\nleft=%s\nright=%s", left, right)
	}
	if digestJSON(left) != digestJSON(right) {
		t.Fatal("repository JSON digest changed after MySQL rewrite")
	}
	if !bytes.Contains(left, []byte("9007199254740993")) {
		t.Fatalf("UseNumber precision was lost: %s", left)
	}
}

func TestRepositoryCandidateDigestSurvivesMySQLStyleRoundTrip(t *testing.T) {
	candidate := validRepositorySyncCandidate("1.2.3", 'a')
	valuesOriginal := json.RawMessage(`{"type":"object","properties":{"longerName":{"z":2,"a":1},"a":{"type":"integer"}}}`)
	uiOriginal := json.RawMessage(`{"ui:order":["longerName","a"],"a":{"ui:widget":"number"}}`)
	valuesCanonical, err := normalizeJSON(valuesOriginal)
	if err != nil {
		t.Fatal(err)
	}
	uiCanonical, err := normalizeJSON(uiOriginal)
	if err != nil {
		t.Fatal(err)
	}
	candidate.Version.ValuesSchemaJSON = valuesOriginal
	candidate.Version.ValuesSchemaDigest = digestJSON(valuesCanonical)
	candidate.Version.UISchemaJSON = uiOriginal
	candidate.Version.UISchemaDigest = digestJSON(uiCanonical)

	normalized, err := normalizeRepositorySyncCandidate(candidate)
	if err != nil {
		t.Fatalf("normalize candidate: %v", err)
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		t.Fatal(err)
	}
	var mysqlRoundTrip RepositorySyncCandidate
	if err := json.Unmarshal(encoded, &mysqlRoundTrip); err != nil {
		t.Fatal(err)
	}
	mysqlRoundTrip.Version.ValuesSchemaJSON = json.RawMessage(`{ "properties": { "a": { "type": "integer" }, "longerName": { "a": 1, "z": 2 } }, "type": "object" }`)
	mysqlRoundTrip.Version.UISchemaJSON = json.RawMessage(`{ "a": { "ui:widget": "number" }, "ui:order": [ "longerName", "a" ] }`)
	mysqlEncoded, err := json.Marshal(mysqlRoundTrip)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeRepositorySyncCandidate(string(mysqlEncoded))
	if err != nil {
		t.Fatalf("decode candidate after MySQL-style round trip: %v", err)
	}
	if !sameRepositorySyncCandidate(normalized, decoded) {
		t.Fatalf("candidate changed across MySQL-style round trip:\nnormalized=%s\ndecoded=%s", mustRepositoryJSONForTest(t, normalized), mustRepositoryJSONForTest(t, decoded))
	}
}

func TestRepositoryJSONNormalizationRejectsTrailingDocument(t *testing.T) {
	for _, raw := range []json.RawMessage{json.RawMessage(`{"ok":true} {}`), json.RawMessage(`{"ok":true} null`), json.RawMessage(`{`)} {
		if _, err := normalizeJSON(raw); !errors.Is(err, ErrRepositorySyncInvalidRequest) {
			t.Fatalf("normalizeJSON(%q) error = %v", raw, err)
		}
	}
}

func mustRepositoryJSONForTest(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}
