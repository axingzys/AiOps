import { expect, test, type Page } from '@playwright/test'
import { mockUser } from './fixtures/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'
import { defaultInspectionThresholds } from '../src/views/asset/host-inspection/inspectionWorkflowPresentation'

const timestamp = '2026-10-13 09:00:00'
const baseReport = { id: 31, reportNo: 'HIR-0031', hostId: 7, hostName: '生产数据库', hostIp: '10.0.0.7', status: 'success', riskLevel: 'high', healthScore: 78, dataSourceStatus: 'ok', collectMode: 'quick', metricWindow: '24h', criticalCount: 0, highCount: 1, warningCount: 0, infoCount: 0, findingTotal: 1, generatedAt: timestamp, createdAt: timestamp, ruleVersion: 'host-inspection-v2', templateName: '数据库容量', templateVersion: 2 }
const baseIssue = { id: 71, hostId: 7, hostName: '生产数据库', hostIp: '10.0.0.7', checkKey: 'disk_usage', resourceKey: '/data', category: 'disk', title: '数据盘空间不足', severity: 'high', status: 'open', firstReportId: 30, lastReportId: 31, lastEvaluatedReportId: 31, firstSeenAt: timestamp, lastSeenAt: timestamp, resolvedAt: '', assigneeId: 0, assigneeName: '', ignoreReason: '', version: 1 }
const baseBatch = { id: 1, batchNo: 'HIB-0001', batchName: '生产主机每日巡检', status: 'partial_failed', totalHosts: 2, successCount: 1, failedCount: 1, runningCount: 0, skippedCount: 0, collectMode: 'quick', metricWindow: '24h', createdAt: timestamp, items: [
  { id: 1, reportId: 31, hostId: 7, hostName: '生产数据库', hostIp: '10.0.0.7', status: 'success', riskLevel: 'high', healthScore: 78, dataSourceStatus: 'ok', confidenceLevel: 'high', durationMs: 2300 },
  { id: 2, reportId: 33, hostId: 9, hostName: '连接失败主机', hostIp: '10.0.0.9', status: 'failed', riskLevel: 'low', healthScore: 0, errorMessage: '连接超时', durationMs: 3000 }
] }

