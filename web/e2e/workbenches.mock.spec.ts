import { expect, test, type Page } from '@playwright/test'
import { mockCluster } from './fixtures/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import {
  defaultTrafficOverview,
  defaultTrafficScanId,
  defaultTrafficTopology,
  loggingQueryPath,
  loggingStatusPath,
  trafficOverviewPath,
  trafficTopologyPath,
  WorkbenchApiMock,
  type WorkbenchApiMockOptions,
} from './support/workbench-api-mock'
import {
  assertKeyboardEntry,
  assertKeyboardSequence,
  assertNoHorizontalOverflow,
  assertNoSeriousAccessibilityViolations,
  assertNotObscured,
  BrowserDiagnostics,
} from './support/quality-gates'

const openLogging = async (page: Page) => {
  await page.goto('/kubernetes/logging?clusterId=4&view=query&namespace=apps&migratedFrom=addons-logging')
  await expect(page.getByRole('heading', { name: '日志查询', level: 1 })).toBeVisible()
}

const openTrafficTopology = async (page: Page) => {
  await page.goto('/kubernetes/network/traffic-governance?clusterId=4&section=topology&migratedFrom=addons-traffic-gateway')
  await expect(page.getByRole('heading', { name: '入口流量治理', level: 1 })).toBeVisible()
}

