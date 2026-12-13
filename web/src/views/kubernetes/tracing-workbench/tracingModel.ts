import type { ApmTraceSignal, TraceResult, TraceSpan, TracingSearchParams } from '@/api/kubernetesTracing'
import type { LoggingContextQueryParams, LoggingStatus } from '@/api/kubernetes'
import type { ApmRankKind } from '@/api/kubernetesApm'

export const validTraceId = (value: string) => /^[0-9a-f]{32}$/i.test(value) && !/^0+$/.test(value)
export const validNamespace = (value: string) => /^[a-z0-9](?:[-a-z0-9]{0,61}[a-z0-9])?$/.test(value)
const single = (value: unknown) => typeof value === 'string' ? value : ''

export type ApmView = 'service' | ApmRankKind | ApmTraceSignal
export const isApmRankView = (value: unknown): value is ApmRankKind => value === 'endpoints' || value === 'instances'
const isApmSignal = (value: unknown): value is ApmTraceSignal => value === 'browser' || value === 'topology'

export interface TracingRouteContext {
  clusterId: number; namespace: string; traceId: string; spanId: string; start: string; end: string; from: string
  mode: 'id' | 'search' | 'services'; serviceNamespace: string; serviceName: string; minDurationMs: string; maxDurationMs: string; errorOnly: boolean
  apmSearch: boolean; endpoint: string; instance: string
  apmView: ApmView; apmEntity: string
  apmSignal: ApmTraceSignal | ''; callerServiceName: string; callerServiceNamespace: string
  apmDepth: 1 | 2; apmFocus: string; apmFocusGroup: string
}
export function parseTracingRoute(query: Record<string, unknown>, now = Date.now()): TracingRouteContext {
  const id = Number(single(query.clusterId))
  const namespace = single(query.namespace)
  const traceId = single(query.traceId).trim().toLowerCase()
  const spanId = single(query.spanId).toLowerCase()
  const start = single(query.start), end = single(query.end)
  const apmSearch = query.mode === 'search' && typeof query.serviceNamespace === 'string' && Boolean(single(query.serviceName))
  const apmView = query.mode === 'services' && !traceId && (isApmRankView(query.apmView) || isApmSignal(query.apmView)) ? query.apmView : 'service'
  const apmSignal = apmSearch && isApmSignal(query.apmSignal) ? query.apmSignal : ''
  return {
    clusterId: Number.isSafeInteger(id) && id > 0 ? id : 0,
    namespace: validNamespace(namespace) ? namespace : '',
    traceId: traceId.slice(0, 128),
    spanId: /^[0-9a-f]{16}$/.test(spanId) ? spanId : '',
    start: Number.isFinite(Date.parse(start)) ? new Date(start).toISOString() : new Date(now - (query.mode === 'services' ? 60 : 15) * 60_000).toISOString(),
    end: Number.isFinite(Date.parse(end)) ? new Date(end).toISOString() : new Date(now).toISOString(),
    from: query.from === 'logging' ? 'logging' : '',
    mode: query.mode === 'search' ? 'search' : query.mode === 'services' && !traceId ? 'services' : 'id',
    serviceNamespace: single(query.serviceNamespace).slice(0, 256),
    serviceName: single(query.serviceName).slice(0, 256),
    minDurationMs: single(query.minDurationMs).slice(0, 32),
    maxDurationMs: single(query.maxDurationMs).slice(0, 32),
    errorOnly: query.errorOnly === 'true' || query.errorOnly === '1',
    apmSearch,
    endpoint: apmSearch && !apmSignal ? single(query.endpoint).slice(0, 256) : '',
    instance: apmSearch && !apmSignal ? single(query.instance).slice(0, 256) : '',
    apmView,
    apmEntity: isApmRankView(apmView) && single(query.serviceName) ? single(query.apmEntity).slice(0, 256) : '',
    apmSignal,
    callerServiceName: apmSignal === 'topology' ? single(query.callerServiceName).slice(0, 256) : '',
    callerServiceNamespace: apmSignal === 'topology' ? single(query.callerServiceNamespace).slice(0, 256) : '',
    apmDepth: (apmView === 'topology' || apmSignal === 'topology') && query.apmDepth === '2' ? 2 : 1,
    apmFocus: apmSignal === 'topology' ? single(query.apmFocus).slice(0, 256) : '',
    apmFocusGroup: apmSignal === 'topology' ? single(query.apmFocusGroup).slice(0, 256) : '',
  }
}

