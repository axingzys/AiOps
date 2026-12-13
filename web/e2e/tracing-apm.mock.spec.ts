import { expect, test, type Page } from '@playwright/test'
import { seedReadOnlySession } from './support/api-mock'
import { assertNoHorizontalOverflow } from './support/quality-gates'
import { defaultTracingStatus, TracingApiMock, tracingFixtureEnd, tracingFixtureID, tracingFixtureStart, tracingFixtureURL } from './support/tracing-api-mock'

const base = '/api/v1/plugins/kubernetes/clusters/4/tracing-workbench'
const service = 'ids-event-bridge-client'
const row = { name: service, serviceNamespace: 'dev', requests: 100, failedRequests: 5, rpm: 35, errorRate: 5, successRate: 95, avgMs: 5, p95Ms: 40, apdex: .85 }
const secondService = { ...row, name: 'ids-report-client', serviceNamespace: 'reports' }
const instance = 'ids-event-bridge-client-7c6c5b5c7c-k4b6s'
const secondInstance = 'ids-report-client-66d74ffc74-k6q5z'
const endpoint = 'POST /events/{source-code}/{type-code}/publish'
const envelope = { items: [], total: 1, coverage: 'observed', lastObservedAt: tracingFixtureEnd, warnings: [], window: { start: tracingFixtureStart, end: tracingFixtureEnd, stepSeconds: 15, rollingSeconds: 60 }, scope: { clusterId: 4, namespace: 'apps' } }
async function setup(page: Page, tempo: boolean, token?: string) {
  await seedReadOnlySession(page, token)
  const shell = new TracingApiMock()
  await shell.install(page)
  await page.route(`**${base}/status`, route => route.fulfill({ json: { code: 0, data: { ...defaultTracingStatus, configured: tempo, readOnlyConfigured: tempo } } }))
  const calls: URL[] = []
  await page.route(`**${base}/apm/**`, async route => {
    const url = new URL(route.request().url())
    expect(route.request().method()).toBe('GET')
    expect(url.searchParams.get('namespace')).toBe('apps')
    calls.push(url)
    let data: Record<string, unknown> = { ...envelope }
    if (url.pathname.endsWith('/services')) {
      const matching = [row, secondService].filter(item => item.name.includes(url.searchParams.get('search') || ''))
      data = { ...data, items: matching, total: matching.length }
    }
    else {
      const current = [row, secondService].find(item => item.name === url.searchParams.get('serviceName'))!
      expect(current).toBeDefined()
      expect(url.searchParams.get('serviceNamespace')).toBe(current.serviceNamespace)
      const instanceRow = { ...current, name: current === row ? instance : secondInstance }
      if (url.pathname.endsWith('/service') || url.searchParams.has('entity')) {
        const summary = url.searchParams.has('entity') ? { ...current, name: url.searchParams.get('entity'), requests: 1, failedRequests: 1, errorRate: 100, successRate: 0 } : current
        data = { ...data, summary, trends: [{ time: tracingFixtureEnd, ...summary, p50Ms: 2, p75Ms: 3, p90Ms: 12, p99Ms: 88 }] }
      } else if (url.pathname.endsWith('/instances')) data.items = [instanceRow]
      else if (url.pathname.endsWith('/instance-rankings')) data.rankings = { rpm: [instanceRow], avgMs: [instanceRow], successRate: [instanceRow] }
      else if (url.pathname.endsWith('/endpoints')) data.items = [{ ...row, name: endpoint, requests: 1, failedRequests: 1, errorRate: 100 }, { ...row, name: 'event.delayed.ids:cti:eventback process', failedRequests: 0 }]
      else throw new Error('Unexpected metric URL: ' + url.pathname)
    }
    await route.fulfill({ json: { code: 0, data } })
  })
  return { calls, shell }
}

