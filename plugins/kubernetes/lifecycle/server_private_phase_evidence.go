// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"encoding/hex"
	"errors"
	"sort"
	"strings"
)

const ServerPrivatePhaseEvidenceSchema = "opshub-server-private-phase-evidence/v1"

// ServerPrivatePhaseEvidence is persisted only inside the signed preflight
// ResultJSON. HTTP DTOs deliberately do not contain this type. It carries no
// Secret material; the MACs bind the exact in-memory phase inputs which must
// be reconstructed and re-resolved immediately before execution.
type ServerPrivatePhaseEvidence struct {
	SchemaVersion string                                      `json:"schemaVersion"`
	CRD           *ServerPrivateCRDPhaseApproval              `json:"crd,omitempty"`
	Secrets       *ServerPrivateSecretMaterializationApproval `json:"secrets,omitempty"`
}

type ServerPrivateCRDPhaseApproval struct {
	SchemaVersion    string   `json:"schemaVersion"`
	ClusterUID       string   `json:"clusterUid"`
	ManifestDigest   string   `json:"manifestDigest"`
	ObjectIdentities []string `json:"objectIdentities"`
	MACKeyVersion    string   `json:"macKeyVersion"`
	ExecutionMAC     string   `json:"executionMac"`
}

type ServerPrivateSecretMaterializationApproval struct {
	SchemaVersion    string   `json:"schemaVersion"`
	ClusterUID       string   `json:"clusterUid"`
	DisplayDigest    string   `json:"displayDigest"`
	ObjectIdentities []string `json:"objectIdentities"`
	MACKeyVersion    string   `json:"macKeyVersion"`
	ExecutionMAC     string   `json:"executionMac"`
}

func NewServerPrivatePhaseEvidence(
	crd *CRDPhaseApproval,
	secrets *SecretMaterializationApproval,
) (*ServerPrivatePhaseEvidence, error) {
	if crd == nil && secrets == nil {
		return nil, nil
	}
	evidence := &ServerPrivatePhaseEvidence{SchemaVersion: ServerPrivatePhaseEvidenceSchema}
	if crd != nil {
		evidence.CRD = &ServerPrivateCRDPhaseApproval{
			SchemaVersion: crd.SchemaVersion, ClusterUID: crd.ClusterUID,
			ManifestDigest: crd.ManifestDigest, ObjectIdentities: append([]string(nil), crd.ObjectIdentities...),
			MACKeyVersion: crd.MACKeyVersion, ExecutionMAC: crd.ExecutionMAC,
		}
	}
	if secrets != nil {
		evidence.Secrets = &ServerPrivateSecretMaterializationApproval{
			SchemaVersion: secrets.SchemaVersion, ClusterUID: secrets.ClusterUID,
			DisplayDigest: secrets.DisplayDigest, ObjectIdentities: append([]string(nil), secrets.ObjectIdentities...),
			MACKeyVersion: secrets.MACKeyVersion, ExecutionMAC: secrets.ExecutionMAC,
		}
	}
	if err := ValidateServerPrivatePhaseEvidence(evidence); err != nil {
		return nil, err
	}
	return evidence, nil
}

func ValidateServerPrivatePhaseEvidence(evidence *ServerPrivatePhaseEvidence) error {
	if evidence == nil {
		return nil
	}
	if evidence.SchemaVersion != ServerPrivatePhaseEvidenceSchema || (evidence.CRD == nil && evidence.Secrets == nil) {
		return errors.New("server-private phase evidence is invalid")
	}
	if evidence.CRD != nil {
		if evidence.CRD.SchemaVersion != isolatedPhaseApprovalSchema || strings.TrimSpace(evidence.CRD.ClusterUID) == "" ||
			!validPhaseDigest(evidence.CRD.ManifestDigest) || !validPhaseCode(evidence.CRD.MACKeyVersion) ||
			!validPhaseDigest(evidence.CRD.ExecutionMAC) || !validPhaseIdentities(evidence.CRD.ObjectIdentities) {
			return errors.New("server-private CRD approval is invalid")
		}
	}
	if evidence.Secrets != nil {
		if evidence.Secrets.SchemaVersion != isolatedPhaseApprovalSchema || strings.TrimSpace(evidence.Secrets.ClusterUID) == "" ||
			!validPhaseDigest(evidence.Secrets.DisplayDigest) || !validPhaseCode(evidence.Secrets.MACKeyVersion) ||
			!validPhaseDigest(evidence.Secrets.ExecutionMAC) || !validPhaseIdentities(evidence.Secrets.ObjectIdentities) {
			return errors.New("server-private Secret approval is invalid")
		}
	}
	return nil
}

