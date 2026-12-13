import { describe, expect, it } from 'vitest'
import { formatLoadedLogExport, type LoadedLoggingSnapshot } from './loggingLoadedExport'

const repeated = {
  timestamp: '2026-10-13T01:00:00.000000001Z',
  unixNano: '1791853200000000001',
  namespace: 'apps', pod: 'api-1', container: 'app',
  message: '失败 <script>alert(1)</script>\n  at main.go:42',
  labels: { stream: 'stderr', request_id: 'req-42' },
}
const snapshot: LoadedLoggingSnapshot = {
  clusterId: 7, queryId: 'first-query', truncated: true,
  query: {
    scope: 'namespace', namespace: 'apps', start: '2026-10-13T00:00:00Z',
    end: '2026-10-13T02:00:00Z', limit: 1, direction: 'backward', cursor: 'older-page',
    filters: [{ source: 'json', field: 'request_id', operator: 'eq', value: 'req-42' }],
  },
  lines: [repeated, repeated, { ...repeated, message: 'from the next page' }],
}

describe('loaded logging export', () => {
  it('preserves all pages, duplicate occurrences, nanoseconds and labels in JSON', () => {
    const file = formatLoadedLogExport(snapshot, 'json', '2026-10-13T03:00:00Z')
    const data = JSON.parse(file.content)
    expect(data.lines).toEqual(snapshot.lines)
    expect(data.metadata).toMatchObject({
      source: 'loaded', loadedLines: 3, truncated: true, queryId: 'first-query',
      exportedAt: '2026-10-13T03:00:00Z', query: { limit: 1, filters: snapshot.query.filters },
    })
    expect(data.metadata.query).not.toHaveProperty('cursor')
    expect(snapshot.query.cursor).toBe('older-page')
    expect(file.mimeType).toBe('application/json;charset=utf-8')
  })

  it('keeps multiline text and ordering and explains incomplete results in the file', () => {
    const file = formatLoadedLogExport(snapshot, 'text')
    expect(file.content).toContain('# 已加载: 3 行；查询范围内仍有未加载日志')
    expect(file.content.split(repeated.message)).toHaveLength(3)
    expect(file.content).toContain(`${repeated.timestamp} apps/api-1/app ${repeated.message}`)
    expect(file.content).toMatch(/from the next page\n$/)
    expect(file.extension).toBe('txt')
  })
})
