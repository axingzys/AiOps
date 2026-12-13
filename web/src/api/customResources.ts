import request from '@/utils/request'
import type { ResourceInspectEvent, ResourceInspectOwner, ResourceRef } from './resourceExplorer'

export interface CustomResourceType {
  apiGroup: string
  version: string
  resource: string
  kind: string
  namespaced: boolean
  preferredVersion: string | boolean
  editable: boolean
  source: 'crd' | 'discovery'
}

export interface ResourceCondition {
  type: string
  status: string
  reason?: string
  observedGeneration?: number
  lastTransitionTime?: string
  scope?: string
  current: boolean
}

export interface CustomResource {
  ref: ResourceRef
  generation: number
  createdAt?: string
  conditions: ResourceCondition[]
  conditionsTruncated?: boolean
  controllerStatus: 'Unknown' | 'Reported' | 'Pending' | 'NotReady' | 'ConditionsTrue'
  editable: boolean
}

export interface CustomResourceInspectDetail extends CustomResource {
  labels?: Record<string, string>
  owners?: ResourceInspectOwner[]
  events: ResourceInspectEvent[]
  eventsWarning?: string
  yaml?: string
  yamlRedacted?: boolean
}

export interface CustomResourceAuditItem {
  id: string
  actorId: number
  beforeHash: string
  desiredHash: string
  requestDigest: string
  resourceVersionAfter?: string
  status: string
  errorCode?: string
  createdAt: string
}

export interface CustomResourceQuery {
  clusterId: number
  apiGroup: string
  version: string
  resource: string
  kind?: string
  namespace: string
  allNamespaces?: boolean
  q?: string
  continue?: string
}

export interface CustomResourcePreview {
  ref: ResourceRef
  digest: string
  diffSummary: string[]
  submitted: false
}

const base = '/api/v1/plugins/kubernetes'

const query = (value: CustomResourceQuery) => ({
  apiGroup: value.apiGroup,
  version: value.version,
  resource: value.resource,
  kind: value.kind || undefined,
  namespace: value.namespace || undefined,
  allNamespaces: value.allNamespaces ? '1' : undefined,
  q: value.q || undefined,
  continue: value.continue || undefined,
})

const scope = (ref: ResourceRef) => ({
  apiGroup: ref.apiGroup,
  version: ref.version,
  resource: ref.resource,
  kind: ref.kind || undefined,
  namespace: ref.namespace || undefined,
  uid: ref.uid,
})

const path = (ref: ResourceRef) => `${base}/clusters/${ref.clusterId}/custom-resources/${encodeURIComponent(ref.name)}`

export const getCustomResourceTypes = (clusterId: number) =>
  request<{ items: CustomResourceType[]; warnings: string[]; partial: boolean }>({
    url: `${base}/clusters/${clusterId}/custom-resource-types`,
    method: 'get',
    skipErrorMessage: true,
  })

export const listCustomResources = (value: CustomResourceQuery) =>
  request<{ items: CustomResource[]; continue?: string; partial: boolean }>({
    url: `${base}/clusters/${value.clusterId}/custom-resources`,
    method: 'get',
    params: query(value),
    skipErrorMessage: true,
  })

export const getCustomResource = (ref: ResourceRef) =>
  request<CustomResource>({ url: path(ref), method: 'get', params: scope(ref), skipErrorMessage: true })

export const inspectCustomResource = (ref: ResourceRef, includeYaml = false) =>
  request<CustomResourceInspectDetail>({
    url: `${path(ref)}/inspect`,
    method: 'get',
    params: { ...scope(ref), ...(includeYaml ? { includeYaml: '1' } : {}) },
    skipErrorMessage: true,
  })

export const listCustomResourceHistory = (ref: ResourceRef) =>
  request<{ items: CustomResourceAuditItem[]; storesContent: false }>({
    url: `${path(ref)}/history`,
    method: 'get',
    params: scope(ref),
    skipErrorMessage: true,
  })

export const getCustomResourceEditor = (ref: ResourceRef) =>
  request<{ yaml: string; ref: ResourceRef; sensitive: true; historyStoresContent: false }>({
    url: `${path(ref)}/edit`,
    method: 'get',
    params: scope(ref),
    skipErrorMessage: true,
  })

export const previewCustomResource = (ref: ResourceRef, yaml: string) =>
  request<CustomResourcePreview>({
    url: `${path(ref)}/dry-run`,
    method: 'post',
    params: scope(ref),
    data: { target: ref, yaml },
    skipErrorMessage: true,
  })

export const updateCustomResource = (ref: ResourceRef, yaml: string, digest: string) =>
  request<CustomResource & { submitted: true }>({
    url: path(ref),
    method: 'put',
    params: scope(ref),
    data: { target: ref, yaml, digest },
    skipErrorMessage: true,
  })
