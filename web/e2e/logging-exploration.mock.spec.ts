import { test, expect } from '@playwright/test'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock, defaultLoggingQuery } from './support/workbench-api-mock'
import { assertNoHorizontalOverflow, assertNoSeriousAccessibilityViolations } from './support/quality-gates'

test('字段筛选、连续加载与全时段趋势共享查询范围', async ({ page }, testInfo) => {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  const queries: Record<string, any>[] = []
  const histograms: Record<string, any>[] = []
  const firstLine = {
    ...defaultLoggingQuery.lines[0],
    level: 'error',
    message: JSON.stringify({ request_id: 'req-702', message: 'upstream timeout', status: 504 }),
    labels: { namespace: 'apps', pod: 'api-7d8f9', container: 'api' },
  }
  await page.route('**/logging-workbench/context-query', async route => {
    const query = route.request().postDataJSON()
    queries.push(query)
    const offset = query.cursor ? 260 : 0
    const baseTime = Date.parse(query.end) - 1000
    const filteredLine = { ...firstLine, timestamp: new Date(baseTime).toISOString(), unixNano: String(BigInt(baseTime) * 1000000n) }
    const lines = query.filters?.length ? [filteredLine] : Array.from({ length: 260 }, (_, index) => ({
      ...firstLine,
      timestamp: new Date(baseTime - offset - index).toISOString(),
      unixNano: String(BigInt(baseTime - offset - index) * 1000000n),
      message: index === 0 && !offset ? firstLine.message : `request ${offset + index}: upstream timeout`,
    }))
    await route.fulfill({ json: { code: 0, data: {
      ...defaultLoggingQuery, lines, nextCursor: query.cursor || query.filters?.length ? undefined : 'older-page',
      truncated: !query.cursor && !query.filters?.length, stats: { totalLines: lines.length, durationMs: 12 },
    } } })
  })
  await page.route('**/logging-workbench/histogram', async route => {
    const query = route.request().postDataJSON()
    histograms.push(query)
    const start = Date.parse(query.start), end = Date.parse(query.end)
    const interval = (end - start) / 60
    await route.fulfill({ json: { code: 0, data: {
      buckets: Array.from({ length: 60 }, (_, index) => ({
        start: new Date(start + index * interval).toISOString(),
        end: new Date(start + (index + 1) * interval).toISOString(), count: index >= 30 && index < 40 ? 700 : 100,
      })), totalLines: 12000, intervalMs: interval,
    } } })
  })
  await page.goto('/kubernetes/logging?clusterId=4&namespace=apps&range=custom&start=2026-09-05T01:00:00.000Z&end=2026-09-05T02:00:00.000Z')
  await page.getByRole('checkbox', { name: '查询成功后自动放大' }).uncheck()
  await page.getByRole('button', { name: '查询日志', exact: true }).click()
  await expect(page.locator('.histogram-total')).toContainText('12,000')
  expect(histograms[0]).toEqual(queries[0])
  expect(await page.locator('.log-entry').count()).toBeLessThan(100)
  await page.locator('.log-scroll').evaluate(element => { element.scrollTop = 2200 })
  await expect.poll(() => page.locator('.log-entry').first().getAttribute('data-log-index')).not.toBe('0')
  const position = await page.locator('.log-scroll').evaluate(element => element.scrollTop)
  await page.getByRole('button', { name: '加载更早日志', exact: true }).click()
  await expect(page.locator('.line-count').first()).toHaveText('520 行')
  expect(queries[1]).toEqual({ ...queries[0], cursor: 'older-page' })
  expect(histograms).toHaveLength(1)
  expect(await page.locator('.log-scroll').evaluate(element => element.scrollTop)).toBeCloseTo(position, -1)
  expect(await page.locator('.log-entry').count()).toBeLessThan(100)
  await page.locator('.log-scroll').evaluate(element => { element.scrollTop = 0 })
  await page.getByRole('button', { name: '查看第 1 行详情', exact: true }).click()
  const details = page.getByRole('dialog', { name: '日志详情', exact: true })
  await details.getByRole('button', { name: /仅看.*request_id/ }).click()
  await expect.poll(() => queries.length).toBe(3)
  expect(queries[2]).toMatchObject({
    start: queries[0]!.start, end: queries[0]!.end,
    filters: [{ source: 'json', field: 'request_id', operator: 'eq', value: 'req-702' }],
  })
  await expect(page.locator('.histogram-bucket')).toHaveCount(60)
  await page.locator('.histogram-bucket').nth(5).click()
  await expect.poll(() => queries.length).toBe(4)
  expect(queries[3]).toMatchObject({
    start: '2026-09-05T01:05:00.000Z', end: '2026-09-05T01:06:00.000Z', filters: queries[2]!.filters,
  })
  await expect(page.locator('.histogram-total')).toContainText('12,000')
  await assertNoHorizontalOverflow(page)
  await assertNoSeriousAccessibilityViolations(page)
  if (testInfo.project.name === 'desktop-1440') {
    await page.setViewportSize({ width: 1440, height: 1400 })
    await page.locator('.logging-workbench .k8s-page-header').scrollIntoViewIfNeeded()
    await page.screenshot({ path: 'node_modules/.cache/playwright/logging-exploration-preview.png', fullPage: true })
  }
  api.assertSafeAndHandled()
})
