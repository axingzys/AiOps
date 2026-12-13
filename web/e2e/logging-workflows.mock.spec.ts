import { test, expect, type Page } from '@playwright/test'
import type { LoggingContextQueryParams, LoggingHistoryItem, LoggingOwnedShareItem, LoggingSavedQueryItem } from '../src/api/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock, defaultLoggingQuery, defaultLoggingStatus } from './support/workbench-api-mock'
import { assertNoHorizontalOverflow, assertNoSeriousAccessibilityViolations, assertWithinViewport } from './support/quality-gates'

// These regression flows intentionally exercise the inline viewer. The default
// automatic expansion is covered by logging-multiselect.mock.spec.ts.
test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('opshub:logging:reading-preferences:v1', JSON.stringify({ autoExpand: false })))
})

const now = '2026-10-13T04:00:00.000Z'
const fixedQuery: LoggingContextQueryParams = {
  scope: 'namespace', namespace: 'apps', start: '2026-09-05T01:00:00.000Z', end: '2026-09-05T02:00:00.000Z',
  keywords: ['timeout'], keywordMatch: 'any', ignoreCase: true, limit: 500, direction: 'backward',
  filters: [{ source: 'json', field: 'request_id', operator: 'eq', value: 'req-702' }],
}
const savedQueries: LoggingSavedQueryItem[] = [
  { queryId: 'saved-hour', name: '订单超时最近一小时', relativeRange: '1h', scope: 'namespace', namespace: 'apps', context: fixedQuery, createdAt: now, updatedAt: now },
  { queryId: 'saved-fixed', name: '固定故障现场', relativeRange: 'custom', scope: 'namespace', namespace: 'apps', context: { ...fixedQuery, keywords: ['incident-fixed'] }, createdAt: now, updatedAt: now },
]
const history: LoggingHistoryItem[] = [
  { queryId: 'history-1', action: 'context-query', scope: 'namespace', namespace: 'apps', limit: 500, rawLogQL: false,
    resultLines: 32, truncated: false, durationMs: 17, status: 'success', request: fixedQuery, createdAt: now },
  { queryId: 'history-2', action: 'context-query', scope: 'namespace', namespace: 'payments', limit: 100, rawLogQL: false,
    resultLines: 2, truncated: false, durationMs: 8, status: 'success', request: { ...fixedQuery, namespace: 'payments', keywords: ['settled'], filters: [] }, createdAt: now },
]

async function fixture(page: Page) {
  await page.clock.setFixedTime(new Date(now))
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  const queries: LoggingContextQueryParams[] = []
  await page.route('**/logging-workbench/context-query', async route => {
    queries.push(route.request().postDataJSON())
    await route.fulfill({ json: { code: 0, data: defaultLoggingQuery } })
  })
  return { api, queries }
}

async function quality(page: Page) {
  // A visible Element Plus dialog may still be fading in. Check its settled
  // colours, instead of sampling the transient semi-transparent animation.
  await page.evaluate(async () => {
    await Promise.all(document.getAnimations()
      .filter(animation => Number.isFinite(animation.effect?.getComputedTiming().endTime))
      .map(animation => animation.finished.catch(() => undefined)))
  })
  await assertNoHorizontalOverflow(page)
  await assertNoSeriousAccessibilityViolations(page)
}

