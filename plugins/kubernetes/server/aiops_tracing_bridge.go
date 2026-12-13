package server

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/common/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"golang.org/x/sync/errgroup"
)

var _ service.AIOpsTracingBridge = (*AddonHandler)(nil)

func derefFloat(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func toAIOpsRow(r apmRow) service.AIOpsAPMRow {
	return service.AIOpsAPMRow{
		Name:             r.Name,
		ServiceNamespace: r.ServiceNamespace,
		Requests:         derefFloat(r.Requests),
		FailedRequests:   derefFloat(r.FailedRequests),
		RPM:              derefFloat(r.RPM),
		ErrorRate:        derefFloat(r.ErrorRate),
		SuccessRate:      derefFloat(r.SuccessRate),
		AvgMs:            r.AvgMs,
		P95Ms:            r.P95Ms,
		Apdex:            r.Apdex,
	}
}

func toAIOpsNode(n apmTopologyNode) service.AIOpsAPMNode {
	out := service.AIOpsAPMNode{
		Name:              n.Name,
		ServiceNamespace:  n.ServiceNamespace,
		DisplayName:       n.DisplayName,
		Alias:             n.Alias,
		Remark:            n.Remark,
		BrowserEntry:      n.BrowserEntry,
		External:          n.External,
		MiddlewareType:    n.MiddlewareType,
		Category:          n.Category,
		Host:              n.Host,
		Port:              n.Port,
		Endpoint:          n.Endpoint,
		ResolvedIP:        n.ResolvedIP,
		KubernetesService: n.KubernetesService,
		Requests:          derefFloat(n.Requests),
		FailedRequests:    derefFloat(n.FailedRequests),
		RPM:               derefFloat(n.RPM),
		ErrorRate:         derefFloat(n.ErrorRate),
		AvgMs:             n.AvgMs,
		P95Ms:             n.P95Ms,
		Apdex:             n.Apdex,
	}
	if n.LinkedHost != nil {
		out.LinkedHost = &service.AIOpsAPMLinkedHost{
			ID:          n.LinkedHost.ID,
			Name:        n.LinkedHost.Name,
			IP:          n.LinkedHost.IP,
			Online:      n.LinkedHost.Online,
			CPUUsage:    n.LinkedHost.CPUUsage,
			MemoryUsage: n.LinkedHost.MemoryUsage,
			DiskUsage:   n.LinkedHost.DiskUsage,
			CanView:     n.LinkedHost.CanView,
		}
	}
	for _, db := range n.LinkedDatabases {
		out.LinkedDatabases = append(out.LinkedDatabases, service.AIOpsAPMLinkedDB{
			ID:      db.ID,
			Name:    db.Name,
			DBType:  db.DBType,
			Host:    db.Host,
			Port:    db.Port,
			Status:  db.Status,
			CanView: db.CanView,
		})
	}
	for _, mon := range n.LinkedMonitors {
		out.LinkedMonitors = append(out.LinkedMonitors, service.AIOpsAPMLinkedMonitor{
			ID:           mon.ID,
			Name:         mon.Name,
			Type:         mon.Type,
			Status:       mon.Status,
			ResponseTime: mon.ResponseTime,
		})
	}
	return out
}

func (h *AddonHandler) AllowedTracingNamespaces(ctx context.Context, clusterID, userID uint) (bool, []string, error) {
	if h == nil || clusterID == 0 || userID == 0 {
		return false, nil, errors.New("tracing bridge unavailable")
	}
	scope, err := h.resolveLoggingAccess(ctx, clusterID, userID)
	if err != nil {
		return false, nil, err
	}
	return scope.AllNamespaces, append([]string(nil), scope.Namespaces...), nil
}

func (h *AddonHandler) CollectNamespaceAPMSnapshot(
	ctx context.Context,
	clusterID, userID uint,
	namespace, focusService, focusGroup string,
	start, end time.Time,
) (service.AIOpsAPMSnapshot, error) {
	var snap service.AIOpsAPMSnapshot
	if h == nil || clusterID == 0 || userID == 0 {
		return snap, errors.New("tracing bridge unavailable")
	}
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		return snap, errors.New("missing namespace")
	}
	if !end.After(start) {
		end = time.Now()
		start = end.Add(-45 * time.Minute)
	}
	if end.Sub(start) > 24*time.Hour {
		start = end.Add(-24 * time.Hour)
	}

	subCtx, cancel := context.WithTimeout(ctx, 4500*time.Millisecond)
	defer cancel()

	scope, err := h.resolveLoggingAccess(subCtx, clusterID, userID)
	if err != nil {
		return snap, err
	}
	if !scope.allows(ns) {
		return snap, service.ErrClusterAccessDenied
	}
	clusterUID, err := h.apmClusterUID(subCtx, clusterID, scope)
	if err != nil {
		return snap, err
	}

	if conn, gen, cErr := h.loadTracingConnection(subCtx, clusterID); cErr == nil && conn != nil {
		st := h.tracingStatus(subCtx, clusterID, conn, gen, scope)
		snap.TraceReady = st.Capabilities.TraceByID && st.Capabilities.Search
	}

	evalTime := end.Format(time.RFC3339Nano)
	window := end.Sub(start)
	topoQ := apmQuery{view: "topology", clusterUID: clusterUID, namespace: ns, start: start, end: end, depth: 2}

	var (
		coverage       apmCoverage
		internalSeries []model.SampleStream
		externalSeries []model.SampleStream
		serviceRows    []apmRow
		browserRows    []apmRow
		endpointRows   []apmRow
		instanceRows   []apmRow
	)

	group, gctx := errgroup.WithContext(subCtx)
	group.Go(func() error {
		svcQ := apmQuery{view: "services", clusterUID: clusterUID, namespace: ns, start: start, end: end, sort: "rpm", order: "desc"}
		cov, cErr := svcQ.scrapeCoverage(gctx)
		if cErr == nil {
			coverage = cov
		}
		if series, sErr := apmPrometheus(gctx, "query", url.Values{"query": {svcQ.expression(window)}, "time": {evalTime}}); sErr == nil {
			serviceRows = svcQ.rows(series)
		}
		return nil
	})
	group.Go(func() error {
		if series, tErr := apmPrometheus(gctx, "query", url.Values{"query": {topoQ.topologyExpression()}, "time": {evalTime}}); tErr == nil {
			internalSeries = series
		}
		return nil
	})
	group.Go(func() error {
		if series, eErr := apmPrometheus(gctx, "query", url.Values{"query": {topoQ.externalTopologyExpression()}, "time": {evalTime}}); eErr == nil {
			externalSeries = series
		}
		return nil
	})
	group.Go(func() error {
		brQ := apmQuery{view: "browser-services", clusterUID: clusterUID, namespace: ns, start: start, end: end, sort: "rpm", order: "desc"}
		if series, bErr := apmPrometheus(gctx, "query", url.Values{"query": {brQ.expression(window)}, "time": {evalTime}}); bErr == nil {
			browserRows = brQ.rows(series)
		}
		return nil
	})
	if strings.TrimSpace(focusService) != "" {
		fSvc := strings.TrimSpace(focusService)
		fGrp := strings.TrimSpace(focusGroup)
		group.Go(func() error {
			epQ := apmQuery{view: "endpoints", clusterUID: clusterUID, namespace: ns, service: fSvc, serviceGroup: fGrp, start: start, end: end, sort: "avgMs", order: "desc"}
			if series, epErr := apmPrometheus(gctx, "query", url.Values{"query": {epQ.expression(window)}, "time": {evalTime}}); epErr == nil {
				endpointRows = epQ.rows(series)
			}
			return nil
		})
		group.Go(func() error {
			inQ := apmQuery{view: "instances", clusterUID: clusterUID, namespace: ns, service: fSvc, serviceGroup: fGrp, start: start, end: end, sort: "avgMs", order: "desc"}
			if series, inErr := apmPrometheus(gctx, "query", url.Values{"query": {inQ.expression(window)}, "time": {evalTime}}); inErr == nil {
				instanceRows = inQ.rows(series)
			}
			return nil
		})
	}
	_ = group.Wait()

	snap.Coverage = coverage.State
	if snap.Coverage == "" {
		snap.Coverage = "empty"
	}
	snap.Warning = coverage.Warning

	for _, r := range serviceRows {
		snap.Services = append(snap.Services, toAIOpsRow(r))
	}
	for _, r := range endpointRows {
		snap.Endpoints = append(snap.Endpoints, toAIOpsRow(r))
	}
	for _, r := range instanceRows {
		snap.Instances = append(snap.Instances, toAIOpsRow(r))
	}

	combined := make([]model.SampleStream, 0, len(internalSeries)+len(externalSeries))
	combined = append(combined, internalSeries...)
	combined = append(combined, externalSeries...)
	edges := topoQ.topologyEdges(combined)
	services := apmTopologyServices(edges)
	// Also include standalone services from serviceRows even if they have no client->server edges
	seenSvc := make(map[apmTopologyService]bool, len(services))
	for _, s := range services {
		seenSvc[s] = true
	}
	for _, r := range serviceRows {
		id := apmTopologyService{Name: r.Name, ServiceNamespace: r.ServiceNamespace}
		if !seenSvc[id] {
			seenSvc[id] = true
			services = append(services, id)
		}
	}

	nodes := buildAPMTopologyNodes(services, serviceRows, browserRows)
	populateExternalNodeTelemetry(nodes, edges)
	h.resolveExternalServiceEndpoints(subCtx, clusterID, userID, ns, nodes)
	h.enrichAPMExternalAliases(subCtx, clusterID, nodes)
	h.enrichAPMExternalAssets(subCtx, userID, nodes)

	if snap.Coverage == "empty" && (len(serviceRows) > 0 || len(edges) > 0) {
		snap.Coverage = "observed"
	}

	for _, n := range nodes {
		snap.Nodes = append(snap.Nodes, toAIOpsNode(n))
	}
	for _, e := range edges {
		snap.Edges = append(snap.Edges, service.AIOpsAPMEdge{
			SourceName:      e.Source.Name,
			SourceNamespace: e.Source.ServiceNamespace,
			TargetName:      e.Target.Name,
			TargetNamespace: e.Target.ServiceNamespace,
			ConnectionType:  e.ConnectionType,
			Requests:        e.Requests,
			FailedRequests:  e.FailedRequests,
			RPM:             e.RPM,
			ErrorRate:       e.ErrorRate,
			AvgMs:           e.AvgMs,
			P95Ms:           e.P95Ms,
		})
	}
	return snap, nil
}

