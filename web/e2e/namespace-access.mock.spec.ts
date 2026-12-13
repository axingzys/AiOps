import { test, expect, type Page, type Route } from '@playwright/test'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'
import { mockMenus, mockUser } from './fixtures/kubernetes'

const base = '/api/v1/plugins/kubernetes/clusters/4/namespace-access'
const id = '5f075026-cc92-4a31-931b-658eb0810caf'
const operation = '6cc6fb1c-8e28-4a82-a056-672432b35e14'
const inheritedNotice = '此集群向所有已认证用户开放 Kuboard 监控入口，用户将继承 kuboard / http:metrics-scraper:8000 的只读服务代理权限。'
const inheritedCamelKNotice = '此集群向所有已认证用户开放 Camel K 公共 Kamelet 目录，用户将继承 camel-k 中 Kamelet 的 get/list/watch 只读权限。撤销本条授权不会移除这项公共权限。'
async function respond(route: Route, data: unknown, status = 200) { await route.fulfill({ status, json: { code: 0, data } }) }

async function installAccessMock(page: Page, admin = true) {
  await seedReadOnlySession(page)
  const fallback = new WorkbenchApiMock()
  await fallback.install(page)
  let grant: Record<string, any> | undefined
  const requests: Array<{ method: string; path: string; body: any }> = []
  await page.route('**/api/v1/**', async route => {
    const request = route.request(), path = new URL(request.url()).pathname, method = request.method()
    if (path === '/api/v1/permissions/current') {
      await respond(route, { codes: admin ? ['kubernetes:member:manage'] : [], navigation: ['/kubernetes/access'] })
      return
    }
    if (path === '/api/v1/profile') { await respond(route, { ...mockUser, username: admin ? 'admin' : mockUser.username, roles: admin ? [{ code: 'admin', name: '管理员' }] : mockUser.roles }); return }
    if (path === '/api/v1/menus/user') { await respond(route, [{ ...mockMenus[0], children: [...mockMenus[0]!.children, { ID: 102, name: '访问控制', path: '/kubernetes/access', parentId: 100, icon: 'Lock', status: 1, visible: 1 }] }]); return }
    if (path === '/api/v1/plugins/kubernetes/clusters/4/access') { await respond(route, { clusterId: 4, userId: 1, platformAdmin: false, credentialReady: true, allNamespaces: false, namespaces: [], clusterActions: [], namespaceActions: {}, grants: [], warnings: [] }); return }
    if (path === '/api/v1/plugins/kubernetes/resources/namespaces') { await respond(route, [{ name: 'ids-service-dev', status: 'Active' }]); return }
    if (/\/resources\/(serviceaccounts|roles|rolebindings|clusterroles|clusterrolebindings)$/.test(path) || path === '/api/v1/plugins/kubernetes/roles/cluster') { await respond(route, []); return }
    if (path === `${base}/options`) { await respond(route, { roles: ['view', 'edit', 'admin'].map(name => ({ name, available: true, rules: [{ apiGroups: [''], resources: ['pods'], verbs: ['get', 'list', 'watch'] }] })), notices: [inheritedNotice, inheritedCamelKNotice] }); return }
    if (path.startsWith(base)) {
      expect(request.headers().authorization).toBe('Bearer e2e-read-only-token')
      const body = method === 'POST' ? request.postDataJSON() : undefined
      requests.push({ method, path, body })
      if (path === base && method === 'GET') { await respond(route, { items: grant ? [grant] : [], total: grant ? 1 : 0 }); return }
      if (path === base && method === 'POST') {
        grant = { id, clusterId: 4, ...body, state: 'issuing', operationId: operation, createdBy: 1, creatorName: 'admin', createdAt: '2026-10-04T00:00:00Z', canDownload: false, canManage: false, canRetry: false, canDelete: false }
        await respond(route, grant, 202); return
      }
      if (path === `${base}/${id}` && method === 'GET') { await respond(route, grant); return }
      if (path === `${base}/${id}` && method === 'DELETE') { expect(grant?.canDelete).toBe(true); grant = undefined; await respond(route, null); return }
      if (path === `${base}/${id}/download`) {
        expect(grant?.canDownload).toBe(true)
        await route.fulfill({ status: 200, headers: { 'Content-Type': 'application/yaml', 'Content-Disposition': 'attachment; filename="laiying-kubeconfig.yaml"', 'Cache-Control': 'no-store' }, body: 'apiVersion: v1\nkind: Config\ncurrent-context: laiying@ids-service-dev\n' }); return
      }
      if (path === `${base}/${id}/update`) { grant = { ...grant, roleName: body.roleName, state: 'updating', canDownload: false, canManage: false }; await respond(route, grant, 202); return }
      if (path === `${base}/${id}/revoke`) { grant = { ...grant, state: 'revoked', canDownload: false, canManage: false, canDelete: true, revokedAt: '2026-10-04T01:00:00Z' }; await respond(route, grant, 202); return }
      if (path === `${base}/${id}/audits`) { await respond(route, { items: [{ id: 1, actorId: 1, action: 'create', roleName: 'view', createdAt: '2026-10-04T00:00:00Z' }] }); return }
      throw new Error(`Unhandled namespace access API ${method} ${path}`)
    }
    await route.fallback()
  })
  return {
    activate: () => { grant = { ...grant, state: 'active', canDownload: true, canManage: true, canDelete: false, expiresAt: '2027-01-02T00:00:00Z' } },
    fail: () => { grant = { ...grant, state: 'failed', canDownload: false, canManage: true, canRetry: true, canDelete: true, errorMessage: '授权执行失败，本记录的授权绑定已清理' } },
    requests,
    assertHandled: () => fallback.assertSafeAndHandled(),
  }
}

