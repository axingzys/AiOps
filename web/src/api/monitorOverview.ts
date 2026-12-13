import request from '@/utils/request'

export type MonitorOverviewScopeType = 'all' | 'direct' | 'site' | 'group'
export type MonitorOverviewRange = '1h' | '6h' | '24h'

export interface OverviewAppliedScope {
  type: MonitorOverviewScopeType
  id: number
  label: string
}

export interface OverviewDatasourceStatus {
  configured: boolean
  available: boolean
  degraded: boolean
  message?: string
}

export interface OverviewCapabilities {
  hosts: boolean
  hostAlerts: boolean
  availability: boolean
  networkDevices: boolean
  databases: boolean
  appLogs: boolean
  fileBackups: boolean
  hostInspection: boolean
  siteGateways: boolean
  hostManage: boolean
  kubernetes?: boolean
}

export interface OverviewSiteScopeOption {
  id: number
  name: string
  online: boolean
  enabled: boolean
  hostCount: number
}

export interface OverviewGroupOption {
  id: number
  parentId: number
  name: string
  pathName: string
  category: string
  depth: number
  hostCount: number
}

export interface OverviewScopeCatalog {
  totalHosts: number
  directHostCount: number
  siteGateways: OverviewSiteScopeOption[]
  assetGroups: OverviewGroupOption[]
}

export interface OverviewPulseCards {
  healthScore: number
  posture: 'healthy' | 'warning' | 'critical' | 'degraded' | string
  postureText: string
  dataIncomplete?: boolean
  failedDomains?: string[]
  deductions: string[]
  activeAlertTotal: number
  criticalAlerts: number
  warningAlerts: number
  unackedAlerts: number
  totalAssetHosts: number
  monitoredHosts: number
  healthyHosts: number
  warningHosts: number
  criticalHosts: number
  offlineHosts: number
  linuxHosts: number
  windowsHosts: number
  agentOnlineRate: number
  enabledSiteGateways: number
  onlineSiteGateways: number
  offlineSiteGateways: number
  availabilityEnabled: number
  availabilityUp: number
  availabilityDown: number
  availabilityRate?: number | null
  availabilityAvgMs?: number | null
  expiringCertCount: number
}

export interface OverviewIncidentBreakdown {
  total: number
  critical: number
  warning: number
  hostAlert: number
  siteGateway: number
  availability: number
  networkDevice: number
  applicationLog: number
  fileBackup: number
  kubernetes?: number
  database?: number
}

export interface OverviewIncidentItem {
  key: string
  source:
    | 'host_alert'
    | 'site_gateway'
    | 'availability'
    | 'network_device'
    | 'application_log'
    | 'file_backup'
    | 'kubernetes'
    | 'database'
    | string
  sourceLabel: string
  severity: 'critical' | 'warning' | string
  severityText: string
  title: string
  target: string
  summary: string
  metric?: string
  currentText?: string
  thresholdText?: string
  startedAt: string
  durationSeconds: number
  durationText: string
  hostId?: number
  siteGatewayId?: number
  databaseId?: number
  databaseName?: string
  incidentId?: number
  acknowledged: boolean
  acknowledgedBy?: string
  canAck: boolean
  jumpPath: string
  jumpQuery?: Record<string, string>
}

export interface OverviewSiteCard {
  kind: 'gateway' | 'direct'
  id: number
  name: string
  url?: string
  version?: string
  enabled: boolean
  online: boolean
  statusText: string
  heartbeatAgeSec?: number
  heartbeatText: string
  metricsStatus: 'up' | 'down' | 'missing' | 'unknown' | 'direct' | string
  totalHosts: number
  onlineHosts: number
  offlineHosts: number
  warningHosts: number
  firingAlerts: number
  selfHostId?: number
  selfHostName?: string
  selfHostIp?: string
  selfCpuUsage?: number
  selfMemoryUsage?: number
  defaultGroupId?: number
  defaultGroupName?: string
}

export interface OverviewClusterTrendItem {
  timestamp: number
  time: string
  cpuAvg?: number | null
  cpuMax?: number | null
  memoryAvg?: number | null
  memoryMax?: number | null
}

export interface OverviewClusterTrend {
  range: string
  stepSeconds: number
  source: 'prometheus' | 'snapshot' | string
  points: OverviewClusterTrendItem[]
}

export interface OverviewHotspotHost {
  hostId: number
  name: string
  ip: string
  osType: string
  roleTag?: string
  parentHostName?: string
  healthStatus: string
  zoneLabel: string
  groupName?: string
  siteGatewayId?: number
  value: number
  displayValue: string
  secondaryLabel?: string
  secondaryValue?: string
  topMountPoint?: string
  topMountUsage?: number
  readOnlyMount?: boolean
  unit: string
  percent: number
  severity: 'normal' | 'warning' | 'critical' | string
  sparkline: number[]
  activeAlerts: number
  canOpenTerminal: boolean
  canOpenDesktop: boolean
}

