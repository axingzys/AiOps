<template>
  <el-dialog
    :model-value="modelValue"
    :title="dialogTitle"
    width="min(680px, calc(100vw - 32px))"
    class="email-report-dialog"
    append-to-body
    @close="handleClose"
  >
    <div class="target-strip">
      <div class="target-icon">
        <el-icon><Message /></el-icon>
      </div>
      <div class="target-main">
        <strong>{{ targetTitle }}</strong>
        <div class="target-meta">
          <span v-for="item in targetMetaItems" :key="item.label">{{ item.label }} {{ item.value }}</span>
        </div>
      </div>
      <el-button size="small" :loading="optionLoading" @click="loadOptions">
        <el-icon><Refresh /></el-icon>
        刷新
      </el-button>
    </div>

    <el-form ref="formRef" :model="form" :rules="rules" label-width="96px" class="email-form">
      <el-form-item label="邮件通道" prop="channelIds">
        <el-select
          v-model="form.channelIds"
          multiple
          filterable
          collapse-tags
          collapse-tags-tooltip
          placeholder="选择邮件通道"
          class="full-width"
          :loading="channelLoading"
        >
          <el-option
            v-for="channel in emailChannels"
            :key="channel.id"
            :label="channel.name"
            :value="channel.id"
          />
        </el-select>
      </el-form-item>

      <el-form-item label="已有接收人">
        <el-select
          v-model="form.receiverEmails"
          multiple
          filterable
          collapse-tags
          collapse-tags-tooltip
          placeholder="选择启用邮件的接收人"
          class="full-width"
          :loading="receiverLoading"
        >
          <el-option
            v-for="receiver in emailReceivers"
            :key="receiver.id"
            :label="receiverLabel(receiver)"
            :value="receiver.email"
          >
            <div class="receiver-option">
              <span>{{ receiver.name }}</span>
              <span>{{ receiver.email }}</span>
            </div>
          </el-option>
        </el-select>
      </el-form-item>

      <el-form-item label="直接邮箱">
        <el-input
          v-model="form.directEmails"
          type="textarea"
          :rows="2"
          placeholder="ops@example.com, dba@example.com"
        />
      </el-form-item>

      <el-form-item label="附件格式" prop="format">
        <el-segmented v-model="form.format" :options="formatOptions" />
      </el-form-item>

      <el-form-item v-if="targetType === 'batch'" label="报告内容">
        <el-select v-model="form.reportScope" class="full-width">
          <el-option label="汇总报告" value="batch_summary" />
          <el-option label="单机详细报告 ZIP" value="single_reports_zip" />
          <el-option label="全部报告 ZIP" value="batch_summary_and_single_reports_zip" />
        </el-select>
      </el-form-item>

      <el-form-item label="主题" prop="subject">
        <el-input v-model.trim="form.subject" maxlength="160" show-word-limit />
      </el-form-item>

      <el-form-item label="正文">
        <el-input v-model="form.body" type="textarea" :rows="4" maxlength="1000" show-word-limit />
      </el-form-item>
    </el-form>

    <template #footer>
      <el-button @click="handleClose">取消</el-button>
      <el-button type="primary" :loading="submitting" @click="handleSubmit">
        <el-icon><Promotion /></el-icon>
        发送
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import type { FormInstance, FormRules } from 'element-plus'
import { ElMessage } from 'element-plus'
import { Message, Promotion, Refresh } from '@element-plus/icons-vue'
import {
  getAlertChannels,
  getAlertReceivers,
  type AlertChannel,
  type AlertReceiver
} from '@/api/alert-config'
import {
  emailHostInspectionBatch,
  emailHostInspectionReport,
  type HostInspectionEmailRequest,
  type HostInspectionEmailReportScope,
  type HostInspectionExportFormat
} from '@/api/hostInspection'

type TargetType = 'report' | 'batch'

interface TargetMeta {
  reportNo?: string
  batchNo?: string
  hostIp?: string
  hostName?: string
  status?: string
}

interface EmailChannelOption {
  id: number
  name: string
}

interface EmailReceiverOption {
  id: number
  name: string
  email: string
}

interface EmailForm {
  channelIds: number[]
  receiverEmails: string[]
  directEmails: string
  format: HostInspectionExportFormat
  reportScope: HostInspectionEmailReportScope
  subject: string
  body: string
}

