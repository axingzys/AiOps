import { describe, expect, it } from 'vitest'
import type { HostAlertRuleTemplate } from '@/api/monitor-host'
import {
  createDefaultWatchConfig,
  describeTemplate,
  formatRecover,
  formatThreshold,
  getDatasourceText,
  getMetricDefinition,
  getMetricText,
  metricDefaults,
  metricDefinitions,
  metricGroups,
  type AlertDatasource,
  type AlertMetric,
} from './hostAlertRuleMetrics'

// Existing form defaults are a compatibility contract when changing a metric.
const existingDefaults: [AlertMetric, number, number, number, number, number][] = [
  ['cpu_usage', 80, 4, 5, 70, 3],
  ['memory_usage', 90, 4, 5, 85, 3],
  ['memory_available_percent', 15, 1, 1, 20, 3],
  ['disk_usage', 85, 3, 3, 80, 3],
  ['disk_io_await', 0.05, 1, 1, 0.04, 3],
  ['disk_io_pressure', 80, 1, 1, 70, 3],
  ['inode_usage', 85, 1, 1, 80, 3],
  ['filesystem_readonly', 1, 1, 1, 1, 1],
  ['cpu_iowait', 10, 1, 1, 7, 3],
  ['load_per_core', 1, 1, 1, 0.7, 3],
  ['network_errors_rate', 1, 1, 1, 0.5, 2],
  ['network_drops_rate', 1, 1, 1, 0.5, 2],
  ['agent_offline', 180, 1, 1, 180, 2],
  ['agent_report_stale', 180, 1, 1, 180, 2],
  ['prometheus_target_down', 0.99, 1, 1, 0.99, 2],
  ['agent_metrics_stale', 180, 1, 1, 180, 2],
  ['process_missing', 1, 1, 1, 1, 2],
  ['process_cpu_usage', 80, 3, 5, 70, 3],
  ['process_memory_usage', 85, 3, 5, 75, 3],
  ['process_restarted', 1, 1, 1, 1, 1],
  ['port_listen', 1, 1, 1, 1, 2],
  ['http_health', 1, 1, 1, 1, 2],
  ['smart_health', 1, 1, 1, 1, 1],
  ['disk_temperature', 70, 1, 1, 65, 2],
  ['jvm_heap_usage', 85, 2, 3, 75, 3],
  ['jvm_thread_count', 1000, 2, 3, 800, 3],
  ['jvm_gc_time_rate', 0.25, 2, 3, 0.2, 3],
]

const template = (metric: AlertMetric): HostAlertRuleTemplate => ({
  key: 'test',
  name: getMetricText(metric),
  metric,
  datasource: getMetricDefinition(metric).recommendedDatasource,
  ...metricDefaults(metric),
  windowSeconds: 300,
  aggregation: 'avg',
  repeatInterval: 600,
  severity: 'warning',
})

