import type { LoggingHistoryItem, LoggingSavedQueryItem } from '@/api/kubernetes'
import { loggingFieldFilterLabel } from './loggingFieldFilters'
import { contextFromLoggingHistory, parseLoggingWorkbenchContext, loggingResourceSummary, type LoggingWorkbenchContext, type LoggingRange } from './loggingWorkbenchModel'

const rangeLabels: Record<LoggingRange, string> = {
  '5m': '最近 5 分钟', '15m': '最近 15 分钟', '1h': '最近 1 小时', '6h': '最近 6 小时', custom: '固定时间范围',
}

export function contextFromSavedLoggingQuery(item: LoggingSavedQueryItem): LoggingWorkbenchContext {
  const range = item.relativeRange && item.relativeRange in rangeLabels ? item.relativeRange : '15m'
  return parseLoggingWorkbenchContext({
    ...item.context, range,
    start: range === 'custom' ? item.context.start : '',
    end: range === 'custom' ? item.context.end : '',
  })
}

export function loggingRangeDescription(context: LoggingWorkbenchContext): string {
  if (context.range !== 'custom') return `${rangeLabels[context.range]}（执行时计算）`
  return `${formatLoggingLibraryTime(context.start)} — ${formatLoggingLibraryTime(context.end)}`
}

export function formatLoggingLibraryTime(value?: string): string {
  if (!value) return '未记录时间'
  const date = new Date(value)
  return Number.isFinite(date.getTime()) ? date.toLocaleString('zh-CN', { hour12: false }) : '时间无效'
}

export function loggingQueryCriteria(context?: LoggingWorkbenchContext): string[] {
  if (!context) return []
  const result: string[] = []
  if (context.level && context.level !== 'all') result.push(`级别：${context.level.toUpperCase()}`)
  const keywords = [context.keyword, ...context.keywords].filter(Boolean)
  if (keywords.length) {
    const mode = context.keywordMode === 'exclude' ? '排除' : context.keywordMode === 'regex' ? '正则' : '包含'
    result.push(`${mode}：${keywords.join(context.keywordMatch === 'any' ? ' OR ' : ' AND ')}${context.ignoreCase ? '（忽略大小写）' : ''}`)
  }
  result.push(...context.filters.map(loggingFieldFilterLabel))
  return result
}

export function loggingLibraryTarget(item: Pick<LoggingSavedQueryItem, 'namespace' | 'workloadName' | 'pod' | 'container'> & { context?: LoggingSavedQueryItem['context']; request?: Record<string, any>; pods?: string[]; containers?: string[]; workloadNames?: string[] }): string {
  const context = item.context || item.request || item
  return [item.namespace, loggingResourceSummary(context)].filter(Boolean).join(' / ')
}

export function loggingHistoryAction(action: string): string {
  return ({ query: '查询', 'context-query': '日志查询', 'context-around': '查看上下文', context_around: '查看上下文',
    'query-range': '查询', tail_close: '跟随结束', saved_query: '收藏查询', tail: '实时跟随', export: '导出', share: '分享',
  } as Record<string, string>)[action] || '日志操作'
}

export function loggingHistoryDescription(item: LoggingHistoryItem) {
  const context = contextFromLoggingHistory(item)
  return { context, criteria: loggingQueryCriteria(context), range: context ? loggingRangeDescription(context) : '该记录不包含可恢复的查询条件' }
}
