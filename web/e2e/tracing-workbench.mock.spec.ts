import { expect, test, type Page } from '@playwright/test'
import { seedReadOnlySession } from './support/api-mock'
import { assertNoHorizontalOverflow, assertNoSeriousAccessibilityViolations } from './support/quality-gates'
import { defaultLoggingQuery } from './support/workbench-api-mock'
import {
  TracingApiMock, tracingFixtureEnd, tracingFixtureExists, tracingFixtureID,
  tracingFixtureRoot, tracingFixtureStart, tracingFixtureURL,
} from './support/tracing-api-mock'

async function queryTrace(page: Page) {
  await page.getByTestId('tracing-trace-id').fill(tracingFixtureID)
  await page.getByRole('button', { name: '查询链路', exact: true }).click()
}

async function showLogs(page: Page) {
  const tab = page.getByRole('tab', { name: '关联日志', exact: true })
  if (await tab.isVisible()) await tab.click()
}

test('待查询提示居中，前往日志查询带上命名空间和时间', async ({ page }) => {
  await seedReadOnlySession(page)
  const api = new TracingApiMock()
  await api.install(page)
  await page.goto(tracingFixtureURL())
  const panel = page.getByTestId('tracing-empty')
  const title = panel.getByRole('heading', { name: '输入链路 ID，开始排查' })
  const logging = panel.getByRole('button', { name: '前往日志查询' })
  await expect(logging).toBeVisible()
  await expect(panel).toContainText('粘贴日志中的 Trace ID，按请求发生的时间范围查询。')
  const panelBounds = (await panel.boundingBox())!
  const center = panelBounds.x + panelBounds.width / 2
  expect(panelBounds.height).toBeLessThan(210)
  for (const item of [title, logging]) {
    const bounds = (await item.boundingBox())!
    expect(Math.abs(bounds.x + bounds.width / 2 - center)).toBeLessThan(2)
  }
  expect(api.traceQueries).toHaveLength(0)
  await assertNoHorizontalOverflow(page)
  await logging.click()
  await expect(page).toHaveURL(/\/kubernetes\/logging\?/)
  const { searchParams } = new URL(page.url())
  expect(searchParams.get('clusterId')).toBe('4')
  expect(searchParams.get('namespace')).toBe('apps')
  expect(searchParams.get('start')).toBe(tracingFixtureStart)
  expect(searchParams.get('end')).toBe(tracingFixtureEnd)
  api.assertSafeAndHandled()
})

test('从日志页侧栏的链路追踪入口进入工作台', async ({ page }) => {
  await seedReadOnlySession(page)
  await page.addInitScript(() => localStorage.setItem('opshub.layout.sidebarCollapsed', 'false'))
  const api = new TracingApiMock({ tracing: false })
  await api.install(page)
  await page.goto('/kubernetes/logging?clusterId=4&namespace=apps')
  await expect(page.getByRole('heading', { name: '日志查询', exact: true })).toBeVisible()

  const sidebar = page.locator('#primary-navigation')
  if (!(await sidebar.isVisible())) await page.getByRole('button', { name: '打开导航', exact: true }).click()
  const entry = sidebar.getByRole('menuitem', { name: '链路追踪', exact: true })
  await expect(entry).toBeVisible()
  await entry.click()

  await expect(page).toHaveURL(/\/kubernetes\/tracing(?:\?|$)/)
  await expect(page.getByTestId('tracing-workbench')).toBeVisible()
  await expect(page.getByTestId('tracing-trace-id')).toBeVisible()
  expect(api.traceQueries).toHaveLength(0)
  api.assertSafeAndHandled()
})

