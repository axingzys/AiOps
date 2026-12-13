import type { HostMonitoringCapability, HostMonitoringCapabilityItem } from '@/api/host'
import type { HostAlertRule } from '@/api/monitor-host'
import {
  hostDisplayTarget,
  ruleAppliesToHost,
  sanitizeWatchIDPart,
  shortStableHash,
  type ProcessAlertHostContext
} from './processAlertRuleQuickCreate'

export interface CoreGuardSpec {
  key: 'cpu_usage' | 'memory_usage' | 'disk_usage' | 'agent_report_stale'
  label: string
  shortLabel: string
  metrics: HostAlertRule['metric'][]
  defaultThreshold: number
  recoverThreshold: number
  unit: string
  windowSeconds: number
  aggregation: NonNullable<HostAlertRule['aggregation']>
  triggerCount: number
  triggerTotal: number
  recoverCount: number
  severity: HostAlertRule['severity']
  description: string
}

export const CORE_GUARD_SPECS: CoreGuardSpec[] = [
  {
    key: 'cpu_usage',
    label: 'CPU 持续偏高',
    shortLabel: 'CPU 负载',
    metrics: ['cpu_usage'],
    defaultThreshold: 85,
    recoverThreshold: 75,
    unit: '%',
    windowSeconds: 300,
    aggregation: 'avg',
    triggerCount: 3,
    triggerTotal: 5,
    recoverCount: 3,
    severity: 'warning',
    description: '5 分钟平均 CPU 使用率达到阈值时告警，避免算力持续打满。'
  },
  {
    key: 'memory_usage',
    label: '内存使用率偏高',
    shortLabel: '内存水位',
    metrics: ['memory_usage', 'memory_available_percent'],
    defaultThreshold: 90,
    recoverThreshold: 85,
    unit: '%',
    windowSeconds: 300,
    aggregation: 'avg',
    triggerCount: 3,
    triggerTotal: 5,
    recoverCount: 3,
    severity: 'warning',
    description: '5 分钟平均内存占用达到阈值时告警，提前预防 OOM。'
  },
  {
    key: 'disk_usage',
    label: '磁盘容量不足',
    shortLabel: '磁盘容量',
    metrics: ['disk_usage'],
    defaultThreshold: 85,
    recoverThreshold: 80,
    unit: '%',
    windowSeconds: 300,
    aggregation: 'avg',
    triggerCount: 3,
    triggerTotal: 3,
    recoverCount: 3,
    severity: 'warning',
    description: '主机磁盘空间使用率达到阈值时告警，防止日志或数据写满磁盘。'
  },
  {
    key: 'agent_report_stale',
    label: '采集心跳超时',
    shortLabel: '离线心跳',
    metrics: ['agent_report_stale', 'agent_offline'],
    defaultThreshold: 180,
    recoverThreshold: 180,
    unit: '秒',
    windowSeconds: 180,
    aggregation: 'last',
    triggerCount: 1,
    triggerTotal: 1,
    recoverCount: 2,
    severity: 'critical',
    description: '超过设定时长未收到 Agent 或站点网关上报时立即告警。'
  }
]

export interface CoreGuardCoverageItem {
  spec: CoreGuardSpec
  covered: boolean
  enabledRule?: HostAlertRule
  disabledRule?: HostAlertRule
}

export interface HttpHealthGuardForm {
  name?: string
  scheme: 'http' | 'https'
  address: string
  port: number
  path: string
  method: 'GET' | 'HEAD' | 'POST'
  expectedStatus: number
  timeoutSeconds: number
  bodyRegex?: string
  severity: HostAlertRule['severity']
}

export const isActionableCapabilityItem = (item: HostMonitoringCapabilityItem): boolean => {
  if (!item || item.status === 'ready') return false
  return item.status === 'error' || item.severity === 'critical' || item.severity === 'warning'
}

