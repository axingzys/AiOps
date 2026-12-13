import { expect, test, type Page } from '@playwright/test'
import { seedReadOnlySession } from './support/api-mock'
import { assertNoHorizontalOverflow, assertNoSeriousAccessibilityViolations } from './support/quality-gates'
import { TracingApiMock, defaultTracingStatus, defaultTracingTrace, tracingFixtureID, tracingFixtureURL } from './support/tracing-api-mock'

const apiBase = '/api/v1/plugins/kubernetes/clusters/4/tracing-workbench'
const externalSource = {
  id: 'central-tempo', name: '集中式链路存储', endpointOrigin: 'https://tempo.example.com',
  tenantConfigured: true, authMode: 'bearer', tlsMode: 'custom-ca',
  dataScope: { mode: 'shared', clusterAttribute: 'k8s.cluster.uid', clusterValue: 'cluster-e2e' },
}
const summary = {
  traceId: tracingFixtureID, rootServiceName: 'ids-report-client', rootTraceName: '/api/report',
  startTime: defaultTracingTrace.startTime, durationNs: '7940000', spanCount: 4, serviceCount: 2, errorCount: 1,
}

async function installPhase2(page: Page, options: { admin?: boolean; configured?: boolean; searchError?: number; empty?: boolean } = {}) {
  await seedReadOnlySession(page)
  const base = new TracingApiMock()
  await base.install(page)
  const searches: URL[] = [], diagnostics: URL[] = [], writes: { method: string; body: Record<string, unknown> }[] = []
  let connection: Record<string, unknown> = { ...defaultTracingStatus.connection }
  let generation = 1
  const status = () => ({
    ...defaultTracingStatus, configured: options.configured !== false, canManage: Boolean(options.admin),
    generation, connection: options.admin ? connection : undefined,
    capabilities: { traceById: true, search: true, diagnostics: true },
    externalSources: options.admin ? [externalSource] : undefined,
    externalSourcesState: options.admin ? 'ready' : undefined,
  })
  await page.route(`**${apiBase}/status`, route => route.fulfill({ json: { code: 0, data: status() } }))
  await page.route(`**${apiBase}/search?*`, async route => {
    expect(route.request().method()).toBe('GET')
    const url = new URL(route.request().url())
    searches.push(url)
    expect(url.searchParams.get('namespace')).toBe('apps')
    expect(url.searchParams.has('q')).toBe(false)
    if (options.searchError) {
      await route.fulfill({ status: options.searchError, json: {
        code: options.searchError, errorCode: options.searchError === 501 ? 'TRACE_SEARCH_UNSUPPORTED' : 'TRACE_SCOPE_DENIED',
        message: options.searchError === 501 ? '当前数据源不支持受控 TraceQL 搜索，可继续使用 Trace ID 查询' : '没有所选命名空间的链路读取权限',
      } })
    } else await route.fulfill({ json: { code: 0, data: { results: options.empty ? [] : [summary], warnings: [], truncated: false } } })
  })
  await page.route(`**${apiBase}/diagnostics?*`, async route => {
    expect(route.request().method()).toBe('GET')
    diagnostics.push(new URL(route.request().url()))
    await route.fulfill({ json: { code: 0, data: {
      checkedAt: '2026-10-20T04:00:00Z', state: options.configured === false ? 'unconfigured' : 'ready',
      capabilities: { traceById: true, search: true, diagnostics: true },
      checks: [
        { key: 'connection', status: options.configured === false ? 'warning' : 'pass', title: '数据源连接', message: options.configured === false ? '尚未配置链路数据源' : '查询接口检查通过' },
        { key: 'instrumentation', status: 'unknown', title: '业务采集', message: '连接可用不代表业务已上报，请用一次已知请求验证采集。' },
      ], suggestions: ['核对业务资源中的集群与命名空间属性。'],
    } } })
  })
  await page.route(`**${apiBase}/connection{,/test}`, async route => {
    const method = route.request().method(), body = route.request().postDataJSON()
    expect(['POST', 'PUT']).toContain(method)
    expect(body).toMatchObject({ kind: 'external', externalSourceId: externalSource.id, dataScope: externalSource.dataScope })
    for (const secretField of ['url', 'token', 'password', 'tenantId', 'headers', 'auth']) expect(body).not.toHaveProperty(secretField)
    writes.push({ method, body })
    if (method === 'PUT') { expect(body.expectedGeneration).toBe(generation); connection = body; generation++ }
    await route.fulfill({ json: { code: 0, data: { ...status(), tested: true } } })
  })
  await page.route(`**${apiBase}/traces/${tracingFixtureID}?*`, async route => {
    base.traceQueries.push(new URL(route.request().url()))
    const trace = structuredClone(defaultTracingTrace)
    trace.serviceCount = 2
    trace.spans[1]!.serviceName = 'redis-cache'
    trace.spans[1]!.resourceAttributes['service.name'] = 'redis-cache'
    trace.spans[1]!.status = 'error'
    await route.fulfill({ json: { code: 0, data: trace } })
  })
  return { base, searches, diagnostics, writes }
}

