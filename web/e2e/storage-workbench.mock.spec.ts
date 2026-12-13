import { expect, test, type Page } from '@playwright/test'
import AxeBuilder from '@axe-core/playwright'
import { mockCluster, mockMenus, mockUser } from './fixtures/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'
import { assertNoHorizontalOverflow, BrowserDiagnostics } from './support/quality-gates'

const gap = {
  code: 'usage_metrics_missing',
  count: 1,
  message: '缺少 PVC 用量指标',
  suggestion: '检查 Prometheus 是否采集了此 PVC 的 kubelet_volume_stats 指标'
}
const volumes = [
  {
    ref: {
      clusterId: 4,
      apiGroup: '',
      version: 'v1',
      resource: 'persistentvolumeclaims',
      kind: 'PersistentVolumeClaim',
      namespace: 'prod',
      name: 'db',
      uid: 'db-uid',
      resourceVersion: '1'
    },
    id: 'claim:db',
    name: 'db',
    namespace: 'prod',
    kind: 'claim',
    pvcName: 'db',
    pvName: 'pvc-db-01',
    relationStatus: 'bound',
    requestedBytes: '107374182400',
    capacityBytes: '107374182400',
    phase: 'Bound',
    storageClass: 'fast',
    consumerStatus: 'collected',
    consumerCount: 1,
    consumerNames: ['mysql-0'],
    dataGaps: [],
    usage: {
      status: 'collected',
      usagePercent: 91,
      usedBytes: '97710505984',
      capacityBytes: '107374182400',
      scope: 'pvc'
    },
    findings: [{ severity: 'warning', message: '用量达到 91%' }]
  },
  {
    ref: {
      clusterId: 4,
      apiGroup: '',
      version: 'v1',
      resource: 'persistentvolumeclaims',
      kind: 'PersistentVolumeClaim',
      namespace: 'prod',
      name: 'archive-data',
      uid: 'archive-uid',
      resourceVersion: '1'
    },
    id: 'claim:archive-data',
    name: 'archive-data',
    namespace: 'prod',
    kind: 'claim',
    pvcName: 'archive-data',
    pvName: 'pvc-archive-02',
    relationStatus: 'bound',
    requestedBytes: '85899345920',
    capacityBytes: '85899345920',
    phase: 'Bound',
    storageClass: 'fast',
    consumerStatus: 'collected',
    consumerCount: 1,
    dataGaps: [gap],
    consumerNames: ['archive-0'],
    usage: { status: 'not_collected', reason: 'usage_metrics_missing' },
    findings: []
  }
]
const status = { kubernetesApi: 'ok', prometheus: 'ok', metrics: 'partial', consumers: 'collected' }
const policy = {
  ref: {
    clusterId: 4,
    apiGroup: 'storage.k8s.io',
    version: 'v1',
    resource: 'storageclasses',
    kind: 'StorageClass',
    namespace: '',
    name: 'fast',
    uid: 'fast-uid',
    resourceVersion: '1'
  },
  name: 'fast',
  isDefault: true,
  provisioner: 'example.csi',
  allowExpansion: true,
  volumeCount: 2,
  attentionCount: 1,
  relatedVolumesStatus: 'complete',
  attentionStatus: 'partial',
  usageCollected: 1,
  usageTotal: 2,
  dataGaps: [gap],
  findings: []
}
const datasourcePath = `/api/v1/plugins/kubernetes/clusters/${mockCluster.id}/datasources/prometheus`

