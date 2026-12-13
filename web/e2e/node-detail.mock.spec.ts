import { expect, test, type Page } from '@playwright/test'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'
import AxeBuilder from '@axe-core/playwright'
import { mockMenus } from './fixtures/kubernetes'

const base = '/api/v1/plugins/kubernetes'
const nodeURL = '/kubernetes/clusters/4/nodes/worker-one?clusterName=Production&tab=pods'
const MiB = 1024 ** 2
const makePod = (name: string, extra: Record<string, unknown> = {}) => ({ name, uid: `${name}-uid`, namespace: 'apps', node: 'worker-one', status: 'Running', phase: 'Running', ready: '1/1', ip: '10.244.0.8', age: '3天', restarts: 0, ownerKind: 'ReplicaSet', cpuRequestMilli: 250, cpuLimitMilli: 1000, memoryRequestBytes: 128 * MiB, memoryLimitBytes: 512 * MiB, cpuUnbounded: false, memoryUnbounded: false, ...extra })

async function setup(page: Page, options: { readonly?: boolean; risky?: boolean; many?: boolean; podsGate?: Promise<void>; fromList?: boolean; metadataGate?: Promise<void> } = {}) {
  await seedReadOnlySession(page)
  const fallback = new WorkbenchApiMock(); await fallback.install(page)
  await page.route('**/api/v1/menus/user', route => route.fulfill({ json: { code: 0, data: [{ ...mockMenus[0], children: [...mockMenus[0].children, { ID: 109, parentId: 100, name: '工作负载', path: '/kubernetes/workloads', icon: 'Platform', status: 1, visible: 1 }] }] } }))
  const state = { nodeReads: 0, podsFinished: false, ownerRequests: 0, metadataFailed: false, schedulable: true, pdbBlocked: false, imagesFailed: false, imagesReads: 0, detailReads: 0, rebuilt: false, rebuiltAfterLookup: false, annotations: {} as Record<string, string>, writes: [] as Array<{ path: string; body: any }>, pods: options.many ? Array.from({ length: 13 }, (_, i) => makePod(`api-${String(i).padStart(2, '0')}`, { cpuRequestMilli: (i + 1) * 100 })) : [makePod('api-server'), makePod('node-exporter', { ownerKind: 'DaemonSet', cpuRequestMilli: 0, cpuLimitMilli: 0, memoryRequestBytes: 0, memoryLimitBytes: 0, cpuUnbounded: true, memoryUnbounded: true }), makePod('kube-apiserver', { namespace: 'kube-system', evictionBlockedReason: '静态 Pod 由节点管理，不能通过驱逐接口移除' })] }
  if (options.risky) state.pods = [makePod('standalone', { ownerKind: '', hasLocalData: true })]
  const operation = { id: 'drain-1', actorId: 1, kind: 'node-drain', status: 'Running', target: { clusterId: 4, name: 'worker-one', kind: 'Node' }, createdAt: '2026-10-11T01:00:00Z', updatedAt: '2026-10-11T01:00:00Z' }
  await page.route('**/api/v1/plugins/kubernetes/**', async route => {
    const req = route.request(), url = new URL(req.url()), path = url.pathname
    const success = (data: unknown) => route.fulfill({ json: { code: 0, data } })
    if (path.endsWith('/access')) return success({ clusterId: 4, userId: 1, platformAdmin: false, credentialReady: true, allNamespaces: true, namespaces: ['apps', 'kube-system'], clusterActions: options.readonly ? ['nodes.view'] : ['nodes.view', 'nodes.update', 'nodes.drain'], namespaceActions: { '*': options.readonly ? ['pods.view', 'workloads.view'] : ['pods.view', 'pods.evict', 'workloads.view'] }, namespaceRules: { '*': [{ apiGroups: ['*'], resources: ['*'], verbs: ['get', 'list', 'watch'] }] }, grants: [], warnings: [] })
    const node = { name: 'worker-one', uid: 'worker-one-uid', resourceVersion: '17', status: 'Ready', roles: 'worker', version: 'v1.35.0', internalIP: '192.168.1.20', cpuCapacity: '4', memoryCapacity: '8Gi', cpuAllocatableMilli: 4000, memoryAllocatableBytes: 8000 * MiB, podCount: state.pods.length, podCapacity: 110, labels: { 'kubernetes.io/hostname': 'worker-one' }, annotations: state.annotations, taints: [], schedulable: state.schedulable, osImage: 'Ubuntu 24.04 LTS', kernelVersion: '6.8.0', containerRuntime: 'containerd://2.0.0', age: '30天' }
    if (path.endsWith('/resources/nodes') && req.method() === 'GET') return success([node])
    if (path.endsWith('/resources/nodes/worker-one')) {
      state.nodeReads++
      if (options.metadataGate) await options.metadataGate
      if (state.metadataFailed) return route.fulfill({ status: 503, json: { code: 503, message: '节点信息暂不可用' } })
      const { podCount, ...metadata } = node
      return success(metadata)
    }
    if (path.endsWith('/pod-workloads')) {
      state.ownerRequests++
      return route.fulfill({ status: 503, json: { code: 503, message: '归属查询已停用' } })
    }
    if (path.endsWith('/resources/pods')) { expect(url.searchParams.get('nodeName')).toBe('worker-one'); if (options.podsGate) await options.podsGate; state.podsFinished = true; return success(state.pods) }
    if (path.endsWith('/resources/events')) { expect(url.searchParams.get('fieldSelector')).toBe('involvedObject.kind=Node,involvedObject.name=worker-one,involvedObject.uid=worker-one-uid'); return success([]) }
    if (path.endsWith('/resources/namespaces')) return success([{ name: 'apps' }, { name: 'kube-system' }])
    if (path.endsWith('/resources/workloads')) return success([{ name: 'api', namespace: 'apps', type: 'Deployment', replicas: 1, readyReplicas: 1, availableReplicas: 1, images: ['nginx'], createdAt: '2026-10-11T00:00:00Z' }, ...state.pods.map(pod => ({ ...pod, type: 'Pod', containers: '1/1', podStatus: 'Running', restartCount: 0, images: ['nginx'], createdAt: '2026-10-11T00:00:00Z' }))])
    const podDetail = path.match(/\/resources\/pods\/([^/]+)\/([^/]+)$/)
    if (podDetail) {
      state.detailReads++
      return success({ metadata: { namespace: podDetail[1], name: podDetail[2], uid: state.rebuilt || (state.rebuiltAfterLookup && state.detailReads > 1) ? 'replacement-uid' : `${podDetail[2]}-uid` }, spec: { containers: [{ name: 'api', image: 'nginx' }] }, status: { phase: 'Running', containerStatuses: [{ name: 'api', ready: true, restartCount: 0 }] } })
    }
    if (/\/resources\/pods\/[^/]+\/[^/]+\/events$/.test(path)) return success([])
    if (path.endsWith('/metrics')) return success({ cpuUsage: 0, memoryUsage: 0.24 })
    if (path.endsWith('/images')) {
      state.imagesReads++
      if (state.imagesFailed) return route.fulfill({ status: 403, json: { code: 403, message: '无权读取节点镜像' } })
      return success([{ names: ['registry.example.com/production/platform/api-server:v2.8.0', `registry.example.com/production/platform/api-server@sha256:${'a'.repeat(64)}`], sizeBytes: 248899208 }, { names: ['registry.k8s.io/pause:3.10'], sizeBytes: 1024 * 1024 }])
    }
    if (path.endsWith('/cordon') || path.endsWith('/uncordon')) { state.writes.push({ path, body: req.postDataJSON() }); state.schedulable = path.endsWith('/uncordon'); return success(null) }
    if (path.endsWith('/evict')) {
      state.writes.push({ path, body: req.postDataJSON() })
      if (state.pdbBlocked) return route.fulfill({ status: 429, json: { code: 429, message: 'Pod 中断预算（PDB）限制，驱逐暂未获准' } })
      state.pods = state.pods.filter(pod => pod.uid !== req.postDataJSON().uid)
      return success({ accepted: true })
    }
    if (path.endsWith('/resource-actions')) { state.writes.push({ path, body: req.postDataJSON() }); return success(operation) }
    if (path.endsWith('/resource-operations')) return success({ items: [operation] })
    if (path.endsWith('/resource-operations/drain-1')) return success(operation)
    if (path.endsWith('/resource-operations/drain-1/events')) return success({ items: [{ sequence: 1, type: 'progress', message: '正在执行 Pod 驱逐预检查', createdAt: operation.createdAt }] })
    await route.fallback()
  })
  await page.goto(options.fromList ? '/kubernetes/nodes?clusterId=4' : nodeURL)
  if (options.fromList) return { state, fallback }
  await expect(page.getByRole('heading', { name: 'worker-one', exact: true })).toBeVisible()
  if (!options.podsGate) await expect(page.locator('.pod-table')).toBeVisible()
  return { state, fallback }
}

