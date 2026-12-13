import type { StorageBackendInfo, StorageFinding, StorageSeverity, StorageVolumeCardItem } from '@/api/kubernetes'

export type ElementTagType = 'success' | 'warning' | 'danger' | 'info' | 'primary'
export type StorageUsageLike = Pick<StorageVolumeCardItem, 'usage' | 'usageSource' | 'usageUnavailableReason' | 'backendType' | 'backendSummary' | 'usedBytes' | 'usagePercent'>
export interface StoragePVLifecycleLike {
  phase?: string
  reclaimPolicy?: string
  relationStatus?: string
  backend?: StorageBackendInfo
}

export const storageFindingLabel = (code?: string) => {
  const map: Record<string, string> = {
    pvc_lost: 'PVC Lost',
    pv_failed: 'PV Failed',
    pvc_pending_timeout: 'Pending 超时',
    pvc_pending_with_consumer: 'Pending 有消费者',
    waiting_first_consumer: '等待消费者',
    wait_first_consumer_with_node_name: 'nodeName 绕过调度',
    pv_released: 'PV Released',
    retain_released: 'Retain Released',
    retain_bound: 'Retain',
    claim_uid_mismatch: 'UID 不匹配',
    pv_not_found: 'PV 不存在',
    storage_class_not_found: 'SC 不存在',
    block_volume: 'Block',
    access_mode_rwop: 'RWOP',
    unmounted: '未挂载',
    usage_high: '用量高',
    pvc_resize_pending: '扩容中',
    pvc_filesystem_resize_pending: '文件系统扩容待完成',
    pvc_resize_failed: '扩容失败',
    storage_class_expansion_disabled: '扩容未启用',
    host_path_volume: 'HostPath',
    usage_metrics_missing: '指标缺失',
    usage_metrics_partial: '指标部分采集',
    usage_metrics_error: '指标采集异常',
    multiple_default_storage_classes: '多默认类',
    no_default_storage_class: '无默认类'
  }
  return map[code || ''] || code || ''
}

export const levelToStorageSeverity = (level?: string): StorageSeverity => {
  if (level === 'danger') return 'error'
  if (level === 'warning') return 'warning'
  return 'info'
}

export const storageFindingTagType = (severity?: string): ElementTagType => {
  if (severity === 'error') return 'danger'
  if (severity === 'warning') return 'warning'
  return 'info'
}

export const storageSeverityText = (severity?: string) => {
  if (severity === 'error') return '异常'
  if (severity === 'warning') return '风险'
  return '提示'
}

export const storageUsageStatus = (row: StorageUsageLike): string | undefined =>
  row.usage?.status || (row.usageSource === 'none' ? 'not_collected' : undefined)

export const storageUsageText = (status?: string, percent?: number) => {
  if (status === 'collected') return percent === 0 || percent ? `${percent.toFixed(0)}%` : '已采集'
  if (status === 'partial') return '部分采集'
  if (status === 'error') return '采集异常'
  if (status === 'not_supported') return '不支持'
  return '未采集'
}

export const storageUsageTagType = (status?: string): ElementTagType => {
  if (status === 'collected') return 'success'
  if (status === 'partial') return 'warning'
  if (status === 'error') return 'danger'
  return 'info'
}

export const storageUsagePercent = (row: StorageUsageLike) => {
  if (storageUsageStatus(row) !== 'collected') return undefined
  const percent = row.usage?.usagePercent ?? row.usagePercent
  return typeof percent === 'number' ? Math.max(0, Math.min(100, Math.round(percent))) : undefined
}

export const storageUsageUsedText = (row: StorageUsageLike) => {
  const used = row.usage?.usedBytes ?? row.usedBytes
  return used && used > 0 ? `used ${formatStorageBytes(used)}` : ''
}

export const friendlyStorageUsageSource = (source: string) => {
  if (source.startsWith('prometheus:kubelet_volume_stats')) return 'Prometheus kubelet'
  if (source === 'prometheus') return 'Prometheus'
  return source
}

export const isSharedBackendUsage = (row: StorageUsageLike) => {
  if (row.usage?.sharedBackend || row.usage?.scope === 'backend') return true
  const backendType = (row.backendType || '').toLowerCase()
  const summary = (row.backendSummary || '').toLowerCase()
  return backendType.includes('nfs') || summary.includes('nfs') || summary.includes('shared')
}

export const storageUsageSourceLabel = (row: StorageUsageLike) => {
  const status = storageUsageStatus(row)
  if (status === 'collected' || status === 'partial') {
    const source = row.usage?.source || row.usageSource
    if (isSharedBackendUsage(row) && source && source !== 'none') return `共享后端指标 · ${friendlyStorageUsageSource(source)}`
    return source && source !== 'none' ? `来源 ${friendlyStorageUsageSource(source)}` : '指标来源未知'
  }
  if (status === 'error') return row.usage?.reason || row.usageUnavailableReason || '查询异常'
  if (status === 'not_supported') return row.usage?.reason || row.usageUnavailableReason || '不支持采集'
  return row.usage?.reason || row.usageUnavailableReason || '未采集运行时用量'
}

