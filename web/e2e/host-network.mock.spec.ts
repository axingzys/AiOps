import { expect, test } from '@playwright/test'
import { mockUser } from './fixtures/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'

test('公网连接、双栈来源和失败记录可区分，长 IPv6 可完整查看', async ({ page }, testInfo) => {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  const common = { type: 'self', userPermissions: 127, osType: 'linux', managementMode: 'ssh', port: 22, status: 1, statusText: '在线', collectStatus: 'online', machineType: 'virtual', tags: [], cpuCores: 4, cpuUsage: 0, memoryTotal: 1073741824, memoryUsed: 1024, memoryUsage: 0, diskTotal: 1073741824, diskUsed: 1024, diskUsage: 0, os: 'Ubuntu', arch: 'x86_64' }
  const hosts = [
    { ...common, id: 1, name: '公网连接主机', ip: '103.137.215.79', port: 40328, publicNetwork: { connectionKind: 'public_ipv4', ipv4: { state: 'unknown' }, ipv6: { state: 'unknown' } } },
    { ...common, id: 2, name: '双栈主机', ip: '192.168.1.20', publicNetwork: { connectionKind: 'private_ipv4', ipv4: { address: '8.8.8.8', state: 'failed', source: 'egress_probe', observedAt: '2026-10-10T00:00:00Z', checkedAt: '2026-10-11T00:00:00Z' }, ipv6: { address: '2606:4700:4700:0000:0000:0000:0000:1111', state: 'ready', source: 'interface', observedAt: '2026-10-11T00:00:00Z' } } }
  ]
  await page.route('**/api/v1/**', async route => {
    const path = new URL(route.request().url()).pathname
    const success = (data: unknown) => route.fulfill({ json: { code: 0, data } })
    if (route.request().method() !== 'GET') throw new Error(`Unexpected write: ${path}`)
    if (path === '/api/v1/profile') return success({ ...mockUser, roles: [{ code: 'admin' }] })
    if (path === '/api/v1/menus/user') return success([{ ID: 100, name: '资产管理', path: '/asset', icon: 'Monitor', status: 1, visible: 1, children: [{ ID: 101, parentId: 100, name: '主机管理', path: '/asset/hosts', status: 1, visible: 1 }] }])
    if (path === '/api/v1/hosts') return success({ list: hosts, total: hosts.length, facets: { all: 2, virtual: 2 } })
    if (path.startsWith('/api/v1/host-inspection-')) return success({ list: [], total: 0 })
    if (path === '/api/v1/asset-groups/navigation') return success({
      groups: [], hostCount: 1, ungroupedHostCount: 1, canManageGroups: true,
    })
    if (['/api/v1/credentials/all', '/api/v1/cloud-accounts/all'].includes(path)) return success([])
    if (path.startsWith('/api/v1/asset-permissions/')) return success({ permissions: 1 })
    return route.fallback()
  })
  await page.goto('/asset/hosts')
  const rows = page.locator('.host-addresses')
  await expect(rows).toHaveCount(2)
  await expect(rows.first()).toContainText('连接 · 公网 IPv4')
  await expect(rows.first()).toContainText('103.137.215.79:40328')
  await rows.nth(1).getByRole('button', { name: '查看公网地址与采集状态' }).click()
  const details = page.locator('.network-details:visible')
  await expect(details).toContainText('本次未获取地址，保留上次结果')
  await expect(details).toContainText('主机网卡')
  await expect(details).toContainText('2606:4700:4700:0000:0000:0000:0000:1111')
  await page.screenshot({ path: testInfo.outputPath('host-network-observations.png'), fullPage: true, animations: 'disabled' })
  api.assertSafeAndHandled()
})
