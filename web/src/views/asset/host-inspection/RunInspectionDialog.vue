<template>
  <el-dialog
    :model-value="modelValue"
    title="主机巡检"
    width="min(520px, 94vw)"
    class="inspection-run-dialog"
    @close="emit('update:modelValue', false)"
  >
    <el-form label-width="96px">
      <el-form-item label="巡检对象">
        <div class="target-host">
          <strong>{{ host?.name || '-' }}</strong>
          <span>{{ host?.ip || '' }}</span>
        </div>
      </el-form-item>
      <el-form-item label="巡检模板"><InspectionTemplateSelect v-model="form.templateId" /></el-form-item>
      <el-form-item label="巡检模式">
        <el-segmented v-model="form.mode" :options="modeOptions" />
        <p class="mode-help">{{ form.mode === 'live' ? '刷新主机基础信息后检查；库存和历史指标以各自采集时间为准。' : '优先使用已有采集数据，补采缺失或过期的进程快照。' }}</p>
      </el-form-item>
      <el-form-item label="统计周期">
        <el-radio-group v-model="form.metricWindow">
          <el-radio-button label="1h">最近 1 小时</el-radio-button>
          <el-radio-button label="24h">最近 24 小时</el-radio-button>
          <el-radio-button label="7d">最近 7 天</el-radio-button>
          <el-radio-button label="15d">最近 15 天</el-radio-button>
          <el-radio-button label="30d">最近 30 天</el-radio-button>
        </el-radio-group>
      </el-form-item>
      <el-form-item label="备注">
        <el-input v-model="form.remark" type="textarea" :rows="3" maxlength="200" show-word-limit />
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="emit('update:modelValue', false)">取消</el-button>
      <el-button type="primary" :loading="submitting" @click="handleSubmit">开始巡检</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import type { HostInspectionMetricWindow } from '@/api/hostInspection'
import { runHostInspection } from '@/api/hostInspection'
import InspectionTemplateSelect from './components/InspectionTemplateSelect.vue'
import { createIdempotencyKey } from '@/utils/idempotency'

const props = defineProps<{
  modelValue: boolean
  host?: any
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
  (e: 'created', report: any): void
}>()

const submitting = ref(false)
const form = reactive({
  templateId: 0,
  mode: 'live' as 'quick' | 'live',
  metricWindow: '1h' as HostInspectionMetricWindow,
  remark: ''
})

const modeOptions = [
  { label: '实时巡检', value: 'live' },
  { label: '快速巡检', value: 'quick' }
]

const handleSubmit = async () => {
  if (!props.host?.id) return
  submitting.value = true
  try {
    const res = await runHostInspection(props.host.id, {
      mode: form.mode,
      metricWindow: form.metricWindow,
      templateId: form.templateId,
      idempotencyKey: createIdempotencyKey('host-inspection'),
      remark: form.remark
    })
    ElMessage.success('巡检任务已创建')
    emit('created', res)
    emit('update:modelValue', false)
  } catch (error: any) {
    ElMessage.error(error.message || '创建巡检任务失败')
  } finally {
    submitting.value = false
  }
}

watch(() => props.modelValue, (visible) => {
  if (visible) {
    form.templateId = 0
    form.mode = 'live'
    form.metricWindow = '1h'
    form.remark = ''
  }
})
</script>

<style scoped>
.mode-help { margin: 8px 0 0; color: var(--el-text-color-secondary); font-size: 13px; line-height: 1.6; }
.el-radio-group { flex-wrap: wrap; gap: 4px 0; }
.target-host {
  display: flex;
  gap: 8px;
  align-items: center;
  color: #1f2937;
}

.target-host span {
  color: #6b7280;
}
</style>
