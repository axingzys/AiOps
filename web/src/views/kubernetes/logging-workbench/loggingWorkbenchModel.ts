import type { LocationQuery, LocationQueryRaw } from 'vue-router'
import { evidenceContextQuery } from '../applicationModel'
import { resourceEntryQuery } from './loggingResourceNavigation'
import { normalizeLoggingFieldFilters } from './loggingFieldFilters'
import type {
  LoggingContextQueryParams,
  LoggingFieldFilter,
  LoggingHistoryItem,
  LoggingLogLine,
  LoggingTailSessionParams,
} from '@/api/kubernetes'

export const LOGGING_WORKBENCH_VIEWS = [
  'query',
  'tail',
  'history',
  'saved',
  'share',
] as const
export type LoggingWorkbenchView = (typeof LOGGING_WORKBENCH_VIEWS)[number]
export type LoggingScope = LoggingContextQueryParams['scope']
export type LoggingKeywordMode = NonNullable<
  LoggingContextQueryParams['keywordMode']
>
export type LoggingRange = '5m' | '15m' | '1h' | '6h' | 'custom'

export interface LoggingWorkbenchContext {
  scope: LoggingScope
  namespace: string
  pod: string
  container: string
  workloadKind: string
  workloadName: string
  pods?: string[]
  containers?: string[]
  workloadNames?: string[]
  level: string
  keyword: string
  keywordMode: LoggingKeywordMode
  keywords: string[]
  keywordMatch: 'all' | 'any'
  ignoreCase: boolean
  filters: LoggingFieldFilter[]
  start: string
  end: string
  range: LoggingRange
  limit: number
}

export interface ParsedLoggingSseEvent {
  event: string
  data: string
}

const VIEW_SET = new Set<string>(LOGGING_WORKBENCH_VIEWS)
const SCOPE_SET = new Set<string>(['namespace', 'workload', 'pod', 'container'])
const KEYWORD_MODE_SET = new Set<string>(['contains', 'regex', 'exclude'])
const RANGE_SET = new Set<string>(['5m', '15m', '1h', '6h', 'custom'])
const SAFE_ROUTE_KEYS = [
  'clusterId',
  'view',
  'scope',
  'namespace',
  'pod',
  'container',
  'workloadKind',
  'workloadName',
  'pods',
  'containers',
  'workloadNames',
  'level',
  'keyword',
  'keywordMode',
  'range',
  'limit',
  'shareId',
  'migratedFrom',
  'keywords',
  'keywordMatch',
  'ignoreCase',
  'start',
  'end',
] as const

export function firstQueryString(value: unknown): string | undefined {
  const candidate = Array.isArray(value) ? value[0] : value
  return typeof candidate === 'string' && candidate.trim()
    ? candidate.trim()
    : undefined
}

export function parseLoggingWorkbenchView(
  value: unknown,
): LoggingWorkbenchView {
  const candidate = firstQueryString(value)
  return candidate && VIEW_SET.has(candidate)
    ? (candidate as LoggingWorkbenchView)
    : 'query'
}

function parseScope(value: unknown): LoggingScope {
  const candidate = firstQueryString(value)
  return candidate && SCOPE_SET.has(candidate)
    ? (candidate as LoggingScope)
    : 'namespace'
}

function parseKeywordMode(value: unknown): LoggingKeywordMode {
  const candidate = firstQueryString(value)
  return candidate && KEYWORD_MODE_SET.has(candidate)
    ? (candidate as LoggingKeywordMode)
    : 'contains'
}

function parseRange(value: unknown): LoggingRange {
  const candidate = firstQueryString(value)
  return candidate && RANGE_SET.has(candidate)
    ? (candidate as LoggingRange)
    : '15m'
}

function parseLimit(value: unknown): number {
  const candidate = Number(firstQueryString(value) ?? value)
  if (!Number.isFinite(candidate)) return 500
  return Math.min(1000, Math.max(50, Math.trunc(candidate)))
}

type ResourceNamesKey = 'pods' | 'containers' | 'workloadNames'
const legacyResourceKeys = { pods: 'pod', containers: 'container', workloadNames: 'workloadName' } as const

function parseLoggingNames(value: unknown): string[] | undefined {
  if (value === undefined || value === null) return undefined
  const values = Array.isArray(value) ? value : [value]
  // Preserve malformed/empty entries so validation can reject them, not broaden
  // a pasted URL by silently removing one of its constraints.
  return [...new Set(values.map(value => typeof value === 'string' ? value.trim() : ''))].sort()
}

