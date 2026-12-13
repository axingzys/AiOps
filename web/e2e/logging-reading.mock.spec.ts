import { readFile } from 'node:fs/promises'
import { test, expect, type Download, type Page } from '@playwright/test'
import type { LoggingLogLine } from '../src/api/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock, defaultLoggingQuery } from './support/workbench-api-mock'
import { assertNoHorizontalOverflow, assertNoSeriousAccessibilityViolations } from './support/quality-gates'

// These regression flows intentionally exercise the inline viewer. The default
// automatic expansion is covered by logging-multiselect.mock.spec.ts.
test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('opshub:logging:reading-preferences:v1', JSON.stringify({ autoExpand: false })))
})

const pageSize = 260
const unsafeMessage = 'needle <img src=x onerror="window.__logInjected=1"> NEEDLE <script>window.__logInjected=2</script>'
const firstMessage = 'first-page-start: checkout request accepted'
const lastMessage = 'second-page-end: checkout request completed'

function readingLines(): LoggingLogLine[] {
  const base = Date.parse('2026-09-05T01:59:59.000Z')
  const lines = Array.from({ length: pageSize * 2 }, (_, index) => ({
    ...defaultLoggingQuery.lines[0]!,
    timestamp: new Date(base - index).toISOString(),
    unixNano: String(BigInt(base - index) * 1_000_000n),
    labels: { namespace: 'apps', pod: 'api-7d8f9', container: 'api', stream: 'stdout' },
    message: index === 0 ? firstMessage
      : index === 4 ? 'Needle from the first page'
        : index === 300 ? 'multiline error\n  at checkout.process (worker.go:42)'
          : index === 449 ? unsafeMessage
            : index === 519 ? lastMessage : `checkout log ${index}: completed`,
  }))
  // Repeated log occurrences are real entries, even with identical timestamps.
  lines[121] = { ...lines[120]!, labels: { ...lines[120]!.labels } }
  return lines
}

async function installReadingFixture(page: Page, severities = false) {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  const lines = readingLines()
  if (severities) {
    lines.forEach(line => { line.level = 'info' })
    for (const index of [4, 300, 449]) lines[index]!.level = 'error'
    lines[500]!.level = 'warning'
  }
  const queries: Record<string, unknown>[] = []
  let exports = 0
  await page.route('**/logging-workbench/context-query', async route => {
    const query = route.request().postDataJSON() as Record<string, unknown>
    queries.push(query)
    const nextPage = query.cursor === 'reading-page-2'
    const entries = lines.slice(nextPage ? pageSize : 0, nextPage ? pageSize * 2 : pageSize)
    await route.fulfill({ json: { code: 0, data: {
      ...defaultLoggingQuery,
      lines: entries,
      nextCursor: nextPage ? undefined : 'reading-page-2',
      truncated: !nextPage,
      stats: { totalLines: entries.length, durationMs: 8 },
    } } })
  })
  await page.route('**/logging-workbench/histogram', async route => {
    const query = route.request().postDataJSON() as { start: string; end: string }
    const start = Date.parse(query.start)
    const intervalMs = (Date.parse(query.end) - start) / 60
    await route.fulfill({ json: { code: 0, data: {
      buckets: Array.from({ length: 60 }, (_, index) => ({
        start: new Date(start + index * intervalMs).toISOString(),
        end: new Date(start + (index + 1) * intervalMs).toISOString(),
        count: index < 40 ? 9 : 8,
      })),
      totalLines: lines.length,
      intervalMs,
    } } })
  })
  await page.route('**/logging-workbench/export', async route => {
    exports++
    await route.fulfill({ contentType: 'text/plain', body: 'unexpected server export' })
  })
  await page.goto('/kubernetes/logging?clusterId=4&namespace=apps&range=custom&start=2026-09-05T01:00:00.000Z&end=2026-09-05T02:00:00.000Z')
  await page.getByRole('button', { name: '查询日志', exact: true }).click()
  const viewer = page.getByRole('region', { name: '日志结果', exact: true })
  await expect(viewer.locator('.line-count')).toHaveText('260 行')
  await page.getByRole('button', { name: '加载更早日志', exact: true }).click()
  await expect(viewer.locator('.line-count')).toHaveText('520 行')
  expect(queries).toHaveLength(2)
  expect(queries[1]).toEqual({ ...queries[0], cursor: 'reading-page-2' })
  return { api, lines, queries, viewer, exportCount: () => exports }
}

