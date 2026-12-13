import type { ResourceHealth, ResourceRef, ResourceSearchItem, ResourceSearchQuery } from '@/api/resourceExplorer'
import { buildResourceLoggingLocation } from './logging-workbench/loggingResourceNavigation'

export const explorerKinds = [
  'Pod',
  'Deployment',
  'StatefulSet',
  'DaemonSet',
  'Job',
  'CronJob',
  'HorizontalPodAutoscaler',
  'PodDisruptionBudget',
  'Service',
  'Ingress',
  'NetworkPolicy',
  'ConfigMap',
  'Secret',
  'PersistentVolumeClaim',
  'PersistentVolume',
  'StorageClass',
  'Node',
  'Namespace',
  'ServiceAccount',
]

export const streamableExplorerKinds = new Set([
  'Pod',
  'Deployment',
  'StatefulSet',
  'DaemonSet',
  'Job',
  'CronJob',
  'HorizontalPodAutoscaler',
  'PodDisruptionBudget',
  'Service',
  'Ingress',
  'NetworkPolicy',
  'ConfigMap',
  'PersistentVolumeClaim',
  'ServiceAccount',
])

export interface ExplorerCategory {
  key: string
  label: string
  kinds: string[]
}

export const explorerCategories: ExplorerCategory[] = [
  { key: 'all', label: '全部类型', kinds: [...explorerKinds] },
  {
    key: 'workload',
    label: '工作负载',
    kinds: ['Deployment', 'StatefulSet', 'DaemonSet', 'Job', 'CronJob', 'HorizontalPodAutoscaler', 'PodDisruptionBudget'],
  },
  { key: 'pod', label: 'Pod', kinds: ['Pod'] },
  { key: 'network', label: '网络', kinds: ['Service', 'Ingress', 'NetworkPolicy'] },
  {
    key: 'config-storage',
    label: '配置与存储',
    kinds: ['ConfigMap', 'Secret', 'PersistentVolumeClaim', 'PersistentVolume', 'StorageClass'],
  },
  { key: 'cluster', label: '节点与空间', kinds: ['Node', 'Namespace', 'ServiceAccount'] },
]

export const graphKinds = ['Pod', 'Deployment', 'StatefulSet', 'DaemonSet', 'Service', 'Ingress']
export type ExplorerView = 'search' | 'graph' | 'helm'
export const queryString = (value: unknown): string => (typeof value === 'string' ? value : '')
export const explorerView = (value: unknown): ExplorerView =>
  ['graph', 'helm'].includes(queryString(value)) ? (value as ExplorerView) : 'search'

export function parseClusterIds(value: unknown, accessible?: number[]): number[] {
  const ids = [...new Set(queryString(value).split(',').filter(item => /^[1-9]\d*$/.test(item)).map(Number))]
  return accessible ? ids.filter(id => accessible.includes(id)) : ids
}

export function resourceIdentity(ref: ResourceRef): string {
  return [ref.clusterId, ref.apiGroup, ref.resource, ref.namespace, ref.uid || ref.name].join('/')
}

export function searchSignature(query: ResourceSearchQuery): string {
  return JSON.stringify({
    clusterIds: [...query.clusterIds].sort((a, b) => a - b),
    namespace: query.namespace || '',
    kinds: [...query.kinds].sort(),
    q: query.q || '',
    labelSelector: query.labelSelector || '',
    health: query.health || '',
    limit: query.limit || 50,
  })
}

export function matchExplorerCategory(selectedKinds: string[]): string {
  const sorted = [...new Set(selectedKinds)].sort().join(',')
  for (const cat of explorerCategories) {
    if ([...cat.kinds].sort().join(',') === sorted) return cat.key
  }
  return 'custom'
}

export function inferResourceHealth(item: Pick<ResourceSearchItem, 'status' | 'health'>): ResourceHealth {
  if (item.health) return item.health
  const text = (item.status || '').toLowerCase()
  if (!text) return 'neutral'
  if (
    text.includes('crash') ||
    text.includes('fail') ||
    text.includes('err') ||
    text.includes('notready') ||
    text.startsWith('0/')
  ) {
    return 'abnormal'
  }
  if (text.includes('pending') || text.includes('terminating') || text.includes('cordoned')) {
    return 'warning'
  }
  const ratio = /^(\d+)\/(\d+)\s+ready/i.exec(item.status || '')
  if (ratio) {
    const ready = Number(ratio[1])
    const desired = Number(ratio[2])
    if (desired === 0) return 'neutral'
    if (ready === 0) return 'abnormal'
    if (ready < desired) return 'warning'
    return 'healthy'
  }
  if (['running', 'ready', 'active', 'bound', 'available', 'clusterip', 'nodeport', 'loadbalancer'].includes(text)) {
    return 'healthy'
  }
  return 'neutral'
}

export function graphTargetDefaults(kind: string): { apiGroup: string; resource: string } {
  switch (kind) {
    case 'Pod':
      return { apiGroup: '', resource: 'pods' }
    case 'Service':
      return { apiGroup: '', resource: 'services' }
    case 'Ingress':
      return { apiGroup: 'networking.k8s.io', resource: 'ingresses' }
    case 'Deployment':
      return { apiGroup: 'apps', resource: 'deployments' }
    case 'StatefulSet':
      return { apiGroup: 'apps', resource: 'statefulsets' }
    case 'DaemonSet':
      return { apiGroup: 'apps', resource: 'daemonsets' }
    default:
      return { apiGroup: '', resource: `${kind.toLowerCase()}s` }
  }
}

export function relationLabel(relation: string): string {
  return (
    ({
      owner: '控制归属',
      selector: '选择器匹配',
      config: '配置引用',
      pvc: '卷引用',
      'scheduled-on': '调度节点',
      backend: '后端路由',
      tls: 'TLS 证书',
    } as Record<string, string>)[relation] || relation
  )
}

