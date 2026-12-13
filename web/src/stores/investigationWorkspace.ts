import { defineStore } from 'pinia'
import type { LocationQueryRaw, Router, RouteLocationNormalized, RouteLocationRaw } from 'vue-router'
import { applyLoggingSelection } from '@/components/investigation/loggingSelectionPreferences'
import { createIdempotencyKey } from '@/utils/idempotency'
import { userPreferenceScope } from '@/utils/userPreferenceScope'
import { applyTracingSelection } from '@/views/kubernetes/tracing-workbench/tracingSelectionPreferences'

export const workspaceQueryKey = 'workspaceId'
export const maximumInvestigationTabs = 8
export type InvestigationKind = 'logging' | 'tracing'
export interface InvestigationLocation { path: string; query: LocationQueryRaw; hash?: string }
export interface InvestigationTab {
  id: string
  kind: InvestigationKind
  location: InvestigationLocation
  draft?: LocationQueryRaw
  title: string
  sourceId?: string
  restored?: boolean
  restorePending?: boolean
  remembered?: boolean
  autoQuery?: boolean
}
const storagePrefix = 'opshub:investigation:tabs:v1:'
const persistedQueryKeys = new Set((
  'clusterId view shareId scope namespace pod pods container containers workloadKind workloadName workloadNames level keyword keywords keywordMode keywordMatch ignoreCase filters range start end limit ' +
  'mode traceId spanId from serviceName serviceNamespace minDurationMs maxDurationMs errorOnly apmView apmEntity endpoint instance apmSignal apmDepth apmFocus apmFocusGroup callerServiceName callerServiceNamespace'
).split(' '))
function first(value: unknown): string { return Array.isArray(value) ? String(value[0] || '') : String(value || '') }
function same(a: unknown, b: unknown) { return JSON.stringify(a) === JSON.stringify(b) }
function metadataQuery(query: LocationQueryRaw) {
  return Object.fromEntries(Object.entries(query).filter(([key]) => persistedQueryKeys.has(key)))
}
export function investigationKind(path: string): InvestigationKind | undefined {
  return path === '/kubernetes/logging' ? 'logging' : path === '/kubernetes/tracing' ? 'tracing' : undefined
}
export function investigationOwner(token: string): string {
  return userPreferenceScope(token)
}
function titleFor(kind: InvestigationKind, query: LocationQueryRaw): string {
  if (kind === 'tracing') return first(query.traceId) ? `链路 · ${first(query.traceId).slice(0, 8)}` : '链路追踪'
  const workload = first(query.workloadNames) || first(query.workloadName) || first(query.pods) || first(query.pod)
  return `日志 · ${workload || first(query.namespace) || '新查询'}`
}