async function installWorkflow(page: Page) {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  const writes: { method: string; path: string; data: any }[] = []
  const unexpected: string[] = []
  const templates = [{ id: 1, name: '默认综合巡检', description: '默认主机巡检范围', builtin: true, builtinKey: 'default', version: 1, categories: ['resource', 'disk'], thresholds: defaultInspectionThresholds(), createdBy: 0, updatedAt: timestamp }]
  const issue = { ...baseIssue }
  const events = [{ id: 1, action: 'detected', fromStatus: '', toStatus: 'open', actorName: '系统', note: '', reportId: 31, createdAt: timestamp }]
  const deliveries = [
    { id: 81, batchId: 1, scheduleId: 4, channelId: 2, channelName: '生产邮件', channelType: 'email', purpose: 'email_report', status: 'success', attempts: 1, nextAttemptAt: '', lastAttemptAt: timestamp, sentAt: timestamp, errorMessage: '', createdAt: timestamp, retryable: false },
    { id: 82, batchId: 1, scheduleId: 4, channelId: 3, channelName: '值班机器人', channelType: 'webhook', purpose: 'notification', status: 'failed', attempts: 5, nextAttemptAt: '', lastAttemptAt: timestamp, sentAt: '', errorMessage: '通道发送失败，请检查通道连接和接收配置', createdAt: timestamp, retryable: true }
  ]
  await page.route('**/api/v1/**', async route => {
    const request = route.request(), method = request.method(), url = new URL(request.url()), path = url.pathname
    const success = (data: unknown) => route.fulfill({ json: { code: 0, data } })
    if (method !== 'GET') {
      const data = request.postDataJSON()
      writes.push({ method, path, data })
      if (method === 'POST' && path === '/api/v1/host-inspection-templates') { templates.push({ ...templates[0], ...data, id: 22, builtin: false, builtinKey: '', version: 1 }); return success(templates[1]) }
      if (method === 'PUT' && path === '/api/v1/host-inspection-templates/22') { templates[1] = { ...templates[1], ...data, version: templates[1]!.version + 1 }; return success(templates[1]) }
      if (method === 'POST' && path === '/api/v1/hosts/7/inspection') return success({ reportId: 31, status: 'pending' })
      if (method === 'POST' && path === '/api/v1/host-inspection-issues/71/actions') {
        const previous = issue.status
        if (data.action === 'claim') { issue.status = 'acknowledged'; issue.assigneeId = 42; issue.assigneeName = '运维值班' }
        if (data.action === 'ignore') { issue.status = 'ignored'; issue.ignoreReason = data.note }
        if (data.action === 'reopen') issue.status = 'open'
        issue.version++
        events.unshift({ id: events.length + 1, action: data.action, fromStatus: previous, toStatus: issue.status, actorName: '运维值班', note: data.note, reportId: 0, createdAt: timestamp })
        return success({ ...issue })
      }
      if (method === 'POST' && path === '/api/v1/host-inspection-issues/71/recheck') return success({ reportId: 34 })
      if (method === 'POST' && path === '/api/v1/host-inspection-batches/1/retry-failed') return success({ batchId: 2, acceptedHostCount: 1, skippedHostCount: 0 })
      if (method === 'POST' && path === '/api/v1/host-inspection/deliveries/82/retry') { deliveries[1]!.status = 'pending'; deliveries[1]!.retryable = false; deliveries[1]!.nextAttemptAt = timestamp; return success({ message: '已加入重试队列' }) }
      unexpected.push(`${method} ${path}`)
      return route.fulfill({ status: 403, json: { code: 403, message: 'Unexpected write blocked by isolated mock' } })
    }
    if (path === '/api/v1/profile') return success({ ...mockUser, roles: [{ code: 'admin' }] })
    if (path === '/api/v1/menus/user') return success([{ ID: 100, name: '资产管理', path: '/asset', icon: 'Monitor', status: 1, visible: 1, children: [{ ID: 101, parentId: 100, name: '主机巡检', path: '/asset/host-inspections', status: 1, visible: 1 }] }])
    if (path === '/api/v1/host-inspection-monitor-rules') return success({ list: [{ id: 28, name: 'nginx 数量', metric: 'process_missing', target: '进程 ^nginx$', threshold: '告警 < 1 个', enabled: true, hostIds: [7], datasource: 'db_snapshot', severity: 'critical' }] })
    if (path === '/api/v1/host-inspection-templates') return success({ list: templates })
    if (path === '/api/v1/host-inspection-issues') { const status = url.searchParams.get('status'); const list = status && status !== issue.status ? [] : [issue]; return success({ list, total: list.length }) }
    if (path === '/api/v1/host-inspection-issues/71') return success({ issue, events, occurrences: [{ reportId: 31, status: 'failed', change: 'persistent', trustworthy: true, reason: '磁盘仍超过阈值', observedAt: timestamp }] })
    if (path === '/api/v1/host-inspection/deliveries') { const list = url.searchParams.get('batchId') === '1' ? deliveries : []; return success({ list, total: list.length }) }
    if (path === '/api/v1/host-inspection-batches/1') return success(baseBatch)
    if (path === '/api/v1/host-inspection-batches/2') return success({ ...baseBatch, id: 2, batchNo: 'HIB-0002', status: 'pending', totalHosts: 1, successCount: 0, failedCount: 0, runningCount: 0, items: [{ ...baseBatch.items[1], status: 'pending' }] })
    if (/^\/api\/v1\/host-inspection-reports\/\d+$/.test(path)) {
      const id = Number(path.split('/').pop())
      return success({ report: { ...baseReport, id, reportNo: `HIR-${id}`, status: id === 34 ? 'pending' : 'success', generatedAt: id === 34 ? '' : timestamp }, dataFreshness: { confidenceLevel: 'high', confidenceScore: 100 }, findings: [], dataSources: [], coverage: { total: 3, applicable: 3, evaluated: 2, passed: 1, failed: 1, skipped: 1, notApplicable: 0, percent: 66.67 }, checks: [
        { checkKey: 'disk_usage', resourceKey: '/data', category: 'disk', title: '数据盘容量', status: 'failed', severity: 'high', currentValue: '92%', threshold: '90%', source: 'Agent 库存', collectedAt: timestamp, trustworthy: true, reason: '磁盘超过阈值' },
        { checkKey: 'cpu_usage', resourceKey: 'host', category: 'resource', title: 'CPU 使用率', status: 'passed', severity: 'info', currentValue: '20%', threshold: '90%', source: 'Agent', collectedAt: timestamp, trustworthy: true, reason: '使用率正常' },
        { checkKey: 'disk_io', resourceKey: '/data', category: 'metric', title: '磁盘 I/O 延迟', status: 'skipped', severity: 'info', currentValue: '', threshold: '', source: 'Prometheus', collectedAt: '', trustworthy: false, reason: '历史指标缺失' }
      ] })
    }
    if (path === '/api/v1/host-inspection-reports/31/comparison') return success({ reportId: 31, baselineReportId: 30, comparable: true, reason: '', newCount: 0, persistentCount: 1, resolvedCount: 0, unknownCount: 1, items: [
      { checkKey: 'disk_usage', resourceKey: '/data', title: '数据盘空间不足', severity: 'high', change: 'persistent', issueId: 71, currentStatus: 'failed', previousStatus: 'failed', reason: '同一磁盘持续超过阈值' },
      { checkKey: 'disk_io', resourceKey: '/data', title: '磁盘 I/O 延迟', severity: 'warning', change: 'unknown', issueId: 0, currentStatus: 'skipped', previousStatus: 'failed', reason: '历史指标缺失，无法确认恢复' }
    ] })
    if (path === '/api/v1/host-inspection-tasks' || path === '/api/v1/host-inspection-schedules' || path === '/api/v1/host-inspection-reports') return success({ list: [], total: 0 })
    if (path === '/api/v1/hosts') return success({ list: [{ id: 7, name: '生产数据库', ip: '10.0.0.7', status: 1, os: 'Linux' }], total: 1 })
    if (path.startsWith('/api/v1/asset-permissions/')) return success({ permissions: 1 })
    return route.fallback()
  })
  return { api, writes, unexpected, assertHandled: () => { expect(unexpected).toEqual([]); api.assertSafeAndHandled() } }
}

