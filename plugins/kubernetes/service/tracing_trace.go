package service

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
)

const TraceMaxSpans = 5000
const TraceMaxBytes = 16 << 20
const TraceMaxRangeHours = 168

// Historical trace details need many object-store range reads. Search and
// diagnostic requests keep their own shorter context deadlines.
const TraceDetailTimeout = 60 * time.Second

var (
	ErrTraceNotFound        = errors.New("trace not found")
	ErrTraceInvalidResponse = errors.New("invalid trace response")
	ErrTraceTooLarge        = errors.New("trace exceeds query limits")
	ErrTraceScopeDenied     = errors.New("trace scope cannot be authorized")
)

type TraceDataScope struct {
	Mode             string `json:"mode"`
	ClusterAttribute string `json:"clusterAttribute,omitempty"`
	ClusterValue     string `json:"clusterValue,omitempty"`
}

// TraceAccess is computed from current platform and Kubernetes permissions.
// A trace is returned only if every resource belongs to the permitted scope.
type TraceAccess struct {
	AllNamespaces bool
	Namespaces    []string
	Namespace     string
	ClusterUID    string
	DataScope     TraceDataScope
}

type TraceLogsContext struct {
	Namespace string `json:"namespace"`
	Pod       string `json:"pod,omitempty"`
	Container string `json:"container,omitempty"`
	TraceID   string `json:"traceId"`
	SpanID    string `json:"spanId"`
	Start     string `json:"start"`
	End       string `json:"end"`
}

type TraceEvent struct {
	Name       string         `json:"name"`
	Time       string         `json:"time"`
	Attributes map[string]any `json:"attributes"`
}

type TraceSpan struct {
	SpanID             string            `json:"spanId"`
	ParentSpanID       string            `json:"parentSpanId"`
	ServiceName        string            `json:"serviceName"`
	Name               string            `json:"name"`
	Kind               string            `json:"kind"`
	Status             string            `json:"status"`
	StartTime          string            `json:"startTime"`
	DurationNs         string            `json:"durationNs"`
	OffsetNs           string            `json:"offsetNs"`
	Attributes         map[string]any    `json:"attributes"`
	ResourceAttributes map[string]any    `json:"resourceAttributes"`
	Events             []TraceEvent      `json:"events"`
	LogsContext        *TraceLogsContext `json:"logsContext,omitempty"`
	instrumentation    string
	flags              uint32
	start              int64
	end                int64
}

type TraceDetail struct {
	TraceID      string      `json:"traceId"`
	StartTime    string      `json:"startTime"`
	DurationNs   string      `json:"durationNs"`
	SpanCount    int         `json:"spanCount"`
	ServiceCount int         `json:"serviceCount"`
	RootSpanIDs  []string    `json:"rootSpanIds"`
	Spans        []TraceSpan `json:"spans"`
	Warnings     []string    `json:"warnings"`
}

func ValidTraceID(id string) bool {
	return tempoTraceID.MatchString(strings.ToLower(id)) && strings.Trim(id, "0") != ""
}

func ValidTraceDataScope(scope TraceDataScope) bool {
	if scope.Mode == "dedicated" {
		return scope.ClusterAttribute == "" && scope.ClusterValue == ""
	}
	if scope.Mode != "shared" || scope.ClusterAttribute == "" || len(scope.ClusterAttribute) > 128 || scope.ClusterValue == "" || len(scope.ClusterValue) > 256 || strings.TrimSpace(scope.ClusterValue) != scope.ClusterValue || strings.ContainsAny(scope.ClusterValue, "\r\n\x00") {
		return false
	}
	for _, c := range scope.ClusterAttribute {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '-') {
			return false
		}
	}
	// Resource namespace and workload identity cannot serve as cluster isolation.
	for _, name := range []string{"namespace", "pod", "container", "service", "workload"} {
		if scope.ClusterAttribute == name {
			return false
		}
	}
	for _, prefix := range []string{"k8s.namespace", "k8s_namespace", "k8s.pod", "k8s_pod", "service.", "service_"} {
		if strings.HasPrefix(scope.ClusterAttribute, prefix) {
			return false
		}
	}
	return true
}

