import { describe, expect, it } from 'vitest'
import type { NetworkPort } from '@/api/networkDeviceMonitoring'
import { defaultNetworkPort, discardReasonLabel, durationSinceText, mbText } from './presentation'

function port(index: number, name: string, values: Partial<NetworkPort> = {}): NetworkPort {
  return {
    index, name, alias: '', key: false, state: 'up', speed: 0,
    inBps: null, outBps: null, errorRate: null, discardRate: null,
    ...values
  }
}

describe('defaultNetworkPort', () => {
  it('selects the active aggregate instead of the null and management interfaces', () => {
    const management = port(3, 'MEth0/0/0', { interfaceType: 6, speed: 1e8, inBps: 2e6 })
    const aggregate = port(9, 'Eth-Trunk1', { interfaceType: 161, speed: 1e9, outBps: 1.7e6 })
    expect(defaultNetworkPort([port(1, 'NULL0', { inBps: 0 }), management, aggregate])).toBe(aggregate)
  })

  it('prioritizes an online key interface and skips a down key interface', () => {
    const active = port(9, 'Eth-Trunk1', { outBps: 1e6 })
    const key = port(10, 'GE0/0/1', { key: true })
    expect(defaultNetworkPort([active, key])).toBe(key)
    expect(defaultNetworkPort([active, { ...key, state: 'down' }])).toBe(active)
  })

  it('selects a business interface before rates are available in an older snapshot', () => {
    const ethernet = port(3, 'GE0/0/1')
    expect(defaultNetworkPort([port(1, 'InLoopBack0'), port(2, 'Virtual-if0'), ethernet])).toBe(ethernet)
  })
})

describe('presentation helpers', () => {
  it('formats duration, MB traffic, and discard labels', () => {
    const base = Date.parse('2026-12-02T12:00:00Z')
    expect(durationSinceText('2026-12-02T10:30:00Z', base)).toBe('1时30分')
    expect(mbText(0.55)).toBe('0.55 MB')
    expect(discardReasonLabel('TTL exceed packets discarded')).toBe('TTL 超限丢包')
  })
})
