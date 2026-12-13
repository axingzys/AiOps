// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
// THE SOFTWARE.

package asset

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestParseCloudBillingQueryTencentZeroVisibility(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name   string
		path   string
		want   bool
		wantOK bool
	}{
		{name: "defaults to hidden", path: "/api/v1/asset/cloud-billing/records", want: false, wantOK: true},
		{name: "explicitly included", path: "/api/v1/asset/cloud-billing/records?includeTencentZero=true", want: true, wantOK: true},
		{name: "explicitly hidden", path: "/api/v1/asset/cloud-billing/records?includeTencentZero=false", want: false, wantOK: true},
		{name: "invalid value", path: "/api/v1/asset/cloud-billing/records?includeTencentZero=maybe", wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, tt.path, nil)

			query, ok := parseCloudBillingQuery(c)
			if ok != tt.wantOK {
				t.Fatalf("parseCloudBillingQuery() ok = %t, want %t; body=%s", ok, tt.wantOK, w.Body.String())
			}
			if !ok {
				if !strings.Contains(w.Body.String(), `"code":400`) {
					t.Fatalf("response must contain business bad-request code; body=%s", w.Body.String())
				}
				return
			}
			if query.IncludeTencentZero != tt.want {
				t.Fatalf("IncludeTencentZero = %t, want %t", query.IncludeTencentZero, tt.want)
			}
		})
	}
}