test.describe('P6 独立工作台 mock 浏览器门', () => {
  let api: WorkbenchApiMock | undefined
  let diagnostics: BrowserDiagnostics | undefined

  const setup = async (page: Page, options: WorkbenchApiMockOptions = {}) => {
    api = new WorkbenchApiMock(options)
    diagnostics = new BrowserDiagnostics()
    diagnostics.install(page)
    await page.clock.setFixedTime('2026-09-05T02:00:00.000Z')
    await seedReadOnlySession(page)
    await api.install(page)
    return api
  }

  test.afterEach(async () => {
    api?.assertSafeAndHandled()
    diagnostics?.assertClean()
    api = undefined
    diagnostics = undefined
  })

  test('日志工作台在五档视口满足全页 axe、键盘、移动遮挡和请求预算', async ({ page }, testInfo) => {
    const currentApi = await setup(page)
    await openLogging(page)

    const clusterSelect = page.getByRole('combobox', { name: '选择日志工作台集群' })
    const refresh = page.getByRole('button', { name: '刷新日志工作台' })
    const query = page.getByRole('button', { name: '查询日志' })
    await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1)
    await expect(page.getByText('旧日志入口已迁移到独立工作台')).toBeVisible()
    await expect(page.getByText('已接入')).toBeVisible()
    await assertNotObscured(query)
    await assertNoHorizontalOverflow(page)
    await assertKeyboardEntry(page)

    if (testInfo.project.name === 'desktop-1440') {
      await assertKeyboardSequence(page, [clusterSelect, refresh, query])
      await page.keyboard.press('Enter')
    } else {
      await query.click()
    }
    await expect(page.getByText('workbench fixture ready')).toBeVisible()
    await expect(page.locator('.histogram-total')).toBeVisible()
    await page.getByRole('button', { name: '退出全屏', exact: true }).click()
    await assertNoSeriousAccessibilityViolations(page)
    await expect(page.getByRole('button', { name: '打开 AI 运维助手' })).toHaveCount(0)

    if (testInfo.project.name === 'mobile-390') {
      await expect(page.locator('#primary-navigation')).toHaveCount(0)
    }

    await page.locator('.logging-workbench .k8s-page-header').scrollIntoViewIfNeeded()
    await expect(page).toHaveScreenshot('logging-workbench.png', {
      animations: 'disabled',
      caret: 'hide',
      fullPage: true,
      scale: 'css',
    })

    expect(currentApi.count(loggingStatusPath(mockCluster.id))).toBe(1)
    expect(currentApi.count(loggingQueryPath(mockCluster.id))).toBe(1)
    expect(currentApi.countWhere(request => (
      request.pathname.startsWith('/api/v1/plugins/kubernetes/') && request.method === 'POST'
    ))).toBe(2)
    currentApi.assertRequestBudget(10, {
      [loggingStatusPath(mockCluster.id)]: 1,
      [loggingQueryPath(mockCluster.id)]: 1,
    })
  })

  test('Traffic overview→topology 每次使用同一快照且刷新保持 GET-only', async ({ page }, testInfo) => {
    const firstScanId = defaultTrafficScanId
    const secondScanId = 'scan-01JSECOND0123456789ABCDE'
    const currentApi = await setup(page, {
      trafficOverviewResponses: [
        { data: { ...defaultTrafficOverview, scanId: firstScanId } },
        { data: { ...defaultTrafficOverview, scanId: secondScanId } },
      ],
      trafficTopologyResponses: [
        { data: { ...defaultTrafficTopology, scanId: firstScanId } },
        { data: { ...defaultTrafficTopology, scanId: secondScanId } },
      ],
    })
    await openTrafficTopology(page)

    const clusterSelect = page.getByRole('combobox', { name: '选择流量治理集群' })
    const refresh = page.getByRole('button', { name: '刷新已有流量治理快照' })
    const topologyTab = page.getByRole('button', { name: '拓扑', exact: true })
    await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1)
    await expect(page.getByText('旧 Traffic Gateway 入口已迁移')).toBeVisible()
    await expect(page.getByText('仅查看服务端已有观测快照')).toBeVisible()
    await expect(page.getByText('1 节点 / 0 连线')).toBeVisible()
    await assertNotObscured(refresh)
    await assertNoHorizontalOverflow(page)
    await assertKeyboardEntry(page)

    if (testInfo.project.name === 'desktop-1440') {
      await assertKeyboardSequence(page, [clusterSelect, refresh, topologyTab])
    }

    await refresh.click()
    await expect.poll(() => currentApi.count(trafficOverviewPath(mockCluster.id))).toBe(2)
    await expect.poll(() => currentApi.count(trafficTopologyPath(mockCluster.id))).toBe(2)

    const topologyRequests = currentApi.requests.filter(request => (
      request.pathname === trafficTopologyPath(mockCluster.id)
    ))
    expect(topologyRequests.map(request => new URLSearchParams(request.search).get('scanId')))
      .toEqual([firstScanId, secondScanId])
    expect(currentApi.countWhere(request => (
      request.pathname.includes('/network/traffic-governance') && request.method !== 'GET'
    ))).toBe(0)
    await assertNoSeriousAccessibilityViolations(page)
    await expect(page.getByRole('button', { name: '打开 AI 运维助手' })).toHaveCount(0)

    if (testInfo.project.name === 'mobile-390') {
      await expect(page.locator('#primary-navigation')).toHaveCount(0)
    }

    await page.locator('.traffic-workbench .page-header').scrollIntoViewIfNeeded()
    await expect(page).toHaveScreenshot('traffic-governance-workbench.png', {
      animations: 'disabled',
      caret: 'hide',
      fullPage: true,
      scale: 'css',
    })

    currentApi.assertRequestBudget(10, {
      [trafficOverviewPath(mockCluster.id)]: 2,
      [trafficTopologyPath(mockCluster.id)]: 2,
    })
  })

  test('日志状态初次失败不会伪装成尚未接入', async ({ page }, testInfo) => {
    test.skip(testInfo.project.name !== 'desktop-1440', '错误态门在主桌面项目执行')
    const currentApi = await setup(page, {
      loggingStatusResponses: [{ businessError: { message: '状态服务暂时不可用' } }],
    })
    await openLogging(page)

    await expect(page.locator('.logging-workbench .error-notice')).toContainText('状态服务暂时不可用')
    await expect(page.getByText('状态待确认')).toBeVisible()
    await expect(page.getByText('尚未接入')).toHaveCount(0)
    await expect(page.getByRole('button', { name: '查询日志' })).toBeDisabled()
    await assertNoSeriousAccessibilityViolations(page)
    await expect(page.getByRole('button', { name: '打开 AI 运维助手' })).toHaveCount(0)
    currentApi.assertRequestBudget(8, { [loggingStatusPath(mockCluster.id)]: 1 })
  })

  test('两套工作台刷新失败均保留上次成功快照', async ({ page }, testInfo) => {
    test.skip(testInfo.project.name !== 'desktop-1440', 'SWR 错误门在主桌面项目执行')
    const loggingApi = await setup(page, {
      loggingStatusResponses: [
        {},
        { businessError: { message: '日志状态刷新超时' } },
      ],
    })
    await openLogging(page)
    await page.getByRole('button', { name: '刷新日志工作台' }).click()
    await expect(page.locator('.logging-workbench .error-notice')).toContainText('刷新失败，继续显示上次结果：日志状态刷新超时')
    await expect(page.getByText('已接入')).toBeVisible()
    loggingApi.assertRequestBudget(8, { [loggingStatusPath(mockCluster.id)]: 2 })

    // Use a fresh page fixture on the same browser page; reset routing first so
    // all subsequent calls belong to the new deterministic Traffic fixture.
    loggingApi.assertSafeAndHandled()
    api = undefined
    await page.unroute('**/*')
    const trafficApi = new WorkbenchApiMock({
      trafficOverviewResponses: [
        {},
        { businessError: { message: '流量快照刷新超时' } },
      ],
    })
    api = trafficApi
    await trafficApi.install(page)
    await page.goto('/kubernetes/network/traffic-governance?clusterId=4&section=overview')
    await expect(page.getByRole('heading', { name: '入口流量治理', level: 1 })).toBeVisible()
    await page.getByRole('button', { name: '刷新已有流量治理快照' }).click()
    await expect(page.locator('.traffic-workbench .error-notice')).toContainText('刷新失败，继续显示上次结果：流量快照刷新超时')
    await expect(page.locator('.traffic-workbench .summary-strip > div').filter({ hasText: '控制器' }))
      .toContainText('1')
    trafficApi.assertRequestBudget(8, { [trafficOverviewPath(mockCluster.id)]: 2 })
  })
})

