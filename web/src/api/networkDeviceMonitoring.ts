import request from '@/utils/request'
import type { NetworkDeviceType } from './networkDevice'

export type NetworkCollectionStatus = 'disabled' | 'paused' | 'waiting' | 'ok' | 'stale' | 'failed'
export type NetworkPortState = 'up' | 'down' | 'disabled' | 'unknown' | 'missing'

export interface NetworkPort {
  index: number
  name: string
  alias: string
  interfaceType?: number
  key: boolean
  state: NetworkPortState
  speed: number
  speedDowngraded?: boolean
  ipAddresses?: string[]
  zone?: string
  trunkName?: string
  trunkStatus?: string
  pppoeDialer?: string
  inBps: number | null
  outBps: number | null
  errorRate: number | null
  discardRate: number | null
  broadcastRate?: number | null
  multicastRate?: number | null
  inErrorsTotal?: number | null
  outErrorsTotal?: number | null
  inDiscardsTotal?: number | null
  outDiscardsTotal?: number | null
  peakUtilization24h?: number | null
}

export interface NetworkComponentHealth {
  normal: number
  abnormal: number
  standby: number
  unknown: number
}

export interface NetworkDeviceHealth {
  systemName?: string
  description?: string
  model?: string
  version?: string
  uptimeTicks: number
  cpuPercent?: number
  memoryPercent?: number
  temperatureC?: number
  fans?: NetworkComponentHealth
  power?: NetworkComponentHealth
  activeSessions?: number
  newSessionsPerSecond?: number
  tcpSessions?: number
  udpSessions?: number
  icmpSessions?: number
  sampledAt: string
  stale: boolean
  waitingForHealth: boolean
  partial?: boolean
}

export interface NetworkMonitoringDevice {
  id: number
  name: string
  address: string
  deviceType: NetworkDeviceType
  status: NetworkCollectionStatus
  lastError: string
  lastSuccessAt: string | null
  lastAttemptAt: string | null
  keyCount: number
  keyAbnormal: number
  truncated: boolean
  ports: NetworkPort[]
  health?: NetworkDeviceHealth
}

export interface NetworkMonitorSettings {
  enabled: boolean
  credentialId: number
  port: number
  auth: string
  privacy: string
  context: string
}

export interface NetworkLinkEvent {
  id: number
  interfaceIndex: number
  interfaceName: string
  kind: 'down' | 'recovered'
  occurredAt: string
  delivery?: 'pending' | 'success' | 'failed' | 'cancelled'
}

export interface NetworkDeviceAlertEvent {
  id: number
  alertKey: string
  alertType: string
  kind: 'firing' | 'recovered' | 'event'
  severity: 'critical' | 'warning' | 'info'
  target: string
  summary: string
  detail: string
  occurredAt: string
  delivery?: 'pending' | 'success' | 'failed' | 'cancelled'
}

export interface NetworkAlertPolicy {
  channelId: number
  cpuThreshold: number
  memoryThreshold: number
  temperatureThreshold: number
  utilizationThreshold: number
  vpnPoolThreshold: number
  certExpireDays: number
  errorRateEnabled: boolean
  rebootEnabled: boolean
  hardwareEnabled: boolean
  unsavedConfigEnabled: boolean
  pppoeDownEnabled: boolean
  publicIpChangeEnabled: boolean
  ipsecDownEnabled: boolean
}

export interface NetworkDeviceCertificate {
  subject?: string
  notBefore?: string
  notAfter?: string
  daysRemaining?: number
}

export interface NetworkVPNIPPool {
  name: string
  status?: string
  total: number
  used: number
  idle: number
  expired: number
  conflict: number
  disabled: number
}

export interface NetworkDiscardCounter {
  reason: string
  count: number
  ratePerSec?: number | null
}

export interface NetworkPPPoESession {
  id: string
  dialer: string
  bundle?: string
  interface: string
  state: string
  acName?: string
}

export interface NetworkIPsecSummary {
  ikeSaCount: number
  ipsecSaCount: number
  tunnels?: { connId?: string; peer: string; vpn?: string; flags?: string; phase?: string }[]
}

