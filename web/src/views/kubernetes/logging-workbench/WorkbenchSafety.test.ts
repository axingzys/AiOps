import { createPinia } from 'pinia'
import { computed, reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const api = vi.hoisted(() => ({
  getClusterList: vi.fn(),
  getLoggingStatus: vi.fn(),
  getLoggingResources: vi.fn(),
  exportLogging: vi.fn(),
  queryLoggingContextAround: vi.fn(),
  saveLoggingQuery: vi.fn(),
  listLoggingSavedQueries: vi.fn(),
  deleteLoggingSavedQuery: vi.fn(),
  queryLoggingContext: vi.fn(),
  queryLoggingHistogram: vi.fn(),
  listLoggingHistory: vi.fn(),
  getLoggingShare: vi.fn(),
  shareLoggingQuery: vi.fn(),
  createLoggingTailSession: vi.fn(),
  deleteLoggingTailSession: vi.fn(),
  getTrafficGatewayOverview: vi.fn(),
  getTrafficGatewayTopology: vi.fn()
}))
const route = vi.hoisted(() => ({
  query: {} as Record<string, unknown>,
  hash: '',
  name: ''
}))
const replace = vi.hoisted(() => vi.fn(async (_location: { query?: Record<string, unknown> }) => undefined))

vi.mock('@/api/kubernetes', () => api)
vi.mock('vue-router', async importOriginal => ({
  ...await importOriginal<typeof import('vue-router')>(),
  useRoute: () => reactive(route),
  useRouter: () => ({
    currentRoute: computed(() => reactive(route)),
    replace,
    resolve: (location: { query?: Record<string, unknown> }) => ({
      href: `/kubernetes/logging?shareId=${location.query?.shareId || ''}`
    })
  })
}))

import LoggingWorkbench from './LoggingWorkbench.vue'
import LoggingLogViewer from './LoggingLogViewer.vue'
import TrafficGovernanceWorkbench from '../network-components/TrafficGovernanceWorkbench.vue'

const global = {
  plugins: [createPinia()],
  stubs: {
    RouterLink: { template: '<a><slot /></a>' },
    ElIcon: { template: '<i><slot /></i>' },
    ElOption: true,
    ElDialog: true,
    ElDrawer: true,
    ElDatePicker: true,
    ElTooltip: { template: '<span><slot /></span>' },
    ElSelect: { template: '<div><slot /></div>' },
    ElButton: {
      props: ['disabled', 'loading'],
      emits: ['click'],
      template: '<button :disabled="disabled" @click="$emit(\'click\')"><slot /></button>'
    }
  }
}

const cluster = {
  id: 7, name: 'cluster-seven', alias: '生产集群', apiEndpoint: '', version: 'v1.31.0',
  status: 1, nodeCount: 3, podCount: 20, statusSyncedAt: null, region: '', provider: '',
  description: '', createdAt: '', updatedAt: ''
}

describe('P6 workbench safe-state components', () => {
  beforeEach(() => {
  // These cases exercise the inline workbench; expansion has its own cases.
  localStorage.setItem('opshub:logging:reading-preferences:v1', JSON.stringify({ autoExpand: false }))
    Object.assign(route, { query: {}, hash: '', name: '' })
    replace.mockReset().mockImplementation(async location => {
      if (location.query) reactive(route).query = location.query
    })
    Object.values(api).forEach(mock => mock.mockReset())
    api.getClusterList.mockResolvedValue([cluster])
    api.getLoggingResources.mockResolvedValue({ items: ['apps'], truncated: false })
    api.getLoggingStatus.mockResolvedValue({
      schemaVersion: 'capability-v2',
      key: 'logging', displayName: '日志', bound: true, status: 'Healthy', mode: 'external',
      config: {}, health: { status: 'Healthy', ready: true, lastCheckedAt: '2026-09-05T08:00:00Z' },
      capabilities: { supportsTail: true }, updatedAt: '2026-09-05T08:00:00Z'
    })
    api.queryLoggingContext.mockResolvedValue({
      schemaVersion: 'capability-v2',
      queryId: 'query-1', lines: [{ timestamp: '2026-09-05T08:00:00Z', unixNano: '1', message: 'ready' }],
      truncated: false, stats: { totalLines: 1, durationMs: 4 }
    })
    api.queryLoggingHistogram.mockResolvedValue({
      buckets: [{ start: '2026-09-05T07:45:00Z', end: '2026-09-05T08:00:00Z', count: 1200 }],
      totalLines: 1200, intervalMs: 900000,
    })
    api.listLoggingHistory.mockResolvedValue({ items: [] })
    api.getTrafficGatewayOverview.mockResolvedValue({
      schemaVersion: 'capability-v2',
      clusterId: 7, scanId: 'scan-1', snapshotTime: '2026-09-05T08:00:00Z', status: 'healthy', mode: 'readonly',
      gatewayApiAvailable: true,
      gatewayApiDiscovery: { installed: true, preferredVersion: 'v1', availableResources: [], unavailableResources: [] },
      metrics: {
        ingressCount: 1, ingressClassCount: 1, gatewayClassCount: 1, gatewayCount: 1,
        httpRouteCount: 1, referenceGrantCount: 0, controllerCount: 1, publicEntryCount: 1,
        tlsRiskCount: 0, backendRiskCount: 0, ingressNginxRiskCount: 0, diagnosticCount: 0
      },
      riskSummary: {},
      lastScan: { status: 'healthy', partial: false, durationMs: 5, finishedAt: '2026-09-05T08:00:00Z' },
      controllers: [], ingresses: [], gatewayApiResources: [], diagnostics: [],
      observability: { logsEnabled: false, health: 'unknown', matchStatus: 'unknown', confidence: 'unknown', route: '' },
      permissionWarnings: []
    })
    api.getTrafficGatewayTopology.mockResolvedValue({
      schemaVersion: 'capability-v2',
      scanId: 'scan-1', snapshotTime: '2026-09-05T08:00:00Z', root: { kind: 'Cluster', name: 'cluster-seven' },
      nodes: [], edges: [], diagnostics: [], degradedPermissions: []
    })
  })

  it('renders the migrated logging entry and executes only a controlled context query', async () => {
    Object.assign(route, {
      name: 'K8sLoggingWorkbench',
      query: { clusterId: '7', view: 'query', migratedFrom: 'addons-logging', namespace: 'apps' }
    })
    const wrapper = mount(LoggingWorkbench, { global })
    await flushPromises()

    expect(wrapper.findAll('h1')).toHaveLength(1)
    expect(wrapper.text()).toContain('旧日志入口已迁移到独立工作台')
    expect(wrapper.text()).toContain('日志查询')
    expect(api.getLoggingStatus).toHaveBeenCalledWith(7)
    expect(api.queryLoggingContext).not.toHaveBeenCalled()

    await wrapper.find('form.context-form').trigger('submit')
    await flushPromises()
    expect(api.queryLoggingContext).toHaveBeenCalledWith(7, expect.objectContaining({
      scope: 'namespace', namespace: 'apps', direction: 'backward'
    }))
    expect(wrapper.text()).toContain('ready')
    wrapper.unmount()
  })

  it('uses one absolute query for full-range statistics and every continuation page', async () => {
    route.query = { clusterId: '7', namespace: 'apps' }
    const line = { timestamp: '2026-09-05T08:00:00Z', unixNano: '1', message: 'repeated event' }
    api.queryLoggingContext.mockResolvedValueOnce({
      queryId: 'initial-query', lines: [line], nextCursor: 'cursor-1', truncated: true,
      stats: { totalLines: 1, durationMs: 4 },
    }).mockResolvedValueOnce({
      queryId: 'page-query', lines: [line], truncated: false,
      stats: { totalLines: 1, durationMs: 4 },
    })
    const wrapper = mount(LoggingWorkbench, { global })
    await flushPromises()
    await wrapper.find('form.context-form').trigger('submit')
    await flushPromises()
    const query = api.queryLoggingContext.mock.calls[0]![1]
    expect(api.queryLoggingHistogram).toHaveBeenCalledWith(7, query)
    expect(wrapper.text()).toContain('1,200')
    wrapper.findComponent(LoggingLogViewer).vm.$emit('load-more')
    await flushPromises()
    expect(api.queryLoggingContext).toHaveBeenLastCalledWith(7, { ...query, cursor: 'cursor-1' })
    expect(wrapper.findComponent(LoggingLogViewer).props('lines')).toHaveLength(2)
    expect(wrapper.findComponent(LoggingLogViewer).props('hasMore')).toBe(false)
    expect(api.queryLoggingHistogram).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('keeps readable logs when statistics or pagination fail and allows retries', async () => {
    route.query = { clusterId: '7', namespace: 'apps' }
    api.queryLoggingContext.mockResolvedValueOnce({
      queryId: 'query', lines: [{ timestamp: '2026-09-05T08:00:00Z', unixNano: '1', message: 'keep this log' }],
      nextCursor: 'cursor', truncated: true, stats: { totalLines: 1, durationMs: 4 },
    }).mockRejectedValueOnce(new Error('page failed'))
    api.queryLoggingHistogram.mockRejectedValueOnce(new Error('statistics failed'))
    const wrapper = mount(LoggingWorkbench, { global })
    await flushPromises()
    await wrapper.find('form.context-form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('keep this log')
    expect(wrapper.text()).toContain('statistics failed')
    wrapper.findComponent(LoggingLogViewer).vm.$emit('load-more')
    await flushPromises()
    expect(wrapper.text()).toContain('keep this log')
    expect(wrapper.text()).toContain('page failed')
    expect(wrapper.findComponent(LoggingLogViewer).props('hasMore')).toBe(true)
    wrapper.unmount()
  })

  it('applies a clicked field to the displayed time range and clears it for context', async () => {
    route.query = { clusterId: '7', namespace: 'apps' }
    api.queryLoggingContextAround.mockResolvedValue({ lines: [], warnings: [], truncated: false })
    const wrapper = mount(LoggingWorkbench, { global })
    await flushPromises()
    await wrapper.find('form.context-form').trigger('submit')
    await flushPromises()
    const original = api.queryLoggingContext.mock.calls[0]![1]
    const filter = { source: 'json', field: 'request_id', operator: 'eq', value: 'req-42' }
    wrapper.findComponent(LoggingLogViewer).vm.$emit('filter', filter)
    await flushPromises()
    expect(api.queryLoggingContext).toHaveBeenLastCalledWith(7, expect.objectContaining({
      start: original.start, end: original.end, filters: [filter],
    }))
    expect(route.query.filters).toContain('req-42')
    wrapper.findComponent(LoggingLogViewer).vm.$emit('context', {
      timestamp: '2026-09-05T08:00:00Z', unixNano: '1', namespace: 'apps', pod: 'api', container: 'api', message: 'event',
    })
    await flushPromises()
    expect(api.queryLoggingContextAround).toHaveBeenCalledWith(7, expect.objectContaining({ filters: [], keywords: [] }))
    wrapper.unmount()
  })

  it('blocks queries when saved healthy connection loses its read-only credentials', async () => {
    route.query = { clusterId: '7', namespace: 'apps' }
    api.getLoggingStatus.mockResolvedValue({
      bound: true, status: 'Degraded', config: {}, capabilities: {},
      health: { ready: false, errorCode: 'LOGGING_READONLY_NOT_CONFIGURED', message: '当前集群的日志只读访问未就绪，请联系平台管理员检查配置' },
    })
    const wrapper = mount(LoggingWorkbench, { global })
    await flushPromises()
    expect(wrapper.text()).toContain('请联系平台管理员检查配置')
    const queryButton = wrapper.findAll('button').find(button => button.text().includes('查询日志'))!
    expect(queryButton.attributes('disabled')).toBeDefined()
    await wrapper.find('form.context-form').trigger('submit')
    expect(api.queryLoggingContext).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  const resourceQuery = (pod = 'api-one') => ({
    clusterId: '7', view: 'query', scope: 'pod', namespace: 'apps', pod, range: '15m',
    resourceEntry: '1', returnClusterId: '7', returnNamespace: 'apps', returnTab: 'pods', returnName: 'api'
  })

  it('waits for connection readiness and consumes a resource shortcut only once', async () => {
    route.query = resourceQuery()
    let resolveStatus!: (value: unknown) => void
    api.getLoggingStatus.mockImplementationOnce(() => new Promise(resolve => { resolveStatus = resolve }))
    const wrapper = mount(LoggingWorkbench, { global })
    await flushPromises()
    expect(api.queryLoggingContext).not.toHaveBeenCalled()

    resolveStatus({ bound: true, status: 'Healthy', capabilities: {} })
    await flushPromises()
    expect(api.queryLoggingContext).toHaveBeenCalledTimes(1)
    expect(api.queryLoggingContext).toHaveBeenCalledWith(7, expect.objectContaining({
      scope: 'pod', namespace: 'apps', pod: 'api-one'
    }))
    expect(route.query.resourceEntry).toBeUndefined()
    expect(route.query.returnName).toBe('api')
    expect(wrapper.text()).toContain('返回工作负载')

    await wrapper.get('[aria-label="刷新日志工作台"]').trigger('click')
    await flushPromises()
    expect(api.queryLoggingContext).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('does not substitute another cluster for an inaccessible resource shortcut', async () => {
    route.query = { ...resourceQuery(), clusterId: '99', returnClusterId: '99' }
    const wrapper = mount(LoggingWorkbench, { global })
    await flushPromises()
    expect(api.getLoggingStatus).not.toHaveBeenCalled()
    expect(api.queryLoggingContext).not.toHaveBeenCalled()
    expect(route.query.clusterId).toBe('99')
    expect(wrapper.text()).toContain('链接指定的集群不存在或当前账号无权访问')
    wrapper.unmount()
  })

  it.each(['status', 'query', 'around'])('clears old logs after access is revoked during %s', async endpoint => {
    route.query = resourceQuery()
    const wrapper = mount(LoggingWorkbench, { global })
    await flushPromises()
    expect(wrapper.text()).toContain('ready')

    const failure = {
      code: 'ERR_BAD_REQUEST', message: 'access denied', response: { status: 403 }
    }
    if (endpoint === 'status') {
      api.getLoggingStatus.mockRejectedValueOnce(failure)
      await wrapper.get('[aria-label="刷新日志工作台"]').trigger('click')
    } else if (endpoint === 'query') {
      api.queryLoggingContext.mockRejectedValueOnce(failure)
      await wrapper.find('form.context-form').trigger('submit')
    } else {
      api.queryLoggingContextAround.mockRejectedValueOnce(failure)
      wrapper.findComponent(LoggingLogViewer).vm.$emit('context', {
        timestamp: '2026-09-05T08:00:00Z', message: 'ready', pod: 'api-one', container: 'api', namespace: 'apps'
      })
    }
    await flushPromises()
    expect(wrapper.text()).not.toContain('ready')
    expect(wrapper.text()).not.toContain('已接入')
    expect(wrapper.text()).toContain('access denied')
    expect(wrapper.find('.form-action button').attributes('disabled')).toBeDefined()
    expect(api.queryLoggingContext).toHaveBeenCalledTimes(endpoint === 'query' ? 2 : 1)
    wrapper.unmount()
  })

  it('discards a late response when another resource enters the same workbench', async () => {
    route.query = resourceQuery()
    let resolveFirst!: (value: unknown) => void
    api.queryLoggingContext.mockImplementationOnce(() => new Promise(resolve => { resolveFirst = resolve }))
    const wrapper = mount(LoggingWorkbench, { global })
    await flushPromises()
    expect(api.queryLoggingContext).toHaveBeenCalledTimes(1)

    reactive(route).query = resourceQuery('api-two')
    await flushPromises()
    resolveFirst({ queryId: 'old', lines: [{ timestamp: '2026-09-05T08:00:00Z', message: 'stale-resource-log' }] })
    await flushPromises()
    expect(api.queryLoggingContext).toHaveBeenCalledTimes(2)
    expect(api.queryLoggingContext).toHaveBeenLastCalledWith(7, expect.objectContaining({ pod: 'api-two' }))
    expect(wrapper.text()).not.toContain('stale-resource-log')
    expect(wrapper.text()).toContain('ready')
    wrapper.unmount()
  })

  it('renders the migrated Traffic entry from GET-only snapshot and topology calls', async () => {
    Object.assign(route, {
      name: 'K8sTrafficGovernance',
      query: { clusterId: '7', section: 'topology', migratedFrom: 'addons-traffic-gateway' }
    })
    const wrapper = mount(TrafficGovernanceWorkbench, { global })
    await flushPromises()

    expect(wrapper.findAll('h1')).toHaveLength(1)
    expect(wrapper.text()).toContain('旧 Traffic Gateway 入口已迁移')
    expect(wrapper.text()).toContain('仅查看服务端已有观测快照')
    expect(api.getTrafficGatewayOverview).toHaveBeenCalledWith(7, undefined)
    expect(api.getTrafficGatewayTopology).toHaveBeenCalledWith(7, { scanId: 'scan-1' })
    expect(wrapper.text()).toContain('0 节点 / 0 连线')
    wrapper.unmount()
  })

  it('keeps the last logging status visible when a refresh fails', async () => {
    Object.assign(route, {
      name: 'K8sLoggingWorkbench',
      query: { clusterId: '7', view: 'query' }
    })
    const wrapper = mount(LoggingWorkbench, { global })
    await flushPromises()

    api.getLoggingStatus.mockRejectedValueOnce(new Error('temporary outage'))
    await wrapper.get('[aria-label="刷新日志工作台"]').trigger('click')
    await flushPromises()

    expect(api.getLoggingStatus).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('已接入')
    expect(wrapper.text()).toContain('刷新失败，继续显示上次结果：temporary outage')
    wrapper.unmount()
  })

  it('does not disguise an initial logging status failure as unconfigured', async () => {
    Object.assign(route, {
      name: 'K8sLoggingWorkbench',
      query: { clusterId: '7', view: 'query' }
    })
    api.getLoggingStatus.mockRejectedValueOnce(new Error('status unavailable'))
    const wrapper = mount(LoggingWorkbench, { global })
    await flushPromises()

    expect(wrapper.text()).toContain('状态待确认')
    expect(wrapper.text()).toContain('status unavailable')
    expect(wrapper.text()).not.toContain('尚未接入')
    expect(wrapper.find('.form-action button').attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })

  it('keeps the last Traffic snapshot visible when refresh fails', async () => {
    Object.assign(route, {
      name: 'K8sTrafficGovernance',
      query: { clusterId: '7', section: 'overview' }
    })
    const wrapper = mount(TrafficGovernanceWorkbench, { global })
    await flushPromises()

    api.getTrafficGatewayOverview.mockRejectedValueOnce(new Error('snapshot unavailable'))
    await wrapper.find('.header-actions button').trigger('click')
    await flushPromises()

    expect(api.getTrafficGatewayOverview).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('控制器1')
    expect(wrapper.text()).toContain('刷新失败，继续显示上次结果：snapshot unavailable')
    wrapper.unmount()
  })
})

afterEach(() => localStorage.removeItem('opshub:logging:reading-preferences:v1'))
