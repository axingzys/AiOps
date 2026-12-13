package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func searchTestRequest() TraceSearchRequest {
	return TraceSearchRequest{Namespace: "apps", Start: time.Unix(1770000000, 0), End: time.Unix(1770000060, 0), Limit: 20}
}

func searchTestValues() url.Values {
	r := searchTestRequest()
	return url.Values{"namespace": {"apps"}, "start": {r.Start.Format(time.RFC3339Nano)}, "end": {r.End.Format(time.RFC3339Nano)}}
}

func TestTraceSearchRejectsUnboundedAndArbitraryInput(t *testing.T) {
	for name, mutate := range map[string]func(url.Values){
		"missing namespace":  func(v url.Values) { v.Del("namespace") },
		"wildcard":           func(v url.Values) { v.Set("namespace", "*") },
		"repeated namespace": func(v url.Values) { v.Add("namespace", "secret") },
		"raw query":          func(v url.Values) { v.Set("q", "{}") },
		"cursor":             func(v url.Values) { v.Set("cursor", "secret") },
		"long range": func(v url.Values) {
			v.Set("end", searchTestRequest().Start.Add(24*time.Hour+time.Nanosecond).Format(time.RFC3339Nano))
		},
		"reverse range":       func(v url.Values) { v.Set("end", v.Get("start")) },
		"large result limit":  func(v url.Values) { v.Set("limit", "21") },
		"zero limit":          func(v url.Values) { v.Set("limit", "0") },
		"negative duration":   func(v url.Values) { v.Set("minDurationMs", "-1") },
		"nan duration":        func(v url.Values) { v.Set("minDurationMs", "NaN") },
		"subnanosecond":       func(v url.Values) { v.Set("minDurationMs", "0.0000001") },
		"duration overflow":   func(v url.Values) { v.Set("minDurationMs", "999999999") },
		"reverse duration":    func(v url.Values) { v.Set("minDurationMs", "2"); v.Set("maxDurationMs", "1") },
		"control character":   func(v url.Values) { v.Set("serviceName", "orders\n{}") },
		"invalid error":       func(v url.Values) { v.Set("errorOnly", "yes") },
		"unscoped endpoint":   func(v url.Values) { v.Set("endpoint", "GET /orders") },
		"APM without service": func(v url.Values) { v.Set("serviceNamespace", "orders") },
	} {
		t.Run(name, func(t *testing.T) {
			values := searchTestValues()
			mutate(values)
			if _, err := ParseTraceSearchRequest(values, time.Now()); !errors.Is(err, ErrTraceSearchInvalid) {
				t.Fatalf("accepted invalid query: %v %v", values, err)
			}
		})
	}
	values := searchTestValues()
	values.Set("minDurationMs", "0.000001")
	values.Set("maxDurationMs", "1.123456")
	r, err := ParseTraceSearchRequest(values, time.Now())
	if err != nil || *r.MinDurationNs != 1 || *r.MaxDurationNs != 1123456 {
		t.Fatalf("precision lost: %+v %v", r, err)
	}
}