type otlpAttribute struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}
type otlpResource struct {
	Attributes []otlpAttribute `json:"attributes"`
}
type otlpInstrumentation struct {
	Name string `json:"name"`
}
type otlpScope struct {
	Scope   otlpInstrumentation `json:"scope"`
	Library otlpInstrumentation `json:"instrumentationLibrary"`
	Spans   []otlpSpan          `json:"spans"`
}
type otlpBatch struct {
	Resource                    otlpResource `json:"resource"`
	ScopeSpans                  []otlpScope  `json:"scopeSpans"`
	InstrumentationLibrarySpans []otlpScope  `json:"instrumentationLibrarySpans"`
}
type otlpEvent struct {
	Name       string          `json:"name"`
	Time       json.RawMessage `json:"timeUnixNano"`
	Attributes []otlpAttribute `json:"attributes"`
}
type otlpSpan struct {
	TraceID      string          `json:"traceId"`
	SpanID       string          `json:"spanId"`
	ParentSpanID string          `json:"parentSpanId"`
	Name         string          `json:"name"`
	Kind         json.RawMessage `json:"kind"`
	Flags        json.RawMessage `json:"flags"`
	Start        json.RawMessage `json:"startTimeUnixNano"`
	End          json.RawMessage `json:"endTimeUnixNano"`
	Attributes   []otlpAttribute `json:"attributes"`
	Events       []otlpEvent     `json:"events"`
	Status       struct {
		Code json.RawMessage `json:"code"`
	} `json:"status"`
}

// NormalizeTempoTrace accepts Tempo's batches and OTLP resourceSpans JSON.
// IDs can be OTLP hex or legacy protobuf-JSON base64. Timestamps never pass
// through float64, so sub-microsecond spans remain exact.
func NormalizeTempoTrace(raw []byte, traceID string, access TraceAccess) (TraceDetail, error) {
	return normalizeTempoTrace(raw, traceID, access, false)
}

