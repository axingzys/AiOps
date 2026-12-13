<template>
  <section class="asset-table-panel device-health">
    <header class="health-header">
      <div class="health-title">
        <h3>设备健康</h3>
        <el-tag v-if="cert" :type="certTone" size="small" effect="plain">
          证书剩余 {{ cert.daysRemaining }} 天
        </el-tag>
      </div>
      <div v-if="health" class="health-sample">
        <el-tag v-if="health.stale" type="info" size="small" effect="plain">上次样本</el-tag>
        <el-tag v-else-if="health.waitingForHealth" type="info" size="small" effect="plain">等待健康采样</el-tag>
        <el-tag v-else-if="health.partial" type="warning" size="small" effect="plain">部分指标读取失败</el-tag>
        <span>{{ timeText(health.sampledAt) }}</span>
        <el-button link type="primary" @click="showTrend = !showTrend">{{ showTrend ? '收起趋势' : '健康趋势' }}</el-button>
        <el-button v-if="hasDetailHardware" link type="primary" @click="showHardware = !showHardware">
          {{ showHardware ? '收起硬件明细' : '硬件明细' }}
        </el-button>
      </div>
    </header>

    <template v-if="health">
      <dl class="health-metrics">
        <div v-for="metric in metrics" :key="metric.label">
          <dt>{{ metric.label }}</dt>
          <dd :class="{ 'health-abnormal': metric.abnormal, 'health-unavailable': metric.value == null }">
            {{ metric.value ?? '暂无数据' }}
            <span v-if="metric.percent != null" class="health-bar" aria-hidden="true">
              <span :style="{ width: `${metric.percent}%` }"></span>
            </span>
          </dd>
        </div>
      </dl>
      <dl class="health-identity">
        <div v-if="health.systemName"><dt>系统名称</dt><dd :title="health.systemName">{{ health.systemName }}</dd></div>
        <div><dt>型号</dt><dd :title="health.model">{{ health.model || '暂无数据' }}</dd></div>
        <div><dt>软件版本</dt><dd :title="health.version">{{ health.version || '暂无数据' }}</dd></div>
        <div><dt>SNMP 运行时长</dt><dd>{{ uptime(health.uptimeTicks) }}</dd></div>
        <div v-if="hwSpec">
          <dt>硬件规格</dt>
          <dd>{{ Math.round(hwSpec.memoryMB / 1024) }} GB 内存 / {{ Math.round(hwSpec.flashMB / 1024) }} GB 闪存</dd>
        </div>
        <div v-if="cert?.notAfter">
          <dt>设备证书到期</dt>
          <dd :title="cert.subject">{{ timeText(cert.notAfter) }}（剩余 {{ cert.daysRemaining ?? '—' }} 天）</dd>
        </div>
      </dl>
      <p v-if="health.description && (!health.model || !health.version)" class="health-description" :title="health.description">{{ health.description }}</p>

      <div v-if="showTrend" class="health-trend-panel">
        <div class="health-trend-bar">
          <span>CPU / 内存 / 温度趋势</span>
          <el-radio-group v-model="range" size="small" aria-label="设备健康趋势时间范围">
            <el-radio-button value="1h">近 1 小时</el-radio-button>
            <el-radio-button value="24h">近 24 小时</el-radio-button>
            <el-radio-button value="7d">近 7 天</el-radio-button>
          </el-radio-group>
        </div>
        <div v-loading="trendLoading" class="health-trend-body">
          <el-alert v-if="trendError" title="设备健康趋势暂不可用" :closable="false" type="error" show-icon />
          <div v-else-if="hasTrendData" ref="chartContainer" class="health-chart" role="img" aria-label="CPU、内存和温度历史趋势" />
          <p v-else-if="!trendLoading" class="health-empty">当前时段暂无设备健康历史样本</p>
        </div>
      </div>

      <div v-if="showHardware && hasDetailHardware" class="hardware-detail-panel">
        <div v-if="inspection?.temperatureSensors?.length" class="hw-block">
          <h4>温度传感器</h4>
          <div class="hw-grid">
            <div v-for="s in inspection.temperatureSensors" :key="s.id" class="hw-item">
              <div class="hw-item-head">
                <strong>{{ s.name }}</strong>
                <el-tag :type="s.status.toLowerCase() === 'normal' ? 'success' : 'danger'" size="small" effect="plain">{{ s.status }}</el-tag>
              </div>
              <div class="hw-item-val">{{ s.currentC }} °C <span>（告警 {{ s.minorC }}/{{ s.majorC }}/{{ s.fatalC }} °C）</span></div>
            </div>
          </div>
        </div>
        <div v-if="inspection?.fansDetail?.length" class="hw-block">
          <h4>风扇转速</h4>
          <div class="hw-grid">
            <div v-for="f in inspection.fansDetail" :key="f.name" class="hw-item">
              <div class="hw-item-head">
                <strong>{{ f.name }}</strong>
                <el-tag :type="f.status.toLowerCase() === 'normal' ? 'success' : 'danger'" size="small" effect="plain">{{ f.status }}</el-tag>
              </div>
              <div class="hw-item-val">{{ f.speedPercent }}% · {{ f.speedRpm }} RPM <span>（{{ f.mode }} / {{ f.airflow }}）</span></div>
            </div>
          </div>
        </div>
        <div v-if="inspection?.powerDetail?.length" class="hw-block">
          <h4>电源功耗</h4>
          <div class="hw-grid">
            <div v-for="p in inspection.powerDetail" :key="p.name" class="hw-item">
              <div class="hw-item-head">
                <strong>{{ p.name }} ({{ p.mode }})</strong>
                <el-tag :type="p.state.toLowerCase() === 'supply' ? 'success' : 'danger'" size="small" effect="plain">{{ p.state }}</el-tag>
              </div>
              <div class="hw-item-val">{{ p.actualWatts }} W / {{ p.ratedWatts }} W <span>（{{ p.voltageV }} V · {{ p.currentA }} A）</span></div>
            </div>
          </div>
        </div>
      </div>
    </template>
    <p v-else class="health-empty">{{ emptyText }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import * as echarts from 'echarts'
import {
  getNetworkHealthTrend,
  type NetworkCollectionStatus,
  type NetworkComponentHealth,
  type NetworkDeviceCertificate,
  type NetworkDeviceHealth,
  type NetworkFirewallInspection,
  type NetworkHealthPoint,
  type NetworkTrafficRange
} from '@/api/networkDeviceMonitoring'
import { timeText } from './presentation'

const props = defineProps<{
  deviceId: number
  health?: NetworkDeviceHealth
  status: NetworkCollectionStatus
  certificate?: NetworkDeviceCertificate
  inspection?: NetworkFirewallInspection
}>()

const cert = computed(() => props.certificate?.daysRemaining != null ? props.certificate : undefined)
const certTone = computed(() => {
  const days = cert.value?.daysRemaining ?? 999
  if (days <= 7) return 'danger'
  if (days <= 30) return 'warning'
  return 'success'
})
const hwSpec = computed(() => props.inspection?.hardwareSpec)
const hasDetailHardware = computed(() => Boolean(
  props.inspection?.temperatureSensors?.length ||
  props.inspection?.fansDetail?.length ||
  props.inspection?.powerDetail?.length
))

const emptyText = computed(() => {
  switch (props.status) {
    case 'disabled': return '配置 SNMP 采集后显示设备健康'
    case 'paused': return '采集已暂停'
    case 'failed': return '采集失败，暂无健康样本'
    default: return '等待首次健康样本'
  }
})

function componentStatus(status?: NetworkComponentHealth, power = false) {
  if (!status) return undefined
  return [
    status.abnormal && `${status.abnormal} ${power ? '路未供电' : '个异常'}`,
    status.normal && `${status.normal} ${power ? '路供电' : '个正常'}`,
    status.standby && `${status.standby} 个休眠`,
    status.unknown && `${status.unknown} 个状态未知`
  ].filter(Boolean).join('，') || undefined
}

function percentText(value?: number) {
  return value == null ? undefined : `${value}%`
}

const metrics = computed(() => {
  const health = props.health
  return [
    { label: 'CPU 最高使用率', value: percentText(health?.cpuPercent), percent: health?.cpuPercent },
    { label: '内存最高使用率', value: percentText(health?.memoryPercent), percent: health?.memoryPercent },
    { label: '最高温度', value: health?.temperatureC == null ? undefined : `${health.temperatureC} °C` },
    { label: '风扇', value: componentStatus(health?.fans), abnormal: Boolean(health?.fans?.abnormal) },
    { label: '电源', value: componentStatus(health?.power, true), abnormal: Boolean(health?.power?.abnormal) }
  ]
})

function uptime(ticks: number) {
  const seconds = Math.floor(ticks / 100)
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor(seconds / 3600) % 24
  const minutes = Math.floor(seconds / 60) % 60
  if (days) return `${days} 天 ${hours} 小时`
  if (hours) return `${hours} 小时 ${minutes} 分钟`
  if (minutes) return `${minutes} 分钟`
  return `${seconds} 秒`
}

const showTrend = ref(false)
const showHardware = ref(false)
const range = ref<NetworkTrafficRange>('1h')
const points = ref<NetworkHealthPoint[]>([])
const trendLoading = ref(false)
const trendError = ref(false)
let seq = 0

async function loadTrend() {
  if (!showTrend.value) return
  const current = ++seq
  trendLoading.value = true
  trendError.value = false
  try {
    const res = await getNetworkHealthTrend(props.deviceId, range.value)
    if (current === seq) points.value = res.points
  } catch {
    if (current === seq) trendError.value = true
  } finally {
    if (current === seq) trendLoading.value = false
  }
}

watch([showTrend, range, () => props.deviceId], ([open]) => {
  if (open) void loadTrend()
})

const chartContainer = ref<HTMLElement>()
const hasTrendData = computed(() => points.value.some(p => p.cpuPercent != null || p.memoryPercent != null || p.temperatureC != null))
let chart: echarts.ECharts | undefined
let resize: ResizeObserver | undefined

function dispose() {
  resize?.disconnect()
  chart?.dispose()
  resize = undefined
  chart = undefined
}

watch([chartContainer, points, showTrend], () => {
  if (!showTrend.value || !chartContainer.value) {
    dispose()
    return
  }
  if (!chart) {
    chart = echarts.init(chartContainer.value)
    resize = new ResizeObserver(() => chart?.resize())
    resize.observe(chartContainer.value)
  }
  chart.setOption({
    animation: false,
    color: ['#2463eb', '#078a80', '#d97706'],
    legend: { top: 0, left: 12 },
    grid: { left: 12, right: 16, top: 38, bottom: 14, containLabel: true },
    tooltip: { trigger: 'axis', confine: true },
    xAxis: { type: 'time', axisLabel: { hideOverlap: true } },
    yAxis: [
      { type: 'value', name: '%', min: 0, max: 100 },
      { type: 'value', name: '°C', splitLine: { show: false } }
    ],
    series: [
      { name: 'CPU', type: 'line', yAxisIndex: 0, showSymbol: false, connectNulls: false, data: points.value.map(p => [p.time, p.cpuPercent]) },
      { name: '内存', type: 'line', yAxisIndex: 0, showSymbol: false, connectNulls: false, data: points.value.map(p => [p.time, p.memoryPercent]) },
      { name: '温度', type: 'line', yAxisIndex: 1, showSymbol: false, connectNulls: false, data: points.value.map(p => [p.time, p.temperatureC]) }
    ]
  }, { notMerge: true })
}, { flush: 'post' })

onBeforeUnmount(() => {
  seq++
  dispose()
})
</script>

<style scoped>
.device-health { margin-bottom: 12px; }
.health-header { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px; padding: 12px 16px; }
.health-title { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.health-header h3 { margin: 0; font-size: 15px; }
.health-sample { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
.health-sample, .health-empty, .health-description { font-size: 12px; color: var(--el-text-color-secondary); }
.health-metrics, .health-identity { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(136px, 100%), 1fr)); margin: 0; }
.health-metrics > div, .health-identity > div { min-width: 0; padding: 10px 16px; border-top: 1px solid var(--el-border-color-lighter); }
dt { font-size: 12px; color: var(--el-text-color-secondary); }
dd { margin: 5px 0 0; color: var(--el-text-color-primary); }
.health-metrics dd { font-size: 17px; font-weight: 650; font-variant-numeric: tabular-nums; }
.health-metrics .health-unavailable { font-size: 13px; font-weight: 400; color: var(--el-text-color-secondary); }
.health-metrics .health-abnormal { color: var(--el-color-danger); }
.health-identity dd, .health-description { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.health-identity dd { font-size: 13px; }
.health-bar { display: block; width: min(100%, 128px); height: 3px; margin-top: 7px; overflow: hidden; border-radius: 2px; background: var(--el-fill-color); }
.health-bar span { display: block; height: 100%; border-radius: inherit; background: var(--el-color-primary); }
.health-empty, .health-description { margin: 0; padding: 10px 16px 12px; }
.health-trend-panel, .hardware-detail-panel { border-top: 1px solid var(--el-border-color-lighter); padding: 12px 16px; }
.health-trend-bar { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 8px; margin-bottom: 8px; font-size: 13px; font-weight: 600; }
.health-chart { width: 100%; height: 220px; }
.hw-block + .hw-block { margin-top: 12px; }
.hw-block h4 { margin: 0 0 8px; font-size: 13px; color: var(--el-text-color-secondary); }
.hw-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(220px, 1fr)); gap: 8px; }
.hw-item { padding: 8px 10px; border: 1px solid var(--el-border-color-lighter); border-radius: 6px; font-size: 12px; }
.hw-item-head { display: flex; justify-content: space-between; align-items: center; gap: 6px; margin-bottom: 4px; }
.hw-item-val { font-variant-numeric: tabular-nums; color: var(--el-text-color-primary); }
.hw-item-val span { color: var(--el-text-color-secondary); }
</style>