test('节点资源展示、镜像搜索与窄屏布局', async ({ page }, testInfo) => {
  const { state, fallback } = await setup(page)
  await expect(page.locator('.stat-card').first()).toContainText('0%')
  await expect(page.locator('.allocation-card').first()).toContainText('500m')
  await expect(page.locator('.allocation-card').first()).toContainText('12.5%')
  await expect(page.locator('.pod-table')).toContainText('未限制')
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1)
  expect(overflow).toBe(false)
  expect(state.imagesReads).toBe(0)
  await page.screenshot({ path: testInfo.outputPath('node-pods.png'), fullPage: true })
  await page.getByRole('tab', { name: '镜像', exact: true }).click()
  await expect(page.locator('.image-table')).toContainText('api-server:v2.8.0')
  await expect(page.locator('.image-table')).toContainText(`sha256:${'a'.repeat(64)}`)
  await page.getByRole('textbox', { name: '搜索镜像' }).fill('pause')
  await expect(page.locator('.image-table')).not.toContainText('api-server:v2.8.0')
  await page.getByRole('textbox', { name: '搜索镜像' }).fill('')
  await page.screenshot({ path: testInfo.outputPath('node-images.png'), fullPage: true })
  expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1)).toBe(false)
  expect(state.writes).toEqual([]); fallback.assertSafeAndHandled()
})

