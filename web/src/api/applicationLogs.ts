import request from '@/utils/request'

export interface ApplicationLogSource {
	controlRevision?: number; appliedControlRevision?: number; runtimeState?: string; runtimeSeenAt?: string; controlError?: string; collectorWarning?: string
	format?: string; backfilling?: boolean; pendingBatches?: number; unreadBytes?: number; oldestPendingAt?: string
  id: number; hostId: number; name: string; application: string; directory: string; files: string[]; enabled: boolean; collectorMode: string; appliedRevision?: string; activeFiles?: number; pendingBytes?: number; uploadedLines?: number
  enabledAt?: string; lastHeartbeatAt?: string; lastIngestedAt?: string; recordingStartedAt?: string
  collectorError?: string; lastPushError?: string; createdAt?: string
}
export interface ApplicationLogItem { source: ApplicationLogSource; hostName: string; hostIp: string; health: string; controlStatus?: string; ruleCount: number; firingCount: number; canEdit: boolean }
export interface ApplicationLogLine { timestamp: string; level: string; message: string; labels: Record<string, string> }
export interface ApplicationLogRule {
	templateId?: number; templateKey?: string; templateRevision?: number
  id?: number; sourceId?: number; name: string; level: string; pattern: string; regex: boolean; exclude: string
  windowSeconds: number; threshold: number; triggerCount: number; recoverThreshold: number; recoverCount: number
  severity: string; channelIds: number[]; repeatSeconds: number; manualRecovery: boolean; enabled: boolean; revision: number
  status?: string; currentCount?: number | null; lastEvaluatedAt?: string; lastError?: string; enabledAt?: string
}
export interface ApplicationLogIncident {
  id: number; ruleId: number; ruleName: string; application: string; severity: string; status: string; condition: string
  triggerCount: number; recoveryCount?: number; startedAt: string; lastMatchedAt: string; endedAt?: string; recoveredAt?: string
  closedAt?: string; closeReason?: string; samples: ApplicationLogLine[]
}
export interface ApplicationLogQuery { start: string; end: string; level?: string; pattern?: string; regex?: boolean; exclude?: string; limit?: number; contextAt?: string; historical?: boolean }
export interface ApplicationLogQueryResult { lines: ApplicationLogLine[]; truncated: boolean; start: string; end: string; health: string }
const root = '/api/v1/plugins/monitor/application-logs'
export const listApplicationLogSources = (options?: { skipErrorMessage?: boolean }) => request.get<{ list: ApplicationLogItem[]; total: number }>(root, options)
export const getApplicationLogOptions = (options?: { skipErrorMessage?: boolean }) => request.get<{ hosts: { id: number; name: string; ip: string; agentVersion?: string }[]; channels: { id: number; name: string; channelType: string }[]; rawRetentionDays: number; eventRetentionDays: number }>(`${root}/options`, options)
export const getApplicationLogSource = (id: number) => request.get<{ source: ApplicationLogSource; health: string; controlStatus?: string; rules: ApplicationLogRule[] }>(`${root}/${id}`)
export const saveApplicationLogSource = (value: Partial<ApplicationLogSource> & { discoveryId?: string }) => value.id ? request.put(`${root}/${value.id}`, value) : request.post(`${root}`, value)
export const deleteApplicationLogSource = (id: number) => request.delete(`${root}/${id}`)
export const saveApplicationLogRule = (id: number, value: ApplicationLogRule) => value.id ? request.put(`${root}/${id}/rules/${value.id}`, value) : request.post(`${root}/${id}/rules`, value)
export const deleteApplicationLogRule = (id: number, ruleId: number) => request.delete(`${root}/${id}/rules/${ruleId}`)
export const previewApplicationLogRule = (id: number, value: ApplicationLogRule) => request.post<{ count: number; lines: ApplicationLogLine[]; condition: string; collectorHealth: string }>(`${root}/${id}/preview`, value)
export const queryApplicationLogs = (id: number, value: ApplicationLogQuery) => request.post<ApplicationLogQueryResult>(`${root}/${id}/query`, value)
export const getApplicationLogIncidents = (id: number, page: number) => request.get<{ list: ApplicationLogIncident[]; total: number }>(`${root}/${id}/incidents`, { params: { page } })
export const closeApplicationLogIncident = (id: number, incidentId: number) => request.post(`${root}/${id}/incidents/${incidentId}/close`)
export const getApplicationLogCollector = (id: number) => request.post<Blob>(`${root}/${id}/collector-bundle`, { baseUrl: window.location.origin }, { responseType: 'blob' })
export const applicationLogCondition = (r: ApplicationLogRule) => [r.level, r.pattern ? `${r.regex ? '匹配' : '包含'} ${r.pattern}` : '', r.exclude ? `排除 ${r.exclude}` : '', `${r.windowSeconds / 60} 分钟内 ≥ ${r.threshold} 次，连续 ${r.triggerCount} 次`, r.manualRecovery ? '人工确认关闭' : `恢复 ≤ ${r.recoverThreshold} 次，连续 ${r.recoverCount} 次`].filter(Boolean).join('；')

