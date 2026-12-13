<template>
  <div class="host-trend-panel">
    <div class="trend-toolbar">
      <div class="trend-summary">
        <span class="trend-summary-title">近时段资源趋势</span>
        <span class="trend-summary-meta">
          {{ stepLabel }}
          <template v-if="trend?.end"> · 截止 {{ trend.end }}</template>
        </span>
      </div>
      <div class="trend-toolbar-actions">
        <el-button
          v-if="hasDiskPressureDevices && activeGroupKey !== 'disk-pressure' && activeGroupKey !== 'disk-throughput'"
          size="small"
          plain
          @click="deviceDrawerVisible = true"
        >
          <el-icon><Tickets /></el-icon>
          设备明细
        </el-button>
        <el-radio-group :model-value="range" size="small" @update:model-value="handleRangeChange">
          <el-radio-button label="1h">近 1 小时</el-radio-button>
          <el-radio-button label="24h">近 24 小时</el-radio-button>
          <el-radio-button label="7d">近 7 天</el-radio-button>
          <el-radio-button label="15d">近 15 天</el-radio-button>
          <el-radio-button label="30d">近 30 天</el-radio-button>
        </el-radio-group>
      </div>
    </div>

    <div class="trend-focus-grid">
      <button
        v-for="card in focusCards"
        :key="card.key"
        class="trend-focus-card"
        :class="{
          'trend-focus-card-active': card.active,
          'trend-focus-card-empty': !card.hasData
        }"
        :aria-pressed="card.active"
        type="button"
        @click="activeGroupKey = card.key"
      >
        <div class="trend-focus-card-header">
          <span class="trend-focus-card-title">{{ card.title }}</span>
          <span class="trend-focus-card-badge">{{ card.badge }}</span>
        </div>
        <div class="trend-focus-card-description">{{ card.description }}</div>
        <div class="trend-focus-card-meta">{{ card.meta }}</div>
      </button>
    </div>

    <div v-loading="loading" class="trend-body" :style="trendBodyStyle">
      <div class="trend-group-header">
        <div>
          <div class="trend-group-title">{{ activeGroup.title }}</div>
          <div class="trend-group-description">{{ activeGroup.description }}</div>
        </div>
        <el-button
          v-if="hasDiskPressureDevices && (activeGroupKey === 'disk-pressure' || activeGroupKey === 'disk-throughput')"
          size="small"
          plain
          @click="deviceDrawerVisible = true"
        >
          <el-icon><Tickets /></el-icon>
          设备明细
        </el-button>
      </div>
      <div v-if="activeWindowsCounterNote" class="trend-group-description">{{ activeWindowsCounterNote }}</div>
      <div
        v-if="hasTrendData && activeGroupHasData"
        ref="chartRef"
        class="trend-chart"
        :style="trendChartStyle"
      ></div>
      <el-empty
        v-else-if="hasTrendData"
        :description="`暂无${activeGroup.title}趋势数据`"
        :image-size="72"
      />
      <el-empty v-else description="暂无趋势数据" :image-size="80" />
    </div>

    <el-drawer
      v-model="deviceDrawerVisible"
      title="设备级磁盘压力"
      size="720px"
      append-to-body
    >
      <el-table :data="windowsDiskDevices.length ? windowsDiskDevices : diskPressureDeviceRows" class="device-pressure-table" size="small">
        <el-table-column prop="device" :label="windowsDiskDevices.length ? '盘符' : '设备'" min-width="80" />
        <template v-if="windowsDiskDevices.length">
          <el-table-column label="最高读延迟" min-width="115">
            <template #default="{ row }">{{ row.readLatencyMsMax == null ? formatWindowsCounterState(row.readState) : formatMilliseconds(row.readLatencyMsMax) }}</template>
          </el-table-column>
          <el-table-column label="最高写延迟" min-width="115">
            <template #default="{ row }">{{ row.writeLatencyMsMax == null ? formatWindowsCounterState(row.writeState) : formatMilliseconds(row.writeLatencyMsMax) }}</template>
          </el-table-column>
          <el-table-column label="最长队列" width="110">
            <template #default="{ row }">{{ row.queueMax ?? '-' }}</template>
          </el-table-column>
          <el-table-column label="最高忙碌率" min-width="115">
            <template #default="{ row }">{{ row.busyMax == null ? formatWindowsCounterState(row.busyState) : formatPercent(row.busyMax) }}</template>
          </el-table-column>
        </template>
        <template v-else>
          <el-table-column prop="type" label="类型" width="90">
            <template #default="{ row }">{{ row.type || '-' }}</template>
          </el-table-column>
          <el-table-column label="busy max" width="110">
            <template #default="{ row }">{{ formatPercent(row.busyRatioMax) }}</template>
          </el-table-column>
          <el-table-column label="await max" width="110">
            <template #default="{ row }">{{ formatSeconds(row.awaitSecondsMax) }}</template>
          </el-table-column>
          <el-table-column label="read await" width="120">
            <template #default="{ row }">{{ formatSeconds(row.readAwaitSecondsMax) }}</template>
          </el-table-column>
          <el-table-column label="write await" width="120">
            <template #default="{ row }">{{ formatSeconds(row.writeAwaitSecondsMax) }}</template>
          </el-table-column>
          <el-table-column label="IOPS max" width="110">
            <template #default="{ row }">{{ formatIOPS(row.iopsMax) }}</template>
          </el-table-column>
          <el-table-column label="queue max" width="110">
            <template #default="{ row }">{{ formatLoad(row.queueDepthMax) }}</template>
          </el-table-column>
          <el-table-column label="in-flight max" width="120">
            <template #default="{ row }">{{ formatCount(row.inFlightMax) }}</template>
          </el-table-column>
        </template>
        <template #empty>
          <el-empty description="暂无设备级磁盘压力数据" :image-size="72" />
        </template>
      </el-table>
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import * as echarts from 'echarts'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Tickets } from '@element-plus/icons-vue'
import {
  formatCount,
  formatIOPS,
  formatLoad,
  formatMilliseconds,
  formatPercent,
  formatRate,
  formatSeconds,
  formatWindowsCounterState,
  getHostTrendGroups,
  type HostMetricTrendPoint,
  type TrendGroupKey,
  type TrendMetricField,
  type TrendRange,
  type TrendSeriesMeta,
  type TrendUnit
} from './hostMetricTrendGroups'

