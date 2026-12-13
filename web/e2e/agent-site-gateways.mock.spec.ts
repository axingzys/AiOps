import { expect, test, type Page } from '@playwright/test'
import { seedReadOnlySession } from './support/api-mock'
import { assertNoHorizontalOverflow } from './support/quality-gates'

const timestamp = '2026-11-28T17:07:17+08:00'
const win9 = {
  id: 1, name: 'dev-win9', url: 'https://192.168.1.9:19443', enabled: true, online: true,
  hostCount: 1, lastSeenAt: timestamp, selfHostId: 9, selfHostName: '192.168.1.9', selfReportAt: timestamp, supportsRdp: true,
  selfHostIp: '192.168.1.9', selfHostRdpEnabled: true,
  version: 'dev-current', upgradeVersion: 'dev-next', upgradeMode: 'manual',
}
const win8 = { id: 8, name: '192.168.1.8', ip: '192.168.1.8', osType: 'windows', desktopEnabled: true, lastReportAt: timestamp }
const alternate = { id: 2, name: '待登记站点', url: 'https://192.0.2.10:19443', enabled: true, online: false, hostCount: 0 }
const retired = { id: 3, name: '已停用站点', url: 'https://192.0.2.11:19443', enabled: false, online: false, hostCount: 0 }
const maintenanceError = '主机 192.168.1.8 当前维护端口为 5985，站点维护要求 WinRM HTTPS（5986）'

async function install(page: Page, admin = true, includeRetired = false) {
  await seedReadOnlySession(page)
  const calls = { reads: [] as string[], checks: [] as string[], mutations: [] as string[] }
  let maintenancePass = false
  let gateways = includeRetired ? [win9, alternate, retired] : [win9, alternate]
  const getResponses: Record<string, unknown> = {
    '/api/v1/profile': { id: 1, username: 'gateway-layout-test', roles: [{ code: admin ? 'admin' : 'viewer', name: admin ? '管理员' : '只读用户' }] },
    '/api/v1/menus/user': [{
      ID: 100, name: '资产管理', path: '/asset', icon: 'Monitor', status: 1, visible: 1,
      children: [{ ID: 101, parentId: 100, name: 'Agent管理', path: '/asset/agents', status: 1, visible: 1 }],
    }],
    '/api/v1/system/config/security': { mfaEnforced: false },
    '/api/v1/mfa/status': { isEnabled: true },
    '/api/v1/system/config': { basic: { systemName: 'OpsCenter' } },
    '/api/v1/agents': {
      list: [{
        hostId: 8, hostName: win8.name, ip: win8.ip, siteGatewayId: win9.id, siteGatewayName: win9.name,
        siteGatewayStatus: 'online', status: 'running', statusText: '运行中', siteMetricsStatus: 'up',
      }],
      total: 1,
    },
    '/api/v1/agents/governance': { totalAgents: 1, healthy: 1, currentVersion: 'opshub-agent/0.2.24' },
    '/api/v1/agents/safe-upgrades': [],
    '/api/v1/site-gateways': [win9, alternate],
    '/api/v1/site-gateways/1/hosts': [win8],
    '/api/v1/site-gateways/2/hosts': [],
    '/api/v1/site-gateways/3/hosts': [],
    '/api/v1/site-gateways/installers': [
      { arch: 'windows-amd64', available: true, version: 'dev-next', sha256: 'a'.repeat(64) },
      { arch: 'amd64', available: true },
    ],
  }
  await page.route('**/api/**', async route => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    const ok = (data: unknown) => route.fulfill({ json: { code: 0, data } })
    if (request.method() === 'GET') {
      calls.reads.push(path)
      if (path === '/api/v1/site-gateways') return ok(gateways)
      return ok(getResponses[path] ?? [])
    }
    if (request.method() === 'DELETE' && path === '/api/v1/site-gateways/3') {
      calls.mutations.push('DELETE ' + path)
      gateways = gateways.filter(item => item.id !== 3)
      return ok(null)
    }
    if (request.method() === 'POST' && path === '/api/v1/hosts/8/agent/site-preflight') {
      calls.checks.push('maintenance')
      if (maintenancePass) return ok(null)
      return route.fulfill({ status: 400, json: { code: 400, message: maintenanceError } })
    }
    if (request.method() === 'POST' && path === '/api/v1/hosts/8/desktop/site-preflight') {
      calls.checks.push('desktop')
      return ok({ siteGatewayName: win9.name })
    }
    if (request.method() === 'POST' && path === '/api/v1/hosts/9/desktop/site-preflight') {
      calls.checks.push('self-desktop')
      return ok({ siteGatewayName: win9.name })
    }
    calls.mutations.push(request.method() + ' ' + path)
    return route.fulfill({ status: 405, json: { code: 405, message: 'Unexpected mutation' } })
  })
  return { calls, allowMaintenance: () => { maintenancePass = true } }
}

