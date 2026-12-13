import request from '@/utils/request'

export interface AgentGovernanceSummary {
  currentVersion: string
  totalHosts: number
  totalAgents: number
  healthy: number
  heartbeatStale: number
  heartbeatMissing: number
  error: number
  inProgress: number
  currentVersionCount: number
  outdated: number
  unknownVersion: number
  notInstalled: number
  safeUpgradeable: number
  blockedUpgrade: number
  needsAttention: number
  safeUpgradeableHostIds: number[]
}

export interface AgentUpgradeItem {
  id: number
  batchId: number
  hostId: number
  hostName?: string
  status: 'pending' | 'running' | 'success' | 'failed' | 'skipped'
  stage: string
  message: string
  jobId?: number
}

export interface AgentUpgradeBatch {
  id: number
  currentVersion: string
  status: AgentUpgradeItem['status']
  total: number
  pending: number
  running: number
  success: number
  failed: number
  skipped: number
  createdAt: string
  items?: AgentUpgradeItem[]
}

export const getAgentList = (params: any) => {
  return request.get('/api/v1/agents', { params })
}

export const getAgentGovernance = (): Promise<AgentGovernanceSummary> => {
  return request.get('/api/v1/agents/governance')
}

export const deployAgents = (data: { hostIds: number[] }) => {
  return request.post('/api/v1/agents/deploy', data, {
    headers: {
      'X-OpsHub-Base-URL': window.location.origin
    }
  })
}

export const reinstallAgents = (data: { hostIds: number[] }) => {
  return request.post('/api/v1/agents/reinstall', data, {
    headers: {
      'X-OpsHub-Base-URL': window.location.origin
    }
  })
}

export const safeUpgradeAgents = (data: { hostIds?: number[]; requestId: string }): Promise<AgentUpgradeBatch> => {
  return request.post('/api/v1/agents/safe-upgrade', data, {
    headers: {
      'X-OpsHub-Base-URL': window.location.origin
    }
  })
}

export const listAgentUpgrades = (): Promise<AgentUpgradeBatch[]> =>
  request.get('/api/v1/agents/safe-upgrades', { skipErrorMessage: true })

export const getAgentUpgrade = (id: number): Promise<AgentUpgradeBatch> =>
  request.get(`/api/v1/agents/safe-upgrades/${id}`, { skipErrorMessage: true })

export const uninstallAgents = (data: { hostIds: number[] }) => {
  return request.post('/api/v1/agents/uninstall', data)
}

export const getAgentJob = (id: number) => {
  return request.get(`/api/v1/agents/jobs/${id}`)
}

export const getAgentInventory = (hostId: number) => {
  return request.get(`/api/v1/agents/${hostId}/inventory`)
}

export interface SiteGatewayPreflightResult {
  status: 'passed' | 'failed'
  message?: string
  checkedAt: string
}

export interface SiteGateway {
  id: number
  name: string
  url: string
  enabled: boolean
  online: boolean
  supportsRdp?: boolean
  hostCount: number
  defaultGroupId?: number
  defaultGroupName?: string
  lastSeenAt?: string
  selfHostId?: number
  selfHostName?: string
  selfHostIp?: string
  selfHostRdpEnabled?: boolean
  selfDesktopPreflight?: SiteGatewayPreflightResult
  selfReportAt?: string
  version?: string
  upgradeMode?: 'manual' | 'online'
  upgradeVersion?: string
  upgradeReady?: boolean
  upgradeBlockReason?: string
  updaterStatus?: 'unseen' | 'stale' | 'key_mismatch' | 'ready'
  updaterContactAt?: string
  upgrade?: SiteGatewayUpgrade
}

export interface SiteGatewayUpgrade {
  id: string
  fromVersion: string
  targetVersion: string
  status: 'pending' | 'downloading' | 'switching' | 'succeeded' | 'failed' | 'rolled_back' | 'rollback_failed'
  message?: string
  requestedAt: string
  switchAt?: string
  updatedAt: string
}

export interface SiteGatewayInstaller {
  arch: 'windows-amd64' | 'amd64' | 'arm64'
  available: boolean
  version?: string
  sha256?: string
}

