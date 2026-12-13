import { describe, expect, it } from 'vitest'
import {
  formatCompactCurrency,
  formatRelativeTime,
  mergeGovernanceInbox,
  resolveQuickLaunchItems,
  resolveTimeGreeting,
  type PermissionChecker
} from './dashboardModel'
import type { DashboardGovernanceItem } from '@/api/dashboard'
import type { MonitorOverviewPulseResult } from '@/api/monitorOverview'

function makePermissionChecker(
  codes: string[] = [],
  navPaths: string[] = []
): PermissionChecker {
  const codeSet = new Set(codes)
  const navSet = new Set(navPaths)
  return {
    ready: true,
    has: (code: string) => codeSet.has(code),
    allowsNavigation: (path: string) => navSet.has(path)
  }
}

describe('dashboardModel', () => {
  it('filters quick launch items strictly by RBAC and orders pinned items first', () => {
    const perms = makePermissionChecker(
      ['host-management', 'asset_network_devices'],
      ['/asset/hosts', '/asset/connections', '/asset/network-devices']
    )

    const items = resolveQuickLaunchItems(
      perms,
      ['network-devices', 'hosts'],
      false
    )

    expect(items.map(i => i.key)).toEqual([
      'network-devices',
      'hosts',
      'connections'
    ])
    expect(items[0].pinned).toBe(true)
    expect(items[1].pinned).toBe(true)
    expect(items[2].pinned).toBe(false)
  })

  it('unlocks monitor overview quick launch when pulse grants overview visibility', () => {
    const perms = makePermissionChecker(['host-management'], ['/asset/hosts'])
    const items = resolveQuickLaunchItems(perms, ['monitor-overview'], true)

    expect(items[0]?.key).toBe('monitor-overview')
    expect(items[0]?.pinned).toBe(true)
  })

  it('grants all catalog entries to platform administrators', () => {
    const adminPerms = makePermissionChecker(['platform:administer'], [])
    const items = resolveQuickLaunchItems(adminPerms, ['ssl-certs'], false)

    expect(items.length).toBeGreaterThanOrEqual(10)
    expect(items[0]?.key).toBe('ssl-certs')
  })

  it('merges live monitor pulse alerts and offline gateways with backend governance sorted by severity', () => {
    const backendItems: DashboardGovernanceItem[] = [
      {
        key: 'ssl:1',
        category: 'cert_cred',
        categoryLabel: '证书与凭据',
        severity: 'warning',
        title: 'SSL 证书 *.example.com 即将到期',
        target: '*.example.com',
        detail: '剩余 12 天',
        jumpPath: '/ssl-cert/certificates'
      }
    ]
    const pulse: MonitorOverviewPulseResult = {
      generatedAt: '2026-12-13T04:00:00Z',
      posture: 'critical',
      postureText: '存在紧急异常',
      healthScore: 72,
      canViewOverview: true,
      totalAssetHosts: 20,
      onlineAssetHosts: 19,
      offlineAssetHosts: 1,
      monitoredHosts: 18,
      onlineMonitoredHosts: 17,
      offlineMonitoredHosts: 1,
      totalSiteGateways: 3,
      onlineSiteGateways: 2,
      offlineSiteGateways: 1,
      activeAlertTotal: 4,
      criticalAlertCount: 0,
      warningAlertCount: 4,
      expiringCertCount: 1
    }

    const merged = mergeGovernanceInbox(backendItems, pulse)
    expect(merged.map(m => m.key)).toEqual([
      'pulse:offline-gateways',
      'pulse:active-alerts',
      'ssl:1'
    ])
    expect(merged[0].severity).toBe('critical')
    expect(merged[1].severity).toBe('warning')
  })

  it('formats currency, relative timestamps, and shift greetings accurately', () => {
    expect(formatCompactCurrency(3580.5, 'CNY')).toBe('¥3,580.50')
    expect(formatCompactCurrency(125000, 'CNY')).toBe('¥12.50 万')
    expect(formatCompactCurrency(420, 'USD')).toBe('$420.00')

    const now = Date.parse('2026-12-13T12:00:00Z')
    expect(formatRelativeTime('2026-12-13T11:59:40Z', now)).toBe('刚刚')
    expect(formatRelativeTime('2026-12-13T11:45:00Z', now)).toBe('15 分钟前')
    expect(formatRelativeTime('2026-12-13T09:00:00Z', now)).toBe('3 小时前')

    expect(resolveTimeGreeting(3)).toBe('夜班值守辛苦了')
    expect(resolveTimeGreeting(9)).toBe('早上好')
    expect(resolveTimeGreeting(15)).toBe('下午好')
  })
})
