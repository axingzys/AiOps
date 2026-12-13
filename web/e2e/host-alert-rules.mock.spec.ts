import { expect, test, type Locator, type Page } from '@playwright/test'
import type { HostAlertRule, HostAlertRulePreviewResult, HostAlertRuleTemplate } from '../src/api/monitor-host'
import { mockUser } from './fixtures/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'

const apiRoot = '/api/v1/plugins/monitor'
const rulesPath = `${apiRoot}/host-alert-rules`

const defaultRule: HostAlertRule = {
  id: 31,
  name: '已有 CPU 告警',
  hostId: 11,
  hostIds: [11, 12],
  channelIds: [7],
  metric: 'cpu_usage',
  threshold: 85,
  recoverThreshold: 70,
  triggerCount: 4,
  triggerTotal: 5,
  recoverCount: 3,
  alertInterval: 900,
  repeatInterval: 900,
  datasource: 'prometheus',
  windowSeconds: 600,
  aggregation: 'max',
  noDataPolicy: 'ignore',
  dimensionKey: '',
  dimensionValue: '',
  severity: 'warning',
  enabled: true,
  watchConfig: null,
  maintenanceWindows: [],
  suppressForMinutes: 0,
  groupKey: '',
  notificationTemplate: '',
  description: '保留已有配置',
}

const templates: HostAlertRuleTemplate[] = [
  {
    key: 'cpu-db-warning', name: 'CPU 使用率持续偏高', metric: 'cpu_usage', datasource: 'db_snapshot',
    threshold: 85, recoverThreshold: 75, windowSeconds: 300, aggregation: 'avg',
    triggerCount: 4, triggerTotal: 5, recoverCount: 3, repeatInterval: 600, severity: 'warning',
  },
  {
    key: 'memory-db-warning', name: '内存使用率持续偏高', metric: 'memory_usage', datasource: 'db_snapshot',
    threshold: 90, recoverThreshold: 85, windowSeconds: 300, aggregation: 'avg',
    triggerCount: 4, triggerTotal: 5, recoverCount: 3, repeatInterval: 600, severity: 'warning',
  },
  {
    key: 'disk-db-warning', name: '磁盘汇总使用率持续偏高', metric: 'disk_usage', datasource: 'db_snapshot',
    threshold: 85, recoverThreshold: 80, windowSeconds: 300, aggregation: 'avg',
    triggerCount: 3, triggerTotal: 3, recoverCount: 3, repeatInterval: 600, severity: 'warning',
  },
  {
    key: 'agent-report-stale', name: 'Agent 上报超时', metric: 'agent_report_stale', datasource: 'db_snapshot',
    threshold: 180, recoverThreshold: 180, windowSeconds: 180, aggregation: 'last',
    triggerCount: 1, triggerTotal: 1, recoverCount: 2, repeatInterval: 600, severity: 'warning',
  },
  {
    key: 'cpu_prometheus', name: 'CPU 五分钟均值', metric: 'cpu_usage', datasource: 'prometheus',
    threshold: 80, recoverThreshold: 70, windowSeconds: 300, aggregation: 'avg',
    triggerCount: 4, triggerTotal: 5, recoverCount: 3, repeatInterval: 600, severity: 'warning',
    tags: ['CPU', 'Prometheus'],
  },
  {
    key: 'memory_available', name: '内存可用率不足', metric: 'memory_available_percent', datasource: 'prometheus',
    threshold: 15, recoverThreshold: 20, windowSeconds: 300, aggregation: 'avg',
    triggerCount: 1, triggerTotal: 1, recoverCount: 3, repeatInterval: 600, severity: 'warning',
    tags: ['内存', 'Prometheus'],
  },
]

const currentPreview: HostAlertRulePreviewResult = {
  total: 2,
  alerting: 1,
  items: [
    { hostId: 11, hostName: '生产 API', hostTarget: '10.20.1.11', available: true, alerting: true, recovering: false, currentValue: 91, threshold: 80, summary: 'CPU 当前值 91%' },
    { hostId: 12, hostName: '生产 Worker', hostTarget: '10.20.1.12', available: false, alerting: false, recovering: false, threshold: 80, summary: '无可用数据' },
  ],
}

type PreviewResponse = { data: HostAlertRulePreviewResult; gate?: Promise<void> }

