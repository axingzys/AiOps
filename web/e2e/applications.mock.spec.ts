import { test, expect, type Page, type Route } from '@playwright/test'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'
import { assertNoHorizontalOverflow } from './support/quality-gates'

test.afterEach(async ({ page }) => { await page.goto('about:blank') })
const base = '/api/v1/plugins/kubernetes', appId = 'c998f361-458b-40ee-ab36-345c1a54230d'
const when = '2026-10-03T01:00:00Z', window = { from: '2026-10-03T00:00:00Z', to: '2026-10-03T01:00:00Z' }
const target = { clusterId: 4, apiGroup: 'apps', version: 'v1', resource: 'deployments', kind: 'Deployment', namespace: 'apps', name: 'checkout', uid: 'deployment-original', resourceVersion: '12' }
const query = new URLSearchParams({ applicationId: appId, contextId: 'evidence-context', evidenceApplicationId: appId, evidenceFrom: window.from, evidenceTo: window.to })
const appURL = `/kubernetes/applications?${query}`
type Recorded = { path: string; method: string; body: any; query: URLSearchParams }
async function success(route: Route, data: unknown, status = 200) { await route.fulfill({ status, json: { code: 0, data } }) }
async function fixture(page: Page) {
  await seedReadOnlySession(page); const ordinary = new WorkbenchApiMock(); await ordinary.install(page)
  const state = {
    calls: [] as Recorded[], timelineForbidden: false, bindingStatus: 'ready', bindStale: false,
    applications: [{ id: appId, name: 'checkout', owner: 'platform', environment: 'staging', businessSystem: 'shop', description: 'checkout application', visibility: 'shared', canManage: true, createdAt: when, updatedAt: when }],
    bindings: [{ bindingId: 'binding-1', kind: 'kubernetes', status: 'ready', resourceRef: target, displayName: 'checkout-visible-name', verifiedAt: when }] as any[], notes: [] as any[],
  }
  await page.route('**/api/v1/plugins/kubernetes/**', async route => {
    const req = route.request(), url = new URL(req.url()), path = url.pathname, method = req.method(), body = ['POST', 'PUT'].includes(method) ? req.postDataJSON() : undefined
    const record = () => { expect(req.headers().authorization).toBe('Bearer e2e-read-only-token'); state.calls.push({ path, method, body, query: url.searchParams }) }
    if (path === `${base}/resources/search`) { record(); await success(route, { items: [{ ref: target, status: 'Ready', observedAt: when }], total: 1, partial: false, statuses: [{ clusterId: 4, status: 'ready' }], snapshotAt: when }); return }
    if (path === `${base}/applications` && method === 'GET') { record(); await success(route, { items: state.applications, truncated: false }); return }
    if (path === `${base}/applications` && method === 'POST') { record(); const app = { visibility: 'shared', canManage: true, ...body, id: 'cf128ab0-3115-4fb2-b952-a3ce6c3707d8', createdAt: when, updatedAt: when }; state.applications.push(app); await success(route, app, 201); return }
    if (path.match(/\/applications\/[^/]+$/) && method === 'PUT') { record(); const index = state.applications.findIndex(app => path.endsWith(app.id)); state.applications[index] = { ...state.applications[index], ...body }; await success(route, state.applications[index]); return }
    if (path.match(/\/applications\/[^/]+$/) && method === 'DELETE') { record(); state.applications = state.applications.filter(app => !path.endsWith(app.id)); await success(route, {}); return }
    if (path.match(/\/applications\/[^/]+\/timeline$/)) {
      record(); if (state.timelineForbidden) { await route.fulfill({ status: 403, json: { code: 403, message: '当前无权读取此应用的证据' } }); return }
      const bindings = state.bindings.map(binding => state.bindingStatus === 'ready' ? binding : { bindingId: binding.bindingId, kind: binding.kind, status: state.bindingStatus })
      const sources = state.bindingStatus === 'ready' ? [
        { source: 'kubernetes.events', status: 'available' }, { source: 'resource-operations', status: 'empty' }, { source: 'custom-resource-audit', status: 'forbidden' }, { source: 'database-records', status: 'unavailable' },
        { source: 'kubernetes.resource-details', status: 'linked', link: { path: '/kubernetes/explorer', query: { clusterIds: '4', namespace: 'apps' } }, warningCode: 'linked_not_collected' },
      ].map(value => ({ bindingId: 'binding-1', collectedAt: when, items: [], truncated: false, ...value })) : [{ source: 'binding', bindingId: 'binding-1', status: 'forbidden', collectedAt: when, items: [], truncated: false }]
      const items = state.bindingStatus === 'ready' ? [
        { id: 'event-1', source: 'kubernetes.events', kind: 'KubernetesEvent', title: 'Kubernetes 事件：FailedScheduling', status: 'reported', severity: 'warning', eventTime: '2026-10-03T00:30:00Z', receivedAt: '2026-10-03T00:31:00Z', timeBasis: 'event_time' },
        { id: 'observation-1', source: 'kubernetes.observations', kind: 'Deployment', title: '本次读取的 Deployment 状态', status: 'observed', severity: 'info', eventTime: null, receivedAt: null, timeBasis: 'collected_at' },
      ].map(value => ({ ...value, bindingId: 'binding-1', collectedAt: when })) : []
      await success(route, { contextId: 'evidence-context', window: { from: url.searchParams.get('from'), to: url.searchParams.get('to') }, bindings, sources, items, notes: state.notes, notesAreUserStatements: true, notesTruncated: false, collectedAt: when }); return
    }
    if (path.endsWith('/bindings/preview') && method === 'POST') { record(); await success(route, body.kind === 'external' ? { bindingId: '', kind: 'external', status: 'ready', displayName: 'orders-db-verified', externalRef: { ...body.externalRef, identity: 'database-original-identity' }, verifiedAt: when } : { bindingId: '', kind: 'kubernetes', status: 'ready', displayName: 'checkout-current', resourceRef: body.resourceRef, verifiedAt: when }); return }
    if (path.endsWith('/bindings') && method === 'POST') {
      record(); if (state.bindStale) { await route.fulfill({ status: 409, json: { code: 409, message: '资源身份已经变化' } }); return }
      const binding = { bindingId: 'new-binding', ...body, status: 'ready', displayName: body.kind === 'external' ? 'orders-db-verified' : 'checkout-current', verifiedAt: when }; state.bindings.push(binding); await success(route, binding, 201); return
    }
    if (path.match(/\/bindings\/[^/]+$/) && method === 'DELETE') { record(); state.bindings = state.bindings.filter(binding => !path.endsWith(binding.bindingId)); await success(route, {}); return }
    if (path.endsWith('/notes') && method === 'POST') { record(); const note = { id: `note-${state.notes.length}`, ...body, createdAt: when }; state.notes.push(note); await success(route, note, 201); return }
    if (path.match(/\/notes\/[^/]+$/) && method === 'DELETE') { record(); state.notes = state.notes.filter(note => !path.endsWith(note.id)); await success(route, {}); return }
    await route.fallback()
  })
  return { state, check: () => ordinary.assertSafeAndHandled() }
}

