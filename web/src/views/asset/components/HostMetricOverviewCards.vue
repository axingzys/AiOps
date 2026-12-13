<template>
  <div class="metric-overview">
    <div class="metric-overview-grid">
      <div
        v-for="card in metricCards"
        :key="card.key"
        class="metric-card"
      >
        <div class="metric-card-header">
          <div class="metric-card-label">
            <span class="metric-card-icon" :class="`metric-card-icon-${card.tone}`">
              <el-icon><component :is="card.icon" /></el-icon>
            </span>
            <span>{{ card.label }}</span>
          </div>
          <span class="metric-card-badge" :class="`metric-card-badge-${card.tone}`">{{ card.badge }}</span>
        </div>
        <div class="metric-card-value">{{ card.value }}</div>
        <div class="metric-card-meta">{{ card.meta }}</div>
        <div class="metric-card-progress">
          <el-progress
            :percentage="card.progress"
            :stroke-width="8"
            :show-text="false"
            :color="card.progressColor"
          />
        </div>
      </div>
    </div>

    <div v-if="showLegend" class="metric-overview-legend">
      <span class="legend-item"><span class="legend-dot legend-low"></span>正常 &lt;70%</span>
      <span class="legend-item"><span class="legend-dot legend-high"></span>繁忙 ≥70%</span>
      <span class="legend-item"><span class="legend-dot legend-critical"></span>严重 ≥90%</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { Coin, Cpu, DataLine, Download, Files, Upload } from '@element-plus/icons-vue'
import { formatMilliseconds, formatWindowsCounterState } from './hostMetricTrendGroups'

interface HostMetricSummary {
  cpuCores?: number
  cpuUsage?: number
  memoryTotal?: number
  memoryUsed?: number
  memoryUsage?: number
  diskTotal?: number
  diskUsed?: number
  diskUsage?: number
}

interface HostMetricTrendPoint {
  cpuUsage?: number | null
  load1?: number | null
  networkRecvRate?: number | null
  networkSendRate?: number | null
  diskReadRate?: number | null
  diskWriteRate?: number | null
  cpuIOWaitRatio?: number | null
  diskBusyRatio?: number | null
  diskAwaitSeconds?: number | null
  processorQueueLength?: number | null
  windowsDiskQueue?: number | null
  windowsDiskBusy?: number | null
  windowsReadLatencyMs?: number | null
  windowsWriteLatencyMs?: number | null
  windowsBusyState?: number
  windowsSlowDisk?: string
  inodeUsage?: number | null
  filesystemReadonlyCount?: number | null
}

interface HostMetricTrendData {
  osType?: string
  points?: HostMetricTrendPoint[]
}

type MetricTone = 'cpu' | 'memory' | 'disk' | 'load' | 'network' | 'io'

interface MetricCard {
  key: string
  label: string
  icon: any
  tone: MetricTone
  badge: string
  value: string
  meta: string
  progress: number
  progressColor: string
}

const props = withDefaults(defineProps<{
  summary?: HostMetricSummary | null
  trend?: HostMetricTrendData | null
  showLegend?: boolean
}>(), {
  summary: null,
  trend: null,
  showLegend: false
})

const summaryData = computed<HostMetricSummary>(() => props.summary || {})
const isWindows = computed(() => props.trend?.osType === 'windows')

const trendPoints = computed<HostMetricTrendPoint[]>(() => props.trend?.points || [])

const trendValueFields: Array<keyof HostMetricTrendPoint> = [
  'load1',
  'networkRecvRate',
  'networkSendRate',
  'diskReadRate',
  'diskWriteRate',
  'cpuIOWaitRatio',
  'diskBusyRatio',
  'diskAwaitSeconds',
  'inodeUsage',
  'filesystemReadonlyCount'
]

const hasTrendPointValue = (point: HostMetricTrendPoint) => {
  if (isWindows.value && (point.cpuUsage != null || point.processorQueueLength != null || point.windowsDiskQueue != null)) {
    return true
  }
  return trendValueFields.some(field => point[field] !== null && point[field] !== undefined)
}

const latestPoint = computed<HostMetricTrendPoint | null>(() => {
  for (let index = trendPoints.value.length - 1; index >= 0; index -= 1) {
    const point = trendPoints.value[index]
    if (hasTrendPointValue(point)) {
      return point
    }
  }
  return null
})

const getMetricPeak = (field: keyof HostMetricTrendPoint) => {
  let max = 0
  for (const point of trendPoints.value) {
    const value = point[field]
    if (typeof value === 'number' && Number.isFinite(value) && value > max) {
      max = value
    }
  }
  return max
}