export interface NetworkFirewallInspection {
  inspectedAt?: string
  interfaceZones?: Record<string, string>
  interfaceIPs?: { interface: string; ipMask?: string; physical: string; protocol: string; vpn?: string }[]
  ethTrunks?: {
    name: string
    workingMode?: string
    status: string
    upPorts: number
    members?: { name: string; flags?: string; status: string; portType?: string; weight?: number }[]
  }[]
  healthchecks?: { name: string; state: string; up: number; down: number; init: number }[]
  natAddressGroups?: { name: string; id: number; mode?: string; status?: string; referenceCount: number; sections?: string[] }[]
  temperatureSensors?: { id: number; name: string; status: string; minorC: number; majorC: number; fatalC: number; currentC: number }[]
  fansDetail?: { name: string; present: boolean; status: string; speedPercent: number; speedRpm: number; mode?: string; airflow?: string }[]
  powerDetail?: { name: string; present: boolean; mode?: string; state: string; currentA: number; voltageV: number; actualWatts: number; ratedWatts: number; leftWatts: number }[]
  hrp?: { enabled: boolean; role: string; summary?: string }
  license?: { activated: boolean; status: string; expireAt?: string }
  configStatus?: { consistent?: boolean; manualSavedAt?: string; autoSavedAt?: string; summary?: string }
  routingStats?: { summaryPrefixes: number; totalRoutes: number; activeRoutes: number; protocols?: { protocol: string; total: number; active: number }[] }
  blacklistCount?: number
  hardwareSpec?: { memoryMB: number; flashMB: number; startupTime?: string; boardType?: string }
  publicIpChanges?: { interface: string; oldIp: string; newIp: string; detectedAt: string }[]
}

export interface NetworkFirewallTelemetry {
  inspectedAt?: string | null
  certificate?: NetworkDeviceCertificate
  ipPools?: NetworkVPNIPPool[]
  systemDiscards?: NetworkDiscardCounter[]
  totalDiscardRate?: number | null
  categoryDiscardRates?: Record<string, number>
  pppoeSessions?: NetworkPPPoESession[]
  ipsec?: NetworkIPsecSummary
  inspection?: NetworkFirewallInspection
}

export interface NetworkVPNPortal {
  id: number
  name: string
  target: string
  status: string
  location: string
  lastCheck: string | null
  responseTime: number | null
}

export interface NetworkMonitorDetail {
  device: NetworkMonitoringDevice
  settings: NetworkMonitorSettings | null
  canManage: boolean
  canConfigure: boolean
  linkEvents: NetworkLinkEvent[]
  deviceAlerts?: NetworkDeviceAlertEvent[]
  alertPolicy?: NetworkAlertPolicy | null
  linkChannelId: number
  canConfigureLinkAlerts: boolean
  vpnPortal?: NetworkVPNPortal
  portalUnavailable?: boolean
  canConfigurePortal?: boolean
  telemetry?: NetworkFirewallTelemetry | null
}

export interface NetworkTrafficPoint {
  time: number
  inBps: number | null
  outBps: number | null
  inUtilization: number | null
  outUtilization: number | null
  errorRate: number | null
  discardRate: number | null
  broadcastRate?: number | null
  multicastRate?: number | null
}

export interface NetworkHealthPoint {
  time: number
  cpuPercent: number | null
  memoryPercent: number | null
  temperatureC: number | null
}

export interface NetworkSessionPoint {
  time: number
  activeSessions: number | null
  newSessionsPerSecond: number | null
  tcpSessions?: number | null
  udpSessions?: number | null
  icmpSessions?: number | null
}

export interface NetworkDiscardPoint {
  time: number
  total: number | null
  ttlExceed: number | null
  serviceManageDeny: number | null
  car: number | null
  fragment: number | null
  sessionLimit: number | null
  nat: number | null
  slb: number | null
  other: number | null
}

export type NetworkTrafficRange = '1h' | '24h' | '7d'
export type NetworkTrendMetric = 'traffic' | 'utilization' | 'packets' | 'nonunicast'

export interface NetworkVPNSettings {
  enabled: boolean
  credentialId: number
  port: number
  fingerprint: string
}

export interface NetworkVPNUser {
  gateway: string
  username: string
  assignedIp: string
  clientIp?: string
  authMode?: string
  tunnelMode?: string
  upstreamMB?: number
  downstreamMB?: number
  group?: string
  role?: string
  loginAt: string
}

