// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func resolveCapabilityPreflightUISchema(version model.PackageVersion) (lifecycle.UISchema, error) {
	valuesSchema, err := canonicalCapabilityPreflightCatalogJSON(version.ValuesSchemaJSON)
	if err != nil || !constantTimeCapabilityPreflightJSONDigest(valuesSchema, version.ValuesSchemaDigest) {
		return lifecycle.UISchema{}, ErrCapabilityPreflightResolutionUnavailable
	}
	uiSchema, err := canonicalCapabilityPreflightCatalogJSON(version.UISchemaJSON)
	if err != nil || !constantTimeCapabilityPreflightJSONDigest(uiSchema, version.UISchemaDigest) {
		return lifecycle.UISchema{}, ErrCapabilityPreflightResolutionUnavailable
	}
	parsed, err := lifecycle.ParseAndValidateUISchema(
		uiSchema,
		valuesSchema,
		lifecycle.ManagedLifecycleUISchemaPolicy(),
	)
	if err != nil {
		return lifecycle.UISchema{}, ErrCapabilityPreflightResolutionUnavailable
	}
	return parsed, nil
}

func resolveCapabilityPreflightSecretBindings(
	schema lifecycle.UISchema,
	bindings []lifecycle.SecretRefBinding,
	requestRefs []capability.CanonicalSecretRef,
	values map[string]interface{},
	scope capability.SecretScope,
) ([]lifecycle.SecretRefBinding, error) {
	normalized, err := lifecycle.NormalizeSecretRefBindingsAgainstSchema(schema, bindings, requestRefs, values, scope)
	if err != nil {
		return nil, ErrCapabilityPreflightInvalid
	}
	return normalized, nil
}

func injectCapabilityPreflightSecretTargetNames(
	values map[string]interface{},
	schema lifecycle.UISchema,
	specs []lifecycle.SecretMaterializationSpec,
) (map[string]interface{}, error) {
	names := make(map[string]string, len(specs))
	for _, spec := range specs {
		if _, duplicate := names[spec.BindingKey]; duplicate {
			return nil, ErrCapabilityPreflightInvalid
		}
		names[spec.BindingKey] = spec.Target.Name
	}
	injected, err := lifecycle.InjectSecretBindingNames(values, schema, names)
	if err != nil {
		return nil, ErrCapabilityPreflightInvalid
	}
	return injected, nil
}

func canonicalCapabilityPreflightCatalogJSON(raw string) ([]byte, error) {
	canonical, err := capability.CanonicalizeStoredJSON(raw, 2<<20)
	if err != nil || len(canonical) == 0 || canonical[0] != '{' {
		return nil, errors.New("catalog JSON is invalid")
	}
	return []byte(canonical), nil
}

func constantTimeCapabilityPreflightJSONDigest(canonical []byte, expected string) bool {
	expected = strings.ToLower(strings.TrimSpace(expected))
	decoded, err := hex.DecodeString(expected)
	if err != nil || len(decoded) != sha256.Size {
		return false
	}
	digest := sha256.Sum256(canonical)
	return subtle.ConstantTimeCompare(digest[:], decoded) == 1
}