async function expectNoPageOverflow(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1)).toBe(true)
}

async function captureWorkflow(page: Page, path: string) {
  await expect(page.locator('.el-message')).toHaveCount(0, { timeout: 6000 })
  await page.locator('.el-scrollbar__wrap').evaluateAll(elements => elements.forEach(element => { element.scrollLeft = 0 }))
  await page.screenshot({ path, fullPage: true, animations: 'disabled' })
}

test('模板可复制、编辑阈值，并用于发起巡检', async ({ page }, testInfo) => {
  const mock = await installWorkflow(page)
  await page.goto('/asset/host-inspections?tab=templates')
  await page.getByRole('button', { name: '复制为新模板' }).click()
  const create = page.getByRole('dialog', { name: '新建巡检模板' })
  await create.getByPlaceholder('例如：生产数据库容量巡检').fill('生产数据库容量')
  await create.locator('.el-select').click()
  await page.getByRole('option', { name: /nginx 数量/ }).click()
  await create.getByText('模板名称', { exact: true }).click()
  await create.getByRole('button', { name: '阈值与数据有效期' }).click()
  await create.getByRole('spinbutton', { name: 'CPU 关注 (%)', exact: true }).fill('80')
  await create.getByRole('spinbutton', { name: 'CPU 高风险 (%)', exact: true }).fill('95')
  await create.getByRole('button', { name: '保存模板' }).click()
  const card = page.locator('.template-card').filter({ has: page.getByRole('heading', { name: '生产数据库容量', exact: true }) })
  await expect(card).toBeVisible()
  await expect(create).toBeHidden()
  await card.getByRole('button', { name: '编辑', exact: true }).click()
  const edit = page.getByRole('dialog', { name: '编辑巡检模板' })
  await edit.getByRole('button', { name: '阈值与数据有效期' }).click()
  await edit.getByRole('spinbutton', { name: '磁盘使用高风险 (%)', exact: true }).fill('93')
  await edit.getByRole('button', { name: '保存模板' }).click()
  await expect(card.getByText('自定义 · v2')).toBeVisible()
  await expectNoPageOverflow(page)
  await captureWorkflow(page, testInfo.outputPath('inspection-templates.png'))
  await page.getByRole('button', { name: '发起巡检', exact: true }).click()
  const picker = page.getByRole('dialog', { name: '选择巡检主机' })
  await picker.locator('.el-table__body .el-checkbox').last().click()
  await picker.getByRole('button', { name: '下一步' }).click()
  const run = page.getByRole('dialog', { name: '主机巡检', exact: true })
  await run.locator('.template-select .el-select').click()
  await page.getByRole('option', { name: '生产数据库容量 · v2' }).click()
  await run.getByRole('button', { name: '开始巡检' }).click()
  await expect(page).toHaveURL(/tasks\/report\/31$/)
  expect(mock.writes).toHaveLength(3)
  expect(mock.writes[0]!.data).toMatchObject({ name: '生产数据库容量', monitorRuleIds: [28], thresholds: { cpuWarning: 80, cpuHigh: 95 } })
  expect(mock.writes[1]!.data).toMatchObject({ version: 1, thresholds: { diskHigh: 93 } })
  expect(mock.writes[2]!.data).toMatchObject({ templateId: 22 })
  mock.assertHandled()
})

