import { expect, test, type Page } from '@playwright/test'
import { mockMenus, mockUser } from './fixtures/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock, defaultLoggingQuery, defaultLoggingStatus } from './support/workbench-api-mock'
import { assertNoHorizontalOverflow } from './support/quality-gates'

const base = '/api/v1/plugins/kubernetes'
const podName = 'api-7d8f9'
const workloadName = 'api'
const namespace = 'apps'

async function setup(page: Page, options: { bound?: boolean; admin?: boolean; statusDenied?: boolean } = {}) {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  const state = {
    queries: [] as { clusterId: string; body: Record<string, any> }[],
    statusReads: [] as string[],
    nativeLogs: [] as URL[],
  }
  await page.route('**/api/v1/profile', route => route.fulfill({ json: { code: 0, data: { ...mockUser, roles: [{ code: options.admin ? 'admin' : 'viewer' }] } } }))
  await page.route('**/api/v1/permissions/current', route => route.fulfill({ json: {
    code: 0,
    data: {
      codes: options.admin ? ['kubernetes:logging:manage'] : [],
      navigation: ['/kubernetes/workloads', '/kubernetes/logging', '/kubernetes/nodes'],
    },
  } }))
  await page.route('**/api/v1/menus/user', route => route.fulfill({ json: { code: 0, data: [{ ...mockMenus[0], children: [...mockMenus[0].children, { ID: 109, parentId: 100, name: '工作负载', path: '/kubernetes/workloads', icon: 'Platform', status: 1, visible: 1 }] }] } }))
  await page.route('**/api/v1/plugins/kubernetes/**', async route => {
    const url = new URL(route.request().url())
    const path = url.pathname
    const success = (data: unknown) => route.fulfill({ json: { code: 0, data } })
    if (path === `${base}/clusters/4/access`) return success({
      clusterId: 4, userId: 1, platformAdmin: Boolean(options.admin), credentialReady: true,
      allNamespaces: false, namespaces: [namespace], clusterActions: [],
      namespaceActions: { [namespace]: ['workloads.view', 'pods.view', 'pods.logs', 'logs.query'] },
      namespaceRules: { [namespace]: [
        { apiGroups: ['apps'], resources: ['deployments'], verbs: ['get', 'list', 'watch'] },
        { apiGroups: [''], resources: ['pods', 'pods/log'], verbs: ['get', 'list', 'watch'] },
      ] }, grants: [], warnings: [],
    })
    if (path === `${base}/resources/namespaces`) return success([{ name: namespace }, { name: 'payments' }])
    if (path === `${base}/resources/workloads`) return success([
      { name: workloadName, namespace, type: 'Deployment', replicas: 2, readyReplicas: 2, availableReplicas: 2, images: ['nginx'], createdAt: '2026-07-24T00:00:00Z' },
      { name: podName, namespace, type: 'Pod', containers: '1/1', podStatus: 'Running', restartCount: 0, images: ['nginx'], createdAt: '2026-07-24T00:00:00Z' },
    ])
    if (path === `${base}/resources/pods/${namespace}/${podName}`) return success({
      metadata: { name: podName, namespace },
      spec: { containers: [{ name: 'api', image: 'nginx' }] },
      status: { phase: 'Running', containerStatuses: [{ name: 'api', ready: true, restartCount: 0 }] },
    })
    if (path === `${base}/resources/pods/logs`) {
      state.nativeLogs.push(url)
      return success({ logs: 'native Kubernetes log fixture' })
    }
    const status = path.match(/\/clusters\/(\d+)\/logging-workbench\/status$/)
    if (status) {
      state.statusReads.push(status[1])
      if (options.statusDenied) return route.fulfill({ status: 403, json: { code: 403, message: '当前账号没有集群级日志查询权限，请联系管理员授权' } })
      return success(options.bound === false ? { ...defaultLoggingStatus, bound: false, mode: 'not_configured', health: { status: 'not_configured', ready: false } } : defaultLoggingStatus)
    }
    const query = path.match(/\/clusters\/(\d+)\/logging-workbench\/context-query$/)
    if (query) {
      expect(route.request().method()).toBe('POST')
      state.queries.push({ clusterId: query[1], body: route.request().postDataJSON() })
      return success(defaultLoggingQuery)
    }
    await route.fallback()
  })
  return { api, state }
}

async function openEntry(page: Page, target: 'workload' | 'pod' | 'container') {
  const tab = target === 'workload' ? 'deployments' : 'pods'
  await page.goto(`/kubernetes/workloads?clusterId=4&namespace=${namespace}&tab=${tab}&name=api`)
  const actions = page.locator('.compact-actions:visible').first()
  await expect(actions).toBeVisible()
  if (target === 'container') {
    await actions.getByTitle('更多', { exact: true }).click()
    const menu = page.locator('.workload-action-popper:visible')
    await expect(menu.getByText('实时日志', { exact: true })).toBeVisible()
    await menu.getByText('日志查询', { exact: true }).click()
  } else {
    await actions.getByRole('button', { name: '日志查询', exact: true }).click()
  }
  await expect(page).toHaveURL(/\/kubernetes\/logging\?/)
  await expect(page.getByRole('heading', { name: '日志查询', exact: true })).toBeVisible()
  return tab
}

