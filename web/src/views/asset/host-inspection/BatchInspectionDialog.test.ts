import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus, { ElMessage } from 'element-plus'
import { afterEach, describe, expect, it, vi } from 'vitest'
import BatchInspectionDialog from './BatchInspectionDialog.vue'

const mocks = vi.hoisted(() => ({
  batchRunHostInspection: vi.fn(),
}))

vi.mock('@/api/hostInspection', () => ({
  batchRunHostInspection: mocks.batchRunHostInspection,
}))

vi.mock('@/utils/idempotency', () => ({
  createIdempotencyKey: () => 'idem-site-1',
}))

afterEach(() => {
  vi.restoreAllMocks()
  mocks.batchRunHostInspection.mockReset()
})

describe('BatchInspectionDialog site-gateway mode', () => {
  it('prefills site gateway remark, warns when offline without blocking, and submits siteGatewayIds', async () => {
    mocks.batchRunHostInspection.mockResolvedValue({
      batchId: 88,
      acceptedHostCount: 6,
      skippedHostCount: 0,
      warnings: ['站点网关「zhxf-93」当前离线或联系超时，本次巡检将基于平台最近上报的快照数据执行'],
    })
    const warnSpy = vi.spyOn(ElMessage, 'warning').mockImplementation(() => ({}) as never)
    const successSpy = vi.spyOn(ElMessage, 'success').mockImplementation(() => ({}) as never)

    const wrapper = mount(BatchInspectionDialog, {
      props: {
        modelValue: true,
        siteGateway: {
          id: 3,
          name: 'zhxf-93',
          enabled: true,
          online: false,
          hostCount: 5,
          selfHostId: 102,
          selfHostName: 'zhxf-gw',
          selfHostIp: '10.42.188.93',
        },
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

    expect(wrapper.text()).toContain('站点「zhxf-93」 · 共 6 台主机')
    expect(wrapper.text()).toContain('离线或联系超时')

    const startBtn = wrapper.findAll('button').find(btn => btn.text().includes('开始巡检'))
    expect(startBtn).toBeDefined()
    expect(startBtn?.attributes('disabled')).toBeUndefined()

    await startBtn!.trigger('click')
    await flushPromises()

    expect(mocks.batchRunHostInspection).toHaveBeenCalledWith(expect.objectContaining({
      siteGatewayIds: [3],
      includeGatewaySelf: true,
      mode: 'quick',
      remark: '站点巡检：zhxf-93',
    }))
    expect(warnSpy).toHaveBeenCalledTimes(1)
    expect(successSpy).toHaveBeenCalledTimes(1)
    expect(wrapper.emitted('created')?.[0]).toEqual([expect.objectContaining({ batchId: 88 })])
    wrapper.unmount()
  })

  it('excludes gateway self host when checkbox is unchecked', async () => {
    mocks.batchRunHostInspection.mockResolvedValue({ batchId: 89, acceptedHostCount: 5, skippedHostCount: 0 })
    vi.spyOn(ElMessage, 'success').mockImplementation(() => ({}) as never)

    const wrapper = mount(BatchInspectionDialog, {
      props: {
        modelValue: true,
        siteGateway: {
          id: 3,
          name: 'zhxf-93',
          enabled: true,
          online: true,
          hostCount: 5,
          selfHostId: 102,
          selfHostName: 'zhxf-gw',
          selfHostIp: '10.42.188.93',
        },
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

    const checkbox = wrapper.find('input[type="checkbox"]')
    await checkbox.setValue(false)
    await flushPromises()
    expect(wrapper.text()).toContain('站点「zhxf-93」 · 共 5 台主机')

    const startBtn = wrapper.findAll('button').find(btn => btn.text().includes('开始巡检'))
    await startBtn!.trigger('click')
    await flushPromises()

    expect(mocks.batchRunHostInspection).toHaveBeenCalledWith(expect.objectContaining({
      siteGatewayIds: [3],
      includeGatewaySelf: false,
    }))
    wrapper.unmount()
  })
})
