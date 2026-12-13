import { expect, test, type Page } from '@playwright/test'
import { mockUser } from './fixtures/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'

const report = { id: 31, reportNo: 'HIR-0031', hostId: 7, hostName: '生产数据库', hostIp: '10.0.0.7', status: 'success', riskLevel: 'high', healthScore: 78, dataSourceStatus: 'ok', collectMode: 'quick', metricWindow: '24h', criticalCount: 0, highCount: 1, warningCount: 0, infoCount: 0, findingTotal: 1, generatedAt: '2026-10-13 09:01:00', createdAt: '2026-10-13 09:00:00' }
const reportDetail = { report, dataFreshness: { confidenceLevel: 'high', confidenceScore: 100 }, findings: [{ id: 1, checkKey: 'disk_usage', title: '数据盘空间不足', category: 'disk', status: 'failed', severity: 'high', currentValue: '92%', threshold: '90%', reason: '数据盘使用率超过阈值', impact: '可能导致数据库写入失败', suggestion: '清理过期备份或扩容数据盘', verify: '处理后复检磁盘使用率', source: 'Agent 库存', collectedAt: '2026-10-13 09:00:00' }], dataSources: [{ key: 'host', name: '主机摘要', status: 'ok', time: '2026-10-13 09:00:00' }] }
const batch = { id: 1, batchNo: 'HIB-0001', batchName: '生产主机每日巡检', status: 'partial_failed', totalHosts: 3, successCount: 2, failedCount: 1, runningCount: 0, skippedCount: 0, collectMode: 'quick', metricWindow: '24h', createdAt: '2026-10-13 09:00:00', items: [
  { id: 1, reportId: 31, hostId: 7, hostName: '生产数据库', hostIp: '10.0.0.7', status: 'success', riskLevel: 'high', healthScore: 78, dataSourceStatus: 'ok', confidenceLevel: 'high', durationMs: 2300 },
  { id: 2, reportId: 32, hostId: 8, hostName: '库存缺失主机', hostIp: '10.0.0.8', status: 'success', riskLevel: 'low', healthScore: 100, dataSourceStatus: 'partial', confidenceLevel: 'low', durationMs: 1800 },
  { id: 3, reportId: 33, hostId: 9, hostName: '连接失败主机', hostIp: '10.0.0.9', status: 'failed', riskLevel: 'low', healthScore: 0, errorMessage: '连接超时', durationMs: 3000 }
] }
const common = { triggerType: 'manual', totalHosts: 1, completedHosts: 1, failedHosts: 0, riskHosts: 0, unknownHosts: 0, collectMode: 'quick', metricWindow: '24h', operatorName: '运维值班', createdAt: '2026-10-13 09:00:00' }
const tasks = [
  { ...common, kind: 'batch', id: 1, no: 'HIB-0001', name: '生产主机每日巡检', status: 'partial_failed', triggerType: 'schedule', totalHosts: 3, completedHosts: 3, failedHosts: 1, riskHosts: 1, unknownHosts: 1 },
  { ...common, kind: 'report', id: 1, no: 'HIR-0001', name: '单机巡检 · 应用服务器', hostIp: '10.0.0.20', status: 'success' }
]
async function install(page: Page) {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  const creates: unknown[] = []
  await page.route('**/api/v1/**', async route => {
    const url = new URL(route.request().url()), path = url.pathname
    const success = (data: unknown) => route.fulfill({ json: { code: 0, data } })
    if (route.request().method() !== 'GET') {
      if (path === '/api/v1/hosts/7/inspection') { creates.push(route.request().postDataJSON()); return success({ reportId: 31, status: 'pending' }) }
      throw new Error(`Unexpected write: ${path}`)
    }
    if (path === '/api/v1/profile') return success({ ...mockUser, roles: [{ code: 'admin' }] })
    if (path === '/api/v1/menus/user') return success([{ ID: 100, name: '资产管理', path: '/asset', icon: 'Monitor', status: 1, visible: 1, children: [{ ID: 101, parentId: 100, name: '主机巡检', path: '/asset/host-inspections', status: 1, visible: 1 }] }])
    if (path === '/api/v1/host-inspection-tasks') { const status = url.searchParams.get('status'); const list = tasks.filter(task => !status || task.status === status); return success({ list, total: list.length, page: 1, pageSize: 10 }) }
    if (path === '/api/v1/host-inspection-templates' || path === '/api/v1/host-inspection/deliveries') return success({ list: [], total: 0 })
    if (path === '/api/v1/host-inspection-batches/1') return success(batch)
    if (path === '/api/v1/host-inspection-reports/31') return success(reportDetail)
    if (path === '/api/v1/host-inspection-reports/32') return success({ ...reportDetail, report: { ...report, id: 32, healthScore: 100, riskLevel: 'low', highCount: 0, findingTotal: 0, dataSourceStatus: 'partial' }, findings: [], dataFreshness: { confidenceLevel: 'low', confidenceScore: 55, message: '库存和历史指标缺失' } })
    if (path === '/api/v1/hosts') return success({ list: [{ id: 7, name: '生产数据库', ip: '10.0.0.7', status: 1, os: 'Linux' }], total: 1 })
    if (path === '/api/v1/host-inspection-schedules' || path === '/api/v1/host-inspection-reports') return success({ list: [], total: 0 })
    if (path.startsWith('/api/v1/asset-permissions/')) return success({ permissions: 1 })
    return route.fallback()
  })
  return { api, creates }
}

