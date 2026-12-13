package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLoggingLevelsLiveLoki(t *testing.T) {
	endpoint := os.Getenv("OPSHUB_TEST_LOKI_URL")
	if endpoint == "" {
		t.Skip("OPSHUB_TEST_LOKI_URL is not set")
	}
	if !strings.HasPrefix(endpoint, "http://127.0.0.1:") {
		t.Fatal("live fixture requires a loopback disposable Loki")
	}
	buildInfo, err := http.Get(endpoint + "/loki/api/v1/status/buildinfo")
	if err != nil {
		t.Fatal(err)
	}
	var version struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(buildInfo.Body).Decode(&version); err != nil {
		buildInfo.Body.Close()
		t.Fatal(err)
	}
	buildInfo.Body.Close()
	start := time.Now().UTC().Truncate(time.Millisecond).Add(-5 * time.Second)
	end := start.Add(100 * time.Millisecond)
	namespace := "opshub-level-test-" + strconv.FormatInt(start.UnixNano(), 10)
	values := [][]string{}
	wantCounts := map[string]int{}
	for i, tc := range loggingLevelRegressionCases() {
		values = append(values, []string{strconv.FormatInt(start.Add(time.Duration(i)*time.Millisecond).UnixNano(), 10), tc.message})
		wantCounts[tc.level]++
	}
	// A coincident stream label must not override the extracted header level.
	labels := map[string]string{"namespace": namespace, "cluster": "one", "pod": "api", "mode": "parsed", "__opshub_level": "warn"}
	payload, _ := json.Marshal(map[string]any{"streams": []any{
		map[string]any{"stream": labels, "values": values},
		map[string]any{"stream": map[string]string{"namespace": namespace, "cluster": "one", "pod": "indexed", "mode": "indexed", "severity_text": "WARNING"},
			"values": [][]string{{strconv.FormatInt(start.UnixNano(), 10), "INFO indexed label takes precedence"}}},
	}})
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
		upstream, err := http.Get(endpoint + "/" + strings.SplitN(r.URL.Path, "/proxy/", 2)[1] + "?" + r.URL.RawQuery)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer upstream.Body.Close()
		data, _ := io.ReadAll(upstream.Body)
		if upstream.StatusCode != http.StatusOK {
			t.Logf("Live Loki HTTP %d: %s", upstream.StatusCode, data)
		}
		w.WriteHeader(upstream.StatusCode)
		w.Write(data)
	})
	ctx := context.WithValue(context.Background(), loggingAccessContextKey{}, &loggingAccessScope{Namespaces: []string{namespace}})
	baselineQuery, _, err := buildLoggingLogQL(map[string]string{"namespace": namespace, "cluster": "one", "mode": "parsed"}, cfg, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := h.executeLoggingRangeQuery(ctx, 20, 77, cfg, baselineQuery, start, end, 100, "forward", false, nil)
	if err != nil || len(baseline.Lines) != len(values) {
		t.Fatalf("missing baseline logs: %+v, %v", baseline, err)
	}
	baselineLabels := map[string]map[string]string{}
	for _, line := range baseline.Lines {
		baselineLabels[line.UnixNano] = line.Labels
	}
	for _, level := range []string{"info", "warn", "error", "debug"} {
		t.Run(level, func(t *testing.T) {
			query, warnings, err := buildLoggingLogQL(map[string]string{"namespace": namespace, "cluster": "one", "mode": "parsed"}, cfg, level, "", "")
			if err != nil {
				t.Fatal(err)
			}
			result, err := h.executeLoggingRangeQuery(ctx, 20, 77, cfg, query, start, end, 100, "forward", false, warnings)
			if err != nil {
				t.Fatalf("%s query failed: %v", level, err)
			}
			if len(result.Lines) != wantCounts[level] {
				t.Fatalf("%s returned %d lines, want %d: %+v", level, len(result.Lines), wantCounts[level], result.Lines)
			}
			for _, line := range result.Lines {
				if line.Level != level || !reflect.DeepEqual(line.Labels, baselineLabels[line.UnixNano]) {
					t.Fatalf("inconsistent level or polluted labels: %+v", line)
				}
			}
			t.Run("histogram", func(t *testing.T) {
				histogram, err := h.executeLoggingHistogram(ctx, 20, 77, cfg, loggingQueryPlan{LogQL: query}, start, end)
				if err != nil || histogram.TotalLines != int64(wantCounts[level]) {
					t.Fatalf("histogram disagrees with %s results: %+v, err=%v", level, histogram, err)
				}
			})
			plan := loggingQueryPlan{LogQL: query, Warnings: warnings}
			seen, cursor := 0, ""
			for {
				page, err := h.executeLoggingContextPage(ctx, 20, 77, cfg, plan, start, end, 2, "forward", cursor)
				if err != nil {
					t.Fatal(err)
				}
				seen += len(page.Lines)
				if seen > wantCounts[level] {
					t.Fatal("pagination repeated filtered lines")
				}
				if page.NextCursor == "" {
					break
				}
				cursor = page.NextCursor
			}
			if seen != wantCounts[level] {
				t.Fatalf("pagination got %d %s lines, want %d", seen, level, wantCounts[level])
			}
		})
	}
	for _, tc := range []struct {
		name string
		req  loggingContextQueryRequest
		want func(string) bool
	}{
		{"keyword and level", loggingContextQueryRequest{Keywords: []string{"longestWaitingSeconds"}}, func(line string) bool {
			return strings.Contains(line, "longestWaitingSeconds")
		}},
		{"any keyword and level", loggingContextQueryRequest{Keywords: []string{"warningThreshold", "errorCount"}, KeywordMatch: "any"}, func(line string) bool {
			return strings.Contains(line, "warningThreshold") || strings.Contains(line, "errorCount")
		}},
		{"exclude and level", loggingContextQueryRequest{Keywords: []string{"longestWaitingSeconds"}, KeywordMode: "exclude"}, func(line string) bool {
			return !strings.Contains(line, "longestWaitingSeconds")
		}},
		{"ignore case and level", loggingContextQueryRequest{Keywords: []string{"LONGESTWAITINGSECONDS", "WARNINGTHRESHOLD"}, IgnoreCase: true}, func(line string) bool {
			line = strings.ToLower(line)
			return strings.Contains(line, "longestwaitingseconds") && strings.Contains(line, "warningthreshold")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.req.Level = "info"
			query, warnings, err := buildLoggingRequestLogQL(map[string]string{"namespace": namespace, "cluster": "one", "mode": "parsed"}, cfg, tc.req)
			if err != nil {
				t.Fatal(err)
			}
			result, err := h.executeLoggingRangeQuery(ctx, 20, 77, cfg, query, start, end, 100, "forward", false, warnings)
			if err != nil {
				t.Fatal(err)
			}
			want := []string{}
			for _, line := range loggingLevelRegressionCases() {
				if line.level == "info" && tc.want(line.message) {
					want = append(want, line.message)
				}
			}
			got := []string{}
			for _, line := range result.Lines {
				got = append(got, line.Message)
				if line.Level != "info" || !reflect.DeepEqual(line.Labels, baselineLabels[line.UnixNano]) {
					t.Fatalf("keyword filtering changed level or stream identity: %+v", line)
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("combined keyword/level query returned %v, want %v", got, want)
			}
		})
	}
	// Indexed level labels remain authoritative even when the message says INFO.
	cfg.LabelCompatibility = map[string]bool{"level": true}
	cfg.LabelMapping = map[string]string{"level": "severity_text"}
	query, _, err := buildLoggingLogQL(map[string]string{"namespace": namespace, "cluster": "one", "mode": "indexed"}, cfg, "warn", "", "")
	if err != nil {
		t.Fatal(err)
	}
	indexed, err := h.executeLoggingRangeQuery(ctx, 20, 77, cfg, query, start, end, 100, "forward", false, nil)
	if err != nil || len(indexed.Lines) != 1 || indexed.Lines[0].Level != "warn" || indexed.Lines[0].Labels["severity_text"] != "WARNING" {
		t.Fatalf("indexed level alias lost: %+v, %v", indexed, err)
	}
	if !t.Failed() {
		fmt.Printf("Verified live Loki %s level selection, display, stream identity and pagination for %d regression logs.\n", version.Version, len(values))
	}
}
