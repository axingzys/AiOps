import { test, expect, type Page, type Route } from '@playwright/test'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'
import { mockMenus, mockUser } from './fixtures/kubernetes'
const base = '/api/v1/plugins/kubernetes'
const roles = [
  { name: 'opshub-v2-namespace-viewer', displayName: '命名空间只读', description: '查看业务资源，不含日志、终端和 Secrets。', scope: 'namespace', scopes: ['namespace'], sensitive: false, rules: [{ apiGroups: [''], resources: ['pods'], verbs: ['get', 'list', 'watch'] }] },
  { name: 'opshub-v2-node-viewer', displayName: '节点只读', description: '查看节点，不允许修改。', scope: 'cluster', scopes: ['cluster'], sensitive: false, rules: [{ apiGroups: [''], resources: ['nodes'], verbs: ['get', 'list', 'watch'] }] },
  { name: 'opshub-v2-terminal-operator', displayName: '容器终端', description: '允许进入容器执行命令。', scope: 'namespace', scopes: ['cluster', 'namespace'], sensitive: true, rules: [{ apiGroups: [''], resources: ['pods/exec'], verbs: ['create'] }] },
]
const grant = (id: number, namespace = 'apps', legacy = false) => ({ id, clusterId: 4, userId: 7, username: 'alice', realName: '张三', roleName: legacy ? 'namespace-viewer' : roles[0]!.name, roleNamespace: namespace, roleType: 'Role', scope: 'namespace', createdAt: '2026-10-07T01:00:00Z', legacy, warning: legacy ? '旧角色包含较宽权限，建议核对后迁移。' : '' })
async function respond(route: Route, data: unknown) { await route.fulfill({ json: { code: 0, data } }) }
async function install(page: Page, options: { admin?: boolean; legacy?: boolean; denied?: boolean } = {}) {
  await seedReadOnlySession(page); const fallback = new WorkbenchApiMock(); await fallback.install(page)
  const reads: string[] = [], writes: Array<{ method: string; path: string; body: any }> = []; let grants = options.legacy ? [grant(19, 'apps', true)] : []
  await page.route('**/api/v1/**', async route => {
    const request = route.request(), path = new URL(request.url()).pathname, method = request.method()
    if (path === '/api/v1/permissions/current') {
      await respond(route, { codes: options.admin !== false ? ['kubernetes:member:manage'] : [], navigation: ['/kubernetes/access'] })
      return
    }
    if (path === '/api/v1/profile') { await respond(route, { ...mockUser, roles: options.admin === false ? mockUser.roles : [{ code: 'admin', name: '管理员' }] }); return }
    if (path === '/api/v1/menus/user') { await respond(route, [{ ...mockMenus[0], children: [{ ID: 102, name: '访问控制', path: '/kubernetes/access', parentId: 100, icon: 'Lock', status: 1, visible: 1 }] }]); return }
    if (path.startsWith(base)) reads.push(path)
    if (path === `${base}/resources/namespaces`) { await respond(route, [{ name: 'apps', status: 'Active' }, { name: 'payments', status: 'Active' }]); return }
    if (path === `${base}/clusters/4/members`) { if (options.denied) await route.fulfill({ status: 403, json: { code: 403, message: '成员授权管理仅限管理员' } }); else await respond(route, grants); return }
    if (path === `${base}/members/users`) { await respond(route, { items: [{ id: 7, username: 'alice', realName: '张三' }], total: 1 }); return }
    if (path === `${base}/members/roles`) { await respond(route, roles); return }
    if (path === `${base}/members/grants/19/migration-preview`) { await respond(route, { binding: grants[0], recommendedRoleName: roles[0]!.name, recommendedRole: roles[0], warning: '预览不会修改权限；新旧角色同时存在时权限会叠加。' }); return }
    if (path === `${base}/members/grants` && method === 'POST') { const body = request.postDataJSON(); writes.push({ method, path, body }); const namespaces = body.scope === 'cluster' ? [''] : body.namespaces; const results = namespaces.map((namespace: string, index: number) => { const item = { ...grant(50 + index, namespace), roleName: body.roleName, scope: body.scope }; grants.push(item); return { namespace, success: true, bindingId: item.id } }); await respond(route, { results, succeeded: results.length, failed: 0 }); return }
    if (path.startsWith(`${base}/members/grants/`) && method === 'DELETE') { writes.push({ method, path, body: null }); const id = Number(path.split('/').pop()); grants = grants.filter(item => item.id !== id); await respond(route, null); return }
    if (path === `${base}/clusters/4/access`) { await respond(route, { clusterId: 4, userId: 7, platformAdmin: options.admin !== false, credentialReady: true, allNamespaces: false, namespaces: ['apps'], clusterActions: [], namespaceActions: { apps: ['pods.view', 'workloads.view'] }, grants: [grant(50)], warnings: ['当前权限由集群实际规则计算。'] }); return }
    await route.fallback()
  })
  return { reads, writes, assertHandled: () => fallback.assertSafeAndHandled() }
}
async function openGrant(page: Page, roleName = '命名空间只读') {
  await page.getByRole('button', { name: '新增成员授权', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '新增成员授权', exact: true })
  await dialog.locator('.el-select').nth(0).click(); await page.getByRole('option', { name: '张三 (alice)', exact: true }).click()
  await dialog.locator('.el-select').nth(1).click(); await page.getByRole('option', { name: 'apps', exact: true }).click(); await page.keyboard.press('Escape')
  await dialog.locator('.el-select').nth(2).click(); await page.getByRole('option', { name: roleName, exact: true }).click()
  return dialog
}
test.afterEach(async ({ page }) => { await page.goto('about:blank') })