export interface SiteGatewayHost {
  id: number
  name: string
  ip: string
  osType: 'linux' | 'windows'
  desktopEnabled?: boolean
  lastReportAt?: string
  maintenancePreflight?: SiteGatewayPreflightResult
  desktopPreflight?: SiteGatewayPreflightResult
  agentSiteGatewayId?: number
  selfGateway?: import('./host').HostSelfGateway
}

export interface SiteGatewayOption {
  id: number
  name: string
  enabled: boolean
  online: boolean
  hostCount: number
  defaultGroupId?: number
  defaultGroupName?: string
  selfHostId?: number
  selfHostName?: string
  selfHostIp?: string
}

export interface SiteGatewayEnrollment {
  enrollmentToken: string
  expiresAt: string
}

export const listSiteGateways = (options?: { skipErrorMessage?: boolean }): Promise<SiteGateway[]> =>
  request.get('/api/v1/site-gateways', options)

export const listSiteGatewayOptions = (): Promise<SiteGatewayOption[]> =>
  request.get('/api/v1/site-gateways/options', { skipErrorMessage: true })

export const upgradeSiteGateway = (id: number, version: string) =>
  request.post(`/api/v1/site-gateways/${id}/upgrade`, { version })

export const listSiteGatewayUpgradeHistory = (id: number): Promise<SiteGatewayUpgrade[]> =>
  request.get(`/api/v1/site-gateways/${id}/upgrades`, { skipErrorMessage: true })

export const listSiteGatewayInstallers = (): Promise<SiteGatewayInstaller[]> =>
  request.get('/api/v1/site-gateways/installers', { skipErrorMessage: true })

export const createSiteGateway = (data: {
  name: string
  url: string
  defaultGroupId?: number
  autoCreateGroup?: boolean
  parentGroupId?: number
}): Promise<SiteGatewayEnrollment & {
  gateway: Pick<SiteGateway, 'id' | 'name' | 'enabled' | 'defaultGroupId'>
}> =>
  request.post('/api/v1/site-gateways', data)

export const updateSiteGateway = (
  id: number,
  data: {
    name?: string
    defaultGroupId?: number
    autoCreateGroup?: boolean
    parentGroupId?: number
    syncHosts?: boolean
    onlyUngrouped?: boolean
  }
): Promise<{ gateway: SiteGateway; movedCount: number; totalCount: number }> =>
  request.put(`/api/v1/site-gateways/${id}`, data)

export const syncSiteGatewayGroup = (
  id: number,
  data?: { onlyUngrouped?: boolean }
): Promise<{ movedCount: number; totalCount: number }> =>
  request.post(`/api/v1/site-gateways/${id}/sync-group`, data || {})

export const rotateSiteGateway = (id: number): Promise<SiteGatewayEnrollment> =>
  request.post(`/api/v1/site-gateways/${id}/rotate`)

export const enableSiteGateway = (id: number, enabled: boolean) =>
  request.put(`/api/v1/site-gateways/${id}/enabled`, { enabled })

export const deleteSiteGateway = (id: number) =>
  request.delete(`/api/v1/site-gateways/${id}`)

export const setSiteGatewaySelfHost = (id: number, hostId: number) =>
  request.put(`/api/v1/site-gateways/${id}/self-host`, { hostId })

export const listSiteGatewayHosts = (id: number): Promise<SiteGatewayHost[]> =>
  request.get(`/api/v1/site-gateways/${id}/hosts`, { skipErrorMessage: true })

export const bindSiteGatewayHost = (hostId: number, gatewayId: number) =>
  request.put(`/api/v1/hosts/${hostId}/agent/site-gateway`, { gatewayId })

export const preflightSiteGatewayHost = (hostId: number) =>
  request.post(`/api/v1/hosts/${hostId}/agent/site-preflight`, undefined, { skipErrorMessage: true })

export const preflightSiteGatewayDesktop = (hostId: number) =>
  request.post<{ siteGatewayName: string }>(`/api/v1/hosts/${hostId}/desktop/site-preflight`, undefined, { skipErrorMessage: true })
