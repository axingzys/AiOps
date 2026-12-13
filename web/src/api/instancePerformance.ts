import request from '@/utils/request'

export const instancePerformanceRanges = ['15m', '1h', '24h', '7d', '15d'] as const
export type InstancePerformanceRange = typeof instancePerformanceRanges[number]
export type InstancePerformanceEngine = 'mysql' | 'postgresql' | 'redis'

export function supportsInstancePerformance(engine: unknown): engine is InstancePerformanceEngine {
  return engine === 'mysql' || engine === 'postgresql' || engine === 'redis'
}

export interface InstancePerformanceValues {
  connections?: number
  activeThreads?: number
  qps?: number
  receivedBytesPerSecond?: number
  sentBytesPerSecond?: number
  selectPerSecond?: number
  insertPerSecond?: number
  updatePerSecond?: number
  deletePerSecond?: number
  bufferHitPercent?: number
  diskTempPercent?: number
  slowQueriesDelta?: number
  windowSeconds?: number
  activeSessions?: number
  transactionsPerSecond?: number
  commitsPerSecond?: number
  rollbacksPerSecond?: number
  tempBytesPerSecond?: number
  deadlocksDelta?: number
  opsPerSecond?: number
  blockedClients?: number
  usedMemoryBytes?: number
  maxMemoryBytes?: number
  keys?: number
  hitsPercent?: number
  evictedDelta?: number
  expiredDelta?: number
  evictedPerSecond?: number
  expiredPerSecond?: number
}

export interface InstancePerformancePoint {
  at: string
  values: InstancePerformanceValues | null
  aggregate?: {
    average?: InstancePerformanceValues
    peak?: InstancePerformanceValues
    sampleCount: number
    failedCount: number
  }
}

export type InstancePerformanceCollector = 'server' | 'agent'

export interface InstancePerformanceAgent {
  hostId: number
  name: string
  address: string
  version: string
  supported: boolean
}

export interface InstancePerformanceAgentTarget {
  hostId: number
  hostName: string
  address: string
  credentialRef: string
  revision: string
}

export interface InstancePerformanceAgentTrial extends InstancePerformanceAgentTarget {
  expiresAt: string
  sampledAt?: string
  result?: { status: InstancePerformanceResult['status']; version?: string; latencyMs?: number }
}

export interface InstancePerformanceSettings {
  enabled: boolean
  intervalSeconds: number
  collector?: InstancePerformanceCollector
  trialRevision?: string
  agentCapacityEnabled?: boolean
}

export interface InstancePerformanceResult extends InstancePerformanceSettings {
  instanceId: number
  engine: InstancePerformanceEngine
  canConfigure: boolean
  canConfigureCapacity: boolean
  agentCapacityEnabled: boolean
  agentCapacityStatus?: string
  collector: InstancePerformanceCollector
  agentHostId?: number
  agentHostName?: string
  agentTarget?: InstancePerformanceAgentTarget
  agentTrial?: InstancePerformanceAgentTrial
  status: 'credential_missing' | 'identity_mismatch' | 'ok' | 'disabled'  | 'instance_disabled' | 'waiting' | 'stale' | 'unreachable' | 'permission_denied' | 'sample_failed' | 'incomplete'
  lastAttemptAt?: string
  from: string
  to: string
  points: InstancePerformancePoint[]
  trendBucketSeconds?: number
  collectionEvents?: {
    status: string
    startedAt: string
    recoveredAt?: string
    durationSeconds: number
  }[]
  latest?: {
    at: string
    version: string
    readOnly: boolean
    latencyMs: number
    maxConnections: number
    uptimeSeconds?: number
    slowQueriesTotal?: number
    slowLogEnabled: boolean
    longQuerySeconds: number
    values: InstancePerformanceValues
    role?: 'primary' | 'standby' | 'replica'
    mode?: 'standalone' | 'sentinel' | 'cluster'
    primaryCount?: number
    memoryUnlimited?: boolean
  }
  capacityStatus: 'ok' | 'missing' | 'error' | 'denied'
  capacityDatabase?: string
  capacity?: {
    totalSizeBytes: number
    totalSizeText: string
    schemaCount: number
    tableCount: number
    collectedAt: string
  }
}

export function getInstancePerformance(instanceId: number, range: InstancePerformanceRange, signal: AbortSignal) {
  return request.get<InstancePerformanceResult>(`/api/v1/databases/instances/${instanceId}/performance`, {
    params: { range },
    signal,
    skipErrorMessage: true
  })
}

export function saveInstancePerformance(instanceId: number, settings: InstancePerformanceSettings) {
  return request.put<InstancePerformanceSettings>(`/api/v1/databases/instances/${instanceId}/performance`, settings, {
    skipErrorMessage: true
  })
}


export function listInstancePerformanceAgents(instanceId: number, keyword: string) {
  return request.get<InstancePerformanceAgent[]>(`/api/v1/databases/instances/${instanceId}/performance/agents`, {
    params: { keyword },
    skipErrorMessage: true
  })
}

export function startInstancePerformanceAgentTrial(instanceId: number, target: {hostId: number; address: string; credentialRef: string}) {
  return request.post<InstancePerformanceAgentTrial>(`/api/v1/databases/instances/${instanceId}/performance/agent-trial`, target, {
    skipErrorMessage: true
  })
}