export function tracingLocation(context: TracingRouteContext) {
  const query: Record<string, string> = { clusterId: String(context.clusterId), start: context.start, end: context.end }
  if (context.namespace) query.namespace = context.namespace
  if (context.traceId) query.traceId = context.traceId.toLowerCase()
  if (context.spanId) query.spanId = context.spanId
  if (context.from === 'logging') query.from = 'logging'
  if (context.mode === 'services') {
    query.mode = 'services'
    if (context.serviceName) query.serviceName = context.serviceName
    if (context.serviceNamespace) query.serviceNamespace = context.serviceNamespace
    if (context.apmView !== 'service') {
      query.apmView = context.apmView
      if (isApmRankView(context.apmView) && context.serviceName && context.apmEntity) query.apmEntity = context.apmEntity
      if (context.apmView === 'topology' && context.apmDepth !== 1) query.apmDepth = String(context.apmDepth)
    }
  }
  if (context.mode === 'search') {
    query.mode = 'search'
    if (context.serviceName) query.serviceName = context.serviceName
    if (context.minDurationMs) query.minDurationMs = context.minDurationMs
    if (context.maxDurationMs) query.maxDurationMs = context.maxDurationMs
    if (context.errorOnly) query.errorOnly = 'true'
    if (context.apmSearch && context.serviceName) {
      query.serviceNamespace = context.serviceNamespace
      if (context.endpoint) query.endpoint = context.endpoint
      if (context.instance) query.instance = context.instance
      if (context.apmSignal) query.apmSignal = context.apmSignal
      if (context.apmSignal === 'topology') {
        query.callerServiceName = context.callerServiceName
        if (context.callerServiceNamespace) query.callerServiceNamespace = context.callerServiceNamespace
        if (context.apmDepth !== 1) query.apmDepth = String(context.apmDepth)
        if (context.apmFocus) query.apmFocus = context.apmFocus
        if (context.apmFocusGroup) query.apmFocusGroup = context.apmFocusGroup
      }
    }
  }
  return { name: 'K8sTracingWorkbench', query }
}

export function validateTracingSearch(context: TracingRouteContext): string {
  if (!validNamespace(context.namespace)) return '条件搜索需要选择一个业务命名空间。'
  const rangeError = validateTracingQuery('1'.repeat(32), context.start, context.end, 24)
  if (rangeError) return rangeError.replace('1 天', '24 小时')
  if (context.serviceName.trim().length > 256) return '服务名最多 256 个字符。'
  if (context.endpoint && context.instance) return '请选择一个端点或一个实例。'
  if (context.apmSignal === 'topology' && !context.callerServiceName) return '请选择要查询的调用关系。'
  for (const value of [context.minDurationMs, context.maxDurationMs]) {
    if (value && (!/^\d+(?:\.\d{1,6})?$/.test(value) || !Number.isFinite(Number(value)))) return '耗时须为非负毫秒数，最多保留 6 位小数。'
  }
  if (context.minDurationMs && context.maxDurationMs && Number(context.minDurationMs) > Number(context.maxDurationMs)) return '最大耗时须大于或等于最小耗时。'
  return ''
}

export function tracingSearchParams(context: TracingRouteContext): TracingSearchParams {
  return {
    namespace: context.namespace, start: context.start, end: context.end, limit: 20,
    serviceName: context.serviceName.trim() || undefined,
    minDurationMs: context.minDurationMs ? Number(context.minDurationMs) : undefined,
    maxDurationMs: context.maxDurationMs ? Number(context.maxDurationMs) : undefined,
    errorOnly: context.errorOnly,
    ...(context.apmSearch ? {
      serviceNamespace: context.serviceNamespace,
      ...(context.endpoint ? { endpoint: context.endpoint } : {}),
      ...(context.instance ? { instance: context.instance } : {}),
      ...(context.apmSignal ? { apmSignal: context.apmSignal } : {}),
      ...(context.apmSignal === 'topology' ? {
        callerServiceName: context.callerServiceName, callerServiceNamespace: context.callerServiceNamespace,
      } : {}),
    } : {}),
  }
}

export function tracingSearchSignature(context: TracingRouteContext): string {
  return JSON.stringify([context.clusterId, context.mode, context.namespace, context.start, context.end, tracingSearchParams(context)])
}

export function validateTracingQuery(traceId: string, start: string, end: string, maxRangeHours = 168): string {
  if (!validTraceId(traceId.trim())) return '请输入 32 位十六进制链路 ID。'
  const from = Date.parse(start), to = Date.parse(end)
  if (!Number.isFinite(from) || !Number.isFinite(to) || to <= from) return '请选择有效的起止时间，结束时间须晚于开始时间。'
  if (to - from > maxRangeHours * 3600_000) return `一次最多查询 ${maxRangeHours / 24} 天，请缩小时间范围。`
  return ''
}

