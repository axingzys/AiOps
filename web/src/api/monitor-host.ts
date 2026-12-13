import request from '@/utils/request'

export const getMonitorHosts = (params?: {
  page?: number
  pageSize?: number
  keyword?: string
  health?: string
  osType?: 'linux' | 'windows'
}) => {
  return request.get('/api/v1/plugins/monitor/hosts', { params })
}

export const getMonitorHostOverview = (id: number) => {
  return request.get(`/api/v1/plugins/monitor/hosts/${id}/overview`)
}

export const getMonitorHostHistory = (id: number, params?: { range?: '1h' | '24h' | '7d' | '15d' | '30d' }) => {
  return request.get(`/api/v1/plugins/monitor/hosts/${id}/history`, { params })
}

export const getMonitorHostProcesses = (id: number) => {
  return request.get(`/api/v1/plugins/monitor/hosts/${id}/processes`)
}

export const getMonitorHostPorts = (id: number) => {
  return request.get(`/api/v1/plugins/monitor/hosts/${id}/ports`)
}

export const listAssignableMonitorHosts = () => {
  return request.get<AssignableMonitorHost[]>('/api/v1/plugins/monitor/hosts/assignable')
}

export interface AssignableMonitorHost {
  id: number
  name: string
  ip: string
  primaryPrivateIp?: string
  primaryPublicIp?: string
  status?: number
  port?: number
  sshUser?: string
  osType?: string
  managementMode?: string
  collectStatus?: string
  desktopEnabled?: boolean
  desktopPort?: number
  os?: string
  ID?: number
}

export interface HostAlertRule {
  id?: number
  name: string
  hostId?: number | null
  hostIds?: number[]
  channelIds?: number[]
  metric:
    | 'cpu_usage'
    | 'memory_usage'
    | 'memory_available_percent'
    | 'disk_usage'
    | 'disk_io_await'
    | 'disk_io_pressure'
    | 'inode_usage'
    | 'filesystem_readonly'
    | 'cpu_iowait'
    | 'load_per_core'
    | 'network_errors_rate'
    | 'network_drops_rate'
    | 'agent_offline'
    | 'agent_report_stale'
    | 'prometheus_target_down'
    | 'agent_metrics_stale'
    | 'process_missing'
    | 'process_cpu_usage'
    | 'process_memory_usage'
    | 'process_restarted'
    | 'port_listen'
    | 'http_health'
    | 'smart_health'
    | 'disk_temperature'
    | 'jvm_heap_usage'
    | 'jvm_thread_count'
    | 'jvm_gc_time_rate'
  threshold: number
  alertInterval: number
  windowSeconds?: number
  aggregation?: 'avg' | 'max' | 'min' | 'last'
  triggerCount?: number
  triggerTotal?: number
  recoverThreshold?: number | null
  recoverCount?: number
  repeatInterval?: number
  datasource?: 'db_snapshot' | 'prometheus' | 'agent_snapshot'
  dimensionKey?: string
  dimensionValue?: string
  noDataPolicy?: 'ignore' | 'alert'
  watchConfig?: HostAlertWatchConfig | null
  maintenanceWindows?: HostAlertMaintenanceWindow[]
  suppressForMinutes?: number
  groupKey?: string
  notificationTemplate?: string
  severity: 'warning' | 'critical'
  enabled: boolean
  enabledAt?: string | null
  revision?: number
  description?: string
  createdAt?: string
  updatedAt?: string
}

export interface HostAlertWatchConfig {
  watchId: string
  type: 'process' | 'port' | 'http' | 'jvm_http' | string
  nameRegex?: string
  cmdlineRegex?: string
  minCount?: number
  protocol?: string
  scheme?: string
  address?: string
  port?: number
  path?: string
  method?: string
  expected?: string
  expectedStatus?: number
  timeoutSeconds?: number
  bodyRegex?: string
  diskType?: 'common' | 'hdd' | 'ssd' | 'nvme' | 'custom' | string
  awaitThresholdSeconds?: number
}

export interface HostAlertMaintenanceWindow {
  name?: string
  enabled: boolean
  weekdays?: number[]
  start: string
  end: string
}

export interface HostAlertRuleTemplate {
  key: string
  name: string
  metric: HostAlertRule['metric']
  datasource: NonNullable<HostAlertRule['datasource']>
  threshold: number
  recoverThreshold: number
  windowSeconds: number
  aggregation: NonNullable<HostAlertRule['aggregation']>
  triggerCount: number
  triggerTotal: number
  recoverCount: number
  repeatInterval: number
  severity: HostAlertRule['severity']
  dimensionKey?: string
  noDataPolicy?: HostAlertRule['noDataPolicy']
  watchConfig?: HostAlertWatchConfig
  tags?: string[]
}

