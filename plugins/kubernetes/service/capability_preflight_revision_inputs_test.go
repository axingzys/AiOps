// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"errors"
	"reflect"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestResolveCapabilityPreflightRevisionInputsDerivesWithheldSecretRefs(t *testing.T) {
	stored := []string{
		"k8s-secret://clusters/cluster-kind/namespaces/observability/secrets/loki-auth?resourceVersion=44",
		"opshub-secret://tenants/tenant-a/secrets/loki-storage?version=7",
	}
	revision := model.Revision{
		EffectiveValuesRedactedJSON: `{"replicas":1}`,
		SecretRefsJSON: `[` +
			`{"provider":"k8s-secret","clusterUid":"cluster-kind","namespace":"observability","name":"loki-auth","resourceVersion":"44"},` +
			`{"provider":"opshub-secret","tenantUid":"tenant-a","secretUid":"loki-storage","version":"7"}` +
			`]`,
	}

	values, refs, err := resolveCapabilityPreflightRevisionInputs(revision, nil)
	if err != nil {
		t.Fatalf("derive immutable SecretRefs: %v", err)
	}
	if values["replicas"] == nil || len(refs) != len(stored) {
		t.Fatalf("derived revision inputs = values %#v refs %#v", values, refs)
	}
	actual := make([]string, 0, len(refs))
	for _, ref := range refs {
		actual = append(actual, ref.String())
	}
	if !reflect.DeepEqual(actual, stored) {
		t.Fatalf("derived SecretRefs = %#v, want %#v", actual, stored)
	}

	if _, _, err := resolveCapabilityPreflightRevisionInputs(revision, stored); err != nil {
		t.Fatalf("exact legacy SecretRef echo was rejected: %v", err)
	}
	for name, requested := range map[string][]string{
		"partial":    stored[:1],
		"reordered":  {stored[1], stored[0]},
		"substitute": {stored[0], "opshub-secret://tenants/tenant-a/secrets/other?version=7"},
		"extra":      {stored[0], stored[1], stored[1]},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := resolveCapabilityPreflightRevisionInputs(revision, requested); !errors.Is(err, ErrCapabilityPreflightInvalid) {
				t.Fatalf("unsafe requested SecretRefs accepted: %#v error=%v", requested, err)
			}
		})
	}
}

func TestResolveCapabilityPreflightRevisionInputsFailsClosedOnInvalidStoredEvidence(t *testing.T) {
	for _, test := range []struct {
		name     string
		revision model.Revision
		want     error
	}{
		{name: "invalid values", revision: model.Revision{EffectiveValuesRedactedJSON: `{`, SecretRefsJSON: `[]`}, want: ErrCapabilityPreflightResolutionUnavailable},
		{name: "invalid refs", revision: model.Revision{EffectiveValuesRedactedJSON: `{}`, SecretRefsJSON: `[{"provider":"opshub-secret"}]`}, want: ErrCapabilityPreflightInvalid},
		{
			name: "unsorted refs",
			revision: model.Revision{
				EffectiveValuesRedactedJSON: `{}`,
				SecretRefsJSON: `[` +
					`{"provider":"opshub-secret","tenantUid":"tenant-a","secretUid":"z","version":"1"},` +
					`{"provider":"opshub-secret","tenantUid":"tenant-a","secretUid":"a","version":"1"}` +
					`]`,
			},
			want: ErrCapabilityPreflightInvalid,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, _, err := resolveCapabilityPreflightRevisionInputs(test.revision, nil); !errors.Is(err, test.want) {
				t.Fatalf("invalid immutable evidence accepted: error=%v", err)
			}
		})
	}
}