export function loggingResourceNames(context: { pod?: string; container?: string; workloadName?: string; pods?: string[]; containers?: string[]; workloadNames?: string[] }, key: ResourceNamesKey): string[] {
  const values = context[key]
  if (values !== undefined) return [...new Set(values.map(value => value.trim()))].sort()
  const single = context[legacyResourceKeys[key]]?.trim()
  return single ? [single] : []
}

export function loggingResourcePayload(context: LoggingWorkbenchContext): Partial<LoggingContextQueryParams> {
  const result: Partial<LoggingContextQueryParams> = {}
  const put = (key: ResourceNamesKey) => {
    const values = loggingResourceNames(context, key)
    const legacy = context[legacyResourceKeys[key]].trim()
    if (context[key] !== undefined && legacy && (values.length !== 1 || values[0] !== legacy)) {
      // Keep conflicts visible through URL canonicalization. Validation must
      // reject them, rather than silently selecting the array on restoration.
      result[legacyResourceKeys[key]] = legacy
      result[key] = values.length ? values : ['']
      return
    }
    if (values.length === 1) result[legacyResourceKeys[key]] = values[0]
    else if (values.length) result[key] = values
  }
  if (context.scope === 'workload') {
    result.workloadKind = context.workloadKind.trim()
    put('workloadNames')
  } else if (context.scope === 'pod' || context.scope === 'container') {
    put('pods')
    // Also preserve a legacy Pod + container restriction.
    if (context.scope === 'container' || context.container || context.containers?.length) put('containers')
  }
  return result
}

export function loggingResourceSummary(context: { scope?: string; pod?: string; container?: string; workloadName?: string; pods?: string[]; containers?: string[]; workloadNames?: string[] }): string {
  const describe = (key: ResourceNamesKey, label: string) => {
    const names = loggingResourceNames(context, key)
    return names.length > 2 ? `${names.slice(0, 2).join('、')} 等 ${names.length} 个${label}` : names.join('、')
  }
  if (context.scope === 'namespace') return '整个命名空间'
  if (context.scope === 'workload' || (!context.scope && (context.workloadNames?.length || context.workloadName))) return describe('workloadNames', '工作负载') || '未选择工作负载'
  return [describe('pods', ' Pod'), describe('containers', '容器')].filter(Boolean).join(' / ') || '整个命名空间'
}

export function parseLoggingWorkbenchContext(
  query: Pick<LocationQuery, string> | Record<string, unknown>,
): LoggingWorkbenchContext {
  return {
    // A legacy Pod query may also constrain a container. Keep that constraint
    // visible/editable rather than widening it to all containers on restoration.
    scope: parseScope(query.scope) === 'pod' && (firstQueryString(query.container) || parseLoggingNames(query.containers)?.length)
      ? 'container' : parseScope(query.scope),
    namespace: firstQueryString(query.namespace) || 'default',
    pod: firstQueryString(query.pod) || '',
    container: firstQueryString(query.container) || '',
    workloadKind: firstQueryString(query.workloadKind) || 'Deployment',
    workloadName: firstQueryString(query.workloadName) || '',
    pods: parseLoggingNames(query.pods),
    containers: parseLoggingNames(query.containers),
    workloadNames: parseLoggingNames(query.workloadNames),
    level: firstQueryString(query.level) || 'all',
    keyword: firstQueryString(query.keyword) || '',
    keywordMode: parseKeywordMode(query.keywordMode),
    keywords: (Array.isArray(query.keywords)
      ? query.keywords
      : typeof query.keywords === 'string'
        ? [query.keywords]
        : []
    )
      .filter((v): v is string => typeof v === 'string' && Boolean(v.trim()))
      .slice(0, 8),
    keywordMatch: query.keywordMatch === 'any' ? 'any' : 'all',
    ignoreCase: query.ignoreCase === true || query.ignoreCase === 'true',
    filters: normalizeLoggingFieldFilters(query.filters),
    start: firstQueryString(query.start) || '',
    end: firstQueryString(query.end) || '',
    range: parseRange(query.range),
    limit: parseLimit(query.limit),
  }
}

