import { evidenceContextQuery } from '../applicationModel'
import type { LocationQueryRaw } from 'vue-router'
import type { ResourceRef } from '@/api/resourceExplorer'
import type {
  StorageWorkbenchDataGap,
  StorageWorkbenchDataStatus,
  StorageWorkbenchFinding,
  StorageWorkbenchUsage,
  StorageWorkbenchVolume,
  StorageWorkbenchVolumeQuery
} from '@/api/storageWorkbench'

export type StorageWorkbenchTab = 'volumes' | 'policies' | 'csi' | 'snapshots'

const legacyTabMap: Record<string, StorageWorkbenchTab> = {
  csi:'csi', snapshots:'snapshots', overview: 'volumes',
  pvcs: 'volumes',
  pvs: 'volumes',
  namespaces: 'volumes',
  storageclasses: 'policies',
  volumes: 'volumes',
  policies: 'policies'
  ,classes: 'policies'
}

const firstQueryValue = (value: unknown): string | undefined => {
  const candidate = Array.isArray(value) ? value[0] : value
  if (candidate === undefined || candidate === null) return undefined
  const text = String(candidate).trim()
  return text || undefined
}

const positiveInteger = (value: unknown, fallback: number): number => {
  const text = firstQueryValue(value)
  if (!text || !/^\d+$/.test(text)) return fallback
  const parsed = Number(text)
  return Number.isSafeInteger(parsed) && parsed > 0 ? parsed : fallback
}

const booleanQueryValue = (value: unknown): boolean => {
  const text = firstQueryValue(value)?.toLowerCase()
  return text === '1' || text === 'true' || text === 'yes' || text === 'on'
}

const patchedValue = (
  current: Record<string, unknown>,
  patch: Record<string, unknown>,
  canonicalKey: string,
  legacyKey?: string
) => {
  if (Object.prototype.hasOwnProperty.call(patch, canonicalKey)) return patch[canonicalKey]
  if (legacyKey && Object.prototype.hasOwnProperty.call(patch, legacyKey)) return patch[legacyKey]
  return current[canonicalKey] ?? (legacyKey ? current[legacyKey] : undefined)
}

export function normalizeStorageWorkbenchTab(value: unknown): StorageWorkbenchTab {
  return legacyTabMap[firstQueryValue(value) || ''] || 'volumes'
}

export function parseStorageWorkbenchVolumeQuery(query: Record<string, unknown>): Required<Omit<StorageWorkbenchVolumeQuery, 'snapshotId'>> {
  const legacyAttention = firstQueryValue(query.riskLevel) === 'problem'
  return {
    volumeType: ['pv', 'unpaired-pv'].includes(firstQueryValue(query.volumeType) || '') ? firstQueryValue(query.volumeType) as 'pv' | 'unpaired-pv' : firstQueryValue(query.tab) === 'pvs' ? 'pv' : 'pvc',
    usage: firstQueryValue(query.usage) === 'missing' || (!firstQueryValue(query.usage) && firstQueryValue(query.usageStatus) === 'not_collected') ? 'missing' : '',
    q: firstQueryValue(query.q) || firstQueryValue(query.keyword) || '',
    namespace: firstQueryValue(query.namespace) || '',
    status: firstQueryValue(query.status) || firstQueryValue(query.phase) || '',
    attention: booleanQueryValue(query.attention) || legacyAttention,
    storageClass: firstQueryValue(query.storageClass) || '',
    page: positiveInteger(query.page, 1),
    pageSize: Math.min(100, positiveInteger(query.pageSize, 20))
  }
}

