import { defineComponent, h, ref } from 'vue'
import { mount, flushPromises } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useInspectionDetail } from './useInspectionDetail'

type Result = { id: number; status: string }
function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(done => { resolve = done })
  return { promise, resolve }
}
function harness(fetch: (id: number) => Promise<Result>) {
  const id = ref(1)
  const enabled = ref(true)
  const page = ref(1)
  let state!: ReturnType<typeof useInspectionDetail<Result>>
  const wrapper = mount(defineComponent({
    setup() {
      state = useInspectionDetail({ id: () => id.value, key: () => page.value, enabled: () => enabled.value, fetch, status: result => result.status, errorMessage: '请求失败' })
      return () => h('div')
    }
  }))
  return { wrapper, state, id, enabled, page }
}

afterEach(() => vi.useRealTimers())

describe('inspection detail refresh', () => {
  it('discards an earlier page while keeping requests serialized for the same batch', async () => {
    const first = deferred<Result>()
    const fetch = vi.fn().mockReturnValueOnce(first.promise).mockResolvedValueOnce({ id: 22, status: 'success' })
    const { state, wrapper, page } = harness(fetch)
    page.value = 2
    await flushPromises()
    expect(fetch).toHaveBeenCalledTimes(1)
    first.resolve({ id: 11, status: 'running' })
    await flushPromises()
    expect(fetch).toHaveBeenCalledTimes(2)
    expect(state.data.value?.id).toBe(22)
    wrapper.unmount()
  })
  it('waits for a request to finish and stops at terminal status without clearing the previous result', async () => {
    vi.useFakeTimers()
    const next = deferred<Result>()
    const fetch = vi.fn().mockResolvedValueOnce({ id: 1, status: 'running' }).mockReturnValueOnce(next.promise)
    const { state, wrapper } = harness(fetch)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(3000)
    expect(fetch).toHaveBeenCalledTimes(2)
    expect(state.data.value?.status).toBe('running')
    expect(state.loading.value).toBe(false)
    await vi.advanceTimersByTimeAsync(15000)
    await state.refresh()
    expect(fetch).toHaveBeenCalledTimes(2)
    next.resolve({ id: 1, status: 'success' })
    await flushPromises()
    await vi.advanceTimersByTimeAsync(10000)
    expect(fetch).toHaveBeenCalledTimes(2)
    expect(state.data.value?.status).toBe('success')
    wrapper.unmount()
  })

  it('preserves results across a temporary error and retries until recovered', async () => {
    vi.useFakeTimers()
    const fetch = vi.fn().mockResolvedValueOnce({ id: 1, status: 'running' }).mockRejectedValueOnce(new Error('网络中断')).mockResolvedValueOnce({ id: 1, status: 'partial_failed' })
    const { state, wrapper } = harness(fetch)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(3000)
    expect(state.error.value).toBe('网络中断')
    expect(state.data.value?.status).toBe('running')
    await vi.advanceTimersByTimeAsync(3000)
    expect(state.error.value).toBe('')
    expect(state.data.value?.status).toBe('partial_failed')
    await vi.advanceTimersByTimeAsync(10000)
    expect(fetch).toHaveBeenCalledTimes(3)
    wrapper.unmount()
  })

  it('ignores a stale response and serializes requests when switching report IDs', async () => {
    vi.useFakeTimers()
    const first = deferred<Result>()
    const fetch = vi.fn().mockReturnValueOnce(first.promise).mockResolvedValueOnce({ id: 2, status: 'success' })
    const { state, wrapper, id } = harness(fetch)
    id.value = 2
    await flushPromises()
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(state.data.value).toBeNull()
    first.resolve({ id: 1, status: 'running' })
    await flushPromises()
    expect(fetch).toHaveBeenLastCalledWith(2)
    expect(state.data.value).toEqual({ id: 2, status: 'success' })
    await vi.advanceTimersByTimeAsync(10000)
    expect(fetch).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('retries an initial load error, then stops after close and ignores an in-flight result', async () => {
    vi.useFakeTimers()
    const next = deferred<Result>()
    const fetch = vi.fn().mockRejectedValueOnce(new Error('服务不可用')).mockReturnValueOnce(next.promise)
    const { state, wrapper, enabled } = harness(fetch)
    await flushPromises()
    expect(state.loading.value).toBe(false)
    expect(state.error.value).toBe('服务不可用')
    await vi.advanceTimersByTimeAsync(3000)
    expect(fetch).toHaveBeenCalledTimes(2)
    enabled.value = false
    await flushPromises()
    next.resolve({ id: 1, status: 'running' })
    await flushPromises()
    await vi.advanceTimersByTimeAsync(10000)
    expect(state.data.value).toBeNull()
    expect(state.loading.value).toBe(false)
    expect(fetch).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })
})
