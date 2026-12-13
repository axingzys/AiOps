import { expect, test, type Page } from '@playwright/test'
import { seedReadOnlySession } from './support/api-mock'
import { assertNoHorizontalOverflow, assertNotObscured, assertWithinViewport } from './support/quality-gates'

const pages = [
  ['/monitor/domain', '可用性监控'],
  ['/monitor/hosts', '主机监控'],
  ['/monitor/databases', '中间件监控'],
  ['/monitor/alert-channels', '告警通道配置'],
  ['/monitor/alert-receivers', '告警接收人'],
  ['/monitor/host-alert-rules', '主机告警'],
  ['/monitor/file-backups', '文件备份监控'],
  ['/monitor/application-logs', '日志监控'],
  ['/monitor/alert-logs', '告警日志'],
  ['/monitor/network-devices', '网络设备监控'],
] as const

const monitor = '/api/v1/plugins/monitor'
const availability = monitor + '/availability'
const logs = monitor + '/application-logs'
const alerts = monitor + '/alerts/logs'
const source = {
  id: 42, name: '应用日志', application: '订单服务', hostId: 1, enabled: true,
  collectorMode: 'agent', lastIngestedAt: '2026-11-29T06:10:15Z',
}

async function mockMonitorPages(page: Page, admin = true) {
  await seedReadOnlySession(page)
  const sent: unknown[] = []
  const items = [
    { source: { ...source }, hostIp: '192.0.2.1', hostName: '日志主机',
      health: 'healthy', canEdit: true, ruleCount: 2, firingCount: 0 },
    { source: { ...source, id: 43, application: '只读应用' }, hostIp: '192.0.2.2', hostName: '其他主机',
      health: 'healthy', canEdit: false, ruleCount: 0, firingCount: 0 },
  ]
  const fixtures: Record<string, unknown> = {
    '/api/v1/profile': { id: 1, username: 'monitor-tester', roles: [{ code: admin ? 'admin' : 'viewer' }] },
    '/api/v1/permissions/current': {
      codes: ['asset_permission', 'database:instance:view', 'database:diagnosis:view', 'network_device_monitoring',
        ...(admin ? ['platform:permissions:manage'] : [])],
      navigation: [...pages.map(([path]) => path), '/asset/permissions'],
    },
    '/api/v1/menus/user': [...pages, ['/asset/permissions', '权限配置']].map(([path, name], index) => ({
      ID: index + 1, name, path, visible: 1, status: 1,
    })),
    '/api/v1/system/config/security': { mfaEnforced: false },
    '/api/v1/mfa/status': { isEnabled: true },
    '/api/v1/asset-groups/tree': [],
    '/api/v1/asset-permissions': { list: [], total: 0 },
    '/api/v1/network-device-monitoring': [],
    '/api/v1/databases/monitoring': [],
    [availability]: {
      list: [
        { id: 1, name: '公开服务', target: 'https://example.test', type: 'http', status: 'normal',
          location: 'OpsHub 服务端', enabled: true, canEdit: true, bars: [], stats: { uptime: 100 } },
        { id: 2, name: '暂停服务', target: 'https://paused.example.test', type: 'http', status: 'paused',
          location: 'OpsHub 服务端', enabled: false, canEdit: false, bars: [], stats: {} },
      ], total: 2,
    },
    [availability + '/options']: { admin, channels: [], credentials: [] },
    [availability + '/groups']: [],
    [availability + '/nodes']: [],
    [availability + '/status-pages']: [],
    [logs]: { list: items, total: items.length },
    [logs + '/options']: { hosts: [], channels: [] },
    [monitor + '/alerts/channels']: [],
    [monitor + '/alerts/receivers']: [],
    [monitor + '/hosts/assignable']: [],
    [monitor + '/host-alert-rules']: [],
    [monitor + '/host-alert-rules/templates']: [],
    [monitor + '/file-backups/ssh-hosts']: [],
  }
  await page.route('**/api/**', route => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    if (path === logs + '/42/state' && request.method() === 'POST') {
      const body = request.postDataJSON() as { enabled: boolean }
      sent.push(body)
      items[0].source.enabled = body.enabled
      return route.fulfill({ json: { code: 0, data: { source: items[0].source, changed: true } } })
    }
    if (request.method() !== 'GET') {
      return route.fulfill({ status: 405, json: { code: 405, message: 'Unexpected mutation' } })
    }
    return route.fulfill({ json: { code: 0, data: fixtures[path] ?? { list: [], items: [], total: 0 } } })
  })
  return sent
}