test('暂停与恢复调度需确认，状态更新后可提交排空任务', async ({ page }) => {
  const { state, fallback } = await setup(page)
  await page.getByRole('button', { name: '暂停调度', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: '取消', exact: true }).click()
  await expect(dialog).not.toBeVisible()
  expect(state.writes).toHaveLength(0)
  await page.getByRole('button', { name: '暂停调度', exact: true }).click()
  await dialog.getByRole('button', { name: '暂停调度', exact: true }).click()
  await expect(dialog).not.toBeVisible()
  await expect(page.locator('.header-actions').getByRole('button', { name: '恢复调度', exact: true })).toBeEnabled()
  expect(state.schedulable).toBe(false)
  await page.getByRole('button', { name: '恢复调度', exact: true }).click()
  await dialog.getByRole('button', { name: '恢复调度', exact: true }).click()
  await expect(dialog).not.toBeVisible()
  await expect(page.getByRole('button', { name: '暂停调度', exact: true })).toBeEnabled()
  await page.getByRole('button', { name: '排空节点', exact: true }).click()
  await expect(dialog).toContainText('跳过 DaemonSet 和静态 Pod')
  await dialog.getByRole('button', { name: '排空节点', exact: true }).click()
  await expect(page.getByText('正在执行 Pod 驱逐预检查', { exact: true })).toBeVisible()
  const submitted = state.writes.at(-1)!.body
  expect(submitted.action).toBe('node-drain')
  expect(submitted.target.uid).toBe('worker-one-uid')
  expect(submitted.target.resourceVersion).toBe('17')
  expect(submitted.idempotencyKey).toBeTruthy()
  fallback.assertSafeAndHandled()
})

test('驱逐受 PDB 拒绝时保留原因，成功后刷新列表', async ({ page }) => {
  const { state, fallback } = await setup(page)
  state.pdbBlocked = true
  const row = page.locator('.pod-table .el-table__row').filter({ hasText: 'api-server' }).first()
  await row.getByRole('button', { name: '驱逐', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: '驱逐容器组', exact: true }).click()
  await expect(dialog).toContainText('Pod 中断预算（PDB）限制')
  expect(state.pods).toHaveLength(3)
  expect(state.writes[0]!.body.uid).toBe('api-server-uid')
  state.pdbBlocked = false
  await dialog.getByRole('button', { name: '驱逐容器组', exact: true }).click()
  await expect(dialog).not.toBeVisible()
  await expect(page.locator('.pod-table .pod-name').filter({ hasText: /^api-server$/ })).toHaveCount(0)
  const mirror = page.locator('.pod-table .el-table__row').filter({ hasText: 'kube-apiserver' }).first()
  await expect(mirror.getByRole('button', { name: '驱逐', exact: true })).toBeDisabled()
  fallback.assertSafeAndHandled()
})

