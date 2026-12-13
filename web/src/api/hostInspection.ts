import request from '@/utils/request'

export type HostInspectionMetricWindow = '1h' | '24h' | '7d' | '15d' | '30d'

export interface RunHostInspectionRequest {
  templateId?: number
  mode: 'quick' | 'live'
  metricWindow?: HostInspectionMetricWindow
  categories?: string[]
  idempotencyKey?: string
  remark?: string
}

export interface BatchRunHostInspectionRequest {
  templateId?: number
  categories?: string[]
  hostIds?: number[]
  siteGatewayIds?: number[]
  includeGatewaySelf?: boolean
  mode: 'quick'
  metricWindow?: HostInspectionMetricWindow
  concurrency?: number
  idempotencyKey?: string
  remark?: string
}

export interface HostInspectionReportQuery {
  page?: number
  pageSize?: number
  hostId?: number
  groupId?: number
  keyword?: string
  status?: string
  riskLevel?: string
  reportType?: string
  collectMode?: string
  startTime?: string
  endTime?: string
}

export interface HostInspectionBatchQuery {
  page?: number
  pageSize?: number
  keyword?: string
  status?: string
}

export type HostInspectionTaskResultFilter = '' | 'active' | 'risk' | 'insufficient' | 'failed' | 'clean'

export interface HostInspectionTaskQuery {
  page?: number
  pageSize?: number
  keyword?: string
  status?: string
  result?: HostInspectionTaskResultFilter
  triggerType?: 'manual' | 'schedule' | ''
  kind?: 'report' | 'batch' | ''
  /** Selects the standalone host or a whole owned batch containing this host. */
  hostId?: number
}

export interface HostInspectionTaskSummary {
  total: number
  active: number
  risk: number
  insufficient: number
  failed: number
  clean: number
}

export interface HostInspectionTaskVO {
  templateId?: number
  templateVersion?: number
  templateName?: string
  kind: 'report' | 'batch'
  id: number
  no: string
  name: string
  status: string
  triggerType: 'manual' | 'schedule'
  totalHosts: number
  /** Terminal reports, including partial, failed, timed out and canceled runs. */
  completedHosts: number
  /** Reports that failed, timed out or were canceled. */
  failedHosts: number
  /** Generated success/partial reports with warning/high/critical findings. */
  riskHosts: number
  /** Generated reports with insufficient or unknown data. Only success +
   * dataSourceStatus="ok" + confidenceLevel="high" is complete.
   * Can overlap riskHosts; pending and failed reports are not counted here. */
  unknownHosts: number
  hostId: number
  hostName: string
  hostIp: string
  collectMode: string
  metricWindow: string
  scheduleId: number
  operatorName: string
  createdAt: string
  startedAt: string
  finishedAt: string
  generatedAt: string
}

export interface HostInspectionTaskPage {
  list: HostInspectionTaskVO[]
  total: number
  summary?: HostInspectionTaskSummary
  page: number
  pageSize: number
}

export type HostInspectionScheduleType = 'daily' | 'weekly' | 'cron'

export type HostInspectionScheduleStatus =
  | ''
  | 'dispatching'
  | 'skipped'
  | 'pending'
  | 'running'
  | 'success'
  | 'partial_failed'
  | 'failed'
  | 'timeout'
  | 'canceled'

export type HostInspectionEmailReportScope = 'batch_summary' | 'single_reports_zip' | 'batch_summary_and_single_reports_zip'

export type HostInspectionScheduleTargetType = 'selected_hosts' | 'site_gateways'

export interface HostInspectionScheduleRequest {
  templateId?: number
  categories?: string[]
  name: string
  enabled: boolean
  targetType?: HostInspectionScheduleTargetType
  hostIds?: number[]
  siteGatewayIds?: number[]
  includeGatewaySelf?: boolean
  metricWindow: HostInspectionMetricWindow
  concurrency: number
  scheduleType: HostInspectionScheduleType
  scheduleTime?: string
  weekdays?: number[]
  cronExpr?: string
  timezone?: string
  notifyEnabled: boolean
  notifyChannelIds?: number[]
  notifyStatuses?: HostInspectionScheduleStatus[]
  notifyEmailAttachmentEnabled?: boolean
  notifyEmailAttachmentFormat?: HostInspectionExportFormat
  notifyEmailReportEnabled?: boolean
  notifyEmailReportStatuses?: HostInspectionScheduleStatus[]
  notifyEmailReportScope?: HostInspectionEmailReportScope
  notifyEmailReceiverEmails?: string[]
  remark?: string
}

export interface HostInspectionScheduleVO {
  templateId?: number
  templateName?: string
  categories?: string[]
  id: number
  name: string
  enabled: boolean
  targetType: string
  hostIds: number[]
  siteGatewayIds?: number[]
  siteGatewayNames?: string[]
  includeGatewaySelf?: boolean
  hostCount: number
  collectMode: string
  metricWindow: HostInspectionMetricWindow
  concurrency: number
  scheduleType: HostInspectionScheduleType
  scheduleTime: string
  weekdays: number[]
  cronExpr: string
  timezone: string
  overlapPolicy: string
  nextRunAt: string
  lastRunAt: string
  lastBatchId: number
  lastStatus: HostInspectionScheduleStatus
  lastError: string
  notifyEnabled: boolean
  notifyChannelIds: number[]
  notifyStatuses: HostInspectionScheduleStatus[]
  notifyEmailAttachmentEnabled?: boolean
  notifyEmailAttachmentFormat?: HostInspectionExportFormat
  notifyEmailReportEnabled: boolean
  notifyEmailReportStatuses: HostInspectionScheduleStatus[]
  notifyEmailReportScope: HostInspectionEmailReportScope
  notifyEmailReceiverEmails: string[]
  lastNotifiedBatchId: number
  lastNotifyStatus: string
  lastNotifyError: string
  remark: string
  createdByName: string
  createdAt: string
  updatedAt: string
}

