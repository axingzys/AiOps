import type { LoggingContextQueryParams, LoggingLogLine } from '@/api/kubernetes'
import { parseLoggingWorkbenchContext } from './loggingWorkbenchModel'

export function maximumLoggingRangeSeconds(value?: number): number {
  return Number.isFinite(value) && value! > 0 && value! <= 86400 ? value! : 21600
}

/** Freeze the executed window, even when the original form used "last 15m". */
export function contextFromExecutedQuery(query: LoggingContextQueryParams) {
  return parseLoggingWorkbenchContext({ ...query, range: 'custom' })
}

export function containerInvestigation(query: LoggingContextQueryParams, line: LoggingLogLine, maxRangeSeconds?: number) {
  const timestamp = Date.parse(line.timestamp)
  if (!line.pod || !line.container || !Number.isFinite(timestamp)) return undefined
  const halfWindow = Math.min(300, maximumLoggingRangeSeconds(maxRangeSeconds) / 2) * 1000
  return contextFromExecutedQuery({
    ...query,
    scope: 'container', namespace: line.namespace || query.namespace,
    pod: line.pod, container: line.container, workloadKind: undefined, workloadName: undefined,
    pods: undefined, containers: undefined, workloadNames: undefined,
    keyword: undefined, keywords: [], keywordMode: 'contains', keywordMatch: 'all', ignoreCase: false,
    level: undefined, filters: [], cursor: undefined,
    start: new Date(timestamp - halfWindow).toISOString(), end: new Date(timestamp + halfWindow).toISOString(),
  })
}

export interface LoggingCatchupRange { start: string; end: string; clippedStart: string; exceedsLimit: boolean; maxRangeSeconds: number }
export function loggingCatchupRange(stoppedAt: string, maxRangeSeconds?: number, now = Date.now()): LoggingCatchupRange | undefined {
  const start = Date.parse(stoppedAt)
  if (!Number.isFinite(start) || !Number.isFinite(now)) return undefined
  const end = Math.max(now, start + 1)
  const seconds = maximumLoggingRangeSeconds(maxRangeSeconds)
  return {
    start: new Date(start).toISOString(), end: new Date(end).toISOString(),
    clippedStart: new Date(Math.max(start, end - seconds * 1000)).toISOString(),
    exceedsLimit: end - start > seconds * 1000, maxRangeSeconds: seconds,
  }
}

export function tailCloseReason(reason?: string): string {
  return ({
    expired: '实时会话已到期，接收已停止。', idle_timeout: '长时间没有新日志，接收已停止。',
    client_closed: '实时会话已关闭，接收已停止。', connection_changed: '日志连接配置已变更，接收已停止。',
    overflow: '日志量超过单次跟随上限，接收已停止。', permission_revoked: '日志查询权限已撤销。',
  } as Record<string, string>)[reason || ''] || '实时连接已结束，接收已停止。'
}

export function tailAccessRevoked(detail: { reason?: string; errorCode?: string; code?: string | number }) {
  return detail.reason === 'permission_revoked' || [401, 403].includes(Number(detail.code)) ||
    /(?:ACCESS_DENIED|PERMISSION_DENIED|PERMISSION_REVOKED|FORBIDDEN|UNAUTHORIZED)/.test(detail.errorCode || '')
}
