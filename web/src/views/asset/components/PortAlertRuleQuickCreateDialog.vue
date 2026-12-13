<template>
  <el-dialog
    :model-value="visible"
    width="min(720px, calc(100vw - 32px))"
    class="port-alert-quick-create"
    @update:model-value="handleVisibleChange"
    @closed="handleClosed"
  >
    <template #header>
      <div class="quick-create-header">
        <div>
          <div class="quick-create-title">监控此端口</div>
          <div class="quick-create-subtitle">{{ dialogSubtitle }}</div>
        </div>
        <el-tag v-if="isExistingRule" type="info" effect="plain">已存在</el-tag>
      </div>
    </template>

    <div v-loading="loading || existingRulesLoading" class="quick-create-body">
      <div class="port-summary">
        <div class="summary-item">
          <span class="summary-label">协议</span>
          <span class="summary-value">{{ currentProtocol }}</span>
        </div>
        <div class="summary-item">
          <span class="summary-label">地址</span>
          <span class="summary-value">{{ currentAddress || '-' }}</span>
        </div>
        <div class="summary-item">
          <span class="summary-label">端口</span>
          <span class="summary-value">{{ currentPortNumber || '-' }}</span>
        </div>
        <div class="summary-item">
          <span class="summary-label">应用/进程</span>
          <span class="summary-value">{{ currentProcessName }}</span>
        </div>
        <div class="summary-item summary-command">
          <span class="summary-label">命令</span>
          <span class="summary-value command-value">{{ maskedCommand || '-' }}</span>
        </div>
      </div>

      <el-alert
        class="mode-hint"
        type="info"
        show-icon
        :closable="false"
        title="默认按协议和端口监控，任意地址上存在该监听端口即视为正常。"
      />

      <el-form label-position="top" class="match-form">
        <div class="match-grid">
          <el-form-item label="匹配方式">
            <el-radio-group v-model="addressMode">
              <el-radio-button label="any">任意地址上的该端口</el-radio-button>
              <el-radio-button label="exact">仅当前监听地址</el-radio-button>
            </el-radio-group>
          </el-form-item>
          <el-form-item label="匹配目标">
            <el-input :model-value="watchTargetText" readonly />
          </el-form-item>
          <el-form-item label="Watch ID">
            <el-input :model-value="watchPreview.watchId" readonly />
          </el-form-item>
        </div>
      </el-form>

      <div class="metric-row" :class="{ 'row-disabled': isExistingRule }">
        <div class="metric-main">
          <div>
            <div class="metric-title">{{ portAlertRuleOption.label }}</div>
            <div class="metric-desc">{{ portAlertRuleOption.description }}</div>
          </div>
          <div class="metric-tags">
            <el-tag size="small" effect="plain">严重</el-tag>
            <el-tag v-if="isExistingRule" type="info" size="small" effect="plain">已存在</el-tag>
          </div>
        </div>
        <div class="metric-meta">
          <span>指标 {{ portAlertRuleOption.metric }}</span>
          <span>阈值 至少 {{ portAlertRuleOption.threshold }} 个监听</span>
          <span>窗口 {{ formatWindow(portAlertRuleOption.windowSeconds) }}</span>
          <span>恢复 {{ portAlertRuleOption.recoverCount }} 次</span>
        </div>
      </div>
    </div>

    <template #footer>
      <div class="quick-create-footer">
        <el-button @click="handleVisibleChange(false)">关闭</el-button>
        <el-button
          type="primary"
          class="black-button"
          :loading="creating"
          :disabled="createDisabled"
          @click="createRule"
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
import { hostDisplayTarget, maskSensitiveCommand } from './processAlertRuleQuickCreate'
import {
  buildPortAlertRulePayload,
  buildPortWatchConfig,
  normalizeListenAddress,
  normalizePortNumber,
  normalizePortProtocol,
  portAlertRuleOption,
  portCommand,
  portDisplayName,
  portEndpointText,
  ruleMatchesPortWatch
} from './portAlertRuleQuickCreate'
import type {
  PortAddressMode,
  PortAlertHostContext,
  PortAlertRow
} from './portAlertRuleQuickCreate'