async function startSearch(page: Page) {
  await page.getByTestId('tracing-mode-search').click()
  await page.getByTestId('tracing-search-service').fill('ids-report-client')
  await page.getByTestId('tracing-search-min').fill('1')
  await page.getByTestId('tracing-search-max').fill('10')
  await page.getByTestId('tracing-search-submit').click()
}

test('条件搜索进入瀑布与服务关系并保留返回条件', async ({ page }, testInfo) => {
  const api = await installPhase2(page)
  await page.goto(tracingFixtureURL())
  await startSearch(page)
  await expect(page.getByTestId('tracing-search-results')).toContainText('/api/report')
  expect(api.searches[0]!.searchParams.get('serviceName')).toBe('ids-report-client')
  expect(api.searches[0]!.searchParams.get('minDurationMs')).toBe('1')
  expect(api.searches[0]!.searchParams.get('maxDurationMs')).toBe('10')
  await assertNoHorizontalOverflow(page)
  await assertNoSeriousAccessibilityViolations(page)
  await page.screenshot({ path: `node_modules/.cache/playwright/tracing-phase2-search-${testInfo.project.name}.png`, fullPage: true })
  await page.getByTestId(`tracing-search-row-${tracingFixtureID}`).click()
  await expect(page.getByTestId('trace-span-0000000000000001')).toBeVisible()
  await page.getByTestId('trace-view-services').click()
  const graph = page.getByTestId('trace-service-graph')
  await expect(graph).toContainText('当前链路的服务关系')
  await expect(graph).toContainText('redis-cache')
  await expect(graph.getByRole('table')).toContainText('ids-report-client')
  await assertNoHorizontalOverflow(page)
  await assertNoSeriousAccessibilityViolations(page)
  await page.screenshot({ path: `node_modules/.cache/playwright/tracing-phase2-services-${testInfo.project.name}.png`, fullPage: true })
  if (testInfo.project.name === 'desktop-1440') {
    await page.emulateMedia({ colorScheme: 'dark' })
    await assertNoSeriousAccessibilityViolations(page)
    await page.screenshot({ path: 'node_modules/.cache/playwright/tracing-phase2-services-dark.png', fullPage: true })
  }
  await page.getByTestId('tracing-search-back').click()
  await expect(page.getByTestId('tracing-search-service')).toHaveValue('ids-report-client')
  await expect(page.getByTestId('tracing-search-results')).toContainText('/api/report')
  api.base.assertSafeAndHandled()
})

for (const code of [403, 501]) {
  test(`搜索 ${code} 明确显示原因且保留直接查询入口`, async ({ page }) => {
    const api = await installPhase2(page, { searchError: code })
    await page.goto(tracingFixtureURL())
    await startSearch(page)
    await expect(page.getByTestId('tracing-search-results').getByRole('alert')).toContainText(code === 501 ? '不支持' : '权限')
    await expect(page.getByTestId('tracing-search-row-' + tracingFixtureID)).toHaveCount(0)
    await page.getByTestId('tracing-mode-id').click()
    await expect(page.getByTestId('tracing-trace-id')).toBeVisible()
    api.base.assertSafeAndHandled()
  })
}

