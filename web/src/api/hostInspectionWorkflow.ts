import request from '@/utils/request'
import type { InspectionRuleEvent, InspectionActivePeriod } from './inspectionRule'

export interface InspectionMonitorRule {
  id: number; name: string; metric: string; target: string; threshold: string; enabled: boolean; severity: string; datasource: string; hostIds: number[]
  condition?: string
  source?: string; enabledAt?: string; revision?: number
}

export interface InspectionTemplate {
  id: number
  name: string
  description: string
  builtin: boolean
  builtinKey: string
  version: number
  categories: string[]
  monitorMode?: 'auto' | 'selected'
  reportWindow?: string
  appendices?: string[]
  monitorRuleIds?: number[]
  monitorRules?: InspectionMonitorRule[]
  allowedExposedPorts?: number[]
  excludedAppLogRuleNames?: string[]
  thresholds: Record<string, number>
  createdBy: number
  updatedAt: string
}
export type InspectionTemplateInput = Pick<InspectionTemplate, 'name' | 'description' | 'categories' | 'thresholds'> & {
  version?: number
  monitorRuleIds?: number[]
  monitorMode?: 'auto' | 'selected'
  reportWindow?: string
  appendices?: string[]
  allowedExposedPorts?: number[]
  excludedAppLogRuleNames?: string[]
}
export interface InspectionCheck {
	observationOnly?: boolean
  monitorRuleId?: number
  monitorObject?: string
  checkKey: string
  resourceKey: string
  category: string
  title: string
  status: 'passed' | 'failed' | 'skipped' | 'not_applicable'
  severity: string
  currentValue: string
  threshold: string
  source: string
  collectedAt: string
  trustworthy: boolean
  reason: string
  evidence: unknown
}
export interface InspectionCoverage { total: number; applicable: number; evaluated: number; passed: number; failed: number; skipped: number; notApplicable: number; percent: number }
export interface InspectionProcessSnapshot {
  version: number; collectedAt: string; total: number; complete: boolean; error?: string; failedCount?: number
  cpuPercentBasis?: 'host'; logicalCpuCount?: number; cpuCountSource?: string
  items: { pid: number; name: string; displayName?: string; cpuPercent: number | null; rawCpuPercent?: number; cpuCoresUsed?: number; memoryPercent: number | null; status: string; threshold?: string; observationOnly?: boolean }[]
}
export interface InspectionIssue {
  id: number; hostId: number; hostName: string; hostIp: string; checkKey: string; resourceKey: string; category: string; title: string; severity: string
  status: 'open' | 'acknowledged' | 'ignored' | 'resolved'
  firstReportId: number; lastReportId: number; lastEvaluatedReportId: number
  firstSeenAt: string; lastSeenAt: string; resolvedAt: string
  assigneeId: number; assigneeName: string; ignoreReason: string; version: number
}
export interface InspectionIssueEvent { id: number; action: string; fromStatus: string; toStatus: string; actorName: string; note: string; reportId: number; createdAt: string }
export interface InspectionOccurrence { reportId: number; status: string; change: string; trustworthy: boolean; reason: string; observedAt: string }
export interface InspectionIssueDetail { issue: InspectionIssue; events: InspectionIssueEvent[]; occurrences: InspectionOccurrence[] }
export interface InspectionComparisonItem { checkKey: string; resourceKey: string; title: string; severity: string; change: 'new' | 'persistent' | 'resolved' | 'unknown'; issueId: number; currentStatus: string; previousStatus: string; reason: string }
export interface InspectionComparison { reportId: number; baselineReportId: number; comparable: boolean; reason: string; newCount: number; persistentCount: number; resolvedCount: number; unknownCount: number; items: InspectionComparisonItem[] }
export interface InspectionDelivery { id: number; batchId: number; scheduleId: number; channelId: number; channelName: string; channelType: string; purpose: string; status: string; attempts: number; nextAttemptAt: string; lastAttemptAt: string; sentAt: string; errorMessage: string; createdAt: string; retryable: boolean }
export interface InspectionPage<T> { list: T[]; total: number; page: number; pageSize: number }