export const countActionableCapabilityIssues = (capability?: HostMonitoringCapability | null): number => {
  if (!capability) return 0
  if (typeof capability.actionableIssueCount === 'number') {
    return Math.max(0, capability.actionableIssueCount)
  }
  return (capability.items || []).filter(isActionableCapabilityItem).length
}

export const computeWorkbenchTabBadge = (
  capability?: HostMonitoringCapability | null,
  firingIncidentCount = 0
): string => {
  const total = Math.max(0, Number(firingIncidentCount || 0)) + countActionableCapabilityIssues(capability)
  return total > 0 ? String(total) : ''
}

export const filterRulesForHost = (rules: HostAlertRule[], hostId?: number | null): HostAlertRule[] => {
  const id = Number(hostId || 0)
  if (!id) return []
  return (rules || []).filter(rule => ruleAppliesToHost(rule, id))
}

export const isHostDedicatedRule = (rule: HostAlertRule, hostId?: number | null): boolean => {
  const id = Number(hostId || 0)
  if (!id) return false
  const ids = (rule.hostIds || []).map(item => Number(item || 0)).filter(item => item > 0)
  if (ids.length > 0) {
    return ids.length === 1 && ids[0] === id
  }
  return Number(rule.hostId || 0) === id
}

export const ruleScopeText = (rule: HostAlertRule, hostId?: number | null): string => {
  if (isHostDedicatedRule(rule, hostId)) return '本机专属'
  const ids = (rule.hostIds || []).map(item => Number(item || 0)).filter(item => item > 0)
  if (!Number(rule.hostId || 0) && ids.length === 0) return '全局规则'
  return `多机共享 (${ids.length} 台)`
}

export const evaluateCoreGuardCoverage = (hostRules: HostAlertRule[]): CoreGuardCoverageItem[] => {
  return CORE_GUARD_SPECS.map(spec => {
    const matched = hostRules.filter(rule => spec.metrics.includes(rule.metric))
    const enabledRule = matched.find(rule => rule.enabled)
    const disabledRule = !enabledRule ? matched[0] : undefined
    return {
      spec,
      covered: Boolean(enabledRule),
      enabledRule,
      disabledRule
    }
  })
}

export const buildCoreGuardRulePayload = (
  host: ProcessAlertHostContext,
  spec: CoreGuardSpec,
  customThreshold?: number
): HostAlertRule => {
  const hostId = Number(host.id || 0)
  if (!hostId) {
    throw new Error('缺少有效主机 ID，无法生成守护规则')
  }
  const threshold = Number.isFinite(Number(customThreshold)) && Number(customThreshold) > 0
    ? Number(customThreshold)
    : spec.defaultThreshold
  const recoverThreshold = spec.key === 'agent_report_stale'
    ? threshold
    : Math.max(1, Math.min(threshold - 5, spec.recoverThreshold))
  const hostLabel = String(host.name || '').trim() || hostDisplayTarget(host)

  return {
    name: `${hostLabel} ${spec.label}`,
    hostId,
    hostIds: [hostId],
    metric: spec.key,
    threshold,
    recoverThreshold,
    alertInterval: 600,
    repeatInterval: 600,
    windowSeconds: spec.windowSeconds,
    aggregation: spec.aggregation,
    triggerCount: spec.triggerCount,
    triggerTotal: spec.triggerTotal,
    recoverCount: spec.recoverCount,
    datasource: 'db_snapshot',
    noDataPolicy: 'ignore',
    severity: spec.severity,
    enabled: true,
    description: '由主机监控与守护工作台一键开启。'
  }
}

export const buildMissingCoreGuardPayloads = (
  host: ProcessAlertHostContext,
  hostRules: HostAlertRule[]
): { toCreate: HostAlertRule[]; toEnable: HostAlertRule[] } => {
  const coverage = evaluateCoreGuardCoverage(hostRules)
  const toCreate: HostAlertRule[] = []
  const toEnable: HostAlertRule[] = []

  for (const item of coverage) {
    if (item.covered) continue
    if (item.disabledRule && isHostDedicatedRule(item.disabledRule, host.id)) {
      toEnable.push({ ...item.disabledRule, enabled: true })
    } else {
      toCreate.push(buildCoreGuardRulePayload(host, item.spec))
    }
  }
  return { toCreate, toEnable }
}