export function sanitizeLoggingWorkbenchQuery(
  current: Record<string, unknown>,
): LocationQueryRaw {
  const query: LocationQueryRaw = { ...evidenceContextQuery(current), ...resourceEntryQuery(current) }
  for (const key of SAFE_ROUTE_KEYS) {
    const value = current[key]
    if (typeof value === 'string') query[key] = value
    else if (value === null) query[key] = null
    else if (Array.isArray(value)) {
      query[key] = value.filter(
        (entry): entry is string | null =>
          typeof entry === 'string' || entry === null,
      )
    }
  }
  const filters = normalizeLoggingFieldFilters(current.filters)
  if (filters.length) query.filters = JSON.stringify(filters)
  return query
}

function setOptionalQueryValue(
  query: LocationQueryRaw,
  key: string,
  value: string,
) {
  if (value) query[key] = value
  else delete query[key]
}

/**
 * Keeps unrelated navigation context while replacing only the supported,
 * non-secret logging fields. Legacy tab/section keys are deliberately removed.
 */
export function buildLoggingWorkbenchQuery(
  current: Record<string, unknown>,
  context: LoggingWorkbenchContext,
  view: LoggingWorkbenchView,
): LocationQueryRaw {
  const query = sanitizeLoggingWorkbenchQuery(current)
  query.view = view
  if (view !== 'share') delete query.shareId
  query.scope = context.scope
  query.namespace = context.namespace.trim() || 'default'
  query.keywordMode = context.keywordMode
  if (context.keywords.length) query.keywords = context.keywords
  else delete query.keywords
  if (context.keywordMatch === 'any') query.keywordMatch = 'any'
  else delete query.keywordMatch
  if (context.ignoreCase) query.ignoreCase = 'true'
  else delete query.ignoreCase
  const filters = normalizeLoggingFieldFilters(context.filters)
  if (filters.length) query.filters = JSON.stringify(filters)
  else delete query.filters
  setOptionalQueryValue(
    query,
    'start',
    context.range === 'custom' ? context.start : '',
  )
  setOptionalQueryValue(
    query,
    'end',
    context.range === 'custom' ? context.end : '',
  )
  query.range = context.range
  query.limit = String(parseLimit(context.limit))

  for (const key of ['pod', 'pods', 'container', 'containers', 'workloadKind', 'workloadName', 'workloadNames']) delete query[key]
  Object.assign(query, loggingResourcePayload(context))
  setOptionalQueryValue(
    query,
    'level',
    context.level === 'all' ? '' : context.level.trim(),
  )
  setOptionalQueryValue(query, 'keyword', context.keyword.trim())
  return query
}

export function validateLoggingContext(
  context: LoggingWorkbenchContext,
): string | undefined {
  if (!context.namespace.trim()) return '请输入 Namespace。'
  for (const [single, multiple, limit, label] of [
    ['workloadName', 'workloadNames', 20, '工作负载'], ['pod', 'pods', 50, 'Pod'], ['container', 'containers', 20, '容器'],
  ] as const) {
    const names = loggingResourceNames(context, multiple)
    if (names.length > limit) return `${label}最多选择 ${limit} 个。`
    if (names.some(name => !/^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$/.test(name) || name.length > 253)) return `${label}包含无效资源名称。`
    if (context[multiple] !== undefined && context[single].trim() && (names.length !== 1 || names[0] !== context[single].trim())) return `${label}的单值与多值参数冲突，请重新选择。`
  }
  if (
    (context.scope === 'pod' || context.scope === 'container') &&
    !loggingResourceNames(context, 'pods').length
  ) {
    return 'Pod 范围需要填写 Pod 名称。'
  }
  if (context.scope === 'container' && loggingResourceNames(context, 'pods').length !== 1) return '容器查询请选择一个 Pod。'
  if (context.scope === 'container' && !loggingResourceNames(context, 'containers').length) {
    return 'Container 范围需要填写容器名称。'
  }
  if (context.scope === 'workload' && !loggingResourceNames(context, 'workloadNames').length) {
    return 'Workload 范围需要填写工作负载名称。'
  }
  if (context.keywords.length + (context.keyword.trim() ? 1 : 0) > 8)
    return '最多支持 8 个关键词。'
  if (context.range === 'custom') {
    const start = Date.parse(context.start),
      end = Date.parse(context.end)
    if (!Number.isFinite(start) || !Number.isFinite(end) || start >= end)
      return '请选择有效的起止时间，结束时间必须晚于开始时间。'
  }
  return undefined
}