const props = defineProps<{
  visible: boolean
  host: PortAlertHostContext
  port?: PortAlertRow | null
  loading?: boolean
}>()

const emit = defineEmits<{
  (event: 'update:visible', value: boolean): void
  (event: 'created', count: number): void
}>()

const addressMode = ref<PortAddressMode>('any')
const creating = ref(false)
const existingRulesLoading = ref(false)
const existingRules = ref<HostAlertRule[]>([])

const currentPort = computed<PortAlertRow>(() => props.port || {})
const currentProtocol = computed(() => normalizePortProtocol(currentPort.value.protocol).toUpperCase())
const currentAddress = computed(() => normalizeListenAddress(currentPort.value))
const currentPortNumber = computed(() => normalizePortNumber(currentPort.value.port))
const currentProcessName = computed(() => portDisplayName(currentPort.value))
const hostTarget = computed(() => hostDisplayTarget(props.host))
const dialogSubtitle = computed(() => `${hostTarget.value} · ${portEndpointText(currentPort.value, addressMode.value)}`)
const maskedCommand = computed(() => maskSensitiveCommand(portCommand(currentPort.value)))
const watchPreview = computed(() => buildPortWatchConfig(props.host, currentPort.value, { addressMode: addressMode.value }))
const watchTargetText = computed(() => portEndpointText(currentPort.value, addressMode.value))
const validPort = computed(() => currentPortNumber.value > 0)

const isExistingRule = computed(() => {
  return existingRules.value.some((rule) => {
    return ruleMatchesPortWatch(rule, props.host.id, watchPreview.value.watchId)
  })
})

const createDisabled = computed(() => {
  return Boolean(props.loading) || existingRulesLoading.value || creating.value || !validPort.value || isExistingRule.value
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
  addressMode.value = 'any'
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

const createRule = async () => {
  if (!validPort.value || isExistingRule.value) return

  creating.value = true
  try {
    const payload = buildPortAlertRulePayload(props.host, currentPort.value, { addressMode: addressMode.value })
    await createHostAlertRule(payload)
    ElMessage.success('已创建 1 条端口告警规则，将在 Agent 下一次上报后生效')
    emit('created', 1)
    await refreshExistingRules()
    handleVisibleChange(false)
  } catch (error: any) {
    ElMessage.error(error.message || '创建端口告警规则失败')
  } finally {
    creating.value = false
  }
}

const formatWindow = (seconds?: number) => {
  const value = Number(seconds || 0)
  if (!value) return '-'
  if (value % 60 === 0) return `${value / 60}分钟`
  return `${value}秒`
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
  min-height: 300px;
}

.port-summary {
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
  min-width: 0;
  font-size: 13px;
  font-weight: 600;
  color: #111827;
  line-height: 1.4;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.command-value {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  font-weight: 500;
  white-space: normal;
  word-break: break-all;
}

.mode-hint {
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
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}

.match-grid :deep(.el-form-item:first-child) {
  grid-column: 1 / -1;
}

.match-form :deep(.el-form-item) {
  margin-bottom: 0;
}

.match-form :deep(.el-form-item__label) {
  margin-bottom: 4px;
  color: #4b5563;
  font-size: 12px;
}

.metric-row {
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 12px;
  background: #fff;
}

.row-disabled {
  background: #fafafa;
}

.metric-main {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.metric-title {
  font-size: 14px;
  font-weight: 700;
  color: #111827;
}

.metric-desc {
  margin-top: 5px;
  font-size: 12px;
  color: #4b5563;
  line-height: 1.5;
}

.metric-tags {
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  gap: 6px;
}

.metric-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 10px;
}

.metric-meta span {
  border-radius: 6px;
  padding: 3px 7px;
  background: #f3f4f6;
  font-size: 12px;
  color: #374151;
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
  .quick-create-header {
    align-items: flex-start;
    flex-direction: column;
  }

  .port-summary,
  .match-grid {
    grid-template-columns: 1fr;
  }

  .metric-main {
    align-items: flex-start;
    flex-direction: column;
  }
}
</style>