interface HostDiskPressureDevicePoint {
  device: string
  type?: string
  busyRatioMax?: number | null
  awaitSecondsMax?: number | null
  readAwaitSecondsMax?: number | null
  writeAwaitSecondsMax?: number | null
  iopsMax?: number | null
  queueDepthMax?: number | null
  inFlightMax?: number | null
}

interface HostMetricTrendData {
  hostId: number
  osType?: string
  range: TrendRange
  stepSeconds: number
  start: string
  end: string
  points: HostMetricTrendPoint[]
  diskPressureDevices?: HostDiskPressureDevicePoint[]
  windowsDiskDevices?: Array<{
    device: string
    queueMax?: number
    busyMax?: number
    readLatencyMsMax?: number
    writeLatencyMsMax?: number
    readState?: number
    writeState?: number
    busyState?: number
  }>
}

const props = withDefaults(defineProps<{
  trend: HostMetricTrendData | null
  loading?: boolean
  range: TrendRange
}>(), {
  trend: null,
  loading: false
})

const emit = defineEmits<{
  (e: 'change-range', value: TrendRange): void
}>()

const chartRef = ref<HTMLElement>()
const deviceDrawerVisible = ref(false)
const activeGroupKey = ref<TrendGroupKey>('resource')
let chart: echarts.ECharts | null = null

const isWindows = computed(() => props.trend?.osType === 'windows')
const groups = computed(() => getHostTrendGroups(props.trend?.osType))

const activeGroup = computed(() => {
  return groups.value.find(group => group.key === activeGroupKey.value) ?? groups.value[0]
})

const activeSeries = computed(() => {
  return activeGroup.value.sections.flatMap(section => section.series)
})

interface ActiveChartLayout {
  chartHeight: number
  bodyMinHeight: number
  titleTops: number[]
  gridTops: number[]
  gridHeights: number[]
  gridBottom: number
  xAxisLabelInterval: number | 'auto'
}

