import ElementPlus from 'element-plus'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { describe, expect, it, vi, afterEach } from 'vitest'
import MetadataSyncPanel from './MetadataSyncPanel.vue'
const mocks = vi.hoisted(() => ({ enqueueMetadata: vi.fn(), listMetadataTasks: vi.fn(), retryMetadataTasks: vi.fn() }))
vi.mock('@/api/databaseWorkbench', () => mocks)
const catalog = (databaseName: string, permissions = 257) => ({ databaseName, permissions, allowsConnections: true, hasConnectPrivilege: true, isTemplate: false })
afterEach(() => { vi.clearAllMocks(); vi.useRealTimers() })
describe('per-database background sync panel', () => {
  it('excludes ungranted and template databases and reports partial success', async () => {
    mocks.listMetadataTasks.mockResolvedValue([{ ID: 1, batchId: 'b', databaseName: 'A', status: 'success', progress: 100, attempts: 1 }, { ID: 2, batchId: 'b', databaseName: 'B', status: 'failed', progress: 100, attempts: 1 }])
    mocks.enqueueMetadata.mockResolvedValue({ batchId: 'b' })
    const wrapper = shallowMount(MetadataSyncPanel, { global: { plugins: [ElementPlus] }, props: { instanceId: 1, canSync: true, databases: [catalog('A'), catalog('B'), catalog('C', 1), { ...catalog('template1'), isTemplate: true }] as any } })
    await flushPromises()
    const state = (wrapper.vm as any).$.setupState
    expect(state.eligible).toEqual(['A', 'B'])
    expect(state.statusText).toBe('部分成功')
    expect(state.percentage).toBe(100)
    expect(wrapper.emitted('completed')).toHaveLength(1)
    await state.start(state.eligible)
    expect(mocks.enqueueMetadata).toHaveBeenCalledWith(1, ['A', 'B'])
    await state.retry()
    expect(mocks.retryMetadataTasks).toHaveBeenCalledWith(1, 'b')
    wrapper.unmount()
  })
  it('ignores task responses belonging to a previous instance', async () => {
    let finish!: (value: unknown) => void
    mocks.listMetadataTasks.mockImplementation((id) => id === 1 ? new Promise(resolve => { finish = resolve }) : Promise.resolve([]))
    const wrapper = shallowMount(MetadataSyncPanel, { global: { plugins: [ElementPlus] }, props: { instanceId: 1, canSync: false, databases: [] } })
    await wrapper.setProps({ instanceId: 2 }); await flushPromises()
    finish([{ ID: 1, databaseName: 'private', status: 'failed', progress: 100 }]); await flushPromises()
    expect((wrapper.vm as any).$.setupState.tasks).toEqual([])
    wrapper.unmount()
  })
  it('continues polling with the drawer closed and never enqueues an unmanageable database', async () => {
    vi.useFakeTimers()
    mocks.listMetadataTasks.mockResolvedValueOnce([{ ID: 1, batchId: 'b', databaseName: 'A', status: 'running', progress: 10, attempts: 1 }]).mockResolvedValue([{ ID: 1, batchId: 'b', databaseName: 'A', status: 'success', progress: 100, attempts: 1 }])
    mocks.enqueueMetadata.mockResolvedValue({ batchId: 'b' })
    const wrapper = shallowMount(MetadataSyncPanel, { global: { plugins: [ElementPlus] }, props: { instanceId: 1, canSync: true, databases: [catalog('A'), catalog('B', 1)] as any } })
    await flushPromises()
    const state = (wrapper.vm as any).$.setupState
    expect(state.drawerOpen).toBe(false)
    await vi.advanceTimersByTimeAsync(2500); await flushPromises()
    expect(mocks.listMetadataTasks).toHaveBeenCalledTimes(2)
    expect(wrapper.emitted('completed')).toHaveLength(1)
    await state.start(['A', 'B', 'unknown', 'A'])
    expect(mocks.enqueueMetadata).toHaveBeenCalledWith(1, ['A'])
    wrapper.unmount()
  })
})
