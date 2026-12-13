import type { HostInspectionScheduleVO, HostInspectionTaskVO } from '@/api/hostInspection'
import type { InspectionMonitorPeriodItem } from '@/api/hostInspectionWorkflow'

export const formatReportTime = (value?: string | null) => {
  if (!value || value.startsWith('0001-')) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return new Intl.DateTimeFormat('sv-SE', { timeZone: 'Asia/Shanghai', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false }).format(date)
}

export const formatAlertDuration = (seconds?: number | null) => {
  if (seconds == null) return '—'
  const n = Math.max(0, Math.floor(seconds))
  if (n >= 86400) return `${Math.floor(n / 86400)}天 ${Math.floor(n % 86400 / 3600)}小时`
  if (n >= 3600) return `${Math.floor(n / 3600)}小时 ${Math.floor(n % 3600 / 60)}分钟`
  if (n >= 60) return `${Math.floor(n / 60)}分钟 ${n % 60}秒`
  return `${n}秒`
}

export const formatCollectMode = (mode?: string) => {
  if (mode === 'quick') return '快速巡检'
  if (mode === 'live') return '实时采集'
  return mode || '快速巡检'
}

export const formatMetricWindow = (window?: string) => {
  const map: Record<string, string> = {
    '1h': '近 1 小时',
    '24h': '近 24 小时',
    '7d': '近 7 天',
    '15d': '近 15 天',
    '30d': '近 30 天'
  }
  return (window && map[window]) || window || '近 24 小时'
}

const parseTimestampMs = (value?: string | null): number | null => {
  if (!value || value.startsWith('0001-')) return null
  const normalized = value.includes('T') ? value : value.replace(' ', 'T')
  const ms = Date.parse(normalized)
  return Number.isNaN(ms) ? null : ms
}

export const formatTaskDuration = (startedAt?: string | null, finishedAt?: string | null) => {
  const start = parseTimestampMs(startedAt)
  const end = parseTimestampMs(finishedAt)
  if (start == null || end == null || end < start) return ''
  const sec = Math.round((end - start) / 1000)
  if (sec <= 0) return '耗时 <1s'
  if (sec < 60) return `耗时 ${sec}s`
  if (sec < 3600) {
    const mins = Math.floor(sec / 60)
    const rem = sec % 60
    return rem > 0 ? `耗时 ${mins}分${rem}秒` : `耗时 ${mins}分钟`
  }
  const hours = Math.floor(sec / 3600)
  const mins = Math.floor((sec % 3600) / 60)
  return mins > 0 ? `耗时 ${hours}小时${mins}分` : `耗时 ${hours}小时`
}

export type TaskOutcomeChip = {
  tone: 'success' | 'danger' | 'warning' | 'info'
  text: string
}

export const buildTaskOutcomeChips = (
  task: Pick<HostInspectionTaskVO, 'kind' | 'status' | 'totalHosts' | 'riskHosts' | 'failedHosts' | 'unknownHosts'>
): TaskOutcomeChip[] => {
  if (task.status === 'pending' || task.status === 'running') {
    return [{ tone: 'info', text: '正在采集与评估' }]
  }
  const isSingle = task.kind === 'report' && (task.totalHosts || 1) <= 1
  if (isSingle) {
    if (task.failedHosts > 0 || ['failed', 'timeout', 'canceled'].includes(task.status)) {
      const text = task.status === 'timeout' ? '执行超时' : task.status === 'canceled' ? '已取消' : '执行失败'
      return [{ tone: 'danger', text }]
    }
    const chips: TaskOutcomeChip[] = []
    if (task.riskHosts > 0) chips.push({ tone: 'danger', text: '发现异常' })
    if (task.unknownHosts > 0) chips.push({ tone: 'warning', text: '数据不足' })
    if (!chips.length) chips.push({ tone: 'success', text: '检查正常' })
    return chips
  }

  const chips: TaskOutcomeChip[] = []
  if (task.riskHosts > 0) chips.push({ tone: 'danger', text: `${task.riskHosts} 台有异常` })
  if (task.failedHosts > 0) chips.push({ tone: 'danger', text: `${task.failedHosts} 台执行失败` })
  if (task.unknownHosts > 0) chips.push({ tone: 'warning', text: `${task.unknownHosts} 台数据不足` })
  if (!chips.length) {
    if (['failed', 'timeout', 'canceled'].includes(task.status)) {
      const text = task.status === 'timeout' ? '批次超时' : task.status === 'canceled' ? '批次已取消' : '批次执行失败'
      return [{ tone: 'danger', text }]
    }
    return [{ tone: 'success', text: `全部正常 (${task.totalHosts || 0} 台)` }]
  }
  return chips
}

const shortWeekdayMap: Record<number, string> = {
  1: '一',
  2: '二',
  3: '三',
  4: '四',
  5: '五',
  6: '六',
  0: '日'
}

export const formatScheduleCycle = (
  row: Pick<HostInspectionScheduleVO, 'scheduleType' | 'scheduleTime' | 'weekdays' | 'cronExpr' | 'timezone'>
) => {
  const tzSuffix = row.timezone && row.timezone !== 'Asia/Shanghai' ? ` (${row.timezone})` : ''
  const time = row.scheduleTime || '00:00'
  if (row.scheduleType === 'daily') {
    return `每天 ${time}${tzSuffix}`
  }
  if (row.scheduleType === 'weekly') {
    const unique = Array.from(new Set(row.weekdays || [])).filter(d => d >= 0 && d <= 6)
    const order = [1, 2, 3, 4, 5, 6, 0]
    unique.sort((a, b) => order.indexOf(a) - order.indexOf(b))
    if (unique.length === 7) return `每天 ${time}${tzSuffix}`
    if (unique.length === 5 && [1, 2, 3, 4, 5].every((d, i) => unique[i] === d)) {
      return `工作日 ${time}${tzSuffix}`
    }
    const days = unique.map(d => shortWeekdayMap[d] || String(d)).join('、') || '—'
    return `每周${days} ${time}${tzSuffix}`
  }
  return `Cron · ${row.cronExpr || '—'}${tzSuffix}`
}

export const alertStatusName = (value: string) => (({ firing: '告警中', resolved: '已恢复', closed: '已关闭', unknown: '恢复待核实' } as Record<string, string>)[value] || '待核实')
export const checkStatusName = (value: string) => (({ passed: '正常', failed: '异常', skipped: '数据不足', not_applicable: '不适用' } as Record<string, string>)[value] || '数据不足')
export const monitorCheckStatus = (item: InspectionMonitorPeriodItem) => item.checkStatus || (['disabled', 'paused', 'historical'].includes(item.ruleState) ? 'not_applicable' : item.snapshotStatus || 'skipped')
export const readableThreshold = (value?: string) => (value || '—').replace(/warning /g, '关注 ≥ ').replace(/high /g, '异常 ≥ ').replace(/MEM /g, '内存 ')
