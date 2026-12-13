import request from '@/utils/request'
import type { ResourceRef } from './resourceExplorer'
import { buildPodTerminalConnection } from './podTerminalTransport'
export interface DebugImageCatalog { enabled: boolean; items: Array<{ id: string; image: string }>; maxSessionSeconds: number; warnings: string[] }
export interface DebugSession { id: string; clusterId: number; namespace: string; podName: string; podUid: string; targetContainer: string; containerName: string; image: string; status: string; reason?: string; createdAt: string; expiresAt: string; closedAt?: string; warnings: string[] }
const base = '/api/v1/plugins/kubernetes'
export const getDebugImages = (clusterId: number) => request<DebugImageCatalog>({ url: `${base}/clusters/${clusterId}/debug/images`, method: 'get', skipErrorMessage: true })
export const createDebugSession = (clusterId: number, data: { namespace: string; podName: string; podUid: string; resourceVersion: string; targetContainer: string; imageId: string; idempotencyKey: string }) => request<DebugSession>({ url: `${base}/clusters/${clusterId}/debug/sessions`, method: 'post', data, skipErrorMessage: true })
export const getDebugSession = (clusterId: number, id: string) => request<DebugSession>({ url: `${base}/clusters/${clusterId}/debug/sessions/${encodeURIComponent(id)}`, method: 'get', skipErrorMessage: true })
export const closeDebugSession = (clusterId: number, id: string) => request<DebugSession>({ url: `${base}/clusters/${clusterId}/debug/sessions/${encodeURIComponent(id)}/close`, method: 'post', skipErrorMessage: true })
export async function getDebugPod(target: ResourceRef) {
  const pod = await request<any>({ url: `${base}/resources/pods/${encodeURIComponent(target.namespace)}/${encodeURIComponent(target.name)}`, method: 'get', params: { clusterId: target.clusterId }, skipErrorMessage: true })
  if (pod.metadata?.uid !== target.uid) throw new Error('Pod 已删除或重建，请重新选择当前 Pod')
  return { target: { ...target, resourceVersion: pod.metadata.resourceVersion }, containers: (pod.spec?.containers || []).map((container: any) => String(container.name)) as string[] }
}
export function debugTerminalConnection(session: DebugSession, token: string, origin = window.location.origin) {
  if (!token || session.status !== 'Running') throw new Error('调试会话尚不可连接，或登录已失效')
  const url = new URL(`${base}/shell/pods`, origin)
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
  return buildPodTerminalConnection(url.toString(), { clusterId: String(session.clusterId), namespace: session.namespace, podName: session.podName, podUid: session.podUid, container: session.containerName, debugSessionId: session.id, shell: 'sh', cols: '100', rows: '24' }, token)
}
