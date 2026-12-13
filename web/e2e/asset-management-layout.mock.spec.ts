import { test, expect, type Page } from '@playwright/test'
import { seedReadOnlySession } from './support/api-mock'
import { assertNoHorizontalOverflow, assertWithinViewport } from './support/quality-gates'

const pages = [
  ['/asset/hosts', '主机管理'],
  ['/asset/agents', 'Agent管理'],
  ['/asset/host-inspections', '主机巡检'],
  ['/asset/credentials', '凭据中心'],
  ['/asset/cloud-accounts', '云账号管理'],
  ['/asset/terminal-audit', '会话审计'],
  ['/asset/permissions', '权限配置'],
  ['/asset/databases', '数据库管理'],
  ['/asset/virtualization', '虚拟化平台管理'],
  ['/asset/cloud-billing', '费用管理'],
] as const

const accounts = [
  { id: 1, name: '腾讯云示例', provider: 'tencent', providerText: '腾讯云', status: 1 },
  { id: 2, name: '阿里云示例', provider: 'aliyun', providerText: '阿里云', status: 0 },
]

async function mockAssetPages(page: Page) {
  await seedReadOnlySession(page)
  const entries = [...pages, ['/monitor/databases', '中间件监控'], ['/audit/database-operations', '数据库操作']]
  const fixtures: Record<string, unknown> = {
    '/api/v1/profile': { id: 1, username: 'layout-tester', roles: [{ code: 'admin', name: '管理员' }] },
    '/api/v1/permissions/current': {
      codes: ['platform:administer', 'credential:view', 'business-group', 'cloud-accounts', 'asset_terminal_audit',
        'asset_permission', 'database:instance:view', 'database:diagnosis:view', 'database:audit:view', 'asset:billing:view'],
      navigation: entries.map(([path]) => path),
    },
    '/api/v1/menus/user': [{
      ID: 1, name: '资产管理', path: '/asset', visible: 1, status: 1,
      children: entries.map(([path, name], index) => ({
        ID: index + 2, parentId: 1, name, path, visible: 1, status: 1,
      })),
    }],
    '/api/v1/system/config/security': { mfaEnforced: false },
    '/api/v1/mfa/status': { isEnabled: true },
    '/api/v1/system/config': { basic: { systemName: 'OpsCenter' } },
    '/api/v1/asset-groups/tree': [],
    '/api/v1/asset-groups/navigation': { tree: [], total: 0 },
    '/api/v1/cloud-accounts/all': accounts,
    '/api/v1/cloud-accounts/1/regions': [],
    '/api/v1/databases/ui-permissions': { tabInstances: true, instanceCreate: true, tabDiagnosis: true, tabAudit: true },
    '/api/v1/databases/supported-types': [],
  }
  await page.route('**/api/**', route => {
    const request = route.request()
    if (request.method() !== 'GET') {
      return route.fulfill({ status: 405, json: { code: 405, message: 'Unexpected mutation' } })
    }
    const path = new URL(request.url()).pathname
    const data = fixtures[path] ?? { list: [], items: [], total: 0 }
    return route.fulfill({ json: { code: 0, data } })
  })
}

test('资产管理入口与主机管理的页头对齐并复用字号', async ({ page }) => {
  await mockAssetPages(page)
  let reference: { x: number; y: number; font: string } | undefined
  for (const [path, name] of pages) {
    await test.step(name, async () => {
      await page.goto(path)
      const header = page.locator('.asset-page-header')
      await assertWithinViewport(header)
      const title = header.getByRole('heading', { name, exact: true })
      await expect(title).toHaveCSS('font-size', '20px')
      const measurement = await header.evaluate(element => {
        const { x, y } = element.getBoundingClientRect()
        return { x: Math.round(x), y: Math.round(y), font: getComputedStyle(element.querySelector('h2')!).fontFamily }
      })
      if (!reference) reference = measurement
      expect(measurement).toEqual(reference)
    })
  }

  await page.goto('/asset/groups')
  await expect(page).toHaveURL(/\/asset\/hosts/)
})

test('云账号短列表收口，筛选后可恢复，导入入口按账号状态可用', async ({ page }) => {
  await mockAssetPages(page)
  await page.goto('/asset/cloud-accounts')
  const panel = page.locator('.asset-table-panel')
  await expect(panel.getByText('共 2 个账号')).toBeVisible()
  await expect(panel.getByLabel('Access Key 已脱敏')).toHaveCount(2)
  const bottomGap = await panel.evaluate(container => {
    const lastRow = container.querySelector('.el-table__body tr:last-child')!
    return container.getBoundingClientRect().bottom - lastRow.getBoundingClientRect().bottom
  })
  expect(bottomGap).toBeLessThan(80)
  await assertNoHorizontalOverflow(page)

  const keyword = page.getByRole('textbox', { name: '搜索账号名称' })
  await keyword.fill('无匹配账号')
  await expect(panel.getByText('没有符合筛选条件的云账号')).toBeVisible()
  await page.getByRole('button', { name: '重置', exact: true }).click()
  await expect(panel.getByText('共 2 个账号')).toBeVisible()
  const importAction = (name: string) => panel.getByRole('row').filter({ hasText: name })
    .getByRole('button', { name: '导入主机', exact: true })
  await expect(importAction('阿里云示例')).toBeDisabled()
  await importAction('腾讯云示例').click()
  const dialog = page.getByRole('dialog', { name: '导入云主机' })
  await expect(dialog.getByText('腾讯云示例', { exact: true })).toBeVisible()
  await dialog.getByRole('button', { name: '取消', exact: true }).click()
  await expect(dialog).toBeHidden()
})

test('独立的数据库监控和操作审计保留各自的页头', async ({ page }) => {
  await mockAssetPages(page)
  await page.goto('/monitor/databases?instanceId=9')
  await expect(page.getByRole('heading', { name: '数据库监控', exact: true })).toBeVisible()
  await expect(page.getByRole('link', { name: '返回数据库列表' })).toBeVisible()
  await expect(page.locator('.asset-page-header')).toHaveCount(0)

  await page.goto('/audit/database-operations')
  await expect(page.getByRole('heading', { name: '数据库操作', exact: true })).toBeVisible()
  await expect(page.locator('.asset-page-header')).toHaveCount(0)
})
