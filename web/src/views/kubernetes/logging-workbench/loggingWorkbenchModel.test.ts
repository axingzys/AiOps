import { describe, expect, it } from 'vitest'
import type { LoggingHistoryItem } from '@/api/kubernetes'
import {
  absoluteLoggingRange,
  buildLoggingQueryPayload,
  buildLoggingTailPayload,
  buildLoggingWorkbenchQuery,
  contextFromLoggingHistory,
  isSameLoggingLine,
  parseLoggingLine,
  parseLoggingSseBlock,
  parseLoggingWorkbenchContext,
  parseLoggingWorkbenchView,
  sanitizeLoggingWorkbenchQuery,
  validateLoggingContext
} from './loggingWorkbenchModel'

const history = (request?: Record<string, unknown>): LoggingHistoryItem => ({
  queryId: 'query-1', action: 'query', scope: 'namespace', namespace: 'default', limit: 500,
  rawLogQL: false, resultLines: 2, truncated: false, durationMs: 12, status: 'Succeeded',
  request, createdAt: '2026-09-05T08:00:00Z'
})

describe('logging workbench route and query model', () => {
  it.each([
    ['query', 'query'],
    ['tail', 'tail'],
    ['history', 'history'],
    ['share', 'share'],
    [['history', 'tail'], 'history'],
    ['unknown', 'query'],
    ['', 'query'],
    [undefined, 'query']
  ])('normalizes view %j to %s', (value, expected) => {
    expect(parseLoggingWorkbenchView(value)).toBe(expected)
  })

  it('accepts only supported context values and clamps the result limit', () => {
    expect(parseLoggingWorkbenchContext({
      scope: 'container', namespace: ' payments ', pod: 'api-1', container: 'app',
      keywordMode: 'regex', range: '6h', limit: '9000'
    })).toEqual({
      scope: 'container', namespace: 'payments', pod: 'api-1', container: 'app',
      workloadKind: 'Deployment', workloadName: '', level: 'all', keyword: '',
      keywordMode: 'regex', keywords: [], keywordMatch: 'all', ignoreCase: false, filters: [], start: '', end: '', range: '6h', limit: 1000
    })
    expect(parseLoggingWorkbenchContext({ scope: 'raw', keywordMode: 'script', range: '30d', limit: 'x' }))
      .toMatchObject({ scope: 'namespace', keywordMode: 'contains', range: '15m', limit: 500 })
    expect(parseLoggingWorkbenchContext({ limit: '-8' }).limit).toBe(50)
  })

  it('preserves non-secret context while removing obsolete navigation keys', () => {
    const context = parseLoggingWorkbenchContext({
      scope: 'pod', namespace: 'apps', pod: 'api-1', level: 'all', keyword: 'timeout'
    })
    expect(buildLoggingWorkbenchQuery({
      clusterId: '7', tab: 'query', section: 'query', shareId: 's1', apiToken: 'must-not-survive'
    }, context, 'query'))
      .toEqual({
        clusterId: '7', view: 'query', scope: 'pod', namespace: 'apps',
        pod: 'api-1', keyword: 'timeout', keywordMode: 'contains',
        range: '15m', limit: '500'
      })
    expect(sanitizeLoggingWorkbenchQuery({ clusterId: ['7', null], password: 'secret', q: 7 }))
      .toEqual({ clusterId: ['7', null] })
    expect(sanitizeLoggingWorkbenchQuery({
      clusterId: null,
      namespace: ['apps', 7, null, false],
    })).toEqual({ clusterId: null, namespace: ['apps', null] })

    expect(buildLoggingWorkbenchQuery({}, {
      ...context,
      namespace: '   ',
      level: 'error',
    }, 'tail')).toMatchObject({ namespace: 'default', level: 'error', view: 'tail' })
  })

  it('validates fields required by each controlled scope', () => {
    const base = parseLoggingWorkbenchContext({ namespace: 'default' })
    expect(validateLoggingContext({ ...base, namespace: '' })).toBe('请输入 Namespace。')
    expect(validateLoggingContext({ ...base, scope: 'pod' })).toBe('Pod 范围需要填写 Pod 名称。')
    expect(validateLoggingContext({ ...base, scope: 'container', pod: 'p' })).toBe('Container 范围需要填写容器名称。')
    expect(validateLoggingContext({ ...base, scope: 'workload' })).toBe('Workload 范围需要填写工作负载名称。')
    expect(validateLoggingContext(base)).toBeUndefined()
  })

  it('builds deterministic bounded query and tail payloads', () => {
    const context = parseLoggingWorkbenchContext({
      scope: 'workload', namespace: 'apps', workloadKind: 'Deployment', workloadName: 'api',
      level: 'error', keyword: ' timeout ', range: '1h', limit: '100'
    })
    const now = new Date('2026-09-05T08:00:00.000Z')
    expect(absoluteLoggingRange('1h', now)).toEqual({
      start: '2026-09-05T07:00:00.000Z', end: '2026-09-05T08:00:00.000Z'
    })
    expect(buildLoggingQueryPayload(context, now)).toMatchObject({
      scope: 'workload', namespace: 'apps', workloadName: 'api', level: 'error',
      keyword: 'timeout', limit: 100, direction: 'backward',
      start: '2026-09-05T07:00:00.000Z', end: '2026-09-05T08:00:00.000Z'
    })
    expect(buildLoggingTailPayload(context)).not.toHaveProperty('start')
    expect(buildLoggingTailPayload(context)).not.toHaveProperty('direction')
    expect(absoluteLoggingRange('6h', now).start).toBe('2026-09-05T02:00:00.000Z')
    expect(absoluteLoggingRange('15m', now).start).toBe('2026-09-05T07:45:00.000Z')
    expect(absoluteLoggingRange('5m', now).start).toBe('2026-09-05T07:55:00.000Z')

    const completeContainer = parseLoggingWorkbenchContext({
      scope: 'container', namespace: 'apps', pod: 'api-1', container: 'api',
      workloadKind: '', workloadName: '', level: 'all', keyword: '', limit: 51.9,
    })
    expect(buildLoggingTailPayload(completeContainer)).toMatchObject({
      scope: 'container', pod: 'api-1', container: 'api', level: undefined,
      keyword: undefined, limit: 51,
    })
  })

  it('restores only controlled context history records', () => {
    expect(contextFromLoggingHistory(history({ scope: 'pod', namespace: 'apps', pod: 'api-1', limit: 200 })))
      .toMatchObject({ scope: 'pod', namespace: 'apps', pod: 'api-1', limit: 200 })
    expect(contextFromLoggingHistory(history({ query: '{app="api"}' }))).toBeUndefined()
    expect(contextFromLoggingHistory(history())).toBeUndefined()
  })

  it('preserves multi-keyword and absolute time conditions through routes and history', () => {
    const context = parseLoggingWorkbenchContext({ namespace: 'apps', keywords: ['timeout', 'request=7'], keywordMatch: 'any', ignoreCase: 'true', range: 'custom', start: '2026-10-02T01:00:00Z', end: '2026-10-02T02:00:00Z' })
    const route = buildLoggingWorkbenchQuery({}, context, 'query')
    expect(buildLoggingQueryPayload(parseLoggingWorkbenchContext(route))).toMatchObject({ keywords: ['timeout', 'request=7'], keywordMatch: 'any', ignoreCase: true, start: '2026-10-02T01:00:00.000Z', end: '2026-10-02T02:00:00.000Z' })
    expect(contextFromLoggingHistory(history({ ...buildLoggingQueryPayload(context) }))).toMatchObject({ range: 'custom', keywords: ['timeout', 'request=7'] })
    expect(validateLoggingContext({ ...context, end: context.start })).toContain('起止时间')
    expect(validateLoggingContext({ ...context, start: '' })).toContain('起止时间')
  })

  it('parses SSE safely and rejects malformed log lines', () => {
    expect(parseLoggingSseBlock('event: line\r\ndata: {"timestamp":"t",\r\ndata: "message":"ok"}'))
      .toEqual({ event: 'line', data: '{"timestamp":"t",\n"message":"ok"}' })
    expect(parseLoggingSseBlock('event: close')).toBeUndefined()
    expect(parseLoggingSseBlock('event:\ndata: payload')).toEqual({ event: 'message', data: 'payload' })
    expect(parseLoggingLine('{"timestamp":"t","unixNano":"1","message":"ok","pod":"p"}'))
      .toMatchObject({ timestamp: 't', unixNano: '1', message: 'ok', pod: 'p' })
    expect(parseLoggingLine('{"timestamp":"t"}')).toBeUndefined()
    expect(parseLoggingLine('{broken')).toBeUndefined()
    expect(parseLoggingLine(JSON.stringify({
      unixNano: '2',
      message: 'complete',
      namespace: 'apps',
      workload: 'Deployment/api',
      pod: 'api-2',
      container: 'api',
      level: 'warn',
      labels: { app: 'api' },
    }))).toEqual({
      timestamp: '',
      unixNano: '2',
      message: 'complete',
      namespace: 'apps',
      workload: 'Deployment/api',
      pod: 'api-2',
      container: 'api',
      level: 'warn',
      labels: { app: 'api' },
    })
    expect(parseLoggingLine('{"unixNano":"3","message":"minimal"}')).toMatchObject({
      timestamp: '', unixNano: '3', message: 'minimal'
    })
  })

  it('retains field filters through URL, queries, tail, and restored history without sharing mutable arrays', () => {
    const filters = [
      { source: 'label', field: 'pod', operator: 'neq', value: 'api-1' },
      { source: 'json', field: 'request_id', operator: 'eq', value: ' a"b\\c ' },
    ]
    const context = parseLoggingWorkbenchContext({ namespace: 'apps', filters })
    const query = buildLoggingWorkbenchQuery({}, context, 'query')
    expect(JSON.parse(query.filters as string)).toEqual(filters)
    const restored = parseLoggingWorkbenchContext(query)
    expect(restored.filters).toEqual(filters)
    expect(buildLoggingQueryPayload(restored).filters).toEqual(filters)
    expect(buildLoggingTailPayload(restored).filters).toEqual(filters)
    const item = contextFromLoggingHistory(history({ ...buildLoggingQueryPayload(restored) }))!
    expect(item.filters).toEqual(filters)
    item.filters[0].value = 'changed'
    expect(context.filters[0].value).toBe('api-1')
    expect(restored.filters[0].value).toBe('api-1')
    expect(sanitizeLoggingWorkbenchQuery({ filters: JSON.stringify(filters), password: 'drop' })).toEqual({ filters: JSON.stringify(filters) })
    expect(buildLoggingWorkbenchQuery(query, { ...context, filters: [] }, 'query')).not.toHaveProperty('filters')
  })

  it('tolerates old contexts and malformed filter URLs while discarding unsupported fields', () => {
    expect(parseLoggingWorkbenchContext({}).filters).toEqual([])
    expect(parseLoggingWorkbenchContext({ filters: '{broken' }).filters).toEqual([])
    expect(sanitizeLoggingWorkbenchQuery({ filters: '{broken' })).toEqual({})
    const context = parseLoggingWorkbenchContext({ filters: JSON.stringify([
      { source: 'json', field: 'a.b', operator: 'eq', value: 'bad' },
      { source: 'label', field: 'pod', operator: 'eq', value: 'api-1', query: 'drop' },
    ]) })
    expect(context.filters).toEqual([{ source: 'label', field: 'pod', operator: 'eq', value: 'api-1' }])
    const legacy = { ...context }
    delete (legacy as Partial<typeof legacy>).filters
    expect(buildLoggingQueryPayload(legacy).filters).toBeUndefined()
    expect(buildLoggingWorkbenchQuery({}, legacy, 'query')).not.toHaveProperty('filters')
  })

  it('deduplicates tail lines by stable log identity', () => {
    const first = { timestamp: 't', unixNano: '1', pod: 'p', container: 'c', message: 'same' }
    expect(isSameLoggingLine(first, { ...first })).toBe(true)
    expect(isSameLoggingLine(first, { ...first, unixNano: '2' })).toBe(false)
  })
})