export interface OverviewOfflineHost {
  hostId: number
  name: string
  ip: string
  osType: string
  roleTag?: string
  parentHostName?: string
  zoneLabel: string
  groupName?: string
  siteGatewayId?: number
  offlineDurationSec: number
  offlineText: string
  lastError?: string
  activeAlerts: number
  canOpenTerminal: boolean
  canOpenDesktop: boolean
}

export interface OverviewHotspots {
  cpu: OverviewHotspotHost[]
  memory: OverviewHotspotHost[]
  disk: OverviewHotspotHost[]
  diskIo: OverviewHotspotHost[]
  network: OverviewHotspotHost[]
  offline?: OverviewOfflineHost[]
}

export interface OverviewProbeItem {
  id: number
  name: string
  type: string
  target: string
  status: string
  responseTime?: number
  message?: string
}

export interface OverviewCertificateItem {
  monitorId: number
  name: string
  target: string
  expiresAt: string
  daysLeft: number
  severity: 'critical' | 'warning' | string
}

export interface OverviewAvailabilityDomain {
  authorized: boolean
  configured: boolean
  total: number
  enabled: number
  up: number
  down: number
  maintenance: number
  unknown: number
  availabilityRate?: number | null
  avgResponseMs?: number | null
  expiringCertTotal?: number
  abnormalProbes: OverviewProbeItem[]
  slowestProbes: OverviewProbeItem[]
  expiringCerts: OverviewCertificateItem[]
}

export interface OverviewNetworkInterface {
  deviceId: number
  deviceName: string
  deviceType: string
  interfaceIndex: number
  interfaceName: string
  status: string
  inBps: number
  outBps: number
  trafficText: string
  utilizationPercent?: number
}

export interface OverviewNetworkDomain {
  authorized: boolean
  configured: boolean
  totalDevices: number
  enabledMonitors: number
  healthyDevices: number
  abnormalDevices: number
  activeAlerts: number
  topInterfaces: OverviewNetworkInterface[]
}

export interface OverviewDatabaseDomain {
  authorized: boolean
}

export interface OverviewLogsAndBackupsDomain {
  logsAuthorized: boolean
  logsConfigured: boolean
  logSourcesTotal: number
  logSourcesHealthy: number
  logRulesEnabled: number
  logFiringAlerts: number
  backupAuthorized: boolean
  backupConfigured: boolean
  backupPolicies: number
  backupEnabled: number
  backupSuccess24h: number
  backupFailed24h: number
  backupFiring: number
}

export interface OverviewK8sClusterBrief {
  id: number
  name: string
  version?: string
  status: 'healthy' | 'abnormal' | 'disabled' | string
  statusText: string
  nodeCount: number
  podCount: number
  alertCount: number
}

export interface OverviewKubernetesDomain {
  authorized: boolean
  configured: boolean
  totalClusters: number
  healthyClusters: number
  abnormalClusters: number
  totalNodes: number
  totalPods: number
  firingAlerts: number
  clusters: OverviewK8sClusterBrief[]
}

export interface OverviewDomainGrid {
  availability: OverviewAvailabilityDomain
  networkDevices: OverviewNetworkDomain
  databases: OverviewDatabaseDomain
  logsAndBackups: OverviewLogsAndBackupsDomain
  kubernetes?: OverviewKubernetesDomain
}

export interface MonitorOverviewResult {
  generatedAt: string
  scope: OverviewAppliedScope
  range: MonitorOverviewRange | string
  prometheusStatus: OverviewDatasourceStatus
  capabilities: OverviewCapabilities
  scopes: OverviewScopeCatalog
  pulse: OverviewPulseCards
  activeIncidents: OverviewIncidentItem[]
  incidentCounts: OverviewIncidentBreakdown
  siteMatrix: OverviewSiteCard[]
  clusterTrend: OverviewClusterTrend
  hotspots: OverviewHotspots
  domains: OverviewDomainGrid
}

export interface MonitorOverviewPulseResult {
  generatedAt: string
  posture: 'healthy' | 'warning' | 'critical' | 'degraded' | string
  postureText: string
  healthScore: number
  dataIncomplete?: boolean
  failedDomains?: string[]
  canViewOverview: boolean
  totalAssetHosts: number
  onlineAssetHosts: number
  offlineAssetHosts: number
  monitoredHosts: number
  onlineMonitoredHosts: number
  offlineMonitoredHosts: number
  totalSiteGateways: number
  onlineSiteGateways: number
  offlineSiteGateways: number
  activeAlertTotal: number
  criticalAlertCount: number
  warningAlertCount: number
  expiringCertCount: number
}

