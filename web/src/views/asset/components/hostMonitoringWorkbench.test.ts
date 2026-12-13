import { describe, expect, it } from 'vitest'
import type { HostMonitoringCapability } from '@/api/host'
import type { HostAlertRule } from '@/api/monitor-host'
import {
  buildHttpHealthAlertRulePayload,
  buildMissingCoreGuardPayloads,
  computeWorkbenchTabBadge,
  countActionableCapabilityIssues,
  evaluateCoreGuardCoverage,
  filterRulesForHost,
  formatRuleConditionText,
  isHostDedicatedRule,
  ruleScopeText
} from './hostMonitoringWorkbench'

describe('hostMonitoringWorkbench', () => {
  const builtinHealthyCapability: HostMonitoringCapability = {
    hostId: 94,
    overallStatus: 'ready',
    summary: '采集与监控守护链路运行正常',
    collectionMode: 'site_gateway_agent',
    pipelineMode: 'builtin_snapshot',
    generatedAt: '2026-12-11T18:30:00+08:00',
    items: [
      { key: 'agent', title: 'Agent 运行状态', category: 'agent', status: 'ready', severity: 'success', message: 'ok' },
      { key: 'prometheus', title: '平台内置快照采集', category: 'pipeline', status: 'ready', severity: 'success', message: 'ok' },
      { key: 'disk_pressure', title: '磁盘分区与容量快照', category: 'disk', status: 'ready', severity: 'success', message: 'ok' },
      { key: 'filesystem', title: 'inode / 只读文件系统', category: 'disk', status: 'ready', severity: 'success', message: 'ok' },
      { key: 'psi', title: 'Linux PSI IO', category: 'disk', status: 'not_configured', severity: 'info', message: '按需可选' },
      { key: 'smart', title: 'SMART / NVMe 硬件健康', category: 'disk', status: 'missing', severity: 'info', message: '按需可选' },
      { key: 'top_io', title: 'Top IO 进程快照', category: 'process', status: 'missing', severity: 'info', message: '按需可选' },
      { key: 'jvm', title: 'JVM 运行时探测', category: 'runtime', status: 'not_configured', severity: 'info', message: '按需可选' }
    ]
  }

  it('eliminates false-alarm tab badges for info/optional items while surfacing real alerts or channel errors', () => {
    expect(countActionableCapabilityIssues(builtinHealthyCapability)).toBe(0)
    expect(computeWorkbenchTabBadge(builtinHealthyCapability, 0)).toBe('')
    expect(computeWorkbenchTabBadge(builtinHealthyCapability, 2)).toBe('2')

    const brokenCapability: HostMonitoringCapability = {
      ...builtinHealthyCapability,
      overallStatus: 'action_required',
      items: [
        { key: 'agent', title: 'Agent 运行状态', category: 'agent', status: 'error', severity: 'critical', message: '上报超时' },
        ...builtinHealthyCapability.items.slice(1)
      ]
    }
    expect(countActionableCapabilityIssues(brokenCapability)).toBe(1)
    expect(computeWorkbenchTabBadge(brokenCapability, 2)).toBe('3')
  })

  it('filters host rules accurately and distinguishes dedicated vs global/shared scope', () => {
    const rules: HostAlertRule[] = [
      { id: 1, name: '全局 CPU', metric: 'cpu_usage', threshold: 90, alertInterval: 600, severity: 'warning', enabled: true },
      { id: 2, name: '94 内存', hostId: 94, hostIds: [94], metric: 'memory_usage', threshold: 88, alertInterval: 600, severity: 'warning', enabled: true },
      { id: 3, name: '多机磁盘', hostIds: [93, 94], metric: 'disk_usage', threshold: 85, alertInterval: 600, severity: 'warning', enabled: true },
      { id: 4, name: '其他主机', hostId: 95, hostIds: [95], metric: 'cpu_usage', threshold: 80, alertInterval: 600, severity: 'warning', enabled: true }
    ]

    const matched = filterRulesForHost(rules, 94)
    expect(matched.map(r => r.id)).toEqual([1, 2, 3])
    expect(isHostDedicatedRule(rules[0], 94)).toBe(false)
    expect(ruleScopeText(rules[0], 94)).toBe('全局规则')
    expect(isHostDedicatedRule(rules[1], 94)).toBe(true)
    expect(ruleScopeText(rules[1], 94)).toBe('本机专属')
    expect(isHostDedicatedRule(rules[2], 94)).toBe(false)
    expect(ruleScopeText(rules[2], 94)).toBe('多机共享 (2 台)')
  })

  it('evaluates core 4-pack coverage and builds missing or re-enabled payloads cleanly', () => {
    const existing: HostAlertRule[] = [
      { id: 10, name: '已开启 CPU', hostId: 94, hostIds: [94], metric: 'cpu_usage', threshold: 85, alertInterval: 600, severity: 'warning', enabled: true },
      { id: 11, name: '已停用本机内存', hostId: 94, hostIds: [94], metric: 'memory_usage', threshold: 90, alertInterval: 600, severity: 'warning', enabled: false }
    ]
    const coverage = evaluateCoreGuardCoverage(existing)
    expect(coverage.map(item => item.covered)).toEqual([true, false, false, false])

    const plan = buildMissingCoreGuardPayloads({ id: 94, name: '珠海消防-10.42.188.94', ip: '10.42.188.94' }, existing)
    expect(plan.toEnable).toHaveLength(1)
    expect(plan.toEnable[0].id).toBe(11)
    expect(plan.toEnable[0].enabled).toBe(true)
    expect(plan.toCreate.map(r => r.metric)).toEqual(['disk_usage', 'agent_report_stale'])
    expect(plan.toCreate.every(r => r.datasource === 'db_snapshot' && r.hostId === 94)).toBe(true)
  })

  it('builds agent_snapshot HTTP health probe payloads and readable condition descriptions', () => {
    const rule = buildHttpHealthAlertRulePayload(
      { id: 94, name: '珠海消防-10.42.188.94', ip: '10.42.188.94' },
      {
        scheme: 'http',
        address: '127.0.0.1',
        port: 8080,
        path: 'actuator/health',
        method: 'GET',
        expectedStatus: 200,
        timeoutSeconds: 3,
        bodyRegex: 'UP',
        severity: 'critical'
      }
    )

    expect(rule.metric).toBe('http_health')
    expect(rule.datasource).toBe('agent_snapshot')
    expect(rule.watchConfig?.path).toBe('/actuator/health')
    expect(rule.watchConfig?.bodyRegex).toBe('UP')
    expect(formatRuleConditionText(rule)).toBe('GET http://127.0.0.1:8080/actuator/health 期望 HTTP 200')
  })
})
