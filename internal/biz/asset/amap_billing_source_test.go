package asset

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAmapBillingSecretSealerRoundTrip(t *testing.T) {
	sealer, err := newAmapBillingSecretSealer([]byte("test-server-secret"))
	if err != nil {
		t.Fatalf("newAmapBillingSecretSealer() error = %v", err)
	}
	plaintext := "session=value; another=value"
	ciphertext, err := sealer.Seal(plaintext)
	if err != nil {
		t.Fatalf("Seal() error = %v", err)
	}
	if !strings.HasPrefix(ciphertext, amapBillingSourceSecretPrefix) {
		t.Fatalf("ciphertext prefix = %q", ciphertext)
	}
	if strings.Contains(ciphertext, plaintext) {
		t.Fatal("ciphertext must not contain the raw session cookie")
	}
	got, err := sealer.Open(ciphertext)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if got != plaintext {
		t.Fatalf("Open() = %q, want %q", got, plaintext)
	}

	otherSealer, err := newAmapBillingSecretSealer([]byte("another-server-secret"))
	if err != nil {
		t.Fatalf("newAmapBillingSecretSealer(other) error = %v", err)
	}
	if _, err := otherSealer.Open(ciphertext); err == nil {
		t.Fatal("Open() with a different server secret must fail")
	}
}

func TestNormalizeAmapSessionCookie(t *testing.T) {
	got, err := normalizeAmapSessionCookie(" Cookie: sid=abc; token=def ")
	if err != nil {
		t.Fatalf("normalizeAmapSessionCookie() error = %v", err)
	}
	if got != "sid=abc; token=def" {
		t.Fatalf("normalizeAmapSessionCookie() = %q", got)
	}
	for _, input := range []string{"", "sid=abc\r\nX-Injected: yes", "not-a-cookie"} {
		if _, err := normalizeAmapSessionCookie(input); err == nil {
			t.Fatalf("normalizeAmapSessionCookie(%q) expected error", input)
		}
	}
}

func TestAmapBillingSessionVerifier(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "sid=authorized" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
	}))
	defer server.Close()

	verifier := newAmapBillingSessionVerifier(server.URL, server.Client())
	if err := verifier.Verify(context.Background(), "sid=authorized"); err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if err := verifier.Verify(context.Background(), "sid=expired"); err == nil {
		t.Fatal("Verify() with rejected session must fail")
	}
}

func TestAmapBillingSourceVODoesNotExposeCookie(t *testing.T) {
	now := time.Date(2026, time.September, 1, 12, 0, 0, 0, time.Local)
	vo := toAmapBillingSourceVO(&AmapBillingSource{
		Name:                   "生产高德",
		AuthorizationReference: "AMAP-APPROVAL-1",
		EncryptedSessionCookie: "encrypted-not-a-cookie",
		CookieUpdatedAt:        &now,
	})
	encoded, err := json.Marshal(vo)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	if strings.Contains(string(encoded), "encrypted-not-a-cookie") || strings.Contains(string(encoded), "sessionCookie") {
		t.Fatalf("source response leaked session data: %s", encoded)
	}
	if !strings.Contains(string(encoded), `"cookieConfigured":true`) {
		t.Fatalf("source response should report configured state: %s", encoded)
	}
}

