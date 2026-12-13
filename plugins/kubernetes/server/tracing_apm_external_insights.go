package server

import (
	"cmp"
	"context"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"gorm.io/gorm/clause"
)

type apmExternalAliasRequest struct {
	Namespace string `json:"namespace"`
	Canonical string `json:"canonical"`
	Alias     string `json:"alias"`
	Remark    string `json:"remark"`
}

type apmExternalObservedTarget struct {
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	CallCount  int      `json:"callCount"`
	ErrorCount int      `json:"errorCount"`
	MaxMs      float64  `json:"maxMs"`
	Services   []string `json:"services"`
}

type apmExternalObservedOperation struct {
	ServiceName   string  `json:"serviceName"`
	Operation     string  `json:"operation"`
	TargetName    string  `json:"targetName,omitempty"`
	SampleCount   int     `json:"sampleCount"`
	ErrorCount    int     `json:"errorCount"`
	AvgMs         float64 `json:"avgMs"`
	MaxMs         float64 `json:"maxMs"`
	SampleTraceID string  `json:"sampleTraceId"`
	SampleSpanID  string  `json:"sampleSpanId"`
}

type apmExternalInsightsResponse struct {
	Canonical     string                         `json:"canonical"`
	SampledTraces int                            `json:"sampledTraces"`
	MatchedSpans  int                            `json:"matchedSpans"`
	Targets       []apmExternalObservedTarget    `json:"targets"`
	Operations    []apmExternalObservedOperation `json:"operations"`
}

var externalInsightsPathIDPattern = regexp.MustCompile(`/[0-9a-fA-F]{16,}|/[0-9]{4,}`)

func validCleanAnnotationText(s string, maxRunes int) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > maxRunes {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) && r != '\n' {
			return false
		}
	}
	return true
}

func (h *AddonHandler) enrichAPMExternalAliases(ctx context.Context, clusterID uint, nodes []apmTopologyNode) {
	if h == nil || h.db == nil || clusterID == 0 || len(nodes) == 0 {
		return
	}
	canonicals := make([]string, 0)
	for i := range nodes {
		if nodes[i].External && nodes[i].Name != "" {
			canonicals = append(canonicals, nodes[i].Name)
		}
	}
	if len(canonicals) == 0 {
		return
	}
	subCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	var rows []model.APMExternalEndpointAlias
	if err := h.db.WithContext(subCtx).
		Where("cluster_id = ? AND canonical_peer IN ?", clusterID, canonicals).
		Find(&rows).Error; err != nil || len(rows) == 0 {
		return
	}
	byCanonical := make(map[string]model.APMExternalEndpointAlias, len(rows))
	for _, r := range rows {
		byCanonical[r.CanonicalPeer] = r
	}
	for i := range nodes {
		if !nodes[i].External {
			continue
		}
		if hit, ok := byCanonical[nodes[i].Name]; ok {
			nodes[i].Alias = hit.Alias
			nodes[i].Remark = hit.Remark
		}
	}
}

