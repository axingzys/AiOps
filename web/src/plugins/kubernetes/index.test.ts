import { describe, expect, it, vi } from 'vitest'
import type { PluginRouteConfig } from '../types'

vi.mock('../manager', () => ({ pluginManager: { register: vi.fn() } }))

import plugin from './index'

const children = (): PluginRouteConfig[] => plugin.getRoutes()[0]?.children || []

describe('Kubernetes routes after removing the capability center', () => {
  it('removes the catalog and its legacy deep links', () => {
    expect(plugin.getMenus().some(menu => menu.path.startsWith('/kubernetes/addons'))).toBe(false)
    expect(children().some(route => route.path.startsWith('addons'))).toBe(false)
  })

  it('keeps resource management and rule-based diagnostics available', () => {
    const paths = children().map(route => route.path)
    expect(paths).toEqual(expect.arrayContaining([
      'clusters', 'nodes', 'workloads', 'network', 'storage', 'application-diagnosis', 'cluster-inspection'
    ]))
  })

  it('keeps logging, helm, and traffic workbenches attached to existing menus and consolidates Custom Resources into Resource Explorer', () => {
    const explorerMenu = plugin.getMenus().find(menu => menu.path === '/kubernetes/explorer')
    expect(explorerMenu?.name).toBe('资源探索')
    expect(plugin.getMenus().some(menu => menu.path === '/kubernetes/custom-resources')).toBe(false)
    const crdRoute = children().find(entry => entry.path === 'custom-resources')
    expect(crdRoute?.redirect).toBeTypeOf('function')
    const menus = new Set(plugin.getMenus().map(menu => menu.path))
    expect(menus.has(crdRoute?.meta?.activeMenu as string)).toBe(true)
    for (const path of ['logging', 'helm', 'network/traffic-governance']) {
      const route = children().find(entry => entry.path === path)
      expect(route?.component).toBeTypeOf('function')
      expect(menus.has(route?.meta?.activeMenu as string)).toBe(true)
    }
  })
})