test('服务概览在 Tempo 未接入时独立查询，保留时间、服务分组和排序', async ({ page }) => {
  const { calls, shell } = await setup(page, false)
  await page.goto(tracingFixtureURL() + '&mode=services')
  const list = page.getByTestId('apm-list')
  await expect(list.getByRole('button', { name: service })).toBeVisible()
  await list.getByRole('button', { name: 'P95' }).click()
  await expect.poll(() => calls.at(-1)?.searchParams.get('sort')).toBe('p95Ms')
  await list.getByRole('button', { name: service }).click()
  await expect(page.getByTestId('apm-detail')).toContainText('链路查询尚未就绪')
  await expect(page.getByTestId('apm-endpoints')).toContainText('event.delayed.ids:cti:eventback process')
  await expect(page.getByTestId('apm-instances').getByRole('button', { name: instance })).toHaveCount(3)
  await expect(page.getByRole('img', { name: '响应时间分位数时间趋势' })).toBeVisible()
  await expect(page.getByTestId('apm-detail')).toContainText('0.85')
  await assertNoHorizontalOverflow(page)
  await page.getByRole('button', { name: '返回服务列表' }).click()
  await expect(list.getByRole('button', { name: service })).toBeFocused()
  expect(calls.at(-1)?.searchParams.get('start')).toBe(tracingFixtureStart)
  shell.assertSafeAndHandled()
})

test('从服务详情下钻到该时段的真实链路查询与瀑布图', async ({ page }) => {
  const { shell } = await setup(page, true)
  await page.route(`**${base}/search?*`, async route => {
    const params = new URL(route.request().url()).searchParams
    expect(params.get('serviceName')).toBe(service)
    expect(params.get('start')).toBe(tracingFixtureStart)
    expect(params.get('namespace')).toBe('apps')
    await route.fulfill({ json: { code: 0, data: { results: [{ traceId: tracingFixtureID, rootServiceName: service, rootTraceName: '/api/report', startTime: tracingFixtureStart, durationNs: '7940000', spanCount: 4, serviceCount: 1, errorCount: 0 }], warnings: [], truncated: false } } })
  })
  await page.goto(tracingFixtureURL() + '&mode=services&serviceName=' + service + '&serviceNamespace=dev')
  await page.getByRole('button', { name: '查此服务的链路' }).click()
  await page.getByTestId(`tracing-search-row-${tracingFixtureID}`).click()
  await expect(page.getByTestId('trace-span-0000000000000001')).toBeVisible()
  shell.assertSafeAndHandled()
})

test('低频失败端点优先展示，端点指标和瀑布图保留同一范围', async ({ page }) => {
  // Workspace ownership is derived from the JWT payload in the browser.
  const token = 'fixture.' + Buffer.from(JSON.stringify({ user_id: 42 })).toString('base64url') + '.fixture'
  const { calls, shell } = await setup(page, true, token)
  await page.route(`**${base}/search?*`, async route => {
    const params = new URL(route.request().url()).searchParams
    expect(params.get('endpoint')).toBe(endpoint)
    expect(params.get('errorOnly')).toBe('true')
    expect(params.get('serviceNamespace')).toBe('dev')
    expect(params.get('start')).toBe(tracingFixtureStart)
    await route.fulfill({ json: { code: 0, data: { results: [{ traceId: tracingFixtureID, matchingSpanId: '0000000000000001', rootServiceName: service, rootTraceName: endpoint, startTime: tracingFixtureStart, durationNs: '7940000', spanCount: 4, serviceCount: 1, errorCount: 1 }], warnings: [], truncated: false } } })
  })
  await page.goto(tracingFixtureURL() + '&mode=services&serviceName=' + service + '&serviceNamespace=dev')
  const endpoints = page.getByTestId('apm-endpoints')
  await expect(endpoints.getByRole('button', { name: '失败数' })).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByTestId('apm-detail')).toContainText('5 次失败 / 100 次请求')
  await expect(endpoints.locator('tbody tr').first()).toContainText(endpoint)
  await endpoints.getByRole('button', { name: endpoint }).click()
  const detail = page.getByTestId('apm-entity-detail')
  await expect(detail.getByRole('heading', { name: endpoint })).toBeVisible()
  await expect(page.getByTestId('tracing-mode-endpoints')).toHaveAttribute('aria-pressed', 'true')
  expect(new URL(page.url()).searchParams.get('apmEntity')).toBe(endpoint)
  expect(new URL(page.url()).searchParams.get('workspaceId')).toBeTruthy()
  await page.reload()
  await expect(detail.getByRole('heading', { name: endpoint })).toBeVisible()
  await expect(endpoints.getByRole('button', { name: endpoint })).toHaveAttribute('aria-current', 'true')
  await expect(page.getByRole('img', { name: '成功率时间趋势' })).toBeVisible()
  expect(calls.some(url => url.searchParams.get('entity') === endpoint && url.searchParams.get('start') === tracingFixtureStart)).toBeTruthy()
  await assertNoHorizontalOverflow(page)
  await detail.getByRole('button', { name: '查失败链路' }).click()
  await page.getByTestId(`tracing-search-row-${tracingFixtureID}`).click()
  await expect(page.getByTestId('trace-span-0000000000000001')).toBeVisible()
  expect(new URL(page.url()).searchParams.get('spanId')).toBe('0000000000000001')
  await page.getByRole('button', { name: '返回端点', exact: true }).click()
  await expect(detail.getByRole('heading', { name: endpoint })).toBeVisible()
  shell.assertSafeAndHandled()
})