test('问题可认领、记录原因、忽略，并从复检进入新报告', async ({ page }, testInfo) => {
  const mock = await installWorkflow(page)
  await page.goto('/asset/host-inspections?tab=issues')
  const open = page.getByRole('button', { name: /^(处理|查看与处理)$/ }).filter({ visible: true })
  await open.click()
  const drawer = page.getByRole('dialog', { name: '巡检问题', exact: true })
  await expect(drawer.getByRole('heading', { name: '数据盘空间不足' })).toBeVisible()
  await expect(drawer.getByRole('button', { name: '忽略并记录原因' })).toBeDisabled()
  await drawer.getByRole('button', { name: '认领处理', exact: true }).click()
  await expect(drawer.locator('dd').filter({ hasText: '运维值班' })).toBeVisible()
  await drawer.getByRole('textbox', { name: '处理记录或原因' }).fill('已清理过期备份，等待容量刷新')
  await drawer.getByRole('button', { name: '添加记录' }).click()
  await expect(drawer.getByText('已清理过期备份，等待容量刷新', { exact: true })).toBeVisible()
  await drawer.getByRole('textbox', { name: '处理记录或原因' }).fill('维护窗口内短期保留，明日扩容')
  await drawer.getByRole('button', { name: '忽略并记录原因' }).click()
  await expect(drawer.getByRole('button', { name: '重新打开' })).toBeVisible()
  await expectNoPageOverflow(page)
  await captureWorkflow(page, testInfo.outputPath('inspection-issue.png'))
  await drawer.getByRole('button', { name: '发起复检', exact: true }).click()
  await expect(page).toHaveURL(/tasks\/report\/34$/)
  expect(mock.writes.map(item => item.data.action).filter(Boolean)).toEqual(['claim', 'comment', 'ignore'])
  expect(mock.writes.slice(0, 3).map(item => item.data.version)).toEqual([1, 2, 3])
  expect(mock.writes[3]!.data.idempotencyKey).toBeTruthy()
  mock.assertHandled()
})