func TestAmapBillingReaderNormalizesIncrementalRecordWithoutLeakingKey(t *testing.T) {
	const rawKey = "very-sensitive-amap-key-0123456789"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "sid=authorized" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Referer") == "" {
			t.Fatal("expected fixed console referer")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"code": 0,
			"data": {
				"list": [{
					"billId": "order-1001",
					"billingDate": "2026-08-16 11:20:30",
					"productName": "高德 Web 服务",
					"key": "` + rawKey + `",
					"amount": "12.34",
					"currency": "CNY",
					"usageQuantity": "1080",
					"usageUnit": "次",
					"freeQuota": "100",
					"packageDeduction": "20",
					"balance": "86.50",
					"packageName": "企业流量包"
				}],
				"total": 2
			}
		}`))
	}))
	defer server.Close()

	reader := newAmapBillingReader(server.URL, server.Client(), 100)
	source := &AmapBillingSource{
		DefaultProjectName: "生产项目",
		DefaultCostCenter:  "产品研发",
	}
	source.ID = 7
	result, err := reader.Fetch(context.Background(), source, "sid=authorized", "2026-08")
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if result.CompleteMonthlySnapshot {
		t.Fatal("a list whose explicit total exceeds returned records must not be considered a complete snapshot")
	}
	if len(result.Records) != 1 {
		t.Fatalf("records = %d, want 1", len(result.Records))
	}
	record := result.Records[0]
	if record.AmapBillingSourceID != source.ID || record.CloudAccountID != 0 || record.BillingMonth != "2026-08" {
		t.Fatalf("unexpected source identity: %#v", record)
	}
	if record.Amount != 12.34 || record.ProjectName != "生产项目" || record.CostCenter != "产品研发" {
		t.Fatalf("unexpected normalized record: %#v", record)
	}
	if record.DataQualityStatus != "partial" || record.RecordKey == "" {
		t.Fatalf("expected partial stable record metadata: %#v", record)
	}
	if record.UsageQuantity != 1080 || record.UsageUnit != "次" || record.FreeQuota != 100 ||
		record.DeductionQuantity != 20 || record.BalanceAmount != 86.5 || record.PackageName != "企业流量包" {
		t.Fatalf("expected normalized usage and package fields: %#v", record)
	}
	serialized, marshalErr := json.Marshal(record)
	if marshalErr != nil {
		t.Fatalf("json.Marshal(record) error = %v", marshalErr)
	}
	for _, value := range []string{rawKey, "sid=authorized", "order-1001"} {
		if strings.Contains(string(serialized), value) || strings.Contains(record.RawPayload, value) {
			t.Fatalf("normalized record leaked sensitive or unnecessary source value %q: %s", value, serialized)
		}
	}
}

func TestAmapBillingReaderProbeReportsUnrecognizedSchemaWithoutWriting(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"status":"ok","message":"no bill fields"}}`))
	}))
	defer server.Close()

	reader := newAmapBillingReader(server.URL, server.Client(), 10)
	source := &AmapBillingSource{}
	source.ID = 1
	probe, err := reader.Probe(context.Background(), source, "sid=authorized", "2026-08")
	if err != nil {
		t.Fatalf("Probe() error = %v", err)
	}
	if probe == nil || probe.CanImport || probe.CandidateRecordCount != 0 {
		t.Fatalf("unexpected probe result: %#v", probe)
	}
	if len(probe.FieldPaths) == 0 || !strings.Contains(probe.Summary, "不会写入") && !strings.Contains(probe.Summary, "未提供") {
		t.Fatalf("expected safe schema diagnostic, got %#v", probe)
	}
}

func TestAmapBillingReaderProbeKeepsOnlyFieldShape(t *testing.T) {
	const rawCookie = "sid=authorized"
	const rawBillID = "private-bill-9988"
	const rawResponseValue = "do-not-persist-or-return"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"list":[{"billId":"` + rawBillID + `","billingDate":"2026-08-16","amount":"1.23","productName":"基础搜索服务","privateNote":"` + rawResponseValue + `"}],"totalCount":1}}`))
	}))
	defer server.Close()

	source := &AmapBillingSource{}
	source.ID = 5
	probe, err := newAmapBillingReader(server.URL, server.Client(), 10).Probe(context.Background(), source, rawCookie, "2026-08")
	if err != nil {
		t.Fatalf("Probe() error = %v", err)
	}
	encoded, marshalErr := json.Marshal(probe)
	if marshalErr != nil {
		t.Fatalf("json.Marshal(probe) error = %v", marshalErr)
	}
	for _, value := range []string{rawCookie, rawBillID, rawResponseValue} {
		if strings.Contains(string(encoded), value) {
			t.Fatalf("probe leaked source value %q: %s", value, encoded)
		}
	}
	if !strings.Contains(string(encoded), "privateNote:string") {
		t.Fatalf("probe should retain only the safe field shape: %s", encoded)
	}
}

func TestAmapBillingReaderStopsOnBrowserSecurityChallengeWithoutLeakingCookie(t *testing.T) {
	const rawCookie = "sid=authorized-browser-session"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != rawCookie {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		// This is a gateway marker rather than a bill response. The reader must
		// surface only the fixed operational state, not the marker values.
		w.Header().Set("bxpunish", "1")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"rgv587_flag":"gateway-private-value","url":"https://example.invalid/challenge"}`))
	}))
	defer server.Close()

	source := &AmapBillingSource{}
	source.ID = 6
	_, err := newAmapBillingReader(server.URL, server.Client(), 10).Fetch(context.Background(), source, rawCookie, "2026-08")
	if !errors.Is(err, errAmapBillingBrowserVerificationRequired) {
		t.Fatalf("Fetch() error = %v, want browser verification error", err)
	}
	for _, forbidden := range []string{rawCookie, "gateway-private-value", "example.invalid"} {
		if strings.Contains(err.Error(), forbidden) {
			t.Fatalf("browser challenge diagnostic leaked %q: %v", forbidden, err)
		}
	}
}

