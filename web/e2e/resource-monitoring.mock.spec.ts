import { expect, test, type Page } from '@playwright/test'
import { mockMenus, mockUser } from './fixtures/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'

const base = '/api/v1/plugins/kubernetes'
test.afterEach(async ({ page }) => { await page.goto('about:blank') })

const providerMessage = '当前集群未提供资源指标，请管理员部署兼容的 Metrics Server 或其他兼容组件'
async function setup(page: Page, options: { admin?: boolean; state?: string; bound?: boolean; workload?: boolean } = {}) {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  const state = { metrics: options.state || 'ready', bound: options.bound ?? false, resourceDenied: false, historyFailed: false, scaledZero: false, reads: 0, historyReads: 0, writes: [] as string[] }
  await page.route('**/api/v1/profile', route => route.fulfill({ json: { code: 0, data: { ...mockUser, roles: [{ code: options.admin ? 'admin' : 'viewer' }] } } }))
  await page.route('**/api/v1/menus/user', route => route.fulfill({ json: { code: 0, data: [{ ...mockMenus[0], children: [...mockMenus[0].children, { ID: 109, parentId: 100, name: '工作负载', path: '/kubernetes/workloads', icon: 'Platform', status: 1, visible: 1 }] }] } }))
  await page.route('**/api/v1/plugins/kubernetes/**', async route => {
    const url = new URL(route.request().url())
    const path = url.pathname
    const success = (data: unknown) => route.fulfill({ json: { code: 0, data } })
    if (path === `${base}/clusters/4/access`) return success({
      clusterId: 4, userId: 1, platformAdmin: Boolean(options.admin), credentialReady: true,
      allNamespaces: false, namespaces: ['prod'], clusterActions: [],
      namespaceActions: { prod: ['workloads.view', 'pods.view', ...(state.metrics === 'forbidden' ? [] : ['metrics.view'])] },
      namespaceRules: { prod: [
        { apiGroups: [''], resources: ['pods'], verbs: ['get', 'list', 'watch'] },
        ...(state.metrics === 'forbidden' ? [] : [{ apiGroups: ['metrics.k8s.io'], resources: ['pods'], verbs: ['get', 'list'] }]),
      ] }, grants: [], warnings: [],
    })
    if (path === `${base}/resources/namespaces`) return success([{ name: 'prod' }])
    if (path === `${base}/resources/workloads`) return success([{ name: 'api-pod', namespace: 'prod', type: options.workload ? 'Deployment' : 'Pod', replicas: '12/12', readyReplicas: 12, desiredReplicas: 12, containers: '1/1', podStatus: 'Running', restartCount: 0, images: ['nginx'], createdAt: '2026-10-01T00:00:00Z' }])
    if (path.endsWith('/monitoring/grafana/links')) return success({ supported: false })
    if (path.endsWith('/monitor/overview')) {
      state.reads++
      if (state.resourceDenied) return route.fulfill({ status: 403, json: { code: 403, message: '当前账号已无权访问此 Pod' } })
      const ready = state.metrics === 'ready'
      const metricsStatus = { state: state.metrics, reasonCode: ready ? 'METRICS_READY' : state.metrics === 'forbidden' ? 'METRICS_FORBIDDEN' : 'METRICS_API_NOT_PROVIDED', message: ready ? '资源指标可用' : state.metrics === 'forbidden' ? '当前账号没有读取资源指标的权限，请联系管理员授权' : providerMessage, fetchedAt: new Date().toISOString(), sampledAt: ready ? new Date().toISOString() : undefined, windowSeconds: 15, coverage: { expected: 1, available: ready ? 1 : 0 } }
      if (path.includes('/workloads/')) {
        const pods = Array.from({ length: state.scaledZero ? 0 : 12 }, (_, i) => ({ name: `api-${String(i).padStart(2, '0')}`, namespace: 'prod', nodeName: 'worker-1', phase: 'Running', ready: true, restartCount: i === 11 ? 2 : 0, cpuUsedMilli: ready || (state.metrics === 'partial' && i < 6) ? (i === 11 ? 0.07 : 0) : null, memoryUsedBytes: ready || (state.metrics === 'partial' && i < 6) ? i * 1048576 : null, metricsStatus }))
        return success({ workload: { uid: 'workload-uid', name: 'api-pod', namespace: 'prod', kind: 'Deployment', desiredReplicas: pods.length, readyReplicas: pods.length, availableReplicas: pods.length, updatedReplicas: pods.length }, source: { mode: 'realtime', metricsApiAvailable: ready, prometheusConfigured: state.bound, metricsStatus: { ...metricsStatus, coverage: { expected: pods.length, available: ready ? pods.length : state.metrics === 'partial' ? 6 : 0 } }, containerScope: 'regular_containers' }, monitoring: { configured: state.bound, scopeStatus: 'ready' }, capabilities: { realtime: true, history: state.bound, events: true }, pods: { total: pods.length, ready: pods.length, phaseDistribution: { Running: pods.length }, items: pods }, events: [] })
      }
      return success({ pod: { namespace: 'prod', name: 'api-pod', phase: 'Running', ready: true, nodeName: 'worker' }, source: { metricsApiAvailable: ready, prometheusAvailable: state.bound, prometheusConfigured: state.bound, collectedAt: metricsStatus.sampledAt || '', metricsStatus, containerScope: 'regular_containers' }, monitoring: { configured: state.bound, scopeStatus: state.bound ? 'ready' : 'unconfigured', grafanaSupported: false }, capabilities: { realtime: ready, history: state.bound, containerHistory: state.bound, events: true }, cpu: { usedMilli: ready ? 0 : null, requestMilli: 250, limitMilli: 500, usagePercent: ready ? 0 : null, requestPercent: ready ? 0 : null, limitPercent: ready ? 0 : null }, memory: { usedBytes: ready ? 1048576 : null, requestBytes: 2097152, limitBytes: 4194304, usagePercent: ready ? 25 : null, requestPercent: ready ? 50 : null, limitPercent: ready ? 25 : null }, restarts: 0, containers: [{ name: 'app', ready: true, restartCount: 0, cpuUsedMilli: ready ? 0 : null, memoryUsedBytes: ready ? 1048576 : null, cpuRequestMilli: 250, memoryRequestBytes: 2097152, cpuLimitMilli: 500, memoryLimitBytes: 4194304, metricsStatus }], conditions: [], events: [] })
    }
    if (path.endsWith('/monitor/history')) {
      state.historyReads++
      if (state.historyFailed) return success({ supported: true, status: 'error', metrics: { cpu: { status: 'error', reasonCode: 'PROMETHEUS_FORBIDDEN', message: 'CPU 查询被数据源拒绝' }, memory: { status: 'error', reasonCode: 'PROMETHEUS_TIMEOUT', message: '内存查询超时' } }, points: [] })
      if (!state.bound) return route.fulfill({ status: 409, json: { code: 409, errorCode: 'CAPABILITY_MISSING', message: '当前集群未配置 Prometheus 历史数据源' } })
      if (path.includes('/workloads/')) {
        const end = Date.now(), start = end - 3600000
        return success({ supported: true, status: 'ready', start: new Date(start).toISOString(), end: new Date(end).toISOString(), metrics: { cpu: { status: 'ready' }, memory: { status: 'ready' }, desiredReplicas: { status: 'ready' }, readyReplicas: { status: 'ready' }, availableReplicas: { status: 'ready' } }, points: Array.from({ length: 13 }, (_, i) => ({ time: new Date(start + i * 300000).toISOString(), cpuUsedMilli: 0.04 + 0.03 * Math.sin(i / 2) ** 2, memoryUsedBytes: (66 + i % 4) * 1048576, desiredReplicas: 12, readyReplicas: i < 3 ? 10 : 12, availableReplicas: i < 3 ? 9 : i < 6 ? 11 : 12 })) })
      }
      return success({ supported: true, status: 'partial', range: '1h', stepSeconds: 60, metrics: { cpu: { status: 'ready' }, memory: { status: 'no_data', reasonCode: 'PROMETHEUS_NO_DATA', message: '当前范围暂无内存指标' } }, points: [{ time: new Date(Date.now() - 60000).toISOString(), cpuUsedMilli: 0 }, { time: new Date().toISOString(), cpuUsedMilli: 5 }], source: { mode: 'prometheus' } })
    }
    if (path.includes('/datasources/prometheus')) {
      if (route.request().method() === 'GET') return success({ bound: state.bound, status: state.bound ? 'Configured' : 'Unbound' })
      state.writes.push(route.request().method())
      if (route.request().method() === 'DELETE') { state.bound = false; return success({ bound: false, status: 'Unbound' }) }
      const body = route.request().postDataJSON()
      expect(body.scope).toBe('dedicated')
      if (route.request().method() === 'PUT') state.bound = true
      return success({ bound: state.bound, status: 'Ready', message: route.request().method() === 'PUT' ? 'Prometheus 数据源已保存' : '连接测试通过', probe: { checks: [{ key: 'cpu', name: 'Pod CPU', status: 'success', message: '可查询' }, { key: 'memory', name: 'Pod 内存', status: 'warning', message: '当前范围暂无内存指标' }] } })
    }
    await route.fallback()
  })
  await page.goto(`/kubernetes/workloads?clusterId=4&namespace=prod&tab=${options.workload ? 'deployments' : 'pods'}`)
  await page.getByRole('button', { name: '监控', exact: true }).first().click()
  await expect(page.locator('.resource-monitor-dialog')).toBeVisible()
  return { state, api }
}

