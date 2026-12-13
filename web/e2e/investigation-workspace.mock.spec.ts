import { expect, test, type Page } from '@playwright/test'
import { assertNoHorizontalOverflow, assertNoSeriousAccessibilityViolations } from './support/quality-gates'
import { TracingApiMock, defaultTracingStatus, tracingFixtureID, tracingFixtureRoot, tracingFixtureStart, tracingFixtureEnd } from './support/tracing-api-mock'
import { defaultLoggingQuery } from './support/workbench-api-mock'

async function fixture(page: Page, sourceRows = 1) {
  await page.addInitScript(() => {
    localStorage.setItem('token', `e30.${btoa(JSON.stringify({ user_id: 91 }))}.test`)
    localStorage.removeItem('mfa_setup_required')
    localStorage.setItem('opshub:logging:reading-preferences:v1', JSON.stringify({ autoExpand: false }))
  })
  const api = new TracingApiMock()
  await api.install(page)
  const tracedLine = {
    ...defaultLoggingQuery.lines[0]!,
    timestamp: '2026-10-17T16:44:25.741Z',
    message: `source request|INFO|trace_id=${tracingFixtureID}|span_id=${tracingFixtureRoot}| completed`,
  }
  const lines = Array.from({ length: sourceRows }, (_, index) => index === Math.floor(sourceRows / 2)
    ? tracedLine
    : { ...tracedLine, unixNano: String(BigInt(tracedLine.unixNano) + BigInt(index + 1)), message: `source log ${index}` })
  await page.route('**/logging-workbench/context-query', async route => {
    const query = route.request().postDataJSON()
    api.logQueries.push(query)
    const matching = query.keywordMode === 'regex' ? [tracedLine] : lines
    await route.fulfill({ json: { code: 0, data: { ...defaultLoggingQuery, lines: matching, stats: { ...defaultLoggingQuery.stats, totalLines: matching.length } } } })
  })
  return api
}
const url = `/kubernetes/logging?clusterId=4&namespace=apps&range=custom&start=${tracingFixtureStart}&end=${tracingFixtureEnd}`
const tabs = (page: Page) => page.getByRole('navigation', { name: '排查工作页签' })

