import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { defineComponent } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { DatabaseInstanceWorkbenchResult } from '@/api/database'
import DatabaseInstanceWorkbenchDrawer from './DatabaseInstanceWorkbenchDrawer.vue'

const apiMocks = vi.hoisted(() => ({
  getDatabaseInstanceWorkbench: vi.fn(),
}))

vi.mock('@/api/database', () => ({
  getDatabaseInstanceWorkbench: apiMocks.getDatabaseInstanceWorkbench,
}))

const drawerStub = defineComponent({
  inheritAttrs: false,
  props: {
    modelValue: Boolean,
    title: String,
  },
  emits: ['update:modelValue'],
  template: `
    <aside v-if="modelValue" v-bind="$attrs">
      <h1>{{ title }}</h1>
      <slot />
      <button data-testid="drawer-close" @click="$emit('update:modelValue', false)">关闭</button>
    </aside>
  `,
})

const buttonStub = defineComponent({
  inheritAttrs: false,
  props: {
    disabled: Boolean,
    loading: Boolean,
  },
  emits: ['click'],
  template: '<button v-bind="$attrs" :disabled="disabled || loading" @click="$emit(\'click\')"><slot /></button>',
})

const alertStub = defineComponent({
  inheritAttrs: false,
  props: {
    title: String,
    description: String,
  },
  template: '<div role="alert" v-bind="$attrs"><strong>{{ title }}</strong><p>{{ description }}</p><slot /></div>',
})

const passthroughStub = defineComponent({
  inheritAttrs: false,
  template: '<div v-bind="$attrs"><slot /></div>',
})

const emptyStub = defineComponent({
  inheritAttrs: false,
  props: { description: String },
  template: '<div v-bind="$attrs">{{ description }}</div>',
})

const capability = (supported = true, reason = '') => ({ supported, reason })

const createWorkbench = (overrides: Record<string, unknown> = {}): DatabaseInstanceWorkbenchResult => ({
  generatedAt: '2026-09-05 12:00:00',
  instance: {
    id: 11,
    name: 'mysql-primary',
    dbType: 'mysql',
    dbTypeText: 'MySQL',
    engine: 'MySQL',
    version: '8.0.36',
    host: '10.0.0.11',
    port: 3306,
    endpoint: '10.0.0.11:3306',
    defaultDatabase: 'orders',
    tlsEnabled: true,
    status: 'enabled',
    statusText: '启用',
    environment: 'prod',
    businessSystem: '交易平台',
    owner: 'dba-team',
    tags: 'critical',
    remark: '核心库',
    createdAt: '2026-08-01 10:00:00',
    updatedAt: '2026-09-05 11:00:00',
  },
  freshness: {
    connectionTest: { status: 'fresh', statusText: '数据新鲜', observedAt: '2026-09-05 11:58:00', ageSeconds: 120 },
    metadataSync: { status: 'fresh', statusText: '数据新鲜', observedAt: '2026-09-05 11:00:00', ageSeconds: 3600 },
    capacity: { status: 'stale', statusText: '数据已滞后', observedAt: '2026-09-03 12:00:00', ageSeconds: 172800 },
    replication: { status: 'never', statusText: '暂无数据', ageSeconds: -1 },
  },
  effectivePermissions: 4095,
  permissionCapabilities: {
    view: true,
    query: true,
    export: true,
    write: false,
    backup: true,
    restore: true,
    diagnosis: true,
    topology: true,
    manage: false,
    queryUnlimited: false,
    writeExplain: false,
    ddl: false,
  },
  capabilities: {
    connectionTest: capability(),
    metadata: capability(),
    query: capability(),
    diagnosis: capability(),
    topology: capability(),
    backup: capability(),
    restore: capability(),
    capacity: capability(),
    inspection: capability(),
    replicationHealth: capability(),
  },
  sectionAccess: {
    backup: true,
    restore: true,
    audit: true,
    inspection: true,
    capacity: true,
    topology: true,
  },
  unavailableReasons: {},
  backupSummary: {
    taskCount: 3,
    enabledTaskCount: 2,
    latestRecord: {
      statusText: '成功',
      backupMethodText: '物理备份',
      fileSizeText: '2.1 GB',
      verifyStatusText: '校验通过',
    },
  },
  inspectionSummary: {
    statusText: '完成',
    healthScore: 91,
    riskLevel: 'low',
    riskText: '低风险',
    summary: '运行状态稳定',
    generatedAt: '2026-09-05 10:00:00',
  },
  capacitySummary: {
    totalSizeText: '24 GB',
    schemaCount: 4,
    tableCount: 82,
    rowCount: 1200000,
    collectedAt: '2026-09-05 10:30:00',
  },
  topologySummary: {
    relationshipCount: 2,
    role: 'primary',
    roleText: '主节点',
    healthStatus: 'healthy',
    healthStatusText: '健康',
    secondsBehindSource: 0,
    checkedAt: '2026-09-05 11:59:00',
    message: '最近一次复制健康检查',
  },
  recentOperations: [{
    id: 901,
    action: 'query',
    actionText: '查询',
    status: 'success',
    statusText: '成功',
    riskLevel: 'low',
    riskText: '低风险',
    operatorId: 7,
    operatorName: 'Alice',
    durationMs: 18,
    createdAt: '2026-09-05 11:57:00',
  }],
  restoreSummary: {
    status: 'success',
    statusText: '成功',
    restoreMode: 'verify',
    restoreModeText: '验证恢复',
    startedAt: '2026-09-04 01:00:00',
    finishedAt: '2026-09-04 01:08:00',
  },
  ...overrides,
} as unknown as DatabaseInstanceWorkbenchResult)

const wrappers: VueWrapper[] = []

