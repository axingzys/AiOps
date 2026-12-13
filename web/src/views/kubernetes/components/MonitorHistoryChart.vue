<template>
  <div class="monitor-history">
    <div v-if="hasData" class="monitor-chart-legend">
      <span class="legend-item legend-cpu"><i></i>CPU</span>
      <span class="legend-item legend-memory"><i></i>内存</span>
      <template v-if="isWorkloadMode">
        <span class="legend-item legend-ready"><i></i>Ready</span>
        <span class="legend-item legend-available"><i></i>Available</span>
        <span class="legend-item legend-desired"><i></i>Desired</span>
      </template>
    </div>
    <el-alert
      v-if="error"
      type="info"
      show-icon
      :closable="false"
      :title="error"
    />
    <el-alert v-for="item in metricMessages" :key="item" type="info" :closable="false" :title="item" />
    <el-alert v-if="missingSeries.length && hasData" type="info" :closable="false" :title="`${missingSeries.join('、')}在所选范围暂无可显示的样本，已有曲线继续展示。`" />
    <el-empty v-if="!hasData && !loading && !error && !hasQueryError" description="所选时间范围暂无历史样本，请检查采集配置和数据保留时间。" :image-size="70" />
    <div
      v-show="hasData || loading"
      ref="chartRef"
      class="monitor-history-chart"
      :style="{ height }"
      v-loading="loading"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts'

export interface MonitorHistoryChartPoint {
  time: string
  cpuUsage?: number | null
  memoryUsage?: number | null
  cpuUsedMilli?: number | null
  memoryUsedBytes?: number | null
  readyReplicas?: number | null
  availableReplicas?: number | null
  desiredReplicas?: number | null
}

const props = withDefaults(defineProps<{
  points: MonitorHistoryChartPoint[]
  mode?: 'node' | 'resource' | 'workload'
  loading?: boolean
  error?: string
  height?: string
  metrics?: Record<string, { status: string; reasonCode?: string; message?: string }>
}>(), {
  points: () => [],
  mode: 'resource',
  loading: false,
  error: '',
  height: '360px'
})

const chartRef = ref<HTMLElement | null>(null)
let chart: echarts.ECharts | null = null

const isNodeMode = computed(() => props.mode === 'node')
const isWorkloadMode = computed(() => props.mode === 'workload')
const metricGroups = computed(() => [
  { name: 'CPU', keys: [isNodeMode.value ? 'cpuUsage' : 'cpuUsedMilli'] },
  { name: '内存', keys: [isNodeMode.value ? 'memoryUsage' : 'memoryUsedBytes'] },
  ...(isWorkloadMode.value ? [{ name: '副本', keys: ['readyReplicas', 'availableReplicas', 'desiredReplicas'] }] : [])
])
const missingSeries = computed(() => metricGroups.value.filter(group => !props.points.some(point => group.keys.some(key => typeof point[key as keyof MonitorHistoryChartPoint] === 'number'))).map(group => group.name))
const metricMessages = computed(() => Object.entries(props.metrics || {}).filter(([, metric]) => metric.status !== 'ready').map(([name, metric]) => `${({ cpu: 'CPU', memory: '内存', readyReplicas: 'Ready 副本', availableReplicas: '可用副本', desiredReplicas: '期望副本' } as Record<string, string>)[name] || name}：${metric.message || (metric.status === 'no_data' ? '所选范围暂无样本' : '查询失败，请检查数据源')}`))
const hasData = computed(() => missingSeries.value.length < metricGroups.value.length)
const hasQueryError = computed(() => Object.values(props.metrics || {}).some(metric => metric.status === 'error'))

