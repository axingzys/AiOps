<template>
  <section class="apm-trends" aria-label="指标趋势">
    <p v-if="window.rollingSeconds" class="apm-note apm-trend-window">
      趋势按 {{ window.rollingSeconds }} 秒滚动窗口计算，间隔 {{ window.stepSeconds }} 秒。
    </p>
    <div class="apm-charts" :class="{ 'apm-overview-charts': view === 'service' }">
      <ApmTrendChart v-for="chart in charts" :key="chart.title" :class="{ 'apm-wide-chart': chart.wide }"
        :title="chart.title" :unit="chart.unit" :series="chart.series" :points="points" />
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent } from 'vue'
import type { ApmDetail, ApmPoint } from '@/api/kubernetesApm'
import type { ApmView } from './tracingModel'

const ApmTrendChart = defineAsyncComponent(() => import('./ApmTrendChart.vue'))
const props = defineProps<{ view: ApmView; points: ApmPoint[]; window: ApmDetail['window'] }>()

type Chart = { title: string; unit: string; series: { key: Exclude<keyof ApmPoint, 'time'>; name: string }[]; wide?: boolean }
const traffic: Chart = { title: '流量', unit: 'RPM', series: [{ key: 'rpm', name: '流量' }] }
const errors: Chart = { title: '错误率', unit: '%', series: [{ key: 'errorRate', name: '错误率' }] }
const apdex: Chart = { title: 'Apdex', unit: 'Apdex', series: [{ key: 'apdex', name: 'Apdex' }] }
const mean: Chart = { title: '平均响应时间', unit: 'ms', series: [{ key: 'avgMs', name: '平均响应时间' }] }
const success: Chart = { title: '成功率', unit: '%', series: [{ key: 'successRate', name: '成功率' }] }
const percentiles: Chart = {
  title: '响应时间分位数', unit: 'ms', wide: true,
  series: [
    { key: 'p50Ms', name: 'P50' }, { key: 'p75Ms', name: 'P75' }, { key: 'p90Ms', name: 'P90' },
    { key: 'p95Ms', name: 'P95' }, { key: 'p99Ms', name: 'P99' },
  ],
}
const charts = computed(() => {
  if (props.view === 'service') return [traffic, errors, apdex, percentiles, mean]
  if (props.view === 'browser') return [traffic, mean, errors, {
    ...percentiles, series: percentiles.series.filter(series => ['p50Ms', 'p95Ms', 'p99Ms'].includes(series.key)),
  }]
  return props.view === 'endpoints' ? [traffic, mean, success, percentiles] : [traffic, mean, success]
})
</script>
