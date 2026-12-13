package service

import (
	"regexp"
	"strconv"
	"strings"
)

func (r TraceSearchRequest) HasAPMDrilldownScope() bool {
	return r.ServiceGroup != nil
}

func (r TraceSearchRequest) externalAPMTopologyPeer() (ExternalTopologyPeer, bool) {
	if r.APMSignal != "topology" || r.CallerService == "" {
		return ExternalTopologyPeer{}, false
	}
	return ParseExternalTopologyPeer(r.ServiceName)
}

func (r TraceSearchRequest) isExternalAPMTopologyTarget() bool {
	_, ok := r.externalAPMTopologyPeer()
	return ok
}

func (r TraceSearchRequest) apmPredicates(intrinsic string) []string {
	var parts []string
	if peer, ok := r.externalAPMTopologyPeer(); ok {
		if r.CallerGroup != "" {
			parts = append(parts, "resource.service.namespace = "+quoteTraceQL(r.CallerGroup))
		}
		switch peer.MiddlewareType {
		case "postgresql", "redis", "mysql", "mariadb", "mongodb", "clickhouse", "oracle", "sqlserver":
			parts = append(parts, "span.db.system = "+quoteTraceQL(peer.MiddlewareType))
		case "rabbitmq", "kafka", "rocketmq", "activemq":
			parts = append(parts, "span.messaging.system = "+quoteTraceQL(peer.MiddlewareType))
		}
		parts = append(parts, "("+intrinsic+"kind = client || "+intrinsic+"kind = producer)")
		if r.ErrorOnly {
			parts = append(parts, apmFailurePredicate(intrinsic))
		}
		return parts
	}
	if *r.ServiceGroup != "" {
		parts = append(parts, "resource.service.namespace = "+quoteTraceQL(*r.ServiceGroup))
	}
	if r.APMSignal == "browser" {
		parts = append(parts, `resource.ids.telemetry.role = "browser"`, intrinsic+"kind = client")
		if r.ErrorOnly {
			parts = append(parts, apmFailurePredicate(intrinsic))
		}
		return parts
	}
	if r.Instance != "" {
		id := quoteTraceQL(r.Instance)
		parts = append(parts, "(resource.service.instance.id = "+id+" || resource.k8s.pod.name = "+id+")")
	}
	if r.Endpoint != "" && r.Endpoint != "(other)" {
		if _, route, ok := strings.Cut(r.Endpoint, " "); ok && strings.HasPrefix(route, "/") {
			parts = append(parts, "span.http.route = "+quoteTraceQL(route))
		} else if service, method, ok := strings.Cut(r.Endpoint, "/"); ok && service != "" && method != "" {
			parts = append(parts, "span.rpc.service = "+quoteTraceQL(service), "span.rpc.method = "+quoteTraceQL(method))
		} else {
			parts = append(parts, intrinsic+"name = "+quoteTraceQL(r.Endpoint))
		}
	}
	parts = append(parts, "("+intrinsic+"kind = server || "+intrinsic+"kind = consumer)")
	if r.ErrorOnly && r.APMSignal != "topology" {
		parts = append(parts, apmFailurePredicate(intrinsic))
	}
	return parts
}

func apmFailurePredicate(intrinsic string) string {
	return "(" + intrinsic + "status = error || span.http.response.status_code >= 400 || span.http.status_code >= 400)"
}

func (r TraceSearchRequest) matchesAPMSpan(span TraceSpan) bool {
	group, _ := span.ResourceAttributes["service.namespace"].(string)
	if group != *r.ServiceGroup {
		return false
	}
	if r.APMSignal == "browser" {
		return isAPMBrowserSpan(span) && (!r.ErrorOnly || apmSpanFailed(span))
	}
	if span.Kind != "server" && span.Kind != "consumer" {
		return false
	}
	if span.Kind == "server" && span.ParentSpanID != "" && span.flags >= 256 && span.flags < 512 {
		return false
	}
	if span.Kind == "consumer" && span.ParentSpanID == "" &&
		(span.Attributes["messaging.operation.type"] == "receive" || span.Attributes["messaging.operation"] == "receive") {
		return false
	}
	if r.Instance != "" && span.ResourceAttributes["service.instance.id"] != r.Instance && span.ResourceAttributes["k8s.pod.name"] != r.Instance {
		return false
	}
	if r.Endpoint != "" && r.Endpoint != apmSpanEndpoint(span) {
		return false
	}
	return !r.ErrorOnly || apmSpanFailed(span)
}