describe('host alert metric catalogue', () => {
  it('makes all 27 supported metrics discoverable exactly once with their labels', () => {
    const options = metricGroups.flatMap(group => group.options)
    expect(options).toHaveLength(27)
    expect(new Set(options.map(option => option.value))).toEqual(new Set(existingDefaults.map(([metric]) => metric)))
    expect(Object.keys(metricDefinitions)).toHaveLength(27)
    for (const group of metricGroups) {
      expect(group.options.length).toBeGreaterThan(0)
      for (const option of group.options) {
        expect(getMetricDefinition(option.value).category).toBe(group.label)
        expect(option.label).toBe(getMetricText(option.value))
        expect(option.label).not.toBe(option.value)
      }
    }
  })

  it.each(existingDefaults)('preserves %s defaults used by existing rule forms', (metric, threshold, triggerCount, triggerTotal, recoverThreshold, recoverCount) => {
    expect(metricDefaults(metric)).toEqual({ threshold, triggerCount, triggerTotal, recoverThreshold, recoverCount })
  })

  it('returns independent defaults for each editor', () => {
    const first = metricDefaults('cpu_usage')
    first.threshold = 99
    expect(metricDefaults('cpu_usage').threshold).toBe(80)
    const watch = createDefaultWatchConfig('http_health')
    watch.path = '/changed'
    expect(createDefaultWatchConfig('http_health').path).toBe('/health')
  })

  it('offers only data sources used by backend evaluation and normalization', () => {
    const expectedGroups: { metrics: AlertMetric[]; sources: AlertDatasource[] }[] = [
      { metrics: ['cpu_usage', 'memory_usage', 'disk_usage'], sources: ['db_snapshot', 'prometheus'] },
      { metrics: ['agent_offline', 'agent_report_stale'], sources: ['db_snapshot'] },
      { metrics: ['process_missing', 'process_cpu_usage', 'process_memory_usage', 'process_restarted', 'port_listen', 'http_health', 'jvm_heap_usage', 'jvm_thread_count'], sources: ['agent_snapshot'] },
      { metrics: ['memory_available_percent', 'disk_io_await', 'disk_io_pressure', 'inode_usage', 'filesystem_readonly', 'cpu_iowait', 'load_per_core', 'network_errors_rate', 'network_drops_rate', 'prometheus_target_down', 'agent_metrics_stale', 'smart_health', 'disk_temperature', 'jvm_gc_time_rate'], sources: ['prometheus'] },
    ]
    expect(expectedGroups.flatMap(group => group.metrics)).toHaveLength(27)
    for (const group of expectedGroups) {
      for (const metric of group.metrics) {
        const definition = getMetricDefinition(metric)
        expect(definition.datasources, metric).toEqual(group.sources)
        expect(definition.recommendedDatasource, metric).toBe(group.sources[0])
      }
    }
  })

  it('uses the exact inclusive boundaries from backend evaluation', () => {
    const lowMetrics = new Set<AlertMetric>(['memory_available_percent', 'prometheus_target_down', 'process_missing', 'port_listen', 'http_health', 'smart_health'])
    const timeouts = new Set<AlertMetric>(['agent_offline', 'agent_report_stale', 'agent_metrics_stale'])
    for (const [metric] of existingDefaults) {
      const expected = lowMetrics.has(metric) ? ['<', '>='] : timeouts.has(metric) ? ['>', '<='] : ['>=', '<']
      const definition = getMetricDefinition(metric)
      expect([definition.triggerOperator, definition.recoverOperator], metric).toEqual(expected)
    }
  })

  it('limits no-data alerting to the two metrics the backend handles', () => {
    const supported = existingDefaults.map(([metric]) => metric).filter(metric => getMetricDefinition(metric).supportsNoDataAlert)
    expect(supported).toEqual(['prometheus_target_down', 'agent_metrics_stale'])
  })

  it('offers aggregation controls only for configurable Prometheus expressions', () => {
    const supported = existingDefaults.map(([metric]) => metric).filter(metric => getMetricDefinition(metric).aggregationEditable)
    expect(supported).toEqual(['cpu_usage', 'memory_usage', 'memory_available_percent', 'disk_usage', 'load_per_core'])
    expect(getMetricDefinition('jvm_gc_time_rate').aggregationLabel).toBe('每秒速率')
    expect(getMetricDefinition('filesystem_readonly').aggregationLabel).toBe('最大值')
    expect(getMetricDefinition('smart_health').aggregationLabel).toBe('最小值')
  })

  it('hides inapplicable windows and respects the backend minimum lookback periods', () => {
    for (const [metric] of existingDefaults) {
      const definition = getMetricDefinition(metric)
      expect(definition.usesWindow, metric).toBe(definition.datasources.includes('prometheus') && metric !== 'inode_usage')
      expect(definition.windowMinSeconds, metric).toBe(metric === 'prometheus_target_down' ? 180 : metric === 'agent_metrics_stale' ? 300 : 1)
    }
    expect(getMetricDefinition('inode_usage').aggregationLabel).toBe('当前使用率')
  })

  it('keeps ratios bounded without capping multi-process CPU or counts at 100', () => {
    expect(getMetricDefinition('cpu_usage').max).toBe(100)
    expect(getMetricDefinition('memory_available_percent').max).toBe(100)
    expect(getMetricDefinition('prometheus_target_down').max).toBe(1)
    for (const metric of ['process_cpu_usage', 'process_missing', 'jvm_thread_count', 'load_per_core'] as const) {
      expect(getMetricDefinition(metric).max).toBeUndefined()
    }
  })

  it('keeps the complete watch configuration when selecting a metric family', () => {
    const common = {
      watchId: 'nginx', type: 'process', nameRegex: 'nginx', cmdlineRegex: '', minCount: 1,
      protocol: 'tcp', scheme: 'http', address: '', port: 80, path: '/health', method: 'GET',
      expected: 'listening', expectedStatus: 200, timeoutSeconds: 3, bodyRegex: '',
      diskType: 'hdd', awaitThresholdSeconds: 0.05,
    }
    expect(createDefaultWatchConfig('process_missing')).toEqual(common)
    expect(createDefaultWatchConfig('process_cpu_usage')).toEqual({ ...common, watchId: 'java', nameRegex: 'java' })
    expect(createDefaultWatchConfig('port_listen')).toEqual({ ...common, watchId: 'tcp_80', type: 'port', nameRegex: '' })
    expect(createDefaultWatchConfig('http_health')).toEqual({ ...common, watchId: 'http_health', type: 'http', nameRegex: '', address: '127.0.0.1', port: 8080, expected: '' })
    for (const metric of ['jvm_heap_usage', 'jvm_thread_count', 'jvm_gc_time_rate'] as const) {
      expect(createDefaultWatchConfig(metric)).toEqual({ ...common, watchId: 'jvm_http', type: 'jvm_http', nameRegex: '', address: '127.0.0.1', port: 9404, path: '/metrics', expected: '' })
    }
    for (const metric of ['disk_io_await', 'disk_io_pressure'] as const) {
      expect(createDefaultWatchConfig(metric)).toEqual({ ...common, watchId: '', type: 'disk_io', nameRegex: '', expected: '' })
    }
  })
})

