package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	kubeaggregator "k8s.io/kube-aggregator/pkg/client/clientset_generated/clientset"
	metricsv "k8s.io/metrics/pkg/client/clientset/versioned"
)

func TestLoggingFieldFiltersAreExactAndIsolateParsers(t *testing.T) {
	cfg := defaultLoggingConfig()
	cfg.LabelMapping = map[string]string{"pod": "pod_name"}
	query, err := appendLoggingFieldFilters(`{namespace="apps"}`, []loggingFieldFilter{
		{Source: "json", Field: "pod", Operator: "eq", Value: `a"b\c`},
		{Source: "label", Field: "pod", Operator: "neq", Value: " other "},
		{Source: "logfmt", Field: "status", Operator: "eq", Value: "500"},
	}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{` | pod_name!=" other "`, `| json __opshub_field_0="pod"`, `__opshub_field_0="a\"b\\c"`, `| logfmt --strict __opshub_field_2="status"`, `| __error__=""`, `| drop __opshub_field_0`} {
		if !strings.Contains(query, want) {
			t.Fatalf("missing %s in %s", want, query)
		}
	}
	if strings.Index(query, `pod_name!=`) > strings.Index(query, `| json`) {
		t.Fatal("labels must filter before parsers")
	}
	for _, filter := range []loggingFieldFilter{
		{Source: "raw", Field: "foo", Operator: "eq"}, {Source: "json", Field: "foo.bar", Operator: "eq"},
		{Source: "label", Field: `pod | drop namespace`, Operator: "eq"}, {Source: "label", Field: "foo", Operator: "regex"},
		{Source: "label", Field: "foo", Operator: "eq", Value: "bad\nvalue"}, {Source: "label", Field: "foo", Operator: "eq", Value: strings.Repeat("界", 171)},
	} {
		if _, err := appendLoggingFieldFilters("{}", []loggingFieldFilter{filter}, cfg); err == nil {
			t.Fatalf("accepted invalid filter %+v", filter)
		}
	}
	if _, err := appendLoggingFieldFilters("{}", make([]loggingFieldFilter, 9), cfg); err == nil {
		t.Fatal("accepted 9 filters")
	}
}

func TestLoggingCursorPreservesSameTimestampStreamsAndDuplicateOccurrences(t *testing.T) {
	line := func(ts, stream, message string) loggingLogLine {
		return loggingLogLine{UnixNano: ts, Labels: map[string]string{"stream": stream}, Message: message}
	}
	a, b, older := line("200", "stdout", "same"), line("200", "stderr", "same"), line("100", "stdout", "older")
	cursor := loggingPageCursor{Version: 1, Query: "query", Seen: map[string]int{}}
	first := paginateLoggingLines(loggingQueryResponse{Lines: []loggingLogLine{a}, Truncated: true}, cursor, 1, 20)
	decode := func(raw string) loggingPageCursor {
		payload, _ := base64.RawURLEncoding.DecodeString(raw)
		var c loggingPageCursor
		if err := json.Unmarshal(payload, &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	cursor = decode(first.NextCursor)
	second := paginateLoggingLines(loggingQueryResponse{Lines: []loggingLogLine{a, a, b}, Truncated: true}, cursor, 2, 20)
	if len(second.Lines) != 2 || second.Lines[0].Labels["stream"] != "stdout" || second.Lines[1].Labels["stream"] != "stderr" {
		t.Fatalf("duplicate occurrence/stream lost: %+v", second)
	}
	cursor = decode(second.NextCursor)
	third := paginateLoggingLines(loggingQueryResponse{Lines: []loggingLogLine{b, a, a, older}}, cursor, 2, 20)
	if len(third.Lines) != 1 || third.Lines[0].UnixNano != "100" || third.NextCursor != "" {
		t.Fatalf("boundary replay failed: %+v", third)
	}
	stalled := paginateLoggingLines(loggingQueryResponse{Lines: []loggingLogLine{a, a, b}, Truncated: true}, cursor, 2, 20)
	if stalled.NextCursor != "" || len(stalled.Warnings) == 0 {
		t.Fatal("stalled cursor must stop with a warning")
	}
}

func TestLoggingCursorBindsScopeAndRejectsWindowTampering(t *testing.T) {
	start, end := time.Unix(0, 100), time.Unix(0, 500)
	old := loggingPageCursor{Version: 1, Query: "original", Boundary: "200", Seen: map[string]int{strings.Repeat("a", 64): 1}}
	encode := func(c loggingPageCursor) string {
		raw, _ := json.Marshal(c)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	if _, err := decodeLoggingPageCursor(encode(old), "changed", start, end, 1000); err == nil {
		t.Fatal("accepted changed query")
	}
	old.Boundary = "600"
	if _, err := decodeLoggingPageCursor(encode(old), "original", start, end, 1000); err == nil {
		t.Fatal("accepted boundary outside original window")
	}
	old.Boundary = "200"
	old.Seen[strings.Repeat("a", 64)] = 1001
	if _, err := decodeLoggingPageCursor(encode(old), "original", start, end, 1000); err == nil {
		t.Fatal("accepted oversized offset")
	}
}

func loggingExplorerTestBackend(t *testing.T, handler http.HandlerFunc) (*AddonHandler, loggingAddonConfig) {
	t.Helper()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/namespaces/kube-system" {
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"kube-system","uid":"cluster-test"}}`)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(api.Close)
	config := &rest.Config{Host: api.URL}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	dyn, err := dynamic.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	h := &AddonHandler{capabilityObserver: loggingTestObserver{service.CapabilityReadOnlyExecutor{ClusterUID: "cluster-test", Executor: capability.ExecutorIdentity{Ref: "readonly-test", CredentialVersion: "v1"}, Kubernetes: client, Dynamic: dyn, APIRegistration: &kubeaggregator.Clientset{}, Metrics: &metricsv.Clientset{}}}}
	cfg := defaultLoggingConfig()
	cfg.Endpoint = loggingEndpointConfig{Type: loggingEndpointClusterService, Namespace: "monitoring", ServiceName: "loki", ServicePort: 3100, Scheme: "http"}
	cfg.DataScope = loggingDataScope{Mode: "shared", ClusterLabel: "cluster", ClusterValue: "one"}
	return h, cfg
}

func TestLoggingHistogramAggregatesWholeWindowWithoutOverlapOrOutsideBuckets(t *testing.T) {
	start := time.Date(2026, 10, 13, 1, 0, 0, 0, time.UTC)
	end := start.Add(61 * time.Second)
	calls := 0
	h, cfg := loggingExplorerTestBackend(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		q := r.URL.Query()
		if !strings.Contains(q.Get("query"), `sum by (namespace,cluster) (count_over_time({cluster="one",namespace="apps"} |= "error"[`) || q.Get("limit") != "" {
			t.Fatalf("not independent metric aggregation: %v", q)
		}
		from, _ := strconv.ParseInt(q.Get("start"), 10, 64)
		to, _ := strconv.ParseInt(q.Get("end"), 10, 64)
		step, _ := strconv.ParseFloat(q.Get("step"), 64)
		width := int64(step*1000+0.5) * int64(time.Millisecond)
		offset, _ := strconv.ParseInt(regexp.MustCompile(`offset (-?[0-9]+)ns`).FindStringSubmatch(q.Get("query"))[1], 10, 64)
		if from-offset-width < start.UnixNano()-1 || to-offset >= end.UnixNano() {
			t.Fatalf("aggregation outside window: %v", q)
		}
		values := []any{}
		for ts := from; ts <= to; ts += width {
			values = append(values, []any{float64(ts/int64(time.Millisecond)) / 1000, "1000"})
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": []any{map[string]any{"metric": map[string]string{"namespace": "apps", "cluster": "one"}, "values": values}}}})
	})
	ctx := context.WithValue(context.Background(), loggingAccessContextKey{}, &loggingAccessScope{Namespaces: []string{"apps"}})
	resp, err := h.executeLoggingHistogram(ctx, 20, 77, cfg, loggingQueryPlan{LogQL: `{cluster="one",namespace="apps"} |= "error"`}, start, end)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(resp.Buckets) != 60 || resp.TotalLines != 60000 || resp.Buckets[0].Start != start.Format(time.RFC3339Nano) || resp.Buckets[59].End != end.Format(time.RFC3339Nano) {
		t.Fatalf("incorrect histogram: calls=%d %+v", calls, resp)
	}
	for i := 1; i < len(resp.Buckets); i++ {
		if resp.Buckets[i-1].End != resp.Buckets[i].Start {
			t.Fatal("gap or overlap")
		}
	}
}

func TestLoggingHistogramRejectsInvalidAggregationAndWrongScope(t *testing.T) {
	for _, body := range []string{
		`{"status":"error","error":"unsupported aggregation"}`,
		`{"status":"success","data":{"resultType":"streams","result":[]}}`,
		`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"namespace":"secret","cluster":"one"},"values":[]}]}}`,
		`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"namespace":"apps","cluster":"other"},"values":[]}]}}`,
	} {
		h, cfg := loggingExplorerTestBackend(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
		ctx := context.WithValue(context.Background(), loggingAccessContextKey{}, &loggingAccessScope{Namespaces: []string{"apps"}})
		if _, err := h.executeLoggingHistogram(ctx, 20, 77, cfg, loggingQueryPlan{LogQL: `{namespace="apps"}`}, time.Unix(0, 0), time.Unix(60, 0)); err == nil {
			t.Fatalf("accepted bad aggregation: %s", body)
		}
	}
}

func TestLoggingHistoryRestoresAllFiltersAndClearsCursor(t *testing.T) {
	req := loggingContextQueryRequest{Scope: "namespace", Namespace: "apps", Keywords: []string{"timeout"}, KeywordMatch: "any", IgnoreCase: true, Cursor: "old-cursor", Filters: []loggingFieldFilter{{Source: "json", Field: "status", Operator: "eq", Value: "500"}}}
	raw, _ := json.Marshal(req)
	var mapped map[string]any
	json.Unmarshal(raw, &mapped)
	got := loggingContextFromMap(map[string]any{"context": mapped})
	if len(got.Filters) != 1 || len(got.Keywords) != 1 || !got.IgnoreCase || got.KeywordMatch != "any" || got.Cursor != "" {
		t.Fatalf("lost filters: %+v", got)
	}
}

func TestLoggingHistoryExcludesAutomaticHistogramAudits(t *testing.T) {
	db, mock, closeDB := newLoggingHistoryMockDatabase(t)
	defer closeDB()
	mock.ExpectQuery(`SELECT .*k8s_logging_query_records.*action IN`).
		WithArgs(20, 77, "query-range", "context-query", "context_around", "export", "timeline", 20).
		WillReturnRows(sqlmock.NewRows([]string{"query_id"}))
	c, w := loggingScopedRequest(http.MethodGet, "/", "", &loggingAccessScope{PlatformAdmin: true, AllNamespaces: true})
	(&AddonHandler{db: db}).ListLoggingHistory(c)
	if w.Code != http.StatusOK {
		t.Fatalf("history status %d: %s", w.Code, w.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestLoggingPaginationRoundTripAcrossStreamsInBothDirections(t *testing.T) {
	for _, direction := range []string{"forward", "backward"} {
		t.Run(direction, func(t *testing.T) {
			base := time.Date(2026, 10, 13, 0, 0, 0, 0, time.UTC)
			type entry struct {
				ns              int64
				stream, message string
			}
			entries := []entry{{base.Add(time.Second).UnixNano(), "stdout", "first"}, {base.Add(2 * time.Second).UnixNano(), "stdout", "same"}, {base.Add(2 * time.Second).UnixNano(), "stdout", "same"}, {base.Add(2 * time.Second).UnixNano(), "stderr", "same"}, {base.Add(3 * time.Second).UnixNano(), "stderr", "last"}}
			h, cfg := loggingExplorerTestBackend(t, func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				from, _ := strconv.ParseInt(q.Get("start"), 10, 64)
				to, _ := strconv.ParseInt(q.Get("end"), 10, 64)
				limit, _ := strconv.Atoi(q.Get("limit"))
				eligible := []entry{}
				for _, e := range entries {
					if e.ns >= from && e.ns < to {
						eligible = append(eligible, e)
					}
				}
				sort.SliceStable(eligible, func(i, j int) bool {
					if direction == "forward" {
						return eligible[i].ns < eligible[j].ns
					}
					return eligible[i].ns > eligible[j].ns
				})
				if len(eligible) > limit {
					eligible = eligible[:limit]
				}
				streams := map[string][][]string{}
				for _, e := range eligible {
					streams[e.stream] = append(streams[e.stream], []string{strconv.FormatInt(e.ns, 10), e.message})
				}
				result := []any{}
				for stream, values := range streams {
					result = append(result, map[string]any{"stream": map[string]string{"namespace": "apps", "cluster": "one", "stream": stream}, "values": values})
				}
				json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "streams", "result": result}})
			})
			ctx := context.WithValue(context.Background(), loggingAccessContextKey{}, &loggingAccessScope{Namespaces: []string{"apps"}})
			var cursor string
			all := []loggingLogLine{}
			for page := 0; page < 10; page++ {
				resp, err := h.executeLoggingContextPage(ctx, 20, 77, cfg, loggingQueryPlan{LogQL: `{cluster="one",namespace="apps"}`}, base, base.Add(4*time.Second), 2, direction, cursor)
				if err != nil {
					t.Fatal(err)
				}
				all = append(all, resp.Lines...)
				cursor = resp.NextCursor
				if cursor == "" {
					break
				}
			}
			if cursor != "" || len(all) != 5 {
				t.Fatalf("paging stalled or lost entries: cursor=%s lines=%+v", cursor, all)
			}
			duplicates := 0
			streams := map[string]bool{}
			for _, line := range all {
				if line.Message == "same" {
					duplicates++
					streams[line.Labels["stream"]] = true
				}
			}
			if duplicates != 3 || len(streams) != 2 {
				t.Fatalf("stream/duplicate loss: %+v", all)
			}
		})
	}
}
