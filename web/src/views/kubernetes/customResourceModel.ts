import type { CustomResource, CustomResourceType } from '@/api/customResources'
import type { ResourceHealth } from '@/api/resourceExplorer'

export type CustomResourceEcosystem =
  | 'all'
  | 'gateway'
  | 'monitoring'
  | 'networking'
  | 'security'
  | 'storage'
  | 'workload'
  | 'other'

export interface EcosystemOption {
  key: CustomResourceEcosystem
  label: string
}

export const customResourceEcosystems: EcosystemOption[] = [
  { key: 'all', label: '全部扩展 API' },
  { key: 'monitoring', label: '监控与可观测' },
  { key: 'networking', label: '网络与网关' },
  { key: 'security', label: '证书与安全' },
  { key: 'storage', label: '存储与备份' },
  { key: 'workload', label: '中间件与交付' },
  { key: 'other', label: '其他自定义' },
]

export function classifyApiGroupEcosystem(apiGroup: string): Exclude<CustomResourceEcosystem, 'all' | 'gateway'> {
  const g = (apiGroup || '').toLowerCase()
  if (
    g.includes('monitoring') ||
    g.includes('prometheus') ||
    g.includes('observability') ||
    g.includes('opentelemetry') ||
    g.includes('grafana') ||
    g.includes('loki') ||
    g.includes('tempo') ||
    g.includes('jaeger') ||
    g.includes('victoriametrics') ||
    g.includes('skywalking')
  ) {
    return 'monitoring'
  }
  if (
    g === 'gateway.networking.k8s.io' ||
    g.includes('gateway') ||
    g.includes('traefik') ||
    g.includes('istio') ||
    g.includes('networking') ||
    g.includes('cilium') ||
    g.includes('calico') ||
    g.includes('flannel') ||
    g.includes('metallb') ||
    g.includes('contour') ||
    g.includes('apisix') ||
    g.includes('kong') ||
    g.includes('envoy') ||
    g.includes('nginx')
  ) {
    return 'networking'
  }
  if (
    g.includes('cert-manager') ||
    g.includes('acme') ||
    g.includes('secret') ||
    g.includes('kyverno') ||
    g.includes('gatekeeper') ||
    g.includes('falco') ||
    g.includes('trivy') ||
    g.includes('security') ||
    g.includes('vault')
  ) {
    return 'security'
  }
  if (
    g.includes('storage') ||
    g.includes('snapshot') ||
    g.includes('velero') ||
    g.includes('longhorn') ||
    g.includes('rook') ||
    g.includes('ceph') ||
    g.includes('openebs') ||
    g.includes('csi')
  ) {
    return 'storage'
  }
  if (
    g.includes('argoproj') ||
    g.includes('fluxcd') ||
    g.includes('helm') ||
    g.includes('keda') ||
    g.includes('knative') ||
    g.includes('tekton') ||
    g.includes('mysql') ||
    g.includes('redis') ||
    g.includes('kafka') ||
    g.includes('strimzi') ||
    g.includes('elastic') ||
    g.includes('clickhouse') ||
    g.includes('postgres') ||
    g.includes('mongo') ||
    g.includes('rabbitmq')
  ) {
    return 'workload'
  }
  return 'other'
}

export function matchesCustomResourceEcosystem(type: CustomResourceType, ecosystem: CustomResourceEcosystem): boolean {
  if (ecosystem === 'all') return true
  if (ecosystem === 'gateway') return type.apiGroup === 'gateway.networking.k8s.io'
  return classifyApiGroupEcosystem(type.apiGroup) === ecosystem
}

export interface GroupedCustomResourceDefinition {
  groupResourceKey: string
  apiGroup: string
  resource: string
  kind: string
  namespaced: boolean
  editable: boolean
  source: 'crd' | 'discovery'
  defaultType: CustomResourceType
  versions: CustomResourceType[]
}

export interface ApiGroupSection {
  apiGroup: string
  ecosystemLabel: string
  items: GroupedCustomResourceDefinition[]
}

function versionRank(type: CustomResourceType): number {
  if (typeof type.preferredVersion === 'string' && type.preferredVersion === type.version) return 100
  if (type.preferredVersion === true) return 100
  if (/^v\d+$/.test(type.version)) return 80
  if (type.version.includes('beta')) return 50
  if (type.version.includes('alpha')) return 20
  return 10
}

export const keyForCustomType = (type: Pick<CustomResourceType, 'apiGroup' | 'version' | 'resource'>) =>
  [type.apiGroup, type.version, type.resource].join('/')