func TestTraceSearchAPMFindsHTTP404WithoutSpanErrorStatus(t *testing.T) {
	values := searchTestValues()
	values.Set("serviceName", "orders")
	values.Set("serviceNamespace", "operations")
	values.Set("endpoint", "GET /orders/{id}")
	values.Set("errorOnly", "true")
	request, err := ParseTraceSearchRequest(values, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	query, err := BuildTraceSearchQuery(request, TraceDataScope{Mode: "dedicated"})
	if err != nil || !strings.Contains(query.Get("q"), `span.http.route = "/orders/{id}"`) ||
		!strings.Contains(query.Get("q"), `span.http.response.status_code >= 400`) {
		t.Fatalf("query does not include HTTP failure and endpoint predicates: %v %v", query, err)
	}
	if strings.Contains(query.Get("q"), `span.http.request.method`) {
		t.Fatal("the query must still find traces using the legacy HTTP method attribute")
	}
	for _, variant := range []struct {
		name   string
		group  string
		kind   int
		method string
		code   string
		want   bool
	}{
		{"original 404", "operations", 2, "GET", "404", true},
		{"other group", "other", 2, "GET", "404", false},
		{"client span", "operations", 3, "GET", "404", false},
		{"other method", "operations", 2, "POST", "404", false},
		{"success", "operations", 2, "GET", "200", false},
	} {
		t.Run(variant.name, func(t *testing.T) {
			const spanID = "1111111111111111"
			resource := traceTestResource()
			resource["service.namespace"] = variant.group
			span := traceTestSpan(spanID, "")
			span["kind"] = variant.kind
			span["status"] = map[string]int{"code": 0}
			span["attributes"] = []map[string]any{
				{"key": "http.method", "value": map[string]string{"stringValue": variant.method}},
				{"key": "http.route", "value": map[string]string{"stringValue": "/orders/{id}"}},
				{"key": "http.response.status_code", "value": map[string]string{"intValue": variant.code}},
			}
			response := VerifyTraceSearchCandidates(context.Background(), []string{traceTestID}, false, request, traceTestAccess(), func(context.Context, string) ([]byte, error) {
				return traceTestPayload(resource, span), nil
			})
			if (len(response.Results) > 0) != variant.want {
				t.Fatalf("unexpected search results: %+v", response)
			}
			if variant.want && (response.Results[0].MatchingSpanID != spanID || response.Results[0].ErrorCount != 1) {
				t.Fatalf("404 lost its span or error count: %+v", response)
			}
		})
	}
}

func TestTraceSearchBuildsScopedEscapedSingleSpanQuery(t *testing.T) {
	r := searchTestRequest()
	r.ServiceName = `订单 " } || { true \\ service`
	r.ErrorOnly = true
	min, max := int64(1), int64(1123456)
	r.MinDurationNs = &min
	r.MaxDurationNs = &max
	scope := TraceDataScope{Mode: "shared", ClusterAttribute: "org.cluster-id", ClusterValue: `prod" || { true \\`}
	q, err := BuildTraceSearchQuery(r, scope)
	if err != nil {
		t.Fatal(err)
	}
	want := `{ resource.k8s.namespace.name = "apps" && resource."org.cluster-id" = ` + quoteTraceQL(scope.ClusterValue) + ` && resource.service.name = ` + quoteTraceQL(r.ServiceName) + ` && span:status = error && trace:duration >= 1ns && trace:duration <= 1123456ns }`
	if q.Get("q") != want || !AllowedTempoReadRequest("api/search", q) {
		t.Fatalf("unexpected query: %s", q.Get("q"))
	}
	for _, inject := range []string{"{}", `{ span.k8s.namespace.name = "apps" }`, `{ resource.k8s.namespace.name =~ ".*" }`, `{ resource.k8s.namespace.name = "apps" } || { true }`, `{ resource.k8s.namespace.name = "apps" } | count() > 0`, `{ resource.k8s.namespace.name = "apps" && resource."service.name" = "orders" }`} {
		q.Set("q", inject)
		if AllowedTempoReadRequest("api/search", q) {
			t.Fatalf("proxy accepted arbitrary query: %s", inject)
		}
	}
	q, _ = BuildTraceSearchQuery(searchTestRequest(), TraceDataScope{Mode: "dedicated"})
	for _, key := range []string{"q", "start", "end", "limit"} {
		cloned, _ := url.ParseQuery(q.Encode())
		cloned.Add(key, cloned.Get(key))
		if AllowedTempoReadRequest("api/search", cloned) {
			t.Fatalf("duplicate accepted: %s", key)
		}
	}
	q.Set("extra", "true")
	if AllowedTempoReadRequest("api/search", q) {
		t.Fatal("extra proxy parameter accepted")
	}
}

func TestTempoSearchMetadataIsDiscardedAndCandidatesBounded(t *testing.T) {
	for _, raw := range []string{`null`, `{"error":"unsupported"}`, `{"status":"PARTIAL","traces":[]}`, `{"traces":{}}`, `{"metrics":"invalid"}`, `{"traces":[]} {}`, `{"traces":[{"traceID":32}]}`} {
		if _, _, err := ParseTempoSearchCandidates([]byte(raw), 20); err == nil {
			t.Fatalf("invalid response accepted: %s", raw)
		}
	}
	for _, raw := range []string{`{}`, `{"traces":null}`, `{"traces":[]}`, `{"metrics":{}}`, `{"metrics":{"inspectedTraces":42}}`, `{"traces":null,"metrics":null}`} {
		ids, bounded, err := ParseTempoSearchCandidates([]byte(raw), 20)
		if err != nil || bounded || len(ids) != 0 {
			t.Fatalf("legitimate empty response rejected %s: %v %v %v", raw, ids, bounded, err)
		}
	}
	if _, _, err := ParseTempoSearchCandidates(make([]byte, TraceSearchMaxBytes+1), 20); !errors.Is(err, ErrTraceTooLarge) {
		t.Fatalf("size limit: %v", err)
	}
	raw := `{"traces":[{"traceID":"` + traceTestID + `","rootServiceName":"UPSTREAM_SECRET","rootTraceName":"UPSTREAM_SECRET","durationMs":99999999},{"traceID":"not-hex"},{"traceID":"` + traceTestID + `"}],"metrics":{"inspectedTraces":99999}}`
	ids, bounded, err := ParseTempoSearchCandidates([]byte(raw), 20)
	if err != nil || !bounded || len(ids) != 1 || ids[0] != traceTestID {
		t.Fatalf("candidates: %v %v %v", ids, bounded, err)
	}
	ids, bounded, err = ParseTempoSearchCandidates([]byte(raw), 1)
	if err != nil || !bounded || len(ids) != 1 {
		t.Fatalf("limit ignored: %v %v %v", ids, bounded, err)
	}
	ids, bounded, err = ParseTempoSearchCandidates([]byte(`{"traces":[{"traceID":"D6E9329D67B6146A"},{"traceID":"0000000000000000d6e9329d67b6146a"},{"traceID":"00000000"}]}`), 20)
	if err != nil || !bounded || len(ids) != 1 || ids[0] != "0000000000000000d6e9329d67b6146a" {
		t.Fatalf("legacy short IDs not canonicalized/deduplicated: %v %v %v", ids, bounded, err)
	}
}

func TestCompatibleTraceSearchPreservesScopeAndDurationSemantics(t *testing.T) {
	request := searchTestRequest()
	request.ServiceName = `orders " && span:status = error \\`
	request.ErrorOnly = true
	min, max := int64(20), int64(40)
	request.MinDurationNs, request.MaxDurationNs = &min, &max
	for _, scope := range []TraceDataScope{{Mode: "dedicated"}, {Mode: "shared", ClusterAttribute: "org.cluster-id", ClusterValue: `prod" || { true`}} {
		query, err := BuildCompatibleTraceSearchQuery(request, scope)
		if err != nil {
			t.Fatal(err)
		}
		want := `{ resource.k8s.namespace.name = "apps"`
		if scope.Mode == "shared" {
			want += ` && resource."org.cluster-id" = ` + quoteTraceQL(scope.ClusterValue)
		}
		want += ` && resource.service.name = ` + quoteTraceQL(request.ServiceName) + ` && status = error }`
		if query.Get("q") != want || !AllowedTempoReadRequest("api/search", query) {
			t.Fatalf("compatibility query lost scope or changed literal values: %s", query.Get("q"))
		}
		if scope.Mode == "shared" && (!allowedExternalTraceRead("api/search", query, scope) || allowedExternalTraceRead("api/search", query, TraceDataScope{Mode: "shared", ClusterAttribute: scope.ClusterAttribute, ClusterValue: "other"})) {
			t.Fatal("external source cluster guard changed during compatibility search")
		}
	}
	if request.MinDurationNs != &min || request.MaxDurationNs != &max || !request.ErrorOnly {
		t.Fatal("compatibility construction changed filters used for full-trace verification")
	}
	min = -1
	if _, err := BuildCompatibleTraceSearchQuery(request, TraceDataScope{Mode: "dedicated"}); !errors.Is(err, ErrTraceSearchInvalid) {
		t.Fatalf("compatibility bypassed duration validation: %v", err)
	}
}

func TestTraceSearchKeepsAuthorizedStoredTraceAfterSlowLookup(t *testing.T) {
	// Tempo may return an indexed candidate quickly while reading its full
	// object-store data takes longer than the previous four-second deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	request := searchTestRequest()
	response := VerifyTraceSearchCandidates(ctx, []string{traceTestID}, false, request, traceTestAccess(), func(ctx context.Context, _ string) ([]byte, error) {
		timer := time.NewTimer(4500 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			return traceTestPayload(traceTestResource(), traceTestSpan("1111111111111111", "")), nil
		}
	})
	if len(response.Results) != 1 || response.Results[0].TraceID != traceTestID || response.Truncated {
		t.Fatalf("authorized stored trace was discarded by an overly short lookup deadline: %+v", response)
	}
}

func TestTraceSearchRevalidatesEveryResourceAndAllFilters(t *testing.T) {
	r := searchTestRequest()
	r.ServiceName = "orders"
	r.ErrorOnly = true
	for name, mutate := range map[string]func(map[string]string, map[string]any, *TraceSearchRequest, *TraceAccess){
		"valid": func(_ map[string]string, _ map[string]any, _ *TraceSearchRequest, _ *TraceAccess) {},
		"other namespace": func(attrs map[string]string, _ map[string]any, _ *TraceSearchRequest, _ *TraceAccess) {
			attrs["k8s.namespace.name"] = "private"
		},
		"other cluster": func(attrs map[string]string, _ map[string]any, _ *TraceSearchRequest, _ *TraceAccess) {
			attrs["k8s.cluster.uid"] = "other"
		},
		"shared scope mismatch": func(attrs map[string]string, _ map[string]any, _ *TraceSearchRequest, a *TraceAccess) {
			a.DataScope = TraceDataScope{Mode: "shared", ClusterAttribute: "org.cluster-id", ClusterValue: "production"}
			attrs["org.cluster-id"] = "staging"
		},
		"wrong service": func(attrs map[string]string, _ map[string]any, _ *TraceSearchRequest, _ *TraceAccess) {
			attrs["service.name"] = "different"
		},
		"service alias only": func(attrs map[string]string, _ map[string]any, _ *TraceSearchRequest, _ *TraceAccess) {
			delete(attrs, "service.name")
			attrs["service_name"] = "orders"
		},
		"namespace alias only": func(attrs map[string]string, _ map[string]any, _ *TraceSearchRequest, _ *TraceAccess) {
			delete(attrs, "k8s.namespace.name")
			attrs["k8s_namespace_name"] = "apps"
		},
		"wrong status": func(_ map[string]string, span map[string]any, _ *TraceSearchRequest, _ *TraceAccess) {
			span["status"] = map[string]any{"code": 1}
		},
		"too short": func(_ map[string]string, _ map[string]any, r *TraceSearchRequest, _ *TraceAccess) {
			n := int64(31)
			r.MinDurationNs = &n
		},
		"too long": func(_ map[string]string, _ map[string]any, r *TraceSearchRequest, _ *TraceAccess) {
			n := int64(29)
			r.MaxDurationNs = &n
		},
		"outside window": func(_ map[string]string, _ map[string]any, r *TraceSearchRequest, _ *TraceAccess) {
			r.Start = r.Start.Add(time.Minute)
			r.End = r.End.Add(time.Minute)
		},
	} {
		t.Run(name, func(t *testing.T) {
			attrs := traceTestResource()
			span := traceTestSpan("1111111111111111", "")
			request := r
			access := traceTestAccess()
			access.Namespace = "apps"
			mutate(attrs, span, &request, &access)
			response := VerifyTraceSearchCandidates(context.Background(), []string{traceTestID}, false, request, access, func(context.Context, string) ([]byte, error) { return traceTestPayload(attrs, span), nil })
			if name == "valid" {
				if len(response.Results) != 1 || response.Results[0].DurationNs != "30" || response.Results[0].ErrorCount != 1 || response.Results[0].RootServiceName != "orders" {
					t.Fatalf("invalid summary: %+v", response)
				}
			} else if len(response.Results) != 0 {
				t.Fatalf("unsafe trace returned: %+v", response)
			}
		})
	}
}

func TestTraceSearchDoesNotCombinePredicatesAcrossSpansOrLeakUnauthorizedChildren(t *testing.T) {
	root := traceTestSpan("1111111111111111", "")
	root["status"] = map[string]any{"code": 1}
	child := traceTestSpan("2222222222222222", "1111111111111111")
	attrs := traceTestResource()
	other := traceTestResource()
	other["service.name"] = "database"
	for _, unauthorized := range []bool{false, true} {
		if unauthorized {
			other["k8s.namespace.name"] = "private"
		}
		var first, second map[string]any
		json.Unmarshal(traceTestPayload(attrs, root), &first)
		json.Unmarshal(traceTestPayload(other, child), &second)
		first["batches"] = append(first["batches"].([]any), second["batches"].([]any)...)
		raw, _ := json.Marshal(first)
		r := searchTestRequest()
		r.ServiceName = "orders"
		r.ErrorOnly = !unauthorized
		response := VerifyTraceSearchCandidates(context.Background(), []string{traceTestID}, false, r, traceTestAccess(), func(context.Context, string) ([]byte, error) { return raw, nil })
		if len(response.Results) != 0 {
			t.Fatalf("cross-span condition/authorization escaped: %+v", response)
		}
	}
}

func TestTraceSearchBoundsConcurrencyCountBytesAndCancellation(t *testing.T) {
	var active, maximum, calls atomic.Int32
	ids := make([]string, TraceSearchMaxResults+5)
	for i := range ids {
		ids[i] = fmt.Sprintf("%032x", i+1)
	}
	fetch := func(ctx context.Context, id string) ([]byte, error) {
		calls.Add(1)
		n := active.Add(1)
		defer active.Add(-1)
		for {
			old := maximum.Load()
			if old >= n || maximum.CompareAndSwap(old, n) {
				break
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Millisecond):
		}
		return nil, errors.New("UPSTREAM_SECRET")
	}
	response := VerifyTraceSearchCandidates(context.Background(), ids, false, searchTestRequest(), traceTestAccess(), fetch)
	if calls.Load() != 20 || maximum.Load() > TraceSearchConcurrency || maximum.Load() < 2 || !response.Truncated || len(response.Results) != 0 {
		t.Fatalf("limits: calls=%d concurrency=%d %+v", calls.Load(), maximum.Load(), response)
	}
	raw, _ := json.Marshal(response)
	if strings.Contains(string(raw), "UPSTREAM_SECRET") {
		t.Fatal("upstream error leaked")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	response = VerifyTraceSearchCandidates(ctx, ids, false, searchTestRequest(), traceTestAccess(), func(ctx context.Context, _ string) ([]byte, error) { <-ctx.Done(); return nil, ctx.Err() })
	if time.Since(start) > time.Second || !response.Truncated || len(response.Results) != 0 {
		t.Fatalf("cancellation failed: %+v", response)
	}
	response = VerifyTraceSearchCandidates(context.Background(), []string{traceTestID}, false, searchTestRequest(), traceTestAccess(), func(context.Context, string) ([]byte, error) {
		return make([]byte, TraceSearchCandidateMaxBytes+1), nil
	})
	if !response.Truncated || len(response.Results) != 0 {
		t.Fatal("oversized candidate accepted")
	}
}

func TestTraceSearchDrilldownCanReadStoredCandidates(t *testing.T) {
	request := searchTestRequest()
	group := "apps"
	request.ServiceName, request.ServiceGroup = "orders", &group
	request.Endpoint = "GET /orders"
	resource := traceTestResource()
	resource["service.name"], resource["service.namespace"] = request.ServiceName, group
	span := traceTestSpan("1111111111111111", "")
	span["kind"] = "SPAN_KIND_SERVER"
	span["attributes"] = []map[string]any{
		{"key": "http.method", "value": map[string]any{"stringValue": "GET"}},
		{"key": "http.route", "value": map[string]any{"stringValue": "/orders"}},
	}
	response := VerifyTraceSearchCandidates(context.Background(), []string{traceTestID}, false, request, traceTestAccess(), func(ctx context.Context, _ string) ([]byte, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) < 18*time.Second {
			return nil, context.DeadlineExceeded
		}
		return traceTestPayload(resource, span), nil
	})
	if len(response.Results) != 1 || response.Results[0].MatchingSpanID != "1111111111111111" {
		t.Fatalf("scoped stored candidate did not reach validation: %+v", response)
	}
}

func TestTraceSearchSortsNanosecondTimesNumerically(t *testing.T) {
	ids := []string{traceTestID, "963ac2e631d154f8928f12fafca6076f"}
	response := VerifyTraceSearchCandidates(context.Background(), ids, false, searchTestRequest(), traceTestAccess(), func(_ context.Context, id string) ([]byte, error) {
		span := traceTestSpan("1111111111111111", "")
		span["traceId"] = id
		if id == traceTestID {
			span["startTimeUnixNano"] = "1770000000000000000"
		}
		return traceTestPayload(traceTestResource(), span), nil
	})
	if len(response.Results) != 2 || response.Results[0].TraceID != ids[1] {
		t.Fatalf("incorrect same-second order: %+v", response.Results)
	}
}

func TestTraceSearchDetailsPreserveAuthorizedCrossServiceParentRelations(t *testing.T) {
	root := traceTestSpan("1111111111111111", "")
	child := traceTestSpan("2222222222222222", "1111111111111111")
	attrs := traceTestResource()
	other := traceTestResource()
	other["service.name"] = "database"
	other["k8s.namespace.name"] = "data"
	var first, second map[string]any
	json.Unmarshal(traceTestPayload(attrs, root), &first)
	json.Unmarshal(traceTestPayload(other, child), &second)
	first["batches"] = append(first["batches"].([]any), second["batches"].([]any)...)
	raw, _ := json.Marshal(first)
	access := traceTestAccess()
	access.Namespace = "apps"
	access.Namespaces = append(access.Namespaces, "data")
	trace, err := NormalizeTempoTrace(raw, traceTestID, access)
	if err != nil || len(trace.Spans) != 2 || trace.ServiceCount != 2 || trace.Spans[1].ParentSpanID != trace.Spans[0].SpanID || trace.Spans[1].LogsContext.Namespace != "data" {
		t.Fatalf("cross-service hierarchy lost: %+v %v", trace, err)
	}
	response := VerifyTraceSearchCandidates(context.Background(), []string{traceTestID}, false, searchTestRequest(), access, func(context.Context, string) ([]byte, error) { return raw, nil })
	if len(response.Results) != 1 || response.Results[0].ServiceCount != 2 || response.Results[0].SpanCount != 2 {
		t.Fatalf("authorized cross-namespace trace omitted: %+v", response)
	}
}

func TestTraceSearchPrefersBackendErrorSpanOverBrowserRoot(t *testing.T) {
	browserRes := traceTestResource()
	browserRes["service.name"] = "ids-seat-web"
	browserRes["ids.telemetry.role"] = "browser"
	browserSpan := traceTestSpan("1111111111111111", "")

	backendRes := traceTestResource()
	backendRes["service.name"] = "ids-bff-client"
	backendSpan := traceTestSpan("2222222222222222", "1111111111111111")

	var first, second map[string]any
	json.Unmarshal(traceTestPayload(browserRes, browserSpan), &first)
	json.Unmarshal(traceTestPayload(backendRes, backendSpan), &second)
	first["batches"] = append(first["batches"].([]any), second["batches"].([]any)...)
	raw, _ := json.Marshal(first)

	req := searchTestRequest()
	req.ErrorOnly = true
	resp := VerifyTraceSearchCandidates(context.Background(), []string{traceTestID}, false, req, traceTestAccess(), func(context.Context, string) ([]byte, error) {
		return raw, nil
	})
	if len(resp.Results) != 1 || resp.Results[0].MatchingSpanID != "2222222222222222" {
		t.Fatalf("expected backend error span 2222222222222222, got %+v", resp.Results)
	}
}
