import type { InstancePerformanceEngine, InstancePerformanceResult, InstancePerformanceValues } from '@/api/instancePerformance'

export type Destination = 'sessions' | 'slow' | 'capacity'
const numberFormatter = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 2 })

function formatPercent(value?: number) {
  return value == null ? '—' : `${formatNumber(value)}%`
}

function formatBytes(value?: number) {
  if (value == null) return '—'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let index = 0
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024
    index++
  }
  return `${formatNumber(value)} ${units[index]}`
}

export function formatNumber(value?: number) { return value == null ? '—' : numberFormatter.format(value) }
function formatUptime(value?: number) {
  if (value == null) return '—'
  const days = Math.floor(value / 86400)
  const hours = Math.floor(value % 86400 / 3600)
  const minutes = Math.floor(value % 3600 / 60)
  if (days) return `${days} 天 ${hours} 小时`
  if (hours) return `${hours} 小时 ${minutes} 分钟`
  if (minutes) return `${minutes} 分钟`
  return `${value} 秒`
}

interface Metric {
  label: string
  value: string
  detail?: string
  destination?: Destination
  accessibleName?: string
}

export function performanceMetrics(engine: InstancePerformanceEngine, result?: InstancePerformanceResult): Metric[] {
  const live = result?.status === 'ok'
  const latest = result?.latest
  const values = latest?.values
  const capacity = result?.capacity
  const hasCapacity = result?.capacityStatus !== 'denied'
  const connectionDetail = latest?.maxConnections ? `上限 ${formatNumber(latest.maxConnections)}` : undefined
  const window = values?.windowSeconds ? `近 ${Math.round(values.windowSeconds)} 秒` : undefined
  const uptime = { label: '运行时长', value: formatUptime(latest?.uptimeSeconds) }

  if (engine === 'postgresql') {
    const deadlocks = values?.deadlocksDelta
    const tpsDetails = [window, deadlocks == null ? '' : `死锁 ${formatNumber(deadlocks)} 次`].filter(Boolean).join(' / ')
    const cards: Metric[] = [
      uptime,
      { label: '连接数', value: formatNumber(values?.connections),
        detail: live && values?.connections == null ? '当前凭据无法完整统计会话' : connectionDetail,
        destination: 'sessions', accessibleName: '查看授权库会话' },
      { label: '活跃会话', value: formatNumber(values?.activeSessions),
        detail: live && values?.activeSessions == null ? '部分会话状态不可见' : undefined },
      { label: live || !latest ? '实时 TPS' : '最近 TPS', value: formatNumber(values?.transactionsPerSecond),
        detail: tpsDetails || (latest ? '等待连续采样' : undefined) },
      { label: '共享缓冲命中率', value: formatPercent(values?.hitsPercent) }
    ]
    if (hasCapacity) cards.push({
      label: '默认库容量', value: capacity?.totalSizeText || '—',
      detail: capacity ? [result?.capacityDatabase, capacity.collectedAt].filter(Boolean).join(' / ')
        : result?.capacityStatus === 'error' ? '容量读取失败' : '暂无容量快照',
      destination: 'capacity', accessibleName: '查看默认库容量趋势'
    })
    return cards
  }

  if (engine === 'redis') {
    const memoryDetail = latest?.memoryUnlimited
      ? (latest.mode === 'cluster' ? '有主节点未设上限' : '未设内存上限')
      : values?.maxMemoryBytes != null ? `上限 ${formatBytes(values.maxMemoryBytes)}` : undefined
    return [
      { ...uptime, label: latest?.mode === 'cluster' ? '主节点最短运行时长' : uptime.label },
      { label: '连接客户端', value: formatNumber(values?.connections),
        detail: values?.blockedClients != null ? `阻塞 ${formatNumber(values.blockedClients)}` : connectionDetail,
        destination: 'sessions', accessibleName: '查看 Redis 客户端会话' },
      { label: live || !latest ? '实时 OPS' : '最近 OPS', value: formatNumber(values?.opsPerSecond) },
      { label: '已用内存', value: formatBytes(values?.usedMemoryBytes), detail: memoryDetail,
        destination: hasCapacity ? 'capacity' : undefined, accessibleName: '查看 Redis 内存趋势' },
      { label: '键命中率', value: formatPercent(values?.hitsPercent),
        detail: values?.keys != null ? `${formatNumber(values.keys)} 个键` : undefined },
      { label: '淘汰键增量', value: formatNumber(values?.evictedDelta),
        detail: values?.expiredDelta != null ? `同期过期 ${formatNumber(values.expiredDelta)}` : window }
    ]
  }
  const cards: Metric[] = [
    uptime,
    {
      label: live || !latest ? '当前连接数' : '最近连接数', value: formatNumber(values?.connections),
      detail: latest ? `上限 ${formatNumber(latest.maxConnections)}` : '',
      destination: 'sessions', accessibleName: '查看当前实例会话'
    },
    { label: '活跃线程', value: formatNumber(values?.activeThreads), destination: 'sessions', accessibleName: '查看当前实例活跃线程' },
    {
      label: live || !latest ? '实时 QPS' : '最近 QPS', value: formatNumber(values?.qps),
      detail: values?.windowSeconds ? `近 ${Math.round(values.windowSeconds)} 秒` : latest ? '等待连续采样' : ''
    }
  ]
  if (result?.capacityStatus !== 'denied') {
    cards.push({
      label: '库表容量', value: capacity?.totalSizeText || '—',
      detail: capacity ? `${capacity.schemaCount} 个库 · ${capacity.collectedAt}` :
        result?.capacityStatus === 'error' ? '容量读取失败' : '暂无容量快照',
      destination: 'capacity', accessibleName: '查看当前实例容量趋势'
    })
  }
  cards.push({
    label: '慢查询增量', value: formatNumber(values?.slowQueriesDelta),
    detail: latest ? `累计 ${formatNumber(latest.slowQueriesTotal)}，慢日志${latest.slowLogEnabled ? '开启' : '关闭'}` : '',
    destination: 'slow', accessibleName: '查看当前实例慢 SQL'
  })
  return cards
}

