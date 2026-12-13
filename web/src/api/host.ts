import request from '@/utils/request'
import type { AxiosProgressEvent } from 'axios'

// 主机管理
export const getHostList = (params: any) => {
  return request.get('/api/v1/hosts', { params })
}

export interface HostPublicNetworkSample {
  address?: string
  state: string
  source?: string
  checkedAt?: string
  observedAt?: string
}
export interface HostPublicNetwork {
  connectionKind: string
  ipv4: HostPublicNetworkSample
  ipv6: HostPublicNetworkSample
}
export interface HostResourceSummary {
  publicNetwork?: HostPublicNetwork
  id: number
  status?: number
  statusText?: string
  collectStatus?: string
  collectStatusText?: string
  collectError?: string
  cpuCores?: number
  cpuUsage?: number
  memoryTotal?: number
  memoryUsed?: number
  memoryUsage?: number
  diskTotal?: number
  diskUsed?: number
  diskUsage?: number
  lastCollectAt?: string
  agentLastHeartbeatAt?: string
  agentLastReportAt?: string
  managementModeText?: string
  selfGateway?: HostSelfGateway | null
}

export interface HostSelfGateway {
  id: number
  name: string
  online: boolean
  enabled: boolean
  lastReportAt?: string
}

export interface HostResourceSummaryResponse {
  list: HostResourceSummary[]
}

export const getHostResourceSummaries = (ids: number[], signal?: AbortSignal) => {
  return request.get<HostResourceSummaryResponse>('/api/v1/hosts/resource-summaries', {
    params: { ids: ids.join(',') },
    signal,
    skipErrorMessage: true
  })
}

export const getHost = (id: number) => {
  return request.get(`/api/v1/hosts/${id}`)
}

export const getHostMetricTrend = (id: number, params?: { range?: '1h' | '24h' | '7d' | '15d' | '30d' }) => {
  return request.get(`/api/v1/hosts/${id}/trends`, { params })
}

export const createHost = (data: any) => {
  return request.post('/api/v1/hosts', data)
}

export const createSiteGatewayHost = (gatewayId: number, data: any) => {
  return request.post(`/api/v1/site-gateways/${gatewayId}/hosts`, data)
}

export const updateHost = (id: number, data: any) => {
  return request.put(`/api/v1/hosts/${id}`, data)
}

export const deleteHost = (id: number) => {
  return request.delete(`/api/v1/hosts/${id}`)
}

export const batchMoveHostsGroup = (data: { hostIds: number[]; groupId: number }) => {
  return request.post('/api/v1/hosts/batch-move-group', data)
}

export interface HostPerspectiveHypervisor {
  id: number
  name: string
  ip: string
  groupId?: number
  groupName?: string
  hypervisorType: string
  hypervisorTypeText: string
  status: number
  cpuCores?: number
  memoryTotal?: number
  vmCount: number
  onlineVmCount: number
}

export interface HostPerspectiveSiteItem {
  id: number
  name: string
  url: string
  enabled: boolean
  online: boolean
  defaultGroupId?: number
  defaultGroupName?: string
  selfHostId?: number
  selfHostName?: string
  memberCount: number
  totalHostCount: number
}

export interface HostPerspectiveTagItem {
  tag: string
  count: number
}

export interface HostPerspectives {
  topology: {
    totalHosts: number
    hypervisorCount: number
    boundVmCount: number
    unboundVmCount: number
    standalonePhysicalCount: number
    hypervisors: HostPerspectiveHypervisor[]
  }
  sites: {
    directHostCount: number
    gateways: HostPerspectiveSiteItem[]
  }
  tags: {
    taggedHostCount: number
    untaggedHostCount: number
    items: HostPerspectiveTagItem[]
  }
}

export const getHostPerspectives = () => {
  return request.get<HostPerspectives>('/api/v1/hosts/perspectives', { skipErrorMessage: true })
}

export const batchAssignHostsParent = (data: { hostIds: number[]; parentHostId: number }) => {
  return request.post('/api/v1/hosts/batch-parent-host', data)
}

export const batchUpdateHostsTags = (data: {
  hostIds: number[]
  mode: 'add' | 'remove' | 'replace'
  tags: string[]
}) => {
  return request.post('/api/v1/hosts/batch-tags', data)
}

// 凭证管理
export const getCredentialList = (params: any) => {
  return request.get('/api/v1/credentials', { params })
}

export const getCredentials = () => {
  return request.get('/api/v1/credentials/all')
}

export const getCredential = (id: number) => {
  return request.get(`/api/v1/credentials/${id}`)
}

export const createCredential = (data: any) => {
  return request.post('/api/v1/credentials', data)
}