export function normalizeStorageWorkbenchRouteQuery(
  current: Record<string, unknown>,
  requestedTab: StorageWorkbenchTab = normalizeStorageWorkbenchTab(current.tab),
  patch: Record<string, unknown> = {}
): LocationQueryRaw {
  const tab = normalizeStorageWorkbenchTab(patch.tab ?? requestedTab)
  const next: Record<string, string> = { tab, ...evidenceContextQuery(current) }
  for (const key of ['identityNotice', 'open', 'detailKind', 'detailNamespace', 'detailName', 'detailUID', 'detailTab', 'operationId', 'volumeType', 'csiResource', 'snapshotView', 'riskCode', 'accessMode', 'volumeMode']) {
    const value = firstQueryValue(patchedValue(current, patch, key))
    if (value && value.length <= 253 && !/[\u0000-\u001f]/.test(value)) next[key] = value
  }
  if (next.detailKind && next.detailName && next.detailUID && !next.open) next.open = 'detail'
  const legacyTab = firstQueryValue(patchedValue(current, patch, 'tab'))
  if (!next.volumeType && legacyTab === 'pvcs') next.volumeType = 'pvc'
  if (!next.volumeType && legacyTab === 'pvs') next.volumeType = 'pv'
  const clusterId = firstQueryValue(patchedValue(current, patch, 'clusterId'))
  if (clusterId) next.clusterId = clusterId

  const q = firstQueryValue(patchedValue(current, patch, 'q', 'keyword'))
  if (q) next.q = q

  const explicitAttention = patchedValue(current, patch, 'attention')
  const legacyRiskLevel = firstQueryValue(patchedValue(current, patch, 'riskLevel'))
  if (booleanQueryValue(explicitAttention) || (explicitAttention === undefined && legacyRiskLevel === 'problem')) {
    next.attention = 'true'
  }

  if (tab === 'volumes' || tab === 'csi' || tab === 'snapshots') {
    if (firstQueryValue(patchedValue(current, patch, 'usage')) === 'missing' || (!firstQueryValue(patchedValue(current, patch, 'usage')) && firstQueryValue(current.usageStatus) === 'not_collected')) next.usage = 'missing'
    const namespace = firstQueryValue(patchedValue(current, patch, 'namespace'))
    const status = firstQueryValue(patchedValue(current, patch, 'status', 'phase'))
    const storageClass = firstQueryValue(patchedValue(current, patch, 'storageClass'))
    const page = positiveInteger(patchedValue(current, patch, 'page'), 1)
    const pageSize = Math.min(100, positiveInteger(patchedValue(current, patch, 'pageSize'), 20))
    if (namespace && namespace !== '*') next.namespace = namespace
    if (status) next.status = status
    if (storageClass) next.storageClass = storageClass
    if (page > 1) next.page = String(page)
    if (pageSize !== 20) next.pageSize = String(pageSize)
  }

  return next
}

export function storageWorkbenchPolicyVolumeRoute(clusterId: number | undefined, storageClass: string, view: 'all' | 'attention' | 'missing' = 'all') {
  return normalizeStorageWorkbenchRouteQuery({}, 'volumes', {
    clusterId, tab: 'volumes', storageClass,
    attention: view === 'attention', usage: view === 'missing' ? 'missing' : ''
  })
}

export function storageWorkbenchObservationLabel(volume: StorageWorkbenchVolume): string {
  return volume.dataGaps?.length ? '已检查项未发现异常' : '未发现异常'
}

export function storageWorkbenchDataStatusPresentation(status?: StorageWorkbenchDataStatus | 'ok' | 'error') {
  if (!status) return { label: '等待数据', tone: 'info' as const }
  if (status === 'error' || (typeof status === 'object' && status.kubernetesApi === 'error')) {
    return { label: '数据异常', tone: 'danger' as const }
  }
  if (typeof status === 'object' && status.kubernetesApi === 'denied') {
    return { label: '权限受限', tone: 'warning' as const }
  }
  if (typeof status === 'object' && status.kubernetesApi === 'partial') {
    return { label: '部分资源不可见', tone: 'warning' as const }
  }
  if (typeof status === 'object' && status.prometheus === 'ok') {
    if (status.metrics === 'partial') return { label: '部分卷暂无完整用量', tone: 'info' as const }
    if (status.metrics === 'not_collected') return { label: '暂无实时用量', tone: 'info' as const }
  }
  if (typeof status === 'object' && ['partial', 'error'].includes(status.metrics)) {
    return { label: '指标降级', tone: 'warning' as const }
  }
  if (typeof status === 'object' && ['not_configured', 'not_collected'].includes(status.metrics)) {
    return { label: '用量未采集', tone: 'info' as const }
  }
  return { label: '数据正常', tone: 'success' as const }
}

