import { computed, nextTick, onScopeDispose, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox, type FormInstance, type FormRules } from 'element-plus'
import {
  createHostAlertRule, updateHostAlertRule, previewHostAlertRule,
  type AssignableMonitorHost, type HostAlertRule, type HostAlertRuleTemplate,
  type HostAlertRulePreviewItem
} from '@/api/monitor-host'
import type { AlertChannel } from '@/api/alert-config'
import {
  createDefaultWatchConfig, getMetricDefinition, metricDefaults,
  type AlertMetric, type AlertDatasource
} from './hostAlertRuleMetrics'

export interface HostAlertRuleEditorProps {
  modelValue: boolean
  rule?: HostAlertRule | null
  hosts: AssignableMonitorHost[]
  channels: AlertChannel[]
  templates: HostAlertRuleTemplate[]
  optionsLoading?: boolean
  templatesError?: boolean
}

const clone = <T>(value: T): T => value === undefined ? value : JSON.parse(JSON.stringify(value))
const normalizeIds = (ids: number[] = []) => [...new Set(ids.map(Number).filter(id => Number.isInteger(id) && id > 0))]
const createForm = () => ({
  name: 'CPU 使用率告警', metric: 'cpu_usage' as AlertMetric,
  hostIds: [] as number[], channelIds: [] as number[],
  ...metricDefaults('cpu_usage'),
  windowSeconds: 300, aggregation: 'avg' as NonNullable<HostAlertRule['aggregation']>,
  repeatInterval: 600, datasource: 'db_snapshot' as AlertDatasource,
  dimensionKey: '', dimensionValue: '', noDataPolicy: 'ignore' as 'ignore' | 'alert',
  watchConfig: createDefaultWatchConfig('cpu_usage'),
  maintenanceWindows: [{ name: '', enabled: false, weekdays: [] as number[], start: '00:00', end: '01:00' }],
  suppressForMinutes: 0, groupKey: '', notificationTemplate: '',
  severity: 'warning' as HostAlertRule['severity'], enabled: true, description: ''
})

