package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	TraceSearchMaxResults  = 20
	TraceSearchMaxRange    = 24 * time.Hour
	TraceSearchMaxBytes    = 1 << 20
	TraceSearchConcurrency = 6
	// Stored traces can take several seconds to read even when Tempo search is
	// fast. Each read also stays within the handler's verification budget.
	TraceSearchCandidateTimeout  = 12 * time.Second
	traceAPMCandidateTimeout     = 22 * time.Second
	TraceSearchCandidateMaxBytes = 4 << 20
)

var ErrTraceSearchInvalid = errors.New("invalid trace search")

type TraceSearchRequest struct {
	Namespace     string
	ServiceName   string
	ServiceGroup  *string
	Endpoint      string
	Instance      string
	APMSignal     string
	CallerService string
	CallerGroup   string
	MinDurationNs *int64
	MaxDurationNs *int64
	ErrorOnly     bool
	Start         time.Time
	End           time.Time
	Limit         int
}

type TraceSearchResult struct {
	TraceID         string `json:"traceId"`
	MatchingSpanID  string `json:"matchingSpanId,omitempty"`
	RootServiceName string `json:"rootServiceName"`
	RootTraceName   string `json:"rootTraceName"`
	StartTime       string `json:"startTime"`
	DurationNs      string `json:"durationNs"`
	SpanCount       int    `json:"spanCount"`
	ServiceCount    int    `json:"serviceCount"`
	ErrorCount      int    `json:"errorCount"`
}

type TraceSearchResponse struct {
	Results   []TraceSearchResult `json:"results"`
	Warnings  []string            `json:"warnings"`
	Truncated bool                `json:"truncated"`
}

var searchMilliseconds = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})(\.[0-9]{1,6})?$`)
var searchTraceIdentifier = regexp.MustCompile(`^[0-9a-f]{1,32}$`)

func ParseTraceSearchRequest(values url.Values, now time.Time) (TraceSearchRequest, error) {
	request := TraceSearchRequest{Limit: TraceSearchMaxResults}
	allowed := map[string]bool{"namespace": true, "serviceName": true, "serviceNamespace": true, "endpoint": true, "instance": true,
		"apmSignal": true, "callerServiceName": true, "callerServiceNamespace": true,
		"minDurationMs": true, "maxDurationMs": true, "errorOnly": true, "start": true, "end": true, "limit": true}
	for key, value := range values {
		if !allowed[key] || len(value) != 1 {
			return request, ErrTraceSearchInvalid
		}
	}
	request.Namespace = values.Get("namespace")
	request.ServiceName = values.Get("serviceName")
	if values.Has("serviceNamespace") {
		group := values.Get("serviceNamespace")
		request.ServiceGroup = &group
	}
	request.Endpoint, request.Instance = values.Get("endpoint"), values.Get("instance")
	request.APMSignal = values.Get("apmSignal")
	request.CallerService, request.CallerGroup = values.Get("callerServiceName"), values.Get("callerServiceNamespace")
	if !lokiDNSName.MatchString(request.Namespace) || len(request.Namespace) > 63 || !validSearchText(request.ServiceName, 256) || !request.validAPMScope() {
		return request, ErrTraceSearchInvalid
	}
	var err error
	request.Start, err = time.Parse(time.RFC3339Nano, values.Get("start"))
	if err != nil {
		return request, ErrTraceSearchInvalid
	}
	request.End, err = time.Parse(time.RFC3339Nano, values.Get("end"))
	if err != nil || request.Start.Unix() <= 0 || !request.End.After(request.Start) || request.End.Sub(request.Start) > TraceSearchMaxRange || request.End.After(now.Add(5*time.Minute)) {
		return request, ErrTraceSearchInvalid
	}
	for key, target := range map[string]**int64{"minDurationMs": &request.MinDurationNs, "maxDurationMs": &request.MaxDurationNs} {
		value := values.Get(key)
		if value == "" {
			continue
		}
		if !searchMilliseconds.MatchString(value) {
			return request, ErrTraceSearchInvalid
		}
		duration, err := time.ParseDuration(value + "ms")
		if err != nil || duration > TraceSearchMaxRange {
			return request, ErrTraceSearchInvalid
		}
		ns := int64(duration)
		*target = &ns
	}
	if request.MinDurationNs != nil && request.MaxDurationNs != nil && *request.MinDurationNs > *request.MaxDurationNs {
		return request, ErrTraceSearchInvalid
	}
	switch values.Get("errorOnly") {
	case "", "false":
	case "true":
		request.ErrorOnly = true
	default:
		return request, ErrTraceSearchInvalid
	}
	if value := values.Get("limit"); value != "" {
		request.Limit, err = strconv.Atoi(value)
		if err != nil || request.Limit < 1 || request.Limit > TraceSearchMaxResults || strconv.Itoa(request.Limit) != value {
			return request, ErrTraceSearchInvalid
		}
	}
	return request, nil
}

func validSearchText(value string, max int) bool {
	if !utf8.ValidString(value) || len(value) > max || strings.TrimSpace(value) != value {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func (request TraceSearchRequest) validAPMScope() bool {
	if !ValidAPMTraceSignal(request.APMSignal) {
		return false
	}
	if request.APMSignal != "" {
		if request.ServiceGroup == nil || request.Endpoint != "" || request.Instance != "" {
			return false
		}
	}
	if request.APMSignal == "topology" {
		if request.CallerService == "" || !validSearchText(request.CallerService, 256) || !validSearchText(request.CallerGroup, 256) ||
			request.CallerService == request.ServiceName && request.CallerGroup == *request.ServiceGroup {
			return false
		}
	} else if request.CallerService != "" || request.CallerGroup != "" {
		return false
	}
	if request.ServiceGroup == nil {
		return request.Endpoint == "" && request.Instance == ""
	}
	return request.ServiceName != "" && validSearchText(*request.ServiceGroup, 256) &&
		validSearchText(request.Endpoint, 256) && validSearchText(request.Instance, 256) &&
		(request.Endpoint == "" || request.Instance == "")
}

func ValidAPMTraceSignal(signal string) bool {
	return signal == "" || signal == "browser" || signal == "topology"
}
func quoteTraceQL(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`
}