test('收藏本地搜索后分别恢复最近1小时和原固定时间范围', async ({ page }, testInfo) => {
  const { api, queries } = await fixture(page)
  let reads = 0
  await page.route('**/logging-workbench/saved-queries', async route => {
    expect(route.request().method()).toBe('GET')
    reads++
    await route.fulfill({ json: { code: 0, data: { items: savedQueries } } })
  })
  await page.goto('/kubernetes/logging?clusterId=4&namespace=apps&view=saved')
  const library = page.getByRole('region', { name: '收藏查询', exact: true })
  await expect(library.locator('.library-list > li')).toHaveCount(2)
  const before = reads
  await library.getByRole('searchbox', { name: '搜索收藏查询', exact: true }).fill('req-702')
  await expect(library.locator('.library-list > li')).toHaveCount(2)
  await library.getByRole('searchbox').fill('订单超时')
  await expect(library.locator('.library-list > li')).toHaveCount(1)
  await expect(library).toContainText('最近 1 小时（执行时计算）')
  expect(reads).toBe(before)
  await quality(page)
  if (['desktop-1440', 'mobile-390'].includes(testInfo.project.name)) {
    await page.screenshot({ path: `node_modules/.cache/playwright/logging-library-${testInfo.project.name}.png`, fullPage: true })
  }
  await library.getByRole('button', { name: '使用条件', exact: true }).click()
  await expect(page.getByRole('button', { name: '查询日志', exact: true })).toBeEnabled()
  expect(queries).toHaveLength(0)
  await page.getByRole('button', { name: '查询日志', exact: true }).click()
  await expect.poll(() => queries.length).toBe(1)
  expect(queries[0]).toMatchObject({ ...fixedQuery, start: '2026-10-13T03:00:00.000Z', end: now })

  await page.locator('nav').getByRole('button', { name: '收藏查询', exact: true }).click()
  await library.getByRole('searchbox').fill('固定故障现场')
  await library.getByRole('button', { name: '使用条件', exact: true }).click()
  expect(queries).toHaveLength(1)
  await page.getByRole('button', { name: '查询日志', exact: true }).click()
  await expect.poll(() => queries.length).toBe(2)
  expect(queries[1]).toMatchObject({ ...fixedQuery, keywords: ['incident-fixed'] })
  api.assertSafeAndHandled()
})

test('历史可搜索字段条件并恢复原绝对时窗，不因本地搜索请求接口', async ({ page }) => {
  const { api, queries } = await fixture(page)
  let reads = 0
  await page.route('**/logging-workbench/history?*', async route => {
    reads++
    await route.fulfill({ json: { code: 0, data: { items: history } } })
  })
  await page.goto('/kubernetes/logging?clusterId=4&namespace=apps&view=history')
  const library = page.getByRole('region', { name: '查询历史', exact: true })
  await expect(library.locator('.library-list > li')).toHaveCount(2)
  const before = reads
  await library.getByRole('searchbox', { name: '搜索查询历史', exact: true }).fill('req-702')
  await expect(library.locator('.library-list > li')).toHaveCount(1)
  await library.locator('summary').click()
  await expect(library).toContainText('req-702')
  await library.getByRole('searchbox').fill('no-such-history')
  await expect(library).toContainText('没有匹配的记录')
  await library.getByRole('button', { name: '清除搜索', exact: true }).click()
  await expect(library.locator('.library-list > li')).toHaveCount(2)
  expect(reads).toBe(before)
  await library.getByRole('searchbox').fill('req-702')
  await quality(page)
  await library.getByRole('button', { name: '恢复条件', exact: true }).click()
  expect(queries).toHaveLength(0)
  await page.getByRole('button', { name: '查询日志', exact: true }).click()
  await expect.poll(() => queries.length).toBe(1)
  expect(queries[0]).toMatchObject(fixedQuery)
  api.assertSafeAndHandled()
})

