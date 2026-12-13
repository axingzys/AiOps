import type {
  TrafficGatewayAPIResource,
  TrafficGatewayController,
  TrafficGatewayDiagnostic,
  TrafficGatewayIngress,
  TrafficGatewayOverview,
  TrafficGatewayTopologyResponse
} from '@/api/kubernetes'
import type { LocationQueryRaw } from 'vue-router'

export const TRAFFIC_GOVERNANCE_SECTIONS = [
  'overview', 'controllers', 'ingresses', 'gateway-api', 'diagnostics', 'topology'
] as const
export type TrafficGovernanceSection = typeof TRAFFIC_GOVERNANCE_SECTIONS[number]

const SECTION_SET = new Set<string>(TRAFFIC_GOVERNANCE_SECTIONS)
const LEGACY_SECTION_ALIASES: Record<string, TrafficGovernanceSection> = {
  scan: 'overview',
  status: 'overview',
  tls: 'diagnostics',
  risks: 'diagnostics',
  report: 'diagnostics',
  gateways: 'gateway-api'
}
const SAFE_TRAFFIC_QUERY_KEYS = [
  'clusterId', 'section', 'namespace', 'keyword', 'health', 'riskLevel', 'controllerType',
  'exposure', 'compatibility', 'severity', 'category', 'ruleId', 'host', 'kind', 'name',
  'scanId', 'migratedFrom'
] as const

function firstString(value: unknown): string | undefined {
  const candidate = Array.isArray(value) ? value[0] : value
  return typeof candidate === 'string' && candidate.trim() ? candidate.trim() : undefined
}

export function parseTrafficGovernanceSection(value: unknown): TrafficGovernanceSection {
  const candidate = firstString(value)
  if (!candidate) return 'overview'
  if (SECTION_SET.has(candidate)) return candidate as TrafficGovernanceSection
  return LEGACY_SECTION_ALIASES[candidate] || 'overview'
}

export function isCanonicalTrafficSection(value: unknown, section: TrafficGovernanceSection): boolean {
  return typeof value === 'string' && value === section
}

export function sanitizeTrafficGovernanceQuery(
  current: Record<string, unknown>,
  section?: TrafficGovernanceSection
): LocationQueryRaw {
  const query: LocationQueryRaw = {}
  for (const key of SAFE_TRAFFIC_QUERY_KEYS) {
    const value = current[key]
    if (typeof value === 'string') query[key] = value
    else if (value === null) query[key] = null
    else if (Array.isArray(value)) {
      query[key] = value.filter((entry): entry is string | null => typeof entry === 'string' || entry === null)
    }
  }
  if (section) query.section = section
  return query
}

export interface TrafficSummaryItem {
  key: string
  label: string
  value: number
}

export function trafficSummary(overview: TrafficGatewayOverview): TrafficSummaryItem[] {
  const metrics = overview.metrics || {} as TrafficGatewayOverview['metrics']
  return [
    { key: 'controllers', label: '控制器', value: metrics.controllerCount || 0 },
    { key: 'ingresses', label: 'Ingress', value: metrics.ingressCount || 0 },
    { key: 'gateways', label: 'Gateway', value: metrics.gatewayCount || 0 },
    { key: 'routes', label: 'HTTPRoute', value: metrics.httpRouteCount || 0 },
    { key: 'public', label: '公网入口', value: metrics.publicEntryCount || 0 },
    { key: 'risks', label: '待处理风险', value: metrics.diagnosticCount || 0 }
  ]
}

export function trafficRiskTone(value?: string): 'success' | 'warning' | 'danger' | 'neutral' {
  const normalized = String(value || '').trim().toLowerCase()
  if (['critical', 'high', 'error', 'unhealthy'].includes(normalized)) return 'danger'
  if (['medium', 'warning', 'warn', 'degraded', 'partial'].includes(normalized)) return 'warning'
  if (['low', 'healthy', 'ready', 'ok', 'none'].includes(normalized)) return 'success'
  return 'neutral'
}

export function trafficRiskLabel(value?: string): string {
  const normalized = String(value || '').trim().toLowerCase()
  return ({
    critical: '严重', high: '高风险', medium: '中风险', low: '低风险',
    warning: '需要关注', degraded: '需要关注', healthy: '正常', ready: '正常',
    ok: '正常', none: '无风险', unknown: '待确认'
  } as Record<string, string>)[normalized] || (value?.trim() || '待确认')
}

export function visibleTrafficDiagnostics(
  diagnostics: TrafficGatewayDiagnostic[],
  limit = 50
): TrafficGatewayDiagnostic[] {
  return [...diagnostics]
    .sort((left, right) => {
      const weight = (severity?: string) => ({ critical: 4, high: 3, medium: 2, warning: 2, low: 1 }[
        String(severity || '').toLowerCase()
      ] || 0)
      return weight(right.severity) - weight(left.severity)
        || left.title.localeCompare(right.title, 'zh-CN')
    })
    .slice(0, Math.max(0, Math.trunc(limit)))
}

type TrafficRouteQuery = Record<string, unknown>

