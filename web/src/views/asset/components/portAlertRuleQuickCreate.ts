import type { HostAlertRule, HostAlertWatchConfig } from '@/api/monitor-host'
import {
  hostDisplayTarget,
  requireHostId,
  ruleAppliesToHost,
  sanitizeWatchIDPart,
  shortStableHash
} from './processAlertRuleQuickCreate'
import type { ProcessAlertHostContext } from './processAlertRuleQuickCreate'

export type PortAlertMetric = 'port_listen'
export type PortAddressMode = 'any' | 'exact'
export type PortAlertHostContext = ProcessAlertHostContext

export interface PortAlertRow {
  protocol?: string
  listenAddr?: string
  address?: string
  port?: number | string
  name?: string
  displayName?: string
  processName?: string
  command?: string
  pid?: number
}

export interface PortAlertBuildOptions {
  addressMode?: PortAddressMode
}

export interface PortAlertRuleOption {
  metric: PortAlertMetric
  label: string
  description: string
  severity: HostAlertRule['severity']
  threshold: number
  recoverThreshold: number
  windowSeconds: number
  aggregation: NonNullable<HostAlertRule['aggregation']>
  triggerCount: number
  triggerTotal: number
  recoverCount: number
  repeatInterval: number
}

export const portAlertRuleOption: PortAlertRuleOption = {
  metric: 'port_listen',
  label: '端口监听',
  description: '匹配端口监听数量低于 1 时触发，适合关键服务端口不可退出的场景。',
  severity: 'critical',
  threshold: 1,
  recoverThreshold: 1,
  windowSeconds: 180,
  aggregation: 'last',
  triggerCount: 1,
  triggerTotal: 1,
  recoverCount: 2,
  repeatInterval: 600
}

const firstNonEmpty = (values: Array<string | number | null | undefined>) => {
  for (const value of values) {
    const text = String(value ?? '').trim()
    if (text) return text
  }
  return ''
}

export const normalizePortProtocol = (value?: string | null) => {
  const protocol = String(value || '').trim().toLowerCase()
  return protocol || 'tcp'
}

export const normalizeListenAddress = (port: PortAlertRow) => {
  return firstNonEmpty([port.listenAddr, port.address]).replace(/^\[|\]$/g, '')
}

export const normalizePortNumber = (value?: number | string | null) => {
  const port = Number(value || 0)
  if (!Number.isFinite(port)) return 0
  const normalized = Math.trunc(port)
  return normalized >= 1 && normalized <= 65535 ? normalized : 0
}

export const portDisplayName = (port: PortAlertRow) => {
  return firstNonEmpty([
    port.displayName,
    port.name,
    port.processName,
    port.pid ? `PID ${port.pid}` : ''
  ]) || '未知进程'
}

export const portCommand = (port: PortAlertRow) => {
  return String(port.command || '').trim()
}

export const isWildcardListenAddress = (value?: string | null) => {
  const address = String(value || '').trim()
  return address === '' || address === '*' || address === '0.0.0.0' || address === '::'
}

export const portAddressForMode = (port: PortAlertRow, addressMode: PortAddressMode) => {
  if (addressMode === 'any') return ''
  return normalizeListenAddress(port)
}

export const portEndpointText = (port: PortAlertRow, addressMode: PortAddressMode = 'any') => {
  const protocol = normalizePortProtocol(port.protocol).toUpperCase()
  const portNumber = normalizePortNumber(port.port)
  const address = portAddressForMode(port, addressMode)
  if (!address) return `${protocol} *:${portNumber || '-'}`
  return `${protocol} ${address}:${portNumber || '-'}`
}

export const buildPortWatchID = (
  host: PortAlertHostContext,
  port: PortAlertRow,
  options: PortAlertBuildOptions = {}
) => {
  const addressMode = options.addressMode || 'any'
  const hostId = Number(host.id || 0)
  const hostPart = hostId ? `host_${hostId}` : sanitizeWatchIDPart(hostDisplayTarget(host))
  const protocol = normalizePortProtocol(port.protocol)
  const portNumber = normalizePortNumber(port.port)
  const address = portAddressForMode(port, addressMode)
  const addressPart = address ? sanitizeWatchIDPart(address) : 'any'
  const hash = shortStableHash([
    hostId || hostDisplayTarget(host),
    protocol,
    address || '*',
    portNumber
  ].join('|'))

  return `port_${hostPart}_${protocol}_${addressPart}_${portNumber || 'unknown'}_${hash}`
}

export const buildPortWatchConfig = (
  host: PortAlertHostContext,
  port: PortAlertRow,
  options: PortAlertBuildOptions = {}
): HostAlertWatchConfig => {
  const addressMode = options.addressMode || 'any'
  const address = portAddressForMode(port, addressMode)
  const watchConfig: HostAlertWatchConfig = {
    watchId: buildPortWatchID(host, port, { addressMode }),
    type: 'port',
    protocol: normalizePortProtocol(port.protocol),
    port: normalizePortNumber(port.port),
    minCount: 1
  }

  if (address) {
    watchConfig.address = address
  }

  return watchConfig
}

export const buildPortAlertRulePayload = (
  host: PortAlertHostContext,
  port: PortAlertRow,
  options: PortAlertBuildOptions = {}
): HostAlertRule => {
  const hostId = requireHostId(host)
  const portNumber = normalizePortNumber(port.port)
  if (!portNumber) {
    throw new Error('Port alert quick-create requires a valid port number')
  }

  const addressMode = options.addressMode || 'any'
  const watchConfig = buildPortWatchConfig(host, port, { addressMode })
  const target = hostDisplayTarget(host)
  const endpoint = portEndpointText(port, addressMode)

  return {
    name: `${target} ${endpoint} ${portAlertRuleOption.label}`,
    hostId,
    hostIds: [hostId],
    metric: portAlertRuleOption.metric,
    threshold: portAlertRuleOption.threshold,
    recoverThreshold: portAlertRuleOption.recoverThreshold,
    alertInterval: portAlertRuleOption.repeatInterval,
    windowSeconds: portAlertRuleOption.windowSeconds,
    aggregation: portAlertRuleOption.aggregation,
    triggerCount: portAlertRuleOption.triggerCount,
    triggerTotal: portAlertRuleOption.triggerTotal,
    recoverCount: portAlertRuleOption.recoverCount,
    repeatInterval: portAlertRuleOption.repeatInterval,
    datasource: 'agent_snapshot',
    dimensionKey: 'watch_id',
    dimensionValue: watchConfig.watchId,
    noDataPolicy: 'ignore',
    severity: portAlertRuleOption.severity,
    enabled: true,
    watchConfig,
    description: addressMode === 'any'
      ? '由主机采集详情监听端口行生成，匹配任意监听地址。'
      : '由主机采集详情监听端口行生成，匹配当前监听地址。'
  }
}

export const ruleMatchesPortWatch = (
  rule: HostAlertRule,
  hostId: number | string | null | undefined,
  watchId: string
) => {
  const targetWatchId = String(watchId || '').trim()
  if (!targetWatchId) return false
  if (!ruleAppliesToHost(rule, hostId)) return false
  if (rule.metric !== portAlertRuleOption.metric) return false

  return [rule.dimensionValue, rule.watchConfig?.watchId]
    .some(value => String(value || '').trim() === targetWatchId)
}
