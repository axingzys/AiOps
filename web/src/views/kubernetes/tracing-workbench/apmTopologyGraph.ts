import type {
  ApmLinkedDatabase,
  ApmLinkedHost,
  ApmLinkedMonitor,
  ApmServiceIdentity,
  ApmTopologyEdge,
  ApmTopologyNode
} from '@/api/kubernetesApm'
import { middlewareLabel, parseCanonicalExternalPeer } from './traceServiceGraph'

export type TopologyLayoutMode = 'layered' | 'radial'
export type TopologyHealth = 'error' | 'slow' | 'healthy'
export type TopologyServiceRole = 'entry' | 'gateway' | 'service' | 'infra' | 'external'
export type TopologyFilterMode = 'all' | 'anomaly' | 'high-traffic'
export type ExternalCategoryBucket = 'data' | 'messaging' | 'http'
export type ExternalCategoryFilter = 'all' | ExternalCategoryBucket | 'hidden'

export const TOPOLOGY_SLOW_P95_MS = 500
export const TOPOLOGY_SLOW_AVG_MS = 250
export const NODE_CARD_WIDTH = 238
export const NODE_CARD_HEIGHT = 76

export interface PositionedTopologyNode {
  id: string
  name: string
  displayName: string
  cardPrimaryTitle: string
  portBadge: string
  subtitleAddr: string
  alias: string
  remark: string
  host: string
  port: number
  hostKey: string
  externalCategory: ExternalCategoryBucket | ''
  serviceNamespace: string
  role: TopologyServiceRole
  roleLabel: string
  health: TopologyHealth
  browserEntry: boolean
  external: boolean
  middlewareType: string
  endpoint: string
  resolvedIp: string
  kubernetesService: string
  linkedHost: ApmLinkedHost | null
  linkedDatabases: ApmLinkedDatabase[]
  linkedMonitors: ApmLinkedMonitor[]
  inDegree: number
  outDegree: number
  rpm: number
  requests: number
  failedRequests: number
  errorRate: number
  avgMs: number | null
  p95Ms: number | null
  apdex: number | null
  layer: number
  column: number
  x: number
  y: number
  inSpotlight: boolean
}

export interface TopologyHostGroup {
  hostKey: string
  hostIp: string
  hostName: string
  managed: boolean
  online: boolean
  cpuUsage: number | null
  memoryUsage: number | null
  nodeIds: string[]
  x: number
  y: number
  width: number
  height: number
}

export interface HostBlastRadius {
  hostKey: string
  hostLabel: string
  middlewareNodeIds: Set<string>
  directCallerIds: Set<string>
  upstreamCallerIds: Set<string>
  allNodeIds: Set<string>
  impactedEdgeIds: Set<string>
  totalRpmAtRisk: number
}

export interface PositionedTopologyEdge {
  id: string
  raw: ApmTopologyEdge
  sourceId: string
  targetId: string
  sourceName: string
  targetName: string
  externalTarget: boolean
  asyncMessaging: boolean
  health: TopologyHealth
  rpm: number
  requests: number
  failedRequests: number
  errorRate: number
  avgMs: number | null
  p95Ms: number | null
  strokeWidth: number
  particleCount: number
  particleDurationSec: number
  bidirectionalOffset: number
  path: string
  labelX: number
  labelY: number
  badgeText: string
  inSpotlight: boolean
}

export interface TopologySwimlane {
  index: number
  title: string
  external?: boolean
  x: number
  width: number
}

export interface TopologyGraphModel {
  width: number
  height: number
  nodes: PositionedTopologyNode[]
  edges: PositionedTopologyEdge[]
  swimlanes: TopologySwimlane[]
  hostGroups: TopologyHostGroup[]
  stats: {
    serviceCount: number
    externalCount: number
    managedExternalCount: number
    edgeCount: number
    errorEdgeCount: number
    slowEdgeCount: number
    errorNodeCount: number
    maxLatencyMs: number | null
    totalRpm: number
  }
}

export const topologyServiceId = (service: ApmServiceIdentity) =>
  JSON.stringify([service.serviceNamespace || '', service.name || ''])

export const isExternalTopologyIdentity = (service: ApmServiceIdentity, meta?: ApmTopologyNode) =>
  Boolean(meta?.external || (!service.serviceNamespace && parseCanonicalExternalPeer(service.name)))

export function classifyExternalCategory(category?: string, middlewareType?: string): ExternalCategoryBucket {
  const cat = (category || '').toLowerCase()
  const mt = (middlewareType || '').toLowerCase()
  if (
    cat === 'database' ||
    cat === 'cache' ||
    ['postgresql', 'mysql', 'mariadb', 'redis', 'mongodb', 'clickhouse', 'oracle', 'sqlserver'].includes(mt)
  ) {
    return 'data'
  }
  if (
    cat === 'messaging' ||
    cat === 'storage' ||
    cat === 'search' ||
    ['rabbitmq', 'kafka', 'rocketmq', 'activemq', 'minio', 'elasticsearch', 'opensearch'].includes(mt)
  ) {
    return 'messaging'
  }
  return 'http'
}

export function middleEllipsisAddress(addr: string, maxChars = 20): string {
  const trimmed = addr.trim()
  if (trimmed.length <= maxChars) return trimmed
  const parts = trimmed.split('.')
  if (parts.length >= 3 && !/^\d+\.\d+\.\d+\.\d+$/.test(trimmed)) {
    const first = parts[0]!
    const tail = parts.slice(-2).join('.')
    const candidate = `${first.slice(0, 12)}…${tail}`
    if (candidate.length <= maxChars + 4) return candidate
  }
  const head = Math.max(6, Math.ceil((maxChars - 1) * 0.48))
  const tail = Math.max(6, Math.floor((maxChars - 1) * 0.52))
  return `${trimmed.slice(0, head)}…${trimmed.slice(trimmed.length - tail)}`
}

export const formatTopologyServiceLabel = (
  service: ApmServiceIdentity,
  currentNamespace: string,
  meta?: ApmTopologyNode
) => {
  if (!service.serviceNamespace) {
    const peer = parseCanonicalExternalPeer(service.name)
    if (peer) {
      return meta?.alias ? `${meta.alias} (${peer.displayName})` : peer.displayName
    }
  }
  if (meta?.alias) {
    return `${meta.alias} (${service.name})`
  }
  return service.serviceNamespace && service.serviceNamespace !== currentNamespace
    ? `${service.name} (${service.serviceNamespace})`
    : service.name
}

