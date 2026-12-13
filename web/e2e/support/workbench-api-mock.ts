import { expect, type Page, type Route } from '@playwright/test'
import { mockCluster, mockMenus, mockUser } from '../fixtures/kubernetes'

export type WorkbenchRecordedRequest = {
  method: string
  pathname: string
  search: string
}

export type WorkbenchMockResponse = {
  data?: unknown
  businessError?: { code?: number | string; message: string }
  delayMs?: number
}

export type WorkbenchApiMockOptions = {
  loggingStatusResponses?: WorkbenchMockResponse[]
  trafficOverviewResponses?: WorkbenchMockResponse[]
  trafficTopologyResponses?: WorkbenchMockResponse[]
}

export const loggingStatusPath = (clusterId: number) => (
  `/api/v1/plugins/kubernetes/clusters/${clusterId}/logging-workbench/status`
)

export const loggingQueryPath = (clusterId: number) => (
  `/api/v1/plugins/kubernetes/clusters/${clusterId}/logging-workbench/context-query`
)

export const trafficOverviewPath = (clusterId: number) => (
  `/api/v1/plugins/kubernetes/clusters/${clusterId}/network/traffic-governance/overview`
)

export const trafficTopologyPath = (clusterId: number) => (
  `/api/v1/plugins/kubernetes/clusters/${clusterId}/network/traffic-governance/topology`
)

const success = (data: unknown) => ({ code: 0, message: 'success', data })

export const defaultLoggingStatus = {
  schemaVersion: 'capability-v2',
  key: 'logging',
  displayName: '日志',
  bound: true,
  status: 'Healthy',
  mode: 'external',
  config: {},
  health: { status: 'Healthy', ready: true, lastCheckedAt: '2026-09-05T01:58:00.000Z' },
  capabilities: { supportsTail: true },
  updatedAt: '2026-09-05T01:58:00.000Z',
}

export const defaultLoggingQuery = {
  schemaVersion: 'capability-v2',
  queryId: 'query-e2e-1',
  lines: [{
    timestamp: '2026-09-05T01:59:30.000Z',
    unixNano: '1788573570000000000',
    namespace: 'apps',
    pod: 'api-7d8f9',
    container: 'api',
    level: 'info',
    message: 'workbench fixture ready',
  }],
  truncated: false,
  stats: { totalLines: 1, durationMs: 7 },
  warnings: [],
}

export const defaultTrafficScanId = 'scan-01JABCDEF0123456789ABCDE'

export const defaultTrafficOverview = {
  schemaVersion: 'capability-v2',
  clusterId: mockCluster.id,
  scanId: defaultTrafficScanId,
  snapshotTime: '2026-09-05T01:58:00.000Z',
  status: 'healthy',
  mode: 'readonly',
  gatewayApiAvailable: true,
  gatewayApiDiscovery: {
    installed: true,
    preferredVersion: 'v1',
    availableResources: ['gatewayclasses', 'gateways', 'httproutes'],
    unavailableResources: [],
  },
  metrics: {
    ingressCount: 2,
    ingressClassCount: 1,
    gatewayClassCount: 1,
    gatewayCount: 1,
    httpRouteCount: 3,
    referenceGrantCount: 0,
    controllerCount: 1,
    publicEntryCount: 2,
    tlsRiskCount: 0,
    backendRiskCount: 0,
    ingressNginxRiskCount: 0,
    diagnosticCount: 0,
  },
  riskSummary: {},
  lastScan: {
    status: 'healthy',
    partial: false,
    durationMs: 8,
    finishedAt: '2026-09-05T01:58:00.000Z',
  },
  controllers: [],
  ingresses: [],
  gatewayApiResources: [],
  diagnostics: [],
  observability: {
    logsEnabled: true,
    health: 'healthy',
    matchStatus: 'matched',
    confidence: 'high',
    route: '/kubernetes/logging',
  },
  permissionWarnings: [],
}

export const defaultTrafficTopology = {
  schemaVersion: 'capability-v2',
  scanId: defaultTrafficScanId,
  snapshotTime: '2026-09-05T01:58:00.000Z',
  root: { kind: 'Cluster', name: mockCluster.name },
  nodes: [{
    id: 'gateway:apps/public',
    kind: 'Gateway',
    namespace: 'apps',
    name: 'public',
    title: 'public',
    health: 'healthy',
    riskLevel: 'none',
  }],
  edges: [],
  diagnostics: [],
  degradedPermissions: [],
}

async function fulfillJSON(route: Route, data: unknown, status = 200) {
  if (route.request().method() === 'HEAD') {
    await route.fulfill({ status })
    return
  }
  await route.fulfill({
    status,
    contentType: 'application/json; charset=utf-8',
    body: JSON.stringify(data),
  })
}