func TestResolveCapabilityPreflightRevisionSecretBindingsDerivesWithheldBindings(t *testing.T) {
	const canonicalRef = "opshub-secret://tenants/tenant-a/secrets/loki-storage?version=7"
	ref, err := capability.ParseSecretRef(canonicalRef)
	if err != nil {
		t.Fatalf("parse fixture SecretRef: %v", err)
	}
	source := []lifecycle.SecretRefBinding{{
		BindingKey: "object-storage", SecretRef: canonicalRef, RequiredKeys: []string{"password", "username"},
	}}
	operationID := uint64(41)
	preflight := model.Preflight{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 7},
		ConsumedOperationID:  &operationID,
		TargetJSON: `{"namespace":"observability","releaseName":"loki","secretRefBindings":[` +
			`{"bindingKey":"object-storage","secretRef":"` + canonicalRef + `","requiredKeys":["password","username"]}]}`,
	}
	installation := model.Installation{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 8, UID: "01K4A000000000000000000001"},
		Namespace:            "observability", ReleaseName: "loki",
	}

	bindings, err := resolveCapabilityPreflightRevisionSecretBindings(
		preflight, installation, []capability.CanonicalSecretRef{ref}, nil,
	)
	if err != nil || !reflect.DeepEqual(bindings, source) {
		t.Fatalf("derive immutable SecretRef bindings = %#v, error=%v, want %#v", bindings, err, source)
	}
	if _, err := resolveCapabilityPreflightRevisionSecretBindings(
		preflight, installation, []capability.CanonicalSecretRef{ref}, source,
	); err != nil {
		t.Fatalf("exact compatibility binding echo was rejected: %v", err)
	}

	altered := []lifecycle.SecretRefBinding{{
		BindingKey: "other", SecretRef: canonicalRef, RequiredKeys: []string{"password", "username"},
	}}
	if _, err := resolveCapabilityPreflightRevisionSecretBindings(
		preflight, installation, []capability.CanonicalSecretRef{ref}, altered,
	); !errors.Is(err, ErrCapabilityPreflightInvalid) {
		t.Fatalf("altered compatibility binding accepted: %v", err)
	}
	wrongInstallation := installation
	wrongInstallation.ReleaseName = "other"
	if _, err := resolveCapabilityPreflightRevisionSecretBindings(
		preflight, wrongInstallation, []capability.CanonicalSecretRef{ref}, nil,
	); !errors.Is(err, ErrCapabilityPreflightResolutionUnavailable) {
		t.Fatalf("cross-release immutable binding source accepted: %v", err)
	}
	if _, err := resolveCapabilityPreflightRevisionSecretBindings(
		preflight, installation, nil, nil,
	); !errors.Is(err, ErrCapabilityPreflightResolutionUnavailable) {
		t.Fatalf("binding/reference cardinality mismatch accepted: %v", err)
	}
}

func TestEncodeCapabilityPreflightTargetBindingsPreservesSignedActionSpec(t *testing.T) {
	bindings := []lifecycle.SecretRefBinding{{
		BindingKey:   "object-storage",
		SecretRef:    "opshub-secret://tenants/tenant-a/secrets/loki-storage?version=7",
		RequiredKeys: []string{"password", "username"},
	}}
	encoded, err := encodeCapabilityPreflightTargetBindings(
		[]byte(`{"namespace":"observability","releaseName":"loki","installationId":"01K4A000000000000000000001","actionSpec":{"strategy":"apply"}}`),
		bindings,
	)
	if err != nil {
		t.Fatalf("encode server-derived bindings: %v", err)
	}
	decoded, err := decodeCapabilityPreflightTargetDocument(encoded)
	if err != nil || string(decoded.ActionSpec) != `{"strategy":"apply"}` ||
		!reflect.DeepEqual(decoded.SecretRefBindings, bindings) {
		t.Fatalf("effective target = %s decoded=%#v error=%v", encoded, decoded, err)
	}
}

func TestCapabilityPreflightRevisionInputsServerDerivedOnlyForImmutableRevisionActions(t *testing.T) {
	for _, action := range []capability.ActionName{
		capability.ActionInstallationRollback,
		capability.ActionInstallationReconcile,
		capability.ActionInstallationMigrate,
		capability.ActionInstallationResolveRecovery,
	} {
		if !capabilityPreflightRevisionInputsServerDerived(action) {
			t.Fatalf("immutable revision action %s cannot derive server-private inputs", action)
		}
	}
	for _, action := range []capability.ActionName{
		capability.ActionInstallationInstall,
		capability.ActionInstallationUpgrade,
		capability.ActionInstallationUninstall,
		capability.ActionName("future.action"),
	} {
		if capabilityPreflightRevisionInputsServerDerived(action) {
			t.Fatalf("client-input action %s unexpectedly permits server-derived SecretRefs", action)
		}
	}
}
