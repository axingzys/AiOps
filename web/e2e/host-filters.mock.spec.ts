import { expect, test, type Page } from '@playwright/test'
import { mockUser } from './fixtures/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'

const hosts = Array.from({ length: 24 }, (_, index) => ({
  id: index + 1,
  name: `fixture-host-${index + 1}`,
  ip: `192.0.2.${index + 1}`,
  groupId: index === 0 ? 3 : index < 12 ? 1 : index === 23 ? 0 : 2,
  type: 'self',
  userPermissions: 127,
  machineType: index % 3 === 0 ? 'physical' : 'virtual',
  osType: index % 8 === 0 ? 'windows' : 'linux',
  port: 22,
  managementMode: 'ssh',
  status: 1,
  collectStatus: 'online',
  tags: [],
}))

async function openHosts(page: Page) {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  const requests: URLSearchParams[] = []
  await page.route('**/api/v1/**', async route => {
    const url = new URL(route.request().url())
    const path = url.pathname
    const params = url.searchParams
    const success = (data: unknown) => route.fulfill({ json: { code: 0, data } })
    if (route.request().method() !== 'GET') throw new Error(`Unexpected write: ${path}`)
    if (path === '/api/v1/profile') return success({ ...mockUser, roles: [{ code: 'admin' }] })
    if (path === '/api/v1/permissions/current') return success({ codes: ['host-management', 'business-group'], navigation: ['/asset/hosts'] })
    if (path === '/api/v1/menus/user') return success([
      { ID: 100, name: '资产管理', path: '/asset', icon: 'Monitor', status: 1, visible: 1, children: [
        { ID: 101, parentId: 100, name: '主机管理', path: '/asset/hosts', status: 1, visible: 1 },
      ] },
    ])
    if (path === '/api/v1/hosts') {
      requests.push(params)
      const groupId = Number(params.get('groupId'))
      const groupScope = params.get('groupScope')
      const groupIds = groupId === 1 && groupScope !== 'direct' ? [1, 3] : [groupId]
      const scoped = hosts.filter(host =>
        (groupScope === 'ungrouped' ? !host.groupId : !groupId || groupIds.includes(host.groupId))
        && (!params.has('keyword') || host.name.includes(params.get('keyword')!)))
      const list = scoped.filter(host => (!params.has('machineType') || host.machineType === params.get('machineType'))
        && (!params.has('osType') || host.osType === params.get('osType')))
      const start = (Number(params.get('page') || 1) - 1) * Number(params.get('pageSize') || 20)
      return success({
        list: list.slice(start, start + Number(params.get('pageSize') || 20)), total: list.length,
        facets: {
          all: scoped.length, unknown: 0,
          physical: scoped.filter(host => host.machineType === 'physical').length,
          virtual: scoped.filter(host => host.machineType === 'virtual').length,
          linux: scoped.filter(host => host.osType === 'linux').length,
          windows: scoped.filter(host => host.osType === 'windows').length,
        },
      })
    }
    if (path === '/api/v1/hosts/resource-summaries') return success({ list: [] })
    if (path === '/api/v1/hosts/perspectives') return success({
      topology: { totalHosts: 24, hypervisorCount: 0, boundVmCount: 0, unboundVmCount: 0, standalonePhysicalCount: 8, hypervisors: [] },
      sites: { directHostCount: 24, gateways: [] },
      tags: { taggedHostCount: 0, untaggedHostCount: 24, items: [] },
    })
    if (path === '/api/v1/site-gateways/options') return success([])
    if (path.startsWith('/api/v1/host-inspection-')) return success({ list: [], total: 0 })
    if (path === '/api/v1/asset-groups/navigation') return success({
      hostCount: 24,
      ungroupedHostCount: 1,
      canManageGroups: true,
      groups: [
        {
          id: 1, parentId: 0, name: '测试分组', hostCount: 12, directHostCount: 11,
          children: [{ id: 3, parentId: 1, name: '测试子组', hostCount: 1, directHostCount: 1 }],
        },
        { id: 2, parentId: 0, name: '其他分组', hostCount: 11, directHostCount: 11 },
      ],
    })
    if (['/api/v1/credentials/all', '/api/v1/cloud-accounts/all'].includes(path)) return success([])
    if (path.startsWith('/api/v1/asset-permissions/')) return success({ permissions: 1 })
    return route.fallback()
  })
  await page.goto('/asset/hosts')
  await expect(page.locator('.hostname-clickable')).toHaveCount(20)
  return { api, requests, lastRequest: () => requests.at(-1)! }
}