export function evaluateEdgeHealth(edge: Pick<ApmTopologyEdge, 'failedRequests' | 'errorRate' | 'avgMs' | 'p95Ms'>): TopologyHealth {
  if ((edge.failedRequests || 0) > 0 || (edge.errorRate || 0) > 0) return 'error'
  if ((edge.p95Ms ?? 0) >= TOPOLOGY_SLOW_P95_MS || (edge.avgMs ?? 0) >= TOPOLOGY_SLOW_AVG_MS) return 'slow'
  return 'healthy'
}

export function classifyServiceRole(
  name: string,
  browserEntry = false,
  _inDegree = 0,
  _outDegree = 0
): { role: TopologyServiceRole; roleLabel: string } {
  const lower = name.toLowerCase()
  // 1. Explicit job / task schedulers (checked before '-web' so 'ids-xxljob-web-service' is a scheduler)
  if (/(?:^|[-_.])(xxljob|xxl-job|scheduler|cron|quartz)(?:$|[-_.])/.test(lower)) {
    return { role: 'entry', roleLabel: '任务调度' }
  }
  // 2. Verified browser OTel telemetry or explicit web/frontend applications
  if (browserEntry || /(?:^|[-_.])(web|browser|portal|frontend|ui|h5)(?:$|[-_.])/.test(lower)) {
    return { role: 'entry', roleLabel: 'Web 前端' }
  }
  // 3. Explicit API Gateway / BFF layer (never inferred from outDegree or 'event-bridge')
  if (/(?:^|[-_.])(bff|gateway|ingress|zuul|apisix|envoy|kong|traefik)(?:$|[-_.])/.test(lower)) {
    return { role: 'gateway', roleLabel: '网关 / BFF' }
  }
  // 4. Explicit Identity & Authentication services
  if (/(?:^|[-_.])(keycloak|uac|auth|oauth|oauth2|sso|iam|cas|oidc)(?:$|[-_.])/.test(lower)) {
    return { role: 'infra', roleLabel: '认证鉴权' }
  }
  // 5. Explicit Base Data / Dictionary / Config centers (separated from authentication)
  if (/(?:^|[-_.])(basedata|base-data|dictionary|dict|config|nacos|apollo|consul)(?:$|[-_.])/.test(lower)) {
    return { role: 'infra', roleLabel: '基础数据' }
  }
  // 6. Explicit Storage & Messaging infrastructure components
  if (
    /(?:^|[-_.])(redis|mysql|postgres|postgresql|mariadb|mongo|mongodb|elasticsearch|opensearch|clickhouse|kafka|rabbitmq|rabbit|rocketmq|minio|tempo|loki|prometheus)(?:$|[-_.])/.test(
      lower
    )
  ) {
    return { role: 'infra', roleLabel: '存储中间件' }
  }
  // 7. Default: business microservice (topological in/out degrees only position columns, never invent labels)
  return { role: 'service', roleLabel: '业务服务' }
}

function buildCubicEdgePath(
  sx: number,
  sy: number,
  tx: number,
  ty: number,
  biOffset: number
): { path: string; labelX: number; labelY: number } {
  const startX = sx + NODE_CARD_WIDTH / 2
  const startY = sy + biOffset * 0.65
  const endX = tx - NODE_CARD_WIDTH / 2
  const endY = ty + biOffset * 0.65

  // Forward left-to-right flow
  if (endX >= startX + 24) {
    const dx = Math.max(54, (endX - startX) * 0.46)
    const c1x = startX + dx
    const c1y = startY + biOffset * 0.5
    const c2x = endX - dx
    const c2y = endY + biOffset * 0.5
    const midX = 0.125 * startX + 0.375 * c1x + 0.375 * c2x + 0.125 * endX
    const midY = 0.125 * startY + 0.375 * c1y + 0.375 * c2y + 0.125 * endY
    return {
      path: `M ${startX.toFixed(1)} ${startY.toFixed(1)} C ${c1x.toFixed(1)} ${c1y.toFixed(1)}, ${c2x.toFixed(1)} ${c2y.toFixed(1)}, ${endX.toFixed(1)} ${endY.toFixed(1)}`,
      labelX: midX,
      labelY: midY - 6
    }
  }

  // Same-column vertical call: graceful right-side C-arc
  if (Math.abs(sx - tx) < 40) {
    const rightOut = Math.max(sx, tx) + NODE_CARD_WIDTH / 2 + 56 + Math.abs(biOffset)
    const sRight = sx + NODE_CARD_WIDTH / 2
    const tRight = tx + NODE_CARD_WIDTH / 2
    const midY = (startY + endY) / 2
    return {
      path: `M ${sRight.toFixed(1)} ${startY.toFixed(1)} C ${rightOut.toFixed(1)} ${startY.toFixed(1)}, ${rightOut.toFixed(1)} ${endY.toFixed(1)}, ${tRight.toFixed(1)} ${endY.toFixed(1)}`,
      labelX: rightOut - 10,
      labelY: midY
    }
  }

  // Reverse right-to-left callback: elevated or lowered S-arch avoiding cards
  const archDir = sy <= ty ? -1 : 1
  const archOffset = (78 + Math.abs(biOffset)) * archDir
  const sLeft = sx - NODE_CARD_WIDTH / 2
  const tRight = tx + NODE_CARD_WIDTH / 2
  const midX = (sLeft + tRight) / 2
  const ctrlY = (startY + endY) / 2 + archOffset
  return {
    path: `M ${sLeft.toFixed(1)} ${startY.toFixed(1)} Q ${midX.toFixed(1)} ${ctrlY.toFixed(1)}, ${tRight.toFixed(1)} ${endY.toFixed(1)}`,
    labelX: midX,
    labelY: ctrlY + (archDir < 0 ? 12 : -12)
  }
}