test('实例页切换服务后重新选择首个实例，时段与链路筛选保持一致', async ({ page }) => {
  const { calls, shell } = await setup(page, true)
  await page.route(`**${base}/search?*`, async route => {
    const params = new URL(route.request().url()).searchParams
    expect(params.get('instance')).toBe(secondInstance)
    expect(params.get('namespace')).toBe('apps')
    expect(params.get('serviceName')).toBe(secondService.name)
    expect(params.get('serviceNamespace')).toBe(secondService.serviceNamespace)
    expect(params.get('start')).toBe(tracingFixtureStart)
    expect(params.get('end')).toBe(tracingFixtureEnd)
    await route.fulfill({ json: { code: 0, data: { results: [], warnings: [], truncated: false } } })
  })
  await page.goto(tracingFixtureURL() + '&mode=services&serviceName=' + service + '&serviceNamespace=dev')
  await page.getByTestId('tracing-mode-instances').click()
  const detail = page.getByTestId('apm-entity-detail')
  await expect(detail.getByRole('heading', { name: instance })).toBeVisible()
  const switcher = page.getByRole('combobox', { name: '切换服务' })
  await switcher.press('ArrowDown')
  await switcher.fill('ids-report')
  await expect.poll(() => calls.some(url => url.pathname.endsWith('/apm/services') && url.searchParams.get('search') === 'ids-report')).toBe(true)
  await page.getByRole('option', { name: /ids-report-client/ }).click()
  await expect(detail.getByRole('heading', { name: secondInstance })).toBeVisible()
  await expect(page.getByTestId('tracing-mode-instances')).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByRole('img', { name: '成功率时间趋势' })).toBeVisible()
  await assertNoHorizontalOverflow(page)
  await detail.getByRole('button', { name: '查链路', exact: true }).click()
  await expect(page.getByTestId('tracing-mode-search')).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByText(secondInstance, { exact: false })).toBeVisible()
  shell.assertSafeAndHandled()
})