func normalizeTempoTrace(raw []byte, traceID string, access TraceAccess, wrapped bool) (TraceDetail, error) {
	result := TraceDetail{TraceID: strings.ToLower(traceID), Spans: []TraceSpan{}, RootSpanIDs: []string{}, Warnings: []string{}}
	if !ValidTraceID(traceID) || !ValidTraceDataScope(access.DataScope) {
		return result, ErrTraceScopeDenied
	}
	if len(raw) > TraceMaxBytes {
		return result, ErrTraceTooLarge
	}
	var envelope struct {
		Batches       json.RawMessage `json:"batches"`
		ResourceSpans json.RawMessage `json:"resourceSpans"`
		Trace         json.RawMessage `json:"trace"`
		Status        json.RawMessage `json:"status"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&envelope); err != nil {
		return result, ErrTraceInvalidResponse
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return result, ErrTraceInvalidResponse
	}
	if len(envelope.Status) > 0 && string(envelope.Status) != `"COMPLETE"` && string(envelope.Status) != `0` {
		return result, ErrTraceInvalidResponse
	}
	if len(envelope.Trace) > 0 {
		if wrapped || len(envelope.Batches) > 0 || len(envelope.ResourceSpans) > 0 {
			return result, ErrTraceInvalidResponse
		}
		return normalizeTempoTrace(envelope.Trace, traceID, access, true)
	}
	if len(envelope.Batches) > 0 && len(envelope.ResourceSpans) > 0 {
		return result, ErrTraceInvalidResponse
	}
	batchesRaw := envelope.Batches
	if len(batchesRaw) == 0 {
		batchesRaw = envelope.ResourceSpans
	}
	if len(batchesRaw) == 0 || string(batchesRaw) == "null" {
		return result, ErrTraceInvalidResponse
	}
	var batches []otlpBatch
	if json.Unmarshal(batchesRaw, &batches) != nil {
		return result, ErrTraceInvalidResponse
	}
	ids := map[string]int{}
	services := map[string]bool{}
	clusterNames := map[string]bool{}
	var eventCount int
	selectedNamespaceFound := access.Namespace == ""
	for _, batch := range batches {
		attrs, err := traceAttributes(batch.Resource.Attributes)
		if err != nil {
			return result, err
		}
		scopes := append(batch.ScopeSpans, batch.InstrumentationLibrarySpans...)
		for _, instrumentation := range scopes {
			instrumentationName := instrumentation.Scope.Name
			if instrumentationName == "" {
				instrumentationName = instrumentation.Library.Name
			}
			for _, span := range instrumentation.Spans {
				if len(result.Spans) >= TraceMaxSpans {
					return result, ErrTraceTooLarge
				}
				spanAttrs, err := traceAttributes(span.Attributes)
				if err != nil {
					return result, err
				}
				namespace, err := authorizeTraceResource(attrs, spanAttrs, access)
				if err != nil {
					return result, err
				}
				if namespace == access.Namespace {
					selectedNamespaceFound = true
				}
				clusterName, err := traceStringAliases(attrs, "k8s.cluster.name", "k8s_cluster_name")
				if err != nil {
					return result, ErrTraceScopeDenied
				}
				if clusterName != "" {
					clusterNames[clusterName] = true
				}
				if access.DataScope.Mode == "dedicated" && len(clusterNames) > 1 {
					return result, ErrTraceScopeDenied
				}
				normalizedTrace, err := traceIdentifier(span.TraceID, 16, false)
				if err != nil || normalizedTrace != result.TraceID {
					return result, ErrTraceInvalidResponse
				}
				id, err := traceIdentifier(span.SpanID, 8, false)
				if err != nil {
					return result, err
				}
				if _, duplicate := ids[id]; duplicate {
					return result, ErrTraceInvalidResponse
				}
				parent, err := traceIdentifier(span.ParentSpanID, 8, true)
				if err != nil || parent == id {
					return result, ErrTraceInvalidResponse
				}
				start, err := traceNano(span.Start)
				if err != nil {
					return result, err
				}
				end, err := traceNano(span.End)
				if err != nil || end < start {
					return result, ErrTraceInvalidResponse
				}
				serviceName, err := traceStringAliases(attrs, "service.name", "service_name")
				if err != nil {
					return result, err
				}
				if serviceName == "" {
					serviceName = "未知服务"
				}
				status, err := traceEnum(span.Status.Code, []string{"unset", "ok", "error"}, "STATUS_CODE_")
				if err != nil {
					return result, err
				}
				kind, err := traceEnum(span.Kind, []string{"unspecified", "internal", "server", "client", "producer", "consumer"}, "SPAN_KIND_")
				if err != nil {
					return result, err
				}
				pod, err := traceStringAliases(attrs, "k8s.pod.name", "k8s_pod_name")
				if err != nil {
					return result, ErrTraceScopeDenied
				}
				container, err := traceStringAliases(attrs, "k8s.container.name", "k8s_container_name")
				if err != nil {
					return result, ErrTraceScopeDenied
				}
				var flags uint32
				_ = json.Unmarshal(span.Flags, &flags)
				normalized := TraceSpan{SpanID: id, ParentSpanID: parent, ServiceName: serviceName, Name: span.Name, Kind: kind, Status: status, StartTime: traceTimestamp(start), DurationNs: strconv.FormatInt(end-start, 10), Attributes: spanAttrs, ResourceAttributes: attrs, Events: []TraceEvent{}, instrumentation: instrumentationName, flags: flags, start: start, end: end}
				normalized.LogsContext = &TraceLogsContext{Namespace: namespace, Pod: pod, Container: container, TraceID: result.TraceID, SpanID: id, Start: time.Unix(0, start).Add(-2 * time.Second).UTC().Format(time.RFC3339Nano), End: time.Unix(0, end).Add(2 * time.Second).UTC().Format(time.RFC3339Nano)}
				for _, event := range span.Events {
					eventCount++
					if eventCount > 10000 {
						return result, ErrTraceTooLarge
					}
					eventTime, err := traceNano(event.Time)
					if err != nil {
						return result, err
					}
					eventAttrs, err := traceAttributes(event.Attributes)
					if err != nil {
						return result, err
					}
					normalized.Events = append(normalized.Events, TraceEvent{Name: event.Name, Time: traceTimestamp(eventTime), Attributes: eventAttrs})
				}
				ids[id] = len(result.Spans)
				services[serviceName] = true
				result.Spans = append(result.Spans, normalized)
			}
		}
	}
	if len(result.Spans) == 0 {
		return result, ErrTraceNotFound
	}
	if !selectedNamespaceFound {
		return result, ErrTraceScopeDenied
	}
	// Validate parent chains before returning a tree to the browser. Missing
	// parents are explicitly reported; cycles and excessive depth are rejected.
	orphans := false
	for _, span := range result.Spans {
		parent := span.ParentSpanID
		seen := map[string]bool{span.SpanID: true}
		for parent != "" {
			if seen[parent] || len(seen) > 256 {
				return result, ErrTraceInvalidResponse
			}
			seen[parent] = true
			index, exists := ids[parent]
			if !exists {
				orphans = true
				break
			}
			parent = result.Spans[index].ParentSpanID
		}
	}
	if orphans {
		result.Warnings = append(result.Warnings, "部分父调用未返回，可能受到采样、保留时间或查询时间范围影响；缺失父调用的节点按根节点展示")
	}
	sort.Slice(result.Spans, func(i, j int) bool {
		if result.Spans[i].start == result.Spans[j].start {
			return result.Spans[i].SpanID < result.Spans[j].SpanID
		}
		return result.Spans[i].start < result.Spans[j].start
	})
	start, end := result.Spans[0].start, result.Spans[0].end
	for i := range result.Spans {
		span := &result.Spans[i]
		span.OffsetNs = strconv.FormatInt(span.start-start, 10)
		if span.end > end {
			end = span.end
		}
		if _, exists := ids[span.ParentSpanID]; !exists {
			result.RootSpanIDs = append(result.RootSpanIDs, span.SpanID)
		}
	}
	result.StartTime, result.DurationNs = traceTimestamp(start), strconv.FormatInt(end-start, 10)
	result.SpanCount, result.ServiceCount = len(result.Spans), len(services)
	return result, nil
}

func authorizeTraceResource(resource, span map[string]any, access TraceAccess) (string, error) {
	namespace, err := traceStringAliases(resource, "k8s.namespace.name", "k8s_namespace_name")
	if err != nil || namespace == "" || !lokiDNSName.MatchString(namespace) || len(namespace) > 63 {
		return "", ErrTraceScopeDenied
	}
	spanNamespace, err := traceStringAliases(span, "k8s.namespace.name", "k8s_namespace_name")
	if err != nil || spanNamespace != "" && spanNamespace != namespace {
		return "", ErrTraceScopeDenied
	}
	allowed := access.AllNamespaces
	for _, candidate := range access.Namespaces {
		if candidate == namespace {
			allowed = true
		}
	}
	if !allowed {
		return "", ErrTraceScopeDenied
	}
	uid, err := traceStringAliases(resource, "k8s.cluster.uid", "k8s_cluster_uid")
	if err != nil || uid != "" && access.ClusterUID != "" && uid != access.ClusterUID {
		return "", ErrTraceScopeDenied
	}
	spanUID, err := traceStringAliases(span, "k8s.cluster.uid", "k8s_cluster_uid")
	if err != nil || spanUID != "" && (uid != spanUID || access.ClusterUID != "" && spanUID != access.ClusterUID) {
		return "", ErrTraceScopeDenied
	}
	if access.DataScope.Mode == "shared" {
		value, ok := resource[access.DataScope.ClusterAttribute].(string)
		if !ok || value != access.DataScope.ClusterValue {
			return "", ErrTraceScopeDenied
		}
		if candidate, exists := span[access.DataScope.ClusterAttribute]; exists && candidate != value {
			return "", ErrTraceScopeDenied
		}
	}
	return namespace, nil
}

func traceStringAliases(attrs map[string]any, keys ...string) (string, error) {
	value := ""
	for _, key := range keys {
		item, exists := attrs[key]
		if !exists {
			continue
		}
		text, ok := item.(string)
		if !ok || strings.TrimSpace(text) != text || strings.ContainsAny(text, "\x00\r\n") || value != "" && value != text {
			return "", ErrTraceInvalidResponse
		}
		value = text
	}
	return value, nil
}

func traceIdentifier(value string, length int, optional bool) (string, error) {
	if value == "" && optional {
		return "", nil
	}
	var raw []byte
	var err error
	if len(value) == length*2 {
		raw, err = hex.DecodeString(value)
	} else {
		raw, err = base64.StdEncoding.DecodeString(value)
		if err != nil {
			raw, err = base64.RawStdEncoding.DecodeString(value)
		}
	}
	if err != nil || len(raw) != length {
		return "", ErrTraceInvalidResponse
	}
	id := hex.EncodeToString(raw)
	if strings.Trim(id, "0") == "" {
		if optional {
			return "", nil
		}
		return "", ErrTraceInvalidResponse
	}
	return id, nil
}

func traceNano(value json.RawMessage) (int64, error) {
	text := string(value)
	if strings.HasPrefix(text, `"`) {
		if json.Unmarshal(value, &text) != nil {
			return 0, ErrTraceInvalidResponse
		}
	}
	if len(text) == 0 || strings.Trim(text, "0123456789") != "" {
		return 0, ErrTraceInvalidResponse
	}
	parsed, err := strconv.ParseInt(text, 10, 64)
	if err != nil || parsed <= 0 {
		return 0, ErrTraceInvalidResponse
	}
	return parsed, nil
}

