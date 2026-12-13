import type { HostAlertRule, HostAlertRuleTemplate, HostAlertWatchConfig } from '@/api/monitor-host'

export type AlertMetric = HostAlertRule['metric']
export type AlertDatasource = NonNullable<HostAlertRule['datasource']>
export type AlertComparison = '>=' | '<' | '>' | '<='

export interface MetricDefaults {
  threshold: number
  triggerCount: number
  triggerTotal: number
  recoverThreshold: number
  recoverCount: number
}

export interface MetricDefinition {
  label: string
  category: string
  unit: string
  precision: number
  min: number
  max: number | undefined
  datasources: AlertDatasource[]
  recommendedDatasource: AlertDatasource
  dimensionKey: string
  dimensionLabel: string
  dimensionPlaceholder: string
  triggerOperator: AlertComparison
  recoverOperator: AlertComparison
  supportsNoDataAlert: boolean
  state: boolean
  aggregationEditable: boolean
  aggregationLabel: string
  usesWindow: boolean
  windowMinSeconds: number
  watchType?: 'process' | 'port' | 'http' | 'jvm_http' | 'disk_io'
  defaults: MetricDefaults
}

const defineMetric = (
  label: string,
  category: string,
  defaults: Pick<MetricDefaults, 'threshold' | 'recoverThreshold'> & Partial<MetricDefaults>,
  options: Partial<Omit<MetricDefinition, 'label' | 'category' | 'defaults'>> = {},
): MetricDefinition => ({
  label,
  category,
  unit: '%',
  precision: 2,
  min: 0,
  max: 100,
  datasources: ['prometheus'],
  recommendedDatasource: 'prometheus',
  dimensionKey: '',
  dimensionLabel: '',
  dimensionPlaceholder: '',
  triggerOperator: '>=',
  recoverOperator: '<',
  supportsNoDataAlert: false,
  state: false,
  aggregationEditable: false,
  aggregationLabel: '最新值',
  usesWindow: options.datasources?.includes('prometheus') ?? true,
  windowMinSeconds: 1,
  ...options,
  defaults: { triggerCount: 1, triggerTotal: 1, recoverCount: 3, ...defaults },
})

const lowerIsBad = { triggerOperator: '<', recoverOperator: '>=' } as const
const timeout = { unit: '秒', precision: 0, max: undefined, triggerOperator: '>', recoverOperator: '<=' } as const
const snapshot: Partial<MetricDefinition> = { datasources: ['db_snapshot', 'prometheus'], recommendedDatasource: 'db_snapshot', aggregationEditable: true }
const agentWatch: Partial<MetricDefinition> = { datasources: ['agent_snapshot'], recommendedDatasource: 'agent_snapshot', dimensionKey: 'watch_id' }
const mountPoint = { dimensionKey: 'mount_point', dimensionLabel: '挂载点', dimensionPlaceholder: '例如 / 或 /var，留空表示取最严重挂载点' }
const device = { dimensionKey: 'device', dimensionLabel: '设备', dimensionPlaceholder: '例如 sda 或 nvme0n1，留空表示取最严重设备' }
const networkInterface = { dimensionKey: 'interface', dimensionLabel: '网卡', dimensionPlaceholder: '例如 eth0，留空表示取最严重网卡' }
const binaryState = { state: true, precision: 0, min: 1, max: 1 }

