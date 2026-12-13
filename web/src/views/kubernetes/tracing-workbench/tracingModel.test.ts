import { describe, expect, it } from 'vitest'
import type { TraceResult, TraceSpan } from '@/api/kubernetesTracing'
import { associatedLogQuery, findDownstreamServerSpan, formatDuration, isBrowserTraceSpan, isSpanHttpAnomaly, parseTracingRoute, spanFieldPattern, spanGeometry, spanHttpStatusCode, summarizeTraceLogEmptyReason, traceFieldPattern, traceTreeRows, tracingLocation, validateTracingQuery, validTraceId, validateTracingSearch, tracingSearchParams } from './tracingModel'

const traceId = '863ac2e631d154f8928f12fafca6076f'
const span = (id: string, parent = ''): TraceSpan => ({ spanId: id, parentSpanId: parent, serviceName: 'api', name: id, kind: 'server', status: 'ok', startTime: '2026-10-17T16:44:25.740Z', durationNs: '7940000', offsetNs: '0', attributes: {}, resourceAttributes: {}, events: [] })
const context = { namespace: 'apps', pod: 'api-123', container: 'app', traceId, spanId: '0000000000000001', start: '2026-10-17T16:44:23.740Z', end: '2026-10-17T16:44:27.748Z' }
const root = { ...span(context.spanId), logsContext: context }
const trace: TraceResult = { traceId, startTime: root.startTime, durationNs: root.durationNs, spanCount: 1, serviceCount: 1, rootSpanIds: [root.spanId], spans: [root], warnings: [] }

describe('trace route and query safety', () => {
  it('restores search criteria and keeps zero durations in URL and API payload', () => {
    const parsed = parseTracingRoute({ clusterId: '4', mode: 'search', namespace: 'apps', serviceName: 'orders', minDurationMs: '0', maxDurationMs: '250.25', errorOnly: 'true', start: context.start, end: context.end })
    expect(validateTracingSearch(parsed)).toBe('')
    expect(parseTracingRoute(tracingLocation(parsed).query)).toEqual(parsed)
    expect(tracingSearchParams(parsed)).toMatchObject({ namespace: 'apps', serviceName: 'orders', minDurationMs: 0, maxDurationMs: 250.25, errorOnly: true, limit: 20 })
  })
  it('requires a namespace and bounded valid duration ranges for search', () => {
    const parsed = parseTracingRoute({ mode: 'search', namespace: 'apps', start: context.start, end: context.end })
    expect(validateTracingSearch({ ...parsed, namespace: '' })).toContain('命名空间')
    expect(validateTracingSearch({ ...parsed, start: '2026-10-15T00:00:00Z' })).toContain('24 小时')
    expect(validateTracingSearch({ ...parsed, minDurationMs: '0.0000001' })).toContain('6 位')
    expect(validateTracingSearch({ ...parsed, minDurationMs: '30', maxDurationMs: '20' })).toContain('最大耗时')
    expect(validateTracingSearch({ ...parsed, minDurationMs: '-1' })).toContain('非负')
  })
  it('accepts complete nonzero IDs only', () => {
    expect(validTraceId(traceId)).toBe(true)
    expect(validTraceId(traceId.toUpperCase())).toBe(true)
    for (const value of ['0'.repeat(32), 'a'.repeat(16), `${traceId}0`, 'x'.repeat(32)]) expect(validTraceId(value)).toBe(false)
  })
  it('normalizes route values and rejects repeated and untrusted scope inputs', () => {
    const parsed = parseTracingRoute({ clusterId: ['4', '5'], namespace: '../other', traceId: traceId.toUpperCase(), spanId: 'invalid', start: 'invalid', end: 'invalid', from: 'https://evil.invalid' }, Date.UTC(2026, 9, 18))
    expect(parsed).toMatchObject({ clusterId: 0, namespace: '', traceId, spanId: '', from: '', start: '2026-10-17T23:45:00.000Z', end: '2026-10-18T00:00:00.000Z' })
  })
  it('preserves explicit cluster, namespace, selected span and fixed time in shared links', () => {
    const original = parseTracingRoute({ clusterId: '4', namespace: 'apps', traceId, spanId: root.spanId, start: context.start, end: context.end, from: 'logging' })
    expect(parseTracingRoute(tracingLocation(original).query)).toEqual(original)
  })
  it('round-trips an APM entity without applying it to trace searches or a service overview', () => {
    const query = { clusterId: '4', namespace: 'apps', start: context.start, end: context.end, mode: 'services', serviceName: 'orders', serviceNamespace: 'dev', apmView: 'endpoints', apmEntity: 'GET /orders/{id}' }
    const original = parseTracingRoute(query)
    expect(original).toMatchObject({ apmView: 'endpoints', apmEntity: 'GET /orders/{id}', endpoint: '' })
    expect(tracingLocation(original).query).toEqual(query)
    expect(parseTracingRoute({ ...query, mode: 'search' })).toMatchObject({ apmView: 'service', apmEntity: '', endpoint: '' })
    expect(parseTracingRoute({ ...query, serviceName: '' })).toMatchObject({ apmView: 'endpoints', apmEntity: '' })
  })
  it('rejects inverted, invalid and excessive time ranges before requests', () => {
    expect(validateTracingQuery(traceId, context.start, context.end)).toBe('')
    expect(validateTracingQuery(traceId, context.end, context.start)).toContain('结束时间')
    expect(validateTracingQuery(traceId, '', context.end)).toContain('有效')
    expect(validateTracingQuery(traceId, '2026-10-01', '2026-10-09')).toContain('7 天')
  })
})

