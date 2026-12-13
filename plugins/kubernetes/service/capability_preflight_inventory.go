// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
)

type capabilityPreflightResourceIdentity struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name"`
	Phase      string `json:"phase"`
}

// validateCapabilityPreflightResourceInventory prevents a migration from
// adopting a chart whose deterministic render differs from the immutable
// inventory imported for the legacy release. Unknown fields, duplicate
// identities, empty inventories and phase mismatches all fail closed.
func validateCapabilityPreflightResourceInventory(raw string, bundle lifecycle.RenderedBundle) error {
	expected, err := decodeCapabilityPreflightResourceInventory(raw)
	if err != nil {
		return ErrCapabilityPreflightEvidenceUnsafe
	}
	actual := make([]capabilityPreflightResourceIdentity, 0, len(bundle.CRDs)+len(bundle.Regular))
	for _, phase := range []struct {
		name    string
		objects []lifecycle.RenderedObject
	}{{name: "crd", objects: bundle.CRDs}, {name: "regular", objects: bundle.Regular}} {
		for _, object := range phase.objects {
			item := capabilityPreflightResourceIdentity{
				APIVersion: object.APIVersion, Kind: object.Kind, Namespace: object.Namespace,
				Name: object.Name, Phase: phase.name,
			}
			if !validCapabilityPreflightResourceIdentity(item) {
				return ErrCapabilityPreflightEvidenceUnsafe
			}
			actual = append(actual, item)
		}
	}
	if len(actual) == 0 {
		return ErrCapabilityPreflightEvidenceUnsafe
	}
	sortCapabilityPreflightResourceInventory(expected)
	sortCapabilityPreflightResourceInventory(actual)
	expectedJSON, expectedErr := json.Marshal(expected)
	actualJSON, actualErr := json.Marshal(actual)
	if expectedErr != nil || actualErr != nil || !bytes.Equal(expectedJSON, actualJSON) {
		return ErrCapabilityPreflightEvidenceUnsafe
	}
	return nil
}

// ValidateCapabilityMigrationResourceInventory is re-used by the isolated
// execution guard so a base Revision edited after preflight cannot introduce a
// hidden Helm old-minus-new deletion set.
func ValidateCapabilityMigrationResourceInventory(raw string, bundle lifecycle.RenderedBundle) error {
	return validateCapabilityPreflightResourceInventory(raw, bundle)
}

func decodeCapabilityPreflightResourceInventory(raw string) ([]capabilityPreflightResourceIdentity, error) {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	var items []capabilityPreflightResourceIdentity
	if err := decoder.Decode(&items); err != nil || len(items) == 0 {
		return nil, ErrCapabilityPreflightEvidenceUnsafe
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, ErrCapabilityPreflightEvidenceUnsafe
	}
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if !validCapabilityPreflightResourceIdentity(item) {
			return nil, ErrCapabilityPreflightEvidenceUnsafe
		}
		key := capabilityPreflightResourceIdentityKey(item)
		if _, duplicate := seen[key]; duplicate {
			return nil, ErrCapabilityPreflightEvidenceUnsafe
		}
		seen[key] = struct{}{}
	}
	return items, nil
}

func validCapabilityPreflightResourceIdentity(item capabilityPreflightResourceIdentity) bool {
	return strings.TrimSpace(item.APIVersion) == item.APIVersion && item.APIVersion != "" &&
		strings.TrimSpace(item.Kind) == item.Kind && item.Kind != "" &&
		strings.TrimSpace(item.Namespace) == item.Namespace &&
		strings.TrimSpace(item.Name) == item.Name && item.Name != "" &&
		(item.Phase == "crd" || item.Phase == "regular") &&
		!strings.ContainsAny(strings.Join([]string{item.APIVersion, item.Kind, item.Namespace, item.Name}, ""), "\x00\r\n")
}

func sortCapabilityPreflightResourceInventory(items []capabilityPreflightResourceIdentity) {
	sort.Slice(items, func(left, right int) bool {
		return capabilityPreflightResourceIdentityKey(items[left]) < capabilityPreflightResourceIdentityKey(items[right])
	})
}

func capabilityPreflightResourceIdentityKey(item capabilityPreflightResourceIdentity) string {
	return strings.Join([]string{item.Phase, item.APIVersion, item.Kind, item.Namespace, item.Name}, "\x00")
}