const normalizePercent = (value?: number | null) => {
  if (value === undefined || value === null || Number.isNaN(Number(value))) {
    return 0
  }
  return Math.min(Math.max(Number(value), 0), 100)
}

const scaleRelativePercent = (value?: number | null, peak?: number | null) => {
  if (value === undefined || value === null) {
    return 0
  }
  const baseline = peak && peak > 0 ? peak : value
  if (!baseline || baseline <= 0) {
    return 0
  }
  return normalizePercent(value / baseline * 100)
}

const getUsageColor = (usage?: number | null) => {
  const current = Number(usage || 0)
  if (current >= 90) return '#f56c6c'
  if (current >= 70) return '#e6a23c'
  return '#67c23a'
}

const formatPercent = (value?: number | null) => {
  if (value === undefined || value === null) return '-'
  return `${Number(value).toFixed(1)}%`
}

const formatBytes = (value?: number | null) => {
  if (value === undefined || value === null || value <= 0) return '-'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let current = Number(value)
  let index = 0
  while (current >= 1024 && index < units.length - 1) {
    current /= 1024
    index += 1
  }
  return `${current.toFixed(current >= 10 || index === 0 ? 0 : 1)} ${units[index]}`
}

const formatRate = (value?: number | null) => {
  if (value === undefined || value === null) return '-'
  const units = ['B/s', 'KB/s', 'MB/s', 'GB/s']
  let current = Number(value)
  let index = 0
  while (current >= 1024 && index < units.length - 1) {
    current /= 1024
    index += 1
  }
  return `${current.toFixed(current >= 10 || index === 0 ? 0 : 1)} ${units[index]}`
}

const formatLoad = (value?: number | null) => {
  if (value === undefined || value === null) return '-'
  return Number(value).toFixed(2)
}

const formatSeconds = (value?: number | null) => {
  if (value === undefined || value === null) return '-'
  const ms = Number(value) * 1000
  if (ms < 1000) return `${ms.toFixed(ms >= 10 ? 0 : 1)} ms`
  return `${Number(value).toFixed(2)} s`
}

const latestMetrics = computed(() => ({
  load1: latestPoint.value?.load1 ?? null,
  networkRecvRate: latestPoint.value?.networkRecvRate ?? null,
  networkSendRate: latestPoint.value?.networkSendRate ?? null,
  diskReadRate: latestPoint.value?.diskReadRate ?? null,
  diskWriteRate: latestPoint.value?.diskWriteRate ?? null,
  cpuIOWaitRatio: latestPoint.value?.cpuIOWaitRatio ?? null,
  diskBusyRatio: latestPoint.value?.diskBusyRatio ?? null,
  diskAwaitSeconds: latestPoint.value?.diskAwaitSeconds ?? null,
  inodeUsage: latestPoint.value?.inodeUsage ?? null,
  filesystemReadonlyCount: latestPoint.value?.filesystemReadonlyCount ?? null
}))

const loadPeak = computed(() => {
  const coreBaseline = Number(summaryData.value.cpuCores || 0)
  const trendPeak = getMetricPeak('load1')
  return Math.max(coreBaseline, trendPeak, 1)
})