const activeChartLayout = computed<ActiveChartLayout>(() => {
  const sectionCount = activeGroup.value.sections.length
  const pointCount = props.trend?.points?.length || 0
  const labelInterval = props.range === '1h'
    ? 'auto'
    : pointCount > 0
      ? Math.max(Math.ceil(pointCount / 8) - 1, 0)
      : 0

  const titleTops: number[] = []
  const gridTops: number[] = []
  const gridHeights: number[] = []
  let cursor = 44

  for (let index = 0; index < sectionCount; index += 1) {
    const height = sectionCount === 1 ? 240 : sectionCount === 2 ? 180 : 142
    titleTops.push(cursor)
    gridTops.push(cursor + 28)
    gridHeights.push(height)
    cursor += height + 78
  }

  return {
    chartHeight: Math.max(cursor + 24, 340),
    bodyMinHeight: Math.max(cursor + 76, 420),
    titleTops,
    gridTops,
    gridHeights,
    gridBottom: 16,
    xAxisLabelInterval: labelInterval
  }
})

const isLongRange = computed(() => props.range === '7d' || props.range === '15d' || props.range === '30d')

const trendBodyStyle = computed(() => ({
  minHeight: `${activeChartLayout.value.bodyMinHeight}px`
}))

const trendChartStyle = computed(() => ({
  height: `${activeChartLayout.value.chartHeight}px`
}))

const hasSeriesValue = (series: TrendSeriesMeta, points = props.trend?.points || []) => {
  return points.some(point => {
    const value = point[series.field]
    return typeof value === 'number' && Number.isFinite(value)
  })
}

const groupHasData = (groupKey: TrendGroupKey, points = props.trend?.points || []) => {
  const group = groups.value.find(item => item.key === groupKey)
  if (!group) {
    return false
  }
  return group.sections.some(section => section.series.some(series => hasSeriesValue(series, points)))
}

const activeGroupHasData = computed(() => groupHasData(activeGroupKey.value))

const hasTrendData = computed(() => {
  const points = props.trend?.points || []
  return groups.value.some(group => groupHasData(group.key, points))
})

const getMetricLatest = (field: TrendMetricField) => {
  const points = props.trend?.points || []
  for (let index = points.length - 1; index >= 0; index -= 1) {
    const value = points[index][field]
    if (typeof value === 'number' && Number.isFinite(value)) {
      return value
    }
  }
  return null
}

const getMetricPeak = (field: TrendMetricField) => {
  let max: number | null = null
  for (const point of props.trend?.points || []) {
    const value = point[field]
    if (typeof value === 'number' && Number.isFinite(value)) {
      max = max === null ? value : Math.max(max, value)
    }
  }
  return max
}

const getMaxLatestPercent = (fields: TrendMetricField[]) => {
  let max: number | null = null
  for (const field of fields) {
    const value = getMetricLatest(field)
    if (typeof value === 'number' && Number.isFinite(value)) {
      max = max === null ? value : Math.max(max, value)
    }
  }
  return max
}

const getMaxPeakPercent = (fields: TrendMetricField[]) => {
  let max: number | null = null
  for (const field of fields) {
    const value = getMetricPeak(field)
    if (typeof value === 'number' && Number.isFinite(value)) {
      max = max === null ? value : Math.max(max, value)
    }
  }
  return max
}

const maxFinite = (...values: Array<number | null>) => {
  let max: number | null = null
  for (const value of values) {
    if (typeof value === 'number' && Number.isFinite(value)) {
      max = max === null ? value : Math.max(max, value)
    }
  }
  return max
}

interface TrendFocusCard {
  key: TrendGroupKey
  title: string
  description: string
  hasData: boolean
  active: boolean
  badge: string
  meta: string
}

const latestWindowsPoint = computed(() => {
  const points = props.trend?.points ?? []
  for (let index = points.length - 1; index >= 0; index -= 1) {
    const point = points[index]
    if (point.cpuUsage != null || point.processorQueueLength != null || point.windowsDiskQueue != null) return point
  }
  return null
})

