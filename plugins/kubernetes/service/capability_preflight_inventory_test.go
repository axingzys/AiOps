// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"errors"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
)

func TestCapabilityPreflightResourceInventoryRequiresExactImmutableSet(t *testing.T) {
	bundle := lifecycle.RenderedBundle{
		CRDs:    []lifecycle.RenderedObject{{APIVersion: "apiextensions.k8s.io/v1", Kind: "CustomResourceDefinition", Name: "widgets.example.io"}},
		Regular: []lifecycle.RenderedObject{{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "logging", Name: "loki"}},
	}
	exact := `[{"apiVersion":"apps/v1","kind":"Deployment","namespace":"logging","name":"loki","phase":"regular"},{"apiVersion":"apiextensions.k8s.io/v1","kind":"CustomResourceDefinition","name":"widgets.example.io","phase":"crd"}]`
	if err := validateCapabilityPreflightResourceInventory(exact, bundle); err != nil {
		t.Fatalf("exact inventory rejected: %v", err)
	}
	for name, raw := range map[string]string{
		"empty":       `[]`,
		"missing":     `[{"apiVersion":"apps/v1","kind":"Deployment","namespace":"logging","name":"loki","phase":"regular"}]`,
		"extra":       exact[:len(exact)-1] + `,{"apiVersion":"v1","kind":"ConfigMap","namespace":"logging","name":"fake","phase":"regular"}]`,
		"wrong phase": `[{"apiVersion":"apps/v1","kind":"Deployment","namespace":"logging","name":"loki","phase":"crd"},{"apiVersion":"apiextensions.k8s.io/v1","kind":"CustomResourceDefinition","name":"widgets.example.io","phase":"crd"}]`,
		"unknown":     `[{"apiVersion":"apps/v1","kind":"Deployment","namespace":"logging","name":"loki","phase":"regular","uid":"client-controlled"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := validateCapabilityPreflightResourceInventory(raw, bundle); !errors.Is(err, ErrCapabilityPreflightEvidenceUnsafe) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}