// Capabilities mirror currentHostAlertMetricValue, effectiveHostAlertRuleConfig,
// and evaluateHostAlertRuleSample in plugins/monitor/service/host_alert_service.go.
// In particular, the backend forces watch metrics to Agent snapshots even where
// buildHostAlertPromQL contains a JVM expression.
export const metricDefinitions: Record<AlertMetric, MetricDefinition> = {
  cpu_usage: defineMetric('CPU 使用率', 'CPU / 负载', { threshold: 80, triggerCount: 4, triggerTotal: 5, recoverThreshold: 70 }, snapshot),
  memory_usage: defineMetric('内存使用率', '内存', { threshold: 90, triggerCount: 4, triggerTotal: 5, recoverThreshold: 85 }, snapshot),
  memory_available_percent: defineMetric('内存可用率', '内存', { threshold: 15, recoverThreshold: 20 }, { ...lowerIsBad, aggregationEditable: true }),
  disk_usage: defineMetric('磁盘使用率', '磁盘 / IO', { threshold: 85, triggerCount: 3, triggerTotal: 3, recoverThreshold: 80 }, { ...snapshot, ...mountPoint }),
  disk_io_await: defineMetric('磁盘 IO 延迟', '磁盘 / IO', { threshold: 0.05, recoverThreshold: 0.04 }, { ...device, unit: '秒', precision: 3, max: undefined, watchType: 'disk_io', aggregationLabel: '平均 IO 延迟' }),
  disk_io_pressure: defineMetric('磁盘忙且慢', '磁盘 / IO', { threshold: 80, recoverThreshold: 70 }, { ...device, watchType: 'disk_io', aggregationLabel: '繁忙率与 IO 延迟' }),
  inode_usage: defineMetric('inode 使用率', '磁盘 / IO', { threshold: 85, recoverThreshold: 80 }, { ...mountPoint, usesWindow: false, aggregationLabel: '当前使用率' }),
  filesystem_readonly: defineMetric('文件系统只读', '磁盘 / IO', { threshold: 1, recoverThreshold: 1, recoverCount: 1 }, { ...binaryState, ...mountPoint, unit: '1=只读', aggregationLabel: '最大值' }),
  cpu_iowait: defineMetric('CPU iowait', 'CPU / 负载', { threshold: 10, recoverThreshold: 7 }, { aggregationLabel: '窗口内等待占比' }),
  load_per_core: defineMetric('Load per core', 'CPU / 负载', { threshold: 1, recoverThreshold: 0.7 }, { unit: '数值', max: undefined, aggregationEditable: true }),
  network_errors_rate: defineMetric('网络错误速率', '网络', { threshold: 1, recoverThreshold: 0.5, recoverCount: 2 }, { ...networkInterface, unit: '次/s', max: undefined, aggregationLabel: '每秒速率' }),
  network_drops_rate: defineMetric('网络丢包速率', '网络', { threshold: 1, recoverThreshold: 0.5, recoverCount: 2 }, { ...networkInterface, unit: '次/s', max: undefined, aggregationLabel: '每秒速率' }),
  agent_offline: defineMetric('Agent 离线', 'Agent / Prometheus', { threshold: 180, recoverThreshold: 180, recoverCount: 2 }, { ...timeout, datasources: ['db_snapshot'], recommendedDatasource: 'db_snapshot' }),
  agent_report_stale: defineMetric('Agent 上报超时', 'Agent / Prometheus', { threshold: 180, recoverThreshold: 180, recoverCount: 2 }, { ...timeout, datasources: ['db_snapshot'], recommendedDatasource: 'db_snapshot' }),
  prometheus_target_down: defineMetric('Prometheus 抓取可用率', 'Agent / Prometheus', { threshold: 0.99, recoverThreshold: 0.99, recoverCount: 2 }, { ...lowerIsBad, unit: '数值', max: 1, supportsNoDataAlert: true, aggregationLabel: '抓取可用率均值', windowMinSeconds: 180 }),
  agent_metrics_stale: defineMetric('Agent metrics 时间戳过期', 'Agent / Prometheus', { threshold: 180, recoverThreshold: 180, recoverCount: 2 }, { ...timeout, supportsNoDataAlert: true, aggregationLabel: '距最近上报的时长', windowMinSeconds: 300 }),
  process_missing: defineMetric('关键进程数量', '进程 / 端口', { threshold: 1, recoverThreshold: 1, recoverCount: 2 }, { ...agentWatch, ...lowerIsBad, unit: '个', precision: 0, min: 1, max: undefined, watchType: 'process' }),
  // Process CPU is summed across matching processes and may exceed 100%.
  process_cpu_usage: defineMetric('关键进程 CPU（单核累计）', '进程 / 端口', { threshold: 80, triggerCount: 3, triggerTotal: 5, recoverThreshold: 70 }, { ...agentWatch, max: undefined, watchType: 'process' }),
  process_memory_usage: defineMetric('关键进程内存', '进程 / 端口', { threshold: 85, triggerCount: 3, triggerTotal: 5, recoverThreshold: 75 }, { ...agentWatch, watchType: 'process' }),
  process_restarted: defineMetric('关键进程重启', '进程 / 端口', { threshold: 1, recoverThreshold: 1, recoverCount: 1 }, { ...agentWatch, ...binaryState, unit: '1=重启', watchType: 'process' }),
  port_listen: defineMetric('关键端口监听', '进程 / 端口', { threshold: 1, recoverThreshold: 1, recoverCount: 2 }, { ...agentWatch, ...lowerIsBad, ...binaryState, unit: '1=监听', watchType: 'port' }),
  http_health: defineMetric('HTTP 健康检查', '进程 / 端口', { threshold: 1, recoverThreshold: 1, recoverCount: 2 }, { ...agentWatch, ...lowerIsBad, ...binaryState, unit: '1=健康', watchType: 'http' }),
  smart_health: defineMetric('磁盘健康状态', '磁盘 / IO', { threshold: 1, recoverThreshold: 1, recoverCount: 1 }, { ...device, ...lowerIsBad, ...binaryState, unit: '1=健康', aggregationLabel: '最小值' }),
  disk_temperature: defineMetric('磁盘温度', '磁盘 / IO', { threshold: 70, recoverThreshold: 65, recoverCount: 2 }, { ...device, unit: '°C', precision: 0, max: undefined, aggregationLabel: '最大值' }),
  jvm_heap_usage: defineMetric('JVM Heap 使用率', 'JVM', { threshold: 85, triggerCount: 2, triggerTotal: 3, recoverThreshold: 75 }, { ...agentWatch, watchType: 'jvm_http' }),
  jvm_thread_count: defineMetric('JVM 线程数', 'JVM', { threshold: 1000, triggerCount: 2, triggerTotal: 3, recoverThreshold: 800 }, { ...agentWatch, unit: '个', precision: 0, max: undefined, watchType: 'jvm_http' }),
  jvm_gc_time_rate: defineMetric('JVM GC 时间速率', 'JVM', { threshold: 0.25, triggerCount: 2, triggerTotal: 3, recoverThreshold: 0.2 }, { unit: '秒/s', precision: 3, max: undefined, watchType: 'jvm_http', dimensionKey: 'watch_id', dimensionLabel: 'Watch ID', dimensionPlaceholder: '例如 jvm_http，留空表示取最严重 JVM watch', aggregationLabel: '每秒速率' }),
}