export function absoluteLoggingRange(
  range: LoggingRange,
  now: Date = new Date(),
): { start: string; end: string } {
  const minutes =
    range === '6h' ? 360 : range === '1h' ? 60 : range === '5m' ? 5 : 15
  return {
    start: new Date(now.getTime() - minutes * 60 * 1000).toISOString(),
    end: now.toISOString(),
  }
}

function baseLoggingContext(context: LoggingWorkbenchContext) {
  const filters = normalizeLoggingFieldFilters(context.filters)
  return {
    scope: context.scope,
    namespace: context.namespace.trim(),
    ...loggingResourcePayload(context),
    level:
      context.level === 'all' ? undefined : context.level.trim() || undefined,
    keyword: context.keyword.trim() || undefined,
    keywordMode: context.keywordMode,
    keywords: context.keywords.length ? [...context.keywords] : undefined,
    keywordMatch: context.keywordMatch,
    ignoreCase: context.ignoreCase,
    filters: filters.length ? filters : undefined,
    limit: parseLimit(context.limit),
  }
}

export function loggingContextSignature(context: LoggingWorkbenchContext): string {
  return JSON.stringify({ ...baseLoggingContext(context), range: context.range,
    start: context.range === 'custom' ? context.start : '', end: context.range === 'custom' ? context.end : '' })
}

export function buildLoggingQueryPayload(
  context: LoggingWorkbenchContext,
  now: Date = new Date(),
): LoggingContextQueryParams {
  return {
    ...baseLoggingContext(context),
    ...(context.range === 'custom'
      ? {
          start: new Date(context.start).toISOString(),
          end: new Date(context.end).toISOString(),
        }
      : absoluteLoggingRange(context.range, now)),
    direction: 'backward',
  }
}

export function buildLoggingTailPayload(
  context: LoggingWorkbenchContext,
): LoggingTailSessionParams {
  return baseLoggingContext(context)
}

/** History is restored only when it contains a controlled context query. */
export function contextFromLoggingHistory(
  item: LoggingHistoryItem,
): LoggingWorkbenchContext | undefined {
  const request = item.request
  if (!request || typeof request !== 'object') return undefined
  const scope = firstQueryString(request.scope)
  const namespace = firstQueryString(request.namespace)
  if (!scope || !SCOPE_SET.has(scope) || !namespace) return undefined
  return parseLoggingWorkbenchContext({
    ...request,
    range: request.start && request.end ? 'custom' : request.range,
  })
}

export function parseLoggingSseBlock(
  block: string,
): ParsedLoggingSseEvent | undefined {
  let event = 'message'
  const data: string[] = []
  for (const line of block.replace(/\r\n/g, '\n').split('\n')) {
    if (line.startsWith('event:')) event = line.slice(6).trim() || 'message'
    else if (line.startsWith('data:')) data.push(line.slice(5).trimStart())
  }
  return data.length ? { event, data: data.join('\n') } : undefined
}

export function parseLoggingLine(value: string): LoggingLogLine | undefined {
  try {
    const candidate = JSON.parse(value) as Partial<LoggingLogLine>
    if (typeof candidate.message !== 'string') return undefined
    if (
      typeof candidate.timestamp !== 'string' &&
      typeof candidate.unixNano !== 'string'
    )
      return undefined
    return {
      timestamp:
        typeof candidate.timestamp === 'string' ? candidate.timestamp : '',
      unixNano:
        typeof candidate.unixNano === 'string' ? candidate.unixNano : '',
      namespace:
        typeof candidate.namespace === 'string'
          ? candidate.namespace
          : undefined,
      workload:
        typeof candidate.workload === 'string' ? candidate.workload : undefined,
      pod: typeof candidate.pod === 'string' ? candidate.pod : undefined,
      container:
        typeof candidate.container === 'string'
          ? candidate.container
          : undefined,
      level: typeof candidate.level === 'string' ? candidate.level : undefined,
      message: candidate.message,
      labels:
        candidate.labels && typeof candidate.labels === 'object'
          ? (candidate.labels as Record<string, string>)
          : undefined,
    }
  } catch {
    return undefined
  }
}

export function isSameLoggingLine(
  left: LoggingLogLine,
  right: LoggingLogLine,
): boolean {
  return (
    left.unixNano === right.unixNano &&
    left.namespace === right.namespace &&
    JSON.stringify(left.labels || {}) === JSON.stringify(right.labels || {}) &&
    left.pod === right.pod &&
    left.container === right.container &&
    left.message === right.message
  )
}
