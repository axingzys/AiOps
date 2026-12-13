// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func TestCapabilityV2SharedMutationFixturesDecodeAtGoTransportBoundary(t *testing.T) {
	raw, err := os.ReadFile("../api/testdata/capability-v2-mutation-fixtures.json")
	if err != nil {
		t.Fatalf("read shared mutation fixtures: %v", err)
	}
	var fixtures map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatalf("decode shared mutation fixtures: %v", err)
	}
	decoders := map[string]func(*gin.Context) error{
		"preflight": func(context *gin.Context) error {
			_, err := decodeCapabilityPreflightIntent(context)
			return err
		},
		"operationSubmission": func(context *gin.Context) error {
			_, err := decodeCapabilityOperationSubmissionBody(context)
			return err
		},
		"operationCancel": decodeCapabilityV2VersionedAction,
		"integrationTest": func(context *gin.Context) error {
			_, err := decodeCapabilityIntegrationTestRequest(context)
			return err
		},
		"integrationCreate": func(context *gin.Context) error {
			_, err := decodeCapabilityIntegrationMutationRequest(context)
			return err
		},
		"integrationMutation": func(context *gin.Context) error {
			_, err := decodeCapabilityIntegrationMutationRequest(context)
			return err
		},
		"repositoryCreate": func(context *gin.Context) error {
			var wire capabilityRepositoryCreateTransport
			if err := decodeCapabilityCatalogJSON(context, &wire); err != nil {
				return err
			}
			_, err := wire.domain()
			return err
		},
		"repositoryPatch": func(context *gin.Context) error {
			var wire capabilityRepositoryPatchTransport
			if err := decodeCapabilityCatalogJSON(context, &wire); err != nil {
				return err
			}
			_, err := wire.domain()
			return err
		},
	}
	if len(fixtures) != len(decoders) {
		t.Fatalf("shared mutation fixture count=%d, decoder count=%d", len(fixtures), len(decoders))
	}
	for name, decode := range decoders {
		fixture, ok := fixtures[name]
		if !ok {
			t.Errorf("shared fixture %q is missing", name)
			continue
		}
		if err := decode(capabilityV2TransportTestContext(string(fixture))); err != nil {
			t.Errorf("shared fixture %q failed Go transport decode: %v", name, err)
		}
	}
}