async function downloadText(download: Download) {
  const path = await download.path()
  expect(path).not.toBeNull()
  return readFile(path!, 'utf8')
}

test('ERROR和WARN导航保留搜索与上下文，列表定位后可返回原阅读位置', async ({ page }, testInfo) => {
  const { api, queries, viewer } = await installReadingFixture(page, true)
  const search = viewer.getByLabel('在已加载日志中查找', { exact: true })
  await search.fill('second-page-end')
  await expect(viewer.locator('[data-find-current="true"]')).toHaveAttribute('data-log-index', '519')
  const originalTop = await viewer.locator('.log-scroll').evaluate(element => element.scrollTop)
  await viewer.getByRole('button', { name: '定位 ERROR 日志（已加载 3 条）', exact: true }).click()
  const current = viewer.locator('[data-severity-current="true"]')
  await expect(current).toHaveAttribute('data-log-index', '4')
  await viewer.getByRole('button', { name: '下一条 ERROR', exact: true }).click()
  await expect(current).toHaveAttribute('data-log-index', '300')
  await expect(search).toHaveValue('second-page-end')
  await viewer.getByRole('button', { name: 'ERROR 日志列表', exact: true }).click()
  await expect(viewer.getByRole('region', { name: 'ERROR 日志列表内容', exact: true })).toBeVisible()
  await assertNoHorizontalOverflow(page)
  await assertNoSeriousAccessibilityViolations(page)
  if (testInfo.project.name === 'desktop-1440' || testInfo.project.name === 'mobile-390') {
    await page.screenshot({ path: `node_modules/.cache/playwright/logging-severity-${testInfo.project.name}.png`, fullPage: true })
  }
  await viewer.getByRole('button', { name: '定位第 3 条 ERROR', exact: true }).click()
  await expect(current).toHaveAttribute('data-log-index', '449')
  await expect(viewer.getByRole('button', { name: '下一条 ERROR', exact: true })).toBeDisabled()
  await expect(current.getByRole('button', { name: '查看第 450 行上下文', exact: true })).toBeVisible()
  await viewer.getByRole('button', { name: '定位 WARN 日志（已加载 1 条）', exact: true }).click()
  await expect(current).toHaveAttribute('data-log-index', '500')
  await viewer.getByRole('button', { name: '返回原阅读位置', exact: true }).click()
  await expect(viewer.locator('[data-severity-current="true"]')).toHaveCount(0)
  await expect.poll(() => viewer.locator('.log-scroll').evaluate(element => element.scrollTop)).toBeCloseTo(originalTop, 0)
  expect(queries).toHaveLength(2)
  api.assertSafeAndHandled()
})

test('已加载日志本地查找跨虚拟行跳转并保持HTML文本安全', async ({ page }, testInfo) => {
  const { api, queries, viewer } = await installReadingFixture(page)
  expect(await viewer.locator('.log-entry').count()).toBeLessThan(100)
  await expect(viewer.locator('[data-log-index="449"]')).toHaveCount(0)
  const search = viewer.getByLabel('在已加载日志中查找', { exact: true })
  await search.fill('needle')
  await expect(viewer.getByTestId('log-find-count')).toHaveText('1 / 2 行匹配')
  await expect(viewer.locator('[data-find-current="true"]')).toHaveAttribute('data-log-index', '4')
  await viewer.getByRole('button', { name: '下一处匹配', exact: true }).click()
  const current = viewer.locator('[data-find-current="true"]')
  await expect(current).toHaveAttribute('data-log-index', '449')
  await expect(current.locator('.log-message')).toHaveText(unsafeMessage)
  await expect.poll(() => current.evaluate(element => {
    const row = element.getBoundingClientRect()
    const viewport = element.closest('.log-scroll')!.getBoundingClientRect()
    return row.bottom > viewport.top && row.top < viewport.bottom
  })).toBe(true)
  await expect(viewer.getByTestId('log-find-count')).toHaveText('2 / 2 行匹配')
  await expect(current.locator('mark').first()).toHaveText('needle')
  await expect(viewer.locator('.log-message img, .log-message script')).toHaveCount(0)
  expect(await page.evaluate(() => (window as unknown as { __logInjected?: number }).__logInjected)).toBeUndefined()
  expect(await viewer.locator('.log-entry').count()).toBeLessThan(100)

  await search.press('Shift+Enter')
  await expect(current).toHaveAttribute('data-log-index', '4')
  await search.press('Enter')
  await expect(current).toHaveAttribute('data-log-index', '449')
  await viewer.getByRole('checkbox', { name: '本地查找区分大小写', exact: true }).check()
  await expect(viewer.getByTestId('log-find-count')).toHaveText('1 / 1 行匹配')
  await assertNoHorizontalOverflow(page)
  await assertNoSeriousAccessibilityViolations(page)
  if (testInfo.project.name === 'desktop-1440' || testInfo.project.name === 'mobile-390') {
    const suffix = testInfo.project.name === 'mobile-390' ? '-mobile' : ''
    await page.screenshot({ path: `node_modules/.cache/playwright/logging-reading${suffix}-preview.png`, fullPage: true })
  }

  await search.fill('no-such-loaded-log')
  await expect(viewer.getByTestId('log-find-count')).toHaveText('0 / 0 行匹配')
  await expect(viewer.getByRole('button', { name: '下一处匹配', exact: true })).toBeDisabled()
  await search.press('Escape')
  await expect(search).toHaveValue('')
  await expect(viewer.locator('[data-find-current="true"]')).toHaveCount(0)
  expect(queries).toHaveLength(2)
  api.assertSafeAndHandled()
})