const activeWindowsCounterNote = computed(() => {
  if (!isWindows.value) return ''
  const point = latestWindowsPoint.value
  if (activeGroupKey.value === 'load') {
    return point?.processorQueueLength == null ? '处理器队列计数器不可用' : ''
  }
  if (activeGroupKey.value !== 'disk-pressure') return ''
  if (point?.windowsDiskQueue == null) return '磁盘压力计数器不可用'
  const notes: string[] = []
  if (point.windowsReadLatencyMs == null) notes.push(`读延迟 · ${formatWindowsCounterState(point.windowsReadState)}`)
  if (point.windowsWriteLatencyMs == null) notes.push(`写延迟 · ${formatWindowsCounterState(point.windowsWriteState)}`)
  if (point.windowsDiskBusy == null) notes.push(`忙碌率 · ${formatWindowsCounterState(point.windowsBusyState)}`)
  return notes.join(' / ')
})

const focusCards = computed(() => {
  const byGroup = new Map(groups.value.map(group => [group.key, group]))
  const buildCard = (
    key: TrendGroupKey,
    badge: string,
    meta: string
  ): TrendFocusCard => {
    const group = byGroup.get(key) ?? groups.value[0]
    const hasData = groupHasData(key)
    return {
      key: group.key,
      title: group.title,
      description: group.description,
      hasData,
      active: activeGroupKey.value === group.key,
      badge: hasData ? badge : '无数据',
      meta: hasData ? meta : '当前时间范围未采到该类指标'
    }
  }

  const resourceFields: TrendMetricField[] = ['cpuUsage', 'memoryUsage', 'diskUsage', 'inodeUsage']
  const latestResourceMax = getMaxLatestPercent(resourceFields)
  const peakResourceMax = getMaxPeakPercent(resourceFields)
  const recvLatest = getMetricLatest('networkRecvRate')
  const sendLatest = getMetricLatest('networkSendRate')
  const networkErrorLatest = getMetricLatest('networkErrorRate')
  const networkDropLatest = getMetricLatest('networkDropRate')
  const diskReadLatest = getMetricLatest('diskReadRate')
  const diskWriteLatest = getMetricLatest('diskWriteRate')
  const windows = latestWindowsPoint.value
  const queue = windows?.processorQueueLength
  const latency = maxFinite(windows?.windowsReadLatencyMs ?? null, windows?.windowsWriteLatencyMs ?? null)

  return [
    buildCard('resource', formatPercent(latestResourceMax), `区间最高水位 ${formatPercent(peakResourceMax)}`),
    isWindows.value
      ? buildCard('load', queue == null ? formatPercent(windows?.cpuUsage) : `${queue} 线程`,
        queue == null ? '处理器队列计数器不可用' : `CPU 使用率 ${formatPercent(windows?.cpuUsage)}`)
      : buildCard('load', formatLoad(getMetricLatest('load1')), `iowait ${formatPercent(getMetricLatest('cpuIOWaitRatio'))}`),
    buildCard('throughput', formatRate(maxFinite(recvLatest, sendLatest)), `接收 ${formatRate(recvLatest)} / 发送 ${formatRate(sendLatest)}`),
    buildCard('network-errors', formatIOPS(maxFinite(networkErrorLatest, networkDropLatest)), `错误 ${formatIOPS(networkErrorLatest)} / 丢包 ${formatIOPS(networkDropLatest)}`),
    buildCard('disk-throughput', formatRate(maxFinite(diskReadLatest, diskWriteLatest)), `读 ${formatRate(diskReadLatest)} / 写 ${formatRate(diskWriteLatest)} / IOPS ${formatIOPS(getMetricLatest('diskIOPS'))}`),
    isWindows.value
      ? buildCard('disk-pressure', latency == null ? formatPercent(windows?.windowsDiskBusy) : formatMilliseconds(latency),
        windows?.windowsSlowDisk ? `延迟最高 ${windows.windowsSlowDisk} · 队列 ${windows.windowsDiskQueue ?? '-'}` :
          `I/O 队列 ${windows?.windowsDiskQueue ?? '-'}`)
      : buildCard('disk-pressure', formatPercent(getMetricLatest('diskBusyRatio')), `await ${formatSeconds(getMetricLatest('diskAwaitSeconds'))} / queue ${formatLoad(getMetricLatest('diskQueueDepth'))}`)
  ]
})

