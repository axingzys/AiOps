import { expect, test } from '@playwright/test'
import { mockUser } from './fixtures/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { PERMISSION } from '../src/utils/permission'

const hostDefaults = {
  type: 'self', machineType: 'virtual', status: 1, collectStatus: 'online',
  port: 22, osType: 'linux', sshAccessEnabled: true, tags: [],
}
const hosts = [
  { ...hostDefaults, id: 1, name: '站点 Linux', ip: '192.0.2.1', port: 11122, agentSiteGatewayId: 8 },
  { ...hostDefaults, id: 2, name: '双协议 Windows', ip: '192.0.2.2', osType: 'windows', desktopEnabled: true },
  { ...hostDefaults, id: 3, name: '无终端权限', ip: '192.0.2.3' },
  { ...hostDefaults, id: 4, name: '无桌面权限', ip: '192.0.2.4', osType: 'windows', desktopEnabled: true },
  { ...hostDefaults, id: 5, name: 'SSH 未启用', ip: '192.0.2.5', sshAccessEnabled: false },
  { ...hostDefaults, id: 6, name: 'RDP 未启用', ip: '192.0.2.6', osType: 'windows', desktopEnabled: false },
]
const commonPermissions = PERMISSION.VIEW | PERMISSION.COLLECT
const connections = PERMISSION.TERMINAL | PERMISSION.DESKTOP
const hostPermissions = (id: number) => commonPermissions | (id === 3 ? PERMISSION.DESKTOP : id === 4 ? PERMISSION.TERMINAL : connections)

test('操作列只展示可用的连接入口，并连接当前行的主机', async ({ page, context }) => {
  await seedReadOnlySession(page)
  const connectionRequests: string[] = []
  let individualPermissionReads = 0
  const sshSocketPath = '/api/v1/public/asset/terminal/1'
  await context.routeWebSocket(/\/api\/v1\/public\/asset\/terminal\//, socket => {
    socket.send(JSON.stringify({ type: 'status', status: 'ready', siteGateway: '测试站点' }))
  })
  await context.route('**/desktop?*', route => route.fulfill({ contentType: 'text/html', body: '<title>远程桌面</title>' }))
  await context.route('**/api/**', async route => {
    const { pathname, searchParams } = new URL(route.request().url())
    const method = route.request().method()
    const success = (data: unknown) => route.fulfill({ json: { code: 0, data } })
    if (method === 'POST' && pathname === '/api/v1/asset/terminal/1/ticket') {
      connectionRequests.push(pathname)
      return success({ ticket: 'fixture-ticket', path: sshSocketPath, subprotocol: 'opshub-terminal' })
    }
    if (method === 'POST' && pathname === '/api/v1/hosts/2/desktop/sessions') {
      connectionRequests.push(pathname)
      return success({ sessionId: 42 })
    }
    if (method !== 'GET') throw new Error(`Unexpected request: ${method} ${pathname}`)
    if (pathname === '/api/v1/system/config/security') return success({ mfaEnforced: false })
    if (pathname === '/api/v1/mfa/status') return success({ isEnabled: true })
    if (pathname === '/api/v1/system/config') return success({ basic: { systemName: 'OpsCenter' } })
    if (pathname === '/api/v1/profile') return success(mockUser)
    if (pathname === '/api/v1/menus/user') return success([{ ID: 101, name: '主机管理', path: '/asset/hosts', status: 1, visible: 1 }])
    if (pathname === '/api/v1/permissions/current') return success({ codes: ['host-management'], navigation: ['/asset/hosts'] })
    if (pathname === '/api/v1/hosts') return success({
      list: hosts.map(host => ({ ...host, userPermissions: hostPermissions(host.id) })), total: hosts.length,
    })
    if (pathname === '/api/v1/asset-groups/navigation') {
      return success({ groups: [], hostCount: hosts.length, ungroupedHostCount: hosts.length })
    }
    if (pathname === '/api/v1/asset-permissions/user/host') {
      individualPermissionReads++
      return success({ permissions: hostPermissions(Number(searchParams.get('hostId'))) })
    }
    if (pathname === '/api/v1/hosts/resource-summaries' || pathname.startsWith('/api/v1/host-inspection-')) {
      return success({ list: [] })
    }
    return success([])
  })

  await page.goto('/asset/hosts')
  const actionsFor = (name: string) => page.getByRole('row').filter({ has: page.getByText(name, { exact: true }) }).locator('.action-buttons')
  const linuxActions = actionsFor(hosts[0].name)
  const windowsActions = actionsFor(hosts[1].name)
  for (const [actions, label] of [[linuxActions, 'SSH 连接'], [windowsActions, '桌面连接']] as const) {
    const buttons = actions.getByRole('button')
    await expect(buttons).toHaveCount(4)
    expect(await buttons.evaluateAll(items => items.map(item => item.getAttribute('aria-label'))))
      .toEqual(['采集信息', '查看采集详情', label, '更多操作'])
    const bounds = (await actions.boundingBox())!
    const positions = await buttons.evaluateAll(items => items.map(item => item.getBoundingClientRect().toJSON()))
    expect(positions[0].left).toBeGreaterThanOrEqual(bounds.x - 1)
    expect(positions[3].right).toBeLessThanOrEqual(bounds.x + bounds.width + 1)
    expect(positions.every(position => position.top === positions[0].top)).toBe(true)
  }
  for (const host of hosts.slice(2)) {
    await expect(actionsFor(host.name).getByRole('button', { name: /SSH 连接|桌面连接/ })).toHaveCount(0)
  }
  expect(individualPermissionReads).toBe(0)

  // A pending host in the current tab must not leak into the new terminal.
  const pendingHosts = JSON.stringify([hosts[2]])
  await page.evaluate(pending => sessionStorage.setItem('dblClickHosts', pending), pendingHosts)
  const [terminal] = await Promise.all([
    page.waitForEvent('popup'),
    linuxActions.getByRole('button', { name: 'SSH 连接' }).click(),
  ])
  await expect(terminal).toHaveURL(/\/terminal$/)
  await expect(terminal.locator('.active-host-address')).toHaveText('192.0.2.1:11122 · 经 测试站点')
  await expect(terminal.locator('.tab-label .status-dot.online')).toHaveCount(1)
  expect(await page.evaluate(() => sessionStorage.getItem('dblClickHosts'))).toBe(pendingHosts)
  await terminal.close()

  await windowsActions.getByRole('button', { name: '更多操作' }).click()
  await expect(page.getByRole('menuitem', { name: '巡检报告' })).toBeVisible()
  await expect(page.getByRole('menuitem', { name: '桌面连接' })).toHaveCount(0)
  await page.keyboard.press('Escape')

  const [desktop] = await Promise.all([
    page.waitForEvent('popup'),
    windowsActions.getByRole('button', { name: '桌面连接' }).click(),
  ])
  await expect(desktop).toHaveURL(/\/desktop\?sessionId=42&hostName=/)
  expect(new URL(desktop.url()).searchParams.get('hostName')).toBe(hosts[1].name)
  await expect(page).toHaveURL(/\/asset\/hosts$/)
  expect(connectionRequests).toEqual(['/api/v1/asset/terminal/1/ticket', '/api/v1/hosts/2/desktop/sessions'])
})
