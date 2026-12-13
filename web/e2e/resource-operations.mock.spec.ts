import { test, expect, type Page, type Route } from '@playwright/test'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'
import { mockCluster } from './fixtures/kubernetes'
import { assertNoHorizontalOverflow, assertNotObscured } from './support/quality-gates'

test.afterEach(async ({ page }) => { await page.goto('about:blank') })

const apiBase = '/api/v1/plugins/kubernetes'
const observedAt = '2026-10-03T01:00:00Z'
const operationId = 'b9277a47-9bd5-4135-bd92-17a04ea645a9'
const batchId = '0a67a1d5-00ea-4457-b1a8-e694c2eb44c3'
const planId = '20ee5731-37c3-4e2f-8d67-e520a5d42003'
const target = { clusterId: 4, apiGroup: 'apps', version: 'v1', resource: 'deployments', kind: 'Deployment', namespace: 'apps', name: 'checkout', uid: 'deployment-original', resourceVersion: '12' }
const baseOperation = { id: operationId, actorId: 1, kind: 'deployment-rollback', target, status: 'Running', cancelRequested: false, createdAt: observedAt, startedAt: observedAt, updatedAt: observedAt }
type RecordedRequest = { method: string; pathname: string; body: any; authorization?: string }

async function respond(route: Route, data: unknown, status = 200) { await route.fulfill({ status, json: { code: 0, data } }) }

/** The base fixture closes all unrelated APIs. Only these scoped mutations are admitted. */
async function installOperationsMock(page: Page, initialStatus = 'Running') {
  await seedReadOnlySession(page)
  const base = new WorkbenchApiMock()
  await base.install(page)
  const state = {
    operation: { ...baseOperation, status: initialStatus } as Record<string, any>,
    requests: [] as RecordedRequest[],
    batchComplete: false,
    batchFailFirst: false,
    batchAttempts: 0,
    helmAttempts: 0,
    helmFailFirst: false,
  }
  const batch = () => ({ id: batchId, status: state.batchComplete ? 'PartialFailed' : 'Running', children: [
    { clusterId: 4, operationId, status: state.batchComplete ? 'Succeeded' : 'Running' },
    { clusterId: 8, status: 'Failed', errorCode: 'Forbidden', errorMessage: '该集群缺少巡检权限' },
  ] })
  await page.route('**/api/v1/plugins/kubernetes/**', async route => {
    const request = route.request(), url = new URL(request.url()), method = request.method(), path = url.pathname
    const body = method === 'POST' ? request.postDataJSON() : undefined
    const record = () => state.requests.push({ method, pathname: path, body, authorization: request.headers().authorization })
    if (path === `${apiBase}/clusters` && method === 'GET') { record(); await respond(route, [mockCluster, { ...mockCluster, id: 8, name: 'restricted-cluster', alias: '权限受限集群' }]); return }
    if (path === `${apiBase}/resources/search` && method === 'GET') { record(); await respond(route, { items: [], total: 0, partial: false, statuses: [{ clusterId: 4, status: 'ready' }], snapshotAt: observedAt }); return }
    if (path === `${apiBase}/resource-operations` && method === 'GET') { record(); await respond(route, { items: [state.operation] }); return }
    if (path === `${apiBase}/resource-operations/${operationId}` && method === 'GET') { record(); await respond(route, state.operation); return }
    if (path === `${apiBase}/resource-operations/${operationId}/events` && method === 'GET') {
      record(); const after = Number(url.searchParams.get('after') || 0)
      await respond(route, { items: after ? [] : [{ sequence: 1, type: 'verifying', message: state.operation.kind === 'helm.install' ? 'Helm 任务等待执行' : '等待目标副本就绪', createdAt: observedAt }] }); return
    }
    if (path === `${apiBase}/resource-operations/${operationId}/cancel` && method === 'POST') { record(); state.operation = { ...state.operation, cancelRequested: true }; await respond(route, state.operation); return }
    if (path === `${apiBase}/resource-operations/${operationId}/resolve` && method === 'POST') { record(); state.operation = { ...state.operation, resolvedAt: observedAt, resolvedBy: 1, resolution: body }; await respond(route, state.operation); return }
    if (path === `${apiBase}/inspection-batches` && method === 'POST') {
      record(); state.batchAttempts++
      if (state.batchFailFirst && state.batchAttempts === 1) { await route.fulfill({ status: 503, json: { code: 503, message: '批次提交结果暂不可用，请重试读取' } }); return }
      await respond(route, batch(), 202); return
    }
    if (path === `${apiBase}/inspection-batches/${batchId}` && method === 'GET') { record(); await respond(route, batch()); return }
    if (path === `${apiBase}/clusters/4/helm/releases` && method === 'GET') { record(); await respond(route, { items: [], total: 0, storage: 'secrets', warnings: [] }); return }
    if (path === `${apiBase}/clusters/4/helm/plans` && method === 'POST') {
      record(); await respond(route, { id: planId, digest: 'preview-digest', expiresAt: '2099-01-01T00:00:00Z', action: body.action, namespace: body.namespace, releaseName: body.releaseName, chart: { name: 'checkout', version: '1.2.0' }, chartDigest: 'archive-digest', baseRevision: 0, targetRevision: 0, changes: [{ apiVersion: 'apps/v1', kind: 'Deployment', namespace: 'apps', name: 'checkout', change: 'create', redacted: true }], risks: ['取消只停止后续步骤，不自动回滚已经生效的变更'], summary: { creates: 1, updates: 0, deletes: 0 }, redacted: true }); return
    }
    if (path === `${apiBase}/clusters/4/helm/operations` && method === 'POST') {
      record(); state.helmAttempts++
      if (state.helmFailFirst && state.helmAttempts === 1) { await route.abort('failed'); return }
      state.operation = { ...baseOperation, kind: 'helm.install', status: 'Pending', target: { ...target, apiGroup: 'helm', resource: 'releases', kind: 'HelmRelease' } }
      await respond(route, state.operation, 202); return
    }
    await route.fallback()
  })
  return { state, assertHandled: () => { base.assertSafeAndHandled(); expect(state.requests.every(request => request.authorization === 'Bearer e2e-read-only-token')).toBe(true) } }
}

