import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

const mockAllowsNavigation = vi.fn<(path: string) => boolean>()
const mockHas = vi.fn<(code: string) => boolean>()

vi.mock('@/stores/permission', () => ({
  usePermissionStore: () => ({
    allowsNavigation: mockAllowsNavigation,
    has: mockHas,
  }),
}))

import monitorPlugin from './index'
import {
  buildNormalizedSparkCoords,
  computeTrendYAxisMax,
  synthesizeDatabaseIncidents,
} from '@/api/monitorOverview'

describe('MonitorPlugin overview menu and smart redirect', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    mockAllowsNavigation.mockReset()
    mockHas.mockReset()
  })

  it('registers 监控大盘 as the first submenu (sort 0) under /monitor', () => {
    const menus = monitorPlugin.getMenus?.() || []
    const overviewMenu = menus.find(m => m.path === '/monitor/overview')
    expect(overviewMenu).toBeDefined()
    expect(overviewMenu?.name).toBe('监控大盘')
    expect(overviewMenu?.parentPath).toBe('/monitor')
    expect(overviewMenu?.sort).toBe(0)

    const aiopsMenu = menus.find(m => m.path === '/monitor/aiops')
    expect(aiopsMenu).toBeDefined()
    expect(aiopsMenu?.name).toBe('智能研判')
    expect(aiopsMenu?.parentPath).toBe('/monitor')
    expect(aiopsMenu?.sort).toBe(1)

    const childMenus = menus.filter(m => m.parentPath === '/monitor')
    for (const child of childMenus) {
      if (child.path !== '/monitor/overview') {
        expect(child.sort).toBeGreaterThan(0)
      }
    }
  })

  it('redirects /monitor to /monitor/overview when authorized and falls back to first permitted child when revoked', () => {
    const routes = monitorPlugin.getRoutes?.() || []
    const rootRoute = routes.find(r => r.path === '/monitor')
    expect(rootRoute).toBeDefined()
    expect(typeof rootRoute?.redirect).toBe('function')
    const redirectFn = rootRoute?.redirect as (to: any) => any

    mockHas.mockReturnValue(false)
    mockAllowsNavigation.mockImplementation(path => path === '/monitor/overview' || path === '/monitor/hosts')
    expect(redirectFn({ path: '/monitor' })).toBe('/monitor/overview')

    // When /monitor/overview is explicitly revoked for a custom role, fall back to their first permitted child
    mockAllowsNavigation.mockImplementation(path => path === '/monitor/domain')
    expect(redirectFn({ path: '/monitor' })).toBe('/monitor/domain')
  })

  it('computes adaptive Y-axis ceilings for low, moderate, and saturated cluster trends', () => {
    expect(
      computeTrendYAxisMax(
        [
          { timestamp: 1, time: '10:00', cpuAvg: 6.2, cpuMax: 14.8, memoryAvg: 18.1, memoryMax: 21.5 },
        ],
        true
      )
    ).toBe(30)

    expect(
      computeTrendYAxisMax(
        [
          { timestamp: 1, time: '10:00', cpuAvg: 18, cpuMax: 36.4, memoryAvg: 29, memoryMax: 39.2 },
        ],
        true
      )
    ).toBe(50)

    expect(
      computeTrendYAxisMax(
        [
          { timestamp: 1, time: '10:00', cpuAvg: 42, cpuMax: 68.5, memoryAvg: 55, memoryMax: 61 },
        ],
        true
      )
    ).toBe(80)

    expect(
      computeTrendYAxisMax(
        [
          { timestamp: 1, time: '10:00', cpuAvg: 10, cpuMax: 15, memoryAvg: 18, memoryMax: 20 },
        ],
        false
      )
    ).toBe(100)
  })

  it('suppresses tiny idle percentage jitter in sparklines while preserving large spikes', () => {
    const idleCoords = buildNormalizedSparkCoords([5.1, 5.3, 5.2, 5.4], 108, 28, 15)
    const idleYSpread = Math.max(...idleCoords.map(c => c.y)) - Math.min(...idleCoords.map(c => c.y))
    expect(idleYSpread).toBeLessThan(2)

    const spikeCoords = buildNormalizedSparkCoords([15, 22, 88, 92], 108, 28, 15)
    const spikeYSpread = Math.max(...spikeCoords.map(c => c.y)) - Math.min(...spikeCoords.map(c => c.y))
    expect(spikeYSpread).toBeGreaterThan(18)
  })

  it('synthesizes abnormal database and replication instances into War-Room incidents with diagnosis deep-links', () => {
    const incidents = synthesizeDatabaseIncidents([
      {
        id: 7,
        name: 'prod-mysql-master',
        engineName: 'MySQL',
        endpoint: '10.0.1.15:3306',
        status: 'unreachable',
        statusLabel: '不可达',
        isAbnormal: true,
        lastError: 'dial tcp 10.0.1.15:3306: connect: connection refused',
      },
      {
        id: 8,
        name: 'prod-redis-cache',
        engineName: 'Redis',
        endpoint: '10.0.1.16:6379',
        status: 'ok',
        statusLabel: '正常',
        isAbnormal: false,
      },
    ])
    expect(incidents).toHaveLength(1)
    expect(incidents[0].source).toBe('database')
    expect(incidents[0].severity).toBe('critical')
    expect(incidents[0].databaseId).toBe(7)
    expect(incidents[0].jumpPath).toBe('/monitor/databases')
    expect(incidents[0].jumpQuery).toEqual({ tab: 'diagnosis', instanceId: '7' })
  })
})
