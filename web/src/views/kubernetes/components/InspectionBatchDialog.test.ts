import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { beforeEach, describe, expect, it, vi } from 'vitest'
const api = vi.hoisted(() => ({ create: vi.fn(), get: vi.fn() }))
vi.mock('@/api/resourceOperations', async importOriginal => ({ ...await importOriginal<typeof import('@/api/resourceOperations')>(), createInspectionBatch: api.create, getInspectionBatch: api.get }))
import InspectionBatchDialog from './InspectionBatchDialog.vue'
const mountDialog = () => mount(InspectionBatchDialog, { props: { modelValue: true, clusters: [{ id: 2, name: 'prod' }, { id: 3, name: 'team' }] as any, initialClusterIds: [2, 3, 99] }, global: { plugins: [ElementPlus], stubs: { ElDialog: { template: '<section><slot /><slot name="footer" /></section>' } } } })
describe('inspection batch partial outcomes', () => {
  beforeEach(() => { api.create.mockReset(); api.get.mockReset() })
  it('keeps failed children visible and links successful children to their durable tasks', async () => {
    api.create.mockResolvedValue({ id: 'batch-1', status: 'PartialFailed', children: [{ clusterId: 2, operationId: 'op-2', status: 'Succeeded' }, { clusterId: 3, operationId: 'op-3', status: 'Failed', errorCode: 'Forbidden', errorMessage: '无巡检权限' }] })
    const wrapper = mountDialog()
    await wrapper.findAll('button').find(button => button.text() === '提交巡检批次')!.trigger('click'); await flushPromises()
    expect(api.create.mock.calls[0][0].clusterIds).toEqual([2, 3])
    expect(wrapper.text()).toContain('部分失败')
    expect(wrapper.text()).toContain('无巡检权限')
    expect(wrapper.findAll('button').filter(button => button.text() === '查看进度')).toHaveLength(2)
    await wrapper.findAll('button').find(button => button.text() === '查看进度')!.trigger('click')
    expect(wrapper.emitted('operation')).toEqual([['op-2']])
    wrapper.unmount()
  })
  it('reuses the original idempotency key if submission results were lost', async () => {
    api.create.mockRejectedValue(new Error('连接中断'))
    const wrapper = mountDialog()
    const submit = wrapper.findAll('button').find(button => button.text() === '提交巡检批次')!
    await submit.trigger('click'); await flushPromises()
    await submit.trigger('click'); await flushPromises()
    expect(api.create.mock.calls).toHaveLength(2)
    expect(api.create.mock.calls[0][0].idempotencyKey).toBe(api.create.mock.calls[1][0].idempotencyKey)
    wrapper.unmount()
  })
})