describe('call tree and timing', () => {
  it('orders children under parents without dropping orphan spans', () => {
    expect(traceTreeRows([span('child', 'root'), span('root'), span('orphan', 'missing')]).map(row => [row.span.spanId, row.depth])).toEqual([['root', 0], ['child', 1], ['orphan', 0]])
  })
  it('collapsing a branch hides descendants, rather than restoring them as orphan roots', () => {
    expect(traceTreeRows([span('root'), span('child', 'root'), span('grandchild', 'child')], new Set(['root'])).map(row => row.span.spanId)).toEqual(['root'])
  })
  it('handles malformed cycles and deep chains without recursion or repeated rows', () => {
    expect(traceTreeRows([span('a', 'b'), span('b', 'a')])).toHaveLength(2)
    expect(traceTreeRows(Array.from({ length: 5000 }, (_, index) => span(String(index), index ? String(index - 1) : '')))).toHaveLength(5000)
  })
  it('computes geometry from nanosecond strings without converting epoch timestamps', () => {
    expect(spanGeometry({ offsetNs: '900719925474099300', durationNs: '900719925474099300' }, '3602879701896397200')).toEqual({ left: 25, width: 25 })
    expect(spanGeometry({ offsetNs: '9', durationNs: '8' }, '10')).toEqual({ left: 90, width: 10 })
    expect(spanGeometry({ offsetNs: '5', durationNs: '1' }, '0')).toEqual({ left: 0, width: 0.5 })
    expect(formatDuration('573760')).toBe('573.76 μs')
  })
})

