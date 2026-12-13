import { expect, test, type Page } from '@playwright/test'
import { mockMenus, mockUser } from './fixtures/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'
import { assertNoHorizontalOverflow } from './support/quality-gates'

const base = '/api/v1/plugins/kubernetes'
const readVerbs = ['get', 'list', 'watch']

async function install(page: Page, sensitive = false) {
  await seedReadOnlySession(page)
  const fallback = new WorkbenchApiMock()
  await fallback.install(page)
  const state = { denied: false, writes: [] as string[], logReads: [] as string[] }
  await page.route('**/api/v1/profile', route => route.fulfill({ json: { code: 0, data: { ...mockUser, roles: [{ code: 'viewer' }] } } }))
  await page.route('**/api/v1/menus/user', route => route.fulfill({ json: { code: 0, data: [{ ...mockMenus[0], children: [...mockMenus[0]!.children, { ID: 109, parentId: 100, name: '工作负载', path: '/kubernetes/workloads', icon: 'Platform', status: 1, visible: 1 }] }] } }))
  await page.route('**/api/v1/plugins/kubernetes/**', async route => {
    const req = route.request(), url = new URL(req.url()), path = url.pathname
    const success = (data: unknown) => route.fulfill({ json: { code: 0, data } })
    if (req.method() !== 'GET') {
      state.writes.push(`${req.method()} ${path}`)
      return route.fulfill({ status: 403, json: { code: 403, message: '此浏览器测试不执行资源写入' } })
    }
    if (path === `${base}/clusters/4/access`) {
      if (state.denied) return route.fulfill({ status: 403, json: { code: 403, message: '工作负载授权已撤销' } })
      return success({
        clusterId: 4, userId: 1, platformAdmin: false, credentialReady: true,
        allNamespaces: false, namespaces: ['dev', 'prod'], clusterActions: [],
        namespaceActions: {
          dev: ['workloads.view', 'workloads.create', 'workloads.update', 'workloads.delete', 'pods.view', ...(sensitive ? ['pods.logs', 'pods.exec', 'pods.files', 'logs.query'] : [])],
          prod: ['workloads.view', 'pods.view'],
        },
        namespaceRules: {
          dev: [
            { apiGroups: ['apps'], resources: ['deployments'], verbs: [...readVerbs, 'create', 'patch', 'update', 'delete'] },
            { apiGroups: [''], resources: ['pods'], verbs: readVerbs },
            ...(sensitive ? [
              { apiGroups: [''], resources: ['pods/log'], verbs: ['get'] },
              { apiGroups: [''], resources: ['pods/exec'], verbs: ['create'] },
            ] : []),
          ],
          prod: [
            { apiGroups: ['apps'], resources: ['deployments'], verbs: readVerbs },
            { apiGroups: [''], resources: ['pods'], verbs: readVerbs },
          ],
        },
        grants: [], warnings: [],
      })
    }
    if (path === `${base}/resources/namespaces`) return success(['dev', 'prod'].map(name => ({ name })))
    if (path === `${base}/resources/workloads`) {
      const selected = url.searchParams.get('namespace')
      return success(['dev', 'prod'].filter(ns => !selected || ns === selected).flatMap(namespace => [
        { name: `${namespace}-api`, namespace, type: 'Deployment', readyPods: 1, desiredPods: 1, images: ['nginx'], createdAt: '2026-01-01T00:00:00Z' },
        { name: `${namespace}-pod`, namespace, type: 'Pod', containers: '1/1', podStatus: 'Running', restartCount: 0, images: ['nginx'], createdAt: '2026-01-01T00:00:00Z' },
      ]))
    }
    const pod = path.match(/\/resources\/pods\/(dev|prod)\/([^/]+)$/)
    if (pod) return success({ metadata: { name: pod[2], namespace: pod[1] }, spec: { containers: [{ name: 'api', image: 'nginx' }] }, status: { phase: 'Running', containerStatuses: [{ name: 'api', ready: true, restartCount: 0 }] } })
    if (path === `${base}/resources/pods/logs`) {
      state.logReads.push(url.searchParams.get('namespace') || '')
      return success({ logs: 'explicit dev log-reader fixture' })
    }
    const yaml = path.match(/\/resources\/workloads\/(dev|prod)\/([^/]+)\/yaml$/)
    if (yaml) return success({ items: { apiVersion: 'apps/v1', kind: 'Deployment', metadata: { name: yaml[2], namespace: yaml[1], resourceVersion: '1' }, spec: { replicas: 1, selector: { matchLabels: { app: 'api' } }, template: { metadata: { labels: { app: 'api' } }, spec: { containers: [{ name: 'api', image: 'nginx' }] } } } }, resourceVersion: '1' })
    await route.fallback()
  })
  return { state, assertSafe() { expect(state.writes).toHaveLength(0); fallback.assertSafeAndHandled() } }
}

function actions(page: Page, name: string) {
  return page.locator('.el-table__body-wrapper .el-table__row').filter({ hasText: name }).locator('.compact-actions')
}

async function selectNamespace(page: Page, namespace: string) {
  await page.locator('.namespace-select').click()
  await page.getByRole('option', { name: namespace, exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`namespace=${namespace}`))
}

test.afterEach(async ({ page }) => { await page.goto('about:blank') })