// SaveTracingAPMExternalAlias persists or clears a team-shared business alias
// and remark for an external middleware or HTTP dependency node.
func (h *AddonHandler) SaveTracingAPMExternalAlias(c *gin.Context) {
	scope, ok := tracingRequestScope(c)
	if !ok {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	if h == nil || h.db == nil {
		tracingError(c, 503, "APM_STORAGE_UNAVAILABLE", "别名存储暂不可用")
		return
	}
	var req apmExternalAliasRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		tracingError(c, 400, "APM_INVALID_ALIAS", "请求参数格式无效")
		return
	}
	ns := strings.TrimSpace(req.Namespace)
	if ns == "" || !scope.allows(ns) {
		tracingError(c, 403, "APM_SCOPE_DENIED", "没有所选命名空间的操作权限")
		return
	}
	peer, ok := service.ParseExternalTopologyPeer(req.Canonical)
	if !ok {
		tracingError(c, 400, "APM_INVALID_PEER", "无效的外部依赖节点标识")
		return
	}
	alias := strings.TrimSpace(strings.ReplaceAll(req.Alias, "\n", " "))
	remark := strings.TrimSpace(req.Remark)
	if !validCleanAnnotationText(alias, 80) || !validCleanAnnotationText(remark, 300) {
		tracingError(c, 400, "APM_INVALID_ALIAS", "业务别名不超过 80 字，备注不超过 300 字，且不能包含控制字符")
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	actor := currentAPMUserID(c)
	if alias == "" && remark == "" {
		if err := h.db.WithContext(ctx).
			Where("cluster_id = ? AND canonical_peer = ?", clusterID, peer.Canonical).
			Delete(&model.APMExternalEndpointAlias{}).Error; err != nil {
			tracingError(c, 503, "APM_STORAGE_UNAVAILABLE", "清除外部节点别名失败")
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": gin.H{"canonical": peer.Canonical, "alias": "", "remark": ""}})
		return
	}

	record := model.APMExternalEndpointAlias{
		ClusterID:     clusterID,
		CanonicalPeer: peer.Canonical,
		Alias:         alias,
		Remark:        remark,
		UpdatedBy:     actor,
	}
	if err := h.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "cluster_id"}, {Name: "canonical_peer"}},
		DoUpdates: clause.AssignmentColumns([]string{"alias", "remark", "updated_by", "updated_at"}),
	}).Create(&record).Error; err != nil {
		tracingError(c, 503, "APM_STORAGE_UNAVAILABLE", "保存外部节点别名失败")
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": gin.H{
		"canonical": peer.Canonical,
		"alias":     alias,
		"remark":    remark,
	}})
}