const formatChartTime = (value?: string) => {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString([], { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
}

const renderChart = async () => {
  await nextTick()
  if (!chartRef.value || !hasData.value) return
  if (!chart) {
    chart = echarts.init(chartRef.value)
  }
  if (isNodeMode.value) {
    renderNodeChart()
  } else {
    renderResourceChart()
  }
}

const renderNodeChart = () => {
  if (!chart) return
  const points = props.points || []
  chart.setOption({
    tooltip: {
      trigger: 'axis',
      valueFormatter: (value: any) => typeof value === 'number' ? `${value.toFixed(2)}%` : '-'
    },
    legend: { show: false },
    grid: {
      left: 44,
      right: 36,
      top: 42,
      bottom: 32,
      containLabel: true
    },
    xAxis: {
      type: 'category',
      boundaryGap: false,
      data: points.map(point => formatChartTime(point.time))
    },
    yAxis: {
      type: 'value',
      min: 0,
      max: 100,
      axisLabel: {
        formatter: '{value}%'
      }
    },
    series: [
      {
        name: 'CPU',
        type: 'line',
        smooth: false,
        connectNulls: false,
        showSymbol: false,
        data: points.map(point => point.cpuUsage ?? null),
        itemStyle: { color: '#111827' },
        areaStyle: { opacity: 0.08 }
      },
      {
        name: '内存',
        type: 'line',
        smooth: false,
        connectNulls: false,
        showSymbol: false,
        data: points.map(point => point.memoryUsage ?? null),
        itemStyle: { color: '#409eff' },
        areaStyle: { opacity: 0.08 }
      }
    ]
  }, true)
}

const renderResourceChart = () => {
  if (!chart) return
  const points = props.points || []
  const series: any[] = [
    {
      name: 'CPU',
      tooltip: { valueFormatter: (value: any) => typeof value === 'number' ? `${value.toFixed(2)} m` : '—' },
      type: 'line',
      smooth: false,
        connectNulls: false,
      showSymbol: false,
      yAxisIndex: 0,
      data: points.map(point => point.cpuUsedMilli ?? null),
      itemStyle: { color: '#111827' },
      areaStyle: { opacity: 0.08 }
    },
    {
      name: '内存',
      tooltip: { valueFormatter: (value: any) => typeof value === 'number' ? `${value.toFixed(2)} MiB` : '—' },
      type: 'line',
      smooth: false,
        connectNulls: false,
      showSymbol: false,
      yAxisIndex: 1,
      data: points.map(point => typeof point.memoryUsedBytes === 'number' ? Number((point.memoryUsedBytes / 1024 / 1024).toFixed(2)) : null),
      itemStyle: { color: '#409eff' },
      areaStyle: { opacity: 0.08 }
    }
  ]
  if (isWorkloadMode.value) {
    series.push(
      {
        name: 'Ready',
        type: 'line',
        smooth: false,
        connectNulls: false,
        showSymbol: false,
        yAxisIndex: 2,
        data: points.map(point => point.readyReplicas ?? null),
        itemStyle: { color: '#67c23a' }
      },
      {
        name: 'Available',
        type: 'line',
        smooth: false,
        connectNulls: false,
        showSymbol: false,
        yAxisIndex: 2,
        data: points.map(point => point.availableReplicas ?? null),
        itemStyle: { color: '#8e7cc3' }
      },
      {
        name: 'Desired',
        type: 'line',
        smooth: false,
        connectNulls: false,
        showSymbol: false,
        yAxisIndex: 2,
        data: points.map(point => point.desiredReplicas ?? null),
        itemStyle: { color: '#e6a23c' }
      }
    )
  }
  chart.setOption({
    tooltip: {
      trigger: 'axis',
      valueFormatter: (value: any) => typeof value === 'number' ? value.toFixed(2) : '-'
    },
    legend: { show: false },
    grid: {
      left: 42,
      right: isWorkloadMode.value ? 132 : 82,
      top: isWorkloadMode.value ? 54 : 42,
      bottom: 34,
      containLabel: true
    },
    xAxis: {
      type: 'category',
      boundaryGap: false,
      data: points.map(point => formatChartTime(point.time))
    },
    yAxis: [
      {
        type: 'value',
        position: 'left',
        name: 'CPU(m)',
        nameGap: 18,
        nameTextStyle: {
          align: 'left',
          color: '#6b7280'
        },
        min: 0,
        axisLabel: {
          margin: 10
        }
      },
      {
        type: 'value',
        position: 'right',
        name: '内存(MiB)',
        nameGap: 22,
        nameTextStyle: {
          align: 'right',
          color: '#6b7280',
          padding: [0, 8, 0, 0]
        },
        min: 0,
        axisLabel: {
          margin: 10
        }
      },
      {
        type: 'value',
        position: 'right',
        offset: 58,
        name: '',
        min: 0,
        show: isWorkloadMode.value,
        splitLine: {
          show: false
        },
        axisLabel: {
          margin: 8,
          formatter: (value: number) => Number.isInteger(value) ? String(value) : value.toFixed(1)
        }
      }
    ],
    series
  }, true)
}

const resizeChart = () => {
  chart?.resize()
}

const disposeChart = () => {
  if (chart) {
    chart.dispose()
    chart = null
  }
}

watch(() => [props.points, props.mode, props.error], () => {
  if (!hasData.value) {
    disposeChart()
    return
  }
  renderChart()
}, { deep: true })

onMounted(() => {
  window.addEventListener('resize', resizeChart)
  renderChart()
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', resizeChart)
  disposeChart()
})

defineExpose({
  resize: resizeChart
})
</script>

<style scoped>
.monitor-history {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.monitor-chart-legend {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  align-items: center;
  color: #606266;
  font-size: 12px;
}

.legend-item {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  line-height: 18px;
  white-space: nowrap;
}

.legend-item i {
  display: inline-block;
  width: 18px;
  height: 3px;
  border-radius: 999px;
}

.legend-cpu i {
  background: #111827;
}

.legend-memory i {
  background: #409eff;
}

.legend-ready i {
  background: #67c23a;
}

.legend-available i {
  background: #8e7cc3;
}

.legend-desired i {
  background: #e6a23c;
}

.monitor-history-chart {
  width: 100%;
  min-height: 260px;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  background: #ffffff;
}
</style>
