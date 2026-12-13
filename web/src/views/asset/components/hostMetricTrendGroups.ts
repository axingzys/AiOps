export type TrendRange = '1h' | '24h' | '7d' | '15d' | '30d'

export type TrendMetricField =
  | 'cpuUsage'
  | 'memoryUsage'
  | 'diskUsage'
  | 'load1'
  | 'networkRecvRate'
  | 'networkSendRate'
  | 'networkErrorRate'
  | 'networkDropRate'
  | 'diskReadRate'
  | 'diskWriteRate'
  | 'cpuIOWaitRatio'
  | 'pressureIOSomeRatio'
  | 'pressureIOFullRatio'
  | 'diskBusyRatio'
  | 'diskAwaitSeconds'
  | 'diskReadAwaitSeconds'
  | 'diskWriteAwaitSeconds'
  | 'diskIOPS'
  | 'diskQueueDepth'
  | 'diskInFlight'
  | 'processorQueueLength'
  | 'windowsDiskQueue'
  | 'windowsDiskBusy'
  | 'windowsReadLatencyMs'
  | 'windowsWriteLatencyMs'
  | 'inodeUsage'
  | 'filesystemReadonlyCount'

export type TrendUnit =
  | 'percent'
  | 'ratioPercent'
  | 'load'
  | 'rate'
  | 'seconds'
  | 'milliseconds'
  | 'iops'
  | 'count'

export type TrendGroupKey =
  | 'resource'
  | 'load'
  | 'throughput'
  | 'network-errors'
  | 'disk-throughput'
  | 'disk-pressure'

export interface HostMetricTrendPoint {
  timestamp: number
  time: string
  cpuUsage: number | null
  memoryUsage: number | null
  diskUsage: number | null
  load1?: number | null
  networkRecvRate?: number | null
  networkSendRate?: number | null
  networkErrorRate?: number | null
  networkDropRate?: number | null
  diskReadRate?: number | null
  diskWriteRate?: number | null
  cpuIOWaitRatio?: number | null
  pressureIOSomeRatio?: number | null
  pressureIOFullRatio?: number | null
  diskBusyRatio?: number | null
  diskAwaitSeconds?: number | null
  diskReadAwaitSeconds?: number | null
  diskWriteAwaitSeconds?: number | null
  diskIOPS?: number | null
  diskQueueDepth?: number | null
  diskInFlight?: number | null
  processorQueueLength?: number | null
  windowsDiskQueue?: number | null
  windowsDiskBusy?: number | null
  windowsReadLatencyMs?: number | null
  windowsWriteLatencyMs?: number | null
  windowsReadState?: number
  windowsWriteState?: number
  windowsBusyState?: number
  windowsSlowDisk?: string
  inodeUsage?: number | null
  filesystemReadonlyCount?: number | null
}

export interface TrendSeriesMeta {
  name: string
  field: TrendMetricField
  color: string
  unit: TrendUnit
  area?: boolean
}

export interface TrendChartSection {
  key: string
  title: string
  unit: TrendUnit
  series: TrendSeriesMeta[]
}

export interface TrendGroupMeta {
  key: TrendGroupKey
  title: string
  shortTitle: string
  description: string
  sections: TrendChartSection[]
}

