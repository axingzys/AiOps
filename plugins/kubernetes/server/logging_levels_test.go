package server

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

func loggingLevelRegressionCases() []struct{ name, message, level string } {
	return []struct{ name, message, level string }{
		{"screenshot INFO with business warnings", `2026-10-13 11:47:29.702|20261013114730339764836748186933||INFO|http-nio-80-exec-177|logResponse:211|{"data":{"longestWaitingSeconds":0,"warningThreshold":5,"warning":false}}`, "info"},
		{"header overrides error body", `2026-10-13 11:47:29.702|trace-id||INFO|response={"errorCount":0,"exception":null,"level":"error"}`, "info"},
		{"timestamp header", `2026-10-13T11:47:29.702Z INFO [http-nio] errorCount=0 warning=false`, "info"},
		{"bracket header", `2026-10-13 11:47:29 [WARN] request returned info`, "warn"},
		{"thread before bracket header", `2026-10-13 11:47:29 [worker-1] [ERROR] warning=false`, "error"},
		{"plain header", `INFO handled error response`, "info"},
		{"json level", `{"level":"INFO","message":"error warning panic"}`, "info"},
		{"json message before level", `{"message":"[ERROR] level=warn","level":"INFO","warning":false}`, "info"},
		{"json severity alias", `{"severity_text":"WARNING","message":"info"}`, "warn"},
		{"logfmt level", `time=2026-10-13T11:47:29Z level=info warning=false errorCount=0`, "info"},
		{"logfmt quoted message before level", `msg="[ERROR] level=warn" level="INFO" warning=false`, "info"},
		{"first explicit field wins", `level=info severity=error msg=done`, "info"},
		{"trace alias", `TRACE warningThreshold=5`, "debug"},
		{"critical alias", `[CRITICAL] completed`, "error"},
		{"exception alias", `{"level":"exception","message":"failure"}`, "error"},
		{"business fields without a level", `{"warning":false,"warningThreshold":5,"errorCount":0,"info":"details"}`, ""},
		{"json message is not a level", `{"message":"[ERROR] level=warn warning info"}`, ""},
		{"logfmt message is not a level", `msg="[ERROR] level=warn" warning=false`, ""},
		{"ordinary text is not a level", `request returned error and warning information`, ""},
		{"level substring is not a level", `{"level":"warningThreshold"}`, ""},
	}
}

func TestLoggingLevelDetectionAndFilteringAgree(t *testing.T) {
	for _, tc := range loggingLevelRegressionCases() {
		t.Run(tc.name, func(t *testing.T) {
			if got := detectLevelFromLine(tc.message); got != tc.level {
				t.Fatalf("detected %q, want %q", got, tc.level)
			}
			for _, level := range []string{"info", "warn", "error", "debug"} {
				query, _, err := buildLoggingLogQL(map[string]string{"namespace": "apps"}, defaultLoggingConfig(), level, "", "")
				if err != nil {
					t.Fatal(err)
				}
				// Read the actual generated LogQL expressions, including string escaping.
				matches := regexp.MustCompile(`\| regexp ("(?:\\.|[^"\\])*") \| (__opshub_level_*)=~("(?:\\.|[^"\\])*")`).FindStringSubmatch(query)
				if len(matches) != 4 {
					t.Fatalf("missing level extraction: %s", query)
				}
				var extraction, predicate string
				if err := json.Unmarshal([]byte(matches[1]), &extraction); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(matches[3]), &predicate); err != nil {
					t.Fatal(err)
				}
				captured := regexp.MustCompile(extraction).FindStringSubmatch(tc.message)
				matched := len(captured) > 1 && regexp.MustCompile(predicate).MatchString(captured[1])
				if matched != (tc.level == level) {
					t.Fatalf("%s filter matched=%v for %q; level=%q", level, matched, tc.message, tc.level)
				}
			}
		})
	}
}

func TestLoggingLevelFilterPreservesScopedLabels(t *testing.T) {
	cfg := defaultLoggingConfig()
	cfg.DataScope.ClusterLabel = "__opshub_level"
	cfg.LabelMapping = map[string]string{"pod": "__opshub_level_"}
	filters := []loggingFieldFilter{{Source: "label", Field: "__opshub_level__", Operator: "eq", Value: "keep"}}
	query, _, err := buildLoggingLogQL(map[string]string{"namespace": "apps", "__opshub_level___": "cluster"}, cfg, "info", "", "", filters...)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(query, `| label_format __opshub_level_____original=__opshub_level____,__opshub_level_____extracted_original=__opshub_level_____extracted | regexp`) || !strings.Contains(query, `| label_format __opshub_level____="",__opshub_level_____extracted=""`) {
		t.Fatalf("extraction must not overwrite scoped or filtered labels: %s", query)
	}
	for _, alias := range []string{"__opshub_level", "__opshub_level_", "__opshub_level__", "__opshub_level___"} {
		if strings.Contains(query, "| label_format "+alias+`=""`) {
			t.Fatalf("dropped protected label %s: %s", alias, query)
		}
	}
	cfg.DataScope.ClusterLabel = "__opshub_level_extracted"
	query, _, err = buildLoggingLogQL(map[string]string{"namespace": "apps"}, cfg, "info", "", "")
	if err != nil || strings.Contains(query, `| label_format __opshub_level=""`) {
		t.Fatalf("dropped protected extracted label: %s, %v", query, err)
	}
	cfg.DataScope.ClusterLabel = "__opshub_level_original"
	query, _, err = buildLoggingLogQL(map[string]string{"namespace": "apps"}, cfg, "info", "", "")
	if err != nil || strings.Contains(query, `| label_format __opshub_level_original=__opshub_level,`) {
		t.Fatalf("overwrote protected original label: %s, %v", query, err)
	}
}

func TestLoggingLevelStreamLabelsTakePrecedence(t *testing.T) {
	for _, level := range []string{"INFO", "warning", "critical", "trace"} {
		var response lokiQueryRangeAPIResponse
		body := `{"status":"success","data":{"result":[{"stream":{"namespace":"apps","level":"` + level + `"},"values":[["1","ERROR warning=false"]]}]}}`
		if err := json.Unmarshal([]byte(body), &response); err != nil {
			t.Fatal(err)
		}
		lines := flattenLokiLogLines(response)
		if len(lines) != 1 || lines[0].Level != normalizeLoggingLevel(level) || lines[0].Labels["level"] != level {
			t.Fatalf("stream level lost: %+v", lines)
		}
	}
}