test('统一任务、批次筛选与报告直达可连续使用', async ({ page }, testInfo) => {
  const { api } = await install(page)
  await page.goto('/asset/host-inspections')
  await expect(page.getByRole('tab', { name: '巡检任务' })).toBeVisible()
  const taskName = page.getByRole('button', { name: '生产主机每日巡检', exact: true }).filter({ visible: true })
  await expect(taskName).toBeVisible()
  await expect(page.getByRole('button', { name: '单机巡检 · 应用服务器', exact: true }).filter({ visible: true })).toBeVisible()
  await page.screenshot({ path: testInfo.outputPath('inspection-tasks.png'), fullPage: true, animations: 'disabled' })
  await taskName.click()
  await expect(page).toHaveURL(/tasks\/batch\/1$/)
  await expect(page.getByText('已处理 3 / 3 台', { exact: true })).toBeVisible()
  await page.getByText('数据待核实 1', { exact: true }).click()
  await expect(page.getByText('库存缺失主机', { exact: true })).toBeVisible()
  await expect(page.getByText('生产数据库', { exact: true })).toHaveCount(0)
  await page.getByText('有风险 1', { exact: true }).click()
  await page.getByRole('button', { name: '查看报告', exact: true }).click()
  await expect(page).toHaveURL(/tasks\/report\/31\?batchId=1$/)
  await page.reload()
  await expect(page.getByRole('heading', { name: '主机巡检详情' })).toBeVisible()
  await page.getByRole('button', { name: /数据盘空间不足/ }).click()
  await expect(page.getByText('清理过期备份或扩容数据盘', { exact: true })).toBeVisible()
  await page.screenshot({ path: testInfo.outputPath('inspection-report.png'), fullPage: true, animations: 'disabled' })
  await page.getByRole('button', { name: '返回批量任务' }).click()
  await expect(page).toHaveURL(/tasks\/batch\/1$/)
  api.assertSafeAndHandled()
})

test('数据不足时不以高分表示健康，任务筛选可重置', async ({ page }) => {
  await install(page)
  await page.goto('/asset/host-inspections/tasks/report/32')
  await expect(page.getByText('暂不评分', { exact: true })).toHaveCount(0)
  await expect(page.getByText('无法完整评估', { exact: true })).toBeVisible()
  await expect(page.locator('.score-ring')).toHaveCount(0)
  await page.getByRole('button', { name: '返回巡检任务' }).click()
  await page.getByRole('combobox', { name: '执行状态' }).click()
  await page.getByRole('option', { name: '执行完成', exact: true }).click()
  await expect(page.getByRole('button', { name: '生产主机每日巡检', exact: true }).filter({ visible: true })).toHaveCount(0)
  await page.getByRole('button', { name: '重置', exact: true }).click()
  await expect(page.getByRole('button', { name: '生产主机每日巡检', exact: true }).filter({ visible: true })).toBeVisible()
})

test('发起单机巡检后进入任务详情', async ({ page }) => {
  const { creates } = await install(page)
  await page.goto('/asset/host-inspections')
  await page.getByRole('button', { name: '发起巡检', exact: true }).click()
  const picker = page.getByRole('dialog', { name: '选择巡检主机' })
  await expect(picker.getByText('生产数据库')).toBeVisible()
  await picker.locator('.el-table__body .el-checkbox').last().click()
  await picker.getByRole('button', { name: '下一步' }).click()
  const run = page.getByRole('dialog', { name: '主机巡检', exact: true })
  await expect(run).toBeVisible()
  await run.getByRole('button', { name: '开始巡检' }).click()
  await expect(page).toHaveURL(/tasks\/report\/31$/)
  expect(creates).toHaveLength(1)
  expect(creates[0]).toMatchObject({ mode: 'live', metricWindow: '1h' })
})

test('第二页等待响应时不会被分页器重置为第一页', async ({ page }) => {
  await install(page)
  const pages: string[] = []
  await page.route('**/api/v1/host-inspection-tasks?**', async route => {
    const pageNumber = new URL(route.request().url()).searchParams.get('page') || '1'
    pages.push(pageNumber)
    // A delayed second page reproduces the pagination clamp regression.
    if (pageNumber === '2') await new Promise(resolve => setTimeout(resolve, 300))
    const list = pageNumber === '2' ? [{ ...tasks[1], id: 22, name: '第二页巡检任务' }] : tasks
    return route.fulfill({ json: { code: 0, data: { list, total: 12, page: Number(pageNumber), pageSize: 10 } } })
  })
  await page.goto('/asset/host-inspections')
  await expect(page.getByText('共 12 份报告')).toBeVisible()
  await page.getByRole('button', { name: '下一页', exact: true }).click()
  await expect(page.getByRole('button', { name: '第二页巡检任务', exact: true }).filter({ visible: true })).toBeVisible()
  expect(pages).toEqual(['1', '2'])
})

test('已有巡检的主机保持禁选，不能重复发起', async ({ page }) => {
  await install(page)
  await page.route('**/api/v1/host-inspection-reports?**', route => {
    const status = new URL(route.request().url()).searchParams.get('status')
    return route.fulfill({ json: { code: 0, data: { list: status === 'running' ? [{ hostId: 7 }] : [], total: status === 'running' ? 1 : 0 } } })
  })
  await page.goto('/asset/host-inspections')
  await page.getByRole('button', { name: '发起巡检', exact: true }).click()
  const picker = page.getByRole('dialog', { name: '选择巡检主机' })
  await expect(picker.getByText('巡检中', { exact: true })).toBeVisible()
  await expect(picker.getByRole('button', { name: '下一步' })).toBeDisabled()
  await expect(picker.locator('.el-table__body input[type=checkbox]')).toBeDisabled()
})
