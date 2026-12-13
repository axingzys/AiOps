<template>
  <el-dialog
    :model-value="modelValue"
    :title="isEdit ? '编辑定时巡检' : '新建定时巡检'"
    width="min(720px, calc(100vw - 32px))"
    class="schedule-dialog"
    @close="handleClose"
  >
    <el-form ref="formRef" :model="form" :rules="rules" label-width="108px">
      <h3 class="section-heading">巡检对象与规则</h3>
      <el-form-item label="名称" prop="name">
        <el-input v-model.trim="form.name" maxlength="120" show-word-limit placeholder="请输入任务名称" />
      </el-form-item>

      <el-form-item label="启用状态">
        <el-switch v-model="form.enabled" active-text="启用" inactive-text="停用" />
      </el-form-item>

      <el-form-item label="对象方式">
        <el-radio-group v-model="form.targetType">
          <el-radio-button label="selected_hosts">指定主机</el-radio-button>
          <el-radio-button label="site_gateways">按站点网关</el-radio-button>
        </el-radio-group>
      </el-form-item>

      <el-form-item v-if="form.targetType === 'selected_hosts'" label="巡检对象" prop="hostIds">
        <div class="host-select-toolbar">
          <div class="host-select-summary">
            已选择 {{ selectedHostCount }} / {{ hostTotalCount }} 台
          </div>
          <div class="host-select-actions">
            <el-button
              size="small"
              type="primary"
              link
              :loading="hostLoading"
              :disabled="hostTotalCount === 0 || allHostsSelected"
              @click="selectAllHosts"
            >
              全选主机
            </el-button>
            <el-button
              size="small"
              link
              :disabled="form.hostIds.length === 0"
              @click="clearSelectedHosts"
            >
              清空
            </el-button>
          </div>
        </div>
        <el-select
          v-model="form.hostIds"
          filterable
          multiple
          collapse-tags
          collapse-tags-tooltip
          :max-collapse-tags="3"
          placeholder="搜索主机名/IP"
          class="full-width"
          :loading="hostLoading"
          @visible-change="handleHostSelectVisible"
        >
          <el-option
            v-for="host in hostOptions"
            :key="host.id"
            :label="hostOptionLabel(host)"
            :value="host.id"
          >
            <div class="host-option">
              <strong>{{ host.name }}</strong>
              <span>{{ host.ip || '-' }}</span>
            </div>
          </el-option>
        </el-select>
        <div class="field-tip selected-host-tip">指定主机保存为固定列表；后续新增主机不会自动加入。</div>
      </el-form-item>

      <el-form-item v-else label="巡检站点" prop="siteGatewayIds">
        <el-select
          v-model="form.siteGatewayIds"
          filterable
          multiple
          collapse-tags
          collapse-tags-tooltip
          :max-collapse-tags="3"
          placeholder="请选择站点网关"
          class="full-width"
          :loading="siteGatewayLoading"
          @visible-change="handleSiteGatewaySelectVisible"
        >
          <el-option
            v-for="gw in siteGatewayOptions"
            :key="gw.id"
            :label="gw.name"
            :value="gw.id"
          >
            <div class="gateway-option">
              <div class="gateway-option-main">
                <strong>{{ gw.name }}</strong>
                <el-tag size="small" :type="siteGatewayStatusTagType(gw)">
                  {{ siteGatewayStatusText(gw) }}
                </el-tag>
              </div>
              <span class="gateway-option-meta">
                接入 {{ gw.hostCount }} 台{{ gw.selfHostId ? ' · 含本机' : '' }}
              </span>
            </div>
          </el-option>
        </el-select>
        <div class="site-scope-controls">
          <el-checkbox v-model="form.includeGatewaySelf">包含网关本机</el-checkbox>
          <span class="site-scope-count">
            当前覆盖 {{ form.siteGatewayIds.length }} 个站点，共 {{ siteGatewayHostCount }} 台主机
          </span>
        </div>
        <div class="field-tip">按站点网关保存为动态范围；每次执行时自动包含该站点当前接入主机，后续新增接入主机自动纳入巡检。</div>
        <el-alert
          v-if="offlineSiteGateways.length > 0"
          :title="offlineSiteGatewayWarning"
          type="warning"
          :closable="false"
          show-icon
          class="site-gateway-alert"
        />
      </el-form-item>

      <el-form-item label="巡检模板"><InspectionTemplateSelect v-model="form.templateId" @update:model-value="form.categories = []" /></el-form-item>
      <el-form-item label="巡检模式">
        <el-radio-group model-value="quick">
          <el-radio-button label="quick">快速巡检</el-radio-button>
        </el-radio-group>
      </el-form-item>

      <el-form-item label="统计周期" prop="metricWindow">
        <el-radio-group v-model="form.metricWindow">
          <el-radio-button
            v-for="option in metricWindowOptions"
            :key="option.value"
            :label="option.value"
            :disabled="option.extended && !extendedWindowAvailable"
          >
            {{ option.label }}
          </el-radio-button>
        </el-radio-group>
        <div v-if="!extendedWindowAvailable" class="field-tip field-tip-warning">超过 10 台时统计周期最多支持最近 24 小时。</div>
      </el-form-item>

      <el-form-item label="并发数" prop="concurrency">
        <el-input-number v-model="form.concurrency" :min="1" :max="20" />
      </el-form-item>

      <h3 class="section-heading">执行时间</h3>
      <el-form-item label="调度类型" prop="scheduleType">
        <el-radio-group v-model="form.scheduleType">
          <el-radio-button label="daily">每日</el-radio-button>
          <el-radio-button label="weekly">每周</el-radio-button>
          <el-radio-button label="cron">Cron</el-radio-button>
        </el-radio-group>
      </el-form-item>

      <el-form-item v-if="form.scheduleType !== 'cron'" label="执行时间" prop="scheduleTime">
        <el-time-picker
          v-model="form.scheduleTime"
          format="HH:mm"
          value-format="HH:mm"
          placeholder="选择时间"
          class="time-picker"
        />
      </el-form-item>

      <el-form-item v-if="form.scheduleType === 'weekly'" label="执行日" prop="weekdays">
        <el-checkbox-group v-model="form.weekdays">
          <el-checkbox-button v-for="day in weekdayOptions" :key="day.value" :label="day.value">
            {{ day.label }}
          </el-checkbox-button>
        </el-checkbox-group>
      </el-form-item>

      <el-form-item v-if="form.scheduleType === 'cron'" label="Cron" prop="cronExpr">
        <el-input v-model.trim="form.cronExpr" placeholder="例如 0 2 * * *" />
        <div class="field-tip">填写五段 Cron 表达式。</div>
      </el-form-item>

      <el-form-item label="时区" prop="timezone">
        <el-input v-model.trim="form.timezone" placeholder="Asia/Shanghai" />
      </el-form-item>

      <el-collapse v-model="notificationSections" class="notification-settings"><el-collapse-item name="notifications" :title="`通知与报告 · ${form.notifyEnabled || form.notifyEmailReportEnabled ? '已开启' : '未开启'}`">
      <p class="notification-help">每次执行保存当时的通知设置，可在批量任务中查看发送记录、单独重试失败通知。</p>
      <el-form-item label="通知">
        <el-switch v-model="form.notifyEnabled" active-text="开启" inactive-text="关闭" />
      </el-form-item>

      <el-form-item v-if="form.notifyEnabled || form.notifyEmailReportEnabled" label="通知通道" prop="notifyChannelIds">
        <el-select
          v-model="form.notifyChannelIds"
          multiple
          filterable
          collapse-tags
          collapse-tags-tooltip
          placeholder="请选择通知通道"
          class="full-width"
          :loading="channelLoading"
          @visible-change="handleChannelSelectVisible"
        >
          <el-option
            v-for="channel in enabledChannels"
            :key="channel.id"
            :label="channel.name"
            :value="channel.id"
          >
            <span>{{ channel.name }}</span>
            <span class="channel-type">{{ channel.channelType }}</span>
          </el-option>
        </el-select>
        <div class="field-tip">自动邮件报告开启时必须选择启用的邮件通道；普通通知不选择时发送到全部启用通道。</div>
      </el-form-item>

      <template v-if="form.notifyEnabled">
        <el-form-item label="通知状态" prop="notifyStatuses">
          <el-checkbox-group v-model="form.notifyStatuses">
            <el-checkbox-button v-for="status in notifyStatusOptions" :key="status.value" :label="status.value">
              {{ status.label }}
            </el-checkbox-button>
          </el-checkbox-group>
        </el-form-item>

        <el-form-item label="邮件附件">
          <div class="attachment-row">
            <el-switch v-model="form.notifyEmailAttachmentEnabled" active-text="附加" inactive-text="不附加" />
            <el-segmented
              v-if="form.notifyEmailAttachmentEnabled"
              v-model="form.notifyEmailAttachmentFormat"
              :options="attachmentFormatOptions"
            />
          </div>
        </el-form-item>
      </template>

      <el-form-item label="自动邮件报告" prop="notifyEmailReportStatuses">
        <div class="auto-email-report">
          <el-switch v-model="form.notifyEmailReportEnabled" active-text="开启" inactive-text="关闭" />
          <template v-if="form.notifyEmailReportEnabled">
            <el-checkbox-group v-model="form.notifyEmailReportStatuses">
              <el-checkbox-button v-for="status in emailReportStatusOptions" :key="status.value" :label="status.value">
                {{ status.label }}
              </el-checkbox-button>
            </el-checkbox-group>
            <el-select v-model="form.notifyEmailReportScope" class="report-scope-select">
              <el-option label="仅批量汇总报告" value="batch_summary" />
              <el-option label="仅单机报告 ZIP" value="single_reports_zip" />
              <el-option label="批量汇总 + 单机报告 ZIP" value="batch_summary_and_single_reports_zip" />
            </el-select>
          </template>
        </div>
      </el-form-item>

      <template v-if="form.notifyEmailReportEnabled">
        <el-form-item label="已有接收人" prop="notifyEmailReceiverEmails">
          <el-select
            v-model="form.notifyEmailReceiverEmails"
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

        <el-form-item label="直接邮箱" prop="notifyEmailReceiverEmails">
          <el-input
            v-model="form.notifyEmailDirectEmails"
            type="textarea"
            :rows="2"
            placeholder="ops@example.com, dba@example.com"
          />
        </el-form-item>
      </template>

      </el-collapse-item></el-collapse>
      <el-form-item label="备注">
        <el-input v-model="form.remark" type="textarea" :rows="2" maxlength="200" show-word-limit />
      </el-form-item>
    </el-form>

    <template #footer>
      <el-button @click="handleClose">取消</el-button>
      <el-button type="primary" :loading="submitting" @click="handleSubmit">
        保存
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import InspectionTemplateSelect from './components/InspectionTemplateSelect.vue'
import type { FormInstance, FormRules } from 'element-plus'
import { ElMessage } from 'element-plus'
import {
  getAlertChannels,
  getAlertReceivers,
  type AlertChannel,
  type AlertReceiver
} from '@/api/alert-config'
import { listSiteGatewayOptions, type SiteGatewayOption } from '@/api/agent'
import { getHostList } from '@/api/host'
import {
  createHostInspectionSchedule,
  updateHostInspectionSchedule,
  type HostInspectionEmailReportScope,
  type HostInspectionExportFormat,
  type HostInspectionMetricWindow,
  type HostInspectionScheduleRequest,
  type HostInspectionScheduleStatus,
  type HostInspectionScheduleTargetType,
  type HostInspectionScheduleType,
  type HostInspectionScheduleVO
} from '@/api/hostInspection'