test('我创建的分享读取和撤销使用真实API路径并移除失效链接', async ({ page }, testInfo) => {
  const { api, queries } = await fixture(page)
  const items: LoggingOwnedShareItem[] = [
    { queryId: 'history-1', shareId: 'owned-share-1', url: '/kubernetes/logging?shareId=owned-share-1', scope: 'container', namespace: 'apps', pod: 'api-7d8f9', container: 'api', createdAt: now, expiresAt: '2026-10-14T04:00:00.000Z' },
    { queryId: 'history-2', shareId: 'owned-share-2', url: '/kubernetes/logging?shareId=owned-share-2', scope: 'namespace', namespace: 'payments', createdAt: now, expiresAt: '2026-10-14T05:00:00.000Z' },
  ]
  const calls: string[] = []
  const revoked = new Set<string>()
  await page.route('**/logging-workbench/shares', async route => {
    calls.push(`${route.request().method()} /shares`)
    await route.fulfill({ json: { code: 0, data: { items: items.filter(item => !revoked.has(item.shareId)), truncated: false } } })
  })
  await page.route('**/logging-workbench/shares/*', async route => {
    const id = new URL(route.request().url()).pathname.split('/').at(-1)!
    const method = route.request().method()
    calls.push(`${method} /shares/${id}`)
    if (method === 'DELETE') {
      revoked.add(id)
      await route.fulfill({ json: { code: 0, data: { shareId: id, revoked: true } } })
    } else {
      await route.fulfill({ json: { code: 0, data: { ...history[0], shareId: id } } })
    }
  })
  await page.goto('/kubernetes/logging?clusterId=4&namespace=apps&view=share')
  const owned = page.getByRole('region', { name: '我创建的分享', exact: true })
  await expect(owned.getByRole('listitem')).toHaveCount(2)
  await page.getByRole('textbox', { name: '分享编号', exact: true }).fill('owned-share-1')
  await page.getByRole('button', { name: '读取', exact: true }).click()
  await expect(page.getByRole('button', { name: '恢复到查询', exact: true })).toBeVisible()
  await quality(page)
  if (['desktop-1440', 'mobile-390'].includes(testInfo.project.name)) {
    await owned.scrollIntoViewIfNeeded()
    await page.screenshot({ path: `node_modules/.cache/playwright/logging-workflows-owned-shares-${testInfo.project.name}.png`, fullPage: true })
  }
  await owned.getByRole('listitem').filter({ hasText: 'api-7d8f9' }).getByRole('button', { name: '撤销链接', exact: true }).click()
  await expect(owned).toContainText('分享链接已撤销')
  await expect(owned.getByRole('listitem')).toHaveCount(1)
  await expect(page.getByRole('button', { name: '恢复到查询', exact: true })).toBeHidden()
  await owned.getByRole('button', { name: '刷新列表', exact: true }).click()
  await expect(owned.getByRole('listitem')).toHaveCount(1)
  expect(calls).toContain('GET /shares')
  expect(calls.filter(call => call === 'GET /shares/owned-share-1')).toHaveLength(1)
  expect(calls.filter(call => call === 'DELETE /shares/owned-share-1')).toHaveLength(1)
  expect(queries).toHaveLength(0)
  api.assertSafeAndHandled()
})

test('上下文继续查询该容器并返回原已执行条件和绝对时间', async ({ page }, testInfo) => {
  const { api, queries } = await fixture(page)
  const around: Record<string, unknown>[] = []
  await page.route('**/logging-workbench/context-around', async route => {
    around.push(route.request().postDataJSON())
    await route.fulfill({ json: { code: 0, data: defaultLoggingQuery } })
  })
  await page.goto('/kubernetes/logging?clusterId=4&namespace=apps&range=1h&keyword=timeout&level=error')
  await page.getByRole('button', { name: '查询日志', exact: true }).click()
  await expect(page.getByRole('button', { name: '查看第 1 行上下文', exact: true })).toBeVisible()
  const original = structuredClone(queries[0]!)
  const keyword = page.getByRole('textbox', { name: '关键词', exact: true })
  await keyword.fill('unexecuted-edit')
  await keyword.press('Enter')
  await page.getByRole('button', { name: '查看第 1 行上下文', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '日志上下文', exact: true })
  await expect(dialog.getByRole('button', { name: '在此容器中继续查询', exact: true })).toBeEnabled()
  expect(around[0]).toMatchObject({ scope: 'container', namespace: 'apps', pod: 'api-7d8f9', container: 'api', keywords: [], filters: [] })
  await quality(page)
  await assertWithinViewport(dialog.getByRole('button', { name: '在此容器中继续查询', exact: true }))
  if (['desktop-1440', 'mobile-390'].includes(testInfo.project.name)) {
    await page.screenshot({ path: `node_modules/.cache/playwright/logging-workflows-context-${testInfo.project.name}.png`, fullPage: true })
  }
  await dialog.getByRole('button', { name: '在此容器中继续查询', exact: true }).click()
  await expect(dialog).toBeHidden()
  await expect.poll(() => queries.length).toBe(2)
  expect(queries[1]).toMatchObject({ scope: 'container', namespace: 'apps', pod: 'api-7d8f9', container: 'api',
    start: '2026-09-05T01:54:30.000Z', end: '2026-09-05T02:04:30.000Z' })
  expect(queries[1]?.keywords || []).toEqual([])
  expect(queries[1]?.keyword).toBeFalsy()
  expect(queries[1]?.level).toBeFalsy()
  expect(queries[1]?.filters || []).toEqual([])
  await page.clock.setFixedTime(new Date('2026-10-13T04:10:00.000Z'))
  await page.getByRole('button', { name: '返回原查询', exact: true }).click()
  await expect.poll(() => queries.length).toBe(3)
  expect(queries[2]).toEqual(original)
  await expect(page.getByRole('button', { name: '返回原查询', exact: true })).toBeHidden()
  api.assertSafeAndHandled()
})