// GetTracingAPMExternalInsights samples recent authorized traces from the top
// callers of an external dependency to reveal accessed db.name/queues/paths and
// top slow operations with one-click trace waterfall jump IDs.
func (h *AddonHandler) GetTracingAPMExternalInsights(c *gin.Context) {
	scope, ok := tracingRequestScope(c)
	if !ok {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	namespace := strings.TrimSpace(c.Query("namespace"))
	if namespace == "" || len(namespace) > 63 || !scope.allows(namespace) {
		tracingError(c, 403, "APM_SCOPE_DENIED", "没有所选命名空间的读取权限")
		return
	}
	peer, ok := service.ParseExternalTopologyPeer(c.Query("target"))
	if !ok {
		tracingError(c, 400, "APM_INVALID_PEER", "无效的外部依赖节点标识")
		return
	}
	start, err1 := time.Parse(time.RFC3339Nano, c.Query("start"))
	end, err2 := time.Parse(time.RFC3339Nano, c.Query("end"))
	if err1 != nil || err2 != nil || !end.After(start) || end.Sub(start) > 24*time.Hour {
		tracingError(c, 400, "APM_INVALID", "请选择不超过 24 小时的有效时间范围")
		return
	}

	rawCallers := strings.Split(c.Query("callers"), ",")
	callers := make([]string, 0, 3)
	seenCallers := make(map[string]bool)
	for _, item := range rawCallers {
		item = strings.TrimSpace(item)
		if item == "" || len(item) > 128 || seenCallers[item] {
			continue
		}
		seenCallers[item] = true
		callers = append(callers, item)
		if len(callers) >= 3 {
			break
		}
	}

	emptyResult := apmExternalInsightsResponse{
		Canonical:  peer.Canonical,
		Targets:    []apmExternalObservedTarget{},
		Operations: []apmExternalObservedOperation{},
	}
	if len(callers) == 0 {
		c.JSON(200, gin.H{"code": 0, "data": emptyResult})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 14*time.Second)
	defer cancel()
	configured, generation, err := h.loadTracingConnection(ctx, clusterID)
	if err != nil || configured == nil {
		c.JSON(200, gin.H{"code": 0, "data": emptyResult})
		return
	}
	connection, err := h.apmTraceConnection(ctx, clusterID, configured, "topology")
	if err != nil || connection == nil {
		c.JSON(200, gin.H{"code": 0, "data": emptyResult})
		return
	}
	executor, err := h.tracingExecutor(ctx, clusterID, *connection)
	if err != nil {
		c.JSON(200, gin.H{"code": 0, "data": emptyResult})
		return
	}
	defer executor.Close()

	compatKey := tempoCompatCacheKey{clusterID: clusterID, generation: generation, connection: *connection}
	access := service.TraceAccess{
		AllNamespaces: scope.AllNamespaces,
		Namespaces:    scope.Namespaces,
		Namespace:     namespace,
		ClusterUID:    executor.ClusterUID,
		DataScope:     connection.DataScope,
	}

	// Prefer recent 15m hot window for fast ingester sampling, falling back to full window when empty.
	searchStart := start
	if end.Sub(start) > 15*time.Minute {
		searchStart = end.Add(-15 * time.Minute)
	}

	type candidateRef struct {
		traceID string
		qWindow url.Values
	}
	var candMu sync.Mutex
	seenTraces := make(map[string]bool)
	candidates := make([]candidateRef, 0, 9)

	var searchWG sync.WaitGroup
	for _, caller := range callers {
		searchWG.Add(1)
		go func(callerSvc string) {
			defer searchWG.Done()
			emptyGroup := ""
			req := service.TraceSearchRequest{
				Namespace:     namespace,
				ServiceName:   peer.Canonical,
				ServiceGroup:  &emptyGroup,
				APMSignal:     "topology",
				CallerService: callerSvc,
				Start:         searchStart,
				End:           end,
				Limit:         3,
			}
			lCtx, stopL := context.WithTimeout(ctx, 5*time.Second)
			raw, query, _, lErr := h.executeTempoSearchLookup(lCtx, executor, *connection, compatKey, req)
			stopL()
			ids := []string{}
			if lErr == nil {
				ids, _, _ = service.ParseTempoSearchCandidates(raw, 3)
			}
			if len(ids) == 0 && searchStart.After(start) {
				req.Start = start
				fCtx, stopF := context.WithTimeout(ctx, 5*time.Second)
				raw2, query2, _, fErr := h.executeTempoSearchLookup(fCtx, executor, *connection, compatKey, req)
				stopF()
				if fErr == nil {
					ids, _, _ = service.ParseTempoSearchCandidates(raw2, 3)
					query = query2
				}
			}
			if len(ids) == 0 || query == nil {
				return
			}
			tw := url.Values{"start": query["start"], "end": query["end"]}
			candMu.Lock()
			for _, id := range ids {
				if !seenTraces[id] && len(candidates) < 9 {
					seenTraces[id] = true
					candidates = append(candidates, candidateRef{traceID: id, qWindow: tw})
				}
			}
			candMu.Unlock()
		}(caller)
	}
	searchWG.Wait()

	if len(candidates) == 0 {
		c.JSON(200, gin.H{"code": 0, "data": emptyResult})
		return
	}

	var tracesMu sync.Mutex
	authorizedTraces := make([]service.TraceDetail, 0, len(candidates))
	var fetchWG sync.WaitGroup
	for _, cand := range candidates {
		fetchWG.Add(1)
		go func(ref candidateRef) {
			defer fetchWG.Done()
			tCtx, stopT := context.WithTimeout(ctx, 6*time.Second)
			raw, fErr := tracingServiceGET(tCtx, executor, *connection, "api/traces/"+ref.traceID, ref.qWindow, service.TraceSearchCandidateMaxBytes)
			stopT()
			if fErr != nil || len(raw) > service.TraceSearchCandidateMaxBytes {
				return
			}
			detail, nErr := service.NormalizeTempoTrace(raw, ref.traceID, access)
			if nErr != nil {
				return
			}
			tracesMu.Lock()
			authorizedTraces = append(authorizedTraces, detail)
			tracesMu.Unlock()
		}(cand)
	}
	fetchWG.Wait()

	result := aggregateExternalPeerInsights(peer, namespace, authorizedTraces)
	c.JSON(200, gin.H{"code": 0, "data": result})
}

func spanStringAttr(attrs map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := attrs[k].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case int64:
			return strconv.FormatInt(v, 10)
		case float64:
			return strconv.FormatInt(int64(v), 10)
		}
	}
	return ""
}

func spanFailedStatus(span service.TraceSpan) bool {
	if span.Status == "error" {
		return true
	}
	for _, k := range []string{"http.response.status_code", "http.status_code"} {
		if code, err := strconv.Atoi(spanStringAttr(span.Attributes, k)); err == nil && code >= 400 {
			return true
		}
	}
	return false
}

