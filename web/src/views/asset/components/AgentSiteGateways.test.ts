import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import AgentSiteGateways from './AgentSiteGateways.vue'

const api = vi.hoisted(() => ({
  listSiteGateways: vi.fn(),
  listSiteGatewayOptions: vi.fn(),
  listSiteGatewayHosts: vi.fn(),
  deleteSiteGateway: vi.fn(),
  enableSiteGateway: vi.fn(),
  createSiteGateway: vi.fn(),
  rotateSiteGateway: vi.fn(),
  bindSiteGatewayHost: vi.fn(),
  setSiteGatewaySelfHost: vi.fn(),
  listSiteGatewayInstallers: vi.fn(),
  listSiteGatewayUpgradeHistory: vi.fn(),
  preflightSiteGatewayHost: vi.fn(),
  preflightSiteGatewayDesktop: vi.fn(),
  upgradeSiteGateway: vi.fn(),
}))

vi.mock('@/api/agent', () => api)
vi.mock('@/api/host', () => ({ getHostList: vi.fn().mockResolvedValue({ list: [] }) }))

const dropdownStub = {
  template: '<div class="dropdown-stub"><slot /><slot name="dropdown" /></div>',
  emits: ['command'],
}
const dropdownMenuStub = { template: '<div class="dropdown-menu-stub"><slot /></div>' }
const dropdownItemStub = {
  props: ['command', 'disabled'],
  template: '<button type="button" class="dropdown-item-stub" :disabled="disabled" @click="!disabled && $parent.$parent.$emit(\'command\', command)"><slot /></button>',
}

function mountWorkspace(gatewayId?: number) {
  return mount(AgentSiteGateways, {
    props: { active: true, gatewayId },
    global: {
      plugins: [ElementPlus],
      stubs: {
        RouterLink: { template: '<a><slot /></a>' },
        ElDropdown: dropdownStub,
        ElDropdownMenu: dropdownMenuStub,
        ElDropdownItem: dropdownItemStub,
        BatchInspectionDialog: {
          name: 'BatchInspectionDialog',
          props: ['modelValue', 'siteGateway'],
          emits: ['update:modelValue', 'created'],
          template: '<div class="batch-inspection-dialog-stub" :data-gateway-id="siteGateway?.id" />',
        },
        ScheduleDialog: {
          name: 'ScheduleDialog',
          props: ['modelValue', 'initialSiteGateway'],
          emits: ['update:modelValue', 'saved'],
          template: '<div class="schedule-dialog-stub" :data-gateway-id="initialSiteGateway?.id" />',
        },
        BatchProgressDrawer: {
          name: 'BatchProgressDrawer',
          props: ['modelValue', 'batchId'],
          template: '<div class="batch-progress-drawer-stub" :data-batch-id="batchId" />',
        },
        ReportDetailDrawer: true,
      },
    },
  })
}