// BuildTraceSearchQuery constructs a single spanset. Namespace, service and error
// predicates must match the same span; duration describes the entire trace.
// Attribute identifiers are quoted as well as values to support '-' safely.
func BuildTraceSearchQuery(request TraceSearchRequest, scope TraceDataScope) (url.Values, error) {
	return buildTraceSearchQuery(request, scope, false)
}

// BuildCompatibleTraceSearchQuery supports Tempo versions without scoped status
// or trace-duration intrinsics. It preserves every resource constraint. Total
// duration is still checked against each fully authorized trace before returning
// a result; a span-duration predicate would change the requested semantics.
func BuildCompatibleTraceSearchQuery(request TraceSearchRequest, scope TraceDataScope) (url.Values, error) {
	if _, err := BuildTraceSearchQuery(request, scope); err != nil {
		return nil, err
	}
	return buildTraceSearchQuery(request, scope, true)
}

func buildTraceSearchQuery(request TraceSearchRequest, scope TraceDataScope, compatible bool) (url.Values, error) {
	if !ValidTraceDataScope(scope) || !lokiDNSName.MatchString(request.Namespace) || len(request.Namespace) > 63 || !validSearchText(request.ServiceName, 256) || !request.validAPMScope() || request.Limit < 1 || request.Limit > TraceSearchMaxResults || !request.End.After(request.Start) || request.End.Sub(request.Start) > TraceSearchMaxRange {
		return nil, ErrTraceSearchInvalid
	}
	parts := []string{"resource.k8s.namespace.name = " + quoteTraceQL(request.Namespace)}
	if scope.Mode == "shared" {
		if !validSearchText(scope.ClusterValue, 256) {
			return nil, ErrTraceSearchInvalid
		}
		parts = append(parts, "resource."+quoteTraceQL(scope.ClusterAttribute)+" = "+quoteTraceQL(scope.ClusterValue))
	}
	targetService := request.ServiceName
	if request.isExternalAPMTopologyTarget() {
		targetService = request.CallerService
	}
	if targetService != "" {
		parts = append(parts, "resource.service.name = "+quoteTraceQL(targetService))
	}
	intrinsic := "span:"
	if compatible {
		intrinsic = ""
	}
	if request.ServiceGroup != nil {
		parts = append(parts, request.apmPredicates(intrinsic)...)
	} else if request.ErrorOnly {
		parts = append(parts, intrinsic+"status = error")
	}
	if request.MinDurationNs != nil && !compatible {
		parts = append(parts, "trace:duration >= "+strconv.FormatInt(*request.MinDurationNs, 10)+"ns")
	}
	if request.MaxDurationNs != nil && !compatible {
		parts = append(parts, "trace:duration <= "+strconv.FormatInt(*request.MaxDurationNs, 10)+"ns")
	}
	end := request.End.Unix()
	if request.End.Nanosecond() > 0 {
		end++
	}
	query := url.Values{"q": {"{ " + strings.Join(parts, " && ") + " }"}, "start": {strconv.FormatInt(request.Start.Unix(), 10)}, "end": {strconv.FormatInt(end, 10)}, "limit": {strconv.Itoa(request.Limit)}}
	if !allowedTempoSearchQuery(query) {
		return nil, ErrTraceSearchInvalid
	}
	return query, nil
}

