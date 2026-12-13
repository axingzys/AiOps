import request from '@/utils/request'
import type { AvailabilityMonitor } from '@/api/availability'

export interface DatabaseMonitoringMetrics {
  latencyMs?: number
  uptimeSeconds?: number
  connections?: number
  maxConnections?: number
  connectionUsagePercent?: number
  activeSessions?: number
  blockedClients?: number
  throughputPerSecond?: number
  throughputUnit?: 'QPS' | 'TPS' | 'OPS' | string
  hitRatePercent?: number
  slowQueriesDelta?: number
  slowQueriesTotal?: number
  deadlocksDelta?: number
  usedMemoryBytes?: number
  maxMemoryBytes?: number
  memoryUsagePercent?: number
  memoryUnlimited?: boolean
  keysCount?: number
  evictedDelta?: number
  clusterStatus?: 'green' | 'yellow' | 'red' | string
  nodeCount?: number
  activeShards?: number
  unassignedShards?: number
  docCount?: number
}

export interface DatabaseMonitoringHostBrief {
  hostId: number
  name: string
  ip: string
  osType: string
  online: boolean
  healthStatus: 'healthy' | 'warning' | 'critical' | 'offline' | string
  cpuUsage: number
  memoryUsage: number
  diskUsage: number
}

export interface DatabaseMonitoringInstance {
  id: number
  name: string
  hostIp?: string
  agentHostId?: number
  endpoint: string
  engine: string
  engineName: string
  category?: 'relational' | 'cache' | 'search' | 'document' | string
  categoryText?: string
  environment: string
  businessSystem?: string
  owner?: string
  version?: string
  role?: string
  roleText?: string
  collector?: 'server' | 'agent' | 'search_http' | string
  intervalSeconds?: number
  performanceSupported?: boolean
  topologySupported?: boolean
  canConfigure?: boolean
  canViewTopology?: boolean
  canViewCapacity?: boolean
  status: string
  healthLevel?: 'healthy' | 'warning' | 'critical' | 'unconfigured' | 'disabled' | string
  healthText?: string
  riskReasons?: string[]
  lastSuccessAt?: string
  lastAttemptAt?: string
  replicationHealth?: string
  replicationLagSeconds?: number
  capacitySizeBytes?: number
  capacitySizeText?: string
  metrics?: DatabaseMonitoringMetrics
  host?: DatabaseMonitoringHostBrief
}

export const listDatabaseMonitoringInstances = () =>
  request.get<DatabaseMonitoringInstance[]>('/api/v1/databases/monitoring')

export const databaseCollectionStatusText: Record<string, string> = {
  ok: '采集正常',
  disabled: '待启用采集',
  instance_disabled: '实例已停用',
  waiting: '等待首次采样',
  stale: '采集已超时',
  unreachable: '连接不可达',
  permission_denied: '采集权限不足',
  credential_missing: '采集凭据缺失',
  identity_mismatch: '采集目标不一致',
  sample_failed: '采集失败',
  incomplete: '部分节点缺失',
  database_scope: '库级诊断可用',
  unsupported: '按需拓扑巡检',
}

export const MESSAGING_MIDDLEWARE_PROBE_TYPES = new Set([
  'rabbitmq',
  'rabbitmq_queue',
  'kafka',
  'kafka_lag',
  'kafka_producer',
  'mqtt',
])

export const SERVICE_MIDDLEWARE_PROBE_TYPES = new Set([
  'mongodb',
  'grpc',
  'redis',
  'mysql',
  'postgres',
  'sqlserver',
  'oracle',
])

export const middlewareProbeTypeLabel: Record<string, string> = {
  rabbitmq: 'RabbitMQ 节点',
  rabbitmq_queue: 'RabbitMQ 队列积压',
  kafka: 'Kafka Broker',
  kafka_lag: 'Kafka 消费延迟',
  kafka_producer: 'Kafka 生产拨测',
  mqtt: 'MQTT 消息代理',
  mongodb: 'MongoDB 探针',
  grpc: 'gRPC 服务探针',
  redis: 'Redis 拨测',
  mysql: 'MySQL 拨测',
  postgres: 'PostgreSQL 拨测',
  sqlserver: 'SQL Server 拨测',
  oracle: 'Oracle 拨测',
}

export function isMiddlewareAvailabilityMonitor(item: Pick<AvailabilityMonitor, 'type'>): boolean {
  return MESSAGING_MIDDLEWARE_PROBE_TYPES.has(item.type) || SERVICE_MIDDLEWARE_PROBE_TYPES.has(item.type)
}

export function isMessagingAvailabilityMonitor(item: Pick<AvailabilityMonitor, 'type'>): boolean {
  return MESSAGING_MIDDLEWARE_PROBE_TYPES.has(item.type)
}

export function resolveInstanceCategory(row: Pick<DatabaseMonitoringInstance, 'category' | 'engine'>): string {
  if (row.category) return row.category
  switch (row.engine) {
    case 'redis':
      return 'cache'
    case 'elasticsearch':
    case 'opensearch':
      return 'search'
    case 'mongodb':
      return 'document'
    default:
      return 'relational'
  }
}

export function resolveInstanceHealthLevel(
  row: Pick<DatabaseMonitoringInstance, 'healthLevel' | 'status' | 'replicationHealth'>
): 'healthy' | 'warning' | 'critical' | 'unconfigured' | 'disabled' {
  if (
    row.healthLevel === 'healthy' ||
    row.healthLevel === 'warning' ||
    row.healthLevel === 'critical' ||
    row.healthLevel === 'unconfigured' ||
    row.healthLevel === 'disabled'
  ) {
    return row.healthLevel
  }
  if (row.status === 'instance_disabled') return 'disabled'
  if (row.status === 'disabled' || row.status === 'unsupported') return 'unconfigured'
  if (
    row.status === 'unreachable' ||
    row.status === 'permission_denied' ||
    row.status === 'credential_missing' ||
    row.status === 'identity_mismatch' ||
    row.replicationHealth === 'critical'
  ) {
    return 'critical'
  }
  if (
    row.status === 'stale' ||
    row.status === 'sample_failed' ||
    row.status === 'incomplete' ||
    row.replicationHealth === 'warning'
  ) {
    return 'warning'
  }
  return 'healthy'
}

