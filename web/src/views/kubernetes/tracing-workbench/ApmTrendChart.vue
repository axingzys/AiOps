<template>
  <section class="apm-panel trend">
    <header class="apm-panel-head"><h3>{{ title }}</h3><span class="apm-unit">{{ unit }}</span></header>
    <div v-if="hasValues" ref="container" class="trend-plot" role="img" :aria-label="title + '时间趋势'"></div>
    <p v-else class="apm-empty">本时段暂无有效样本</p>
    <details v-if="hasValues" class="trend-data"><summary>查看趋势数据</summary>
      <div class="apm-scroll"><table class="apm-table"><thead><tr><th>时间</th><th v-for="s in series" :key="s.key">{{ s.name }}</th></tr></thead>
        <tbody><tr v-for="point in points" :key="point.time"><td>{{ observedTime(point.time) }}</td><td v-for="s in series" :key="s.key">{{ metric(point[s.key]) }}</td></tr></tbody></table></div>
    </details>
  </section>
</template>
<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import * as echarts from 'echarts/core'
import { LineChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import type { ApmPoint } from '@/api/kubernetesApm'
import { metric, observedTime } from './apmPresentation'

echarts.use([LineChart, GridComponent, LegendComponent, TooltipComponent, CanvasRenderer])
const props = defineProps<{
  title: string
  unit: string
  points: ApmPoint[]
  series: { key: Exclude<keyof ApmPoint, 'time'>; name: string }[]
}>()
const container = ref<HTMLElement>()
const hasValues = computed(() => props.points.some(p => props.series.some(s => typeof p[s.key] === 'number')))
const seriesColors: Partial<Record<keyof ApmPoint, string>> = {
  rpm: '#2563eb', errorRate: '#b42318', apdex: '#7c3aed', successRate: '#0f766e', avgMs: '#a16207',
  p50Ms: '#2563eb', p75Ms: '#0f766e', p90Ms: '#7c3aed', p95Ms: '#a16207', p99Ms: '#b42318',
}
let plot: echarts.EChartsType | undefined
let observer: ResizeObserver | undefined
function dispose() { observer?.disconnect(); plot?.dispose(); observer = undefined; plot = undefined }
watch(container, element => {
  dispose()
  if (!element) return
  plot = echarts.init(element)
  if (typeof ResizeObserver !== 'undefined') {
    observer = new ResizeObserver(() => plot?.resize())
    observer.observe(element)
  }
  render()
}, { flush: 'post' })
function render() {
  if (!plot) return
  const multiple = props.series.length > 1
  const first = props.series[0]?.key
  plot.setOption({
    animation: false, color: props.series.map(s => seriesColors[s.key] || '#334155'),
    tooltip: { trigger: 'axis', confine: true, renderMode: 'richText' },
    legend: { show: multiple, type: 'scroll', left: 0, top: 0 },
    grid: { left: 2, right: 16, top: multiple ? 34 : 12, bottom: 8, containLabel: true },
    xAxis: { type: 'category', boundaryGap: false, data: props.points.map(point => observedTime(point.time)), axisLabel: { hideOverlap: true, formatter: (s: string) => s.slice(-8, -3) } },
    yAxis: {
      type: 'value', min: 0, splitNumber: 3,
      ...(first === 'errorRate' ? { max: ({ max }: { max: number }) => Math.min(100, Math.max(.1, Math.ceil(max * 11) / 10)) } : {}),
      ...(first === 'successRate' ? { max: 100 } : {}),
      ...(first === 'apdex' ? { max: 1 } : {}),
    },
    series: props.series.map(s => ({
      id: s.key, name: s.name, type: 'line', connectNulls: false,
      showSymbol: props.points.length < 3, ...(multiple ? {} : { areaStyle: { opacity: .07 } }),
      data: props.points.map(p => p[s.key] ?? null),
    }))
  }, true)
}
watch(() => [props.points, props.series, props.unit], render, { flush: 'post' })
onBeforeUnmount(dispose)
</script>
<style scoped>
.trend { min-width:0 }
.trend-plot { width: 100%; height: 178px }
.trend-data { color: var(--k8s-text-secondary); font-size: 12px; margin-top: 4px }
.trend-data summary { cursor:pointer }
.trend-data .apm-scroll { max-height: 220px; margin-top: 8px }
</style>
