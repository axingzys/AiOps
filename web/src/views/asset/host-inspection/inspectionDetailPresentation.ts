export interface InspectionAssessment {
  status?: string
  riskLevel?: string
  dataSourceStatus?: string
  confidenceLevel?: string
  findingTotal?: number
  criticalCount?: number
  highCount?: number
  warningCount?: number
}

export const isInspectionActive = (status?: string) => status === 'pending' || status === 'running'
export const isInspectionTerminal = (status?: string) => ['success', 'partial_failed', 'failed', 'timeout', 'canceled', 'skipped'].includes(status || '')
export const hasInspectionResult = (row?: InspectionAssessment | null) => ['success', 'partial_failed'].includes(row?.status || '')
export function hasInspectionRisk(row?: InspectionAssessment | null) {
  if (!hasInspectionResult(row)) return false
  const counts = [row?.criticalCount, row?.highCount, row?.warningCount]
  if (counts.some(count => typeof count === 'number')) return counts.some(count => Number(count) > 0)
  return ['medium', 'high', 'critical'].includes(row?.riskLevel || '')
}
export const hasInspectionFailure = (row: InspectionAssessment) => ['failed', 'timeout'].includes(row.status || '')

export function inspectionDataState(row?: InspectionAssessment | null): 'pending' | 'insufficient' | 'complete' | 'unknown' {
  if (isInspectionActive(row?.status)) return 'pending'
  if (!hasInspectionResult(row)) return 'unknown'
  if (row?.status === 'partial_failed' || (row?.dataSourceStatus && row.dataSourceStatus !== 'ok') ||
    (row?.confidenceLevel && row.confidenceLevel !== 'high')) return 'insufficient'
  if (row?.dataSourceStatus === 'ok' && row?.confidenceLevel === 'high') return 'complete'
  return 'unknown'
}

export function inspectionDataText(row?: InspectionAssessment | null) {
  return { pending: '采集中', insufficient: '数据不足', complete: '数据充分', unknown: '完整度未知' }[inspectionDataState(row)]
}

export const canShowInspectionRisk = (row?: InspectionAssessment | null) =>
  hasInspectionRisk(row) || (hasInspectionResult(row) && inspectionDataState(row) === 'complete' && row?.riskLevel === 'low')

export function inspectionStatusText(status?: string) {
  return ({ pending: '等待执行', running: '执行中', success: '执行完成', partial_failed: '部分完成', failed: '执行失败', timeout: '执行超时', canceled: '已取消', skipped: '已跳过' } as Record<string, string>)[status || ''] || status || '未知'
}

export function inspectionStatusType(status?: string): 'success' | 'warning' | 'danger' | 'info' {
  if (status === 'success') return 'success'
  if (status === 'partial_failed') return 'warning'
  if (status === 'failed' || status === 'timeout') return 'danger'
  return 'info'
}

export function inspectionProgress(batch: { totalHosts?: number; successCount?: number; failedCount?: number; skippedCount?: number; items?: InspectionAssessment[] } | null) {
  const total = Math.max(0, Number(batch?.totalHosts) || 0)
  // Item states are authoritative when all items are present (including partial and skipped results).
  const done = batch?.items?.length === total && total > 0
    ? batch.items.filter(item => isInspectionTerminal(item.status)).length
    : (batch?.successCount || 0) + (batch?.failedCount || 0)
  return { total, done: Math.min(total, Math.max(0, done)), percent: total ? Math.min(100, Math.round(done / total * 100)) : 0 }
}
