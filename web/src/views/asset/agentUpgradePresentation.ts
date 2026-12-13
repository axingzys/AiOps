import type { AgentUpgradeBatch, AgentUpgradeItem } from '@/api/agent'

export type UpgradeFilter = 'all' | 'active' | 'attention' | 'failed' | 'skipped' | 'success'

export function upgradeBatchState(batch: AgentUpgradeBatch) {
  if (batch.running > 0) return { label: '执行中', type: 'primary' as const }
  if (batch.pending > 0) return { label: '等待执行', type: 'info' as const }
  if (batch.failed > 0) return { label: '已结束 · 有失败', type: 'danger' as const }
  if (batch.skipped === batch.total && batch.total > 0) return { label: '未执行升级', type: 'warning' as const }
  if (batch.skipped > 0) return { label: '已结束 · 有跳过', type: 'warning' as const }
  if (batch.total > 0 && batch.success === batch.total) return { label: '全部成功', type: 'success' as const }
  return { label: '暂无执行结果', type: 'info' as const }
}

export const isUpgradeActive = (batch: AgentUpgradeBatch) => batch.pending + batch.running > 0
export const processedUpgrades = (batch: AgentUpgradeBatch) => batch.success + batch.failed + batch.skipped
export const upgradePercentage = (batch: AgentUpgradeBatch) => batch.total > 0
  ? Math.min(100, Math.round(processedUpgrades(batch) * 100 / batch.total)) : 0

export function upgradeBatchOverview(batch: AgentUpgradeBatch) {
  const { label, type } = upgradeBatchState(batch)
  if (isUpgradeActive(batch)) {
    return { kind: 'active', label, resultLabel: '已处理', count: processedUpgrades(batch) }
  }
  if (type === 'success') return { kind: 'success', label, resultLabel: '', count: batch.success }
  if (type === 'warning' && batch.skipped === batch.total) {
    return { kind: 'skipped', label, resultLabel: '跳过', count: batch.skipped }
  }
  if (type === 'danger' || type === 'warning') {
    return { kind: 'finished', label: '已结束', resultLabel: '成功', count: batch.success }
  }
  return { kind: 'empty', label, resultLabel: '', count: 0 }
}

export const upgradeItemStates = {
  pending: { label: '等待执行', type: 'info' },
  running: { label: '执行中', type: 'primary' },
  success: { label: '成功', type: 'success' },
  failed: { label: '失败', type: 'danger' },
  skipped: { label: '跳过', type: 'warning' },
} as const

export function upgradeStageText(stage: string) {
  return ({
    queued: '等待预检', precheck: '连通性预检', upgrading: '升级安装',
    windows_prepare: '准备安装包', windows_apply: '切换 Windows 服务', windows_reconcile: '核对 Windows 服务',
    waiting_report: '等待版本上报', completed: '已完成', interrupted: '执行中断'
  } as Record<string, string>)[stage] || stage || '等待阶段信息'
}

export function defaultUpgradeFilter(batch?: AgentUpgradeBatch | null): UpgradeFilter {
  if (batch?.failed || batch?.skipped) return 'attention'
  if (batch && isUpgradeActive(batch)) return 'active'
  return 'all'
}

export function filterUpgradeItems(items: AgentUpgradeItem[], filter: UpgradeFilter) {
  const priority = { failed: 0, skipped: 1, running: 2, pending: 3, success: 4 }
  return items.filter(item => filter === 'all' || (filter === 'active'
    ? item.status === 'pending' || item.status === 'running'
    : filter === 'attention' ? item.status === 'failed' || item.status === 'skipped'
    : item.status === filter)).sort((a, b) => priority[a.status] - priority[b.status] || a.id - b.id)
}

export function upgradeMessageSummary(item: AgentUpgradeItem) {
  if (item.status === 'success' && item.message === '升级成功，目标版本已上报') return '目标版本已上报'
  if (item.status === 'failed' && /CouldNotStartService|Cannot start service/i.test(item.message)) {
    return 'Windows 服务启动失败'
  }
  return item.message.split(/\r?\n|#< CLIXML/i, 1)[0].replace(/[,，]?\s*stderr:\s*$/i, '').trim()
    || (item.message ? '查看原始说明' : '—')
}

export function upgradeResultText(batch: AgentUpgradeBatch) {
  return [batch.pending ? `等待 ${batch.pending}` : '', batch.running ? `执行中 ${batch.running}` : '',
    `成功 ${batch.success}`, batch.failed ? `失败 ${batch.failed}` : '', batch.skipped ? `跳过 ${batch.skipped}` : ''].filter(Boolean).join(' · ')
}

export function upgradeDateTime(value?: string) {
  if (!value) return '—'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '—' : date.toLocaleString('zh-CN', { hour12: false }).replace(/\//g, '-')
}
