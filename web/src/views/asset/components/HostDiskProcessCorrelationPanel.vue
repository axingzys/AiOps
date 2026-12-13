<template>
  <div v-loading="loading" class="disk-correlation-panel">
    <template v-if="correlations.length > 0">
      <el-collapse v-model="activeDevices" class="correlation-collapse">
        <el-collapse-item v-for="item in correlations" :key="item.device" :name="item.device" class="correlation-item">
          <template #title>
            <div class="device-header">
              <div class="device-heading">
                <div class="device-title">
                  <span class="device-name">{{ item.device }}</span>
                  <el-tag v-if="item.deviceType" size="small" effect="plain">{{ item.deviceType }}</el-tag>
                  <el-tag :type="deviceStateType(item)" size="small" effect="plain">
                    {{ deviceStateText(item) }}
                  </el-tag>
                </div>
                <div class="device-summary">{{ displaySummary(item) }}</div>
              </div>
              <div class="kpi-row">
                <span class="kpi-pill" :class="kpiClass('busy', item.busyRatioMax)">
                  <span class="kpi-label">Busy</span>
                  <strong>{{ formatPercent(item.busyRatioMax) }}</strong>
                </span>
                <span class="kpi-pill" :class="kpiClass('await', item.awaitSecondsMax)">
                  <span class="kpi-label">Await</span>
                  <strong>{{ formatLatencySeconds(item.awaitSecondsMax) }}</strong>
                </span>
                <span class="kpi-pill" :class="kpiClass('queue', item.queueDepthMax)">
                  <span class="kpi-label">Queue</span>
                  <strong>{{ formatNumber(item.queueDepthMax) }}</strong>
                </span>
              </div>
            </div>
          </template>

          <div class="relation-grid">
            <div class="relation-summary-grid">
              <section class="relation-block">
                <div class="block-label">挂载点</div>
                <div class="tag-line">
                  <el-tooltip
                    v-for="mount in visibleMountPoints(item)"
                    :key="`${mount.device}-${mount.mountPoint}`"
                    :content="mountDisplayText(mount)"
                    placement="top"
                    :show-after="300"
                  >
                    <el-tag
                      class="mount-tag"
                      :type="mountTagType(mount)"
                      size="small"
                      effect="plain"
                    >
                      {{ mountDisplayText(mount) }}
                    </el-tag>
                  </el-tooltip>
                  <el-tag v-if="hiddenMountPointCount(item) > 0" class="more-tag" size="small" effect="plain">
                    +{{ hiddenMountPointCount(item) }}
                  </el-tag>
                  <span v-if="!item.mountPoints?.length" class="muted">-</span>
                </div>
              </section>

              <section class="relation-block">
                <div class="block-label">端口 / JVM</div>
                <div class="tag-line">
                  <el-tag
                    v-for="port in item.ports"
                    :key="`${port.protocol}-${port.port}-${port.pid}`"
                    class="relation-tag"
                    size="small"
                    effect="plain"
                  >
                    {{ port.protocol || 'tcp' }}:{{ port.port }} · {{ port.displayName || port.processName || 'process' }}
                  </el-tag>
                  <el-tag
                    v-for="watch in item.jvmWatches"
                    :key="watch.watchId"
                    class="relation-tag"
                    type="success"
                    size="small"
                    effect="plain"
                  >
                    {{ watch.watchId }} · Heap {{ formatPercent(watch.heapUsage) }}
                  </el-tag>
                  <span v-if="!item.ports?.length && !item.jvmWatches?.length" class="muted">-</span>
                </div>
              </section>
            </div>

            <section class="relation-block relation-block-process">
              <div class="block-label">{{ processSectionLabel(item) }}</div>
              <div v-if="item.topProcesses?.length" class="process-table-wrap">
                <table class="process-table">
                  <thead>
                    <tr>
                      <th>应用</th>
                      <th>PID</th>
                      <th>读</th>
                      <th>写</th>
                      <th>命令</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-for="(process, index) in topProcesses(item)" :key="processRowKey(process, index)">
                      <td class="process-name-cell">{{ process.displayName || process.name || '-' }}</td>
                      <td class="pid-cell">{{ process.pid || '-' }}</td>
                      <td>{{ formatBytesRate(process.readBytesRate) }}</td>
                      <td>{{ formatBytesRate(process.writeBytesRate) }}</td>
                      <td class="command-cell">
                        <el-tooltip v-if="process.command" :content="process.command" placement="top" :show-after="300">
                          <span>{{ process.command }}</span>
                        </el-tooltip>
                        <span v-else class="muted">-</span>
                      </td>
                    </tr>
                  </tbody>
                </table>
              </div>
              <span v-else class="muted">-</span>
            </section>
          </div>

          <div class="relation-action" :class="relationActionClass(item)">
            {{ displayAction(item) }}
          </div>
        </el-collapse-item>
      </el-collapse>
    </template>

    <el-empty v-else description="暂无磁盘到进程关联数据" :image-size="72" />
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'

