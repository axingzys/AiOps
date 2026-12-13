package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Opt in only against a disposable local Loki; no configured cluster is used.
func TestLoggingExplorerLiveLoki(t *testing.T) {
	for _, shift := range []time.Duration{0, 500 * time.Microsecond} {
		t.Run(shift.String(), func(t *testing.T) { testLoggingExplorerLiveLoki(t, shift) })
	}
}

func testLoggingExplorerLiveLoki(t *testing.T, shift time.Duration) {
	endpoint := os.Getenv("OPSHUB_TEST_LOKI_URL")
	if endpoint == "" {
		t.Skip("OPSHUB_TEST_LOKI_URL is not set")
	}
	if !strings.HasPrefix(endpoint, "http://127.0.0.1:") {
		t.Fatal("live fixture requires a loopback disposable Loki")
	}
	start := time.Now().UTC().Truncate(time.Millisecond).Add(-5 * time.Second).Add(shift)
	end := start.Add(61 * time.Millisecond)
	namespace := "opshub-test-" + strconv.FormatInt(start.UnixNano(), 10)
	jsonLine := `{"pod":"body-pod","status":500,"message":"error"}`
	values := [][]string{
		{strconv.FormatInt(start.Add(-time.Nanosecond).UnixNano(), 10), jsonLine},
		{strconv.FormatInt(start.UnixNano(), 10), jsonLine},
		{strconv.FormatInt(start.Add(2*time.Millisecond-time.Nanosecond).UnixNano(), 10), jsonLine},
		{strconv.FormatInt(start.Add(2*time.Millisecond).UnixNano(), 10), `{"pod":"other","status":200}`},
		{strconv.FormatInt(end.Add(-time.Nanosecond).UnixNano(), 10), `pod=body-pod status=500 message=error`},
		{strconv.FormatInt(end.UnixNano(), 10), jsonLine},
	}
	payload, _ := json.Marshal(map[string]any{"streams": []any{map[string]any{"stream": map[string]string{"namespace": namespace, "cluster": "one", "pod": "label-pod"}, "values": values}}})
	response, err := http.Post(endpoint+"/loki/api/v1/push", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != 204 {
		t.Fatalf("push: %d %s", response.StatusCode, body)
	}
	h, cfg := loggingExplorerTestBackend(t, func(w http.ResponseWriter, r *http.Request) {
		target := endpoint + "/" + strings.SplitN(r.URL.Path, "/proxy/", 2)[1] + "?" + r.URL.RawQuery
		response, err := http.Get(target)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		defer response.Body.Close()
		data, _ := io.ReadAll(response.Body)
		w.WriteHeader(response.StatusCode)
		w.Write(data)
	})
	ctx := context.WithValue(context.Background(), loggingAccessContextKey{}, &loggingAccessScope{Namespaces: []string{namespace}})
	base := fmt.Sprintf(`{namespace=%q,cluster="one"}`, namespace)
	for _, tc := range []struct {
		source, field, value string
		want                 int
	}{{"json", "pod", "body-pod", 2}, {"logfmt", "status", "500", 1}, {"label", "pod", "label-pod", 4}} {
		query, err := appendLoggingFieldFilters(base, []loggingFieldFilter{{Source: tc.source, Field: tc.field, Operator: "eq", Value: tc.value}}, cfg)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := h.executeLoggingRangeQuery(ctx, 20, 77, cfg, query, start, end, 100, "forward", false, nil)
		if err != nil {
			t.Fatalf("%s filter: %v", tc.source, err)
		}
		if len(resp.Lines) != tc.want {
			t.Fatalf("%s filter got %d, want %d: %+v", tc.source, len(resp.Lines), tc.want, resp)
		}
	}
	resp, err := h.executeLoggingHistogram(ctx, 20, 77, cfg, loggingQueryPlan{LogQL: base}, start, end)
	if err != nil {
		t.Fatal(err)
	}
	if resp.TotalLines != 4 || len(resp.Buckets) != 31 || resp.Buckets[0].Count != 2 || resp.Buckets[1].Count != 1 || resp.Buckets[30].Count != 1 {
		t.Fatalf("live bucket boundaries are wrong: %+v", resp)
	}
	query, err := appendLoggingFieldFilters(base, []loggingFieldFilter{{Source: "json", Field: "status", Operator: "eq", Value: "500"}}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	filtered, err := h.executeLoggingHistogram(ctx, 20, 77, cfg, loggingQueryPlan{LogQL: query}, start, end)
	if err != nil {
		t.Fatal(err)
	}
	if filtered.TotalLines != 2 {
		t.Fatalf("live parsed histogram got %+v", filtered)
	}
	// The context handler uses adjacent [start, center) and [center, end)
	// windows. Check the actual Loki boundary contract before merging them.
	before, err := h.executeLoggingRangeQuery(ctx, 20, 77, cfg, base, start.Add(-time.Millisecond), start, 30, "backward", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	after, err := h.executeLoggingRangeQuery(ctx, 20, 77, cfg, base, start, end, 31, "forward", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	center := strconv.FormatInt(start.UnixNano(), 10)
	if len(before.Lines) != 1 || before.Lines[0].UnixNano == center || len(after.Lines) != 4 || after.Lines[0].UnixNano != center {
		t.Fatalf("context windows overlap or lost the anchor: before=%+v after=%+v", before.Lines, after.Lines)
	}
	merged := mergeLoggingContextLines(before.Lines, after.Lines)
	if len(merged) != 5 || loggingLineKey(merged[1]) != loggingLineKey(after.Lines[0]) {
		t.Fatalf("context merge changed the anchor or its neighbours: %+v", merged)
	}
}