const diskPressureDeviceRows = computed(() => {
  return [...(props.trend?.diskPressureDevices || [])].sort((left, right) => {
    const busyDelta = Number(right.busyRatioMax ?? -1) - Number(left.busyRatioMax ?? -1)
    if (busyDelta !== 0) return busyDelta
    const awaitDelta = Number(right.awaitSecondsMax ?? -1) - Number(left.awaitSecondsMax ?? -1)
    if (awaitDelta !== 0) return awaitDelta
    return left.device.localeCompare(right.device)
  })
})

const windowsDiskDevices = computed(() => isWindows.value ? props.trend?.windowsDiskDevices ?? [] : [])
const hasDiskPressureDevices = computed(() => windowsDiskDevices.value.length > 0 || diskPressureDeviceRows.value.length > 0)

const stepLabel = computed(() => {
  const seconds = props.trend?.stepSeconds || 0
  if (seconds >= 86400) {
    return `粒度 ${Math.round(seconds / 86400)}d`
  }
  if (seconds >= 3600) {
    return `粒度 ${Math.round(seconds / 3600)}h`
  }
  if (seconds >= 60) {
    return `粒度 ${Math.round(seconds / 60)}m`
  }
  return seconds > 0 ? `粒度 ${seconds}s` : '粒度 -'
})

const buildSeriesData = (field: TrendMetricField, unit?: TrendUnit) => {
  return (props.trend?.points || []).map(point => {
    const value = point[field]
    if (typeof value !== 'number' || !Number.isFinite(value)) {
      return null
    }
    const normalized = unit === 'ratioPercent' ? value * 100 : value
    return Number(normalized.toFixed(4))
  })
}

const padNumber = (value: number) => `${value}`.padStart(2, '0')

const formatMonthDay = (timestamp: number) => {
  const date = new Date(timestamp * 1000)
  return `${padNumber(date.getMonth() + 1)}-${padNumber(date.getDate())}`
}

const formatHourMinute = (timestamp: number) => {
  const date = new Date(timestamp * 1000)
  return `${padNumber(date.getHours())}:${padNumber(date.getMinutes())}`
}

const formatFullDateTime = (timestamp: number) => {
  const date = new Date(timestamp * 1000)
  return `${date.getFullYear()}-${padNumber(date.getMonth() + 1)}-${padNumber(date.getDate())} ${padNumber(date.getHours())}:${padNumber(date.getMinutes())}`
}

const isSameCalendarDay = (current: HostMetricTrendPoint, previous: HostMetricTrendPoint) => {
  const currentDate = new Date(current.timestamp * 1000)
  const previousDate = new Date(previous.timestamp * 1000)
  return currentDate.getFullYear() === previousDate.getFullYear() &&
    currentDate.getMonth() === previousDate.getMonth() &&
    currentDate.getDate() === previousDate.getDate()
}

const formatXAxisLabel = (_value: string | number, index: number) => {
  const point = props.trend?.points?.[index]
  if (!point) {
    return ''
  }

  if (props.range === '1h') {
    return formatHourMinute(point.timestamp)
  }

  if (props.range === '24h') {
    const previousPoint = index > 0 ? props.trend?.points?.[index - 1] : null
    if (previousPoint && isSameCalendarDay(point, previousPoint)) {
      return formatHourMinute(point.timestamp)
    }
    return `${formatMonthDay(point.timestamp)} ${formatHourMinute(point.timestamp)}`
  }

  if (!isLongRange.value) {
    return point.time || formatFullDateTime(point.timestamp)
  }

  const previousPoint = props.trend?.points?.[index - 1]
  if (index === 0 || !previousPoint || !isSameCalendarDay(point, previousPoint)) {
    return formatMonthDay(point.timestamp)
  }
  return ''
}

const buildXAxisData = () => {
  return (props.trend?.points || []).map(point => point.timestamp)
}

const formatByUnit = (unit: TrendUnit, value?: number | null) => {
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    return '-'
  }
  if (unit === 'percent' || unit === 'ratioPercent') return formatPercent(value)
  if (unit === 'rate') return formatRate(value)
  if (unit === 'seconds') return formatSeconds(value)
  if (unit === 'milliseconds') return formatMilliseconds(value)
  if (unit === 'iops') return formatIOPS(value)
  if (unit === 'count') return formatCount(value)
  return formatLoad(value)
}