export const formatStorageBytes = (bytes?: number | string | null) => {
  if (bytes === undefined || bytes === null) return '-'
  if (typeof bytes === 'string') {
 if(!/^\d+$/.test(bytes))return '-';const value=BigInt(bytes),units=['B','KiB','MiB','GiB','TiB','PiB','EiB'];let index=0,divisor=1n;while(value/divisor>=1024n&&index<units.length-1){divisor*=1024n;index++};const tenths=(value*10n+divisor/2n)/divisor;return `${tenths>=100n?((tenths+5n)/10n).toString():`${tenths/10n}.${tenths%10n}`} ${units[index]}`
 }
  if (bytes <= 0) return '0 B'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']
  let value = bytes
  let unitIndex = 0
  while (value >= 1024 && unitIndex < units.length - 1) {
    value /= 1024
    unitIndex++
  }
  return `${value >= 10 ? value.toFixed(0) : value.toFixed(1)} ${units[unitIndex]}`
}

export const storagePhaseTagType = (phase?: string): ElementTagType => {
  const map: Record<string, ElementTagType> = {
    Available: 'success',
    Bound: 'success',
    Pending: 'warning',
    Released: 'warning',
    Lost: 'danger',
    Failed: 'danger'
  }
  return map[phase || ''] || 'info'
}

export const storageRelationText = (status?: string) => {
  const map: Record<string, string> = {
    bound: '正常绑定',
    pending: '等待绑定',
    pv_denied: 'PV 关系降级',
    pv_not_found: 'PV 不存在',
    claim_uid_mismatch: 'UID 不匹配',
    storage_class_denied: 'SC 关系降级',
    storage_class_not_found: 'SC 不存在'
  }
  return map[status || ''] || status || '-'
}

export const storageRelationTagType = (status?: string): ElementTagType => {
  if (status === 'bound') return 'success'
  if (status?.includes('mismatch') || status?.includes('not_found')) return 'warning'
  if (status?.includes('denied')) return 'info'
  return 'warning'
}

export const storageStatusText = (status?: string) => {
  const map: Record<string, string> = {
    ok: '正常',
    collected: '已采集',
    partial: '部分采集',
    not_configured: '未配置',
    not_collected: '未采集',
    not_supported: '不支持',
    missing: '缺失',
    denied: '无权限',
    error: '异常',
    unknown: '未知'
  }
  return map[status || 'unknown'] || status || '未知'
}

export const storageStatusTagType = (status?: string): ElementTagType => {
  if (status === 'ok' || status === 'collected') return 'success'
  if (status === 'partial' || status === 'missing' || status === 'not_configured') return 'warning'
  if (status === 'denied' || status === 'error') return 'danger'
  return 'info'
}

export const storagePermissionText = (status?: string) => {
  if (status === 'allowed') return '可读取'
  if (status === 'denied') return '无权限'
  return '未知'
}

export const storagePermissionTagType = (status?: string): ElementTagType => {
  if (status === 'allowed') return 'success'
  if (status === 'denied') return 'danger'
  return 'info'
}

export const storageLifecycleSuggestion = (item: StoragePVLifecycleLike) => {
  if (item.relationStatus === 'claim_uid_mismatch') return '先核对 claimRef UID，确认业务数据后手动处理。'
  if (item.phase === 'Failed') return '检查存储后端和 provisioner 日志。'
  if (item.phase === 'Released' && item.reclaimPolicy === 'Retain') return 'Retain PV 不建议直接删除。'
  if (item.phase === 'Released') return '确认业务数据后手动处理。'
  if ((item.backend?.type || '').toLowerCase() === 'unknown') return '后端未知，先查看 PV YAML。'
  return '只读查看，按集群变更流程处理。'
}

export const normalizeStorageFindings = (findings?: StorageFinding[], riskReasons?: StorageFinding[]) => findings || riskReasons || []

export const formatStorageEvidence = (value: unknown) => JSON.stringify(sanitizeStorageEvidence(value), null, 2)

export const sanitizeStorageEvidence = (value: unknown): unknown => {
  if (Array.isArray(value)) return value.map(item => sanitizeStorageEvidence(item))
  if (value && typeof value === 'object') {
    const result: Record<string, unknown> = {}
    Object.entries(value as Record<string, unknown>).forEach(([key, item]) => {
      result[key] = isSensitiveStorageEvidenceKey(key) ? '已脱敏' : sanitizeStorageEvidence(item)
    })
    return result
  }
  return value
}

export const isSensitiveStorageEvidenceKey = (key: string) => {
  const lower = key.toLowerCase()
  return ['secret', 'password', 'passwd', 'token', 'credential', 'accesskey', 'secretkey', 'privatekey', 'volumehandle', 'hostpath', 'localpath', 'nodepath'].some(part => lower.includes(part))
}
