<template>
  <div class="monitor-split-history">
    <el-alert v-if="error" :title="error" type="warning" :closable="false" />
    <div v-for="message in metricMessages" :key="message" class="metric-notice">{{ message }}</div>
    <el-empty v-if="!hasData && !loading && !error && !hasQueryError" description="所选时间范围暂无历史样本，请检查采集配置和数据保留时间。" :image-size="60" />
    <template v-if="hasData || loading">
      <div class="history-context"><span>首个有效样本：{{ firstSample ? date(firstSample) : '等待采集' }}</span><span>空白表示该时段没有样本</span></div>
      <div ref="chartElement" class="monitor-history-chart" :style="{ height: `${height}px` }" v-loading="loading" role="img" :aria-label="workload ? 'CPU、内存与副本的独立趋势图，下方可查看样本数据' : 'CPU 与内存的独立趋势图，下方可查看样本数据'" />
      <details class="history-table"><summary>查看样本数据（{{ points.length }} 个时间点）</summary>
        <div class="sample-table-scroll"><table><thead><tr><th>采样时间</th><th>CPU</th><th>内存 MiB</th><template v-if="workload"><th>期望</th><th>就绪</th><th>可用</th></template></tr></thead>
          <tbody><tr v-for="point in tablePoints" :key="point.time"><td>{{ date(point.time) }}</td><td>{{ formatMonitorCPU(point.cpuUsedMilli) }}</td><td>{{ number(point.memoryUsedBytes == null ? null : point.memoryUsedBytes / 1048576) }}</td><template v-if="workload"><td>{{ number(point.desiredReplicas) }}</td><td>{{ number(point.readyReplicas) }}</td><td>{{ number(point.availableReplicas) }}</td></template></tr></tbody>
        </table></div>
        <div class="sample-pagination"><el-button size="small" :disabled="samplePage === 1" @click="samplePage--">上一页</el-button><span>{{ samplePage }} / {{ samplePages }}</span><el-button size="small" :disabled="samplePage >= samplePages" @click="samplePage++">下一页</el-button></div>
      </details>
    </template>
  </div>
</template>
<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts'
import type { MonitorHistoryPoint } from '@/api/kubernetes'
import { formatMonitorCPU } from './monitorPresentation'
const props = defineProps<{ points: MonitorHistoryPoint[]; workload?: boolean; loading?: boolean; error?: string; start?: string; end?: string; metrics?: Record<string, { status: string; message?: string }> }>()
const chartElement = ref<HTMLElement>(), narrow = ref(false), samplePage = ref(1)
let chart: echarts.ECharts | undefined, observer: ResizeObserver | undefined
const number = (value?: number | null) => typeof value === 'number' && Number.isFinite(value) ? `${Number(value.toFixed(2))}` : '—'
const date = (value: string) => new Date(value).toLocaleString()
const keys = computed(() => ['cpuUsedMilli', 'memoryUsedBytes', ...(props.workload ? ['desiredReplicas', 'readyReplicas', 'availableReplicas'] : [])] as (keyof MonitorHistoryPoint)[])
const valid = (value: unknown): value is number => typeof value === 'number' && Number.isFinite(value)
const hasData = computed(() => props.points.some(point => keys.value.some(key => valid(point[key]))))
const firstSample = computed(() => props.points.find(point => keys.value.some(key => valid(point[key])))?.time)
const hasQueryError = computed(() => Object.values(props.metrics || {}).some(metric => metric.status === 'error'))
const metricMessages = computed(() => Object.entries(props.metrics || {}).filter(([, metric]) => metric.status !== 'ready').map(([key, metric]) => `${({ cpu: 'CPU', memory: '内存', readyReplicas: '就绪副本', availableReplicas: '可用副本', desiredReplicas: '期望副本' } as Record<string, string>)[key] || key}：${metric.message || (metric.status === 'no_data' ? '所选范围暂无样本' : '查询失败')}${hasData.value ? '；已有曲线继续展示。' : '。'}`))
const height = computed(() => narrow.value ? (props.workload ? 730 : 490) : (props.workload ? 495 : 285))
const samplePages = computed(() => Math.max(1, Math.ceil(props.points.length / 20)))
const tablePoints = computed(() => props.points.slice((samplePage.value - 1) * 20, samplePage.value * 20))
watch(samplePages, count => { samplePage.value = Math.min(samplePage.value, count) })