test('导出已加载TXT和JSON包含两页完整日志且不重新请求服务端', async ({ page }) => {
  const { api, lines, queries, viewer, exportCount } = await installReadingFixture(page)
  for (const format of ['TXT', 'JSON'] as const) {
    await viewer.getByRole('button', { name: '导出已加载', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: '导出已加载日志', exact: true })
    await expect(dialog).toContainText('当前已加载 520 行')
    await assertNoHorizontalOverflow(page)
    await assertNoSeriousAccessibilityViolations(page)
    const pending = page.waitForEvent('download')
    await dialog.getByRole('button', { name: `下载 ${format}`, exact: true }).click()
    const download = await pending
    expect(download.suggestedFilename()).toMatch(format === 'TXT' ? /\.txt$/ : /\.json$/)
    const text = await downloadText(download)
    if (format === 'JSON') {
      const document = JSON.parse(text)
      expect(document.metadata).toMatchObject({ source: 'loaded', clusterId: 4, loadedLines: 520 })
      expect(document.metadata.query).toEqual(queries[0])
      expect(document.lines).toEqual(lines)
    } else {
      expect(text).toContain(firstMessage)
      expect(text).toContain(lastMessage)
      expect(text).toContain(lines[300]!.message)
      expect(text).toContain(unsafeMessage)
      expect(text.indexOf(firstMessage)).toBeLessThan(text.indexOf(lastMessage))
      for (const line of lines) expect(text).toContain(line.message)
    }
    await expect(dialog).toBeHidden()
    expect(queries).toHaveLength(2)
    expect(exportCount()).toBe(0)
  }
  api.assertSafeAndHandled()
})

async function installControlledTail(page: Page) {
  // A real ReadableStream exercises the application's incremental SSE parser;
  // chunks are supplied by the test instead of a timer or a completed response.
  await page.addInitScript(() => {
    const originalFetch = window.fetch.bind(window)
    const state = window as unknown as { __pushTailLines?: (lines: unknown[]) => void }
    window.fetch = async (input, init) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (!url.endsWith('/tail/sessions/reading-live/stream')) return originalFetch(input, init)
      let stopped = false
      const stream = new ReadableStream<Uint8Array>({
        start(controller) {
          state.__pushTailLines = lines => {
            if (!stopped) controller.enqueue(new TextEncoder().encode(lines.map(line => `event: line\ndata: ${JSON.stringify(line)}\n\n`).join('')))
          }
          init?.signal?.addEventListener('abort', () => {
            stopped = true
            controller.error(new DOMException('Stream aborted', 'AbortError'))
            state.__pushTailLines = undefined
          }, { once: true })
        },
        cancel() { stopped = true; state.__pushTailLines = undefined },
      })
      return new Response(stream, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
    }
  })
}

async function sendTailLines(page: Page, lines: LoggingLogLine[]) {
  await page.evaluate(entries => {
    const push = (window as unknown as { __pushTailLines?: (lines: unknown[]) => void }).__pushTailLines
    if (!push) throw new Error('Controlled tail stream is not connected')
    push(entries)
  }, lines)
}