export function resourceLocation(ref: ResourceRef) {
  const common: Record<string, string> = { clusterId: String(ref.clusterId) }
  if (ref.namespace) common.namespace = ref.namespace
  const workloadTabs: Record<string, string> = {
    Deployment: 'deployments',
    StatefulSet: 'statefulsets',
    DaemonSet: 'daemonsets',
    Job: 'jobs',
    CronJob: 'cronjobs',
    Pod: 'pods',
  }
  if (workloadTabs[ref.kind]) {
    return {
      path: '/kubernetes/workloads',
      query: { ...common, tab: workloadTabs[ref.kind], name: ref.name, uid: ref.uid, open: 'detail' },
    }
  }
  if (ref.kind === 'Node') {
    return { path: `/kubernetes/clusters/${ref.clusterId}/nodes/${encodeURIComponent(ref.name)}`, query: { uid: ref.uid } }
  }
  if (ref.kind === 'Namespace') {
    return { path: '/kubernetes/namespaces', query: { clusterId: String(ref.clusterId), search: ref.name } }
  }
  if (['Service', 'Ingress', 'NetworkPolicy'].includes(ref.kind)) {
    const tabMap: Record<string, string> = { Service: 'services', Ingress: 'ingresses', NetworkPolicy: 'networkpolicies' }
    return { path: '/kubernetes/network', query: { ...common, tab: tabMap[ref.kind] } }
  }
  if (['ConfigMap', 'Secret', 'HorizontalPodAutoscaler', 'PodDisruptionBudget'].includes(ref.kind)) {
    const tabMap: Record<string, string> = {
      ConfigMap: 'configmaps',
      Secret: 'secrets',
      HorizontalPodAutoscaler: 'hpa',
      PodDisruptionBudget: 'pdb',
    }
    return { path: '/kubernetes/config', query: { ...common, tab: tabMap[ref.kind] } }
  }
  if (ref.kind === 'ServiceAccount') {
    return { path: '/kubernetes/access', query: { ...common, tab: 'advanced' } }
  }
  if (
    [
      'PersistentVolume',
      'PersistentVolumeClaim',
      'StorageClass',
      'VolumeSnapshot',
      'VolumeSnapshotClass',
      'VolumeSnapshotContent',
      'CSIDriver',
      'CSINode',
      'CSIStorageCapacity',
      'VolumeAttachment',
    ].includes(ref.kind)
  ) {
    return {
      path: '/kubernetes/storage',
      query: {
        ...common,
        tab:
          ref.kind === 'StorageClass'
            ? 'policies'
            : ref.kind.startsWith('VolumeSnapshot')
              ? 'snapshots'
              : ref.kind.startsWith('CSI') || ref.kind === 'VolumeAttachment'
                ? 'csi'
                : 'volumes',
        open: 'detail',
        detailKind: ref.kind,
        detailName: ref.name,
        detailNamespace: ref.namespace,
        detailUID: ref.uid,
        detailTab: 'overview',
      },
    }
  }
  return null
}

export function resourceLocationLabel(kind: string): string {
  if (['Pod', 'Deployment', 'StatefulSet', 'DaemonSet', 'Job', 'CronJob', 'Node'].includes(kind)) {
    return '打开资源详情'
  }
  return '打开资源管理'
}

export function resourceLoggingLocation(ref: ResourceRef) {
  if (!ref.namespace) return null
  const workloadTabs: Record<string, string> = {
    Deployment: 'deployments',
    StatefulSet: 'statefulsets',
    DaemonSet: 'daemonsets',
    Job: 'jobs',
    CronJob: 'cronjobs',
  }
  if (ref.kind === 'Pod') {
    return buildResourceLoggingLocation(
      ref.clusterId,
      { scope: 'pod', namespace: ref.namespace, pod: ref.name },
      { namespace: ref.namespace, tab: 'pods', name: ref.name },
    )
  }
  if (workloadTabs[ref.kind]) {
    return buildResourceLoggingLocation(
      ref.clusterId,
      { scope: 'workload', namespace: ref.namespace, workloadKind: ref.kind, workloadName: ref.name },
      { namespace: ref.namespace, tab: workloadTabs[ref.kind]!, name: ref.name },
    )
  }
  return null
}

export function requestError(error: any): string {
  return error?.response?.data?.message || error?.message || '请求失败，请稍后重试'
}

export function displayTimestamp(value?: string): string {
  if (!value) return '尚未读取'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '时间未知' : date.toLocaleString('zh-CN', { hour12: false })
}

export function formatRelativeAge(value?: string, nowMs = Date.now()): string {
  if (!value) return '—'
  const ts = Date.parse(value)
  if (Number.isNaN(ts)) return '—'
  const diffSec = Math.max(0, Math.floor((nowMs - ts) / 1000))
  if (diffSec < 60) return `${diffSec}s`
  const diffMin = Math.floor(diffSec / 60)
  if (diffMin < 60) return `${diffMin}m`
  const diffHour = Math.floor(diffMin / 60)
  if (diffHour < 24) {
    const remMin = diffMin % 60
    return remMin > 0 && diffHour < 6 ? `${diffHour}h ${remMin}m` : `${diffHour}h`
  }
  const diffDay = Math.floor(diffHour / 24)
  if (diffDay < 365) {
    const remHour = diffHour % 24
    return remHour > 0 && diffDay < 7 ? `${diffDay}d ${remHour}h` : `${diffDay}d`
  }
  const years = Math.floor(diffDay / 365)
  const remDays = diffDay % 365
  return remDays > 0 ? `${years}y ${remDays}d` : `${years}y`
}