async function render() {
  await nextTick()
  if (!chartElement.value || !hasData.value) { chart?.dispose(); chart = undefined; return }
  chart ||= echarts.init(chartElement.value)
  const small = narrow.value
  const count = props.workload ? 3 : 2
  const titles = ['CPU 用量', '内存用量', '副本变化']
  const top = small ? [56, 290, 548] : [56, 56, 335]
  const left = small ? [64, 64, 64] : [64, '56%', 64]
  const right = small ? [22, 22, 22] : ['55%', 24, 24]
  const points = props.points
  const groups = [
    [{ key: 'cpuUsedMilli', name: 'CPU', color: '#2563eb', divisor: 1 }],
    [{ key: 'memoryUsedBytes', name: '内存', color: '#0f766e', divisor: 1048576 }],
    [{ key: 'desiredReplicas', name: '期望', color: '#64748b', divisor: 1 }, { key: 'readyReplicas', name: '就绪', color: '#2563eb', divisor: 1 }, { key: 'availableReplicas', name: '可用', color: '#15803d', divisor: 1 }]
  ]
  const series: echarts.LineSeriesOption[] = groups.slice(0, count).flatMap((group, index) => group.map((metric, position) => ({
    name: metric.name, type: 'line', xAxisIndex: index, yAxisIndex: index,
    data: points.map(point => [Date.parse(point.time), valid(point[metric.key as keyof MonitorHistoryPoint]) ? Number(point[metric.key as keyof MonitorHistoryPoint]) / metric.divisor : null]),
    connectNulls: false, showSymbol: points.length === 1, symbolSize: 5, smooth: false,
    step: index === 2 ? 'end' : false,
    lineStyle: { width: 2, type: index === 2 ? (['dashed', 'solid', 'dotted'] as const)[position] : 'solid' },
    itemStyle: { color: metric.color }, areaStyle: index < 2 ? { opacity: 0.06 } : undefined,
    tooltip: { valueFormatter: (value: any) => { const n = Array.isArray(value) ? value[1] : value; return index === 0 ? formatMonitorCPU(n) : `${number(n)}${index === 1 ? ' MiB' : ''}` } }
  })))
  const times = points.map(point => Date.parse(point.time)).filter(Number.isFinite)
  const start = props.start && Number.isFinite(Date.parse(props.start)) ? Date.parse(props.start) : times.reduce((a, b) => Math.min(a, b), Infinity)
  const end = props.end && Number.isFinite(Date.parse(props.end)) ? Date.parse(props.end) : times.reduce((a, b) => Math.max(a, b), -Infinity)
  const range = { min: Number.isFinite(start) ? start : undefined, max: Number.isFinite(end) ? Math.max(end, start + 1000) : undefined }
  chart.setOption({
    animation: false,
    graphic: groups.slice(0, count).flatMap((group, i) => points.some(point => group.some(metric => valid(point[metric.key as keyof MonitorHistoryPoint]))) ? [] : [{
      type: 'text', left: i === 2 || small ? '42%' : i === 0 ? '18%' : '69%', top: top[i]! + 65,
      style: { text: `${titles[i]}暂无样本`, fill: '#64748b', fontSize: 12 }
    }]),
    title: titles.slice(0, count).map((text, i) => ({ text, subtext: i === 0 ? '毫核 m' : i === 1 ? 'MiB' : '副本数', left: i === 1 && !small ? '53%' : 12, top: i === 0 || (i === 1 && !small) ? 10 : top[i]! - (i === 2 ? 84 : 48), textStyle: { fontSize: 14, color: '#334155', fontWeight: 600 }, subtextStyle: { color: '#64748b' } })),
    legend: props.workload ? { selected: (chart.getOption?.()?.legend as Array<{ selected?: Record<string, boolean> }> | undefined)?.[0]?.selected, data: ['期望', '就绪', '可用'], top: top[2]! - 46, right: 20, icon: 'roundRect', itemWidth: 16, textStyle: { color: '#475569' } } : undefined,
    tooltip: { trigger: 'axis', confine: true, axisPointer: { type: 'line' } },
    axisPointer: { link: [{ xAxisIndex: 'all' }] },
    grid: Array.from({ length: count }, (_, i) => ({ left: left[i], right: right[i], top: top[i], height: i === 2 ? 120 : 160 })),
    xAxis: Array.from({ length: count }, (_, i) => ({ type: 'time', gridIndex: i, ...range, splitNumber: small ? 3 : i === 2 ? 8 : 4, axisLine: { lineStyle: { color: '#cbd5e1' } }, axisLabel: { color: '#64748b', hideOverlap: true }, axisTick: { show: false } })),
    yAxis: Array.from({ length: count }, (_, i) => ({ type: 'value', gridIndex: i, min: 0, minInterval: i === 2 ? 1 : undefined, splitNumber: 3, axisLabel: { color: '#64748b', formatter: (value: number) => number(value) }, splitLine: { lineStyle: { color: '#e8edf3', type: 'dashed' } } })),
    series
  }, true)
  chart.resize()
}
const resize = () => { if (chartElement.value) { narrow.value = chartElement.value.clientWidth < 680; void render() } }
onMounted(() => { observer = new ResizeObserver(resize); if (chartElement.value) observer.observe(chartElement.value); void render() })
watch(chartElement, element => { observer?.disconnect(); if (element) { observer?.observe(element); resize() } })
watch(() => [props.points, props.metrics, props.workload, props.start, props.end], () => { void render() }, { deep: true })
onBeforeUnmount(() => { observer?.disconnect(); chart?.dispose(); chart = undefined })
defineExpose({ resize })
</script>
<style scoped>
.monitor-split-history { min-width: 0; }.monitor-history-chart { width: 100%; border: 1px solid var(--el-border-color-lighter); border-radius: 10px; background: var(--el-bg-color); }
.history-context { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 6px; margin: 8px 0; font-size: 12px; color: var(--el-text-color-secondary); }
.metric-notice { font-size: 12px; color: var(--el-text-color-regular); margin: 6px 0; }.history-table { margin-top: 12px; color: var(--el-text-color-secondary); font-size: 12px; }
summary { cursor: pointer; padding: 6px 0; }.sample-table-scroll { overflow-x: auto; }table { width: 100%; border-collapse: collapse; font-variant-numeric: tabular-nums; }th, td { padding: 8px; text-align: right; border-bottom: 1px solid var(--el-border-color-lighter); white-space: nowrap; }th:first-child, td:first-child { text-align: left; }
.sample-pagination { display: flex; align-items: center; justify-content: flex-end; gap: 12px; margin-top: 10px; }
</style>
