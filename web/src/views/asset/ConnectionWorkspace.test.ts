import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import ConnectionWorkspace from './ConnectionWorkspace.vue'
import { PERMISSION } from '@/utils/permission'

const apiMocks = vi.hoisted(() => ({
  createDesktopSession: vi.fn(),
  getHostList: vi.fn(),
  getGroupNavigation: vi.fn(),
  getUserHostPermissions: vi.fn(),
}))

const routerMocks = vi.hoisted(() => ({ push: vi.fn() }))
const messageMocks = vi.hoisted(() => ({
  error: vi.fn(),
  warning: vi.fn(),
}))

vi.mock('@/api/host', () => ({
  createDesktopSession: apiMocks.createDesktopSession,
  getHostList: apiMocks.getHostList,
}))
vi.mock('@/api/assetGroup', () => ({ getGroupNavigation: apiMocks.getGroupNavigation }))
vi.mock('@/api/assetPermission', () => ({ getUserHostPermissions: apiMocks.getUserHostPermissions }))
vi.mock('vue-router', () => ({ useRouter: () => routerMocks }))
vi.mock('element-plus', () => ({ ElMessage: messageMocks }))

interface TestHost {
  id: number
  name: string
  ip: string
  osType: string
  status: number
  statusText: string
  collectStatus: string
  collectStatusText: string
  managementMode: string
  userPermissions: number
}

const passthroughStub = { template: '<div><slot /></div>' }
const inlineStub = { template: '<span><slot /></span>' }
const silentStub = { template: '<div />' }

const mountWorkspace = (row: TestHost) => {
  const tableColumnStub = defineComponent({
    setup(_, { slots }) {
      return () => h('div', slots.default?.({ row }))
    },
  })

  apiMocks.getHostList.mockResolvedValue({ list: [row] })
  return mount(ConnectionWorkspace, {
    attachTo: document.body,
    global: {
      stubs: {
        AssetGroupNavigation: silentStub,
        ElButton: { props: ['disabled'], template: '<button :disabled="disabled"><slot /></button>' },
        ElEmpty: silentStub,
        ElIcon: passthroughStub,
        ElInput: silentStub,
        ElOption: silentStub,
        ElSelect: silentStub,
        ElTabPane: silentStub,
        ElTable: passthroughStub,
        ElTableColumn: tableColumnStub,
        ElTabs: passthroughStub,
        ElTag: inlineStub,
        ElTooltip: passthroughStub,
        ElTree: silentStub,
      },
      directives: { loading: {} },
    },
  })
}

const onlineHost = (collectStatus = 'online'): TestHost => ({
  id: 1,
  name: 'host-1',
  ip: '192.0.2.10',
  osType: 'linux',
  status: 1,
  statusText: '在线',
  collectStatus,
  collectStatusText: collectStatus === 'online' ? '在线' : '离线',
  managementMode: 'ssh',
  userPermissions: PERMISSION.ALL,
})

describe('ConnectionWorkspace status presentation', () => {
  beforeEach(() => {
    localStorage.clear()
    apiMocks.getGroupNavigation.mockResolvedValue({ groups: [], hostCount: 1, ungroupedHostCount: 1 })
    apiMocks.getUserHostPermissions.mockResolvedValue({ permissions: 0 })
  })

  it('shows online only once when host and collection states agree', async () => {
    const wrapper = mountWorkspace(onlineHost())
    await flushPromises()

    const status = wrapper.get('.status-stack')
    expect(status.text()).toBe('在线')
    expect(status.find('.status-subtext').exists()).toBe(false)
    wrapper.unmount()
  })

  it('keeps a collection warning when it differs from the host state', async () => {
    const wrapper = mountWorkspace(onlineHost('offline'))
    await flushPromises()

    const status = wrapper.get('.status-stack')
    expect(status.text()).toContain('在线')
    expect(status.get('.status-subtext').text()).toBe('采集离线')
    wrapper.unmount()
  })

  it('gates operations with the list row mask and skips individual permission requests', async () => {
    const wrapper = mountWorkspace({ ...onlineHost(), userPermissions: PERMISSION.VIEW })
    await flushPromises()

    const [ssh, desktop, detail] = wrapper.findAll('.table-actions .action-button')
    expect((ssh.element as HTMLButtonElement).disabled).toBe(true)
    expect((desktop.element as HTMLButtonElement).disabled).toBe(true)
    expect((detail.element as HTMLButtonElement).disabled).toBe(false)
    expect(apiMocks.getUserHostPermissions).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})
