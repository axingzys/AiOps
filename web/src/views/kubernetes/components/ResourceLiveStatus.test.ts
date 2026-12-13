import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
const stream = vi.hoisted(() => ({ watch: vi.fn() }))
vi.mock('@/api/resourceEventStream', async importOriginal => ({ ...await importOriginal<typeof import('@/api/resourceEventStream')>(), watchResourceEvents: stream.watch }))
import ResourceLiveStatus from './ResourceLiveStatus.vue'

const query = { clusterIds: [2], namespace: 'team', kinds: ['Pod'] }
const mountStatus = (scope = query) => mount(ResourceLiveStatus, { props: { query: scope, active: true, ready: true }, global: { plugins: [ElementPlus] } })
describe('live resource snapshot lifecycle', () => {
  beforeEach(() => { stream.watch.mockReset(); vi.useFakeTimers() })
  afterEach(() => vi.useRealTimers())
  it('refreshes once after initialization and marks changes without mixing paginated snapshots', async () => {
    let emit!: (event: any) => void
    stream.watch.mockImplementation((_scope, signal, onEvent) => { emit = onEvent; return new Promise(resolve => signal.addEventListener('abort', () => resolve(undefined))) })
    const wrapper = mountStatus()
    await wrapper.find('button').trigger('click')
    emit({ event: 'sync-status', data: { status: 'initializing' } })
    expect(wrapper.emitted('refresh')).toBeUndefined()
    emit({ event: 'sync-status', data: { status: 'watching', refreshRequired: true } })
    emit({ event: 'resource-updated', data: { ref: { uid: 'u1' } } })
    await flushPromises()
    expect(wrapper.emitted('refresh')).toHaveLength(1)
    expect(wrapper.text()).toContain('资源有更新')
    await wrapper.findAll('button').find(button => button.text() === '读取最新结果')!.trigger('click')
    expect(wrapper.emitted('refresh')).toHaveLength(2)
    wrapper.unmount()
  })
  it('clears results after permission change and never reconnects the old scope', async () => {
    let emit!: (event: any) => void
    stream.watch.mockImplementation((_scope, signal, onEvent) => { emit = onEvent; return new Promise(resolve => signal.addEventListener('abort', () => resolve(undefined))) })
    const wrapper = mountStatus()
    await wrapper.find('button').trigger('click')
    emit({ event: 'authorization-changed', data: {} })
    await flushPromises(); await vi.advanceTimersByTimeAsync(10000)
    expect(wrapper.emitted('invalidate')).toHaveLength(1)
    expect(stream.watch).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('授权已变化')
    wrapper.unmount()
  })
  it('rebuilds an expired snapshot with backoff and no replay token', async () => {
    let emit!: (event: any) => void
    stream.watch.mockImplementation((_scope, signal, onEvent) => { emit = onEvent; return new Promise(resolve => signal.addEventListener('abort', () => resolve(undefined))) })
    const wrapper = mountStatus()
    await wrapper.find('button').trigger('click')
    emit({ event: 'resync-required', data: { reason: 'expired' } })
    await flushPromises()
    expect(wrapper.emitted('invalidate')).toHaveLength(1)
    expect(stream.watch).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1000)
    expect(stream.watch).toHaveBeenCalledTimes(2)
    expect(stream.watch.mock.calls[1][0]).toEqual({ clusterId: 2, namespace: 'team', kinds: ['Pod'] })
    wrapper.unmount()
  })
  it('requires a single cluster and explicit namespace', () => {
    const wrapper = mountStatus({ ...query, clusterIds: [2, 3], namespace: '' })
    expect(wrapper.find('button').attributes('disabled')).toBeDefined()
    expect(stream.watch).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})
