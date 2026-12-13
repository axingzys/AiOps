package service

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTempoProxyUsesSeparateExactAllowlistAndBoundedQueries(t *testing.T) {
	prefix := "/api/v1/namespaces/observability/services/tempo:3200/proxy/"
	trace := prefix + "api/traces/" + traceTestID
	services := []TempoReadOnlyService{{Namespace: "observability", Name: "tempo", Port: "3200"}}
	for _, tc := range []struct {
		method, path string
		allowed      bool
	}{
		{"GET", prefix + "ready", true}, {"GET", prefix + "api/echo", true}, {"GET", trace + "?start=1770000000&end=1770000300", true},
		{"GET", trace, false}, {"POST", trace + "?start=1&end=2", false}, {"GET", trace + "?start=1&end=9999999", false}, {"GET", trace + "?start=1&end=2&tenant=other", false},
		{"GET", trace + "?start=1&start=2&end=3", false}, {"GET", prefix + "api/search", false}, {"GET", prefix + "api/traces/00000000000000000000000000000000?start=1&end=2", false},
		{"GET", prefix + "flush", false}, {"GET", prefix + "loki/api/v1/query", false}, {"GET", prefix + "ready?unexpected=true", false},
		{"GET", strings.Replace(prefix, "observability", "other", 1) + "ready", false}, {"GET", prefix + "../ready", false},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			request := httptest.NewRequest(tc.method, "https://cluster"+tc.path, nil)
			if got := allowedTempoReadOnlyProxy(request, request.URL.Path, services); got != tc.allowed {
				t.Fatalf("allowed=%v want %v", got, tc.allowed)
			}
		})
	}
	request := httptest.NewRequest("GET", "https://cluster"+prefix+"ready", nil)
	if allowedTempoReadOnlyProxy(request, request.URL.Path, nil) {
		t.Fatal("unconfigured Tempo target authorized")
	}
	if allowedLokiReadOnlyProxy(request, request.URL.Path, []LokiReadOnlyService{{Namespace: "log", Name: "loki", Port: "3100"}}) {
		t.Fatal("Loki permission authorized Tempo")
	}
}

func TestTempoTransportRejectsPartialResponsesWithoutAffectingLoki(t *testing.T) {
	transport := capabilityReadOnlyRoundTripper{scheme: "https", host: "cluster", tempoServices: []TempoReadOnlyService{{Namespace: "obs", Name: "tempo", Port: "3200"}}, next: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 206, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("partial")), Request: r}, nil
	})}
	request := httptest.NewRequest("GET", "https://cluster/api/v1/namespaces/obs/services/tempo:3200/proxy/api/traces/"+traceTestID+"?start=1&end=2", nil)
	if _, err := transport.RoundTrip(request); !errors.Is(err, ErrTraceInvalidResponse) {
		t.Fatalf("partial trace accepted: %v", err)
	}
	transport.tempoServices = nil
	if _, err := transport.RoundTrip(request); !errors.Is(err, ErrLokiReadOnlyServiceNotAllowed) {
		t.Fatalf("missing Tempo allowlist escaped proxy guard: %v", err)
	}
}