const metricCards = computed<MetricCard[]>(() => {
  const summary = summaryData.value
  const metrics = latestMetrics.value
  const windows = latestPoint.value
  const queue = windows?.processorQueueLength
  const busy = windows?.windowsDiskBusy
  const readLatency = windows?.windowsReadLatencyMs
  const writeLatency = windows?.windowsWriteLatencyMs
  const maxLatency = readLatency == null ? writeLatency : writeLatency == null ? readLatency : Math.max(readLatency, writeLatency)
  const cards: MetricCard[] = [
    {
      key: 'cpu',
      label: 'CPU',
      icon: Cpu,
      tone: 'cpu',
      badge: formatPercent(summary.cpuUsage),
      value: summary.cpuCores ? `${summary.cpuCores}核` : '-',
      meta: summary.cpuUsage !== undefined && summary.cpuUsage !== null ? '当前 CPU 使用率' : '暂无 CPU 使用率',
      progress: normalizePercent(summary.cpuUsage),
      progressColor: getUsageColor(summary.cpuUsage)
    },
    {
      key: 'memory',
      label: '内存',
      icon: Coin,
      tone: 'memory',
      badge: formatPercent(summary.memoryUsage),
      value: formatBytes(summary.memoryTotal),
      meta: summary.memoryTotal ? `${formatBytes(summary.memoryUsed)} / ${formatBytes(summary.memoryTotal)}` : '暂无内存数据',
      progress: normalizePercent(summary.memoryUsage),
      progressColor: getUsageColor(summary.memoryUsage)
    },
    {
      key: 'disk',
      label: '本地磁盘',
      icon: Files,
      tone: 'disk',
      badge: formatPercent(summary.diskUsage),
      value: formatBytes(summary.diskTotal),
      meta: summary.diskTotal ? `${formatBytes(summary.diskUsed)} / ${formatBytes(summary.diskTotal)}` : '暂无磁盘数据',
      progress: normalizePercent(summary.diskUsage),
      progressColor: getUsageColor(summary.diskUsage)
    },
    isWindows.value ? {
      key: 'disk-pressure',
      label: '磁盘压力',
      icon: DataLine,
      tone: 'io',
      badge: formatPercent(busy),
      value: maxLatency == null ? formatPercent(busy) : formatMilliseconds(maxLatency),
      meta: windows?.windowsSlowDisk ? `延迟最高 ${windows.windowsSlowDisk}` :
        windows?.windowsDiskQueue != null ? `最长 I/O 队列 ${windows.windowsDiskQueue}` :
          formatWindowsCounterState(windows?.windowsBusyState),
      progress: normalizePercent(busy),
      progressColor: getUsageColor(busy)
    } : {
      key: 'disk-pressure',
      label: '磁盘压力',
      icon: DataLine,
      tone: 'io',
      badge: formatPercent(metrics.diskBusyRatio),
      value: formatSeconds(metrics.diskAwaitSeconds),
      meta: metrics.diskBusyRatio !== null ? '最忙设备 busy / await' : '暂无磁盘压力数据',
      progress: normalizePercent(metrics.diskBusyRatio),
      progressColor: getUsageColor(metrics.diskBusyRatio)
    },
    {
      key: 'inode',
      label: 'inode',
      icon: Files,
      tone: 'disk',
      badge: formatPercent(metrics.inodeUsage),
      value: metrics.filesystemReadonlyCount ? `只读 ${metrics.filesystemReadonlyCount.toFixed(0)}` : '挂载点',
      meta: metrics.inodeUsage !== null ? '最严重挂载点 inode 使用率' : '暂无 inode 数据',
      progress: normalizePercent(metrics.inodeUsage),
      progressColor: getUsageColor(metrics.inodeUsage)
    },
    {
      key: 'io-wait',
      label: 'IO Wait',
      icon: Cpu,
      tone: 'load',
      badge: formatPercent(metrics.cpuIOWaitRatio),
      value: '辅助信号',
      meta: metrics.cpuIOWaitRatio !== null ? 'CPU 等待块设备 IO 的比例' : '暂无 iowait 数据',
      progress: normalizePercent(metrics.cpuIOWaitRatio),
      progressColor: getUsageColor(metrics.cpuIOWaitRatio)
    },
    isWindows.value ? {
      key: 'load',
      label: '处理器队列',
      icon: DataLine,
      tone: 'load',
      badge: '',
      value: queue == null ? '-' : `${queue} 线程`,
      meta: queue == null ? '处理器队列计数器不可用' : '等待执行的线程数',
      progress: scaleRelativePercent(queue, getMetricPeak('processorQueueLength')),
      progressColor: '#6366f1'
    } : {
      key: 'load',
      label: 'Load(1m)',
      icon: DataLine,
      tone: 'load',
      badge: formatLoad(metrics.load1),
      value: summary.cpuCores ? `${summary.cpuCores} 核基线` : '1 分钟平均负载',
      meta: metrics.load1 !== null ? `按 ${loadPeak.value.toFixed(2)} 基线缩放` : '暂无负载数据',
      progress: scaleRelativePercent(metrics.load1, loadPeak.value),
      progressColor: '#6366f1'
    },
    {
      key: 'network-recv',
      label: '网络接收',
      icon: Download,
      tone: 'network',
      badge: formatRate(metrics.networkRecvRate),
      value: `峰值 ${formatRate(getMetricPeak('networkRecvRate'))}`,
      meta: metrics.networkRecvRate !== null ? '按可见区间峰值归一化' : '暂无网络接收数据',
      progress: scaleRelativePercent(metrics.networkRecvRate, getMetricPeak('networkRecvRate')),
      progressColor: '#0ea5e9'
    },
    {
      key: 'network-send',
      label: '网络发送',
      icon: Upload,
      tone: 'network',
      badge: formatRate(metrics.networkSendRate),
      value: `峰值 ${formatRate(getMetricPeak('networkSendRate'))}`,
      meta: metrics.networkSendRate !== null ? '按可见区间峰值归一化' : '暂无网络发送数据',
      progress: scaleRelativePercent(metrics.networkSendRate, getMetricPeak('networkSendRate')),
      progressColor: '#0284c7'
    },
    {
      key: 'disk-read',
      label: '磁盘读取',
      icon: Download,
      tone: 'io',
      badge: formatRate(metrics.diskReadRate),
      value: `峰值 ${formatRate(getMetricPeak('diskReadRate'))}`,
      meta: metrics.diskReadRate !== null ? '按可见区间峰值归一化' : '暂无磁盘读取数据',
      progress: scaleRelativePercent(metrics.diskReadRate, getMetricPeak('diskReadRate')),
      progressColor: '#8b5cf6'
    },
    {
      key: 'disk-write',
      label: '磁盘写入',
      icon: Upload,
      tone: 'io',
      badge: formatRate(metrics.diskWriteRate),
      value: `峰值 ${formatRate(getMetricPeak('diskWriteRate'))}`,
      meta: metrics.diskWriteRate !== null ? '按可见区间峰值归一化' : '暂无磁盘写入数据',
      progress: scaleRelativePercent(metrics.diskWriteRate, getMetricPeak('diskWriteRate')),
      progressColor: '#a855f7'
    }
  ]

  return isWindows.value ? cards.filter(card => card.key !== 'io-wait') : cards
})
</script>

