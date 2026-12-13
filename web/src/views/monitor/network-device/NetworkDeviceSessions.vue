<template>
  <section class="asset-table-panel session-panel">
    <header class="session-header">
      <div class="session-title">
        <h3>会话与系统丢包</h3>
        <el-radio-group v-if="hasDiscards" v-model="mode" size="small" aria-label="视图切换">
          <el-radio-button value="sessions">会话趋势</el-radio-button>
          <el-radio-button value="discards">系统丢包</el-radio-button>
        </el-radio-group>
      </div>
      <el-radio-group v-model="range" aria-label="会话趋势时间范围">
        <el-radio-button value="1h">近 1 小时</el-radio-button>
        <el-radio-button value="24h">近 24 小时</el-radio-button>
        <el-radio-button value="7d">近 7 天</el-radio-button>
      </el-radio-group>
    </header>
    <dl v-if="mode === 'sessions'" class="session-stats">
      <div v-for="metric in metrics" :key="metric.key" class="session-stat">
        <dt><span :style="{ backgroundColor: metric.color }" aria-hidden="true" />{{ metric.label }}</dt>
        <dd>{{ reading(device.health?.[metric.key], metric.unit) }}</dd>
      </div>
      <div v-if="device.health?.tcpSessions != null" class="session-stat">
        <dt>TCP</dt><dd>{{ countText(device.health.tcpSessions) }}</dd>
      </div>
      <div v-if="device.health?.udpSessions != null" class="session-stat">
        <dt>UDP</dt><dd>{{ countText(device.health.udpSessions) }}</dd>
      </div>
      <div v-if="device.health?.icmpSessions != null" class="session-stat">
        <dt>ICMP</dt><dd>{{ countText(device.health.icmpSessions) }}</dd>
      </div>
      <div v-if="telemetry?.totalDiscardRate != null" class="session-stat">
        <dt>系统丢包速率</dt><dd>{{ packetRate(telemetry.totalDiscardRate) }}</dd>
      </div>
      <el-tag v-if="device.health?.stale" type="info" size="small" effect="plain">上次样本</el-tag>
    </dl>
    <div v-if="mode === 'sessions'" v-loading="loading" class="session-body">
      <el-alert v-if="error" title="会话趋势暂不可用" :closable="false" type="error" show-icon />
      <div v-if="hasData" ref="container" class="session-chart" role="img" aria-label="当前会话数和新建会话速率趋势" />
      <p v-else-if="!error && !loading" class="session-empty">当前时段暂无会话样本</p>
    </div>
    <div v-else v-loading="discardLoading" class="session-body discards-body">
      <el-alert v-if="discardError" title="系统丢包趋势暂不可用" :closable="false" type="error" show-icon />
      <div v-if="hasDiscardTrend" ref="discardContainer" class="session-chart" role="img" aria-label="防火墙系统丢包分类速率趋势" />
      <p v-else-if="!discardError && !discardLoading" class="session-empty">等待至少两轮采集以计算丢包速率趋势</p>
      <el-table v-if="topDiscards.length" :data="topDiscards" size="small" class="discard-table">
        <el-table-column label="丢包原因" min-width="240" show-overflow-tooltip>
          <template #default="{ row }">
            <span>{{ discardReasonLabel(row.reason) }}</span>
            <span v-if="discardReasonLabel(row.reason) !== row.reason" class="discard-raw"> · {{ row.reason }}</span>
          </template>
        </el-table-column>
        <el-table-column label="当前速率" width="120">
          <template #default="{ row }">{{ packetRate(row.ratePerSec) }}</template>
        </el-table-column>
        <el-table-column label="累计计数" width="130">
          <template #default="{ row }">{{ countText(row.count) }}</template>
        </el-table-column>
      </el-table>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import * as echarts from 'echarts'
import {
  getNetworkDiscardTrend,
  getNetworkSessionTrend,
  type NetworkDiscardPoint,
  type NetworkFirewallTelemetry,
  type NetworkMonitoringDevice,
  type NetworkSessionPoint,
  type NetworkTrafficRange
} from '@/api/networkDeviceMonitoring'
import { countText, discardReasonLabel, packetRate } from './presentation'

const props = defineProps<{ device: NetworkMonitoringDevice; telemetry?: NetworkFirewallTelemetry | null }>()
const metrics = [
  { key: 'activeSessions', label: '当前会话数', unit: '个', color: '#2463eb' },
  { key: 'newSessionsPerSecond', label: '新建会话速率', unit: '个/秒', color: '#078a80' }
] as const
const numberFormat = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 })
function reading(value: number | null | undefined, unit: string) {
  return value == null ? '—' : `${numberFormat.format(value)} ${unit}`
}

const mode = ref<'sessions' | 'discards'>('sessions')
const hasDiscards = computed(() => Boolean(props.telemetry?.systemDiscards?.length))
const topDiscards = computed(() => (props.telemetry?.systemDiscards || []).slice(0, 12))

const range = ref<NetworkTrafficRange>('1h')
const points = ref<NetworkSessionPoint[]>([])
const loading = ref(false)
const error = ref(false)
let request = 0
watch([() => props.device, range, mode], async ([device, window, curMode], [previous, previousWindow, prevMode]) => {
  if (curMode !== 'sessions') return
  const current = ++request
  if (device.id !== previous?.id || window !== previousWindow || curMode !== prevMode) {
    points.value = []
    loading.value = true
    error.value = false
  }
  try {
    const result = await getNetworkSessionTrend(device.id, window)
    if (current !== request) return
    points.value = result.points
    error.value = false
  } catch {
    if (current === request) error.value = true
  } finally {
    if (current === request) loading.value = false
  }
}, { immediate: true })