test('未提供 Metrics API 时历史独立显示，重新检测后恢复真实零值', async ({ page }, testInfo) => {
  const { state, api } = await setup(page, { state: 'not_provided', bound: true })
  const dialog = page.locator('.resource-monitor-dialog')
  await expect(dialog.getByText(providerMessage, { exact: true })).toBeVisible()
  await expect(dialog.getByRole('link', { name: /部署文档/ })).toHaveAttribute('href', /kubernetes-sigs\/metrics-server/)
  await expect(dialog.locator('.monitor-metric-value').first()).toHaveText('—')
  await expect.poll(() => state.historyReads).toBeGreaterThan(0)
  expect(state.writes).toEqual([])
  state.metrics = 'ready'
  await dialog.getByRole('button', { name: '重新检测', exact: true }).click()
  await expect(dialog.locator('.monitor-metric-value').first()).toHaveText(/0/)
  await expect(dialog.getByText(providerMessage, { exact: true })).toHaveCount(0)
  await page.screenshot({ path: testInfo.outputPath('monitor-recovered.png'), fullPage: true, animations: 'disabled' })
  api.assertSafeAndHandled()
})

test('指标权限不足不提示安装，也不向普通用户开放配置写入口', async ({ page }) => {
  const { state, api } = await setup(page, { state: 'forbidden' })
  const dialog = page.locator('.resource-monitor-dialog')
  await expect(dialog.getByText('当前账号没有读取资源指标的权限，请联系管理员授权', { exact: true })).toBeVisible()
  await expect(dialog.getByText(providerMessage, { exact: true })).toHaveCount(0)
  await expect(dialog.getByRole('button', { name: '监控数据源', exact: true })).toHaveCount(0)
  expect(state.writes).toEqual([])
  api.assertSafeAndHandled()
})