async function setup(page: Page, initialRules: HostAlertRule[] = []) {
  await seedReadOnlySession(page)
  const fallback = new WorkbenchApiMock()
  await fallback.install(page)
  const state = {
    rules: structuredClone(initialRules),
    writes: [] as Array<{ method: string; path: string; body: HostAlertRule }>,
    previewRequests: [] as HostAlertRule[],
    previewResponses: [] as PreviewResponse[],
    completedPreviews: 0,
  }
  await page.route('**/api/v1/profile', route => route.fulfill({ json: { code: 0, data: { ...mockUser, roles: [{ id: 1, code: 'admin', name: '管理员' }] } } }))
  await page.route('**/api/v1/menus/user', route => route.fulfill({ json: { code: 0, data: [{ ID: 100, name: '监控中心', path: '/monitor', icon: 'Monitor', status: 1, visible: 1, children: [{ ID: 101, parentId: 100, name: '主机告警', path: '/monitor/host-alert-rules', status: 1, visible: 1 }] }] } }))
  await page.route('**/api/v1/plugins/monitor/**', async route => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    const method = request.method()
    const success = (data: unknown) => route.fulfill({ json: { code: 0, data } })
    if (method === 'GET') {
      if (path === rulesPath) return success(state.rules)
      if (path === `${rulesPath}/stats`) return success({ total: state.rules.length, enabled: state.rules.length, disabled: 0 })
      if (path === `${rulesPath}/templates`) return success(templates)
      if (path === `${apiRoot}/host-alert-incidents`) return success({ list: [], total: 0, page: 1, pageSize: 20 })
      if (path === `${apiRoot}/hosts/assignable`) return success([
        { id: 11, name: '生产 API', ip: '10.20.1.11', primaryPrivateIp: '10.20.1.11', osType: 'linux', managementMode: 'agent' },
        { id: 12, name: '生产 Worker', ip: '10.20.1.12', primaryPrivateIp: '10.20.1.12', osType: 'linux', managementMode: 'agent' },
      ])
      if (path === `${apiRoot}/alerts/channels`) return success([
        { id: 7, name: '生产飞书', channelType: 'feishu', enabled: true, config: '{}' },
        { id: 8, name: '停用邮件', channelType: 'email', enabled: false, config: '{}' },
      ])
    }
    if (method === 'POST' && path === `${rulesPath}/preview`) {
      state.previewRequests.push(request.postDataJSON())
      const response = state.previewResponses.shift() || { data: currentPreview }
      if (response.gate) await response.gate
      await success(response.data)
      state.completedPreviews++
      return
    }
    if ((method === 'POST' && path === rulesPath) || (method === 'PUT' && /^\/api\/v1\/plugins\/monitor\/host-alert-rules\/\d+$/.test(path))) {
      const body = request.postDataJSON() as HostAlertRule
      state.writes.push({ method, path, body })
      const id = method === 'POST' ? 40 : Number(path.split('/').pop())
      const saved = { ...body, id }
      state.rules = method === 'POST' ? [...state.rules, saved] : state.rules.map(rule => rule.id === id ? saved : rule)
      return success(saved)
    }
    return route.fallback()
  })
  await page.goto('/monitor/host-alert-rules')
  await expect(page.getByRole('heading', { name: '主机告警', exact: true })).toBeVisible()
  return { state, fallback }
}

async function openEditor(page: Page) {
  await page.getByRole('button', { name: '新增规则', exact: true }).click()
  await expect(page.getByTestId('host-alert-editor')).toBeVisible()
  return page.locator('.host-alert-editor-drawer')
}

async function fillNumber(editor: Locator, label: string, value: number) {
  const input = editor.getByRole('spinbutton', { name: label, exact: true })
  await input.fill(String(value))
  await input.press('Tab')
}

async function selectMetric(page: Page, editor: Locator, label: string) {
  await editor.getByRole('combobox', { name: '告警指标', exact: true }).fill(label)
  await page.getByRole('option', { name: label, exact: true }).click()
}

test('飞书卡片跳转定位主机恢复事件，并可返回全部主机', async ({ page }) => {
  const { fallback } = await setup(page)
  const queries: URLSearchParams[] = []
  page.on('request', request => {
    const url = new URL(request.url())
    if (url.pathname === `${apiRoot}/host-alert-incidents`) queries.push(url.searchParams)
  })
  await page.goto('/monitor/host-alert-rules?hostId=11&status=resolved')
  await expect(page.getByRole('radio', { name: '历史恢复', exact: true })).toBeChecked()
  await expect(page.locator('.incident-subtitle')).toContainText('生产 API')
  await expect.poll(() => queries.at(-1)?.get('hostId')).toBe('11')
  expect(queries.at(-1)?.get('status')).toBe('resolved')
  await page.getByRole('button', { name: '查看全部主机', exact: true }).click()
  await expect.poll(() => queries.at(-1)?.get('hostId')).toBeNull()
  expect(queries.at(-1)?.get('status')).toBe('resolved')
  await expect(page.getByRole('button', { name: '查看全部主机', exact: true })).toHaveCount(0)
  fallback.assertSafeAndHandled()
})