func TestAmapBillingReaderReportsOnlySafeEndpointStatusDiagnostics(t *testing.T) {
	const rawCookie = "sid=authorized-business-status"
	const privateMessage = "private-provider-message-must-not-be-stored"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != rawCookie {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":1007,"message":"` + privateMessage + `"}`))
	}))
	defer server.Close()

	reader := newAmapBillingReaderWithEndpoints([]amapConsoleEndpoint{
		{url: server.URL + "/standard", label: "高德账单列表（标准路径）"},
		{url: server.URL + "/compat-1", label: "高德账单列表（兼容路径 1）"},
		{url: server.URL + "/compat-2", label: "高德账单列表（兼容路径 2）"},
	}, nil, server.Client(), 10)
	source := &AmapBillingSource{}
	source.ID = 7
	_, err := reader.Fetch(context.Background(), source, rawCookie, "2026-08")
	if err == nil {
		t.Fatal("Fetch() expected a non-success business status error")
	}
	for _, expected := range []string{
		"高德账单接口读取失败",
		"高德账单列表（标准路径）",
		"高德账单列表（兼容路径 1）",
		"高德账单列表（兼容路径 2）",
		"代码 1007",
	} {
		if !strings.Contains(err.Error(), expected) {
			t.Fatalf("Fetch() diagnostic %q missing %q", err, expected)
		}
	}
	for _, forbidden := range []string{rawCookie, privateMessage, server.URL} {
		if strings.Contains(err.Error(), forbidden) {
			t.Fatalf("Fetch() diagnostic leaked %q: %v", forbidden, err)
		}
	}
}

func TestAmapBillingReaderRetriesSafeListPathWithEmptyPOSTAfterBusiness404(t *testing.T) {
	methods := make([]string, 0, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"code":404}`))
			return
		}
		if r.Method != http.MethodPost || r.ContentLength > 0 {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"list":[{"billId":"post-read-id","billingDate":"2026-08-18","amount":"2.34"}],"totalCount":1}}`))
	}))
	defer server.Close()

	reader := newAmapBillingReaderWithEndpoints([]amapConsoleEndpoint{{
		url:           server.URL + "/chargeList",
		label:         "高德账单列表（标准路径）",
		allowPostRead: true,
	}}, nil, server.Client(), 10)
	source := &AmapBillingSource{}
	source.ID = 18
	result, err := reader.Fetch(context.Background(), source, "sid=authorized", "2026-08")
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if len(result.Records) != 1 || strings.Join(methods, ",") != "GET,POST" {
		t.Fatalf("expected safe GET then empty POST query, records=%d methods=%v", len(result.Records), methods)
	}
}

func TestAmapBillingReaderKeepsGETRouteMissWhenOptionalPOSTIsRejected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":404}`))
	}))
	defer server.Close()

	reader := newAmapBillingReaderWithEndpoints([]amapConsoleEndpoint{{
		url:           server.URL + "/chargeList",
		label:         "高德账单列表（标准路径）",
		allowPostRead: true,
	}}, nil, server.Client(), 10)
	_, err := reader.Fetch(context.Background(), &AmapBillingSource{}, "sid=authorized", "2026-08")
	if err == nil || !strings.Contains(err.Error(), "代码 404") || strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("Fetch() should preserve the GET route miss for discovery, got %v", err)
	}
}

func TestAmapBillingReaderDiscoversSameOriginConsoleRouteAfterCompatibility404(t *testing.T) {
	const rawCookie = "sid=authorized-static-discovery"
	requests := make([]string, 0)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != rawCookie {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		requests = append(requests, r.URL.Path)
		switch r.URL.Path {
		case "/dev/index":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><script src="/assets/main.js"></script></html>`))
		case "/assets/main.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`const bill="/api/dev/billing/v2/chargeList";const outside="https://outside.invalid/api/dev/billing/unsafe/chargeList";`))
		case "/api/dev/billing/v2/chargeList":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":{"list":[{"billId":"safe-id","billingDate":"2026-08-16","amount":"12.34","productName":"基础搜索服务"}],"totalCount":1}}`))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":404,"message":"private route message"}`))
		}
	}))
	defer server.Close()

	reader := newAmapBillingReaderWithConsoleIndex([]amapConsoleEndpoint{
		{url: server.URL + "/api/wrong/chargeList", label: "高德账单列表（标准路径）"},
		{url: server.URL + "/api/wrong/charge/list", label: "高德账单列表（兼容路径 1）"},
	}, nil, server.URL+"/dev/index", server.Client(), 10)
	source := &AmapBillingSource{}
	source.ID = 19
	result, err := reader.Fetch(context.Background(), source, rawCookie, "2026-08")
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if len(result.Records) != 1 || result.Probe == nil || result.Probe.Endpoint != "高德账单列表（控制台静态资源发现）" {
		t.Fatalf("expected one record from the safely discovered route, got %#v", result)
	}
	for _, requestPath := range requests {
		if strings.Contains(requestPath, "unsafe") {
			t.Fatalf("static discovery must not turn an external literal into a request: %v", requests)
		}
	}
}

