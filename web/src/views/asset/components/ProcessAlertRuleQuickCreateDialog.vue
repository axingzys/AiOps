<template>
  <el-dialog
    :model-value="visible"
    width="760px"
    class="process-alert-quick-create"
    @update:model-value="handleVisibleChange"
    @closed="handleClosed"
  >
    <template #header>
      <div class="quick-create-header">
        <div>
          <div class="quick-create-title">监控此进程</div>
          <div class="quick-create-subtitle">{{ dialogSubtitle }}</div>
        </div>
        <el-tag v-if="duplicateCount > 0" type="info" effect="plain">已存在 {{ duplicateCount }} 条</el-tag>
      </div>
    </template>

    <div v-loading="loading || existingRulesLoading" class="quick-create-body">
      <div class="process-summary">
        <div class="summary-item">
          <span class="summary-label">PID</span>
          <span class="summary-value">{{ currentProcess.pid ?? '-' }}</span>
        </div>
        <div class="summary-item">
          <span class="summary-label">进程</span>
          <span class="summary-value">{{ currentProcessName }}</span>
        </div>
        <div class="summary-item">
          <span class="summary-label">CPU（单核累计）</span>
          <span class="summary-value">{{ formatPercent(currentProcess.cpuPercent) }}</span>
        </div>
        <div class="summary-item">
          <span class="summary-label">内存</span>
          <span class="summary-value">{{ formatPercent(currentProcess.memoryPercent) }}</span>
        </div>
        <div class="summary-item summary-command">
          <span class="summary-label">命令</span>
          <span class="summary-value command-value">{{ maskedCommand || '-' }}</span>
        </div>
      </div>

      <el-alert
        v-if="genericProcessName"
        class="generic-warning"
        type="warning"
        show-icon
        :closable="false"
        title="进程名较通用，建议填写命令行正则以避免误匹配"
      />

      <el-form label-position="top" class="match-form">
        <div class="match-grid">
          <el-form-item label="名称正则">
            <el-input :model-value="watchPreview.nameRegex || '-'" readonly />
          </el-form-item>
          <el-form-item label="命令行正则">
            <el-input v-model="commandRegex" clearable placeholder="可选" />
          </el-form-item>
          <el-form-item label="Watch ID">
            <el-input :model-value="watchPreview.watchId" readonly />
          </el-form-item>
        </div>
      </el-form>

      <el-checkbox-group v-model="selectedMetrics" class="metric-list">
        <div
          v-for="option in processAlertRuleOptions"
          :key="option.metric"
          class="metric-row"
          :class="{ 'row-disabled': isExistingMetric(option.metric) }"
        >
          <div class="metric-main">
            <el-checkbox :label="option.metric" :disabled="isExistingMetric(option.metric)">
              <span class="metric-title">{{ option.label }}</span>
            </el-checkbox>
            <div class="metric-tags">
              <el-tag size="small" effect="plain">{{ severityText(option.severity) }}</el-tag>
              <el-tag v-if="isExistingMetric(option.metric)" type="info" size="small" effect="plain">已存在</el-tag>
            </div>
          </div>
          <div class="metric-desc">{{ option.description }}</div>
          <div class="metric-meta">
            <span>阈值 {{ formatThreshold(option) }}</span>
            <span>窗口 {{ formatWindow(option.windowSeconds) }}</span>
            <span>触发 {{ option.triggerCount }}/{{ option.triggerTotal }}</span>
            <span>恢复 {{ option.recoverCount }} 次</span>
          </div>
        </div>
      </el-checkbox-group>
    </div>

    <template #footer>
      <div class="quick-create-footer">
        <el-button @click="handleVisibleChange(false)">关闭</el-button>
        <el-button
          type="primary"
          class="black-button"
          :loading="creating"
          :disabled="selectedCreatableMetrics.length === 0"
          @click="createSelectedRules"
        >
          创建规则
        </el-button>
      </div>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { createHostAlertRule, getHostAlertRules } from '@/api/monitor-host'
import type { HostAlertRule } from '@/api/monitor-host'
import {
  buildProcessAlertRulePayload,
  buildProcessWatchConfig,
  hostDisplayTarget,
  isGenericProcessName,
  maskSensitiveCommand,
  processAlertRuleOptions,
  processBaseName,
  processDisplayName,
  ruleMatchesProcessWatch
} from './processAlertRuleQuickCreate'
import type {
  ProcessAlertHostContext,
  ProcessAlertMetric,
  ProcessAlertRow,
  ProcessAlertRuleOption
} from './processAlertRuleQuickCreate'

const props = defineProps<{
  visible: boolean
  host: ProcessAlertHostContext
  process?: ProcessAlertRow | null
  loading?: boolean
}>()

const emit = defineEmits<{
  (event: 'update:visible', value: boolean): void
  (event: 'created', count: number): void
}>()

const selectedMetrics = ref<ProcessAlertMetric[]>([])
const commandRegex = ref('')
const creating = ref(false)
const existingRulesLoading = ref(false)
const existingRules = ref<HostAlertRule[]>([])

const currentProcess = computed<ProcessAlertRow>(() => props.process || {})
const currentProcessName = computed(() => processDisplayName(currentProcess.value))
const hostTarget = computed(() => hostDisplayTarget(props.host))
const dialogSubtitle = computed(() => `${hostTarget.value} · ${currentProcessName.value}`)
const maskedCommand = computed(() => maskSensitiveCommand(currentProcess.value.command))
const genericProcessName = computed(() => isGenericProcessName(processBaseName(currentProcess.value)))
const watchPreview = computed(() => buildProcessWatchConfig(props.host, currentProcess.value, { commandRegex: commandRegex.value }))