test('新增规则使用 POST，明确保留全部主机和全部通道语义', async ({ page }) => {
  const { state, fallback } = await setup(page)
  const editor = await openEditor(page)
  await editor.getByRole('textbox', { name: /规则名称/ }).fill('生产 CPU 保护')
  await expect(editor.getByTestId('rule-summary')).toContainText('CPU')
  await editor.getByRole('button', { name: '保存规则', exact: true }).click()
  await expect(editor).not.toBeVisible()
  expect(state.writes).toHaveLength(1)
  expect(state.writes[0]).toMatchObject({ method: 'POST', path: rulesPath, body: {
    name: '生产 CPU 保护', hostId: null, hostIds: [], channelIds: [], metric: 'cpu_usage',
    threshold: 80, recoverThreshold: 70, triggerCount: 4, triggerTotal: 5, recoverCount: 3,
    repeatInterval: 600, alertInterval: 600, enabled: true,
  } })
  fallback.assertSafeAndHandled()
})

test('编辑规则使用 PUT，保留已有主机、通道、统计窗口和兼容字段', async ({ page }) => {
  const { state, fallback } = await setup(page, [defaultRule])
  await page.getByRole('button', { name: `编辑规则 ${defaultRule.name}`, exact: true }).click()
  const editor = page.locator('.host-alert-editor-drawer')
  await expect(editor.getByRole('textbox', { name: /规则名称/ })).toHaveValue(defaultRule.name)
  await fillNumber(editor, '告警阈值', 88)
  await editor.getByRole('button', { name: '保存规则', exact: true }).click()
  await expect(editor).not.toBeVisible()
  expect(state.writes).toHaveLength(1)
  expect(state.writes[0]).toMatchObject({ method: 'PUT', path: `${rulesPath}/31`, body: {
    name: defaultRule.name, hostId: 11, hostIds: [11, 12], channelIds: [7],
    threshold: 88, datasource: 'prometheus', windowSeconds: 600, aggregation: 'max',
    alertInterval: 900, repeatInterval: 900, description: '保留已有配置',
  } })
  fallback.assertSafeAndHandled()
})

test('指定主机必须选择，命中次数不能大于检查次数且不被静默改写', async ({ page }) => {
  const { state, fallback } = await setup(page)
  const editor = await openEditor(page)
  await editor.getByRole('textbox', { name: /规则名称/ }).fill('严格校验规则')
  await editor.getByRole('radio', { name: '指定主机', exact: true }).press('Space')
  await expect(editor.getByRole('radio', { name: '指定主机', exact: true })).toBeChecked()
  await editor.getByRole('button', { name: '保存规则', exact: true }).click()
  await expect(editor).toBeVisible()
  await expect(editor).toContainText('请至少选择一台主机')
  expect(state.writes).toHaveLength(0)
  await editor.getByRole('radio', { name: '全部 Agent 主机', exact: true }).press('Space')
  await fillNumber(editor, '检查次数', 3)
  await fillNumber(editor, '命中次数', 4)
  await editor.getByRole('button', { name: '保存规则', exact: true }).click()
  await expect(editor).toBeVisible()
  await expect(editor).toContainText('命中次数不能大于检查次数')
  await expect(editor.getByRole('spinbutton', { name: '检查次数', exact: true })).toHaveValue('3')
  await expect(editor.getByRole('spinbutton', { name: '命中次数', exact: true })).toHaveValue('4')
  expect(state.writes).toHaveLength(0)
  fallback.assertSafeAndHandled()
})