const categoryOrder = ['CPU / 负载', '内存', '磁盘 / IO', '网络', 'Agent / Prometheus', '进程 / 端口', 'JVM']

export const metricGroups = categoryOrder.map(label => ({
  label,
  options: (Object.keys(metricDefinitions) as AlertMetric[])
    .filter(metric => metricDefinitions[metric].category === label)
    .map(value => ({ value, label: metricDefinitions[value].label })),
}))

export const getMetricDefinition = (metric: AlertMetric): MetricDefinition => metricDefinitions[metric]

export const metricDefaults = (metric: AlertMetric): MetricDefaults => ({ ...metricDefinitions[metric].defaults })

export const createDefaultWatchConfig = (metric: AlertMetric) => {
  const config = {
    watchId: metric === 'process_missing' ? 'nginx' : 'java',
    type: 'process',
    nameRegex: metric === 'process_missing' ? 'nginx' : 'java',
    cmdlineRegex: '',
    minCount: 1,
    protocol: 'tcp',
    scheme: 'http',
    address: '',
    port: 80,
    path: '/health',
    method: 'GET',
    expected: 'listening',
    expectedStatus: 200,
    timeoutSeconds: 3,
    bodyRegex: '',
    diskType: 'hdd',
    awaitThresholdSeconds: 0.05,
  } satisfies Required<HostAlertWatchConfig>

  switch (metricDefinitions[metric].watchType) {
    case 'disk_io':
      return { ...config, watchId: '', type: 'disk_io', nameRegex: '', expected: '' }
    case 'port':
      return { ...config, watchId: 'tcp_80', type: 'port', nameRegex: '' }
    case 'http':
      return { ...config, watchId: 'http_health', type: 'http', nameRegex: '', address: '127.0.0.1', port: 8080, expected: '' }
    case 'jvm_http':
      return { ...config, watchId: 'jvm_http', type: 'jvm_http', nameRegex: '', address: '127.0.0.1', port: 9404, path: '/metrics', expected: '' }
    default:
      return config
  }
}