func isAPMBrowserSpan(span TraceSpan) bool {
	if span.Kind != "client" || span.ResourceAttributes["ids.telemetry.role"] != "browser" ||
		span.instrumentation != "@opentelemetry/instrumentation-fetch" && span.instrumentation != "@opentelemetry/instrumentation-xml-http-request" {
		return false
	}
	_, modern := span.Attributes["http.request.method"].(string)
	_, legacy := span.Attributes["http.method"].(string)
	return modern || legacy
}

func (r TraceSearchRequest) matchingAPMTopologySpan(spans []TraceSpan) string {
	if targetPeer, isExt := r.externalAPMTopologyPeer(); isExt {
		for _, span := range spans {
			group, _ := span.ResourceAttributes["service.namespace"].(string)
			if (span.Kind != "client" && span.Kind != "producer") ||
				span.ResourceAttributes["k8s.namespace.name"] != r.Namespace ||
				span.ResourceAttributes["service.name"] != r.CallerService ||
				group != r.CallerGroup {
				continue
			}
			spanPeer, ok := ExtractSpanExternalPeer(span)
			if !ok || spanPeer.Canonical != targetPeer.Canonical {
				continue
			}
			if !r.ErrorOnly || apmSpanFailed(span) {
				return span.SpanID
			}
		}
		return ""
	}
	callers := make(map[string]TraceSpan)
	for _, span := range spans {
		group, _ := span.ResourceAttributes["service.namespace"].(string)
		if (span.Kind == "client" || span.Kind == "producer") && span.ResourceAttributes["k8s.namespace.name"] == r.Namespace &&
			span.ResourceAttributes["service.name"] == r.CallerService && group == r.CallerGroup {
			callers[span.SpanID] = span
		}
	}
	for _, span := range spans {
		group, _ := span.ResourceAttributes["service.namespace"].(string)
		if (span.Kind != "server" && span.Kind != "consumer") || span.ResourceAttributes["k8s.namespace.name"] != r.Namespace ||
			span.ResourceAttributes["service.name"] != r.ServiceName || group != *r.ServiceGroup {
			continue
		}
		parent, ok := callers[span.ParentSpanID]
		if ok && (!r.ErrorOnly || apmSpanFailed(parent) || apmSpanFailed(span)) {
			return span.SpanID
		}
	}
	return ""
}

func apmSpanFailed(span TraceSpan) bool {
	if span.Status == "error" {
		return true
	}
	for _, key := range []string{"http.response.status_code", "http.status_code"} {
		// The OTLP normalizer keeps int64 attributes as decimal strings.
		value, _ := span.Attributes[key].(string)
		if code, err := strconv.Atoi(value); err == nil && code >= 400 {
			return true
		}
	}
	return false
}

var apmConsumerName = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,128} (process|receive)$`)
var apmDynamicConsumer = regexp.MustCompile(`[0-9]{5}|[0-9a-fA-F]{12}`)
var apmDynamicRoute = regexp.MustCompile(`[?#]|/[0-9]{5,}|[0-9a-fA-F]{12}`)

// Keep the same endpoint identity as the collector's span metrics. Only route
// templates, stable RPC names and consumer operations enter the rank labels.
func apmSpanEndpoint(span TraceSpan) string {
	method, exists := span.Attributes["http.request.method"].(string)
	if !exists {
		method, exists = span.Attributes["http.method"].(string)
	}
	if route, ok := span.Attributes["http.route"].(string); exists && ok &&
		len([]rune(route)) <= 180 && !apmDynamicRoute.MatchString(route) {
		return method + " " + route
	}
	rpcService, hasRPCService := span.Attributes["rpc.service"].(string)
	rpcMethod, hasRPCMethod := span.Attributes["rpc.method"].(string)
	if hasRPCService && hasRPCMethod {
		return rpcService + "/" + rpcMethod
	}
	if span.Kind == "consumer" && apmConsumerName.MatchString(span.Name) && !apmDynamicConsumer.MatchString(span.Name) {
		return span.Name
	}
	return "(other)"
}
