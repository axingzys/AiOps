package service

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	biz "github.com/ydcloud-dy/opshub/internal/biz/aiops"
)

// TraceBottleneckSpan represents a high-signal span extracted via critical-path
// and merged-interval self-time (exclusive duration) analysis.
type TraceBottleneckSpan struct {
	SpanID        string
	ParentSpanID  string
	ServiceName   string
	Operation     string
	Kind          string
	Status        string
	TotalMs       float64
	SelfMs        float64
	SelfSharePct  float64
	PodName       string
	Namespace     string
	PeerEndpoint  string
	Middleware    string
	KeyDetail     string
	ExceptionText string
	LogsContext   *TraceLogsContext
}

// CompressedTraceDigest holds a token-bounded, high-SNR structural digest of a
// distributed trace (safe to embed directly into AIOps L3 evidence facts & chat tools).
type CompressedTraceDigest struct {
	TraceID          string
	RootService      string
	RootOperation    string
	TotalDurationMs  float64
	SpanCount        int
	ServiceCount     int
	ErrorSpanCount   int
	ServiceBreakdown []string
	FocusSpanSummary string
	TopBottlenecks   []TraceBottleneckSpan
	ErrorSpans       []TraceBottleneckSpan
	ExternalPeers    []string
	LogTargets       []TraceLogsContext
	FormattedReport  string
}

type nsInterval struct {
	start int64
	end   int64
}

