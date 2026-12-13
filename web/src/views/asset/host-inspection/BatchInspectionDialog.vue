<template>
  <el-dialog
    :model-value="modelValue"
    :title="isSiteMode ? '站点批量巡检' : '批量主机巡检'"
    width="min(560px, 94vw)"
    @close="emit('update:modelValue', false)"
  >
    <el-alert
      v-if="gatewayWarning"
      :title="gatewayWarning"
      type="warning"
      :closable="false"
      show-icon
      class="gateway-warning"
    />
    <el-form label-width="104px">
      <el-form-item label="巡检对象">
        <div v-if="isSiteMode && siteGateway" class="site-target-block">
          <div class="batch-target">站点「{{ siteGateway.name }}」 · 共 {{ targetHostCount }} 台主机</div>
          <div class="field-tip">
            接入主机 {{ memberHostCount }} 台<template v-if="hasSelfHost">{{ form.includeGatewaySelf ? ' + 网关本机 1 台' : '（不含网关本机）' }}</template><template v-else>（未关联网关本机）</template>
          </div>
          <el-checkbox v-if="hasSelfHost" v-model="form.includeGatewaySelf" class="include-self-checkbox">
            包含网关本机（{{ selfHostLabel }}）
          </el-checkbox>
        </div>
        <div v-else class="batch-target">已选择 {{ hosts.length }} 台主机</div>
      </el-form-item>
      <el-form-item label="巡检模板"><InspectionTemplateSelect v-model="form.templateId" /></el-form-item>
      <el-form-item label="巡检模式">
        <el-radio-group model-value="quick">
          <el-radio-button label="quick">快速巡检</el-radio-button>
          <el-radio-button label="live" disabled>实时巡检</el-radio-button>
        </el-radio-group>
        <div class="field-tip">批量巡检使用已有采集数据；需要刷新主机基础信息时，可发起单机实时巡检。</div>
      </el-form-item>
      <el-form-item label="统计周期">
        <el-radio-group v-model="form.metricWindow">
          <el-radio-button v-for="option in metricWindowOptions" :key="option.value" :label="option.value">
            {{ option.label }}
          </el-radio-button>
        </el-radio-group>
        <div v-if="!extendedWindowAvailable" class="field-tip">超过 10 台时统计周期最多支持最近 24 小时。</div>
        <div v-else class="field-tip">15 天 / 30 天依赖 Prometheus 实际保留周期。</div>
      </el-form-item>
      <el-form-item label="并发数">
        <el-input-number v-model="form.concurrency" :min="1" :max="20" />
        <div class="field-tip">批量巡检完成后可在进度页导出汇总报告。</div>
      </el-form-item>
      <el-form-item label="备注">
        <el-input v-model="form.remark" type="textarea" :rows="3" maxlength="200" show-word-limit />
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="emit('update:modelValue', false)">取消</el-button>
      <el-button type="primary" :loading="submitting" :disabled="targetHostCount === 0" @click="handleSubmit">
        开始巡检
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import type { SiteGatewayOption } from '@/api/agent'
import type { HostInspectionMetricWindow } from '@/api/hostInspection'
import { batchRunHostInspection } from '@/api/hostInspection'
import InspectionTemplateSelect from './components/InspectionTemplateSelect.vue'
import { createIdempotencyKey } from '@/utils/idempotency'

const props = withDefaults(defineProps<{
  modelValue: boolean
  hosts?: any[]
  siteGateway?: SiteGatewayOption | null
}>(), {
  hosts: () => [],
  siteGateway: null
})

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
  (e: 'created', batch: any): void
}>()

const submitting = ref(false)
const form = reactive({
  templateId: 0,
  includeGatewaySelf: true,
  metricWindow: '1h' as HostInspectionMetricWindow,
  concurrency: 5,
  remark: ''
})

const baseWindowOptions: Array<{ label: string; value: HostInspectionMetricWindow }> = [
  { label: '最近 1 小时', value: '1h' },
  { label: '最近 24 小时', value: '24h' }
]

const extendedWindowOptions: Array<{ label: string; value: HostInspectionMetricWindow }> = [
  { label: '最近 7 天', value: '7d' },
  { label: '最近 15 天', value: '15d' },
  { label: '最近 30 天', value: '30d' }
]