export const useInvestigationWorkspace = defineStore('investigationWorkspace', {
  state: () => ({ owner: '', tabs: [] as InvestigationTab[], activeId: '', recent: {} as Partial<Record<InvestigationKind, string>>, notice: '', epoch: 0 }),
  getters: {
    activeTab: state => state.tabs.find(tab => tab.id === state.activeId),
  },
  actions: {
    setOwner(owner: string) {
      if (owner === this.owner) return
      this.tabs = []; this.activeId = ''; this.recent = {}; this.notice = ''; this.owner = owner; this.epoch++
      if (!owner) return
      try {
        const saved = JSON.parse(sessionStorage.getItem(storagePrefix + owner) || 'null')
        if (!Array.isArray(saved?.tabs)) return
        const ids = new Set<string>()
        for (const raw of saved.tabs.slice(0, maximumInvestigationTabs)) {
          const kind = investigationKind(raw?.location?.path)
          if (!kind || raw.kind !== kind || !/^[a-z0-9-]{1,64}$/.test(raw.id) || ids.has(raw.id)) continue
          ids.add(raw.id)
          const query = metadataQuery(raw.draft || raw.location.query || {})
          this.tabs.push({ id: raw.id, kind, title: titleFor(kind, query), location: { path: raw.location.path, query: { ...query, [workspaceQueryKey]: raw.id } }, sourceId: raw.sourceId, restored: true, restorePending: true })
        }
        for (const kind of ['logging', 'tracing'] as const) if (this.tabs.some(tab => tab.kind === kind && tab.id === saved.recent?.[kind])) this.recent[kind] = saved.recent[kind]
      } catch { /* Corrupt/unavailable session storage must not block navigation. */ }
    },
    clear() {
      try { if (this.owner) sessionStorage.removeItem(storagePrefix + this.owner) } catch { /* Best effort. */ }
      this.tabs = []; this.activeId = ''; this.recent = {}; this.notice = ''; this.owner = ''; this.epoch++
    },
    persist() {
      if (!this.owner) return
      const tabs = this.tabs.map(tab => ({ id: tab.id, kind: tab.kind, title: tab.title, sourceId: tab.sourceId,
        location: { path: tab.location.path, query: metadataQuery(tab.location.query) },
        ...(tab.draft ? { draft: metadataQuery(tab.draft) } : {}),
      }))
      try { sessionStorage.setItem(storagePrefix + this.owner, JSON.stringify({ tabs, recent: this.recent })) } catch { /* Memory state remains usable. */ }
    },
    updateLocation(id: string, location: InvestigationLocation) {
      const tab = this.tabs.find(tab => tab.id === id)
      if (!tab) return
      if (!same(tab.location, location)) tab.location = location
      tab.title = titleFor(tab.kind, tab.draft || location.query)
      this.persist()
    },
    updateDraft(id: string, query: LocationQueryRaw) {
      const tab = this.tabs.find(tab => tab.id === id)
      if (!tab || same(tab.draft, query)) return
      tab.draft = query; tab.title = titleFor(tab.kind, query); this.persist()
    },
    close(id: string) {
      const index = this.tabs.findIndex(tab => tab.id === id)
      if (index < 0) return
      this.tabs.splice(index, 1)
      if (id === this.activeId) this.activeId = this.tabs[Math.min(index, this.tabs.length - 1)]?.id || ''
      for (const tab of this.tabs) if (tab.sourceId === id) tab.sourceId = undefined
      for (const kind of ['logging', 'tracing'] as const) if (this.recent[kind] === id) this.recent[kind] = [...this.tabs].reverse().find(tab => tab.kind === kind)?.id
      this.notice = ''; this.persist()
    },
    closeAll() {
      if (!this.tabs.length) return
      this.tabs = []
      this.activeId = ''
      this.recent = {}
      this.notice = ''
      this.epoch++
      this.persist()
    },
    navigate(to: Pick<RouteLocationNormalized, 'path' | 'query' | 'hash'>): RouteLocationRaw | false | undefined {
      const kind = investigationKind(to.path)
      if (!kind) { this.activeId = ''; return }
      const requestedId = first(to.query[workspaceQueryKey])
      const query: LocationQueryRaw = { ...to.query }
      const forceNew = first(query.newWorkspace) === '1'
      const sourceId = first(query.sourceWorkspace)
      delete query.newWorkspace; delete query.sourceWorkspace
      let tab = !forceNew && this.tabs.find(tab => tab.id === requestedId && tab.kind === kind)
      if (!tab && !forceNew && !requestedId && kind === 'tracing' && first(query.traceId)) {
        tab = this.tabs.find(tab => tab.kind === kind && first(tab.location.query.clusterId) === first(query.clusterId) && first(tab.location.query.traceId).toLowerCase() === first(query.traceId).toLowerCase())
        if (tab) {
          // Reuse the result and its original time window; only focus a newly selected Span.
          if (query.spanId && query.spanId !== tab.location.query.spanId) tab.location = { ...tab.location, query: { ...tab.location.query, spanId: query.spanId } }
          if (sourceId && this.tabs.some(source => source.id === sourceId)) tab.sourceId = sourceId
          this.activeId = tab.id; this.recent[kind] = tab.id
          return { ...tab.location, replace: true }
        }
      }
      if (!tab && !forceNew && !requestedId && Object.keys(query).length === 0) {
        tab = this.tabs.find(tab => tab.kind === kind && tab.id === this.recent[kind]) || [...this.tabs].reverse().find(tab => tab.kind === kind)
        if (tab) { this.activeId = tab.id; return { ...tab.location, replace: true } }
      }
      if (!tab) {
        if (this.tabs.length >= maximumInvestigationTabs) { this.notice = `最多打开 ${maximumInvestigationTabs} 个排查页签，请先关闭一个。`; return false }
        const id = createIdempotencyKey('w')
        delete query[workspaceQueryKey]
        const selected = kind === 'logging' ? applyLoggingSelection(this.owner, query) : { query: applyTracingSelection(this.owner, query), remembered: !Object.prototype.hasOwnProperty.call(query, 'namespace') }
        const location = { path: to.path, query: { ...selected.query, [workspaceQueryKey]: id }, hash: to.hash || '' }
        tab = { id, kind, location, title: titleFor(kind, location.query), sourceId: this.tabs.some(tab => tab.id === sourceId) ? sourceId : undefined, remembered: selected.remembered, autoQuery: kind === 'logging' && Boolean(sourceId) }
        this.tabs.push(tab); this.activeId = id; this.recent[kind] = id; this.persist()
        return { ...location, replace: true }
      }
      this.activeId = tab.id; this.recent[kind] = tab.id
      if (tab.restorePending) {
        // The restored form has no cached results. Do not auto-query historical requests on reload.
        tab.restorePending = false
        const restored = { ...tab.location, query: { ...tab.location.query, [workspaceQueryKey]: tab.id } }
        if (!same(query, restored.query)) return { ...restored, replace: true }
      }
      query[workspaceQueryKey] = tab.id
      this.updateLocation(tab.id, { path: to.path, query, hash: to.hash || '' })
      this.notice = ''
      if (sourceId || forceNew) return { ...tab.location, replace: true }
    },
  },
})

export function installInvestigationNavigation(router: Router) {
  const store = useInvestigationWorkspace()
  router.beforeEach(to => {
    const owner = investigationOwner(localStorage.getItem('token') || '')
    if (!owner) { store.clear(); return }
    store.setOwner(owner)
    return store.navigate(to)
  })
}