test('报告展示覆盖率、数据不足与持续问题的历史跟踪', async ({ page }, testInfo) => {
  const mock = await installWorkflow(page)
  await page.goto('/asset/host-inspections/tasks/report/31')
  await page.getByRole('tab', { name: '全部检查项', exact: true }).click()
  await expect(page.getByText('67%', { exact: true })).toBeVisible()
  await page.getByRole('radiogroup', { name: '检查结果筛选' }).getByText('数据不足', { exact: true }).click()
  const panel = page.getByRole('tabpanel', { name: '全部检查项', exact: true })
  await expect(panel.getByText('磁盘 I/O 延迟', { exact: true })).toBeVisible()
  await expect(panel.getByText('数据盘容量', { exact: true })).toHaveCount(0)
  await captureWorkflow(page, testInfo.outputPath('inspection-checks.png'))
  await page.getByRole('tab', { name: '历史变化与处理', exact: true }).click()
  await expect(page.getByText('同一磁盘持续超过阈值', { exact: true })).toBeVisible()
  await expect(page.getByText('历史指标缺失，无法确认恢复', { exact: true })).toBeVisible()
  await expectNoPageOverflow(page)
  await captureWorkflow(page, testInfo.outputPath('inspection-comparison.png'))
  await page.getByRole('button', { name: '跟踪问题', exact: true }).click()
  const drawer = page.getByRole('dialog', { name: '巡检问题', exact: true })
  await expect(drawer.getByRole('heading', { name: '数据盘空间不足' })).toBeVisible()
  await drawer.getByRole('tab', { name: '巡检验证', exact: true }).click()
  await expect(drawer.getByText('磁盘仍超过阈值', { exact: true })).toBeVisible()
  expect(mock.writes).toHaveLength(0)
  mock.assertHandled()
})

test('失败通知可重试，成功通道不可重发；失败主机进入独立重试批次', async ({ page }, testInfo) => {
  const mock = await installWorkflow(page)
  await page.goto('/asset/host-inspections/tasks/batch/1')
  const deliverySection = page.locator('.deliveries')
  const successRow = deliverySection.getByRole('row').filter({ hasText: '生产邮件' })
  await expect(successRow.getByText('已发送', { exact: true })).toBeVisible()
  await expect(successRow.getByRole('button', { name: '重试通知' })).toHaveCount(0)
  const retry = deliverySection.getByRole('button', { name: '重试通知', exact: true })
  await expect(retry).toHaveCount(1)
  await retry.click()
  await expect(retry).toHaveCount(0)
  await expect(deliverySection.getByText('等待发送', { exact: true })).toBeVisible()
  await expectNoPageOverflow(page)
  await captureWorkflow(page, testInfo.outputPath('inspection-deliveries.png'))
  await page.getByRole('button', { name: '仅重试失败主机', exact: true }).click()
  await expect(page).toHaveURL(/tasks\/batch\/2$/)
  expect(mock.writes.map(item => item.path)).toEqual(['/api/v1/host-inspection/deliveries/82/retry', '/api/v1/host-inspection-batches/1/retry-failed'])
  expect(mock.writes[1]!.data.idempotencyKey).toBeTruthy()
  mock.assertHandled()
})