export interface NetworkVPNDetail {
  status: NetworkCollectionStatus
  count: number | null
  lastSuccessAt?: string | null
  lastError?: string
  canViewUsers: boolean
  canConfigure: boolean
  gateways?: { name: string; count: number }[]
  ipPools?: NetworkVPNIPPool[]
  certificate?: NetworkDeviceCertificate
  users?: NetworkVPNUser[]
  settings?: NetworkVPNSettings
}

export interface NetworkVPNPoint {
  time: number
  count: number | null
}

export interface NetworkVPNGatewayTrend {
  name: string
  points: NetworkVPNPoint[]
}

const path = '/api/v1/network-device-monitoring'
export const getNetworkMonitoring = () => request.get<NetworkMonitoringDevice[]>(path, { skipErrorMessage: true })
export const getNetworkMonitorDetail = (id: number) => request.get<NetworkMonitorDetail>(`${path}/${id}`, { skipErrorMessage: true })
export const saveNetworkMonitorSettings = (id: number, data: NetworkMonitorSettings) => request.put<void>(`${path}/${id}/settings`, data)
export const saveNetworkKeyInterface = (id: number, port: NetworkPort) =>
  request.put<void>(`${path}/${id}/key-interface`, { index: port.index, name: port.name, enabled: !port.key })
export const getNetworkTraffic = (id: number, index: number, range: NetworkTrafficRange, event?: number) =>
  request.get<{ range: NetworkTrafficRange; points: NetworkTrafficPoint[]; event: NetworkLinkEvent | null }>(`${path}/${id}/trend`, {
    params: { interface: index, range, event }, skipErrorMessage: true
  })
export const getNetworkHealthTrend = (id: number, range: NetworkTrafficRange) =>
  request.get<{ range: NetworkTrafficRange; points: NetworkHealthPoint[] }>(`${path}/${id}/health-trend`, {
    params: { range }, skipErrorMessage: true
  })
export const listNetworkLinkChannels = () =>
  request.get<{ id: number; name: string; channelType: string }[]>(`${path}/link-channels`, { skipErrorMessage: true })
export const saveNetworkLinkChannel = (id: number, channelId: number) =>
  request.put<void>(`${path}/${id}/link-alerts/settings`, { channelId })
export const saveNetworkAlertPolicy = (id: number, policy: NetworkAlertPolicy) =>
  request.put<void>(`${path}/${id}/alert-policy`, policy)
export const triggerNetworkInspection = (id: number) =>
  request.post<void>(`${path}/${id}/inspect`, {})
export const listVPNPortalProbes = () =>
  request.get<Pick<NetworkVPNPortal, 'id' | 'name' | 'target'>[]>('/api/v1/plugins/monitor/availability/https-options', { skipErrorMessage: true })
export const saveNetworkVPNPortal = (id: number, monitorId: number) =>
  request.put<void>(`${path}/${id}/vpn/portal`, { monitorId })
export const getNetworkSessionTrend = (id: number, range: NetworkTrafficRange) =>
  request.get<{ range: NetworkTrafficRange; points: NetworkSessionPoint[] }>(`${path}/${id}/session-trend`, {
    params: { range }, skipErrorMessage: true
  })
export const getNetworkDiscardTrend = (id: number, range: NetworkTrafficRange) =>
  request.get<{ range: NetworkTrafficRange; points: NetworkDiscardPoint[] }>(`${path}/${id}/discard-trend`, {
    params: { range }, skipErrorMessage: true
  })
export const getNetworkVPN = (id: number) => request.get<NetworkVPNDetail>(`${path}/${id}/vpn`, { skipErrorMessage: true })
export const saveNetworkVPNSettings = (id: number, data: NetworkVPNSettings) => request.put<void>(`${path}/${id}/vpn/settings`, data)
export const getNetworkVPNTrend = (id: number, range: NetworkTrafficRange) =>
  request.get<{ points: NetworkVPNPoint[]; gateways?: NetworkVPNGatewayTrend[] }>(`${path}/${id}/vpn/trend`, { params: { range }, skipErrorMessage: true })
