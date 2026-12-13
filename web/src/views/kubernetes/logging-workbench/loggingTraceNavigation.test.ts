import { describe, expect, it } from 'vitest'
import type { LoggingLogLine } from '@/api/kubernetes'
import { logIdentifierRanges, logIdentifierTrace, loggingQueryFromIdentifier, logTraceReference, tracingQueryFromLog } from './loggingTraceNavigation'

const traceId = '863ac2e631d154f8928f12fafca6076f'
const spanId = '80573c13ee8bb408'
const line = (message: string): LoggingLogLine => ({ message, timestamp: '2026-10-17T16:44:25.740Z', unixNano: '1792255465740000000', namespace: 'report-dev' })

describe('logs to trace navigation', () => {
  it('extracts structured, nested JSON, logfmt and escaped log contexts', () => {
    for (const message of [
      JSON.stringify({ traceId, span_id: spanId }),
      JSON.stringify({ body: { log: `INFO trace_id=${traceId} span_id=${spanId} request completed` } }),
      JSON.stringify({ body: JSON.stringify({ trace_id: traceId, spanId }) }),
      `level=info trace_id="${traceId.toUpperCase()}" span_id=${spanId}`,
      `{\\"trace_id\\":\\"${traceId}\\",\\"span_id\\":\\"${spanId}\\"}`,
      `traceparent=00-${traceId}-${spanId}-01`,
    ]) expect(logTraceReference(line(message))).toEqual({ traceId, spanId })
  })

  it('accepts named labels but rejects zero, malformed, arbitrary and ambiguous IDs', () => {
    expect(logTraceReference({ ...line('hello'), labels: { trace_id: traceId } })).toEqual({ traceId })
    for (const message of [
      `order=${traceId}`, `trace_id=${'0'.repeat(32)}`, `trace_id=${traceId}junk`,
      `trace_id=${traceId} trace_id=${'a'.repeat(32)}`, 'trace_id=short',
      `traceparent=ff-${traceId}-${spanId}-01`,
    ]) expect(logTraceReference(line(message))).toBeUndefined()
    expect(logTraceReference(line(`trace_id=${traceId} span_id=${'0'.repeat(16)}`))).toEqual({ traceId })
  })

  it('keeps executed query scope and a bounded absolute time range without carrying unrelated URL data', () => {
    const log = line(`trace_id=${traceId} span_id=${spanId}`)
    const start = '2026-10-17T16:40:00.000Z', end = '2026-10-17T16:50:00.000Z'
    expect(tracingQueryFromLog(12, log, { start, end, namespace: 'wrong' })).toEqual({
      clusterId: '12', namespace: 'report-dev', traceId, spanId, from: 'logging', start, end,
    })
    expect(tracingQueryFromLog(12, log, { start: '2020-01-01', end: '2030-01-01' })).toMatchObject({
      start: '2026-10-17T16:39:25.740Z', end: '2026-10-17T16:49:25.740Z',
    })
    expect(tracingQueryFromLog(0, log)).toBeUndefined()
    expect(tracingQueryFromLog(1, { ...log, timestamp: 'invalid' })).toBeUndefined()
  })

  it('finds exact ID ranges in pipe-delimited logs without recognizing business IDs', () => {
    const message = `INFO|order_id=${traceId}|trace_id=${traceId.toUpperCase()}|span_id=${spanId}|span_id=${'0'.repeat(16)}|`
    expect(logTraceReference(line(message))).toEqual({ traceId, spanId })
    expect(logIdentifierRanges(message).map(({ kind, value, start, end }) => ({ kind, value, text: message.slice(start, end) }))).toEqual([
      { kind: 'trace', value: traceId, text: traceId.toUpperCase() },
      { kind: 'span', value: spanId, text: spanId },
    ])
  })

  it('uses the executed absolute window for a namespace-wide query and constrains Span logs by its Trace', () => {
    const message = `INFO|trace_id=${traceId}|span_id=${spanId}|`
    const log = { ...line(message), pod: 'pod-a', container: 'app' }
    const start = '2026-10-17T16:40:00.000Z', end = '2026-10-17T16:50:00.000Z'
    const [trace, span] = logIdentifierRanges(message)
    const traceQuery = loggingQueryFromIdentifier(12, log, trace!, { start, end }, 3600)!
    expect(traceQuery).toMatchObject({ clusterId: '12', scope: 'namespace', namespace: 'report-dev', range: 'custom', start, end, keywordMode: 'regex', keywordMatch: 'all' })
    expect(traceQuery).not.toHaveProperty('pod')
    expect(traceQuery).not.toHaveProperty('container')
    expect(traceQuery.keywords).toHaveLength(1)
    const spanQuery = loggingQueryFromIdentifier(12, log, span!, { start, end }, 3600)!
    expect((spanQuery.keywords as string[]).every(pattern => new RegExp(pattern, 'i').test(message))).toBe(true)
    expect(spanQuery.keywords).toHaveLength(2)
    expect(logIdentifierTrace(log, span!)).toEqual({ traceId, spanId })
    expect(logIdentifierTrace(line(`span_id=${spanId}`), span!)).toBeUndefined()
  })
})