// ParseTempoSearchCandidates deliberately ignores every upstream metadata field.
// Only bounded, well-formed IDs are retained for full-trace authorization.
func ParseTempoSearchCandidates(raw []byte, limit int) ([]string, bool, error) {
	if len(raw) > TraceSearchMaxBytes {
		return nil, false, ErrTraceTooLarge
	}
	if limit < 1 || limit > TraceSearchMaxResults {
		return nil, false, ErrTraceSearchInvalid
	}
	var response map[string]json.RawMessage
	if json.Unmarshal(raw, &response) != nil || response == nil {
		return nil, false, ErrTraceInvalidResponse
	}
	// Tempo's protobuf JSON omits empty repeated fields. Empty traces can be
	// represented by {}, {metrics:{...}}, or explicit null/[]; error envelopes
	// must never silently become a successful empty search.
	for key := range response {
		if key != "traces" && key != "metrics" {
			return nil, false, ErrTraceInvalidResponse
		}
	}
	if metrics, exists := response["metrics"]; exists {
		var values map[string]json.RawMessage
		if json.Unmarshal(metrics, &values) != nil {
			return nil, false, ErrTraceInvalidResponse
		}
	}
	traces := response["traces"]
	if len(traces) == 0 || strings.TrimSpace(string(traces)) == "null" {
		return []string{}, false, nil
	}
	var candidates []struct {
		TraceID string `json:"traceID"`
	}
	if json.Unmarshal(traces, &candidates) != nil {
		return nil, false, ErrTraceInvalidResponse
	}
	ids := make([]string, 0, limit)
	seen := map[string]bool{}
	bounded := len(candidates) >= limit
	for i, candidate := range candidates {
		if i >= limit {
			bounded = true
			break
		}
		id := strings.ToLower(candidate.TraceID)
		// Some Tempo versions serialize metadata IDs without leading zeroes.
		// The detail query and all downstream responses use canonical 128-bit hex.
		if searchTraceIdentifier.MatchString(id) {
			id = strings.Repeat("0", 32-len(id)) + id
		}
		if !ValidTraceID(id) || seen[id] {
			bounded = true
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, bounded, nil
}

type TraceSearchFetcher func(context.Context, string) ([]byte, error)

// VerifyTraceSearchCandidates keeps unauthorized metadata out of the response.
// Work is bounded independently of upstream's claimed limit and metadata.
func VerifyTraceSearchCandidates(ctx context.Context, ids []string, bounded bool, request TraceSearchRequest, access TraceAccess, fetch TraceSearchFetcher) TraceSearchResponse {
	result := TraceSearchResponse{Results: []TraceSearchResult{}, Warnings: []string{"搜索结果有界且不是匹配总量；请缩小时间范围或筛选条件以查找更多链路。"}, Truncated: bounded}
	limit := request.Limit
	if limit < 1 || limit > TraceSearchMaxResults {
		limit = TraceSearchMaxResults
	}
	if len(ids) > limit {
		ids = ids[:limit]
		result.Truncated = true
	}
	candidateTimeout := TraceSearchCandidateTimeout
	if request.HasAPMDrilldownScope() {
		candidateTimeout = traceAPMCandidateTimeout
	}
	var mu sync.Mutex
	var workers sync.WaitGroup
	jobs := make(chan string)
	verified := make([]TraceSearchResult, 0, len(ids))
	incomplete := false
	for worker := 0; worker < TraceSearchConcurrency; worker++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for id := range jobs {
				candidateCtx, cancel := context.WithTimeout(ctx, candidateTimeout)
				raw, err := fetch(candidateCtx, id)
				var trace TraceDetail
				if err == nil {
					if len(raw) > TraceSearchCandidateMaxBytes {
						err = ErrTraceTooLarge
					} else {
						trace, err = NormalizeTempoTrace(raw, id, access)
					}
				}
				if err == nil {
					err = candidateCtx.Err()
				}
				cancel()
				mu.Lock()
				if err != nil {
					incomplete = true
				} else if spanID := matchingTraceSearchSpan(trace, request); spanID != "" {
					summary := summarizeTrace(trace, request.ServiceGroup != nil)
					if request.ServiceGroup != nil || request.ServiceName != "" || request.ErrorOnly {
						summary.MatchingSpanID = spanID
					}
					verified = append(verified, summary)
				}
				mu.Unlock()
			}
		}()
	}
dispatch:
	for _, id := range ids {
		select {
		case <-ctx.Done():
			mu.Lock()
			incomplete = true
			mu.Unlock()
			break dispatch
		case jobs <- id:
		}
	}
	close(jobs)
	workers.Wait()
	// Sort only authorized summaries; do not expose upstream ordering or counts.
	sort.Slice(verified, func(i, j int) bool {
		left, _ := time.Parse(time.RFC3339Nano, verified[i].StartTime)
		right, _ := time.Parse(time.RFC3339Nano, verified[j].StartTime)
		if left.Equal(right) {
			return verified[i].TraceID < verified[j].TraceID
		}
		return left.After(right)
	})
	result.Results = verified
	if incomplete || ctx.Err() != nil {
		result.Truncated = true
		result.Warnings = append(result.Warnings, "仅展示已完整验证权限的链路；部分候选未能确认或超出查询预算，可缩小范围后重试。")
	}
	return result
}

