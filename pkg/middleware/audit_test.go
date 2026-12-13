package middleware

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type auditTrackingReadCloser struct {
	reader io.Reader
	reads  int
}

func (r *auditTrackingReadCloser) Read(p []byte) (int, error) {
	r.reads++
	return r.reader.Read(p)
}

func (r *auditTrackingReadCloser) Close() error { return nil }

func TestSuccessfulApplicationLogPushDoesNotReadOrWriteAudit(t *testing.T) {
	const payload = `{"streams":[{"values":[]}]}`
	router := gin.New()
	// A successful Agent transport request works even without an audit store.
	router.Use(AuditLogOperation(nil))
	router.POST("/api/v1/public/application-logs/:id/push", func(c *gin.Context) {
		body := c.Request.Body.(*auditTrackingReadCloser)
		if body.reads != 0 {
			t.Fatal("audit buffered the request before the application log handler")
		}
		data, err := io.ReadAll(body)
		if err != nil || string(data) != payload {
			t.Fatal("application log handler did not receive the original payload")
		}
		c.Status(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodPost, "/api/v1/public/application-logs/1/push", nil)
	request.Body = &auditTrackingReadCloser{reader: strings.NewReader(payload)}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("received HTTP %d", response.Code)
	}
}

func TestFilterSensitiveFieldsRedactsAISecretsAndNestedText(t *testing.T) {
	params := map[string]interface{}{
		"apiKey":        "sk-live-secret",
		"Authorization": "Bearer auth-secret",
		"Cookie":        "session=cookie-secret",
		"databaseUrl":   "mysql://root:db-secret@127.0.0.1:3306/app",
		"privateKey":    "-----BEGIN PRIVATE KEY-----\nprivate-secret\n-----END PRIVATE KEY-----",
		"passphrase":    "ordinary-phrase-that-must-not-be-logged",
		"content":       "token=content-secret postgres://user:pg-secret@localhost/db",
		"nested": map[string]interface{}{
			"secretKey": "nested-secret",
		},
	}

	filterSensitiveFields(params)

	data, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	raw := string(data)
	for _, leaked := range []string{
		"sk-live-secret",
		"auth-secret",
		"cookie-secret",
		"db-secret",
		"private-secret",
		"ordinary-phrase-that-must-not-be-logged",
		"content-secret",
		"pg-secret",
		"nested-secret",
	} {
		if strings.Contains(raw, leaked) {
			t.Fatal("filtered params leaked sensitive value")
		}
	}
}

func TestGetRequestParamsRedactsSensitiveGETQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(
		http.MethodGet,
		"/api/v1/ai/analyses?sourceType=task_job&token=query-secret&apiKey=query-key&filter=password=query-pass",
		nil,
	)

	got := getRequestParams(c, nil)

	for _, leaked := range []string{
		"query-secret",
		"query-key",
		"query-pass",
	} {
		if strings.Contains(got, leaked) {
			t.Fatal("GET params leaked sensitive value")
		}
	}
	if !strings.Contains(got, "sourceType=task_job") {
		t.Fatalf("GET params should preserve non-sensitive filters: %s", got)
	}
}

func TestGetRequestParamsRedactsMalformedJSONBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := []byte(`{"apiKey":"body-secret","content":"token=body-token mysql://root:db-pass@127.0.0.1:3306/app"`)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(
		http.MethodPost,
		"/api/v1/system/config/ai",
		bytes.NewReader(body),
	)

	got := getRequestParams(c, body)

	for _, leaked := range []string{
		"body-secret",
		"body-token",
		"db-pass",
	} {
		if strings.Contains(got, leaked) {
			t.Fatal("raw body params leaked sensitive value")
		}
	}
}

func TestGetRequestParamsRedactsAmapSessionCookie(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := []byte(`{"name":"生产高德","authorizationReference":"APPROVED-1","sessionCookie":"session=amap-sensitive-cookie"}`)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/cloud-billing/amap-sources", bytes.NewReader(body))

	got := getRequestParams(c, body)
	if strings.Contains(got, "amap-sensitive-cookie") {
		t.Fatalf("Amap session cookie leaked into audit parameters: %s", got)
	}
	if !strings.Contains(got, `"sessionCookie":"******"`) {
		t.Fatalf("Amap session cookie should be redacted: %s", got)
	}
}

func TestReadAuditRequestBodyDoesNotReadMultipartUpload(t *testing.T) {
	tracked := &auditTrackingReadCloser{reader: strings.NewReader("file-bytes-that-must-stay-streaming")}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/hosts/7/files/upload", nil)
	req.Body = tracked
	req.Header.Set("Content-Type", "multipart/form-data; boundary=opshub-test")

	if got := readAuditRequestBody(req); len(got) != 0 {
		t.Fatalf("multipart upload body must not be captured: %q", string(got))
	}
	if tracked.reads != 0 {
		t.Fatalf("audit middleware read multipart upload body %d times", tracked.reads)
	}
}

