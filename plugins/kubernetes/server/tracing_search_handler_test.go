package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

const tracingSearchTestURL = "/?namespace=apps&start=2026-02-02T02:40:00Z&end=2026-02-02T02:41:00Z"

func TestTracingSearchSlowMetadataStillVerifiesCandidates(t *testing.T) {
	h, _ := tracingReadonlyFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/search"):
			select {
			case <-r.Context().Done():
				return
			case <-time.After(5100 * time.Millisecond):
			}
			fmt.Fprintf(w, `{"traces":[{"traceID":"%s","rootServiceName":"unverified-metadata"}]}`, tracingHTTPTestID)
		case strings.HasSuffix(r.URL.Path, "/api/traces/"+tracingHTTPTestID):
			fmt.Fprint(w, tracingHTTPTestBody)
		default:
			t.Errorf("unexpected upstream path: %s", r.URL)
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
	db, mock, closeDB := newLoggingHistoryMockDatabase(t)
	defer closeDB()
	h.db = db
	connection := tracingHTTPConnection()
	expectTracingConnection(mock, &connection, 3)
	expectTracingConnection(mock, &connection, 3)
	c, w := loggingScopedRequest("GET", tracingSearchTestURL+"&serviceName=orders", "", &loggingAccessScope{Namespaces: []string{"apps"}})
	h.SearchTracingTraces(c)
	var response struct {
		Data service.TraceSearchResponse `json:"data"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil ||
		len(response.Data.Results) != 1 || response.Data.Results[0].TraceID != tracingHTTPTestID ||
		strings.Contains(w.Body.String(), "unverified-metadata") {
		t.Fatalf("slow search failed to authorize full trace: %d %s", w.Code, w.Body)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestTracingSearchOldTempoFallbackRevalidatesFiltersAndEveryTrace(t *testing.T) {
	for _, minimum := range []string{"0.000020", "0.000031"} {
		t.Run(minimum, func(t *testing.T) {
			var searches atomic.Int32
			privateID := "963ac2e631d154f8928f12fafca6076f"
			body := strings.Replace(tracingHTTPTestBody, `"name":"GET /orders"`, `"status":{"code":2},"name":"GET /orders"`, 1)
			h, _ := tracingReadonlyFixture(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/api/search"):
					n := searches.Add(1)
					query := r.URL.Query().Get("q")
					if n == 1 {
						if !strings.Contains(query, "span:status = error") || !strings.Contains(query, "trace:duration") {
							t.Errorf("new Tempo query missing requested intrinsics: %s", query)
						}
						w.WriteHeader(400)
						fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","code":400,"message":"UPSTREAM_SECRET"}`)
						return
					}
					if n != 2 || query != `{ resource.k8s.namespace.name = "apps" && resource.service.name = "orders" && status = error }` || r.URL.Query().Get("limit") != "20" {
						t.Errorf("unsafe or repeated compatibility query: %s", r.URL)
					}
					fmt.Fprintf(w, `{"traces":[{"traceID":"%s","rootServiceName":"UPSTREAM_SECRET"},{"traceID":"%s"}]}`, tracingHTTPTestID, privateID)
				case strings.HasSuffix(r.URL.Path, "/api/traces/"+tracingHTTPTestID):
					fmt.Fprint(w, body)
				case strings.HasSuffix(r.URL.Path, "/api/traces/"+privateID):
					fmt.Fprint(w, strings.ReplaceAll(strings.ReplaceAll(body, tracingHTTPTestID, privateID), `"apps"`, `"private"`))
				default:
					t.Errorf("unexpected upstream path: %s", r.URL)
					w.WriteHeader(500)
				}
			})
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			h.db = db
			connection := tracingHTTPConnection()
			expectTracingConnection(mock, &connection, 3)
			expectTracingConnection(mock, &connection, 3)
			c, w := loggingScopedRequest("GET", tracingSearchTestURL+"&serviceName=orders&errorOnly=true&minDurationMs="+minimum+"&maxDurationMs=0.000040", "", &loggingAccessScope{Namespaces: []string{"apps"}})
			h.SearchTracingTraces(c)
			var response struct {
				Data service.TraceSearchResponse `json:"data"`
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || searches.Load() != 2 {
				t.Fatalf("status=%d searches=%d body=%s", w.Code, searches.Load(), w.Body)
			}
			want := 1
			if minimum == "0.000031" {
				want = 0
			}
			if len(response.Data.Results) != want || !response.Data.Truncated || !strings.Contains(w.Body.String(), "兼容搜索") || strings.Contains(w.Body.String(), "UPSTREAM_SECRET") || strings.Contains(w.Body.String(), privateID) {
				t.Fatalf("compatibility search bypassed filtering or authorization: %s", w.Body)
			}
			if want == 1 && (response.Data.Results[0].DurationNs != "30" || response.Data.Results[0].ErrorCount != 1) {
				t.Fatalf("wrong complete-trace summary: %+v", response.Data.Results[0])
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTracingSearchCompatibilityDoesNotRetryOtherUpstreamFailures(t *testing.T) {
	for _, code := range []int{401, 403, 404, 405, 429, 500, 501, 503} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			var searches atomic.Int32
			h, _ := tracingReadonlyFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/api/search") {
					searches.Add(1)
					w.WriteHeader(code)
					fmt.Fprintf(w, `{"kind":"Status","apiVersion":"v1","code":%d,"message":"UPSTREAM_SECRET"}`, code)
					return
				}
				fmt.Fprint(w, "ready")
			})
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			h.db = db
			connection := tracingHTTPConnection()
			expectTracingConnection(mock, &connection, 1)
			c, w := loggingScopedRequest("GET", tracingSearchTestURL+"&serviceName=orders&errorOnly=true&minDurationMs=1", "", &loggingAccessScope{Namespaces: []string{"apps"}})
			h.SearchTracingTraces(c)
			if w.Code == 200 || searches.Load() != 1 || strings.Contains(w.Body.String(), "UPSTREAM_SECRET") {
				t.Fatalf("unexpected retry or leaked failure: status=%d searches=%d body=%s", w.Code, searches.Load(), w.Body)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTracingSearchRejectsRawQueriesAndUnauthorizedNamespaceBeforeUpstream(t *testing.T) {
	h := &AddonHandler{}
	for _, tc := range []struct {
		url    string
		scope  *loggingAccessScope
		status int
	}{
		{tracingSearchTestURL, nil, 403},
		{tracingSearchTestURL, &loggingAccessScope{Namespaces: []string{"private"}}, 403},
		{tracingSearchTestURL + "&q=%7B%7D", &loggingAccessScope{Namespaces: []string{"apps"}}, 400},
		{tracingSearchTestURL + "&namespace=private", &loggingAccessScope{Namespaces: []string{"apps"}}, 400},
		{tracingSearchTestURL + "&limit=21", &loggingAccessScope{Namespaces: []string{"apps"}}, 400},
		{strings.Replace(tracingSearchTestURL, "namespace=apps&", "", 1), &loggingAccessScope{AllNamespaces: true}, 400},
		{tracingSearchTestURL + "&bad=%GG", &loggingAccessScope{AllNamespaces: true}, 400},
	} {
		c, w := loggingScopedRequest("GET", tc.url, "", tc.scope)
		h.SearchTracingTraces(c)
		if w.Code != tc.status {
			t.Fatalf("%s status=%d body=%s", tc.url, w.Code, w.Body)
		}
	}
}

func TestTracingSearchReturnsOnlyFullTraceAuthorizedSummary(t *testing.T) {
	privateID := "963ac2e631d154f8928f12fafca6076f"
	h, _ := tracingReadonlyFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/search"):
			if r.URL.Query().Get("q") != `{ resource.k8s.namespace.name = "apps" && resource.service.name = "orders" }` || r.URL.Query().Get("limit") != "20" {
				t.Errorf("unsafe query: %s", r.URL)
			}
			fmt.Fprintf(w, `{"traces":[{"traceID":"%s","rootServiceName":"UPSTREAM_SECRET","rootTraceName":"UPSTREAM_SECRET","durationMs":999999},{"traceID":"%s","rootServiceName":"PRIVATE_METADATA"}],"metrics":{"inspectedTraces":99999}}`, tracingHTTPTestID, privateID)
		case strings.HasSuffix(r.URL.Path, "/api/traces/"+tracingHTTPTestID):
			fmt.Fprint(w, tracingHTTPTestBody)
		case strings.HasSuffix(r.URL.Path, "/api/traces/"+privateID):
			fmt.Fprint(w, strings.ReplaceAll(strings.ReplaceAll(tracingHTTPTestBody, tracingHTTPTestID, privateID), `"apps"`, `"private"`))
		default:
			t.Errorf("unexpected upstream path: %s", r.URL)
			w.WriteHeader(500)
		}
	})
	db, mock, closeDB := newLoggingHistoryMockDatabase(t)
	defer closeDB()
	h.db = db
	connection := tracingHTTPConnection()
	expectTracingConnection(mock, &connection, 3)
	expectTracingConnection(mock, &connection, 3)
	c, w := loggingScopedRequest("GET", tracingSearchTestURL+"&serviceName=orders", "", &loggingAccessScope{Namespaces: []string{"apps"}})
	h.SearchTracingTraces(c)
	var response struct {
		Data service.TraceSearchResponse `json:"data"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || len(response.Data.Results) != 1 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
	row := response.Data.Results[0]
	if row.TraceID != tracingHTTPTestID || row.RootServiceName != "orders" || row.RootTraceName != "GET /orders" || row.DurationNs != "30" || row.SpanCount != 1 || row.ServiceCount != 1 || row.ErrorCount != 0 || !response.Data.Truncated {
		t.Fatalf("unsafe summary: %+v", response)
	}
	for _, secret := range []string{"UPSTREAM_SECRET", "PRIVATE_METADATA", privateID, "99999", "inspectedTraces", "SELECT"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("leaked %s", secret)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestTracingSearchClassifiesUnsupportedWithoutExposingUpstreamErrors(t *testing.T) {
	for _, upstreamStatus := range []int{400, 404, 405, 501, 503} {
		for _, healthy := range []bool{true, false} {
			t.Run(fmt.Sprintf("%d/healthy=%v", upstreamStatus, healthy), func(t *testing.T) {
				h, _ := tracingReadonlyFixture(t, func(w http.ResponseWriter, r *http.Request) {
					if healthy && !strings.HasSuffix(r.URL.Path, "/api/search") {
						fmt.Fprint(w, "ready")
						return
					}
					w.WriteHeader(upstreamStatus)
					fmt.Fprintf(w, `{"kind":"Status","apiVersion":"v1","code":%d,"message":"UPSTREAM_SECRET"}`, upstreamStatus)
				})
				db, mock, closeDB := newLoggingHistoryMockDatabase(t)
				defer closeDB()
				h.db = db
				connection := tracingHTTPConnection()
				expectTracingConnection(mock, &connection, 1)
				c, w := loggingScopedRequest("GET", tracingSearchTestURL, "", &loggingAccessScope{Namespaces: []string{"apps"}})
				h.SearchTracingTraces(c)
				want := 502
				if healthy && upstreamStatus != 503 {
					want = 501
				}
				if w.Code != want || strings.Contains(w.Body.String(), "UPSTREAM_SECRET") {
					t.Fatalf("status=%d body=%s", w.Code, w.Body)
				}
				if want == 501 && !strings.Contains(w.Body.String(), "TRACE_SEARCH_UNSUPPORTED") {
					t.Fatalf("missing recognizable code: %s", w.Body)
				}
				if err := mock.ExpectationsWereMet(); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestTracingSearchRejectsConcurrentSourceChangesAndMalformedResults(t *testing.T) {
	for _, testCase := range []string{"connection changed", "malformed search", "oversized search", "partial search", "partial candidate"} {
		t.Run(testCase, func(t *testing.T) {
			h, _ := tracingReadonlyFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/api/search") {
					switch testCase {
					case "malformed search":
						fmt.Fprint(w, `{"unsupported":true}`)
						return
					case "oversized search":
						fmt.Fprint(w, strings.Repeat(" ", service.TraceSearchMaxBytes+1))
						return
					case "partial search":
						w.WriteHeader(206)
					}
					fmt.Fprintf(w, `{"traces":[{"traceID":"%s"}]}`, tracingHTTPTestID)
					return
				}
				if testCase == "partial candidate" {
					w.WriteHeader(206)
				}
				fmt.Fprint(w, tracingHTTPTestBody)
			})
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			h.db = db
			connection := tracingHTTPConnection()
			expectTracingConnection(mock, &connection, 1)
			want := 502
			if testCase == "connection changed" {
				expectTracingConnection(mock, nil, 2)
				want = 409
			}
			if testCase == "oversized search" {
				want = 413
			}
			if testCase == "partial candidate" {
				expectTracingConnection(mock, &connection, 1)
				want = 200
			}
			c, w := loggingScopedRequest("GET", tracingSearchTestURL, "", &loggingAccessScope{Namespaces: []string{"apps"}})
			h.SearchTracingTraces(c)
			if w.Code != want || strings.Contains(w.Body.String(), "GET /orders") {
				t.Fatalf("status=%d body=%s", w.Code, w.Body)
			}
			if testCase == "partial candidate" && (!strings.Contains(w.Body.String(), `"results":[]`) || !strings.Contains(w.Body.String(), `"truncated":true`)) {
				t.Fatalf("partial candidate not reported: %s", w.Body)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTracingSearchQuotesSharedClusterAttributeAndValue(t *testing.T) {
	connection := tracingHTTPConnection()
	connection.DataScope = service.TraceDataScope{Mode: "shared", ClusterAttribute: "org.cluster-id", ClusterValue: `prod" && true`}
	h, _ := tracingReadonlyFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/api/search") {
			t.Fatalf("unexpected upstream request: %s", r.URL)
		}
		q := r.URL.Query().Get("q")
		if !strings.Contains(q, `resource."org.cluster-id" = "prod\" && true"`) || !strings.Contains(q, `resource.service.name = "orders\" } || { true"`) {
			t.Errorf("unescaped query: %s", q)
		}
		fmt.Fprint(w, `{"traces":[]}`)
	})
	db, mock, closeDB := newLoggingHistoryMockDatabase(t)
	defer closeDB()
	h.db = db
	expectTracingConnection(mock, &connection, 1)
	expectTracingConnection(mock, &connection, 1)
	c, w := loggingScopedRequest("GET", tracingSearchTestURL+"&serviceName="+url.QueryEscape(`orders" } || { true`), "", &loggingAccessScope{Namespaces: []string{"apps"}})
	h.SearchTracingTraces(c)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestTracingSearchCachesCompatibilityPerConnectionGeneration(t *testing.T) {
	var searches atomic.Int32
	body := strings.Replace(tracingHTTPTestBody, `"name":"GET /orders"`, `"status":{"code":2},"name":"GET /orders"`, 1)
	h, _ := tracingReadonlyFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/search") {
			searches.Add(1)
			if strings.Contains(r.URL.Query().Get("q"), "span:status") {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","code":400,"message":"unsupported"}`)
				return
			}
			fmt.Fprintf(w, `{"traces":[{"traceID":"%s"}]}`, tracingHTTPTestID)
			return
		}
		fmt.Fprint(w, body)
	})
	db, mock, closeDB := newLoggingHistoryMockDatabase(t)
	defer closeDB()
	h.db = db
	connection := tracingHTTPConnection()

	// First request on generation 3 hits 400 once and falls back (2 searches total).
	expectTracingConnection(mock, &connection, 3)
	expectTracingConnection(mock, &connection, 3)
	c1, w1 := loggingScopedRequest("GET", tracingSearchTestURL+"&serviceName=orders&errorOnly=true", "", &loggingAccessScope{Namespaces: []string{"apps"}})
	h.SearchTracingTraces(c1)
	if w1.Code != 200 || searches.Load() != 2 {
		t.Fatalf("first call: code=%d searches=%d body=%s", w1.Code, searches.Load(), w1.Body)
	}

	// Second request on same generation 3 uses cached compatible mode directly (only +1 search).
	expectTracingConnection(mock, &connection, 3)
	expectTracingConnection(mock, &connection, 3)
	c2, w2 := loggingScopedRequest("GET", tracingSearchTestURL+"&serviceName=orders&errorOnly=true", "", &loggingAccessScope{Namespaces: []string{"apps"}})
	h.SearchTracingTraces(c2)
	if w2.Code != 200 || searches.Load() != 3 {
		t.Fatalf("cached call: code=%d searches=%d body=%s", w2.Code, searches.Load(), w2.Body)
	}

	// Generation 4 re-probes modern intrinsics first (+2 searches).
	expectTracingConnection(mock, &connection, 4)
	expectTracingConnection(mock, &connection, 4)
	c3, w3 := loggingScopedRequest("GET", tracingSearchTestURL+"&serviceName=orders&errorOnly=true", "", &loggingAccessScope{Namespaces: []string{"apps"}})
	h.SearchTracingTraces(c3)
	if w3.Code != 200 || searches.Load() != 5 {
		t.Fatalf("new generation call: code=%d searches=%d body=%s", w3.Code, searches.Load(), w3.Body)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestTracingSearchHotWindowFastPathAndFullWindowFallback(t *testing.T) {
	// Window is 1 hour (01:41:00Z .. 02:41:00Z); tracingHTTPTestBody span is at 02:40:00Z (within last 10m).
	const oneHourURL = "/?namespace=apps&start=2026-02-02T01:41:00Z&end=2026-02-02T02:41:00Z&serviceName=orders"

	t.Run("hot slice hit skips full 1h scan", func(t *testing.T) {
		var searchCalls atomic.Int32
		h, _ := tracingReadonlyFixture(t, func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/api/search") {
				searchCalls.Add(1)
				if r.URL.Query().Get("start") != "1769999460" { // 02:31:00Z = end - 10m
					t.Errorf("expected 10m hot start 1769999460, got %s", r.URL.Query().Get("start"))
				}
				fmt.Fprintf(w, `{"traces":[{"traceID":"%s"}]}`, tracingHTTPTestID)
				return
			}
			fmt.Fprint(w, tracingHTTPTestBody)
		})
		db, mock, closeDB := newLoggingHistoryMockDatabase(t)
		defer closeDB()
		h.db = db
		connection := tracingHTTPConnection()
		expectTracingConnection(mock, &connection, 1)
		expectTracingConnection(mock, &connection, 1)
		c, w := loggingScopedRequest("GET", oneHourURL, "", &loggingAccessScope{Namespaces: []string{"apps"}})
		h.SearchTracingTraces(c)
		if w.Code != 200 || searchCalls.Load() != 1 || !strings.Contains(w.Body.String(), tracingHTTPTestID) || !strings.Contains(w.Body.String(), "最近 10 分钟") {
			t.Fatalf("hot window fast path failed: code=%d calls=%d body=%s", w.Code, searchCalls.Load(), w.Body)
		}
	})

	t.Run("hot slice empty transparently falls back to full 1h window", func(t *testing.T) {
		var searchCalls atomic.Int32
		h, _ := tracingReadonlyFixture(t, func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/api/search") {
				n := searchCalls.Add(1)
				if n == 1 {
					fmt.Fprint(w, `{"traces":[]}`)
					return
				}
				if r.URL.Query().Get("start") != "1769996460" { // 01:41:00Z full 1h start
					t.Errorf("expected full 1h start 1769996460, got %s", r.URL.Query().Get("start"))
				}
				fmt.Fprintf(w, `{"traces":[{"traceID":"%s"}]}`, tracingHTTPTestID)
				return
			}
			fmt.Fprint(w, tracingHTTPTestBody)
		})
		db, mock, closeDB := newLoggingHistoryMockDatabase(t)
		defer closeDB()
		h.db = db
		connection := tracingHTTPConnection()
		expectTracingConnection(mock, &connection, 1)
		expectTracingConnection(mock, &connection, 1)
		c, w := loggingScopedRequest("GET", oneHourURL, "", &loggingAccessScope{Namespaces: []string{"apps"}})
		h.SearchTracingTraces(c)
		if w.Code != 200 || searchCalls.Load() != 2 || !strings.Contains(w.Body.String(), tracingHTTPTestID) || strings.Contains(w.Body.String(), "最近 10 分钟") {
			t.Fatalf("full window fallback failed: code=%d calls=%d body=%s", w.Code, searchCalls.Load(), w.Body)
		}
	})
}
