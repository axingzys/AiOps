// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

// capability-v2 keeps the wire version outside service/domain request types.
// This is deliberate: schemaVersion participates in transport negotiation,
// while the already-defined domain request hashes must remain byte-for-byte
// compatible with receipts created before the HTTP DTO was introduced.
var errCapabilityV2TransportSchema = errors.New("invalid capability-v2 transport schema")

const maximumCapabilityV2VersionedActionBytes int64 = 1024

func validateCapabilityV2TransportSchema(schemaVersion string) error {
	if schemaVersion != capability.SchemaVersion {
		return errCapabilityV2TransportSchema
	}
	return nil
}

func parseCapabilityV2ClusterIDValue(c *gin.Context, raw string) (uint, bool) {
	parsed, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil || parsed == 0 || parsed > uint64(^uint(0)) {
		writeCapabilityV2Error(c, http.StatusNotFound, "CLUSTER_NOT_FOUND", "未找到该集群", nil)
		return 0, false
	}
	return uint(parsed), true
}

func parseCapabilityV2ClusterIDParam(c *gin.Context, paramName string) (uint, bool) {
	raw := c.Param(paramName)
	if raw == "" && paramName != "id" {
		raw = c.Param("id")
	}
	if raw == "" {
		raw = c.Query("clusterId")
	}
	return parseCapabilityV2ClusterIDValue(c, raw)
}

type capabilityV2VersionedActionTransport struct {
	SchemaVersion string `json:"schemaVersion"`
}

func decodeCapabilityV2VersionedAction(c *gin.Context) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maximumCapabilityV2VersionedActionBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var wire capabilityV2VersionedActionTransport
	if err := decoder.Decode(&wire); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("versioned action must contain exactly one JSON object")
	}
	return validateCapabilityV2TransportSchema(wire.SchemaVersion)
}

type capabilityPreflightIntentTransport struct {
	SchemaVersion    string                `json:"schemaVersion"`
	PackageKey       string                `json:"packageKey"`
	PackageVersion   string                `json:"packageVersionId"`
	Action           capability.ActionName `json:"action"`
	Target           json.RawMessage       `json:"target"`
	Values           json.RawMessage       `json:"values"`
	SecretReferences []string              `json:"secretRefs"`
}

func (wire capabilityPreflightIntentTransport) domain() (k8sservice.CapabilityPreflightIntent, error) {
	if err := validateCapabilityV2TransportSchema(wire.SchemaVersion); err != nil {
		return k8sservice.CapabilityPreflightIntent{}, err
	}
	return k8sservice.CapabilityPreflightIntent{
		PackageKey: wire.PackageKey, PackageVersion: wire.PackageVersion, Action: wire.Action,
		Target: wire.Target, Values: wire.Values, SecretReferences: wire.SecretReferences,
	}, nil
}

type capabilityOperationSubmissionTransport struct {
	SchemaVersion        string                `json:"schemaVersion"`
	Action               capability.ActionName `json:"action"`
	PreflightToken       string                `json:"preflightToken"`
	RequestHash          string                `json:"requestHash"`
	RiskSetHash          string                `json:"riskSetHash"`
	ExpectedGeneration   *uint64               `json:"expectedGeneration"`
	RiskAcknowledgements []string              `json:"riskAcknowledgements"`
	ActionSpec           json.RawMessage       `json:"actionSpec"`
}

func (wire capabilityOperationSubmissionTransport) domain() (k8sservice.CapabilityOperationSubmissionBody, error) {
	if err := validateCapabilityV2TransportSchema(wire.SchemaVersion); err != nil {
		return k8sservice.CapabilityOperationSubmissionBody{}, err
	}
	return k8sservice.CapabilityOperationSubmissionBody{
		Action: wire.Action, PreflightToken: wire.PreflightToken, RequestHash: wire.RequestHash,
		RiskSetHash: wire.RiskSetHash, ExpectedGeneration: wire.ExpectedGeneration,
		RiskAcknowledgements: wire.RiskAcknowledgements, ActionSpec: wire.ActionSpec,
	}, nil
}

type capabilityIntegrationTestTransport struct {
	SchemaVersion  string                                        `json:"schemaVersion"`
	IntegrationKey string                                        `json:"integrationKey"`
	Intent         k8sservice.CapabilityIntegrationIntent        `json:"intent"`
	Configuration  k8sservice.CapabilityIntegrationConfiguration `json:"configuration"`
}