test('无控制器及本地卷须明确确认', async ({ page }) => {
  const { state, fallback } = await setup(page, { risky: true })
  await page.locator('.pod-table').getByRole('button', { name: '驱逐', exact: true }).first().click()
  const dialog = page.getByRole('dialog'), confirm = dialog.getByRole('button', { name: '驱逐容器组', exact: true })
  await expect(confirm).toBeDisabled()
  await dialog.getByText('我确认此 Pod 没有控制器，驱逐后不会自动重建', { exact: true }).click()
  await expect(dialog.getByRole('checkbox', { name: /没有控制器/ })).toBeChecked()
  await expect(confirm).toBeDisabled()
  await dialog.getByText('我确认 emptyDir 数据会丢失，hostPath 数据可能无法随 Pod 迁移', { exact: true }).click()
  await confirm.click()
  await expect(dialog).not.toBeVisible()
  expect(state.writes[0]!.body).toMatchObject({ allowUnmanaged: true, deleteLocalData: true })
  fallback.assertSafeAndHandled()
})

test('只读权限保留查看能力，镜像失败可重试', async ({ page }) => {
  const { state, fallback } = await setup(page, { readonly: true })
  for (const name of ['暂停调度', '恢复调度', '排空节点']) await expect(page.getByRole('button', { name, exact: true })).toHaveCount(0)
  for (const button of await page.locator('.pod-table').getByRole('button', { name: '驱逐', exact: true }).all()) await expect(button).toBeDisabled()
  state.imagesFailed = true
  await page.getByRole('tab', { name: '镜像', exact: true }).click()
  await expect(page.getByText('无权读取节点镜像', { exact: true })).toBeVisible()
  state.imagesFailed = false
  await page.getByRole('button', { name: '刷新镜像', exact: true }).click()
  await expect(page.locator('.image-table')).toContainText('api-server:v2.8.0')
  expect(state.writes).toHaveLength(0); fallback.assertSafeAndHandled()
})

test('在后续页搜索会回到第一页', async ({ page }) => {
  const { fallback } = await setup(page, { many: true })
  await page.locator('.el-tab-pane:not([style*="display: none"]) .btn-next').click()
  await expect(page.locator('.pod-table')).toContainText('api-12')
  await page.getByRole('textbox', { name: '搜索容器组' }).fill('api-00')
  await expect(page.locator('.pod-table')).toContainText('api-00')
  await expect(page.locator('.pod-table .pod-name')).toHaveCount(1)
  fallback.assertSafeAndHandled()
})

test('CPU 排序作用于全部分页数据', async ({ page }) => {
  const { fallback } = await setup(page, { many: true })
  const sorter = page.getByRole('button', { name: /^按 CPU 请求 排序/ })
  await sorter.focus(); await page.keyboard.press('Enter'); await page.keyboard.press('Enter')
  await expect(page.locator('.pod-table .pod-name').first()).toHaveText('api-12')
  fallback.assertSafeAndHandled()
})

test('详情控件可访问性与键盘确认', async ({ page }) => {
  const { fallback } = await setup(page)
  const scan = await new AxeBuilder({ page }).include('.node-detail-container').withRules(['color-contrast', 'button-name', 'label']).analyze()
  expect(scan.violations.map(item => ({ id: item.id, nodes: item.nodes.map(node => ({ target: node.target, message: node.failureSummary })) })) ).toEqual([])
  const pause = page.getByRole('button', { name: '暂停调度', exact: true })
  await pause.focus(); await page.keyboard.press('Enter')
  await expect(page.getByRole('dialog', { name: '暂停调度', exact: true })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog')).not.toBeVisible()
  fallback.assertSafeAndHandled()
})

test('隧道地址展示协议和 IPv6，支持复制及未上报状态', async ({ page }, testInfo) => {
  const { state, fallback } = await setup(page)
  await page.getByRole('tab', { name: '基本信息', exact: true }).click()
  await expect(page.locator('.tunnel-addresses')).toHaveText('未上报')
  state.annotations = { 'projectcalico.org/IPv4IPIPTunnelAddr': '10.244.1.1', 'projectcalico.org/IPv4VXLANTunnelAddr': '10.244.1.2', 'projectcalico.org/IPv6VXLANTunnelAddr': 'fd00:1234:5678:90ab:cdef:1234:5678:90ab' }
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(page.locator('.tunnel-address')).toHaveCount(3)
  await expect(page.locator('.tunnel-addresses')).toContainText('VXLAN · IPv6')
  await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async (value: string) => { (window as any).__copiedTunnel = value } } }))
  await page.getByRole('button', { name: '复制 IPIP · IPv4 隧道地址 10.244.1.1', exact: true }).click()
  expect(await page.evaluate(() => (window as any).__copiedTunnel)).toBe('10.244.1.1')
  expect(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth + 1)).toBe(false)
  await page.screenshot({ path: testInfo.outputPath('node-tunnel-addresses.png'), fullPage: true })
  fallback.assertSafeAndHandled()
})