test('实时阅读上滚暂停自动滚动并累积未读日志，回到最新恢复跟随', async ({ page }) => {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  await installControlledTail(page)
  let deleted = 0
  await page.route('**/logging-workbench/tail/sessions', route => route.fulfill({ json: { code: 0, data: {
    sessionId: 'reading-live', streamUrl: '/api/v1/plugins/kubernetes/clusters/4/logging-workbench/tail/sessions/reading-live/stream',
  } } }))
  await page.route('**/logging-workbench/tail/sessions/reading-live', async route => {
    deleted++
    await route.fulfill({ json: { code: 0, data: {} } })
  })
  await page.goto('/kubernetes/logging?clusterId=4&namespace=apps&view=tail')
  await page.getByRole('button', { name: '开始跟随', exact: true }).click()
  await expect.poll(() => page.evaluate(() => typeof (window as unknown as { __pushTailLines?: unknown }).__pushTailLines)).toBe('function')
  const viewer = page.getByRole('region', { name: '日志结果', exact: true })
  const scroll = viewer.locator('.log-scroll')
  const entries = readingLines().slice(0, 320).reverse()
  await sendTailLines(page, entries)
  await expect(viewer.locator('.line-count')).toHaveText('320 行')
  await expect.poll(() => scroll.evaluate(element => element.scrollHeight - element.clientHeight - element.scrollTop)).toBeLessThan(5)
  await scroll.hover()
  await page.mouse.wheel(0, -700)
  await expect(viewer.getByRole('checkbox', { name: '自动滚动', exact: true })).not.toBeChecked()
  const before = await scroll.evaluate(element => element.scrollTop)
  const base = Date.parse('2026-09-05T02:00:00Z')
  const fresh = Array.from({ length: 3 }, (_, index) => ({
    ...entries[0]!, timestamp: new Date(base + index).toISOString(),
    unixNano: String(BigInt(base + index) * 1_000_000n), message: `new unread log ${index + 1}`,
  }))
  await sendTailLines(page, fresh)
  await expect(viewer.getByTestId('log-unread-count')).toContainText('有 3 条新日志')
  await expect.poll(() => scroll.evaluate(element => element.scrollTop)).toBeCloseTo(before, 0)
  await assertNoHorizontalOverflow(page)
  await assertNoSeriousAccessibilityViolations(page)
  await viewer.getByTestId('log-return-latest').click()
  await expect(viewer.getByRole('checkbox', { name: '自动滚动', exact: true })).toBeChecked()
  await expect(viewer.getByTestId('log-unread-count')).toBeHidden()
  await expect.poll(() => scroll.evaluate(element => element.scrollHeight - element.clientHeight - element.scrollTop)).toBeLessThan(5)
  await expect(viewer.getByText('new unread log 3', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '停止跟随', exact: true }).click()
  await expect.poll(() => deleted).toBe(1)
  api.assertSafeAndHandled()
})

test('放大与退出保留阅读位置、查找状态且焦点停留在阅读区', async ({ page }) => {
  const { api, queries } = await installReadingFixture(page)
  const viewer = page.locator('.log-viewer').first()
  const search = viewer.getByRole('searchbox', { name: '在已加载日志中查找' })
  await search.fill('NEEDLE')
  await search.press('Enter')
  const scroll = viewer.locator('.log-scroll')
  const firstVisible = () => scroll.evaluate(element => {
    const top = element.getBoundingClientRect().top
    return [...element.querySelectorAll<HTMLElement>('[data-log-index]')].find(row => row.getBoundingClientRect().bottom > top + 2)?.dataset.logIndex
  })
  await expect(viewer.locator('[data-find-current="true"]')).toHaveAttribute('data-log-index', '449')
  const anchor = await firstVisible()
  await viewer.getByRole('button', { name: '全屏查看日志', exact: true }).click()
  await expect(viewer).toHaveClass(/fullscreen/)
  await expect.poll(firstVisible).toBe(anchor)
  await expect(search).toHaveValue('NEEDLE')
  for (let count = 0; count < 15; count++) {
    await page.keyboard.press('Tab')
    expect(await viewer.evaluate(element => element.contains(document.activeElement))).toBe(true)
  }
  await viewer.getByRole('button', { name: '退出全屏', exact: true }).click()
  await expect(viewer).not.toHaveClass(/fullscreen/)
  await expect.poll(firstVisible).toBe(anchor)
  await expect(search).toHaveValue('NEEDLE')
  expect(queries).toHaveLength(2)
  api.assertSafeAndHandled()
})

