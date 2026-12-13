import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus, { ElMessage } from 'element-plus'
import { afterEach, describe, expect, it, vi } from 'vitest'
import ScheduleDialog from './ScheduleDialog.vue'

const mocks = vi.hoisted(() => ({
  getHostList: vi.fn(),
  listSiteGatewayOptions: vi.fn(),
  getAlertChannels: vi.fn(),
  getAlertReceivers: vi.fn(),
  createHostInspectionSchedule: vi.fn(),
  updateHostInspectionSchedule: vi.fn(),
}))

vi.mock('@/api/host', () => ({ getHostList: mocks.getHostList }))
vi.mock('@/api/agent', () => ({ listSiteGatewayOptions: mocks.listSiteGatewayOptions }))
vi.mock('@/api/alert-config', () => ({
  getAlertChannels: mocks.getAlertChannels,
  getAlertReceivers: mocks.getAlertReceivers,
}))
vi.mock('@/api/hostInspection', () => ({
  createHostInspectionSchedule: mocks.createHostInspectionSchedule,
  updateHostInspectionSchedule: mocks.updateHostInspectionSchedule,
}))

afterEach(() => {
  vi.restoreAllMocks()
  Object.values(mocks).forEach(fn => fn.mockReset())
})

describe('ScheduleDialog site-gateway target mode', () => {
  it('prefills initialSiteGateway, warns when offline, and submits site_gateways schedule payload', async () => {
    const gateway = {
      id: 3,
      name: 'zhxf-93',
      enabled: true,
      online: false,
      hostCount: 5,
      selfHostId: 102,
      selfHostName: 'zhxf-gw',
      selfHostIp: '10.42.188.93',
    }
    mocks.getHostList.mockResolvedValue({ list: [], total: 0 })
    mocks.listSiteGatewayOptions.mockResolvedValue([gateway])
    mocks.getAlertChannels.mockResolvedValue([])
    mocks.getAlertReceivers.mockResolvedValue([])
    mocks.createHostInspectionSchedule.mockResolvedValue({ id: 12 })
    vi.spyOn(ElMessage, 'success').mockImplementation(() => ({}) as never)

    const wrapper = mount(ScheduleDialog, {
      props: {
        modelValue: true,
        initialSiteGateway: gateway,
      },
      global: {
        plugins: [ElementPlus],
        stubs: {
          ElDialog: { template: '<div class="dialog-stub"><slot /><slot name="footer" /></div>' },
          InspectionTemplateSelect: { template: '<div />' },
        },
      },
    })
    await flushPromises()

    expect(wrapper.text()).toContain('当前覆盖 1 个站点，共 6 台主机')
    expect(wrapper.text()).toContain('当前离线或已停用')

    const saveBtn = wrapper.findAll('button').find(btn => btn.text().trim() === '保存')
    expect(saveBtn).toBeDefined()
    await saveBtn!.trigger('click')
    await flushPromises()

    expect(mocks.createHostInspectionSchedule).toHaveBeenCalledWith(expect.objectContaining({
      name: 'zhxf-93 定时巡检',
      targetType: 'site_gateways',
      hostIds: [],
      siteGatewayIds: [3],
      includeGatewaySelf: true,
    }))
    expect(wrapper.emitted('saved')).toHaveLength(1)
    wrapper.unmount()
  })
})