test('选中 Trace 或右键 Span 打开独立查询，保留原日志位置', async ({ page, context }) => {
  const api = await fixture(page, 500)
  await page.goto(`${url}&scope=pod&pod=api-7d8f9`)
  await page.getByRole('button', { name: '查询日志', exact: true }).click()
  await expect(page.locator('.log-line').first()).toBeVisible()
  await page.getByRole('button', { name: '全屏查看日志' }).click()
  const viewer = page.getByRole('dialog', { name: '日志结果' })
  const scroll = viewer.locator('.log-scroll')
  const needle = tracingFixtureID.slice(4, 12)
  await viewer.getByRole('searchbox', { name: '在已加载日志中查找' }).fill(needle)
  const trace = viewer.getByRole('button', { name: `Trace ID ${tracingFixtureID}` })
  await expect(trace.locator('mark')).toHaveText(needle)
  await expect(trace).toBeInViewport()
  await expect.poll(() => scroll.evaluate(el => el.scrollTop)).toBeGreaterThan(0)
  const readingPosition = () => scroll.evaluate(element => {
    const top = element.getBoundingClientRect().top
    const row = [...element.querySelectorAll<HTMLElement>('[data-log-index]')]
      .find(candidate => candidate.getBoundingClientRect().bottom > top)
    return row && { index: row.dataset.logIndex, offset: top - row.getBoundingClientRect().top }
  })
  const originalPosition = await readingPosition()
  if (!originalPosition) throw new Error('Expected a visible log row')
  // Virtual spacers can change height while the visible row stays in place.
  const expectOriginalPosition = () => expect.poll(async () => {
    const current = await readingPosition()
    return current && current.index === originalPosition.index
      ? Math.abs(current.offset - originalPosition.offset)
      : Number.POSITIVE_INFINITY
  }).toBeLessThanOrEqual(1)
  await trace.evaluate(element => {
    const range = document.createRange()
    range.selectNodeContents(element)
    const selection = window.getSelection()!
    selection.removeAllRanges()
    selection.addRange(range)
  })
  await trace.dispatchEvent('mouseup', { button: 0, clientX: 400, clientY: 300 })
  const query = viewer.getByRole('button', { name: '查同 Trace 日志', exact: true })
  await expect(query).toBeVisible()
  expect(api.logQueries).toHaveLength(1)
  expect(api.logQueries[0]).toMatchObject({ scope: 'pod', pod: 'api-7d8f9' })
  await query.click()
  await expect(tabs(page).getByRole('tab')).toHaveCount(2)
  await expect.poll(() => api.logQueries.length).toBe(2)
  expect(api.logQueries[1]).toMatchObject({
    scope: 'namespace', namespace: 'apps', start: tracingFixtureStart, end: tracingFixtureEnd,
    keywordMode: 'regex', keywords: [expect.stringContaining(tracingFixtureID)],
  })
  expect(api.logQueries[1]).not.toHaveProperty('pod')

  await tabs(page).getByRole('tab').first().click()
  await expect(viewer).toBeVisible()
  await expectOriginalPosition()
  await expect(trace.locator('mark')).toHaveText(needle)
  expect(api.logQueries).toHaveLength(2)
  const span = viewer.getByRole('button', { name: `Span ID ${tracingFixtureRoot}` })
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  await span.click({ button: 'right' })
  await viewer.getByRole('button', { name: '复制 ID' }).click()
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(tracingFixtureRoot)
  await span.click({ button: 'right' })
  await viewer.getByRole('button', { name: '查此 Span 日志' }).click()
  await expect(tabs(page).getByRole('tab')).toHaveCount(3)
  await expect.poll(() => api.logQueries.length).toBe(3)
  expect(api.logQueries[2]).toMatchObject({
    scope: 'namespace', namespace: 'apps', start: tracingFixtureStart, end: tracingFixtureEnd,
    keywordMode: 'regex', keywordMatch: 'all',
    keywords: [expect.stringContaining(tracingFixtureID), expect.stringContaining(tracingFixtureRoot)],
  })
  await tabs(page).getByRole('tab').first().click()
  await expectOriginalPosition()
  await span.click({ button: 'right' })
  expect(api.traceQueries).toHaveLength(0)
  await viewer.getByRole('button', { name: '定位调用片段' }).click()
  await expect(page.getByTestId(`trace-span-${tracingFixtureRoot}`)).toBeVisible()
  expect(new URL(page.url()).searchParams.get('spanId')).toBe(tracingFixtureRoot)
  api.assertSafeAndHandled()
})

test('日志、Trace 与派生查询保留各自结果，返回不重复查询', async ({ page }) => {
  const api = await fixture(page)
  await page.goto(url)
  await expect(page.getByRole('button', { name: '查询日志', exact: true })).toBeEnabled()
  await page.getByRole('button', { name: '查询日志', exact: true }).click()
  await expect(page.locator('.log-line')).toHaveCount(1)
  const before = api.logQueries.length
  await page.getByPlaceholder('搜索 timeout、请求 ID、错误信息…').fill('unsubmitted keyword')
  await page.getByRole('textbox', { name: '关键词', exact: true }).press('Enter')
  await page.locator('.log-line').getByRole('button', { name: /链路/ }).click()
  await expect(page.getByTestId(`trace-span-${tracingFixtureRoot}`)).toBeVisible()
  expect(api.traceQueries).toHaveLength(1)
  await expect(tabs(page).getByRole('tab')).toHaveCount(2)
  const logCount = api.logQueries.length
  await page.getByRole('button', { name: '返回日志查询', exact: true }).click()
  await expect(page.locator('.keyword-editor')).toContainText('unsubmitted keyword')
  await expect(page.locator('.log-line')).toHaveCount(1)
  expect(api.logQueries).toHaveLength(logCount)
  expect(before).toBe(1)
  // Opening the same trace from the original log reuses its cached result.
  await page.locator('.log-line').getByRole('button', { name: /链路/ }).click()
  await expect(page.getByTestId(`trace-span-${tracingFixtureRoot}`)).toBeVisible()
  expect(api.traceQueries).toHaveLength(1)
  await expect(tabs(page).getByRole('tab')).toHaveCount(2)
  const associatedLogs = page.getByRole('tab', { name: '关联日志', exact: true })
  if (await associatedLogs.isVisible()) await associatedLogs.click()
  await page.getByRole('button', { name: '在日志工作台继续', exact: true }).click()
  await expect(tabs(page).getByRole('tab')).toHaveCount(3)
  await expect(page.getByRole('heading', { name: '日志查询', exact: true })).toBeVisible()
  await expect.poll(() => api.logQueries.length).toBe(logCount + 1)
  await tabs(page).getByRole('tab').first().click()
  await expect(page.locator('.keyword-editor')).toContainText('unsubmitted keyword')
  await expect(page.locator('.log-line')).toHaveCount(1)
  await assertNoHorizontalOverflow(page)
  await assertNoSeriousAccessibilityViolations(page)
  api.assertSafeAndHandled()
})

