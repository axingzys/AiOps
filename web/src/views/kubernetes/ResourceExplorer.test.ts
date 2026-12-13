import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const api = vi.hoisted(() => ({
  searchResources: vi.fn(),
  getResourceGraph: vi.fn(),
  inspectResourceDetail: vi.fn(),
  listHelmReleases: vi.fn(),
  getHelmRelease: vi.fn(),
  getHelmReleaseHistory: vi.fn(),
}))
const crdApi = vi.hoisted(() => ({
  getCustomResourceTypes: vi.fn(),
  listCustomResources: vi.fn(),
  getCustomResource: vi.fn(),
  inspectCustomResource: vi.fn(),
  listCustomResourceHistory: vi.fn(),
  getCustomResourceEditor: vi.fn(),
  previewCustomResource: vi.fn(),
  updateCustomResource: vi.fn(),
}))
const getClusterList = vi.hoisted(() => vi.fn())
const getNamespaces = vi.hoisted(() => vi.fn())
const route = vi.hoisted(() => ({ path: '/kubernetes/explorer', query: {} as Record<string, string> }))
const router = vi.hoisted(() => ({
  currentRoute: { value: route },
  replace: vi.fn(async () => undefined),
  push: vi.fn(async () => undefined),
}))

vi.mock('@/api/kubernetes', () => ({ getClusterList, getNamespaces }))
vi.mock('@/api/resourceExplorer', () => api)
vi.mock('@/api/customResources', () => crdApi)
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => router }))

import ResourceExplorer from './ResourceExplorer.vue'

const resource = {
  clusterId: 7,
  apiGroup: 'apps',
  version: 'v1',
  resource: 'deployments',
  kind: 'Deployment',
  namespace: 'prod',
  name: 'api',
  uid: 'uid-a',
  resourceVersion: '10',
}

const page = (name = 'api') => ({
  items: [
    {
      ref: { ...resource, name },
      status: '3/3 Ready',
      health: 'healthy' as const,
      summary: 'nginx:1.25',
      createdAt: '2026-10-02T01:00:00Z',
      observedAt: '2026-10-03T01:00:00Z',
    },
  ],
  total: 1,
  counts: { healthy: 1, warning: 0, abnormal: 0 },
  nextCursor: '',
  partial: false,
  statuses: [{ clusterId: 7, status: 'ready', observedAt: '2026-10-03T01:00:00Z' }],
  snapshotAt: '2026-10-03T01:00:00Z',
})

const mountPage = () =>
  mount(ResourceExplorer, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        ResourceRelationGraph: true,
        ElDrawer: {
          props: ['modelValue', 'title'],
          template: '<section v-if="modelValue" :data-drawer-title="title"><slot /></section>',
        },
      },
    },
  })