export const buildHttpHealthAlertRulePayload = (
  host: ProcessAlertHostContext,
  form: HttpHealthGuardForm
): HostAlertRule => {
  const hostId = Number(host.id || 0)
  if (!hostId) {
    throw new Error('缺少有效主机 ID，无法生成 HTTP 探测规则')
  }
  const port = Math.trunc(Number(form.port || 0))
  if (!Number.isFinite(port) || port < 1 || port > 65535) {
    throw new Error('请输入 1-65535 之间的有效端口号')
  }
  const scheme = form.scheme === 'https' ? 'https' : 'http'
  const address = String(form.address || '127.0.0.1').trim() || '127.0.0.1'
  const rawPath = String(form.path || '/').trim()
  const path = rawPath.startsWith('/') ? rawPath : `/${rawPath}`
  const method = form.method || 'GET'
  const expectedStatus = Math.trunc(Number(form.expectedStatus || 200)) || 200
  const timeoutSeconds = Math.max(1, Math.min(30, Math.trunc(Number(form.timeoutSeconds || 3)) || 3))
  const bodyRegex = String(form.bodyRegex || '').trim()

  const hash = shortStableHash([hostId, scheme, address, port, method, path].join('|'))
  const watchId = `http_host_${hostId}_${sanitizeWatchIDPart(`${address}_${port}_${path}`)}_${hash}`
  const endpoint = `${scheme}://${address}:${port}${path}`
  const hostLabel = String(host.name || '').trim() || hostDisplayTarget(host)
  const customName = String(form.name || '').trim()

  return {
    name: customName || `${hostLabel} ${endpoint} 健康检查`,
    hostId,
    hostIds: [hostId],
    metric: 'http_health',
    threshold: 1,
    recoverThreshold: 1,
    alertInterval: 600,
    repeatInterval: 600,
    windowSeconds: 180,
    aggregation: 'last',
    triggerCount: 1,
    triggerTotal: 1,
    recoverCount: 2,
    datasource: 'agent_snapshot',
    dimensionKey: 'watch_id',
    dimensionValue: watchId,
    noDataPolicy: 'ignore',
    severity: form.severity || 'critical',
    enabled: true,
    watchConfig: {
      watchId,
      type: 'http',
      scheme,
      address,
      port,
      path,
      method,
      expectedStatus,
      timeoutSeconds,
      ...(bodyRegex ? { bodyRegex } : {})
    },
    description: '由主机监控与守护工作台创建，经本机 Agent 探测 HTTP 接口。'
  }
}

export type HostRuleGroupKey = 'resource' | 'process' | 'port' | 'http_jvm' | 'advanced'

export const categorizeHostRule = (rule: HostAlertRule): HostRuleGroupKey => {
  switch (rule.metric) {
    case 'process_missing':
    case 'process_cpu_usage':
    case 'process_memory_usage':
    case 'process_restarted':
      return 'process'
    case 'port_listen':
      return 'port'
    case 'http_health':
    case 'jvm_heap_usage':
    case 'jvm_thread_count':
    case 'jvm_gc_time_rate':
      return 'http_jvm'
    case 'cpu_usage':
    case 'memory_usage':
    case 'memory_available_percent':
    case 'disk_usage':
    case 'agent_offline':
    case 'agent_report_stale':
    case 'load_per_core':
      return 'resource'
    default:
      return 'advanced'
  }
}

export const hostRuleCategoryLabel = (rule: HostAlertRule): string => {
  const group = categorizeHostRule(rule)
  switch (group) {
    case 'resource':
      return '基础资源'
    case 'process':
      return '进程守护'
    case 'port':
      return '端口监听'
    case 'http_jvm':
      return 'HTTP / JVM'
    default:
      return '高级指标'
  }
}

