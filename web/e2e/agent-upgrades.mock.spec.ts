import { expect, test, type Page } from '@playwright/test'
import AxeBuilder from '@axe-core/playwright'
import type { AgentUpgradeBatch, AgentUpgradeItem } from '../src/api/agent'
import { mockUser } from './fixtures/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'

const version = 'opshub-agent/0.2.2'
const names = ['192.168.1.12', '192.168.1.9', '192.168.1.15', '192.168.1.20', 'production-linux-agent-with-a-long-hostname-01', '192.168.1.188']

function task(id: number, statuses: AgentUpgradeItem['status'][]): AgentUpgradeBatch {
  const batch: AgentUpgradeBatch = {
    id, currentVersion: version, status: 'success', total: statuses.length,
    pending: 0, running: 0, success: 0, failed: 0, skipped: 0, createdAt: '2026-10-11T12:55:00Z',
    items: statuses.map((status, index) => ({
      id: index + 1, batchId: id, hostId: index + 1, hostName: names[index], status,
      stage: status === 'success' ? 'completed' : status === 'pending' ? 'queued' : status === 'skipped' ? 'precheck' : 'waiting_report',
      message: status === 'failed' ? '等待目标版本上报超时，请检查 Agent 服务与回连网络。'
        : status === 'skipped' ? 'SSH 管理通道连接失败，本次未执行升级。'
        : status === 'success' ? '升级成功，目标版本已上报' : '等待执行结果',
    })),
  }
  for (const status of statuses) batch[status]++
  batch.status = batch.running ? 'running' : batch.pending ? 'pending' : batch.failed ? 'failed' : batch.success ? 'success' : 'skipped'
  return batch
}

async function setup(page: Page, batches: AgentUpgradeBatch[], eligible: number[] = []) {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  const state = { batches, listError: false, detailError: false, submissions: [] as { hostIds: number[]; requestId: string }[] }
  await page.route('**/api/v1/**', async route => {
    const path = new URL(route.request().url()).pathname
    const success = (data: unknown) => route.fulfill({ json: { code: 0, data } })
    const error = () => route.fulfill({ status: 503, json: { code: 503, message: '网络暂时不可用' } })
    if (path === '/api/v1/agents/safe-upgrade' && route.request().method() === 'POST') {
      const payload = route.request().postDataJSON()
      state.submissions.push(payload)
      const batch = task(9, payload.hostIds.map(() => 'pending'))
      state.batches.unshift(batch)
      return success(batch)
    }
    if (route.request().method() !== 'GET') return route.fallback()
    if (path === '/api/v1/profile') return success({ ...mockUser, roles: [{ code: 'admin' }] })
    if (path === '/api/v1/menus/user') return success([{ ID: 100, name: '插件管理', path: '/plugin', icon: 'Grid', status: 1, visible: 1, children: [{ ID: 101, parentId: 100, name: 'Agent管理', path: '/plugin/agents', status: 1, visible: 1 }] }])
    if (path === '/api/v1/agents') return success({ list: names.map((hostName, index) => ({
      hostId: index + 1, hostName, ip: `192.168.1.${index + 1}`, version, status: 'running', statusText: '运行中',
      listenPort: 19100, installProgress: 100, healthStatus: 'healthy', versionStatus: 'current', heartbeatStatus: 'fresh', heartbeatStatusText: '心跳正常',
    })), total: names.length })
    if (path === '/api/v1/agents/governance') return success({
      currentVersion: version, totalHosts: 6, totalAgents: 6, healthy: 6, heartbeatStale: 0, heartbeatMissing: 0, error: 0,
      inProgress: 0, currentVersionCount: 6 - eligible.length, outdated: eligible.length, unknownVersion: 0, notInstalled: 0,
      safeUpgradeable: eligible.length, blockedUpgrade: 0, needsAttention: 0, safeUpgradeableHostIds: eligible,
    })
    if (path === '/api/v1/agents/safe-upgrades') return state.listError ? error() : success(state.batches.map(({ items, ...summary }) => summary))
    if (/\/agents\/safe-upgrades\/\d+$/.test(path)) return state.detailError ? error() : success(state.batches.find(batch => batch.id === Number(path.split('/').pop())))
    return route.fallback()
  })
  await page.goto('/plugin/agents')
  await expect(page.locator('.governance-subtitle')).toContainText(version)
  return { state, api }
}

