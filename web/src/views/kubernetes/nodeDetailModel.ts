import type { PodInfo } from '@/api/kubernetes'
import { resourceLocation } from './resourceExplorerModel'

export function nodeTunnelAddresses(annotations?: Record<string, string>) {
  const fields = [
    { key: 'projectcalico.org/IPv4IPIPTunnelAddr', type: 'IPIP · IPv4' },
    { key: 'projectcalico.org/IPv4VXLANTunnelAddr', type: 'VXLAN · IPv4' },
    { key: 'projectcalico.org/IPv6VXLANTunnelAddr', type: 'VXLAN · IPv6' },
  ]
  return fields.flatMap(field => {
    const address = annotations?.[field.key]?.trim()
    return address ? [{ ...field, address }] : []
  })
}

export function nodePodLocation(clusterId: number, pod: PodInfo) {
  if (!pod.uid || !pod.name || !pod.namespace || !Number.isInteger(clusterId) || clusterId <= 0) return null
  return resourceLocation({ clusterId, apiGroup: '', version: 'v1', resource: 'pods', kind: 'Pod', namespace: pod.namespace, name: pod.name, uid: pod.uid, resourceVersion: '' })
}

export const allocationColumns = [
  { key: 'cpuRequestMilli', label: 'CPU 请求', resource: 'cpu', limit: false },
  { key: 'cpuLimitMilli', label: 'CPU 限制', resource: 'cpu', limit: true },
  { key: 'memoryRequestBytes', label: '内存请求', resource: 'memory', limit: false },
  { key: 'memoryLimitBytes', label: '内存限制', resource: 'memory', limit: true },
] as const
export type AllocationColumn = typeof allocationColumns[number]

export function formatBytes(bytes?: number) {
  if (bytes == null || !Number.isFinite(bytes) || bytes < 0) return '—'
  if (bytes === 0) return '0 B'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']
  const index = Math.max(0, Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1))
  return `${Number((bytes / 1024 ** index).toFixed(2))} ${units[index]}`
}

export function formatCPU(milli?: number) {
  if (milli == null || !Number.isFinite(milli)) return '—'
  return milli >= 1000 ? `${Number((milli / 1000).toFixed(3))} 核` : `${milli}m`
}

export function formatCPUCapacity(quantity?: string) {
  if (!quantity) return '—'
  const match = quantity.match(/^(\d+(?:\.\d+)?)(m|u|n)?$/)
  if (!match) return quantity
  const cores = Number(match[1]) / ({ m: 1e3, u: 1e6, n: 1e9 }[match[2] || ''] || 1)
  return `${cores} 核`
}

export function allocationPercent(value?: number, allocatable?: number) {
  if (value == null || allocatable == null || allocatable <= 0) return undefined
  return Number((value / allocatable * 100).toFixed(1))
}

export function allocationText(pod: PodInfo, column: AllocationColumn) {
  const value = pod[column.key]
  if (value == null) return '—'
  if (value === 0) return column.limit ? '未限制' : '未设置'
  return column.resource === 'cpu' ? formatCPU(value) : formatBytes(value)
}

export function summarizeAllocations(pods: PodInfo[]) {
  const active = pods.filter(pod => !['Succeeded', 'Failed'].includes(pod.phase || pod.status))
  return allocationColumns.map(column => ({
    ...column,
    value: active.every(pod => pod[column.key] != null) ? active.reduce((sum, pod) => sum + (pod[column.key] || 0), 0) : undefined,
    unbounded: column.limit && active.some(pod => column.resource === 'cpu' ? pod.cpuUnbounded : pod.memoryUnbounded),
  }))
}