test('巡检计划保留模板与检查范围，折叠的通知校验错误自动展开', async ({ page }, testInfo) => {
  const mock = await installWorkflow(page)
  const scheduleWrites: { method: string; path: string; data: any }[] = []
  const schedules = [{ id: 44, name: '已有容量计划', enabled: true, targetType: 'selected_hosts', hostIds: [7], hostCount: 1, collectMode: 'quick', metricWindow: '24h', concurrency: 3, scheduleType: 'daily', scheduleTime: '02:00', weekdays: [], cronExpr: '0 2 * * *', timezone: 'Asia/Shanghai', nextRunAt: timestamp, lastRunAt: '', lastStatus: '', notifyEnabled: false, notifyChannelIds: [], notifyStatuses: [], notifyEmailAttachmentEnabled: false, notifyEmailAttachmentFormat: 'docx', notifyEmailReportEnabled: false, notifyEmailReportStatuses: [], notifyEmailReportScope: 'batch_summary', notifyEmailReceiverEmails: [], templateId: 1, categories: ['disk'], createdByName: '运维值班' }]
  await page.route('**/api/v1/**', async route => {
    const method = route.request().method(), path = new URL(route.request().url()).pathname
    const success = (data: unknown) => route.fulfill({ json: { code: 0, data } })
    if (method === 'GET' && path === '/api/v1/host-inspection-schedules') return success({ list: schedules, total: schedules.length })
    if (method === 'GET' && path === '/api/v1/host-inspection-templates') return success({ list: [
      { id: 1, name: '默认综合巡检', version: 1, builtin: true, description: '综合检查', categories: ['resource', 'disk'], thresholds: defaultInspectionThresholds() },
      { id: 22, name: '生产数据库容量', version: 2, builtin: false, description: '数据库容量检查', categories: ['resource', 'disk'], thresholds: defaultInspectionThresholds() }
    ] })
    if (method === 'GET' && path === '/api/v1/plugins/monitor/alerts/channels') return success([{ id: 2, name: '生产邮件', channelType: 'email', enabled: true }])
    if (method === 'GET' && path === '/api/v1/plugins/monitor/alerts/receivers') return success([{ id: 9, name: '值班人', email: 'oncall@example.com', enableEmail: true }])
    if (method === 'POST' && path === '/api/v1/host-inspection-schedules') {
      const data = route.request().postDataJSON()
      scheduleWrites.push({ method, path, data })
      schedules.push({ ...schedules[0]!, ...data, id: 45 })
      return success(schedules[1])
    }
    if (method === 'PUT' && path === '/api/v1/host-inspection-schedules/44') {
      const data = route.request().postDataJSON()
      scheduleWrites.push({ method, path, data })
      schedules[0] = { ...schedules[0]!, ...data }
      return success(schedules[0])
    }
    return route.fallback()
  })
  await page.goto('/asset/host-inspections?tab=schedules')
  await page.getByRole('button', { name: '新建定时巡检', exact: true }).click()
  const create = page.getByRole('dialog', { name: '新建定时巡检', exact: true })
  await create.getByPlaceholder('请输入任务名称').fill('数据库每日检查')
  await create.getByRole('button', { name: '全选主机', exact: true }).click()
  await create.locator('.template-select .el-select').click()
  await page.getByRole('option', { name: '生产数据库容量 · v2', exact: true }).click()
  const notifications = create.getByRole('button', { name: /^通知与报告/ })
  await expect(notifications).toHaveAttribute('aria-expanded', 'false')
  await notifications.click()
  const autoEmail = create.locator('.el-form-item').filter({ has: page.locator('.el-form-item__label').filter({ hasText: /^自动邮件报告$/ }) })
  await autoEmail.locator('.el-switch').click()
  await notifications.click()
  await expect(notifications).toHaveAttribute('aria-expanded', 'false')
  await create.getByRole('button', { name: '保存', exact: true }).click()
  await expect(notifications).toHaveAttribute('aria-expanded', 'true')
  await expect(create.getByText('请选择邮件通道', { exact: true })).toBeVisible()
  await expect(create.getByText('请选择或填写邮件收件人', { exact: true }).first()).toBeVisible()
  expect(scheduleWrites).toHaveLength(0)
  const channel = create.locator('.el-form-item').filter({ has: page.locator('.el-form-item__label').filter({ hasText: /^通知通道$/ }) })
  await channel.locator('.el-select').click()
  await page.getByRole('option', { name: /生产邮件/ }).click()
  await create.getByPlaceholder('ops@example.com, dba@example.com').fill('oncall@example.com')
  await create.getByRole('button', { name: '保存', exact: true }).click()
  await expect(create).toBeHidden()
  expect(scheduleWrites[0]!.data).toMatchObject({ templateId: 22, hostIds: [7], notifyEmailReportEnabled: true, notifyChannelIds: [2], notifyEmailReceiverEmails: ['oncall@example.com'] })
  await page.getByRole('row').filter({ hasText: '已有容量计划' }).locator('.action-edit').click()
  const edit = page.getByRole('dialog', { name: '编辑定时巡检', exact: true })
  await edit.getByPlaceholder('请输入任务名称').fill('已有容量计划调整')
  await edit.getByRole('button', { name: '保存', exact: true }).click()
  await expect(edit).toBeHidden()
  expect(scheduleWrites).toHaveLength(2)
  expect(scheduleWrites[1]!.data).toMatchObject({ name: '已有容量计划调整', templateId: 1, categories: ['disk'] })
  await captureWorkflow(page, testInfo.outputPath('inspection-schedules.png'))
  expect(mock.writes).toHaveLength(0)
  mock.assertHandled()
})