export interface HostAlertIncident {
  id: number
  fingerprint: string
  ruleId: number
  resourceType: string
  resourceId: number
  resourceName: string
  resourceTarget: string
  hostId: number
  metric: HostAlertRule['metric'] | string
  dimensionKey?: string
  dimensionValue?: string
  severity: 'warning' | 'critical' | string
  status: 'normal' | 'firing' | 'resolved' | string
  currentValue?: number
  thresholdValue?: number
  recoverThresholdValue?: number
  startsAt?: string
  endsAt?: string
  firstTriggeredAt?: string
  lastEvaluatedAt?: string
  lastStateChangeAt?: string
  lastNotifiedAt?: string
  resolvedAt?: string
  acknowledgedAt?: string
  acknowledgedBy?: string
  acknowledgement?: string
  suppressedUntil?: string
  notifyCount?: number
  evalCount?: number
  consecutiveTriggerCount?: number
  consecutiveRecoverCount?: number
  summary?: string
  createdAt?: string
  updatedAt?: string
}

export interface HostAlertRulePreviewItem {
  hostId: number
  hostName: string
  hostTarget: string
  available: boolean
  waitingForCollection?: boolean
  alerting: boolean
  recovering: boolean
  currentValue?: number
  threshold: number
  dimensionKey?: string
  dimensionValue?: string
  summary?: string
  collectedAt?: string
  dataSource?: 'live' | 'cache' | 'watch'
}

export interface HostAlertRulePreviewResult {
  items: HostAlertRulePreviewItem[]
  total: number
  alerting: number
  retryAfterSeconds?: number
  collectionTimeoutSeconds?: number
}

export interface HostAlertIncidentListResult {
  list: HostAlertIncident[]
  total: number
  page: number
  pageSize: number
}

export const getHostAlertRules = (options?: { skipErrorMessage?: boolean }) => {
  return request.get<HostAlertRule[]>('/api/v1/plugins/monitor/host-alert-rules', options)
}

export const getHostAlertRule = (id: number) => {
  return request.get(`/api/v1/plugins/monitor/host-alert-rules/${id}`)
}

export const getHostAlertRuleHistory = (id: number) => {
  return request.get(`/api/v1/plugins/monitor/host-alert-rules/${id}/history`) as unknown as Promise<import('./inspectionRule').InspectionRuleEvent[]>
}

export const createHostAlertRule = (data: HostAlertRule) => {
  return request.post('/api/v1/plugins/monitor/host-alert-rules', data)
}

export const updateHostAlertRule = (id: number, data: HostAlertRule) => {
  return request.put(`/api/v1/plugins/monitor/host-alert-rules/${id}`, data)
}

export const deleteHostAlertRule = (id: number) => {
  return request.delete(`/api/v1/plugins/monitor/host-alert-rules/${id}`)
}

export const getHostAlertRuleStats = () => {
  return request.get('/api/v1/plugins/monitor/host-alert-rules/stats')
}

export const getHostAlertRuleTemplates = () => {
  return request.get<HostAlertRuleTemplate[]>('/api/v1/plugins/monitor/host-alert-rules/templates')
}

export const previewHostAlertRule = (data: HostAlertRule, options?: { forceRefresh?: boolean }) => {
  return request.post<HostAlertRulePreviewResult>('/api/v1/plugins/monitor/host-alert-rules/preview', data,
    options?.forceRefresh ? { params: { refresh: true } } : undefined)
}

export const getHostAlertIncidents = (
  params?: {
    status?: 'firing' | 'resolved' | 'all'
    hostId?: number
    page?: number
    pageSize?: number
  },
  options?: { skipErrorMessage?: boolean }
) => {
  return request.get<HostAlertIncidentListResult>('/api/v1/plugins/monitor/host-alert-incidents', {
    params,
    ...options
  })
}

export const acknowledgeHostAlertIncident = (id: number, data?: { operator?: string; note?: string }) => {
  return request.post(`/api/v1/plugins/monitor/host-alert-incidents/${id}/ack`, data || {})
}

export const unacknowledgeHostAlertIncident = (id: number) => {
  return request.post(`/api/v1/plugins/monitor/host-alert-incidents/${id}/unack`, {})
}