interface DiskProcessCorrelation {
  device: string
  deviceType?: string
  confidence?: string
  hasPressure?: boolean
  hasCapacityRisk?: boolean
  busyRatioMax?: number
  awaitSecondsMax?: number
  readAwaitSecondsMax?: number
  writeAwaitSecondsMax?: number
  iopsMax?: number
  queueDepthMax?: number
  inFlightMax?: number
  mountPoints?: Array<{
    device?: string
    mountPoint?: string
    fstype?: string
    usage?: number
    readOnly?: boolean
  }>
  topProcesses?: any[]
  ports?: any[]
  jvmWatches?: any[]
  summary?: string
  action?: string
}

const props = defineProps<{
  trend?: {
    diskProcessCorrelations?: DiskProcessCorrelation[]
  } | null
  loading?: boolean
}>()

const correlations = computed(() => props.trend?.diskProcessCorrelations || [])
const activeDevices = ref<string[]>([])

const BUSY_PRESSURE_THRESHOLD = 70
const AWAIT_PRESSURE_THRESHOLD_SECONDS = 0.02
const QUEUE_PRESSURE_THRESHOLD = 5
const CAPACITY_RISK_THRESHOLD = 90

const hasNumber = (value?: number) => {
  return value !== undefined && value !== null && Number.isFinite(Number(value))
}

const reaches = (value: number | undefined, threshold: number) => {
  return hasNumber(value) && Number(value) >= threshold
}

const hasPerformanceMetrics = (item: DiskProcessCorrelation) => {
  return [
    item.busyRatioMax,
    item.awaitSecondsMax,
    item.readAwaitSecondsMax,
    item.writeAwaitSecondsMax,
    item.iopsMax,
    item.queueDepthMax,
    item.inFlightMax
  ].some(hasNumber)
}

const hasIOPressure = (item: DiskProcessCorrelation) => {
  if (typeof item.hasPressure === 'boolean') return item.hasPressure
  return reaches(item.busyRatioMax, BUSY_PRESSURE_THRESHOLD)
    || reaches(item.awaitSecondsMax, AWAIT_PRESSURE_THRESHOLD_SECONDS)
    || reaches(item.readAwaitSecondsMax, AWAIT_PRESSURE_THRESHOLD_SECONDS)
    || reaches(item.writeAwaitSecondsMax, AWAIT_PRESSURE_THRESHOLD_SECONDS)
    || reaches(item.queueDepthMax, QUEUE_PRESSURE_THRESHOLD)
}

const capacityRiskMount = (item: DiskProcessCorrelation) => {
  return (item.mountPoints || []).reduce<NonNullable<DiskProcessCorrelation['mountPoints']>[number] | undefined>(
    (highest, mount) => {
      if (!reaches(mount.usage, CAPACITY_RISK_THRESHOLD)) return highest
      if (!highest || Number(mount.usage) > Number(highest.usage)) return mount
      return highest
    },
    undefined
  )
}

const hasCapacityRisk = (item: DiskProcessCorrelation) => {
  if (typeof item.hasCapacityRisk === 'boolean') return item.hasCapacityRisk
  return Boolean(capacityRiskMount(item))
}

const deviceStateText = (item: DiskProcessCorrelation) => {
  if (hasIOPressure(item)) return 'IO 压力'
  if (hasCapacityRisk(item)) return '容量风险'
  if (hasPerformanceMetrics(item)) return '指标正常'
  return '资产信息'
}

const deviceStateType = (item: DiskProcessCorrelation): 'danger' | 'warning' | 'success' | 'info' => {
  if (hasIOPressure(item)) return 'danger'
  if (hasCapacityRisk(item)) return 'warning'
  if (hasPerformanceMetrics(item)) return 'success'
  return 'info'
}

const displaySummary = (item: DiskProcessCorrelation) => {
  if (hasIOPressure(item)) return item.summary || '检测到 IO 压力，请结合设备指标和候选进程定位。'

  const mount = capacityRiskMount(item)
  if (hasCapacityRisk(item)) {
    const prefix = hasPerformanceMetrics(item) ? '当前无明显 IO 压力；' : ''
    if (mount) {
      return `${prefix}挂载点 ${mount.mountPoint || mount.device || '-'} 容量使用率 ${formatPercent(mount.usage)}，存在容量风险。`
    }
    return `${prefix}检测到容量风险。`
  }

  if (hasPerformanceMetrics(item)) {
    return item.topProcesses?.length
      ? '当前无明显 IO 压力；下方进程仅作为主机级 IO 活跃度参考。'
      : '当前无明显 IO 压力。'
  }
  return item.summary || '仅发现设备信息，暂无 IO 指标。'
}