const existingMetricSet = computed(() => {
  const metrics = new Set<ProcessAlertMetric>()
  const watchId = watchPreview.value.watchId

  for (const option of processAlertRuleOptions) {
    const exists = existingRules.value.some((rule) => {
      return ruleMatchesProcessWatch(rule, props.host.id, option.metric, watchId)
    })
    if (exists) {
      metrics.add(option.metric)
    }
  }

  return metrics
})

const duplicateCount = computed(() => existingMetricSet.value.size)

const selectedCreatableMetrics = computed(() => {
  const selected = new Set(selectedMetrics.value)
  return processAlertRuleOptions
    .filter((option) => selected.has(option.metric))
    .filter((option) => !isExistingMetric(option.metric))
    .map((option) => option.metric)
})

watch(
  () => props.visible,
  async (visible) => {
    if (!visible) return
    resetDialogState()
    await refreshExistingRules()
  },
  { immediate: true }
)

const handleVisibleChange = (value: boolean) => {
  emit('update:visible', value)
}

const handleClosed = () => {
  resetDialogState()
  existingRules.value = []
}

const resetDialogState = () => {
  selectedMetrics.value = ['process_missing']
  commandRegex.value = ''
}

const refreshExistingRules = async () => {
  existingRulesLoading.value = true
  try {
    existingRules.value = await getHostAlertRules()
  } catch (error: any) {
    existingRules.value = []
    ElMessage.warning(error.message || '获取现有告警规则失败')
  } finally {
    existingRulesLoading.value = false
  }
}

const isExistingMetric = (metric: ProcessAlertMetric) => {
  return existingMetricSet.value.has(metric)
}

const createSelectedRules = async () => {
  const metrics = selectedCreatableMetrics.value
  if (metrics.length === 0) return

  creating.value = true
  let created = 0
  try {
    for (const metric of metrics) {
      const payload = buildProcessAlertRulePayload(props.host, currentProcess.value, metric, { commandRegex: commandRegex.value })
      await createHostAlertRule(payload)
      created += 1
    }

    ElMessage.success(`已创建 ${created} 条进程告警规则，将在 Agent 下一次上报后生效`)
    emit('created', created)
    await refreshExistingRules()
    handleVisibleChange(false)
  } catch (error: any) {
    ElMessage.error(error.message || '创建进程告警规则失败')
  } finally {
    creating.value = false
  }
}

const formatPercent = (value?: number | null) => {
  if (value === undefined || value === null) return '-'
  const numericValue = Number(value)
  if (!Number.isFinite(numericValue)) return '-'
  return `${numericValue.toFixed(1)}%`
}

const formatThreshold = (option: ProcessAlertRuleOption) => {
  if (option.metric === 'process_missing') return `至少 ${option.threshold} 个`
  if (option.metric === 'process_restarted') return '发生重启'
  return `${option.threshold}% / 恢复 ${option.recoverThreshold}%`
}

const formatWindow = (seconds?: number) => {
  const value = Number(seconds || 0)
  if (!value) return '-'
  if (value % 60 === 0) return `${value / 60}分钟`
  return `${value}秒`
}

const severityText = (value: HostAlertRule['severity']) => {
  if (value === 'critical') return '严重'
  if (value === 'warning') return '警告'
  return value || '-'
}
</script>

<style scoped>
.quick-create-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding-right: 32px;
}

.quick-create-title {
  font-size: 16px;
  font-weight: 700;
  color: #111827;
}

.quick-create-subtitle {
  margin-top: 2px;
  font-size: 12px;
  color: #6b7280;
}

.quick-create-body {
  min-height: 320px;
}

.process-summary {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px;
  margin-bottom: 12px;
}

.summary-item {
  min-width: 0;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  padding: 10px 12px;
  background: #f9fafb;
}

.summary-command {
  grid-column: 1 / -1;
}

.summary-label {
  display: block;
  font-size: 12px;
  color: #6b7280;
}

.summary-value {
  display: block;
  margin-top: 4px;
  font-size: 13px;
  font-weight: 600;
  color: #111827;
  line-height: 1.4;
  word-break: break-all;
}

.command-value {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  font-weight: 500;
}

.generic-warning {
  margin-bottom: 12px;
  border-radius: 8px;
}

.match-form {
  margin-bottom: 12px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 12px;
  background: #fff;
}

.match-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
}

.match-form :deep(.el-form-item) {
  margin-bottom: 0;
}

.match-form :deep(.el-form-item__label) {
  margin-bottom: 4px;
  color: #4b5563;
  font-size: 12px;
}

.metric-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.metric-row {
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 12px;
  background: #fff;
}

.metric-main {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.metric-title {
  font-weight: 700;
  color: #111827;
}

.metric-tags {
  display: flex;
  flex: 0 0 auto;
  gap: 6px;
}

.metric-desc {
  margin: 6px 0 0 24px;
  font-size: 12px;
  color: #4b5563;
  line-height: 1.5;
}

.metric-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin: 9px 0 0 24px;
}

.metric-meta span {
  padding: 3px 7px;
  border-radius: 6px;
  background: #f3f4f6;
  color: #374151;
  font-size: 12px;
}

.row-disabled {
  background: #fafafa;
}

.quick-create-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}

.black-button {
  border-color: #111827;
  background: #111827;
}

.black-button:hover,
.black-button:focus {
  border-color: #1f2937;
  background: #1f2937;
}

@media (max-width: 768px) {
  .process-summary,
  .match-grid {
    grid-template-columns: 1fr;
  }

  .metric-main {
    align-items: flex-start;
    flex-direction: column;
  }

  .metric-desc,
  .metric-meta {
    margin-left: 0;
  }
}
</style>