export interface ApplicationLogTemplate { id?: number; ownerId?: number; name: string; profile: string; revision: number; rules: { key: string; rule: ApplicationLogRule }[] }
export interface ApplicationLogDiscoveredSource { application: string; directory: string; profile: string; files: { name: string; size: number; modifiedAt: string }[]; error?: string; existingId?: number }
export interface ApplicationLogDiscovery { id: string; hostId: number; status: string; expiresAt: string; result?: { candidates: ApplicationLogDiscoveredSource[]; scannedAt: string; error?: string } }
export interface ApplicationLogBulkResult { application: string; sourceId?: number; status: string; message: string }
export const startApplicationLogDiscovery = (body: { hostId: number; root: string; servicePattern: string; logSubdir: string }) => request.post<any, ApplicationLogDiscovery>(`${root}/discoveries`, body)
export const getApplicationLogDiscovery = (id: string) => request.get<any, ApplicationLogDiscovery>(`${root}/discoveries/${id}`)
export const bulkCreateApplicationLogs = (body: { discoveryId: string; selections: { application: string; files: string[] }[]; templateIds: Record<string, number>; channelIds: number[]; enabled: boolean }) => request.post<any, { list: ApplicationLogBulkResult[] }>(`${root}/bulk`, body, { timeout: 120000 })
export const getApplicationLogTemplates = () => request.get<any, { list: ApplicationLogTemplate[] }>(`${root}/templates`)
export const saveApplicationLogTemplate = (body: ApplicationLogTemplate) => body.id ? request.put<any, ApplicationLogTemplate>(`${root}/templates/${body.id}`, body) : request.post<any, ApplicationLogTemplate>(`${root}/templates`, body)
export const syncApplicationLogTemplate = (id: number, sourceIds: number[], channelIds: number[]) => request.post<any, { list: ApplicationLogBulkResult[] }>(`${root}/templates/${id}/sync`, { sourceIds, channelIds }, { timeout: 120000 })

export type ApplicationLogControlAction = 'start' | 'pause' | 'delete'
export interface ApplicationLogControlResult { sourceId: number; application: string; status: 'updated' | 'deleted' | 'skipped' | 'failed'; message: string; controlStatus?: string }
export const setApplicationLogSourceState = (id: number, enabled: boolean) => request.post<any, { source: ApplicationLogSource; changed: boolean; controlStatus: string }>(`${root}/${id}/state`, { enabled })
export const bulkControlApplicationLogs = (sourceIds: number[], action: ApplicationLogControlAction) => request.post<any, { list: ApplicationLogControlResult[] }>(`${root}/bulk-control`, { sourceIds, action }, { timeout: 120000 })

export interface ApplicationLogBackfill {
  id: number; sourceId: number; file: string; startAt: string; endAt: string
  status: 'queued' | 'running' | 'paused' | 'completed' | 'failed' | 'cancelled'
  snapshotBytes: number; offset: number; imported: number; skipped: number
  lastError?: string; createdAt: string; updatedAt: string
}
export type ApplicationLogBackfillAction = 'pause' | 'resume' | 'cancel'
export const listApplicationLogBackfills = (id: number) =>
  request.get<{ list: ApplicationLogBackfill[]; minimumTime: string }>(`${root}/${id}/backfills`)
export const startApplicationLogBackfill = (id: number, data: { file: string; startAt: string; endAt: string }) =>
  request.post<any, ApplicationLogBackfill>(`${root}/${id}/backfills`, data)
export const setApplicationLogBackfillState = (id: number, backfillId: number, action: ApplicationLogBackfillAction) =>
  request.post<any, ApplicationLogBackfill>(`${root}/${id}/backfills/${backfillId}/state`, { action })