test('资源权限撤销后立即清除历史曲线并停止历史轮询', async ({ page }) => {
  await page.clock.install()
  const { state, api } = await setup(page, { bound: true })
  const dialog = page.locator('.resource-monitor-dialog')
  await expect(dialog.locator('.monitor-history-chart')).toBeVisible()
  const historyReads = state.historyReads
  state.resourceDenied = true
  await page.clock.fastForward(16000)
  await expect(dialog.getByText('当前账号已无权访问此 Pod', { exact: true }).first()).toBeVisible()
  await expect(dialog.locator('.monitor-history-chart')).not.toBeVisible()
  await expect(dialog.locator('.monitor-metric-value')).toHaveCount(0)
  await page.clock.fastForward(65000)
  expect(state.historyReads).toBe(historyReads)
  expect(state.writes).toEqual([])
  api.assertSafeAndHandled()
})

test('历史查询全部失败时显示异常而非暂无数据', async ({ page }) => {
  const { state, api } = await setup(page, { bound: true })
  state.historyFailed = true
  const dialog = page.locator('.resource-monitor-dialog')
  await dialog.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(dialog.getByText('历史数据：查询异常', { exact: true })).toBeVisible()
  await expect(dialog.getByText(/CPU 查询被数据源拒绝/).first()).toBeVisible()
  await expect(dialog.getByText('所选时间范围暂无历史样本，请检查采集配置和数据保留时间。', { exact: true })).toHaveCount(0)
  await expect(dialog.locator('.monitor-history-chart')).not.toBeVisible()
  await expect(dialog.locator('.monitor-metric-value').first()).toHaveText('0m')
  api.assertSafeAndHandled()
})

