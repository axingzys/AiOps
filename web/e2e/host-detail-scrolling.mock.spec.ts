import { expect, test, type Page } from '@playwright/test'
import { mockUser } from './fixtures/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { assertNoHorizontalOverflow } from './support/quality-gates'
import { WorkbenchApiMock } from './support/workbench-api-mock'

const host = {
  id: 7, name: 'fixture-host', ip: '192.0.2.7', port: 22, status: 1,
  machineType: 'virtual', osType: 'windows', cpuCores: 8, cpuUsage: 1.5,
  memoryTotal: 6 * 1024 ** 3, memoryUsed: 2 * 1024 ** 3, memoryUsage: 33.3,
}
const hostResponses = new Map<string, unknown>([
  ['/api/v1/profile', { ...mockUser, roles: [{ code: 'admin' }] }],
  ['/api/v1/menus/user', [{ ID: 100, name: '主机管理', path: '/asset/hosts', icon: 'Monitor', status: 1, visible: 1 }]],
  ['/api/v1/hosts/7', host],
  ['/api/v1/hosts/7/trends', {
    hostId: 7, range: '1h', end: '2026-09-05T02:00:00Z',
    points: [
      { timestamp: Date.parse('2026-09-05T01:59:00Z'), cpuUsage: 1.2, memoryUsage: 33.3 },
      { timestamp: Date.parse('2026-09-05T02:00:00Z'), cpuUsage: 1.5, memoryUsage: 33.3 },
    ],
  }],
  ['/api/v1/host-inspection-reports', { list: [], total: 0 }],
  ['/api/v1/asset-permissions/user/host', { permissions: 127 }],
])

async function mockHostDetail(page: Page, responses = hostResponses) {
  const api = new WorkbenchApiMock()
  await api.install(page)
  await page.route('**/api/v1/**', route => {
    const request = route.request()
    const pathname = new URL(request.url()).pathname
    if (request.method() === 'GET' && responses.has(pathname)) {
      return route.fulfill({ json: { code: 0, data: responses.get(pathname) } })
    }
    return route.fallback()
  })
  return api
}

test('滚动时桌面吸顶栏遮住指标，窄屏标题随页面滚动', async ({ page }, testInfo) => {
  const viewport = page.viewportSize()!
  await page.setViewportSize({ width: viewport.width, height: Math.min(viewport.height, 900) })
  const showInvestigationTab = testInfo.project.name === 'desktop-1920'
  await page.addInitScript(showTab => {
    localStorage.setItem('token', `e30.${btoa(JSON.stringify({ user_id: 1 }))}.test`)
    if (showTab) {
      sessionStorage.setItem('opshub:investigation:tabs:v1:user-1', JSON.stringify({
        tabs: [{ id: 'demo-logs', kind: 'logging', location: { path: '/kubernetes/logging', query: {} } }],
      }))
    }
  }, showInvestigationTab)
  const api = await mockHostDetail(page)

  await page.goto('/asset/hosts/7?tab=performance')
  await expect(page.getByRole('navigation', { name: '排查工作页签' })).toHaveCount(showInvestigationTab ? 1 : 0)
  const sticky = page.locator('.workbench-sticky')
  const hostTabs = page.getByRole('tablist', { name: '主机详情分类' })
  const cpuLabel = page.getByText('当前 CPU 使用率', { exact: true })
  await expect(cpuLabel).toBeVisible()
  await expect(sticky.locator('.host-detail-header')).toHaveCSS('background-color', 'rgb(255, 255, 255)')
  await expect(hostTabs).toHaveCSS('background-color', 'rgb(255, 255, 255)')

  const scroll = await cpuLabel.evaluate(label => {
    const scrollport = label.closest('.el-main')!
    const header = scrollport.querySelector('.workbench-sticky')!
    const viewportTop = scrollport.getBoundingClientRect().top
    scrollport.scrollTop = label.getBoundingClientRect().top - viewportTop - 4
    const metric = label.getBoundingClientRect()
    const probeY = viewportTop + 8
    return {
      scrollTop: scrollport.scrollTop,
      probeOverMetric: metric.top <= probeY && metric.bottom > probeY,
      covered: header.contains(document.elementFromPoint(metric.left + 5, probeY)),
      headerBottom: header.getBoundingClientRect().bottom,
      viewportTop,
      backdrop: getComputedStyle(header, '::before').backgroundColor,
      pageBackground: getComputedStyle(scrollport).backgroundColor,
    }
  })
  expect(scroll.scrollTop).toBeGreaterThan(0)
  if (viewport.width > 900) {
    expect(scroll.probeOverMetric).toBe(true)
    expect(scroll.covered).toBe(true)
    expect(scroll.backdrop).toBe(scroll.pageBackground)
    await expect(hostTabs).toBeInViewport()
    await hostTabs.getByRole('tab', { name: '总览' }).click()
    await expect(hostTabs.getByRole('tab', { name: '总览' })).toHaveAttribute('aria-selected', 'true')
  } else {
    expect(scroll.headerBottom).toBeLessThan(scroll.viewportTop)
  }
  await assertNoHorizontalOverflow(page)
  api.assertSafeAndHandled()
})

