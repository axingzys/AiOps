import { flushPromises, shallowMount, type VueWrapper } from '@vue/test-utils'
import { computed, defineComponent, h, inject, provide, type InjectionKey, type Ref } from 'vue'
import ElementPlus from 'element-plus'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import DatabaseManagement from './DatabaseManagement.vue'
import DatabaseInstanceWorkbenchDrawer from './components/database/DatabaseInstanceWorkbenchDrawer.vue'

const routerHarness = vi.hoisted(() => ({
  route: null as any,
  push: vi.fn(),
  replace: vi.fn(),
}))

const databaseMocks = vi.hoisted(() => ({
  getDatabaseSupportedTypes: vi.fn(),
  getDatabaseUIPermissions: vi.fn(),
  getDatabaseTopology: vi.fn(),
  listDatabaseInstances: vi.fn(),
  listDatabaseSchemas: vi.fn(),
  listDatabaseTables: vi.fn(),
  listDatabaseColumns: vi.fn(),
  listDatabaseIndexes: vi.fn(),
  listDatabaseTableRelations: vi.fn(),
  listDatabaseQueryHistory: vi.fn(),
  listDatabaseQueryAudits: vi.fn(),
  listInstanceDatabases: vi.fn(),
  refreshInstanceDatabases: vi.fn(),
  executeDatabaseQuery: vi.fn(),
}))

const systemMocks = vi.hoisted(() => ({
  getDatabaseConfig: vi.fn(),
  saveDatabaseConfig: vi.fn(),
}))

vi.mock('vue-router', async () => {
  const { reactive: makeReactive } = await import('vue')
  routerHarness.route = makeReactive({ path: '/asset/databases', query: {} as Record<string, unknown> })
  return {
    useRoute: () => routerHarness.route,
    useRouter: () => ({ push: routerHarness.push, replace: routerHarness.replace }),
  }
})

vi.mock('@/api/database', async importOriginal => ({
  ...await importOriginal<typeof import('@/api/database')>(),
  ...databaseMocks,
}))

vi.mock('@/api/databaseMonitoring', async importOriginal => ({
  ...await importOriginal<typeof import('@/api/databaseMonitoring')>(),
  listDatabaseMonitoringInstances: vi.fn().mockResolvedValue([]),
}))

vi.mock('@/api/system', async importOriginal => ({
  ...await importOriginal<typeof import('@/api/system')>(),
  getDatabaseConfig: systemMocks.getDatabaseConfig,
  getDatabaseRuntimePolicy: systemMocks.getDatabaseConfig,
  saveDatabaseConfig: systemMocks.saveDatabaseConfig,
}))

const allTabPermissions = {
  tabInstances: true,
  tabPermissions: true,
  tabSchemas: true,
  tabQuery: true,
  tabDiagnosis: true,
  tabTopology: true,
  tabBackup: true,
  tabInspection: true,
  tabAudit: true,
  instancePermissionManage: true,
  replicaCheck: false,
}

const instances = [
  {
    id: 7,
    name: 'mysql-primary',
    dbType: 'mysql',
    dbTypeText: 'MySQL',
    host: '10.0.0.7',
    port: 3306,
    endpoint: '10.0.0.7:3306',
    status: 'enabled',
    permissions: 4095,
  },
  {
    id: 8,
    name: 'mysql-replica',
    dbType: 'mysql',
    dbTypeText: 'MySQL',
    host: '10.0.0.8',
    port: 3306,
    endpoint: '10.0.0.8:3306',
    status: 'enabled',
    permissions: 4095,
  },
]

const TabsStub = defineComponent({
  name: 'ElTabs',
  props: { modelValue: String },
  template: '<div class="tabs-stub" :data-active-tab="modelValue"><slot /></div>',
})

const TabPaneStub = defineComponent({
  name: 'ElTabPane',
  props: { name: String, label: String, lazy: Boolean },
  template: '<section class="tab-pane-stub" :data-tab="name"><slot /></section>',
})

