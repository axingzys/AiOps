import { afterEach, describe, expect, it } from 'vitest'
import type { LoggingLogLine } from '@/api/kubernetes'
import {
  LOG_VIEWER_DISPLAY_KEY,
  analyzeStackFolding,
  buildSmartJsonSummary,
  compileLocalFindPattern,
  computeLoadedLogFacets,
  extractEmbeddedJson,
  formatLogTimestamp,
  readLogViewerDisplayPreferences,
  tokenizeDiagnosticText,
  validateQueryRegexTerms,
  writeLogViewerDisplayPreferences,
} from './loggingEnhancements'

afterEach(() => {
  localStorage.removeItem(LOG_VIEWER_DISPLAY_KEY)
})

describe('loggingEnhancements', () => {
  it('validates query regex terms and local regex search safely', () => {
    expect(validateQueryRegexTerms(['timeout.*500'], '')).toBeUndefined()
    expect(validateQueryRegexTerms(['error([500'], '')).toContain('不是合法正则表达式')

    const literal = compileLocalFindPattern('a+b(c)', { regex: false })
    expect(literal.error).toBeUndefined()
    expect(literal.pattern?.test('prefix a+b(c) suffix')).toBe(true)

    const validRegex = compileLocalFindPattern('status=(500|502)', { regex: true })
    expect(validRegex.error).toBeUndefined()
    expect(validRegex.pattern?.test('status=502 bad gateway')).toBe(true)

    const brokenRegex = compileLocalFindPattern('status=(500', { regex: true })
    expect(brokenRegex.error).toBeTruthy()
    expect(brokenRegex.pattern).toBeUndefined()
  })

  it('formats timestamps with optional exact milliseconds from unixNano or ISO strings', () => {
    const withoutMs = formatLogTimestamp('2026-12-10T15:01:05.418Z', {
      timeZone: 'Asia/Shanghai',
      showMillis: false,
    })
    expect(withoutMs).toContain('23:01:05')
    expect(withoutMs).not.toContain('.418')

    const withMsFromNano = formatLogTimestamp('2026-12-10T15:01:05Z', {
      timeZone: 'Asia/Shanghai',
      showMillis: true,
      unixNano: '1796914865079123456',
    })
    expect(withMsFromNano).toMatch(/23:01:05\.079$/)
  })

  it('extracts pure and prefixed JSON blocks and builds smart field summaries', () => {
    const mixed = '2026-12-10 23:01:05 INFO [http-nio-8080-exec-2] {"method":"POST","path":"/api/v1/orders","status":502,"costMs":1420,"msg":"upstream gateway timeout"}'
    const extracted = extractEmbeddedJson(mixed)
    expect(extracted?.prefix).toContain('http-nio-8080-exec-2')
    expect(extracted?.pretty).toContain('"status": 502')

    const summary = buildSmartJsonSummary(mixed)
    expect(summary?.headline).toBe('upstream gateway timeout')
    expect(summary?.badges).toEqual(
      expect.arrayContaining([
        { label: 'POST /api/v1/orders', tone: 'method' },
        { label: 'status=502', tone: 'err' },
        { label: '1420ms', tone: 'slow' },
      ]),
    )
  })

  it('folds long multiline stack traces while preserving headline and Caused by lines', () => {
    const shortLine = 'multiline error\n  at checkout.process (worker.go:42)'
    expect(analyzeStackFolding(shortLine).foldable).toBe(false)

    const javaStack = [
      'java.sql.SQLTransientConnectionException: HikariPool-1 - Connection is not available',
      '\tat com.zaxxer.hikari.pool.HikariPool.createTimeoutException(HikariPool.java:696)',
      '\tat com.zaxxer.hikari.pool.HikariPool.getConnection(HikariPool.java:197)',
      '\tat com.ids.order.OrderRepository.save(OrderRepository.java:88)',
      '\tat com.ids.order.OrderService.create(OrderService.java:54)',
      'Caused by: java.net.SocketTimeoutException: connect timed out',
      '\tat java.base/sun.nio.ch.NioSocketImpl.connect(NioSocketImpl.java:592)',
      '\tat java.base/java.net.Socket.connect(Socket.java:633)',
    ].join('\n')

    const folded = analyzeStackFolding(javaStack)
    expect(folded.foldable).toBe(true)
    expect(folded.previewText).toContain('SQLTransientConnectionException')
    expect(folded.previewText).toContain('Caused by: java.net.SocketTimeoutException')
    expect(folded.hiddenLineCount).toBe(5)
  })

  it('tokenizes exceptions, HTTP 5xx codes, and slow latencies without HTML', () => {
    const tokens = tokenizeDiagnosticText('HTTP/1.1 504 SocketTimeoutException after 1520ms (db 12ms)')
    expect(tokens.filter(t => t.kind !== 'plain')).toEqual([
      { text: 'HTTP/1.1 504', kind: 'httpErr' },
      { text: 'SocketTimeoutException', kind: 'exception' },
      { text: '1520ms', kind: 'latencySlow' },
      { text: '12ms', kind: 'latency' },
    ])
  })

  it('aggregates Quick Facets for Pods, containers, levels, and structured JSON fields', () => {
    const lines: LoggingLogLine[] = [
      { timestamp: '2026-12-10T01:00:00Z', unixNano: '1', pod: 'ids-bff-1', container: 'app', level: 'error', message: '{"status":500,"service":"ids-bff","msg":"fail"}' },
      { timestamp: '2026-12-10T01:00:01Z', unixNano: '2', pod: 'ids-bff-1', container: 'app', level: 'error', message: '{"status":500,"service":"ids-bff","msg":"fail2"}' },
      { timestamp: '2026-12-10T01:00:02Z', unixNano: '3', pod: 'ids-uac-2', container: 'sidecar', level: 'info', message: '{"status":200,"service":"ids-uac","msg":"ok"}' },
    ]
    const facets = computeLoadedLogFacets(lines)
    const podFacet = facets.find(g => g.key === 'pod')
    expect(podFacet?.buckets[0]).toMatchObject({ value: 'ids-bff-1', count: 2, percentage: 67 })
    expect(facets.some(g => g.key === 'container')).toBe(true)
    expect(facets.some(g => g.key === 'json:status')).toBe(true)
  })

  it('persists only boolean viewer display preferences', () => {
    writeLogViewerDisplayPreferences({ showMillis: true, smartSummary: false, foldStacks: true, extra: 'secret' } as any)
    expect(localStorage.getItem(LOG_VIEWER_DISPLAY_KEY)).not.toContain('secret')
    expect(readLogViewerDisplayPreferences()).toEqual({ showMillis: true, smartSummary: false, foldStacks: true })
  })
})