test('成功任务收为摘要，详情按需打开且关闭后恢复焦点', async ({ page }, testInfo) => {
  const { api } = await setup(page, [
    task(23, Array(4).fill('success')),
    task(22, ['success']),
    task(20, [...Array(76).fill('success'), ...Array(5).fill('failed'), 'skipped']),
    task(15, ['skipped']),
  ])
  const summary = page.getByRole('region', { name: '安全升级任务摘要' })
  await expect(summary).toContainText('4 / 4 台升级成功')
  await expect(summary.getByRole('progressbar')).toHaveCount(0)
  await expect(page.locator('.upgrade-host-list')).toHaveCount(0)
  if (page.viewportSize()!.width >= 1000) expect((await summary.boundingBox())!.height).toBeLessThanOrEqual(140)
  await summary.screenshot({ path: testInfo.outputPath('agent-upgrade-summary.png'), animations: 'disabled' })
  expect((await new AxeBuilder({ page }).include('.upgrade-task-panel').withTags(['wcag2a', 'wcag2aa']).analyze()).violations).toEqual([])
  const drawer = page.getByRole('dialog', { name: '安全升级任务', exact: true })
  await summary.getByRole('button', { name: '任务历史' }).click()
  const outcome = (id: number) => drawer.getByRole('row').filter({
    has: page.getByRole('rowheader', { name: `#${id}`, exact: true }),
  }).locator('.history-outcome')
  await expect(outcome(23)).toHaveText(/^\s*全部成功\s*4 台\s*$/)
  await expect(outcome(22)).toHaveText(/^\s*全部成功\s*1 台\s*$/)
  await expect(outcome(20)).toHaveText(/已结束\s*成功 76\/82\s*失败 5\s*跳过 1/)
  await expect(outcome(15)).toHaveText(/未执行升级\s*跳过 1 台/)
  await drawer.screenshot({ path: testInfo.outputPath('agent-upgrade-history.png'), animations: 'disabled' })
  expect((await new AxeBuilder({ page }).include('.agent-upgrade-drawer').withTags(['wcag2a', 'wcag2aa']).analyze()).violations).toEqual([])
  await page.keyboard.press('Escape')
  await expect(drawer).not.toBeVisible()
  const open = summary.getByRole('button', { name: '查看详情', exact: true })
  await open.click()
  await expect(drawer.locator('.upgrade-host-row')).toHaveCount(4)
  await expect(drawer).toContainText('目标版本已上报')
  expect((await new AxeBuilder({ page }).include('.agent-upgrade-drawer').withTags(['wcag2a', 'wcag2aa']).analyze()).violations).toEqual([])
  expect(await drawer.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true)
  await page.keyboard.press('Escape')
  await expect(drawer).not.toBeVisible()
  await expect(open).toBeFocused()
  api.assertSafeAndHandled()
})