interface HostOption {
  id: number
  name: string
  ip?: string
  privateIp?: string
  publicIp?: string
}

interface HostListResponse {
  list?: Record<string, unknown>[]
  total?: number
}

interface EmailReceiverOption {
  id: number
  name: string
  email: string
}

interface ScheduleForm {
  templateId: number
  categories: string[]
  name: string
  enabled: boolean
  targetType: HostInspectionScheduleTargetType
  hostIds: number[]
  siteGatewayIds: number[]
  includeGatewaySelf: boolean
  metricWindow: HostInspectionMetricWindow
  concurrency: number
  scheduleType: HostInspectionScheduleType
  scheduleTime: string
  weekdays: number[]
  cronExpr: string
  timezone: string
  notifyEnabled: boolean
  notifyChannelIds: number[]
  notifyStatuses: HostInspectionScheduleStatus[]
  notifyEmailAttachmentEnabled: boolean
  notifyEmailAttachmentFormat: HostInspectionExportFormat
  notifyEmailReportEnabled: boolean
  notifyEmailReportStatuses: HostInspectionScheduleStatus[]
  notifyEmailReportScope: HostInspectionEmailReportScope
  notifyEmailReceiverEmails: string[]
  notifyEmailDirectEmails: string
  remark: string
}

const props = defineProps<{
  modelValue: boolean
  schedule?: HostInspectionScheduleVO | null
  initialSiteGateway?: SiteGatewayOption | null
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
  (e: 'saved'): void
}>()