const blue = '#245dc9'
const teal = '#007e83'
const violet = '#7047b7'
const amber = '#9a5d0a'
export interface PerformanceChartDefinition {
  title: string
  unit: 'rate' | 'bytes' | 'percent' | 'memory'
  emptyText: string
  series: { key: keyof InstancePerformanceValues; name: string; color: string; axis?: 1 }[]
}

const mysqlCharts: PerformanceChartDefinition[] = [
  {
    title: '查询与连接', unit: 'rate', emptyText: '等待查询和连接采样',
    series: [{ key: 'qps', name: 'QPS', color: blue }, { key: 'connections', name: '当前连接数', color: teal, axis: 1 }, { key: 'activeThreads', name: '活跃线程', color: violet, axis: 1 }]
  },
  {
    title: '网络收发', unit: 'bytes', emptyText: '等待连续采样',
    series: [{ key: 'receivedBytesPerSecond', name: '接收', color: blue }, { key: 'sentBytesPerSecond', name: '发送', color: teal }]
  },
  {
    title: '语句类型', unit: 'rate', emptyText: '等待连续采样',
    series: [{ key: 'selectPerSecond', name: 'SELECT', color: blue }, { key: 'insertPerSecond', name: 'INSERT', color: teal }, { key: 'updatePerSecond', name: 'UPDATE', color: violet }, { key: 'deletePerSecond', name: 'DELETE', color: amber }]
  },
  {
    title: '缓存与临时表', unit: 'percent', emptyText: '该时段暂无可计算的比率',
    series: [{ key: 'bufferHitPercent', name: 'Buffer Pool 命中率', color: blue }, { key: 'diskTempPercent', name: '磁盘临时表占比', color: teal }]
  }
]


export const engineNames: Record<InstancePerformanceEngine, string> = {
  mysql: 'MySQL',
  postgresql: 'PostgreSQL',
  redis: 'Redis'
}

export const performanceCharts: Record<InstancePerformanceEngine, PerformanceChartDefinition[]> = {
  mysql: mysqlCharts,
  postgresql: [
    {
      title: '事务与连接', unit: 'rate', emptyText: '等待事务和连接采样',
      series: [
        { key: 'transactionsPerSecond', name: 'TPS', color: blue },
        { key: 'connections', name: '连接数', color: teal, axis: 1 },
        { key: 'activeSessions', name: '活跃会话', color: violet, axis: 1 }
      ]
    },
    {
      title: '事务提交与回滚', unit: 'rate', emptyText: '等待连续采样',
      series: [{ key: 'commitsPerSecond', name: '提交', color: blue }, { key: 'rollbacksPerSecond', name: '回滚', color: amber }]
    },
    {
      title: '共享缓冲命中率', unit: 'percent', emptyText: '该时段暂无可计算的命中率',
      series: [{ key: 'hitsPercent', name: '命中率', color: teal }]
    },
    {
      title: '临时文件写入', unit: 'bytes', emptyText: '等待连续采样',
      series: [{ key: 'tempBytesPerSecond', name: '临时文件', color: violet }]
    }
  ],
  redis: [
    {
      title: '命令与客户端', unit: 'rate', emptyText: '等待命令和连接采样',
      series: [
        { key: 'opsPerSecond', name: 'OPS', color: blue },
        { key: 'connections', name: '连接客户端', color: teal, axis: 1 },
        { key: 'blockedClients', name: '阻塞客户端', color: amber, axis: 1 }
      ]
    },
    {
      title: '内存使用', unit: 'memory', emptyText: '等待内存采样',
      series: [{ key: 'usedMemoryBytes', name: '已用内存', color: blue }, { key: 'maxMemoryBytes', name: '内存上限', color: violet }]
    },
    {
      title: '键命中率', unit: 'percent', emptyText: '该时段暂无可计算的命中率',
      series: [{ key: 'hitsPercent', name: '命中率', color: teal }]
    },
    {
      title: '键淘汰与过期', unit: 'rate', emptyText: '等待连续采样',
      series: [{ key: 'evictedPerSecond', name: '淘汰', color: amber }, { key: 'expiredPerSecond', name: '过期', color: violet }]
    },
    mysqlCharts[1]
  ]
}
