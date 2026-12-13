import request from '@/utils/request'

const base = '/api/v1/plugins/kubernetes'

export type ResourceHealth = 'healthy' | 'warning' | 'abnormal' | 'neutral'

export interface ResourceRef {
  clusterId: number
  apiGroup: string
  version: string
  resource: string
  kind: string
  namespace: string
  name: string
  uid: string
  resourceVersion: string
}

export interface ResourceSearchItem {
  ref: ResourceRef
  status: string
  health?: ResourceHealth
  summary?: string
  createdAt?: string
  observedAt: string
}

export interface ResourceSearchCounts {
  healthy: number
  warning: number
  abnormal: number
}

export interface ResourceSearchStatus {
  clusterId: number
  status: 'ready' | 'forbidden' | 'unreachable' | 'truncated' | string
  message?: string
  observedAt: string
}

export interface ResourceSearchResult {
  items: ResourceSearchItem[]
  nextCursor?: string
  total: number
  counts?: ResourceSearchCounts
  partial: boolean
  statuses: ResourceSearchStatus[]
  snapshotAt: string
  expiresAt?: string
}

export interface ResourceGraphNode {
  id: string
  ref: ResourceRef
  status?: string
}

export interface ResourceGraphEdge {
  source: string
  target: string
  relation: string
}

export interface ResourceGraph {
  nodes: ResourceGraphNode[]
  edges: ResourceGraphEdge[]
  warnings: string[]
  observedAt: string
  partial: boolean
  truncated: boolean
}

export interface ResourceInspectField {
  label: string
  value: string
}

export interface ResourceInspectContainer {
  name: string
  role: string
  image: string
  ready: boolean
  restartCount: number
  state: string
  reason?: string
  message?: string
}

export interface ResourceInspectCondition {
  type: string
  status: string
  reason?: string
  message?: string
  lastTransitionTime?: string
}

export interface ResourceInspectOwner {
  kind: string
  name: string
  uid: string
}

export interface ResourceInspectEvent {
  type: string
  reason: string
  message: string
  count: number
  lastSeen?: string
}

export interface ResourceInspectDetail {
  ref: ResourceRef
  status: string
  health: ResourceHealth
  summary?: string
  createdAt?: string
  observedAt: string
  uidMismatch: boolean
  labels?: Record<string, string>
  highlights?: ResourceInspectField[]
  containers?: ResourceInspectContainer[]
  conditions?: ResourceInspectCondition[]
  owners?: ResourceInspectOwner[]
  events: ResourceInspectEvent[]
  eventsWarning?: string
  yaml?: string
  yamlRedacted?: boolean
}

export type HelmStorage = 'secrets' | 'configmaps'
export interface HelmChartSummary { name: string; version: string; appVersion?: string; description?: string }
export interface HelmReleaseSummary {
  name: string
  namespace: string
  revision: number
  status: string
  storage: HelmStorage
  chart: HelmChartSummary
  firstDeployed?: string
  lastDeployed?: string
  description?: string
}

export interface HelmReleaseList { items: HelmReleaseSummary[]; total: number; storage: HelmStorage; warnings: string[] }
export interface HelmReleaseDetail {
  release: HelmReleaseSummary
  values: { redacted: boolean; present: boolean; keyCount: number }
  notes: { redacted: boolean; present: boolean; byteLength: number }
  manifest: { resourceCount: number; resources: Array<{ apiVersion: string; kind: string; count: number }> }
  hooks: Array<{ name: string; kind: string; events: string[]; lastRunStatus?: string }>
  warnings: string[]
}

export interface ResourceSearchQuery {
  clusterIds: number[]
  namespace?: string
  kinds: string[]
  q?: string
  labelSelector?: string
  health?: '' | 'abnormal' | 'healthy'
  limit?: number
  cursor?: string
}

export function searchResources(query: ResourceSearchQuery) {
  const params: Record<string, string | number> = { limit: query.limit || 50 }
  if (query.clusterIds.length) params.clusterIds = query.clusterIds.join(',')
  if (query.namespace) params.namespace = query.namespace
  if (query.kinds.length) params.kinds = query.kinds.join(',')
  if (query.q) params.q = query.q
  if (query.labelSelector) params.labelSelector = query.labelSelector
  if (query.health) params.health = query.health
  if (query.cursor) params.cursor = query.cursor
  return request<ResourceSearchResult>({ url: `${base}/resources/search`, method: 'get', params, skipErrorMessage: true })
}

export function inspectResourceDetail(ref: ResourceRef, includeYaml = false) {
  const params: Record<string, string> = {
    kind: ref.kind,
    name: ref.name,
  }
  if (ref.namespace) params.namespace = ref.namespace
  if (ref.uid) params.uid = ref.uid
  if (includeYaml) params.includeYaml = '1'
  return request<ResourceInspectDetail>({
    url: `${base}/clusters/${ref.clusterId}/resources/inspect`,
    method: 'get',
    params,
    skipErrorMessage: true,
  })
}

export function getResourceGraph(ref: ResourceRef) {
  return request<ResourceGraph>({
    url: `${base}/clusters/${ref.clusterId}/resource-graph`,
    method: 'get',
    params: { namespace: ref.namespace, kind: ref.kind, name: ref.name, uid: ref.uid },
    skipErrorMessage: true
  })
}

export function listHelmReleases(clusterId: number, namespace: string, storage: HelmStorage) {
  const params: Record<string, string> = { storage }
  if (namespace) params.namespace = namespace
  return request<HelmReleaseList>({ url: `${base}/clusters/${clusterId}/helm/releases`, method: 'get', params, skipErrorMessage: true })
}

export function getHelmRelease(clusterId: number, namespace: string, name: string, storage: HelmStorage, revision?: number) {
  const params: Record<string, string | number> = { storage }
  if (revision) params.revision = revision
  return request<HelmReleaseDetail>({
    url: `${base}/clusters/${clusterId}/helm/releases/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}`,
    method: 'get', params, skipErrorMessage: true
  })
}

export function getHelmReleaseHistory(clusterId: number, namespace: string, name: string, storage: HelmStorage) {
  return request<HelmReleaseList>({
    url: `${base}/clusters/${clusterId}/helm/releases/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}/history`,
    method: 'get', params: { storage }, skipErrorMessage: true
  })
}