func TestAmapBillingReaderDiscoversRouteFromSameOriginSourceMap(t *testing.T) {
	const rawCookie = "sid=authorized-source-map-discovery"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != rawCookie {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/dev/index":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><script src="/assets/main.js"></script></html>`))
		case "/assets/main.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`console.log("bundle");\n//# sourceMappingURL=main.js.map`))
		case "/assets/main.js.map":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"sourcesContent":["const bill=\\\"/api/dev/billing/v2/chargeList\\\";"]}`))
		case "/api/dev/billing/v2/chargeList":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":{"list":[{"billId":"source-map-id","billingDate":"2026-08-17","amount":"3.21"}],"totalCount":1}}`))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":404}`))
		}
	}))
	defer server.Close()

	reader := newAmapBillingReaderWithConsoleIndex([]amapConsoleEndpoint{{url: server.URL + "/wrong", label: "高德账单列表（标准路径）"}}, nil, server.URL+"/dev/index", server.Client(), 10)
	source := &AmapBillingSource{}
	source.ID = 22
	result, err := reader.Fetch(context.Background(), source, rawCookie, "2026-08")
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if len(result.Records) != 1 || result.Probe == nil || result.Probe.Endpoint != "高德账单列表（控制台静态资源发现）" {
		t.Fatalf("expected one source-map discovered record, got %#v", result)
	}
}

func TestAmapServiceUsageReaderDiscoversConsoleRouteAfterCompatibility404(t *testing.T) {
	const rawCookie = "sid=authorized-usage-static-discovery"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != rawCookie {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/dev/index":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><script src="/assets/main.js"></script></html>`))
		case "/assets/main.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`const usage="/api/dev/billing/v2/get_user_active_products";`))
		case "/api/dev/billing/v2/get_user_active_products":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":{"products":[{"productId":"private-rule-id","productName":"基础搜索服务","usedCount":17,"totalQuota":100,"unit":"次"}]}}`))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":404}`))
		}
	}))
	defer server.Close()

	reader := newAmapBillingReaderWithConsoleIndex(nil, []amapConsoleEndpoint{
		{url: server.URL + "/api/wrong/get_user_active_products", label: "高德服务用量（标准路径）"},
	}, server.URL+"/dev/index", server.Client(), 10)
	source := &AmapBillingSource{}
	source.ID = 20
	result, err := reader.FetchServiceUsage(context.Background(), source, rawCookie)
	if err != nil {
		t.Fatalf("FetchServiceUsage() error = %v", err)
	}
	if len(result.Snapshots) != 1 || result.Endpoint != "高德服务用量（控制台静态资源发现）" {
		t.Fatalf("expected one usage snapshot from safely discovered route, got %#v", result)
	}
	encoded, marshalErr := json.Marshal(result)
	if marshalErr != nil {
		t.Fatalf("json.Marshal(result) error = %v", marshalErr)
	}
	for _, forbidden := range []string{rawCookie, "private-rule-id"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("service usage discovery leaked %q: %s", forbidden, encoded)
		}
	}
}

func TestAmapConsoleRouteDiscoveryDoesNotReadExternalRouteLiteral(t *testing.T) {
	indexURL, err := url.Parse("https://console.amap.com/dev/index")
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}
	endpoints := amapConsoleEndpointsFromStaticText(`
		const local = "/api/dev/billing/v2/chargeList";
		const outside = "https://outside.invalid/api/dev/billing/unsafe/chargeList";
	`, indexURL, amapConsoleRouteKindBilling)
	if len(endpoints) != 1 {
		t.Fatalf("endpoints = %#v, want only the same-origin literal", endpoints)
	}
	if endpoints[0].url != "https://console.amap.com/api/dev/billing/v2/chargeList" {
		t.Fatalf("endpoint URL = %q", endpoints[0].url)
	}
}

func TestAmapBillingReaderNormalizesDirectLatestChargeOnlyIncrementally(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"chargeId":"provider-charge-1","chargeDate":"2026-08-16 11:20:30","chargeAmount":"12.34","productName":"基础搜索服务"}}`))
	}))
	defer server.Close()

	source := &AmapBillingSource{}
	source.ID = 21
	result, err := newAmapBillingReader(server.URL, server.Client(), 10).Fetch(context.Background(), source, "sid=authorized", "2026-08")
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if len(result.Records) != 1 || result.CompleteMonthlySnapshot || result.Records[0].DataQualityStatus != "partial" {
		t.Fatalf("direct latest charge must be a single incremental record, got %#v", result)
	}
}

