import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, nextTick, reactive } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import type { FormInstance } from 'element-plus'
import type { HostAlertRule, HostAlertRuleTemplate } from '@/api/monitor-host'
import { useHostAlertRuleEditor, type HostAlertRuleEditorProps } from './useHostAlertRuleEditor'

const api = vi.hoisted(() => ({
  createHostAlertRule: vi.fn(),
  updateHostAlertRule: vi.fn(),
  previewHostAlertRule: vi.fn(),
}))
const messages = vi.hoisted(() => ({ success: vi.fn(), confirm: vi.fn() }))
vi.mock('@/api/monitor-host', () => api)
vi.mock('element-plus', () => ({ ElMessage: { success: messages.success }, ElMessageBox: { confirm: messages.confirm } }))

const copy = <T>(value: T): T => JSON.parse(JSON.stringify(value))
const wrappers: VueWrapper[] = []

const existingRule = (overrides: Partial<HostAlertRule> = {}): HostAlertRule => ({
  id: 17,
  name: '支付服务健康检查',
  metric: 'http_health',
  threshold: 1,
  recoverThreshold: 1,
  triggerCount: 2,
  triggerTotal: 3,
  recoverCount: 2,
  alertInterval: 125,
  repeatInterval: 125,
  windowSeconds: 95,
  aggregation: 'last',
  datasource: 'agent_snapshot',
  hostId: 7,
  hostIds: [7],
  channelIds: [3],
  watchConfig: { watchId: 'payment-health', type: 'http', address: '127.0.0.1', port: 8081, path: '/ready', method: 'GET', expectedStatus: 204 },
  maintenanceWindows: [
    { name: '周末发布', enabled: true, weekdays: [0, 6], start: '01:00', end: '02:00' },
    { name: '暂停使用的窗口', enabled: false, weekdays: [2], start: '03:00', end: '04:00' },
  ],
  suppressForMinutes: 5,
  groupKey: 'payments',
  notificationTemplate: '{{host.name}}: {{summary}}',
  severity: 'critical',
  enabled: true,
  description: '应用服务健康检查',
  ...overrides,
})

const memoryTemplate = (): HostAlertRuleTemplate => ({
  key: 'memory-available',
  name: '内存可用率偏低',
  metric: 'memory_available_percent',
  datasource: 'prometheus',
  threshold: 15,
  recoverThreshold: 20,
  windowSeconds: 300,
  aggregation: 'min',
  triggerCount: 3,
  triggerTotal: 4,
  recoverCount: 3,
  repeatInterval: 900,
  severity: 'warning',
})

function setup(overrides: Partial<HostAlertRuleEditorProps> = {}) {
  const props = reactive<HostAlertRuleEditorProps>({
    modelValue: true,
    rule: null,
    hosts: [{ id: 7, name: 'payments-1', ip: '10.0.0.7' }, { id: 8, name: 'payments-2', ip: '10.0.0.8' }],
    channels: [{ id: 3, name: '运维群', channelType: 'feishu', enabled: true, config: '{}' }],
    templates: [memoryTemplate()],
    ...overrides,
  })
  const emit = vi.fn()
  let editor!: ReturnType<typeof useHostAlertRuleEditor>
  wrappers.push(mount(defineComponent({
    setup() {
      editor = useHostAlertRuleEditor(props, emit)
      return () => null
    },
  })))
  const formValidation = { validate: vi.fn().mockResolvedValue(true), clearValidate: vi.fn(), scrollToField: vi.fn() }
  editor.formRef.value = formValidation as unknown as FormInstance
  return { editor, props, emit, formValidation }
}

beforeEach(() => {
  vi.resetAllMocks()
  api.createHostAlertRule.mockResolvedValue({})
  api.updateHostAlertRule.mockResolvedValue({})
  messages.confirm.mockResolvedValue('confirm')
})
afterEach(() => {
  wrappers.splice(0).forEach(wrapper => wrapper.unmount())
  vi.useRealTimers()
})

