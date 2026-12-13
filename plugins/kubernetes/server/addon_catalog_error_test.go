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
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestAddonCatalogRequestErrorClassification(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "database credential lookup failure remains unavailable",
			err:        fmt.Errorf("查询用户凭据失败: %w", errors.New("database unavailable")),
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   "ADDON_CATALOG_UNAVAILABLE",
		},
		{
			name:       "missing cluster credential is access denied",
			err:        errors.New("用户尚未申请该集群的访问凭据，请先申请 kubeconfig"),
			wantStatus: http.StatusForbidden,
			wantCode:   "CLUSTER_ACCESS_DENIED",
		},
		{
			name:       "product or cluster gate denial is access denied",
			err:        errCapabilityV2ClusterReadDenied,
			wantStatus: http.StatusForbidden,
			wantCode:   "CLUSTER_ACCESS_DENIED",
		},
		{
			name: "typed Kubernetes forbidden is access denied",
			err: fmt.Errorf("catalog probe: %w", k8serrors.NewForbidden(
				schema.GroupResource{Resource: "apiservices"},
				"v1beta1.metrics.k8s.io",
				errors.New("denied"),
			)),
			wantStatus: http.StatusForbidden,
			wantCode:   "CLUSTER_ACCESS_DENIED",
		},
		{
			name:       "typed Kubernetes unauthorized is access denied",
			err:        k8serrors.NewUnauthorized("expired credential"),
			wantStatus: http.StatusForbidden,
			wantCode:   "CLUSTER_ACCESS_DENIED",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			writeAddonCatalogRequestError(context, tt.err)

			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tt.wantStatus, recorder.Body.String())
			}
			var body struct {
				Data struct {
					Error struct {
						Code string `json:"code"`
					} `json:"error"`
				} `json:"data"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if body.Data.Error.Code != tt.wantCode {
				t.Fatalf("error code = %q, want %q", body.Data.Error.Code, tt.wantCode)
			}
		})
	}
}