test.afterEach(async ({ page }) => { await page.goto('about:blank') })

test('管理员创建命名空间授权、验权后下载、修改权限和撤销', async ({ page }, testInfo) => {
  const fixture = await installAccessMock(page)
  await page.goto('/kubernetes/access?tab=credentials')
  await page.getByRole('button', { name: '新增用户授权', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '新增用户授权', exact: true })
  await dialog.getByPlaceholder('例如 laiying').fill('laiying')
  await dialog.locator('.el-select').first().click()
  await page.getByRole('option', { name: 'ids-service-dev', exact: true }).click()
  await expect(dialog.getByText('90 天', { exact: true })).toBeVisible()
  await expect(dialog.getByText('只读', { exact: true })).toBeVisible()
  await expect(dialog.getByText(inheritedNotice, { exact: true })).toBeVisible()
  await expect(dialog.getByText(inheritedCamelKNotice, { exact: true })).toBeVisible()
  await page.screenshot({ path: testInfo.outputPath('namespace-access-create.png'), fullPage: true })
  await dialog.getByRole('button', { name: '创建授权并生成配置', exact: true }).click()
  await expect(dialog).not.toBeVisible()
  await expect(page.getByRole('button', { name: '下载', exact: true })).toBeDisabled()
  fixture.activate()
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(page.getByRole('button', { name: '下载', exact: true })).toBeEnabled()
  const downloadPromise = page.waitForEvent('download')
  await page.getByRole('button', { name: '下载', exact: true }).click()
  const downloadNotice = page.getByRole('dialog', { name: '下载配置的公共权限', exact: true })
  await expect(downloadNotice).toContainText(inheritedNotice)
  await expect(downloadNotice).toContainText(inheritedCamelKNotice)
  await expect(downloadNotice.locator('.el-message-box__message')).toHaveCSS('white-space', 'pre-line')
  const noticeBounds = await downloadNotice.boundingBox()
  expect(noticeBounds).not.toBeNull()
  expect(noticeBounds!.x).toBeGreaterThanOrEqual(0)
  expect(noticeBounds!.x + noticeBounds!.width).toBeLessThanOrEqual(page.viewportSize()!.width)
  expect(fixture.requests.some(request => request.path.endsWith('/download'))).toBe(false)
  await page.screenshot({ path: testInfo.outputPath('namespace-access-download-notice.png'), fullPage: true, animations: 'disabled' })
  await downloadNotice.getByRole('button', { name: '知晓并下载', exact: true }).click()
  expect((await downloadPromise).suggestedFilename()).toBe('laiying-kubeconfig.yaml')
  await page.getByRole('button', { name: '修改权限', exact: true }).click()
  const edit = page.getByRole('dialog', { name: '修改用户权限', exact: true })
  await edit.getByText('编辑', { exact: true }).click()
  await edit.getByRole('button', { name: '保存权限', exact: true }).click()
  await expect(edit).not.toBeVisible()
  await expect(page.getByRole('button', { name: '下载', exact: true })).toBeDisabled()
  fixture.activate()
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(page.getByRole('button', { name: '下载', exact: true })).toBeEnabled()
  await page.screenshot({ path: testInfo.outputPath('namespace-access-active.png'), fullPage: true })
  await page.getByRole('button', { name: '撤销', exact: true }).click()
  await page.getByRole('dialog', { name: '撤销用户授权', exact: true }).getByRole('button', { name: '撤销授权', exact: true }).click()
  await expect(page.getByText('已撤销', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: '下载', exact: true })).toBeDisabled()
  expect(fixture.requests.find(request => request.method === 'POST' && request.path === base)?.body).toMatchObject({ username: 'laiying', namespace: 'ids-service-dev', roleName: 'view', validityDays: 90 })
  expect(fixture.requests.find(request => request.path.endsWith('/update'))?.body.roleName).toBe('edit')
  fixture.assertHandled()
})