describe('waiting for full process collection', () => {
  it('requests a fresh sample only when the user explicitly refreshes', async () => {
    api.previewHostAlertRule.mockResolvedValue({ items: [{ hostId: 7, available: true, currentValue: 45, alerting: true, collectedAt: '2026-11-04T22:00:00+08:00', dataSource: 'live' }], total: 1, alerting: 1 })
    const { editor } = setup()
    editor.applyMetric('process_missing')
    await editor.handlePreview(true)
    expect(api.previewHostAlertRule.mock.calls[0][1]).toEqual({ forceRefresh: true })
    expect(editor.previewData.value[0]).toMatchObject({ currentValue: 45, collectedAt: '2026-11-04T22:00:00+08:00', dataSource: 'live' })
    await editor.handlePreview()
    expect(api.previewHostAlertRule.mock.calls[1]).toHaveLength(1)
  })

  const pendingPreview = () => ({
    items: [{ hostId: 7, hostName: 'payments-1', hostTarget: '10.0.0.7', available: false, waitingForCollection: true, alerting: false, recovering: false, threshold: 48, summary: '等待 Agent 采集全量进程数据' }],
    total: 1, alerting: 0, retryAfterSeconds: 5, collectionTimeoutSeconds: 10,
  })

  it('polls pending data and displays the dedicated count when it arrives without saving a rule', async () => {
    vi.useFakeTimers()
    api.previewHostAlertRule.mockResolvedValueOnce(pendingPreview()).mockResolvedValueOnce({
      items: [{ ...pendingPreview().items[0], available: true, waitingForCollection: false, currentValue: 45, alerting: true }], total: 1, alerting: 1,
    })
    const { editor } = setup()
    editor.applyMetric('process_missing')
    editor.form.threshold = 48
    await editor.handlePreview()
    expect(editor.previewData.value[0].currentValue).toBeUndefined()
    expect(editor.previewAvailableCount.value).toBe(0)
    expect(editor.previewPendingCount.value).toBe(1)
    expect(editor.previewLoading.value).toBe(false)
    await vi.advanceTimersByTimeAsync(5000)
    expect(editor.previewData.value[0]).toMatchObject({ currentValue: 45, alerting: true })
    expect(editor.previewAvailableCount.value).toBe(1)
    expect(editor.previewPendingCount.value).toBe(0)
    await vi.advanceTimersByTimeAsync(15000)
    expect(api.previewHostAlertRule).toHaveBeenCalledTimes(2)
    expect(api.createHostAlertRule).not.toHaveBeenCalled()
  })

  it('stops polling on timeout and keeps missing values unavailable', async () => {
    vi.useFakeTimers()
    api.previewHostAlertRule.mockResolvedValue(pendingPreview())
    const { editor } = setup()
    await editor.handlePreview()
    await vi.advanceTimersByTimeAsync(10000)
    expect(editor.previewTimedOut.value).toBe(true)
    expect(editor.previewNotice.value).toContain('超时')
    expect(editor.previewData.value[0].currentValue).toBeUndefined()
    const calls = api.previewHostAlertRule.mock.calls.length
    await vi.advanceTimersByTimeAsync(10000)
    expect(api.previewHostAlertRule).toHaveBeenCalledTimes(calls)
  })

  it.each(['edit', 'close', 'unmount'])('cancels polling after %s', async action => {
    vi.useFakeTimers()
    api.previewHostAlertRule.mockResolvedValue(pendingPreview())
    const { editor, props } = setup()
    await editor.handlePreview()
    if (action === 'edit') editor.form.watchConfig.cmdlineRegex = 'changed'
    else if (action === 'close') { props.modelValue = false; await nextTick() }
    else wrappers.pop()!.unmount()
    await vi.advanceTimersByTimeAsync(15000)
    expect(api.previewHostAlertRule).toHaveBeenCalledTimes(1)
  })

  it('ignores an in-flight result after matching conditions change', async () => {
    let resolve!: (value: ReturnType<typeof pendingPreview>) => void
    api.previewHostAlertRule.mockImplementation(() => new Promise(done => { resolve = done }))
    const { editor } = setup()
    const request = editor.handlePreview()
    await flushPromises()
    editor.form.watchConfig.cmdlineRegex = 'changed'
    resolve(pendingPreview())
    await request
    expect(editor.previewData.value).toEqual([])
    expect(editor.previewStatus.value).toBe('stale')
  })
})