function nanoseconds(value: string): bigint {
  try { return /^\d+$/.test(value) ? BigInt(value) : 0n } catch { return 0n }
}
export function formatDuration(value: string): string {
  const ns = Number(nanoseconds(value))
  const unit = ns >= 1_000_000_000 ? ['s', 1_000_000_000] as const : ns >= 1_000_000 ? ['ms', 1_000_000] as const : ns >= 1_000 ? ['μs', 1_000] as const : ['ns', 1] as const
  return `${Number((ns / unit[1]).toFixed(2))} ${unit[0]}`
}

export function spanGeometry(span: Pick<TraceSpan, 'offsetNs' | 'durationNs'>, total: string) {
  const duration = nanoseconds(total)
  if (duration <= 0n) return { left: 0, width: 0.5 }
  const left = Math.max(0, Math.min(100, Number(nanoseconds(span.offsetNs) * 10_000n / duration) / 100))
  const width = Math.max(0, Math.min(100 - left, Number(nanoseconds(span.durationNs) * 10_000n / duration) / 100))
  return { left, width }
}

export interface TraceTreeRow { span: TraceSpan; depth: number; hasChildren: boolean }
/** Iterate rather than recurse: malformed parents and very deep traces must not hang rendering. */
export function traceTreeRows(spans: TraceSpan[], collapsed: ReadonlySet<string> = new Set()): TraceTreeRow[] {
  const byId = new Map(spans.map(span => [span.spanId, span]))
  const children = new Map<string, TraceSpan[]>()
  for (const span of spans) {
    const parent = span.parentSpanId && span.parentSpanId !== span.spanId && byId.has(span.parentSpanId) ? span.parentSpanId : ''
    const siblings = children.get(parent) || []
    siblings.push(span)
    children.set(parent, siblings)
  }
  const result: TraceTreeRow[] = [], visited = new Set<string>()
  function append(root: TraceSpan) {
    const stack: { span: TraceSpan; depth: number; hidden: boolean }[] = [{ span: root, depth: 0, hidden: false }]
    while (stack.length) {
      const item = stack.pop()!
      if (visited.has(item.span.spanId)) continue
      visited.add(item.span.spanId)
      const descendants = children.get(item.span.spanId) || []
      if (!item.hidden) result.push({ span: item.span, depth: item.depth, hasChildren: descendants.length > 0 })
      const hidden = item.hidden || collapsed.has(item.span.spanId)
      for (let index = descendants.length - 1; index >= 0; index--) stack.push({ span: descendants[index]!, depth: item.depth + 1, hidden })
    }
  }
  for (const span of children.get('') || []) append(span)
  for (const span of spans) if (!visited.has(span.spanId)) append(span)
  return result
}

export function loggingReady(status: LoggingStatus | null): boolean {
  return Boolean(status?.bound && status.readOnlyAccess?.configured !== false && !status.health?.errorCode && status.capabilities?.hasNamespaceLabel !== false && !['NotConfigured', 'Disabled', 'Error'].includes(status.status))
}

/** RE2-compatible named-field matching, including escaped JSON bodies and W3C traceparent. */
export function traceFieldPattern(id: string): string {
  return String.raw`\b(?:otel[._-]?)?trace(?:[._-]?id|parent)[\\\s"']*[:=][\\\s"']*(?:[\da-f]{2}-)?${id}\b`
}
export function spanFieldPattern(id: string): string {
  return String.raw`\b(?:otel[._-]?)?span[._-]?id[\\\s"']*[:=][\\\s"']*${id}\b`
}

export function associatedLogQuery(trace: TraceResult, span: TraceSpan, wholeTrace: boolean, namespace = '', timeOnly = false): LoggingContextQueryParams | null {
  const context = span.logsContext
  // The trace may cross authorized namespaces. Follow the selected span's verified
  // context, rather than applying the namespace used to enter the investigation.
  const targetNamespace = context?.namespace
  if (!context || !targetNamespace || !validNamespace(targetNamespace)) return null
  const query: LoggingContextQueryParams = {
    scope: 'namespace', namespace: targetNamespace,
    keywords: wholeTrace ? [traceFieldPattern(trace.traceId)] : [traceFieldPattern(trace.traceId), spanFieldPattern(span.spanId)],
    keywordMode: 'regex', keywordMatch: 'all', ignoreCase: true,
    start: context.start, end: context.end, limit: 200, direction: 'backward',
  }
  if (timeOnly) delete query.keywords
  if (wholeTrace) {
    query.start = new Date(Date.parse(trace.startTime) - 2000).toISOString()
    query.end = new Date(Date.parse(trace.startTime) + Math.ceil(Number(nanoseconds(trace.durationNs)) / 1_000_000) + 2000).toISOString()
  } else if (context.pod) {
    query.scope = context.container ? 'container' : 'pod'
    query.pod = context.pod
    if (context.container) query.container = context.container
  }
  return query
}