export const getInspectionTemplates = () => request.get('/api/v1/host-inspection-templates') as unknown as Promise<{ list: InspectionTemplate[] }>
export const createInspectionTemplate = (data: InspectionTemplateInput) => request.post('/api/v1/host-inspection-templates', data)
export const updateInspectionTemplate = (id: number, data: InspectionTemplateInput) => request.put(`/api/v1/host-inspection-templates/${id}`, data)
export const deleteInspectionTemplate = (id: number) => request.delete(`/api/v1/host-inspection-templates/${id}`)
export const getInspectionIssues = (params: Record<string, unknown>) => request.get('/api/v1/host-inspection-issues', { params }) as unknown as Promise<InspectionPage<InspectionIssue>>
export const getInspectionIssue = (id: number) => request.get(`/api/v1/host-inspection-issues/${id}`) as unknown as Promise<InspectionIssueDetail>
export const actOnInspectionIssue = (id: number, data: { action: 'claim' | 'comment' | 'ignore' | 'reopen'; note: string; version: number }) => request.post(`/api/v1/host-inspection-issues/${id}/actions`, data)
export const recheckInspectionIssue = (id: number, idempotencyKey: string) => request.post(`/api/v1/host-inspection-issues/${id}/recheck`, { idempotencyKey }) as unknown as Promise<{ reportId: number }>
export const getInspectionComparison = (id: number) => request.get(`/api/v1/host-inspection-reports/${id}/comparison`) as unknown as Promise<InspectionComparison>
export const retryFailedInspection = (id: number, idempotencyKey: string) => request.post(`/api/v1/host-inspection-batches/${id}/retry-failed`, { idempotencyKey }) as unknown as Promise<{ batchId: number; acceptedHostCount: number; skippedHostCount: number }>
export const getInspectionDeliveries = (params: Record<string, unknown>) => request.get('/api/v1/host-inspection/deliveries', { params }) as unknown as Promise<InspectionPage<InspectionDelivery>>
export const retryInspectionDelivery = (id: number) => request.post(`/api/v1/host-inspection/deliveries/${id}/retry`)

export const getInspectionMonitorRules = () => request.get('/api/v1/host-inspection-monitor-rules') as unknown as Promise<{ list: InspectionMonitorRule[] }>

export interface InspectionAlertRecord {
  source?: string; sourceName?: string
  id: number; episodeKey: string; incidentId: number; ruleId: number; hostId: number; hostName: string; hostIp: string
  ruleName: string; monitorObject: string; metric: string; severity: string; status: string
  triggerValue: string; recoveryValue: string; currentValue: string; threshold: string; recoveryThreshold: string
  startsAt: string | null; recoveredAt: string | null; closedAt: string | null; closeReason: string
  historySource: string; durationSeconds: number | null
  periodDurationSeconds?: number | null; recoveredAfterPeriod?: boolean; closedAfterPeriod?: boolean
}

export interface InspectionMonitorRange { start: string; end: string; kind?: string; reason?: string }
export interface InspectionMonitorCoverage { kind: string; label: string; seconds: number; count: number }
export interface InspectionMonitorRevision extends InspectionMonitorRange { name: string; target: string; condition: string; state: string }
export interface InspectionEnabledPeriod { start?: string; end: string; durationSeconds: number | null }
export interface InspectionMonitorPeriodItem {
  source?: string; sourceName?: string; enabledAt?: string; revision?: number
  lifecycleRecorded?: boolean; lifecycle?: InspectionRuleEvent[]; activePeriods?: InspectionActivePeriod[]
  activeSeconds?: number; inactiveSeconds?: number
  enabledPeriods?: InspectionEnabledPeriod[]; enabledDurationSeconds?: number | null; checkStatus?: string
  ruleId: number; hostId: number; hostName: string; hostIp: string; ruleName: string; monitorObject: string; condition: string
  currentValue: string; snapshotStatus: string; snapshotAt?: string; snapshotSource?: string; evaluationReason?: string; status: string; severity: string
  ruleState: 'enabled' | 'disabled' | 'paused' | 'historical'; recordedSince?: string
  alertCount: number; alertCountKnown: boolean; firingAtEnd: number; recoveredInPeriod: number; closedInPeriod: number
  alertDurationSeconds: number; alertDurationKnown: boolean; coveredSeconds: number; missingSeconds: number
  missing: InspectionMonitorRange[]; revisions: InspectionMonitorRevision[]
  coverageBreakdown: InspectionMonitorCoverage[]
}
export interface InspectionMonitoringSummary {
  version: number; periodStart: string; periodEnd: string; total: number; passed: number; failed: number; skipped: number
  notApplicable?: number
  items: InspectionMonitorPeriodItem[]
}
export interface InspectionAlertHistory {
  periodStart: string; periodEnd: string; updatedAt: string; recordedSince?: string; dataStatus: string
  total: number; firing: number; recovered: number; closed: number; unknown: number; items: InspectionAlertRecord[]
}
