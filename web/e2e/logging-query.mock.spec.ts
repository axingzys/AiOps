import { test, expect, type Route } from '@playwright/test'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock, defaultLoggingQuery } from './support/workbench-api-mock'
import { assertNoHorizontalOverflow, assertNoSeriousAccessibilityViolations } from './support/quality-gates'

// These regression flows intentionally exercise the inline viewer. The default
// automatic expansion is covered by logging-multiselect.mock.spec.ts.
test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('opshub:logging:reading-preferences:v1', JSON.stringify({ autoExpand: false })))
})

test('多关键词、绝对时间、上下文及导出使用同一次查询条件', async ({ page }, testInfo) => {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  const queries: Record<string, any>[] = []
  const line = { ...defaultLoggingQuery.lines[0], level: 'error', message: 'upstream timeout: request_id=req-702 retry=3 duration=5000ms' }
  const jsonLine = { ...line, unixNano: '1788573571000000000', level: 'warn', message: JSON.stringify({ level: 'warn', message: 'timeout waiting for connection', request_id: 'req-702', service: 'checkout' }) }
  await page.route('**/logging-workbench/context-query', async route => {
    queries.push(route.request().postDataJSON())
    await route.fulfill({ json: { code: 0, data: { ...defaultLoggingQuery, lines: [line, jsonLine], stats: { totalLines: 2, durationMs: 38 } } } })
  })
  let around: Record<string, any> | undefined
  await page.route('**/logging-workbench/context-around', async route => {
    around = route.request().postDataJSON()
    await route.fulfill({ json: { code: 0, data: { ...defaultLoggingQuery, lines: [{ ...line, message: 'connection pool exhausted before request' }, line] } } })
  })
  let exported: Record<string, any> | undefined
  await page.route('**/logging-workbench/export', async route => {
    exported = route.request().postDataJSON()
    await route.fulfill({ contentType: 'application/json', body: JSON.stringify({ lines: [line] }) })
  })
  await page.goto('/kubernetes/logging?clusterId=4&namespace=apps')
  await page.getByRole('combobox', { name: '查询范围', exact: true }).press('ArrowDown')
  await page.getByRole('option', { name: '指定容器', exact: true }).click()
  await page.getByRole('combobox', { name: 'Pod 名称', exact: true }).press('ArrowDown')
  await page.getByRole('option', { name: 'api-7d8f9', exact: true }).click()
  await page.getByRole('combobox', { name: '容器名称', exact: true }).press('ArrowDown')
  await page.getByRole('option', { name: 'api', exact: true }).click()
  const keyword = page.getByRole('textbox', { name: '关键词', exact: true })
  await keyword.fill('timeout'); await keyword.press('Enter')
  await keyword.fill('request_id'); await keyword.press('Enter')
  await page.getByLabel('忽略大小写').check()
  await page.getByRole('combobox', { name: '组合条件', exact: true }).press('ArrowDown')
  await page.getByRole('option', { name: '任一满足 OR', exact: true }).click()
  await page.getByRole('button', { name: '自定义', exact: true }).click()
  await page.getByLabel('开始时间', { exact: true }).fill('2026-09-05 09:00')
  await page.getByLabel('开始时间', { exact: true }).press('Tab')
  await page.getByLabel('结束时间', { exact: true }).fill('2026-09-05 10:00')
  await page.getByLabel('结束时间', { exact: true }).press('Tab')
  expect(queries).toHaveLength(0)
  await page.getByRole('button', { name: '查询日志', exact: true }).click()
  await expect(page.getByText(line.message, { exact: true })).toBeVisible()
  expect(queries[0]).toMatchObject({ scope: 'container', pod: 'api-7d8f9', container: 'api', namespace: 'apps', keywords: ['timeout', 'request_id'], keywordMatch: 'any', ignoreCase: true, start: '2026-09-05T01:00:00.000Z', end: '2026-09-05T02:00:00.000Z' })
  await expect(page.locator('.log-message mark').first()).toHaveText('timeout')
  await page.getByText('展开 JSON', { exact: true }).click()
  await expect(page.locator('.json-content')).toContainText('checkout')
  await assertNoHorizontalOverflow(page)
  await assertNoSeriousAccessibilityViolations(page)
  await page.getByRole('button', { name: '查看第 1 行详情', exact: true }).click()
  const details = page.getByRole('dialog', { name: '日志详情', exact: true })
  await expect(details.getByText('识别字段', { exact: false })).toBeVisible()
  await expect(details.getByText('req-702', { exact: true })).toBeVisible()
  await assertNoHorizontalOverflow(page)
  await assertNoSeriousAccessibilityViolations(page)
  await details.getByRole('button', { name: '关闭此对话框', exact: true }).click()
  if (testInfo.project.name === 'desktop-1440') {
    const originalViewport = page.viewportSize()!
    await page.setViewportSize({ width: 1440, height: 1350 })
    await page.locator('.logging-workbench .k8s-page-header').scrollIntoViewIfNeeded()
    await page.screenshot({ path: 'node_modules/.cache/playwright/logging-preview.png' })
    await page.setViewportSize(originalViewport)
  }
  await page.getByRole('button', { name: '查看第 1 行上下文', exact: true }).click()
  await expect(page.getByText('connection pool exhausted before request', { exact: true })).toBeVisible()
  await expect(page.locator('.el-dialog .anchor-line')).toContainText(line.message)
  expect(around).toMatchObject({ scope: 'container', namespace: 'apps', pod: line.pod, container: line.container, keywords: [] })
  expect(around).not.toHaveProperty('keyword')
  await page.getByRole('dialog', { name: '日志上下文', exact: true }).locator('.el-dialog__headerbtn').click()
  await keyword.fill('changed'); await keyword.press('Enter')
  const download = page.waitForEvent('download')
  await page.getByRole('button', { name: 'JSON', exact: true }).click()
  expect((await download).suggestedFilename()).toMatch(/\.json$/)
  expect(exported).toMatchObject({ ...queries[0], format: 'json' })
  await page.getByRole('combobox', { name: '业务命名空间', exact: true }).press('ArrowDown')
  await page.getByRole('option', { name: 'payments', exact: true }).click()
  await expect(page.getByRole('combobox', { name: 'Pod 名称', exact: true })).toHaveValue('')
  await expect(page.getByRole('combobox', { name: '容器名称', exact: true })).toHaveValue('')
  api.assertSafeAndHandled()
})

