import request from '@/utils/request'
import type { NodeInfo, PodInfo, EventInfo } from './kubernetes'

export interface NodeImage { names: string[]; sizeBytes?: number }
const base = '/api/v1/plugins/kubernetes/resources/nodes'

export type NodeMetadata = Omit<NodeInfo, 'cpuUsed' | 'memoryUsed' | 'podCount'>

export function getNodeDetail(clusterId: number, nodeName: string, signal?: AbortSignal) {
  return request<NodeMetadata>({ url: `${base}/${encodeURIComponent(nodeName)}`, params: { clusterId }, signal, timeout: 12000, skipErrorMessage: true })
}

export function getNodePods(clusterId: number, nodeName: string, signal?: AbortSignal) {
  return request<PodInfo[]>({ url: '/api/v1/plugins/kubernetes/resources/pods', params: { clusterId, nodeName }, signal, timeout: 15000, skipErrorMessage: true })
}

export function getNodeEvents(clusterId: number, nodeName: string, uid: string, signal?: AbortSignal) {
  return request<EventInfo[]>({ url: '/api/v1/plugins/kubernetes/resources/events', params: { clusterId, fieldSelector: `involvedObject.kind=Node,involvedObject.name=${nodeName},involvedObject.uid=${uid}` }, signal, timeout: 12000, skipErrorMessage: true })
}

export function getNodeImages(clusterId: number, nodeName: string) {
  return request<NodeImage[]>({ url: `${base}/${encodeURIComponent(nodeName)}/images`, params: { clusterId }, skipErrorMessage: true })
}

export function setNodeScheduling(clusterId: number, nodeName: string, schedulable: boolean) {
  return request({ url: `${base}/${encodeURIComponent(nodeName)}/${schedulable ? 'uncordon' : 'cordon'}`, method: 'post', data: { clusterId }, skipErrorMessage: true })
}

export function evictNodePod(clusterId: number, nodeName: string, namespace: string, podName: string, options: { uid: string; allowUnmanaged: boolean; deleteLocalData: boolean }) {
  return request<{ accepted: boolean }>({ url: `${base}/${encodeURIComponent(nodeName)}/pods/${encodeURIComponent(namespace)}/${encodeURIComponent(podName)}/evict`, method: 'post', data: { clusterId, ...options }, skipErrorMessage: true })
}

export function getNodeUsage(clusterId: number, nodeName: string, signal?: AbortSignal) {
  return request<{ cpuUsage?: number; memoryUsage?: number }>({ url: `${base}/${encodeURIComponent(nodeName)}/metrics`, params: { clusterId }, signal, timeout: 12000, skipErrorMessage: true })
}