test('分布速览、本地正则仅看/隐藏筛选、毫秒切换、堆栈折叠与非破坏式侧栏满足无障碍门', async ({ page }) => {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  const stackTrace = [
    'java.sql.SQLTransientConnectionException: HikariPool-1 - Connection is not available',
    '\tat com.zaxxer.hikari.pool.HikariPool.createTimeoutException(HikariPool.java:696)',
    '\tat com.zaxxer.hikari.pool.HikariPool.getConnection(HikariPool.java:197)',
    '\tat com.ids.order.OrderRepository.save(OrderRepository.java:88)',
    '\tat com.ids.order.OrderService.create(OrderService.java:54)',
    'Caused by: java.net.SocketTimeoutException: connect timed out',
    '\tat java.base/sun.nio.ch.NioSocketImpl.connect(NioSocketImpl.java:592)',
  ].join('\n')
  const fixtureLines: LoggingLogLine[] = [
    {
      ...defaultLoggingQuery.lines[0]!,
      unixNano: '1788573570045000000',
      timestamp: '2026-09-05T01:59:30.045Z',
      pod: 'ids-bff-1',
      container: 'app',
      level: 'info',
      message: 'healthz ok in 4ms',
    },
    {
      ...defaultLoggingQuery.lines[0]!,
      unixNano: '1788573571280000000',
      timestamp: '2026-09-05T01:59:31.280Z',
      pod: 'ids-bff-1',
      container: 'app',
      level: 'error',
      message: '{"method":"POST","path":"/api/v1/orders","status":502,"costMs":1450,"service":"ids-bff","msg":"upstream gateway timeout"}',
    },
    {
      ...defaultLoggingQuery.lines[0]!,
      unixNano: '1788573572910000000',
      timestamp: '2026-09-05T01:59:32.910Z',
      pod: 'ids-order-2',
      container: 'worker',
      level: 'error',
      message: stackTrace,
    },
  ]
  const queries: Record<string, unknown>[] = []
  await page.route('**/logging-workbench/context-query', async route => {
    queries.push(route.request().postDataJSON() as Record<string, unknown>)
    await route.fulfill({
      json: {
        code: 0,
        data: { ...defaultLoggingQuery, lines: fixtureLines, stats: { totalLines: 3, durationMs: 6 } },
      },
    })
  })
  await page.route('**/logging-workbench/saved-queries', route =>
    route.fulfill({ json: { code: 0, data: { items: [] } } }),
  )

  await page.goto('/kubernetes/logging?clusterId=4&namespace=apps')
  await page.getByRole('button', { name: '查询日志', exact: true }).click()
  const viewer = page.getByRole('region', { name: '日志结果', exact: true })
  await expect(viewer.locator('.line-count')).toHaveText('3 行')

  // Quick Facets expand & accessibility check
  const facets = viewer.getByRole('region', { name: '已加载日志字段分布', exact: true })
  await expect(facets).toContainText('Top Pod: ids-bff-1')
  await facets.getByRole('button', { name: /分布速览/ }).click()
  await expect(facets).toContainText('status')

  // Milliseconds toggle, smart JSON summary & stack trace folding
  await viewer.getByRole('button', { name: '毫秒', exact: true }).click()
  await expect(viewer.locator('time').first()).toContainText('.045')
  await expect(viewer.locator('.smart-json-strip')).toContainText('POST /api/v1/orders')
  await viewer.getByRole('button', { name: /展开剩余.*行堆栈/ }).click()
  await expect(viewer.getByRole('button', { name: '收起堆栈', exact: true })).toBeVisible()

  // Local regex + include/exclude filtering
  await viewer.getByRole('checkbox', { name: '本地查找使用正则', exact: true }).check()
  const localFind = viewer.getByRole('searchbox', { name: '在已加载日志中查找' })
  await localFind.fill('healthz')
  await viewer.getByRole('button', { name: '隐藏匹配', exact: true }).click()
  await expect(viewer.locator('.log-entry')).toHaveCount(2)
  await assertNoHorizontalOverflow(page)
  await assertNoSeriousAccessibilityViolations(page)

  // Non-destructive side drawer keeps local find & filter intact
  await page.locator('nav').getByRole('button', { name: '收藏查询', exact: true }).click()
  await expect(page.getByRole('region', { name: '收藏查询', exact: true })).toBeVisible()
  await assertNoHorizontalOverflow(page)
  await assertNoSeriousAccessibilityViolations(page)
  await page.getByRole('button', { name: '收起面板返回日志检索', exact: true }).click()
  await expect(localFind).toHaveValue('healthz')
  await expect(viewer.locator('.log-entry')).toHaveCount(2)
  expect(queries).toHaveLength(1)
  api.assertSafeAndHandled()
})