describe('AgentSiteGateways deletion', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    api.listSiteGateways.mockReset()
    api.listSiteGatewayHosts.mockReset().mockResolvedValue([])
    api.deleteSiteGateway.mockReset().mockResolvedValue(null)
  })

  it('blocks deletion when gateway is enabled, has hosts, or has self host', async () => {
    api.listSiteGateways.mockResolvedValue([
      { id: 1, name: 'enabled-gw', url: 'https://10.0.0.1', enabled: true, online: true, hostCount: 0 },
      { id: 2, name: 'bound-gw', url: 'https://10.0.0.2', enabled: false, online: false, hostCount: 1 },
      { id: 3, name: 'self-gw', url: 'https://10.0.0.3', enabled: false, online: false, hostCount: 0, selfHostId: 102 },
    ])

    const w1 = mountWorkspace(1)
    await flushPromises()
    const item1 = w1.findAll('.dropdown-item-stub').find(btn => btn.text().includes('删除网关'))
    expect(item1?.text()).toBe('删除网关（需先停用）')
    expect(item1?.attributes('disabled')).toBeDefined()
    w1.unmount()

    const w2 = mountWorkspace(2)
    await flushPromises()
    const item2 = w2.findAll('.dropdown-item-stub').find(btn => btn.text().includes('删除网关'))
    expect(item2?.text()).toBe('删除网关（需先解绑主机）')
    expect(item2?.attributes('disabled')).toBeDefined()
    w2.unmount()

    const w3 = mountWorkspace(3)
    await flushPromises()
    const item3 = w3.findAll('.dropdown-item-stub').find(btn => btn.text().includes('删除网关'))
    expect(item3?.text()).toBe('删除网关（需先解除本机关联）')
    expect(item3?.attributes('disabled')).toBeDefined()
    w3.unmount()
  })

  it('confirms and deletes a disabled unbound gateway and switches selection', async () => {
    const remaining = { id: 3, name: 'zhxf-93', url: 'https://10.42.188.93:18443', enabled: true, online: true, hostCount: 1 }
    const disabled = { id: 2, name: 'zhxf', url: 'https://10.42.188.92:18443', enabled: false, online: false, hostCount: 0 }
    api.listSiteGateways
      .mockResolvedValueOnce([remaining, disabled])
      .mockResolvedValueOnce([remaining])
    const confirmSpy = vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm' as never)

    const wrapper = mountWorkspace(2)
    await flushPromises()
    const deleteBtn = wrapper.findAll('.dropdown-item-stub').find(btn => btn.text() === '删除网关')
    expect(deleteBtn).toBeDefined()
    expect(deleteBtn?.attributes('disabled')).toBeUndefined()

    await deleteBtn!.trigger('click')
    await flushPromises()

    expect(confirmSpy).toHaveBeenCalledTimes(1)
    expect(api.deleteSiteGateway).toHaveBeenCalledWith(2)
    expect(wrapper.emitted('changed')).toHaveLength(1)
    expect(wrapper.emitted('select')?.[0]).toEqual([3])
    wrapper.unmount()
  })

  it('opens site batch inspection and schedule dialogs from gateway detail actions', async () => {
    api.listSiteGateways.mockResolvedValue([
      {
        id: 3,
        name: 'zhxf-93',
        url: 'https://10.42.188.93:18443',
        enabled: true,
        online: true,
        hostCount: 5,
        selfHostId: 102,
        selfHostName: 'zhxf-gw',
        selfHostIp: '10.42.188.93',
      },
      {
        id: 4,
        name: 'empty-gw',
        url: 'https://10.42.188.94:18443',
        enabled: true,
        online: true,
        hostCount: 0,
      },
    ])

    const wrapper = mountWorkspace(3)
    await flushPromises()

    const inspectBtn = wrapper.findAll('button').find(btn => btn.text().includes('巡检本站点') && !btn.text().includes('定时'))
    const scheduleBtn = wrapper.findAll('button').find(btn => btn.text().includes('定时巡检本站点'))
    expect(inspectBtn).toBeDefined()
    expect(scheduleBtn).toBeDefined()
    expect(inspectBtn?.attributes('disabled')).toBeUndefined()

    await inspectBtn!.trigger('click')
    await flushPromises()
    const batchDialog = wrapper.find('.batch-inspection-dialog-stub')
    expect(batchDialog.exists()).toBe(true)
    expect(batchDialog.attributes('data-gateway-id')).toBe('3')

    await scheduleBtn!.trigger('click')
    await flushPromises()
    const scheduleDialog = wrapper.find('.schedule-dialog-stub')
    expect(scheduleDialog.exists()).toBe(true)
    expect(scheduleDialog.attributes('data-gateway-id')).toBe('3')
    wrapper.unmount()

    const emptyWrapper = mountWorkspace(4)
    await flushPromises()
    const emptyInspectBtn = emptyWrapper.findAll('button').find(btn => btn.text().includes('巡检本站点') && !btn.text().includes('定时'))
    expect(emptyInspectBtn?.attributes('disabled')).toBeDefined()
    emptyWrapper.unmount()
  })

  it('filters member hosts by status pills, runs batch maintenance preflight, and opens check dialog from pill', async () => {
    const nowIso = new Date().toISOString()
    api.listSiteGateways.mockResolvedValue([
      {
        id: 10,
        name: 'zhxf-93',
        url: 'https://10.42.188.93:18443',
        enabled: true,
        online: true,
        hostCount: 2,
        version: '0.1.3',
        upgradeVersion: '0.1.3',
        upgradeMode: 'online',
        updaterStatus: 'ready',
      },
    ])
    api.listSiteGatewayHosts.mockResolvedValue([
      { id: 101, name: 'zhxf-152', ip: '10.42.188.152', osType: 'linux', lastReportAt: nowIso },
      { id: 102, name: 'zhxf-153', ip: '10.42.188.153', osType: 'windows', desktopEnabled: false },
    ])
    api.preflightSiteGatewayHost
      .mockReset()
      .mockResolvedValueOnce(null)
      .mockRejectedValueOnce({ response: { data: { message: 'WinRM 端口不可达' } } })

    const wrapper = mountWorkspace(10)
    await flushPromises()

    // Quick filter pills: 全部 2, 已上报 1, 未上报 1 (no 预检异常 yet)
    const pillTexts = () => wrapper.findAll('.gateway-filter-pill').map(btn => btn.text().replace(/\s+/g, ' ').trim())
    expect(pillTexts()).toEqual(['全部 2', '已上报 1', '未上报 1'])

    // Filter to 已上报 -> only 101 remains
    await wrapper.findAll('.gateway-filter-pill')[1].trigger('click')
    await flushPromises()
    expect(wrapper.find('.gateway-members-table').text()).toContain('zhxf-152')
    expect(wrapper.find('.gateway-members-table').text()).not.toContain('zhxf-153')

    // Filter to 未上报 -> only 102 remains
    await wrapper.findAll('.gateway-filter-pill')[2].trigger('click')
    await flushPromises()
    expect(wrapper.find('.gateway-members-table').text()).toContain('zhxf-153')
    expect(wrapper.find('.gateway-members-table').text()).not.toContain('zhxf-152')

    // Back to 全部 and run 批量维护预检 across both hosts
    await wrapper.findAll('.gateway-filter-pill')[0].trigger('click')
    await flushPromises()
    const batchBtn = wrapper.findAll('button').find(btn => btn.text().includes('批量维护预检'))
    expect(batchBtn).toBeDefined()
    await batchBtn!.trigger('click')
    await flushPromises()

    expect(api.preflightSiteGatewayHost).toHaveBeenCalledTimes(2)
    expect(api.preflightSiteGatewayHost).toHaveBeenNthCalledWith(1, 101)
    expect(api.preflightSiteGatewayHost).toHaveBeenNthCalledWith(2, 102)

    // 预检异常 pill appears with count 1
    expect(pillTexts()).toEqual(['全部 2', '已上报 1', '未上报 1', '预检异常 1'])

    // Filter to 预检异常 -> only failed host 102 remains
    await wrapper.findAll('.gateway-filter-pill')[3].trigger('click')
    await flushPromises()
    expect(wrapper.find('.gateway-members-table').text()).toContain('zhxf-153')
    expect(wrapper.find('.gateway-members-table').text()).not.toContain('zhxf-152')

    // Clicking the status pill opens the preflight dialog
    const statusPillBtn = wrapper.find('.gateway-check-pill-btn')
    expect(statusPillBtn.exists()).toBe(true)
    await statusPillBtn.trigger('click')
    await flushPromises()
    expect(document.body.textContent).toContain('WinRM 端口不可达')

    wrapper.unmount()
  })

  it('hydrates persisted maintenance and desktop preflight results on reload', async () => {
    const checkedAt = new Date(Date.now() - 5 * 60 * 1000).toISOString()
    api.listSiteGateways.mockResolvedValue([
      {
        id: 30,
        name: 'zhxf-93',
        url: 'https://10.42.188.93:18443',
        enabled: true,
        online: true,
        hostCount: 2,
        selfHostId: 300,
        selfHostName: 'gw-win',
        selfHostIp: '10.42.188.93',
        selfHostRdpEnabled: true,
        selfDesktopPreflight: { status: 'passed', message: '经 zhxf-93 访问 RDP 端口成功', checkedAt },
      },
    ])
    api.listSiteGatewayHosts.mockResolvedValue([
      {
        id: 301,
        name: 'host-ok',
        ip: '10.42.188.95',
        osType: 'linux',
        lastReportAt: checkedAt,
        maintenancePreflight: { status: 'passed', message: '维护连接和站点 HTTPS 回连检查通过。', checkedAt },
      },
      {
        id: 302,
        name: 'host-fail',
        ip: '10.42.188.96',
        osType: 'windows',
        desktopEnabled: true,
        lastReportAt: checkedAt,
        maintenancePreflight: { status: 'failed', message: 'WinRM 认证失败', checkedAt },
        desktopPreflight: { status: 'passed', message: '经 zhxf-93 访问 RDP 端口成功', checkedAt },
      },
    ])

    const wrapper = mountWorkspace(30)
    await flushPromises()

    // Persisted failure immediately populates 预检异常 pill without re-running preflight
    const pillTexts = wrapper.findAll('.gateway-filter-pill').map(btn => btn.text().replace(/\s+/g, ' ').trim())
    expect(pillTexts).toEqual(['全部 2', '已上报 2', '未上报 0', '预检异常 1'])
    expect(wrapper.find('.gateway-members-table').text()).toContain('通过')
    expect(wrapper.find('.gateway-members-table').text()).toContain('失败')
    expect(wrapper.find('.gateway-members-table').text()).toContain('5 分钟前')

    // Opening self desktop preflight shows hydrated persisted passed result
    const selfPreflightBtn = wrapper.findAll('button').find(btn => btn.text().includes('本机桌面预检'))
    expect(selfPreflightBtn).toBeDefined()
    await selfPreflightBtn!.trigger('click')
    await flushPromises()
    expect(document.body.textContent).toContain('经 zhxf-93 访问 RDP 端口成功')

    wrapper.unmount()
  })

  it('shows actionable empty state for enabled empty gateway and hides bind CTA when disabled', async () => {
    api.listSiteGateways.mockResolvedValue([
      { id: 21, name: 'enabled-empty', url: 'https://10.0.0.21', enabled: true, online: true, hostCount: 0 },
      { id: 22, name: 'disabled-empty', url: 'https://10.0.0.22', enabled: false, online: false, hostCount: 0 },
    ])
    api.listSiteGatewayHosts.mockResolvedValue([])

    const wEnabled = mountWorkspace(21)
    await flushPromises()
    expect(wEnabled.find('.gateway-members-empty').text()).toContain('暂无接入主机')
    expect(wEnabled.find('.gateway-members-empty').text()).toContain('绑定接入主机')
    // 安装与登记 moved into overflow menu
    const installItem = wEnabled.findAll('.dropdown-item-stub').find(btn => btn.text() === '安装与登记')
    expect(installItem).toBeDefined()
    wEnabled.unmount()

    const wDisabled = mountWorkspace(22)
    await flushPromises()
    expect(wDisabled.find('.gateway-members-empty').text()).toContain('暂无接入主机')
    expect(wDisabled.find('.gateway-members-empty').text()).not.toContain('绑定接入主机')
    wDisabled.unmount()
  })
})