const formatAxisByUnit = (unit: TrendUnit) => {
  return (value: number) => formatByUnit(unit, value)
}

const buildSectionSeries = () => {
  return activeGroup.value.sections.flatMap((section, sectionIndex) => {
    return section.series.map(series => {
      const data = buildSeriesData(series.field, series.unit)
      return {
        name: series.name,
        type: 'line',
        xAxisIndex: sectionIndex,
        yAxisIndex: sectionIndex,
        smooth: true,
        showSymbol: isWindows.value && data.filter(value => value != null).length === 1,
        data,
        lineStyle: {
          width: 2,
          color: series.color
        },
        itemStyle: {
          color: series.color
        },
        areaStyle: series.area ? {
          color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: 'rgba(37, 99, 235, 0.18)' },
            { offset: 1, color: 'rgba(37, 99, 235, 0.02)' }
          ])
        } : undefined
      }
    })
  })
}

const buildTooltip = (params: any) => {
  const items = Array.isArray(params) ? params : [params]
  if (!items.length) return ''

  const dataIndex = typeof items[0]?.dataIndex === 'number' ? items[0].dataIndex : -1
  const headerPoint = dataIndex >= 0 ? props.trend?.points?.[dataIndex] : null
  const header = headerPoint?.time || (headerPoint ? formatFullDateTime(headerPoint.timestamp) : (items[0]?.axisValueLabel || items[0]?.name || ''))
  const lines = items
    .filter(item => item && item.seriesName)
    .map(item => {
      const meta = activeSeries.value.find(series => series.name === item.seriesName)
      const value = Array.isArray(item.value) ? item.value[1] : item.value
      const formatted = meta ? formatByUnit(meta.unit, value) : value
      return `${item.marker}${item.seriesName}: ${formatted}`
    })

  return [header, ...lines].join('<br/>')
}

const renderChart = async () => {
  await nextTick()
  if (!chartRef.value || !hasTrendData.value || !activeGroupHasData.value) {
    chart?.dispose()
    chart = null
    return
  }

  if (chart && chart.getDom() !== chartRef.value) {
    chart.dispose()
    chart = null
  }

  if (!chart) {
    chart = echarts.init(chartRef.value)
  } else {
    chart.resize()
  }

  const layout = activeChartLayout.value
  const sections = activeGroup.value.sections

  chart.setOption({
    animationDuration: 300,
    title: sections.map((section, index) => ({
      text: section.title,
      left: 16,
      top: layout.titleTops[index],
      textStyle: {
        fontSize: 13,
        fontWeight: 600,
        color: '#334155'
      }
    })),
    tooltip: {
      trigger: 'axis',
      backgroundColor: 'rgba(17, 24, 39, 0.92)',
      borderWidth: 0,
      padding: [10, 12],
      textStyle: {
        color: '#f9fafb'
      },
      formatter: buildTooltip
    },
    legend: {
      top: 0,
      type: 'scroll',
      data: activeSeries.value.map(series => series.name),
      icon: 'roundRect',
      itemWidth: 12,
      itemHeight: 8,
      textStyle: {
        color: '#475569'
      }
    },
    axisPointer: {
      link: [
        {
          xAxisIndex: sections.map((_section, index) => index)
        }
      ]
    },
    grid: sections.map((_section, index) => ({
      left: 56,
      right: 20,
      top: layout.gridTops[index],
      height: layout.gridHeights[index],
      bottom: index === sections.length - 1 ? layout.gridBottom : undefined
    })),
    xAxis: sections.map((_section, index) => ({
      type: 'category',
      boundaryGap: false,
      gridIndex: index,
      data: buildXAxisData(),
      axisLine: {
        lineStyle: {
          color: '#dbe4ee'
        }
      },
      axisLabel: {
        show: index === sections.length - 1,
        color: '#64748b',
        hideOverlap: true,
        interval: layout.xAxisLabelInterval,
        formatter: formatXAxisLabel
      },
      axisTick: {
        show: false
      }
    })),
    yAxis: sections.map((section, index) => ({
      type: 'value',
      gridIndex: index,
      min: 0,
      max: section.unit === 'percent' || section.unit === 'ratioPercent' ? 100 : undefined,
      splitNumber: section.unit === 'percent' || section.unit === 'ratioPercent' ? 4 : 3,
      axisLabel: {
        color: '#64748b',
        formatter: formatAxisByUnit(section.unit)
      },
      splitLine: {
        lineStyle: {
          color: '#edf2f7'
        }
      }
    })),
    series: buildSectionSeries()
  }, { notMerge: true })
  chart.resize()
}

