import type { RouteMeta } from 'vue-router'
import type { PluginRouteConfig } from '@/plugins/types'

declare module 'vue-router' {
  interface RouteMeta {
    permissionCodes?: readonly string[]
    anyPermissionCode?: readonly string[]
    permissionPath?: string
  }
}

interface RoutePermissionReader {
  has: (code: string) => boolean
  allowsNavigation: (path: string) => boolean
}

export function canEnterRoute(meta: RouteMeta, permissions: RoutePermissionReader): boolean {
  return (!meta.permissionCodes || meta.permissionCodes.every(code => permissions.has(code))) &&
    (!meta.anyPermissionCode || meta.anyPermissionCode.some(code => permissions.has(code))) &&
    (!meta.permissionPath || permissions.allowsNavigation(meta.permissionPath))
}

export function withPluginRoutePermissions(route: PluginRouteConfig, parentPath = ''): PluginRouteConfig {
  const path = route.path.startsWith('/') ? route.path : `${parentPath}/${route.path}`
  const meta = { ...route.meta }
  if (route.name === 'K8sRoles') {
    meta.permissionCodes = ['kubernetes:member:manage']
    // The legacy role page is reachable from the Access Control menu.
    meta.permissionPath = '/kubernetes/access'
  } else {
    meta.permissionPath ??= typeof meta.activeMenu === 'string' ? meta.activeMenu : path
  }

  return { ...route, meta, children: route.children?.map(child => withPluginRoutePermissions(child, path)) }
}