export function buildTopologyGraphModel(options: {
  edges: ApmTopologyEdge[]
  allEdges?: ApmTopologyEdge[]
  rawNodes?: ApmTopologyNode[]
  currentNamespace: string
  focusId?: string
  layoutMode?: TopologyLayoutMode
  nodeOverrides?: Record<string, { x: number; y: number }>
}): TopologyGraphModel {
  const {
    edges,
    allEdges,
    rawNodes = [],
    currentNamespace,
    focusId = '',
    layoutMode = 'layered',
    nodeOverrides = {}
  } = options

  if (!edges.length) {
    return {
      width: 960,
      height: 460,
      nodes: [],
      edges: [],
      swimlanes: [],
      hostGroups: [],
      stats: {
        serviceCount: 0,
        externalCount: 0,
        managedExternalCount: 0,
        edgeCount: 0,
        errorEdgeCount: 0,
        slowEdgeCount: 0,
        errorNodeCount: 0,
        maxLatencyMs: null,
        totalRpm: 0
      }
    }
  }

  const rawNodeById = new Map<string, ApmTopologyNode>()
  const rawNodeByName = new Map<string, ApmTopologyNode>()
  for (const n of rawNodes) {
    rawNodeById.set(topologyServiceId(n), n)
    if (!rawNodeByName.has(n.name)) rawNodeByName.set(n.name, n)
  }

  type Acc = {
    identity: ApmServiceIdentity
    inEdges: ApmTopologyEdge[]
    outEdges: ApmTopologyEdge[]
  }
  const accMap = new Map<string, Acc>()
  const ensure = (s: ApmServiceIdentity) => {
    const id = topologyServiceId(s)
    let acc = accMap.get(id)
    if (!acc) {
      acc = { identity: s, inEdges: [], outEdges: [] }
      accMap.set(id, acc)
    }
    return acc
  }

  for (const edge of edges) {
    ensure(edge.source).outEdges.push(edge)
    ensure(edge.target).inEdges.push(edge)
  }

  // Compute full-graph in/out degrees across un-truncated edges so low-traffic
  // incoming calls dropped by the top-64 canvas cap do not push business services into Layer 0.
  const fullEdgeList = allEdges && allEdges.length > 0 ? allEdges : edges
  const fullInCount = new Map<string, number>()
  const fullOutCount = new Map<string, number>()
  for (const edge of fullEdgeList) {
    const sId = topologyServiceId(edge.source)
    const tId = topologyServiceId(edge.target)
    if (sId === tId) continue
    fullOutCount.set(sId, (fullOutCount.get(sId) || 0) + 1)
    fullInCount.set(tId, (fullInCount.get(tId) || 0) + 1)
  }

  // Determine fault spotlight membership (anomalous edges + their direct endpoints)
  const spotlightNodeIds = new Set<string>()
  const spotlightEdgeIds = new Set<string>()
  let errorEdgeCount = 0
  let slowEdgeCount = 0
  let maxLatencyMs: number | null = null
  let totalRpm = 0

  for (const edge of edges) {
    totalRpm += edge.rpm || 0
    const lat = edge.p95Ms ?? edge.avgMs ?? null
    if (lat != null && (maxLatencyMs == null || lat > maxLatencyMs)) {
      maxLatencyMs = lat
    }
    const h = evaluateEdgeHealth(edge)
    const eid = `${topologyServiceId(edge.source)}->${topologyServiceId(edge.target)}`
    if (h === 'error') errorEdgeCount++
    else if (h === 'slow') slowEdgeCount++
    if (h !== 'healthy') {
      spotlightEdgeIds.add(eid)
      spotlightNodeIds.add(topologyServiceId(edge.source))
      spotlightNodeIds.add(topologyServiceId(edge.target))
    }
  }

  // Synthesize rich node models
  const draftNodes: PositionedTopologyNode[] = []
  let errorNodeCount = 0
  let externalCount = 0
  let managedExternalCount = 0

  for (const [id, acc] of accMap.entries()) {
    const meta = rawNodeById.get(id) || (!acc.identity.serviceNamespace ? rawNodeByName.get(acc.identity.name) : undefined)
    const parsedPeer = !acc.identity.serviceNamespace ? parseCanonicalExternalPeer(acc.identity.name) : null
    const isExternal = Boolean(meta?.external || parsedPeer)
    const middlewareType = meta?.middlewareType || parsedPeer?.middlewareType || ''
    const endpoint = meta?.endpoint || parsedPeer?.rawEndpoint || ''
    const resolvedIp = meta?.resolvedIp || ''
    const kubernetesService = meta?.kubernetesService || ''
    const linkedHost = meta?.linkedHost || null
    const linkedDatabases = meta?.linkedDatabases || []
    const linkedMonitors = meta?.linkedMonitors || []
    const alias = (meta?.alias || '').trim()
    const remark = (meta?.remark || '').trim()

    let peerHost = (meta?.host || parsedPeer?.host || '').trim()
    let peerPort = meta?.port ?? parsedPeer?.port ?? 0
    if (!peerHost && endpoint) {
      const idx = endpoint.lastIndexOf(':')
      if (idx > 0 && /^\d+$/.test(endpoint.slice(idx + 1))) {
        peerHost = endpoint.slice(0, idx)
        if (!peerPort) peerPort = Number(endpoint.slice(idx + 1))
      } else {
        peerHost = endpoint
      }
    }
    const hostKey = isExternal ? (resolvedIp || linkedHost?.ip || peerHost || '').trim().toLowerCase() : ''
    const externalCategory = isExternal ? classifyExternalCategory(meta?.category, middlewareType) : ''

    if (isExternal) {
      externalCount++
      if (linkedHost || linkedDatabases.length > 0 || linkedMonitors.length > 0) {
        managedExternalCount++
      }
    }

    const inDegree = acc.inEdges.length
    const outDegree = acc.outEdges.length
    const trueInDegree = fullInCount.get(id) ?? inDegree
    const trueOutDegree = fullOutCount.get(id) ?? outDegree
    const inRequests = acc.inEdges.reduce((s, e) => s + (e.requests || 0), 0)
    const outRequests = acc.outEdges.reduce((s, e) => s + (e.requests || 0), 0)
    const inFailed = acc.inEdges.reduce((s, e) => s + (e.failedRequests || 0), 0)
    const outFailed = acc.outEdges.reduce((s, e) => s + (e.failedRequests || 0), 0)
    const inRpm = acc.inEdges.reduce((s, e) => s + (e.rpm || 0), 0)
    const outRpm = acc.outEdges.reduce((s, e) => s + (e.rpm || 0), 0)

    let weightedInAvg: number | null = null
    const latSamples = acc.inEdges.filter(e => e.avgMs != null && e.requests > 0)
    if (latSamples.length) {
      const totalReq = latSamples.reduce((s, e) => s + e.requests, 0)
      if (totalReq > 0) {
        weightedInAvg = latSamples.reduce((s, e) => s + (e.avgMs || 0) * e.requests, 0) / totalReq
      }
    }
    const maxInP95 = acc.inEdges.reduce<number | null>((mx, e) => {
      const p = e.p95Ms ?? null
      return p != null && (mx == null || p > mx) ? p : mx
    }, null)

    const rpm = meta?.rpm ?? (inDegree > 0 ? inRpm : outRpm)
    const requests = meta?.requests ?? (inDegree > 0 ? inRequests : outRequests)
    const failedRequests = meta?.failedRequests ?? (inDegree > 0 ? inFailed : outFailed)
    const errorRate =
      meta?.errorRate ??
      (inRequests > 0 ? (100 * inFailed) / inRequests : outRequests > 0 ? (100 * outFailed) / outRequests : 0)
    const avgMs = meta?.avgMs ?? weightedInAvg
    const p95Ms = meta?.p95Ms ?? maxInP95
    const apdex = meta?.apdex ?? null
    const browserEntry = Boolean(meta?.browserEntry)

    const { role, roleLabel } = isExternal
      ? { role: 'external' as TopologyServiceRole, roleLabel: parsedPeer?.middlewareLabel || middlewareLabel(middlewareType) }
      : classifyServiceRole(acc.identity.name, browserEntry, trueInDegree, trueOutDegree)

    let health: TopologyHealth = 'healthy'
    if (errorRate > 0 || failedRequests > 0 || inFailed > 0 || (apdex != null && apdex < 0.75) || (linkedHost && !linkedHost.online)) {
      health = 'error'
      errorNodeCount++
      spotlightNodeIds.add(id)
    } else if ((p95Ms ?? 0) >= TOPOLOGY_SLOW_P95_MS || (avgMs ?? 0) >= TOPOLOGY_SLOW_AVG_MS || (apdex != null && apdex < 0.9)) {
      health = 'slow'
      spotlightNodeIds.add(id)
    }

    const baseDisplayName = meta?.displayName || formatTopologyServiceLabel(acc.identity, currentNamespace, meta)
    const fullDisplayName = alias ? `${alias} (${baseDisplayName})` : baseDisplayName
    let portBadge = ''
    let cardPrimaryTitle = fullDisplayName
    let subtitleAddr = ''
    if (isExternal) {
      if (peerPort > 0) portBadge = `:${peerPort}`
      else if (middlewareType === 'redis') portBadge = 'Cluster'

      if (alias) {
        cardPrimaryTitle = alias
        subtitleAddr = middleEllipsisAddress(resolvedIp || peerHost, 16)
      } else {
        const rawAddr = peerHost || endpoint || acc.identity.name
        cardPrimaryTitle = middleEllipsisAddress(rawAddr, portBadge ? 19 : 23)
        if (resolvedIp && peerHost && resolvedIp !== peerHost) {
          subtitleAddr = resolvedIp
        }
      }
    } else if (alias) {
      cardPrimaryTitle = alias
      subtitleAddr = acc.identity.name
    }

    draftNodes.push({
      id,
      name: acc.identity.name,
      displayName: fullDisplayName,
      cardPrimaryTitle,
      portBadge,
      subtitleAddr,
      alias,
      remark,
      host: peerHost,
      port: peerPort,
      hostKey,
      externalCategory,
      serviceNamespace: acc.identity.serviceNamespace,
      role,
      roleLabel,
      health,
      browserEntry,
      external: isExternal,
      middlewareType,
      endpoint,
      resolvedIp,
      kubernetesService,
      linkedHost,
      linkedDatabases,
      linkedMonitors,
      inDegree,
      outDegree,
      rpm,
      requests,
      failedRequests,
      errorRate,
      avgMs,
      p95Ms,
      apdex,
      layer: 0,
      column: 0,
      x: 0,
      y: 0,
      inSpotlight: spotlightNodeIds.has(id)
    })
  }

  const nodeMap = new Map(draftNodes.map(n => [n.id, n]))
  const swimlanes: TopologySwimlane[] = []
  const hostGroups: TopologyHostGroup[] = []
  let canvasWidth = 1180
  let canvasHeight = 580

  if (layoutMode === 'radial') {
    const centerNode =
      (focusId && nodeMap.get(focusId)) ||
      [...draftNodes].sort((a, b) => b.inDegree + b.outDegree - (a.inDegree + a.outDegree) || b.rpm - a.rpm)[0]!

    if (focusId && nodeMap.has(focusId)) {
      // Focused caller -> focal -> callee orbital layout
      const callers = new Set<string>()
      const callees = new Set<string>()
      for (const e of edges) {
        const s = topologyServiceId(e.source)
        const t = topologyServiceId(e.target)
        if (t === focusId && s !== focusId) callers.add(s)
        if (s === focusId && t !== focusId) callees.add(t)
      }
      const others = draftNodes.filter(n => n.id !== focusId && !callers.has(n.id) && !callees.has(n.id))
      const maxSide = Math.max(callers.size, callees.size, Math.ceil(others.length / 2), 3)
      canvasWidth = Math.max(1060, others.length > 0 ? 1280 : 1040)
      canvasHeight = Math.max(520, maxSide * 96 + 120)
      const cx = canvasWidth / 2
      const cy = canvasHeight / 2
      centerNode.x = cx
      centerNode.y = cy

      const placeArc = (ids: string[], side: -1 | 1, radiusX: number, radiusY: number) => {
        const list = ids.map(i => nodeMap.get(i)!).filter(Boolean)
        list.sort((a, b) => (b.health === 'error' ? 1 : 0) - (a.health === 'error' ? 1 : 0) || b.rpm - a.rpm)
        const n = list.length
        list.forEach((node, idx) => {
          const t = n === 1 ? 0 : (idx / (n - 1)) * 2 - 1 // -1 .. 1
          const angle = t * (Math.PI * 0.36)
          node.x = cx + side * radiusX * Math.cos(angle * 0.45)
          node.y = cy + radiusY * Math.sin(angle)
        })
      }

      const ry = Math.min(canvasHeight * 0.41, Math.max(150, Math.max(callers.size, callees.size) * 48))
      placeArc([...callers], -1, 330, ry)
      placeArc([...callees], 1, 330, ry)
      if (others.length) {
        const leftOthers = others.filter((_, i) => i % 2 === 0).map(n => n.id)
        const rightOthers = others.filter((_, i) => i % 2 === 1).map(n => n.id)
        placeArc(leftOthers, -1, 530, Math.min(canvasHeight * 0.43, Math.max(170, leftOthers.length * 52)))
        placeArc(rightOthers, 1, 530, Math.min(canvasHeight * 0.43, Math.max(170, rightOthers.length * 52)))
      }
    } else {
      // Concentric rings around core hub
      const sorted = [...draftNodes].sort(
        (a, b) => b.inDegree + b.outDegree - (a.inDegree + a.outDegree) || b.rpm - a.rpm
      )
      const innerCount = Math.min(6, Math.max(1, Math.ceil(sorted.length * 0.25)))
      const inner = sorted.slice(0, innerCount)
      const outer = sorted.slice(innerCount)
      const outerRadius = Math.max(220, Math.min(350, outer.length * 26))
      canvasWidth = Math.max(1020, Math.round(outerRadius * 2.4 + 260))
      canvasHeight = Math.max(540, Math.round(outerRadius * 1.72 + 170))
      const cx = canvasWidth / 2
      const cy = canvasHeight / 2

      if (inner.length === 1) {
        inner[0]!.x = cx
        inner[0]!.y = cy
      } else {
        inner.forEach((node, idx) => {
          const angle = (2 * Math.PI * idx) / inner.length - Math.PI / 2
          node.x = cx + 165 * Math.cos(angle)
          node.y = cy + 115 * Math.sin(angle)
        })
      }
      outer.forEach((node, idx) => {
        const angle = (2 * Math.PI * idx) / Math.max(1, outer.length) - Math.PI / 2
        node.x = cx + outerRadius * 1.18 * Math.cos(angle)
        node.y = cy + outerRadius * 0.8 * Math.sin(angle)
      })
    }
  } else {
    // Mode 1 (Default): Sugiyama Left-to-Right Layered Architectural Flow
    const rolePriority: Record<TopologyServiceRole, number> = {
      entry: 0,
      gateway: 1,
      service: 2,
      infra: 3,
      external: 4
    }
    // Greedy cycle-breaking topological order (within same role, callers precede pure sinks)
    const directCallPairs = new Set(
      fullEdgeList.map(e => `${topologyServiceId(e.source)}->${topologyServiceId(e.target)}`)
    )
    const ordered = [...draftNodes].sort((a, b) => {
      if (rolePriority[a.role] !== rolePriority[b.role]) return rolePriority[a.role] - rolePriority[b.role]
      const aCallsB = directCallPairs.has(`${a.id}->${b.id}`)
      const bCallsA = directCallPairs.has(`${b.id}->${a.id}`)
      if (aCallsB !== bCallsA) return aCallsB ? -1 : 1
      const aHasOut = (fullOutCount.get(a.id) ?? a.outDegree) > 0 || a.outDegree > 0
      const bHasOut = (fullOutCount.get(b.id) ?? b.outDegree) > 0 || b.outDegree > 0
      if (aHasOut !== bHasOut) return aHasOut ? -1 : 1
      const diffA = a.outDegree - a.inDegree
      const diffB = b.outDegree - b.inDegree
      if (diffA !== diffB) return diffB - diffA
      return b.rpm - a.rpm || a.name.localeCompare(b.name)
    })
    const rankIndex = new Map(ordered.map((n, idx) => [n.id, idx]))

    // Forward DAG edges
    const forwardOut = new Map<string, string[]>()
    const forwardIn = new Map<string, string[]>()
    for (const n of draftNodes) {
      forwardOut.set(n.id, [])
      forwardIn.set(n.id, [])
    }
    for (const e of edges) {
      const s = topologyServiceId(e.source)
      const t = topologyServiceId(e.target)
      if (s === t) continue
      if ((rankIndex.get(s) ?? 0) < (rankIndex.get(t) ?? 0)) {
        forwardOut.get(s)!.push(t)
        forwardIn.get(t)!.push(s)
      } else {
        forwardOut.get(t)!.push(s)
        forwardIn.get(s)!.push(t)
      }
    }

    // Dedicated architectural tier assignment:
    //   Entry (0) -> Gateway (1) -> Business Services (L1..L3) -> Auth & Foundation Support (rightmost)
    // Keeping 'service' and 'infra' in strictly disjoint swimlanes guarantees 1h and 24h stability.
    const hasEntryTier = ordered.some(x => x.role === 'entry')
    const hasGatewayTier = ordered.some(x => x.role === 'gateway')
    const hasServiceTier = ordered.some(x => x.role === 'service')
    const hasInfraTier = ordered.some(x => x.role === 'infra')
    const hasExternalTier = ordered.some(x => x.role === 'external')

    const gatewayBaseLayer = hasEntryTier ? 1 : 0
    const serviceBaseLayer = (hasEntryTier ? 1 : 0) + (hasGatewayTier ? 1 : 0)
    const maxServiceLayer = serviceBaseLayer + 2 // up to 3 business tiers (L1, L2, L3)

    const rawLayer = new Map<string, number>()
    for (const n of ordered) {
      if (n.role === 'entry') {
        rawLayer.set(n.id, 0)
        continue
      }
      if (n.role === 'gateway') {
        rawLayer.set(n.id, gatewayBaseLayer)
        continue
      }
      if (n.role === 'infra' || n.role === 'external') {
        // Assigned after all business service tiers are finalized
        continue
      }
      // role === 'service'
      const preds = (forwardIn.get(n.id) || []).filter(pid => {
        const r = nodeMap.get(pid)?.role
        return r !== 'infra' && r !== 'external'
      })
      const trueIn = fullInCount.get(n.id) ?? n.inDegree
      let l = serviceBaseLayer
      if (!hasEntryTier && !hasGatewayTier && preds.length === 0 && trueIn === 0) {
        l = 0
      } else {
        for (const p of preds) {
          l = Math.max(l, (rawLayer.get(p) ?? serviceBaseLayer) + 1)
        }
      }
      rawLayer.set(n.id, Math.min(maxServiceLayer, Math.max(hasEntryTier || hasGatewayTier ? serviceBaseLayer : 0, l)))
    }

    if (hasInfraTier) {
      const highestNonInfra = rawLayer.size > 0 ? Math.max(...rawLayer.values()) : -1
      const infraLayer = hasServiceTier || hasEntryTier || hasGatewayTier ? highestNonInfra + 1 : 0
      for (const n of ordered) {
        if (n.role === 'infra') {
          rawLayer.set(n.id, infraLayer)
        }
      }
    }

    if (hasExternalTier) {
      const highestInCluster = rawLayer.size > 0 ? Math.max(...rawLayer.values()) : -1
      const externalLayer = hasInfraTier || hasServiceTier || hasEntryTier || hasGatewayTier ? highestInCluster + 1 : 0
      for (const n of ordered) {
        if (n.role === 'external') {
          rawLayer.set(n.id, externalLayer)
        }
      }
    }

    // Compress empty layers
    const usedLayers = [...new Set(rawLayer.values())].sort((a, b) => a - b)
    const layerRemap = new Map(usedLayers.map((l, idx) => [l, idx]))
    const buckets: PositionedTopologyNode[][] = usedLayers.map(() => [])
    for (const n of ordered) {
      const mapped = layerRemap.get(rawLayer.get(n.id) ?? 0) ?? 0
      n.layer = mapped
      buckets[mapped]!.push(n)
    }

    // Barycenter crossing minimization (3 forward/backward passes)
    const neighborMap = new Map<string, Array<{ id: string; weight: number }>>()
    for (const n of draftNodes) neighborMap.set(n.id, [])
    for (const e of edges) {
      const s = topologyServiceId(e.source)
      const t = topologyServiceId(e.target)
      const w = 1 + Math.log1p(e.rpm || 1) + (e.failedRequests > 0 ? 4 : 0)
      neighborMap.get(s)?.push({ id: t, weight: w })
      neighborMap.get(t)?.push({ id: s, weight: w })
    }

    const assignTempY = () => {
      for (const col of buckets) {
        col.forEach((n, idx) => {
          n.y = idx - (col.length - 1) / 2
        })
      }
    }
    assignTempY()

    for (let pass = 0; pass < 3; pass++) {
      const indices = pass % 2 === 0
        ? buckets.map((_, i) => i)
        : buckets.map((_, i) => buckets.length - 1 - i)
      for (const li of indices) {
        const col = buckets[li]!
        if (col.length <= 1) continue
        const bary = new Map<string, number>()
        for (const n of col) {
          const peers = (neighborMap.get(n.id) || []).filter(p => (nodeMap.get(p.id)?.layer ?? li) !== li)
          if (!peers.length) {
            bary.set(n.id, n.y)
          } else {
            const totalW = peers.reduce((s, p) => s + p.weight, 0)
            const weightedY = peers.reduce((s, p) => s + (nodeMap.get(p.id)?.y ?? 0) * p.weight, 0) / totalW
            bary.set(n.id, weightedY)
          }
        }
        col.sort((a, b) => (bary.get(a.id) ?? 0) - (bary.get(b.id) ?? 0) || b.rpm - a.rpm)
        assignTempY()
      }
    }

    // Sub-column splitting:
    // - Dense tiers (> 6 services) split evenly across sub-columns;
    // - Dedicated infra tier splits intra-infra callers (e.g. ids-uac-client) to left sub-column
    //   and intra-infra callees (e.g. keycloak) to right sub-column for clean left-to-right flow;
    // - Dedicated external tier clusters middleware sharing the same hostKey (e.g. 192.168.173.198)
    //   consecutively in the same sub-column so Host Group Boxes never split across columns!
    const MAX_PER_SUBCOL = 6
    type SubCol = { layer: number; subIdx: number; subTotal: number; nodes: PositionedTopologyNode[] }
    const subCols: SubCol[] = []
    const framedHostKeys = new Set<string>()

    buckets.forEach((col, layerIdx) => {
      const isPureInfraLayer = col.length > 1 && col.every(n => n.role === 'infra')
      if (isPureInfraLayer) {
        const colIds = new Set(col.map(n => n.id))
        const intraTargets = new Set<string>()
        for (const id of colIds) {
          for (const targetId of colIds) {
            if (id !== targetId && directCallPairs.has(`${id}->${targetId}`)) {
              intraTargets.add(targetId)
            }
          }
        }
        const leftInfra = col.filter(n => !intraTargets.has(n.id))
        const rightInfra = col.filter(n => intraTargets.has(n.id))
        if (leftInfra.length > 0 && rightInfra.length > 0) {
          const appendPaged = (list: PositionedTopologyNode[], baseIdx: number, totalEst: number) => {
            const pages = Math.max(1, Math.ceil(list.length / MAX_PER_SUBCOL))
            for (let s = 0; s < pages; s++) {
              const per = Math.ceil(list.length / pages)
              const slice = list.slice(s * per, (s + 1) * per)
              if (slice.length) {
                subCols.push({ layer: layerIdx, subIdx: baseIdx + s, subTotal: totalEst, nodes: slice })
              }
            }
          }
          const leftPages = Math.max(1, Math.ceil(leftInfra.length / MAX_PER_SUBCOL))
          const rightPages = Math.max(1, Math.ceil(rightInfra.length / MAX_PER_SUBCOL))
          appendPaged(leftInfra, 0, leftPages + rightPages)
          appendPaged(rightInfra, leftPages, leftPages + rightPages)
          return
        }
      }

      const isPureExternalLayer = col.length > 0 && col.every(n => n.role === 'external')
      if (isPureExternalLayer) {
        const byHost = new Map<string, PositionedTopologyNode[]>()
        for (const n of col) {
          const key = n.hostKey || n.id
          const arr = byHost.get(key) || []
          arr.push(n)
          byHost.set(key, arr)
        }
        const chunks: PositionedTopologyNode[][] = []
        const healthWeight: Record<TopologyHealth, number> = { error: 2, slow: 1, healthy: 0 }
        for (const [key, list] of byHost.entries()) {
          list.sort((a, b) => healthWeight[b.health] - healthWeight[a.health] || b.rpm - a.rpm)
          if (list.length >= 2 || Boolean(list[0]?.linkedHost)) {
            framedHostKeys.add(key)
          }
          for (let i = 0; i < list.length; i += MAX_PER_SUBCOL) {
            chunks.push(list.slice(i, i + MAX_PER_SUBCOL))
          }
        }
        // Place multi-node / managed host clusters first, followed by single external endpoints
        chunks.sort((a, b) => {
          const aFramed = framedHostKeys.has(a[0]?.hostKey || '') ? 1 : 0
          const bFramed = framedHostKeys.has(b[0]?.hostKey || '') ? 1 : 0
          if (aFramed !== bFramed) return bFramed - aFramed
          return 0
        })
        const targetCols = Math.max(1, Math.ceil(col.length / MAX_PER_SUBCOL))
        const packed: PositionedTopologyNode[][] = Array.from({ length: targetCols }, () => [])
        for (const chunk of chunks) {
          let bestIdx = 0
          for (let i = 1; i < packed.length; i++) {
            if (packed[i]!.length < packed[bestIdx]!.length) bestIdx = i
          }
          packed[bestIdx]!.push(...chunk)
        }
        const nonEmpty = packed.filter(p => p.length > 0)
        nonEmpty.forEach((slice, sIdx) => {
          subCols.push({ layer: layerIdx, subIdx: sIdx, subTotal: nonEmpty.length, nodes: slice })
        })
        return
      }

      const subTotal = Math.max(1, Math.ceil(col.length / MAX_PER_SUBCOL))
      for (let s = 0; s < subTotal; s++) {
        const perCol = Math.ceil(col.length / subTotal)
        const slice = col.slice(s * perCol, (s + 1) * perCol)
        if (slice.length) {
          subCols.push({ layer: layerIdx, subIdx: s, subTotal, nodes: slice })
        }
      }
    })

    const ROW_GAP = 94
    const HOST_GROUP_GAP = 38
    const INTER_SUBCOL_GAP = 292
    const INTER_LAYER_GAP = 320
    const PAD_X = 156
    const PAD_Y = 98

    const colRelativeOffsets: number[][] = subCols.map(sc => {
      const offsets = [0]
      for (let rIdx = 1; rIdx < sc.nodes.length; rIdx++) {
        const prev = sc.nodes[rIdx - 1]!
        const curr = sc.nodes[rIdx]!
        const prevFramed = Boolean(prev.hostKey && framedHostKeys.has(prev.hostKey))
        const currFramed = Boolean(curr.hostKey && framedHostKeys.has(curr.hostKey))
        const sameFrame = prevFramed && currFramed && prev.hostKey === curr.hostKey
        const extraGap = !sameFrame && (prevFramed || currFramed) ? HOST_GROUP_GAP : 0
        offsets.push(offsets[rIdx - 1]! + ROW_GAP + extraGap)
      }
      return offsets
    })

    const maxColSpan = Math.max(ROW_GAP * 2, ...colRelativeOffsets.map(o => o[o.length - 1] || 0))
    canvasHeight = Math.max(480, maxColSpan + NODE_CARD_HEIGHT + PAD_Y * 2 + 36)
    const centerY = canvasHeight / 2 + 14

    let cursorX = PAD_X
    const layerXBounds = new Map<number, { minX: number; maxX: number }>()

    subCols.forEach((sc, idx) => {
      if (idx > 0) {
        const prev = subCols[idx - 1]!
        cursorX += prev.layer === sc.layer ? INTER_SUBCOL_GAP : INTER_LAYER_GAP
      }
      const bounds = layerXBounds.get(sc.layer) || { minX: cursorX, maxX: cursorX }
      bounds.minX = Math.min(bounds.minX, cursorX)
      bounds.maxX = Math.max(bounds.maxX, cursorX)
      layerXBounds.set(sc.layer, bounds)

      const offsets = colRelativeOffsets[idx]!
      const totalH = offsets[offsets.length - 1] || 0
      const hasFramed = sc.nodes.some(n => n.hostKey && framedHostKeys.has(n.hostKey))
      // Stagger sub-column B by half a row on unframed layers so pass-through edges glide cleanly
      const staggerY = !hasFramed && sc.subTotal > 1 && sc.subIdx % 2 === 1 ? 36 : 0
      const startY = centerY - totalH / 2 + staggerY

      sc.nodes.forEach((node, rIdx) => {
        node.column = idx
        node.x = cursorX
        node.y = startY + (offsets[rIdx] || 0)
      })

      // Build contiguous Host Group Boxes inside this sub-column
      let runStart = 0
      while (runStart < sc.nodes.length) {
        const first = sc.nodes[runStart]!
        if (!first.hostKey || !framedHostKeys.has(first.hostKey)) {
          runStart++
          continue
        }
        let runEnd = runStart
        while (runEnd + 1 < sc.nodes.length && sc.nodes[runEnd + 1]!.hostKey === first.hostKey) {
          runEnd++
        }
        const groupSlice = sc.nodes.slice(runStart, runEnd + 1)
        const lh = groupSlice.find(n => n.linkedHost)?.linkedHost || null
        const last = groupSlice[groupSlice.length - 1]!
        const boxTop = first.y - NODE_CARD_HEIGHT / 2 - 26
        const boxBottom = last.y + NODE_CARD_HEIGHT / 2 + 10
        hostGroups.push({
          hostKey: first.hostKey,
          hostIp: lh?.ip || first.resolvedIp || first.host || first.hostKey,
          hostName: lh?.name || first.resolvedIp || first.host || first.hostKey,
          managed: Boolean(lh),
          online: lh ? lh.online : true,
          cpuUsage: lh ? lh.cpuUsage : null,
          memoryUsage: lh ? lh.memoryUsage : null,
          nodeIds: groupSlice.map(n => n.id),
          x: cursorX - NODE_CARD_WIDTH / 2 - 10,
          y: boxTop,
          width: NODE_CARD_WIDTH + 20,
          height: boxBottom - boxTop
        })
        runStart = runEnd + 1
      }
    })

    canvasWidth = Math.max(1020, cursorX + PAD_X)

    // Generate unique, non-misleading swimlane headers
    const totalLayers = buckets.length
    let gatewayLaneAssigned = false
    const provisionalKinds = buckets.map((nodesInLayer, layerIdx) => {
      const counts: Record<TopologyServiceRole, number> = { entry: 0, gateway: 0, service: 0, infra: 0, external: 0 }
      for (const n of nodesInLayer) counts[n.role]++
      if (counts.external === nodesInLayer.length && nodesInLayer.length > 0) return 'pure-external'
      if (totalLayers === 1) return 'single'
      if (counts.infra === nodesInLayer.length && nodesInLayer.length > 0) return 'pure-infra'
      if (layerIdx === 0) return counts.entry > 0 ? 'entry' : 'upstream'
      if (!gatewayLaneAssigned && layerIdx <= 1 && counts.gateway > 0) {
        gatewayLaneAssigned = true
        return 'gateway'
      }
      if (layerIdx === totalLayers - 1) {
        if (counts.infra > 0) return 'mixed-downstream'
        return 'downstream'
      }
      return 'business'
    })
    const businessLaneTotal = provisionalKinds.filter(k => k === 'business').length
    let businessLaneSeq = 0

    buckets.forEach((col, layerIdx) => {
      const b = layerXBounds.get(layerIdx)
      if (!b) return
      const kind = provisionalKinds[layerIdx]!
      let title = '核心业务服务层'
      if (kind === 'pure-external') title = '外部中间件与存储层'
      else if (kind === 'single') title = '服务节点'
      else if (kind === 'entry') title = '入口与调度层'
      else if (kind === 'upstream') title = '上游调用层'
      else if (kind === 'gateway') title = '网关与 BFF 聚合层'
      else if (kind === 'pure-infra') title = '认证与基础支撑层'
      else if (kind === 'mixed-downstream') title = '下游服务与基础支撑层'
      else if (kind === 'downstream') title = '下游依赖服务层'
      else if (kind === 'business') {
        businessLaneSeq++
        title = businessLaneTotal > 1 ? `核心业务层 L${businessLaneSeq}` : '核心业务服务层'
      }
      const left = b.minX - NODE_CARD_WIDTH / 2 - 22
      const right = b.maxX + NODE_CARD_WIDTH / 2 + 22
      swimlanes.push({
        index: layerIdx,
        title,
        external: kind === 'pure-external',
        x: left,
        width: right - left
      })
    })
  }

  // Apply interactive user drag overrides
  for (const n of draftNodes) {
    const ov = nodeOverrides[n.id]
    if (ov) {
      n.x = ov.x
      n.y = ov.y
    }
  }

  // Build positioned Bezier edges with bidirectional arc separation & dynamic flow particles
  const pairSet = new Set(edges.map(e => `${topologyServiceId(e.source)}->${topologyServiceId(e.target)}`))
  const maxRpm = Math.max(1, ...edges.map(e => e.rpm || 0))

  const positionedEdges: PositionedTopologyEdge[] = []
  for (const edge of edges) {
    const sId = topologyServiceId(edge.source)
    const tId = topologyServiceId(edge.target)
    const sNode = nodeMap.get(sId)
    const tNode = nodeMap.get(tId)
    if (!sNode || !tNode) continue

    const hasReverse = pairSet.has(`${tId}->${sId}`)
    const biOffset = hasReverse ? (sId < tId ? -14 : 14) : 0
    const { path, labelX, labelY } = buildCubicEdgePath(sNode.x, sNode.y, tNode.x, tNode.y, biOffset)

    const health = evaluateEdgeHealth(edge)
    const ratio = Math.sqrt(Math.max(0, edge.rpm || 0) / maxRpm)
    const strokeWidth = Number((1.5 + 2.8 * ratio).toFixed(2))
    const particleCount = health === 'error' ? 3 : ratio > 0.55 ? 3 : ratio > 0.18 ? 2 : 1
    const particleDurationSec = health === 'error'
      ? Number((1.8 - 0.5 * ratio).toFixed(2))
      : Number((3.6 - 1.7 * ratio).toFixed(2))

    let badgeText = ''
    if (health === 'error') {
      const rate = edge.errorRate >= 10 ? edge.errorRate.toFixed(0) : edge.errorRate.toFixed(1)
      badgeText = `${rate}% 失败`
    } else if (health === 'slow') {
      const ms = Math.round(edge.p95Ms ?? edge.avgMs ?? 0)
      badgeText = edge.p95Ms != null ? `P95 ${ms}ms` : `${ms}ms`
    }

    const eid = `${sId}->${tId}`
    const isMq =
      edge.connectionType === 'messaging_system' ||
      ['rabbitmq', 'kafka', 'rocketmq', 'activemq'].includes(tNode.middlewareType)
    positionedEdges.push({
      id: eid,
      raw: edge,
      sourceId: sId,
      targetId: tId,
      sourceName: sNode.displayName,
      targetName: tNode.displayName,
      externalTarget: tNode.external,
      asyncMessaging: isMq,
      health,
      rpm: edge.rpm || 0,
      requests: edge.requests || 0,
      failedRequests: edge.failedRequests || 0,
      errorRate: edge.errorRate || 0,
      avgMs: edge.avgMs,
      p95Ms: edge.p95Ms ?? null,
      strokeWidth,
      particleCount,
      particleDurationSec,
      bidirectionalOffset: biOffset,
      path,
      labelX,
      labelY,
      badgeText,
      inSpotlight: spotlightEdgeIds.has(eid)
    })
  }

  // Render healthy edges first, slow edges second, error edges on top so red fault lines are never buried!
  const healthOrder: Record<TopologyHealth, number> = { healthy: 0, slow: 1, error: 2 }
  positionedEdges.sort((a, b) => healthOrder[a.health] - healthOrder[b.health] || a.rpm - b.rpm)

  return {
    width: canvasWidth,
    height: canvasHeight,
    nodes: draftNodes,
    edges: positionedEdges,
    swimlanes,
    hostGroups,
    stats: {
      serviceCount: draftNodes.filter(n => !n.external).length || draftNodes.length,
      externalCount,
      managedExternalCount,
      edgeCount: positionedEdges.length,
      errorEdgeCount,
      slowEdgeCount,
      errorNodeCount,
      maxLatencyMs,
      totalRpm
    }
  }
}