test('实时跟随接收日志并明确显示断流原因', async ({ page }) => {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  await page.route('**/logging-workbench/tail/sessions', route => route.fulfill({ json: { code: 0, data: { sessionId: 'tail-1', streamUrl: '/api/v1/plugins/kubernetes/clusters/4/logging-workbench/tail/sessions/tail-1/stream' } } }))
  await page.route('**/logging-workbench/tail/sessions/tail-1/stream', route => route.fulfill({ contentType: 'text/event-stream', body: `event: line\ndata: ${JSON.stringify(defaultLoggingQuery.lines[0])}\n\nevent: error\ndata: {"message":"日志量超过单次跟随上限，请缩小范围"}\n\n` }))
  await page.route('**/logging-workbench/tail/sessions/tail-1', route => route.fulfill({ json: { code: 0, data: {} } }))
  await page.goto('/kubernetes/logging?clusterId=4&namespace=apps&view=tail')
  await page.getByRole('button', { name: '开始跟随', exact: true }).click()
  await expect(page.getByText('workbench fixture ready', { exact: true })).toBeVisible()
  await expect(page.getByTestId('tail-stopped-notice').filter({ hasText: '日志量超过单次跟随上限' })).toBeVisible()
  await expect(page.getByRole('button', { name: '开始跟随', exact: true })).toBeEnabled()
  api.assertSafeAndHandled()
})


test('跟随中的筛选条件锁定且可以立即停止', async ({ page }) => {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  let streamRoute: Route | undefined
  let deleted = 0
  await page.route('**/logging-workbench/tail/sessions', route => route.fulfill({ json: { code: 0, data: { sessionId: 'tail-active', streamUrl: '/api/v1/plugins/kubernetes/clusters/4/logging-workbench/tail/sessions/tail-active/stream' } } }))
  await page.route('**/logging-workbench/tail/sessions/tail-active/stream', route => { streamRoute = route })
  await page.route('**/logging-workbench/tail/sessions/tail-active', async route => { deleted++; await route.fulfill({ json: { code: 0, data: {} } }) })
  await page.goto('/kubernetes/logging?clusterId=4&namespace=apps&view=tail')
  await page.getByRole('button', { name: '开始跟随', exact: true }).click()
  await expect.poll(() => Boolean(streamRoute)).toBe(true)
  await expect(page.getByRole('combobox', { name: '查询范围', exact: true })).toBeDisabled()
  const pause = page.getByRole('button', { name: '停止跟随', exact: true })
  await expect(pause).toBeEnabled()
  await pause.click()
  await expect.poll(() => deleted).toBe(1)
  await expect(page.getByRole('combobox', { name: '查询范围', exact: true })).toBeEnabled()
  await streamRoute!.abort().catch(() => undefined)
  api.assertSafeAndHandled()
})