test('应用默认创建为团队共享，包含负责人和环境，编辑与删除仅操作应用记录', async ({ page }) => {
  const f = await fixture(page); await page.goto(appURL)
  await expect(page.getByRole('heading', { name: '应用与故障证据', exact: true })).toBeVisible()
  await page.getByRole('button', { name: '新建应用', exact: true }).click(); let dialog = page.getByRole('dialog', { name: '新建应用', exact: true })
  for (const [label, value] of [['应用名称', 'payments'], ['应用负责人', 'payments-ops'], ['应用环境', 'test'], ['业务系统', 'billing'], ['应用说明', 'explicit application workspace']]) await dialog.getByRole('textbox', { name: label, exact: true }).fill(value)
  await dialog.getByRole('button', { name: '保存应用', exact: true }).click(); await expect(page.getByRole('heading', { name: 'payments', exact: true })).toBeVisible()
  expect(f.state.calls.find(call => call.path === `${base}/applications` && call.method === 'POST')?.body).toEqual({ name: 'payments', owner: 'payments-ops', environment: 'test', businessSystem: 'billing', description: 'explicit application workspace', visibility: 'shared' })
  await page.getByRole('button', { name: '编辑应用', exact: true }).click(); dialog = page.getByRole('dialog', { name: '编辑应用', exact: true }); await dialog.getByRole('textbox', { name: '应用环境', exact: true }).fill('staging'); await dialog.getByRole('button', { name: '保存应用', exact: true }).click()
  await expect(page.getByText(/负责人：payments-ops · 环境：staging/)).toBeVisible()
  await page.getByRole('button', { name: '删除应用', exact: true }).click(); dialog = page.getByRole('dialog', { name: '删除应用', exact: true }); await expect(dialog.getByText(/底层 Kubernetes 资源与外部资产不会被删除/)).toBeVisible(); await dialog.getByRole('button', { name: '删除应用', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'payments', exact: true })).toHaveCount(0)
  expect(f.state.calls.filter(call => call.method === 'DELETE').map(call => call.path)).toEqual([`${base}/applications/cf128ab0-3115-4fb2-b952-a3ce6c3707d8`])
  await assertNoHorizontalOverflow(page); f.check()
})