test('Trace ID 查询与调用片段日志联动保留命名空间和时间范围', async ({ page }, testInfo) => {
  await seedReadOnlySession(page)
  const api = new TracingApiMock()
  await api.install(page)
  await page.goto(tracingFixtureURL())
  await expect(page.getByTestId('tracing-workbench')).toBeVisible()
  expect(api.traceQueries).toHaveLength(0)
  await queryTrace(page)
  await expect(page.getByTestId(`trace-span-${tracingFixtureRoot}`)).toBeVisible()
  expect(api.traceQueries).toHaveLength(1)
  expect(api.traceQueries[0]!.searchParams.get('start')).toBe(tracingFixtureStart)
  expect(api.traceQueries[0]!.searchParams.get('end')).toBe(tracingFixtureEnd)
  expect(api.traceQueries[0]!.searchParams.get('namespace')).toBe('apps')

  await page.getByTestId(`trace-span-${tracingFixtureExists}`).click()
  await showLogs(page)
  await expect(page.getByText('缓存存在，授权校验通过', { exact: true })).toBeVisible()
  const spanQuery = api.logQueries.at(-1)!
  expect(spanQuery).toMatchObject({
    namespace: 'apps', pod: 'ids-report-client-demo', container: 'app',
    keywordMatch: 'all', keywordMode: 'regex', ignoreCase: true,
    start: tracingFixtureStart, end: tracingFixtureEnd,
  })
  const patterns = spanQuery.keywords as string[]
  expect(patterns).toHaveLength(2)
  expect(new RegExp(patterns[0]!, 'i').test(JSON.stringify({ trace_id: tracingFixtureID }))).toBe(true)
  expect(new RegExp(patterns[1]!, 'i').test(JSON.stringify({ span_id: tracingFixtureExists }))).toBe(true)
  expect(new RegExp(patterns[0]!, 'i').test(JSON.stringify({ request_id: tracingFixtureID }))).toBe(false)
  expect(new RegExp(patterns[1]!, 'i').test(JSON.stringify({ span_id: tracingFixtureRoot }))).toBe(false)
  expect(patterns.every(pattern => pattern.length <= 120)).toBe(true)
  await page.getByRole('button', { name: '同时间段', exact: true }).click()
  await expect.poll(() => api.logQueries.at(-1)?.keywords).toBeUndefined()
  expect(api.logQueries.at(-1)).toMatchObject({
    scope: 'container', namespace: 'apps', pod: 'ids-report-client-demo', container: 'app',
    start: tracingFixtureStart, end: tracingFixtureEnd,
  })
  await page.getByRole('button', { name: '整条链路', exact: true }).click()
  await expect.poll(() => api.logQueries.at(-1)?.keywords).toEqual([patterns[0]])
  const wholeTraceQuery = api.logQueries.at(-1)!
  expect(wholeTraceQuery).toMatchObject({ namespace: 'apps', scope: 'namespace' })
  expect(wholeTraceQuery).not.toHaveProperty('pod')
  expect(wholeTraceQuery).not.toHaveProperty('container')
  const start = Date.parse(String(wholeTraceQuery.start)), end = Date.parse(String(wholeTraceQuery.end))
  expect(start).toBeLessThanOrEqual(Date.parse('2026-10-17T16:44:25.740Z'))
  expect(end).toBeGreaterThanOrEqual(Date.parse('2026-10-17T16:44:25.748Z'))
  expect(end - start).toBeLessThan(60_000)
  // The embedded viewer must reserve a readable message column even when the
  // desktop page allocates only 40% of its width to associated logs.
  const message = page.getByTestId('tracing-log-panel').locator('.log-message').filter({
    has: page.getByText('请求完成，状态码 200', { exact: true }),
  })
  await expect(message).toBeVisible()
  expect((await message.boundingBox())!.width, 'log message collapsed into a vertical strip').toBeGreaterThanOrEqual(160)
  await assertNoHorizontalOverflow(page)
  await assertNoSeriousAccessibilityViolations(page)
  await page.screenshot({ path: `node_modules/.cache/playwright/tracing-workbench-${testInfo.project.name}.png`, fullPage: true })
  if (testInfo.project.name === 'desktop-1440') {
    await page.emulateMedia({ colorScheme: 'dark' })
    await assertNoHorizontalOverflow(page)
    await assertNoSeriousAccessibilityViolations(page)
    await page.screenshot({ path: 'node_modules/.cache/playwright/tracing-workbench-desktop-dark.png', fullPage: true })
  }
  api.assertSafeAndHandled()
})