export const updateCredential = (id: number, data: any) => {
  return request.put(`/api/v1/credentials/${id}`, data)
}

export const deleteCredential = (id: number) => {
  return request.delete(`/api/v1/credentials/${id}`)
}

// 云平台账号管理
export const getCloudAccountList = (params: any) => {
  return request.get('/api/v1/cloud-accounts', { params })
}

export const getCloudAccounts = () => {
  return request.get('/api/v1/cloud-accounts/all')
}

export const getCloudAccount = (id: number) => {
  return request.get(`/api/v1/cloud-accounts/${id}`)
}

export const createCloudAccount = (data: any) => {
  return request.post('/api/v1/cloud-accounts', data)
}

export const updateCloudAccount = (id: number, data: any) => {
  return request.put(`/api/v1/cloud-accounts/${id}`, data)
}

export const deleteCloudAccount = (id: number) => {
  return request.delete(`/api/v1/cloud-accounts/${id}`)
}

export const importFromCloud = (data: any) => {
  return request.post('/api/v1/cloud-accounts/import', data)
}

export const getCloudInstances = (accountId: number, region: string) => {
  return request.get(`/api/v1/cloud-accounts/${accountId}/instances`, { params: { region } })
}

export const getCloudRegions = (accountId: number) => {
  return request.get(`/api/v1/cloud-accounts/${accountId}/regions`)
}

// 采集主机信息
export const collectHostInfo = (id: number) => {
  return request.post(`/api/v1/hosts/${id}/collect`)
}

// 测试主机连接
export const testHostConnection = (id: number) => {
  return request.post(`/api/v1/hosts/${id}/test`)
}

// 批量采集主机信息
export const batchCollectHostInfo = (data: { hostIds: number[] }) => {
  return request.post('/api/v1/hosts/batch-collect', data)
}

// 下载Excel导入模板
export const downloadExcelTemplate = () => {
  return request.get('/api/v1/hosts/template/download', { responseType: 'blob' })
}

// Excel批量导入主机
export const importFromExcel = (file: File, type?: string, groupId?: number, machineType?: string) => {
  const formData = new FormData()
  formData.append('file', file)
  if (type) formData.append('type', type)
  if (groupId) formData.append('groupId', String(groupId))
  if (machineType) formData.append('machineType', machineType)
  return request.post('/api/v1/hosts/import', formData, {
    headers: { 'Content-Type': 'multipart/form-data' }
  })
}

// 批量删除主机
export const batchDeleteHosts = (hostIds: number[]) => {
  return request.post('/api/v1/hosts/batch-delete', { hostIds })
}

export interface HostMachineIdentity {
  hostId: number
  machineType: 'physical' | 'virtual' | 'unknown'
  machineTypeText: string
  source: 'manual' | 'cloud' | 'virtualization' | 'agent' | 'unknown'
  sourceText: string
  locked: boolean
  confidence: number
  detectedAt?: string
  evidence?: Record<string, any>
  conflict: boolean
  conflictMessage?: string
  virtualizationVendor?: string
  lastDecisionApplied?: boolean
  lastDecisionReason?: string
}

export interface HostMachineIdentityEvent {
  id: number
  hostId: number
  machineType: 'physical' | 'virtual' | 'unknown'
  machineTypeText: string
  source: string
  sourceText: string
  confidence: number
  virtualizationVendor?: string
  detectorVersion?: string
  evidence?: Record<string, any>
  applied: boolean
  conflict: boolean
  decisionReason?: string
  observedAt: string
}

export const detectHostMachineIdentity = (hostId: number) =>
  request.post<HostMachineIdentity>(`/api/v1/hosts/${hostId}/machine-identity/detect`)

export const batchDetectHostMachineIdentity = (hostIds: number[]) =>
  request.post('/api/v1/hosts/batch-machine-identity/detect', { hostIds })

export const getHostMachineIdentityEvents = (hostId: number, limit = 50) =>
  request.get<{ list: HostMachineIdentityEvent[] }>(`/api/v1/hosts/${hostId}/machine-identity/events`, {
    params: { limit }
  })

export const setHostMachineIdentity = (
  hostId: number,
  data: { locked: boolean; machineType?: 'physical' | 'virtual' | 'unknown' }
) => request.put<HostMachineIdentity>(`/api/v1/hosts/${hostId}/machine-identity`, data)

export const getHostAgentBootstrap = (hostId: number) => {
  return request.get<{ hostName: string; osType: string; installCommand: string; expiresAt: string }>(`/api/v1/hosts/${hostId}/agent/bootstrap`, {
    headers: {
      'X-OpsHub-Base-URL': window.location.origin
    }
  })
}

