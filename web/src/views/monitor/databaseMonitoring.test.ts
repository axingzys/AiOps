import { describe, expect, it } from 'vitest'
import {
  aggregateSearchIndicesFromShards,
  isMessagingAvailabilityMonitor,
  isMiddlewareAvailabilityMonitor,
  resolveInstanceHealthLevel,
  summarizeMiddlewareFleet,
  type DatabaseMonitoringInstance,
} from '@/api/databaseMonitoring'
import { synthesizeDatabaseIncidents } from '@/api/monitorOverview'

describe('databaseMonitoring helpers & fleet aggregation', () => {
  it('filters messaging and middleware service availability probes accurately', () => {
    expect(isMiddlewareAvailabilityMonitor({ type: 'rabbitmq' })).toBe(true)
    expect(isMiddlewareAvailabilityMonitor({ type: 'rabbitmq_queue' })).toBe(true)
    expect(isMiddlewareAvailabilityMonitor({ type: 'kafka_lag' })).toBe(true)
    expect(isMiddlewareAvailabilityMonitor({ type: 'mongodb' })).toBe(true)
    expect(isMiddlewareAvailabilityMonitor({ type: 'http' })).toBe(false)
    expect(isMiddlewareAvailabilityMonitor({ type: 'ping' })).toBe(false)

    expect(isMessagingAvailabilityMonitor({ type: 'rabbitmq_queue' })).toBe(true)
    expect(isMessagingAvailabilityMonitor({ type: 'mongodb' })).toBe(false)
  })

  it('summarizes multi-category middleware fleet posture, throughput, topology, and probes', () => {
    const instances: DatabaseMonitoringInstance[] = [
      {
        id: 1,
        name: 'ids-service-dev-pg',
        endpoint: '192.168.173.198:54321',
        engine: 'postgresql',
        engineName: 'PostgreSQL',
        environment: 'dev',
        status: 'ok',
        healthLevel: 'healthy',
        replicationHealth: 'healthy',
        metrics: {
          throughputPerSecond: 42.6,
          throughputUnit: 'TPS',
        },
      },
      {
        id: 3,
        name: 'ids-service-dev-redis',
        endpoint: '192.168.173.198:7001',
        engine: 'redis',
        engineName: 'Redis',
        environment: 'dev',
        status: 'disabled',
        healthLevel: 'unconfigured',
      },
      {
        id: 4,
        name: 'ids-service-dev-es',
        endpoint: '192.168.173.198:9200',
        engine: 'elasticsearch',
        engineName: 'Elasticsearch',
        environment: 'dev',
        status: 'ok',
        healthLevel: 'warning',
        riskReasons: ['集群状态 YELLOW，存在 3 个未分配副分片'],
        metrics: {
          clusterStatus: 'yellow',
          nodeCount: 1,
          activeShards: 12,
          unassignedShards: 3,
        },
      },
      {
        id: 99,
        name: 'decommissioned-mysql',
        endpoint: '10.0.0.9:3306',
        engine: 'mysql',
        engineName: 'MySQL',
        environment: 'dev',
        status: 'instance_disabled',
      },
    ]

    const probes = [
      { type: 'rabbitmq' as const, enabled: true, status: 'normal' },
      { type: 'rabbitmq_queue' as const, enabled: true, status: 'abnormal' },
    ]

    const summary = summarizeMiddlewareFleet(instances, probes)
    expect(summary.totalManaged).toBe(5) // 3 active instances + 2 probes
    expect(summary.healthyCount).toBe(2) // 1 healthy PG + 1 normal RabbitMQ
    expect(summary.warningCount).toBe(1) // 1 ES yellow
    expect(summary.criticalCount).toBe(1) // 1 abnormal RabbitMQ queue
    expect(summary.attentionCount).toBe(2) // 1 warning + 1 critical
    expect(summary.unconfiguredCount).toBe(1) // 1 unconfigured Redis
    expect(summary.totalThroughputPS).toBe(42.6)
    expect(summary.topologyTotal).toBe(2) // PG replication + ES cluster
    expect(summary.topologyHealthy).toBe(1)
    expect(summary.topologyIssue).toBe(1)
    expect(summary.probeEnabled).toBe(2)
    expect(summary.probeNormal).toBe(1)
    expect(summary.probeAbnormal).toBe(1)
  })

  it('aggregates Elasticsearch shard rows into ranked index health & storage summaries', () => {
    const indices = aggregateSearchIndicesFromShards([
      { index: 'logs-2026.12', shard: '0', primary: true, state: 'STARTED', docs: 12000, storeBytes: 10485760 },
      { index: 'logs-2026.12', shard: '0', primary: false, state: 'UNASSIGNED', docs: 0, storeBytes: 0 },
      { index: 'metrics-app', shard: '0', primary: true, state: 'STARTED', docs: 5000, storeBytes: 20971520 },
      { index: 'metrics-app', shard: '0', primary: false, state: 'STARTED', docs: 5000, storeBytes: 20971520 },
      { index: 'broken-idx', shard: '0', primary: true, state: 'UNASSIGNED', docs: 0, storeBytes: 0 },
    ])

    expect(indices.map(r => r.index)).toEqual(['broken-idx', 'logs-2026.12', 'metrics-app'])
    expect(indices[0].health).toBe('red')
    expect(indices[0].unassignedShards).toBe(1)

    expect(indices[1].health).toBe('yellow')
    expect(indices[1].docs).toBe(12000)
    expect(indices[1].primaryShards).toBe(1)
    expect(indices[1].replicaShards).toBe(1)

    expect(indices[2].health).toBe('green')
    expect(indices[2].docs).toBe(5000) // counts primary shard docs only
    expect(indices[2].storeBytes).toBe(41943040)
  })

  it('surfaces sub-health middleware warnings with concrete risk reasons and hostId into Monitor Overview', () => {
    const level = resolveInstanceHealthLevel({
      status: 'ok',
      healthLevel: 'warning',
    })
    expect(level).toBe('warning')

    const incidents = synthesizeDatabaseIncidents([
      {
        id: 7,
        name: 'prod-redis-cache',
        engine: 'redis',
        engineName: 'Redis',
        endpoint: '10.10.2.15:6379',
        status: 'ok',
        statusLabel: '亚健康预警',
        isAbnormal: true,
        healthLevel: 'warning',
        healthText: '内存水位偏高',
        riskReasons: ['内存使用率 88.5% 接近上限', '近期发生 Key 驱逐 (126 keys)'],
        host: { hostId: 42 },
      },
    ])

    expect(incidents).toHaveLength(1)
    expect(incidents[0].severity).toBe('warning')
    expect(incidents[0].title).toContain('亚健康预警')
    expect(incidents[0].summary).toContain('内存使用率 88.5% 接近上限')
    expect(incidents[0].summary).toContain('近期发生 Key 驱逐')
    expect(incidents[0].hostId).toBe(42)
    expect(incidents[0].jumpQuery).toEqual({ tab: 'diagnosis', instanceId: '7' })
  })
})
