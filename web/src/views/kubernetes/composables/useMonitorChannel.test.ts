import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, ref } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { useMonitorChannel } from './useMonitorChannel'

const deferred = <T>() => {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((a, b) => { resolve = a; reject = b })
  return { promise, resolve, reject }
}
let wrappers: VueWrapper[] = []
function mountChannel(fetch: (signal: AbortSignal, options: { silent: boolean }) => Promise<string>, retryDelay?: (result: string | null) => number | undefined) {
  const enabled = ref(false)
  const identity = ref('cluster-a/prod/api')
  const interval = ref(15)
  let channel!: ReturnType<typeof useMonitorChannel<string>>
  wrappers.push(mount(defineComponent({ setup() {
    channel = useMonitorChannel({ enabled: () => enabled.value, identity: () => identity.value, interval, fetch, retryDelay })
    return () => null
  } })))
  return { channel, enabled, identity, interval }
}
beforeEach(() => {
  vi.useFakeTimers()
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
})
afterEach(() => { wrappers.forEach(wrapper => wrapper.unmount()); wrappers = []; vi.useRealTimers() })

describe('monitor polling lifecycle', () => {
  it('ignores an obsolete response even when the transport ignores abort', async () => {
    const old = deferred<string>(); const latest = deferred<string>()
    const fetch = vi.fn().mockReturnValueOnce(old.promise).mockReturnValueOnce(latest.promise)
    const { channel, enabled, identity } = mountChannel(fetch)
    enabled.value = true
    const oldSignal = fetch.mock.calls[0]![0] as AbortSignal
    identity.value = 'cluster-b/prod/api'
    expect(oldSignal.aborted).toBe(true)
    latest.resolve('new cluster')
    await flushPromises()
    old.resolve('old cluster')
    await flushPromises()
    expect(channel.data.value).toBe('new cluster')
  })

  it('preserves displayed data during timed refresh and retries without overlapping requests', async () => {
    const slow = deferred<string>()
    const fetch = vi.fn().mockResolvedValueOnce('sample 1').mockReturnValueOnce(slow.promise)
    const { channel, enabled } = mountChannel(fetch)
    enabled.value = true
    await flushPromises()
    await vi.advanceTimersByTimeAsync(15000)
    expect(channel.data.value).toBe('sample 1')
    expect(channel.loading.value).toBe(false)
    expect(channel.refreshing.value).toBe(true)
    expect(fetch.mock.calls[1]![1]).toEqual({ silent: true })
    await vi.advanceTimersByTimeAsync(60000)
    expect(fetch).toHaveBeenCalledTimes(2)
    slow.resolve('sample 2'); await flushPromises()
    expect(channel.data.value).toBe('sample 2')
  })

  it('stops on close, hidden tab, and explicit pause; unhide preserves the pause', async () => {
    const fetch = vi.fn().mockResolvedValue('sample')
    const { enabled, interval, channel } = mountChannel(fetch)
    enabled.value = true; await flushPromises()
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(60000)
    expect(fetch).toHaveBeenCalledTimes(1)
    interval.value = 0
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(60000)
    expect(fetch).toHaveBeenCalledTimes(1)
    await channel.refresh()
    expect(fetch).toHaveBeenCalledTimes(2)
    interval.value = 15; enabled.value = false
    await vi.advanceTimersByTimeAsync(60000)
    expect(fetch).toHaveBeenCalledTimes(2)
    expect(channel.data.value).toBeNull()
  })

  it('keeps the previous sample on transient failures but clears revoked access', async () => {
    const fetch = vi.fn().mockResolvedValueOnce('sample').mockRejectedValueOnce(new Error('temporarily offline')).mockRejectedValueOnce({ response: { status: 403, data: { message: '无权限' } } })
    const { enabled, channel } = mountChannel(fetch)
    enabled.value = true; await flushPromises()
    await channel.refresh()
    expect(channel.data.value).toBe('sample')
    expect(channel.error.value).toBe('temporarily offline')
    await channel.refresh()
    expect(channel.data.value).toBeNull()
    expect(channel.error.value).toBe('无权限')
    expect(channel.errorStatus.value).toBe(403)
  })

  it('does not let a current metrics failure prevent independent history polling', async () => {
    const currentFetch = vi.fn().mockRejectedValue(new Error('Metrics API unavailable'))
    const historyFetch = vi.fn().mockResolvedValue('Prometheus history')
    const current = mountChannel(currentFetch); const history = mountChannel(historyFetch)
    history.interval.value = 60
    current.enabled.value = true; history.enabled.value = true
    await flushPromises()
    expect(history.channel.data.value).toBe('Prometheus history')
    await vi.advanceTimersByTimeAsync(60000)
    expect(currentFetch).toHaveBeenCalledTimes(5)
    expect(historyFetch).toHaveBeenCalledTimes(2)
  })

  it('backs off an absent provider to 60 seconds, allows manual retry, and restores the selected interval', async () => {
    const fetch = vi.fn().mockResolvedValueOnce('not_provided').mockResolvedValueOnce('not_provided').mockResolvedValue('ready')
    const { enabled, channel } = mountChannel(fetch, result => result === 'not_provided' ? 60 : undefined)
    enabled.value = true; await flushPromises()
    await vi.advanceTimersByTimeAsync(59000)
    expect(fetch).toHaveBeenCalledTimes(1)
    await channel.refresh()
    expect(fetch).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(60000)
    expect(channel.data.value).toBe('ready')
    await vi.advanceTimersByTimeAsync(15000)
    expect(fetch).toHaveBeenCalledTimes(4)
  })

  it('invalidates dependent history on target permission loss but keeps it for a Metrics API capability failure', async () => {
    const enabled = ref(true)
    const currentFetch = vi.fn().mockResolvedValueOnce('metrics_forbidden').mockRejectedValueOnce({ response: { status: 403 } }).mockResolvedValue('ready')
    const historyFetch = vi.fn().mockResolvedValue('historical sample')
    let current!: ReturnType<typeof useMonitorChannel<string>>
    let history!: ReturnType<typeof useMonitorChannel<string>>
    wrappers.push(mount(defineComponent({ setup() {
      current = useMonitorChannel({ enabled: () => enabled.value, identity: () => 'pod-uid', interval: ref(15), fetch: currentFetch })
      history = useMonitorChannel({ enabled: () => enabled.value && ![401, 403, 404].includes(current.errorStatus.value || 0), identity: () => 'pod-uid', interval: ref(60), fetch: historyFetch })
      return () => null
    } })))
    await flushPromises()
    expect(history.data.value).toBe('historical sample')
    await current.refresh()
    expect(history.data.value).toBeNull()
    await vi.advanceTimersByTimeAsync(10000)
    expect(historyFetch).toHaveBeenCalledTimes(1)
    await current.refresh(); await flushPromises()
    expect(history.data.value).toBe('historical sample')
    expect(historyFetch).toHaveBeenCalledTimes(2)
  })

})