test('管理员为平台账号授权多个命名空间并可撤销，后台RBAC按需加载', async ({ page }, testInfo) => {
  const fixture = await install(page); await page.goto('/kubernetes/access?clusterId=4&tab=members')
  const dialog = await openGrant(page)
  await dialog.locator('.el-select').nth(1).click(); await page.getByRole('option', { name: 'payments', exact: true }).click(); await page.keyboard.press('Escape')
  await expect(dialog).toContainText('get, list, watch')
  await page.screenshot({ path: testInfo.outputPath('member-grant-form.png'), fullPage: true })
  await dialog.getByRole('button', { name: '确认授权', exact: true }).click(); await expect(dialog).not.toBeVisible()
  await expect(page.getByRole('button', { name: '撤销', exact: true })).toHaveCount(2)
  expect(fixture.writes[0]?.body).toEqual({ clusterId: 4, userId: 7, roleName: roles[0]!.name, scope: 'namespace', namespaces: ['apps', 'payments'] })
  await page.getByRole('button', { name: '撤销', exact: true }).first().click()
  await page.getByRole('dialog', { name: '撤销成员授权', exact: true }).getByRole('button', { name: '撤销授权', exact: true }).click()
  await expect(page.getByRole('button', { name: '撤销', exact: true })).toHaveCount(1)
  expect(fixture.writes.filter(item => item.method === 'DELETE')).toHaveLength(1)
  expect(fixture.reads.some(path => /resources\/(serviceaccounts|roles|rolebindings|clusterroles|clusterrolebindings)$/.test(path))).toBe(false)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1)).toBe(true)
  fixture.assertHandled()
})

test('敏感能力需要单独确认，授权请求仅包含所选角色', async ({ page }) => {
  const fixture = await install(page); await page.goto('/kubernetes/access?clusterId=4&tab=members')
  const dialog = await openGrant(page, '容器终端')
  await expect(dialog).toContainText('pods/exec')
  await expect(dialog.getByRole('button', { name: '确认授权', exact: true })).toBeDisabled()
  await dialog.getByText('我确认单独授予此敏感能力', { exact: true }).click()
  await dialog.getByRole('button', { name: '确认授权', exact: true }).click(); await expect(dialog).not.toBeVisible()
  expect(fixture.writes[0]?.body.roleName).toBe('opshub-v2-terminal-operator'); fixture.assertHandled()
})

test('旧版授权只预览，需显式新增和另行撤销', async ({ page }) => {
  const fixture = await install(page, { legacy: true }); await page.goto('/kubernetes/access?clusterId=4&tab=members')
  await page.getByRole('button', { name: '迁移预览', exact: true }).click()
  const preview = page.getByRole('dialog', { name: '旧版授权迁移预览', exact: true }); await expect(preview).toContainText('命名空间只读'); expect(fixture.writes).toHaveLength(0)
  await preview.getByRole('button', { name: '填写新增授权', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '新增成员授权', exact: true }); await expect(dialog).toContainText('张三 (alice)'); await expect(dialog).toContainText('命名空间只读'); expect(fixture.writes).toHaveLength(0)
  await dialog.getByRole('button', { name: '取消', exact: true }).click(); await expect(page.getByRole('button', { name: '迁移预览', exact: true })).toBeVisible(); fixture.assertHandled()
})

test('普通成员只有我的权限，深链不会请求管理员API或原生RBAC', async ({ page }, testInfo) => {
  const fixture = await install(page, { admin: false }); await page.goto('/kubernetes/access?clusterId=4&tab=members')
  await expect(page.getByRole('tab', { name: '我的权限', exact: true })).toHaveAttribute('aria-selected', 'true')
  await expect(page.getByText('Pod · 查看', { exact: true })).toBeVisible()
  await expect(page.getByRole('tab', { name: '平台成员授权', exact: true })).toHaveCount(0)
  await expect(page.getByRole('tab', { name: '客户端访问凭据', exact: true })).toHaveCount(0)
  expect(fixture.reads.some(path => /\/members|\/resources\//.test(path))).toBe(false)
  await page.screenshot({ path: testInfo.outputPath('my-permissions.png'), fullPage: true })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1)).toBe(true); fixture.assertHandled()
})

test('权限接口拒绝时显示明确原因并且不显示旧成员数据', async ({ page }) => {
  const fixture = await install(page, { denied: true }); await page.goto('/kubernetes/access?clusterId=4&tab=members')
  await expect(page.getByText('成员授权管理仅限管理员', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: '撤销', exact: true })).toHaveCount(0); expect(fixture.writes).toHaveLength(0); fixture.assertHandled()
})

test('指定无权集群不自动切换到其他集群', async ({ page }) => {
  const fixture = await install(page, { admin: false }); await page.goto('/kubernetes/access?clusterId=99&tab=mine')
  await expect(page.getByText('链接指定的集群不存在或当前账号无权访问，请选择可访问的集群。', { exact: true })).toBeVisible()
  expect(fixture.reads.some(path => path.endsWith('/access'))).toBe(false); fixture.assertHandled()
})

test('集群角色按整个集群授权，切换范围后清除不兼容角色', async ({ page }) => {
  const fixture = await install(page); await page.goto('/kubernetes/access?clusterId=4&tab=members')
  const dialog = await openGrant(page)
  await dialog.getByText('整个集群', { exact: true }).click()
  await expect(dialog.getByText('命名空间只读', { exact: true })).toHaveCount(0)
  await dialog.locator('.el-select').nth(1).click(); await page.getByRole('option', { name: '节点只读', exact: true }).click()
  await dialog.getByRole('button', { name: '确认授权', exact: true }).click(); await expect(dialog).not.toBeVisible()
  expect(fixture.writes[0]?.body).toEqual({ clusterId: 4, userId: 7, roleName: roles[1]!.name, scope: 'cluster', namespaces: [] }); fixture.assertHandled()
})