export const trendGroups: TrendGroupMeta[] = [
  {
    key: 'resource',
    title: '资源水位',
    shortTitle: '资源',
    description: 'CPU、内存、磁盘容量和 inode 使用率',
    sections: [
      {
        key: 'resource-usage',
        title: '资源占用',
        unit: 'percent',
        series: [
          { name: 'CPU', field: 'cpuUsage', color: '#2563eb', unit: 'percent', area: true },
          { name: '内存', field: 'memoryUsage', color: '#16a34a', unit: 'percent' },
          { name: '磁盘容量', field: 'diskUsage', color: '#f59e0b', unit: 'percent' },
          { name: 'inode', field: 'inodeUsage', color: '#0f766e', unit: 'percent' }
        ]
      }
    ]
  },
  {
    key: 'load',
    title: '系统负载',
    shortTitle: '负载',
    description: 'Load、CPU iowait 和 Linux PSI IO',
    sections: [
      {
        key: 'load-average',
        title: '负载',
        unit: 'load',
        series: [
          { name: 'Load(1m)', field: 'load1', color: '#6366f1', unit: 'load' }
        ]
      },
      {
        key: 'io-wait-pressure',
        title: '等待压力',
        unit: 'percent',
        series: [
          { name: 'CPU iowait', field: 'cpuIOWaitRatio', color: '#ef4444', unit: 'percent' },
          { name: 'PSI some', field: 'pressureIOSomeRatio', color: '#a855f7', unit: 'ratioPercent' },
          { name: 'PSI full', field: 'pressureIOFullRatio', color: '#9333ea', unit: 'ratioPercent' }
        ]
      }
    ]
  },
  {
    key: 'throughput',
    title: '网络吞吐',
    shortTitle: '网络',
    description: '网络接收和发送速率',
    sections: [
      {
        key: 'network-throughput',
        title: '网络吞吐',
        unit: 'rate',
        series: [
          { name: '网络接收', field: 'networkRecvRate', color: '#0ea5e9', unit: 'rate' },
          { name: '网络发送', field: 'networkSendRate', color: '#0891b2', unit: 'rate' }
        ]
      }
    ]
  },
  {
    key: 'network-errors',
    title: '网络异常',
    shortTitle: '网络异常',
    description: '网络错误和丢包速率',
    sections: [
      {
        key: 'network-errors',
        title: '错误与丢包',
        unit: 'iops',
        series: [
          { name: '网络错误', field: 'networkErrorRate', color: '#dc2626', unit: 'iops' },
          { name: '网络丢包', field: 'networkDropRate', color: '#f97316', unit: 'iops' }
        ]
      }
    ]
  },
  {
    key: 'disk-throughput',
    title: '磁盘吞吐',
    shortTitle: '磁盘吞吐',
    description: '磁盘读写吞吐和 IOPS',
    sections: [
      {
        key: 'disk-rate',
        title: '磁盘读写',
        unit: 'rate',
        series: [
          { name: '磁盘读取', field: 'diskReadRate', color: '#8b5cf6', unit: 'rate' },
          { name: '磁盘写入', field: 'diskWriteRate', color: '#c026d3', unit: 'rate' }
        ]
      },
      {
        key: 'disk-iops',
        title: 'IOPS',
        unit: 'iops',
        series: [
          { name: 'IOPS', field: 'diskIOPS', color: '#d97706', unit: 'iops' }
        ]
      }
    ]
  },
  {
    key: 'disk-pressure',
    title: '磁盘压力',
    shortTitle: '磁盘压力',
    description: '磁盘 busy、await、queue 和 in-flight',
    sections: [
      {
        key: 'disk-busy',
        title: '忙碌度',
        unit: 'percent',
        series: [
          { name: 'busy', field: 'diskBusyRatio', color: '#dc2626', unit: 'percent' }
        ]
      },
      {
        key: 'disk-latency',
        title: '延迟',
        unit: 'seconds',
        series: [
          { name: 'await', field: 'diskAwaitSeconds', color: '#7c3aed', unit: 'seconds' },
          { name: 'read await', field: 'diskReadAwaitSeconds', color: '#2563eb', unit: 'seconds' },
          { name: 'write await', field: 'diskWriteAwaitSeconds', color: '#c026d3', unit: 'seconds' }
        ]
      },
      {
        key: 'disk-queue',
        title: '队列',
        unit: 'count',
        series: [
          { name: 'queue', field: 'diskQueueDepth', color: '#ea580c', unit: 'count' },
          { name: 'in-flight', field: 'diskInFlight', color: '#475569', unit: 'count' }
        ]
      }
    ]
  }
]