test('命名空间分列，Pod 链接精确定位详情并可返回', async ({ page }) => {
  const { state, fallback } = await setup(page)
  const table = page.locator('.pod-table')
  await expect(table.getByRole('columnheader', { name: '命名空间', exact: true })).toBeVisible()
  await expect(table.getByRole('columnheader', { name: '容器组名称（Pod）', exact: true })).toBeVisible()
  const podLink = page.getByRole('link', { name: '查看容器组 apps/api-server', exact: true })
  await expect(podLink).toHaveAttribute('href', /namespace=apps.*tab=pods.*uid=api-server-uid/)
  await podLink.focus(); await page.keyboard.press('Enter')
  await expect(page.getByRole('dialog', { name: 'Pod 详情: api-server', exact: true })).toBeVisible()
  await expect(page).toHaveURL(/\/kubernetes\/workloads\?.*clusterId=4.*namespace=apps/)
  await page.goBack()
  await expect(page.locator('.pod-table')).toBeVisible()
  expect(state.writes).toEqual([]); fallback.assertSafeAndHandled()
})

test('独立 Pod 保留查看入口', async ({ page }) => {
  const { fallback } = await setup(page, { risky: true })
  await expect(page.getByRole('link', { name: '查看容器组 apps/standalone', exact: true })).toBeVisible()
  await page.getByRole('link', { name: '查看容器组 apps/standalone', exact: true }).click()
  await expect(page.getByRole('dialog', { name: 'Pod 详情: standalone', exact: true })).toBeVisible()
  fallback.assertSafeAndHandled()
})

test('Pod 重建后拒绝打开同名替代资源', async ({ page }) => {
  const { state, fallback } = await setup(page)
  state.rebuilt = true
  await page.getByRole('link', { name: '查看容器组 apps/api-server', exact: true }).click()
  await expect(page.getByText('资源已删除或重建，请返回来源页面刷新后重试', { exact: true })).toBeVisible()
  await expect(page.getByRole('dialog', { name: 'Pod 详情: api-server', exact: true })).toHaveCount(0)
  fallback.assertSafeAndHandled()
})

test('打开 Pod 详情期间发生重建也不展示替代资源', async ({ page }) => {
  const { state, fallback } = await setup(page)
  state.rebuiltAfterLookup = true
  await page.getByRole('link', { name: '查看容器组 apps/api-server', exact: true }).click()
  await expect(page.getByRole('dialog')).toContainText('资源已删除或重建，请返回来源页面刷新后重试')
  await expect(page.getByRole('dialog').locator('.pod-detail-container')).toHaveCount(0)
  fallback.assertSafeAndHandled()
})


function requestGate() {
  let release!: () => void
  const promise = new Promise<void>(resolve => { release = resolve })
  return { promise, release }
}

test('Pod 请求等待期间先显示基本信息和指标，不显示虚假的空状态', async ({ page }, testInfo) => {
  const gate = requestGate()
  const { state, fallback } = await setup(page, { podsGate: gate.promise })
  await expect(page.locator('.node-meta')).toContainText('192.168.1.20')
  await expect(page.locator('.stat-card').first()).toContainText('0%')
  await expect(page.getByRole('tab', { name: '容器组', exact: true })).toBeVisible()
  await expect(page.getByText('正在读取容器组…', { exact: true })).toBeVisible()
  expect(state.podsFinished).toBe(false)
  await page.getByRole('tab', { name: '基本信息', exact: true }).click()
  await expect(page.getByText('Ubuntu 24.04 LTS', { exact: true })).toBeVisible()
  await page.screenshot({ path: testInfo.outputPath('node-fast-overview.png'), fullPage: true })
  expect(state.podsFinished).toBe(false)
  gate.release()
  await page.getByRole('tab', { name: /^容器组/ }).click()
  await expect(page.locator('.pod-table')).toContainText('api-server')
  fallback.assertSafeAndHandled()
})