function queryValue(query: TrafficRouteQuery, key: string): string {
  return (firstString(query[key]) || '').toLocaleLowerCase('en-US')
}

function equalsFilter(actual: unknown, expected: string): boolean {
  return !expected || String(actual || '').toLocaleLowerCase('en-US') === expected
}

function includesKeyword(keyword: string, ...values: unknown[]): boolean {
  return !keyword || values.some(value => String(value || '').toLocaleLowerCase('en-US').includes(keyword))
}

export function filterTrafficControllersForRoute(
  items: TrafficGatewayController[], query: TrafficRouteQuery
): TrafficGatewayController[] {
  const keyword = queryValue(query, 'keyword')
  const controllerType = queryValue(query, 'controllerType')
  const health = queryValue(query, 'health')
  const risk = queryValue(query, 'riskLevel')
  const exposure = queryValue(query, 'exposure')
  return items.filter(item => (
    equalsFilter(item.controllerType || item.type, controllerType)
    && equalsFilter(item.health, health)
    && equalsFilter(item.riskLevel, risk)
    && equalsFilter(item.exposure?.level, exposure)
    && includesKeyword(keyword, item.name, item.controllerName, item.type, item.namespace)
  ))
}

export function filterTrafficIngressesForRoute(
  items: TrafficGatewayIngress[], query: TrafficRouteQuery
): TrafficGatewayIngress[] {
  const keyword = queryValue(query, 'keyword')
  const namespace = queryValue(query, 'namespace')
  const health = queryValue(query, 'health')
  const risk = queryValue(query, 'riskLevel')
  const exposure = queryValue(query, 'exposure')
  const compatibility = queryValue(query, 'compatibility')
  const name = queryValue(query, 'name')
  return items.filter(item => (
    equalsFilter(item.namespace, namespace)
    && equalsFilter(item.health, health)
    && equalsFilter(item.riskLevel, risk)
    && equalsFilter(item.exposure?.level, exposure)
    && equalsFilter(item.compatibility?.level, compatibility)
    && (!name || item.name.toLocaleLowerCase('en-US') === name)
    && includesKeyword(keyword, item.name, item.namespace, item.ingressClass, ...(item.hosts || []))
  ))
}

export function filterTrafficGatewayResourcesForRoute(
  items: TrafficGatewayAPIResource[], query: TrafficRouteQuery
): TrafficGatewayAPIResource[] {
  const keyword = queryValue(query, 'keyword')
  const namespace = queryValue(query, 'namespace')
  const health = queryValue(query, 'health')
  const risk = queryValue(query, 'riskLevel')
  const exposure = queryValue(query, 'exposure')
  const kind = queryValue(query, 'kind')
  const name = queryValue(query, 'name')
  return items.filter(item => (
    equalsFilter(item.namespace, namespace)
    && equalsFilter(item.health, health)
    && equalsFilter(item.riskLevel, risk)
    && equalsFilter(item.exposure?.level, exposure)
    && equalsFilter(item.kind, kind)
    && (!name || item.name.toLocaleLowerCase('en-US') === name)
    && includesKeyword(keyword, item.name, item.namespace, item.kind, ...(item.hosts || []))
  ))
}

export function filterTrafficDiagnosticsForRoute(
  items: TrafficGatewayDiagnostic[], query: TrafficRouteQuery
): TrafficGatewayDiagnostic[] {
  const keyword = queryValue(query, 'keyword')
  const namespace = queryValue(query, 'namespace')
  const severity = queryValue(query, 'severity')
  const category = queryValue(query, 'category')
  const ruleId = queryValue(query, 'ruleId')
  const health = queryValue(query, 'health')
  return visibleTrafficDiagnostics(items).filter(item => (
    equalsFilter(item.namespace, namespace)
    && equalsFilter(item.severity, severity)
    && equalsFilter(item.category, category)
    && equalsFilter(item.ruleId, ruleId)
    && equalsFilter(item.health, health)
    && includesKeyword(keyword, item.title, item.message, item.recommendation, item.ruleId)
  ))
}

export interface TrafficTopologyFocus {
  kind?: string
  namespace?: string
  name?: string
  host?: string
}

export function trafficTopologyFocus(query: TrafficRouteQuery): TrafficTopologyFocus {
  const host = firstString(query.host)
  if (host) return { host }
  const rawKind = firstString(query.kind)
  const name = firstString(query.name)
  if (!rawKind || !name) return {}
  const canonicalKind = ({
    ingress: 'Ingress', gateway: 'Gateway', httproute: 'HTTPRoute', cluster: 'Cluster'
  } as Record<string, string>)[rawKind.toLocaleLowerCase('en-US')]
  if (!canonicalKind) return {}
  return { kind: canonicalKind, namespace: firstString(query.namespace), name }
}

export function topologySummary(topology?: TrafficGatewayTopologyResponse | null) {
  return {
    nodes: topology?.nodes?.length || 0,
    edges: topology?.edges?.length || 0,
    diagnostics: topology?.diagnostics?.length || 0,
    degradedPermissions: topology?.degradedPermissions?.length || 0
  }
}