test('刷新仅恢复条件，不重新查询；关闭页签释放工作区', async ({ page }) => {
  const api = await fixture(page)
  await page.goto(url)
  await expect(page.getByRole('button', { name: '查询日志', exact: true })).toBeEnabled()
  await page.getByRole('button', { name: '查询日志', exact: true }).click()
  await expect(page.locator('.log-line')).toHaveCount(1)
  await page.getByPlaceholder('搜索 timeout、请求 ID、错误信息…').fill('draft stays')
  // The keyword input is a draft; commit a term to the tab's query form.
  await page.getByPlaceholder('搜索 timeout、请求 ID、错误信息…').press('Enter')
  await expect(page.locator('.keyword-editor')).toContainText('draft stays')
  const reads = api.logQueries.length
  await page.reload()
  await expect(page.getByRole('button', { name: '查询日志', exact: true })).toBeEnabled()
  await expect(page.locator('.keyword-editor')).toContainText('draft stays')
  await expect(page.locator('.log-line')).toHaveCount(0)
  expect(api.logQueries).toHaveLength(reads)
  await tabs(page).getByRole('button', { name: '＋ 新建日志查询', exact: true }).click()
  await expect(tabs(page).getByRole('tab')).toHaveCount(2)
  await tabs(page).locator('.close-tab').first().click()
  await expect(tabs(page).getByRole('tab')).toHaveCount(1)
  api.assertSafeAndHandled()
})

