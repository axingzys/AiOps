import request from '@/utils/request'

export type FileBackupMode = 'managed' | 'monitor_only'
export type FileBackupSourceType = 'local_path' | 'terminal_recordings' | 'desktop_recordings' | 'ssh_host'
export type FileBackupScheduleType = 'interval_days' | 'cron'
export type FileBackupDestinationType = 'local' | 'nfs' | 'external'
export type FileBackupChecksumMode = 'none' | 'sha256'
export type FileBackupRunStatus = 'running' | 'success' | 'failed'
export type FileBackupAlertStatus = 'firing' | 'resolved'
export type FileBackupScanStatus = 'success' | 'failed' | 'partial'
export type FileBackupArtifactStatus = 'ok' | 'missing' | 'too_small' | 'stale' | 'partial' | 'scan_failed'

export interface FileBackupSourceConfig {
  type?: FileBackupSourceType
  assetHostId?: number
  host?: string
  port?: number
  username?: string
  credentialId?: number
  paths?: string[]
  scanMode?: 'sftp'
  scanTimeoutSeconds?: number
  maxScanDepth?: number
  maxScanFiles?: number
  followSymlink?: boolean
  strictHostKeyCheck?: boolean
  hostKeyFingerprint?: string
}

export interface FileBackupRuleConfig {
  include?: string[]
  exclude?: string[]
  minFileCount?: number
  minFileBytes?: number
  minTotalBytes?: number
  stabilitySeconds?: number
  pathMode?: 'all_paths' | 'any_path' | 'per_path'
  requireNewArtifact?: boolean
  sampleLimit?: number
}

export interface FileBackupPolicy {
  id?: number
  name: string
  enabled: boolean
  mode: FileBackupMode
  sourceType: FileBackupSourceType
  sourcePaths: string[]
  includeGlobs: string[]
  excludeGlobs: string[]
  scheduleType: FileBackupScheduleType
  schedule?: string
  intervalDays: number
  anchorTime: string
  graceMinutes: number
  stabilitySeconds: number
  destinationType: FileBackupDestinationType
  destinationPath: string
  retentionDays: number
  minFileCount: number
  minTotalBytes: number
  checksumMode: FileBackupChecksumMode
  channelIds: number[]
  sourceConfig?: FileBackupSourceConfig
  ruleConfig?: FileBackupRuleConfig
  nextRunAt?: string
  lastRunAt?: string
  lastSuccessAt?: string
  lastScanAt?: string
  lastSeenFingerprint?: string
  lastSeenLatestModTime?: string
  lastStatus?: string
  lastMessage?: string
  createdAt?: string
  updatedAt?: string
}

export interface FileBackupRun {
  id: number
  policyId: number
  policyName: string
  triggerType: 'manual' | 'schedule'
  status: FileBackupRunStatus
  artifactUri?: string
  artifactName?: string
  fileCount: number
  totalBytes: number
  checksumSha256?: string
  scanStatus?: FileBackupScanStatus
  backupStatus?: FileBackupArtifactStatus
  reasonCode?: string
  latestModTime?: string
  verifyStatus?: 'pending' | 'success' | 'failed' | 'skipped'
  verifyMessage?: string
  cleanupCount?: number
  cleanupBytes?: number
  startedAt: string
  finishedAt?: string
  durationMs: number
  errorMessage?: string
}

export interface FileBackupAlertState {
  id: number
  policyId: number
  policyName: string
  fingerprint: string
  issueType: string
  alertType: string
  severity: string
  status: FileBackupAlertStatus
  message: string
  firstFiredAt?: string
  lastFiredAt?: string
  lastNotifiedAt?: string
  resolvedAt?: string
  notifyCount: number
  createdAt?: string
  updatedAt?: string
}

export interface FileBackupListResult<T> {
  list: T[]
  total: number
  page: number
  pageSize: number
}

export interface FileBackupSummary {
  totalPolicies: number
  enabledPolicies: number
  firingAlerts: number
  successfulRuns: number
  failedRuns: number
  lastSuccessAt?: string
  totalArtifactBytes: number
}