export interface HostInspectionScheduleQuery {
  page?: number
  pageSize?: number
  keyword?: string
  enabled?: boolean
  status?: HostInspectionScheduleStatus
}

export const runHostInspection = (hostId: number, data: RunHostInspectionRequest) => {
  return request.post(`/api/v1/hosts/${hostId}/inspection`, data)
}

export const batchRunHostInspection = (data: BatchRunHostInspectionRequest) => {
  return request.post('/api/v1/host-inspection-batches', data)
}

export const getHostInspectionReports = (params: HostInspectionReportQuery) => {
  return request.get('/api/v1/host-inspection-reports', { params })
}

export const getHostInspectionBatches = (params: HostInspectionBatchQuery) => {
  return request.get('/api/v1/host-inspection-batches', { params })
}

export const getHostInspectionTasks = (params: HostInspectionTaskQuery): Promise<HostInspectionTaskPage> => {
  return request.get('/api/v1/host-inspection-tasks', { params }) as unknown as Promise<HostInspectionTaskPage>
}

export const getHostInspectionSchedules = (params: HostInspectionScheduleQuery) => {
  return request.get('/api/v1/host-inspection-schedules', { params })
}

export const createHostInspectionSchedule = (data: HostInspectionScheduleRequest) => {
  return request.post('/api/v1/host-inspection-schedules', data)
}

export const getHostInspectionSchedule = (id: number) => {
  return request.get(`/api/v1/host-inspection-schedules/${id}`)
}

export const updateHostInspectionSchedule = (id: number, data: HostInspectionScheduleRequest) => {
  return request.put(`/api/v1/host-inspection-schedules/${id}`, data)
}

export const deleteHostInspectionSchedule = (id: number) => {
  return request.delete(`/api/v1/host-inspection-schedules/${id}`)
}

export const toggleHostInspectionSchedule = (id: number, enabled: boolean) => {
  return request.post(`/api/v1/host-inspection-schedules/${id}/toggle`, { enabled })
}

export const runHostInspectionScheduleNow = (id: number) => {
  return request.post(`/api/v1/host-inspection-schedules/${id}/run-now`)
}

export const getHostInspectionScheduleRuns = (id: number, params: HostInspectionBatchQuery) => {
  return request.get(`/api/v1/host-inspection-schedules/${id}/runs`, { params })
}

export const getLatestHostInspectionReport = (hostId: number) => {
  return request.get(`/api/v1/hosts/${hostId}/inspection-reports/latest`)
}

export const getHostInspectionReport = (id: number) => {
  return request.get(`/api/v1/host-inspection-reports/${id}`)
}

export const getHostInspectionBatch = (id: number) => {
  return request.get(`/api/v1/host-inspection-batches/${id}`)
}

export type HostInspectionExportFormat = 'pdf' | 'docx' | 'xlsx'

export interface HostInspectionEmailRequest {
  channelIds: number[]
  receiverEmails?: string[]
  format: HostInspectionExportFormat
  reportScope?: HostInspectionEmailReportScope
  subject?: string
  body?: string
}

export interface HostInspectionBatchException {
  hostId: number
  reportId: number
  hostName: string
  hostIp: string
  title: string
  monitorObject: string
  currentValue: string
  threshold: string
  status: 'failed' | 'skipped' | 'execution_failed'
  reason: string
}

export interface HostInspectionEmailResult {
  channelSummary?: string
  receiverCount?: number
  filename?: string
  format?: HostInspectionExportFormat
  message?: string
}

export interface HostInspectionEmailLog {
  id: number
  sourceType: 'manual' | 'schedule'
  targetType: 'report' | 'batch'
  reportId: number
  batchId: number
  scheduleId: number
  subject: string
  channelIds: number[]
  receiverCount: number
  receiverEmailsMasked: string[]
  attachmentFormat: HostInspectionExportFormat
  attachmentScope: string
  attachmentFiles: string[]
  status: 'pending' | 'success' | 'failed'
  errorMessage: string
  createdByName: string
  sentAt: string
  createdAt: string
}

export interface HostInspectionEmailLogQuery {
  page?: number
  pageSize?: number
  sourceType?: string
  targetType?: string
  reportId?: number
  batchId?: number
  scheduleId?: number
  status?: string
}

export const emailHostInspectionReport = (id: number, data: HostInspectionEmailRequest) => {
  return request.post<HostInspectionEmailResult>(`/api/v1/host-inspection-reports/${id}/email`, data)
}

export const emailHostInspectionBatch = (id: number, data: HostInspectionEmailRequest) => {
  return request.post<HostInspectionEmailResult>(`/api/v1/host-inspection-batches/${id}/email`, data)
}

export const getHostInspectionEmailLogs = (params: HostInspectionEmailLogQuery) => {
  return request.get('/api/v1/host-inspection-email-logs', { params })
}

export const exportHostInspectionReport = (id: number, format: HostInspectionExportFormat = 'docx') => {
  return request.get(`/api/v1/host-inspection-reports/${id}/export`, {
    params: { format },
    timeout: 120000,
    responseType: 'blob',
    rawResponse: true
  } as any)
}

export const exportHostInspectionBatch = (id: number, format: HostInspectionExportFormat = 'docx', scope: HostInspectionEmailReportScope = 'batch_summary') => {
  return request.get(`/api/v1/host-inspection-batches/${id}/export`, {
    params: { format, scope },
    timeout: 120000,
    responseType: 'blob',
    rawResponse: true
  } as any)
}