const tableRowsKey: InjectionKey<Ref<any[]>> = Symbol('tableRows')
const TableStub = defineComponent({
  name: 'ElTable',
  props: { data: { type: Array, default: () => [] } },
  setup(props, { slots }) {
    provide(tableRowsKey, computed(() => props.data as any[]))
    return () => h('div', { class: 'table-stub' }, slots.default?.())
  },
})

const TableColumnStub = defineComponent({
  name: 'ElTableColumn',
  setup(_, { slots }) {
    const rows = inject(tableRowsKey, computed(() => []))
    return () => h('div', { class: 'table-column-stub' }, rows.value.flatMap(row => slots.default?.({ row }) || []))
  },
})

const wrappers: VueWrapper[] = []

const mountPage = async (query: Record<string, unknown> = {}) => {
  routerHarness.route.query = { ...query }
  const wrapper = shallowMount(DatabaseManagement, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        ElTabs: TabsStub,
        ElTabPane: TabPaneStub,
        ElTable: TableStub,
        ElTableColumn: TableColumnStub,
        RouterLink: true,
      },
    },
  })
  wrappers.push(wrapper)
  await flushPromises()
  return wrapper
}

const activeTab = (wrapper: VueWrapper) => wrapper.get('.tabs-stub').attributes('data-active-tab')