const metricLabelMap: Record<string, string> = {
  cpu_usage: 'CPU 使用率',
  memory_usage: '内存使用率',
  memory_available_percent: '内存可用率',
  disk_usage: '磁盘使用率',
  disk_io_await: '磁盘 IO 时延',
  disk_io_pressure: '磁盘忙且慢',
  inode_usage: 'inode 使用率',
  filesystem_readonly: '只读文件系统',
  cpu_iowait: 'CPU iowait',
  load_per_core: '单核平均负载',
  network_errors_rate: '网卡错误率',
  network_drops_rate: '网卡丢包率',
  agent_offline: 'Agent 离线',
  agent_report_stale: '上报超时',
  prometheus_target_down: 'Prometheus 抓取离线',
  agent_metrics_stale: '指标样本过期',
  process_missing: '进程存活',
  process_cpu_usage: '进程 CPU',
  process_memory_usage: '进程内存',
  process_restarted: '进程重启',
  port_listen: '端口监听',
  http_health: 'HTTP 探测',
  smart_health: 'SMART 健康',
  disk_temperature: '磁盘温度',
  jvm_heap_usage: 'JVM 堆内存',
  jvm_thread_count: 'JVM 线程数',
  jvm_gc_time_rate: 'JVM GC 耗时率'
}

export const formatMetricLabel = (metric?: string): string => {
  if (!metric) return '监控指标'
  return metricLabelMap[metric] || metric
}

export const formatRuleConditionText = (rule: HostAlertRule): string => {
  const watch = rule.watchConfig
  if (rule.metric === 'port_listen' && watch) {
    const proto = String(watch.protocol || 'tcp').toUpperCase()
    const addr = String(watch.address || '*').trim() || '*'
    return `${proto} ${addr}:${watch.port || '-'} 监听数 < ${rule.threshold || 1}`
  }
  if (
    (rule.metric === 'process_missing' ||
      rule.metric === 'process_cpu_usage' ||
      rule.metric === 'process_memory_usage' ||
      rule.metric === 'process_restarted') &&
    watch
  ) {
    const target = watch.cmdlineRegex || watch.nameRegex || watch.watchId || '目标进程'
    if (rule.metric === 'process_missing') return `匹配 ${target} 存活数 < ${rule.threshold || 1}`
    if (rule.metric === 'process_restarted') return `匹配 ${target} 发生重启`
    return `匹配 ${target} ≥ ${rule.threshold}%`
  }
  if (rule.metric === 'http_health' && watch) {
    const scheme = watch.scheme || 'http'
    const addr = watch.address || '127.0.0.1'
    const port = watch.port ? `:${watch.port}` : ''
    const path = watch.path || '/'
    return `${watch.method || 'GET'} ${scheme}://${addr}${port}${path} 期望 HTTP ${watch.expectedStatus || 200}`
  }
  if (rule.metric === 'agent_report_stale' || rule.metric === 'agent_offline') {
    return `超过 ${rule.threshold || 180} 秒未上报触发`
  }
  if (rule.metric === 'memory_available_percent') {
    return `可用率 ≤ ${rule.threshold}%`
  }
  if (
    rule.metric === 'cpu_usage' ||
    rule.metric === 'memory_usage' ||
    rule.metric === 'disk_usage' ||
    rule.metric === 'inode_usage' ||
    rule.metric === 'jvm_heap_usage' ||
    rule.metric === 'disk_io_pressure'
  ) {
    const win = rule.windowSeconds && rule.windowSeconds >= 60 ? `${Math.round(rule.windowSeconds / 60)}分钟` : `${rule.windowSeconds || 300}秒`
    return `${win}阈值 ≥ ${rule.threshold}%`
  }
  return `${formatMetricLabel(rule.metric)} 阈值 ${rule.threshold}`
}