test('普通平台用户看不到用户授权入口', async ({ page }) => {
  const fixture = await installAccessMock(page, false)
  await page.goto('/kubernetes/access?tab=credentials')
  await expect(page.getByRole('tab', { name: '我的权限', exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: '新增用户授权', exact: true })).toHaveCount(0)
  expect(fixture.requests).toHaveLength(0)
  fixture.assertHandled()
})

test('失败授权确认后删除、取消保留，并同步清除状态提示和列表计数', async ({ page }, testInfo) => {
  const fixture = await installAccessMock(page)
  await page.goto('/kubernetes/access?tab=credentials')
  await page.getByRole('button', { name: '新增用户授权', exact: true }).click()
  const create = page.getByRole('dialog', { name: '新增用户授权', exact: true })
  await create.getByPlaceholder('例如 laiying').fill('laiying')
  await create.locator('.el-select').first().click()
  await page.getByRole('option', { name: 'ids-service-dev', exact: true }).click()
  await create.getByRole('button', { name: '创建授权并生成配置', exact: true }).click()
  await expect(create).not.toBeVisible()
  await expect(page.getByRole('button', { name: '删除', exact: true })).toHaveCount(0)
  fixture.fail()
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  const remove = page.getByRole('button', { name: '删除', exact: true })
  await expect(remove).toBeVisible()
  await remove.click()
  const confirm = page.getByRole('dialog', { name: '删除授权记录', exact: true })
  await expect(confirm).toContainText('laiying 在 ids-service-dev')
  await confirm.getByRole('button', { name: '取消', exact: true }).click()
  await expect(confirm).not.toBeVisible()
  expect(fixture.requests.filter(request => request.method === 'DELETE')).toHaveLength(0)
  await expect(remove).toBeVisible()
  await remove.click()
  await page.screenshot({ path: testInfo.outputPath('namespace-access-delete-confirm.png'), fullPage: true })
  await confirm.getByRole('button', { name: '删除记录', exact: true }).click()
  await expect(confirm).not.toBeVisible()
  await expect(remove).toHaveCount(0)
  await expect(page.locator('.latest-content')).toHaveCount(0)
  await expect(page.getByText('暂无用户授权，点击上方「新增用户授权」开通访问', { exact: true })).toBeVisible()
  await expect(page.locator('.user-authorizations-tab .el-pagination__total')).toHaveText('共 0 条')
  expect(fixture.requests.filter(request => request.method === 'DELETE')).toEqual([{ method: 'DELETE', path: `${base}/${id}`, body: undefined }])
  fixture.assertHandled()
})