test('管理员从监控窗口配置，保存后恢复历史，解除绑定保留当前指标', async ({ page }, testInfo) => {
  const { state, api } = await setup(page, { admin: true })
  await page.locator('.resource-monitor-dialog').getByRole('button', { name: '监控数据源', exact: true }).click()
  const settings = page.locator('.cluster-datasource-dialog')
  await expect(settings).toBeVisible()
  await settings.getByRole('combobox', { name: 'Prometheus 数据范围' }).press('Enter')
  await page.getByRole('option', { name: '独立数据源：只采集当前集群' }).click()
  await settings.getByRole('textbox', { name: /命名空间/ }).fill('monitoring')
  await settings.getByRole('textbox', { name: /Service 名称/ }).fill('prometheus')
  await settings.getByRole('button', { name: '测试并保存', exact: true }).click()
  await expect(settings.getByText('Prometheus 数据源已保存', { exact: true })).toBeVisible()
  await expect(settings.getByText('当前范围暂无内存指标', { exact: true })).toBeVisible()
  await expect.poll(() => state.bound).toBe(true)
  await page.screenshot({ path: testInfo.outputPath('monitor-datasource-partial.png'), fullPage: true, animations: 'disabled' })
  await settings.getByRole('button', { name: '解除绑定', exact: true }).click()
  await page.locator('.el-message-box').getByRole('button', { name: '解除绑定', exact: true }).click()
  await expect.poll(() => state.bound).toBe(false)
  expect(state.writes).toEqual(['PUT', 'DELETE'])
  await settings.getByRole('button', { name: '关闭', exact: true }).click()
  await expect(page.locator('.resource-monitor-dialog .monitor-metric-value').first()).toHaveText(/0/)
  api.assertSafeAndHandled()
})


test('工作负载独立趋势、全量 Pod 排序和往返下钻', async ({ page }, testInfo) => {
  const { state, api } = await setup(page, { workload: true, bound: true })
  const dialog = page.locator('.resource-monitor-dialog')
  await expect(dialog.locator('.monitor-metric')).toHaveCount(4)
  await expect(dialog.locator('.monitor-metric-value').first()).toHaveText('0.07m')
  await expect(dialog.locator('.monitor-metric-value').nth(2)).toHaveText('12 / 12')
  await expect(dialog.getByText('可用率', { exact: true })).toHaveCount(0)
  await expect(dialog.locator('.monitor-history-chart canvas')).toBeVisible()
  await page.screenshot({ path: testInfo.outputPath('workload-monitor-overview.png'), fullPage: true, animations: 'disabled' })
  await dialog.getByRole('button', { name: '全屏', exact: true }).click()
  await expect(dialog).toHaveClass(/is-fullscreen/)
  await dialog.getByRole('tab', { name: 'Pod（12）' }).click()
  await dialog.getByRole('combobox', { name: 'Pod 排序' }).press('Enter')
  await page.getByRole('option', { name: 'CPU 从高到低' }).click()
  await expect(dialog.locator('.monitor-table tbody tr').first()).toContainText('api-11')
  await dialog.getByRole('textbox', { name: '搜索监控 Pod' }).fill('api-11')
  await expect(dialog.locator('.monitor-table tbody tr')).toHaveCount(1)
  await dialog.getByRole('button', { name: 'api-11', exact: true }).click()
  await expect(dialog.getByText('Pod 监控 - prod/api-11', { exact: true })).toBeVisible()
  await dialog.getByRole('button', { name: '返回工作负载' }).click()
  await expect(dialog.getByRole('tab', { name: 'Pod（12）' })).toHaveAttribute('aria-selected', 'true')
  await dialog.getByRole('tab', { name: '事件（0）' }).click()
  await expect(dialog.getByText('暂无事件', { exact: true })).toBeVisible()
  expect(state.writes).toEqual([])
  api.assertSafeAndHandled()
})


test('部分样本标明合计范围，无权限和零副本不显示虚假用量或可用率', async ({ page }) => {
  const { state, api } = await setup(page, { workload: true })
  const dialog = page.locator('.resource-monitor-dialog')
  state.metrics = 'partial'
  await dialog.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(dialog.locator('.monitor-metric').first()).toContainText('已采集 6/12 个 Pod · 仅含已采集部分')
  await expect(dialog.locator('.monitor-metric-value').first()).toHaveText('0m')
  state.metrics = 'forbidden'
  await dialog.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(dialog.locator('.monitor-metric-value').first()).toHaveText('—')
  state.scaledZero = true
  state.metrics = 'ready'
  await dialog.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(dialog.locator('.monitor-metric-value').nth(2)).toHaveText('期望为 0')
  await expect(dialog.locator('.monitor-metric').nth(2)).toContainText('不代表业务可用')
  await expect(dialog.locator('.monitor-metric').nth(2).getByRole('progressbar')).toHaveCount(0)
  api.assertSafeAndHandled()
})