const resizeChart = () => {
  chart?.resize()
}

const handleRangeChange = (value: string | number | boolean) => {
  if (value === '1h' || value === '24h' || value === '7d' || value === '15d' || value === '30d') {
    emit('change-range', value)
  }
}

watch(
  () => props.trend?.points,
  points => {
    const trendPoints = points || []
    if (groupHasData(activeGroupKey.value, trendPoints)) {
      return
    }
    activeGroupKey.value = groups.value.find(group => groupHasData(group.key, trendPoints))?.key ?? 'resource'
  },
  { deep: true, immediate: true }
)

watch(
  () => [props.trend, props.loading, props.range, activeGroupKey.value],
  () => {
    if (!props.loading) {
      renderChart()
    }
  },
  { deep: true }
)

onMounted(() => {
  window.addEventListener('resize', resizeChart)
  renderChart()
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', resizeChart)
  chart?.dispose()
  chart = null
})
</script>

<style scoped>
.host-trend-panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
  container-type: inline-size;
}

.trend-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.trend-toolbar-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
  flex-wrap: wrap;
}

.trend-summary {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.trend-summary-title {
  font-size: 15px;
  font-weight: 600;
  color: #0f172a;
}

.trend-summary-meta {
  font-size: 12px;
  color: #64748b;
}

.trend-focus-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
  gap: 8px;
}

.trend-focus-card {
  min-height: 70px;
  min-width: 0;
  padding: 9px 10px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #ffffff;
  text-align: left;
  cursor: pointer;
  display: flex;
  flex-direction: column;
  gap: 4px;
  transition: border-color 0.18s ease, background-color 0.18s ease;
}

.trend-focus-card:hover {
  border-color: #93c5fd;
}

.trend-focus-card:focus-visible {
  outline: 2px solid #2563eb;
  outline-offset: 2px;
}

.trend-focus-card-active {
  border-color: #2563eb;
  background: #eff6ff;
}

.trend-focus-card-empty {
  color: #94a3b8;
  background: #f8fafc;
}

.trend-focus-card-empty .trend-focus-card-title,
.trend-focus-card-empty .trend-focus-card-badge,
.trend-focus-card-empty .trend-focus-card-description,
.trend-focus-card-empty .trend-focus-card-meta {
  color: #94a3b8;
}

.trend-focus-card-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.trend-focus-card-title {
  font-size: 13px;
  font-weight: 700;
  color: #0f172a;
}

.trend-focus-card-badge {
  font-size: 12px;
  font-weight: 700;
  color: #2563eb;
  white-space: nowrap;
}

.trend-focus-card-description,
.trend-focus-card-meta {
  overflow: hidden;
  font-size: 11px;
  color: #64748b;
  line-height: 1.4;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.trend-focus-card-title,
.trend-focus-card-description,
.trend-focus-card-meta {
  overflow-wrap: anywhere;
}

.trend-focus-card-meta {
  display: none;
}

.trend-body {
  min-height: 420px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #ffffff;
  padding: 12px;
}

.trend-group-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 8px;
}

.trend-group-title {
  font-size: 14px;
  font-weight: 700;
  color: #0f172a;
}

.trend-group-description {
  margin-top: 3px;
  font-size: 12px;
  color: #64748b;
}

.trend-chart {
  width: 100%;
  height: 400px;
}

.device-pressure-table {
  width: 100%;
}

@container (max-width: 980px) {
  .trend-focus-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}

@container (max-width: 620px) {
  .trend-focus-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .trend-toolbar {
    align-items: flex-start;
  }

  .trend-toolbar-actions {
    justify-content: flex-start;
    width: 100%;
  }

  .trend-body {
    min-height: 360px;
    padding: 8px;
  }

  .trend-chart {
    height: 340px;
  }
}

@container (max-width: 420px) {
  .trend-focus-grid {
    grid-template-columns: 1fr;
  }
}
</style>