async function setup(page: Page, admin = false) {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  const diagnostics = new BrowserDiagnostics()
  diagnostics.install(page)
  const requests: URL[] = []
  await page.route('**/api/v1/profile', (route) =>
    route.fulfill({ json: { code: 0, data: { ...mockUser, roles: [{ code: admin ? 'admin' : 'viewer' }] } } })
  )
  await page.route('**/api/v1/menus/user', (route) =>
    route.fulfill({
      json: {
        code: 0,
        data: [
          {
            ...mockMenus[0],
            children: [
              ...mockMenus[0].children,
              {
                ID: 102,
                name: '存储管理',
                path: '/kubernetes/storage',
                icon: 'Coin',
                parentId: 100,
                status: 1,
                visible: 1
              }
            ]
          }
        ]
      }
    })
  )
  await page.route('**/storage/v3/**', async (route) => {
    const url = new URL(route.request().url())
    requests.push(url)
    let data: unknown
    if (url.pathname.endsWith('/capabilities')) {
      await route.fulfill({
        json: {
          code: 0,
          data: {
            platformAdmin: admin,
            actions: {
              'pvc.create': { available: true },
              'pvc.expand': { available: true },
              'storageclass.create': { available: admin }
            }
          }
        }
      })
      return
    }
    if (url.pathname.includes('/resources/')) {
      const ref = volumes.find((v) => url.pathname.includes(`/PersistentVolumeClaim/${v.name}`))?.ref || policy.ref
      if (url.pathname.endsWith('/events'))
        data = {
          items: [
            {
              uid: 'event-1',
              involvedUID: ref.uid,
              type: 'Warning',
              reason: 'FailedMount',
              message: '卷等待挂载',
              count: 3,
              lastTimestamp: '2026-10-04T01:00:00Z',
              collectedAt: '2026-10-04T01:00:01Z',
              timeBasis: 'event_time'
            }
          ],
          truncated: false
        }
      else if (url.pathname.endsWith('/changes')) data = { items: [], scope: 'current_actor', limit: 100 }
      else if (url.pathname.endsWith('/usage-history'))
        data = {
          supported: false,
          status: 'not_collected',
          reason: 'prometheus_not_configured',
          summary: { pointCount: 0 },
          points: []
        }
      else
        data = {
          ref,
          observedAt: '2026-10-04T01:00:01Z',
          overview: { phase: 'Bound', requestedBytes: '10737418240', capacityBytes: '10737418240' },
          relations: [{ ref: policy.ref, relation: 'provisioned-by', verifiedAt: '2026-10-04T01:00:01Z' }],
          consumers: [],
          findings: [],
          dataGaps: [],
          sources: [{ source: 'primary', state: 'ready', observedAt: '2026-10-04T01:00:01Z', truncated: false }],
          yaml: 'apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata:\n  name: db\n'
        }
      await route.fulfill({ json: { code: 0, data } })
      return
    }
    if (url.pathname.includes('/csi/'))
      data = { items: [], total: 0, totalComplete: true, observedAt: '2026-10-04T01:00:01Z', sources: [] }
    else if (url.pathname.endsWith('/snapshots') || url.pathname.endsWith('/snapshot-classes'))
      data = {
        items: [
          {
            ref: {
              ...volumes[0].ref,
              kind: 'VolumeSnapshot',
              name: 'db',
              uid: 'snapshot-db',
              apiGroup: 'snapshot.storage.k8s.io',
              resource: 'volumesnapshots'
            },
            overview: { readyToUse: true, sourcePVC: 'db', snapshotClass: 'daily' }
          }
        ],
        total: 1,
        totalComplete: true,
        observedAt: '2026-10-04T01:00:01Z',
        sources: []
      }
    else if (url.pathname.endsWith('/classes'))
      data = { snapshotAt: '2026-09-14T12:00:00Z', dataStatus: status, items: [policy], total: 1 }
    else {
      const rows = volumes.filter(
        (volume) =>
          (!url.searchParams.get('usage') || volume.dataGaps.length) &&
          (!url.searchParams.get('attention') || volume.findings.length)
      )
      data = {
        snapshotAt: '2026-09-14T12:00:00Z',
        dataStatus: status,
        items: rows,
        total: rows.length,
        page: 1,
        pageSize: 20,
        summary: {
          total: 2,
          attention: 1,
          pending: 0,
          lost: 0,
          released: 0,
          failed: 0,
          usageCollected: 1,
          usageTotal: 2
        },
        facets: {
          namespaces: [{ value: 'prod', count: 2 }],
          storageClasses: [{ value: 'fast', count: 2 }],
          statuses: [{ value: 'Bound', count: 2 }]
        }
      }
    }
    await route.fulfill({ json: { code: 0, data } })
  })
  return { api, diagnostics, requests }
}

