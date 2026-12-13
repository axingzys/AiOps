import { test, expect, type Page, type Route } from '@playwright/test'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'
import { assertNoHorizontalOverflow, assertNotObscured } from './support/quality-gates'

test.afterEach(async ({ page }) => { await page.goto('about:blank') })
const base = '/api/v1/plugins/kubernetes'
const when = '2026-10-03T01:00:00Z', expiry = '2099-01-01T00:00:00Z'
const deployment = { clusterId: 4, apiGroup: 'apps', version: 'v1', resource: 'deployments', kind: 'Deployment', namespace: 'apps', name: 'checkout', uid: 'deployment-original', resourceVersion: '12' }
const pod = { ...deployment, apiGroup: '', resource: 'pods', kind: 'Pod', name: 'checkout-pod', uid: 'pod-original' }
const service = { ...deployment, apiGroup: '', resource: 'services', kind: 'Service', name: 'checkout-svc', uid: 'service-original' }
const httpRoute = { ...deployment, apiGroup: 'gateway.networking.k8s.io', resource: 'httproutes', kind: 'HTTPRoute', uid: 'route-original' }
const routeResource = { ref: httpRoute, generation: 2, conditions: [{ type: 'Accepted', status: 'True', reason: 'Accepted', observedGeneration: 1, current: false, scope: 'parent/public' }], conditionsTruncated: false, controllerStatus: 'Pending', editable: true }
type Recorded = { path: string; method: string; body: any; query: URLSearchParams }
async function success(route: Route, data: unknown, status = 200) { await route.fulfill({ status, json: { code: 0, data } }) }

