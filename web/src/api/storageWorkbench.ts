import request from '@/utils/request'
import type { ResourceRef } from './resourceExplorer'

export type StorageWorkbenchFindingSeverity = 'error' | 'warning' | 'info' | string
export type StorageWorkbenchVolumeKind = 'claim' | 'orphan_pv' | 'pv'
export type StorageWorkbenchConsumerStatus = 'collected' | 'denied' | 'not_applicable' | 'unknown' | string
export type StorageWorkbenchRelatedVolumesStatus = 'complete' | 'partial' | 'denied' | 'unknown' | string

export interface StorageWorkbenchFinding {
  code?: string
  severity?: StorageWorkbenchFindingSeverity
  message: string
  suggestion?: string
}

export interface StorageWorkbenchDataGap {
  code: string
  message: string
  suggestion: string
  count?: number
}

export interface StorageWorkbenchUsage {
  measurement?: 'directory_allocated_bytes' | string
  capacityBasis?: 'request' | 'filesystem' | 'quota' | string
  backend?: StorageWorkbenchUsage
  status?: 'collected' | 'partial' | 'not_collected' | 'not_supported' | 'error' | string
  usedBytes?: number | string
  capacityBytes?: number | string
  availableBytes?: number | string
  usagePercent?: number
  reason?: string
  source?: string
  scope?: 'pvc' | 'mount' | 'backend' | 'unknown' | string
  sharedBackend?: boolean
  collectedAt?: string
}

export interface StorageWorkbenchVolume {
  ref?: ResourceRef
  id: string
  kind: StorageWorkbenchVolumeKind
  name: string
  namespace?: string
  pvcName?: string
  pvName?: string
  phase: string
  relationStatus?: string
  storageClass?: string
  requestedBytes?: number | string
  capacityBytes?: number | string
  usage?: StorageWorkbenchUsage
  consumerStatus: StorageWorkbenchConsumerStatus
  consumerCount: number
  consumerNames?: string[]
  findings: StorageWorkbenchFinding[]
  dataGaps?: StorageWorkbenchDataGap[]
  createdAt?: string
}

export interface StorageWorkbenchSummary {
  usageBackendOnly?: number
  usageUnavailable?: number
  usageStale?: number
  total: number
  attention: number
  pending: number
  lost: number
  released: number
  failed: number
  usageCollected: number
  usageTotal: number
}

export interface StorageWorkbenchDataStatus {
  kubernetesApi: 'ok' | 'partial' | 'error' | 'denied' | string
  prometheus?: 'ok' | 'not_configured' | 'error' | 'unknown' | string
  metrics: 'not_configured' | 'not_collected' | 'partial' | 'collected' | 'error' | string
  consumers?: StorageWorkbenchConsumerStatus
}

export interface StorageWorkbenchFacetValue {
  value: string
  count: number
}

export interface StorageWorkbenchFacets {
  namespaces: StorageWorkbenchFacetValue[]
  storageClasses: StorageWorkbenchFacetValue[]
  statuses: StorageWorkbenchFacetValue[]
}

export interface StorageWorkbenchVolumePage {
  snapshotId?: string
  expiresAt?: string
  totalComplete?: boolean
  sources?: StorageSourceCoverage[]
  snapshotAt: string
  summary: StorageWorkbenchSummary
  dataStatus: StorageWorkbenchDataStatus
  facets: StorageWorkbenchFacets
  items: StorageWorkbenchVolume[]
  page: number
  pageSize: number
  total: number
}

export interface StorageWorkbenchVolumeQuery {
  volumeType?: 'pvc' | 'pv' | 'unpaired-pv'
  snapshotId?: string
  usage?: 'missing' | ''
  q?: string
  namespace?: string
  status?: string
  attention?: boolean
  storageClass?: string
  page?: number
  pageSize?: number
}