func (h *AddonHandler) FetchTraceCriticalPath(
	ctx context.Context,
	clusterID, userID uint,
	namespace, traceID, focusSpanID string,
	start, end time.Time,
) (service.CompressedTraceDigest, error) {
	var empty service.CompressedTraceDigest
	tid := strings.ToLower(strings.TrimSpace(traceID))
	if !service.ValidTraceID(tid) {
		return empty, errors.New("无效的 32 位十六进制 Trace ID")
	}
	subCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	scope, err := h.resolveLoggingAccess(subCtx, clusterID, userID)
	if err != nil {
		return empty, err
	}
	ns := strings.TrimSpace(namespace)
	if ns != "" && !scope.allows(ns) {
		return empty, service.ErrClusterAccessDenied
	}

	configured, _, err := h.loadTracingConnection(subCtx, clusterID)
	if err != nil || configured == nil {
		return empty, errors.New("当前集群尚未绑定 Tempo 链路追踪数据源")
	}
	executor, err := h.tracingExecutor(subCtx, clusterID, *configured)
	if err != nil {
		return empty, err
	}
	defer executor.Close()

	if !end.After(start) {
		end = time.Now()
		start = end.Add(-6 * time.Hour)
	}
	endSec := end.Unix()
	if end.Nanosecond() > 0 {
		endSec++
	}
	q := url.Values{
		"start": {strconv.FormatInt(start.Unix(), 10)},
		"end":   {strconv.FormatInt(endSec, 10)},
	}

	raw, fErr := tracingServiceGET(subCtx, executor, *configured, "api/traces/"+tid, q, service.TraceMaxBytes)
	if fErr != nil {
		// Try APM shared topology Tempo signal if separate
		if altConn, altErr := h.apmTraceConnection(subCtx, clusterID, configured, "topology"); altErr == nil && altConn != nil && *altConn != *configured {
			if altExec, e2 := h.tracingExecutor(subCtx, clusterID, *altConn); e2 == nil {
				defer altExec.Close()
				raw2, fErr2 := tracingServiceGET(subCtx, altExec, *altConn, "api/traces/"+tid, q, service.TraceMaxBytes)
				if fErr2 == nil {
					access := service.TraceAccess{
						AllNamespaces: scope.AllNamespaces,
						Namespaces:    scope.Namespaces,
						Namespace:     ns,
						ClusterUID:    altExec.ClusterUID,
						DataScope:     altConn.DataScope,
					}
					detail, nErr := service.NormalizeTempoTrace(raw2, tid, access)
					if nErr != nil {
						return empty, nErr
					}
					return service.CompressTraceCriticalPath(detail, focusSpanID), nil
				}
			}
		}
		return empty, fErr
	}

	access := service.TraceAccess{
		AllNamespaces: scope.AllNamespaces,
		Namespaces:    scope.Namespaces,
		Namespace:     ns,
		ClusterUID:    executor.ClusterUID,
		DataScope:     configured.DataScope,
	}
	detail, nErr := service.NormalizeTempoTrace(raw, tid, access)
	if nErr != nil {
		return empty, nErr
	}
	return service.CompressTraceCriticalPath(detail, focusSpanID), nil
}

