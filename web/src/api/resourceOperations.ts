import request from '@/utils/request'
import type { ResourceRef } from './resourceExplorer'

export type OperationStatus = 'Pending' | 'Running' | 'Succeeded' | 'Failed' | 'Cancelled' | 'NeedsAttention'
export interface ResourceOperation {
  id: string
  actorId: number
  kind: string
  target: ResourceRef
  status: OperationStatus
  cancelRequested: boolean
  result?: Record<string, unknown>
  errorCode?: string
  errorMessage?: string
  createdAt: string
  startedAt?: string
  finishedAt?: string
  updatedAt: string
  resolvedAt?: string
  resolvedBy?: number
}
export interface ResourceOperationEvent { sequence: number; type: string; message: string; createdAt: string }
export interface InspectionOptions {
  checkCluster: boolean; checkNodes: boolean; checkWorkloads: boolean; checkNetwork: boolean; checkStorage: boolean
  checkSecurity: boolean; checkConfig: boolean; checkCapacity: boolean; checkEvents: boolean
}
export interface InspectionBatch {
  id: string
  status: OperationStatus | 'PartialFailed'
  children: Array<{ clusterId: number; operationId: string; status: OperationStatus; errorCode?: string; errorMessage?: string }>
}
const base = '/api/v1/plugins/kubernetes'
export const listResourceOperations = () => request<{ items: ResourceOperation[] }>({ url: `${base}/resource-operations`, method: 'get', params: { limit: 50 }, skipErrorMessage: true })
export const getResourceOperation = (id: string) => request<ResourceOperation>({ url: `${base}/resource-operations/${encodeURIComponent(id)}`, method: 'get', skipErrorMessage: true })
export const getResourceOperationEvents = (id: string, after = 0) => request<{ items: ResourceOperationEvent[] }>({ url: `${base}/resource-operations/${encodeURIComponent(id)}/events`, method: 'get', params: { after }, skipErrorMessage: true })
export const cancelResourceOperation = (id: string) => request<ResourceOperation>({ url: `${base}/resource-operations/${encodeURIComponent(id)}/cancel`, method: 'post', skipErrorMessage: true })
export interface ResourceOperationResolution { acknowledgement: 'I_VERIFIED_EXTERNAL_STATE'; expectedTargetUID: string; observedUID: string; observedResourceVersion: string; resourceAbsent: boolean; executionStopped: boolean }
export const resolveResourceOperation = (id: string, data: ResourceOperationResolution) => request<ResourceOperation>({ url: `${base}/resource-operations/${encodeURIComponent(id)}/resolve`, method: 'post', data, skipErrorMessage: true })
export const submitResourceAction = (clusterId: number, data: { action: 'node-drain' | 'deployment-rollback'; target: ResourceRef; parameters: Record<string, unknown>; idempotencyKey: string }) => request<ResourceOperation>({ url: `${base}/clusters/${clusterId}/resource-actions`, method: 'post', data, skipErrorMessage: true })
export const createInspectionBatch = (data: { clusterIds: number[]; options: InspectionOptions; idempotencyKey: string }) => request<InspectionBatch>({ url: `${base}/inspection-batches`, method: 'post', data, skipErrorMessage: true })
export const getInspectionBatch = (id: string) => request<InspectionBatch>({ url: `${base}/inspection-batches/${encodeURIComponent(id)}`, method: 'get', skipErrorMessage: true })

export function newOperationKey() { const bytes = crypto.getRandomValues(new Uint8Array(16)); return Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('') }
export const isOperationActive = (status?: string) => status === 'Pending' || status === 'Running'
export function operationStatusLabel(status?: string) {
  return ({ Pending: '等待执行', Running: '执行中', Succeeded: '已完成', Failed: '失败', Cancelled: '已取消', NeedsAttention: '需要人工确认', PartialFailed: '部分失败' } as Record<string, string>)[status || ''] || status || '未知'
}