func CRDPhaseApprovalFromServerPrivateEvidence(
	evidence *ServerPrivatePhaseEvidence,
	objects []RenderedObject,
) (*CRDPhaseApproval, error) {
	if len(objects) == 0 {
		if evidence != nil && evidence.CRD != nil {
			return nil, errors.New("unexpected CRD approval for an empty CRD phase")
		}
		return nil, nil
	}
	if ValidateServerPrivatePhaseEvidence(evidence) != nil || evidence == nil || evidence.CRD == nil {
		return nil, errors.New("verified CRD phase approval is missing")
	}
	_, identities, digest, err := canonicalCRDPhase(objects)
	if err != nil || evidence.CRD.ManifestDigest != digest || !equalStringSlices(evidence.CRD.ObjectIdentities, identities) {
		return nil, errors.New("persisted CRD phase approval does not match the rendered object set")
	}
	return &CRDPhaseApproval{
		SchemaVersion: evidence.CRD.SchemaVersion, ClusterUID: evidence.CRD.ClusterUID,
		ManifestDigest: evidence.CRD.ManifestDigest, ObjectIdentities: append([]string(nil), evidence.CRD.ObjectIdentities...),
		MACKeyVersion: evidence.CRD.MACKeyVersion, ExecutionMAC: evidence.CRD.ExecutionMAC,
	}, nil
}

func SecretMaterializationApprovalFromServerPrivateEvidence(
	evidence *ServerPrivatePhaseEvidence,
	specs []SecretMaterializationSpec,
) (*SecretMaterializationApproval, error) {
	if len(specs) == 0 {
		if evidence != nil && evidence.Secrets != nil {
			return nil, errors.New("unexpected Secret approval for an empty materialization phase")
		}
		return nil, nil
	}
	if ValidateServerPrivatePhaseEvidence(evidence) != nil || evidence == nil || evidence.Secrets == nil {
		return nil, errors.New("verified Secret materialization approval is missing")
	}
	identities := make([]string, len(specs))
	for index := range specs {
		identities[index] = specs[index].Target.Identity()
	}
	sort.Strings(identities)
	if !equalStringSlices(evidence.Secrets.ObjectIdentities, identities) {
		return nil, errors.New("persisted Secret materialization approval does not match the target object set")
	}
	return &SecretMaterializationApproval{
		SchemaVersion: evidence.Secrets.SchemaVersion, ClusterUID: evidence.Secrets.ClusterUID,
		DisplayDigest: evidence.Secrets.DisplayDigest, ObjectIdentities: append([]string(nil), evidence.Secrets.ObjectIdentities...),
		MACKeyVersion: evidence.Secrets.MACKeyVersion, ExecutionMAC: evidence.Secrets.ExecutionMAC,
	}, nil
}

func validPhaseDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == 32 && hex.EncodeToString(decoded) == value
}

func validPhaseCode(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 128 {
		return false
	}
	for index, character := range value {
		if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') || (index > 0 && strings.ContainsRune("._:/-", character)) {
			continue
		}
		return false
	}
	return true
}

func validPhaseIdentities(values []string) bool {
	if len(values) == 0 || len(values) > 512 || !sort.StringsAreSorted(values) {
		return false
	}
	for index, value := range values {
		if strings.TrimSpace(value) != value || value == "" || len(value) > 1024 ||
			(index > 0 && values[index-1] == value) {
			return false
		}
	}
	return true
}