async function fixture(page: Page) {
  await seedReadOnlySession(page)
  const ordinary = new WorkbenchApiMock(); await ordinary.install(page)
  const state = {
    calls: [] as Recorded[], debugEnabled: true, accessEnabled: true, discoveryForbidden: false, gatewayInstalled: true,
    debug: { id: 'debug-session', clusterId: 4, namespace: 'apps', podName: pod.name, podUid: pod.uid, targetContainer: 'api', containerName: 'debugger', image: 'local/debug:approved', status: 'Waiting', createdAt: when, expiresAt: expiry, warnings: [] },
    access: { id: 'access-session', clusterId: 4, namespace: 'apps', serviceName: service.name, serviceUid: service.uid, port: 80, protocol: 'http', status: 'Active', expiresAt: expiry },
    credentials: [] as any[], previewCount: 0,
  }
  const bootstrap = { url: 'https://isolated-access.example.test/bootstrap', method: 'POST', fields: { ticket: 'one-use-access-ticket' } }
  await page.route('**/api/v1/plugins/kubernetes/**', async route => {
    const request = route.request(), url = new URL(request.url()), path = url.pathname, method = request.method(), body = ['POST', 'PUT'].includes(method) ? request.postDataJSON() : undefined
    const record = () => { expect(request.headers().authorization).toBe('Bearer e2e-read-only-token'); state.calls.push({ path, method, body, query: url.searchParams }) }
    if (path === `${base}/resources/search`) { record(); await success(route, { items: [deployment, pod, service].map(ref => ({ ref, status: 'Observed', observedAt: when })), total: 3, partial: false, statuses: [{ clusterId: 4, status: 'ready' }], snapshotAt: when }); return }
    if (path === `${base}/resources/workloads/apps/checkout`) { record(); await success(route, { items: [{ metadata: { uid: deployment.uid, resourceVersion: '20' }, spec: { template: { spec: { containers: [{ name: 'api' }] } } } }] }); return }
    if (path === `${base}/resources/pods/apps/${pod.name}`) { record(); await success(route, { metadata: { uid: pod.uid, resourceVersion: '20' }, spec: { containers: [{ name: 'api' }] } }); return }
    if (path === `${base}/resources/services`) { record(); await success(route, [{ name: service.name, namespace: 'apps', uid: service.uid, resourceVersion: '20', type: 'ClusterIP', ports: [{ name: 'http', port: 80, protocol: 'TCP' }] }]); return }
    if (path === `${base}/clusters/4/debug/images`) { record(); await success(route, { enabled: state.debugEnabled, items: state.debugEnabled ? [{ id: 'approved-image', image: 'local/debug:approved' }] : [], maxSessionSeconds: 900, warnings: [] }); return }
    if (path === `${base}/clusters/4/debug/sessions` && method === 'POST') { record(); await success(route, state.debug, 202); return }
    if (path === `${base}/clusters/4/debug/sessions/debug-session` && method === 'GET') { record(); await success(route, state.debug); return }
    if (path === `${base}/clusters/4/debug/sessions/debug-session/close` && method === 'POST') { record(); state.debug.status = 'Closed'; await success(route, state.debug); return }
    if (path === `${base}/clusters/4/service-access/config`) { record(); await success(route, { enabled: state.accessEnabled, origin: state.accessEnabled ? 'https://isolated-access.example.test' : '', maxSessionSeconds: 900, allowedMethods: ['GET', 'HEAD'], warnings: [] }); return }
    if (path === `${base}/clusters/4/service-access/sessions` && method === 'POST') { record(); await success(route, { session: state.access, bootstrap }, 202); return }
    if (path === `${base}/clusters/4/service-access/sessions/access-session` && method === 'GET') { record(); await success(route, state.access); return }
    if (path === `${base}/clusters/4/service-access/sessions/access-session/bootstrap` && method === 'POST') { record(); await success(route, { bootstrap }); return }
    if (path === `${base}/clusters/4/service-access/sessions/access-session/close` && method === 'POST') { record(); state.access.status = 'Closed'; await success(route, state.access); return }
    if (path === `${base}/ci-credentials` && method === 'GET') { record(); await success(route, { items: state.credentials }); return }
    if (path === `${base}/ci-credentials` && method === 'POST') { record(); const credential = { id: 'credential-id', ...body, expiresAt: expiry, createdAt: when }; state.credentials.push(credential); await success(route, { credential, token: 'oci_once-only-fixture' }, 201); return }
    if (path === `${base}/ci-credentials/credential-id` && method === 'DELETE') { record(); state.credentials[0].revokedAt = when; await success(route, {}); return }
    if (path === `${base}/clusters/4/custom-resource-types`) {
      record(); if (state.discoveryForbidden) { await route.fulfill({ status: 403, json: { code: 403, message: '当前无权发现扩展 API' } }); return }
      await success(route, { items: state.gatewayInstalled ? ['v1', 'v1beta1'].map(version => ({ apiGroup: httpRoute.apiGroup, version, resource: 'httproutes', kind: 'HTTPRoute', namespaced: true, preferredVersion: 'v1', editable: true, source: 'discovery' })) : [], partial: false, warnings: [] }); return
    }
    if (path === `${base}/clusters/4/custom-resources` && method === 'GET') { record(); await success(route, { items: [routeResource], partial: false, continue: '' }); return }
    if (path === `${base}/clusters/4/custom-resources/checkout` && method === 'GET') { record(); await success(route, routeResource); return }
    if (path === `${base}/clusters/4/custom-resources/checkout/edit` && method === 'GET') { record(); await success(route, { ref: httpRoute, yaml: 'apiVersion: gateway.networking.k8s.io/v1\nkind: HTTPRoute\nmetadata:\n  name: checkout\nspec: {}', sensitive: true, historyStoresContent: false }); return }
    if (path === `${base}/clusters/4/custom-resources/checkout/dry-run` && method === 'POST') { record(); state.previewCount++; await success(route, { ref: httpRoute, digest: `review-${state.previewCount}`, diffSummary: ['现有资源配置发生变更，正文不写入历史'], submitted: false }); return }
    if (path === `${base}/clusters/4/custom-resources/checkout` && method === 'PUT') { record(); await success(route, { ...routeResource, ref: { ...httpRoute, resourceVersion: '13' }, generation: 3, submitted: true }); return }
    await route.fallback()
  })
  return { state, check: () => ordinary.assertSafeAndHandled() }
}
async function openIdentity(page: Page, name: string) { await page.getByRole('button', { name, exact: true }).click(); return page.getByRole('dialog', { name: '资源速览', exact: true }) }