func TestCapabilityV2ClusterAndProjectionErrorsUseVersionedEnvelope(t *testing.T) {
	tests := []struct {
		name   string
		write  func(*gin.Context)
		status int
		code   string
	}{
		{
			name: "invalid cluster",
			write: func(context *gin.Context) {
				if _, ok := parseCapabilityV2ClusterIDValue(context, "not-a-cluster"); ok {
					t.Fatal("invalid cluster id was accepted")
				}
			},
			status: http.StatusNotFound, code: "CLUSTER_NOT_FOUND",
		},
		{
			name: "projection failure",
			write: func(context *gin.Context) {
				writeCapabilityV2ProjectionError(context, errors.New("private backend failure"))
			},
			status: http.StatusServiceUnavailable, code: "CAPABILITY_READ_UNAVAILABLE",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			test.write(context)
			if recorder.Code != test.status {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, test.status, recorder.Body.String())
			}
			var envelope struct {
				Data struct {
					SchemaVersion string `json:"schemaVersion"`
					Error         struct {
						Code    string `json:"code"`
						Message string `json:"message"`
					} `json:"error"`
				} `json:"data"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
				t.Fatalf("decode error envelope: %v", err)
			}
			if envelope.Data.SchemaVersion != capability.SchemaVersion || envelope.Data.Error.Code != test.code || envelope.Data.Error.Message == "" {
				t.Fatalf("unexpected capability-v2 error envelope: %#v", envelope)
			}
			if strings.Contains(recorder.Body.String(), "private backend failure") {
				t.Fatal("projection error leaked backend details")
			}
		})
	}
}

func TestCapabilityV2TransportSchemaIsMappedOutsideDomainRequestHash(t *testing.T) {
	context := capabilityV2TransportTestContext(capabilityPreflightHandlerBody())
	actual, err := decodeCapabilityPreflightIntent(context)
	if err != nil {
		t.Fatalf("decode preflight transport: %v", err)
	}
	expected := k8sservice.CapabilityPreflightIntent{
		PackageKey: "opshub-logging", PackageVersion: "01ARZ3NDEKTSV4RRFFQ69G5FAV",
		Action: capability.ActionInstallationInstall,
		Target: []byte(`{"namespace":"logging","releaseName":"loki"}`),
		Values: []byte(`{}`), SecretReferences: []string{},
	}
	actualHash, err := capability.RequestHash(actual)
	if err != nil {
		t.Fatalf("hash decoded domain intent: %v", err)
	}
	expectedHash, err := capability.RequestHash(expected)
	if err != nil {
		t.Fatalf("hash expected domain intent: %v", err)
	}
	if actualHash != expectedHash {
		t.Fatalf("transport schema changed domain request hash: got %s want %s", actualHash, expectedHash)
	}
	transportHash, err := capability.RequestHash(capabilityPreflightIntentTransport{
		SchemaVersion: capability.SchemaVersion, PackageKey: expected.PackageKey,
		PackageVersion: expected.PackageVersion, Action: expected.Action,
		Target: expected.Target, Values: expected.Values, SecretReferences: expected.SecretReferences,
	})
	if err != nil {
		t.Fatalf("hash transport DTO: %v", err)
	}
	if actualHash == transportHash {
		t.Fatal("test cannot prove schemaVersion is excluded from the domain hash")
	}
}

func TestCapabilityV2MutationTransportRequiresExactSchemaVersion(t *testing.T) {
	decoders := []struct {
		name   string
		decode func(*gin.Context) error
	}{
		{"preflight", func(context *gin.Context) error { _, err := decodeCapabilityPreflightIntent(context); return err }},
		{"operation submission", func(context *gin.Context) error {
			_, err := decodeCapabilityOperationSubmissionBody(context)
			return err
		}},
		{"integration test", func(context *gin.Context) error {
			_, err := decodeCapabilityIntegrationTestRequest(context)
			return err
		}},
		{"integration mutation", func(context *gin.Context) error {
			_, err := decodeCapabilityIntegrationMutationRequest(context)
			return err
		}},
		{"repository create", func(context *gin.Context) error {
			var wire capabilityRepositoryCreateTransport
			if err := decodeCapabilityCatalogJSON(context, &wire); err != nil {
				return err
			}
			_, err := wire.domain()
			return err
		}},
		{"repository patch", func(context *gin.Context) error {
			var wire capabilityRepositoryPatchTransport
			if err := decodeCapabilityCatalogJSON(context, &wire); err != nil {
				return err
			}
			_, err := wire.domain()
			return err
		}},
	}
	for _, decoder := range decoders {
		decoder := decoder
		t.Run(decoder.name, func(t *testing.T) {
			for _, body := range []string{`{}`, `{"schemaVersion":"capability-v3"}`} {
				if err := decoder.decode(capabilityV2TransportTestContext(body)); err == nil {
					t.Fatalf("body %s was accepted without exact capability-v2 schema", body)
				}
			}
			if err := decoder.decode(capabilityV2TransportTestContext(`{"schemaVersion":"capability-v2"}`)); err != nil {
				t.Fatalf("exact capability-v2 schema was rejected at transport boundary: %v", err)
			}
			if err := decoder.decode(capabilityV2TransportTestContext(`{"schemaVersion":"capability-v2","futureField":true}`)); err == nil {
				t.Fatal("unknown transport field was accepted")
			}
		})
	}
}

func capabilityV2TransportTestContext(body string) *gin.Context {
	gin.SetMode(gin.TestMode)
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest("POST", "/", strings.NewReader(body))
	context.Request.Header.Set("Content-Type", "application/json")
	return context
}