func TestAmapConsoleRouteDiscoveryRecognizesLatestChargeLiteral(t *testing.T) {
	indexURL, err := url.Parse("https://console.amap.com/dev/index")
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}
	endpoints := amapConsoleEndpointsFromStaticText(`const latest = "/api/dev/billing/commercial/charge/latest";`, indexURL, amapConsoleRouteKindBilling)
	if len(endpoints) != 1 || endpoints[0].url != "https://console.amap.com/api/dev/billing/commercial/charge/latest" {
		t.Fatalf("latest charge endpoint = %#v", endpoints)
	}
}

func TestAmapConsoleStaticAssetURLsMapsUmiChunkNameToFixedAssetsPath(t *testing.T) {
	indexURL, err := url.Parse("https://console.amap.com/dev/index")
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}
	assets := amapConsoleStaticAssetURLs(`const next = "billing.abc123.chunk.js";`, indexURL)
	if len(assets) != 1 || assets[0].String() != "https://console.amap.com/assets/billing.abc123.chunk.js" {
		t.Fatalf("assets = %#v", assets)
	}
}

func TestAmapConsoleDocumentURLsIncludesOrderPageOnlyForOfficialIndex(t *testing.T) {
	officialIndex, err := url.Parse(amapConsoleIndexURL)
	if err != nil {
		t.Fatalf("url.Parse(official index) error = %v", err)
	}
	officialDocuments := amapConsoleDocumentURLs(officialIndex)
	if len(officialDocuments) != 2 {
		t.Fatalf("official documents = %#v, want index and order page", officialDocuments)
	}
	if got := officialDocuments[1].String(); got != amapConsoleOrderURL {
		t.Fatalf("order document = %q, want %q", got, amapConsoleOrderURL)
	}

	localIndex, err := url.Parse("http://127.0.0.1:9876/dev/index")
	if err != nil {
		t.Fatalf("url.Parse(local index) error = %v", err)
	}
	localDocuments := amapConsoleDocumentURLs(localIndex)
	if len(localDocuments) != 1 || localDocuments[0].String() != localIndex.String() {
		t.Fatalf("local documents = %#v, want only the supplied test document", localDocuments)
	}
}

func TestAmapServiceUsageOrderPageEndpointIsPreferredReadOnly(t *testing.T) {
	if len(defaultAmapServiceUsageEndpoints) == 0 {
		t.Fatal("expected fixed Amap service-usage endpoints")
	}
	endpoint := defaultAmapServiceUsageEndpoints[0]
	if endpoint.url != "https://console.amap.com/api/dev/order/get_user_active_products" {
		t.Fatalf("first usage endpoint = %q", endpoint.url)
	}
	if endpoint.allowPostRead {
		t.Fatal("official service-usage endpoint must remain GET-only")
	}
}

func TestAmapConsoleDiscoveryDocumentsKeepRegisterConfigFixedAndSameOrigin(t *testing.T) {
	officialIndex, err := url.Parse(amapConsoleIndexURL)
	if err != nil {
		t.Fatalf("url.Parse(official index) error = %v", err)
	}
	officialDocuments := amapConsoleDiscoveryDocuments(officialIndex)
	if len(officialDocuments) != 3 {
		t.Fatalf("official discovery documents = %#v, want index, order, and fixed register-config", officialDocuments)
	}
	if got := officialDocuments[2].url.String(); got != amapConsoleRegisterConfigURL {
		t.Fatalf("register-config URL = %q, want %q", got, amapConsoleRegisterConfigURL)
	}
	if got := officialDocuments[2].accept; !strings.Contains(got, "application/json") {
		t.Fatalf("register-config accept = %q, want JSON", got)
	}
	if !officialDocuments[2].optional {
		t.Fatal("register-config discovery document must remain optional")
	}

	localIndex, err := url.Parse("http://127.0.0.1:9876/dev/index")
	if err != nil {
		t.Fatalf("url.Parse(local index) error = %v", err)
	}
	localDocuments := amapConsoleDiscoveryDocuments(localIndex)
	if len(localDocuments) != 1 || localDocuments[0].url.String() != localIndex.String() {
		t.Fatalf("local discovery documents = %#v, want only the local test document", localDocuments)
	}
}