func (wire capabilityIntegrationTestTransport) domain() (k8sservice.CapabilityIntegrationTestRequest, error) {
	if err := validateCapabilityV2TransportSchema(wire.SchemaVersion); err != nil {
		return k8sservice.CapabilityIntegrationTestRequest{}, err
	}
	return k8sservice.CapabilityIntegrationTestRequest{
		IntegrationKey: wire.IntegrationKey, Intent: wire.Intent, Configuration: wire.Configuration,
	}, nil
}

type capabilityIntegrationMutationTransport struct {
	SchemaVersion  string                                        `json:"schemaVersion"`
	IntegrationKey string                                        `json:"integrationKey,omitempty"`
	TestToken      string                                        `json:"testToken,omitempty"`
	RequestHash    string                                        `json:"requestHash,omitempty"`
	Configuration  k8sservice.CapabilityIntegrationConfiguration `json:"configuration,omitempty"`
}

func (wire capabilityIntegrationMutationTransport) domain() (k8sservice.CapabilityIntegrationMutationRequest, error) {
	if err := validateCapabilityV2TransportSchema(wire.SchemaVersion); err != nil {
		return k8sservice.CapabilityIntegrationMutationRequest{}, err
	}
	return k8sservice.CapabilityIntegrationMutationRequest{
		IntegrationKey: wire.IntegrationKey, TestToken: wire.TestToken,
		RequestHash: wire.RequestHash, Configuration: wire.Configuration,
	}, nil
}

type capabilityRepositoryCreateTransport struct {
	SchemaVersion  string                                      `json:"schemaVersion"`
	RepositoryKey  string                                      `json:"repositoryKey"`
	DisplayName    string                                      `json:"displayName"`
	RepositoryType model.RepositoryType                        `json:"repositoryType"`
	URL            string                                      `json:"url"`
	AuthSecretRef  *string                                     `json:"authSecretRef,omitempty"`
	CASecretRef    *string                                     `json:"caSecretRef,omitempty"`
	TrustPolicy    *k8sservice.CapabilityRepositoryTrustPolicy `json:"trustPolicy"`
	Enabled        *bool                                       `json:"enabled,omitempty"`
}

func (wire capabilityRepositoryCreateTransport) domain() (k8sservice.CapabilityRepositoryCreateInput, error) {
	if err := validateCapabilityV2TransportSchema(wire.SchemaVersion); err != nil {
		return k8sservice.CapabilityRepositoryCreateInput{}, err
	}
	return k8sservice.CapabilityRepositoryCreateInput{
		RepositoryKey: wire.RepositoryKey, DisplayName: wire.DisplayName,
		RepositoryType: wire.RepositoryType, URL: wire.URL,
		AuthSecretRef: wire.AuthSecretRef, CASecretRef: wire.CASecretRef,
		TrustPolicy: wire.TrustPolicy, Enabled: wire.Enabled,
	}, nil
}

type capabilityRepositoryPatchTransport struct {
	SchemaVersion      string                                      `json:"schemaVersion"`
	DisplayName        *string                                     `json:"displayName,omitempty"`
	URL                *string                                     `json:"url,omitempty"`
	AuthSecretRef      *string                                     `json:"authSecretRef,omitempty"`
	ClearAuthSecretRef bool                                        `json:"clearAuthSecretRef,omitempty"`
	CASecretRef        *string                                     `json:"caSecretRef,omitempty"`
	ClearCASecretRef   bool                                        `json:"clearCaSecretRef,omitempty"`
	TrustPolicy        *k8sservice.CapabilityRepositoryTrustPolicy `json:"trustPolicy,omitempty"`
	Enabled            *bool                                       `json:"enabled,omitempty"`
}

func (wire capabilityRepositoryPatchTransport) domain() (k8sservice.CapabilityRepositoryPatchInput, error) {
	if err := validateCapabilityV2TransportSchema(wire.SchemaVersion); err != nil {
		return k8sservice.CapabilityRepositoryPatchInput{}, err
	}
	return k8sservice.CapabilityRepositoryPatchInput{
		DisplayName: wire.DisplayName, URL: wire.URL, AuthSecretRef: wire.AuthSecretRef,
		ClearAuthSecretRef: wire.ClearAuthSecretRef, CASecretRef: wire.CASecretRef,
		ClearCASecretRef: wire.ClearCASecretRef, TrustPolicy: wire.TrustPolicy, Enabled: wire.Enabled,
	}, nil
}