export interface MiddlewareFleetSummary {
  totalManaged: number
  healthyCount: number
  attentionCount: number
  criticalCount: number
  warningCount: number
  unconfiguredCount: number
  totalThroughputPS: number
  topologyTotal: number
  topologyHealthy: number
  topologyIssue: number
  probeTotal: number
  probeEnabled: number
  probeNormal: number
  probeAbnormal: number
}

export function summarizeMiddlewareFleet(
  instances: DatabaseMonitoringInstance[],
  probes: Array<Pick<AvailabilityMonitor, 'enabled' | 'status' | 'type'>>
): MiddlewareFleetSummary {
  let healthyCount = 0
  let criticalCount = 0
  let warningCount = 0
  let unconfiguredCount = 0
  let totalThroughputPS = 0
  let topologyTotal = 0
  let topologyHealthy = 0
  let topologyIssue = 0

  for (const row of instances) {
    const level = resolveInstanceHealthLevel(row)
    if (level === 'disabled') continue
    if (level === 'critical') criticalCount++
    else if (level === 'warning') warningCount++
    else if (level === 'unconfigured') unconfiguredCount++
    else healthyCount++

    const tp = row.metrics?.throughputPerSecond
    if (typeof tp === 'number' && Number.isFinite(tp) && tp > 0) {
      totalThroughputPS += tp
    }

    if (row.replicationHealth) {
      topologyTotal++
      if (row.replicationHealth === 'healthy' || row.replicationHealth === 'ok') topologyHealthy++
      else if (row.replicationHealth === 'warning' || row.replicationHealth === 'critical') topologyIssue++
    } else if (row.metrics?.clusterStatus) {
      topologyTotal++
      if (row.metrics.clusterStatus === 'green') topologyHealthy++
      else topologyIssue++
    }
  }

  let probeEnabled = 0
  let probeNormal = 0
  let probeAbnormal = 0
  for (const p of probes) {
    if (!p.enabled) continue
    probeEnabled++
    if (p.status === 'normal' || p.status === 'up') probeNormal++
    else if (p.status === 'abnormal' || p.status === 'down') probeAbnormal++
  }

  const activeInstances = instances.filter(i => resolveInstanceHealthLevel(i) !== 'disabled').length

  return {
    totalManaged: activeInstances + probes.length,
    healthyCount: healthyCount + probeNormal,
    attentionCount: criticalCount + warningCount + probeAbnormal,
    criticalCount: criticalCount + probeAbnormal,
    warningCount,
    unconfiguredCount,
    totalThroughputPS: Math.round(totalThroughputPS * 10) / 10,
    topologyTotal,
    topologyHealthy,
    topologyIssue,
    probeTotal: probes.length,
    probeEnabled,
    probeNormal,
    probeAbnormal,
  }
}

export interface SearchIndexSummaryRow {
  index: string
  primaryShards: number
  replicaShards: number
  startedShards: number
  unassignedShards: number
  docs: number
  storeBytes: number
  storeSizeText: string
  health: 'green' | 'yellow' | 'red'
}

export function formatBytesCompact(bytes?: number | null): string {
  if (bytes === undefined || bytes === null || !Number.isFinite(bytes) || bytes < 0) return '—'
  if (bytes === 0) return '0 B'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let val = bytes
  let idx = 0
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx++
  }
  return `${val.toFixed(val >= 10 || idx === 0 ? 1 : 2)} ${units[idx]}`
}

export function aggregateSearchIndicesFromShards(
  shards: Array<{
    index: string
    shard: string
    primary: boolean
    state: string
    docs: number
    storeBytes: number
  }>
): SearchIndexSummaryRow[] {
  if (!Array.isArray(shards) || shards.length === 0) return []
  const map = new Map<string, SearchIndexSummaryRow>()
  for (const s of shards) {
    const name = (s.index || '').trim()
    if (!name) continue
    let row = map.get(name)
    if (!row) {
      row = {
        index: name,
        primaryShards: 0,
        replicaShards: 0,
        startedShards: 0,
        unassignedShards: 0,
        docs: 0,
        storeBytes: 0,
        storeSizeText: '0 B',
        health: 'green',
      }
      map.set(name, row)
    }
    const isStarted = (s.state || '').toUpperCase() === 'STARTED'
    if (s.primary) {
      row.primaryShards++
      row.docs += Math.max(0, Number(s.docs || 0))
      if (!isStarted) {
        row.health = 'red'
      }
    } else {
      row.replicaShards++
      if (!isStarted && row.health !== 'red') {
        row.health = 'yellow'
      }
    }
    if (isStarted) {
      row.startedShards++
    } else {
      row.unassignedShards++
    }
    row.storeBytes += Math.max(0, Number(s.storeBytes || 0))
  }
  const list = Array.from(map.values())
  for (const r of list) {
    r.storeSizeText = formatBytesCompact(r.storeBytes)
  }
  list.sort((a, b) => {
    const sev = (h: string) => (h === 'red' ? 2 : h === 'yellow' ? 1 : 0)
    if (sev(b.health) !== sev(a.health)) return sev(b.health) - sev(a.health)
    if (b.storeBytes !== a.storeBytes) return b.storeBytes - a.storeBytes
    return a.index.localeCompare(b.index)
  })
  return list
}
