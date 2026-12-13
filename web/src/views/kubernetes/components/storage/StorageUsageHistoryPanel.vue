<template>
  <section class="usage-history-panel">
    <header class="history-toolbar">
      <div>
        <strong>用量趋势</strong>
        <span>{{ sourceText }}</span>
      </div>
      <el-segmented v-model="range" :options="rangeOptions" size="small" />
    </header>

    <el-alert v-if="history?.metricScope === 'unknown' || history?.sharedScope" :title="history.scopeNote || '指标容量范围未核实；此趋势不能作为独占卷容量告警'" type="warning" :closable="false" />
    <el-alert v-else-if="directoryUsage && history?.scopeNote" :title="history.scopeNote" type="info" :closable="false" />
    <el-alert v-if="errorText" type="warning" :closable="false" :title="errorText" />
    <el-skeleton v-else-if="loading" :rows="5" animated />
    <el-alert
      v-else-if="emptyText"
      type="info"
      show-icon
      :closable="false"
      :title="emptyText"
    />
    <template v-else>
      <div class="history-summary-grid">
        <div>
          <span>最新用量</span>
          <strong>{{ latestUsageText }}</strong>
        </div>
        <div>
          <span>高水位</span>
          <strong>{{ peakUsageText }}</strong>
        </div>
        <div>
          <span>采样点</span>
          <strong>{{ history?.summary.pointCount || 0 }}</strong>
        </div>
      </div>
      <div ref="chartRef" class="usage-history-chart" />
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts'
import { storageWorkbenchErrorMessage } from '../../storage-workbench/storageWorkbenchModel'
import {
  getStorageVolumeUsageHistory,
  type StorageUsageHistoryPoint,
  type StorageUsageHistoryResponse
} from '@/api/kubernetes'
import { formatStorageBytes } from './storageDisplay'

const props = defineProps<{
  clusterId?: number
  namespace?: string
  pvcName?: string
  uid?: string
  from?: string
  to?: string
  active?: boolean
}>()

const rangeOptions = computed(() => [
  { label: '1h', value: '1h' },
  { label: '24h', value: '24h' },
  { label: '7d', value: '7d' },
  ...(!props.uid ? [{ label: '15d', value: '15d' }] : [])
])

const range = ref('24h')
const loading = ref(false)
const errorText = ref('')
const history = ref<StorageUsageHistoryResponse | null>(null)
const directoryUsage = computed(() => history.value?.measurement === 'directory_allocated_bytes')
const chartRef = ref<HTMLElement | null>(null)
let chart: echarts.ECharts | null = null
let requestSeq = 0

const sourceText = computed(() => {
  if (directoryUsage.value) return '本 PVC 目录实际占用'
  if (!history.value?.source) return 'Prometheus kubelet_volume_stats'
  return history.value.source.prometheus || 'Prometheus kubelet_volume_stats'
})

const emptyText = computed(() => {
  if (!history.value) return ''
  if (history.value.status === 'not_supported') return 'Block volume 不支持文件系统用量趋势。'
  if (history.value.reason === 'prometheus_not_configured') return '当前集群未绑定 Prometheus，暂无用量趋势。'
  if (!history.value.points?.length) return '当前范围内没有可信用量点位。'
  return ''
})

const latestUsageText = computed(() => {
  const summary = history.value?.summary
  if (directoryUsage.value) return formatStorageBytes(summary?.latestUsedBytes)
  if (!summary?.latestUsagePercent && summary?.latestUsagePercent !== 0) return '-'
  return `${summary.latestUsagePercent.toFixed(2)}% / ${formatStorageBytes(summary.latestUsedBytes)}`
})

const peakUsageText = computed(() => {
  const summary = history.value?.summary
  if (directoryUsage.value) return formatStorageBytes(summary?.peakUsedBytes)
  if (!summary?.peakUsagePercent && summary?.peakUsagePercent !== 0) return '-'
  const time = summary.peakTime ? formatPointTime(summary.peakTime) : ''
  return `${summary.peakUsagePercent.toFixed(2)}%${time ? ` · ${time}` : ''}`
})

