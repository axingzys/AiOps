// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

// MySQL stores native JSON in a binary representation and may return object
// keys and insignificant whitespace differently from the bytes inserted by the
// application. The receipt MAC must bind JSON semantics, not those unstable
// storage bytes.
func TestCapabilityIntegrationReceiptBindingSurvivesMySQLJSONNormalization(t *testing.T) {
	now := time.Date(2026, 9, 5, 12, 0, 0, 123000000, time.UTC)
	receipt := model.IntegrationTestReceipt{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: "01K47Y3P8M0000000000000001"},
		ClusterID:            9201, IntegrationKey: "logging", OperatorID: 7, Intent: string(CapabilityIntegrationIntentCreate),
		CanonicalConfigRedacted: `{"longer":{"z":2,"a":1},"a":1}`,
		RequestHash:             strings.Repeat("a", 64), IdempotencyKey: "integration-json-round-trip",
		CreatedAt: now, ExpiresAt: now.Add(10 * time.Minute),
	}
	result := persistedCapabilityIntegrationReceiptResult{
		Probe:       CapabilityIntegrationProbeResult{Health: "Healthy", Capabilities: map[string]bool{"query": true}},
		ExecutorRef: "kind-executor", ExecutorCredentialVersion: "v1",
	}

	before, err := capabilityIntegrationReceiptBindingPayload(receipt, result)
	if err != nil {
		t.Fatalf("binding payload before storage: %v", err)
	}
	receipt.CanonicalConfigRedacted = `{ "a": 1, "longer": { "a": 1, "z": 2 } }`
	after, err := capabilityIntegrationReceiptBindingPayload(receipt, result)
	if err != nil {
		t.Fatalf("binding payload after MySQL normalization: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("binding payload changed across MySQL JSON normalization:\nbefore=%s\nafter=%s", before, after)
	}

	codec, err := NewVersionedHMACCapabilityIntegrationTokenCodec("receipt-v1", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	mac, keyVersion, err := codec.SignBinding(before)
	if err != nil {
		t.Fatal(err)
	}
	result.ReceiptBindingMAC, result.ReceiptBindingKeyVersion = mac, keyVersion
	if !verifyCapabilityIntegrationReceipt(receipt, result, codec) {
		t.Fatal("receipt MAC did not survive MySQL JSON normalization")
	}
}

func TestCapabilityIntegrationReceiptBindingRejectsInvalidStoredJSON(t *testing.T) {
	receipt := model.IntegrationTestReceipt{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: "01K47Y3P8M0000000000000001"},
		ClusterID:            9201, IntegrationKey: "logging", OperatorID: 7,
		CanonicalConfigRedacted: `{`, RequestHash: strings.Repeat("a", 64), IdempotencyKey: "integration-json-invalid",
		CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(time.Minute),
	}
	if _, err := capabilityIntegrationReceiptBindingPayload(receipt, persistedCapabilityIntegrationReceiptResult{}); err == nil {
		t.Fatal("invalid stored JSON unexpectedly produced an attestation payload")
	}
}