const findDefinition = (metric: string): MetricDefinition | undefined =>
  Object.prototype.hasOwnProperty.call(metricDefinitions, metric) ? metricDefinitions[metric as AlertMetric] : undefined

export const getMetricText = (metric: string): string => findDefinition(metric)?.label || metric

export const getDatasourceText = (datasource?: string): string => {
  const value = datasource || 'db_snapshot'
  const labels: Record<AlertDatasource, string> = { db_snapshot: 'DB 快照', prometheus: 'Prometheus', agent_snapshot: 'Agent 快照' }
  return Object.prototype.hasOwnProperty.call(labels, value) ? labels[value as AlertDatasource] : value
}

const stateLabels: Partial<Record<AlertMetric, [string, string]>> = {
  filesystem_readonly: ['可写', '只读'],
  http_health: ['失败', '健康'],
  smart_health: ['异常', '健康'],
  process_restarted: ['未重启', '重启'],
  port_listen: ['未监听', '监听'],
}

/** Formats a measured value; the comparison operator belongs to the rule condition. */
export const formatThreshold = (metric: string, threshold?: number): string => {
  if (threshold === undefined || threshold === null || !Number.isFinite(threshold)) return '-'
  const definition = findDefinition(metric)
  if (!definition) return String(threshold)
  if (definition.state) return stateLabels[metric as AlertMetric]![threshold >= 1 ? 1 : 0]
  const value = threshold.toFixed(definition.precision)
  if (definition.unit === '数值') return value
  return definition.unit === '%' ? `${value}%` : `${value} ${definition.unit}`
}

export const formatRecover = (metric: string, threshold?: number | null): string => {
  if (threshold === undefined || threshold === null || !Number.isFinite(threshold)) return '-'
  if (metric === 'filesystem_readonly') return '可写'
  if (metric === 'process_restarted') return '未重启'
  return formatThreshold(metric, threshold)
}

const operatorText: Record<AlertComparison, string> = { '>=': '大于等于', '<': '低于', '>': '超过', '<=': '小于等于' }

export const describeTemplate = (item: HostAlertRuleTemplate): string => {
  const definition = metricDefinitions[item.metric]
  const condition = `最近 ${item.triggerTotal || 1} 次检查中命中 ${item.triggerCount || 1} 次`
  if (definition.state) {
    const labels = stateLabels[item.metric]!
    const trigger = definition.triggerOperator === '<' ? labels[0] : labels[1]
    const recover = definition.triggerOperator === '<' ? labels[1] : labels[0]
    return `${condition}，${trigger}时触发，连续 ${item.recoverCount || 1} 次${recover}后恢复`
  }
  const trigger = `${operatorText[definition.triggerOperator]} ${formatThreshold(item.metric, item.threshold)}`
  const recover = `${operatorText[definition.recoverOperator]} ${formatThreshold(item.metric, item.recoverThreshold)}`
  if (item.metric === 'disk_io_pressure') {
    const awaitThreshold = item.watchConfig?.awaitThresholdSeconds || 0.05
    return `${condition}，busy ${trigger} 且 await 超过 ${formatThreshold('disk_io_await', awaitThreshold)} 时触发，连续 ${item.recoverCount || 1} 次 busy ${recover}或延迟已恢复后恢复`
  }
  return `${condition}，${trigger}时触发，连续 ${item.recoverCount || 1} 次${recover}后恢复`
}
