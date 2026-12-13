import request from '@/utils/request'
import type { ResourceOperation } from './resourceOperations'
export type HelmChangeAction = 'install' | 'upgrade' | 'rollback'
export interface HelmChangeContext { clusterId: number; action: HelmChangeAction; namespace: string; releaseName: string; targetRevision?: number }
export interface HelmPlanRequest { action: HelmChangeAction; namespace: string; releaseName: string; chartArchive?: string; valuesYaml?: string; targetRevision?: number; timeoutSeconds?: number }
export interface HelmChangePlan {
  id: string; digest: string; expiresAt: string; action: HelmChangeAction; namespace: string; releaseName: string
  chart: { name: string; version: string; appVersion?: string }; chartDigest: string; baseRevision: number; targetRevision?: number
  changes: Array<{ apiVersion: string; kind: string; namespace: string; name: string; change: 'create' | 'update' | 'delete'; redacted: true }>
  risks: string[]; summary: { creates: number; updates: number; deletes: number }; redacted: true
}
const base = '/api/v1/plugins/kubernetes'
export const createHelmPlan = (clusterId: number, data: HelmPlanRequest) => request<HelmChangePlan>({ url: `${base}/clusters/${clusterId}/helm/plans`, method: 'post', data, skipErrorMessage: true })
export const getHelmPlan = (clusterId: number, id: string) => request<HelmChangePlan>({ url: `${base}/clusters/${clusterId}/helm/plans/${encodeURIComponent(id)}`, method: 'get', skipErrorMessage: true })
export const submitHelmPlan = (clusterId: number, data: { planId: string; planDigest: string; idempotencyKey: string }) => request<ResourceOperation>({ url: `${base}/clusters/${clusterId}/helm/operations`, method: 'post', data, skipErrorMessage: true })