/**
 * Closed-world fixture for the two P6 read workbenches. The only accepted
 * non-GET requests are bounded log queries and their volume aggregation. In particular,
 * Traffic scans and every legacy `/addons` endpoint are rejected and recorded.
 */
export class WorkbenchApiMock {
  readonly requests: WorkbenchRecordedRequest[] = []
  readonly forbiddenMutations: WorkbenchRecordedRequest[] = []
  readonly legacyRequests: WorkbenchRecordedRequest[] = []
  readonly unhandled: WorkbenchRecordedRequest[] = []
  private readonly loggingStatusResponses: WorkbenchMockResponse[]
  private readonly trafficOverviewResponses: WorkbenchMockResponse[]
  private readonly trafficTopologyResponses: WorkbenchMockResponse[]

  constructor(options: WorkbenchApiMockOptions = {}) {
    this.loggingStatusResponses = [...(options.loggingStatusResponses ?? [])]
    this.trafficOverviewResponses = [...(options.trafficOverviewResponses ?? [])]
    this.trafficTopologyResponses = [...(options.trafficTopologyResponses ?? [])]
  }

  async install(page: Page) {
    await page.route('**/*', async route => {
      const pathname = new URL(route.request().url()).pathname
      if (!pathname.startsWith('/api/')) {
        await route.fallback()
        return
      }
      await this.handle(route)
    })
  }

  private async fulfillResponse(route: Route, response: WorkbenchMockResponse | undefined, fallback: unknown) {
    if (response?.delayMs) await new Promise(resolve => setTimeout(resolve, response.delayMs))
    if (response?.businessError) {
      await fulfillJSON(route, {
        code: response.businessError.code ?? 503,
        message: response.businessError.message,
        data: null,
      })
      return
    }
    await fulfillJSON(route, success(
      response && Object.prototype.hasOwnProperty.call(response, 'data') ? response.data : fallback,
    ))
  }

