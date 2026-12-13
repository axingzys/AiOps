import type { Router, RouteLocationNormalizedLoaded } from 'vue-router'
import { evidenceContextQuery } from '@/views/kubernetes/applicationModel'

export type DatabaseWorkbenchTab =
  | 'instances'
  | 'permissions'
  | 'schemas'
  | 'query'
  | 'diagnosis'
  | 'topology'
  | 'audit'

export type DatabaseRouteQuery = Record<string, unknown>

export const databaseWorkbenchTabs: DatabaseWorkbenchTab[] = [
  'instances',
  'permissions',
  'schemas',
  'query',
  'diagnosis',
  'topology',
  'audit'
]

const databaseTabQueryKeys: Record<DatabaseWorkbenchTab, string[]> = {
  instances: ['instanceId', 'environment', 'keyword', 'dbType', 'status'],
  permissions: ['instanceId', 'roleId', 'keyword'],
  schemas: ['instanceId', 'databaseName', 'schemaName', 'tableName', 'browseMode', 'objectKind', 'objectOid'],
  query: ['instanceId', 'databaseName', 'schemaName'],
  diagnosis: ['instanceId', 'databaseName', 'range', 'panel', 'performanceRange'],
  topology: ['instanceId'],
  audit: ['instanceId', 'databaseName', 'action', 'status', 'riskLevel', 'sqlType', 'startTime', 'endTime', 'keyword']
}

const firstQueryValue = (value: unknown): unknown => Array.isArray(value) ? value[0] : value

export const databaseRouteText = (value: unknown): string => {
  const normalized = firstQueryValue(value)
  return typeof normalized === 'string' ? normalized.trim() : ''
}

export const databaseRouteInstanceID = (value: unknown): number | undefined => {
  const normalized = firstQueryValue(value)
  if (normalized === undefined || normalized === null || normalized === '') return undefined
  const id = Number(normalized)
  return Number.isSafeInteger(id) && id > 0 ? id : undefined
}

export const normalizeDatabaseTab = (value: unknown): DatabaseWorkbenchTab => {
  const tab = databaseRouteText(value).toLowerCase()
  if (tab === 'replication') return 'topology'
  return databaseWorkbenchTabs.includes(tab as DatabaseWorkbenchTab)
    ? tab as DatabaseWorkbenchTab
    : 'instances'
}

export interface ResolvedDatabaseTab {
  tab: DatabaseWorkbenchTab
  redirected: boolean
}

export const resolveVisibleDatabaseTab = (
  value: unknown,
  visibleTabs: readonly DatabaseWorkbenchTab[]
): ResolvedDatabaseTab => {
  const requestedText = databaseRouteText(value).toLowerCase()
  const requested = normalizeDatabaseTab(value)
  const fallback = visibleTabs[0] || 'instances'
  const tab = visibleTabs.includes(requested) ? requested : fallback
  return {
    tab,
    redirected: tab !== requested || requestedText === 'replication' || (!!requestedText && requestedText !== requested)
  }
}

export const normalizeDatabaseRouteQuery = (
  current: DatabaseRouteQuery,
  tab: DatabaseWorkbenchTab,
  patch: DatabaseRouteQuery = {}
): Record<string, string> => {
  const nextTab = normalizeDatabaseTab(patch.tab ?? tab)
  const allowed = new Set(['tab', ...databaseTabQueryKeys[nextTab]])
  const next: Record<string, string> = evidenceContextQuery(current)

  Object.entries({ ...current, ...patch, tab: nextTab }).forEach(([key, raw]) => {
    if (!allowed.has(key)) return
    const value = firstQueryValue(raw)
    if (value === undefined || value === null || value === '' || (value === '*' && key !== 'databaseName')) return
    if (key === 'instanceId' && databaseRouteInstanceID(value) === undefined) return
    next[key] = String(value)
  })

  return next
}

export const useDatabaseRouteQuery = (route: RouteLocationNormalizedLoaded, router: Router) => {
  const replaceDatabaseRoute = (tab: DatabaseWorkbenchTab, patch: DatabaseRouteQuery = {}) =>
    router.replace({ query: normalizeDatabaseRouteQuery(route.query as DatabaseRouteQuery, tab, patch) })

  const pushDatabaseRoute = (tab: DatabaseWorkbenchTab, patch: DatabaseRouteQuery = {}) =>
    router.push({ query: normalizeDatabaseRouteQuery(route.query as DatabaseRouteQuery, tab, patch) })

  return {
    pushDatabaseRoute,
    replaceDatabaseRoute
  }
}