func TestAmapConsoleRouteDiscoveryAllowsOnlyReadOnlyBillingCandidates(t *testing.T) {
	indexURL, err := url.Parse("https://console.amap.com/dev/index")
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}
	endpoints := amapConsoleEndpointsFromStaticText(`
		const list = "/api/dev/billing/commercial/order/queryList";
		const mutation = "/api/dev/billing/commercial/order/create";
		const external = "https://outside.invalid/api/dev/billing/commercial/order/queryList";
	`, indexURL, amapConsoleRouteKindBilling)
	if len(endpoints) != 1 || endpoints[0].url != "https://console.amap.com/api/dev/billing/commercial/order/queryList" {
		t.Fatalf("billing read candidates = %#v", endpoints)
	}
	if endpoints[0].label != "高德账单候选查询（控制台静态资源发现）" {
		t.Fatalf("candidate label = %q", endpoints[0].label)
	}
}

func TestAmapConsoleRouteDiscoveryAllowsOnlyReadOnlyUsageCandidates(t *testing.T) {
	indexURL, err := url.Parse("https://console.amap.com/dev/index")
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}
	endpoints := amapConsoleEndpointsFromStaticText(`
		const usage = "/api/dev/service/products/queryList";
		const mutation = "/api/dev/service/products/create";
		const external = "https://outside.invalid/api/dev/service/products/queryList";
	`, indexURL, amapConsoleRouteKindServiceUsage)
	if len(endpoints) != 1 || endpoints[0].url != "https://console.amap.com/api/dev/service/products/queryList" {
		t.Fatalf("usage read candidates = %#v", endpoints)
	}
	if endpoints[0].label != "高德服务用量候选查询（控制台静态资源发现）" {
		t.Fatalf("candidate label = %q", endpoints[0].label)
	}
}

func TestAmapConsoleRouteDiscoveryCombinesOnlyKnownReadOnlyMethodWithStaticBase(t *testing.T) {
	indexURL, err := url.Parse("https://console.amap.com/dev/index")
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}
	billingEndpoints := amapConsoleEndpointsFromStaticText(`const base = "/api/dev/billing/commercial"; const method = "chargeList";`, indexURL, amapConsoleRouteKindBilling)
	if len(billingEndpoints) != 1 || billingEndpoints[0].url != "https://console.amap.com/api/dev/billing/commercial/chargeList" {
		t.Fatalf("billing compound endpoints = %#v", billingEndpoints)
	}
	usageEndpoints := amapConsoleEndpointsFromStaticText(`const base = "/api/dev/service/product"; const method = "get_user_active_products";`, indexURL, amapConsoleRouteKindServiceUsage)
	if len(usageEndpoints) != 1 || usageEndpoints[0].url != "https://console.amap.com/api/dev/service/product/get_user_active_products" {
		t.Fatalf("usage compound endpoints = %#v", usageEndpoints)
	}
}

func TestAmapBillingCompleteSnapshotRequiresUnambiguousRecordCount(t *testing.T) {
	dataWithAmountTotal := map[string]any{
		"list":  []any{map[string]any{"billId": "item-1"}},
		"total": json.Number("1"),
	}
	if amapBillingIsCompleteMonthlySnapshot(dataWithAmountTotal, 1) {
		t.Fatal("a generic total may be an amount and must not authorize a full snapshot replacement")
	}

	dataWithRecordCount := map[string]any{
		"list":       []any{map[string]any{"billId": "item-1"}},
		"totalCount": json.Number("1"),
	}
	if !amapBillingIsCompleteMonthlySnapshot(dataWithRecordCount, 1) {
		t.Fatal("an explicit matching record count should authorize a full snapshot")
	}
}

