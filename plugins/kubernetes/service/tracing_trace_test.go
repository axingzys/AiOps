package service

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

const traceTestID = "863ac2e631d154f8928f12fafca6076f"

func traceTestAttributes(values map[string]string) []any {
	result := []any{}
	for key, value := range values {
		result = append(result, map[string]any{"key": key, "value": map[string]any{"stringValue": value}})
	}
	return result
}
func traceTestSpan(id, parent string) map[string]any {
	return map[string]any{"traceId": traceTestID, "spanId": id, "parentSpanId": parent, "name": "GET /api/orders", "kind": 2, "startTimeUnixNano": "1770000000000000001", "endTimeUnixNano": "1770000000000000031", "status": map[string]any{"code": 2}, "attributes": []any{map[string]any{"key": "db.statement", "value": map[string]any{"stringValue": "SELECT orders"}}}}
}
func traceTestPayload(attrs map[string]string, spans ...map[string]any) []byte {
	raw, _ := json.Marshal(map[string]any{"batches": []any{map[string]any{"resource": map[string]any{"attributes": traceTestAttributes(attrs)}, "scopeSpans": []any{map[string]any{"spans": spans}}}}})
	return raw
}
func traceTestAccess() TraceAccess {
	return TraceAccess{Namespaces: []string{"apps"}, ClusterUID: "cluster-a", DataScope: TraceDataScope{Mode: "dedicated"}}
}
func traceTestResource() map[string]string {
	return map[string]string{"k8s.namespace.name": "apps", "service.name": "orders", "k8s.pod.name": "orders-1", "k8s.container.name": "app", "k8s.cluster.uid": "cluster-a"}
}

func TestTempoTraceNormalizationPreservesNanosecondsAndLegacyIDs(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			root := traceTestSpan("1111111111111111", "")
			child := traceTestSpan("2222222222222222", "1111111111111111")
			child["startTimeUnixNano"] = json.Number("1770000000000000007")
			child["endTimeUnixNano"] = "1770000000000000021"
			child["events"] = []any{map[string]any{"name": "exception", "timeUnixNano": "1770000000000000009", "attributes": traceTestAttributes(map[string]string{"exception.message": "failed"})}}
			if legacy {
				for _, span := range []map[string]any{root, child} {
					for _, key := range []string{"traceId", "spanId", "parentSpanId"} {
						data, _ := hex.DecodeString(span[key].(string))
						span[key] = base64.StdEncoding.EncodeToString(data)
					}
				}
			}
			raw := traceTestPayload(traceTestResource(), child, root)
			if legacy {
				raw = []byte(strings.ReplaceAll(strings.ReplaceAll(string(raw), `"batches"`, `"resourceSpans"`), `"scopeSpans"`, `"instrumentationLibrarySpans"`))
			}
			trace, err := NormalizeTempoTrace(raw, traceTestID, traceTestAccess())
			if err != nil {
				t.Fatal(err)
			}
			if trace.DurationNs != "30" || trace.SpanCount != 2 || trace.ServiceCount != 1 || trace.Spans[1].OffsetNs != "6" || trace.Spans[1].DurationNs != "14" || len(trace.RootSpanIDs) != 1 || trace.RootSpanIDs[0] != "1111111111111111" {
				t.Fatalf("lost precision or hierarchy: %+v", trace)
			}
			if trace.Spans[1].Status != "error" || trace.Spans[1].Kind != "server" || trace.Spans[1].LogsContext.Namespace != "apps" || trace.Spans[1].LogsContext.SpanID != "2222222222222222" || len(trace.Spans[1].Events) != 1 {
				t.Fatalf("lost details: %+v", trace.Spans[1])
			}
		})
	}
}

func TestTempoTraceRejectsUnverifiableOrUnauthorizedScope(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(map[string]string, *TraceAccess)
	}{
		{"missing namespace", func(attrs map[string]string, a *TraceAccess) { delete(attrs, "k8s.namespace.name") }},
		{"other namespace", func(attrs map[string]string, a *TraceAccess) { attrs["k8s.namespace.name"] = "payments" }},
		{"selected namespace", func(attrs map[string]string, a *TraceAccess) { a.AllNamespaces = true; a.Namespace = "payments" }},
		{"other cluster", func(attrs map[string]string, a *TraceAccess) { attrs["k8s.cluster.uid"] = "cluster-b" }},
		{"shared missing label", func(attrs map[string]string, a *TraceAccess) {
			a.DataScope = TraceDataScope{Mode: "shared", ClusterAttribute: "cluster", ClusterValue: "production"}
		}},
		{"shared wrong label", func(attrs map[string]string, a *TraceAccess) {
			a.DataScope = TraceDataScope{Mode: "shared", ClusterAttribute: "cluster", ClusterValue: "production"}
			attrs["cluster"] = "other"
		}},
		{"conflicting alias", func(attrs map[string]string, a *TraceAccess) { attrs["k8s_namespace_name"] = "payments" }},
		{"admin missing namespace", func(attrs map[string]string, a *TraceAccess) {
			a.AllNamespaces = true
			delete(attrs, "k8s.namespace.name")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attrs, access := traceTestResource(), traceTestAccess()
			tc.mutate(attrs, &access)
			_, err := NormalizeTempoTrace(traceTestPayload(attrs, traceTestSpan("1111111111111111", "")), traceTestID, access)
			if !errors.Is(err, ErrTraceScopeDenied) {
				t.Fatalf("err=%v", err)
			}
		})
	}
	attrs := traceTestResource()
	attrs["k8s_namespace_name"] = attrs["k8s.namespace.name"]
	delete(attrs, "k8s.namespace.name")
	if _, err := NormalizeTempoTrace(traceTestPayload(attrs, traceTestSpan("1111111111111111", "")), traceTestID, traceTestAccess()); err != nil {
		t.Fatalf("legacy namespace alias failed: %v", err)
	}
	span := traceTestSpan("1111111111111111", "")
	span["attributes"] = traceTestAttributes(map[string]string{"k8s.namespace.name": "payments"})
	if _, err := NormalizeTempoTrace(traceTestPayload(traceTestResource(), span), traceTestID, traceTestAccess()); !errors.Is(err, ErrTraceScopeDenied) {
		t.Fatal("span namespace override was accepted")
	}
}