const windowsLoadGroup: TrendGroupMeta = {
  key: 'load',
  title: '系统负载',
  shortTitle: '负载',
  description: 'CPU 使用率和等待执行的线程数',
  sections: [
    {
      key: 'cpu-usage',
      title: 'CPU 使用率',
      unit: 'percent',
      series: [{ name: 'CPU 使用率', field: 'cpuUsage', color: '#6366f1', unit: 'percent' }]
    },
    {
      key: 'processor-queue',
      title: '处理器队列（线程数）',
      unit: 'count',
      series: [{ name: '处理器队列', field: 'processorQueueLength', color: '#ea580c', unit: 'count' }]
    }
  ]
}

const windowsDiskPressureGroup: TrendGroupMeta = {
  key: 'disk-pressure',
  title: '磁盘压力',
  shortTitle: '磁盘压力',
  description: '各盘符的读写延迟、待完成 I/O 请求数和忙碌率',
  sections: [
    {
      key: 'disk-latency',
      title: '最高盘符延迟',
      unit: 'milliseconds',
      series: [
        { name: '读延迟', field: 'windowsReadLatencyMs', color: '#7c3aed', unit: 'milliseconds' },
        { name: '写延迟', field: 'windowsWriteLatencyMs', color: '#c026d3', unit: 'milliseconds' }
      ]
    },
    {
      key: 'disk-queue',
      title: '最长 I/O 队列（请求数）',
      unit: 'count',
      series: [{ name: 'I/O 队列', field: 'windowsDiskQueue', color: '#ea580c', unit: 'count' }]
    },
    {
      key: 'disk-busy',
      title: '最高忙碌率',
      unit: 'percent',
      series: [{ name: '忙碌率', field: 'windowsDiskBusy', color: '#dc2626', unit: 'percent' }]
    }
  ]
}

const windowsTrendGroups = trendGroups.map(group => {
  if (group.key === 'load') return windowsLoadGroup
  if (group.key === 'disk-pressure') return windowsDiskPressureGroup
  return group
})

export const getHostTrendGroups = (osType?: string) => osType === 'windows' ? windowsTrendGroups : trendGroups

export const formatWindowsCounterState = (state?: number) => {
  if (state === 1) return '等待采样'
  if (state === 2) return '该时段无读写'
  return '计数器不可用'
}

export const formatMilliseconds = (value?: number | null) => {
  if (typeof value !== 'number' || !Number.isFinite(value)) return '-'
  if (value > 0 && value < 0.01) return '<0.01 ms'
  return `${value.toFixed(value >= 10 ? 1 : 2)} ms`
}

export const formatRate = (value?: number | null) => {
  if (value === undefined || value === null || Number.isNaN(Number(value))) return '-'
  const units = ['B/s', 'KB/s', 'MB/s', 'GB/s', 'TB/s']
  let current = Number(value)
  let index = 0
  while (current >= 1024 && index < units.length - 1) {
    current /= 1024
    index += 1
  }
  return `${current.toFixed(current >= 10 || index === 0 ? 0 : 1)} ${units[index]}`
}

export const formatPercent = (value?: number | null) => {
  if (value === undefined || value === null || Number.isNaN(Number(value))) return '-'
  return `${Number(value).toFixed(2)}%`
}

export const formatLoad = (value?: number | null) => {
  if (value === undefined || value === null || Number.isNaN(Number(value))) return '-'
  return Number(value).toFixed(Number(value) >= 10 ? 1 : 2)
}

export const formatCount = (value?: number | null) => {
  if (value === undefined || value === null || Number.isNaN(Number(value))) return '-'
  return Number(value).toFixed(Number(value) >= 10 ? 0 : 1)
}

export const formatIOPS = (value?: number | null) => {
  if (value === undefined || value === null || Number.isNaN(Number(value))) return '-'
  return `${Number(value).toFixed(Number(value) >= 10 ? 0 : 1)} ops/s`
}

export const formatSeconds = (value?: number | null) => {
  if (value === undefined || value === null || Number.isNaN(Number(value))) return '-'
  const ms = Number(value) * 1000
  if (ms < 1000) return `${ms.toFixed(ms >= 10 ? 0 : 1)} ms`
  return `${Number(value).toFixed(2)} s`
}
