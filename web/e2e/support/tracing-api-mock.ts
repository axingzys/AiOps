import { expect, type Page } from '@playwright/test'
import { WorkbenchApiMock, defaultLoggingQuery, defaultLoggingStatus } from './workbench-api-mock'
import { mockMenus } from '../fixtures/kubernetes'

export const tracingFixtureID = '863ac2e631d154f8928f12fafca6076f'
export const tracingFixtureStart = '2026-10-17T16:44:00.000Z'
export const tracingFixtureEnd = '2026-10-17T16:45:00.000Z'
export const tracingFixtureRoot = '0000000000000001'
export const tracingFixtureExists = '0000000000000002'
export const tracingFixtureEval = '0000000000000003'
export const tracingFixtureSelect = '0000000000000004'

const basePath = '/api/v1/plugins/kubernetes/clusters/4/tracing-workbench'

export const defaultTracingStatus = {
  configured: true,
  canManage: false,
  generation: 1,
  connection: {
    namespace: 'observability', serviceName: 'tempo', port: 3200,
    dataScope: { mode: 'dedicated' },
  },
  readOnlyConfigured: true,
  state: 'configured',
  message: '',
  allowedNamespaces: ['apps'],
  allNamespaces: false,
  limits: { maxSpans: 5000, maxRangeHours: 168 },
}

const spanFixture = (
  spanId: string, name: string, durationNs: string, offsetNs: string,
  parentSpanId = tracingFixtureRoot,
) => ({
  spanId, parentSpanId, serviceName: 'ids-report-client', name,
  kind: parentSpanId ? 'client' : 'server', status: 'ok',
  startTime: new Date(Date.parse('2026-10-17T16:44:25.740Z') + Number(offsetNs) / 1e6).toISOString(),
  durationNs, offsetNs,
  attributes: { 'http.route': '/api/report', 'db.operation': name },
  resourceAttributes: {
    'service.name': 'ids-report-client', 'k8s.namespace.name': 'apps',
    'k8s.pod.name': 'ids-report-client-demo', 'k8s.container.name': 'app',
  },
  events: [],
  logsContext: {
    namespace: 'apps', pod: 'ids-report-client-demo', container: 'app',
    traceId: tracingFixtureID, spanId, start: tracingFixtureStart, end: tracingFixtureEnd,
  },
})

export const defaultTracingTrace = {
  traceId: tracingFixtureID,
  startTime: '2026-10-17T16:44:25.740Z',
  durationNs: '7940000', spanCount: 4, serviceCount: 1,
  rootSpanIds: [tracingFixtureRoot],
  spans: [
    spanFixture(tracingFixtureRoot, '/api/report', '7940000', '0', ''),
    spanFixture(tracingFixtureExists, 'EXISTS', '573760', '711000'),
    spanFixture(tracingFixtureEval, 'EVAL', '712220', '1460000'),
    spanFixture(tracingFixtureSelect, 'SELECT', '2360000', '4830000'),
  ],
  warnings: [],
}

type Failure = 403 | 404 | 503

export interface TracingMockOptions {
  tracing?: boolean
  logging?: boolean
  traceFailure?: Failure
  emptyTrace?: boolean
  logsFailure?: 403 | 503
  emptyLogs?: boolean
  statusFailure?: 403 | 503
}

/** Reuses the closed-world application shell; no request reaches a real cluster. */
export class TracingApiMock {
  readonly shell: WorkbenchApiMock
  readonly traceQueries: URL[] = []
  readonly logQueries: Record<string, unknown>[] = []
  readonly unexpected: string[] = []

  constructor(readonly options: TracingMockOptions = {}) {
    this.shell = new WorkbenchApiMock({
      loggingStatusResponses: [{ data: options.logging === false
        ? { ...defaultLoggingStatus, bound: false, mode: 'not_configured', health: { ready: false, status: 'not_configured' } }
        : defaultLoggingStatus }],
    })
  }