  private async handle(route: Route) {
    const request = route.request()
    const method = request.method().toUpperCase()
    const url = new URL(request.url())
    const recorded = { method, pathname: url.pathname, search: url.search }
    this.requests.push(recorded)

    if (recorded.pathname.includes('/addons')) this.legacyRequests.push(recorded)

    if (method === 'OPTIONS') {
      await route.fulfill({ status: 204 })
      return
    }

    if (['/api/v1/system/mfa-policy', '/api/v1/system/config/security'].includes(recorded.pathname) && method === 'GET') {
      await fulfillJSON(route, success({ mfaEnforced: false }))
      return
    }
    if (recorded.pathname === '/api/v1/mfa/status' && method === 'GET') {
      await fulfillJSON(route, success({ isEnabled: true, mfaType: '', hasBackup: false }))
      return
    }
    if (['/api/v1/public/config', '/api/v1/system/config'].includes(recorded.pathname) && method === 'GET') {
      await fulfillJSON(route, success({
        basic: { systemName: 'OpsHub', systemLogo: '', systemDescription: '运维管理平台' },
      }))
      return
    }
    if (recorded.pathname === '/api/v1/profile' && method === 'GET') {
      await fulfillJSON(route, success(mockUser))
      return
    }
    if (recorded.pathname === '/api/v1/permissions/current' && method === 'GET') {
      await fulfillJSON(route, success({
        codes: [],
        navigation: [
          '/kubernetes/access', '/kubernetes/applications', '/kubernetes/cluster-inspection', '/kubernetes/clusters', '/kubernetes/config',
          '/kubernetes/custom-resources', '/kubernetes/explorer', '/kubernetes/helm', '/kubernetes/logging', '/kubernetes/namespaces',
          '/kubernetes/network', '/kubernetes/nodes', '/kubernetes/storage', '/kubernetes/tracing', '/kubernetes/workloads',
          '/monitor/alert-channels', '/monitor/host-alert-rules', '/asset/agents', '/asset/host-inspections', '/asset/hosts',
        ],
      }))
      return
    }
    if (recorded.pathname === '/api/v1/menus/user' && method === 'GET') {
      await fulfillJSON(route, success(mockMenus))
      return
    }
    if (recorded.pathname === '/api/v1/plugins/kubernetes/clusters' && method === 'GET') {
      await fulfillJSON(route, success([mockCluster]))
      return
    }
    if (recorded.pathname === '/api/v1/plugins/kubernetes/resources/namespaces' && method === 'GET') {
      await fulfillJSON(route, success([{ name: 'apps' }, { name: 'default' }]))
      return
    }
    const inspectMatch = /^\/api\/v1\/plugins\/kubernetes\/clusters\/(\d+)\/resources\/inspect$/.exec(recorded.pathname)
    if (inspectMatch && method === 'GET') {
      const clusterId = Number(inspectMatch[1])
      const kind = url.searchParams.get('kind') || 'Pod'
      const name = url.searchParams.get('name') || 'resource'
      const namespace = url.searchParams.get('namespace') || ''
      const uid = url.searchParams.get('uid') || `${kind.toLowerCase()}-uid`
      await fulfillJSON(route, success({
        ref: { clusterId, apiGroup: '', version: 'v1', resource: `${kind.toLowerCase()}s`, kind, namespace, name, uid, resourceVersion: '20' },
        status: 'Running',
        health: 'healthy',
        observedAt: '2026-10-03T01:00:00Z',
        uidMismatch: false,
        highlights: [],
        events: [],
      }))
      return
    }
    const crdInspectMatch = /^\/api\/v1\/plugins\/kubernetes\/clusters\/(\d+)\/custom-resources\/([^/]+)\/inspect$/.exec(recorded.pathname)
    if (crdInspectMatch && method === 'GET') {
      const clusterId = Number(crdInspectMatch[1])
      const name = decodeURIComponent(crdInspectMatch[2] || 'custom')
      await fulfillJSON(route, success({
        ref: {
          clusterId,
          apiGroup: url.searchParams.get('apiGroup') || 'example.io',
          version: url.searchParams.get('version') || 'v1',
          resource: url.searchParams.get('resource') || 'items',
          kind: url.searchParams.get('kind') || 'CustomItem',
          namespace: url.searchParams.get('namespace') || '',
          name,
          uid: url.searchParams.get('uid') || 'crd-uid',
          resourceVersion: '10',
        },
        generation: 1,
        conditions: [],
        controllerStatus: 'Unknown',
        editable: false,
        events: [],
      }))
      return
    }

    if (recorded.pathname === `/api/v1/plugins/kubernetes/clusters/${mockCluster.id}/logging-workbench/resources` && method === 'GET') {
      const resource = url.searchParams.get('resource')
      const items = resource === 'namespace' ? ['apps', 'ids-monitoring', 'payments'] : resource === 'pod' ? ['api-7d8f9', 'api-2'] : resource === 'workload' ? ['api', 'checkout'] : ['api', 'sidecar']
      await fulfillJSON(route, success({ items, truncated: false }))
      return
    }

    if (recorded.pathname === loggingStatusPath(mockCluster.id) && method === 'GET') {
      await this.fulfillResponse(route, this.loggingStatusResponses.shift(), defaultLoggingStatus)
      return
    }
    if (recorded.pathname === loggingQueryPath(mockCluster.id) && method === 'POST') {
      await fulfillJSON(route, success(defaultLoggingQuery))
      return
    }
    if (recorded.pathname === `/api/v1/plugins/kubernetes/clusters/${mockCluster.id}/logging-workbench/histogram` && method === 'POST') {
      const query = request.postDataJSON()
      const start = Date.parse(query.start), end = Date.parse(query.end)
      const intervalMs = (end - start) / 60
      await fulfillJSON(route, success({
        buckets: Array.from({ length: 60 }, (_, index) => ({
          start: new Date(start + index * intervalMs).toISOString(),
          end: new Date(start + (index + 1) * intervalMs).toISOString(), count: index === 58 ? 1 : 0,
        })),
        totalLines: 1, intervalMs,
      }))
      return
    }
    if (recorded.pathname === trafficOverviewPath(mockCluster.id) && method === 'GET') {
      await this.fulfillResponse(route, this.trafficOverviewResponses.shift(), defaultTrafficOverview)
      return
    }
    if (recorded.pathname === trafficTopologyPath(mockCluster.id) && method === 'GET') {
      await this.fulfillResponse(route, this.trafficTopologyResponses.shift(), defaultTrafficTopology)
      return
    }

    if (!['GET', 'HEAD'].includes(method)) this.forbiddenMutations.push(recorded)
    this.unhandled.push(recorded)
    await fulfillJSON(route, {
      code: 500,
      message: `Unhandled workbench E2E API fixture: ${method} ${recorded.pathname}`,
      data: null,
    }, 500)
  }

  count(pathname: string) {
    return this.requests.filter(request => request.pathname === pathname).length
  }

  countWhere(predicate: (request: WorkbenchRecordedRequest) => boolean) {
    return this.requests.filter(predicate).length
  }

  assertSafeAndHandled() {
    expect(this.forbiddenMutations, 'workbench attempted an uncontrolled API mutation').toEqual([])
    expect(this.legacyRequests, 'workbench called a legacy /addons API').toEqual([])
    expect(this.unhandled, 'workbench called an API without a deterministic fixture').toEqual([])
  }

  assertRequestBudget(maxTotal: number, perPath: Record<string, number> = {}) {
    expect(this.requests.length, 'workbench API request budget exceeded').toBeLessThanOrEqual(maxTotal)
    for (const [pathname, maximum] of Object.entries(perPath)) {
      expect(this.count(pathname), `${pathname} request budget exceeded`).toBeLessThanOrEqual(maximum)
    }
  }
}
