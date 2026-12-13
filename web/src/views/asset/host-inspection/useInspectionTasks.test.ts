import { defineComponent, reactive, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useInspectionTasks } from './useInspectionTasks'
import type { HostInspectionTaskQuery, HostInspectionTaskVO } from '@/api/hostInspection'

const api = vi.hoisted(() => ({ getHostInspectionTasks: vi.fn() }))
vi.mock('@/api/hostInspection', () => api)
const row = (status = 'running', id = 1) => ({ id, kind: 'report', status }) as HostInspectionTaskVO
const result = (status = 'running', id = 1) => ({ list: [row(status, id)], total: 1 })
function setup() {
  const query = reactive<HostInspectionTaskQuery>({ page: 1, pageSize: 10, keyword: '' })
  const active = ref(true)
  let state!: ReturnType<typeof useInspectionTasks>
  const wrapper = mount(defineComponent({ setup() { state = useInspectionTasks(query, active); return () => null } }))
  return { query, active, wrapper, get state() { return state } }
}
const tick = async (ms: number) => { await vi.advanceTimersByTimeAsync(ms); await flushPromises() }

describe('inspection task list refresh', () => {
  beforeEach(() => { vi.useFakeTimers(); api.getHostInspectionTasks.mockReset() })
  afterEach(() => { vi.useRealTimers() })
  it('polls active tasks and stops after completion', async () => {
    api.getHostInspectionTasks.mockResolvedValueOnce(result()).mockResolvedValue(result('success'))
    const view = setup()
    await tick(200)
    expect(view.state.tasks.value[0]?.status).toBe('running')
    await tick(5000)
    expect(view.state.tasks.value[0]?.status).toBe('success')
    await tick(10000)
    expect(api.getHostInspectionTasks).toHaveBeenCalledTimes(2)
    view.wrapper.unmount()
  })
  it('serializes requests and discards results from an old filter', async () => {
    let resolve!: (value: ReturnType<typeof result>) => void
    api.getHostInspectionTasks.mockImplementationOnce(() => new Promise(done => { resolve = done })).mockResolvedValue(result('success', 2))
    const view = setup()
    await tick(200)
    view.query.keyword = 'new'
    await tick(250)
    expect(api.getHostInspectionTasks).toHaveBeenCalledTimes(1)
    resolve(result('success', 1))
    await flushPromises()
    expect(view.state.tasks.value).toEqual([])
    await tick(1)
    expect(api.getHostInspectionTasks).toHaveBeenCalledTimes(2)
    expect(api.getHostInspectionTasks.mock.calls[1]?.[0].keyword).toBe('new')
    expect(view.state.tasks.value[0]?.id).toBe(2)
    view.wrapper.unmount()
  })
  it('keeps visible results after a network failure and retries', async () => {
    api.getHostInspectionTasks.mockResolvedValueOnce(result()).mockRejectedValueOnce(new Error('连接中断')).mockResolvedValue(result('success'))
    const view = setup()
    await tick(200)
    await tick(5000)
    expect(view.state.tasks.value).toHaveLength(1)
    expect(view.state.error.value).toBe('连接中断')
    await tick(5000)
    expect(view.state.error.value).toBe('')
    expect(view.state.tasks.value[0]?.status).toBe('success')
    view.wrapper.unmount()
  })
  it('stops requests when inactive or unmounted', async () => {
    api.getHostInspectionTasks.mockResolvedValue(result())
    const view = setup()
    await tick(200)
    view.active.value = false
    await tick(10000)
    expect(api.getHostInspectionTasks).toHaveBeenCalledTimes(1)
    view.active.value = true
    await tick(200)
    expect(api.getHostInspectionTasks).toHaveBeenCalledTimes(2)
    view.wrapper.unmount()
    await tick(10000)
    expect(api.getHostInspectionTasks).toHaveBeenCalledTimes(2)
  })
})