test('监控子页的公共页头和表格样式与资产管理对齐', async ({ page }) => {
  await mockMonitorPages(page)
  await page.goto('/asset/permissions')
  const reference = await page.locator('.asset-page-header').boundingBox()
  expect(reference).not.toBeNull()
  for (const [path, title] of pages) {
    await test.step(title, async () => {
      await page.goto(path)
      const header = page.locator('.asset-page-header')
      await expect(header.getByRole('heading', { name: title, exact: true })).toHaveCSS('font-size', '20px')
      const box = await header.boundingBox()
      expect({ x: box?.x, y: box?.y }).toEqual({ x: reference?.x, y: reference?.y })
      await assertWithinViewport(header)
      await expect(page.locator('.asset-list-table:visible').first()).toHaveCSS('font-size', '14px')
      await assertNoHorizontalOverflow(page)
    })
  }
})

test('可用性监控状态筛选保留，集中后的管理入口可用', async ({ page }) => {
  await mockMonitorPages(page)
  await page.goto('/monitor/domain')
  const panel = page.getByRole('region', { name: '可用性监控列表' })
  await expect(panel.getByText('公开服务', { exact: true })).toBeVisible()
  await panel.getByRole('button', { name: /暂停\s*1/ }).click()
  await expect(panel.getByText('暂停服务', { exact: true })).toBeVisible()
  await expect(panel.getByText('公开服务', { exact: true })).toHaveCount(0)
  await page.getByRole('button', { name: '更多管理' }).click()
  const menu = page.getByRole('menu')
  await expect(menu.getByRole('menuitem', { name: '导出配置' })).toBeVisible()
  await expect(menu.getByRole('menuitem', { name: '保留策略' })).toBeVisible()
  await menu.getByRole('menuitem', { name: '探测节点' }).press('Enter')
  await expect(page.getByRole('dialog', { name: '探测节点' })).toBeVisible()
})

test('可用性监控的管理菜单保留管理员权限区分', async ({ page }) => {
  await mockMonitorPages(page, false)
  await page.goto('/monitor/domain')
  await page.getByRole('button', { name: '更多管理' }).click()
  await expect(page.getByRole('menuitem', { name: '探测节点' })).toBeVisible()
  await expect(page.getByRole('menuitem', { name: '状态页' })).toHaveCount(0)
  await expect(page.getByRole('menuitem', { name: '保留策略' })).toHaveCount(0)
})

test('日志源最近上报时间可见，更多菜单保留启停和删除确认', async ({ page }) => {
  await page.setViewportSize({ width: 1366, height: 900 })
  const sent = await mockMonitorPages(page)
  await page.goto('/monitor/application-logs')
  const row = page.getByRole('row').filter({ hasText: source.application })
  await expect(row.getByRole('button', { name: '查看', exact: true })).toBeVisible()
  await expect(row.getByRole('button', { name: '编辑', exact: true })).toBeVisible()
  await assertNotObscured(row.getByText(/14:10:15/))
  const readonly = page.getByRole('row').filter({ hasText: '只读应用' })
  await expect(readonly.getByRole('button', { name: '查看', exact: true })).toBeVisible()
  await expect(readonly.getByRole('button', { name: /编辑|更多/ })).toHaveCount(0)
  const more = row.getByRole('button', { name: '更多日志源操作 订单服务' })
  await more.click()
  await page.getByRole('menuitem', { name: '暂停', exact: true }).click()
  await expect(row.getByText('已暂停', { exact: true })).toBeVisible()
  expect(sent).toEqual([{ enabled: false }])
  await more.click()
  await expect(page.getByRole('menuitem', { name: '启动', exact: true })).toBeVisible()
  await page.getByRole('menuitem', { name: '删除', exact: true }).click()
  await page.getByRole('dialog', { name: '删除日志源' }).getByRole('button', { name: '取消' }).click()
  expect(sent).toHaveLength(1)
})

test('告警日志展开 Kubernetes 条件后保留筛选并支持统一重置', async ({ page }) => {
  await mockMonitorPages(page)
  await page.goto('/monitor/alert-logs')
  const toggle = page.getByRole('button', { name: /高级筛选/ })
  const namespace = page.getByRole('textbox', { name: '命名空间' })
  await expect(toggle).toHaveAttribute('aria-expanded', 'false')
  await expect(namespace).toBeHidden()
  await toggle.click()
  await expect(namespace).toBeVisible()
  const filtered = page.waitForRequest(request => {
    const url = new URL(request.url())
    return url.pathname === alerts && url.searchParams.get('namespace') === 'example'
  })
  await namespace.fill('example')
  await namespace.press('Tab')
  expect(new URL((await filtered).url()).searchParams.get('resourceCategory')).toBe('kubernetes')
  await toggle.click()
  await expect(toggle).toHaveText('高级筛选（1）')
  await page.getByRole('button', { name: '重置' }).click()
  await expect(toggle).toHaveText('高级筛选')
  await toggle.click()
  await expect(namespace).toHaveValue('')
})
