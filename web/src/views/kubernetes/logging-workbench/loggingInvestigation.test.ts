import { describe, expect, it } from 'vitest'
import type { LoggingContextQueryParams } from '@/api/kubernetes'
import { containerInvestigation, contextFromExecutedQuery, loggingCatchupRange, tailAccessRevoked, tailCloseReason } from './loggingInvestigation'

const query: LoggingContextQueryParams = { scope: 'namespace', namespace: 'apps', start: '2026-10-13T00:45:00Z', end: '2026-10-13T01:00:00Z', keywords: ['failed'], level: 'error', filters: [{ source: 'json', field: 'status', operator: 'eq', value: '500' }] }
const line = { timestamp: '2026-10-13T00:55:00Z', unixNano: '1', namespace: 'apps', pod: 'api-a', container: 'app', message: 'failed' }

describe('logging investigation windows', () => {
  it('freezes executed times and preserves filters for returning to the original query', () => {
    const restored = contextFromExecutedQuery(query)
    expect(restored.range).toBe('custom')
    expect(restored.start).toBe(query.start)
    expect(restored.end).toBe(query.end)
    expect(restored.filters).toEqual(query.filters)
    expect(restored.keywords).toEqual(['failed'])
  })
  it('continues in the selected container without content filters and honors a smaller backend window', () => {
    expect(containerInvestigation(query, line)).toMatchObject({ scope: 'container', namespace: 'apps', pod: 'api-a', container: 'app', keyword: '', keywords: [], level: 'all', filters: [], start: '2026-10-13T00:50:00.000Z', end: '2026-10-13T01:00:00.000Z' })
    const small = containerInvestigation(query, line, 120)!
    expect(Date.parse(small.end) - Date.parse(small.start)).toBe(120000)
    expect(containerInvestigation(query, { ...line, pod: '' })).toBeUndefined()
    expect(containerInvestigation(query, { ...line, timestamp: 'invalid' })).toBeUndefined()
    expect(query.filters).toHaveLength(1)
  })
  it('offers a bounded catch-up without silently replacing the original gap', () => {
    const plan = loggingCatchupRange('2026-10-13T01:00:00Z', 60, Date.parse('2026-10-13T02:00:00Z'))!
    expect(plan).toEqual({ start: '2026-10-13T01:00:00.000Z', end: '2026-10-13T02:00:00.000Z', clippedStart: '2026-10-13T01:59:00.000Z', exceedsLimit: true, maxRangeSeconds: 60 })
    expect(loggingCatchupRange('invalid')).toBeUndefined()
    expect(loggingCatchupRange('2026-10-13T01:00:00Z', -1, Date.parse('2026-10-13T01:00:00Z'))).toMatchObject({ end: '2026-10-13T01:00:00.001Z', exceedsLimit: false, maxRangeSeconds: 21600 })
  })
  it('separates revoked access from ordinary expiry and explains known close reasons', () => {
    expect(tailAccessRevoked({ reason: 'permission_revoked' })).toBe(true)
    expect(tailAccessRevoked({ errorCode: 'LOGGING_PERMISSION_DENIED' })).toBe(true)
    expect(tailAccessRevoked({ code: 403 })).toBe(true)
    expect(tailAccessRevoked({ reason: 'expired' })).toBe(false)
    expect(tailCloseReason('expired')).toContain('到期')
    expect(tailCloseReason('unknown')).toContain('接收已停止')
  })
})
