export interface AgentProgressStatusLike {
  healthStatus?: string
  installProgress?: number
  installStageText?: string
  statusText?: string
}

export const getCollectStatusDisplayText = (status?: string) => {
  switch (status) {
    case 'online':
      return '采集在线'
    case 'offline':
      return '采集离线'
    case 'not_configured':
      return '未配置采集'
    default:
      return '采集未知'
  }
}

export const getSecondaryCollectStatusDisplayText = (hostStatus?: number, collectStatus?: string) => {
  const normalizedHostStatus = hostStatus === 1 ? 'online' : hostStatus === 0 ? 'offline' : 'unknown'
  const normalizedCollectStatus = collectStatus === 'online' || collectStatus === 'offline'
    ? collectStatus
    : collectStatus === 'not_configured'
      ? 'not_configured'
      : 'unknown'

  if (normalizedHostStatus === normalizedCollectStatus) {
    return ''
  }
  return getCollectStatusDisplayText(collectStatus)
}

export const getAgentProgressStageDisplayText = (row: AgentProgressStatusLike) => {
  const progress = Number(row.installProgress || 0)
  if (row.healthStatus === 'collecting') {
    return progress >= 100 ? '等待首次采集' : '采集中'
  }

  const stageText = String(row.installStageText || '').trim()
  const statusText = String(row.statusText || '').trim()
  if (stageText && stageText === statusText) {
    return ''
  }
  return stageText || '-'
}