test('主机监控项逐项显示正常、异常和数据不足，告警页签显示已关联告警', async ({ page }, testInfo) => {
  const mock = await installWorkflow(page)
  const checks = [
    { checkKey: 'monitor_rule_28', monitorRuleId: 28, monitorObject: '10.0.0.7 · nginx', title: 'nginx 数量', status: 'passed', currentValue: '2 个', threshold: '告警 < 1 个', reason: '采样未达到告警阈值' },
    { checkKey: 'monitor_rule_29', monitorRuleId: 29, monitorObject: '10.0.0.7 · java', title: 'Java 存活', status: 'failed', currentValue: '0 个', threshold: '告警 < 1 个', reason: '采样达到告警阈值' },
    { checkKey: 'monitor_rule_30', monitorRuleId: 30, monitorObject: '10.0.0.7 · redis', title: 'Redis 存活', status: 'skipped', currentValue: '', threshold: '告警 < 1 个', reason: '监控采样缺失或已过期' },
  ].map(check => ({ ...check, category: 'monitor', resourceKey: check.checkKey, source: 'inventory', collectedAt: timestamp }))
  await page.route('**/api/v1/host-inspection-reports/31', route => route.fulfill({ json: { code: 0, data: { report: baseReport, findings: [], checks, dataFreshness: { confidenceLevel: 'medium' }, alertItems: [{ metric: 'memory_usage', severity: 'warning', summary: '内存使用率偏高', currentValue: '95.80', thresholdValue: '90.00', startsAt: timestamp }] } } }))
  await page.goto('/asset/host-inspections/tasks/report/31')
  await expect(page.getByText('健康分', { exact: true })).toHaveCount(0)
  await page.getByRole('tab', { name: '主机监控项', exact: true }).click()
  const panel = page.getByRole('tabpanel', { name: '主机监控项', exact: true })
  await expect(panel.getByRole('columnheader', { name: '监控对象', exact: true })).toBeVisible()
  await expect(panel.getByRole('row').filter({ hasText: 'nginx 数量' })).toContainText('正常')
  await expect(panel.getByRole('row').filter({ hasText: 'Java 存活' })).toContainText('0 个')
  await expect(panel.getByRole('row').filter({ hasText: 'Java 存活' })).toContainText('异常')
  await expect(panel.getByRole('row').filter({ hasText: 'Redis 存活' })).toContainText('数据不足')
  await expectNoPageOverflow(page)
  await captureWorkflow(page, testInfo.outputPath('inspection-monitor-checks.png'))
  await page.getByRole('tab', { name: '告警', exact: true }).click()
  const alerts = page.getByRole('tabpanel', { name: '告警', exact: true })
  await expect(alerts.getByText('memory_usage', { exact: true })).toBeVisible()
  await expect(alerts.getByText('95.80', { exact: true })).toBeVisible()
  mock.assertHandled()
})