for (const allNamespaces of [true, false]) {
  test(`不能枚举命名空间时按平台范围提供查询入口（allNamespaces=${allNamespaces}）`, async ({ page }) => {
    const { calls, shell } = await setup(page, false)
    await page.route('**/api/v1/plugins/kubernetes/resources/namespaces?*', route =>
      route.fulfill({ status: 403, json: { code: 403, message: '当前凭据不能列出命名空间' } }))
    await page.route(`**${base}/status`, route =>
      route.fulfill({ json: { code: 0, data: { ...defaultTracingStatus, allNamespaces, allowedNamespaces: allNamespaces ? [] : ['apps'] } } }))
    await page.goto('/kubernetes/tracing?clusterId=4&mode=services')
    if (allNamespaces) {
      await expect(page.getByTestId('apm-overview')).toContainText('请输入业务命名空间')
      const input = page.getByRole('textbox', { name: '指标业务命名空间' })
      await input.fill('apps')
      await input.press('Enter')
    } else {
      const selector = page.getByRole('combobox', { name: '指标业务命名空间' })
      await selector.fill('unassigned')
      await expect(page.getByRole('option', { name: 'unassigned' })).toHaveCount(0)
      await selector.press('Escape')
    }
    await expect(page.getByTestId('apm-list')).toContainText(service)
    await expect(page.locator('.el-message--error')).toHaveCount(0)
    expect(calls.every(url => url.searchParams.get('namespace') === 'apps')).toBe(true)
    shell.assertSafeAndHandled()
  })
}

test('浏览器请求读取独立时序，并用同一范围打开 Fetch 链路', async ({ page }) => {
  const { shell } = await setup(page, true)
  const browser = { ...row, name: 'ids-seat-web', requests: 42, errorRate: 10, avgMs: 32 }
  await page.route(`**${base}/apm/browser-services?*`, route => route.fulfill({
    json: { code: 0, data: { ...envelope, items: [browser] } },
  }))
  await page.route(`**${base}/apm/browser?*`, route => route.fulfill({
    json: { code: 0, data: { ...envelope, summary: browser, lastMinute: { ...browser, successRate: 75, avgMs: 48 },
      trends: [{ ...browser, time: tracingFixtureEnd, p50Ms: 25, p95Ms: 50, p99Ms: 75 }] } },
  }))
  await page.route(`**${base}/search?*`, route => {
    const params = new URL(route.request().url()).searchParams
    expect(params.get('apmSignal')).toBe('browser')
    expect(params.get('serviceName')).toBe(browser.name)
    expect(params.get('namespace')).toBe('apps')
    expect(params.get('start')).toBe(tracingFixtureStart)
    return route.fulfill({ json: { code: 0, data: { results: [{
      traceId: tracingFixtureID, matchingSpanId: '0000000000000001', rootServiceName: browser.name, rootTraceName: 'fetch',
      startTime: tracingFixtureStart, durationNs: '7940000', spanCount: 4, serviceCount: 1, errorCount: 1,
    }], warnings: [], truncated: false } } })
  })
  await page.goto(tracingFixtureURL() + '&mode=services')
  await page.getByTestId('tracing-mode-browser').click()
  await page.getByTestId('apm-list').getByRole('button', { name: browser.name }).click()
  const panel = page.getByTestId('apm-browser')
  await expect(panel).toContainText('42 次')
  await expect(panel).toContainText('75 %')
  await expect(panel).toContainText('48 ms')
  await expect(page.getByRole('img', { name: '响应时间分位数时间趋势' })).toBeVisible()
  await assertNoHorizontalOverflow(page)
  await panel.getByRole('button', { name: '查浏览器链路' }).click()
  await page.getByTestId(`tracing-search-row-${tracingFixtureID}`).click()
  await expect(page.getByTestId('trace-span-0000000000000001')).toBeVisible()
  await page.getByRole('button', { name: '返回浏览器请求' }).click()
  await expect(panel).toContainText(browser.name)
  shell.assertSafeAndHandled()
})