export function tracingError(error: unknown): { code: string; status: number; message: string } {
  const value = error as { errorCode?: string; code?: number; message?: string; response?: { status?: number; data?: { errorCode?: string; message?: string; data?: { errorCode?: string } } } }
  return {
    code: value?.response?.data?.errorCode || value?.response?.data?.data?.errorCode || value?.errorCode || '',
    status: value?.response?.status || Number(value?.code) || 0,
    message: value?.response?.data?.message || value?.message || '请求失败，请稍后重试。',
  }
}

export function beijingDateTimeInput(value: string) { const date = new Date(Date.parse(value) + 8 * 3600_000); if (!Number.isFinite(date.getTime())) return ''; const pad = (n: number) => String(n).padStart(2, '0'); return `${date.getUTCFullYear()}-${pad(date.getUTCMonth() + 1)}-${pad(date.getUTCDate())}T${pad(date.getUTCHours())}:${pad(date.getUTCMinutes())}:${pad(date.getUTCSeconds())}` }

export function isBrowserTraceSpan(span?: TraceSpan | null): boolean {
  return span?.resourceAttributes?.['ids.telemetry.role'] === 'browser'
}

export function spanHttpStatusCode(span?: TraceSpan | null): number | null {
  if (!span?.attributes) return null
  for (const key of ['http.response.status_code', 'http.status_code']) {
    const raw = span.attributes[key]
    const num = typeof raw === 'number' ? raw : typeof raw === 'string' && /^\d{3}$/.test(raw) ? Number(raw) : NaN
    if (Number.isInteger(num) && num >= 100 && num <= 599) return num
  }
  return null
}

export function isSpanHttpAnomaly(span?: TraceSpan | null): boolean {
  const code = spanHttpStatusCode(span)
  return code !== null && code >= 400
}

export function findDownstreamServerSpan(trace?: TraceResult | null, current?: TraceSpan | null): TraceSpan | null {
  if (!trace?.spans?.length || !current) return null
  const children = new Map<string, TraceSpan[]>()
  for (const span of trace.spans) {
    if (!span.parentSpanId || span.parentSpanId === span.spanId) continue
    const list = children.get(span.parentSpanId) || []
    list.push(span)
    children.set(span.parentSpanId, list)
  }
  const queue = [...(children.get(current.spanId) || [])]
  const visited = new Set<string>([current.spanId])
  let firstBackend: TraceSpan | null = null
  while (queue.length) {
    const candidate = queue.shift()!
    if (visited.has(candidate.spanId)) continue
    visited.add(candidate.spanId)
    if (!isBrowserTraceSpan(candidate)) {
      if (candidate.status === 'error' || isSpanHttpAnomaly(candidate) || candidate.kind === 'server' || candidate.kind === 'consumer') {
        return candidate
      }
      if (!firstBackend) firstBackend = candidate
    }
    for (const child of children.get(candidate.spanId) || []) queue.push(child)
  }
  if (firstBackend) return firstBackend
  return trace.spans.find(span => !isBrowserTraceSpan(span) && (span.status === 'error' || isSpanHttpAnomaly(span) || span.kind === 'server')) || null
}

export function summarizeTraceLogEmptyReason(trace?: TraceResult | null, current?: TraceSpan | null): string {
  if (!trace?.spans?.length) {
    return '此命名空间和时间范围内未匹配到 Trace ID。应用可能未输出对应日志，或日志尚未采集。'
  }
  const backendAnomaly = trace.spans.find(span => !isBrowserTraceSpan(span) && (span.status === 'error' || isSpanHttpAnomaly(span)))
  const target = (!isBrowserTraceSpan(current) && (current?.status === 'error' || isSpanHttpAnomaly(current)) ? current : null)
    || backendAnomaly
    || (current?.status === 'error' || isSpanHttpAnomaly(current) ? current : null)
  if (target) {
    const code = spanHttpStatusCode(target)
    if (code !== null && code >= 400) {
      return `此命名空间和时间范围内未检索到携带该 Trace ID 的日志。检测到 ${target.serviceName}（${target.name}）返回 HTTP ${code}（耗时 ${formatDuration(target.durationNs)}），请求可能在网关或鉴权过滤器阶段提前返回而未输出业务日志。`
    }
  }
  return '此命名空间和时间范围内未匹配到 Trace ID。应用可能未在此路径输出对应日志，或日志尚未采集。'
}