for (const target of ['workload', 'pod', 'container'] as const) {
  test(`${target} 日志查询入口自动查询一次最近 15 分钟并恢复工作负载筛选`, async ({ page }, testInfo) => {
    const { api, state } = await setup(page)
    const tab = await openEntry(page, target)
    await expect(page.getByText('workbench fixture ready', { exact: true })).toBeVisible()
    const params = new URL(page.url()).searchParams
    expect(Object.fromEntries(params)).toMatchObject({ clusterId: '4', namespace, scope: target, range: '15m', view: 'query', returnClusterId: '4', returnNamespace: namespace, returnTab: tab, returnName: 'api' })
    expect(state.queries).toHaveLength(1)
    const query = state.queries[0]
    expect(query.clusterId).toBe('4')
    expect(query.body).toMatchObject({ namespace, scope: target })
    if (target === 'workload') {
      expect(query.body).toMatchObject({ workloadKind: 'Deployment', workloadName })
      expect(params.get('workloadKind')).toBe('Deployment')
      expect(params.get('workloadName')).toBe(workloadName)
    } else {
      expect(query.body.pod).toBe(podName)
      expect(params.get('pod')).toBe(podName)
      if (target === 'container') {
        expect(query.body.container).toBe('api')
        expect(params.get('container')).toBe('api')
      }
    }
    expect(Date.parse(query.body.end) - Date.parse(query.body.start)).toBe(15 * 60 * 1000)
    await assertNoHorizontalOverflow(page)
    if (target === 'workload') await page.screenshot({ path: `node_modules/.cache/playwright/workload-log-query-${testInfo.project.name}.png`, fullPage: true })
    await page.getByRole('button', { name: '返回工作负载', exact: true }).click()
    await expect(page).toHaveURL(/\/kubernetes\/workloads\?/)
    await expect(page.getByPlaceholder('搜索工作负载名称...')).toHaveValue('api')
    expect(Object.fromEntries(new URL(page.url()).searchParams)).toMatchObject({ clusterId: '4', namespace, tab, name: 'api' })
    await expect(page.locator('.type-tab.active')).toContainText(target === 'workload' ? 'Deployment' : 'Pod')
    expect(state.queries).toHaveLength(1)
    expect(state.nativeLogs).toHaveLength(0)
    api.assertSafeAndHandled()
  })
}

for (const admin of [false, true]) {
  test(`未接入 Loki 的${admin ? '管理员' : '普通用户'}入口保留上下文并禁止自动查询`, async ({ page }) => {
    const { api, state } = await setup(page, { bound: false, admin })
    await openEntry(page, 'workload')
    await expect(page.getByRole('heading', { name: admin ? '接入已有 Loki' : '尚未接入 Loki', exact: true })).toBeVisible()
    await expect(page.getByRole('button', { name: '查询日志', exact: true })).toBeDisabled()
    if (admin) {
      await expect(page.getByRole('button', { name: '测试连接', exact: true })).toBeVisible()
    } else {
      await expect(page.getByText('请联系平台管理员配置已有 Loki 连接。', { exact: true })).toBeVisible()
      await expect(page.getByRole('button', { name: '连接设置', exact: true })).toHaveCount(0)
      await expect(page.getByRole('button', { name: '测试连接', exact: true })).toHaveCount(0)
    }
    await page.getByRole('button', { name: '返回工作负载', exact: true }).click()
    await expect(page.getByPlaceholder('搜索工作负载名称...')).toHaveValue('api')
    expect(state.queries).toHaveLength(0)
    api.assertSafeAndHandled()
  })
}

test('无权访问显式指定的集群时不回退到其他集群自动查询', async ({ page }) => {
  const { api, state } = await setup(page)
  await page.goto(`/kubernetes/logging?clusterId=99&namespace=${namespace}&scope=pod&pod=${podName}&range=15m&resourceEntry=1&returnClusterId=99&returnNamespace=${namespace}&returnTab=pods&returnName=api`)
  await expect(page.getByRole('alert').filter({ hasText: /无权|不可访问|不存在/ })).toBeVisible()
  expect(new URL(page.url()).searchParams.get('clusterId')).toBe('99')
  expect(state.statusReads).toHaveLength(0)
  expect(state.queries).toHaveLength(0)
  api.assertSafeAndHandled()
})

test('只有资源访问权限时日志状态拒绝不自动查询也不误报未配置', async ({ page }) => {
  const { api, state } = await setup(page, { statusDenied: true })
  await openEntry(page, 'pod')
  await expect(page.locator('.logging-workbench').getByRole('alert').filter({ hasText: '当前账号没有集群级日志查询权限，请联系管理员授权' })).toBeVisible()
  await expect(page.getByRole('heading', { name: '尚未接入 Loki', exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: '查询日志', exact: true })).toBeDisabled()
  expect(state.queries).toHaveLength(0)
  api.assertSafeAndHandled()
})

test('未配置 Loki 时 Pod 容器实时日志仍使用 Kubernetes API', async ({ page }) => {
  const { api, state } = await setup(page, { bound: false })
  await page.goto(`/kubernetes/workloads?clusterId=4&namespace=${namespace}&tab=pods`)
  await page.locator('.compact-actions:visible').first().getByTitle('更多', { exact: true }).click()
  await page.locator('.workload-action-popper:visible').getByText('实时日志', { exact: true }).click()
  const dialog = page.getByRole('dialog', { name: `实时日志 - Pod: ${podName} | 容器: api`, exact: true })
  await expect(dialog.getByText('native Kubernetes log fixture', { exact: true })).toBeVisible()
  expect(Object.fromEntries(state.nativeLogs[0].searchParams)).toMatchObject({ clusterId: '4', namespace, podName, container: 'api' })
  expect(state.queries).toHaveLength(0)
  expect(state.statusReads).toHaveLength(0)
  await dialog.getByRole('button', { name: '关闭', exact: true }).click()
  api.assertSafeAndHandled()
})