func extractExternalSpanTargetAndOp(peer service.ExternalTopologyPeer, span service.TraceSpan) (targetKind, targetName, opLabel string) {
	attrs := span.Attributes
	switch peer.Category {
	case "database":
		dbName := spanStringAttr(attrs, "db.name", "db.namespace")
		if dbName != "" {
			targetKind, targetName = "database", dbName
		}
		dbOp := spanStringAttr(attrs, "db.operation", "db.operation.name")
		sqlTable := spanStringAttr(attrs, "db.sql.table", "db.collection.name")
		if dbOp != "" && sqlTable != "" {
			opLabel = dbOp + " " + sqlTable
		} else if dbOp != "" {
			opLabel = dbOp
		}
	case "cache":
		dbIdx := spanStringAttr(attrs, "db.redis.database_index", "db.name")
		if dbIdx != "" {
			targetKind, targetName = "database", "DB "+dbIdx
		}
		opLabel = spanStringAttr(attrs, "db.operation", "db.operation.name")
	case "messaging":
		dest := spanStringAttr(attrs, "messaging.destination.name", "messaging.destination", "messaging.rabbitmq.destination.routing_key")
		if dest != "" {
			targetKind, targetName = "destination", dest
		}
		msgOp := spanStringAttr(attrs, "messaging.operation", "messaging.operation.type")
		if msgOp != "" && dest != "" {
			opLabel = msgOp + " " + dest
		}
	case "storage":
		bucket := spanStringAttr(attrs, "aws.s3.bucket", "s3.bucket")
		if bucket != "" {
			targetKind, targetName = "bucket", bucket
		}
		opLabel = spanStringAttr(attrs, "rpc.method", "http.request.method", "http.method")
	case "search":
		path := sanitizeObservedHTTPPath(spanStringAttr(attrs, "url.path", "http.target"))
		if path != "" {
			targetKind, targetName = "index", path
		}
	default:
		path := sanitizeObservedHTTPPath(spanStringAttr(attrs, "url.path", "http.target"))
		if path == "" {
			if fullURL := spanStringAttr(attrs, "url.full", "http.url"); strings.Contains(fullURL, "://") {
				if parsed, err := url.Parse(fullURL); err == nil {
					path = sanitizeObservedHTTPPath(parsed.Path)
				}
			}
		}
		if path != "" {
			targetKind, targetName = "path", path
		}
		method := spanStringAttr(attrs, "http.request.method", "http.method")
		if method != "" && path != "" {
			opLabel = method + " " + path
		}
	}
	if opLabel == "" {
		// Sanitize span.Name (strip query parameters if any)
		name := strings.TrimSpace(span.Name)
		if qIdx := strings.Index(name, "?"); qIdx > 0 {
			name = name[:qIdx]
		}
		if len([]rune(name)) > 80 {
			r := []rune(name)
			name = string(r[:80]) + "…"
		}
		opLabel = name
	}
	if opLabel == "" {
		opLabel = "CALL"
	}
	return targetKind, targetName, opLabel
}

func sanitizeObservedHTTPPath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if qIdx := strings.IndexAny(p, "?#"); qIdx >= 0 {
		p = p[:qIdx]
	}
	if !strings.HasPrefix(p, "/") {
		return ""
	}
	p = externalInsightsPathIDPattern.ReplaceAllString(p, "/{id}")
	if len([]rune(p)) > 72 {
		r := []rune(p)
		p = string(r[:72]) + "…"
	}
	return p
}