test('临时调试绑定当前Pod身份，Running后通过非URL凭据连接，关闭不伪称停止进程', async ({ page }) => {
  const testFixture = await fixture(page)
  await page.routeWebSocket('**/api/v1/plugins/kubernetes/shell/pods?**', socket => { socket.send('debug fixture connected\r\n') })
  await page.goto('/kubernetes/explorer?clusterIds=4&namespace=apps')
  // Wrap after Playwright installs its routed WebSocket constructor; leave the mock transport intact.
  await page.evaluate(() => { const Native = window.WebSocket; (window as any).__debugSockets = []; window.WebSocket = class extends Native { constructor(url: string | URL, protocols?: string | string[]) { (window as any).__debugSockets.push({ url: String(url), protocols }); super(url, protocols) } } })
  const identity = await openIdentity(page, pod.name); await identity.getByRole('button', { name: '临时调试容器', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '临时调试容器', exact: true })
  await dialog.getByText('确认向此 Pod 添加临时容器；记录会保留至 Pod 被删除。', { exact: true }).click()
  await dialog.getByRole('button', { name: '提交临时调试', exact: true }).click()
  await expect(dialog.getByText('等待容器运行', { exact: true })).toBeVisible()
  await expect(dialog.getByRole('button', { name: '连接调试终端', exact: true })).toBeDisabled()
  expect(testFixture.state.calls.find(call => call.path.endsWith('/debug/sessions'))!.body).toEqual({ namespace: 'apps', podName: pod.name, podUid: pod.uid, resourceVersion: '20', targetContainer: 'api', imageId: 'approved-image', idempotencyKey: expect.stringMatching(/^[a-f0-9]{32}$/) })
  testFixture.state.debug.status = 'Running'; await dialog.getByRole('button', { name: '刷新状态', exact: true }).click(); await dialog.getByRole('button', { name: '连接调试终端', exact: true }).click()
  await expect(dialog.getByText('临时调试终端已连接', { exact: true })).toBeVisible()
  const connection = await page.evaluate(() => (window as any).__debugSockets.find((socket: { url: string }) => new URL(socket.url).pathname === '/api/v1/plugins/kubernetes/shell/pods'))
  expect(new URL(connection.url).searchParams.get('token')).toBeNull(); expect(new URL(connection.url).searchParams.get('podUid')).toBe(pod.uid); expect(new URL(connection.url).searchParams.get('debugSessionId')).toBe('debug-session')
  expect(connection.protocols).toEqual(['opshub-terminal-v1', 'opshub-bearer.e2e-read-only-token'])
  await dialog.getByRole('button', { name: '关闭会话', exact: true }).click(); await expect(dialog.getByText('会话已关闭', { exact: true })).toBeVisible()
  await expect(dialog.getByText(/不能据此判断调试进程已经停止/)).toBeVisible()
  await assertNoHorizontalOverflow(page); testFixture.check()
})