test('存储类分别展示问题和覆盖率，并跳转到缺失卷及原因', async ({ page }, testInfo) => {
  const { api, diagnostics, requests } = await setup(page)
  await page.goto('/kubernetes/storage?clusterId=4&tab=policies')
  await expect(page.getByRole('button', { name: '已发现 1 个卷待处理' })).toBeVisible()
  await expect(page.getByRole('button', { name: '1 个缺少单卷用量' })).toBeVisible()
  await expect(page.getByText('诊断数据不完整')).toHaveCount(0)
  await page.screenshot({ path: testInfo.outputPath('storage-policies.png'), fullPage: true })
  await page.getByRole('button', { name: '1 个缺少单卷用量' }).click()
  await expect(page).toHaveURL(/usage=missing/)
  await expect(page.getByRole('button', { name: /archive-data/ })).toBeVisible()
  expect(requests.at(-1)?.searchParams.get('storageClass')).toBe('fast')
  await expect(page.getByText('已检查项未发现异常')).toBeVisible()
  await page.getByRole('button', { name: /archive-data/ }).click()
  await expect(page.getByText('数据缺失原因（1）')).toBeVisible()
  await expect(page.getByText(gap.suggestion)).toBeVisible()
  await expect(page.locator('.el-drawer:visible')).toHaveCSS('transform', 'none')
  await assertNoHorizontalOverflow(page)
  await page.screenshot({ path: testInfo.outputPath('storage-missing-detail.png'), fullPage: true })
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('完整详情可深链刷新并保留故障窗口，返回列表保留筛选', async ({ page }, testInfo) => {
  const { api, diagnostics, requests } = await setup(page)
  const windowQuery =
    'contextId=case-1&evidenceApplicationId=app-1&evidenceFrom=2026-10-04T00%3A00%3A00Z&evidenceTo=2026-10-04T02%3A00%3A00Z'
  await page.goto(
    `/kubernetes/storage?clusterId=4&tab=volumes&namespace=prod&q=db&open=detail&detailKind=PersistentVolumeClaim&detailNamespace=prod&detailName=db&detailUID=db-uid&detailTab=overview&${windowQuery}`
  )
  await expect(page.getByRole('region', { name: '存储资源完整详情' })).toBeVisible()
  await expect(page.getByText('UID db-uid', { exact: false })).toBeVisible()
  await page.screenshot({ path: testInfo.outputPath('storage-overview-detail.png'), fullPage: true })
  await page.getByRole('tab', { name: '事件诊断' }).click()
  await expect(page.getByText('FailedMount · 3 次')).toBeVisible()
  expect(requests.findLast((url) => url.pathname.endsWith('/events'))?.searchParams.get('from')).toBe(
    '2026-10-04T00:00:00Z'
  )
  await page.reload()
  await expect(page.getByText('FailedMount · 3 次')).toBeVisible()
  await page.getByRole('tab', { name: 'YAML', exact: true }).click()
  await expect(page.locator('.yaml-view')).toContainText('kind: PersistentVolumeClaim')
  await assertNoHorizontalOverflow(page)
  await page.screenshot({ path: testInfo.outputPath('storage-full-detail.png'), fullPage: true })
  await page.getByRole('button', { name: '返回列表', exact: true }).click()
  await expect(page.getByRole('button', { name: /archive-data/ })).toBeVisible()
  const url = new URL(page.url())
  expect(url.searchParams.get('namespace')).toBe('prod')
  expect(url.searchParams.get('q')).toBe('db')
  expect(url.searchParams.get('contextId')).toBe('case-1')
  expect(url.searchParams.has('detailUID')).toBe(false)
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('已保存的数据源对闲置卷解释缺失原因，不误导重新配置或显示零用量', async ({ page }, testInfo) => {
  const { api, diagnostics } = await setup(page)
  const inactiveVolume = {
    ...volumes[1], consumerCount: 0, consumerNames: [],
    usage: { status: 'not_collected', reason: 'usage_metrics_missing', scope: 'backend', sharedBackend: true },
    findings: [{ code: 'usage_metrics_missing', severity: 'info', message: '当前 PVC 未找到 kubelet volume stats 指标', suggestion: '确认 kubelet 指标是否已被 Prometheus 采集' }]
  }
  await page.route('**/storage/v3/volumes*', (route) => route.fulfill({ json: { code: 0, data: {
    snapshotAt: '2026-10-11T05:32:03Z', dataStatus: status, totalComplete: true,
    items: [inactiveVolume], total: 1, page: 1, pageSize: 20,
    summary: { total: 2, attention: 0, pending: 0, lost: 0, released: 0, failed: 0, usageCollected: 1, usageTotal: 2 },
    facets: { namespaces: [], storageClasses: [], statuses: [] }
  } } }))
  await page.goto('/kubernetes/storage?clusterId=4&usage=missing')
  await expect(page.getByText('部分卷暂无完整用量', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: /用量覆盖/ })).toContainText('1 / 2')
  await expect(page.getByRole('status')).toContainText('Prometheus 查询正常')
  const row = page.getByRole('row').filter({ has: page.getByRole('button', { name: /archive-data/ }) })
  await expect(row).toContainText('无活跃使用方，暂无实时用量')
  await expect(row).toContainText('仅共享存储指标')
  await expect(row.locator('.el-progress')).toHaveCount(0)
  await expect(row).not.toContainText('0 B')
  await page.getByRole('button', { name: /archive-data/ }).click()
  const drawer = page.locator('.el-drawer:visible')
  await expect(drawer).toContainText('重新保存数据源不会补齐')
  await expect(drawer).toContainText('未采集不代表用量为 0')
  await expect(drawer.getByRole('button', { name: '打开数据源设置' })).toHaveCount(0)
  await expect(drawer.getByText('确认 kubelet 指标是否已被 Prometheus 采集')).toHaveCount(0)
  await expect(drawer).toHaveCSS('transform', 'none')
  await assertNoHorizontalOverflow(page)
  await page.screenshot({ path: testInfo.outputPath('storage-inactive-usage.png'), fullPage: true })
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('闲置卷遇到数据源查询失败仍保留故障提示与配置入口', async ({ page }) => {
  const { api, diagnostics } = await setup(page)
  const errorGap = { code: 'usage_metrics_error', message: '用量指标查询失败', suggestion: '在集群数据源设置中测试连接，并检查 Prometheus 查询权限与服务状态' }
  await page.route('**/storage/v3/volumes*', (route) => route.fulfill({ json: { code: 0, data: {
    snapshotAt: '2026-10-11T05:32:03Z', dataStatus: { ...status, prometheus: 'error', metrics: 'error' },
    items: [{ ...volumes[1], consumerCount: 0, consumerNames: [], usage: { status: 'error', reason: 'usage_metrics_error' }, dataGaps: [errorGap] }],
    total: 1, page: 1, pageSize: 20,
    summary: { total: 2, attention: 0, pending: 0, lost: 0, released: 0, failed: 0, usageCollected: 0, usageTotal: 2 },
    facets: { namespaces: [], storageClasses: [], statuses: [] }
  } } }))
  await page.goto('/kubernetes/storage?clusterId=4&usage=missing')
  await expect(page.getByText('指标降级', { exact: true })).toBeVisible()
  await expect(page.getByText('Prometheus 查询正常', { exact: false })).toHaveCount(0)
  await expect(page.getByText('无活跃使用方，暂无实时用量', { exact: true })).toHaveCount(0)
  await page.getByRole('button', { name: /archive-data/ }).click()
  await expect(page.locator('.el-drawer:visible')).toContainText(errorGap.suggestion)
  await page.getByRole('button', { name: '打开数据源设置' }).click()
  await expect(page.getByText('请联系平台管理员配置数据源')).toBeVisible()
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('预览可进入独立详情，存储类关系链接保留上下文', async ({ page }) => {
  const { api, diagnostics } = await setup(page)
  await page.goto('/kubernetes/storage?clusterId=4&namespace=prod')
  await page.getByRole('button', { name: /archive-data/ }).click()
  await page.getByRole('button', { name: '打开完整详情' }).click()
  await expect(page).toHaveURL(/detailUID=archive-uid/)
  await page.getByRole('tab', { name: '绑定关系' }).click()
  await page.getByRole('button', { name: 'StorageClass / fast' }).click()
  await expect(page).toHaveURL(/detailUID=fast-uid/)
  await expect(page.getByRole('region', { name: '存储资源完整详情' })).toBeVisible()
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('问题跳转和摘要筛选可以切换，URL 保留策略范围', async ({ page }) => {
  const { api, diagnostics } = await setup(page)
  await page.goto('/kubernetes/storage?clusterId=4&tab=policies')
  await page.getByRole('button', { name: '已发现 1 个卷待处理' }).click()
  await expect(page).toHaveURL(/attention=true/)
  await expect(page.getByText('用量达到 91%')).toBeVisible()
  await page.getByRole('button', { name: /用量覆盖/ }).click()
  await expect(page).toHaveURL(/usage=missing/)
  expect(new URL(page.url()).searchParams.has('attention')).toBe(false)
  await page.getByRole('button', { name: /当前范围全部卷/ }).click()
  await expect(page.getByRole('button', { name: /archive-data/ })).toBeVisible()
  await expect(page.getByText('用量达到 91%')).toBeVisible()
  expect(new URL(page.url()).searchParams.get('storageClass')).toBe('fast')
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('数据源设置明确限制只读账号', async ({ page }) => {
  const { api, diagnostics } = await setup(page)
  await page.goto('/kubernetes/storage?clusterId=4')
  await page.getByRole('button', { name: '存储设置', exact: true }).click()
  await page.getByRole('menuitem', { name: '数据源设置', exact: true }).click()
  await expect(page.getByText('请联系平台管理员配置数据源')).toBeVisible()
  await expect(page.getByRole('button', { name: '测试并保存' })).toHaveCount(0)
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('显式无权集群不会回退或读取其他集群', async ({ page }) => {
  const { api, diagnostics, requests } = await setup(page)
  await page.goto('/kubernetes/storage?clusterId=999')
  await expect(page.getByText('目标集群不可访问', { exact: true })).toBeVisible()
  expect(new URL(page.url()).searchParams.get('clusterId')).toBe('999')
  expect(requests).toHaveLength(0)
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('刷新时权限失效立即清除旧详情', async ({ page }) => {
  const { api, diagnostics } = await setup(page)
  await page.goto('/kubernetes/storage?clusterId=4')
  await page.getByRole('button', { name: /archive-data/ }).click()
  await expect(page.locator('.el-drawer:visible')).toBeVisible()
  await page.route('**/storage/v3/volumes*', (route) =>
    route.fulfill({ status: 403, json: { code: 403, message: '存储资源读取权限已失效' } })
  )
  await page.getByRole('button', { name: '刷新', exact: true }).dispatchEvent('click')
  await expect(page.locator('.el-drawer:visible')).toHaveCount(0)
  await expect(page.getByText('当前账号没有读取该集群存储资源的权限')).toBeVisible()
  api.assertSafeAndHandled()
  expect(
    diagnostics.issues.filter(
      (issue) =>
        !(
          (issue.kind === 'response' && /^403 GET .*\/storage\/v3\/volumes/.test(issue.message)) ||
          (issue.kind === 'console' && /Failed to load resource:.*403/.test(issue.message))
        )
    )
  ).toEqual([])
})

test('管理员加载已有连接，测试与保存使用独立接口', async ({ page }, testInfo) => {
  const { api, diagnostics } = await setup(page, true)
  const calls: { method: string; body: Record<string, unknown> | null }[] = []
  await page.route(
    (url) => url.pathname.startsWith(datasourcePath),
    async (route) => {
      const method = route.request().method()
      calls.push({ method, body: method === 'GET' ? null : route.request().postDataJSON() })
      const binding = {
        bound: true,
        scope: 'dedicated',
        accessMode: 'kube_api_proxy',
        namespace: 'monitoring',
        serviceName: 'prometheus',
        servicePort: 9090,
        logicalUrl: 'http://prometheus.monitoring.svc:9090',
        labelMapping: { node: 'instance' }
      }
      await route.fulfill({
        json: {
          code: 0,
          data: {
            bound: true,
            binding,
            status: method === 'GET' ? 'Configured' : 'Ready',
            message: method === 'PUT' ? 'Prometheus 数据源已保存' : '连接测试通过'
          }
        }
      })
    }
  )
  await page.goto('/kubernetes/storage?clusterId=4')
  await page.getByRole('button', { name: '存储设置', exact: true }).click()
  await page.getByRole('menuitem', { name: '数据源设置', exact: true }).click()
  await expect(page.getByRole('textbox', { name: 'Service 名称' })).toHaveValue('prometheus')
  await page.getByRole('button', { name: '测试连接', exact: true }).click()
  await expect(page.getByText('连接测试通过', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '测试并保存' }).click()
  await expect(page.getByText('Prometheus 数据源已保存')).toBeVisible()
  expect(calls.map((call) => call.method)).toEqual(['GET', 'POST', 'PUT'])
  expect(calls[2]?.body?.labelMapping).toEqual({ node: 'instance' })
  await assertNoHorizontalOverflow(page)
  await page.screenshot({ path: testInfo.outputPath('storage-datasource.png'), fullPage: true })
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('数据源加载失败时禁止覆盖，连接测试失败后可以重试', async ({ page }) => {
  const { api, diagnostics } = await setup(page, true)
  let reads = 0
  let writes = 0
  await page.route(
    (url) => url.pathname.startsWith(datasourcePath),
    async (route) => {
      if (route.request().method() === 'GET') {
        reads++
        if (reads === 1) return route.fulfill({ json: { code: 500, message: '读取配置失败，请重试' } })
        return route.fulfill({
          json: {
            code: 0,
            data: {
              bound: true,
              binding: {
                scope: 'dedicated',
                accessMode: 'kube_api_proxy',
                namespace: 'monitoring',
                serviceName: 'prometheus',
                servicePort: 9090
              }
            }
          }
        })
      }
      writes++
      return route.fulfill({ json: { code: 422, message: '连接未通过检查，配置未保存' } })
    }
  )
  await page.goto('/kubernetes/storage?clusterId=4')
  await page.getByRole('button', { name: '存储设置', exact: true }).click()
  await page.getByRole('menuitem', { name: '数据源设置', exact: true }).click()
  await expect(page.getByText('读取配置失败，请重试')).toBeVisible()
  await expect(page.getByRole('button', { name: '测试并保存' })).toBeDisabled()
  expect(writes).toBe(0)
  await page.getByRole('button', { name: '重新加载' }).click()
  await expect(page.getByRole('textbox', { name: 'Service 名称' })).toHaveValue('prometheus')
  await page.getByRole('button', { name: '测试并保存' }).click()
  await expect(page.getByText('连接未通过检查，配置未保存')).toBeVisible()
  await expect(page.getByRole('button', { name: '测试并保存' })).toBeEnabled()
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('创建向导修改输入使计划失效，确认后同标识恢复不重复提交', async ({ page }) => {
  const { api, diagnostics } = await setup(page)
  let planned = 0
  let submitted = 0
  let firstKey = ''
  const plan = {
    id: '11111111-1111-4111-8111-111111111111',
    hash: 'a'.repeat(64),
    action: 'pvc.create',
    target: { ...volumes[0].ref, name: 'new-data', uid: '' },
    expiresAt: '2099-01-01T00:00:00Z',
    summary: { capacity: '10Gi' },
    risks: ['测试风险说明'],
    sources: [],
    completionGoal: 'object_created'
  }
  await page.route('**/storage/v3/plans', async (route) => {
    planned++
    await route.fulfill({ json: { code: 0, data: plan } })
  })
  await page.route('**/storage/v3/operations', async (route) => {
    submitted++
    firstKey = route.request().postDataJSON().idempotencyKey
    await route.fulfill({ status: 503, json: { code: 503, message: '提交结果待核实' } })
  })
  await page.route('**/storage/v3/plans/*', (route) =>
    route.fulfill({ json: { code: 0, data: { ...plan, operationId: 'op-created' } } })
  )
  await page.route('**/resource-operations*', (route) => route.fulfill({ json: { code: 0, data: { items: [] } } }))
  await page.route('**/resource-operations/op-created', (route) =>
    route.fulfill({
      json: {
        code: 0,
        data: {
          id: 'op-created',
          kind: 'storage.pvc.create',
          target: plan.target,
          status: 'Pending',
          createdAt: '2026-10-04T01:00:00Z'
        }
      }
    })
  )
  await page.route('**/resource-operations/op-created/events*', (route) =>
    route.fulfill({ json: { code: 0, data: { items: [] } } })
  )
  await page.goto('/kubernetes/storage?clusterId=4')
  await page.getByRole('button', { name: '创建 PVC', exact: true }).click()
  const drawer = page.locator('.el-drawer:visible')
  await drawer.getByLabel('新资源名称').fill('new-data')
  await drawer.getByRole('button', { name: '生成预检查计划' }).click()
  await expect(drawer.getByText('测试风险说明')).toBeVisible()
  await drawer.getByRole('button', { name: '修改参数' }).click()
  await drawer.getByLabel('目标容量').fill('20Gi')
  await expect(drawer.getByText('测试风险说明')).toHaveCount(0)
  await drawer.getByRole('button', { name: '生成预检查计划' }).click()
  await drawer.getByRole('button', { name: '继续确认' }).click()
  await drawer.getByText('已核对目标身份、变更内容和风险').click()
  await drawer.getByLabel('确认存储目标名称').fill('new-data')
  await drawer.getByRole('button', { name: '确认并提交任务' }).click()
  await expect(drawer.getByRole('button', { name: '使用原计划恢复提交结果' })).toBeVisible()
  await drawer.getByRole('button', { name: '使用原计划恢复提交结果' }).click()
  await expect(page).toHaveURL(/operationId=op-created/)
  await page.getByRole('dialog', { name: '我的资源操作' }).getByRole('button', { name: '关闭此对话框' }).click()
  expect(submitted).toBe(1)
  expect(planned).toBe(2)
  expect(firstKey).toHaveLength(32)
  api.assertSafeAndHandled()
  expect(
    diagnostics.issues.filter(
      (issue) =>
        !(
          (issue.kind === 'response' && /503 POST.*storage\/v3\/operations/.test(issue.message)) ||
          (issue.kind === 'console' && /Failed to load resource:.*503/.test(issue.message))
        )
    )
  ).toEqual([])
})

test('CSI 容量保持 namespace 身份，详情可查看附加错误并返回范围', async ({ page }) => {
  const { api, diagnostics } = await setup(page)
  const ref = {
    clusterId: 4,
    apiGroup: 'storage.k8s.io',
    version: 'v1',
    resource: 'csistoragecapacities',
    kind: 'CSIStorageCapacity',
    namespace: 'csi-system',
    name: 'topology-capacity',
    uid: 'capacity-uid',
    resourceVersion: '1'
  }
  await page.route('**/storage/v3/csi/capacities*', (route) =>
    route.fulfill({
      json: {
        code: 0,
        data: {
          items: [
            {
              ref,
              overview: {
                storageClass: 'fast',
                capacityBytes: '9007199254740993',
                maximumVolumeSizeBytes: '10737418240'
              }
            }
          ],
          total: 1,
          totalComplete: true,
          observedAt: '2026-10-04T01:00:00Z',
          sources: []
        }
      }
    })
  )
  await page.route('**/storage/v3/resources/CSIStorageCapacity/*', (route) =>
    route.fulfill({
      json: {
        code: 0,
        data: {
          ref,
          overview: { capacityBytes: '9007199254740993', scopeNote: '拓扑供卷容量声明' },
          relations: [],
          consumers: [],
          findings: [],
          dataGaps: [],
          sources: [],
          yaml: ''
        }
      }
    })
  )
  await page.goto('/kubernetes/storage?clusterId=4&tab=csi&csiResource=capacities&namespace=csi-system')
  await page.getByRole('button', { name: 'csi-system/topology-capacity', exact: true }).click()
  await expect(page).toHaveURL(/detailNamespace=csi-system/)
  await expect(
    page.getByRole('region', { name: '存储资源完整详情' }).getByText('UID capacity-uid', { exact: false })
  ).toBeVisible()
  await page.getByRole('button', { name: '返回列表', exact: true }).click()
  expect(new URL(page.url()).searchParams.get('csiResource')).toBe('capacities')
  expect(new URL(page.url()).searchParams.get('namespace')).toBe('csi-system')
  await assertNoHorizontalOverflow(page)
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('快照详情与恢复计划保留 UID 和源命名空间', async ({ page }) => {
  const { api, diagnostics } = await setup(page)
  const ref = {
    clusterId: 4,
    apiGroup: 'snapshot.storage.k8s.io',
    version: 'v1',
    resource: 'volumesnapshots',
    kind: 'VolumeSnapshot',
    namespace: 'prod',
    name: 'nightly',
    uid: 'snapshot-uid',
    resourceVersion: '12'
  }
  await page.route('**/storage/v3/snapshots*', (route) =>
    route.fulfill({
      json: {
        code: 0,
        data: {
          items: [
            {
              ref,
              overview: { readyToUse: true, sourcePVC: 'db', snapshotClass: 'daily', restoreSizeBytes: '10737418240' }
            }
          ],
          total: 1,
          totalComplete: true,
          sources: [],
          observedAt: '2026-10-04T01:00:00Z'
        }
      }
    })
  )
  await page.route('**/storage/v3/resources/VolumeSnapshot/*', (route) =>
    route.fulfill({
      json: {
        code: 0,
        data: {
          ref,
          overview: { readyToUse: true, restoreSizeBytes: '10737418240', deletionPolicy: 'Retain' },
          relations: [],
          consumers: [],
          findings: [],
          dataGaps: [],
          sources: [],
          yaml: ''
        }
      }
    })
  )
  await page.route('**/storage/v3/capabilities*', (route) =>
    route.fulfill({
      json: {
        code: 0,
        data: {
          platformAdmin: false,
          actions: {
            'snapshot.restore': { available: true },
            'snapshot.delete': { available: false, message: '共享策略已停用' }
          }
        }
      }
    })
  )
  let requestBody: any
  await page.route('**/storage/v3/plans', async (route) => {
    requestBody = route.request().postDataJSON()
    await route.fulfill({
      json: {
        code: 0,
        data: {
          id: 'plan',
          hash: 'a'.repeat(64),
          action: 'snapshot.restore',
          target: { ...volumes[0].ref, name: 'restored', uid: '' },
          expiresAt: '2099-01-01T00:00:00Z',
          summary: { sourceVolumeMode: 'Filesystem', restoreSizeBytes: '10737418240' },
          risks: ['仅创建新 PVC，应用数据需单独核验'],
          sources: [ref],
          completionGoal: 'object_created'
        }
      }
    })
  })
  await page.goto('/kubernetes/storage?clusterId=4&tab=snapshots&namespace=prod')
  await page.getByRole('button', { name: 'prod/nightly', exact: true }).click()
  await expect(page).toHaveURL(/detailUID=snapshot-uid/)
  await page.getByRole('button', { name: '恢复为新 PVC', exact: true }).click()
  const drawer = page.getByRole('dialog', { name: '恢复为新 PVC' })
  await expect(drawer.getByLabel('命名空间')).toHaveValue('prod')
  await expect(drawer.getByLabel('命名空间')).toBeDisabled()
  await drawer.getByLabel('新资源名称').fill('restored')
  await drawer.getByRole('button', { name: '生成预检查计划' }).click()
  await expect(drawer.getByText('仅创建新 PVC，应用数据需单独核验')).toBeVisible()
  expect(requestBody.source.uid).toBe('snapshot-uid')
  expect(requestBody.namespace).toBe('prod')
  expect(requestBody.volumeName).toBeUndefined()
  await drawer.getByRole('button', { name: '关闭此对话框' }).click()
  await page.getByRole('button', { name: '返回列表', exact: true }).click()
  await assertNoHorizontalOverflow(page)
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('旧名称链接只解析当前 UID，快照撤权与 API 缺失清空旧清单', async ({ page }) => {
  const { api, diagnostics } = await setup(page)
  await page.route('**/storage/v3/resource-identities/PersistentVolumeClaim/*', (route) =>
    route.fulfill({
      json: {
        code: 0,
        data: { ref: volumes[0].ref, identityMode: 'current_resolved', historicalIdentityVerified: false }
      }
    })
  )
  await page.goto(
    '/kubernetes/storage?clusterId=4&open=detail&detailKind=PersistentVolumeClaim&detailName=db&detailNamespace=prod'
  )
  await expect(page).toHaveURL(/detailUID=db-uid/)
  await expect(page.getByText('旧链接已解析为当前同名对象', { exact: false })).toBeVisible()
  await page.goto('/kubernetes/storage?clusterId=4&tab=snapshots&namespace=prod')
  await page.route('**/storage/v3/snapshots*', (route) =>
    route.fulfill({ status: 403, json: { code: 403, message: '快照读取权限失效' } })
  )
  await page.getByRole('button', { name: '刷新快照来源' }).click()
  await expect(page.getByText('当前账号没有读取该集群存储资源的权限')).toBeVisible()
  await expect(page.getByRole('button', { name: 'prod/db', exact: true })).toHaveCount(0)
  await page.route('**/storage/v3/snapshots*', (route) =>
    route.fulfill({ status: 404, json: { code: 404, message: 'API missing' } })
  )
  await page.getByRole('button', { name: '刷新快照来源' }).click()
  await expect(page.getByText('目标集群未提供 Snapshot API', { exact: false })).toBeVisible()
  api.assertSafeAndHandled()
  expect(
    diagnostics.issues.filter(
      (issue) =>
        !(
          (issue.kind === 'response' && /40[34] GET.*storage\/v3\/snapshots/.test(issue.message)) ||
          (issue.kind === 'console' && /Failed to load resource:.*40[34]/.test(issue.message))
        )
    )
  ).toEqual([])
})

test('键盘打开与关闭向导归还焦点，200% 等效布局可阅读', async ({ page }, testInfo) => {
  const { api, diagnostics } = await setup(page)
  // 960 CSS pixels model the layout viewport of 1920 pixels at 200% zoom.
  await page.setViewportSize({ width: 960, height: 540 })
  await page.goto('/kubernetes/storage?clusterId=4')
  const trigger = page.getByRole('button', { name: '创建 PVC', exact: true })
  await expect(trigger).toBeEnabled()
  await trigger.focus()
  await page.keyboard.press('Enter')
  await expect(page.getByRole('dialog', { name: '创建 PVC' })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog', { name: '创建 PVC' })).toHaveCount(0)
  await expect(trigger).toBeFocused()
  await assertNoHorizontalOverflow(page)
  await page.screenshot({ path: testInfo.outputPath('storage-zoom-equivalent.png'), fullPage: true })
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('工作台键盘导航、筛选清除和管理入口保持一致', async ({ page }, testInfo) => {
  const { api, diagnostics } = await setup(page, true)
  await page.goto('/kubernetes/storage?clusterId=4&namespace=prod&attention=true&storageClass=fast')
  await expect(page.getByRole('button', { name: /当前范围全部卷/ })).toBeVisible()
  await expect(page.getByRole('button', { name: '创建 PVC', exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: '创建存储类', exact: true })).toHaveCount(0)
  await page.getByRole('button', { name: '清空筛选' }).click()
  await expect(page).not.toHaveURL(/attention=|namespace=|storageClass=/)
  expect(new URL(page.url()).searchParams.get('clusterId')).toBe('4')
  await expect(page.getByRole('button', { name: /archive-data/ })).toBeVisible()
  await assertNoHorizontalOverflow(page)
  await page.screenshot({ path: testInfo.outputPath('storage-volumes.png'), fullPage: true })
  await page.getByRole('tab', { name: '存储卷', exact: true }).focus()
  await page.keyboard.press('ArrowRight')
  await expect(page.getByRole('tab', { name: '存储类', exact: true })).toBeFocused()
  await expect(page.getByRole('button', { name: '创建存储类', exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: '创建 PVC', exact: true })).toHaveCount(0)
  await page.keyboard.press('End')
  await expect(page.getByRole('tab', { name: '快照', exact: true })).toBeFocused()
  await expect(page.getByRole('button', { name: 'prod/db', exact: true })).toBeVisible()
  await page.screenshot({ path: testInfo.outputPath('storage-snapshots.png'), fullPage: true })
  await assertNoHorizontalOverflow(page)
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('共享与未知范围的用量不展示为独立 PVC 进度', async ({ page }) => {
  const { api, diagnostics } = await setup(page)
  await page.route('**/storage/v3/volumes*', (route) =>
    route.fulfill({
      json: {
        code: 0,
        data: {
          snapshotAt: '2026-10-04T01:00:01Z',
          dataStatus: status,
          page: 1,
          pageSize: 20,
          total: 2,
          summary: { total: 2, attention: 0, pending: 0, usageCollected: 2, usageTotal: 2 },
          facets: {},
          items: volumes.map((volume, i) => ({
            ...volume,
            requestedBytes: '10737418240',
            capacityBytes: '21474836480',
            dataGaps: [],
            findings: [],
            usage: {
              status: 'collected',
              usagePercent: 91,
              usedBytes: '91000000000',
              capacityBytes: '100000000000',
              scope: i ? 'unknown' : 'backend',
              sharedBackend: !i
            }
          }))
        }
      }
    })
  )
  await page.goto('/kubernetes/storage?clusterId=4')
  await expect(page.getByText('仅共享存储指标', { exact: true })).toBeVisible()
  await expect(page.getByText('非 PVC 级指标', { exact: true })).toBeVisible()
  await expect(page.locator('.storage-volume-usage .el-progress')).toHaveCount(0)
  await page.getByRole('button', { name: /archive-data/ }).click()
  await expect(page.locator('.storage-workbench-drawer .el-progress')).toHaveCount(0)
  await expect(page.locator('.storage-workbench-drawer').getByText('非 PVC 级指标', { exact: true })).toBeVisible()
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('过期计划必须重新预检查，表单错误不发送变更请求', async ({ page }, testInfo) => {
  const { api, diagnostics } = await setup(page)
  let planned = 0
  await page.route('**/storage/v3/plans', (route) => {
    planned++
    return route.fulfill({
      json: {
        code: 0,
        data: {
          id: 'expiring-plan',
          hash: 'a'.repeat(64),
          action: 'pvc.create',
          target: { ...volumes[0].ref, name: 'new-data', uid: '' },
          expiresAt: new Date(Date.now() + (planned === 1 ? 1800 : 600000)).toISOString(),
          summary: { capacity: '10Gi' },
          risks: [],
          sources: [],
          completionGoal: 'object_created'
        }
      }
    })
  })
  await page.goto('/kubernetes/storage?clusterId=4')
  await page.getByRole('button', { name: '创建 PVC', exact: true }).click()
  const drawer = page.getByRole('dialog', { name: '创建 PVC', exact: true })
  await drawer.getByRole('button', { name: '生成预检查计划' }).click()
  await expect(drawer.getByText('请输入新资源名称')).toBeVisible()
  expect(planned).toBe(0)
  await drawer.getByLabel('新资源名称').fill('new-data')
  await drawer.getByRole('button', { name: '生成预检查计划' }).click()
  await expect(drawer.getByRole('button', { name: '重新预检查' })).toBeVisible()
  await expect(drawer.getByRole('button', { name: '继续确认' })).toHaveCount(0)
  await drawer.getByRole('button', { name: '重新预检查' }).click()
  await drawer.getByRole('button', { name: '继续确认' }).click()
  await expect(drawer.getByRole('button', { name: '确认并提交任务' })).toBeDisabled()
  await assertNoHorizontalOverflow(page)
  await page.screenshot({ path: testInfo.outputPath('storage-wizard-confirmation.png'), fullPage: true })
  expect(planned).toBe(2)
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('工作台、资源预览与操作表单满足可访问性检查', async ({ page }) => {
  const { api, diagnostics, requests } = await setup(page, true)
  const checkAccessibility = async () => {
    await expect(page.locator('.storage-ui .el-loading-mask:visible')).toHaveCount(0)
    const results = await new AxeBuilder({ page })
      .include('.storage-ui')
      .withTags(['wcag2a', 'wcag2aa', 'wcag21aa'])
      .analyze()
    expect(
      results.violations.map((violation) => ({
        id: violation.id,
        nodes: violation.nodes.map((node) => ({ target: node.target, summary: node.failureSummary }))
      }))
    ).toEqual([])
  }
  await page.goto('/kubernetes/storage?clusterId=4')
  await expect(page.getByRole('button', { name: /archive-data/ })).toBeVisible()
  await checkAccessibility()
  await page.getByRole('combobox', { name: '每页显示条数' }).focus()
  await page.keyboard.press('Enter')
  await page.getByRole('option', { name: '50 条/页', exact: true }).click()
  await expect(page).toHaveURL(/pageSize=50/)
  await expect
    .poll(() =>
      requests
        .filter((url) => url.pathname.endsWith('/volumes'))
        .at(-1)
        ?.searchParams.get('pageSize')
    )
    .toBe('50')
  await page.getByRole('button', { name: /archive-data/ }).click()
  await expect(page.locator('.storage-workbench-drawer')).toBeVisible()
  await checkAccessibility()
  await page.keyboard.press('Escape')
  await expect(page.locator('.storage-workbench-drawer')).toBeHidden()
  await page.getByRole('button', { name: '创建 PVC', exact: true }).click()
  await expect(page.getByRole('dialog', { name: '创建 PVC', exact: true })).toBeVisible()
  await checkAccessibility()
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})

test('目录实际用量显示进度与超申请比例，共享总量只在详情展示', async ({ page }, testInfo) => {
  const { api, diagnostics } = await setup(page)
  const items = volumes.map((volume, i) => ({
    ...volume, findings: [], dataGaps: [], requestedBytes: String((i ? 20 : 5) * 1024 ** 3), capacityBytes: String((i ? 20 : 5) * 1024 ** 3),
    usage: {
      status: 'collected', scope: 'pvc', measurement: 'directory_allocated_bytes', capacityBasis: 'request',
      usedBytes: String((i ? 2 : 140) * 1024 ** 3), collectedAt: '2026-10-11T07:00:00Z',
      backend: { status: 'collected', scope: 'backend', sharedBackend: true, usedBytes: String(558 * 1024 ** 3), capacityBytes: String(600 * 1024 ** 3), usagePercent: 93 }
    }
  }))
  await page.route('**/storage/v3/volumes*', route => route.fulfill({ json: { code: 0, data: {
    snapshotAt: '2026-10-11T07:00:00Z', dataStatus: status, items, total: 2, page: 1, pageSize: 20, facets: {},
    summary: { total: 2, attention: 0, pending: 0, usageCollected: 2, usageTotal: 2, usageBackendOnly: 0, usageUnavailable: 0 }
  } } }))
  await page.goto('/kubernetes/storage?clusterId=4')
  const first = page.locator('.el-table__body tr').filter({ hasText: 'db' }).first()
  await expect(first).toContainText(/本卷占用\s*140 GiB/)
  await expect(first).toContainText('2800.0%')
  await expect(first).toContainText('非硬配额')
  await expect(page.getByRole('progressbar', { name: 'db 相对申请容量' })).toHaveAttribute('aria-valuetext', /2800.0%/)
  await expect(page.locator('.storage-table')).not.toContainText('558 GiB')
  await page.getByRole('button', { name: /archive-data/ }).click()
  const drawer = page.locator('.storage-workbench-drawer')
  await expect(drawer).toContainText('共享文件系统')
  await expect(drawer).toContainText('558 GiB')
  await expect(drawer).toContainText('10.0%')
  await assertNoHorizontalOverflow(page)
  await page.screenshot({ path: testInfo.outputPath('storage-directory-usage.png'), fullPage: true })
  api.assertSafeAndHandled()
  diagnostics.assertClean()
})