export function computeHostBlastRadius(graph: TopologyGraphModel, rawHostKey: string): HostBlastRadius | null {
  const targetKey = rawHostKey.trim().toLowerCase()
  if (!targetKey) return null
  const middlewareNodes = graph.nodes.filter(n => n.external && n.hostKey === targetKey)
  if (!middlewareNodes.length) return null

  const middlewareNodeIds = new Set(middlewareNodes.map(n => n.id))
  const directCallerIds = new Set<string>()
  const upstreamCallerIds = new Set<string>()
  const impactedEdgeIds = new Set<string>()
  let totalRpmAtRisk = 0

  for (const edge of graph.edges) {
    if (middlewareNodeIds.has(edge.targetId) && !middlewareNodeIds.has(edge.sourceId)) {
      directCallerIds.add(edge.sourceId)
      impactedEdgeIds.add(edge.id)
      totalRpmAtRisk += edge.rpm || 0
    }
  }

  let frontier = new Set(directCallerIds)
  for (let hop = 0; hop < 4 && frontier.size > 0; hop++) {
    const nextFrontier = new Set<string>()
    for (const edge of graph.edges) {
      if (frontier.has(edge.targetId)) {
        impactedEdgeIds.add(edge.id)
        if (
          !middlewareNodeIds.has(edge.sourceId) &&
          !directCallerIds.has(edge.sourceId) &&
          !upstreamCallerIds.has(edge.sourceId)
        ) {
          upstreamCallerIds.add(edge.sourceId)
          nextFrontier.add(edge.sourceId)
        }
      }
    }
    frontier = nextFrontier
  }

  const allNodeIds = new Set<string>([
    ...middlewareNodeIds,
    ...directCallerIds,
    ...upstreamCallerIds
  ])
  const lh = middlewareNodes.find(n => n.linkedHost)?.linkedHost
  const hostLabel = lh
    ? lh.name && lh.name !== lh.ip
      ? `${lh.name} (${lh.ip})`
      : lh.ip
    : middlewareNodes[0]?.resolvedIp || middlewareNodes[0]?.host || targetKey

  return {
    hostKey: targetKey,
    hostLabel,
    middlewareNodeIds,
    directCallerIds,
    upstreamCallerIds,
    allNodeIds,
    impactedEdgeIds,
    totalRpmAtRisk
  }
}