describe('editing existing host alert rules', () => {
  it('isolates watch settings, maintenance weekdays and selected IDs until saving', async () => {
    const row = existingRule()
    const original = copy(row)
    const { editor, emit } = setup({ rule: row })

    editor.form.watchConfig.path = '/changed'
    editor.form.maintenanceWindows[0].weekdays.push(1)
    editor.form.maintenanceWindows[1].enabled = true
    editor.form.hostIds.push(8)
    editor.form.channelIds.push(4)
    expect(row).toEqual(original)

    await editor.requestClose()
    expect(messages.confirm).toHaveBeenCalledOnce()
    expect(emit).toHaveBeenCalledWith('update:modelValue', false)
    expect(api.updateHostAlertRule).not.toHaveBeenCalled()
    expect(row).toEqual(original)
  })

  it('reloads the stored rule after discarding an unsaved edit and reopening', async () => {
    const row = existingRule()
    const { editor, props } = setup({ rule: row })
    editor.form.watchConfig.path = '/unsaved'
    editor.form.maintenanceWindows[0].weekdays.push(3)
    props.modelValue = false
    await nextTick()
    props.modelValue = true
    await nextTick()

    expect(editor.form.watchConfig.path).toBe('/ready')
    expect(editor.form.maintenanceWindows).toEqual(row.maintenanceWindows)
    expect(editor.form.hostIds).toEqual([7])
  })

  it.each([
    { label: 'explicit repeat interval', repeatInterval: 125, alertInterval: 600, expected: 125 },
    { label: 'legacy alert interval', repeatInterval: undefined, alertInterval: 185, expected: 185 },
  ])('preserves non-minute seconds from $label when opening and saving', async ({ repeatInterval, alertInterval, expected }) => {
    const { editor } = setup({ rule: existingRule({ repeatInterval, alertInterval, windowSeconds: 95, hostIds: undefined }) })
    expect(editor.repeatUnit.value).toBe(1)
    expect(editor.repeatValue.value).toBe(expected)
    expect(editor.windowUnit.value).toBe(1)
    expect(editor.windowValue.value).toBe(95)
    expect(editor.hostScope.value).toBe('selected')
    expect(editor.form.hostIds).toEqual([7])

    await editor.handleSubmit()
    expect(api.updateHostAlertRule).toHaveBeenCalledWith(17, expect.objectContaining({
      repeatInterval: expected,
      alertInterval: expected,
      windowSeconds: 95,
      hostIds: [7],
      hostId: 7,
    }))
  })
})

