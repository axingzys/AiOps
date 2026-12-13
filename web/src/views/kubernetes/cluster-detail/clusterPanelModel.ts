import type { EventInfo, NodeInfo } from '@/api/kubernetes'
import { resourceLocation } from '../resourceExplorerModel'

export function nodeState(node: NodeInfo): 'Ready' | 'NotReady' | 'Unknown' {
  if (node.status === 'Ready') return 'Ready'
  if (node.status === 'NotReady') return 'NotReady'
  return 'Unknown'
}

export function nodeResourcePercent(node: NodeInfo, resource: 'cpu' | 'memory'): number | undefined {
  const available = resource === 'cpu' ? node.cpuMetricsAvailable : node.memoryMetricsAvailable
  const used = resource === 'cpu' ? node.cpuUsed : node.memoryUsed
  const total = resource === 'cpu' ? node.cpuAllocatableMilli : node.memoryAllocatableBytes
  if (available !== true || !Number.isFinite(used) || used < 0 || total == null || !Number.isFinite(total) || total <= 0) return undefined
  return Number((used / total * 100).toFixed(1))
}

export function eventTimestamp(value?: string): number {
  const time = value ? Date.parse(value) : NaN
  return Number.isFinite(time) && time > 0 ? time : 0
}

export function eventTime(value?: string): string {
  const time = eventTimestamp(value)
  if (!time) return '—'
  return new Date(time).toLocaleString('zh-CN', { hour12: false }).replace(/\//g, '-')
}

export const latestEventTime = (event: EventInfo): string => eventTimestamp(event.lastTimestamp) ? event.lastTimestamp : event.firstTimestamp

export interface ClusterEventGroup {
  key: string
  type: string
  reason: string
  kind: string
  name: string
  namespace: string
  count: number | undefined
  lastTimestamp: string
  message: string
  events: EventInfo[]
}

export function groupClusterEvents(events: EventInfo[]): ClusterEventGroup[] {
  const groups = new Map<string, ClusterEventGroup>()
  const sorted = [...events].sort((left, right) =>
    eventTimestamp(latestEventTime(right)) - eventTimestamp(latestEventTime(left)))
  for (const event of sorted) {
    const { kind = '', name = '', namespace = '' } = event.involvedObject || {}
    const key = JSON.stringify([kind, namespace, name, event.reason, event.type])
    const count = Number.isFinite(event.count) && event.count >= 0 ? event.count : undefined
    const group = groups.get(key)
    if (group) {
      group.events.push(event)
      group.count = group.count == null || count == null ? undefined : group.count + count
    } else {
      groups.set(key, {
        key, type: event.type, reason: event.reason, kind, name, namespace, count,
        lastTimestamp: latestEventTime(event),
        message: event.message, events: [event],
      })
    }
  }
  return [...groups.values()]
}

export function eventObjectLocation(clusterId: number, group: ClusterEventGroup) {
  if (!Number.isInteger(clusterId) || clusterId <= 0 || !group.name) return null
  const workloadKinds = ['Pod', 'Deployment', 'StatefulSet', 'DaemonSet', 'Job', 'CronJob']
  if (group.kind !== 'Node' && (!workloadKinds.includes(group.kind) || !group.namespace)) return null
  const location = resourceLocation({
    clusterId, kind: group.kind, namespace: group.namespace, name: group.name,
    apiGroup: '', version: '', resource: '', uid: '', resourceVersion: '',
  })
  if (!location) return null
  // Cluster events do not contain object UIDs. Open the existing filtered list
  // instead of requesting a detail drawer that requires an exact object identity.
  if (group.kind !== 'Node') return { path: location.path, query: { ...location.query, open: undefined, uid: undefined } }
  return location
}