func TestTempoTraceRejectsMalformedTruncatedAndCyclicData(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"other trace", func(span map[string]any) { span["traceId"] = "963ac2e631d154f8928f12fafca6076f" }},
		{"invalid span", func(span map[string]any) { span["spanId"] = "bad" }},
		{"reversed time", func(span map[string]any) { span["endTimeUnixNano"] = "1770000000000000000" }},
		{"float timestamp", func(span map[string]any) { span["startTimeUnixNano"] = json.Number("1.77e18") }},
		{"timestamp overflow", func(span map[string]any) { span["startTimeUnixNano"] = "9223372036854775808" }},
		{"self parent", func(span map[string]any) { span["parentSpanId"] = "1111111111111111" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			span := traceTestSpan("1111111111111111", "")
			tc.mutate(span)
			_, err := NormalizeTempoTrace(traceTestPayload(traceTestResource(), span), traceTestID, traceTestAccess())
			if !errors.Is(err, ErrTraceInvalidResponse) {
				t.Fatalf("err=%v", err)
			}
		})
	}
	for _, raw := range []string{`{}`, `{"batches":[`, `{"batches":[]} {}`, `{"status":"PARTIAL","trace":{"batches":[]}}`, `{"trace":{"trace":{"batches":[]}}}`} {
		if _, err := NormalizeTempoTrace([]byte(raw), traceTestID, traceTestAccess()); !errors.Is(err, ErrTraceInvalidResponse) {
			t.Fatalf("accepted malformed response %s: %v", raw, err)
		}
	}
	root, child := traceTestSpan("1111111111111111", "2222222222222222"), traceTestSpan("2222222222222222", "1111111111111111")
	if _, err := NormalizeTempoTrace(traceTestPayload(traceTestResource(), root, child), traceTestID, traceTestAccess()); !errors.Is(err, ErrTraceInvalidResponse) {
		t.Fatalf("accepted parent cycle: %v", err)
	}
	root["parentSpanId"] = ""
	if _, err := NormalizeTempoTrace(traceTestPayload(traceTestResource(), root, root), traceTestID, traceTestAccess()); !errors.Is(err, ErrTraceInvalidResponse) {
		t.Fatalf("accepted duplicate span: %v", err)
	}
}

func TestTempoTraceEmptyLimitsAndMissingParent(t *testing.T) {
	if _, err := NormalizeTempoTrace([]byte(`{"batches":[]}`), traceTestID, traceTestAccess()); !errors.Is(err, ErrTraceNotFound) {
		t.Fatalf("empty=%v", err)
	}
	if _, err := NormalizeTempoTrace(make([]byte, TraceMaxBytes+1), traceTestID, traceTestAccess()); !errors.Is(err, ErrTraceTooLarge) {
		t.Fatalf("byte limit=%v", err)
	}
	spans := make([]map[string]any, TraceMaxSpans+1)
	for i := range spans {
		spans[i] = traceTestSpan(fmt.Sprintf("%016x", i+1), "")
	}
	if _, err := NormalizeTempoTrace(traceTestPayload(traceTestResource(), spans...), traceTestID, traceTestAccess()); !errors.Is(err, ErrTraceTooLarge) {
		t.Fatalf("span limit=%v", err)
	}
	trace, err := NormalizeTempoTrace(traceTestPayload(traceTestResource(), traceTestSpan("1111111111111111", "2222222222222222")), traceTestID, traceTestAccess())
	if err != nil || len(trace.Warnings) != 1 || len(trace.RootSpanIDs) != 1 {
		t.Fatalf("missing parent not explicitly handled: %+v %v", trace, err)
	}
}

func TestTempoTraceMixedNamespaceIsRejectedAtomically(t *testing.T) {
	var first, second map[string]json.RawMessage
	json.Unmarshal(traceTestPayload(traceTestResource(), traceTestSpan("1111111111111111", "")), &first)
	attrs := traceTestResource()
	attrs["k8s.namespace.name"] = "payments"
	json.Unmarshal(traceTestPayload(attrs, traceTestSpan("2222222222222222", "1111111111111111")), &second)
	var batches1, batches2 []any
	json.Unmarshal(first["batches"], &batches1)
	json.Unmarshal(second["batches"], &batches2)
	raw, _ := json.Marshal(map[string]any{"batches": append(batches1, batches2...)})
	if _, err := NormalizeTempoTrace(raw, traceTestID, traceTestAccess()); !errors.Is(err, ErrTraceScopeDenied) {
		t.Fatalf("cross-namespace trace accepted: %v", err)
	}
	access := traceTestAccess()
	access.Namespaces = []string{"apps", "payments"}
	access.Namespace = "apps"
	if trace, err := NormalizeTempoTrace(raw, traceTestID, access); err != nil || trace.SpanCount != 2 {
		t.Fatalf("authorized cross-namespace trace rejected: %+v %v", trace, err)
	}
}