test('服务拓扑按服务和层数聚焦，调用两端随链路搜索传递', async ({ page }) => {
  const { shell } = await setup(page, true)
  const source = { name: 'ids-bff-client', serviceNamespace: 'apps' }
  const target = { name: 'ids-report-client', serviceNamespace: 'apps' }
  const edge = { source, target, rpm: 11, requests: 110, failedRequests: 3, errorRate: 2.73, avgMs: 16 }
  const queries: URL[] = []
  await page.route(`**${base}/apm/topology?*`, route => {
    queries.push(new URL(route.request().url()))
    return route.fulfill({ json: { code: 0, data: { ...envelope, edges: [edge], services: [source, target] } } })
  })
  await page.route(`**${base}/search?*`, route => {
    const params = new URL(route.request().url()).searchParams
    expect(params.get('apmSignal')).toBe('topology')
    expect(params.get('serviceName')).toBe(target.name)
    expect(params.get('callerServiceName')).toBe(source.name)
    expect(params.get('callerServiceNamespace')).toBe(source.serviceNamespace)
    expect(params.get('errorOnly')).toBe('true')
    return route.fulfill({ json: { code: 0, data: { results: [], warnings: [], truncated: false } } })
  })
  await page.goto(tracingFixtureURL() + '&mode=services&apmView=topology')
  const topology = page.getByTestId('apm-topology')
  await expect(topology.getByRole('img', { name: '服务调用关系图' })).toBeVisible()
  await expect(topology.getByRole('table')).toContainText('2.73%')
  await topology.getByRole('button', { name: source.name, exact: true }).click()
  const depth = topology.getByRole('combobox', { name: '拓扑层数' })
  await depth.press('ArrowDown')
  await page.getByRole('option', { name: '2 跳' }).click()
  await expect.poll(() => queries.some(url => url.searchParams.get('serviceName') === source.name && url.searchParams.get('depth') === '2')).toBe(true)
  await assertNoHorizontalOverflow(page)
  await topology.getByRole('button', { name: '查失败链路' }).click()
  await expect(page.getByText(source.name + ' → ' + target.name, { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '返回服务拓扑' }).click()
  await expect(topology.getByRole('table')).toContainText(target.name)
  const restored = new URL(page.url()).searchParams
  expect(restored.get('serviceName')).toBe(source.name)
  expect(restored.get('apmDepth')).toBe('2')
  shell.assertSafeAndHandled()
})

test('服务拓扑节点检视面板点击追踪异常链路时完整保留目标服务并支持返回拓扑', async ({ page }) => {
  const { shell } = await setup(page, true)
  const web = { name: 'ids-seat-web', serviceNamespace: 'apps', browserEntry: true, rpm: 40, requests: 400, failedRequests: 20, errorRate: 5, p95Ms: 120 }
  const bff = { name: 'ids-bff-client', serviceNamespace: 'apps', rpm: 46, requests: 460, failedRequests: 21, errorRate: 4.56, p95Ms: 451, apdex: 0.93 }
  const edge = { source: { name: web.name, serviceNamespace: web.serviceNamespace }, target: { name: bff.name, serviceNamespace: bff.serviceNamespace }, rpm: 31, requests: 310, failedRequests: 20, errorRate: 6.45, avgMs: 42, p95Ms: 410 }
  await page.route(`**${base}/apm/topology?*`, route =>
    route.fulfill({ json: { code: 0, data: { ...envelope, edges: [edge], services: [web, bff], nodes: [web, bff] } } }))
  const searches: URLSearchParams[] = []
  await page.route(`**${base}/search?*`, route => {
    const params = new URL(route.request().url()).searchParams
    searches.push(params)
    return route.fulfill({ json: { code: 0, data: { results: [], warnings: [], truncated: false } } })
  })
  await page.goto(tracingFixtureURL() + '&mode=services&apmView=topology')
  const topology = page.getByTestId('apm-topology')
  await topology.locator('tbody tr td').nth(1).click()
  await topology.getByRole('button', { name: /被调方.*ids-bff-client/ }).click()
  await topology.getByRole('button', { name: '追踪异常链路' }).click()
  await expect(page.getByTestId('tracing-search-service')).toHaveValue('ids-bff-client')
  expect(searches).toHaveLength(1)
  expect(searches[0]!.get('serviceName')).toBe('ids-bff-client')
  expect(searches[0]!.get('serviceNamespace')).toBe('apps')
  expect(searches[0]!.get('errorOnly')).toBe('true')
  await page.getByRole('button', { name: '返回服务拓扑' }).click()
  await expect(topology.getByRole('table')).toContainText('ids-bff-client')
  shell.assertSafeAndHandled()
})