export const getMonitorOverview = (params?: {
  scopeType?: MonitorOverviewScopeType
  scopeId?: number
  range?: MonitorOverviewRange
  refresh?: boolean
}) => {
  return request.get<MonitorOverviewResult>('/api/v1/plugins/monitor/overview', {
    params: {
      scopeType: params?.scopeType || 'all',
      scopeId: params?.scopeId || undefined,
      range: params?.range || '1h',
      refresh: params?.refresh ? 1 : undefined,
    },
  })
}

export const getMonitorOverviewPulse = () => {
  return request.get<MonitorOverviewPulseResult>('/api/v1/plugins/monitor/overview/pulse', {
    skipErrorMessage: true,
  })
}

export function computeTrendYAxisMax(points: OverviewClusterTrendItem[], adaptive = true): number {
  if (!adaptive || !Array.isArray(points) || points.length === 0) return 100
  let peak = 0
  for (const pt of points) {
    for (const candidate of [pt.cpuAvg, pt.cpuMax, pt.memoryAvg, pt.memoryMax]) {
      if (typeof candidate === 'number' && Number.isFinite(candidate) && candidate > peak) {
        peak = candidate
      }
    }
  }
  if (peak <= 0) return 30
  if (peak <= 24) return 30
  if (peak <= 42) return 50
  if (peak <= 72) return 80
  return 100
}

export function buildNormalizedSparkCoords(
  values: number[],
  width: number,
  height: number,
  minSpanFloor = 0
): Array<{ x: number; y: number }> {
  if (!Array.isArray(values) || values.length === 0) return []
  const padY = 3
  const rawMin = Math.min(...values)
  const rawMax = Math.max(...values)
  const rawSpan = rawMax - rawMin
  const effectiveSpan = Math.max(rawSpan, minSpanFloor, rawSpan > 0.001 ? rawSpan : Math.max(rawMax, 1))
  let low = rawMin
  if (effectiveSpan > rawSpan) {
    const mid = (rawMin + rawMax) / 2
    low = Math.max(0, mid - effectiveSpan / 2)
  }
  return values.map((v, i) => {
    const x = values.length > 1 ? (i / (values.length - 1)) * width : width
    const norm = rawSpan <= 0.001 && minSpanFloor <= 0 ? 0.45 : Math.max(0, Math.min(1, (v - low) / effectiveSpan))
    const y = height - padY - norm * (height - padY * 2)
    return { x: Number(x.toFixed(1)), y: Number(y.toFixed(1)) }
  })
}

export function synthesizeDatabaseIncidents(
  instances: Array<{
    id: number
    name: string
    engine?: string
    engineName?: string
    endpoint?: string
    status: string
    statusLabel: string
    isAbnormal: boolean
    healthLevel?: string
    healthText?: string
    riskReasons?: string[]
    replicationHealth?: string
    lastError?: string
    host?: { hostId: number }
  }>
): OverviewIncidentItem[] {
  if (!Array.isArray(instances)) return []
  const out: OverviewIncidentItem[] = []
  for (const inst of instances) {
    if (!inst.isAbnormal) continue
    const isCrit =
      inst.healthLevel === 'critical' ||
      inst.status === 'unreachable' ||
      inst.status === 'permission_denied' ||
      inst.status === 'credential_missing' ||
      inst.replicationHealth === 'critical'
    const engineTag = inst.engineName || (inst.engine ? inst.engine.toUpperCase() : 'DB')
    const repBad = Boolean(inst.replicationHealth) && inst.replicationHealth !== 'healthy' && inst.replicationHealth !== 'ok'
    const reason =
      (inst.riskReasons && inst.riskReasons.length > 0 ? inst.riskReasons.join('；') : '') ||
      inst.lastError ||
      (repBad ? `主从复制状态异常 (${inst.replicationHealth})` : `数据库实例当前状态为「${inst.statusLabel}」`)
    out.push({
      key: `database:${inst.id}`,
      source: 'database',
      sourceLabel: '数据库',
      severity: isCrit ? 'critical' : 'warning',
      severityText: isCrit ? '紧急' : '警告',
      title: `${engineTag} ${inst.healthLevel === 'warning' && inst.status === 'ok' ? '亚健康预警' : '监控异常'} · ${inst.name}`,
      target: inst.endpoint || engineTag,
      summary: reason,
      currentText: inst.healthText || inst.statusLabel,
      thresholdText: '水位/复制/分片健康',
      startedAt: '实时巡检',
      durationSeconds: 0,
      durationText: '当前异常',
      hostId: inst.host?.hostId,
      databaseId: inst.id,
      databaseName: inst.name,
      acknowledged: false,
      canAck: false,
      jumpPath: '/monitor/databases',
      jumpQuery: {
        tab: 'diagnosis',
        instanceId: String(inst.id),
      },
    })
  }
  return out
}