export interface StorageSourceCoverage { source: string; state: string; observedAt: string; truncated: boolean; scanned?: number }
export interface StorageResourceDetail {
  volumeUsage?: StorageWorkbenchVolume
  ref: ResourceRef; observedAt: string; overview: Record<string, unknown>; yaml?: string
  relations: { ref: ResourceRef; relation: string; verifiedAt: string }[]
  consumers: { pod: ResourceRef; workload?: ResourceRef; node?: ResourceRef; container: string; containerType: string; volumeName: string; mountPath?: string; devicePath?: string; readOnly: boolean }[]
  findings: StorageWorkbenchFinding[]; dataGaps: StorageWorkbenchDataGap[]; sources: StorageSourceCoverage[]
}
export interface StorageResourceEvent { uid: string; involvedUID: string; type: string; reason: string; message: string; count: number; firstTimestamp: string; lastTimestamp: string; collectedAt: string; receivedAt?: string; timeBasis?: string }
export function getStorageResourceDetail(ref: ResourceRef, options: StorageWorkbenchRequestOptions = {}) {
  return request<StorageResourceDetail>({ url: storageResourceURL(ref), method: 'get', params: { namespace: ref.namespace || undefined, uid: ref.uid }, signal: options.signal, skipErrorMessage: true })
}
export function storageResourceURL(ref: ResourceRef) { return `/api/v1/plugins/kubernetes/clusters/${ref.clusterId}/storage/v3/resources/${encodeURIComponent(ref.kind)}/${encodeURIComponent(ref.name)}` }
export function getStorageResourceEvents(ref: ResourceRef, window: {from?: string; to?: string} = {}, options: StorageWorkbenchRequestOptions = {}) {
  return request<{items: StorageResourceEvent[]; truncated: boolean; observedAt: string; identityMode: string}>({url: `${storageResourceURL(ref)}/events`, method: 'get', params: {namespace: ref.namespace || undefined, uid: ref.uid, ...window}, signal: options.signal, skipErrorMessage: true})
}
export function getStorageResourceChanges(ref: ResourceRef, options: StorageWorkbenchRequestOptions = {}) {
  return request<{items: import('./resourceOperations').ResourceOperation[]; yamlHistory?: {id:number;operation:string;success:boolean;yamlHashBefore:string;yamlHashAfter:string;createdAt:string}[]; scope: string; limit: number}>({url: `${storageResourceURL(ref)}/changes`, method:'get',params:{namespace:ref.namespace || undefined,uid:ref.uid},signal:options.signal,skipErrorMessage:true})
}

export interface StorageWorkbenchPolicy {
  usageBackendOnly?: number
  usageUnavailable?: number
  usageStale?: number
  ref?: ResourceRef
  name: string
  isDefault: boolean
  provisioner: string
  reclaimPolicy?: string
  volumeBindingMode?: string
  allowExpansion: boolean
  volumeCount: number
  attentionCount: number
  relatedVolumesStatus: StorageWorkbenchRelatedVolumesStatus
  attentionStatus: StorageWorkbenchRelatedVolumesStatus
  usageCollected?: number
  usageTotal?: number
  usageUnsupported?: number
  dataGaps?: StorageWorkbenchDataGap[]
  findings: StorageWorkbenchFinding[]
}

export interface StorageWorkbenchPolicyPage {
  snapshotAt: string
  dataStatus: StorageWorkbenchDataStatus
  items: StorageWorkbenchPolicy[]
  total: number
}

export interface StorageWorkbenchPolicyQuery {
  q?: string
  attention?: boolean
}

export interface StorageWorkbenchRequestOptions {
  signal?: AbortSignal
}

export function getStorageWorkbenchVolumes(
  clusterId: number,
  params: StorageWorkbenchVolumeQuery = {},
  options: StorageWorkbenchRequestOptions = {}
) {
  return request<StorageWorkbenchVolumePage>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/storage/v3/volumes`,
    method: 'get',
    params,
    signal: options.signal,
    skipErrorMessage: true
  })
}

export function getStorageWorkbenchPolicies(
  clusterId: number,
  params: StorageWorkbenchPolicyQuery = {},
  options: StorageWorkbenchRequestOptions = {}
) {
  return request<StorageWorkbenchPolicyPage>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/storage/v3/classes`,
    method: 'get',
    params,
    signal: options.signal,
    skipErrorMessage: true
  })
}

export function isStorageWorkbenchRequestCanceled(error: unknown): boolean {
  if (!error || typeof error !== 'object') return false
  const candidate = error as { code?: string; name?: string }
  return candidate.code === 'ERR_CANCELED' || candidate.name === 'CanceledError' || candidate.name === 'AbortError'
}

export const resolveStorageResourceIdentity=(cluster:number,kind:string,name:string,namespace:string,signal?:AbortSignal)=>request<{ref:ResourceRef;identityMode:'current_resolved';historicalIdentityVerified:false}>({url:`/api/v1/plugins/kubernetes/clusters/${cluster}/storage/v3/resource-identities/${encodeURIComponent(kind)}/${encodeURIComponent(name)}`,method:'get',params:{namespace:namespace||undefined},signal,skipErrorMessage:true})