for (const capability of [
  { name: '完整接入', tracing: true, logging: true },
  { name: '仅日志', tracing: false, logging: true },
  { name: '仅链路', tracing: true, logging: false },
  { name: '尚未接入', tracing: false, logging: false },
]) {
  test(`${capability.name}按实际能力提供独立排障入口`, async ({ page }) => {
    await seedReadOnlySession(page)
    const api = new TracingApiMock(capability)
    await api.install(page)
    await page.goto(tracingFixtureURL())
    await expect(page.getByTestId('tracing-workbench')).toBeVisible()
    if (capability.tracing) {
      await queryTrace(page)
      await expect(page.getByTestId(`trace-span-${tracingFixtureRoot}`)).toBeVisible()
      await showLogs(page)
      if (capability.logging) {
        await expect(page.getByText('请求完成，状态码 200', { exact: true })).toBeVisible()
      } else {
        await expect(page.getByTestId('tracing-log-state')).toContainText(/未接入|未配置/)
        expect(api.logQueries).toHaveLength(0)
      }
    } else {
      await expect(page.getByText('尚未接入链路数据源', { exact: true })).toBeVisible()
      await expect(page.getByRole('button', { name: capability.logging ? '前往日志查询' : '查看容器日志', exact: true })).toBeVisible()
      expect(api.traceQueries).toHaveLength(0)
      expect(api.logQueries).toHaveLength(0)
    }
    await assertNoHorizontalOverflow(page)
    api.assertSafeAndHandled()
  })
}

for (const failure of [
  { code: 403 as const, message: '无权查看此链路' },
  { code: 404 as const, message: '未找到链路' },
  { code: 503 as const, message: '链路连接不可用' },
]) {
  test(`链路查询 ${failure.code} 区分权限、无数据和连接故障`, async ({ page }) => {
    await seedReadOnlySession(page)
    const api = new TracingApiMock({ traceFailure: failure.code })
    await api.install(page)
    await page.goto(tracingFixtureURL())
    await queryTrace(page)
    await expect(page.getByTestId('tracing-empty')).toContainText(failure.message)
    await expect(page.getByTestId('tracing-trace-id')).toHaveValue(tracingFixtureID)
    await expect(page.getByTestId(`trace-span-${tracingFixtureRoot}`)).toHaveCount(0)
    expect(api.logQueries).toHaveLength(0)
    await assertNoHorizontalOverflow(page)
    api.assertSafeAndHandled()
  })
}

for (const failure of [
  { name: '无匹配结果', options: { emptyLogs: true }, message: /暂无|未找到|没有.*日志|无.*日志/ },
  { name: '权限不足', options: { logsFailure: 403 as const }, message: /无权|权限/ },
  { name: '数据源不可用', options: { logsFailure: 503 as const }, message: /连接不可用|不可用|连接失败/ },
]) {
  test(`关联日志${failure.name}时保留已读取的调用链`, async ({ page }) => {
    await seedReadOnlySession(page)
    const api = new TracingApiMock(failure.options)
    await api.install(page)
    await page.goto(tracingFixtureURL())
    await queryTrace(page)
    await expect(page.getByTestId(`trace-span-${tracingFixtureRoot}`)).toBeVisible()
    await showLogs(page)
    await expect(page.getByTestId('tracing-log-state')).toContainText(failure.message)
    await expect(page.getByTestId('tracing-trace-id')).toHaveValue(tracingFixtureID)
    await expect(page.getByTestId(`trace-span-${tracingFixtureRoot}`)).toHaveCount(1)
    await assertNoHorizontalOverflow(page)
    api.assertSafeAndHandled()
  })
}