test('移除所属工作负载列及归属请求，刷新和搜索仍可使用', async ({ page }) => {
  const { state, fallback } = await setup(page)
  const table = page.locator('.pod-table')
  await expect(table.getByRole('columnheader', { name: '所属工作负载', exact: true })).toHaveCount(0)
  await expect(page.locator('.allocation-card').first()).toContainText('500m')
  await expect(page.getByRole('link', { name: '查看容器组 apps/api-server', exact: true })).toBeVisible()
  await page.locator('.header-actions').getByRole('button', { name: '刷新', exact: true }).click()
  await expect.poll(() => state.nodeReads).toBe(2)
  await expect(page.getByRole('button', { name: '暂停调度', exact: true })).toBeEnabled()
  await page.getByRole('textbox', { name: '搜索容器组', exact: true }).fill('kube-system')
  await expect(table).toContainText('kube-apiserver')
  await expect(table).not.toContainText('api-server')
  await expect(table).not.toContainText('正在读取归属')
  expect(state.ownerRequests).toBe(0)
  fallback.assertSafeAndHandled()
})

test('从列表进入即显示节点快照，最新状态确认前禁用维护操作', async ({ page }, testInfo) => {
  const gate = requestGate()
  const { state, fallback } = await setup(page, { fromList: true, metadataGate: gate.promise })
  await expect(page.getByText('worker-one', { exact: true })).toBeVisible()
  // The route chunk is warmed by the list; measure from the actual click event to paint.
  await page.evaluate(() => {
    document.addEventListener('click', () => {
      if (document.querySelector('.node-detail-container')) return
      const begin = performance.now()
      const observer = new MutationObserver(() => {
        if (document.querySelector('.node-meta')?.textContent?.includes('192.168.1.20')) {
          requestAnimationFrame(() => { (window as any).__nodeFirstPaint = performance.now() - begin })
          observer.disconnect()
        }
      })
      observer.observe(document.body, { childList: true, subtree: true })
    }, { once: true, capture: true })
  })
  await page.getByText('worker-one', { exact: true }).click()
  await expect(page.locator('.node-meta')).toContainText('192.168.1.20')
  await expect(page.getByRole('button', { name: '排空节点', exact: true })).toBeDisabled()
  await expect(page.getByRole('button', { name: '暂停调度', exact: true })).toBeDisabled()
  await expect(page.getByText('Ubuntu 24.04 LTS', { exact: true })).toBeVisible()
  await expect.poll(() => page.evaluate(() => (window as any).__nodeFirstPaint)).toBeGreaterThan(0)
  const duration = await page.evaluate(() => (window as any).__nodeFirstPaint as number)
  await testInfo.attach('node-navigation-timing', { body: JSON.stringify({ simulatedAPI: true, firstPaintMs: duration }), contentType: 'application/json' })
  console.log(`Node navigation with mocked API (${testInfo.project.name}): ${duration.toFixed(1)} ms`)
  expect(duration).toBeLessThan(500)
  expect(state.nodeReads).toBe(1)
  gate.release()
  await expect(page.getByRole('button', { name: '暂停调度', exact: true })).toBeEnabled()
  fallback.assertSafeAndHandled()
})

test('刷新失败保留已显示内容，并禁用未确认的维护操作', async ({ page }) => {
  const { state, fallback } = await setup(page)
  await expect(page.getByRole('button', { name: '暂停调度', exact: true })).toBeEnabled()
  state.metadataFailed = true
  await page.locator('.header-actions').getByRole('button', { name: '刷新', exact: true }).click()
  await expect(page.getByText('显示上次信息，请刷新重试', { exact: true })).toBeVisible()
  await expect(page.locator('.node-meta')).toContainText('192.168.1.20')
  await expect(page.locator('.pod-table')).toContainText('api-server')
  await expect(page.getByRole('button', { name: '暂停调度', exact: true })).toBeDisabled()
  fallback.assertSafeAndHandled()
})