export function storageWorkbenchUsageReasonLabel(reason?: string): string {
  const labels: Record<string, string> = {
    prometheus_not_configured: 'Prometheus 未配置',
    directory_usage_not_collected: '本卷目录用量待采集',
    directory_usage_stale: '目录用量数据已过期',
    directory_scan_timeout: '目录采集超时',
    directory_scan_denied: '目录采集权限不足',
    directory_scan_error: '目录采集失败',
    directory_scan_budget: '等待下一轮目录采集',
    directory_identity_changed: '目录或绑定已变化，等待重新采集',
    usage_metrics_missing: '当前 PVC 指标缺失',
    usage_metrics_error: '用量指标查询失败',
    partial_metrics: '用量指标不完整',
    block_volume: '块设备不支持文件系统用量',
    not_collected: '用量未采集'
  }
  return reason ? labels[reason] || reason : ''
}

function storageWorkbenchInactiveVolumeMissingUsage(volume: StorageWorkbenchVolume): boolean {
  return volume.kind === 'claim' && volume.phase === 'Bound' &&
    volume.usage?.status === 'not_collected' && volume.usage.reason === 'usage_metrics_missing' &&
    volume.consumerStatus === 'collected' && volume.consumerCount === 0
}

export function storageWorkbenchVolumeUsageReasonLabel(volume: StorageWorkbenchVolume): string {
  return storageWorkbenchInactiveVolumeMissingUsage(volume)
    ? '无活跃使用方，暂无实时用量'
    : storageWorkbenchUsageReasonLabel(volume.usage?.reason)
}

export function storageWorkbenchVolumeDataGaps(volume: StorageWorkbenchVolume): StorageWorkbenchDataGap[] {
  const gaps = volume.dataGaps || []
  if (!storageWorkbenchInactiveVolumeMissingUsage(volume)) return gaps
  return gaps.map((gap) => gap.code === 'usage_metrics_missing' ? {
    ...gap,
    message: '无活跃使用方，暂无实时用量',
    suggestion: '当前没有非终态 Pod 使用此 PVC，通常不会产生实时用量指标；未采集不代表用量为 0。重新保存数据源不会补齐。原工作负载按业务需要恢复使用后，可等待采集并刷新；若仍缺失，再检查 kubelet 指标采集。'
  } : gap)
}

export function storageWorkbenchNeedsDatasourceConfiguration(gaps: StorageWorkbenchDataGap[]): boolean {
  return gaps.some((gap) => ['prometheus_not_configured', 'usage_metrics_error'].includes(gap.code))
}

export function storageWorkbenchUsageIsShared(usage?: StorageWorkbenchUsage | null): boolean {
  if (!usage) return false
  return usage.sharedBackend === true || Boolean(usage.scope && usage.scope !== 'pvc')
}

export function storageWorkbenchUsageScopeLabel(usage?: StorageWorkbenchUsage | null): string {
  if (!storageWorkbenchUsageIsShared(usage)) return ''
  if (usage?.sharedBackend || usage?.scope === 'backend') return '共享后端指标'
  return '非 PVC 级指标'
}

export function storageWorkbenchUsageProgress(volume: StorageWorkbenchVolume) {
  const usage = volume.usage
  if (!usage || usage.scope !== 'pvc' || storageWorkbenchUsageIsShared(usage) || !['collected', 'partial', 'stale'].includes(usage.status || '')) return undefined
  const number = (value?: number | string) => value !== undefined && value !== '' && Number.isFinite(Number(value)) && Number(value) >= 0 ? Number(value) : undefined
  const used = number(usage.usedBytes)
  if (used === undefined) return undefined
  const basis = usage.capacityBasis || (usage.measurement === 'directory_allocated_bytes' ? 'request' : 'filesystem')
  const capacity = number(basis === 'request' ? volume.requestedBytes ?? volume.capacityBytes : usage.capacityBytes)
  const percent = capacity && capacity > 0 ? used / capacity * 100 : undefined
  return { used, capacity, basis, percent, stale: usage.status === 'stale', label: basis === 'request' ? '相对申请容量' : basis === 'quota' ? '配额使用率' : '文件系统使用率' }
}

export function storageWorkbenchConsumerStatusLabel(status?: string): string {
  if (status === 'collected') return ''
  if (status === 'not_applicable') return '不适用'
  return status === 'denied' ? '权限不可见' : '数据不可用'
}