async function openOperation(page: Page) {
  await page.goto('/kubernetes/explorer?clusterIds=4&namespace=apps')
  await page.getByRole('button', { name: '我的操作', exact: true }).click()
  const drawer = page.getByRole('dialog', { name: '我的资源操作', exact: true })
  await drawer.getByRole('button', { name: 'deployment-rollback', exact: true }).click()
  await expect(drawer.getByText('等待目标副本就绪', { exact: true })).toBeVisible()
  return drawer
}

test('任务取消保留执行中状态和取消请求，不显示完成', async ({ page }) => {
  const fixture = await installOperationsMock(page)
  const drawer = await openOperation(page)
  await drawer.getByRole('button', { name: '请求取消任务', exact: true }).click()
  const confirmation = page.getByRole('dialog', { name: '取消任务', exact: true })
  await expect(confirmation.getByText('取消只会请求停止后续步骤，不会恢复已经更改的资源。确认请求取消此任务？')).toBeVisible()
  await confirmation.getByRole('button', { name: '请求取消', exact: true }).click()
  await expect(drawer.getByRole('button', { name: '请求取消任务', exact: true })).toBeDisabled()
  await expect(drawer.getByText('执行中 · 已请求取消', { exact: true })).toBeVisible()
  await expect(drawer.getByText('已完成', { exact: true })).toHaveCount(0)
  expect(fixture.state.requests.filter(request => request.pathname.endsWith('/cancel'))).toMatchObject([{ method: 'POST', pathname: `${apiBase}/resource-operations/${operationId}/cancel` }])
  expect(fixture.state.operation.status).toBe('Running')
  await assertNoHorizontalOverflow(page)
  fixture.assertHandled()
})

test('人工核实提交当前身份和执行停止声明，解除占用后仍需人工确认', async ({ page }) => {
  const fixture = await installOperationsMock(page, 'NeedsAttention')
  const drawer = await openOperation(page)
  const resolve = drawer.getByRole('button', { name: '记录核实并解除占用', exact: true })
  await expect(resolve).toBeDisabled()
  await drawer.getByRole('textbox', { name: '人工核实 UID', exact: true }).fill('verified-live-uid')
  await drawer.getByRole('textbox', { name: '人工核实资源版本', exact: true }).fill('52')
  await drawer.getByText('已确认旧执行进程和在途变更已停止', { exact: true }).click()
  await expect(drawer.getByRole('checkbox', { name: '已确认旧执行进程和在途变更已停止', exact: true })).toBeChecked()
  await expect(resolve).toBeDisabled()
  await drawer.getByText('已亲自核实外部资源状态，确认解除此目标占用', { exact: true }).click()
  await expect(drawer.getByRole('checkbox', { name: '已亲自核实外部资源状态，确认解除此目标占用', exact: true })).toBeChecked()
  await assertNotObscured(resolve)
  await resolve.click()
  await expect(drawer.getByText(/该记录不改变原执行结果/)).toBeVisible()
  await expect(drawer.getByText('需要人工确认', { exact: true }).first()).toBeVisible()
  await expect(drawer.getByText('已完成', { exact: true })).toHaveCount(0)
  const request = fixture.state.requests.find(request => request.pathname.endsWith('/resolve'))!
  expect(request.body).toEqual({ acknowledgement: 'I_VERIFIED_EXTERNAL_STATE', expectedTargetUID: 'deployment-original', observedUID: 'verified-live-uid', observedResourceVersion: '52', resourceAbsent: false, executionStopped: true })
  expect(fixture.state.operation.status).toBe('NeedsAttention')
  await assertNoHorizontalOverflow(page)
  fixture.assertHandled()
})