const mountDrawer = (props: { modelValue?: boolean; instanceId?: number } = {}) => {
  const wrapper = mount(DatabaseInstanceWorkbenchDrawer, {
    props: {
      modelValue: props.modelValue ?? true,
      instanceId: props.instanceId ?? 11,
    },
    global: {
      stubs: {
        ElAlert: alertStub,
        ElButton: buttonStub,
        ElDrawer: drawerStub,
        ElEmpty: emptyStub,
        ElSkeleton: passthroughStub,
        ElTag: passthroughStub,
      },
    },
  })
  wrappers.push(wrapper)
  return wrapper
}

describe('DatabaseInstanceWorkbenchDrawer', () => {
  beforeEach(() => {
    apiMocks.getDatabaseInstanceWorkbench.mockReset()
    apiMocks.getDatabaseInstanceWorkbench.mockResolvedValue(createWorkbench())
  })

  afterEach(() => {
    wrappers.splice(0).forEach(wrapper => wrapper.unmount())
  })

  it('loads the selected instance only after the drawer opens', async () => {
    const wrapper = mountDrawer({ modelValue: false, instanceId: 11 })
    expect(apiMocks.getDatabaseInstanceWorkbench).not.toHaveBeenCalled()

    await wrapper.setProps({ modelValue: true })
    await flushPromises()

    expect(apiMocks.getDatabaseInstanceWorkbench).toHaveBeenCalledTimes(1)
    expect(apiMocks.getDatabaseInstanceWorkbench).toHaveBeenCalledWith(11)
    expect(wrapper.text()).toContain('mysql-primary')
    expect(wrapper.text()).toContain('10.0.0.11:3306')
  })

  it('shows an explicit error and retries the request', async () => {
    apiMocks.getDatabaseInstanceWorkbench
      .mockRejectedValueOnce(new Error('工作台服务暂时不可用'))
      .mockResolvedValueOnce(createWorkbench())

    const wrapper = mountDrawer()
    await flushPromises()

    expect(wrapper.get('[role="alert"]').text()).toContain('工作台服务暂时不可用')
    await wrapper.get('[data-testid="workbench-retry"]').trigger('click')
    await flushPromises()

    expect(apiMocks.getDatabaseInstanceWorkbench).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('实例概况')
  })

  it('does not render summaries for sections the caller cannot access', async () => {
    apiMocks.getDatabaseInstanceWorkbench.mockResolvedValue(createWorkbench({
      sectionAccess: {
        backup: false,
        restore: false,
        audit: false,
        inspection: true,
        capacity: true,
        topology: true,
      },
    }))

    const wrapper = mountDrawer()
    await flushPromises()

    expect(wrapper.find('[data-testid="workbench-summary-backup"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="workbench-summary-restore"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="workbench-summary-audit"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="workbench-summary-inspection"]').exists()).toBe(false)
  })

  it('emits instance-scoped navigation only from an enabled entry', async () => {
    const wrapper = mountDrawer()
    await flushPromises()

    await wrapper.get('[data-testid="workbench-action-topology"]').trigger('click')

    expect(wrapper.emitted('navigate')?.[0]).toEqual([{
      tab: 'topology',
      instanceId: 11,
      sourceKey: 'topology',
    }])

    apiMocks.getDatabaseInstanceWorkbench.mockResolvedValue(createWorkbench({
      capabilities: {
        ...createWorkbench().capabilities,
        query: capability(false, 'MongoDB 当前不支持 SQL 查询'),
      },
    }))
    await wrapper.setProps({ instanceId: 12 })
    await flushPromises()

    const queryButton = wrapper.get('[data-testid="workbench-action-query"]')
    expect(queryButton.attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('MongoDB 当前不支持 SQL 查询')
  })

  it('renders only allowlisted fields and never exposes sensitive response fields', async () => {
    const payload = createWorkbench() as unknown as Record<string, any>
    payload.instance.credentialId = 'credential-secret-991'
    payload.instance.connectionParams = 'connection-params-secret-992'
    payload.SQLText = 'select-sensitive-993'
    payload.rawStatusJSON = 'raw-status-secret-994'
    payload.recentOperations[0].SQLText = 'operation-sql-secret-995'
    payload.recentOperations[0].errorMessage = 'driver-secret-996'
    payload.backupSummary.latestRecord.rawStatusJSON = 'backup-raw-secret-997'
    apiMocks.getDatabaseInstanceWorkbench.mockResolvedValue(payload)

    const wrapper = mountDrawer()
    await flushPromises()
    const rendered = wrapper.text()

    for (const secret of [
      'credential-secret-991',
      'connection-params-secret-992',
      'select-sensitive-993',
      'raw-status-secret-994',
      'operation-sql-secret-995',
      'driver-secret-996',
      'backup-raw-secret-997',
    ]) {
      expect(rendered).not.toContain(secret)
    }
  })

  it('ignores a slower response after the selected instance changes', async () => {
    let resolveFirst: ((value: DatabaseInstanceWorkbenchResult) => void) | undefined
    const first = new Promise<DatabaseInstanceWorkbenchResult>(resolve => { resolveFirst = resolve })
    apiMocks.getDatabaseInstanceWorkbench
      .mockReturnValueOnce(first)
      .mockResolvedValueOnce(createWorkbench({
        instance: { ...createWorkbench().instance, id: 12, name: 'postgres-new-selection' },
      }))

    const wrapper = mountDrawer()
    await wrapper.setProps({ instanceId: 12 })
    await flushPromises()
    resolveFirst?.(createWorkbench({
      instance: { ...createWorkbench().instance, id: 11, name: 'stale-mysql-response' },
    }))
    await flushPromises()

    expect(wrapper.text()).toContain('postgres-new-selection')
    expect(wrapper.text()).not.toContain('stale-mysql-response')
  })
})