func (h *AddonHandler) SampleRepresentativeTraces(
	ctx context.Context,
	clusterID, userID uint,
	req service.AIOpsTraceSampleRequest,
) ([]service.CompressedTraceDigest, error) {
	ns := strings.TrimSpace(req.Namespace)
	if ns == "" {
		return nil, errors.New("missing namespace")
	}
	subCtx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()

	scope, err := h.resolveLoggingAccess(subCtx, clusterID, userID)
	if err != nil {
		return nil, err
	}
	if !scope.allows(ns) {
		return nil, service.ErrClusterAccessDenied
	}

	configured, generation, err := h.loadTracingConnection(subCtx, clusterID)
	if err != nil || configured == nil {
		return nil, errors.New("当前集群未接入 Tempo 链路数据源")
	}

	apmSignal := ""
	targetSvc := strings.TrimSpace(req.ServiceName)
	callerSvc := strings.TrimSpace(req.CallerService)
	var svcGroupPtr *string
	if strings.TrimSpace(req.ExternalPeer) != "" && callerSvc != "" {
		apmSignal = "topology"
		targetSvc = strings.TrimSpace(req.ExternalPeer)
		emptyGrp := ""
		svcGroupPtr = &emptyGrp
	} else if callerSvc != "" && targetSvc != "" && callerSvc != targetSvc {
		apmSignal = "topology"
		grp := strings.TrimSpace(req.ServiceNamespace)
		svcGroupPtr = &grp
	} else if strings.TrimSpace(req.Endpoint) != "" && targetSvc != "" {
		grp := strings.TrimSpace(req.ServiceNamespace)
		svcGroupPtr = &grp
	}

	conn, err := h.apmTraceConnection(subCtx, clusterID, configured, apmSignal)
	if err != nil || conn == nil {
		return nil, errors.New("Tempo 查询通道未就绪")
	}
	executor, err := h.tracingExecutor(subCtx, clusterID, *conn)
	if err != nil {
		return nil, err
	}
	defer executor.Close()

	start, end := req.Start, req.End
	if !end.After(start) {
		end = time.Now()
		start = end.Add(-45 * time.Minute)
	}
	if end.Sub(start) > 24*time.Hour {
		start = end.Add(-24 * time.Hour)
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 2
	}
	if limit > 5 {
		limit = 5
	}

	searchReq := service.TraceSearchRequest{
		Namespace:     ns,
		ServiceName:   targetSvc,
		ServiceGroup:  svcGroupPtr,
		Endpoint:      strings.TrimSpace(req.Endpoint),
		APMSignal:     apmSignal,
		CallerService: callerSvc,
		ErrorOnly:     req.ErrorOnly,
		Start:         start,
		End:           end,
		Limit:         min(service.TraceSearchMaxResults, limit*3),
	}
	if req.MinDurationMs > 0 {
		minNs := int64(req.MinDurationMs * 1e6)
		searchReq.MinDurationNs = &minNs
	}

	compatKey := tempoCompatCacheKey{clusterID: clusterID, generation: generation, connection: *conn}
	raw, qValues, _, lErr := h.executeTempoSearchLookup(subCtx, executor, *conn, compatKey, searchReq)
	if lErr != nil || qValues == nil {
		return nil, lErr
	}
	ids, _, pErr := service.ParseTempoSearchCandidates(raw, min(service.TraceSearchMaxResults, limit*2))
	if pErr != nil || len(ids) == 0 {
		return nil, pErr
	}

	access := service.TraceAccess{
		AllNamespaces: scope.AllNamespaces,
		Namespaces:    scope.Namespaces,
		Namespace:     ns,
		ClusterUID:    executor.ClusterUID,
		DataScope:     conn.DataScope,
	}
	tw := url.Values{"start": qValues["start"], "end": qValues["end"]}

	var mu sync.Mutex
	var digests []service.CompressedTraceDigest
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(tid string) {
			defer wg.Done()
			tCtx, stopT := context.WithTimeout(subCtx, 3500*time.Millisecond)
			trRaw, fErr := tracingServiceGET(tCtx, executor, *conn, "api/traces/"+tid, tw, service.TraceSearchCandidateMaxBytes)
			stopT()
			if fErr != nil {
				return
			}
			detail, nErr := service.NormalizeTempoTrace(trRaw, tid, access)
			if nErr != nil {
				return
			}
			if searchReq.MinDurationNs != nil {
				if dNs, err := strconv.ParseInt(detail.DurationNs, 10, 64); err == nil && dNs < *searchReq.MinDurationNs {
					return
				}
			}
			comp := service.CompressTraceCriticalPath(detail, "")
			if searchReq.ErrorOnly && comp.ErrorSpanCount == 0 {
				return
			}
			mu.Lock()
			if len(digests) < limit {
				digests = append(digests, comp)
			}
			mu.Unlock()
		}(id)
	}
	wg.Wait()
	return digests, nil
}