test('新查询记住筛选，显式链接优先，恢复默认清除记忆', async ({ page }) => {
  await fixture(page)
  await page.goto('/kubernetes/logging?clusterId=4&namespace=apps&scope=workload&workloadNames=api')
  await expect(page.getByRole('button', { name: '查询日志', exact: true })).toBeEnabled()
  await page.getByRole('button', { name: '1 小时', exact: true }).click()
  await tabs(page).getByRole('button', { name: '＋ 新建日志查询', exact: true }).click()
  await expect(page.locator('.resource-row')).toContainText('api')
  await expect(page.getByRole('button', { name: '1 小时', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await page.getByRole('button', { name: '恢复默认', exact: true }).click()
  await tabs(page).getByRole('button', { name: '＋ 新建日志查询', exact: true }).click()
  await expect(page.locator('.resource-row')).toContainText('default')
  await page.goto('/kubernetes/logging?clusterId=4&namespace=payments&scope=namespace')
  await expect(page.locator('.resource-row')).toContainText('payments')
})

test('失效的记忆资源要求重选，不自动扩大查询范围', async ({ page }) => {
  const api = await fixture(page)
  await page.addInitScript(() => localStorage.setItem('opshub:logging:selection:v1:user-91:4', JSON.stringify({ namespace: 'apps', scope: 'workload', workloadNames: ['deleted-api'] })))
  await page.goto('/kubernetes/logging?clusterId=4')
  await expect(page.getByText('上次选择的资源已不存在或当前账号无权访问：deleted-api。请重新选择。', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '查询日志', exact: true }).click()
  expect(api.logQueries).toHaveLength(0)
  await expect(page.locator('.resource-row')).toContainText('deleted-api')
  await page.getByRole('button', { name: '恢复默认', exact: true }).click()
  await expect(page.getByText('上次选择的资源已不存在或当前账号无权访问：deleted-api。请重新选择。', { exact: true })).toHaveCount(0)
})

test('刷新 Trace 页签保留 ID 和时间，用户决定何时重新查询', async ({ page }) => {
  const api = await fixture(page)
  await page.goto(`/kubernetes/tracing?clusterId=4&namespace=apps&traceId=${tracingFixtureID}&start=${tracingFixtureStart}&end=${tracingFixtureEnd}`)
  await expect(page.getByTestId(`trace-span-${tracingFixtureRoot}`)).toBeVisible()
  expect(api.traceQueries).toHaveLength(1)
  await page.reload()
  await expect(page.getByRole('button', { name: '查询链路', exact: true })).toBeEnabled()
  await expect(page.getByTestId('tracing-trace-id')).toHaveValue(tracingFixtureID)
  await expect(page.getByTestId(`trace-span-${tracingFixtureRoot}`)).toHaveCount(0)
  expect(api.traceQueries).toHaveLength(1)
  await page.getByRole('button', { name: '查询链路', exact: true }).click()
  await expect(page.getByTestId(`trace-span-${tracingFixtureRoot}`)).toBeVisible()
  expect(api.traceQueries).toHaveLength(2)
})

test('切换页签暂停实时跟随，保留已接收日志并允许继续', async ({ page }) => {
  await fixture(page)
  let deleted = 0
  await page.route('**/logging-workbench/tail/sessions', async route => route.fulfill({ json: { code: 0, data: { sessionId: 'workspace-live', streamUrl: '/api/v1/plugins/kubernetes/clusters/4/logging-workbench/tail/sessions/workspace-live/stream' } } }))
  await page.route('**/logging-workbench/tail/sessions/workspace-live', async route => { deleted++; await route.fulfill({ json: { code: 0, data: {} } }) })
  await page.addInitScript(() => {
    const original = window.fetch.bind(window)
    window.fetch = async (input, init) => {
      if (!String(input).endsWith('/tail/sessions/workspace-live/stream')) return original(input, init)
      const stream = new ReadableStream({ start(controller) {
        controller.enqueue(new TextEncoder().encode(`event: line\ndata: ${JSON.stringify({ timestamp: '2026-10-17T16:44:25.741Z', unixNano: '1', namespace: 'apps', pod: 'api', container: 'app', message: 'live workspace row' })}\n\n`))
        init?.signal?.addEventListener('abort', () => controller.error(new DOMException('aborted', 'AbortError')), { once: true })
      } })
      return new Response(stream, { headers: { 'Content-Type': 'text/event-stream' } })
    }
  })
  await page.goto('/kubernetes/logging?clusterId=4&namespace=apps&view=tail')
  await page.getByRole('button', { name: '开始跟随', exact: true }).click()
  await expect(page.getByText('live workspace row', { exact: true })).toBeVisible()
  await tabs(page).getByRole('button', { name: '＋ 新建日志查询', exact: true }).click()
  await expect.poll(() => deleted).toBe(1)
  await tabs(page).getByRole('tab').first().click()
  await expect(page.getByText('live workspace row', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: '开始跟随', exact: true })).toBeEnabled()
  await expect(page.getByText('已切换页签，实时跟随已暂停。返回后可继续跟随或补查日志。', { exact: true })).toBeVisible()
})

test('访问范围变更后重新激活页签会清除先前的全命名空间结果', async ({ page }) => {
  await fixture(page)
  let restricted = false
  await page.route('**/tracing-workbench/status', async route => route.fulfill({ json: { code: 0, data: { ...defaultTracingStatus, allNamespaces: !restricted, allowedNamespaces: restricted ? ['payments'] : ['apps'] } } }))
  await page.goto(`/kubernetes/tracing?clusterId=4&traceId=${tracingFixtureID}&start=${tracingFixtureStart}&end=${tracingFixtureEnd}`)
  await expect(page.getByTestId(`trace-span-${tracingFixtureRoot}`)).toBeVisible()
  await tabs(page).getByRole('button', { name: '＋ 新建日志查询', exact: true }).click()
  restricted = true
  await tabs(page).getByRole('tab').first().click()
  await expect(page.getByTestId(`trace-span-${tracingFixtureRoot}`)).toHaveCount(0)
  await expect(page.getByText('查询范围或访问权限已变更，请重新选择范围后查询。', { exact: true })).toBeVisible()
})
