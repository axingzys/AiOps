import type { Router, RouteLocationNormalizedLoaded } from 'vue-router'

export type StorageTab = 'overview' | 'pvcs' | 'pvs' | 'storageclasses' | 'namespaces'
export type StoragePresetKey = 'todo' | 'pending' | 'released' | 'metrics_missing' | 'permission_degraded' | 'multiple_defaults'

export const storageTabQueryKeys: Record<StorageTab, string[]> = {
  overview: ['namespace', 'storageClass', 'phase', 'accessMode', 'volumeMode', 'provisioner', 'usageStatus', 'riskLevel', 'riskSeverity', 'riskCode', 'keyword', 'sortBy', 'sortOrder'],
  pvcs: ['namespace', 'storageClass', 'phase', 'accessMode', 'volumeMode', 'provisioner', 'usageStatus', 'riskLevel', 'riskSeverity', 'riskCode', 'keyword', 'sortBy', 'sortOrder'],
  pvs: ['storageClass', 'phase', 'riskLevel', 'riskSeverity', 'riskCode', 'keyword', 'sortBy', 'sortOrder'],
  storageclasses: ['keyword', 'riskLevel', 'riskSeverity', 'riskCode', 'sortBy', 'sortOrder'],
  namespaces: ['namespace', 'storageClass', 'usageStatus', 'riskLevel', 'riskSeverity', 'riskCode', 'keyword', 'sortBy', 'sortOrder']
}

export const validStorageTabs = Object.keys(storageTabQueryKeys) as StorageTab[]
export const storageFilterKeys = Array.from(new Set(Object.values(storageTabQueryKeys).flat())).concat(['continue', 'page'])

export const isStorageTab = (value: unknown): value is StorageTab =>
  typeof value === 'string' && validStorageTabs.includes(value as StorageTab)

export const normalizeStorageRouteQuery = (
  current: Record<string, unknown>,
  tab: StorageTab,
  patch: Record<string, unknown> = {}
) => {
  const nextTab = isStorageTab(patch.tab) ? patch.tab : tab
  const allowed = new Set([...(storageTabQueryKeys[nextTab] || []), 'clusterId', 'tab'])
  const next: Record<string, string> = {}

  Object.entries({ ...current, ...patch, tab: nextTab }).forEach(([key, raw]) => {
    if (!allowed.has(key)) return
    const value = Array.isArray(raw) ? raw[0] : raw
    if (value === undefined || value === null || value === '' || value === '*') return
    next[key] = String(value)
  })

  delete next.continue
  delete next.page
  normalizeStorageFilterConflicts(next)
  return next
}

export const normalizeStorageFilterConflicts = (query: Record<string, string>) => {
  if (query.riskCode) {
    delete query.riskSeverity
    delete query.riskLevel
    return query
  }
  if (query.riskSeverity) {
    delete query.riskLevel
  }
  return query
}

export const applyStoragePresetQuery = (preset: StoragePresetKey): Record<string, string> => {
  const presets: Record<StoragePresetKey, Record<string, string>> = {
    todo: { riskLevel: 'problem' },
    pending: { tab: 'pvcs', phase: 'Pending' },
    released: { tab: 'pvs', phase: 'Released' },
    metrics_missing: { tab: 'pvcs', usageStatus: 'not_collected' },
    permission_degraded: { tab: 'overview' },
    multiple_defaults: { tab: 'storageclasses', riskCode: 'multiple_default_storage_classes' }
  }
  return { ...presets[preset] }
}

export const useStorageRouteQuery = (route: RouteLocationNormalizedLoaded, router: Router) => {
  const syncStorageRoute = (tab: StorageTab, patch: Record<string, unknown> = {}) =>
    router.replace({ query: normalizeStorageRouteQuery(route.query as Record<string, unknown>, tab, patch) })

  return {
    syncStorageRoute
  }
}