test('CPU 数据源和模板切换保留手工名称，抽屉在桌面和窄屏没有横向溢出', async ({ page }, testInfo) => {
  const { state, fallback } = await setup(page)
  const editor = await openEditor(page)
  await editor.getByRole('textbox', { name: /规则名称/ }).fill('生产业务 CPU 监控')
  await expect(editor.getByRole('spinbutton', { name: '统计窗口', exact: true })).toHaveCount(0)
  await editor.getByRole('combobox', { name: '数据源', exact: true }).press('Enter')
  await page.getByRole('option', { name: 'Prometheus', exact: true }).click()
  await expect(editor.getByRole('spinbutton', { name: '统计窗口', exact: true })).toBeVisible()
  await expect(editor.getByRole('combobox', { name: '聚合方式', exact: true })).toBeVisible()
  await editor.getByRole('combobox', { name: '规则模板', exact: true }).press('Enter')
  await page.getByRole('option', { name: 'CPU 五分钟均值', exact: true }).click()
  await expect(editor.getByRole('textbox', { name: /规则名称/ })).toHaveValue('生产业务 CPU 监控')
  await expect(editor.getByTestId('rule-summary')).toContainText('Prometheus')
  await expect(editor.getByRole('radiogroup', { name: '无数据策略', exact: true })).toHaveCount(0)
  await editor.locator('.el-drawer__body').evaluate(element => { element.scrollTop = 0 })
  await page.screenshot({ path: testInfo.outputPath('host-alert-editor.png'), animations: 'disabled' })
  const dimensions = await editor.evaluate(element => {
    const drawer = element.getBoundingClientRect()
    const containers = [element, ...element.querySelectorAll('.el-drawer__body, .editor-layout, .editor-section, .editor-sidebar')]
    return {
      left: drawer.left,
      right: drawer.right,
      viewportWidth: window.innerWidth,
      overflowing: containers.filter(container => container.scrollWidth > container.clientWidth + 1).map(container => container.className),
    }
  })
  expect(dimensions.left).toBeGreaterThanOrEqual(-1)
  expect(dimensions.right).toBeLessThanOrEqual(dimensions.viewportWidth + 1)
  expect(dimensions.overflowing).toEqual([])
  await editor.getByRole('spinbutton', { name: '告警阈值', exact: true }).scrollIntoViewIfNeeded()
  await page.screenshot({ path: testInfo.outputPath('host-alert-conditions.png'), animations: 'disabled' })
  expect(state.writes).toHaveLength(0)
  fallback.assertSafeAndHandled()
})

test('当前条件检查区分空结果、无数据，条件改变使旧结果失效', async ({ page }) => {
  const { state, fallback } = await setup(page)
  const editor = await openEditor(page)
  await editor.getByRole('textbox', { name: /规则名称/ }).fill('预览规则')
  state.previewResponses.push({ data: { items: [], total: 0, alerting: 0 } })
  await editor.getByRole('button', { name: '测试当前条件', exact: true }).click()
  const preview = editor.getByTestId('rule-preview')
  await expect(preview).toBeVisible()
  await expect(preview).toContainText(/没有|暂无|0 台/)
  await editor.getByRole('button', { name: '测试当前条件', exact: true }).click()
  await expect(preview).toContainText('无可用数据')
  await expect(preview).toContainText('生产 API')
  await fillNumber(editor, '告警阈值', 95)
  await expect(preview).not.toContainText('生产 API')
  expect(state.writes).toHaveLength(0)
  fallback.assertSafeAndHandled()
})

test('条件变化后在途旧预览不能覆盖新结果', async ({ page }) => {
  const { state, fallback } = await setup(page)
  const editor = await openEditor(page)
  await editor.getByRole('textbox', { name: /规则名称/ }).fill('预览竞态')
  let release!: () => void
  const gate = new Promise<void>(resolve => { release = resolve })
  state.previewResponses.push({ data: currentPreview, gate })
  await editor.getByRole('button', { name: '测试当前条件', exact: true }).click()
  await expect.poll(() => state.previewRequests.length).toBe(1)
  await fillNumber(editor, '告警阈值', 95)
  release()
  await expect.poll(() => state.completedPreviews).toBe(1)
  const preview = editor.getByTestId('rule-preview')
  await expect(preview).not.toContainText('生产 API')
  await editor.getByRole('button', { name: '测试当前条件', exact: true }).click()
  await expect(preview).toContainText('生产 API')
  expect(state.previewRequests[1]?.threshold).toBe(95)
  expect(state.writes).toHaveLength(0)
  fallback.assertSafeAndHandled()
})