test('资产清单长表用足剩余高度，矮屏随页面滚动，短表按内容收起', async ({ page }, testInfo) => {
  test.skip(testInfo.project.name !== 'desktop-1920', '本用例直接切换大屏和矮屏尺寸')
  const wide = { width: 2560, height: 1270 }
  await page.setViewportSize(wide)
  await seedReadOnlySession(page)
  const responses = new Map(hostResponses)
  responses.set('/api/v1/agents/7/inventory', {
    hostId: 7,
    listeningPorts: Array.from({ length: 40 }, (_, i) => ({ protocol: 'tcp', port: 8000 + i, name: 'fixture-app' })),
    topProcesses: [{ pid: 26, name: 'fixture-app', command: '/usr/bin/fixture-app' }],
    topIoProcesses: Array.from({ length: 30 }, (_, i) => ({ pid: 100 + i, name: 'fixture-io' })),
  })
  const api = await mockHostDetail(page, responses)
  await page.goto('/asset/hosts/7?tab=inventory')
  const tabs = page.getByRole('tablist', { name: 'Agent采集分类' })
  await tabs.getByRole('tab', { name: /监听端口/ }).click()
  const table = page.locator('.single-table-panel .el-table')
  const body = table.locator('.el-table__body-wrapper .el-scrollbar__wrap')
  const header = table.locator('.el-table__header-wrapper')
  const scrollArea = page.locator('.layout-content > .el-main')
  const tableHeight = () => table.evaluate(element => element.getBoundingClientRect().height)

  await expect.poll(tableHeight).toBeGreaterThan(660)
  const bottomGap = await table.evaluate(element => {
    const scrollport = element.closest('.el-main')!
    return scrollport.getBoundingClientRect().bottom - element.getBoundingClientRect().bottom
  })
  expect(bottomGap).toBeGreaterThanOrEqual(0)
  expect(bottomGap).toBeLessThan(65)
  expect(await scrollArea.evaluate(element => element.scrollHeight - element.clientHeight)).toBeLessThanOrEqual(1)
  const headerTop = (await header.boundingBox())!.y
  await body.evaluate(element => { element.scrollTop = element.scrollHeight })
  await expect.poll(() => body.evaluate(element => element.scrollTop)).toBeGreaterThan(0)
  await expect(table.getByRole('row').filter({ hasText: '8039' }).getByRole('button', { name: '监控' })).toBeInViewport()
  expect((await header.boundingBox())!.y).toBeCloseTo(headerTop, 0)

  await page.setViewportSize({ width: 1440, height: 620 })
  await expect(table).toHaveCSS('max-height', 'none')
  expect(await scrollArea.evaluate(element => element.scrollHeight - element.clientHeight)).toBeGreaterThan(0)
  expect(await body.evaluate(element => element.scrollHeight - element.clientHeight)).toBeLessThanOrEqual(1)

  await page.setViewportSize(wide)
  await expect.poll(tableHeight).toBeGreaterThan(660)
  await tabs.getByRole('tab', { name: /^进程/ }).click()
  await expect.poll(tableHeight).toBeLessThan(200)
  await tabs.getByRole('tab', { name: /^Top IO/ }).click()
  await expect.poll(tableHeight).toBeGreaterThan(660)
  await assertNoHorizontalOverflow(page)
  api.assertSafeAndHandled()
})
