import { describe, expect, it } from 'vitest'
import type { NetworkDevice } from '@/api/networkDevice'
import type { NetworkMonitoringDevice, NetworkPort } from '@/api/networkDeviceMonitoring'
import {
  compactPortLabel,
  formatUptimeTicks,
  hasPortAttention,
  mergeDevicesWithMonitoring,
  resolveActiveTab,
  resolveAvailableTabs,
  resolveConsoleUrl,
  selectPortStripItems
} from './networkDeviceModel'

function makePort(overrides: Partial<NetworkPort> & { index: number; name: string }): NetworkPort {
  return {
    alias: '',
    key: false,
    state: 'up',
    speed: 1_000_000_000,
    inBps: null,
    outBps: null,
    errorRate: null,
    discardRate: null,
    ...overrides
  }
}

describe('networkDeviceModel', () => {
  it('resolves all four tabs with badges for a managed firewall', () => {
    const tabs = resolveAvailableTabs({
      deviceType: 'firewall',
      canMonitor: true,
      canManage: true,
      keyAbnormalCount: 2,
      unsavedConfig: true
    })
    expect(tabs.map(item => item.key)).toEqual(['monitor', 'security', 'config', 'settings'])
    expect(tabs[0]?.badge).toBe(2)
    expect(tabs[2]?.badge).toBe('未保存')
  })

  it('hides firewall-only tabs for switches and routers', () => {
    const switchTabs = resolveAvailableTabs({
      deviceType: 'switch',
      canMonitor: true,
      canManage: true
    })
    expect(switchTabs.map(item => item.key)).toEqual(['monitor', 'settings'])
  })

  it('falls back to first available tab when requested tab is unavailable', () => {
    const assetOnlyFirewallTabs = resolveAvailableTabs({
      deviceType: 'firewall',
      canMonitor: false,
      canManage: true
    })
    expect(assetOnlyFirewallTabs.map(item => item.key)).toEqual(['config', 'settings'])
    expect(resolveActiveTab('monitor', assetOnlyFirewallTabs)).toBe('config')
    expect(resolveActiveTab('settings', assetOnlyFirewallTabs)).toBe('settings')
  })

  it('validates HTTP/HTTPS management console URLs safely', () => {
    expect(resolveConsoleUrl('https://192.168.0.1:8443')).toBe('https://192.168.0.1:8443/')
    expect(resolveConsoleUrl('http://fw.example.test/login.html')).toBe('http://fw.example.test/login.html')
    expect(resolveConsoleUrl('192.168.0.1')).toBeNull()
    expect(resolveConsoleUrl('javascript:alert(1)')).toBeNull()
    expect(resolveConsoleUrl('https://admin:secret@192.168.0.1:8443')).toBeNull()
  })

  it('formats SNMP uptime ticks cleanly', () => {
    expect(formatUptimeTicks(86400 * 100 * 12 + 3600 * 100 * 5)).toBe('12 天 5 小时')
    expect(formatUptimeTicks(3600 * 100 * 3 + 60 * 100 * 20)).toBe('3 小时 20 分钟')
    expect(formatUptimeTicks(null)).toBe('—')
  })

  it('merges asset devices with monitoring telemetry and flags attention items', () => {
    const assets: NetworkDevice[] = [
      {
        id: 1,
        name: '华为防火墙 192.168.0.1',
        deviceType: 'firewall',
        address: 'https://192.168.0.1:8443',
        credentialId: 4,
        credentialName: '防火墙 Web 管理',
        remark: ''
      },
      {
        id: 2,
        name: '核心交换机',
        deviceType: 'switch',
        address: '10.0.0.2',
        credentialId: 5,
        credentialName: '交换机凭据',
        remark: '二层核心'
      }
    ]
    const monitors: NetworkMonitoringDevice[] = [
      {
        id: 1,
        name: '华为防火墙 192.168.0.1',
        deviceType: 'firewall',
        address: 'https://192.168.0.1:8443',
        status: 'ok',
        lastError: '',
        lastSuccessAt: '2026-12-11T10:00:00Z',
        lastAttemptAt: '2026-12-11T10:00:00Z',
        keyCount: 3,
        keyAbnormal: 1,
        truncated: false,
        health: {
          sampledAt: '2026-12-11T10:00:00Z',
          stale: false,
          waitingForHealth: false,
          model: 'USG6525E',
          version: 'V600R007C20SPC500',
          uptimeTicks: 100000,
          cpuPercent: 18,
          memoryPercent: 52,
          temperatureC: 39
        },
        ports: []
      }
    ]

    const merged = mergeDevicesWithMonitoring(assets, monitors)
    expect(merged[0]?.monitorStatus).toBe('ok')
    expect(merged[0]?.keyAbnormal).toBe(1)
    expect(merged[0]?.needsAttention).toBe(true)
    expect(merged[0]?.health?.model).toBe('USG6525E')
    expect(merged[1]?.monitorStatus).toBeUndefined()
    expect(merged[1]?.needsAttention).toBe(false)
  })

  it('orders faceplate ports with key and physical business ports ahead of auxiliary ports', () => {
    const ports: NetworkPort[] = [
      makePort({ index: 1, name: 'InLoopBack0', state: 'up' }),
      makePort({ index: 2, name: 'GigabitEthernet1/0/1', state: 'up' }),
      makePort({ index: 3, name: 'GigabitEthernet1/0/2', key: true, state: 'down' }),
      makePort({ index: 4, name: 'XGigabitEthernet0/0/1', key: true, state: 'up' })
    ]
    const { items, hiddenCount } = selectPortStripItems(ports, false, 3)
    expect(hiddenCount).toBe(1)
    expect(items.map(p => p.name)).toEqual([
      'GigabitEthernet1/0/2',
      'XGigabitEthernet0/0/1',
      'GigabitEthernet1/0/1'
    ])
    expect(hasPortAttention(ports[2]!)).toBe(true)
    expect(compactPortLabel('GigabitEthernet1/0/2', 3)).toBe('GE1/0/2')
    expect(compactPortLabel('XGigabitEthernet0/0/1', 4)).toBe('XGE0/0/1')
    expect(compactPortLabel('Eth-Trunk1', 5)).toBe('Trunk1')
  })
})