test('HTTP、端口与 JVM GC 显示对应检查字段并保存一致的 watch 维度', async ({ page }) => {
  const { state, fallback } = await setup(page)
  const cases = [
    { label: 'HTTP 健康检查', metric: 'http_health', datasource: 'agent_snapshot', sourceText: 'Agent 快照', type: 'http', watchId: 'production_http', port: 8081, path: '/ready' },
    { label: '关键端口监听', metric: 'port_listen', datasource: 'agent_snapshot', sourceText: 'Agent 快照', type: 'port', watchId: 'tcp_8443', port: 8443 },
    { label: 'JVM GC 时间速率', metric: 'jvm_gc_time_rate', datasource: 'prometheus', sourceText: 'Prometheus', type: 'jvm_http', watchId: 'production_jvm', port: 9405, path: '/metrics' },
  ] as const
  for (const [index, scenario] of cases.entries()) {
    const editor = await openEditor(page)
    await selectMetric(page, editor, scenario.label)
    await expect(editor.getByTestId('rule-summary')).toContainText(scenario.sourceText)
    await expect(editor.getByRole('textbox', { name: /进程名匹配/ })).toHaveCount(0)
    if (scenario.type === 'port') {
      await expect(editor.getByRole('textbox', { name: /请求地址/ })).toHaveCount(0)
      await fillNumber(editor, 'TCP 端口', scenario.port)
      await expect(editor.getByRole('textbox', { name: /检查标识/ })).toHaveValue(scenario.watchId)
      await expect(editor.getByRole('textbox', { name: /监听地址/ })).toBeVisible()
    } else {
      await expect(editor.getByRole('spinbutton', { name: 'TCP 端口', exact: true })).toHaveCount(0)
      await editor.getByRole('textbox', { name: /请求地址/ }).fill('127.0.0.1')
      await editor.getByRole('textbox', { name: /请求路径/ }).fill(scenario.path)
      await fillNumber(editor, '请求端口', scenario.port)
      await editor.getByRole('textbox', { name: /检查标识/ }).fill(scenario.watchId)
    }
    await expect(editor.getByRole('spinbutton', { name: '统计窗口', exact: true })).toHaveCount(scenario.type === 'jvm_http' ? 1 : 0)
    await expect(editor.getByRole('radiogroup', { name: '无数据策略', exact: true })).toHaveCount(0)
    await editor.getByRole('button', { name: '保存规则', exact: true }).click()
    await expect(editor).not.toBeVisible()
    expect(state.writes).toHaveLength(index + 1)
    expect(state.writes[index]).toMatchObject({ method: 'POST', path: rulesPath, body: {
      metric: scenario.metric, datasource: scenario.datasource, dimensionKey: 'watch_id', dimensionValue: scenario.watchId,
      watchConfig: { type: scenario.type, watchId: scenario.watchId, port: scenario.port },
      noDataPolicy: 'ignore',
    } })
  }
  fallback.assertSafeAndHandled()
})

test('无数据策略与窗口聚合按指标能力显示，固定计算方式不能误选', async ({ page }) => {
  const { state, fallback } = await setup(page)
  const editor = await openEditor(page)
  for (const label of ['Prometheus 抓取可用率', 'Agent metrics 时间戳过期']) {
    await selectMetric(page, editor, label)
    await expect(editor.getByRole('radiogroup', { name: '无数据策略', exact: true })).toBeVisible()
    await expect(editor.getByRole('spinbutton', { name: '统计窗口', exact: true })).toBeVisible()
    await expect(editor.getByRole('combobox', { name: '聚合方式', exact: true })).toHaveCount(0)
    await expect(editor.getByRole('radio', { name: '触发告警', exact: true })).toBeChecked()
  }
  await selectMetric(page, editor, 'inode 使用率')
  await expect(editor.getByRole('radiogroup', { name: '无数据策略', exact: true })).toHaveCount(0)
  await expect(editor.getByRole('spinbutton', { name: '统计窗口', exact: true })).toHaveCount(0)
  await expect(editor.getByRole('combobox', { name: '聚合方式', exact: true })).toHaveCount(0)
  await expect(editor.getByRole('region', { name: '触发与恢复', exact: true })).toContainText('当前使用率')
  await selectMetric(page, editor, '磁盘温度')
  await expect(editor.getByRole('radiogroup', { name: '无数据策略', exact: true })).toHaveCount(0)
  await expect(editor.getByRole('spinbutton', { name: '统计窗口', exact: true })).toBeVisible()
  await expect(editor.getByRole('combobox', { name: '聚合方式', exact: true })).toHaveCount(0)
  await expect(editor.getByRole('region', { name: '触发与恢复', exact: true })).toContainText('最大值')
  expect(state.writes).toHaveLength(0)
  fallback.assertSafeAndHandled()
})