test('系统标签紧邻虚拟机，切换时清除其他分类并重置分页', async ({ page }, testInfo) => {
  const { api, lastRequest } = await openHosts(page)
  const tabs = page.getByRole('tablist', { name: '按资源形态或操作系统筛选' })
  await expect(tabs.getByRole('tab')).toHaveText(['全部24', '物理机8', '虚拟机16', 'Linux21', 'Windows3', '待识别0'])
  await page.locator('.pagination-wrapper .btn-next').click()
  await expect.poll(() => lastRequest().get('page')).toBe('2')
  await tabs.getByRole('tab', { name: '虚拟机' }).click()
  await expect.poll(() => lastRequest().get('machineType')).toBe('virtual')
  expect(lastRequest().get('page')).toBe('1')
  await tabs.getByRole('tab', { name: 'Windows' }).click()
  await expect.poll(() => lastRequest().get('osType')).toBe('windows')
  expect(lastRequest().has('machineType')).toBe(false)
  await expect(page.locator('.hostname-clickable')).toHaveText(['fixture-host-1', 'fixture-host-9', 'fixture-host-17'])
  await expect(tabs.getByRole('tab', { selected: true })).toContainText('Windows')
  const linux = tabs.getByRole('tab', { name: 'Linux' })
  await linux.focus()
  await linux.press('Enter')
  await expect.poll(() => lastRequest().get('osType')).toBe('linux')
  await expect(page.locator('.hostname-clickable')).toHaveCount(20)
  await page.locator('.pagination-wrapper .btn-next').click()
  await expect.poll(() => lastRequest().get('page')).toBe('2')
  expect(lastRequest().get('osType')).toBe('linux')
  await expect(page.locator('.hostname-clickable')).toHaveCount(1)
  await tabs.getByRole('tab', { name: '物理机' }).click()
  await expect.poll(() => lastRequest().get('machineType')).toBe('physical')
  expect(lastRequest().has('osType')).toBe(false)
  await tabs.getByRole('tab', { name: '全部' }).click()
  await expect.poll(() => lastRequest().has('machineType') || lastRequest().has('osType')).toBe(false)
  await expect(page.locator('.hostname-clickable')).toHaveCount(20)
  await tabs.screenshot({ path: testInfo.outputPath('host-os-filter-tabs.png'), animations: 'disabled' })
  await page.screenshot({ path: testInfo.outputPath('host-os-filters.png'), fullPage: true, animations: 'disabled' })
  api.assertSafeAndHandled()
})

test('系统筛选保留分组和搜索，重置后恢复全部主机', async ({ page }) => {
  const { api, lastRequest } = await openHosts(page)
  const expandGroups = page.getByRole('button', { name: '展开资产分组' })
  if (await expandGroups.isVisible()) await expandGroups.click()
  const groups = page.locator('.asset-group-navigation')
  await groups.getByText('测试分组', { exact: true }).click()
  await expect.poll(() => lastRequest().get('groupId')).toBe('1')
  await page.getByRole('tab', { name: 'Windows' }).click()
  await expect.poll(() => lastRequest().get('osType')).toBe('windows')
  expect(lastRequest().get('groupId')).toBe('1')
  await expect(page.locator('.hostname-clickable')).toHaveCount(2)
  await page.getByPlaceholder('搜索主机名/IP/标签...').fill('fixture-host-9')
  await expect.poll(() => lastRequest().get('keyword')).toBe('fixture-host-9')
  expect(lastRequest().get('osType')).toBe('windows')
  await expect(page.locator('.hostname-clickable')).toHaveText(['fixture-host-9'])
  await page.getByRole('button', { name: '重置', exact: true }).click()
  await expect.poll(() => lastRequest().has('osType') || lastRequest().has('groupId') || lastRequest().has('keyword')).toBe(false)
  await expect(page.getByRole('tablist', { name: '按资源形态或操作系统筛选' }).getByRole('tab', { selected: true })).toContainText('全部')
  await expect(page.locator('.hostname-clickable')).toHaveCount(20)
  api.assertSafeAndHandled()
})

