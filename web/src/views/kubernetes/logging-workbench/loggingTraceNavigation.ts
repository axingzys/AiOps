import type { LocationQueryRaw } from 'vue-router'
import type { LoggingLogLine } from '@/api/kubernetes'
import { spanFieldPattern, traceFieldPattern } from '../tracing-workbench/tracingModel'

export interface LogTraceReference { traceId: string; spanId?: string }
export interface LogIdentifier { kind: 'trace' | 'span'; value: string }
export interface LogIdentifierRange extends LogIdentifier { start: number; end: number }
type ExecutedLogScope = { namespace?: string; start?: string; end?: string }

const ID = /^[\da-f]{32}$/i
const SPAN_ID = /^[\da-f]{16}$/i
const MAX_TEXT = 256 * 1024
// Accept logfmt, pipe-delimited MDC, and quoted/escaped JSON fields.
const LOG_ID_FIELD = /(?:^|[\s|,{\["'\\])((?:otel[._-]?)?trace[._-]?id|(?:otel[._-]?)?span[._-]?id|traceparent)[\\"']*\s*[:=]\s*[\\"']*([\da-f-]+)(?=$|[^\da-z-])/gi

function normalizedField(key: string) {
  return key.toLowerCase().replace(/[._-]/g, '')
}

function validIdentifier(value: unknown, pattern: RegExp): value is string {
  return typeof value === 'string' && pattern.test(value) && !/^0+$/.test(value)
}

function namedIdentifier(field: string, value: unknown): LogIdentifier | undefined {
  if ((field === 'traceid' || field === 'oteltraceid') && validIdentifier(value, ID)) {
    return { kind: 'trace', value: value.toLowerCase() }
  }
  if ((field === 'spanid' || field === 'otelspanid') && validIdentifier(value, SPAN_ID)) {
    return { kind: 'span', value: value.toLowerCase() }
  }
}

export function logIdentifierRanges(message: string): LogIdentifierRange[] {
  const ranges: LogIdentifierRange[] = []
  for (const match of message.slice(0, MAX_TEXT).matchAll(LOG_ID_FIELD)) {
    const identifier = namedIdentifier(normalizedField(match[1]!), match[2])
    if (!identifier) continue
    const end = match.index! + match[0].length
    ranges.push({ ...identifier, start: end - identifier.value.length, end })
  }
  return ranges
}

/** Only named trace fields qualify; an arbitrary hexadecimal business ID does not. */
export function logTraceReference(line?: LoggingLogLine): LogTraceReference | undefined {
  if (!line) return
  const traces = new Set<string>(), spans = new Set<string>()
  let visited = 0
  function add(value: unknown, target: Set<string>, pattern: RegExp) {
    if (validIdentifier(value, pattern)) target.add(value.toLowerCase())
  }
  function field(key: string, value: unknown) {
    const normalized = normalizedField(key)
    const identifier = namedIdentifier(normalized, value)
    if (identifier) (identifier.kind === 'trace' ? traces : spans).add(identifier.value)
    if (normalized === 'traceparent' && typeof value === 'string') {
      const match = /^[\da-f]{2}-([\da-f]{32})-([\da-f]{16})-[\da-f]{2}$/i.exec(value)
      if (match && !value.toLowerCase().startsWith('ff-') && !/^0+$/.test(match[2]!)) {
        add(match[1], traces, ID)
        add(match[2], spans, SPAN_ID)
      }
    }
  }
  function text(value: string, depth: number) {
    const bounded = value.slice(0, MAX_TEXT)
    if (depth < 5 && (bounded.trimStart().startsWith('{') || bounded.trimStart().startsWith('['))) {
      try { walk(JSON.parse(bounded), depth + 1); return } catch { /* Plain or truncated JSON still has named fields. */ }
    }
    for (const match of bounded.matchAll(LOG_ID_FIELD)) field(match[1]!, match[2])
  }
  function walk(value: unknown, depth: number) {
    if (depth > 5 || ++visited > 300) return
    if (typeof value === 'string') { text(value, depth); return }
    if (!value || typeof value !== 'object') return
    for (const [key, entry] of Object.entries(value).slice(0, 100)) {
      field(key, entry)
      if (typeof entry === 'object' || ['body', 'log', 'message'].includes(key)) walk(entry, depth + 1)
    }
  }
  walk(line.labels, 0)
  text(line.message, 0)
  // Multiple different contexts in a log are ambiguous; don't silently choose one.
  if (traces.size !== 1) return
  return { traceId: [...traces][0]!, ...(spans.size === 1 ? { spanId: [...spans][0]! } : {}) }
}

function navigationScopeFromLog(
  clusterId: number,
  line: LoggingLogLine,
  executed: ExecutedLogScope | undefined,
  maxRangeMs: number,
) {
  const timestamp = Date.parse(line.timestamp)
  if (!Number.isSafeInteger(clusterId) || clusterId <= 0 || !Number.isFinite(timestamp)) return
  const queryStart = Date.parse(executed?.start || ''), queryEnd = Date.parse(executed?.end || '')
  // Use the executed query, not edited inputs. Include the clicked line even during live tailing.
  const validRange = Number.isFinite(queryStart) && Number.isFinite(queryEnd) && queryStart <= timestamp && queryEnd >= timestamp && queryEnd > queryStart && queryEnd - queryStart <= maxRangeMs
  const halfWindow = Math.min(5 * 60_000, maxRangeMs / 2)
  return {
    clusterId: String(clusterId), namespace: line.namespace || executed?.namespace || '',
    start: new Date(validRange ? queryStart : timestamp - halfWindow).toISOString(),
    end: new Date(validRange ? queryEnd : timestamp + halfWindow).toISOString(),
  }
}

export function logIdentifierTrace(line: LoggingLogLine, identifier: LogIdentifier): LogTraceReference | undefined {
  if (identifier.kind === 'trace') return { traceId: identifier.value }
  const traceId = logTraceReference(line)?.traceId
  if (traceId) return { traceId, spanId: identifier.value }
}

export function tracingQueryFromLog(
  clusterId: number,
  line: LoggingLogLine,
  executed?: ExecutedLogScope,
  reference = logTraceReference(line),
): LocationQueryRaw | undefined {
  if (!reference) return
  const scope = navigationScopeFromLog(clusterId, line, executed, 7 * 86400_000)
  if (scope) return { ...scope, ...reference, from: 'logging' }
}

export function loggingQueryFromIdentifier(
  clusterId: number,
  line: LoggingLogLine,
  identifier: LogIdentifier,
  executed: ExecutedLogScope | undefined,
  maxRangeSeconds: number,
): LocationQueryRaw | undefined {
  if (!validIdentifier(identifier.value, identifier.kind === 'trace' ? ID : SPAN_ID)) return
  const scope = navigationScopeFromLog(clusterId, line, executed, maxRangeSeconds * 1000)
  if (!scope?.namespace) return

  const reference = logIdentifierTrace(line, identifier)
  const keywords = reference ? [traceFieldPattern(reference.traceId)] : []
  if (identifier.kind === 'span') keywords.push(spanFieldPattern(identifier.value))
  return {
    ...scope, view: 'query', scope: 'namespace', range: 'custom',
    keywordMode: 'regex', keywordMatch: 'all', keywords, ignoreCase: 'true',
  }
}
