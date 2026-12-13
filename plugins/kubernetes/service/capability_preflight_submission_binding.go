// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
)

// GetExecutionBindingForOperationSubmission verifies the signed, actor- and
// cluster-scoped receipt without applying its time policy. This narrow bridge
// exists so the submission transaction can return an already accepted,
// exactly-bound idempotent Operation after the receipt expires. A fresh
// submission still checks expiry while holding the receipt row.
func (service *CapabilityPreflightService) GetExecutionBindingForOperationSubmission(
	ctx context.Context,
	clusterID, actorID uint64,
	token string,
) (CapabilityPreflightExecutionBinding, error) {
	if service == nil || service.repository == nil || service.tokens == nil || clusterID == 0 || actorID == 0 {
		return CapabilityPreflightExecutionBinding{}, ErrCapabilityPreflightNotFound
	}
	codec, ok := service.tokens.(interface {
		verifyScopeWithoutExpiry(string, uint64, uint64) (string, time.Time, error)
	})
	if !ok {
		return CapabilityPreflightExecutionBinding{}, ErrCapabilityPreflightNotFound
	}
	uid, tokenExpiry, err := codec.verifyScopeWithoutExpiry(token, clusterID, actorID)
	if err != nil {
		return CapabilityPreflightExecutionBinding{}, err
	}
	receipt, err := service.repository.GetByUIDScope(ctx, uid, clusterID, actorID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return CapabilityPreflightExecutionBinding{}, ErrCapabilityPreflightNotFound
		}
		return CapabilityPreflightExecutionBinding{}, err
	}
	if receipt.ExpiresAt.UTC().Unix() != tokenExpiry.Unix() {
		return CapabilityPreflightExecutionBinding{}, ErrCapabilityPreflightEvidenceUnsafe
	}
	persisted, err := decodePersistedCapabilityPreflightResult(receipt.ResultJSON)
	if err != nil {
		return CapabilityPreflightExecutionBinding{}, err
	}
	if normalizeCapabilityPreflightPackageKey(persisted.PackageKey) != persisted.PackageKey || persisted.PackageKey == "" {
		return CapabilityPreflightExecutionBinding{}, ErrCapabilityPreflightEvidenceUnsafe
	}
	if err := service.verifyReceiptBinding(receipt, persisted); err != nil {
		return CapabilityPreflightExecutionBinding{}, err
	}
	return capabilityPreflightExecutionBinding(receipt, persisted)
}

func (codec *HMACCapabilityPreflightTokenCodec) verifyScopeWithoutExpiry(
	token string,
	clusterID, actorID uint64,
) (string, time.Time, error) {
	if codec == nil || len(codec.key) < 32 || clusterID == 0 || actorID == 0 ||
		strings.TrimSpace(token) != token || len(token) > 160 {
		return "", time.Time{}, ErrCapabilityPreflightNotFound
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || !capabilityPreflightUIDPattern.MatchString(parts[0]) || parts[1] == "" {
		return "", time.Time{}, ErrCapabilityPreflightNotFound
	}
	expiresUnix, err := strconv.ParseInt(parts[1], 36, 64)
	if err != nil || expiresUnix <= 0 {
		return "", time.Time{}, ErrCapabilityPreflightNotFound
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) != sha256.Size || base64.RawURLEncoding.EncodeToString(signature) != parts[2] {
		return "", time.Time{}, ErrCapabilityPreflightNotFound
	}
	payload := capabilityPreflightTokenPayload(parts[0], clusterID, actorID, parts[1])
	mac := hmac.New(sha256.New, codec.key)
	_, _ = mac.Write([]byte(payload))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return "", time.Time{}, ErrCapabilityPreflightNotFound
	}
	return parts[0], time.Unix(expiresUnix, 0).UTC(), nil
}

func capabilityPreflightExecutionBinding(
	receipt model.Preflight,
	persisted persistedCapabilityPreflightResult,
) (CapabilityPreflightExecutionBinding, error) {
	target, err := parseCapabilityOperationSubmissionTarget(receipt)
	if err != nil {
		return CapabilityPreflightExecutionBinding{}, ErrCapabilityPreflightEvidenceUnsafe
	}
	return CapabilityPreflightExecutionBinding{
		PreflightUID: receipt.UID, ClusterID: receipt.ClusterID, ActorID: receipt.OperatorID,
		ClusterUID: persisted.ClusterUID, ActorUID: persisted.ActorUID, ActorTenantUID: persisted.ActorTenantUID,
		PackageKey: persisted.PackageKey, PackageVersionID: receipt.PackageVersionID,
		Action: capability.ActionName(receipt.Action), ArtifactDigest: receipt.ArtifactDigest,
		DisplayManifestDigest: receipt.DisplayManifestDigest, ResourceBaselineHash: receipt.ResourceBaselineHash,
		RiskSetHash: receipt.RiskSetHash, ExecutionBundleMAC: receipt.ExecutionBundleMAC,
		ExecutionMACKeyVersion: receipt.MACKeyVersion, ExecutorRef: persisted.ExecutorRef,
		ExecutorCredentialVersion: persisted.ExecutorCredentialVersion, Namespace: persisted.Namespace,
		ReleaseName: persisted.ReleaseName, InstallationUID: target.InstallationUID,
		OwnershipEpoch: target.OwnershipEpoch, ExpiresAt: receipt.ExpiresAt.UTC(),
	}, nil
}
