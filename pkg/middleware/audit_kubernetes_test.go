package middleware

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestKubernetesAuditOmitsEmbeddedAndMalformedSecretPayloads(t *testing.T) {
	for _, path := range []string{"/api/v1/plugins/kubernetes/resources/yaml", "/api/v1/public/kubernetes/ci/releases"} {
		for _, body := range []string{`{"kind":"Secret","data":{"config":"PRIVATE"}}`, `{"yaml":"kind: Secret\nstringData:\n  arbitrary: PRIVATE"}`, `invalid: PRIVATE`} {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("PUT", path, strings.NewReader(body))
			got := getRequestParams(c, []byte(body))
			if strings.Contains(got, "PRIVATE") || !strings.Contains(got, "bodyRedacted") {
				t.Fatalf("unsafe audit: %s", got)
			}
		}
	}
}
