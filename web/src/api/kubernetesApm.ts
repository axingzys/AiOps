import request from '@/utils/request'

export type ApmListSort = 'rpm' | 'errorRate' | 'avgMs' | 'p95Ms' | 'apdex'
export type ApmRankSort = 'rpm' | 'avgMs' | 'successRate' | 'failedRequests'
export type ApmRankKind = 'endpoints' | 'instances'

export interface ApmScope {
  namespace: string
  start: string
  end: string
}
export interface ApmServiceQuery extends ApmScope {
  serviceName: string
  serviceNamespace: string
}
export interface ApmMetrics {
  requests: number | null
  failedRequests: number | null
  rpm: number | null
  errorRate: number | null
  successRate: number | null
  avgMs: number | null
  p95Ms: number | null
  apdex: number | null
}
export interface ApmRow extends ApmMetrics {
  name: string
  serviceNamespace: string
}
export interface ApmPoint extends Omit<ApmMetrics, 'requests'> {
  time: string
  p50Ms: number | null
  p75Ms: number | null
  p90Ms: number | null
  p99Ms: number | null
}
export interface ApmResponse {
  items: ApmRow[]
  total: number
  coverage: 'observed' | 'empty' | 'stale'
  lastObservedAt?: string
  warnings: string[]
  window: { start: string; end: string; stepSeconds: number; rollingSeconds?: number }
  apdexThresholdMs?: number
  scope: { clusterId: number; namespace: string }
}
export interface ApmDetail extends ApmResponse {
  summary?: ApmRow | null
  trends: ApmPoint[]
  lastMinute?: ApmRow
}
export interface ApmInstanceRankings extends ApmResponse {
  rankings: Record<'rpm' | 'avgMs' | 'successRate', ApmRow[]>
}
export interface ApmServiceIdentity {
  name: string
  serviceNamespace: string
}
export interface ApmLinkedHost {
  id: number
  name: string
  ip: string
  online: boolean
  osType?: string
  managementMode?: string
  cpuUsage: number
  memoryUsage: number
  diskUsage: number
  canView: boolean
  canTerminal: boolean
}
export interface ApmLinkedDatabase {
  id: number
  name: string
  dbType: string
  host: string
  port: number
  defaultDatabase?: string
  version?: string
  status: string
  environment?: string
  canView: boolean
}
export interface ApmLinkedMonitor {
  id: number
  name: string
  type: string
  status: string
  responseTime?: number
}
export interface ApmTopologyNode extends ApmServiceIdentity {
  displayName?: string
  alias?: string
  remark?: string
  browserEntry?: boolean
  external?: boolean
  middlewareType?: string
  category?: string
  host?: string
  port?: number
  endpoint?: string
  resolvedIp?: string
  kubernetesService?: string
  linkedHost?: ApmLinkedHost
  linkedDatabases?: ApmLinkedDatabase[]
  linkedMonitors?: ApmLinkedMonitor[]
  requests?: number | null
  rpm?: number | null
  failedRequests?: number | null
  errorRate?: number | null
  successRate?: number | null
  avgMs?: number | null
  p95Ms?: number | null
  apdex?: number | null
}
export interface ApmExternalAliasPayload {
  namespace: string
  canonical: string
  alias: string
  remark: string
}
export interface ApmExternalAliasResult {
  canonical: string
  alias: string
  remark: string
}
export interface ApmExternalObservedTarget {
  name: string
  kind: string
  callCount: number
  errorCount: number
  maxMs: number
  services: string[]
}
export interface ApmExternalObservedOperation {
  serviceName: string
  operation: string
  targetName?: string
  sampleCount: number
  errorCount: number
  avgMs: number
  maxMs: number
  sampleTraceId: string
  sampleSpanId: string
}
export interface ApmExternalInsights {
  canonical: string
  sampledTraces: number
  matchedSpans: number
  targets: ApmExternalObservedTarget[]
  operations: ApmExternalObservedOperation[]
}
export interface ApmTopologyEdge {
  source: ApmServiceIdentity
  target: ApmServiceIdentity
  connectionType?: string
  requests: number
  failedRequests: number
  rpm: number
  errorRate: number
  avgMs: number | null
  p95Ms?: number | null
}
export interface ApmTopology extends Pick<ApmResponse, 'coverage' | 'lastObservedAt' | 'warnings' | 'total'> {
  services: ApmServiceIdentity[]
  nodes?: ApmTopologyNode[]
  edges: ApmTopologyEdge[]
}
const base = (id: number) => `/api/v1/plugins/kubernetes/clusters/${id}/tracing-workbench/apm`
export function getApmServices(id: number, params: ApmScope & { search: string; sort: ApmListSort; order: 'asc' | 'desc'; page: number; pageSize: number }, signal: AbortSignal, browser = false) {
  return request<ApmResponse>({ url: `${base(id)}/${browser ? 'browser-services' : 'services'}`, params, signal, skipErrorMessage: true })
}
export function getApmService(id: number, params: ApmServiceQuery, signal: AbortSignal) {
  return request<ApmDetail>({ url: `${base(id)}/service`, params, signal, skipErrorMessage: true })
}
export function getApmRanking(id: number, kind: ApmRankKind, params: ApmServiceQuery & { sort: ApmRankSort; search: string; page: number }, signal: AbortSignal) {
  return request<ApmResponse>({ url: `${base(id)}/${kind}`, params, signal, skipErrorMessage: true })
}
export function getApmInstanceRankings(id: number, params: ApmServiceQuery, signal: AbortSignal) {
  return request<ApmInstanceRankings>({ url: `${base(id)}/instance-rankings`, params, signal, skipErrorMessage: true })
}
export function getApmEntity(id: number, kind: ApmRankKind, params: ApmServiceQuery & { entity: string }, signal: AbortSignal) {
  return request<ApmDetail>({ url: `${base(id)}/${kind}`, params, signal, skipErrorMessage: true })
}
export function getApmBrowser(id: number, params: ApmServiceQuery, signal: AbortSignal) {
  return request<ApmDetail>({ url: `${base(id)}/browser`, params, signal, skipErrorMessage: true })
}
export function getApmTopology(id: number, params: ApmServiceQuery & { depth: 1 | 2 }, signal: AbortSignal) {
  return request<ApmTopology>({ url: `${base(id)}/topology`, params, signal, skipErrorMessage: true })
}
export function saveApmExternalAlias(id: number, data: ApmExternalAliasPayload) {
  return request<ApmExternalAliasResult>({ url: `${base(id)}/external-alias`, method: 'put', data, skipErrorMessage: true })
}
export function getApmExternalInsights(
  id: number,
  params: ApmScope & { target: string; callers: string },
  signal: AbortSignal
) {
  return request<ApmExternalInsights>({ url: `${base(id)}/external-insights`, params, signal, skipErrorMessage: true })
}