const loadData = async () => {
  if (!props.active || !props.clusterId || !props.namespace || !props.pvcName) return
  const seq = ++requestSeq
  loading.value = true
  errorText.value = ''
  try {
    const data = await getStorageVolumeUsageHistory(props.clusterId, props.namespace, props.pvcName, range.value, props.uid ? {uid:props.uid,from:props.from,to:props.to} : undefined)
    if (seq !== requestSeq) return
    history.value = data
    await renderChart()
  } catch (error: any) {
    if (seq !== requestSeq) return
    history.value = null
    disposeChart()
    errorText.value = storageWorkbenchErrorMessage(error, '加载 PVC 用量趋势失败')
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}

const renderChart = async () => {
  await nextTick()
  if (!chartRef.value || !history.value?.points?.length || emptyText.value) {
    disposeChart()
    return
  }
  if (!chart) chart = echarts.init(chartRef.value)
  const points = history.value.points
  chart.setOption({
    tooltip: {
      trigger: 'axis',
      formatter: (items: any[]) => {
        const item = items?.[0]
        const point = points[item?.dataIndex || 0]
        if (directoryUsage.value) return [formatPointTime(point.time), `本卷占用：${formatStorageBytes(point.usedBytes)}`].join('<br/>')
        return [
          formatPointTime(point.time),
          `使用率：${formatPercent(point.usagePercent)}`,
          `已用：${formatStorageBytes(point.usedBytes)}`,
          `容量：${formatStorageBytes(point.capacityBytes)}`
        ].join('<br/>')
      }
    },
    grid: { left: 36, right: 18, top: 24, bottom: 28, containLabel: true },
    xAxis: {
      type: 'category',
      boundaryGap: false,
      data: points.map(point => formatPointTime(point.time))
    },
    yAxis: {
      type: 'value',
      min: 0,
      max: directoryUsage.value ? undefined : 100,
      axisLabel: { formatter: directoryUsage.value ? '{value} GiB' : '{value}%' }
    },
    series: [
      {
        name: directoryUsage.value ? '本卷占用' : '使用率',
        type: 'line',
        smooth: true,
        showSymbol: false,
        data: points.map(point => directoryUsage.value ? point.usedBytes === undefined ? null : Number(point.usedBytes) / 1024 ** 3 : point.usagePercent ?? null),
        itemStyle: { color: '#2563eb' },
        areaStyle: { opacity: 0.08 }
      }
    ]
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

const formatPercent = (value?: number) => value === undefined ? '-' : `${value.toFixed(2)}%`

const formatPointTime = (value: string) => {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString([], { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
}

watch(() => [props.active, props.clusterId, props.namespace, props.pvcName, props.uid, props.from, props.to, range.value], () => {
  if (props.active) loadData()
})

watch(() => history.value?.points as StorageUsageHistoryPoint[] | undefined, () => {
  renderChart()
}, { deep: true })

onMounted(() => {
  window.addEventListener('resize', resizeChart)
})

onBeforeUnmount(() => {
  requestSeq++
  window.removeEventListener('resize', resizeChart)
  disposeChart()
})

defineExpose({ loadData })
</script>

<style scoped>
.usage-history-panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.history-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.history-toolbar > div {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.history-toolbar strong {
  color: #111827;
  font-size: 14px;
}

.history-toolbar span {
  color: #64748b;
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.history-summary-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
}

.history-summary-grid > div {
  min-width: 0;
  padding: 10px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #f8fafc;
}

.history-summary-grid span {
  display: block;
  color: #64748b;
  font-size: 12px;
}

.history-summary-grid strong {
  display: block;
  margin-top: 4px;
  color: #0f172a;
  font-size: 14px;
  overflow-wrap: anywhere;
}

.usage-history-chart {
  width: 100%;
  height: 260px;
}

@media (max-width: 768px) {
  .history-toolbar {
    align-items: stretch;
    flex-direction: column;
  }

  .history-summary-grid {
    grid-template-columns: 1fr;
  }
}
</style>
