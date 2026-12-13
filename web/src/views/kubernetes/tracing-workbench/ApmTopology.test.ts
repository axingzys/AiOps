import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { ApmTopology, ApmTopologyEdge } from '@/api/kubernetesApm'
import ApmTopologyView from './ApmTopology.vue'
import ApmTopologyCanvas from './ApmTopologyCanvas.vue'
import {
  NODE_CARD_HEIGHT,
  NODE_CARD_WIDTH,
  buildTopologyGraphModel,
  classifyServiceRole,
  computeHostBlastRadius,
  evaluateEdgeHealth,
  middleEllipsisAddress
} from './apmTopologyGraph'
import { traceServiceGraph } from './traceServiceGraph'
import type { TraceSpan } from '@/api/kubernetesTracing'

const mocks = vi.hoisted(() => ({
  getTopology: vi.fn(),
  saveAlias: vi.fn(),
  getInsights: vi.fn(),
  routerPush: vi.fn()
}))

vi.mock('vue-router', async () => {
  const actual = await vi.importActual<typeof import('vue-router')>('vue-router')
  return {
    ...actual,
    useRouter: () => ({ push: mocks.routerPush, replace: vi.fn() })
  }
})

vi.mock('@/api/kubernetesApm', async () => {
  const actual = await vi.importActual<typeof import('@/api/kubernetesApm')>('@/api/kubernetesApm')
  return {
    ...actual,
    getApmTopology: mocks.getTopology,
    saveApmExternalAlias: mocks.saveAlias,
    getApmExternalInsights: mocks.getInsights
  }
})

const wrappers: Array<{ unmount: () => void }> = []
afterEach(() => {
  wrappers.splice(0).forEach(w => w.unmount())
  vi.clearAllMocks()
})

const svc = (name: string, serviceNamespace = '') => ({ name, serviceNamespace })

const sampleIdsEdges: ApmTopologyEdge[] = [
  { source: svc('ids-seat-web'), target: svc('ids-bff-client'), requests: 1520, failedRequests: 24, rpm: 253.3, errorRate: 1.58, avgMs: 42, p95Ms: 680 },
  { source: svc('ids-xxljob-web-service'), target: svc('ids-command-center-client'), requests: 240, failedRequests: 0, rpm: 40, errorRate: 0, avgMs: 18, p95Ms: 45 },
  { source: svc('ids-bff-client'), target: svc('ids-uac-client'), requests: 1400, failedRequests: 0, rpm: 233.3, errorRate: 0, avgMs: 9, p95Ms: 22 },
  { source: svc('ids-bff-client'), target: svc('ids-command-center-client'), requests: 860, failedRequests: 0, rpm: 143.3, errorRate: 0, avgMs: 65, p95Ms: 540 },
  { source: svc('ids-bff-client'), target: svc('ids-report-client'), requests: 310, failedRequests: 4, rpm: 51.7, errorRate: 1.29, avgMs: 110, p95Ms: 420 },
  { source: svc('ids-uac-client'), target: svc('keycloak'), requests: 920, failedRequests: 0, rpm: 153.3, errorRate: 0, avgMs: 14, p95Ms: 31 },
  { source: svc('ids-command-center-client'), target: svc('ids-basedata-client'), requests: 640, failedRequests: 0, rpm: 106.7, errorRate: 0, avgMs: 11, p95Ms: 28 }
]