describe('controlled trace-to-log queries', () => {
  it('binds selected span IDs, pod, container and server-provided fixed time', () => {
    expect(associatedLogQuery(trace, root, false, 'apps')).toMatchObject({ scope: 'container', namespace: 'apps', pod: 'api-123', container: 'app', keywords: [traceFieldPattern(traceId), spanFieldPattern(root.spanId)], keywordMode: 'regex', keywordMatch: 'all', start: context.start, end: context.end })
  })
  it('whole-trace mode removes pod and span restrictions but keeps a single verified namespace', () => {
    const query = associatedLogQuery(trace, root, true)!
    expect(query).toMatchObject({ scope: 'namespace', namespace: 'apps', keywords: [traceFieldPattern(traceId)], start: context.start, end: context.end })
    expect(query).not.toHaveProperty('pod')
    expect(query).not.toHaveProperty('container')
  })
  it('follows a cross-namespace span without widening to all namespaces', () => {
    const cross = { ...root, logsContext: { ...context, namespace: 'payments' } }
    expect(associatedLogQuery(trace, cross, false, 'apps')?.namespace).toBe('payments')
  })
  it('does not infer log scope when verified context is missing', () => {
    expect(associatedLogQuery(trace, span('root'), false, 'apps')).toBeNull()
    expect(associatedLogQuery(trace, { ...root, logsContext: { ...context, namespace: '' } }, true, 'apps')).toBeNull()
  })
  it('only broadens to resource and time when the explicit time-only mode is selected', () => {
    const query = associatedLogQuery(trace, root, false, 'apps', true)!
    expect(query).toMatchObject({ namespace: 'apps', scope: 'container', pod: 'api-123', container: 'app', start: context.start, end: context.end })
    expect(query).not.toHaveProperty('keywords')
    expect(associatedLogQuery(trace, root, false)?.keywords).toHaveLength(2)
  })
  it('matches named fields in text, JSON, escaped JSON and traceparent within query limits', () => {
    const tracePattern = traceFieldPattern(traceId), spanPattern = spanFieldPattern(root.spanId)
    expect(new TextEncoder().encode(tracePattern).length).toBeLessThanOrEqual(120)
    expect(new TextEncoder().encode(spanPattern).length).toBeLessThanOrEqual(120)
    for (const message of [
      `trace_id=${traceId} span_id=${root.spanId}`,
      `INFO|otelTraceId=${traceId}|otel.span_id=${root.spanId}|`,
      JSON.stringify({ traceId, spanId: root.spanId }),
      JSON.stringify({ body: JSON.stringify({ trace_id: traceId, span_id: root.spanId }) }),
      `TRACE_ID=${traceId.toUpperCase()} SPAN_ID=${root.spanId}`,
    ]) {
      expect(new RegExp(tracePattern, 'i').test(message)).toBe(true)
      expect(new RegExp(spanPattern, 'i').test(message)).toBe(true)
    }
    expect(new RegExp(tracePattern, 'i').test(`traceparent=00-${traceId}-${root.spanId}-01`)).toBe(true)
    for (const message of [`order_id=${traceId}`, `trace_id=${traceId}a`, `othertrace_id=${traceId}`, `message="example ${traceId}"`]) expect(new RegExp(tracePattern, 'i').test(message)).toBe(false)
  })
  it('identifies browser spans, HTTP 4xx/5xx anomalies, downstream server spans and empty log reasons', () => {
    const browserRoot: TraceSpan = {
      ...span('c787845678717b84'),
      serviceName: 'ids-seat-web',
      name: 'POST',
      kind: 'client',
      status: 'error',
      attributes: { 'http.response.status_code': '412' },
      resourceAttributes: { 'ids.telemetry.role': 'browser', 'service.name': 'ids-seat-web' },
    }
    const bffServer: TraceSpan = {
      ...span('6a4629c2b3dc3547', 'c787845678717b84'),
      serviceName: 'ids-bff-client',
      name: 'POST /api/v1/auth/heartbeat',
      kind: 'server',
      status: 'unset',
      durationNs: '2383004',
      attributes: { 'http.response.status_code': '412' },
      resourceAttributes: { 'service.name': 'ids-bff-client' },
    }
    const mixedTrace: TraceResult = { ...trace, spanCount: 2, serviceCount: 2, spans: [browserRoot, bffServer] }
    expect(isBrowserTraceSpan(browserRoot)).toBe(true)
    expect(isBrowserTraceSpan(bffServer)).toBe(false)
    expect(spanHttpStatusCode(bffServer)).toBe(412)
    expect(isSpanHttpAnomaly(bffServer)).toBe(true)
    expect(findDownstreamServerSpan(mixedTrace, browserRoot)?.spanId).toBe(bffServer.spanId)
    expect(summarizeTraceLogEmptyReason(mixedTrace, browserRoot)).toContain('ids-bff-client')
    expect(summarizeTraceLogEmptyReason(mixedTrace, browserRoot)).toContain('HTTP 412')
  })
})