const formRef = ref<FormInstance>()
const notificationSections = ref<string[]>([])
const submitting = ref(false)
const hostLoading = ref(false)
const siteGatewayLoading = ref(false)
const channelLoading = ref(false)
const receiverLoading = ref(false)
const hostOptions = ref<HostOption[]>([])
const siteGatewayOptions = ref<SiteGatewayOption[]>([])
const hostTotal = ref(0)
const channels = ref<AlertChannel[]>([])
const receivers = ref<AlertReceiver[]>([])

let hostLoadingPromise: Promise<void> | null = null
const HOST_PAGE_SIZE = 500

const form = reactive<ScheduleForm>({
  templateId: 0,
  categories: [],
  name: '',
  enabled: true,
  targetType: 'selected_hosts',
  hostIds: [],
  siteGatewayIds: [],
  includeGatewaySelf: true,
  metricWindow: '24h',
  concurrency: 5,
  scheduleType: 'daily',
  scheduleTime: '02:00',
  weekdays: [1],
  cronExpr: '',
  timezone: 'Asia/Shanghai',
  notifyEnabled: true,
  notifyChannelIds: [],
  notifyStatuses: ['success', 'partial_failed', 'failed', 'timeout'],
  notifyEmailAttachmentEnabled: true,
  notifyEmailAttachmentFormat: 'docx',
  notifyEmailReportEnabled: false,
  notifyEmailReportStatuses: ['success'],
  notifyEmailReportScope: 'batch_summary_and_single_reports_zip',
  notifyEmailReceiverEmails: [],
  notifyEmailDirectEmails: '',
  remark: ''
})