describe('APM Service Topology layout engine & cockpit interactions', () => {
  it('assigns zero-overlap Sugiyama layers, swimlanes, roles, and bidirectional separation', () => {
    expect(classifyServiceRole('ids-seat-web', true, 0, 2).role).toBe('entry')
    expect(classifyServiceRole('ids-bff-client', false, 2, 6).role).toBe('gateway')
    expect(classifyServiceRole('keycloak', false, 3, 0).role).toBe('infra')
    expect(evaluateEdgeHealth({ failedRequests: 0, errorRate: 0, avgMs: 40, p95Ms: 520 })).toBe('slow')
    expect(evaluateEdgeHealth({ failedRequests: 2, errorRate: 0.5, avgMs: 40, p95Ms: 120 })).toBe('error')

    const model = buildTopologyGraphModel({
      edges: sampleIdsEdges,
      rawNodes: [
        { name: 'ids-seat-web', serviceNamespace: '', browserEntry: true, rpm: 260, errorRate: 0.4, p95Ms: 120 },
        { name: 'ids-bff-client', serviceNamespace: '', rpm: 510, errorRate: 1.2, p95Ms: 640, apdex: 0.86 }
      ],
      currentNamespace: 'ids-service-dev',
      layoutMode: 'layered'
    })

    expect(model.nodes.length).toBe(8)
    expect(model.swimlanes.length).toBeGreaterThanOrEqual(3)
    expect(model.stats.errorEdgeCount).toBe(2)
    expect(model.stats.slowEdgeCount).toBe(1)

    // Verify strict non-overlapping bounding boxes across all node cards
    for (let i = 0; i < model.nodes.length; i++) {
      for (let j = i + 1; j < model.nodes.length; j++) {
        const a = model.nodes[i]!
        const b = model.nodes[j]!
        const overlapX = Math.abs(a.x - b.x) < NODE_CARD_WIDTH - 4
        const overlapY = Math.abs(a.y - b.y) < NODE_CARD_HEIGHT - 4
        expect(overlapX && overlapY).toBe(false)
      }
    }

    // Verify radial mode also produces valid non-NaN coordinates
    const radial = buildTopologyGraphModel({
      edges: sampleIdsEdges,
      currentNamespace: 'ids-service-dev',
      focusId: JSON.stringify(['', 'ids-bff-client']),
      layoutMode: 'radial'
    })
    expect(radial.nodes.every(n => Number.isFinite(n.x) && Number.isFinite(n.y))).toBe(true)
  })

  it('never misclassifies leaf/orchestrator business services as auth or gateway, separates basedata from auth, and honors allEdges', () => {
    expect(classifyServiceRole('ids-seat-web', true, 0, 2)).toEqual({ role: 'entry', roleLabel: 'Web 前端' })
    expect(classifyServiceRole('ids-xxljob-web-service', false, 0, 4)).toEqual({ role: 'entry', roleLabel: '任务调度' })
    expect(classifyServiceRole('ids-bff-client', false, 2, 6)).toEqual({ role: 'gateway', roleLabel: '网关 / BFF' })
    expect(classifyServiceRole('keycloak', false, 4, 0)).toEqual({ role: 'infra', roleLabel: '认证鉴权' })
    expect(classifyServiceRole('ids-uac-client', false, 3, 1)).toEqual({ role: 'infra', roleLabel: '认证鉴权' })
    expect(classifyServiceRole('ids-basedata-client', false, 5, 0)).toEqual({ role: 'infra', roleLabel: '基础数据' })

    // Business services with high outDegree (>=4), zero outDegree (leaf), zero canvas inDegree, or 'bridge' must stay '业务服务'
    for (const biz of [
      ['ids-cti-client', 4, 0],
      ['ids-disaster-profile-client', 3, 0],
      ['ids-inquiry-client', 2, 0],
      ['ids-dispatch-client', 2, 6],
      ['ids-command-center-client', 2, 7],
      ['ids-report-client', 2, 5],
      ['ids-event-bridge-client', 2, 4],
      ['ids-carlocation-client', 0, 2],
      ['ids-assess-client', 0, 1]
    ] as const) {
      expect(classifyServiceRole(biz[0], false, biz[1], biz[2])).toEqual({ role: 'service', roleLabel: '业务服务' })
    }

    // Verify full-graph allEdges prevents truncated callers from pushing business services into Layer 0 (入口与调度层)
    const canvasSubset: ApmTopologyEdge[] = [
      ...sampleIdsEdges,
      { source: svc('ids-carlocation-client'), target: svc('ids-command-center-client'), requests: 80, failedRequests: 0, rpm: 13, errorRate: 0, avgMs: 9 },
      { source: svc('ids-command-center-client'), target: svc('ids-cti-client'), requests: 95, failedRequests: 0, rpm: 16, errorRate: 0, avgMs: 12 }
    ]
    const fullEdges: ApmTopologyEdge[] = [
      ...canvasSubset,
      { source: svc('ids-bff-client'), target: svc('ids-carlocation-client'), requests: 3, failedRequests: 0, rpm: 0.2, errorRate: 0, avgMs: 8 }
    ]
    const layered = buildTopologyGraphModel({
      edges: canvasSubset,
      allEdges: fullEdges,
      currentNamespace: 'ids-service-dev',
      layoutMode: 'layered'
    })
    const seatNode = layered.nodes.find(n => n.name === 'ids-seat-web')!
    const carlocNode = layered.nodes.find(n => n.name === 'ids-carlocation-client')!
    const ctiNode = layered.nodes.find(n => n.name === 'ids-cti-client')!
    expect(seatNode.layer).toBe(0)
    expect(carlocNode.layer).toBeGreaterThan(0)
    expect(ctiNode.roleLabel).toBe('业务服务')
    // Swimlane titles must never duplicate '网关与 BFF 聚合层'
    const gatewayLanes = layered.swimlanes.filter(l => l.title === '网关与 BFF 聚合层')
    expect(gatewayLanes.length).toBeLessThanOrEqual(1)

    // Verify 1h (keycloak has 1 caller, uac has 3 callers) vs 24h (keycloak has 3 callers)
    // BOTH produce a dedicated rightmost '认证与基础支撑层' containing uac, basedata, and keycloak,
    // with left-to-right intra-infra flow (uac.x < keycloak.x) and zero business services mixed in!
    const base1hEdges: ApmTopologyEdge[] = [
      ...canvasSubset,
      { source: svc('ids-dispatch-client'), target: svc('ids-uac-client'), requests: 40, failedRequests: 0, rpm: 10, errorRate: 0, avgMs: 6 },
      { source: svc('ids-command-center-client'), target: svc('ids-uac-client'), requests: 50, failedRequests: 0, rpm: 12, errorRate: 0, avgMs: 7 }
    ]
    const edges24h: ApmTopologyEdge[] = [
      ...base1hEdges,
      { source: svc('ids-bff-client'), target: svc('keycloak'), requests: 20, failedRequests: 1, rpm: 0.5, errorRate: 5, avgMs: 15 },
      { source: svc('ids-command-center-client'), target: svc('keycloak'), requests: 10, failedRequests: 0, rpm: 0.2, errorRate: 0, avgMs: 14 }
    ]

    for (const variantEdges of [base1hEdges, edges24h]) {
      const m = buildTopologyGraphModel({
        edges: variantEdges,
        currentNamespace: 'ids-service-dev',
        layoutMode: 'layered'
      })
      const lastLane = m.swimlanes[m.swimlanes.length - 1]!
      expect(lastLane.title).toBe('认证与基础支撑层')

      const uac = m.nodes.find(n => n.name === 'ids-uac-client')!
      const basedata = m.nodes.find(n => n.name === 'ids-basedata-client')!
      const keycloak = m.nodes.find(n => n.name === 'keycloak')!
      const cti = m.nodes.find(n => n.name === 'ids-cti-client')!

      expect(uac.layer).toBe(lastLane.index)
      expect(basedata.layer).toBe(lastLane.index)
      expect(keycloak.layer).toBe(lastLane.index)
      expect(cti.layer).toBeLessThan(lastLane.index)
      expect(uac.x).toBeLessThan(keycloak.x)
    }
  })

  it('defaults to dark war-room cockpit, switches to light theme, and supports node & edge inspection drill-downs', async () => {
    const payload: ApmTopology = {
      coverage: 'observed',
      warnings: [],
      total: sampleIdsEdges.length,
      services: [
        svc('ids-seat-web'),
        svc('ids-bff-client'),
        svc('ids-uac-client'),
        svc('ids-command-center-client'),
        svc('ids-report-client'),
        svc('ids-xxljob-web-service'),
        svc('keycloak'),
        svc('ids-basedata-client')
      ],
      nodes: [
        { name: 'ids-seat-web', serviceNamespace: '', browserEntry: true, rpm: 260, errorRate: 0, p95Ms: 95, apdex: 0.98 },
        { name: 'ids-bff-client', serviceNamespace: '', rpm: 510, errorRate: 1.58, failedRequests: 24, p95Ms: 680, apdex: 0.84 }
      ],
      edges: sampleIdsEdges
    }
    mocks.getTopology.mockResolvedValue(payload)

    const wrapper = mount(ApmTopologyView, {
      props: {
        clusterId: 1,
        query: {
          namespace: 'ids-service-dev',
          start: '2026-12-10T13:49:29Z',
          end: '2026-12-10T14:49:29Z',
          serviceName: '',
          serviceNamespace: ''
        },
        depth: 1,
        traceReady: true,
        revision: 1
      },
      global: {
        plugins: [ElementPlus],
        stubs: { ApmTopologyCanvas }
      }
    })
    wrappers.push(wrapper)
    await flushPromises()
    await new Promise(r => setTimeout(r, 30))
    await flushPromises()

    // Default theme must be Dark War-Room ('is-dark')
    expect(wrapper.find('.topology-cockpit.is-dark').exists()).toBe(true)
    expect(wrapper.text()).toContain('暗夜指挥舱')
    expect(wrapper.text()).toContain('异常边 2')
    expect(wrapper.text()).toContain('慢调用 1')

    // Switch to light workbench theme via 1-click toggle
    const themeBtn = wrapper.findAll('.cockpit-toggle-btn').find(b => b.text().includes('暗夜指挥舱'))!
    await themeBtn.trigger('click')
    expect(wrapper.find('.topology-cockpit.is-light').exists()).toBe(true)
    expect(wrapper.text()).toContain('浅色工作台')

    // Click an edge row in the table to open Edge Inspector and drill into failed traces
    const firstRow = wrapper.find('.topology-table tbody tr')
    await firstRow.trigger('click')
    expect(wrapper.find('.cockpit-inspector').exists()).toBe(true)
    expect(wrapper.text()).toContain('调用边实时指标')

    const traceFailBtn = wrapper.findAll('.cockpit-inspector button').find(b => b.text().includes('追踪此调用失败瀑布图'))!
    await traceFailBtn.trigger('click')
    expect(wrapper.emitted('search')?.[0]?.[1]).toBe(true)

    // Switch from edge inspector endpoint to Node Inspector and jump to endpoints view
    await wrapper.find('.route-endpoint').trigger('click')
    expect(wrapper.text()).toContain('上游调用方')
    const endpointsBtn = wrapper.findAll('.cockpit-inspector button').find(b => b.text() === '慢端点')!
    await endpointsBtn.trigger('click')
    expect(wrapper.emitted('openServiceView')?.[0]).toEqual(['ids-seat-web', '', 'endpoints'])
  })

  it('places external middleware in dedicated rightmost swimlane, toggles external view, and renders correlated Host & Database drill-downs', async () => {
    const extEdges: ApmTopologyEdge[] = [
      ...sampleIdsEdges,
      { source: svc('ids-bff-client'), target: svc('redis@192.168.173.198'), connectionType: 'database', requests: 1800, failedRequests: 0, rpm: 300, errorRate: 0, avgMs: 2.4, p95Ms: 8 },
      { source: svc('ids-command-center-client'), target: svc('postgresql@192.168.173.198:54321'), connectionType: 'database', requests: 620, failedRequests: 0, rpm: 103.3, errorRate: 0, avgMs: 14, p95Ms: 36 },
      { source: svc('ids-command-center-client'), target: svc('rabbitmq@192.168.173.198:5672'), connectionType: 'virtual_node', requests: 90, failedRequests: 0, rpm: 15, errorRate: 0, avgMs: 6, p95Ms: 18 }
    ]

    const model = buildTopologyGraphModel({
      edges: extEdges,
      currentNamespace: 'ids-service-dev',
      layoutMode: 'layered'
    })

    const infraLane = model.swimlanes.find(l => l.title === '认证与基础支撑层')!
    const extLane = model.swimlanes[model.swimlanes.length - 1]!
    expect(infraLane).toBeTruthy()
    expect(extLane.title).toBe('外部中间件与存储层')
    expect(extLane.external).toBe(true)
    expect(extLane.index).toBeGreaterThan(infraLane.index)
    expect(model.stats.externalCount).toBe(3)

    const mqEdge = model.edges.find(e => e.raw.target.name === 'rabbitmq@192.168.173.198:5672')!
    expect(mqEdge.asyncMessaging).toBe(true)
    expect(mqEdge.externalTarget).toBe(true)

    const payload: ApmTopology = {
      coverage: 'observed',
      warnings: [],
      total: extEdges.length,
      services: [
        svc('ids-seat-web'),
        svc('ids-bff-client'),
        svc('ids-command-center-client'),
        svc('postgresql@192.168.173.198:54321'),
        svc('redis@192.168.173.198'),
        svc('rabbitmq@192.168.173.198:5672')
      ],
      nodes: [
        {
          name: 'postgresql@192.168.173.198:54321',
          serviceNamespace: '',
          external: true,
          middlewareType: 'postgresql',
          endpoint: '192.168.173.198:54321',
          rpm: 103.3,
          errorRate: 0,
          p95Ms: 36,
          linkedHost: {
            id: 86,
            name: '192.168.173.198',
            ip: '192.168.173.198',
            online: true,
            osType: 'linux',
            managementMode: 'agent',
            cpuUsage: 10.9,
            memoryUsage: 70.3,
            diskUsage: 47.7,
            canView: true,
            canTerminal: true
          },
          linkedDatabases: [
            {
              id: 1,
              name: 'ids-service-dev-pg',
              dbType: 'postgresql',
              host: '192.168.173.198',
              port: 54321,
              defaultDatabase: 'ids-dev',
              version: '17.9',
              status: 'enabled',
              canView: true
            }
          ]
        }
      ],
      edges: extEdges
    }
    mocks.getTopology.mockResolvedValue(payload)

    const wrapper = mount(ApmTopologyView, {
      props: {
        clusterId: 5,
        query: {
          namespace: 'ids-service-dev',
          start: '2026-12-12T13:00:00Z',
          end: '2026-12-12T14:00:00Z',
          serviceName: '',
          serviceNamespace: ''
        },
        depth: 1,
        traceReady: true,
        revision: 1
      },
      global: {
        plugins: [ElementPlus],
        stubs: { ApmTopologyCanvas }
      }
    })
    wrappers.push(wrapper)
    await flushPromises()
    await new Promise(r => setTimeout(r, 30))
    await flushPromises()

    expect(wrapper.text()).toContain('外部依赖 3/3')
    expect(wrapper.text()).toContain('外部中间件与存储层')

    // Click the PostgreSQL external edge row in the table, then inspect the target external node
    const pgRow = wrapper.findAll('.topology-table tbody tr').find(r => r.text().includes('PostgreSQL · 192.168.173.198:54321'))!
    await pgRow.trigger('click')
    const endpoints = wrapper.findAll('.route-endpoint')
    await endpoints[1]!.trigger('click')

    const assetPanel = wrapper.find('[data-testid="external-asset-panel"]')
    expect(assetPanel.exists()).toBe(true)
    expect(assetPanel.text()).toContain('已自动撞库关联')
    expect(assetPanel.text()).toContain('192.168.173.198')
    expect(assetPanel.text()).toContain('ids-service-dev-pg')
    expect(assetPanel.text()).toContain('数据库工作台')
    expect(assetPanel.text()).toContain('WebSSH 终端')

    // Toggle external dependencies OFF and verify count drops cleanly
    const extToggle = wrapper.findAll('.cockpit-toggle-btn').find(b => b.text().includes('外部依赖 (3)'))!
    await extToggle.trigger('click')
    expect(wrapper.text()).toContain('外部依赖 0/3')
  })

  it('extracts external middleware nodes from single-trace CLIENT/PRODUCER spans while collapsing Redis Cluster ports', () => {
    const mkSpan = (spanId: string, parentSpanId: string, serviceName: string, kind: string, attributes: Record<string, unknown>): TraceSpan => ({
      spanId,
      parentSpanId,
      serviceName,
      name: spanId,
      kind,
      status: 'ok',
      startTime: '2026-12-12T14:00:00Z',
      durationNs: '1000000',
      offsetNs: '0',
      attributes,
      resourceAttributes: {},
      events: []
    })

    const graph = traceServiceGraph([
      mkSpan('s1', '', 'ids-bff-client', 'server', {}),
      mkSpan('s2', 's1', 'ids-bff-client', 'client', { 'server.address': '172.20.71.168', 'server.port': '80' }),
      mkSpan('s3', 's2', 'ids-system-client', 'server', {}),
      mkSpan('s4', 's1', 'ids-bff-client', 'client', { 'db.system': 'redis', 'server.address': '192.168.173.198', 'server.port': '7003' }),
      mkSpan('s5', 's1', 'ids-bff-client', 'client', { 'db.system': 'redis', 'server.address': '192.168.173.198', 'server.port': '7005' }),
      mkSpan('s6', 's3', 'ids-system-client', 'client', { 'db.system': 'postgresql', 'server.address': '192.168.173.198', 'server.port': '54321' }),
      mkSpan('s7', 's3', 'ids-system-client', 'producer', { 'messaging.system': 'rabbitmq', 'server.address': '192.168.173.198', 'server.port': '5672' }),
      mkSpan('s8', 's3', 'ids-system-client', 'client', { 'server.address': '172.20.99.12', 'server.port': '80' })
    ])

    const nodeNames = graph.nodes.map(n => n.name)
    expect(nodeNames).toContain('ids-bff-client')
    expect(nodeNames).toContain('ids-system-client')
    expect(nodeNames).toContain('redis@192.168.173.198')
    expect(nodeNames).toContain('postgresql@192.168.173.198:54321')
    expect(nodeNames).toContain('rabbitmq@192.168.173.198:5672')
    // Must not create Pod-IP virtual nodes
    expect(nodeNames.some(n => n.includes('172.20.'))).toBe(false)

    const redisEdge = graph.edges.find(e => e.target === 'redis@192.168.173.198')!
    expect(redisEdge.count).toBe(2)
    expect(redisEdge.externalTarget).toBe(true)
  })

  it('prevents IP/port truncation on cards, groups same-host middleware, computes blast radius, saves aliases, renders trace insights, and triggers pre-filled onboarding', async () => {
    expect(NODE_CARD_WIDTH).toBe(238)
    expect(middleEllipsisAddress('192.168.173.198', 19)).toBe('192.168.173.198')
    expect(middleEllipsisAddress('haerbin.cloud.telewave.com.cn', 19)).toContain('…')
    expect(middleEllipsisAddress('haerbin.cloud.telewave.com.cn', 19)).toContain('com.cn')

    const richEdges: ApmTopologyEdge[] = [
      ...sampleIdsEdges,
      { source: svc('ids-bff-client'), target: svc('redis@192.168.173.198'), connectionType: 'database', requests: 1800, failedRequests: 0, rpm: 300, errorRate: 0, avgMs: 2.4, p95Ms: 8 },
      { source: svc('ids-command-center-client'), target: svc('postgresql@192.168.173.198:54321'), connectionType: 'database', requests: 620, failedRequests: 0, rpm: 103.3, errorRate: 0, avgMs: 14, p95Ms: 36 },
      { source: svc('ids-report-client'), target: svc('rabbitmq@192.168.173.198:5672'), connectionType: 'messaging_system', requests: 90, failedRequests: 0, rpm: 15, errorRate: 0, avgMs: 6, p95Ms: 18 },
      { source: svc('ids-report-client'), target: svc('http@192.168.173.138:9696'), connectionType: 'virtual_node', requests: 30, failedRequests: 0, rpm: 5, errorRate: 0, avgMs: 8200, p95Ms: 14500 },
      { source: svc('ids-command-center-client'), target: svc('postgresql@192.168.170.143:5432'), connectionType: 'database', requests: 42, failedRequests: 2, rpm: 7, errorRate: 4.76, avgMs: 85, p95Ms: 420 }
    ]

    const model = buildTopologyGraphModel({
      edges: richEdges,
      rawNodes: [
        {
          name: 'http@192.168.173.138:9696',
          serviceNamespace: '',
          external: true,
          middlewareType: 'http',
          category: 'http',
          host: '192.168.173.138',
          port: 9696,
          endpoint: '192.168.173.138:9696'
        }
      ],
      currentNamespace: 'ids-service-dev',
      layoutMode: 'layered'
    })

    // 1. Card primary title removes redundant type prefix and preserves locked :port badge
    const pgCard = model.nodes.find(n => n.name === 'postgresql@192.168.173.198:54321')!
    const redisCard = model.nodes.find(n => n.name === 'redis@192.168.173.198')!
    const httpCard = model.nodes.find(n => n.name === 'http@192.168.173.138:9696')!
    expect(pgCard.cardPrimaryTitle).toBe('192.168.173.198')
    expect(pgCard.portBadge).toBe(':54321')
    expect(redisCard.cardPrimaryTitle).toBe('192.168.173.198')
    expect(redisCard.portBadge).toBe('Cluster')
    expect(httpCard.cardPrimaryTitle).toBe('192.168.173.138')
    expect(httpCard.portBadge).toBe(':9696')

    // 2. Same-host middleware (PG, Redis, RabbitMQ on 192.168.173.198) share one Host Group Box in same column with zero overlap
    const host198Group = model.hostGroups.find(g => g.hostKey === '192.168.173.198')!
    expect(host198Group).toBeTruthy()
    expect(host198Group.nodeIds.length).toBe(3)
    const mqCard = model.nodes.find(n => n.name === 'rabbitmq@192.168.173.198:5672')!
    expect(pgCard.x).toBe(redisCard.x)
    expect(redisCard.x).toBe(mqCard.x)
    for (let i = 0; i < model.nodes.length; i++) {
      for (let j = i + 1; j < model.nodes.length; j++) {
        const a = model.nodes[i]!
        const b = model.nodes[j]!
        const overlapX = Math.abs(a.x - b.x) < NODE_CARD_WIDTH - 4
        const overlapY = Math.abs(a.y - b.y) < NODE_CARD_HEIGHT - 4
        expect(overlapX && overlapY).toBe(false)
      }
    }

    // 3. Blast radius walks direct callers (bff, command-center, report) AND upstream callers (seat-web, xxljob)
    const blast = computeHostBlastRadius(model, '192.168.173.198')!
    expect(blast.middlewareNodeIds.size).toBe(3)
    expect(blast.directCallerIds.size).toBe(3)
    expect(blast.upstreamCallerIds.size).toBe(2)

    // 4. Component interactions: Category filter, Alias save, Trace Insights waterfall jump, and 1-click onboarding
    mocks.getTopology.mockResolvedValue({
      coverage: 'observed',
      warnings: [],
      total: richEdges.length,
      services: richEdges.flatMap(e => [e.source, e.target]),
      nodes: [
        {
          name: 'postgresql@192.168.170.143:5432',
          serviceNamespace: '',
          external: true,
          middlewareType: 'postgresql',
          category: 'database',
          host: '192.168.170.143',
          port: 5432,
          endpoint: '192.168.170.143:5432',
          rpm: 7,
          errorRate: 4.76,
          failedRequests: 2,
          p95Ms: 420
        }
      ],
      edges: richEdges
    } satisfies ApmTopology)

    mocks.saveAlias.mockResolvedValue({
      canonical: 'postgresql@192.168.170.143:5432',
      alias: '历史警情归档库',
      remark: '旧版只读库'
    })
    mocks.getInsights.mockResolvedValue({
      canonical: 'postgresql@192.168.170.143:5432',
      sampledTraces: 3,
      matchedSpans: 5,
      targets: [{ name: 'ods7alm', kind: 'database', callCount: 5, errorCount: 1, maxMs: 420, services: ['ids-command-center-client'] }],
      operations: [
        {
          serviceName: 'ids-command-center-client',
          operation: 'SELECT t_legacy_alarm',
          targetName: 'ods7alm',
          sampleCount: 5,
          errorCount: 1,
          avgMs: 92,
          maxMs: 420,
          sampleTraceId: '0123456789abcdef0123456789abcdef',
          sampleSpanId: 'abcdef0123456789'
        }
      ]
    })

    const wrapper = mount(ApmTopologyView, {
      props: {
        clusterId: 5,
        query: {
          namespace: 'ids-service-dev',
          start: '2026-12-12T13:00:00Z',
          end: '2026-12-12T14:00:00Z',
          serviceName: '',
          serviceNamespace: ''
        },
        depth: 1,
        traceReady: true,
        revision: 1
      },
      global: {
        plugins: [ElementPlus],
        stubs: { ApmTopologyCanvas }
      }
    })
    wrappers.push(wrapper)
    await flushPromises()
    await new Promise(r => setTimeout(r, 35))
    await flushPromises()

    // Verify locked :port pill is rendered on canvas cards without truncating IP
    const portPills = wrapper.findAll('.node-port-pill').map(el => el.text())
    expect(portPills).toContain(':54321')
    expect(portPills).toContain(':9696')
    expect(portPills).toContain('Cluster')

    // Test external category filter ('外部 HTTP' keeps only 1 external node)
    const catFilter = wrapper.find('[data-testid="external-category-filter"]')
    const httpCatBtn = catFilter.findAll('button').find(b => b.text() === '外部 HTTP')!
    await httpCatBtn.trigger('click')
    expect(wrapper.text()).toContain('外部依赖 1/5')
    const allCatBtn = catFilter.findAll('button').find(b => b.text() === '全部外部')!
    await allCatBtn.trigger('click')
    expect(wrapper.text()).toContain('外部依赖 5/5')

    // Select unmanaged PostgreSQL node (192.168.170.143:5432) via table -> drawer
    const unmanagedRow = wrapper.findAll('.topology-table tbody tr').find(r => r.text().includes('192.168.170.143:5432'))!
    await unmanagedRow.trigger('click')
    await wrapper.findAll('.route-endpoint')[1]!.trigger('click')
    await flushPromises()

    // Verify trace insights rendered ods7alm and 1-click waterfall jump emits openTrace
    const insightsPanel = wrapper.find('[data-testid="external-insights-panel"]')
    expect(insightsPanel.text()).toContain('ods7alm')
    expect(insightsPanel.text()).toContain('SELECT t_legacy_alarm')
    await wrapper.find('[data-testid="insight-open-trace-btn"]').trigger('click')
    expect(wrapper.emitted('openTrace')?.[0]).toEqual(['0123456789abcdef0123456789abcdef', 'abcdef0123456789'])

    // Save business alias and verify card title updates immediately
    await wrapper.find('.alias-edit-link').trigger('click')
    const aliasInputs = wrapper.findAll('.alias-input')
    await aliasInputs[0]!.setValue('历史警情归档库')
    await aliasInputs[1]!.setValue('旧版只读库')
    const saveBtn = wrapper.find('[data-testid="external-alias-panel"]').findAll('button').find(b => b.text().includes('保存标注'))!
    await saveBtn.trigger('click')
    await flushPromises()
    expect(mocks.saveAlias).toHaveBeenCalledWith(5, {
      namespace: 'ids-service-dev',
      canonical: 'postgresql@192.168.170.143:5432',
      alias: '历史警情归档库',
      remark: '旧版只读库'
    })
    expect(wrapper.findAll('.topo-service-title').map(e => e.text())).toContain('历史警情归档库')

    // Toggle Blast Radius simulation from drawer button
    await wrapper.find('[data-testid="toggle-blast-radius-btn"]').trigger('click')
    expect(wrapper.find('[data-testid="blast-radius-banner"]').exists()).toBe(true)

    // 1-click pre-filled database onboarding pushes exact query parameters
    await wrapper.find('[data-testid="onboard-db-btn"]').trigger('click')
    expect(mocks.routerPush).toHaveBeenCalledWith({
      path: '/asset/databases',
      query: {
        prefillCreate: '1',
        prefillDbType: 'postgresql',
        prefillHost: '192.168.170.143',
        prefillPort: '5432',
        prefillName: '历史警情归档库'
      }
    })
  })
})