test('巡检批次重试沿用标识，刷新后保留成功与失败集群', async ({ page }) => {
  const fixture = await installOperationsMock(page)
  fixture.state.batchFailFirst = true
  await page.goto('/kubernetes/cluster-inspection?clusterIds=4,8')
  await page.getByRole('button', { name: '批量巡检', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '创建巡检批次', exact: true })
  await dialog.getByRole('button', { name: '提交巡检批次', exact: true }).click()
  await expect(dialog.getByText('批次提交结果暂不可用，请重试读取', { exact: true })).toBeVisible()
  await dialog.getByRole('button', { name: '提交巡检批次', exact: true }).click()
  await expect(dialog.getByText('该集群缺少巡检权限', { exact: true })).toBeVisible()
  await expect(dialog.getByRole('cell', { name: '执行中', exact: true })).toBeVisible()
  fixture.state.batchComplete = true
  await dialog.getByRole('button', { name: '刷新批次', exact: true }).click()
  await expect(dialog.getByText('部分失败', { exact: true })).toBeVisible()
  await expect(dialog.getByRole('cell', { name: '已完成', exact: true })).toBeVisible()
  await expect(dialog.getByRole('cell', { name: '失败', exact: true })).toBeVisible()
  const attempts = fixture.state.requests.filter(request => request.pathname === `${apiBase}/inspection-batches` && request.method === 'POST')
  expect(attempts).toHaveLength(2)
  expect(attempts[0].body).toEqual(attempts[1].body)
  expect(attempts[0].body.clusterIds).toEqual([4, 8])
  expect(Object.keys(attempts[0].body.options)).toHaveLength(9)
  expect(attempts[0].body.idempotencyKey).toMatch(/^[a-f0-9]{32}$/)
  await dialog.getByRole('button', { name: '查看进度', exact: true }).click()
  await expect(page.getByRole('dialog', { name: '我的资源操作', exact: true }).getByText('等待目标副本就绪', { exact: true })).toBeVisible()
  await assertNoHorizontalOverflow(page)
  fixture.assertHandled()
})

test('Helm计划经审核后幂等提交，脱敏摘要后进入待执行任务', async ({ page }) => {
  const fixture = await installOperationsMock(page)
  fixture.state.helmFailFirst = true
  await page.goto('/kubernetes/explorer?view=helm&clusterId=4&namespace=apps')
  await page.getByRole('button', { name: '安装应用', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '安装 Helm 应用', exact: true })
  await dialog.getByRole('textbox', { name: '变更 Release 名称', exact: true }).fill('checkout')
  const chart = Buffer.from('browser chart upload fixture')
  await dialog.getByLabel('上传 Chart 包', { exact: true }).setInputFiles({ name: 'checkout.tgz', mimeType: 'application/gzip', buffer: chart })
  const values = 'replicas: 2\npassword: test-sensitive-value'
  await dialog.getByRole('textbox', { name: '覆盖 Values', exact: true }).fill(values)
  await dialog.getByRole('button', { name: '生成变更计划', exact: true }).click()
  await expect(dialog.getByRole('heading', { name: '资源变更摘要', exact: true })).toBeVisible()
  const planRequest = fixture.state.requests.find(request => request.pathname.endsWith('/helm/plans'))!
  expect(planRequest.body).toEqual({ action: 'install', namespace: 'apps', releaseName: 'checkout', timeoutSeconds: 300, chartArchive: chart.toString('base64'), valuesYaml: values })
  expect(await dialog.textContent()).not.toContain('test-sensitive-value')
  const submit = dialog.getByRole('button', { name: '确认并提交任务', exact: true })
  await expect(submit).toBeDisabled()
  await dialog.getByText('已审核上述变更与风险；取消任务不会自动回滚变更。', { exact: true }).click()
  await expect(dialog.getByRole('checkbox', { name: '已审核上述变更与风险；取消任务不会自动回滚变更。', exact: true })).toBeChecked()
  await dialog.getByRole('textbox', { name: '确认 Release 名称', exact: true }).fill('other-release')
  await expect(submit).toBeDisabled()
  await dialog.getByRole('textbox', { name: '确认 Release 名称', exact: true }).fill('checkout')
  await assertNotObscured(submit)
  await submit.click()
  await expect(dialog.getByText('Network Error', { exact: true })).toBeVisible()
  await submit.click()
  const drawer = page.getByRole('dialog', { name: '我的资源操作', exact: true })
  await expect(drawer.getByText('Helm 任务等待执行', { exact: true })).toBeVisible()
  await expect(drawer.getByText('等待执行', { exact: true }).first()).toBeVisible()
  await expect(drawer.getByText('已完成', { exact: true })).toHaveCount(0)
  const attempts = fixture.state.requests.filter(request => request.pathname.endsWith('/helm/operations'))
  expect(attempts).toHaveLength(2)
  expect(attempts[0].body).toEqual(attempts[1].body)
  expect(attempts[0].body).toEqual({ planId, planDigest: 'preview-digest', idempotencyKey: expect.stringMatching(/^[a-f0-9]{32}$/) })
  expect(JSON.stringify(attempts)).not.toContain('test-sensitive-value')
  expect(await page.evaluate(() => JSON.stringify(localStorage))).not.toContain('test-sensitive-value')
  await assertNoHorizontalOverflow(page)
  fixture.assertHandled()
})