test('站点页签显示网关本机、接入主机和独立的两类预检结果', async ({ page }, testInfo) => {
  const { calls, allowMaintenance } = await install(page)
  await page.goto('/asset/agents')
  if (testInfo.project.name === 'mobile-390') {
    await page.getByRole('link', { name: '站点网关', exact: true }).click()
  } else {
    await page.getByRole('link', { name: 'dev-win9', exact: true }).click()
    await expect(page).toHaveURL(/gatewayId=1/)
  }
  await expect(page).toHaveURL(/tab=site-gateways/)
  await expect(page.getByRole('link', { name: '站点网关', exact: true })).toHaveAttribute('aria-current', 'page')

  const detail = page.getByRole('region', { name: '网关详情 dev-win9' })
  await expect(detail.getByText('支持 RDP')).toBeVisible()
  await expect(detail.getByRole('link', { name: '192.168.1.9', exact: true })).toBeVisible()
  const members = page.getByRole('region', { name: '接入主机' })
  const member = members.getByRole('row').filter({ hasText: win8.name })
  await expect(member.getByText('待检查', { exact: true })).toHaveCount(2)
  await assertNoHorizontalOverflow(page)
  await page.screenshot({ path: testInfo.outputPath('site-gateways.png'), animations: 'disabled' })
  await member.getByRole('button', { name: '连接检查' }).click()
  const dialog = page.getByRole('dialog', { name: '连接检查' })
  const maintenance = dialog.getByRole('region', { name: '维护预检' })
  const desktop = dialog.getByRole('region', { name: '远程桌面预检' })

  await maintenance.getByRole('button', { name: '运行维护预检' }).click()
  await expect(maintenance.getByText(maintenanceError)).toBeVisible()
  await expect(maintenance.getByText('失败', { exact: true })).toBeVisible()
  await expect(desktop.getByText('待检查', { exact: true })).toBeVisible()
  await desktop.getByRole('button', { name: '运行远程桌面预检' }).click()
  await expect(desktop.getByText('通过', { exact: true })).toBeVisible()
  await expect(desktop.getByText(/经 dev-win9 访问 RDP 端口成功/)).toBeVisible()
  await expect(maintenance.getByText('失败', { exact: true })).toBeVisible()
  await expect(page.locator('.el-message--error')).toHaveCount(0)
  await dialog.screenshot({ path: testInfo.outputPath('site-preflight.png'), animations: 'disabled' })

  allowMaintenance()
  await maintenance.getByRole('button', { name: '运行维护预检' }).click()
  await expect(maintenance.getByText('通过', { exact: true })).toBeVisible()
  await dialog.getByRole('button', { name: '关闭', exact: true }).click()
  await expect(member.getByText('通过', { exact: true })).toHaveCount(2)

  await page.getByRole('button', { name: '刷新网关' }).click()
  await expect(member.getByText('通过', { exact: true })).toHaveCount(2)
  await page.getByRole('button', { name: /待登记站点/ }).click()
  await expect(page.getByRole('region', { name: '网关详情 待登记站点' })).toBeVisible()
  await expect(members.getByText('暂无接入主机')).toBeVisible()
  await page.getByRole('button', { name: /dev-win9/ }).click()
  await expect(member.getByText('通过', { exact: true })).toHaveCount(2)
  expect(calls.checks).toEqual(['maintenance', 'desktop', 'maintenance'])
  expect(calls.mutations).toEqual([])
})