<style scoped>
.metric-overview {
  display: flex;
  flex-direction: column;
  gap: 12px;
  container-type: inline-size;
}

.metric-overview-grid {
  display: grid;
  grid-template-columns: repeat(6, minmax(0, 1fr));
  gap: 10px;
}

.metric-card {
  min-width: 0;
  padding: 12px 13px;
  border-radius: 10px;
  border: 1px solid #e5e7eb;
  background: #ffffff;
  display: flex;
  flex-direction: column;
  gap: 7px;
}

.metric-card-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.metric-card-label {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  font-size: 12px;
  font-weight: 600;
  color: #475569;
}

.metric-card-icon {
  width: 23px;
  height: 23px;
  border-radius: 7px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 14px;
}

.metric-card-icon-cpu {
  color: #2563eb;
  background: rgba(37, 99, 235, 0.1);
}

.metric-card-icon-memory {
  color: #16a34a;
  background: rgba(22, 163, 74, 0.12);
}

.metric-card-icon-disk {
  color: #d97706;
  background: rgba(217, 119, 6, 0.12);
}

.metric-card-icon-load {
  color: #6366f1;
  background: rgba(99, 102, 241, 0.12);
}

.metric-card-icon-network {
  color: #0284c7;
  background: rgba(2, 132, 199, 0.12);
}

.metric-card-icon-io {
  color: #9333ea;
  background: rgba(147, 51, 234, 0.12);
}

.metric-card-badge {
  max-width: 82px;
  overflow: hidden;
  font-size: 12px;
  font-weight: 700;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.metric-card-badge-cpu {
  color: #2563eb;
}

.metric-card-badge-memory {
  color: #16a34a;
}

.metric-card-badge-disk {
  color: #d97706;
}

.metric-card-badge-load {
  color: #6366f1;
}

.metric-card-badge-network {
  color: #0284c7;
}

.metric-card-badge-io {
  color: #9333ea;
}

.metric-card-value {
  overflow: hidden;
  font-size: 17px;
  font-weight: 700;
  color: #0f172a;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.metric-card-meta {
  min-height: 16px;
  overflow: hidden;
  font-size: 11px;
  color: #64748b;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.metric-card-progress :deep(.el-progress-bar__outer) {
  height: 5px !important;
}

.metric-card-progress :deep(.el-progress-bar__outer) {
  background: #e8eef5;
}

.metric-overview-legend {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 14px;
  padding: 8px 12px;
  border-radius: 8px;
  background: #f8fafc;
  border: 1px solid #e5e7eb;
}

.legend-item {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 11px;
  color: #64748b;
}

.legend-dot {
  width: 8px;
  height: 8px;
  border-radius: 999px;
}

.legend-low {
  background: #67c23a;
}

.legend-high {
  background: #e6a23c;
}

.legend-critical {
  background: #f56c6c;
}

@container (max-width: 1250px) {
  .metric-overview-grid {
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }
}

@container (max-width: 760px) {
  .metric-overview-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@container (max-width: 440px) {
  .metric-overview-grid {
    grid-template-columns: 1fr;
  }
}
</style>
