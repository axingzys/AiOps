import type { HostAlertRule, HostAlertWatchConfig } from '@/api/monitor-host'

export type ProcessAlertMetric =
  | 'process_missing'
  | 'process_cpu_usage'
  | 'process_memory_usage'
  | 'process_restarted'

export interface ProcessAlertHostContext {
  id?: number
  name?: string
  ip?: string
  primaryPrivateIp?: string
  primaryPublicIp?: string
}

export interface ProcessAlertRow {
  pid?: number
  name?: string
  displayName?: string
  command?: string
  cpuPercent?: number
  memoryPercent?: number
}

export interface ProcessAlertRuleOption {
  metric: ProcessAlertMetric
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

export interface ProcessAlertBuildOptions {
  commandRegex?: string
}

export const processAlertRuleOptions: ProcessAlertRuleOption[] = [
  {
    metric: 'process_missing',
    label: '进程存活',
    description: '进程数量低于 1 时触发',
    severity: 'critical',
    threshold: 1,
    recoverThreshold: 1,
    windowSeconds: 180,
    aggregation: 'last',
    triggerCount: 1,
    triggerTotal: 1,
    recoverCount: 2,
    repeatInterval: 600
  },
  {
    metric: 'process_cpu_usage',
    label: 'CPU 偏高',
    description: '进程 CPU（单核累计）持续偏高',
    severity: 'warning',
    threshold: 80,
    recoverThreshold: 70,
    windowSeconds: 300,
    aggregation: 'last',
    triggerCount: 3,
    triggerTotal: 5,
    recoverCount: 3,
    repeatInterval: 600
  },
  {
    metric: 'process_memory_usage',
    label: '内存偏高',
    description: '进程内存使用率持续偏高',
    severity: 'warning',
    threshold: 80,
    recoverThreshold: 70,
    windowSeconds: 300,
    aggregation: 'last',
    triggerCount: 3,
    triggerTotal: 5,
    recoverCount: 3,
    repeatInterval: 600
  },
  {
    metric: 'process_restarted',
    label: '进程重启',
    description: '采集窗口内发现进程重启时触发',
    severity: 'warning',
    threshold: 1,
    recoverThreshold: 1,
    windowSeconds: 180,
    aggregation: 'last',
    triggerCount: 1,
    triggerTotal: 1,
    recoverCount: 1,
    repeatInterval: 600
  }
]

const sensitiveKeyPattern = '[A-Za-z0-9_.-]*(?:password|passwd|pwd|token|secret|access[-_]?key|private[-_]?key|authorization|credential)[A-Za-z0-9_.-]*'
const quotedOrBareValuePattern = '(?:"[^"]*"|\'[^\']*\'|[^\\s]+)'
const quotedOrBareNonFlagValuePattern = '(?:"[^"]*"|\'[^\']*\'|(?!-)[^\\s]+)'

const firstNonEmpty = (values: Array<string | number | null | undefined>) => {
  for (const value of values) {
    const text = String(value ?? '').trim()
    if (text) return text
  }
  return ''
}

const basename = (value: string) => {
  const text = value.trim()
  if (!text) return ''
  return text.split(/[\\/]/).filter(Boolean).pop() || text
}

const commandExecutableName = (command?: string) => {
  const text = String(command || '').trim()
  if (!text) return ''
  const quotedMatch = text.match(/^(['"])(.*?)\1/)
  const firstToken = quotedMatch ? quotedMatch[2] : text.split(/\s+/)[0]
  return basename(firstToken)
}

const normalizedHostId = (hostId?: number | string | null) => {
  const value = Number(hostId || 0)
  return Number.isFinite(value) && value > 0 ? value : 0
}

export const processAlertOptionByMetric = (metric: ProcessAlertMetric) => {
  return processAlertRuleOptions.find(item => item.metric === metric) || processAlertRuleOptions[0]
}

export const processDisplayName = (process: ProcessAlertRow) => {
  const displayName = firstNonEmpty([process.displayName, process.name])
  if (displayName) return displayName
  const executableName = commandExecutableName(process.command)
  if (executableName) return executableName
  return process.pid ? `PID ${process.pid}` : '未知进程'
}

export const processBaseName = (process: ProcessAlertRow) => {
  return basename(firstNonEmpty([
    process.name,
    commandExecutableName(process.command),
    process.displayName,
    process.pid ? `pid_${process.pid}` : ''
  ])) || 'process'
}

export const hostDisplayTarget = (host: ProcessAlertHostContext) => {
  return firstNonEmpty([
    host.primaryPrivateIp,
    host.ip,
    host.primaryPublicIp,
    host.name
  ]) || '当前主机'
}

export const requireHostId = (host: ProcessAlertHostContext) => {
  const hostId = normalizedHostId(host.id)
  if (!hostId) {
    throw new Error('Process alert quick-create requires a valid host id')
  }
  return hostId
}

export const maskSensitiveCommand = (value?: string | null) => {
  const text = String(value || '')
  if (!text) return ''

  const authorizationHeaderPattern = /(['"])((?:proxy-)?authorization\s*:\s*).*?\1/gi
  const keyValuePattern = new RegExp(`(\\b${sensitiveKeyPattern}\\s*=\\s*)${quotedOrBareValuePattern}`, 'gi')
  const flagValuePattern = new RegExp(`((?:^|\\s)--?${sensitiveKeyPattern}\\s+)${quotedOrBareNonFlagValuePattern}`, 'gi')

  return text
    .replace(authorizationHeaderPattern, (_match, quote: string, prefix: string) => `${quote}${prefix}******${quote}`)
    .replace(keyValuePattern, (_match, prefix: string) => `${prefix}******`)
    .replace(flagValuePattern, (_match, prefix: string) => `${prefix}******`)
}

export const escapeRegexLiteral = (value: string) => {
  return String(value || '').replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

export const sanitizeWatchIDPart = (value?: string | number | null) => {
  const sanitized = String(value ?? '')
    .trim()
    .toLowerCase()
    .normalize('NFKD')
    .replace(/[^a-z0-9]+/g, '_')
    .replace(/^_+|_+$/g, '')
    .replace(/_+/g, '_')

  return sanitized.slice(0, 48) || 'unknown'
}

export const shortStableHash = (value?: string | number | null) => {
  const text = String(value ?? '')
  let hash = 0x811c9dc5

  for (let index = 0; index < text.length; index += 1) {
    hash ^= text.charCodeAt(index)
    hash = Math.imul(hash, 0x01000193)
  }

  return (hash >>> 0).toString(36).padStart(7, '0').slice(0, 8)
}

export const isGenericProcessName = (value?: string | null) => {
  const name = basename(String(value || '').trim()).toLowerCase()
  if (!name) return true

  return [
    'bash',
    'dash',
    'deno',
    'dotnet',
    'fish',
    'go',
    'java',
    'ksh',
    'node',
    'npm',
    'perl',
    'php',
    'pnpm',
    'python',
    'python2',
    'python3',
    'ruby',
    'sh',
    'yarn',
    'zsh'
  ].includes(name)
}

export const buildProcessWatchID = (
  host: ProcessAlertHostContext,
  process: ProcessAlertRow,
  commandRegex?: string
) => {
  const hostId = normalizedHostId(host.id)
  const hostPart = hostId ? `host_${hostId}` : sanitizeWatchIDPart(hostDisplayTarget(host))
  const baseName = processBaseName(process)
  const processPart = sanitizeWatchIDPart(baseName)
  const commandRegexPart = String(commandRegex || '').trim()
  const hashHostPart = hostId ? String(hostId) : hostDisplayTarget(host)
  const hash = shortStableHash([hashHostPart, baseName, commandRegexPart].join('|'))

  return `process_${hostPart}_${processPart}_${hash}`
}

export const buildProcessWatchConfig = (
  host: ProcessAlertHostContext,
  process: ProcessAlertRow,
  options?: ProcessAlertBuildOptions
): HostAlertWatchConfig => {
  const commandRegex = String(options?.commandRegex || '').trim()
  const config: HostAlertWatchConfig = {
    watchId: buildProcessWatchID(host, process, commandRegex),
    type: 'process',
    nameRegex: `^${escapeRegexLiteral(processBaseName(process))}$`,
    minCount: 1
  }

  if (commandRegex) {
    config.cmdlineRegex = commandRegex
  }

  return config
}

export const buildProcessAlertRulePayload = (
  host: ProcessAlertHostContext,
  process: ProcessAlertRow,
  metric: ProcessAlertMetric,
  options?: ProcessAlertBuildOptions
): HostAlertRule => {
  const ruleOption = processAlertOptionByMetric(metric)
  const hostId = requireHostId(host)
  const watchConfig = buildProcessWatchConfig(host, process, options)
  const target = hostDisplayTarget(host)
  const processName = processDisplayName(process)

  return {
    name: `${target} ${processName} ${ruleOption.label}`,
    hostId,
    hostIds: [hostId],
    metric: ruleOption.metric,
    threshold: ruleOption.threshold,
    alertInterval: ruleOption.repeatInterval,
    windowSeconds: ruleOption.windowSeconds,
    aggregation: ruleOption.aggregation,
    triggerCount: ruleOption.triggerCount,
    triggerTotal: ruleOption.triggerTotal,
    recoverThreshold: ruleOption.recoverThreshold,
    recoverCount: ruleOption.recoverCount,
    repeatInterval: ruleOption.repeatInterval,
    datasource: 'agent_snapshot',
    dimensionKey: 'watch_id',
    dimensionValue: watchConfig.watchId,
    noDataPolicy: 'ignore',
    watchConfig,
    severity: ruleOption.severity,
    enabled: true,
    description: '由主机采集详情进程行生成。'
  }
}

export const ruleAppliesToHost = (rule: HostAlertRule, hostId?: number | string | null) => {
  const targetHostId = normalizedHostId(hostId)
  if (!targetHostId) return false

  const ruleHostId = normalizedHostId(rule.hostId)
  if (ruleHostId === targetHostId) return true

  const scopedHostIds = (rule.hostIds || [])
    .map(id => normalizedHostId(id))
    .filter(id => id > 0)

  if (!ruleHostId && scopedHostIds.length === 0) return true
  return scopedHostIds.includes(targetHostId)
}

export const ruleMatchesProcessWatch = (
  rule: HostAlertRule,
  hostId: number | string | null | undefined,
  metric: ProcessAlertMetric,
  watchId: string
) => {
  const targetWatchId = String(watchId || '').trim()
  if (!targetWatchId) return false
  if (!ruleAppliesToHost(rule, hostId)) return false
  if (rule.metric !== metric) return false

  return [rule.dimensionValue, rule.watchConfig?.watchId]
    .some(value => String(value || '').trim() === targetWatchId)
}