export function buildApiGroupSections(types: CustomResourceType[], searchKeyword = ''): ApiGroupSection[] {
  const byResource = new Map<string, CustomResourceType[]>()
  for (const item of types) {
    const grKey = `${item.apiGroup}/${item.resource}`
    const bucket = byResource.get(grKey)
    if (bucket) bucket.push(item)
    else byResource.set(grKey, [item])
  }

  const kw = searchKeyword.trim().toLowerCase()
  const sectionsMap = new Map<string, GroupedCustomResourceDefinition[]>()

  for (const [grKey, versions] of byResource.entries()) {
    const sorted = [...versions].sort((a, b) => versionRank(b) - versionRank(a) || b.version.localeCompare(a.version))
    const primary = sorted[0]!
    if (
      kw &&
      !primary.kind.toLowerCase().includes(kw) &&
      !primary.apiGroup.toLowerCase().includes(kw) &&
      !primary.resource.toLowerCase().includes(kw)
    ) {
      continue
    }
    const def: GroupedCustomResourceDefinition = {
      groupResourceKey: grKey,
      apiGroup: primary.apiGroup,
      resource: primary.resource,
      kind: primary.kind,
      namespaced: primary.namespaced,
      editable: sorted.some(v => v.editable),
      source: sorted.some(v => v.source === 'crd') ? 'crd' : 'discovery',
      defaultType: primary,
      versions: sorted,
    }
    const list = sectionsMap.get(primary.apiGroup)
    if (list) list.push(def)
    else sectionsMap.set(primary.apiGroup, [def])
  }

  const ecosystemLabels: Record<string, string> = {
    monitoring: '监控',
    networking: '网络',
    security: '安全',
    storage: '存储',
    workload: '应用',
    other: '扩展',
  }

  return [...sectionsMap.entries()]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([apiGroup, items]) => ({
      apiGroup,
      ecosystemLabel: ecosystemLabels[classifyApiGroupEcosystem(apiGroup)] || '扩展',
      items: items.sort((a, b) => a.kind.localeCompare(b.kind)),
    }))
}

const primaryConditionNames = ['Ready', 'Available', 'Synced', 'Healthy', 'Programmed', 'Accepted', 'Established', 'Valid']

export function controllerStatusText(status: string): string {
  return (
    ({
      Unknown: '未报告控制器状态',
      Reported: '控制器已报告条件',
      Pending: '等待控制器观测',
      NotReady: '条件未满足',
      ConditionsTrue: '已报告条件为 True',
    } as Record<string, string>)[status] || status
  )
}

export function summarizeCustomResourceStatus(row: CustomResource): {
  label: string
  health: ResourceHealth
  conditionSummary: string
} {
  const conds = row.conditions || []
  const condSummary = conds
    .slice(0, 3)
    .map(c => `${c.type}=${c.status}${c.reason ? ` (${c.reason})` : ''}`)
    .join(' · ')

  if (row.controllerStatus === 'ConditionsTrue') {
    return { label: '已报告条件为 True', health: 'healthy', conditionSummary: condSummary }
  }
  if (row.controllerStatus === 'NotReady') {
    return { label: '条件未满足', health: 'abnormal', conditionSummary: condSummary }
  }
  if (row.controllerStatus === 'Pending') {
    return { label: '等待控制器观测', health: 'warning', conditionSummary: condSummary }
  }

  for (const name of primaryConditionNames) {
    const match = conds.find(c => c.type === name)
    if (!match) continue
    if (match.status === 'False') {
      return {
        label: match.reason ? `${match.type}=False (${match.reason})` : `${match.type}=False`,
        health: 'abnormal',
        conditionSummary: condSummary,
      }
    }
    if (match.status === 'True') {
      return match.current
        ? { label: `就绪 (${match.type})`, health: 'healthy', conditionSummary: condSummary }
        : { label: '等待控制器观测', health: 'warning', conditionSummary: condSummary }
    }
  }

  const failing = conds.find(c => c.status === 'False')
  if (failing) {
    return {
      label: failing.reason ? `${failing.type}=False (${failing.reason})` : `${failing.type}=False`,
      health: 'warning',
      conditionSummary: condSummary,
    }
  }

  if (row.controllerStatus === 'Reported') {
    return { label: '控制器已报告条件', health: 'healthy', conditionSummary: condSummary }
  }
  return { label: controllerStatusText(row.controllerStatus), health: 'neutral', conditionSummary: condSummary || '—' }
}