func TestAmapBillingReaderFetchesAllPagesBeforeCompleteReplacement(t *testing.T) {
	requestedPages := make([]string, 0)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "sid=authorized" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		page := r.URL.Query().Get("pageNo")
		requestedPages = append(requestedPages, page)
		rows := make([]map[string]any, 0)
		if page == "2" {
			rows = append(rows, map[string]any{
				"billId":      "bill-101",
				"billingDate": "2026-08-31 23:59:59",
				"productName": "基础搜索服务",
				"amount":      "1.01",
			})
		} else {
			for index := 0; index < amapBillingPageSize; index++ {
				rows = append(rows, map[string]any{
					"billId":      "bill-" + strconv.Itoa(index+1),
					"billingDate": "2026-08-01 00:00:00",
					"productName": "基础搜索服务",
					"amount":      "1.00",
				})
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"list":       rows,
				"totalCount": 101,
			},
		})
	}))
	defer server.Close()

	source := &AmapBillingSource{}
	source.ID = 11
	result, err := newAmapBillingReader(server.URL, server.Client(), 200).Fetch(context.Background(), source, "sid=authorized", "2026-08")
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if !result.CompleteMonthlySnapshot || len(result.Records) != 101 {
		t.Fatalf("expected complete 101-row result, got complete=%v records=%d", result.CompleteMonthlySnapshot, len(result.Records))
	}
	if strings.Join(requestedPages, ",") != "1,2" {
		t.Fatalf("requested pages = %v, want [1 2]", requestedPages)
	}
}

func TestAmapBillingReaderUsesOfficialOrderPagePaginationContract(t *testing.T) {
	requestedPages := make([]string, 0)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("method = %s, want GET", r.Method)
		}
		if got := r.URL.Query().Get("limit"); got != "10" {
			t.Fatalf("limit = %q, want 10", got)
		}
		if got := r.URL.Query().Get("ruleType"); got != "" {
			t.Fatalf("order endpoint must not receive chargeList ruleType, got %q", got)
		}
		if got := r.URL.Query().Get("source"); got != "" {
			t.Fatalf("order endpoint must not receive chargeList source, got %q", got)
		}
		page := r.URL.Query().Get("page")
		requestedPages = append(requestedPages, page)
		rows := make([]map[string]any, 0)
		if page == "2" {
			rows = append(rows, map[string]any{
				"order_id":     "order-11",
				"created_at":   "2026-05-31 23:59:59",
				"product_name": "基础搜索服务",
				"final_amount": "12000.00",
			})
		} else {
			for index := 0; index < 10; index++ {
				rows = append(rows, map[string]any{
					"order_id":     "order-" + strconv.Itoa(index+1),
					"created_at":   "2026-05-13 23:58:22",
					"product_name": "基础搜索服务",
					"final_amount": "12000.00",
				})
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"list":  rows,
				"count": 11,
			},
		})
	}))
	defer server.Close()

	source := &AmapBillingSource{}
	source.ID = 22
	reader := newAmapBillingReaderWithEndpoints([]amapConsoleEndpoint{{
		url:                  server.URL + "/api/dev/order/order_list",
		label:                "高德订单列表（订单页）",
		billingQueryContract: amapBillingQueryContractOrderList,
	}}, nil, server.Client(), 20)
	result, err := reader.Fetch(context.Background(), source, "sid=authorized", "2026-05")
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if !result.CompleteMonthlySnapshot || len(result.Records) != 11 {
		t.Fatalf("expected complete 11-row result, got complete=%v records=%d", result.CompleteMonthlySnapshot, len(result.Records))
	}
	if strings.Join(requestedPages, ",") != "1,2" {
		t.Fatalf("requested pages = %v, want [1 2]", requestedPages)
	}
}

func TestAmapBillingOrderListTreatsAbsentRequestedMonthAsSuccessfulZero(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "1" || r.URL.Query().Get("limit") != "10" {
			t.Fatalf("unexpected order-list query: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"count": 1,
				"rows": []map[string]any{{
					"order_id":     "order-may-1",
					"created_at":   "2026-05-13 23:58:22",
					"product_name": "基础搜索服务",
					"final_amount": "12000.00",
				}},
			},
		})
	}))
	defer server.Close()

	source := &AmapBillingSource{}
	source.ID = 23
	reader := newAmapBillingReaderWithEndpoints([]amapConsoleEndpoint{{
		url:                  server.URL + "/api/dev/order/order_list",
		label:                "高德订单列表（订单页）",
		billingQueryContract: amapBillingQueryContractOrderList,
	}}, nil, server.Client(), 20)
	result, err := reader.Fetch(context.Background(), source, "sid=authorized", "2026-09")
	if err != nil {
		t.Fatalf("Fetch() error = %v, want successful zero-record result", err)
	}
	if result == nil || !result.NoRecordsForBillingMonth || len(result.Records) != 0 {
		t.Fatalf("result = %#v, want successful no-record result", result)
	}
	if result.Probe == nil || !strings.Contains(result.Probe.Summary, "未发现订单") {
		t.Fatalf("probe summary = %#v", result.Probe)
	}
}

