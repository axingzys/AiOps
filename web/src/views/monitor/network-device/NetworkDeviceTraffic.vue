<template>
  <div v-if="hasData || event" ref="container" class="traffic-chart" role="img" :aria-label="definition.label" />
  <el-empty v-else :image-size="70" :description="needsKey ? '设为关键接口后开始记录该项趋势' : '当前时段没有有效样本'" />
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import * as echarts from 'echarts'
import type { NetworkLinkEvent, NetworkTrafficPoint, NetworkTrendMetric } from '@/api/networkDeviceMonitoring'
import { bitRate, packetRate, timeText } from './presentation'

type Sample = Exclude<keyof NetworkTrafficPoint, 'time'>
const definitions: Record<NetworkTrendMetric, {
  label: string
  color: string[]
  format: (value: number) => string
  series: [name: string, field: Sample][]
}> = {
  traffic: { label: '接口流量趋势', color: ['#2463eb', '#078a80'], format: bitRate, series: [['进流量', 'inBps'], ['出流量', 'outBps']] },
  utilization: {
    label: '接口利用率趋势', color: ['#2463eb', '#078a80'],
    format: value => `${Number(value.toFixed(2))}%`, series: [['进利用率', 'inUtilization'], ['出利用率', 'outUtilization']]
  },
  packets: {
    label: '接口错误包和丢弃包趋势', color: ['#c24153', '#7153bd'],
    format: packetRate, series: [['错误包', 'errorRate'], ['丢弃包', 'discardRate']]
  },
  nonunicast: {
    label: '接口广播包和组播包趋势', color: ['#d97706', '#0284c7'],
    format: packetRate, series: [['广播包', 'broadcastRate'], ['组播包', 'multicastRate']]
  }
}

const props = defineProps<{ points: NetworkTrafficPoint[]; metric: NetworkTrendMetric; needsKey: boolean; event?: NetworkLinkEvent | null }>()
const container = ref<HTMLElement>()
const definition = computed(() => definitions[props.metric])
const hasData = computed(() => props.points.some(point => definition.value.series.some(([, field]) => point[field] != null)))
let chart: echarts.ECharts | undefined
let resize: ResizeObserver | undefined
function dispose() {
  resize?.disconnect()
  chart?.dispose()
  resize = undefined
  chart = undefined
}
watch([container, () => props.points, definition, () => props.event], () => {
  if (!container.value) {
    dispose()
    return
  }
  if (!chart) {
    chart = echarts.init(container.value)
    resize = new ResizeObserver(() => chart?.resize())
    resize.observe(container.value)
  }
  const { color, format, series } = definition.value
  const marker = props.event ? {
    name: `${props.event.kind === 'down' ? '掉线' : '恢复'} ${timeText(props.event.occurredAt)}`,
    xAxis: Date.parse(props.event.occurredAt)
  } : undefined
  chart.setOption({
    animation: false,
    color,
    legend: { top: 0, left: 12 },
    grid: { left: 12, right: 18, top: 42, bottom: 16, containLabel: true },
    tooltip: {
      trigger: 'axis', confine: true,
      valueFormatter: value => typeof value === 'number' ? format(value) : '—'
    },
    xAxis: {
      type: 'time', axisLabel: { hideOverlap: true }, min: props.points[0]?.time,
      max: props.points.length ? Math.max(props.points[props.points.length - 1].time, marker?.xAxis || 0) : undefined
    },
    yAxis: { type: 'value', min: 0, axisLabel: { formatter: format } },
    series: series.map(([name, field], index) => ({
      name, type: 'line', data: props.points.map(row => [row.time, row[field]]),
      showSymbol: props.points.filter(point => point[field] != null).length < 5, connectNulls: false,
      markLine: index === 0 && marker ? {
        symbol: 'none', label: { show: false }, data: [marker],
        lineStyle: { color: props.event?.kind === 'down' ? '#c24153' : '#078a80' }
      } : undefined
    }))
  }, { notMerge: true })
}, { flush: 'post' })
onBeforeUnmount(dispose)
</script>

<style scoped>
.traffic-chart { width: 100%; height: 264px; }
</style>