func parseNsString(s string) int64 {
	v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

func mergedIntervalsDurationNs(intervals []nsInterval) int64 {
	if len(intervals) == 0 {
		return 0
	}
	sort.Slice(intervals, func(i, j int) bool {
		if intervals[i].start != intervals[j].start {
			return intervals[i].start < intervals[j].start
		}
		return intervals[i].end < intervals[j].end
	})
	var total int64
	cur := intervals[0]
	for _, iv := range intervals[1:] {
		if iv.end <= iv.start {
			continue
		}
		if iv.start <= cur.end {
			if iv.end > cur.end {
				cur.end = iv.end
			}
		} else {
			if cur.end > cur.start {
				total += cur.end - cur.start
			}
			cur = iv
		}
	}
	if cur.end > cur.start {
		total += cur.end - cur.start
	}
	return total
}

func attrString(m map[string]any, keys ...string) string {
	if len(m) == 0 {
		return ""
	}
	for _, k := range keys {
		raw, ok := m[k]
		if !ok || raw == nil {
			continue
		}
		switch v := raw.(type) {
		case string:
			if t := strings.TrimSpace(v); t != "" {
				return t
			}
		case float64:
			return strconv.FormatInt(int64(v), 10)
		case int64:
			return strconv.FormatInt(v, 10)
		case int:
			return strconv.Itoa(v)
		case bool:
			return strconv.FormatBool(v)
		}
	}
	return ""
}

func attrInt(m map[string]any, keys ...string) int {
	s := attrString(m, keys...)
	if s == "" {
		return 0
	}
	n, _ := strconv.Atoi(s)
	return n
}

func extractSpanSignal(sp TraceSpan) (podName, ns, peerEndpoint, middleware, keyDetail, excText string) {
	podName = attrString(sp.ResourceAttributes, "k8s.pod.name", "k8s_pod_name", "service.instance.id")
	ns = attrString(sp.ResourceAttributes, "k8s.namespace.name", "k8s_namespace_name")
	if sp.LogsContext != nil {
		if podName == "" {
			podName = sp.LogsContext.Pod
		}
		if ns == "" {
			ns = sp.LogsContext.Namespace
		}
	}

	peerHost := attrString(sp.Attributes, "server.address", "net.peer.name", "db.hostname", "peer.hostname", "http.host", "net.sock.peer.addr")
	peerPort := attrInt(sp.Attributes, "server.port", "net.peer.port", "net.sock.peer.port")
	if peerHost != "" {
		if peerPort > 0 && !strings.Contains(peerHost, ":") {
			peerEndpoint = fmt.Sprintf("%s:%d", peerHost, peerPort)
		} else {
			peerEndpoint = peerHost
		}
	}

	dbSys := attrString(sp.Attributes, "db.system")
	msgSys := attrString(sp.Attributes, "messaging.system")
	rpcSys := attrString(sp.Attributes, "rpc.system")
	if dbSys != "" {
		middleware = normalizeExternalMiddlewareType(dbSys, peerPort)
	} else if msgSys != "" {
		middleware = normalizeExternalMiddlewareType(msgSys, peerPort)
	} else if rpcSys != "" {
		middleware = rpcSys
	}

	var details []string
	if status := attrInt(sp.Attributes, "http.response.status_code", "http.status_code"); status > 0 {
		details = append(details, fmt.Sprintf("HTTP=%d", status))
	}
	if method := attrString(sp.Attributes, "http.request.method", "http.method"); method != "" {
		route := attrString(sp.Attributes, "http.route", "url.path", "http.target")
		if route != "" {
			details = append(details, method+" "+biz.SafeTruncateUTF8(biz.RedactText(route), 90))
		}
	}
	if dbName := attrString(sp.Attributes, "db.name", "db.namespace", "db.redis.database_index"); dbName != "" {
		details = append(details, "DB="+dbName)
	}
	if stmt := attrString(sp.Attributes, "db.statement", "db.query.text"); stmt != "" {
		details = append(details, "Stmt="+biz.SafeTruncateUTF8(biz.ParameterizeSQL(biz.RedactText(stmt)), 180))
	} else if dbOp := attrString(sp.Attributes, "db.operation.name", "db.operation"); dbOp != "" {
		details = append(details, "Op="+dbOp)
	}
	if dest := attrString(sp.Attributes, "messaging.destination.name", "messaging.destination"); dest != "" {
		details = append(details, "Queue/Topic="+dest)
	}
	if errType := attrString(sp.Attributes, "error.type", "rpc.grpc.status_code"); errType != "" {
		details = append(details, "errType="+errType)
	}
	keyDetail = strings.Join(details, " | ")

	for _, ev := range sp.Events {
		evType := attrString(ev.Attributes, "exception.type")
		evMsg := attrString(ev.Attributes, "exception.message", "message")
		if strings.EqualFold(ev.Name, "exception") || evType != "" || evMsg != "" {
			joined := strings.TrimSpace(evType + ": " + evMsg)
			joined = strings.TrimPrefix(joined, ":")
			excText = biz.SafeTruncateUTF8(biz.RedactText(strings.TrimSpace(joined)), 240)
			if excText != "" {
				break
			}
		}
	}
	if excText == "" {
		if statusMsg := attrString(sp.Attributes, "otel.status_description", "status.message"); statusMsg != "" {
			excText = biz.SafeTruncateUTF8(biz.RedactText(statusMsg), 220)
		}
	}
	return
}

// CompressTraceCriticalPath distills a raw Tempo TraceDetail (up to 5000 spans)
// into a concise critical-path & self-time bottleneck digest for LLM & L3 facts.
func CompressTraceCriticalPath(detail TraceDetail, focusSpanID string) CompressedTraceDigest {
	totalNs := parseNsString(detail.DurationNs)
	totalMs := float64(totalNs) / 1e6
	out := CompressedTraceDigest{
		TraceID:         detail.TraceID,
		TotalDurationMs: totalMs,
		SpanCount:       len(detail.Spans),
		ServiceCount:    detail.ServiceCount,
	}
	if len(detail.Spans) == 0 {
		out.FormattedReport = fmt.Sprintf("Trace %s 未包含可解析的调用片段", detail.TraceID)
		return out
	}

	byID := make(map[string]int, len(detail.Spans))
	children := make(map[string][]int, len(detail.Spans))
	offsets := make([]int64, len(detail.Spans))
	durations := make([]int64, len(detail.Spans))

	for i, sp := range detail.Spans {
		byID[sp.SpanID] = i
		offsets[i] = parseNsString(sp.OffsetNs)
		durations[i] = parseNsString(sp.DurationNs)
	}
	for i, sp := range detail.Spans {
		if sp.ParentSpanID != "" {
			if _, ok := byID[sp.ParentSpanID]; ok && sp.ParentSpanID != sp.SpanID {
				children[sp.ParentSpanID] = append(children[sp.ParentSpanID], i)
			}
		}
	}

	// Identify root span
	rootIdx := 0
	if len(detail.RootSpanIDs) > 0 {
		if idx, ok := byID[detail.RootSpanIDs[0]]; ok {
			rootIdx = idx
		}
	}
	out.RootService = detail.Spans[rootIdx].ServiceName
	out.RootOperation = detail.Spans[rootIdx].Name
	if totalMs <= 0 && durations[rootIdx] > 0 {
		totalNs = durations[rootIdx]
		totalMs = float64(totalNs) / 1e6
		out.TotalDurationMs = totalMs
	}

	type svcAgg struct {
		name     string
		spans    int
		errSpans int
		selfNs   int64
	}
	svcStats := map[string]*svcAgg{}
	seenPeers := map[string]bool{}
	seenLogPods := map[string]bool{}

	enriched := make([]TraceBottleneckSpan, len(detail.Spans))
	for i, sp := range detail.Spans {
		pStart := offsets[i]
		pEnd := pStart + durations[i]
		var childIVs []nsInterval
		for _, cIdx := range children[sp.SpanID] {
			cs := offsets[cIdx]
			ce := cs + durations[cIdx]
			if cs < pStart {
				cs = pStart
			}
			if ce > pEnd {
				ce = pEnd
			}
			if ce > cs {
				childIVs = append(childIVs, nsInterval{start: cs, end: ce})
			}
		}
		covered := mergedIntervalsDurationNs(childIVs)
		selfNs := durations[i] - covered
		if selfNs < 0 {
			selfNs = 0
		}
		share := 0.0
		if totalNs > 0 {
			share = float64(selfNs) * 100.0 / float64(totalNs)
		}

		podName, ns, peerEP, mw, keyDet, exc := extractSpanSignal(sp)
		httpCode := attrInt(sp.Attributes, "http.response.status_code", "http.status_code")
		isErr := sp.Status == "error" || httpCode >= 500 || (sp.Kind == "client" && httpCode >= 400) || exc != ""

		item := TraceBottleneckSpan{
			SpanID:        sp.SpanID,
			ParentSpanID:  sp.ParentSpanID,
			ServiceName:   sp.ServiceName,
			Operation:     sp.Name,
			Kind:          sp.Kind,
			Status:        sp.Status,
			TotalMs:       float64(durations[i]) / 1e6,
			SelfMs:        float64(selfNs) / 1e6,
			SelfSharePct:  share,
			PodName:       podName,
			Namespace:     ns,
			PeerEndpoint:  peerEP,
			Middleware:    mw,
			KeyDetail:     keyDet,
			ExceptionText: exc,
			LogsContext:   sp.LogsContext,
		}
		enriched[i] = item

		st := svcStats[sp.ServiceName]
		if st == nil {
			st = &svcAgg{name: sp.ServiceName}
			svcStats[sp.ServiceName] = st
		}
		st.spans++
		st.selfNs += selfNs
		if isErr {
			st.errSpans++
			out.ErrorSpanCount++
			out.ErrorSpans = append(out.ErrorSpans, item)
		}
		if (sp.Kind == "client" || sp.Kind == "producer") && peerEP != "" {
			label := peerEP
			if mw != "" {
				label = mw + "@" + peerEP
			}
			if !seenPeers[label] {
				seenPeers[label] = true
				out.ExternalPeers = append(out.ExternalPeers, label)
			}
		}
		if isErr && sp.LogsContext != nil && sp.LogsContext.Pod != "" && !seenLogPods[sp.LogsContext.Pod] && len(out.LogTargets) < 3 {
			seenLogPods[sp.LogsContext.Pod] = true
			out.LogTargets = append(out.LogTargets, *sp.LogsContext)
		}
	}

	// Sort service breakdown by exclusive self-time descending
	svcList := make([]*svcAgg, 0, len(svcStats))
	for _, v := range svcStats {
		svcList = append(svcList, v)
	}
	sort.Slice(svcList, func(i, j int) bool {
		if svcList[i].errSpans != svcList[j].errSpans {
			return svcList[i].errSpans > svcList[j].errSpans
		}
		return svcList[i].selfNs > svcList[j].selfNs
	})
	for _, s := range svcList {
		pct := 0.0
		if totalNs > 0 {
			pct = float64(s.selfNs) * 100 / float64(totalNs)
		}
		errTag := ""
		if s.errSpans > 0 {
			errTag = fmt.Sprintf(", 错误Span=%d", s.errSpans)
		}
		out.ServiceBreakdown = append(out.ServiceBreakdown,
			fmt.Sprintf("%s (独占耗时 %.1fms / %.1f%%, Span=%d%s)", s.name, float64(s.selfNs)/1e6, pct, s.spans, errTag))
	}

	// Top 5 Self-Time bottleneck spans
	sortedBySelf := append([]TraceBottleneckSpan(nil), enriched...)
	sort.Slice(sortedBySelf, func(i, j int) bool {
		if sortedBySelf[i].SelfMs != sortedBySelf[j].SelfMs {
			return sortedBySelf[i].SelfMs > sortedBySelf[j].SelfMs
		}
		return sortedBySelf[i].TotalMs > sortedBySelf[j].TotalMs
	})
	limitB := 5
	if len(sortedBySelf) < limitB {
		limitB = len(sortedBySelf)
	}
	out.TopBottlenecks = sortedBySelf[:limitB]
	for _, b := range out.TopBottlenecks {
		if b.LogsContext != nil && b.LogsContext.Pod != "" && !seenLogPods[b.LogsContext.Pod] && len(out.LogTargets) < 3 {
			seenLogPods[b.LogsContext.Pod] = true
			out.LogTargets = append(out.LogTargets, *b.LogsContext)
		}
	}

	// Sort error spans by total duration descending and cap to top 5
	sort.Slice(out.ErrorSpans, func(i, j int) bool {
		return out.ErrorSpans[i].TotalMs > out.ErrorSpans[j].TotalMs
	})
	if len(out.ErrorSpans) > 5 {
		out.ErrorSpans = out.ErrorSpans[:5]
	}

	// Focused span lineage if user selected a specific span in waterfall
	if focusID := strings.TrimSpace(focusSpanID); focusID != "" {
		if idx, ok := byID[focusID]; ok {
			fp := enriched[idx]
			var chain []string
			cur := fp.SpanID
			for guard := 0; cur != "" && guard < 12; guard++ {
				cIdx, exists := byID[cur]
				if !exists {
					break
				}
				chain = append([]string{fmt.Sprintf("%s:%s", enriched[cIdx].ServiceName, enriched[cIdx].Operation)}, chain...)
				cur = enriched[cIdx].ParentSpanID
			}
			out.FocusSpanSummary = fmt.Sprintf("用户聚焦片段 [%s] %s :: %s (总耗时=%.1fms, 独占Self=%.1fms/%.1f%%, 状态=%s, Pod=%s)\n调用路径: %s",
				fp.SpanID, fp.ServiceName, fp.Operation, fp.TotalMs, fp.SelfMs, fp.SelfSharePct, fp.Status, nonEmpty(fp.PodName, "-"),
				strings.Join(chain, " → "))
			if fp.KeyDetail != "" {
				out.FocusSpanSummary += "\n属性摘要: " + fp.KeyDetail
			}
			if fp.ExceptionText != "" {
				out.FocusSpanSummary += "\n异常堆栈: " + fp.ExceptionText
			}
			if fp.LogsContext != nil && fp.LogsContext.Pod != "" && !seenLogPods[fp.LogsContext.Pod] {
				out.LogTargets = append([]TraceLogsContext{*fp.LogsContext}, out.LogTargets...)
			}
		}
	}

	// Build concise human + LLM readable formatted report
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("TraceID=%s | 入口=%s :: %s | 总耗时=%.1fms | 跨服务=%d | 总Span=%d | 异常Span=%d\n",
		out.TraceID, out.RootService, out.RootOperation, out.TotalDurationMs, out.ServiceCount, out.SpanCount, out.ErrorSpanCount))
	if out.FocusSpanSummary != "" {
		sb.WriteString(out.FocusSpanSummary + "\n")
	}
	if len(out.ServiceBreakdown) > 0 {
		maxSvc := len(out.ServiceBreakdown)
		if maxSvc > 6 {
			maxSvc = 6
		}
		sb.WriteString("服务独占耗时分布: " + strings.Join(out.ServiceBreakdown[:maxSvc], "；") + "\n")
	}
	if len(out.TopBottlenecks) > 0 {
		sb.WriteString("Top 独占耗时(Self-Time)瓶颈片段:\n")
		for idx, b := range out.TopBottlenecks {
			line := fmt.Sprintf("  #%d [%s/%s] %s :: %s | 独占=%.1fms (%.1f%%) 总计=%.1fms",
				idx+1, b.Kind, b.Status, b.ServiceName, b.Operation, b.SelfMs, b.SelfSharePct, b.TotalMs)
			if b.PodName != "" {
				line += " | Pod=" + b.PodName
			}
			if b.PeerEndpoint != "" {
				line += " | 目标=" + b.PeerEndpoint
			}
			if b.KeyDetail != "" {
				line += " | " + b.KeyDetail
			}
			sb.WriteString(line + "\n")
		}
	}
	if len(out.ErrorSpans) > 0 {
		sb.WriteString("捕获错误/异常片段:\n")
		for idx, e := range out.ErrorSpans {
			line := fmt.Sprintf("  !%d [span=%s] %s :: %s (%.1fms)", idx+1, e.SpanID, e.ServiceName, e.Operation, e.TotalMs)
			if e.PeerEndpoint != "" {
				line += " → " + e.PeerEndpoint
			}
			if e.KeyDetail != "" {
				line += " | " + e.KeyDetail
			}
			if e.ExceptionText != "" {
				line += " | 异常: " + e.ExceptionText
			}
			sb.WriteString(line + "\n")
		}
	}
	out.FormattedReport = strings.TrimSpace(sb.String())
	return out
}