test('分享链接恢复指定调用片段，窄屏可在调用链与关联日志之间切换', async ({ page }, testInfo) => {
  test.skip(testInfo.project.name !== 'mobile-390', '窄屏交互只在移动端执行')
  await seedReadOnlySession(page)
  const api = new TracingApiMock()
  await api.install(page)
  await page.goto(`${tracingFixtureURL(true)}&spanId=${tracingFixtureExists}`)
  await expect(page.getByTestId(`trace-span-${tracingFixtureExists}`)).toBeVisible()
  await expect(page.getByTestId('tracing-trace-id')).toHaveValue(tracingFixtureID)
  await page.getByRole('tab', { name: '关联日志', exact: true }).click()
  await expect(page.getByText('缓存存在，授权校验通过', { exact: true })).toBeVisible()
  await page.getByRole('tab', { name: '调用链', exact: true }).click()
  await expect(page.getByTestId(`trace-span-${tracingFixtureExists}`)).toBeVisible()
  await assertNoHorizontalOverflow(page)
  await assertNoSeriousAccessibilityViolations(page)
  api.assertSafeAndHandled()
})

test('从日志中的 Trace ID 跳转调用链并恢复关联片段', async ({ page }) => {
  await seedReadOnlySession(page)
  await page.addInitScript(() => localStorage.setItem('opshub:logging:reading-preferences:v1', JSON.stringify({ autoExpand: false })))
  const api = new TracingApiMock()
  await api.install(page)
  await page.route('**/logging-workbench/context-query', async route => {
    const query = route.request().postDataJSON()
    if (query.keywordMode === 'regex') return route.fallback()
    await route.fulfill({ json: { code: 0, data: {
      ...defaultLoggingQuery,
      lines: [{ ...defaultLoggingQuery.lines[0], message: JSON.stringify({
        message: '缓存存在，授权校验通过', trace_id: tracingFixtureID, span_id: tracingFixtureExists,
      }) }],
    } } })
  })
  await page.goto('/kubernetes/logging?clusterId=4&namespace=apps')
  await page.getByRole('button', { name: '查询日志', exact: true }).click()
  await page.getByRole('button', { name: '查看第 1 行关联链路', exact: true }).click()
  await expect(page).toHaveURL(/\/kubernetes\/tracing\?/)
  const query = new URL(page.url()).searchParams
  expect(Object.fromEntries(query)).toMatchObject({
    clusterId: '4', namespace: 'apps', traceId: tracingFixtureID,
    spanId: tracingFixtureExists, from: 'logging',
  })
  expect(Number.isFinite(Date.parse(query.get('start') || ''))).toBe(true)
  expect(Number.isFinite(Date.parse(query.get('end') || ''))).toBe(true)
  await expect(page.getByTestId(`trace-span-${tracingFixtureExists}`)).toBeVisible()
  await showLogs(page)
  await expect(page.getByText('缓存存在，授权校验通过', { exact: true })).toBeVisible()
  const patterns = api.logQueries.at(-1)?.keywords as string[]
  expect(patterns).toHaveLength(2)
  expect(new RegExp(patterns[0]!, 'i').test(JSON.stringify({ trace_id: tracingFixtureID }))).toBe(true)
  expect(new RegExp(patterns[1]!, 'i').test(JSON.stringify({ span_id: tracingFixtureExists }))).toBe(true)
  api.assertSafeAndHandled()
})

test('重新查询被拒绝时清除旧链路和日志，保留输入便于排障', async ({ page }) => {
  await seedReadOnlySession(page)
  const api = new TracingApiMock()
  await api.install(page)
  await page.goto(tracingFixtureURL())
  await queryTrace(page)
  await expect(page.getByTestId(`trace-span-${tracingFixtureRoot}`)).toBeVisible()
  api.options.traceFailure = 403
  await queryTrace(page)
  await expect(page.getByTestId('tracing-empty')).toContainText('无权查看此链路')
  await expect(page.getByTestId(`trace-span-${tracingFixtureRoot}`)).toHaveCount(0)
  await expect(page.getByText('请求完成，状态码 200', { exact: true })).toHaveCount(0)
  await expect(page.getByTestId('tracing-trace-id')).toHaveValue(tracingFixtureID)
  api.assertSafeAndHandled()
})