test('外部资产先核实身份，变更ID撤销确认，身份冲突须重新预览，解绑不删资产', async ({ page }) => {
  const f = await fixture(page); await page.goto(appURL); await page.getByRole('button', { name: '添加绑定', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '核实并绑定资源', exact: true }); await dialog.getByLabel('资产类型', { exact: true }).selectOption('database'); await dialog.getByRole('spinbutton', { name: '资产 ID', exact: true }).fill('7')
  await expect(dialog.getByRole('button', { name: '确认绑定', exact: true })).toBeDisabled(); await dialog.getByRole('button', { name: '核实目标身份', exact: true }).click()
  await expect(dialog.getByText('orders-db-verified', { exact: true })).toBeVisible(); const acknowledgement = '确认此身份属于当前应用，创建显式绑定。'; await dialog.getByText(acknowledgement, { exact: true }).click()
  await dialog.getByRole('spinbutton', { name: '资产 ID', exact: true }).fill('8'); await expect(dialog.getByRole('button', { name: '确认绑定', exact: true })).toBeDisabled(); await expect(dialog.getByText('orders-db-verified', { exact: true })).toHaveCount(0)
  await dialog.getByRole('spinbutton', { name: '资产 ID', exact: true }).fill('7'); await dialog.getByRole('button', { name: '核实目标身份', exact: true }).click(); await dialog.getByText(acknowledgement, { exact: true }).click(); f.state.bindStale = true; await dialog.getByRole('button', { name: '确认绑定', exact: true }).click()
  await expect(dialog.getByText(/资源身份已经变化；请重新核实身份后再绑定/)).toBeVisible(); await expect(dialog.getByRole('button', { name: '确认绑定', exact: true })).toBeDisabled()
  f.state.bindStale = false; await dialog.getByRole('button', { name: '核实目标身份', exact: true }).click(); await dialog.getByText(acknowledgement, { exact: true }).click(); await dialog.getByRole('button', { name: '确认绑定', exact: true }).click()
  const binding = page.getByTestId('binding-new-binding'); await expect(binding.getByText('orders-db-verified', { exact: true })).toBeVisible()
  expect(f.state.calls.filter(call => call.path.endsWith('/bindings')).map(call => call.body)).toEqual(Array(2).fill({ kind: 'external', externalRef: { kind: 'database', id: 7, identity: 'database-original-identity' } }))
  await binding.getByRole('button', { name: '解绑', exact: true }).click(); await page.getByRole('dialog', { name: '解除资源绑定', exact: true }).getByRole('button', { name: '确认解绑', exact: true }).click(); await expect(binding).toHaveCount(0)
  expect(f.state.calls.filter(call => call.method === 'DELETE').map(call => call.path)).toEqual([`${base}/applications/${appId}/bindings/new-binding`])
  await assertNoHorizontalOverflow(page); f.check()
})

test('来源覆盖与三种时间分别展示，来源跳转保留固定窗口，撤权与重建清除旧身份', async ({ page }) => {
  const f = await fixture(page); await page.goto(appURL)
  for (const label of ['已采集证据', '窗口内没有证据', '当前无权读取', '来源暂不可用', '仅提供来源入口，未采集数据']) await expect(page.getByText(label, { exact: true })).toBeVisible()
  const evidence = page.getByRole('region', { name: '证据时间线', exact: true }); await expect(evidence.getByText('事件时间', { exact: true }).first()).toBeVisible(); await expect(evidence.getByText('接收时间', { exact: true }).first()).toBeVisible(); await expect(evidence.getByText('采集时间', { exact: true }).first()).toBeVisible(); await expect(evidence.getByText('来源未提供', { exact: true })).toHaveCount(2)
  await page.getByRole('button', { name: '打开来源入口', exact: true }).click(); await expect(page).toHaveURL(/\/kubernetes\/explorer\?/)
  const targetURL = new URL(page.url()); expect(targetURL.searchParams.get('contextId')).toBe('evidence-context'); expect(Date.parse(targetURL.searchParams.get('evidenceFrom')!)).toBe(Date.parse(window.from)); expect(targetURL.searchParams.get('evidenceApplicationId')).toBe(appId)
  const banner = page.getByRole('complementary', { name: '故障上下文', exact: true }); await expect(banner.getByText(/本页数据仍按自身筛选条件展示/)).toBeVisible(); await banner.getByRole('button', { name: '返回应用时间线', exact: true }).click(); await expect(page.getByRole('heading', { name: '应用与故障证据', exact: true })).toBeVisible()
  expect(Date.parse(f.state.calls.filter(call => call.path.endsWith('/timeline')).at(-1)!.query.get('from')!)).toBe(Date.parse(window.from))
  f.state.bindingStatus = 'stale'; await page.getByRole('button', { name: '读取固定窗口', exact: true }).click(); await expect(page.getByText('目标已重建或身份变化，请重新绑定', { exact: true })).toBeVisible(); await expect(page.getByText('checkout-visible-name', { exact: true })).toHaveCount(0); await expect(page.getByText(/deployment-original/)).toHaveCount(0)
  f.state.bindingStatus = 'forbidden'; await page.getByRole('button', { name: '读取固定窗口', exact: true }).click(); await expect(page.getByText('无权读取，身份已隐藏', { exact: true })).toBeVisible()
  f.state.timelineForbidden = true; await page.getByRole('button', { name: '读取固定窗口', exact: true }).click(); await expect(page.getByText('当前无权读取此应用的证据', { exact: true })).toBeVisible(); await expect(page.getByText('checkout-visible-name', { exact: true })).toHaveCount(0)
  await assertNoHorizontalOverflow(page); f.check()
})