describe('DatabaseManagement workspace integration', () => {
  beforeEach(() => {
    databaseMocks.getDatabaseSupportedTypes.mockResolvedValue([{
      type: 'mysql',
      name: 'MySQL',
      defaultPort: 3306,
      metadataEnabled: false,
      queryEnabled: false,
      testEnabled: false,
      topologyEnabled: false,
      capabilities: {
        connectionTest: { supported: true },
        metadata: { supported: true },
        query: { supported: true },
        diagnosis: { supported: true },
        topology: { supported: true },
        backup: { supported: true },
        restore: { supported: true },
        capacity: { supported: true },
        inspection: { supported: true },
        replicationHealth: { supported: true },
      },
      phase: 'stable',
    }])
    databaseMocks.getDatabaseUIPermissions.mockResolvedValue({ ...allTabPermissions })
    databaseMocks.listDatabaseInstances.mockResolvedValue({ list: instances, total: instances.length, page: 1, pageSize: 10 })
    databaseMocks.listDatabaseSchemas.mockImplementation(async (instanceId: number) => [{
      instanceId,
      schemaName: 'app',
      tableCount: 0,
    }])
    databaseMocks.listDatabaseTables.mockResolvedValue([])
    databaseMocks.listDatabaseColumns.mockResolvedValue([])
    databaseMocks.listDatabaseIndexes.mockResolvedValue([])
    databaseMocks.listDatabaseTableRelations.mockResolvedValue({ relations: [], nodes: [], links: [], summary: {} })
    databaseMocks.listDatabaseQueryHistory.mockResolvedValue({ list: [], limit: 20 })
    databaseMocks.listDatabaseQueryAudits.mockResolvedValue({ list: [], total: 0, page: 1, pageSize: 10 })
    databaseMocks.getDatabaseTopology.mockResolvedValue({ nodes: [], links: [], cards: [], findings: [] })
    systemMocks.getDatabaseConfig.mockResolvedValue({
      writeEnabled: false,
      writeExplainEnabled: false,
      ddlEnabled: false,
      ddlHighRiskRequiresConfirm: true,
      ddlReasonRequired: true,
      ddlRequireBackupHint: true,
      highRiskRequiresConfirm: true,
      operationReasonRequired: true,
      maxAffectedRows: 1000,
      defaultBackupRetentionDays: 7,
      backupStoragePath: './data/database-backups',
      instancePermissionMode: 'compat',
      replicationCheckCleanupEnabled: false,
      replicationCheckRoutineRetentionDays: 3,
      replicationCheckCleanupBatchSize: 500,
      replicationCheckCleanupMaxBatches: 20,
    })
    routerHarness.push.mockImplementation(async ({ query }: any) => {
      routerHarness.route.query = query
    })
    routerHarness.replace.mockImplementation(async ({ query }: any) => {
      routerHarness.route.query = query
    })
  })

  afterEach(() => {
    wrappers.splice(0).forEach(wrapper => wrapper.unmount())
  })

  it('opens a URL-addressable workbench from the instance name', async () => {
    const wrapper = await mountPage({ tab: 'instances', environment: 'prod' })

    const trigger = wrapper.get('.instance-workbench-trigger')
    expect(trigger.attributes('aria-label')).toContain('mysql-primary')
    await trigger.trigger('click')
    await flushPromises()

    expect(wrapper.getComponent(DatabaseInstanceWorkbenchDrawer).props()).toMatchObject({
      modelValue: true,
      instanceId: 7,
    })
    expect(routerHarness.replace).toHaveBeenLastCalledWith({
      query: expect.objectContaining({ tab: 'instances', environment: 'prod', instanceId: '7' }),
    })

    wrapper.getComponent(DatabaseInstanceWorkbenchDrawer).vm.$emit('update:modelValue', false)
    await flushPromises()
    expect(routerHarness.replace).toHaveBeenLastCalledWith({
      query: { tab: 'instances', environment: 'prod' },
    })
  })

  it('normalizes the retired replication alias and restores tab context on history navigation', async () => {
    const wrapper = await mountPage({ tab: 'replication', instanceId: '7' })

    expect(activeTab(wrapper)).toBe('topology')
    expect(databaseMocks.getDatabaseTopology).toHaveBeenCalledWith(7)
    expect(routerHarness.replace).toHaveBeenCalledWith({ query: { tab: 'topology', instanceId: '7' } })

    routerHarness.push.mockClear()
    routerHarness.route.query = { tab: 'query', instanceId: '8', schemaName: 'app' }
    await flushPromises()

    expect(activeTab(wrapper)).toBe('query')
    expect(databaseMocks.listDatabaseSchemas).toHaveBeenCalledWith(8, undefined)
    expect(routerHarness.push).not.toHaveBeenCalled()
  })

  it('carries the instance workbench context into an authorized target tab', async () => {
    const wrapper = await mountPage({ tab: 'instances', instanceId: '7' })

    wrapper.getComponent(DatabaseInstanceWorkbenchDrawer).vm.$emit('navigate', {
      tab: 'audit',
      instanceId: 7,
      sourceKey: 'audit',
    })
    await flushPromises()

    expect(activeTab(wrapper)).toBe('instances')
    expect(routerHarness.push).toHaveBeenLastCalledWith({
      path: '/audit/database-operations',
      query: { tab: 'audit', instanceId: '7' },
    })
  })

  it('falls back to the first visible tab without leaking a forbidden instance context', async () => {
    databaseMocks.getDatabaseUIPermissions.mockResolvedValue({
      ...Object.fromEntries(Object.keys(allTabPermissions).map(key => [key, false])),
      tabInstances: true,
    })

    const wrapper = await mountPage({ tab: 'backup', instanceId: '7', status: 'failed' })

    expect(activeTab(wrapper)).toBe('instances')
    expect(wrapper.findAll('.tab-pane-stub').map(item => item.attributes('data-tab'))).toEqual(['instances'])
    expect(wrapper.getComponent(DatabaseInstanceWorkbenchDrawer).props('modelValue')).toBe(false)
    expect(routerHarness.replace).toHaveBeenLastCalledWith({ query: { tab: 'instances' } })
  })

  const setupPostgreSQL = () => {
    const pg = { ...instances[0], id: 9, dbType: 'postgresql', dbTypeText: 'PostgreSQL', name: 'pg', defaultDatabase: 'eb', showAllDatabases: true }
    databaseMocks.listDatabaseInstances.mockResolvedValue({ list: [pg], total: 1 })
    databaseMocks.getDatabaseSupportedTypes.mockResolvedValue([{ type: 'postgresql', metadataEnabled: true, queryEnabled: true, testEnabled: true }])
    databaseMocks.listInstanceDatabases.mockResolvedValue(['eb', 'event'].map(databaseName => ({ instanceId: 9, databaseName, isInitial: databaseName === 'eb', permissions: 4095, allowsConnections: true, hasConnectPrivilege: true, syncStatus: 'success' })))
    databaseMocks.listDatabaseSchemas.mockImplementation(async (instanceId: number, databaseName: string) => [{ instanceId, databaseName, schemaName: 'public', tableCount: 0 }])
  }

  it('restores the PostgreSQL target from the URL and sends it with execution', async () => {
    setupPostgreSQL()
    databaseMocks.executeDatabaseQuery.mockResolvedValue({ databaseName: 'event', columns: ['db'], rows: [{ db: 'event' }], rowsReturned: 1 })
    const wrapper = await mountPage({ tab: 'query', instanceId: '9', databaseName: 'event', schemaName: 'public' })
    const state = (wrapper.vm as any).$.setupState
    expect(state.queryDatabaseName).toBe('event')
    expect(databaseMocks.listDatabaseSchemas).toHaveBeenCalledWith(9, 'event')
    state.querySQL = 'SELECT current_database() AS db'
    await state.executeQuery()
    expect(databaseMocks.executeDatabaseQuery).toHaveBeenLastCalledWith(9, expect.objectContaining({ databaseName: 'event', schemaName: 'public' }))
    expect(state.queryResult.databaseName).toBe('event')
  })

  it('discards a late query result after route navigation changes the database', async () => {
    setupPostgreSQL()
    let finish!: (result: unknown) => void
    databaseMocks.executeDatabaseQuery.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const wrapper = await mountPage({ tab: 'query', instanceId: '9', databaseName: 'event' })
    const state = (wrapper.vm as any).$.setupState
    state.querySQL = 'SELECT current_database()'
    const pending = state.executeQuery()
    routerHarness.route.query = { tab: 'query', instanceId: '9', databaseName: 'eb' }
    await flushPromises()
    finish({ databaseName: 'event', columns: [], rows: [], rowsReturned: 0 })
    await pending
    expect(state.queryDatabaseName).toBe('eb')
    expect(state.querySQL).toBe('SELECT current_database()')
    expect(state.queryResult).toBeUndefined()
  })

  it('requires choosing a database when a legacy history entry has no target', async () => {
    setupPostgreSQL()
    const wrapper = await mountPage({ tab: 'query', instanceId: '9', databaseName: 'event' })
    const state = (wrapper.vm as any).$.setupState
    await state.applyHistoryQuery({ instanceId: 9, sqlText: 'SELECT 1', schemaName: 'public' })
    expect(state.queryDatabaseName).toBe('')
    databaseMocks.executeDatabaseQuery.mockClear()
    await state.executeQuery()
    expect(databaseMocks.executeDatabaseQuery).not.toHaveBeenCalled()
  })
  it('keeps PostgreSQL target, SQL and results independent between editors', async () => {
    setupPostgreSQL()
    const wrapper = await mountPage({ tab: 'query', instanceId: '9', databaseName: 'event' })
    const state = (wrapper.vm as any).$.setupState
    state.querySQL = 'SELECT current_database()'
    state.queryResult = { databaseName: 'event', rows: [{ name: 'event' }] }
    await state.addEditorTab()
    expect(state.querySQL).toBe('')
    expect(state.queryResult).toBeUndefined()
    state.queryDatabaseName = 'eb'
    await flushPromises()
    state.querySQL = 'SELECT 2'
    state.queryResult = { databaseName: 'eb', rows: [{ value: 2 }] }
    await state.selectEditorTab('1')
    await flushPromises()
    expect(state.queryDatabaseName).toBe('event')
    expect(state.querySQL).toBe('SELECT current_database()')
    expect(state.queryResult?.databaseName).toBe('event')
    expect(state.writeCheckResult).toBeUndefined()
    await state.selectEditorTab('2')
    await flushPromises()
    expect(state.queryDatabaseName).toBe('eb')
    expect(state.queryResult?.databaseName).toBe('eb')
    state.queryTabSwitching = true
    databaseMocks.executeDatabaseQuery.mockClear()
    await state.executeQuery()
    expect(databaseMocks.executeDatabaseQuery).not.toHaveBeenCalled()
  })

})
