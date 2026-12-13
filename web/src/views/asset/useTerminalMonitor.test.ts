import { mount, type VueWrapper } from '@vue/test-utils'
import { defineComponent, nextTick, ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useTerminalMonitor } from './useTerminalMonitor'
import type { TerminalMonitorMessage } from './terminalMonitor'

let wrapper: VueWrapper | undefined
let pageHidden = false
const sampledAt = '2026-10-14T08:00:00.000Z'

function setup() {
  const target = ref({ id: 'a', connected: true, supported: true })
  const enabled = ref(true)
  const send = vi.fn((_tabId: string, _message: { type: 'monitor_subscribe'; enabled: boolean; subscriptionId: string }) => true)
  let monitor!: ReturnType<typeof useTerminalMonitor>
  wrapper = mount(defineComponent({
    setup() { monitor = useTerminalMonitor(target, enabled, send); return () => null },
  }))
  const subscription = () => {
    const calls = send.mock.calls.filter(call => call[1].enabled)
    return calls[calls.length - 1]![1]
  }
  const deliver = (overrides: Partial<TerminalMonitorMessage> = {}, tabId = target.value.id) => {
    monitor.receive(tabId, {
      type: 'monitor', status: 'ready', subscriptionId: subscription().subscriptionId,
      snapshot: { sampledAt, cpu: { usagePercent: 25, cores: 4, load1: 1, load5: 0.5, load15: 0.25 } },
      ...overrides,
    })
  }
  return { target, enabled, send, monitor, subscription, deliver }
}

beforeEach(() => {
  vi.useFakeTimers()
  pageHidden = false
  vi.spyOn(document, 'hidden', 'get').mockImplementation(() => pageHidden)
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  vi.restoreAllMocks()
  vi.useRealTimers()
})

describe('terminal monitor subscription lifecycle', () => {
  it('unsubscribes the previous host and rejects frames from old hosts and subscriptions', async () => {
    const { target, send, monitor, subscription, deliver } = setup()
    const oldId = subscription().subscriptionId
    deliver()
    expect(monitor.snapshot.value?.cpu?.usagePercent).toBe(25)
    target.value = { id: 'b', connected: true, supported: true }
    await nextTick()
    expect(send).toHaveBeenCalledWith('a', { type: 'monitor_subscribe', enabled: false, subscriptionId: oldId })
    expect(monitor.snapshot.value).toBeUndefined()
    expect(monitor.history.value).toEqual([])
    deliver({ subscriptionId: oldId }, 'a')
    deliver({ subscriptionId: oldId }, 'b')
    expect(monitor.snapshot.value).toBeUndefined()
    deliver()
    expect(monitor.status.value).toBe('ready')
  })

  it('stops when hidden or manually paused and only resumes when both conditions allow', async () => {
    const { monitor, send, subscription, deliver } = setup()
    const oldId = subscription().subscriptionId
    pageHidden = true
    document.dispatchEvent(new Event('visibilitychange'))
    await nextTick()
    expect(send).toHaveBeenLastCalledWith('a', { type: 'monitor_subscribe', enabled: false, subscriptionId: oldId })
    deliver({ subscriptionId: oldId })
    expect(monitor.snapshot.value).toBeUndefined()
    monitor.togglePause()
    await nextTick()
    pageHidden = false
    document.dispatchEvent(new Event('visibilitychange'))
    await nextTick()
    expect(send).toHaveBeenCalledTimes(2)
    monitor.togglePause()
    await nextTick()
    expect(subscription().subscriptionId).not.toBe(oldId)
    expect(monitor.status.value).toBe('loading')
  })

  it('stops on collapse/disconnect, ignores late replies, and cleans up timers on unmount', async () => {
    const { enabled, target, send, monitor, deliver } = setup()
    deliver()
    enabled.value = false
    await nextTick()
    deliver()
    expect(send).toHaveBeenLastCalledWith('a', expect.objectContaining({ enabled: false }))
    enabled.value = true
    await nextTick()
    target.value.connected = false
    await nextTick()
    expect(send).toHaveBeenLastCalledWith('a', expect.objectContaining({ enabled: false }))
    expect(monitor.snapshot.value?.sampledAt).toBe(sampledAt)
    wrapper!.unmount()
    wrapper = undefined
    expect(vi.getTimerCount()).toBe(0)
  })

  it('marks stalled samples unavailable while preserving their actual last timestamp', () => {
    const { monitor, deliver } = setup()
    deliver()
    vi.advanceTimersByTime(12001)
    expect(monitor.status.value).toBe('error')
    expect(monitor.message.value).toContain('暂不可用')
    expect(monitor.snapshot.value?.sampledAt).toBe(sampledAt)
    deliver({ snapshot: { sampledAt: '2026-10-14T08:00:15.000Z' } })
    expect(monitor.status.value).toBe('ready')
  })

  it('keeps bounded chronological history, never replacing a sample with an older frame', () => {
    const { monitor, deliver } = setup()
    for (let i = 0; i < 30; i++) {
      deliver({ snapshot: { sampledAt: new Date(Date.parse(sampledAt) + i * 3000).toISOString(),
        cpu: { usagePercent: i, cores: 4, load1: 1, load5: 1, load15: 1 } } })
    }
    expect(monitor.history.value.length).toBeLessThanOrEqual(21)
    expect(monitor.snapshot.value?.cpu?.usagePercent).toBe(29)
    deliver()
    expect(monitor.snapshot.value?.cpu?.usagePercent).toBe(29)
  })

  it('stops unsupported collection without clearing terminal connection state', () => {
    const { monitor, target, send, deliver } = setup()
    deliver({ status: 'unsupported', message: '暂仅支持 Linux 主机监控', snapshot: undefined })
    expect(monitor.status.value).toBe('unsupported')
    expect(target.value.connected).toBe(true)
    expect(send).toHaveBeenLastCalledWith('a', expect.objectContaining({ enabled: false }))
    expect(vi.getTimerCount()).toBe(0)
  })
})