test('同屏 dev 可修改而 prod 只读，默认不开启日志、终端或文件能力', async ({ page }, testInfo) => {
  const fixture = await install(page)
  await page.goto('/kubernetes/workloads?clusterId=4&tab=deployments')
  const dev = actions(page, 'dev-api'), prod = actions(page, 'prod-api')
  await expect(dev.locator('button').nth(1)).toBeEnabled()
  await expect(prod.locator('button').nth(1)).toBeDisabled()
  for (const group of [dev, prod]) {
    await expect(group.getByRole('button', { name: '日志查询', exact: true })).toBeDisabled()
    await expect(group.locator('button').nth(4)).toBeDisabled()
    await expect(group.locator('button').nth(5)).toBeDisabled()
  }
  await dev.getByTitle('更多', { exact: true }).click()
  await expect(page.getByRole('menuitem', { name: '删除', exact: true })).not.toHaveClass(/is-disabled/)
  await page.getByRole('heading', { name: '工作负载', exact: true }).click()
  await expect(page.getByRole('menuitem', { name: '删除', exact: true })).toBeHidden()
  await prod.getByTitle('更多', { exact: true }).click()
  await expect(page.getByRole('menuitem', { name: '删除', exact: true })).toHaveClass(/is-disabled/)
  await page.getByRole('heading', { name: '工作负载', exact: true }).click()
  await assertNoHorizontalOverflow(page)
  await page.screenshot({ path: `node_modules/.cache/playwright/workload-access-${testInfo.project.name}.png`, fullPage: true })
  fixture.assertSafe()
})

test('只读 Pod 默认不提供实时日志、终端与调试', async ({ page }) => {
  const fixture = await install(page)
  await page.goto('/kubernetes/workloads?clusterId=4&namespace=dev&tab=pods')
  const row = actions(page, 'dev-pod')
  await expect(row.locator('button').nth(1)).toBeDisabled()
  await expect(row.getByRole('button', { name: '调试', exact: true })).toBeDisabled()
  await row.getByTitle('更多', { exact: true }).click()
  const menu = page.locator('.workload-action-popper:visible')
  await expect(menu.getByText('api', { exact: true })).toBeVisible()
  for (const label of ['实时日志', '终端', '文件浏览', '日志查询']) await expect(menu.getByText(label, { exact: true })).toHaveCount(0)
  expect(fixture.state.logReads).toHaveLength(0)
  fixture.assertSafe()
})

test('显式授予 dev 日志和终端能力后仅 dev 放开，日志走原生 API', async ({ page }) => {
  const fixture = await install(page, true)
  await page.goto('/kubernetes/workloads?clusterId=4&tab=pods')
  const dev = actions(page, 'dev-pod'), prod = actions(page, 'prod-pod')
  await expect(dev.locator('button').nth(1)).toBeEnabled()
  await expect(dev.getByRole('button', { name: '日志查询', exact: true })).toBeEnabled()
  await expect(dev.getByRole('button', { name: '调试', exact: true })).toBeDisabled()
  await expect(prod.locator('button').nth(1)).toBeDisabled()
  await expect(prod.getByRole('button', { name: '日志查询', exact: true })).toBeDisabled()
  await dev.getByTitle('更多', { exact: true }).click()
  const menu = page.locator('.workload-action-popper:visible')
  await expect(menu.getByText('终端', { exact: true })).toBeVisible()
  await menu.getByText('实时日志', { exact: true }).click()
  await expect(page.getByText('explicit dev log-reader fixture', { exact: true })).toBeVisible()
  expect(fixture.state.logReads).toEqual(['dev'])
  fixture.assertSafe()
})

test('从 dev 切至 prod 后 YAML 保持可查看且禁止编辑保存', async ({ page }) => {
  const fixture = await install(page)
  await page.goto('/kubernetes/workloads?clusterId=4&namespace=dev&tab=deployments')
  await expect(page.getByRole('button', { name: 'YAML创建', exact: true })).toBeEnabled()
  await actions(page, 'dev-api').locator('button').first().click()
  let dialog = page.locator('.workload-yaml-dialog')
  await expect(dialog.getByRole('radio', { name: '编辑', exact: true })).toBeEnabled()
  await dialog.getByRole('button', { name: '关闭', exact: true }).click()
  await selectNamespace(page, 'prod')
  await expect(page.getByRole('button', { name: 'YAML创建', exact: true })).toBeDisabled()
  await actions(page, 'prod-api').locator('button').first().click()
  dialog = page.locator('.workload-yaml-dialog')
  await expect(dialog.getByRole('radio', { name: '编辑', exact: true })).toBeDisabled()
  await expect(dialog.getByRole('button', { name: '复制', exact: true })).toBeEnabled()
  for (const name of ['预检查', '保存']) for (const button of await dialog.getByRole('button', { name, exact: true }).all()) await expect(button).toBeDisabled()
  await expect(dialog.getByText('当前资源为只读权限，可以查看、复制和下载 YAML。', { exact: true })).toBeVisible()
  fixture.assertSafe()
})

test('权限重新查询返回 403 后关闭编辑界面并禁止资源写入', async ({ page }) => {
  const fixture = await install(page)
  await page.goto('/kubernetes/workloads?clusterId=4&namespace=dev&tab=deployments')
  await expect(actions(page, 'dev-api').locator('button').nth(1)).toBeEnabled()
  await actions(page, 'dev-api').locator('button').first().click()
  await expect(page.locator('.workload-yaml-dialog').getByRole('radio', { name: '编辑', exact: true })).toBeEnabled()
  fixture.state.denied = true
  await page.evaluate(() => window.dispatchEvent(new CustomEvent('kubernetes-access-denied', { detail: { clusterId: 4 } })))
  await expect(page.getByRole('alert').filter({ hasText: '工作负载授权已撤销' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'YAML创建', exact: true })).toBeDisabled()
  await expect(page.getByRole('button', { name: '表单创建', exact: true })).toBeDisabled()
  await expect(page.locator('.workload-yaml-dialog')).not.toBeVisible()
  fixture.assertSafe()
})
