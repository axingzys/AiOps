import { test, expect, type Page } from '@playwright/test'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'
import { mockMenus } from './fixtures/kubernetes'
const base = '/api/v1/plugins/kubernetes'
async function install(page: Page, options: { denied?: boolean; actions?: string[] } = {}) {
  await seedReadOnlySession(page); const fallback = new WorkbenchApiMock(); await fallback.install(page)
  const writes: string[] = []
  await page.route('**/api/v1/menus/user', route => route.fulfill({ json: { code: 0, data: [{ ...mockMenus[0], children: [...mockMenus[0]!.children, { ID: 110, name: '命名空间', path: '/kubernetes/namespaces', parentId: 100, icon: 'FolderOpened', status: 1, visible: 1 }] }] } }))
  await page.route('**/api/v1/plugins/kubernetes/**', async route => {
    const req = route.request(), url = new URL(req.url()), path = url.pathname
    const success = (data: unknown) => route.fulfill({ json: { code: 0, data } })
    if (req.method() !== 'GET') { writes.push(`${req.method()} ${path}`); await route.fulfill({ status: 403, json: { code: 403, message: '只读测试禁止写入' } }); return }
    if (path === `${base}/clusters/4/access`) {
      if (options.denied) return route.fulfill({ status: 403, json: { code: 403, message: '当前账号授权已撤销' } })
      return success({ clusterId: 4, userId: 1, platformAdmin: false, credentialReady: true, allNamespaces: false, namespaces: ['apps'], clusterActions: options.actions || ['nodes.view', 'namespaces.view'], namespaceActions: { apps: ['workloads.view', 'pods.view'] }, grants: [], warnings: [] })
    }
    if (path === `${base}/resources/nodes`) return success([{ name: 'worker-one', status: 'Ready', roles: 'worker', version: 'v1.31.0', internalIP: '10.0.0.3', cpuCapacity: '4', memoryCapacity: '8Gi', cpuUsed: 20, memoryUsed: 1073741824, podCount: 2, podCapacity: 110, labels: { pool: 'apps' }, taints: [], taintCount: 0, schedulable: true, createdAt: '2026-01-01T00:00:00Z' }])
    if (path === `${base}/resources/namespaces`) return success([{ name: 'apps', status: 'Active', labels: { team: 'apps' }, createdAt: '2026-01-01T00:00:00Z' }])
    if (path === `${base}/resources/yaml`) { const kind = url.searchParams.get('kind'), name = url.searchParams.get('name'); return success({ yaml: `apiVersion: v1\nkind: ${kind}\nmetadata:\n  name: ${name}\n  uid: mock-uid\n  resourceVersion: '1'\n`, uid: 'mock-uid', resourceVersion: '1' }) }
    await route.fallback()
  })
  return { writes, assertHandled: () => fallback.assertSafeAndHandled() }
}
async function checkYamlReadOnly(page: Page) {
  const dialog = page.locator('.resource-yaml-dialog'); await expect(dialog).toBeVisible(); await expect(dialog.getByRole('button', { name: '复制', exact: true })).toBeEnabled()
  const edit = dialog.getByRole('radio', { name: '编辑', exact: true }); if (await edit.count()) await expect(edit).toBeDisabled()
  for (const name of ['保存', '预检查']) { const button = dialog.getByRole('button', { name, exact: true }); for (const item of await button.all()) await expect(item).toBeDisabled() }
}
test.afterEach(async ({ page }) => { await page.goto('about:blank') })
test('节点只读权限隐藏修改与终端入口，YAML保持可读', async ({ page }) => {
  const fixture = await install(page); await page.goto('/kubernetes/nodes')
  await expect(page.getByText('worker-one', { exact: true }).first()).toBeVisible()
  await page.locator('.el-table__body-wrapper .action-btn').first().click()
  await expect(page.getByRole('menuitem', { name: 'YAML', exact: true })).toBeVisible()
  for (const name of ['Shell', '节点排空', '设为不可调度', '设为可调度', '删除']) await expect(page.getByRole('menuitem', { name, exact: true })).toHaveCount(0)
  await page.getByRole('menuitem', { name: 'YAML', exact: true }).click(); await checkYamlReadOnly(page)
  expect(fixture.writes).toHaveLength(0); fixture.assertHandled()
})
test('命名空间只读隐藏创建、修改和删除，允许查看YAML', async ({ page }) => {
  const fixture = await install(page); await page.goto('/kubernetes/namespaces')
  await expect(page.getByRole('button', { name: '我的权限', exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: '新建命名空间', exact: true })).toHaveCount(0)
  await page.locator('.el-table__body-wrapper .action-btn').first().click()
  await expect(page.getByRole('menuitem', { name: '修改', exact: true })).toHaveCount(0); await expect(page.getByRole('menuitem', { name: '删除', exact: true })).toHaveCount(0)
  await page.getByRole('menuitem', { name: 'YAML', exact: true }).click(); await checkYamlReadOnly(page)
  expect(fixture.writes).toHaveLength(0); fixture.assertHandled()
})
test('权限加载失败时节点操作保持关闭并显示原因', async ({ page }) => {
  const fixture = await install(page, { denied: true }); await page.goto('/kubernetes/nodes')
  await expect(page.getByText('权限加载失败：当前账号授权已撤销', { exact: true })).toBeVisible()
  await expect(page.locator('.el-table__body-wrapper .action-btn')).toHaveCount(0)
  for (const name of ['Shell', '节点排空', '设为不可调度', '设为可调度', '删除', 'YAML']) await expect(page.getByRole('menuitem', { name, exact: true })).toHaveCount(0)
  expect(fixture.writes).toHaveLength(0); fixture.assertHandled()
})