const metricWindowOptions: Array<{ label: string; value: HostInspectionMetricWindow; extended?: boolean }> = [
  { label: '最近 1 小时', value: '1h' },
  { label: '最近 24 小时', value: '24h' },
  { label: '最近 7 天', value: '7d', extended: true },
  { label: '最近 15 天', value: '15d', extended: true },
  { label: '最近 30 天', value: '30d', extended: true }
]

const weekdayOptions = [
  { label: '周一', value: 1 },
  { label: '周二', value: 2 },
  { label: '周三', value: 3 },
  { label: '周四', value: 4 },
  { label: '周五', value: 5 },
  { label: '周六', value: 6 },
  { label: '周日', value: 0 }
]

const notifyStatusOptions: Array<{ label: string; value: HostInspectionScheduleStatus }> = [
  { label: '成功', value: 'success' },
  { label: '部分失败', value: 'partial_failed' },
  { label: '失败', value: 'failed' },
  { label: '超时', value: 'timeout' }
]

const attachmentFormatOptions: Array<{ label: string; value: HostInspectionExportFormat }> = [
  { label: 'PDF', value: 'pdf' },
  { label: 'DOCX', value: 'docx' },
  { label: 'XLSX', value: 'xlsx' }
]

const emailReportStatusOptions: Array<{ label: string; value: HostInspectionScheduleStatus }> = [
  { label: '成功', value: 'success' },
  { label: '部分失败', value: 'partial_failed' },
  { label: '失败', value: 'failed' },
  { label: '超时', value: 'timeout' },
  { label: '已取消', value: 'canceled' }
]

const isEdit = computed(() => Boolean(props.schedule?.id))
const selectedSiteGateways = computed(() => (
  siteGatewayOptions.value.filter(item => form.siteGatewayIds.includes(item.id))
))
const siteGatewayHostCount = computed(() => {
  if (selectedSiteGateways.value.length > 0) {
    return selectedSiteGateways.value.reduce((total, gw) => (
      total + Math.max(0, Number(gw.hostCount || 0)) + (form.includeGatewaySelf && gw.selfHostId ? 1 : 0)
    ), 0)
  }
  if (isEdit.value && props.schedule?.targetType === 'site_gateways' && form.siteGatewayIds.length > 0) {
    return props.schedule.hostCount || 0
  }
  return 0
})
const effectiveHostCount = computed(() => (
  form.targetType === 'site_gateways' ? siteGatewayHostCount.value : form.hostIds.length
))
const extendedWindowAvailable = computed(() => effectiveHostCount.value <= 10)
const offlineSiteGateways = computed(() => selectedSiteGateways.value.filter(gw => !gw.enabled || !gw.online))
const offlineSiteGatewayWarning = computed(() => {
  const names = offlineSiteGateways.value.map(item => item.name).join('、')
  return `站点网关「${names}」当前离线或已停用，保存后仍会按计划执行，并基于平台最近上报快照生成巡检报告。`
})
const enabledChannels = computed(() => channels.value.filter(item => item.enabled && item.id))
const emailReceivers = computed<EmailReceiverOption[]>(() => receivers.value
  .filter(item => item.enableEmail && Boolean(item.email?.trim()) && Number.isInteger(item.id))
  .map(item => ({
    id: item.id as number,
    name: item.name,
    email: item.email?.trim() || ''
  })))
const selectedHostCount = computed(() => form.hostIds.length)
const hostTotalCount = computed(() => hostTotal.value || hostOptions.value.length)
const availableHostIds = computed(() => hostOptions.value.map(host => host.id).filter(id => Number.isInteger(id) && id > 0))
const allHostsSelected = computed(() => {
  if (availableHostIds.value.length === 0) return false
  const selected = new Set(form.hostIds)
  return availableHostIds.value.every(id => selected.has(id))
})

const isExtendedWindow = (value: HostInspectionMetricWindow) => (
  value === '7d' || value === '15d' || value === '30d'
)

const cronValidator = (_rule: unknown, value: string, callback: (error?: Error) => void) => {
  if (form.scheduleType !== 'cron') {
    callback()
    return
  }
  if (!value || value.trim().split(/\s+/).length !== 5) {
    callback(new Error('请输入五段 Cron 表达式'))
    return
  }
  callback()
}

const scheduleTimeValidator = (_rule: unknown, value: string, callback: (error?: Error) => void) => {
  if (form.scheduleType === 'cron' || /^([01]\d|2[0-3]):[0-5]\d$/.test(value || '')) {
    callback()
    return
  }
  callback(new Error('请选择执行时间'))
}

const weekdaysValidator = (_rule: unknown, value: number[], callback: (error?: Error) => void) => {
  if (form.scheduleType !== 'weekly' || value.length > 0) {
    callback()
    return
  }
  callback(new Error('请选择执行日'))
}

