import { flushPromises, shallowMount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import Agents from './Agents.vue'

const apiMocks = vi.hoisted(() => ({
  deployAgents: vi.fn(),
  getAgentGovernance: vi.fn(),
  getAgentInventory: vi.fn(),
  getAgentList: vi.fn(),
  getAgentUpgrade: vi.fn(),
  listAgentUpgrades: vi.fn(),
  reinstallAgents: vi.fn(),
  safeUpgradeAgents: vi.fn(),
  uninstallAgents: vi.fn(),
  getHostList: vi.fn(),
}))

const messageMocks = vi.hoisted(() => ({
  info: vi.fn(),
  success: vi.fn(),
  warning: vi.fn(),
  error: vi.fn(),
  confirm: vi.fn(),
}))

vi.mock('@/api/agent', () => ({
  deployAgents: apiMocks.deployAgents,
  getAgentGovernance: apiMocks.getAgentGovernance,
  getAgentInventory: apiMocks.getAgentInventory,
  getAgentList: apiMocks.getAgentList,
  getAgentUpgrade: apiMocks.getAgentUpgrade,
  listAgentUpgrades: apiMocks.listAgentUpgrades,
  reinstallAgents: apiMocks.reinstallAgents,
  safeUpgradeAgents: apiMocks.safeUpgradeAgents,
  uninstallAgents: apiMocks.uninstallAgents,
}))
vi.mock('@/api/host', () => ({ getHostList: apiMocks.getHostList }))
vi.mock('@/stores/permission', () => ({ usePermissionStore: () => ({ has: () => false }) }))
vi.mock('vue-router', () => ({
  useRoute: () => ({ query: {} }),
  useRouter: () => ({ push: vi.fn() })
}))
vi.mock('element-plus', () => ({
  ElMessage: messageMocks,
  ElMessageBox: { confirm: messageMocks.confirm },
}))

const governanceSummary = {
  currentVersion: 'opshub-agent/0.2.0',
  totalHosts: 10,
  totalAgents: 9,
  healthy: 8,
  heartbeatStale: 0,
  heartbeatMissing: 1,
  error: 1,
  inProgress: 0,
  currentVersionCount: 8,
  outdated: 0,
  unknownVersion: 1,
  notInstalled: 1,
  safeUpgradeable: 0,
  blockedUpgrade: 0,
  needsAttention: 1,
  safeUpgradeableHostIds: [],
}

const passthroughStub = { template: '<div><slot /></div>' }
const silentStub = { template: '<div />' }

const mountAgents = () => shallowMount(Agents, {
  global: {
    directives: { loading: {} },
    stubs: {
      AgentInventoryPanel: silentStub,
      AgentUpgradeTasks: false,
      AssetPageHeader: false,
      ElAlert: silentStub,
      ElButton: passthroughStub,
      ElCheckbox: passthroughStub,
      ElDialog: silentStub,
      ElDrawer: silentStub,
      ElIcon: passthroughStub,
      ElInput: silentStub,
      ElOption: silentStub,
      ElPagination: silentStub,
      ElProgress: silentStub,
      ElSelect: silentStub,
      ElSkeleton: silentStub,
      ElStep: silentStub,
      ElSteps: silentStub,
      ElTable: silentStub,
      ElTableColumn: silentStub,
      ElTabs: silentStub,
      ElTabPane: silentStub,
      ElTag: passthroughStub,
      ElTooltip: passthroughStub,
    },
  },
})

describe('Agent governance refresh', () => {
  beforeEach(() => {
    apiMocks.listAgentUpgrades.mockResolvedValue([])
    apiMocks.getAgentList.mockResolvedValue({ list: [], total: 0 })
    apiMocks.getAgentGovernance.mockResolvedValue(governanceSummary)
    apiMocks.getHostList.mockResolvedValue({ list: [] })
  })

  it('loads the reconciled list before requesting the governance summary', async () => {
    const calls: string[] = []
    let resolveList!: (value: { list: never[]; total: number }) => void
    apiMocks.getAgentList.mockImplementation(() => {
      calls.push('list')
      return new Promise(resolve => {
        resolveList = resolve
      })
    })
    apiMocks.getAgentGovernance.mockImplementation(async () => {
      calls.push('governance')
      return governanceSummary
    })

    const wrapper = mountAgents()
    await nextTick()

    expect(calls).toEqual(['list'])

    resolveList({ list: [], total: 0 })
    await flushPromises()

    expect(calls).toEqual(['list', 'governance'])
    wrapper.unmount()
  })

  it('shows Agent records without counting assets that have no record', async () => {
    const wrapper = mountAgents()
    await flushPromises()

    expect(wrapper.text()).toContain('Agent 记录')
    expect(wrapper.text()).not.toContain('无 Agent 记录')
    expect(wrapper.text()).toContain('已达目标版本 8 台')
    expect(wrapper.text()).toContain('需要处理1')

    wrapper.unmount()
  })

  it('opens the full attention filter and clears it on reset', async () => {
    const wrapper = mountAgents()
    await flushPromises()
    const button = wrapper.findAll('button.governance-card').find(card => card.text().includes('需要处理'))!
    await button.trigger('click')
    expect(apiMocks.getAgentList).toHaveBeenLastCalledWith(expect.objectContaining({
      needsAttention: true, heartbeatStatus: '', versionStatus: '', status: '',
    }))

    const setupState = (wrapper.vm as any).$?.setupState || wrapper.vm
    setupState.handleReset()
    expect(apiMocks.getAgentList).toHaveBeenLastCalledWith(expect.objectContaining({ needsAttention: undefined }))
    wrapper.unmount()
  })

  it('refreshes only the list after a filter changes', async () => {
    const calls: string[] = []
    apiMocks.getAgentList.mockImplementation(async () => {
      calls.push('list')
      return { list: [], total: 0 }
    })
    apiMocks.getAgentGovernance.mockImplementation(async () => {
      calls.push('governance')
      return governanceSummary
    })
    const wrapper = mountAgents()
    await flushPromises()
    calls.length = 0

    const setupState = (wrapper.vm as any).$?.setupState || wrapper.vm
    setupState.handleSearch()
    await flushPromises()

    expect(calls).toEqual(['list'])
    wrapper.unmount()
  })
})

describe('durable Agent upgrades', () => {
  const pendingBatch = {
    id: 41, currentVersion: 'opshub-agent/0.2.0', status: 'pending', total: 2,
    pending: 2, running: 0, success: 0, failed: 0, skipped: 0, createdAt: '2026-10-02T10:00:00Z',
    items: [{ id: 1, hostId: 11, hostName: 'linux', status: 'pending', stage: 'queued', message: '等待预检' }],
  }
  beforeEach(() => {
    vi.resetAllMocks()
    apiMocks.getAgentList.mockResolvedValue({ list: [], total: 0 })
    apiMocks.getAgentGovernance.mockResolvedValue({ ...governanceSummary, safeUpgradeable: 2, safeUpgradeableHostIds: [11, 12] })
    apiMocks.getHostList.mockResolvedValue({ list: [] })
    apiMocks.listAgentUpgrades.mockResolvedValue([])
    apiMocks.getAgentUpgrade.mockResolvedValue(pendingBatch)
    messageMocks.confirm.mockResolvedValue('confirm')
  })
  afterEach(() => { vi.useRealTimers() })

  it('restores persisted tasks after page reload, polls results, and stops after completion', async () => {
    vi.useFakeTimers()
    const finished = {
      ...pendingBatch, status: 'success', pending: 0, success: 1, skipped: 1,
      items: [
        { id: 1, hostId: 11, hostName: 'linux', status: 'success', stage: 'completed', message: '升级成功，目标版本已上报' },
        { id: 2, hostId: 12, hostName: 'windows', status: 'skipped', stage: 'precheck', message: 'WinRM 预检失败: 连接超时' },
      ],
    }
    apiMocks.listAgentUpgrades.mockResolvedValueOnce([pendingBatch]).mockResolvedValue([finished])
    apiMocks.getAgentUpgrade.mockResolvedValueOnce(pendingBatch).mockResolvedValue(finished)
    const wrapper = mountAgents()
    await flushPromises()
    expect(wrapper.get('.upgrade-task-panel .task-id').text()).toBe('#41')
    expect(wrapper.get('.upgrade-task-panel').text()).toContain('等待执行')
    expect(wrapper.get('.upgrade-task-panel').text()).toContain('已处理 0 / 2 台')
    await vi.advanceTimersByTimeAsync(2500)
    await flushPromises()
    expect(wrapper.get('.upgrade-task-panel').text()).toContain('成功 1 / 2 台')
    expect(wrapper.get('.upgrade-task-panel .result-skipped').text()).toBe('跳过 1')
    expect((wrapper.vm as any).upgradeBatch.items[1].message).toContain('WinRM')
    expect(apiMocks.safeUpgradeAgents).not.toHaveBeenCalled()
    const calls = apiMocks.getAgentUpgrade.mock.calls.length
    await vi.advanceTimersByTimeAsync(10000)
    expect(apiMocks.getAgentUpgrade).toHaveBeenCalledTimes(calls)
    wrapper.unmount()
  })

  it('uses the same request ID when retrying a lost submission response', async () => {
    apiMocks.safeUpgradeAgents.mockRejectedValueOnce(new Error('timeout')).mockResolvedValue(pendingBatch)
    const wrapper = mountAgents()
    await flushPromises()
    await (wrapper.vm as any).handleSafeUpgrade([11, 12])
    const first = apiMocks.safeUpgradeAgents.mock.calls[0][0]
    await (wrapper.vm as any).handleSafeUpgrade([12, 11])
    expect(apiMocks.safeUpgradeAgents.mock.calls[1][0].requestId).toBe(first.requestId)
    expect(first.requestId).toBeTruthy()
    expect(wrapper.get('.upgrade-task-panel .task-id').text()).toBe('#41')
    wrapper.unmount()
  })

  it('blocks repeat clicks while confirming and while a saved task is active', async () => {
    let confirm!: () => void
    messageMocks.confirm.mockImplementation(() => new Promise<void>(resolve => { confirm = resolve }))
    apiMocks.safeUpgradeAgents.mockResolvedValue(pendingBatch)
    const wrapper = mountAgents()
    await flushPromises()
    const first = (wrapper.vm as any).handleSafeUpgrade([11, 12])
    await (wrapper.vm as any).handleSafeUpgrade([11, 12])
    expect(messageMocks.confirm).toHaveBeenCalledTimes(1)
    confirm()
    await first
    await (wrapper.vm as any).handleSafeUpgrade([11, 12])
    expect(apiMocks.safeUpgradeAgents).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('does not let an older task-list response hide a newly submitted task', async () => {
    let resolveList!: (batches: unknown[]) => void
    apiMocks.listAgentUpgrades.mockImplementationOnce(() => new Promise(resolve => { resolveList = resolve }))
    apiMocks.safeUpgradeAgents.mockResolvedValue(pendingBatch)
    const wrapper = mountAgents()
    await flushPromises()
    await (wrapper.vm as any).handleSafeUpgrade([11, 12])
    resolveList([])
    await flushPromises()
    expect(wrapper.get('.upgrade-task-panel .task-id').text()).toBe('#41')
    expect((wrapper.vm as any).hasActiveUpgrade).toBe(true)
    wrapper.unmount()
  })

  it('retries progress reads after a network error and clears its timer on unmount', async () => {
    vi.useFakeTimers()
    apiMocks.listAgentUpgrades.mockRejectedValueOnce(new Error('offline')).mockResolvedValue([pendingBatch])
    const wrapper = mountAgents()
    await flushPromises()
    expect(wrapper.text()).toContain('安全升级任务')
    expect((wrapper.vm as any).upgradeLoadError).toContain('自动重试')
    await vi.advanceTimersByTimeAsync(5000)
    await flushPromises()
    expect(wrapper.get('.upgrade-task-panel .task-id').text()).toBe('#41')
    wrapper.unmount()
    const calls = apiMocks.listAgentUpgrades.mock.calls.length
    await vi.advanceTimersByTimeAsync(10000)
    expect(apiMocks.listAgentUpgrades).toHaveBeenCalledTimes(calls)
  })

  it('ignores a failed list request started before a new task was submitted', async () => {
    let rejectList!: (error: Error) => void
    apiMocks.listAgentUpgrades.mockImplementationOnce(() => new Promise((_, reject) => { rejectList = reject }))
    apiMocks.safeUpgradeAgents.mockResolvedValue(pendingBatch)
    const wrapper = mountAgents()
    await flushPromises()
    await (wrapper.vm as any).handleSafeUpgrade([11, 12])
    rejectList(new Error('obsolete request'))
    await flushPromises()
    expect((wrapper.vm as any).upgradeLoadError).toBe('')
    expect(wrapper.get('.upgrade-task-panel .task-id').text()).toBe('#41')
    wrapper.unmount()
  })

  it('keeps active work in the summary when an older task is selected', async () => {
    const history = { ...pendingBatch, id: 40, status: 'success', pending: 0, success: 2 }
    apiMocks.listAgentUpgrades.mockResolvedValue([pendingBatch, history])
    apiMocks.getAgentUpgrade.mockImplementation(async id => id === 40 ? history : pendingBatch)
    const wrapper = mountAgents()
    await flushPromises()
    await (wrapper.vm as any).selectUpgradeBatch(40)
    expect((wrapper.vm as any).upgradeBatch.id).toBe(40)
    expect(wrapper.get('.upgrade-task-panel .task-id').text()).toBe('#41')
    expect(wrapper.get('.safe-upgrade-action').attributes('aria-label')).toBe('安全升级：已有升级任务执行中')
    wrapper.unmount()
  })

  it('retains the last task result on a read failure and ignores failures from an obsolete selection', async () => {
    const history = { ...pendingBatch, id: 40, status: 'success', pending: 0, success: 2 }
    apiMocks.listAgentUpgrades.mockResolvedValue([pendingBatch, history])
    const wrapper = mountAgents()
    await flushPromises()
    apiMocks.getAgentUpgrade.mockRejectedValueOnce(new Error('offline'))
    await (wrapper.vm as any).selectUpgradeBatch(41)
    expect((wrapper.vm as any).upgradeBatch.id).toBe(41)
    expect((wrapper.vm as any).upgradeDetailError).toContain('后台任务仍会继续')
    let rejectHistory!: (error: Error) => void
    apiMocks.getAgentUpgrade.mockImplementationOnce(() => new Promise((_, reject) => { rejectHistory = reject }))
    const stale = (wrapper.vm as any).selectUpgradeBatch(40)
    await (wrapper.vm as any).selectUpgradeBatch(41)
    rejectHistory(new Error('old request failed'))
    await stale
    expect((wrapper.vm as any).upgradeBatch.id).toBe(41)
    expect((wrapper.vm as any).upgradeDetailError).toBe('')
    wrapper.unmount()
  })

  it('clears a removed task instead of retaining it through the summary fallback', async () => {
    apiMocks.listAgentUpgrades.mockResolvedValueOnce([pendingBatch]).mockResolvedValue([])
    const wrapper = mountAgents()
    await flushPromises()
    await (wrapper.vm as any).refreshUpgradeTasks()
    expect((wrapper.vm as any).upgradeBatch).toBeNull()
    expect(wrapper.find('.upgrade-task-panel').exists()).toBe(false)
    wrapper.unmount()
  })

  it('shows the exact target version and host scope before submitting', async () => {
    apiMocks.safeUpgradeAgents.mockResolvedValue(pendingBatch)
    const wrapper = mountAgents()
    await flushPromises()
    await (wrapper.vm as any).handleSafeUpgrade([11])
    const content = messageMocks.confirm.mock.calls[0][0]
    expect(content.props.version).toBe(governanceSummary.currentVersion)
    expect(content.props.scope).toBe('指定主机')
    expect(content.props.targets).toEqual([{ id: 11, name: '主机 #11' }])
    expect(apiMocks.safeUpgradeAgents.mock.calls[0][0].hostIds).toEqual([11])
    wrapper.unmount()
  })
})