describe('changing a host alert scenario', () => {
  it('applies template conditions while preserving manual name, notifications and host selection', () => {
    const { editor } = setup({ rule: existingRule() })
    editor.form.name = '手工命名的支付告警'
    editor.form.repeatInterval = 725
    editor.form.hostIds = [7, 8]
    editor.form.channelIds = [3, 4]

    editor.applyTemplate('memory-available')

    expect(editor.form).toMatchObject({
      name: '手工命名的支付告警',
      metric: 'memory_available_percent',
      datasource: 'prometheus',
      threshold: 15,
      recoverThreshold: 20,
      windowSeconds: 300,
      aggregation: 'min',
      triggerCount: 3,
      triggerTotal: 4,
      repeatInterval: 725,
      channelIds: [3, 4],
      hostIds: [7, 8],
      suppressForMinutes: 5,
      groupKey: 'payments',
      notificationTemplate: '{{host.name}}: {{summary}}',
    })
    expect(editor.hostScope.value).toBe('selected')
    expect(editor.channelScope.value).toBe('selected')
    expect(editor.selectedTemplateKey.value).toBe('memory-available')
  })

  it('switches to recommended sources and metric conditions and can restore the previous configuration', () => {
    const { editor } = setup({ rule: existingRule() })
    const previous = copy(editor.form)

    editor.applyMetric('prometheus_target_down')
    expect(editor.form).toMatchObject({
      metric: 'prometheus_target_down', datasource: 'prometheus', threshold: 0.99,
      recoverThreshold: 0.99, triggerCount: 1, triggerTotal: 1, recoverCount: 2, noDataPolicy: 'alert',
    })
    editor.undoConfiguration()
    expect(editor.form).toEqual(previous)

    editor.applyMetric('process_cpu_usage')
    expect(editor.form).toMatchObject({
      metric: 'process_cpu_usage', datasource: 'agent_snapshot', threshold: 80,
      recoverThreshold: 70, triggerCount: 3, triggerTotal: 5, noDataPolicy: 'ignore',
      watchConfig: { type: 'process', nameRegex: 'java' },
    })
    editor.undoConfiguration()
    expect(editor.form).toEqual(previous)
  })

  it('undoes template conditions and restores seconds while retaining later manual choices', () => {
    const { editor } = setup({ rule: existingRule() })
    const originalConditions = copy(editor.form)
    editor.applyTemplate('memory-available')
    expect(editor.windowUnit.value).toBe(60)

    editor.form.name = '切换后手工命名'
    editor.form.hostIds = [8]
    editor.form.channelIds = [4]
    editor.form.repeatInterval = 725
    editor.form.description = '切换后补充说明'
    expect(editor.templateNotice.value).not.toBe('')
    editor.undoConfiguration()

    expect(editor.form).toEqual({
      ...originalConditions,
      name: '切换后手工命名', hostIds: [8], channelIds: [4], repeatInterval: 725, description: '切换后补充说明',
    })
    expect(editor.windowUnit.value).toBe(1)
    expect(editor.windowValue.value).toBe(95)
    expect(editor.selectedTemplateKey.value).toBe('')
    expect(editor.templateNotice.value).toBe('')
  })

  it('invalidates undo when the user changes conditions supplied by a template', () => {
    const { editor } = setup({ rule: existingRule() })
    editor.applyTemplate('memory-available')
    editor.form.threshold = 12
    const latest = copy(editor.form)
    expect(editor.templateNotice.value).toBe('')

    editor.undoConfiguration()
    expect(editor.form).toEqual(latest)
    expect(editor.form.metric).toBe('memory_available_percent')
    expect(editor.form.threshold).toBe(12)
  })

  it('can undo a template even when its previous threshold input was empty', () => {
    const { editor } = setup()
    editor.form.threshold = undefined!
    editor.applyTemplate('memory-available')

    expect(() => editor.undoConfiguration()).not.toThrow()
    expect(editor.form.metric).toBe('cpu_usage')
    expect(editor.form.threshold).toBeUndefined()
  })

  it('suggests a name for a new rule until the user enters a custom name', () => {
    const { editor } = setup()
    editor.applyTemplate('memory-available')
    expect(editor.form.name).toBe('内存可用率偏低')
    editor.form.name = '生产环境健康监控'
    editor.applyMetric('http_health')
    expect(editor.form.name).toBe('生产环境健康监控')
  })
})