const notifyStatusesValidator = (_rule: unknown, value: HostInspectionScheduleStatus[], callback: (error?: Error) => void) => {
  if (!form.notifyEnabled || value.length > 0) {
    callback()
    return
  }
  callback(new Error('请选择通知状态'))
}

const notifyChannelIdsValidator = (_rule: unknown, value: number[], callback: (error?: Error) => void) => {
  if (!form.notifyEmailReportEnabled) {
    callback()
    return
  }
  if (!value.length) {
    callback(new Error('请选择邮件通道'))
    return
  }
  const selectedChannels = channels.value.filter(channel => value.includes(channel.id))
  if (selectedChannels.length > 0 && !selectedChannels.some(channel => channel.channelType === 'email')) {
    callback(new Error('请选择邮件通道'))
    return
  }
  callback()
}

const emailReportStatusesValidator = (_rule: unknown, value: HostInspectionScheduleStatus[], callback: (error?: Error) => void) => {
  if (!form.notifyEmailReportEnabled || value.length > 0) {
    callback()
    return
  }
  callback(new Error('请选择邮件报告状态'))
}

const parseDirectEmails = () => form.notifyEmailDirectEmails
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
      result.push(key)
    }
  }
  return result
}

const selectedEmailReportReceivers = () => normalizeEmails([
  ...form.notifyEmailReceiverEmails,
  ...parseDirectEmails()
])

const emailReportReceiversValidator = (_rule: unknown, _value: string[], callback: (error?: Error) => void) => {
  if (!form.notifyEmailReportEnabled) {
    callback()
    return
  }
  const invalidEmails = parseDirectEmails().filter(email => !isValidEmail(email))
  if (invalidEmails.length > 0) {
    callback(new Error(`邮箱格式无效：${invalidEmails.join('、')}`))
    return
  }
  if (selectedEmailReportReceivers().length === 0) {
    callback(new Error('请选择或填写邮件收件人'))
    return
  }
  callback()
}

const hostIdsValidator = (_rule: unknown, value: number[], callback: (error?: Error) => void) => {
  if (form.targetType !== 'selected_hosts' || value.length > 0) {
    callback()
    return
  }
  callback(new Error('请选择巡检主机'))
}

const siteGatewayIdsValidator = (_rule: unknown, value: number[], callback: (error?: Error) => void) => {
  if (form.targetType !== 'site_gateways' || value.length > 0) {
    callback()
    return
  }
  callback(new Error('请至少选择一个站点网关'))
}

const rules: FormRules<ScheduleForm> = {
  name: [{ required: true, message: '请输入任务名称', trigger: 'blur' }],
  hostIds: [{ validator: hostIdsValidator, trigger: 'change' }],
  siteGatewayIds: [{ validator: siteGatewayIdsValidator, trigger: 'change' }],
  metricWindow: [{ required: true, message: '请选择统计周期', trigger: 'change' }],
  concurrency: [{ required: true, type: 'number', min: 1, max: 20, message: '并发数范围为 1-20', trigger: 'change' }],
  scheduleType: [{ required: true, message: '请选择调度类型', trigger: 'change' }],
  scheduleTime: [{ validator: scheduleTimeValidator, trigger: 'change' }],
  weekdays: [{ validator: weekdaysValidator, trigger: 'change' }],
  cronExpr: [{ validator: cronValidator, trigger: 'blur' }],
  timezone: [{ required: true, message: '请输入时区', trigger: 'blur' }],
  notifyChannelIds: [{ validator: notifyChannelIdsValidator, trigger: 'change' }],
  notifyStatuses: [{ validator: notifyStatusesValidator, trigger: 'change' }],
  notifyEmailReportStatuses: [{ validator: emailReportStatusesValidator, trigger: 'change' }],
  notifyEmailReceiverEmails: [{ validator: emailReportReceiversValidator, trigger: 'change' }]
}

const normalizeHost = (item: Record<string, unknown>): HostOption => ({
  id: Number(item.id),
  name: String(item.name || item.hostName || ''),
  ip: String(item.ip || item.hostIp || item.privateIp || item.publicIp || ''),
  privateIp: item.privateIp ? String(item.privateIp) : undefined,
  publicIp: item.publicIp ? String(item.publicIp) : undefined
})

const hostOptionLabel = (host: HostOption) => {
  const ip = host.ip || host.privateIp || host.publicIp || '-'
  return `${host.name || '未命名主机'} ${ip}`
}