async function controlledTail(page: Page, maxRangeSeconds = 21600) {
  const state = await fixture(page)
  await page.route('**/logging-workbench/status', route => route.fulfill({ json: { code: 0, data: {
    ...defaultLoggingStatus, config: { queryLimits: { maxRangeSeconds } },
  } } }))
  let deleted = 0
  const sessions: Record<string, unknown>[] = []
  await page.route('**/logging-workbench/tail/sessions', async route => {
    sessions.push(route.request().postDataJSON())
    await route.fulfill({ json: { code: 0, data: { sessionId: 'workflow-tail', streamUrl: '/api/v1/plugins/kubernetes/clusters/4/logging-workbench/tail/sessions/workflow-tail/stream' } } })
  })
  await page.route('**/logging-workbench/tail/sessions/workflow-tail', async route => {
    expect(route.request().method()).toBe('DELETE')
    deleted++
    await route.fulfill({ json: { code: 0, data: {} } })
  })
  await page.addInitScript(() => {
    const originalFetch = window.fetch.bind(window)
    window.fetch = async (input, init) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (!url.endsWith('/tail/sessions/workflow-tail/stream')) return originalFetch(input, init)
      const state = window as unknown as { __workflowTail?: (event: string, data: unknown) => void }
      let closed = false
      const stream = new ReadableStream<Uint8Array>({
        start(controller) {
          state.__workflowTail = (event, data) => {
            if (!closed) controller.enqueue(new TextEncoder().encode(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`))
          }
          init?.signal?.addEventListener('abort', () => {
            if (closed) return
            closed = true
            state.__workflowTail = undefined
            controller.error(new DOMException('Stream aborted', 'AbortError'))
          }, { once: true })
        },
        cancel() { closed = true; state.__workflowTail = undefined },
      })
      return new Response(stream, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
    }
  })
  await page.goto('/kubernetes/logging?clusterId=4&namespace=apps&view=tail&keyword=timeout')
  await page.getByRole('button', { name: '开始跟随', exact: true }).click()
  await expect.poll(() => page.evaluate(() => typeof (window as unknown as { __workflowTail?: unknown }).__workflowTail)).toBe('function')
  await sendTailEvent(page, 'line', defaultLoggingQuery.lines[0])
  await expect(page.getByText(defaultLoggingQuery.lines[0]!.message, { exact: true })).toBeVisible()
  return { ...state, sessions, deleted: () => deleted }
}

async function sendTailEvent(page: Page, event: string, data: unknown) {
  await page.evaluate(({ event, data }) => {
    const send = (window as unknown as { __workflowTail?: (event: string, data: unknown) => void }).__workflowTail
    if (!send) throw new Error('Tail fixture stream is not connected')
    send(event, data)
  }, { event, data })
}

test('手动停止实时流保留日志，补查使用停止时条件与点击时固定区间', async ({ page }) => {
  const { api, queries, sessions, deleted } = await controlledTail(page)
  await page.getByRole('button', { name: '停止跟随', exact: true }).click()
  await expect(page.getByTestId('tail-stopped-notice')).toContainText('已手动停止跟随')
  await expect.poll(deleted).toBe(1)
  await expect(page.getByText(defaultLoggingQuery.lines[0]!.message, { exact: true })).toBeVisible()
  const keyword = page.getByRole('textbox', { name: '关键词', exact: true })
  await keyword.fill('unexecuted-tail-edit')
  await keyword.press('Enter')
  await page.clock.setFixedTime(new Date('2026-10-13T04:05:00.000Z'))
  await quality(page)
  await page.getByRole('button', { name: '补查停止至今', exact: true }).click()
  await expect.poll(() => queries.length).toBe(1)
  expect(queries[0]).toMatchObject({ ...sessions[0], start: now, end: '2026-10-13T04:05:00.000Z' })
  await expect(page.getByRole('button', { name: '查询日志', exact: true })).toBeVisible()
  await expect(page.getByTestId('tail-stopped-notice')).toBeHidden()
  expect(sessions).toHaveLength(1)
  api.assertSafeAndHandled()
})

test('会话到期明确原因，补查超过上限需确认且确认时不延长范围', async ({ page }) => {
  const { api, queries, deleted } = await controlledTail(page, 60)
  await sendTailEvent(page, 'close', { reason: 'expired' })
  await expect(page.getByTestId('tail-stopped-notice')).toContainText('实时会话已到期')
  await expect.poll(deleted).toBe(1)
  await expect(page.getByRole('button', { name: '开始跟随', exact: true })).toBeEnabled()
  await page.clock.setFixedTime(new Date('2026-10-13T04:03:00.000Z'))
  await page.getByRole('button', { name: '补查停止至今', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '补查范围超出限制', exact: true })
  await expect(dialog).toBeVisible()
  expect(queries).toHaveLength(0)
  await quality(page)
  await page.clock.setFixedTime(new Date('2026-10-13T04:04:00.000Z'))
  await dialog.getByRole('button', { name: '仅补查最近允许范围', exact: true }).click()
  await expect.poll(() => queries.length).toBe(1)
  expect(queries[0]).toMatchObject({ scope: 'namespace', namespace: 'apps', keyword: 'timeout', start: '2026-10-13T04:02:00.000Z', end: '2026-10-13T04:03:00.000Z' })
  await expect(page.getByText('已按当前上限截取补查范围', { exact: false })).toBeVisible()
  api.assertSafeAndHandled()
})

test('多选 Pod 的历史、收藏和分享完整恢复资源条件且不会自行查询', async ({ page }) => {
  const { api, queries } = await fixture(page)
  const context: LoggingContextQueryParams = { ...fixedQuery, scope: 'pod', pods: ['api-2', 'api-7d8f9'] }
  const item = { ...history[0]!, scope: 'pod', request: context }
  await page.route('**/logging-workbench/history?*', route => route.fulfill({ json: { code: 0, data: { items: [item] } } }))
  await page.route('**/logging-workbench/saved-queries', route => route.fulfill({ json: { code: 0, data: { items: [{ ...savedQueries[0]!, scope: 'pod', relativeRange: 'custom', context }] } } }))
  await page.route('**/logging-workbench/shares', route => route.fulfill({ json: { code: 0, data: { items: [] } } }))
  await page.route('**/logging-workbench/shares/shared-multi', route => route.fulfill({ json: { code: 0, data: item } }))
  for (const [view, button] of [['history', '恢复条件'], ['saved', '使用条件'], ['share&shareId=shared-multi', '恢复到查询']] as const) {
    await page.goto(`/kubernetes/logging?clusterId=4&namespace=apps&view=${view}`)
    const before = queries.length
    await page.getByRole('button', { name: button, exact: true }).click()
    await expect(page.getByRole('button', { name: '查询日志', exact: true })).toBeEnabled()
    expect(queries).toHaveLength(before)
    await expect(page.locator('.log-viewer.fullscreen')).toHaveCount(0)
    await expect(page.locator('.resource-tag')).toHaveCount(2)
    await page.getByRole('button', { name: '查询日志', exact: true }).click()
    await expect.poll(() => queries.length).toBe(before + 1)
    expect(queries.at(-1)).toMatchObject(context)
  }
  api.assertSafeAndHandled()
})