describe('ResourceExplorer refactored pure search and drawers', () => {
  beforeEach(() => {
    route.query = {}
    Object.values(api).forEach(mock => mock.mockReset())
    Object.values(crdApi).forEach(mock => mock.mockReset())
    crdApi.getCustomResourceTypes.mockResolvedValue({
      items: [
        {
          apiGroup: 'monitoring.coreos.com',
          version: 'v1',
          resource: 'servicemonitors',
          kind: 'ServiceMonitor',
          namespaced: true,
          preferredVersion: 'v1',
          editable: false,
          source: 'crd',
        },
      ],
      warnings: [],
      partial: false,
    })
    getClusterList.mockResolvedValue([
      { id: 7, name: 'prod' },
      { id: 9, name: 'staging' },
    ])
    getNamespaces.mockResolvedValue([{ name: 'prod' }, { name: 'ops' }])
    api.searchResources.mockResolvedValue(page())
    api.inspectResourceDetail.mockResolvedValue({
      ref: resource,
      status: '3/3 Ready',
      health: 'healthy',
      summary: 'nginx:1.25',
      observedAt: '2026-10-03T01:00:00Z',
      uidMismatch: false,
      labels: { app: 'api' },
      highlights: [{ label: '副本就绪', value: '3 / 3' }],
      events: [{ type: 'Warning', reason: 'BackOff', message: 'restarting failed container', count: 2 }],
    })
    router.replace.mockClear()
    router.push.mockClear()
  })

  it('hides redundant cluster status chip for a single healthy cluster', async () => {
    route.query = { clusterIds: '7' }
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.text()).toContain('资源探索')
    expect(wrapper.text()).toContain('匹配 1 项')
    expect(wrapper.text()).toContain('nginx:1.25')
    expect(wrapper.find('.source-status').exists()).toBe(false)
    wrapper.unmount()
  })

  it('retains successful results when another cluster is unreachable', async () => {
    route.query = { clusterIds: '7,9' }
    api.searchResources.mockResolvedValue({
      ...page(),
      partial: true,
      statuses: [
        { clusterId: 7, status: 'ready', observedAt: '2026-10-03T01:00:00Z' },
        { clusterId: 9, status: 'unreachable', message: '连接超时', observedAt: '2026-10-03T01:00:00Z' },
      ],
    })
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.text()).toContain('部分结果')
    expect(wrapper.text()).toContain('连接超时')
    expect(wrapper.text()).toContain('api')
    expect(api.searchResources).toHaveBeenCalledWith(expect.objectContaining({ clusterIds: [7, 9] }))
    wrapper.unmount()
  })

  it('preserves a validated evidence window when synchronizing Explorer search query', async () => {
    route.query = {
      clusterIds: '7',
      contextId: 'context-id',
      evidenceApplicationId: 'app-id',
      evidenceFrom: '2026-10-03T00:00:00Z',
      evidenceTo: '2026-10-03T01:00:00Z',
    }
    const wrapper = mountPage()
    await flushPromises()
    expect(router.replace).toHaveBeenCalledWith(
      expect.objectContaining({
        query: expect.objectContaining({
          contextId: 'context-id',
          evidenceApplicationId: 'app-id',
          evidenceFrom: route.query.evidenceFrom,
          evidenceTo: route.query.evidenceTo,
        }),
      }),
    )
    wrapper.unmount()
  })

  it('does not display an old response under newly edited search filters', async () => {
    const wrapper = mountPage()
    await flushPromises()
    let resolve!: (result: unknown) => void
    api.searchResources.mockImplementationOnce(() => new Promise(done => { resolve = done }))
    await wrapper.find('input[aria-label="资源名称"]').setValue('first')
    await wrapper.find('form').trigger('submit')
    await wrapper.find('input[aria-label="资源名称"]').setValue('second')
    resolve(page('first-result'))
    await flushPromises()
    expect(wrapper.text()).toContain('筛选条件已变化')
    expect(wrapper.text()).not.toContain('first-result')
    wrapper.unmount()
  })

  it('clears expired pagination instead of reusing an expired cursor', async () => {
    api.searchResources
      .mockResolvedValueOnce({ ...page(), nextCursor: 'expired-cursor' })
      .mockRejectedValueOnce({ response: { status: 410 } })
    const wrapper = mountPage()
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '下一页')!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('查询快照已过期')
    expect(wrapper.findAll('button').find(button => button.text() === '下一页')!.attributes('disabled')).toBeDefined()
    api.searchResources.mockResolvedValue(page('fresh-result'))
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(api.searchResources).toHaveBeenLastCalledWith(expect.objectContaining({ cursor: undefined }))
    expect(wrapper.text()).toContain('fresh-result')
    wrapper.unmount()
  })

  it('supports abnormal health capsule, category pills, labelSelector, and quick-inspect drawer', async () => {
    const wrapper = mountPage()
    await flushPromises()

    await wrapper.find('input[aria-label="标签选择器"]').setValue('app=api')
    await wrapper.findAll('button.pill-btn').find(btn => btn.text().includes('仅看异常'))!.trigger('click')
    await flushPromises()
    expect(api.searchResources).toHaveBeenLastCalledWith(
      expect.objectContaining({ labelSelector: 'app=api', health: 'abnormal' }),
    )

    await wrapper.find('button.name-button').trigger('click')
    await flushPromises()
    expect(api.inspectResourceDetail).toHaveBeenCalledWith(expect.objectContaining({ name: 'api', uid: 'uid-a' }), false)
    expect(wrapper.text()).toContain('副本就绪')
    expect(wrapper.text()).toContain('app=api')
    wrapper.unmount()
  })

  it('opens graph deep links in the topology drawer with explicit UID, including Service roots', async () => {
    route.query = { view: 'graph', clusterId: '7', namespace: 'prod', kind: 'Service', name: 'api-svc', uid: 'svc-uid' }
    api.getResourceGraph.mockResolvedValue({
      nodes: [{ id: 'one', ref: { ...resource, kind: 'Service', resource: 'services', apiGroup: '', name: 'api-svc', uid: 'svc-uid' } }],
      edges: [],
      partial: true,
      truncated: false,
      warnings: ['部分关联资源不可读取'],
      observedAt: '2026-10-03T01:00:00Z',
    })
    const wrapper = mountPage()
    await flushPromises()
    expect(api.getResourceGraph).toHaveBeenCalledWith(expect.objectContaining({ clusterId: 7, kind: 'Service', uid: 'svc-uid' }))
    expect(wrapper.text()).toContain('部分关联资源不可读取')
    expect(wrapper.text()).toContain('不代表实际业务调用')
    expect(api.searchResources).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('redirects legacy Helm deep links cleanly to /kubernetes/helm', async () => {
    route.query = { view: 'helm', clusterId: '9', namespace: 'team', storage: 'configmaps' }
    const wrapper = mountPage()
    await flushPromises()
    expect(router.replace).toHaveBeenCalledWith({
      path: '/kubernetes/helm',
      query: { clusterId: '9', namespace: 'team', storage: 'configmaps' },
    })
    wrapper.unmount()
  })

  it('switches cleanly between Standard Resources and Custom Resources (CRD) mode', async () => {
    route.query = { mode: 'crd', clusterId: '7' }
    const wrapper = mountPage()
    await flushPromises()
    expect(api.searchResources).not.toHaveBeenCalled()
    expect(crdApi.getCustomResourceTypes).toHaveBeenCalledWith(7)
    expect(wrapper.text()).toContain('ServiceMonitor')

    const stdTab = wrapper.findAll('button.mode-seg-btn').find(btn => btn.text() === '标准资源')!
    await stdTab.trigger('click')
    await flushPromises()
    expect(api.searchResources).toHaveBeenCalled()
    wrapper.unmount()
  })
})
