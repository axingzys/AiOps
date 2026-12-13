<template>
  <section class="performance-chart" :aria-label="title">
    <h4>{{ title }}</h4>
    <div v-if="hasData" ref="container" class="chart-canvas" role="img" :aria-label="title" />
    <div v-else class="chart-empty">{{ emptyText }}</div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import * as echarts from 'echarts'
import type { InstancePerformancePoint } from '@/api/instancePerformance'
import type { PerformanceChartDefinition } from './instancePerformancePresentation'

const props = defineProps<{
  title: string
  from: string
  to: string
  points: InstancePerformancePoint[]
  bucketSeconds?: number
  series: PerformanceChartDefinition['series']
  unit: PerformanceChartDefinition['unit']
  emptyText: string
}>()

const container = ref<HTMLElement>()
let chart: echarts.ECharts | undefined
let observer: ResizeObserver | undefined
const metricValue = (point: InstancePerformancePoint, key: PerformanceChartDefinition['series'][number]['key']) =>
  point.aggregate?.average?.[key] ?? point.values?.[key]
const hasData = computed(() => props.points.some(point => props.series.some(series => metricValue(point, series.key) != null)))
const timeFormatter = new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
const dateFormatter = new Intl.DateTimeFormat('zh-CN', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
const numberFormatter = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 2 })

function dispose() {
  observer?.disconnect()
  chart?.dispose()
  observer = undefined
  chart = undefined
}

function render() {
  if (!container.value) {
    dispose()
    return
  }
  if (!chart) {
    chart = echarts.init(container.value)
    observer = new ResizeObserver(() => chart?.resize())
    observer.observe(container.value)
  }
  const hasSecondAxis = props.series.some(series => series.axis === 1)
  const scale = props.unit === 'memory' ? 1024 ** 2 : props.unit === 'bytes' ? 1024 : 1
  const unit = { memory: 'MiB', bytes: 'KiB/s', percent: '%', rate: '次/秒' }[props.unit]
  const historyTooltip = (params: echarts.TooltipComponentFormatterCallbackParams) => {
    const entries = Array.isArray(params) ? params : [params]
    const first = entries[0]
    if (!first) return ''
    const point = props.points[first.dataIndex]
    if (!point?.aggregate) return ''
    const summary = point.aggregate
    const lines = [dateFormatter.format(new Date(point.at))]
    for (const series of props.series) {
      const average = summary.average?.[series.key]
      const peak = summary.peak?.[series.key]
      if (average == null || peak == null) continue
      const suffix = series.axis === 1 ? '个' : unit
      lines.push(`${series.name}  均值 ${numberFormatter.format(average / scale)} ${suffix}，峰值 ${numberFormatter.format(peak / scale)} ${suffix}`)
    }
    lines.push(`采样 ${summary.sampleCount} 次，失败 ${summary.failedCount} 次`)
    return lines.join('\n')
  }
  const axis: echarts.YAXisComponentOption = {
    type: 'value',
    min: 0,
    max: props.unit === 'percent' ? 100 : undefined,
    name: unit,
    nameTextStyle: { color: '#52647d', align: 'left' },
    splitNumber: 4,
    axisLabel: { color: '#52647d', formatter: (value: number) => numberFormatter.format(value) },
    splitLine: { lineStyle: { color: '#e7edf4' } }
  }
  chart.setOption({
    animation: false,
    color: props.series.map(series => series.color),
    grid: { left: 10, right: 14, top: 62, bottom: 12, containLabel: true },
    legend: { top: 6, left: 0, type: 'scroll', icon: 'roundRect', itemWidth: 12, textStyle: { color: '#35455f' } },
    tooltip: { trigger: 'axis', axisPointer: { type: 'line' }, confine: true,
      renderMode: props.bucketSeconds ? 'richText' : 'auto', formatter: props.bucketSeconds ? historyTooltip : undefined },
    xAxis: {
      type: 'time', min: Date.parse(props.from), max: Date.parse(props.to),
      splitNumber: 5, axisLine: { lineStyle: { color: '#d6dfeb' } },
      axisLabel: { color: '#52647d', hideOverlap: true, formatter: (value: number) => (props.bucketSeconds ? dateFormatter : timeFormatter).format(value) }
    },
    yAxis: hasSecondAxis ? [axis, { ...axis, name: '数量', nameTextStyle: { color: '#52647d', align: 'right' }, splitLine: { show: false }, minInterval: 1 }] : [axis],
    series: props.series.map(series => {
      const data = props.points.map(point => {
        const value = metricValue(point, series.key)
        return [Date.parse(point.at), value == null ? null : Number((value / scale).toFixed(2))]
      })
      return {
        name: series.name, type: 'line', yAxisIndex: series.axis ?? 0,
        data, connectNulls: false, showSymbol: data.filter(point => point[1] != null).length < 5,
        symbolSize: 5, lineStyle: { width: 2 }, emphasis: { focus: 'series' },
        tooltip: { valueFormatter: (value: number | string) => `${value} ${series.axis === 1 ? '个' : unit}` }
      }
    })
  })
}

watch(() => [container.value, props.points, props.from, props.to, props.bucketSeconds], render, { flush: 'post' })
onBeforeUnmount(dispose)
</script>

<style scoped>
.performance-chart {
  min-width: 0;
  padding: 17px 18px 10px;
  border: 1px solid #dce5f0;
  border-radius: 8px;
  background: #fff;
}
.performance-chart h4 {
  margin: 0 0 8px;
  color: #19283e;
  font-size: 15px;
  font-weight: 650;
}
.chart-canvas, .chart-empty { height: 235px; }
.chart-empty {
  display: grid;
  place-items: center;
  padding: 12px;
  color: #52647d;
  font-size: 13px;
  text-align: center;
}
</style>