test('Traffic 无已有快照时显示真实空态且不请求拓扑或扫描', async ({ page }) => {
  const currentApi = new WorkbenchApiMock()
  await seedReadOnlySession(page)
  await currentApi.install(page)
  const reads: string[] = []
  const pageErrors: string[] = []
  page.on('pageerror', error => pageErrors.push(error.message))
  await page.route(`**${trafficOverviewPath(mockCluster.id)}`, async route => {
    reads.push(route.request().method())
    await route.fulfill({
      status: 404,
      contentType: 'application/json',
      body: JSON.stringify({ code: 404, errorCode: 'TRAFFIC_SNAPSHOT_NOT_FOUND', message: '尚无可读取的流量治理快照' }),
    })
  })
  await page.goto('/kubernetes/network/traffic-governance?clusterId=4&section=topology')
  await expect(page.getByText('暂无可读取的流量治理快照')).toBeVisible()
  await expect(page.locator('.traffic-workbench .error-notice')).toHaveCount(0)
  await expect(page.locator('.traffic-workbench .summary-strip')).toHaveCount(0)
  await expect(page.locator('.el-message--error')).toHaveCount(0)
  await page.getByRole('button', { name: '刷新已有流量治理快照' }).click()
  await expect.poll(() => reads.length).toBe(2)
  await expect(page.getByText('暂无可读取的流量治理快照')).toBeVisible()
  expect(reads).toEqual(['GET', 'GET'])
  expect(currentApi.count(trafficTopologyPath(mockCluster.id))).toBe(0)
  expect(pageErrors).toEqual([])
  currentApi.assertSafeAndHandled()
  await assertNoHorizontalOverflow(page)
  await assertNoSeriousAccessibilityViolations(page)
})

test('Traffic 切换到空快照集群时清除旧拓扑加载状态并忽略迟到结果', async ({ page }) => {
  const currentApi = new WorkbenchApiMock()
  await seedReadOnlySession(page)
  await currentApi.install(page)
  await page.route('**/api/v1/plugins/kubernetes/clusters', async route => {
    expect(route.request().method()).toBe('GET')
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({
      code: 0, data: [mockCluster, { ...mockCluster, id: 5, name: 'empty-cluster', alias: '空快照集群' }],
    }) })
  })
  await page.route(`**${trafficOverviewPath(5)}`, async route => {
    expect(route.request().method()).toBe('GET')
    await route.fulfill({ status: 404, contentType: 'application/json', body: JSON.stringify({
      code: 404, errorCode: 'TRAFFIC_SNAPSHOT_NOT_FOUND', message: '尚无可读取的流量治理快照',
    }) })
  })
  let releaseTopology: (() => void) | undefined
  await page.route(`**${trafficTopologyPath(mockCluster.id)}**`, async route => {
    expect(route.request().method()).toBe('GET')
    await new Promise<void>(resolve => { releaseTopology = resolve })
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ code: 0, data: defaultTrafficTopology }) })
  })
  try {
    await page.goto('/kubernetes/network/traffic-governance?clusterId=4&section=topology')
    await expect(page.getByText('正在读取拓扑快照…')).toBeVisible()
    await expect.poll(() => Boolean(releaseTopology)).toBe(true)
    await page.locator('.traffic-workbench .cluster-select .el-select__wrapper').click()
    await page.getByRole('option', { name: '空快照集群' }).click()
    await expect(page.getByText('暂无可读取的流量治理快照')).toBeVisible()
    await expect(page.getByRole('button', { name: '刷新已有流量治理快照' })).not.toHaveClass(/is-loading/)
    releaseTopology?.()
    await expect(page.locator('.traffic-workbench .summary-strip')).toHaveCount(0)
    await expect(page.getByText('暂无可读取的流量治理快照')).toBeVisible()
    currentApi.assertSafeAndHandled()
  } finally {
    releaseTopology?.()
  }
})