export interface HostMonitoringCapabilityItem {
  key: string
  title: string
  category: string
  status: 'ready' | 'missing' | 'unsupported' | 'error' | 'not_configured' | 'collecting' | string
  severity: 'success' | 'info' | 'warning' | 'critical' | string
  message: string
  action?: string
  evidence?: Record<string, any>
}

export interface HostMonitoringCapabilitySiteGateway {
  id: number
  name: string
  url?: string
  version?: string
  online: boolean
  enabled: boolean
  isSelfHost?: boolean
  lastSeenAt?: string
  lastReportAt?: string
}

export interface HostMonitoringPreflightSnapshot {
  status: 'passed' | 'failed' | string
  message?: string
  checkedAt: string
}

export interface HostMonitoringCapability {
  hostId: number
  overallStatus: 'ready' | 'degraded' | 'action_required' | string
  summary: string
  collectionMode?: 'agent_direct' | 'site_gateway_agent' | 'site_gateway_self' | 'site_gateway_pending' | 'unconfigured' | string
  pipelineMode?: 'builtin_snapshot' | 'prometheus' | string
  latestAgentVersion?: string
  upgradeAvailable?: boolean
  actionableIssueCount?: number
  siteGateway?: HostMonitoringCapabilitySiteGateway | null
  maintenancePreflight?: HostMonitoringPreflightSnapshot | null
  desktopPreflight?: HostMonitoringPreflightSnapshot | null
  items: HostMonitoringCapabilityItem[]
  generatedAt: string
}

export const getHostMonitoringCapabilities = (hostId: number) => {
  return request.get<HostMonitoringCapability>(`/api/v1/hosts/${hostId}/agent/capabilities`)
}

export interface HostMonitoringRecommendation {
  key: string
  label: string
  description: string
  category: string
  readiness: 'ready' | 'blocked' | string
  blockingReason?: string
  rule?: Record<string, any>
}

export const getHostMonitoringRecommendations = (hostId: number) => {
  return request.get<HostMonitoringRecommendation[]>(`/api/v1/hosts/${hostId}/agent/monitoring-recommendations`)
}

// 桌面会话
export const createDesktopSession = (hostId: number, data: {
  width?: number
  height?: number
  dpi?: number
  fullscreen?: boolean
}) => {
  return request.post(`/api/v1/hosts/${hostId}/desktop/sessions`, data)
}

export const getDesktopSessions = (params: {
  page?: number
  pageSize?: number
  keyword?: string
  status?: string
  scope?: 'self' | 'all'
}) => {
  // Audit data is live. A fresh URL also bypasses permanent redirects cached
  // by browsers before the desktop proxy's trailing-slash loop was fixed.
  return request.get('/api/v1/desktop-sessions', { params: { ...params, _t: Date.now() } })
}

export const getDesktopSession = (id: number) => {
  return request.get(`/api/v1/desktop-sessions/${id}`)
}

export const downloadDesktopSessionRecording = (id: number) => {
  return request.get(`/api/v1/desktop-sessions/${id}/recording`, {
    responseType: 'blob'
  })
}

export const closeDesktopSession = (id: number) => {
  return request.post(`/api/v1/desktop-sessions/${id}/close`)
}

export const heartbeatDesktopSession = (id: number) => {
  return request.post(`/api/v1/desktop-sessions/${id}/heartbeat`)
}

export const uploadDesktopSessionFile = (
  id: number,
  file: File,
  onUploadProgress?: (event: AxiosProgressEvent) => void
) => {
  const formData = new FormData()
  formData.append('file', file)
  return request.post(`/api/v1/desktop-sessions/${id}/files/upload`, formData, {
    headers: { 'Content-Type': 'multipart/form-data' },
    onUploadProgress,
    timeout: 30 * 60 * 1000
  })
}

// 文件管理
export const listHostFiles = (hostId: number, path: string = '~') => {
  return request.get(`/api/v1/hosts/${hostId}/files`, { params: { path }, skipErrorMessage: true })
}

export const uploadHostFile = (hostId: number, file: File, path: string = '~/') => {
  const formData = new FormData()
  formData.append('file', file)
  formData.append('path', path)
  return request.post(`/api/v1/hosts/${hostId}/files/upload`, formData, {
    headers: { 'Content-Type': 'multipart/form-data' }
  })
}

export const downloadHostFile = (hostId: number, path: string) => {
  return request.get(`/api/v1/hosts/${hostId}/files/download`, {
    params: { path },
    responseType: 'blob',
    timeout: 30 * 60 * 1000
  })
}

export const deleteHostFile = (hostId: number, path: string) => {
  return request.delete(`/api/v1/hosts/${hostId}/files`, { data: { path } })
}