export function useHostAlertRuleEditor(
  props: HostAlertRuleEditorProps,
  emit: { (event: 'update:modelValue', value: boolean): void; (event: 'saved'): void }
) {
  const form = reactive(createForm())
  const formRef = ref<FormInstance>()
  const hostScope = ref<'all' | 'selected'>('all')
  const channelScope = ref<'all' | 'selected'>('all')
  const selectedTemplateKey = ref('')
  const advancedPanels = ref<string[]>([])
  const templateNotice = ref('')
  const formError = ref('')
  const submitting = ref(false)
  const repeatUnit = ref(60)
  const windowUnit = ref(60)
  const previewLoading = ref(false)
  const previewStatus = ref<'idle' | 'ready' | 'stale' | 'error'>('idle')
  const previewError = ref('')
  const previewData = ref<HostAlertRulePreviewItem[]>([])
  const previewStats = reactive({ total: 0, alerting: 0 })
  const previewMetric = ref<AlertMetric>('cpu_usage')
  const previewTime = ref('')
  const previewTimedOut = ref(false)
  const previewNotice = ref('')
  const previewAvailableCount = computed(() => previewData.value.filter(item => item.available).length)
  const previewPendingCount = computed(() => previewData.value.filter(item => item.waitingForCollection).length)
  const suggestedName = ref('CPU 使用率告警')
  let previewRequest = 0
  let previewTimer: ReturnType<typeof setTimeout> | undefined
  let session = 0
  let initialState = ''
  let undoState: { form: ReturnType<typeof createForm>; applied?: ReturnType<typeof createForm>; template: string; suggestion: string } | null = null

  const metric = computed(() => getMetricDefinition(form.metric))
  const isWatch = computed(() => ['process', 'port', 'http', 'jvm_http'].includes(metric.value.watchType || ''))
  const isHttpWatch = computed(() => ['http', 'jvm_http'].includes(metric.value.watchType || ''))
  const isDiskIO = computed(() => metric.value.watchType === 'disk_io')
  const isPrometheus = computed(() => form.datasource === 'prometheus')
  const showDimension = computed(() => isPrometheus.value && !!metric.value.dimensionKey && !isWatch.value)
  const enabledChannels = computed(() => props.channels.filter(item => item.enabled))
  const selectedHosts = computed(() => props.hosts.filter(host => form.hostIds.includes(host.id)))
  const hostSummary = computed(() => hostScope.value === 'all'
    ? `全部 Agent 主机（当前 ${props.hosts.length} 台）`
    : `已选择 ${form.hostIds.length} 台主机`)
  const channelSummary = computed(() => channelScope.value === 'all'
    ? `全部已启用通道（${enabledChannels.value.length} 个）`
    : form.channelIds.map(id => props.channels.find(item => item.id === id)?.name || `通道 #${id}`).join('、') || '尚未选择通道')
  const repeatValue = computed({ get: () => form.repeatInterval / repeatUnit.value, set: value => { form.repeatInterval = value == null ? undefined! : Math.round(value * repeatUnit.value) } })
  const windowValue = computed({ get: () => form.windowSeconds / windowUnit.value, set: value => { form.windowSeconds = value == null ? undefined! : Math.round(value * windowUnit.value) } })
  const cpuCompatibility = computed(() => form.metric === 'cpu_usage' && form.triggerCount === 1 && form.triggerTotal === 1)
  const effectiveTriggerCount = computed(() => cpuCompatibility.value ? 4 : form.triggerCount)
  const effectiveTriggerTotal = computed(() => cpuCompatibility.value ? 5 : form.triggerTotal)
  const snapshot = () => JSON.stringify({ form, hostScope: hostScope.value, channelScope: channelScope.value })
  const isDirty = computed(() => snapshot() !== initialState)

  function invalidatePreview() {
    clearTimeout(previewTimer)
    previewRequest++
    if (previewStatus.value !== 'idle' || previewLoading.value) previewStatus.value = 'stale'
    previewLoading.value = false
    previewData.value = []
    previewError.value = ''
    previewTimedOut.value = false
    previewNotice.value = ''
  }

  onScopeDispose(() => { previewRequest++; clearTimeout(previewTimer) })

  function reset() {
    clearTimeout(previewTimer)
    session++
    const row = props.rule
    const defaults = createForm()
    const definition = getMetricDefinition(row?.metric || defaults.metric)
    Object.assign(form, defaults, row ? {
      ...clone(row),
      hostIds: normalizeIds(row.hostIds?.length ? row.hostIds : row.hostId ? [row.hostId] : []),
      channelIds: normalizeIds(row.channelIds),
      ...metricDefaults(row.metric),
      threshold: row.threshold,
      triggerCount: row.triggerCount || metricDefaults(row.metric).triggerCount,
      triggerTotal: row.triggerTotal || metricDefaults(row.metric).triggerTotal,
      recoverThreshold: row.recoverThreshold ?? metricDefaults(row.metric).recoverThreshold,
      recoverCount: row.recoverCount || metricDefaults(row.metric).recoverCount,
      repeatInterval: row.repeatInterval || row.alertInterval || 600,
      windowSeconds: row.windowSeconds || 300,
      aggregation: row.aggregation || 'avg',
      datasource: row.datasource || definition.recommendedDatasource,
      watchConfig: { ...createDefaultWatchConfig(row.metric), ...clone(row.watchConfig || {}) },
      maintenanceWindows: row.maintenanceWindows?.length ? clone(row.maintenanceWindows).map(item => ({ name: '', weekdays: [], ...item })) : defaults.maintenanceWindows,
      dimensionKey: row.dimensionKey || definition.dimensionKey,
      dimensionValue: row.dimensionValue || '',
      noDataPolicy: row.noDataPolicy || 'ignore'
    } : {})
    hostScope.value = form.hostIds.length ? 'selected' : 'all'
    channelScope.value = form.channelIds.length ? 'selected' : 'all'
    repeatUnit.value = form.repeatInterval % 60 === 0 ? 60 : 1
    windowUnit.value = form.windowSeconds % 60 === 0 ? 60 : 1
    selectedTemplateKey.value = ''
    suggestedName.value = row ? '' : defaults.name
    advancedPanels.value = []
    templateNotice.value = ''
    formError.value = ''
    undoState = null
    previewRequest++
    previewStatus.value = 'idle'
    previewLoading.value = false
    previewData.value = []
    previewError.value = ''
    previewTimedOut.value = false
    previewNotice.value = ''
    initialState = snapshot()
    nextTick(() => formRef.value?.clearValidate())
  }

  watch(() => props.modelValue, visible => {
    if (visible) reset()
    else { session++; invalidatePreview() }
  }, { immediate: true })
  watch([form, hostScope, channelScope], () => {
    if (props.modelValue) invalidatePreview()
    if (undoState?.applied) {
      const before = undoState.form
      const applied = undoState.applied
      const changedAgain = (Object.keys(applied) as (keyof typeof form)[]).some(key => key !== 'name'
        && JSON.stringify(before[key]) !== JSON.stringify(applied[key])
        && JSON.stringify(form[key]) !== JSON.stringify(applied[key]))
      if (changedAgain) { undoState = null; templateNotice.value = '' }
    }
  }, { deep: true, flush: 'sync' })

  function rememberConfiguration() {
    undoState = { form: clone(form), template: selectedTemplateKey.value, suggestion: suggestedName.value }
  }
  function updateSuggestedName(name: string) {
    if (!form.name.trim() || form.name === suggestedName.value) form.name = name
    suggestedName.value = name
  }
  function undoConfiguration() {
    if (!undoState?.applied) return
    const previous = undoState
    undoState = null
    const patch: Partial<typeof form> = {}
    for (const key of Object.keys(previous.applied!) as (keyof typeof form)[]) {
      if (JSON.stringify(previous.form[key]) !== JSON.stringify(previous.applied![key])
        && JSON.stringify(form[key]) === JSON.stringify(previous.applied![key])) {
        Object.assign(patch, { [key]: clone(previous.form[key]) })
      }
    }
    Object.assign(form, patch)
    selectedTemplateKey.value = previous.template
    suggestedName.value = previous.suggestion
    windowUnit.value = form.windowSeconds % 60 === 0 ? 60 : 1
    templateNotice.value = ''
    nextTick(() => formRef.value?.clearValidate())
  }
  function applyMetric(value: AlertMetric) {
    if (form.metric === value) return
    rememberConfiguration()
    const definition = getMetricDefinition(value)
    form.metric = value
    Object.assign(form, metricDefaults(value))
    form.datasource = definition.recommendedDatasource
    form.dimensionKey = definition.dimensionKey
    form.dimensionValue = ''
    form.watchConfig = createDefaultWatchConfig(value)
    form.noDataPolicy = definition.supportsNoDataAlert ? 'alert' : 'ignore'
    selectedTemplateKey.value = ''
    updateSuggestedName(`${definition.label}告警`)
    if (undoState) undoState.applied = clone(form)
    templateNotice.value = `已切换为「${definition.label}」并填入推荐条件，主机范围和通知设置已保留。`
    nextTick(() => formRef.value?.clearValidate())
  }
  function applyTemplate(key: string) {
    if (!key) { selectedTemplateKey.value = ''; return }
    const template = props.templates.find(item => item.key === key)
    if (!template) return
    rememberConfiguration()
    selectedTemplateKey.value = key
    form.metric = template.metric
    Object.assign(form, {
      threshold: template.threshold, recoverThreshold: template.recoverThreshold,
      windowSeconds: template.windowSeconds, aggregation: template.aggregation,
      triggerCount: template.triggerCount, triggerTotal: template.triggerTotal,
      recoverCount: template.recoverCount, datasource: template.datasource,
      dimensionKey: template.dimensionKey || getMetricDefinition(template.metric).dimensionKey,
      dimensionValue: '', noDataPolicy: template.noDataPolicy || 'ignore',
      watchConfig: { ...createDefaultWatchConfig(template.metric), ...clone(template.watchConfig || {}) },
      severity: template.severity
    })
    // Applying a scenario changes its conditions, but keeps explicit notification choices.
    updateSuggestedName(template.name)
    if (undoState) undoState.applied = clone(form)
    windowUnit.value = form.windowSeconds % 60 === 0 ? 60 : 1
    templateNotice.value = `已应用「${template.name}」，更新了指标、触发与恢复条件。主机范围、通知设置和手工名称已保留。`
    nextTick(() => formRef.value?.clearValidate())
  }
  function changeDatasource(value: AlertDatasource) {
    form.datasource = value
    form.dimensionKey = value === 'prometheus' ? metric.value.dimensionKey : ''
    form.dimensionValue = ''
    if (value !== 'prometheus' || !metric.value.supportsNoDataAlert) form.noDataPolicy = 'ignore'
  }
  function changeDiskType(value: string) {
    form.watchConfig.diskType = value
    if (value === 'custom') return
    const thresholds: Record<string, [number, number]> = { common: [0.05, 0.04], hdd: [0.05, 0.04], ssd: [0.02, 0.016], nvme: [0.01, 0.008] }
    const [trigger, recover] = thresholds[value] || thresholds.hdd
    form.watchConfig.awaitThresholdSeconds = trigger
    if (form.metric === 'disk_io_await') { form.threshold = trigger; form.recoverThreshold = recover }
    else { form.threshold = 80; form.recoverThreshold = 70 }
  }
  function changePort(value: number) {
    const oldPort = form.watchConfig.port
    form.watchConfig.port = value
    if (form.metric === 'port_listen' && form.watchConfig.watchId === `tcp_${oldPort}`) form.watchConfig.watchId = `tcp_${value}`
  }

  const numberRule = (label: string, min: number, max = Infinity, integer = false) => ({
    validator: (_rule: unknown, value: unknown, callback: (error?: Error) => void) => {
      const range = max === Infinity ? `不小于 ${min}` : `${min}～${max}`
      callback(typeof value === 'number' && Number.isFinite(value) && value >= min && value <= max && (!integer || Number.isInteger(value))
        ? undefined : new Error(`${label}须为${range}的${integer ? '整数' : '数值'}`))
    }, trigger: ['blur', 'change']
  })
  const rules = computed<FormRules>(() => ({
    name: [{ required: true, whitespace: true, message: '请输入规则名称', trigger: 'blur' }, { max: 100, message: '规则名称不超过 100 个字符', trigger: 'blur' }],
    hostIds: [{ validator: (_rule, _value, callback) => callback(hostScope.value === 'selected' && !form.hostIds.length ? new Error('请至少选择一台主机') : undefined), trigger: 'change' }],
    channelIds: [{ validator: (_rule, _value, callback) => callback(channelScope.value === 'selected' && !form.channelIds.length ? new Error('请至少选择一个通知通道') : undefined), trigger: 'change' }],
    datasource: [{ validator: (_rule, value, callback) => callback(metric.value.datasources.includes(value) ? undefined : new Error('该指标不支持此数据源，请重新选择')), trigger: 'change' }],
    threshold: [numberRule('告警阈值', metric.value.min, metric.value.max)],
    recoverThreshold: [numberRule('恢复阈值', metric.value.state ? 1 : 0, metric.value.max), {
      validator: (_rule, value, callback) => {
        if (metric.value.recoverOperator === '<' && value === 0) {
          callback(new Error('恢复阈值须大于 0，否则无法自动恢复'))
          return
        }
        const low = metric.value.triggerOperator === '<'
        const invalid = low ? value < form.threshold : value > form.threshold
        callback(invalid ? new Error(low ? '恢复阈值应大于或等于告警阈值' : '恢复阈值应小于或等于告警阈值') : undefined)
      }, trigger: ['blur', 'change']
    }],
    triggerTotal: [numberRule('检查次数', 1, 20, true)],
    triggerCount: [numberRule('命中次数', 1, 20, true), { validator: (_rule, value, callback) => callback(value > form.triggerTotal ? new Error('命中次数不能大于检查次数') : undefined), trigger: ['blur', 'change'] }],
    recoverCount: [numberRule('恢复次数', 1, 20, true)],
    repeatInterval: [numberRule('重复通知间隔（秒）', 60, 86400, true)],
    windowSeconds: [numberRule('统计窗口（秒）', 1, 86400, true)],
    'watchConfig.watchId': [{ required: true, whitespace: true, message: '请输入检查标识', trigger: 'blur' }],
    'watchConfig.nameRegex': [{ validator: (_rule, value, callback) => callback(value?.trim() || form.watchConfig.cmdlineRegex?.trim() ? undefined : new Error('请填写进程名或命令行匹配条件')), trigger: 'blur' }],
    'watchConfig.address': [{ required: true, whitespace: true, message: '请输入请求地址', trigger: 'blur' }],
    'watchConfig.port': [numberRule('端口', 1, 65535, true)],
    'watchConfig.minCount': [numberRule('最小数量', 1, 100, true)],
    'watchConfig.timeoutSeconds': [numberRule('请求超时（秒）', 1, 10, true)],
    'watchConfig.expectedStatus': [numberRule('预期状态码', 100, 599, true)],
    'watchConfig.awaitThresholdSeconds': [numberRule('IO 延迟（秒）', 0.001, 10)],
    maintenanceWindows: [{ validator: (_rule, _value, callback) => {
      const invalid = form.maintenanceWindows.some(item => item.enabled && (!/^([01]\d|2[0-3]):[0-5]\d$/.test(item.start || '') || !/^([01]\d|2[0-3]):[0-5]\d$/.test(item.end || '') || item.start === item.end))
      callback(invalid ? new Error('请设置有效的维护时间，开始和结束时间不能相同') : undefined)
    }, trigger: 'change' }],
    suppressForMinutes: [numberRule('通知抑制（分钟）', 0, 10080, true)]
  }))

  async function validate() {
    if (props.optionsLoading || submitting.value) return false
    formError.value = ''
    // Validate collapsed maintenance fields too; they may come from an existing rule.
    const invalidWindow = form.maintenanceWindows.some(item => item.enabled && (!/^([01]\d|2[0-3]):[0-5]\d$/.test(item.start || '') || !/^([01]\d|2[0-3]):[0-5]\d$/.test(item.end || '') || item.start === item.end))
    if (invalidWindow) { advancedPanels.value = ['advanced']; await nextTick() }
    try { return await formRef.value?.validate() || false }
    catch (fields) {
      formError.value = '请检查标记的配置项，修正后再试。'
      const first = Object.keys(fields || {})[0]
      if (first) formRef.value?.scrollToField(first)
      await nextTick()
      const formElement = formRef.value?.$el as HTMLElement | undefined
      formElement?.querySelector<HTMLElement>('.is-error input, .is-error button, .is-error [tabindex="0"]')?.focus({ preventScroll: true })
      return false
    }
  }

  function buildPayload(): HostAlertRule {
    const hostIds = hostScope.value === 'selected' ? normalizeIds(form.hostIds) : []
    const definition = metric.value
    const watchConfig = isWatch.value ? { ...clone(form.watchConfig), type: definition.watchType!, method: form.watchConfig.method.toUpperCase() }
      : isDiskIO.value ? { watchId: '', type: 'disk_io', diskType: form.watchConfig.diskType, awaitThresholdSeconds: form.metric === 'disk_io_await' ? form.threshold : form.watchConfig.awaitThresholdSeconds } : null
    return {
      name: form.name.trim(), hostId: hostIds[0] || null, hostIds,
      channelIds: channelScope.value === 'selected' ? normalizeIds(form.channelIds) : [],
      metric: form.metric, threshold: form.threshold, recoverThreshold: form.recoverThreshold,
      triggerCount: form.triggerCount, triggerTotal: form.triggerTotal, recoverCount: form.recoverCount,
      windowSeconds: form.windowSeconds, aggregation: form.aggregation,
      alertInterval: form.repeatInterval, repeatInterval: form.repeatInterval,
      datasource: form.datasource,
      dimensionKey: isWatch.value ? 'watch_id' : isPrometheus.value ? form.dimensionKey || definition.dimensionKey : '',
      dimensionValue: isWatch.value ? form.watchConfig.watchId.trim() : isPrometheus.value ? form.dimensionValue.trim() : '',
      noDataPolicy: isPrometheus.value && definition.supportsNoDataAlert ? form.noDataPolicy : 'ignore',
      watchConfig, maintenanceWindows: clone(form.maintenanceWindows),
      suppressForMinutes: form.suppressForMinutes, groupKey: form.groupKey,
      notificationTemplate: form.notificationTemplate, severity: form.severity,
      enabled: form.enabled, description: form.description
    }
  }

  async function handlePreview(forceRefresh = false) {
    const currentSession = session
    if (!await validate() || currentSession !== session || !props.modelValue) return
    const request = ++previewRequest
    clearTimeout(previewTimer)
    const payload = buildPayload()
    previewLoading.value = true
    previewStatus.value = 'idle'
    previewError.value = ''
    previewData.value = []
    previewTimedOut.value = false
    previewNotice.value = ''
    await refreshPreview(payload, request, currentSession, undefined, forceRefresh)
  }

  async function refreshPreview(payload: HostAlertRule, request: number, currentSession: number, deadline?: number, forceRefresh = false) {
    try {
      const data = await (forceRefresh ? previewHostAlertRule(payload, { forceRefresh: true }) : previewHostAlertRule(payload))
      if (request !== previewRequest || currentSession !== session || !props.modelValue) return
      previewData.value = data?.items || []
      Object.assign(previewStats, { total: data?.total || 0, alerting: data?.alerting || 0 })
      previewMetric.value = payload.metric
      previewTime.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
      previewStatus.value = 'ready'
      if (previewPendingCount.value > 0) {
        const expiresAt = deadline ?? Date.now() + (data?.collectionTimeoutSeconds || 210) * 1000
        if (Date.now() >= expiresAt) {
          previewTimedOut.value = true
          previewNotice.value = '等待 Agent 采集超时，请检查主机在线状态后重新测试。'
        } else {
          const delay = Math.min(Math.max(data?.retryAfterSeconds || 5, 1) * 1000, expiresAt - Date.now())
          previewTimer = setTimeout(() => {
            if (request === previewRequest && currentSession === session && props.modelValue) {
              void refreshPreview(payload, request, currentSession, expiresAt)
            }
          }, delay)
        }
      }
    } catch (error: any) {
      if (request !== previewRequest || currentSession !== session || !props.modelValue) return
      previewStatus.value = 'error'
      previewError.value = error?.response?.data?.message || error?.message || '当前数据检查失败，请稍后重试'
    } finally {
      if (request === previewRequest && currentSession === session) previewLoading.value = false
    }
  }
  async function handleSubmit() {
    const currentSession = session
    if (!await validate() || currentSession !== session || !props.modelValue || submitting.value) return
    const payload = buildPayload()
    submitting.value = true
    try {
      if (props.rule?.id) await updateHostAlertRule(props.rule.id, payload)
      else await createHostAlertRule(payload)
      ElMessage.success(props.rule?.id ? '规则已更新' : '规则已创建')
      emit('saved')
      emit('update:modelValue', false)
    } catch (error: any) {
      formError.value = error?.response?.data?.message || error?.message || '保存失败，请稍后重试'
    } finally { submitting.value = false }
  }
  async function requestClose(done?: () => void) {
    if (submitting.value) return
    if (isDirty.value) {
      try { await ElMessageBox.confirm('尚有未保存的规则配置，关闭后将丢失这些修改。', '放弃修改？', { confirmButtonText: '放弃修改', cancelButtonText: '继续编辑', type: 'warning' }) }
      catch { return }
    }
    if (done) done()
    else emit('update:modelValue', false)
  }

  return {
    form, formRef, rules, hostScope, channelScope, selectedTemplateKey, advancedPanels,
    templateNotice, formError, submitting, metric, isWatch, isHttpWatch, isDiskIO,
    isPrometheus, showDimension, enabledChannels, selectedHosts, hostSummary, channelSummary,
    repeatUnit, repeatValue, windowUnit, windowValue, cpuCompatibility, effectiveTriggerCount, effectiveTriggerTotal,
    previewLoading, previewStatus, previewError, previewData, previewStats, previewMetric, previewTime,
    previewAvailableCount, previewPendingCount, previewTimedOut, previewNotice,
    applyMetric, applyTemplate, undoConfiguration, changeDatasource, changeDiskType, changePort,
    handlePreview, handleSubmit, requestClose
  }
}