export function storageWorkbenchRelatedVolumesStatusLabel(status?: string): string {
  if (status === 'complete') return ''
  if (status === 'denied') return '权限不可见'
  if (status === 'partial') return '数据不完整'
  return '数据不可用'
}

export function storageWorkbenchStatusLabel(status?: string): string {
  const labels: Record<string, string> = {
    Bound: 'Bound',
    Pending: 'Pending',
    Lost: 'Lost',
    Available: 'Available',
    Released: 'Released',
    Failed: 'Failed',
    bound: '正常绑定',
    pending: '等待绑定',
    pv_not_found: 'PV 不存在',
    claim_uid_mismatch: 'UID 不匹配'
  }
  return labels[status || ''] || status || '-'
}

export function storageWorkbenchStatusTone(status?: string): 'success' | 'warning' | 'danger' | 'info' {
  if (['Bound', 'Available', 'bound'].includes(status || '')) return 'success'
  if (['Lost', 'Failed'].includes(status || '')) return 'danger'
  if (['Pending', 'Released', 'pending', 'pv_not_found', 'claim_uid_mismatch'].includes(status || '')) return 'warning'
  return 'info'
}

export function storageWorkbenchFindingTone(finding?: StorageWorkbenchFinding): 'danger' | 'warning' | 'info' {
  if (finding?.severity === 'error') return 'danger'
  if (finding?.severity === 'warning') return 'warning'
  return 'info'
}

export function formatStorageWorkbenchBytes(bytes?: number | string | null): string {
  if (bytes === undefined || bytes === null) return '-'
  if (typeof bytes === 'string') {
    if (!/^\d+$/.test(bytes)) return '-'
    if (BigInt(bytes) === 0n) return '0 B'
    let value = BigInt(bytes), unit = 0, divisor = 1n
    const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB', 'EiB']
    while (value / divisor >= 1024n && unit < units.length - 1) { divisor *= 1024n; unit++ }
    const tenths = (value * 10n + divisor / 2n) / divisor
    return `${tenths >= 100n ? ((tenths + 5n) / 10n).toString() : `${tenths / 10n}.${tenths % 10n}`} ${units[unit]}`
  }
  if (bytes <= 0) return '0 B'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']
  let value = bytes
  let index = 0
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024
    index += 1
  }
  return `${value >= 10 ? value.toFixed(0) : value.toFixed(1)} ${units[index]}`
}

export function storageDetailRoute(current: Record<string, unknown>, ref: ResourceRef, tab = 'overview'): LocationQueryRaw {
  return normalizeStorageWorkbenchRouteQuery(current, ref.kind === 'StorageClass' ? 'policies' : normalizeStorageWorkbenchTab(current.tab), {
    clusterId: ref.clusterId, identityNotice:undefined, open: 'detail', detailKind: ref.kind, detailNamespace: ref.namespace || undefined,
    detailName: ref.name, detailUID: ref.uid, detailTab: tab
  })
}
export function storageDetailRef(query: Record<string, unknown>): ResourceRef | undefined {
  if (firstQueryValue(query.open) !== 'detail') return undefined
  const kind = firstQueryValue(query.detailKind), name = firstQueryValue(query.detailName), uid = firstQueryValue(query.detailUID)
  const clusterId = positiveInteger(query.clusterId, 0)
  const definitions: Record<string, [string,string]> = {PersistentVolumeClaim:['','persistentvolumeclaims'], PersistentVolume:['','persistentvolumes'], StorageClass:['storage.k8s.io','storageclasses'],CSIDriver:['storage.k8s.io','csidrivers'],CSINode:['storage.k8s.io','csinodes'],VolumeAttachment:['storage.k8s.io','volumeattachments'],CSIStorageCapacity:['storage.k8s.io','csistoragecapacities'],VolumeSnapshot:['snapshot.storage.k8s.io','volumesnapshots'],VolumeSnapshotClass:['snapshot.storage.k8s.io','volumesnapshotclasses'],VolumeSnapshotContent:['snapshot.storage.k8s.io','volumesnapshotcontents']}
  if (!kind || !definitions[kind] || !name || !uid || !clusterId) return undefined
  const namespace = firstQueryValue(query.detailNamespace) || ''
  const namespaced=['PersistentVolumeClaim','CSIStorageCapacity','VolumeSnapshot'].includes(kind)
  if (namespaced && !namespace || !namespaced && namespace) return undefined
  return {clusterId,apiGroup:definitions[kind][0],version:'v1',resource:definitions[kind][1],kind,namespace,name,uid,resourceVersion:''}
}