export interface FileBackupProbeResult {
  ok: boolean
  message: string
  fileCount: number
  totalBytes: number
  paths: string[]
  scanStatus?: FileBackupScanStatus
  backupStatus?: FileBackupArtifactStatus
  reasonCode?: string
  remoteHost?: string
  durationMs?: number
  latestModTime?: string
  truncated?: boolean
  pathResults?: FileBackupRemotePathResult[]
}

export interface FileBackupRemoteFileSample {
  path: string
  size: number
  modTime: string
}

export interface FileBackupRemotePathResult {
  path: string
  exists: boolean
  backupStatus: FileBackupArtifactStatus
  reasonCode?: string
  message?: string
  matchedFileCount: number
  totalBytes: number
  latestModTime?: string
  scannedFiles?: number
  unstableFileCount?: number
  smallFileCount?: number
  truncated?: boolean
  sampleFiles?: FileBackupRemoteFileSample[]
}

export interface FileBackupSSHHostOption {
  id: number
  name: string
  ip: string
  primaryPrivateIp?: string
  primaryPublicIp?: string
  port?: number
  sshUser?: string
  credentialId?: number
  managementMode?: string
  managementPort?: number
  managementCredentialId?: number
}

export const getFileBackupSummary = () => {
  return request.get<FileBackupSummary>('/api/v1/plugins/monitor/file-backups/summary')
}

export const getFileBackupSSHHosts = () => {
  return request.get<FileBackupSSHHostOption[]>('/api/v1/plugins/monitor/file-backups/ssh-hosts')
}

export const getFileBackupPolicies = (params?: {
  page?: number
  pageSize?: number
  keyword?: string
  status?: string
  mode?: string
  sourceType?: string
}) => {
  return request.get<FileBackupListResult<FileBackupPolicy>>('/api/v1/plugins/monitor/file-backups/policies', { params })
}

export const getFileBackupPolicy = (id: number) => {
  return request.get<FileBackupPolicy>(`/api/v1/plugins/monitor/file-backups/policies/${id}`)
}

export const createFileBackupPolicy = (data: FileBackupPolicy) => {
  return request.post<FileBackupPolicy>('/api/v1/plugins/monitor/file-backups/policies', data)
}

export const updateFileBackupPolicy = (id: number, data: FileBackupPolicy) => {
  return request.put<FileBackupPolicy>(`/api/v1/plugins/monitor/file-backups/policies/${id}`, data)
}

export const deleteFileBackupPolicy = (id: number) => {
  return request.delete(`/api/v1/plugins/monitor/file-backups/policies/${id}`)
}

export const runFileBackupPolicy = (id: number) => {
  return request.post<FileBackupRun>(`/api/v1/plugins/monitor/file-backups/policies/${id}/run`, {})
}

export const testFileBackupSource = (data: FileBackupPolicy) => {
  return request.post<FileBackupProbeResult>('/api/v1/plugins/monitor/file-backups/test-source', data)
}

export const testFileBackupDestination = (data: FileBackupPolicy) => {
  return request.post<FileBackupProbeResult>('/api/v1/plugins/monitor/file-backups/test-destination', data)
}

export const getFileBackupRuns = (params?: {
  page?: number
  pageSize?: number
  policyId?: number
  status?: string
}) => {
  return request.get<FileBackupListResult<FileBackupRun>>('/api/v1/plugins/monitor/file-backups/runs', { params })
}

export const downloadFileBackupRunArtifact = (id: number) => {
  return request.get<Blob>(`/api/v1/plugins/monitor/file-backups/runs/${id}/download`, {
    responseType: 'blob'
  })
}

export const getFileBackupAlerts = (params?: {
  page?: number
  pageSize?: number
  policyId?: number
  status?: string
}) => {
  return request.get<FileBackupListResult<FileBackupAlertState>>('/api/v1/plugins/monitor/file-backups/alerts', { params })
}