func TestGetRequestParamsMultipartContainsMetadataButNeverFileContent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var payload bytes.Buffer
	writer := multipart.NewWriter(&payload)
	if err := writer.WriteField("path", "/opt/opshub/releases"); err != nil {
		t.Fatalf("write path field: %v", err)
	}
	if err := writer.WriteField("apiToken", "multipart-form-secret"); err != nil {
		t.Fatalf("write secret field: %v", err)
	}
	fileWriter, err := writer.CreateFormFile("file", "release.tar.gz")
	if err != nil {
		t.Fatalf("create file field: %v", err)
	}
	const fileContent = "highly-sensitive-file-content"
	if _, err := fileWriter.Write([]byte(fileContent)); err != nil {
		t.Fatalf("write file field: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	rawBody := append([]byte(nil), payload.Bytes()...)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/hosts/7/files/upload", bytes.NewReader(rawBody))
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if err := req.ParseMultipartForm(1 << 20); err != nil {
		t.Fatalf("parse multipart form: %v", err)
	}
	defer req.MultipartForm.RemoveAll()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = req

	got := getRequestParams(c, rawBody)
	for _, leaked := range []string{fileContent, "multipart-form-secret"} {
		if strings.Contains(got, leaked) {
			t.Fatalf("multipart audit metadata leaked request content %q: %s", leaked, got)
		}
	}
	for _, expected := range []string{"release.tar.gz", "/opt/opshub/releases", `"apiToken":"******"`} {
		if !strings.Contains(got, expected) {
			t.Fatalf("multipart audit metadata missing %q: %s", expected, got)
		}
	}
}

func TestReadAuditRequestBodyDoesNotReadOctetStream(t *testing.T) {
	tracked := &auditTrackingReadCloser{reader: strings.NewReader("binary-file-content")}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/uploads/blob", nil)
	req.Body = tracked
	req.Header.Set("Content-Type", "application/octet-stream")

	if got := readAuditRequestBody(req); len(got) != 0 {
		t.Fatalf("binary upload body must not be captured: %q", string(got))
	}
	if tracked.reads != 0 {
		t.Fatalf("audit middleware read binary upload body %d times", tracked.reads)
	}
}

func TestReadAuditRequestBodySkipsKnownUploadPathWithoutContentType(t *testing.T) {
	tracked := &auditTrackingReadCloser{reader: strings.NewReader("unlabelled-file-content")}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/hosts/7/files/upload", nil)
	req.Body = tracked

	if got := readAuditRequestBody(req); len(got) != 0 {
		t.Fatalf("known upload endpoint body must not be captured: %q", string(got))
	}
	if tracked.reads != 0 {
		t.Fatalf("audit middleware read known upload endpoint body %d times", tracked.reads)
	}
}

func TestAuditEnvelopeKeepsHTTP200BusinessFailures(t *testing.T) {
	cases := []struct {
		body string
		fail bool
	}{
		{`{"code":400,"message":"private response"}`, true}, {`{"code":5000}`, true},
		{`{"code":0,"data":"` + strings.Repeat("x", 2000) + `"}`, false}, {`{"code":200}`, false},
		{`{"data":{"code":500}}`, false}, {`{"config":{}}`, false},
	}
	for _, tc := range cases {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		w := &responseWriter{ResponseWriter: c.Writer, captureResult: true}
		w.Write([]byte(tc.body[:3]))
		w.WriteString(tc.body[3:])
		_, failed := w.businessFailure()
		if failed != tc.fail {
			t.Errorf("business failure=%v want %v", failed, tc.fail)
		}
		if len(w.responsePrefix) > 512 || recorder.Body.String() != tc.body {
			t.Fatal("audit changed the response or buffered its full payload")
		}
	}
}
func TestAlertChannelTestAuditRecordsChannelWithoutRecipient(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	path := "/api/v1/plugins/monitor/alerts/channels/31/test"
	c.Request = httptest.NewRequest(http.MethodPost, path, nil)
	module, action, description := getOperationInfo(path, http.MethodPost)
	if module != "监控中心" || action != "测试" || description != "发送告警通道测试通知" {
		t.Fatalf("unexpected audit description: %q %q %q", module, action, description)
	}
	if got := getRequestParams(c, []byte(`{"recipient":"private@example.com"}`)); got != `{"channelId":31}` {
		t.Fatalf("unexpected audit parameters: %s", got)
	}
}

func TestAlertChannelConfigAuditKeepsOnlyChangeMetadata(t *testing.T) {
	const body = `{"name":"fixture","config":"{\"feishuWebhook\":\"https://example.test/bot/private-path\"}"}`
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/plugins/monitor/alerts/channels"},
		{http.MethodPut, "/api/v1/plugins/monitor/alerts/channels/31"},
		{http.MethodPut, "/api/v1/plugins/monitor/alerts/receiver-channels/1/31"},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(tc.method, tc.path, nil)
		if got := getRequestParams(c, []byte(body)); got != `{"bodyRedacted":true,"reason":"monitor-alert-channel-configuration"}` {
			t.Fatalf("%s %s retained channel config: %s", tc.method, tc.path, got)
		}
	}
}