const displayAction = (item: DiskProcessCorrelation) => {
  if (hasIOPressure(item)) {
    return item.action || '检查设备延迟、队列深度和底层存储状态，并结合 Top IO 进程定位。'
  }
  const mount = capacityRiskMount(item)
  if (hasCapacityRisk(item)) {
    return `优先清理或扩容挂载点 ${mount?.mountPoint || mount?.device || '-'}；当前 IO 指标正常，进程列表仅供参考。`
  }
  if (hasPerformanceMetrics(item)) {
    return '当前 IO 指标正常；进程列表仅供主机级活跃度参考，无需按 IO 故障处置。'
  }
  return item.action || '等待 Agent 下一次上报，或检查磁盘设备信息采集权限。'
}

const processSectionLabel = (item: DiskProcessCorrelation) => {
  return hasIOPressure(item) ? '候选进程' : '活跃进程参考'
}

const relationActionClass = (item: DiskProcessCorrelation) => ({
  'is-pressure': hasIOPressure(item),
  'is-capacity-risk': !hasIOPressure(item) && hasCapacityRisk(item)
})

watch(
  correlations,
  (items) => {
    const abnormalDevices = items
      .filter((item) => hasIOPressure(item) || hasCapacityRisk(item))
      .map((item) => item.device)
    activeDevices.value = abnormalDevices.length > 0 ? abnormalDevices : items.slice(0, 1).map((item) => item.device)
  },
  { immediate: true }
)

const topProcesses = (item: DiskProcessCorrelation) => (item.topProcesses || []).slice(0, 3)

const mountPoints = (item: DiskProcessCorrelation) => item.mountPoints || []

const visibleMountPoints = (item: DiskProcessCorrelation) => mountPoints(item).slice(0, 6)

const hiddenMountPointCount = (item: DiskProcessCorrelation) => {
  return Math.max(0, mountPoints(item).length - visibleMountPoints(item).length)
}

const mountDisplayText = (mount: { device?: string; mountPoint?: string; usage?: number }) => {
  const name = mount.mountPoint || mount.device || '-'
  return `${name} · ${formatPercent(mount.usage)}`
}

const mountTagType = (mount: { usage?: number; readOnly?: boolean }): 'danger' | 'warning' | 'info' => {
  if (reaches(mount.usage, CAPACITY_RISK_THRESHOLD)) return 'danger'
  if (mount.readOnly) return 'warning'
  return 'info'
}

const processRowKey = (process: any, index: number) => {
  return `${process.pid || 'pid'}-${process.displayName || process.name || 'process'}-${index}`
}

const formatPercent = (value?: number) => {
  if (value === undefined || value === null || Number.isNaN(Number(value))) return '-'
  return `${Number(value).toFixed(1)}%`
}

const formatLatencySeconds = (value?: number) => {
  if (value === undefined || value === null || Number.isNaN(Number(value))) return '-'
  const ms = Number(value) * 1000
  return `${ms.toFixed(ms >= 10 ? 0 : 1)} ms`
}

const formatNumber = (value?: number) => {
  if (value === undefined || value === null || Number.isNaN(Number(value))) return '-'
  return Number(value).toFixed(value >= 10 ? 0 : 1)
}

const formatBytesRate = (value?: number) => {
  if (!value || Number.isNaN(Number(value))) return '-'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let current = Number(value)
  let index = 0
  while (current >= 1024 && index < units.length - 1) {
    current /= 1024
    index += 1
  }
  return `${current.toFixed(current >= 10 || index === 0 ? 0 : 1)} ${units[index]}/s`
}

const kpiClass = (type: 'busy' | 'await' | 'queue', value?: number) => {
  if (value === undefined || value === null || Number.isNaN(Number(value))) return 'kpi-muted'
  const numeric = Number(value)
  if (type === 'busy') {
    if (numeric >= 90) return 'kpi-danger'
    if (numeric >= 70) return 'kpi-warning'
    return 'kpi-normal'
  }
  if (type === 'await') {
    const ms = numeric * 1000
    if (ms >= 50) return 'kpi-danger'
    if (ms >= 20) return 'kpi-warning'
    return 'kpi-normal'
  }
  if (numeric >= 10) return 'kpi-danger'
  if (numeric >= 5) return 'kpi-warning'
  return 'kpi-normal'
}
</script>

