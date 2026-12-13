import type { LoggingContextQueryParams, LoggingLogLine } from '@/api/kubernetes'

export interface LoadedLoggingSnapshot {
  clusterId: number
  queryId: string
  query: LoggingContextQueryParams
  lines: readonly LoggingLogLine[]
  truncated: boolean
}

/** Serialize exactly the loaded records, including legitimate repeated entries. */
export function formatLoadedLogExport(
  snapshot: LoadedLoggingSnapshot,
  format: 'text' | 'json',
  exportedAt = new Date().toISOString(),
) {
  const { cursor: _cursor, ...query } = snapshot.query
  const metadata = {
    source: 'loaded',
    exportedAt,
    clusterId: snapshot.clusterId,
    queryId: snapshot.queryId,
    loadedLines: snapshot.lines.length,
    truncated: snapshot.truncated,
    query,
  }
  if (format === 'json') {
    return {
      content: JSON.stringify({ metadata, lines: snapshot.lines }, null, 2) + '\n',
      mimeType: 'application/json;charset=utf-8',
      extension: 'json',
    }
  }
  const header = [
    '# OpsHub 已加载日志快照',
    `# 导出时间: ${exportedAt}`,
    `# 集群: ${snapshot.clusterId} / 查询: ${snapshot.queryId}`,
    `# 查询范围: ${query.start} — ${query.end}`,
    `# 已加载: ${snapshot.lines.length} 行${snapshot.truncated ? '；查询范围内仍有未加载日志' : ''}`,
    '',
  ].join('\n')
  const lines = snapshot.lines.map(line => {
    const source = [line.namespace, line.pod, line.container].filter(Boolean).join('/')
    return `${line.timestamp}${source ? ` ${source}` : ''} ${line.message}`
  })
  return {
    content: header + lines.join('\n') + '\n',
    mimeType: 'text/plain;charset=utf-8',
    extension: 'txt',
  }
}