export function formatStorageWorkbenchTime(value?: string): string {
  if (!value) return '-'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString('zh-CN', { hour12: false })
}

export function formatStorageRelativeTime(value?: string, nowMs = Date.now()): string {
  if (!value) return '-'
  const ts = Date.parse(value)
  if (!Number.isFinite(ts)) return value
  const diffSec = Math.max(0, Math.floor((nowMs - ts) / 1000))
  if (diffSec < 60) return '刚刚'
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`
  return `${Math.floor(diffSec / 86400)} 天前`
}

export interface StorageConsumerDisplay {
  primary: string
  secondary?: string
  kind?: string
  raw: string
}

const replicaSetHashSuffix = /-[a-f0-9]{8,10}$/i

export function formatStorageConsumerDisplay(raw: string): StorageConsumerDisplay {
  const text = (raw || '').trim()
  if (!text) return { primary: '-', raw: '' }

  // Pattern: "ns/Kind/owner (Pod/pod-name)" or "Kind/owner (Pod/pod-name)"
  const parenMatch = text.match(/^(.+?)\s*\(([^)]+)\)$/)
  const head = (parenMatch ? parenMatch[1] : text).trim()
  const podPart = parenMatch ? parenMatch[2].trim() : ''

  const parts = head.split('/').filter(Boolean)
  let kind = ''
  let name = head
  if (parts.length >= 3) {
    kind = parts[parts.length - 2]
    name = parts[parts.length - 1]
  } else if (parts.length === 2) {
    kind = parts[0]
    name = parts[1]
  }

  let displayKind = kind
  let displayName = name
  if (kind === 'ReplicaSet' && replicaSetHashSuffix.test(name)) {
    displayName = name.replace(replicaSetHashSuffix, '')
    displayKind = 'Deployment'
  }

  const podName = podPart.replace(/^Pod\//i, '')
  return {
    primary: displayName || text,
    secondary: podName && podName !== displayName ? podName : undefined,
    kind: displayKind || undefined,
    raw: text
  }
}

export function shortStorageResourceName(value?: string, maxLen = 28): string {
  const text = (value || '').trim()
  if (!text || text.length <= maxLen) return text
  const keepHead = Math.max(10, Math.floor((maxLen - 1) * 0.6))
  const keepTail = Math.max(6, maxLen - 1 - keepHead)
  return `${text.slice(0, keepHead)}…${text.slice(-keepTail)}`
}

export function storageWorkbenchErrorMessage(error: unknown, fallback: string): string {
  if (!error || typeof error !== 'object') return fallback
  const candidate = error as {
    message?: string
    response?: { data?: { message?: string }; status?: number }
  }
  if (candidate.response?.status === 403) return '当前账号没有读取该集群存储资源的权限'
  return candidate.response?.data?.message || candidate.message || fallback
}

export function storageUnsupportedLegacyFilters(query: Record<string, unknown>): string[] {
  return ['riskCode', 'accessMode', 'volumeMode'].filter(key => Boolean(firstQueryValue(query[key])))
}

export function storageCompletionLabel(goal?:string){return ({object_created:'对象已创建（绑定与应用状态另行核验）',capacity_reconciled:'Kubernetes 报告容量达标',snapshot_ready:'存储级快照就绪',snapshot_deleted:'所选快照对象已删除',metadata_updated:'标签和注解已提交'} as Record<string,string>)[goal||'']||'尚未核实'}
export function storageStageLabel(stage?:string){return ({object_created:'对象已创建',new_pvc_created:'新 PVC 已创建',request_submitted:'请求已提交',waiting_controller:'等待控制器处理',waiting_node:'等待节点文件系统扩容',waiting_resize_status:'等待驱动状态收敛',capacity_reconciled:'容量报告已达标',snapshot_ready:'快照已就绪',snapshot_deleted:'快照对象已删除',controller_error:'控制器报告错误',resize_error:'扩容报告错误',request_changed:'申请容量发生变化'} as Record<string,string>)[stage||'']||'尚未核实'}