const props = defineProps<{
  modelValue: boolean
  targetType: TargetType
  targetId?: number
  targetMeta?: TargetMeta | null
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
  (e: 'sent'): void
}>()

const formRef = ref<FormInstance>()
const channels = ref<AlertChannel[]>([])
const receivers = ref<AlertReceiver[]>([])
const channelLoading = ref(false)
const receiverLoading = ref(false)
const submitting = ref(false)

const form = reactive<EmailForm>({
  channelIds: [],
  receiverEmails: [],
  directEmails: '',
  format: 'docx',
  reportScope: 'batch_summary',
  subject: '',
  body: ''
})

const formatOptions = [
  { label: 'PDF', value: 'pdf' },
  { label: 'DOCX', value: 'docx' },
  { label: 'XLSX', value: 'xlsx' }
]

const rules: FormRules<EmailForm> = {
  channelIds: [{ required: true, type: 'array', min: 1, message: '请选择邮件通道', trigger: 'change' }],
  format: [{ required: true, message: '请选择附件格式', trigger: 'change' }],
  subject: [{ required: true, message: '请输入邮件主题', trigger: 'blur' }]
}

const optionLoading = computed(() => channelLoading.value || receiverLoading.value)
const dialogTitle = computed(() => (props.targetType === 'batch' ? '发送批量巡检报告' : '发送主机巡检报告'))
const targetTitle = computed(() => {
  if (props.targetType === 'batch') {
    return props.targetMeta?.batchNo || `批次 #${props.targetId || '-'}`
  }
  return props.targetMeta?.reportNo || `报告 #${props.targetId || '-'}`
})

const targetMetaItems = computed(() => {
  const meta = props.targetMeta || {}
  const items: Array<{ label: string; value: string }> = []
  if (meta.hostName || meta.hostIp) {
    items.push({ label: '主机', value: [meta.hostName, meta.hostIp].filter(Boolean).join(' / ') })
  }
  if (meta.batchNo && props.targetType === 'report') {
    items.push({ label: '批次', value: meta.batchNo })
  }
  if (meta.status) {
    items.push({ label: '状态', value: meta.status })
  }
  return items
})

const emailChannels = computed<EmailChannelOption[]>(() => channels.value
  .filter(item => item.enabled && item.channelType === 'email' && Number.isInteger(item.id))
  .map(item => ({ id: item.id as number, name: item.name })))

const emailReceivers = computed<EmailReceiverOption[]>(() => receivers.value
  .filter(item => item.enableEmail && Boolean(item.email?.trim()) && Number.isInteger(item.id))
  .map(item => ({
    id: item.id as number,
    name: item.name,
    email: item.email?.trim() || ''
  })))

const defaultSubject = () => {
  const meta = props.targetMeta || {}
  if (props.targetType === 'batch') {
    return `opscenter 主机巡检报告 - ${meta.batchNo || props.targetId || '-'}`
  }
  const host = meta.hostIp || meta.hostName || `报告 #${props.targetId || '-'}`
  return `opscenter 主机巡检报告 - ${host} - ${meta.reportNo || props.targetId || '-'}`
}

const defaultBody = () => {
  const meta = props.targetMeta || {}
  if (props.targetType === 'batch') {
    return `请查收批量巡检 ${meta.batchNo || props.targetId || '-'} 的报告附件。`
  }
  const host = [meta.hostName, meta.hostIp].filter(Boolean).join(' / ') || `报告 #${props.targetId || '-'}`
  return `请查收主机 ${host} 的巡检报告附件。`
}

const receiverLabel = (receiver: EmailReceiverOption) => `${receiver.name} <${receiver.email}>`

const extractList = <T>(value: unknown): T[] => {
  if (Array.isArray(value)) return value as T[]
  return ((value as { list?: T[] })?.list || [])
}

const loadChannels = async () => {
  channelLoading.value = true
  try {
    const res = await getAlertChannels()
    channels.value = extractList<AlertChannel>(res)
  } catch (error: unknown) {
    const message = error instanceof Error ? error.message : '获取邮件通道失败'
    ElMessage.error(message)
  } finally {
    channelLoading.value = false
  }
}

const loadReceivers = async () => {
  receiverLoading.value = true
  try {
    const res = await getAlertReceivers()
    receivers.value = extractList<AlertReceiver>(res)
  } catch (error: unknown) {
    const message = error instanceof Error ? error.message : '获取接收人失败'
    ElMessage.error(message)
  } finally {
    receiverLoading.value = false
  }
}

