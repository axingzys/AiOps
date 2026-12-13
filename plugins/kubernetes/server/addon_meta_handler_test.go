// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestCapabilityCenterMetaContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name           string
		uiEnabled      bool
		wantVariant    string
		wantReasonCode *string
	}{
		{
			name:           "P0 safe fallback",
			uiEnabled:      false,
			wantVariant:    "legacy-safe",
			wantReasonCode: p0StringPointer("UI_GATE_DISABLED"),
		},
		{
			name:           "P1 shell opt-in does not enable managed features",
			uiEnabled:      true,
			wantVariant:    "capability-center",
			wantReasonCode: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodGet, "/api/v1/plugins/kubernetes/capability-center/meta", nil)

			handler := &AddonHandler{featureGates: addonFeatureGates{CapabilityCenterUI: tt.uiEnabled}}
			handler.GetCapabilityCenterMeta(context)

			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
			}
			if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("Cache-Control = %q, want no-store", got)
			}

			var envelope struct {
				Code      int    `json:"code"`
				Message   string `json:"message"`
				Timestamp int64  `json:"timestamp"`
				Data      struct {
					MetaVersion      string   `json:"metaVersion"`
					SupportedSchemas []string `json:"supportedSchemas"`
					PreferredSchema  string   `json:"preferredSchema"`
					UI               struct {
						Variant    string  `json:"variant"`
						ReasonCode *string `json:"reasonCode"`
					} `json:"ui"`
					Features     map[string]bool            `json:"features"`
					Deprecations map[string]json.RawMessage `json:"deprecations"`
				} `json:"data"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
				t.Fatalf("decode response: %v; body=%s", err, recorder.Body.String())
			}
			if envelope.Code != 0 || envelope.Message != "success" || envelope.Timestamp <= 0 {
				t.Fatalf("unexpected success envelope: %#v", envelope)
			}
			if envelope.Data.MetaVersion != "capability-center-meta/v1" {
				t.Fatalf("metaVersion = %q", envelope.Data.MetaVersion)
			}
			if want := []string{"capability-v2", "addon-v1"}; !reflect.DeepEqual(envelope.Data.SupportedSchemas, want) {
				t.Fatalf("supportedSchemas = %#v, want %#v", envelope.Data.SupportedSchemas, want)
			}
			if envelope.Data.PreferredSchema != "capability-v2" {
				t.Fatalf("preferredSchema = %q, want capability-v2", envelope.Data.PreferredSchema)
			}
			if envelope.Data.UI.Variant != tt.wantVariant || !reflect.DeepEqual(envelope.Data.UI.ReasonCode, tt.wantReasonCode) {
				t.Fatalf("ui = %#v, want variant=%q reasonCode=%#v", envelope.Data.UI, tt.wantVariant, tt.wantReasonCode)
			}

			wantFeatures := map[string]bool{
				"catalog":            true,
				"installations":      true,
				"operations":         true,
				"managedWrites":      false,
				"legacyMaintenance":  false,
				"operationEventsSSE": false,
			}
			if !reflect.DeepEqual(envelope.Data.Features, wantFeatures) {
				t.Fatalf("features = %#v, want %#v", envelope.Data.Features, wantFeatures)
			}
			if sunsetAt, ok := envelope.Data.Deprecations["addonV1SunsetAt"]; !ok || string(sunsetAt) != "null" {
				t.Fatalf("addonV1SunsetAt must be present and null: %#v", envelope.Data.Deprecations)
			}
		})
	}
}

func p0StringPointer(value string) *string {
	return &value
}