func aggregateExternalPeerInsights(peer service.ExternalTopologyPeer, namespace string, traces []service.TraceDetail) apmExternalInsightsResponse {
	type targetAcc struct {
		name       string
		kind       string
		callCount  int
		errorCount int
		maxMs      float64
		services   map[string]bool
	}
	type opKey struct {
		serviceName string
		operation   string
		targetName  string
	}
	type opAcc struct {
		key           opKey
		sampleCount   int
		errorCount    int
		sumMs         float64
		maxMs         float64
		sampleTraceID string
		sampleSpanID  string
		sampleFailed  bool
	}

	targetsMap := make(map[string]*targetAcc)
	opsMap := make(map[opKey]*opAcc)
	matchedSpans := 0

	for _, tr := range traces {
		for _, sp := range tr.Spans {
			if sp.ResourceAttributes["k8s.namespace.name"] != namespace {
				continue
			}
			spPeer, ok := service.ExtractSpanExternalPeer(sp)
			if !ok || spPeer.Canonical != peer.Canonical {
				continue
			}
			matchedSpans++
			durNs, _ := strconv.ParseInt(sp.DurationNs, 10, 64)
			durMs := math.Round(float64(max(int64(0), durNs))/1e4) / 100.0 // 0.01ms precision
			failed := spanFailedStatus(sp)
			svcName := strings.TrimSpace(sp.ServiceName)
			if svcName == "" {
				svcName, _ = sp.ResourceAttributes["service.name"].(string)
			}

			tKind, tName, opLabel := extractExternalSpanTargetAndOp(peer, sp)
			if tName != "" {
				ta := targetsMap[tName]
				if ta == nil {
					ta = &targetAcc{name: tName, kind: tKind, services: make(map[string]bool)}
					targetsMap[tName] = ta
				}
				ta.callCount++
				if failed {
					ta.errorCount++
				}
				if durMs > ta.maxMs {
					ta.maxMs = durMs
				}
				if svcName != "" {
					ta.services[svcName] = true
				}
			}

			okKey := opKey{serviceName: svcName, operation: opLabel, targetName: tName}
			oa := opsMap[okKey]
			if oa == nil {
				oa = &opAcc{
					key:           okKey,
					maxMs:         durMs,
					sampleTraceID: tr.TraceID,
					sampleSpanID:  sp.SpanID,
					sampleFailed:  failed,
				}
				opsMap[okKey] = oa
			}
			oa.sampleCount++
			oa.sumMs += durMs
			if failed {
				oa.errorCount++
			}
			// Prefer a failing span first, otherwise the slowest span!
			if (failed && !oa.sampleFailed) || (failed == oa.sampleFailed && durMs >= oa.maxMs) {
				oa.sampleTraceID = tr.TraceID
				oa.sampleSpanID = sp.SpanID
				oa.sampleFailed = failed
			}
			if durMs > oa.maxMs {
				oa.maxMs = durMs
			}
		}
	}

	targets := make([]apmExternalObservedTarget, 0, len(targetsMap))
	for _, ta := range targetsMap {
		svcs := make([]string, 0, len(ta.services))
		for s := range ta.services {
			svcs = append(svcs, s)
		}
		slices.Sort(svcs)
		targets = append(targets, apmExternalObservedTarget{
			Name:       ta.name,
			Kind:       ta.kind,
			CallCount:  ta.callCount,
			ErrorCount: ta.errorCount,
			MaxMs:      ta.maxMs,
			Services:   svcs,
		})
	}
	slices.SortFunc(targets, func(a, b apmExternalObservedTarget) int {
		if n := cmp.Compare(b.ErrorCount, a.ErrorCount); n != 0 {
			return n
		}
		if n := cmp.Compare(b.CallCount, a.CallCount); n != 0 {
			return n
		}
		return cmp.Compare(a.Name, b.Name)
	})
	if len(targets) > 12 {
		targets = targets[:12]
	}

	ops := make([]apmExternalObservedOperation, 0, len(opsMap))
	for _, oa := range opsMap {
		avg := 0.0
		if oa.sampleCount > 0 {
			avg = math.Round((oa.sumMs/float64(oa.sampleCount))*100) / 100
		}
		ops = append(ops, apmExternalObservedOperation{
			ServiceName:   oa.key.serviceName,
			Operation:     oa.key.operation,
			TargetName:    oa.key.targetName,
			SampleCount:   oa.sampleCount,
			ErrorCount:    oa.errorCount,
			AvgMs:         avg,
			MaxMs:         oa.maxMs,
			SampleTraceID: oa.sampleTraceID,
			SampleSpanID:  oa.sampleSpanID,
		})
	}
	slices.SortFunc(ops, func(a, b apmExternalObservedOperation) int {
		if n := cmp.Compare(b.ErrorCount, a.ErrorCount); n != 0 {
			return n
		}
		if n := cmp.Compare(b.MaxMs, a.MaxMs); n != 0 {
			return n
		}
		return cmp.Compare(b.SampleCount, a.SampleCount)
	})
	if len(ops) > 8 {
		ops = ops[:8]
	}

	return apmExternalInsightsResponse{
		Canonical:     peer.Canonical,
		SampledTraces: len(traces),
		MatchedSpans:  matchedSpans,
		Targets:       targets,
		Operations:    ops,
	}
}