func (h *AddonHandler) SampleExternalPeerInsights(
	ctx context.Context,
	clusterID, userID uint,
	namespace, canonicalPeer string,
	callers []string,
	start, end time.Time,
) (service.AIOpsExternalInsights, error) {
	var out service.AIOpsExternalInsights
	peer, ok := service.ParseExternalTopologyPeer(strings.TrimSpace(canonicalPeer))
	if !ok || namespace == "" || len(callers) == 0 {
		return out, errors.New("invalid external peer insight params")
	}
	out.Canonical = peer.Canonical

	subCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	scope, err := h.resolveLoggingAccess(subCtx, clusterID, userID)
	if err != nil || !scope.allows(namespace) {
		return out, service.ErrClusterAccessDenied
	}
	configured, generation, err := h.loadTracingConnection(subCtx, clusterID)
	if err != nil || configured == nil {
		return out, nil
	}
	conn, err := h.apmTraceConnection(subCtx, clusterID, configured, "topology")
	if err != nil || conn == nil {
		return out, nil
	}
	executor, err := h.tracingExecutor(subCtx, clusterID, *conn)
	if err != nil {
		return out, nil
	}
	defer executor.Close()

	if !end.After(start) {
		end = time.Now()
		start = end.Add(-45 * time.Minute)
	}
	searchStart := start
	if end.Sub(start) > 15*time.Minute {
		searchStart = end.Add(-15 * time.Minute)
	}

	compatKey := tempoCompatCacheKey{clusterID: clusterID, generation: generation, connection: *conn}
	access := service.TraceAccess{
		AllNamespaces: scope.AllNamespaces,
		Namespaces:    scope.Namespaces,
		Namespace:     namespace,
		ClusterUID:    executor.ClusterUID,
		DataScope:     conn.DataScope,
	}

	type candRef struct {
		traceID string
		tw      url.Values
	}
	var candMu sync.Mutex
	seen := map[string]bool{}
	var cands []candRef

	if len(callers) > 3 {
		callers = callers[:3]
	}
	var swg sync.WaitGroup
	for _, caller := range callers {
		caller = strings.TrimSpace(caller)
		if caller == "" {
			continue
		}
		swg.Add(1)
		go func(cSvc string) {
			defer swg.Done()
			emptyGroup := ""
			req := service.TraceSearchRequest{
				Namespace:     namespace,
				ServiceName:   peer.Canonical,
				ServiceGroup:  &emptyGroup,
				APMSignal:     "topology",
				CallerService: cSvc,
				Start:         searchStart,
				End:           end,
				Limit:         2,
			}
			raw, q, _, lErr := h.executeTempoSearchLookup(subCtx, executor, *conn, compatKey, req)
			var ids []string
			if lErr == nil {
				ids, _, _ = service.ParseTempoSearchCandidates(raw, 2)
			}
			if len(ids) == 0 && searchStart.After(start) {
				req.Start = start
				if raw2, q2, _, lErr2 := h.executeTempoSearchLookup(subCtx, executor, *conn, compatKey, req); lErr2 == nil {
					ids, _, _ = service.ParseTempoSearchCandidates(raw2, 2)
					q = q2
				}
			}
			if len(ids) == 0 || q == nil {
				return
			}
			tw := url.Values{"start": q["start"], "end": q["end"]}
			candMu.Lock()
			for _, id := range ids {
				if !seen[id] && len(cands) < 6 {
					seen[id] = true
					cands = append(cands, candRef{traceID: id, tw: tw})
				}
			}
			candMu.Unlock()
		}(caller)
	}
	swg.Wait()

	if len(cands) == 0 {
		return out, nil
	}

	var trMu sync.Mutex
	var traces []service.TraceDetail
	var fwg sync.WaitGroup
	for _, c := range cands {
		fwg.Add(1)
		go func(ref candRef) {
			defer fwg.Done()
			tCtx, stopT := context.WithTimeout(subCtx, 3500*time.Millisecond)
			raw, fErr := tracingServiceGET(tCtx, executor, *conn, "api/traces/"+ref.traceID, ref.tw, service.TraceSearchCandidateMaxBytes)
			stopT()
			if fErr != nil {
				return
			}
			detail, nErr := service.NormalizeTempoTrace(raw, ref.traceID, access)
			if nErr != nil {
				return
			}
			trMu.Lock()
			traces = append(traces, detail)
			trMu.Unlock()
		}(c)
	}
	fwg.Wait()

	agg := aggregateExternalPeerInsights(peer, namespace, traces)
	out.SampledTraces = agg.SampledTraces
	out.MatchedSpans = agg.MatchedSpans
	for _, t := range agg.Targets {
		out.Targets = append(out.Targets, service.AIOpsExternalTargetInsight{
			Name:       t.Name,
			Kind:       t.Kind,
			CallCount:  t.CallCount,
			ErrorCount: t.ErrorCount,
			MaxMs:      t.MaxMs,
			Services:   t.Services,
		})
	}
	for _, op := range agg.Operations {
		out.Operations = append(out.Operations, service.AIOpsExternalOpInsight{
			ServiceName:   op.ServiceName,
			Operation:     op.Operation,
			TargetName:    op.TargetName,
			SampleCount:   op.SampleCount,
			ErrorCount:    op.ErrorCount,
			AvgMs:         op.AvgMs,
			MaxMs:         op.MaxMs,
			SampleTraceID: op.SampleTraceID,
			SampleSpanID:  op.SampleSpanID,
		})
	}
	return out, nil
}