describe('host alert condition descriptions', () => {
  it.each([
    ['cpu_usage', 80, '80.00%'],
    ['process_cpu_usage', 200, '200.00%'],
    ['disk_io_await', 0.05, '0.050 秒'],
    ['agent_report_stale', 180, '180 秒'],
    ['process_missing', 1, '1 个'],
    ['network_errors_rate', 0.5, '0.50 次/s'],
    ['jvm_gc_time_rate', 0.25, '0.250 秒/s'],
    ['disk_temperature', 70, '70 °C'],
    ['prometheus_target_down', 0.99, '0.99'],
  ] as const)('formats %s values with the correct unit and precision', (metric, value, expected) => {
    expect(formatThreshold(metric, value)).toBe(expected)
  })

  it.each([
    ['filesystem_readonly', '可写', '只读', '可写'],
    ['process_restarted', '未重启', '重启', '未重启'],
    ['port_listen', '未监听', '监听', '监听'],
    ['http_health', '失败', '健康', '健康'],
    ['smart_health', '异常', '健康', '健康'],
  ] as const)('distinguishes measured and recovery states for %s', (metric, zero, one, recovery) => {
    expect(getMetricDefinition(metric).state).toBe(true)
    expect(formatThreshold(metric, 0)).toBe(zero)
    expect(formatThreshold(metric, 1)).toBe(one)
    expect(formatRecover(metric, 1)).toBe(recovery)
  })

  it('preserves unknown labels and marks unavailable measurements', () => {
    expect(getMetricText('future_metric')).toBe('future_metric')
    expect(getMetricText('toString')).toBe('toString')
    expect(getDatasourceText('future_source')).toBe('future_source')
    expect(getDatasourceText()).toBe('DB 快照')
    expect(formatThreshold('cpu_usage')).toBe('-')
    expect(formatThreshold('cpu_usage', Number.NaN)).toBe('-')
    expect(formatRecover('cpu_usage', null)).toBe('-')
    expect(formatThreshold('future_metric', 2)).toBe('2')
  })

  it('explains M-of-N checks and exact trigger/recovery boundaries', () => {
    expect(describeTemplate(template('cpu_usage'))).toBe('最近 5 次检查中命中 4 次，大于等于 80.00%时触发，连续 3 次低于 70.00%后恢复')
    expect(describeTemplate(template('memory_available_percent'))).toContain('低于 15.00%时触发，连续 3 次大于等于 20.00%后恢复')
    expect(describeTemplate(template('agent_report_stale'))).toContain('超过 180 秒时触发，连续 2 次小于等于 180 秒后恢复')
    expect(describeTemplate(template('http_health'))).toContain('失败时触发，连续 2 次健康后恢复')
    expect(describeTemplate(template('filesystem_readonly'))).toContain('只读时触发，连续 1 次可写后恢复')
    expect(describeTemplate(template('process_restarted'))).toContain('重启时触发，连续 1 次未重启后恢复')
  })

  it('includes both busy and await conditions for disk pressure templates', () => {
    const item = template('disk_io_pressure')
    item.watchConfig = { watchId: '', type: 'disk_io', awaitThresholdSeconds: 0.02 }
    expect(describeTemplate(item)).toContain('busy 大于等于 80.00% 且 await 超过 0.020 秒')
    expect(describeTemplate(item)).toContain('连续 3 次 busy 低于 70.00%或延迟已恢复后恢复')
  })
})