test('Service临时访问仅在独立域通过一次性POST票据打开，不转平台认证', async ({ page }) => {
  const testFixture = await fixture(page)
  const bootstrapRequests: Array<{ url: string; method: string; body: string | null; authorization?: string }> = []
  await page.context().route('https://isolated-access.example.test/**', async route => { const request = route.request(); bootstrapRequests.push({ url: request.url(), method: request.method(), body: request.postData(), authorization: request.headers().authorization }); await route.fulfill({ contentType: 'text/html', body: '<!doctype html><html><body>isolated read-only response</body></html>' }) })
  await page.goto('/kubernetes/explorer?clusterIds=4&namespace=apps')
  const identity = await openIdentity(page, service.name); await identity.getByRole('button', { name: 'Service 临时访问', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Service 临时访问', exact: true })
  await dialog.getByRole('button', { name: '创建临时访问', exact: true }).click()
  await expect(dialog.getByText(/访问会话创建成功不代表后端服务健康/)).toBeVisible()
  expect(testFixture.state.calls.find(call => call.path.endsWith('/service-access/sessions'))!.body).toEqual({ namespace: 'apps', serviceName: service.name, serviceUid: service.uid, port: 80, protocol: 'http', idempotencyKey: expect.stringMatching(/^[a-f0-9]{32}$/) })
  const popupPromise = page.waitForEvent('popup'); await dialog.getByRole('button', { name: '打开隔离访问窗口', exact: true }).click(); const popup = await popupPromise; await popup.waitForLoadState()
  expect(bootstrapRequests[0]).toEqual({ url: 'https://isolated-access.example.test/bootstrap', method: 'POST', body: 'ticket=one-use-access-ticket', authorization: undefined })
  expect(await popup.evaluate(() => window.opener === null)).toBe(true)
  expect(await page.evaluate(() => JSON.stringify(localStorage))).not.toContain('one-use-access-ticket')
  await expect(dialog.getByRole('button', { name: '打开隔离访问窗口', exact: true })).toHaveCount(0)
  await dialog.getByRole('button', { name: '关闭访问会话', exact: true }).click(); await expect(dialog.getByText('Closed', { exact: true })).toBeVisible(); await popup.close()
  await assertNoHorizontalOverflow(page); testFixture.check()
})

test('CI凭证绑定新读版本与容器，令牌只显示一次并可吊销', async ({ page }) => {
  const testFixture = await fixture(page)
  await page.goto('/kubernetes/explorer?clusterIds=4&namespace=apps')
  const identity = await openIdentity(page, deployment.name); await identity.getByRole('button', { name: '签发 CI 凭证', exact: true }).click()
  let dialog = page.getByRole('dialog', { name: 'CI 发布凭证', exact: true })
  await dialog.getByRole('button', { name: '签发短期凭证', exact: true }).click()
  await expect(dialog.getByRole('textbox', { name: '一次性 CI 凭证', exact: true })).toHaveValue('oci_once-only-fixture')
  const issuance = testFixture.state.calls.find(call => call.path === `${base}/ci-credentials` && call.method === 'POST')!
  expect(issuance.body).toEqual({ name: 'checkout-ci', target: { ...deployment, resourceVersion: '20' }, container: 'api', ttlSeconds: 3600 })
  expect(await dialog.locator('pre').textContent()).toContain('$OPSHUB_CI_TOKEN'); expect(await dialog.locator('pre').textContent()).not.toContain('oci_once-only-fixture')
  expect(await page.evaluate(() => JSON.stringify(localStorage))).not.toContain('oci_once-only-fixture')
  await dialog.getByRole('button', { name: '关闭', exact: true }).click(); await identity.getByRole('button', { name: '签发 CI 凭证', exact: true }).click(); dialog = page.getByRole('dialog', { name: 'CI 发布凭证', exact: true })
  await expect(dialog.getByRole('textbox', { name: '一次性 CI 凭证', exact: true })).toHaveCount(0)
  await dialog.getByRole('button', { name: '吊销', exact: true }).click(); await page.getByRole('dialog', { name: '吊销发布凭证', exact: true }).getByRole('button', { name: '吊销', exact: true }).click()
  await expect(dialog.getByText('已吊销', { exact: true })).toBeVisible()
  await assertNoHorizontalOverflow(page); testFixture.check()
})

test('Gateway编辑先显式读取YAML并预检查，修改后撤销旧审核，提交后仍待控制器观测', async ({ page }) => {
  const testFixture = await fixture(page)
  await page.goto('/kubernetes/custom-resources?clusterId=4&category=gateway&namespace=apps')
  await expect(page.getByText(/来源为 API Discovery/)).toBeVisible()
  await page.getByRole('button', { name: '查询资源', exact: true }).click(); await page.getByRole('button', { name: 'checkout', exact: true }).click()
  const drawer = page.getByRole('dialog', { name: '扩展资源详情', exact: true })
  await expect(drawer.getByText(/旧状态或尚未确认/)).toBeVisible()
  expect(testFixture.state.calls.some(call => call.path.endsWith('/edit'))).toBe(false)
  await drawer.getByRole('button', { name: '读取 YAML 并编辑', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '受控编辑扩展资源', exact: true }), yaml = dialog.getByRole('textbox', { name: '扩展资源 YAML', exact: true })
  await dialog.getByRole('button', { name: '预检查变更', exact: true }).click(); await expect(dialog.getByText('现有资源配置发生变更，正文不写入历史', { exact: true })).toBeVisible()
  const reviewText = '已核对 YAML 与预检查摘要，确认提交此资源配置。'
  await dialog.getByText(reviewText, { exact: true }).click()
  const changed = `${await yaml.inputValue()}\n# changed after review`; await yaml.fill(changed)
  const submit = dialog.getByRole('button', { name: '确认并提交', exact: true }); await expect(submit).toBeDisabled()
  await dialog.getByRole('button', { name: '预检查变更', exact: true }).click(); await dialog.getByText(reviewText, { exact: true }).click(); await assertNotObscured(submit); await submit.click()
  await expect(dialog.getByText('资源配置已提交，请刷新控制器状态确认接收与生效结果。', { exact: true })).toBeVisible()
  const update = testFixture.state.calls.find(call => call.method === 'PUT')!
  expect(update.body).toEqual({ target: httpRoute, yaml: changed, digest: 'review-2' }); expect(update.query.get('uid')).toBe(httpRoute.uid)
  await dialog.getByRole('button', { name: '关闭', exact: true }).click(); await expect(drawer.getByRole('heading', { name: '等待控制器观测', exact: true })).toBeVisible()
  await assertNoHorizontalOverflow(page); testFixture.check()
})

test('未配置调试镜像及隔离域时显示限制并禁止创建', async ({ page }) => {
  const testFixture = await fixture(page); testFixture.state.debugEnabled = false; testFixture.state.accessEnabled = false
  await page.goto('/kubernetes/explorer?clusterIds=4&namespace=apps')
  let identity = await openIdentity(page, pod.name); await identity.getByRole('button', { name: '临时调试容器', exact: true }).click()
  const debug = page.getByRole('dialog', { name: '临时调试容器', exact: true }); await expect(debug.getByText(/临时调试未配置允许使用的镜像/)).toBeVisible(); await expect(debug.getByRole('button', { name: '提交临时调试', exact: true })).toBeDisabled()
  await debug.getByRole('button', { name: '关闭窗口', exact: true }).click(); await identity.getByRole('button', { name: '关闭此对话框', exact: true }).click()
  identity = await openIdentity(page, service.name); await identity.getByRole('button', { name: 'Service 临时访问', exact: true }).click()
  const access = page.getByRole('dialog', { name: 'Service 临时访问', exact: true }); await expect(access.getByText(/尚未配置完整的独立访问域名/)).toBeVisible(); await expect(access.getByRole('button', { name: '创建临时访问', exact: true })).toBeDisabled()
  expect(testFixture.state.calls.some(call => call.method === 'POST')).toBe(false)
  await assertNoHorizontalOverflow(page); testFixture.check()
})

test('扩展API权限错误可刷新恢复，卸载Gateway后明确显示未发现', async ({ page }) => {
  const testFixture = await fixture(page); testFixture.state.discoveryForbidden = true
  await page.goto('/kubernetes/custom-resources?clusterId=4&category=gateway&namespace=apps')
  await expect(page.getByText('当前无权发现扩展 API', { exact: true })).toBeVisible()
  testFixture.state.discoveryForbidden = false; testFixture.state.gatewayInstalled = false
  await page.getByRole('button', { name: '刷新 API 发现', exact: true }).click(); await expect(page.getByText('未发现可用 Gateway API；可能未安装、已移除或当前发现权限受限。', { exact: true })).toBeVisible()
  expect(testFixture.state.calls.some(call => call.path.endsWith('/custom-resources'))).toBe(false)
  await assertNoHorizontalOverflow(page); testFixture.check()
})