describe('saving host alert payloads', () => {
  it('keeps every maintenance window including disabled ones and compatibility fields', async () => {
    const row = existingRule()
    const { editor, emit, formValidation } = setup({ rule: row })
    editor.form.hostIds = [8, 7, 8, 0]
    editor.form.channelIds = [3, 4, 3]
    editor.form.watchConfig.method = 'get'
    editor.form.repeatInterval = 725

    await editor.handleSubmit()

    expect(formValidation.validate).toHaveBeenCalledOnce()
    expect(api.createHostAlertRule).not.toHaveBeenCalled()
    expect(api.updateHostAlertRule).toHaveBeenCalledWith(17, expect.objectContaining({
      hostId: 8, hostIds: [8, 7], channelIds: [3, 4], alertInterval: 725, repeatInterval: 725,
      dimensionKey: 'watch_id', dimensionValue: 'payment-health',
      watchConfig: expect.objectContaining({ type: 'http', method: 'GET', path: '/ready', expectedStatus: 204 }),
      maintenanceWindows: row.maintenanceWindows,
      suppressForMinutes: 5, groupKey: 'payments', notificationTemplate: '{{host.name}}: {{summary}}',
    }))
    expect(emit.mock.calls).toEqual([['saved'], ['update:modelValue', false]])
    const payload = api.updateHostAlertRule.mock.calls[0][1]
    editor.form.maintenanceWindows[0].weekdays.push(1)
    editor.form.watchConfig.path = '/after-save'
    expect(payload.maintenanceWindows).toEqual(row.maintenanceWindows)
    expect(payload.watchConfig.path).toBe('/ready')
  })

  it('sends empty scope selections and null legacy host ID when all hosts and channels are chosen', async () => {
    const { editor } = setup()
    editor.form.hostIds = [7]
    editor.form.channelIds = [3]
    editor.hostScope.value = 'all'
    editor.channelScope.value = 'all'

    await editor.handleSubmit()

    expect(api.createHostAlertRule).toHaveBeenCalledWith(expect.objectContaining({
      hostId: null, hostIds: [], channelIds: [], repeatInterval: 600, alertInterval: 600, watchConfig: null,
    }))
    expect(api.updateHostAlertRule).not.toHaveBeenCalled()
  })

  it('does not send invalid form data or alter a rule to make validation pass', async () => {
    const { editor, formValidation, emit } = setup()
    editor.form.triggerTotal = 3
    editor.form.triggerCount = 5
    formValidation.validate.mockRejectedValue({ triggerCount: [{ message: '命中次数不能大于检查次数' }] })

    await editor.handleSubmit()

    expect(api.createHostAlertRule).not.toHaveBeenCalled()
    expect(editor.form.triggerTotal).toBe(3)
    expect(formValidation.scrollToField).toHaveBeenCalledWith('triggerCount')
    expect(editor.formError.value).not.toBe('')
    expect(emit).not.toHaveBeenCalled()
  })
})


describe('host alert field constraints', () => {
  const errorsFor = (editor: ReturnType<typeof useHostAlertRuleEditor>, field: string, value: unknown) => {
    const configured = editor.rules.value[field]
    const fieldRules = Array.isArray(configured) ? configured : [configured]
    const messages: string[] = []
    for (const rule of fieldRules) {
      if (rule?.validator) {
        ;(rule.validator as Function)(rule, value, (error?: Error) => {
          if (error) messages.push(error.message)
        })
      }
    }
    return messages
  }

  it('rejects a zero recovery threshold that cannot resolve a binary high-value alert', () => {
    const { editor } = setup()
    editor.applyMetric('filesystem_readonly')
    expect(errorsFor(editor, 'recoverThreshold', 0).length).toBeGreaterThan(0)
    expect(errorsFor(editor, 'recoverThreshold', 1)).toEqual([])
  })

  it('rejects maintenance windows that never take effect but permits overnight windows', () => {
    const { editor } = setup()
    editor.form.maintenanceWindows = [{ name: '发布', enabled: true, weekdays: [], start: '23:00', end: '23:00' }]
    expect(errorsFor(editor, 'maintenanceWindows', editor.form.maintenanceWindows)).toContain('请设置有效的维护时间，开始和结束时间不能相同')
    editor.form.maintenanceWindows[0].end = '01:00'
    expect(errorsFor(editor, 'maintenanceWindows', editor.form.maintenanceWindows)).toEqual([])
  })

  it('requires opposite recovery directions for low and high-value alerts and keeps M within N', () => {
    const { editor } = setup()
    expect(errorsFor(editor, 'recoverThreshold', 90)).toContain('恢复阈值应小于或等于告警阈值')
    editor.applyMetric('memory_available_percent')
    expect(errorsFor(editor, 'recoverThreshold', 10)).toContain('恢复阈值应大于或等于告警阈值')
    expect(errorsFor(editor, 'recoverThreshold', 20)).toEqual([])
    editor.form.triggerTotal = 3
    expect(errorsFor(editor, 'triggerCount', 4)).toContain('命中次数不能大于检查次数')
  })
})