func traceTimestamp(nanos int64) string { return time.Unix(0, nanos).UTC().Format(time.RFC3339Nano) }

func traceEnum(raw json.RawMessage, names []string, prefix string) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return names[0], nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		text = strings.ToLower(strings.TrimPrefix(text, prefix))
		for _, name := range names {
			if text == name {
				return name, nil
			}
		}
	} else if index, err := strconv.Atoi(string(raw)); err == nil && index >= 0 && index < len(names) {
		return names[index], nil
	}
	return "", ErrTraceInvalidResponse
}

func traceAttributes(attributes []otlpAttribute) (map[string]any, error) {
	if len(attributes) > 512 {
		return nil, ErrTraceTooLarge
	}
	result := map[string]any{}
	for _, attribute := range attributes {
		if attribute.Key == "" {
			return nil, ErrTraceInvalidResponse
		}
		if _, exists := result[attribute.Key]; exists {
			return nil, ErrTraceInvalidResponse
		}
		value, err := traceAnyValue(attribute.Value, 0)
		if err != nil {
			return nil, err
		}
		result[attribute.Key] = value
	}
	return result, nil
}

func traceAnyValue(raw json.RawMessage, depth int) (any, error) {
	if depth > 16 {
		return nil, ErrTraceTooLarge
	}
	var value map[string]json.RawMessage
	if json.Unmarshal(raw, &value) != nil || len(value) > 1 {
		return nil, ErrTraceInvalidResponse
	}
	if len(value) == 0 {
		return nil, nil
	}
	for key, rawValue := range value {
		switch key {
		case "stringValue", "bytesValue":
			var text string
			if json.Unmarshal(rawValue, &text) != nil {
				return nil, ErrTraceInvalidResponse
			}
			return text, nil
		case "boolValue":
			var boolean bool
			if json.Unmarshal(rawValue, &boolean) != nil {
				return nil, ErrTraceInvalidResponse
			}
			return boolean, nil
		case "intValue":
			// Keep int64 attributes exact in JSON even when the OTLP sender used a number.
			text := string(rawValue)
			if strings.HasPrefix(text, `"`) {
				if json.Unmarshal(rawValue, &text) != nil {
					return nil, ErrTraceInvalidResponse
				}
			}
			if _, err := strconv.ParseInt(text, 10, 64); err != nil {
				return nil, ErrTraceInvalidResponse
			}
			return text, nil
		case "doubleValue":
			var number json.Number
			decoder := json.NewDecoder(bytes.NewReader(rawValue))
			decoder.UseNumber()
			if decoder.Decode(&number) != nil {
				return nil, ErrTraceInvalidResponse
			}
			return number, nil
		case "arrayValue":
			var array struct {
				Values []json.RawMessage `json:"values"`
			}
			if json.Unmarshal(rawValue, &array) != nil || len(array.Values) > 512 {
				return nil, ErrTraceInvalidResponse
			}
			result := make([]any, 0, len(array.Values))
			for _, item := range array.Values {
				decoded, err := traceAnyValue(item, depth+1)
				if err != nil {
					return nil, err
				}
				result = append(result, decoded)
			}
			return result, nil
		case "kvlistValue":
			var list struct {
				Values []otlpAttribute `json:"values"`
			}
			if json.Unmarshal(rawValue, &list) != nil || len(list.Values) > 512 {
				return nil, ErrTraceInvalidResponse
			}
			result := map[string]any{}
			for _, item := range list.Values {
				if _, exists := result[item.Key]; exists {
					return nil, ErrTraceInvalidResponse
				}
				decoded, err := traceAnyValue(item.Value, depth+1)
				if err != nil {
					return nil, err
				}
				result[item.Key] = decoded
			}
			return result, nil
		}
	}
	return nil, fmt.Errorf("%w: unsupported attribute value", ErrTraceInvalidResponse)
}