func TestAmapBillingReaderRefusesRecordWithoutProviderBillIdentifier(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"list":[{"billingDate":"2026-08-16","productName":"基础搜索服务","amount":"12.34"}],"totalCount":1}}`))
	}))
	defer server.Close()

	source := &AmapBillingSource{}
	source.ID = 12
	result, err := newAmapBillingReader(server.URL, server.Client(), 10).Fetch(context.Background(), source, "sid=authorized", "2026-08")
	if !errors.Is(err, errAmapBillingSchemaUnrecognized) {
		t.Fatalf("Fetch() error = %v, want schema guard", err)
	}
	if result == nil || result.Probe == nil || result.Probe.CanImport {
		t.Fatalf("unsafe record must not become importable: %#v", result)
	}
}

func TestAmapServiceUsageReaderNormalizesSnapshotWithoutLeakingSessionOrProviderID(t *testing.T) {
	const providerProductID = "private-product-rule-123456789"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "sid=authorized" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"products":[{"productId":"` + providerProductID + `","productName":"基础搜索服务","usedCount":1422721,"totalQuota":40000000,"unit":"次","purchaseChannel":"官网","billingPeriod":"月度","expiresAt":"2027-05-21"}]}}`))
	}))
	defer server.Close()

	source := &AmapBillingSource{}
	source.ID = 13
	reader := newAmapBillingReaderWithEndpoints(nil, []amapConsoleEndpoint{{url: server.URL, label: "高德已购服务用量"}}, server.Client(), 10)
	result, err := reader.FetchServiceUsage(context.Background(), source, "sid=authorized")
	if err != nil {
		t.Fatalf("FetchServiceUsage() error = %v", err)
	}
	if len(result.Snapshots) != 1 {
		t.Fatalf("snapshots = %d, want 1", len(result.Snapshots))
	}
	snapshot := result.Snapshots[0]
	if snapshot.ServiceName != "基础搜索服务" || snapshot.UsedQuantity != 1422721 || snapshot.TotalQuantity != 40000000 || snapshot.RemainingQuantity != 38577279 {
		t.Fatalf("unexpected usage snapshot: %#v", snapshot)
	}
	encoded, marshalErr := json.Marshal(snapshot)
	if marshalErr != nil {
		t.Fatalf("json.Marshal(snapshot) error = %v", marshalErr)
	}
	for _, value := range []string{"sid=authorized", providerProductID, snapshot.ServiceKey} {
		if strings.Contains(string(encoded), value) {
			t.Fatalf("usage snapshot leaked protected source value %q: %s", value, encoded)
		}
	}
}

func TestAmapServiceUsageReaderNormalizesOrderPageNestedBillingInfo(t *testing.T) {
	const providerProductID = "private-active-product-123456789"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "sid=authorized" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet {
			t.Fatalf("method = %s, want GET", r.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":[{"id":"` + providerProductID + `","productShowName":"基础搜索服务","channel":"官网","billingInfo":{"productCode":"base-search","cnt":40000000,"cntTotal":14264466,"cntRemain":25735534,"expTime":1812307200000}}]}`))
	}))
	defer server.Close()

	source := &AmapBillingSource{}
	source.ID = 14
	reader := newAmapBillingReaderWithEndpoints(nil, []amapConsoleEndpoint{{url: server.URL, label: "高德服务用量（订单页）"}}, server.Client(), 10)
	result, err := reader.FetchServiceUsage(context.Background(), source, "sid=authorized")
	if err != nil {
		t.Fatalf("FetchServiceUsage() error = %v", err)
	}
	if len(result.Snapshots) != 1 {
		t.Fatalf("snapshots = %d, want 1", len(result.Snapshots))
	}
	snapshot := result.Snapshots[0]
	if snapshot.ServiceName != "基础搜索服务" || snapshot.UsedQuantity != 14264466 || snapshot.TotalQuantity != 40000000 || snapshot.RemainingQuantity != 25735534 || snapshot.UsageUnit != "次" {
		t.Fatalf("unexpected nested active-product snapshot: %#v", snapshot)
	}
	encoded, marshalErr := json.Marshal(snapshot)
	if marshalErr != nil {
		t.Fatalf("json.Marshal(snapshot) error = %v", marshalErr)
	}
	for _, value := range []string{"sid=authorized", providerProductID, snapshot.ServiceKey} {
		if strings.Contains(string(encoded), value) {
			t.Fatalf("usage snapshot leaked protected source value %q: %s", value, encoded)
		}
	}
}