test('站点页签直达链接沿用管理员权限', async ({ page }) => {
  const { calls } = await install(page, false)
  await page.goto('/asset/agents?tab=site-gateways&gatewayId=1')
  await expect(page.getByText('Agent 治理概览', { exact: true })).toBeVisible()
  await expect(page.getByRole('link', { name: '站点网关', exact: true })).toHaveCount(0)
  await expect(page.getByRole('region', { name: '网关详情 dev-win9' })).toHaveCount(0)
  expect(calls.reads.some(path => path.startsWith('/api/v1/site-gateways'))).toBe(false)
})

test('手动升级提供签名包和本机升级命令', async ({ page }) => {
  const { calls } = await install(page)
  await page.goto('/asset/agents?tab=site-gateways&gatewayId=1')
  const detail = page.getByRole('region', { name: '网关详情 dev-win9' })
  await expect(detail.getByText('dev-current')).toBeVisible()
  await expect(detail.getByText('dev-next')).toBeVisible()
  await expect(detail.getByRole('button', { name: '安全升级' })).toHaveCount(0)
  await expect(detail.getByText('更新器', { exact: true })).toHaveCount(0)
  await detail.getByRole('button', { name: '手动升级', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Windows x64 手动升级' })
  await expect(dialog.getByText(/install-windows\.ps1 -ManualUpgrade/)).toBeVisible()
  await expect(dialog.getByText('a'.repeat(64))).toBeVisible()
  await expect(dialog.getByRole('link', { name: '下载', exact: true })).toHaveAttribute('href', '/api/v1/public/site-gateways/binary/windows-amd64?version=dev-next')
  expect(calls.mutations).toEqual([])
})

test('网关本机的桌面预检使用本机资产', async ({ page }) => {
  const { calls } = await install(page)
  await page.goto('/asset/agents?tab=site-gateways&gatewayId=1')
  await page.getByRole('button', { name: '本机桌面预检' }).click()
  const dialog = page.getByRole('dialog', { name: '连接检查' })
  await expect(dialog.getByRole('region', { name: '维护预检' })).toHaveCount(0)
  await dialog.getByRole('button', { name: '运行远程桌面预检' }).click()
  await expect(dialog.getByText(/经 dev-win9 访问 RDP 端口成功/)).toBeVisible()
  expect(calls.checks).toEqual(['self-desktop'])
  expect(calls.mutations).toEqual([])
})

test('已停用且无绑定的站点网关可确认删除', async ({ page }) => {
  const { calls } = await install(page, true, true)
  await page.goto('/asset/agents?tab=site-gateways&gatewayId=1')
  await page.getByRole('button', { name: '更多网关操作' }).click()
  await expect(page.getByRole('menuitem', { name: '删除网关（需先停用）' })).toBeDisabled()

  await page.getByRole('button', { name: /已停用站点/ }).click()
  await expect(page.getByRole('region', { name: '网关详情 已停用站点' })).toBeVisible()
  await page.getByRole('button', { name: '更多网关操作' }).click()
  await page.getByRole('menuitem', { name: '删除网关', exact: true }).click()
  const confirm = page.getByRole('dialog', { name: '删除站点网关' })
  await expect(confirm).toBeVisible()
  await confirm.getByRole('button', { name: '确认删除' }).click()
  await expect(page.getByRole('button', { name: /已停用站点/ })).toHaveCount(0)
  expect(calls.mutations).toEqual(['DELETE /api/v1/site-gateways/3'])
})