test('没有搜索结果不推断未安装或未采集', async ({ page }) => {
  const api = await installPhase2(page, { empty: true })
  await page.goto(tracingFixtureURL())
  await startSearch(page)
  await expect(page.getByTestId('tracing-search-results')).toContainText(/没有|未找到/)
  await expect(page.getByTestId('tracing-search-results')).not.toContainText('未安装')
  api.base.assertSafeAndHandled()
})

test('未接入集群仍可查看接入指引并诊断', async ({ page }) => {
  const api = await installPhase2(page, { configured: false })
  await page.goto(tracingFixtureURL())
  await page.getByTestId('tracing-diagnostics-toggle').click()
  await expect(page.getByTestId('tracing-guide')).toContainText('采集')
  await expect(page.getByTestId('tracing-diagnostics-refresh')).toBeEnabled()
  await page.getByTestId('tracing-diagnostics-refresh').click()
  await expect(page.getByTestId('tracing-diagnostics')).toContainText('尚未配置链路数据源')
  expect(api.diagnostics).toHaveLength(2)
  expect(api.base.traceQueries).toHaveLength(0)
  await page.getByTestId('tracing-guide').locator('summary').click()
  await page.getByRole('button', { name: '自建采集与存储', exact: true }).click()
  await expect(page.getByLabel('应用链路采集环境变量示例')).toContainText('OTEL_RESOURCE_ATTRIBUTES')
  await expect(page.getByTestId('tracing-guide')).toContainText('不执行安装')
  await assertNoHorizontalOverflow(page)
  await assertNoSeriousAccessibilityViolations(page)
  api.base.assertSafeAndHandled()
})

test('外部源连接只发送注册源与固定集群范围', async ({ page }) => {
  const api = await installPhase2(page, { admin: true })
  await page.goto(tracingFixtureURL())
  await page.getByRole('button', { name: '连接设置', exact: true }).click()
  await page.locator('select[name=tracing-source-kind]').selectOption('external')
  await page.locator('select[name=tracing-external-source]').selectOption('central-tempo')
  await expect(page.getByText('https://tempo.example.com', { exact: true })).toBeVisible()
  await assertNoSeriousAccessibilityViolations(page)
  await page.getByRole('button', { name: '测试连接', exact: true }).click()
  await expect(page.getByRole('button', { name: '保存连接', exact: true })).toBeEnabled()
  await page.getByRole('button', { name: '保存连接', exact: true }).click()
  await expect.poll(() => api.writes.length).toBe(2)
  expect(api.writes.map(write => write.method)).toEqual(['POST', 'PUT'])
  await assertNoHorizontalOverflow(page)
  api.base.assertSafeAndHandled()
})

test('搜索分享链接与详情刷新保留错误筛选并可返回结果', async ({ page }) => {
  const api = await installPhase2(page)
  await page.goto(tracingFixtureURL() + '&mode=search&serviceName=redis-cache&minDurationMs=1&maxDurationMs=10&errorOnly=true')
  await expect(page.getByTestId('tracing-search-errors')).toBeChecked()
  await expect(page.getByTestId('tracing-search-results')).toContainText('/api/report')
  expect(api.searches[0]!.searchParams.get('serviceName')).toBe('redis-cache')
  expect(api.searches[0]!.searchParams.get('errorOnly')).toBe('true')
  await page.getByTestId(`tracing-search-row-${tracingFixtureID}`).click()
  await expect(page.getByTestId('trace-span-0000000000000001')).toBeVisible()
  await page.reload()
  await expect(page.getByTestId('trace-span-0000000000000001')).toBeVisible()
  await page.getByTestId('tracing-search-back').click()
  await expect(page.getByTestId('tracing-search-results')).toContainText('/api/report')
  await expect(page.getByTestId('tracing-search-service')).toHaveValue('redis-cache')
  await expect(page.getByTestId('tracing-search-errors')).toBeChecked()
  expect(api.searches.at(-1)!.searchParams.get('errorOnly')).toBe('true')
  api.base.assertSafeAndHandled()
})