  async install(page: Page) {
    await this.shell.install(page)
    // The sidebar consumes the permission-filtered API, not plugin.getMenus().
    // Keep this feature's menu fixture local so the navigation flow is exercised.
    await page.route('**/api/v1/menus/user', async route => {
      expect(route.request().method()).toBe('GET')
      const parent = mockMenus[0]!
      await route.fulfill({ json: { code: 0, data: [{ ...parent, children: [
        ...parent.children,
        { ID: 102, parentId: parent.ID, name: '日志查询', path: '/kubernetes/logging', icon: 'Document', sort: 5, status: 1, visible: 1 },
        { ID: 103, parentId: parent.ID, name: '链路追踪', path: '/kubernetes/tracing', icon: 'Connection', sort: 5, status: 1, visible: 1 },
      ] }] } })
    })
    await page.route('**/api/v1/plugins/kubernetes/resources/namespaces?*', async route => {
      expect(route.request().method()).toBe('GET')
      expect(new URL(route.request().url()).searchParams.get('clusterId')).toBe('4')
      await route.fulfill({ json: { code: 0, data: [{ name: 'apps' }] } })
    })
    await page.route(`**${basePath}/**`, async route => {
      const request = route.request()
      const url = new URL(request.url())
      if (request.method() !== 'GET') {
        this.unexpected.push(`${request.method()} ${url.pathname}`)
        await route.fulfill({ status: 405, json: { code: 405, message: '只读测试不允许写入', data: null } })
        return
      }
      if (url.pathname === `${basePath}/status`) {
        if (this.options.statusFailure) {
          await route.fulfill({ status: this.options.statusFailure, json: {
            code: this.options.statusFailure,
            errorCode: this.options.statusFailure === 403 ? 'TRACING_PERMISSION_DENIED' : 'TRACING_ACCESS_UNAVAILABLE',
            message: this.options.statusFailure === 403 ? '无权查看链路配置' : '链路连接不可用', data: null,
          } })
          return
        }
        await route.fulfill({ json: { code: 0, data: this.options.tracing === false
          ? { ...defaultTracingStatus, configured: false, generation: 0, connection: undefined, state: 'unconfigured' }
          : defaultTracingStatus } })
        return
      }
      if (url.pathname === `${basePath}/traces/${tracingFixtureID}`) {
        this.traceQueries.push(url)
        if (this.options.traceFailure) {
          const messages = { 403: '无权查看此链路', 404: '未找到链路', 503: '链路连接不可用' }
          const errorCodes = { 403: 'TRACE_SCOPE_DENIED', 404: 'TRACE_NOT_FOUND', 503: 'TRACING_READONLY_UNAVAILABLE' }
          await route.fulfill({ status: this.options.traceFailure, json: {
            code: this.options.traceFailure, errorCode: errorCodes[this.options.traceFailure],
            message: messages[this.options.traceFailure], data: null,
          } })
          return
        }
        await route.fulfill({ json: { code: 0, data: this.options.emptyTrace
          ? { ...defaultTracingTrace, spans: [], spanCount: 0, rootSpanIds: [] }
          : defaultTracingTrace } })
        return
      }
      this.unexpected.push(`${request.method()} ${url.pathname}`)
      await route.fulfill({ status: 500, json: { code: 500, message: '未匹配链路测试接口', data: null } })
    })
    await page.route('**/logging-workbench/context-query', async route => {
      expect(route.request().method()).toBe('POST')
      const query = route.request().postDataJSON() as Record<string, unknown>
      this.logQueries.push(query)
      if (this.options.logsFailure) {
        await route.fulfill({ status: this.options.logsFailure, json: {
          code: this.options.logsFailure,
          message: this.options.logsFailure === 403 ? '无权查询此命名空间的日志' : '日志数据源连接不可用', data: null,
        } })
        return
      }
      const keywords = query.keywords as string[] | undefined
      const matchesSpan = (spanId: string) => keywords?.some(pattern => query.keywordMode === 'regex'
        ? new RegExp(pattern, 'i').test(JSON.stringify({ span_id: spanId })) : pattern === spanId)
      const message = matchesSpan(tracingFixtureExists)
        ? '缓存存在，授权校验通过'
        : matchesSpan(tracingFixtureSelect) ? '报表查询完成，返回 12 条记录' : '请求完成，状态码 200'
      const lines = this.options.emptyLogs ? [] : [{
        ...defaultLoggingQuery.lines[0],
        timestamp: '2026-10-17T16:44:25.741Z', unixNano: '1792255465741000000',
        namespace: 'apps', pod: 'ids-report-client-demo', container: 'app', message,
      }]
      await route.fulfill({ json: { code: 0, data: {
        ...defaultLoggingQuery, lines, stats: { totalLines: lines.length, durationMs: 5 },
      } } })
    })
  }

  assertSafeAndHandled() {
    expect(this.unexpected, 'tracing workbench attempted an unexpected or mutating API request').toEqual([])
    this.shell.assertSafeAndHandled()
  }
}

export function tracingFixtureURL(withTrace = false) {
  const query = new URLSearchParams({ clusterId: '4', namespace: 'apps', start: tracingFixtureStart, end: tracingFixtureEnd })
  if (withTrace) query.set('traceId', tracingFixtureID)
  return `/kubernetes/tracing?${query}`
}
