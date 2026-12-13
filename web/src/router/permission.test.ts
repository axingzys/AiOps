import { describe, expect, it } from 'vitest'
import { canEnterRoute, withPluginRoutePermissions } from './permission'

describe('application route permissions', () => {
  const permissions = {
    has: (code: string) => code === 'database:instance:view',
    allowsNavigation: (path: string) => path === '/kubernetes/nodes',
  }

  it('requires the complete static route action list', () => {
    expect(canEnterRoute({ permissionCodes: ['database:instance:view'] }, permissions)).toBe(true)
    expect(canEnterRoute({ permissionCodes: ['database:instance:view', 'database:diagnosis:view'] }, permissions)).toBe(false)
  })

  it('permits a supported legacy route through its action or the reserved platform action', () => {
    const meta = { anyPermissionCode: ['data-logs', 'platform:administer'] }
    expect(canEnterRoute(meta, permissions)).toBe(false)
    expect(canEnterRoute(meta, { ...permissions, has: code => code === 'data-logs' })).toBe(true)
    expect(canEnterRoute(meta, { ...permissions, has: code => code === 'platform:administer' })).toBe(true)
  })

  it('uses the registered plugin menu for a scoped detail route', () => {
    const routes = withPluginRoutePermissions({ path: '/kubernetes', children: [
      { path: 'clusters/:clusterId/nodes/:nodeName', meta: { activeMenu: '/kubernetes/nodes' } },
      { path: 'workloads' },
    ] }).children!
    expect(canEnterRoute(routes[0].meta!, permissions)).toBe(true)
    expect(canEnterRoute(routes[1].meta!, permissions)).toBe(false)
  })
})
