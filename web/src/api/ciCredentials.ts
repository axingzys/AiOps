import request from '@/utils/request'
import type { ResourceRef } from './resourceExplorer'
export interface CICredential { id: string; name: string; target: ResourceRef; container: string; expiresAt: string; revokedAt?: string; createdAt: string }
const base = '/api/v1/plugins/kubernetes'
export const listCICredentials = () => request<{ items: CICredential[] }>({ url: `${base}/ci-credentials`, method: 'get', skipErrorMessage: true })
export const createCICredential = (data: { name: string; target: ResourceRef; container: string; ttlSeconds: number }) => request<{ credential: CICredential; token: string }>({ url: `${base}/ci-credentials`, method: 'post', data, skipErrorMessage: true })
export const revokeCICredential = (id: string) => request({ url: `${base}/ci-credentials/${encodeURIComponent(id)}`, method: 'delete', skipErrorMessage: true })
export async function getDeploymentCITarget(target: ResourceRef) {
  const data = await request<{ items: any[] }>({ url: `${base}/resources/workloads/${encodeURIComponent(target.namespace)}/${encodeURIComponent(target.name)}`, method: 'get', params: { clusterId: target.clusterId, type: 'Deployment' }, skipErrorMessage: true })
  const workload = data.items?.[0]
  if (!workload || workload.metadata?.uid !== target.uid) throw new Error('Deployment 已删除或重建，请重新选择目标')
  return { target: { ...target, resourceVersion: workload.metadata.resourceVersion }, containers: (workload.spec?.template?.spec?.containers || []).map((container: any) => String(container.name)) as string[] }
}