test('Explorer传递UID后再次核实绑定，人工事实判断措施验证单独记录，拒绝超过24小时窗口', async ({ page }) => {
  const f = await fixture(page); await page.goto('/kubernetes/explorer?clusterIds=4&namespace=apps'); await page.getByRole('button', { name: 'checkout', exact: true }).click(); await page.getByRole('dialog', { name: '资源速览', exact: true }).getByRole('button', { name: '绑定到应用', exact: true }).click()
  await expect(page).toHaveURL(/\/kubernetes\/applications\?/); expect(new URL(page.url()).searchParams.get('bindUid')).toBe(target.uid)
  await page.getByRole('button', { name: '添加绑定', exact: true }).click(); const dialog = page.getByRole('dialog', { name: '核实并绑定资源', exact: true }); await expect(dialog.getByRole('textbox', { name: '绑定UID', exact: true })).toHaveValue(target.uid)
  await dialog.getByRole('button', { name: '核实目标身份', exact: true }).click(); await dialog.getByText('确认此身份属于当前应用，创建显式绑定。', { exact: true }).click(); await dialog.getByRole('button', { name: '确认绑定', exact: true }).click()
  expect(f.state.calls.find(call => call.path.endsWith('/bindings/preview'))?.body).toEqual({ kind: 'kubernetes', resourceRef: target }); expect(f.state.calls.find(call => call.path.endsWith('/bindings'))?.body).toEqual({ kind: 'kubernetes', resourceRef: target })
  for (const [category, label] of [['fact', '事实'], ['assessment', '判断'], ['action', '措施'], ['verification', '验证']]) { await page.getByLabel('记录类型', { exact: true }).selectOption(category); await page.getByRole('textbox', { name: '处置记录内容', exact: true }).fill(`人工${label}记录`); await page.getByRole('button', { name: '保存记录', exact: true }).click(); await expect(page.getByText(`用户记录 · ${label}`, { exact: true })).toBeVisible() }
  expect(f.state.calls.filter(call => call.path.endsWith('/notes')).map(call => call.body.category)).toEqual(['fact', 'assessment', 'action', 'verification'])
  await page.getByLabel('证据窗口开始', { exact: true }).fill('2026-10-01T00:00'); await page.getByLabel('证据窗口结束', { exact: true }).fill('2026-10-03T01:00'); await expect(page.getByRole('button', { name: '读取固定窗口', exact: true })).toBeDisabled(); await expect(page.getByText(/结束必须晚于开始，且不超过 24 小时/)).toBeVisible()
  await assertNoHorizontalOverflow(page); f.check()
})

test('支持可视化检索多选绑定 K8s 资源，切换资源分层与复盘简报视图无横向溢出', async ({ page }) => {
  const f = await fixture(page); await page.goto(appURL)
  await page.getByRole('button', { name: '添加绑定', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '核实并绑定资源', exact: true })
  await dialog.getByLabel('绑定类型', { exact: true }).selectOption('kubernetes')
  await dialog.getByRole('button', { name: '检索集群资源', exact: true }).click()
  await expect(dialog.getByRole('listbox', { name: 'Kubernetes 候选资源', exact: true }).getByText('checkout', { exact: true })).toBeVisible()
  await dialog.getByRole('checkbox', { name: '选择 Deployment checkout', exact: true }).click()
  await dialog.getByRole('button', { name: '核实目标身份', exact: true }).click()
  await expect(dialog.getByText('checkout-current', { exact: true })).toBeVisible()
  await dialog.getByText('确认此身份属于当前应用，创建显式绑定。', { exact: true }).click()
  await dialog.getByRole('button', { name: '确认绑定', exact: true }).click()

  await page.getByRole('button', { name: /资源分层与下钻/ }).click()
  await expect(page.getByRole('region', { name: '应用资源分层拓扑', exact: true })).toBeVisible()
  await expect(page.getByText('工作负载与容器', { exact: false }).first()).toBeVisible()

  await page.getByRole('button', { name: /复盘记录与简报/ }).click()
  await expect(page.getByRole('region', { name: '故障复盘与简报导出', exact: true })).toBeVisible()
  await expect(page.getByText(/# 故障取证简报：checkout/)).toBeVisible()
  await assertNoHorizontalOverflow(page); f.check()
})
