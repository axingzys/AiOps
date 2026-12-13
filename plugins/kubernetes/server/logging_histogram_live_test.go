package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Run the same boundary contract against disposable Loki 2.6.1 and 3.x.
// No version is skipped; the HTTP transport exercises compatibility detection.
func TestLoggingHistogramLiveLoki(t *testing.T) {
	endpoint := os.Getenv("OPSHUB_TEST_LOKI_URL")
	if endpoint == "" {
		t.Skip("OPSHUB_TEST_LOKI_URL is not set")
	}
	if !strings.HasPrefix(endpoint, "http://127.0.0.1:") {
		t.Fatal("live fixture requires a loopback disposable Loki")
	}
	for _, tc := range []struct {
		name     string
		duration time.Duration
		shift    time.Duration
	}{
		{"remainder", 61 * time.Millisecond, 0},
		{"submillisecond", 61 * time.Millisecond, 500 * time.Microsecond},
		{"nanosecond", 61 * time.Millisecond, time.Nanosecond},
		{"single bucket", time.Millisecond, 999999 * time.Nanosecond},
		{"five minutes", 5 * time.Minute, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now().UTC().Truncate(time.Millisecond).Add(-tc.duration - 5*time.Second).Add(tc.shift)
			end := start.Add(tc.duration)
			namespace := "histogram-" + strconv.FormatInt(start.UnixNano(), 10)
			interval := time.Duration((tc.duration.Milliseconds()+59)/60) * time.Millisecond
			streams := [][][2]string{nil, nil}
			add := func(stream int, at time.Time, message string) {
				streams[stream] = append(streams[stream], [2]string{strconv.FormatInt(at.UnixNano(), 10), message})
			}
			// Prefix samples must be subtracted; the requested end must be excluded.
			for _, at := range []time.Time{start.Add(-time.Millisecond), start.Add(-500 * time.Microsecond), start.Add(-time.Nanosecond), end, end.Add(time.Nanosecond)} {
				add(0, at, "error outside")
			}
			want := []int64{}
			for from, i := start, 0; from.Before(end); from, i = from.Add(interval), i+1 {
				to := from.Add(interval)
				if to.After(end) {
					to = end
				}
				// Include empty buckets as well as multiple streams and exact edges.
				if i%3 == 1 {
					want = append(want, 0)
					continue
				}
				add(0, from, "error start")
				add(0, to.Add(-time.Nanosecond), "info last nanosecond")
				add(1, from.Add(time.Nanosecond), "error second stream")
				want = append(want, 3)
			}
			payloadStreams := []any{}
			for i, values := range streams {
				sort.Slice(values, func(i, j int) bool { return values[i][0] < values[j][0] })
				payloadStreams = append(payloadStreams, map[string]any{
					"stream": map[string]string{"namespace": namespace, "cluster": "one", "pod": fmt.Sprint("pod-", i)}, "values": values,
				})
			}
			payload, _ := json.Marshal(map[string]any{"streams": payloadStreams})
			response, err := http.Post(endpoint+"/loki/api/v1/push", "application/json", bytes.NewReader(payload))
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(response.Body)
			response.Body.Close()
			if response.StatusCode != http.StatusNoContent {
				t.Fatalf("push: %d %s", response.StatusCode, body)
			}
			h, cfg := loggingExplorerTestBackend(t, func(w http.ResponseWriter, r *http.Request) {
				path := strings.SplitN(r.URL.Path, "/proxy/", 2)[1]
				request, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoint+"/"+path+"?"+r.URL.RawQuery, nil)
				upstream, err := http.DefaultClient.Do(request)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadGateway)
					return
				}
				defer upstream.Body.Close()
				w.Header().Set("Content-Type", upstream.Header.Get("Content-Type"))
				w.WriteHeader(upstream.StatusCode)
				io.Copy(w, upstream.Body)
			})
			ctx := context.WithValue(context.Background(), loggingAccessContextKey{}, &loggingAccessScope{Namespaces: []string{namespace}})
			for _, filter := range []string{"", ` |= "error"`, ` |= "missing"`} {
				query := fmt.Sprintf(`{namespace=%q,cluster="one"}`, namespace) + filter
				result, err := h.executeLoggingHistogram(ctx, 20, 77, cfg, loggingQueryPlan{LogQL: query}, start, end)
				if err != nil {
					t.Fatalf("filter %q: %v", filter, err)
				}
				if len(result.Buckets) != len(want) {
					t.Fatalf("got %d buckets, want %d", len(result.Buckets), len(want))
				}
				var total int64
				for i, count := range want {
					if filter == ` |= "error"` && count > 0 {
						count = 2
					} else if filter == ` |= "missing"` {
						count = 0
					}
					if result.Buckets[i].Count != count {
						t.Errorf("filter %q bucket %d: got %d, want %d", filter, i, result.Buckets[i].Count, count)
					}
					total += count
				}
				if result.TotalLines != total || result.Buckets[0].Start != start.Format(time.RFC3339Nano) || result.Buckets[len(want)-1].End != end.Format(time.RFC3339Nano) {
					t.Fatalf("incorrect totals or bounds: %+v, want total %d", result, total)
				}
			}
		})
	}
}