<style scoped>
.disk-correlation-panel {
  min-height: 150px;
  container-type: inline-size;
}

.correlation-collapse {
  border-top: 0;
  border-bottom: 0;
}

.correlation-collapse :deep(.el-collapse-item) {
  margin-bottom: 10px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #fff;
  overflow: hidden;
}

.correlation-collapse :deep(.el-collapse-item__header) {
  min-height: 76px;
  height: auto;
  padding: 12px 14px;
  border-bottom: 0;
  background: #f9fafb;
}

.correlation-collapse :deep(.el-collapse-item__wrap) {
  border-bottom: 0;
}

.correlation-collapse :deep(.el-collapse-item__content) {
  padding: 14px;
}

.device-header {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 14px;
  width: 100%;
  min-width: 0;
}

.device-heading {
  min-width: 0;
}

.device-title {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  font-size: 15px;
  font-weight: 700;
  color: #111827;
}

.device-name {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.device-summary {
  margin-top: 5px;
  max-width: 100%;
  overflow: hidden;
  color: #4b5563;
  font-size: 13px;
  line-height: 1.4;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.kpi-row {
  display: flex;
  gap: 8px;
  flex: 0 0 auto;
}

.kpi-pill {
  display: flex;
  min-width: 84px;
  flex-direction: column;
  gap: 2px;
  padding: 6px 9px;
  border: 1px solid #e5e7eb;
  border-radius: 6px;
  background: #fff;
  color: #374151;
  line-height: 1.1;
}

.kpi-label {
  font-size: 12px;
  color: #6b7280;
}

.kpi-pill strong {
  font-size: 13px;
  color: #111827;
}

.kpi-warning {
  border-color: #fde68a;
  background: #fffbeb;
}

.kpi-danger {
  border-color: #fecaca;
  background: #fef2f2;
}

.kpi-normal {
  border-color: #bbf7d0;
  background: #f0fdf4;
}

.kpi-muted {
  background: #f9fafb;
}

.relation-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 12px;
}

.relation-summary-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 12px;
}

.relation-block {
  min-width: 0;
}

.block-label {
  margin-bottom: 6px;
  font-size: 12px;
  color: #6b7280;
}

.tag-line {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  gap: 6px;
}

.mount-tag,
.relation-tag {
  max-width: 100%;
}

.mount-tag :deep(.el-tag__content),
.relation-tag :deep(.el-tag__content) {
  display: block;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.more-tag {
  flex: 0 0 auto;
}

.process-table-wrap {
  width: 100%;
  overflow-x: auto;
  border: 1px solid #edf2f7;
  border-radius: 8px;
}

.process-table {
  width: 100%;
  min-width: 720px;
  border-collapse: collapse;
  table-layout: fixed;
}

.process-table th,
.process-table td {
  padding: 7px 8px;
  border-bottom: 1px solid #edf2f7;
  color: #6b7280;
  font-size: 12px;
  line-height: 1.4;
  text-align: left;
  vertical-align: middle;
}

.process-table th {
  background: #f8fafc;
  font-weight: 600;
}

.process-table tr:last-child td {
  border-bottom: 0;
}

.process-table th:nth-child(1),
.process-table td:nth-child(1) {
  width: 180px;
}

.process-table th:nth-child(2),
.process-table td:nth-child(2) {
  width: 90px;
}

.process-table th:nth-child(3),
.process-table td:nth-child(3),
.process-table th:nth-child(4),
.process-table td:nth-child(4) {
  width: 100px;
}

.process-name-cell,
.pid-cell,
.command-cell span {
  display: block;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.process-name-cell {
  color: #111827;
  font-weight: 600;
}

.relation-action {
  margin-top: 12px;
  padding: 9px 11px;
  border-radius: 8px;
  background: #f8fafc;
  color: #374151;
  font-size: 12px;
  line-height: 1.5;
}

.relation-action.is-pressure {
  border: 1px solid #fecaca;
  background: #fef2f2;
  color: #991b1b;
}

.relation-action.is-capacity-risk {
  border: 1px solid #fde68a;
  background: #fffbeb;
  color: #92400e;
}

.muted {
  color: #9ca3af;
  font-size: 12px;
}

@container (max-width: 760px) {
  .device-header,
  .relation-summary-grid {
    grid-template-columns: 1fr;
  }

  .kpi-row {
    flex-wrap: wrap;
  }

  .process-table {
    min-width: 640px;
  }
}

@container (max-width: 520px) {
  .correlation-collapse :deep(.el-collapse-item__header) {
    padding: 10px 12px;
  }

  .correlation-collapse :deep(.el-collapse-item__content) {
    padding: 12px;
  }

  .kpi-pill {
    min-width: 72px;
  }
}
</style>