const discardPoints = ref<NetworkDiscardPoint[]>([])
const discardLoading = ref(false)
const discardError = ref(false)
let discardReq = 0
watch([() => props.device.id, range, mode], async ([deviceId, window, curMode]) => {
  if (curMode !== 'discards') return
  const current = ++discardReq
  discardLoading.value = true
  discardError.value = false
  try {
    const result = await getNetworkDiscardTrend(deviceId, window)
    if (current === discardReq) discardPoints.value = result.points
  } catch {
    if (current === discardReq) discardError.value = true
  } finally {
    if (current === discardReq) discardLoading.value = false
  }
})

const container = ref<HTMLElement>()
const hasData = computed(() => points.value.some(point => metrics.some(metric => point[metric.key] != null)))
let chart: echarts.ECharts | undefined
let resize: ResizeObserver | undefined
function dispose() {
  resize?.disconnect()
  chart?.dispose()
  resize = undefined
  chart = undefined
}
watch([container, points, mode], () => {
  if (mode.value !== 'sessions' || !container.value) {
    dispose()
    return
  }
  if (!chart) {
    chart = echarts.init(container.value)
    resize = new ResizeObserver(() => chart?.resize())
    resize.observe(container.value)
  }
  chart.setOption({
    animation: false,
    color: metrics.map(metric => metric.color),
    grid: { left: 10, right: 10, top: 26, bottom: 14, containLabel: true },
    tooltip: { trigger: 'axis', confine: true },
    xAxis: { type: 'time', axisLabel: { hideOverlap: true } },
    yAxis: metrics.map((metric, index) => ({
      name: metric.unit, type: 'value', min: 0, minInterval: 1, splitLine: { show: index === 0 }
    })),
    series: metrics.map((metric, index) => ({
      name: metric.label,
      type: 'line',
      yAxisIndex: index,
      symbol: 'circle',
      symbolSize: 4,
      connectNulls: false,
      data: points.value.map(point => [point.time, point[metric.key]]),
      tooltip: { valueFormatter: (value: unknown) => reading(typeof value === 'number' ? value : undefined, metric.unit) }
    }))
  })
}, { flush: 'post' })

const discardContainer = ref<HTMLElement>()
const hasDiscardTrend = computed(() => discardPoints.value.some(p => p.total != null))
let dChart: echarts.ECharts | undefined
let dResize: ResizeObserver | undefined
function disposeDiscard() {
  dResize?.disconnect()
  dChart?.dispose()
  dResize = undefined
  dChart = undefined
}
watch([discardContainer, discardPoints, mode], () => {
  if (mode.value !== 'discards' || !discardContainer.value) {
    disposeDiscard()
    return
  }
  if (!dChart) {
    dChart = echarts.init(discardContainer.value)
    dResize = new ResizeObserver(() => dChart?.resize())
    dResize.observe(discardContainer.value)
  }
  const defs = [
    ['总丢包', 'total', '#1d4ed8'],
    ['TTL超限', 'ttlExceed', '#0891b2'],
    ['CAR限速', 'car', '#d97706'],
    ['管理面拒绝', 'serviceManageDeny', '#dc2626'],
    ['NAT/SLB', 'slb', '#7c3aed']
  ] as const
  dChart.setOption({
    animation: false,
    color: defs.map(d => d[2]),
    legend: { top: 0, left: 12 },
    grid: { left: 12, right: 16, top: 38, bottom: 14, containLabel: true },
    tooltip: { trigger: 'axis', confine: true, valueFormatter: (v: unknown) => typeof v === 'number' ? packetRate(v) : '—' },
    xAxis: { type: 'time', axisLabel: { hideOverlap: true } },
    yAxis: { type: 'value', min: 0, name: '包/秒' },
    series: defs.map(([name, field]) => ({
      name,
      type: 'line',
      showSymbol: false,
      connectNulls: false,
      data: discardPoints.value.map(p => [p.time, p[field]])
    }))
  })
}, { flush: 'post' })

onBeforeUnmount(() => {
  request++
  discardReq++
  dispose()
  disposeDiscard()
})
</script>

<style scoped>
.session-panel { margin-bottom: 12px; }
.session-header { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 8px; padding: 12px 16px; }
.session-title { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.session-header h3 { margin: 0; font-size: 15px; }
.session-stats { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 24px; margin: 0; padding: 8px 16px; border-top: 1px solid var(--el-border-color-lighter); }
.session-stat { display: flex; align-items: baseline; flex-wrap: wrap; gap: 4px 8px; }
.session-stat dt { display: flex; align-items: center; gap: 6px; color: var(--el-text-color-secondary); font-size: 12px; }
.session-stat dt span { width: 7px; height: 7px; border-radius: 50%; }
.session-stat dd { margin: 0; font-weight: 650; color: var(--el-text-color-primary); font-variant-numeric: tabular-nums; }
.session-body { min-height: 48px; padding: 0 8px 8px; }
.session-chart { width: 100%; height: 212px; }
.session-empty { margin: 0; padding: 12px 8px; color: var(--el-text-color-secondary); font-size: 13px; }
.discard-table { margin-top: 8px; }
.discard-raw { color: var(--el-text-color-secondary); font-size: 12px; }
</style>
