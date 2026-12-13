package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

const loggingNegativeOffsetError = "parse error at line 1: syntax error: unexpected -, expecting DURATION"

type loggingLokiTestTransport func(*http.Request) (*http.Response, error)

func (f loggingLokiTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestLoggingHistogramLegacyFallbackLimitsConcurrencyAndKeepsScope(t *testing.T) {
	var ranges, instants, active, maximum atomic.Int32
	started := make(chan struct{})
	h, cfg := loggingExplorerTestBackend(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/query_range") {
			ranges.Add(1)
			http.Error(w, loggingNegativeOffsetError, http.StatusBadRequest)
			return
		}
		instants.Add(1)
		n := active.Add(1)
		defer active.Add(-1)
		for old := maximum.Load(); n > old && !maximum.CompareAndSwap(old, n); old = maximum.Load() {
		}
		if n == 2 && instants.Load() == 2 {
			close(started)
		}
		select {
		case <-started:
		case <-r.Context().Done():
			return
		}
		query := r.URL.Query().Get("query")
		if !strings.HasSuffix(r.URL.Path, "/query") || !strings.Contains(query, "sum by (ns,cluster)") || strings.Contains(query, "offset -") || r.URL.Query().Get("limit") != "" {
			t.Errorf("unexpected legacy request: %s %s", r.URL.Path, query)
		}
		timestamp, _ := strconv.ParseInt(r.URL.Query().Get("time"), 10, 64)
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"ns":"apps","cluster":"one","__opshub_histogram_part":"window"},"value":[%.3f,"2"]}]}}`, float64(timestamp/int64(time.Millisecond))/1000)
	})
	cfg.LabelMapping = map[string]string{"namespace": "ns"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, loggingAccessContextKey{}, &loggingAccessScope{Namespaces: []string{"apps"}})
	start := time.Date(2026, 10, 15, 0, 0, 0, 500000, time.UTC)
	result, err := h.executeLoggingHistogram(ctx, 20, 77, cfg, loggingQueryPlan{LogQL: `{ns="apps",cluster="one"}`}, start, start.Add(8*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if ranges.Load() != 1 || instants.Load() != 8 || maximum.Load() != 2 || result.TotalLines != 16 || len(result.Buckets) != 8 {
		t.Fatalf("unexpected fallback: ranges=%d instants=%d concurrency=%d result=%+v", ranges.Load(), instants.Load(), maximum.Load(), result)
	}
}

func TestLoggingHistogramDoesNotFallbackForUnrelatedErrors(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 422, 503, 504} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var calls atomic.Int32
			h, cfg := loggingExplorerTestBackend(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				http.Error(w, "unrelated upstream error", status)
			})
			_, err := h.executeLoggingHistogram(context.Background(), 20, 77, cfg, loggingQueryPlan{LogQL: `{namespace="apps"}`}, time.Unix(0, 0), time.Unix(60, 0))
			if err == nil || calls.Load() != 1 {
				t.Fatalf("unexpected retry: calls=%d err=%v", calls.Load(), err)
			}
		})
	}
}

func TestLoggingHistogramLegacyCancellationStopsPendingBuckets(t *testing.T) {
	var instants atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h, cfg := loggingExplorerTestBackend(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/query_range") {
			http.Error(w, loggingNegativeOffsetError, http.StatusBadRequest)
			return
		}
		instants.Add(1)
		cancel()
		<-r.Context().Done()
	})
	result, err := h.executeLoggingHistogram(ctx, 20, 77, cfg, loggingQueryPlan{LogQL: `{namespace="apps"}`}, time.Unix(0, 0), time.Unix(60, 0))
	if err == nil || instants.Load() < 1 || instants.Load() > 2 || len(result.Buckets) != 0 {
		t.Fatalf("cancellation returned partial counts or kept querying: calls=%d result=%+v err=%v", instants.Load(), result, err)
	}
}

func TestLoggingHistogramLegacyRejectsInvalidOrUnauthorizedResults(t *testing.T) {
	for _, body := range []string{
		`{"status":"error","error":"private upstream detail"}`,
		`{"status":"success","data":{"resultType":"matrix","result":[]}}`,
		`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"namespace":"secret","cluster":"one","__opshub_histogram_part":"window"},"value":[1,"1"]}]}}`,
		`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"namespace":"apps","cluster":"other","__opshub_histogram_part":"window"},"value":[1,"1"]}]}}`,
		`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"namespace":"apps","cluster":"one","__opshub_histogram_part":"window"},"value":[2,"1"]}]}}`,
		`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"namespace":"apps","cluster":"one","__opshub_histogram_part":"window"},"value":[1,"-1"]}]}}`,
		`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"namespace":"apps","cluster":"one","__opshub_histogram_part":"window"},"value":[1,"NaN"]}]}}`,
		`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"namespace":"apps","cluster":"one","__opshub_histogram_part":"window"},"value":[1,"1.5"]}]}}`,
		`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"namespace":"apps","cluster":"one"},"value":[1,"1"]}]}}`,
		`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"namespace":"apps","cluster":"one","__opshub_histogram_part":"prefix"},"value":[1,"1"]}]}}`,
	} {
		h, cfg := loggingExplorerTestBackend(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
		ctx := context.WithValue(context.Background(), loggingAccessContextKey{}, &loggingAccessScope{Namespaces: []string{"apps"}})
		if _, err := h.queryLoggingLegacyHistogramBucket(ctx, 20, 77, cfg, `{namespace="apps"}`, time.Unix(0, 0), time.Unix(1, 0), nil); err == nil {
			t.Fatalf("accepted invalid result: %s", body)
		}
	}
}

func TestLoggingInstantQueryUsesConfiguredReadOnlyService(t *testing.T) {
	h, calls := loggingReadonlyFixture(t, "/api/v1/namespaces/logs/services/loki-stack:3100/proxy/loki/api/v1/query", http.StatusBadRequest)
	cfg := defaultLoggingConfig()
	cfg.Endpoint = loggingEndpointConfig{Type: loggingEndpointClusterService, Namespace: "logs", ServiceName: "loki-stack", ServicePort: 3100, Scheme: "http"}
	_, status, err := h.loggingLokiRaw(context.Background(), 1, 77, cfg, http.MethodGet, "/loki/api/v1/query", nil, nil)
	if status != http.StatusBadRequest || err == nil || calls.Load() != 2 || classifyLoggingConnectionError(err).code != errorCodeLoggingQueryRejected || strings.Contains(err.Error(), "UPSTREAM-SECRET") {
		t.Fatalf("instant query did not reach the authorized service with the dedicated identity: calls=%d status=%d err=%v", calls.Load(), status, err)
	}
}

func TestLoggingQueryErrorsAreClassifiedAndRedactedForBothTransports(t *testing.T) {
	for _, transport := range []string{"service", "external"} {
		for _, status := range []int{400, 422, 503} {
			t.Run(transport+strconv.Itoa(status), func(t *testing.T) {
				upstream := func(w http.ResponseWriter, r *http.Request) {
					http.Error(w, loggingNegativeOffsetError+" UPSTREAM-SECRET", status)
				}
				h, cfg := loggingExplorerTestBackend(t, upstream)
				if transport == "external" {
					original := http.DefaultTransport
					t.Cleanup(func() { http.DefaultTransport = original })
					http.DefaultTransport = loggingLokiTestTransport(func(r *http.Request) (*http.Response, error) {
						return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(loggingNegativeOffsetError + " UPSTREAM-SECRET")), Request: r}, nil
					})
					cfg.Endpoint = loggingEndpointConfig{Type: loggingEndpointExternalURL, URL: "https://loki.example.test"}
				}
				_, gotStatus, err := h.loggingLokiRaw(context.Background(), 20, 77, cfg, http.MethodGet, "/loki/api/v1/query_range", nil, nil)
				if err == nil || gotStatus != status {
					t.Fatalf("lost upstream status: status=%d err=%v", gotStatus, err)
				}
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				writeLoggingClientError(c, err)
				var response struct {
					ErrorCode string `json:"errorCode"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
					t.Fatal(err)
				}
				wantCode, wantStatus := errorCodeLoggingQueryRejected, http.StatusUnprocessableEntity
				if status == 503 {
					wantCode, wantStatus = errorCodeLoggingLokiUnavailable, http.StatusBadGateway
				}
				if w.Code != wantStatus || response.ErrorCode != wantCode || strings.Contains(w.Body.String(), "UPSTREAM-SECRET") || strings.Contains(w.Body.String(), "parse error") {
					t.Fatalf("incorrect or unsafe error: %d %s", w.Code, w.Body.String())
				}
			})
		}
	}
}