const isSiteMode = computed(() => Boolean(props.siteGateway?.id))
const hasSelfHost = computed(() => Boolean(props.siteGateway?.selfHostId))
const memberHostCount = computed(() => Math.max(0, Number(props.siteGateway?.hostCount || 0)))
const selfHostLabel = computed(() => {
  const gw = props.siteGateway
  if (!gw) return ''
  if (gw.selfHostName && gw.selfHostIp && gw.selfHostName !== gw.selfHostIp) {
    return `${gw.selfHostName} / ${gw.selfHostIp}`
  }
  return gw.selfHostName || gw.selfHostIp || `资产 #${gw.selfHostId}`
})
const targetHostCount = computed(() => {
  if (!isSiteMode.value) return props.hosts.length
  return memberHostCount.value + (hasSelfHost.value && form.includeGatewaySelf ? 1 : 0)
})
const gatewayWarning = computed(() => {
  const gw = props.siteGateway
  if (!gw) return ''
  if (!gw.enabled) {
    return `站点网关「${gw.name}」当前已停用，快速巡检将基于平台最近上报的快照数据继续执行。`
  }
  if (!gw.online) {
    return `站点网关「${gw.name}」当前离线或联系超时，快速巡检将基于平台最近上报的快照数据继续执行。`
  }
  return ''
})

const extendedWindowAvailable = computed(() => targetHostCount.value <= 10)
const metricWindowOptions = computed(() => (
  extendedWindowAvailable.value ? [...baseWindowOptions, ...extendedWindowOptions] : baseWindowOptions
))

const isExtendedWindow = (value: HostInspectionMetricWindow) => (
  value === '7d' || value === '15d' || value === '30d'
)

const handleSubmit = async () => {
  if (targetHostCount.value === 0) return
  submitting.value = true
  try {
    const payload = isSiteMode.value && props.siteGateway
      ? {
          siteGatewayIds: [props.siteGateway.id],
          includeGatewaySelf: form.includeGatewaySelf,
          mode: 'quick' as const,
          metricWindow: form.metricWindow,
          templateId: form.templateId,
          concurrency: form.concurrency,
          idempotencyKey: createIdempotencyKey('host-inspection-batch'),
          remark: form.remark
        }
      : {
          hostIds: props.hosts.map(item => item.id).filter(Boolean),
          mode: 'quick' as const,
          metricWindow: form.metricWindow,
          templateId: form.templateId,
          concurrency: form.concurrency,
          idempotencyKey: createIdempotencyKey('host-inspection-batch'),
          remark: form.remark
        }
    const res = await batchRunHostInspection(payload)
    if (Array.isArray(res?.warnings) && res.warnings.length > 0) {
      ElMessage.warning(res.warnings.join('；'))
    }
    ElMessage.success(`批量巡检已创建，接受 ${res.acceptedHostCount || 0} 台，跳过 ${res.skippedHostCount || 0} 台`)
    emit('created', res)
    emit('update:modelValue', false)
  } catch (error: any) {
    ElMessage.error(error.message || '创建批量巡检失败')
  } finally {
    submitting.value = false
  }
}

watch(() => props.modelValue, (visible) => {
  if (visible) {
    form.templateId = 0
    form.includeGatewaySelf = true
    form.metricWindow = '1h'
    form.concurrency = 5
    form.remark = props.siteGateway ? `站点巡检：${props.siteGateway.name}` : ''
  }
}, { immediate: true })

watch(targetHostCount, () => {
  if (!extendedWindowAvailable.value && isExtendedWindow(form.metricWindow)) {
    form.metricWindow = '1h'
  }
})
</script>

<style scoped>
.el-radio-group { flex-wrap: wrap; gap: 4px 0; }
.gateway-warning {
  margin-bottom: 16px;
}
.site-target-block {
  width: 100%;
}
.include-self-checkbox {
  margin-top: 6px;
}
.batch-target {
  font-weight: 600;
  color: #1f2937;
}

.field-tip {
  width: 100%;
  margin-top: 6px;
  color: #909399;
  font-size: 12px;
  line-height: 1.5;
}
</style>