const loadOptions = async () => {
  await Promise.all([loadChannels(), loadReceivers()])
}

const resetForm = () => {
  form.channelIds = []
  form.receiverEmails = []
  form.directEmails = ''
  form.format = 'docx'
  form.reportScope = 'batch_summary'
  form.subject = defaultSubject()
  form.body = defaultBody()
  formRef.value?.clearValidate()
}

const parseDirectEmails = () => form.directEmails
  .split(/[,\n;，；\s]+/)
  .map(item => item.trim())
  .filter(Boolean)

const isValidEmail = (email: string) => /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)

const normalizeEmails = (emails: string[]) => {
  const result: string[] = []
  const seen = new Set<string>()
  for (const email of emails) {
    const trimmed = email.trim()
    const key = trimmed.toLowerCase()
    if (trimmed && !seen.has(key)) {
      seen.add(key)
      result.push(trimmed)
    }
  }
  return result
}

const buildPayload = (): HostInspectionEmailRequest | null => {
  const directEmails = parseDirectEmails()
  const invalidEmails = directEmails.filter(email => !isValidEmail(email))
  if (invalidEmails.length > 0) {
    ElMessage.warning(`邮箱格式无效：${invalidEmails.join('、')}`)
    return null
  }

  const receiverEmails = normalizeEmails([...form.receiverEmails, ...directEmails])
  if (form.channelIds.length === 0) {
    ElMessage.warning('请选择邮件通道')
    return null
  }

  return {
    channelIds: [...form.channelIds],
    receiverEmails,
    format: form.format,
    ...(props.targetType === 'batch' ? { reportScope: form.reportScope } : {}),
    subject: form.subject,
    body: form.body
  }
}

const handleSubmit = async () => {
  if (!props.targetId) {
    ElMessage.warning('缺少报告目标')
    return
  }

  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) return

  const payload = buildPayload()
  if (!payload) return

  submitting.value = true
  try {
    if (props.targetType === 'batch') {
      await emailHostInspectionBatch(props.targetId, payload)
    } else {
      await emailHostInspectionReport(props.targetId, payload)
    }
    ElMessage.success('邮件发送任务已提交')
    emit('sent')
    emit('update:modelValue', false)
  } catch (error: unknown) {
    const message = error instanceof Error ? error.message : '发送邮件失败'
    ElMessage.error(message)
  } finally {
    submitting.value = false
  }
}

const handleClose = () => {
  emit('update:modelValue', false)
}

watch(() => props.modelValue, (visible) => {
  if (visible) {
    resetForm()
    loadOptions()
  }
})
</script>

<style scoped>
:global(.email-report-dialog) {
  border-radius: 10px;
}

:global(.email-report-dialog .el-dialog__body) {
  padding: 16px 20px 8px;
}

:global(.email-report-dialog .el-dialog__footer) {
  padding: 12px 20px 18px;
  border-top: 1px solid #ebeef5;
}

.target-strip {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 16px;
  padding: 10px 12px;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  background: #fafbfc;
}

.target-icon {
  display: flex;
  width: 34px;
  height: 34px;
  flex-shrink: 0;
  align-items: center;
  justify-content: center;
  border-radius: 8px;
  background: #eef5ff;
  color: #409eff;
}

.target-main {
  flex: 1;
  min-width: 0;
}

.target-main strong {
  display: block;
  overflow: hidden;
  color: #1f2937;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.target-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 12px;
  margin-top: 4px;
  color: #6b7280;
  font-size: 12px;
}

.email-form {
  padding-right: 4px;
}

.full-width {
  width: 100%;
}

.receiver-option {
  display: flex;
  justify-content: space-between;
  gap: 16px;
}

.receiver-option span:last-child {
  color: #909399;
  font-size: 12px;
}

@media (max-width: 768px) {
  .target-strip {
    align-items: flex-start;
    flex-wrap: wrap;
  }

  .email-form :deep(.el-form-item) {
    display: block;
  }

  .email-form :deep(.el-form-item__label) {
    justify-content: flex-start;
    width: auto !important;
  }

  .email-form :deep(.el-form-item__content) {
    margin-left: 0 !important;
  }
}
</style>