const loadHosts = async () => {
  if (hostLoadingPromise) {
    try {
      await hostLoadingPromise
    } catch {
    }
    return
  }

  hostLoading.value = true
  hostLoadingPromise = (async () => {
    const firstPage = await getHostList({ page: 1, pageSize: HOST_PAGE_SIZE }) as HostListResponse
    const total = Number(firstPage.total || firstPage.list?.length || 0)
    const rawHosts = [...(firstPage.list || [])]
    const pageCount = total > rawHosts.length ? Math.ceil(total / HOST_PAGE_SIZE) : 1

    for (let page = 2; page <= pageCount; page += 1) {
      const res = await getHostList({ page, pageSize: HOST_PAGE_SIZE }) as HostListResponse
      rawHosts.push(...(res.list || []))
    }

    const hostsByID = new Map<number, HostOption>()
    rawHosts
      .map(normalizeHost)
      .filter(host => Number.isInteger(host.id) && host.id > 0)
      .forEach(host => {
        hostsByID.set(host.id, host)
      })
    hostOptions.value = Array.from(hostsByID.values())
    hostTotal.value = total || hostOptions.value.length
  })()

  try {
    await hostLoadingPromise
  } catch (error: unknown) {
    const message = error instanceof Error ? error.message : '获取主机列表失败'
    ElMessage.error(message)
  } finally {
    hostLoading.value = false
    hostLoadingPromise = null
  }
}

const loadChannels = async () => {
  channelLoading.value = true
  try {
    const res = await getAlertChannels()
    const list = Array.isArray(res) ? res : ((res as { list?: AlertChannel[] }).list || [])
    channels.value = list.filter(item => item.id)
  } catch (error: unknown) {
    const message = error instanceof Error ? error.message : '获取通知通道失败'
    ElMessage.error(message)
  } finally {
    channelLoading.value = false
  }
}

const siteGatewayStatusText = (gw: SiteGatewayOption) => {
  if (!gw.enabled) return '已停用'
  return gw.online ? '在线' : '离线'
}

const siteGatewayStatusTagType = (gw: SiteGatewayOption) => {
  if (!gw.enabled) return 'info'
  return gw.online ? 'success' : 'warning'
}

const mergeSeedSiteGateways = (list: SiteGatewayOption[]) => {
  const byId = new Map<number, SiteGatewayOption>()
  list.forEach(item => {
    if (item && item.id > 0) byId.set(item.id, item)
  })
  if (props.initialSiteGateway?.id && !byId.has(props.initialSiteGateway.id)) {
    byId.set(props.initialSiteGateway.id, props.initialSiteGateway)
  }
  const schedule = props.schedule
  if (schedule?.targetType === 'site_gateways' && schedule.siteGatewayIds?.length) {
    schedule.siteGatewayIds.forEach((id, idx) => {
      if (id > 0 && !byId.has(id)) {
        byId.set(id, {
          id,
          name: schedule.siteGatewayNames?.[idx] || `站点 #${id}`,
          enabled: true,
          online: true,
          hostCount: 0
        })
      }
    })
  }
  return Array.from(byId.values())
}

const loadSiteGateways = async () => {
  siteGatewayLoading.value = true
  try {
    const res = await listSiteGatewayOptions()
    const list = Array.isArray(res) ? res : []
    siteGatewayOptions.value = mergeSeedSiteGateways(list)
  } catch {
    siteGatewayOptions.value = mergeSeedSiteGateways(siteGatewayOptions.value)
  } finally {
    siteGatewayLoading.value = false
  }
}

const handleSiteGatewaySelectVisible = (visible: boolean) => {
  if (visible && siteGatewayOptions.value.length === 0) {
    void loadSiteGateways()
  }
}

const handleHostSelectVisible = (visible: boolean) => {
  if (visible && hostOptions.value.length === 0) {
    loadHosts()
  }
}

const validateHostIdsField = () => {
  formRef.value?.validateField('hostIds').catch(() => undefined)
}

const selectAllHosts = async () => {
  await loadHosts()
  if (availableHostIds.value.length === 0) {
    ElMessage.warning('暂无可选主机')
    return
  }
  form.hostIds = [...availableHostIds.value]
  validateHostIdsField()
}

const clearSelectedHosts = () => {
  form.hostIds = []
  validateHostIdsField()
}

const handleChannelSelectVisible = (visible: boolean) => {
  if (visible && channels.value.length === 0) {
    loadChannels()
  }
}

const receiverLabel = (receiver: EmailReceiverOption) => `${receiver.name} <${receiver.email}>`

const loadReceivers = async () => {
  receiverLoading.value = true
  try {
    const res = await getAlertReceivers()
    const list = Array.isArray(res) ? res : ((res as { list?: AlertReceiver[] }).list || [])
    receivers.value = list.filter(item => item.id)
  } catch (error: unknown) {
    const message = error instanceof Error ? error.message : '获取接收人失败'
    ElMessage.error(message)
  } finally {
    receiverLoading.value = false
  }
}