func matchingTraceSearchSpan(trace TraceDetail, request TraceSearchRequest) string {
	duration, err := strconv.ParseInt(trace.DurationNs, 10, 64)
	if err != nil || request.MinDurationNs != nil && duration < *request.MinDurationNs || request.MaxDurationNs != nil && duration > *request.MaxDurationNs {
		return ""
	}
	start, err := time.Parse(time.RFC3339Nano, trace.StartTime)
	if err != nil || start.After(request.End) || start.Add(time.Duration(duration)).Before(request.Start) {
		return ""
	}
	if request.APMSignal == "topology" {
		return request.matchingAPMTopologySpan(trace.Spans)
	}
	fallback := ""
	for _, span := range trace.Spans {
		// Search uses the canonical resource attribute only, matching TraceQL.
		if span.ResourceAttributes["k8s.namespace.name"] != request.Namespace || request.ServiceName != "" && span.ResourceAttributes["service.name"] != request.ServiceName {
			continue
		}
		if request.ServiceGroup != nil {
			if !request.matchesAPMSpan(span) {
				continue
			}
		} else if request.ErrorOnly && span.Status != "error" {
			continue
		}
		// When searching errors across all services without an explicit browser signal,
		// prefer a backend span so opening the trace lands on a pod with server logs.
		if request.APMSignal != "browser" && request.ServiceName == "" && span.ResourceAttributes["ids.telemetry.role"] == "browser" {
			if fallback == "" {
				fallback = span.SpanID
			}
			continue
		}
		return span.SpanID
	}
	return fallback
}

func summarizeTrace(trace TraceDetail, apm bool) TraceSearchResult {
	result := TraceSearchResult{TraceID: trace.TraceID, StartTime: trace.StartTime, DurationNs: trace.DurationNs, SpanCount: trace.SpanCount, ServiceCount: trace.ServiceCount}
	for _, span := range trace.Spans {
		if span.Status == "error" || apm && (span.Kind == "server" || span.Kind == "consumer" || isAPMBrowserSpan(span)) && apmSpanFailed(span) {
			result.ErrorCount++
		}
		if span.ParentSpanID == "" && result.RootServiceName == "" {
			result.RootServiceName = span.ServiceName
			result.RootTraceName = span.Name
		}
	}
	// Missing roots remain explicit rather than promoting an arbitrary child.
	if result.RootServiceName == "" {
		result.RootServiceName = "未知根服务"
		result.RootTraceName = "根调用片段缺失"
	}
	return result
}
