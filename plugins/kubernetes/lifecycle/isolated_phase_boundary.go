// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	"k8s.io/client-go/rest"
)

const isolatedPhaseApprovalSchema = "opshub-isolated-phase-approval/v1"

var errIsolatedPhaseNotEnabled = errors.New("ISOLATED_PHASE_NOT_ENABLED")

// PhaseApprovalAuthenticator binds a phase-specific, redacted public digest
// to the full in-memory execution input. Implementations must keep key
// material outside DTOs, logs and events.
type PhaseApprovalAuthenticator interface {
	SignPhaseApproval(ctx context.Context, purpose string, payload []byte) (mac, keyVersion string, err error)
	VerifyPhaseApproval(ctx context.Context, purpose, keyVersion string, payload []byte, expectedMAC string) error
}

// HMACPhaseApprovalAuthenticator adapts the existing preflight signer and
// versioned execution-key resolver. The signer and resolver should be backed
// by the same managed key family; no key or full payload is returned.
type HMACPhaseApprovalAuthenticator struct {
	Signer BundleSigner
	Keys   VersionedHMACKeyResolver
}

func (authenticator HMACPhaseApprovalAuthenticator) SignPhaseApproval(
	ctx context.Context,
	purpose string,
	payload []byte,
) (string, string, error) {
	if ctx == nil || authenticator.Signer == nil || strings.TrimSpace(purpose) == "" {
		return "", "", errIsolatedPhaseNotEnabled
	}
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	bound := phaseApprovalPayload(purpose, payload)
	defer zeroPhaseBytes(bound)
	mac, keyVersion, err := authenticator.Signer.Sign(bound)
	if err != nil || strings.TrimSpace(mac) == "" || strings.TrimSpace(keyVersion) == "" {
		return "", "", errors.New("phase approval signing failed")
	}
	return mac, keyVersion, nil
}

func (authenticator HMACPhaseApprovalAuthenticator) VerifyPhaseApproval(
	ctx context.Context,
	purpose, keyVersion string,
	payload []byte,
	expectedMAC string,
) error {
	if ctx == nil || authenticator.Keys == nil || strings.TrimSpace(purpose) == "" ||
		strings.TrimSpace(keyVersion) == "" || strings.TrimSpace(expectedMAC) == "" {
		return errIsolatedPhaseNotEnabled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	key, err := authenticator.Keys.ResolveHMACKey(ctx, purpose, keyVersion)
	if err != nil || len(key) < 32 {
		zeroPhaseBytes(key)
		return errors.New("phase approval verification failed")
	}
	defer zeroPhaseBytes(key)
	bound := phaseApprovalPayload(purpose, payload)
	defer zeroPhaseBytes(bound)
	expected := hmacSHA256Hex(bound, key)
	defer zeroPhaseBytes(expected)
	actual := []byte(strings.TrimSpace(expectedMAC))
	if len(actual) != len(expected) || subtle.ConstantTimeCompare(actual, expected) != 1 {
		return errors.New("phase approval verification failed")
	}
	return nil
}

func phaseApprovalPayload(purpose string, payload []byte) []byte {
	result := make([]byte, 0, len(isolatedPhaseApprovalSchema)+len(purpose)+len(payload)+3)
	result = append(result, isolatedPhaseApprovalSchema...)
	result = append(result, 0)
	result = append(result, purpose...)
	result = append(result, 0)
	result = append(result, payload...)
	return result
}

func hmacSHA256Hex(payload, key []byte) []byte {
	// Reuse the shared implementation so verification stays byte-for-byte
	// compatible with the preflight execution-bundle signer.
	signer := HMACBundleSigner{KeyVersion: "phase", Key: key}
	encoded, _, err := signer.Sign(payload)
	if err != nil {
		return nil
	}
	return []byte(encoded)
}

type sealedPhaseTarget interface {
	Verify(context.Context, string, string, string) error
}

type isolatedKindPhaseTarget struct {
	gate *operation.IsolatedKindTargetGate
}

func (target isolatedKindPhaseTarget) Verify(
	ctx context.Context,
	clusterUID, credentialIdentity, credentialVersion string,
) error {
	if target.gate == nil || ctx == nil {
		return operation.ErrIsolatedKindTargetNotTrusted
	}
	_, _, err := target.gate.ResolveExecutorRESTConfig(ctx, clusterUID, credentialIdentity, credentialVersion)
	if err != nil {
		return fmt.Errorf("isolated phase target verification failed: %w", operation.ErrIsolatedKindTargetNotTrusted)
	}
	return nil
}

func resolveIsolatedKindPhaseTarget(
	ctx context.Context,
	gate *operation.IsolatedKindTargetGate,
	clusterUID, credentialIdentity, credentialVersion string,
) (sealedPhaseTarget, *rest.Config, error) {
	if gate == nil || ctx == nil || strings.TrimSpace(clusterUID) == "" ||
		strings.TrimSpace(credentialIdentity) == "" || strings.TrimSpace(credentialVersion) == "" {
		return nil, nil, operation.ErrIsolatedKindTargetNotTrusted
	}
	configuration, _, err := gate.ResolveExecutorRESTConfig(ctx, clusterUID, credentialIdentity, credentialVersion)
	if err != nil || configuration == nil {
		return nil, nil, operation.ErrIsolatedKindTargetNotTrusted
	}
	return isolatedKindPhaseTarget{gate: gate}, configuration, nil
}

func zeroPhaseBytes(value []byte) {
	for index := range value {
		value[index] = 0
	}
}