test('分组导航提供本组和未分组，筛选后保留分组统计', async ({ page }) => {
  const { api, lastRequest } = await openHosts(page)
  const expandGroups = page.getByRole('button', { name: '展开资产分组' })
  if (await expandGroups.isVisible()) await expandGroups.click()
  const groups = page.locator('.asset-group-navigation')
  const parent = groups.locator('.asset-group-node').filter({ hasText: '测试分组' })
  await parent.click()
  await expect(page.locator('.asset-group-results')).toHaveText('12 台主机')
  await page.getByText('仅本组', { exact: true }).click()
  await expect.poll(() => lastRequest().get('groupScope')).toBe('direct')
  await expect(page.locator('.asset-group-results')).toHaveText('11 台主机')
  await expect(parent).toHaveText('测试分组12')
  await groups.getByRole('textbox', { name: '搜索资产分组' }).fill('测试子组')
  await expect(groups.getByText('测试子组', { exact: true })).toBeVisible()
  await groups.getByText('测试子组', { exact: true }).click()
  await expect(page.locator('.asset-group-path')).toHaveText('测试分组 / 测试子组')
  await expect(page.locator('.hostname-clickable')).toHaveText(['fixture-host-1'])
  await groups.getByText('未分组', { exact: true }).click()
  await expect.poll(() => lastRequest().get('groupScope')).toBe('ungrouped')
  await expect(page.locator('.hostname-clickable')).toHaveText(['fixture-host-24'])
  api.assertSafeAndHandled()
})

test('分组更多操作按钮不被数量徽章遮挡，真实点击可展开并保持菜单', async ({ page }) => {
  const { api } = await openHosts(page)
  const expandGroups = page.getByRole('button', { name: '展开资产分组' })
  if (await expandGroups.isVisible()) await expandGroups.click()
  const groups = page.locator('.asset-group-navigation')
  const rowContent = groups.locator('.el-tree-node__content').filter({ hasText: '其他分组' }).first()
  await rowContent.hover()

  const moreBtn = groups.locator('button[aria-label="其他分组 更多操作"]')
  await expect(moreBtn).toBeVisible()
  const topHit = await moreBtn.evaluate(el => {
    const rect = el.getBoundingClientRect()
    const top = document.elementsFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2)[0]
    return {
      isInsideMoreBtn: Boolean(top && (top === el || el.contains(top))),
      topClass: top && typeof (top as HTMLElement).className === 'string' ? (top as HTMLElement).className : '',
    }
  })
  expect(topHit.isInsideMoreBtn).toBe(true)

  const box = await moreBtn.boundingBox()
  expect(box).toBeTruthy()
  await page.mouse.click(box!.x + box!.width / 2, box!.y + box!.height / 2)

  const editItem = page.locator('.el-dropdown__popper:visible .el-dropdown-menu__item', { hasText: '编辑分组' })
  await expect(editItem).toBeVisible()

  await page.mouse.move(700, 400)
  await expect(editItem).toBeVisible()
  await expect(groups.locator('.asset-group-node.is-menu-open')).toHaveCount(1)

  await editItem.click()
  await expect(page.getByRole('dialog')).toBeVisible()
  api.assertSafeAndHandled()
})