test('查看历史时仍展示活动任务，轮询保持所选历史明细', async ({ page }) => {
  const active = task(40, [...Array(39).fill('success'), ...Array(5).fill('running'), ...Array(38).fill('pending')])
  const older = Array.from({ length: 30 }, (_, index) => task(39 - index, Array(6).fill('success')))
  const { state, api } = await setup(page, [active, ...older])
  const summary = page.getByRole('region', { name: '安全升级任务摘要' })
  await expect(summary.locator('.task-id')).toHaveText('#40')
  await summary.getByRole('button', { name: '任务历史' }).click()
  const drawer = page.getByRole('dialog', { name: '安全升级任务', exact: true })
  await expect(drawer).toContainText('任务 #40 正在后台执行')
  await expect(drawer.locator('.history-row').first().locator('.history-outcome')).toHaveText(/执行中\s*已处理 39\/82 台/)
  const historySearch = drawer.getByRole('textbox', { name: '搜索任务编号或目标版本' })
  await historySearch.fill('0.2.2')
  const historyList = drawer.getByRole('region', { name: '安全升级任务列表' })
  const olderTask = drawer.getByRole('button', { name: '查看任务 #19', exact: true })
  await olderTask.scrollIntoViewIfNeeded()
  const historyScrollTop = await historyList.evaluate(el => el.scrollTop)
  expect(historyScrollTop).toBeGreaterThan(0)
  await olderTask.click()
  await expect(drawer.getByRole('heading', { name: '任务 #19' })).toBeVisible()
  await expect(drawer.locator('.upgrade-host-row')).toHaveCount(6)
  state.batches[0] = task(40, [...Array(40).fill('success'), ...Array(4).fill('running'), ...Array(38).fill('pending')])
  await expect(summary).toContainText('已处理 40 / 82 台')
  await expect(summary.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '49')
  await expect(drawer.getByRole('heading', { name: '任务 #19' })).toBeVisible()
  await drawer.getByRole('button', { name: '返回任务历史' }).click()
  await expect(historySearch).toHaveValue('0.2.2')
  await expect(olderTask).toBeFocused()
  expect(await historyList.evaluate(el => el.scrollTop)).toBeCloseTo(historyScrollTop, 0)
  await drawer.getByRole('button', { name: '查看当前任务' }).click()
  await expect(drawer.locator('.upgrade-host-row')).toHaveCount(42)
  await drawer.getByRole('button', { name: '全部 82', exact: true }).click()
  state.batches[0] = task(40, Array(82).fill('success'))
  await expect(summary).toContainText('82 / 82 台升级成功')
  await expect(drawer.getByRole('button', { name: '全部 82', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await expect(drawer.locator('.upgrade-host-row')).toHaveCount(82)
  api.assertSafeAndHandled()
})

test('失败和跳过优先展示，网络中断保留结果并可恢复', async ({ page }, testInfo) => {
  const failedTask = task(5, ['success', 'success', 'success', 'success', 'failed', 'skipped'])
  const rawError = '命令执行失败，stderr: #< CLIXML\n<S>CouldNotStartService</S>\n' + 'long-error-detail'.repeat(80)
  failedTask.items![4].stage = 'windows_apply'
  failedTask.items![4].message = rawError
  await page.addInitScript(useFallback => {
    if (useFallback) {
      Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined })
      document.addEventListener('copy', () => {
        const input = document.activeElement
        if (input instanceof HTMLTextAreaElement) {
          sessionStorage.setItem('test-upgrade-copy', input.value.slice(input.selectionStart, input.selectionEnd))
        }
      })
      return
    }
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText: async (message: string) => sessionStorage.setItem('test-upgrade-copy', message) },
    })
  }, testInfo.project.name === 'mobile-390')
  const { state, api } = await setup(page, [failedTask])
  const summary = page.getByRole('region', { name: '安全升级任务摘要' })
  await expect(summary).toContainText('失败 1')
  await expect(summary.getByRole('progressbar')).toHaveCount(0)
  await expect(summary).toContainText('成功 4 / 6 台')
  await summary.getByRole('button', { name: '查看异常' }).click()
  const drawer = page.getByRole('dialog', { name: '安全升级任务', exact: true })
  await expect(drawer.getByRole('button', { name: '异常 2', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await expect(drawer.locator('.upgrade-host-row')).toHaveCount(2)
  await expect(drawer).toContainText('本次未执行升级')
  await expect(drawer).toContainText('Windows 服务启动失败')
  await expect(drawer.getByText('CouldNotStartService', { exact: false })).toHaveCount(0)
  await drawer.getByRole('button', { name: '跳过 1', exact: true }).click()
  await expect(drawer.locator('.upgrade-host-row')).toHaveCount(1)
  await expect(drawer.locator('.upgrade-host-row')).toContainText('本次未执行升级')
  await drawer.getByRole('button', { name: '失败 1', exact: true }).click()
  const hostSearch = drawer.getByRole('textbox', { name: '搜索主机名或主机 ID' })
  await hostSearch.fill('#6')
  await expect(drawer).toContainText('没有符合条件的主机')
  await hostSearch.fill('#5')
  await expect(drawer.locator('.upgrade-host-row')).toHaveCount(1)
  await hostSearch.fill('production-linux')
  await expect(drawer.locator('.upgrade-host-row')).toHaveCount(1)
  await drawer.getByRole('button', { name: '查看原文', exact: true }).click()
  await expect(drawer.locator('.error-row pre')).toContainText('CouldNotStartService')
  await drawer.getByRole('button', { name: '复制原文', exact: true }).click()
  expect(await page.evaluate(() => sessionStorage.getItem('test-upgrade-copy'))).toBe(rawError)
  expect(await drawer.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true)
  await page.screenshot({ path: testInfo.outputPath('agent-upgrade-exceptions.png'), fullPage: true, animations: 'disabled' })
  state.detailError = true
  await drawer.getByRole('button', { name: '刷新详情' }).click()
  await expect(drawer).toContainText('暂时无法更新任务详情')
  await expect(drawer.locator('.upgrade-host-row')).toHaveCount(1)
  await expect(drawer.getByRole('button', { name: '失败 1', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await expect(drawer.locator('.error-row pre')).toBeVisible()
  expect((await new AxeBuilder({ page }).include('.agent-upgrade-drawer').withTags(['wcag2a', 'wcag2aa']).analyze()).violations).toEqual([])
  state.detailError = false
  await drawer.getByRole('button', { name: '刷新详情' }).click()
  await expect(drawer).not.toContainText('暂时无法更新任务详情')
  await expect(drawer.locator('.error-row pre')).toBeVisible()
  await page.keyboard.press('Escape')
  state.listError = true
  await summary.getByRole('button', { name: '刷新任务' }).click()
  await expect(summary).toContainText('显示上次获取的进度')
  await expect(summary).toContainText('成功 4 / 6 台')
  await expect(summary.locator('.result-failed')).toHaveText('失败 1')
  await expect(summary.locator('.result-skipped')).toHaveText('跳过 1')
  state.listError = false
  await summary.getByRole('button', { name: '刷新任务' }).click()
  await expect(summary).not.toContainText('显示上次获取的进度')
  api.assertSafeAndHandled()
})

test('确认版本和主机范围后才提交，取消不创建升级任务', async ({ page }) => {
  const { state, api } = await setup(page, [], [1, 2])
  await expect(page.locator('.upgrade-task-panel')).toHaveCount(0)
  const upgrade = page.locator('.safe-upgrade-action').getByRole('button')
  await upgrade.click()
  const confirm = page.getByRole('dialog', { name: '安全升级确认', exact: true })
  await expect(confirm).toContainText(version)
  await expect(confirm).toContainText('当前全部可安全升级主机，共 2 台')
  await expect(confirm.getByRole('list', { name: '本次升级主机' }).locator('li')).toHaveCount(2)
  expect((await new AxeBuilder({ page }).include('.agent-upgrade-confirm-dialog').withTags(['wcag2a', 'wcag2aa']).analyze()).violations).toEqual([])
  expect(state.submissions).toHaveLength(0)
  await confirm.getByRole('button', { name: '取消', exact: true }).click()
  expect(state.submissions).toHaveLength(0)
  await upgrade.click()
  await confirm.getByRole('button', { name: '开始预检并升级' }).click()
  await expect(page.getByRole('region', { name: '安全升级任务摘要' }).locator('.task-id')).toHaveText('#9')
  await expect(page.getByRole('dialog', { name: '安全升级任务', exact: true })).toBeVisible()
  expect(state.submissions).toHaveLength(1)
  expect(state.submissions[0].hostIds).toEqual([1, 2])
  expect(state.submissions[0].requestId).toBeTruthy()
  await expect(upgrade).toBeDisabled()
  api.assertSafeAndHandled()
})