const resetForm = () => {
  const schedule = props.schedule
  const initialGateway = !schedule ? props.initialSiteGateway : null
  notificationSections.value = []
  form.templateId = schedule?.templateId || 0
  form.categories = [...(schedule?.categories || [])]
  form.name = schedule?.name || (initialGateway ? `${initialGateway.name} 定时巡检` : '')
  form.enabled = schedule?.enabled ?? true
  if (schedule) {
    form.targetType = schedule.targetType === 'site_gateways' ? 'site_gateways' : 'selected_hosts'
    form.hostIds = [...(schedule.hostIds || [])]
    form.siteGatewayIds = [...(schedule.siteGatewayIds || [])]
    form.includeGatewaySelf = schedule.includeGatewaySelf ?? true
  } else if (initialGateway?.id) {
    form.targetType = 'site_gateways'
    form.hostIds = []
    form.siteGatewayIds = [initialGateway.id]
    form.includeGatewaySelf = true
  } else {
    form.targetType = 'selected_hosts'
    form.hostIds = []
    form.siteGatewayIds = []
    form.includeGatewaySelf = true
  }
  siteGatewayOptions.value = mergeSeedSiteGateways(siteGatewayOptions.value)
  form.metricWindow = schedule?.metricWindow || '24h'
  form.concurrency = schedule?.concurrency || 5
  form.scheduleType = schedule?.scheduleType || 'daily'
  form.scheduleTime = schedule?.scheduleTime || '02:00'
  form.weekdays = schedule?.weekdays?.length ? [...schedule.weekdays] : [1]
  form.cronExpr = schedule?.cronExpr || ''
  form.timezone = schedule?.timezone || 'Asia/Shanghai'
  form.notifyEnabled = schedule?.notifyEnabled ?? true
  form.notifyChannelIds = [...(schedule?.notifyChannelIds || [])]
  form.notifyStatuses = schedule?.notifyStatuses?.length
    ? [...schedule.notifyStatuses]
    : ['success', 'partial_failed', 'failed', 'timeout']
  form.notifyEmailAttachmentEnabled = schedule?.notifyEmailAttachmentEnabled ?? true
  form.notifyEmailAttachmentFormat = schedule?.notifyEmailAttachmentFormat || 'docx'
  form.notifyEmailReportEnabled = schedule?.notifyEmailReportEnabled ?? false
  form.notifyEmailReportStatuses = schedule?.notifyEmailReportStatuses?.length
    ? [...schedule.notifyEmailReportStatuses]
    : ['success']
  form.notifyEmailReportScope = schedule?.notifyEmailReportScope || 'batch_summary_and_single_reports_zip'
  form.notifyEmailReceiverEmails = [...(schedule?.notifyEmailReceiverEmails || [])]
  form.notifyEmailDirectEmails = ''
  form.remark = schedule?.remark || (initialGateway ? `站点定时巡检：${initialGateway.name}` : '')
  formRef.value?.clearValidate()
}

const buildPayload = (): HostInspectionScheduleRequest => ({
  templateId: form.templateId,
  categories: form.categories.length ? [...form.categories] : undefined,
  name: form.name,
  enabled: form.enabled,
  targetType: form.targetType,
  hostIds: form.targetType === 'selected_hosts' ? form.hostIds : [],
  siteGatewayIds: form.targetType === 'site_gateways' ? form.siteGatewayIds : [],
  includeGatewaySelf: form.targetType === 'site_gateways' ? form.includeGatewaySelf : undefined,
  metricWindow: form.metricWindow,
  concurrency: form.concurrency,
  scheduleType: form.scheduleType,
  scheduleTime: form.scheduleType === 'cron' ? undefined : form.scheduleTime,
  weekdays: form.scheduleType === 'weekly' ? form.weekdays : [],
  cronExpr: form.scheduleType === 'cron' ? form.cronExpr : '',
  timezone: form.timezone || 'Asia/Shanghai',
  notifyEnabled: form.notifyEnabled,
  notifyChannelIds: form.notifyEnabled || form.notifyEmailReportEnabled ? form.notifyChannelIds : [],
  notifyStatuses: form.notifyEnabled ? form.notifyStatuses : [],
  notifyEmailAttachmentEnabled: form.notifyEnabled ? form.notifyEmailAttachmentEnabled : false,
  notifyEmailAttachmentFormat: form.notifyEmailAttachmentFormat,
  notifyEmailReportEnabled: form.notifyEmailReportEnabled,
  notifyEmailReportStatuses: form.notifyEmailReportEnabled ? form.notifyEmailReportStatuses : [],
  notifyEmailReportScope: form.notifyEmailReportScope,
  notifyEmailReceiverEmails: form.notifyEmailReportEnabled ? selectedEmailReportReceivers() : [],
  remark: form.remark
})

const handleSubmit = async () => {
  if (effectiveHostCount.value > 10 && isExtendedWindow(form.metricWindow)) {
    ElMessage.warning('超过 10 台时统计周期最多支持最近 24 小时')
    return
  }

  const valid = await formRef.value?.validate().catch((fields: Record<string, unknown>) => {
    if (Object.keys(fields || {}).some(key => key.startsWith('notify'))) notificationSections.value = ['notifications']
    return false
  })
  if (!valid) return

  submitting.value = true
  try {
    if (isEdit.value && props.schedule?.id) {
      await updateHostInspectionSchedule(props.schedule.id, buildPayload())
      ElMessage.success('定时巡检已更新')
    } else {
      await createHostInspectionSchedule(buildPayload())
      ElMessage.success('定时巡检已创建')
    }
    emit('saved')
    emit('update:modelValue', false)
  } catch (error: unknown) {
    const message = error instanceof Error ? error.message : '保存定时巡检失败'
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
    Promise.all([loadHosts(), loadSiteGateways(), loadChannels(), loadReceivers()])
  }
}, { immediate: true })

watch(effectiveHostCount, () => {
  if (!extendedWindowAvailable.value && isExtendedWindow(form.metricWindow)) {
    form.metricWindow = '24h'
  }
})

watch(() => form.targetType, () => {
  formRef.value?.clearValidate(['hostIds', 'siteGatewayIds'])
})

watch(() => form.scheduleType, () => {
  formRef.value?.clearValidate(['scheduleTime', 'weekdays', 'cronExpr'])
})

watch(() => form.notifyEmailReportEnabled, (enabled) => {
  if (enabled) {
    formRef.value?.validateField('notifyChannelIds').catch(() => undefined)
    formRef.value?.validateField('notifyEmailReportStatuses').catch(() => undefined)
    formRef.value?.validateField('notifyEmailReceiverEmails').catch(() => undefined)
    return
  }
  formRef.value?.clearValidate('notifyChannelIds')
  formRef.value?.clearValidate('notifyEmailReportStatuses')
  formRef.value?.clearValidate('notifyEmailReceiverEmails')
})

watch(() => form.notifyEmailDirectEmails, () => {
  if (form.notifyEmailReportEnabled) {
    formRef.value?.validateField('notifyEmailReceiverEmails').catch(() => undefined)
  }
})
</script>

<style scoped>
.section-heading { font-size: 15px; margin: 8px 0 20px; color: var(--el-text-color-primary); }
.notification-settings { margin: 12px 0 24px; }
.notification-help { font-size: 13px; color: var(--el-text-color-secondary); line-height: 1.6; margin: 0 0 16px; }
:global(.schedule-dialog) {
  margin-top: 6vh !important;
  border-radius: 12px;
  max-width: calc(100vw - 32px);
  max-height: calc(100vh - 96px);
  display: flex;
  flex-direction: column;
}

:global(.schedule-dialog .el-dialog__header) {
  padding: 20px 24px 12px;
  border-bottom: 1px solid #ebeef5;
  flex-shrink: 0;
}

:global(.schedule-dialog .el-dialog__body) {
  padding: 20px 24px;
  flex: 1;
  min-height: 0;
  overflow-y: auto;
}

:global(.schedule-dialog .el-dialog__footer) {
  padding: 12px 24px 20px;
  border-top: 1px solid #ebeef5;
  flex-shrink: 0;
}

.full-width {
  width: 100%;
}

.time-picker {
  width: 180px;
}

.host-option {
  display: flex;
  justify-content: space-between;
  gap: 16px;
}

.gateway-option {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.gateway-option-main {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.gateway-option-meta {
  color: #909399;
  font-size: 12px;
  white-space: nowrap;
}

.site-scope-controls {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 16px;
  margin-top: 8px;
}

.site-scope-count {
  color: #606266;
  font-size: 13px;
}

.site-gateway-alert {
  width: 100%;
  margin-top: 8px;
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

.host-select-toolbar {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 8px;
}

.host-select-summary {
  color: #606266;
  font-size: 13px;
  line-height: 1.5;
}

.host-select-actions {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  white-space: nowrap;
}

.attachment-row {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  align-items: center;
}

.auto-email-report {
  display: flex;
  flex-wrap: wrap;
  gap: 10px 12px;
  align-items: center;
  width: 100%;
}

.report-scope-select {
  width: 240px;
}

.host-option span,
.channel-type {
  color: #909399;
  font-size: 12px;
}

.channel-type {
  float: right;
}

.field-tip {
  width: 100%;
  margin-top: 6px;
  color: #909399;
  font-size: 12px;
  line-height: 1.5;
}

.field-tip-warning {
  color: #b88230;
}

.selected-host-tip {
  white-space: nowrap;
}

:deep(.el-checkbox-button__inner),
:deep(.el-radio-button__inner) {
  padding: 8px 12px;
}

@media (max-width: 768px) {
  :global(.schedule-dialog) {
    margin-top: 24px !important;
    max-width: calc(100vw - 24px);
    max-height: calc(100vh - 48px);
  }

  :global(.schedule-dialog .el-dialog__header) {
    padding: 16px 18px 10px;
  }

  :global(.schedule-dialog .el-dialog__body) {
    padding: 16px 18px;
  }

  :global(.schedule-dialog .el-dialog__footer) {
    padding: 10px 18px 16px;
  }

  .time-picker {
    width: 100%;
  }

  .selected-host-tip {
    white-space: normal;
  }

  .host-select-toolbar {
    align-items: flex-start;
    flex-direction: column;
    gap: 6px;
  }

  .auto-email-report {
    align-items: flex-start;
    flex-direction: column;
  }

  .report-scope-select {
    width: 100%;
  }
}
</style>
