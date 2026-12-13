import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import { maximumInvestigationTabs, useInvestigationWorkspace } from './investigationWorkspace'
import { applyLoggingSelection, clearLoggingSelection, readLoggingSelection, rememberLoggingSelection } from '@/components/investigation/loggingSelectionPreferences'
import { parseLoggingWorkbenchContext } from '@/views/kubernetes/logging-workbench/loggingWorkbenchModel'

beforeEach(() => { localStorage.clear(); sessionStorage.clear(); setActivePinia(createPinia()) })
async function fixture() {
  const store = useInvestigationWorkspace(); store.setOwner('user-1')
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/', component: {} }, { path: '/kubernetes/logging', component: {} }, { path: '/kubernetes/tracing', component: {} },
  ] })
  router.beforeEach(to => store.navigate(to))
  return { store, router }
}
describe('investigation tabs', () => {
  it('reactivates the existing sidebar tab without replacing an unexecuted draft', async () => {
    const { store, router } = await fixture()
    await router.push('/kubernetes/logging?clusterId=1&namespace=apps')
    const original = store.activeTab!
    store.updateDraft(original.id, { clusterId: '1', namespace: 'payments', keywords: ['draft-only'] })
    await router.push('/kubernetes/tracing?clusterId=1')
    await router.push('/kubernetes/logging')
    expect(store.tabs).toHaveLength(2)
    expect(store.activeId).toBe(original.id)
    expect(store.activeTab!.draft!.keywords).toEqual(['draft-only'])
    expect(store.activeTab!.location.query.namespace).toBe('apps')
  })
  it('deduplicates a trace in the same cluster, retaining the executed time window and latest source', async () => {
    const { store, router } = await fixture()
    await router.push('/kubernetes/logging?clusterId=1')
    const source = store.activeId
    const traceId = 'a'.repeat(32)
    await router.push({ path: '/kubernetes/tracing', query: { clusterId: '1', traceId, start: 'first-window', sourceWorkspace: source } })
    const traceTab = store.activeId
    await router.push('/kubernetes/logging?clusterId=1&newWorkspace=1')
    const latestSource = store.activeId
    await router.push({ path: '/kubernetes/tracing', query: { clusterId: '1', traceId, start: 'different-window', spanId: 'b'.repeat(16), sourceWorkspace: latestSource } })
    expect(store.activeId).toBe(traceTab)
    expect(store.activeTab!.location.query.start).toBe('first-window')
    expect(store.activeTab!.location.query.spanId).toBe('b'.repeat(16))
    expect(store.activeTab!.sourceId).toBe(latestSource)
    await router.push({ path: '/kubernetes/tracing', query: { clusterId: '2', traceId } })
    expect(store.activeId).not.toBe(traceTab)
  })
  it('returns from the sidebar to the last active query, even when a newer tab exists', async () => {
    const { store, router } = await fixture()
    await router.push('/kubernetes/logging?clusterId=1')
    const first = store.activeTab!
    await router.push('/kubernetes/logging?clusterId=1&newWorkspace=1')
    const second = store.activeId
    await router.push(first.location)
    await router.push('/kubernetes/tracing?clusterId=1')
    await router.push('/kubernetes/logging')
    expect(store.activeId).toBe(first.id)
    expect(store.activeId).not.toBe(second)
  })
  it('restores conditions with no raw query results, then clears the workspace on logout', async () => {
    const { store, router } = await fixture()
    await router.push('/kubernetes/logging?clusterId=1&namespace=apps')
    const id = store.activeId
    store.updateDraft(id, { clusterId: '1', namespace: 'payments', keywords: ['pending'] })
    setActivePinia(createPinia())
    const restored = useInvestigationWorkspace(); restored.setOwner('user-1')
    expect(restored.tabs[0]!.restored).toBe(true)
    expect(restored.tabs[0]!.location.query).toMatchObject({ namespace: 'payments', keywords: ['pending'] })
    expect(Object.keys(restored.tabs[0]!)).not.toContain('results')
    restored.clear()
    expect(restored.tabs).toEqual([])
    restored.setOwner('user-1')
    expect(restored.tabs).toEqual([])
  })
  it('bounds memory without evicting open results, and forgets closed source pointers', async () => {
    const { store, router } = await fixture()
    for (let i = 0; i < maximumInvestigationTabs; i++) await router.push('/kubernetes/logging?newWorkspace=1')
    const ids = store.tabs.map(tab => tab.id)
    await router.push('/kubernetes/logging?newWorkspace=1')
    expect(store.tabs.map(tab => tab.id)).toEqual(ids)
    expect(store.notice).toContain('先关闭一个')
    store.tabs[1]!.sourceId = ids[0]
    store.close(ids[0]!)
    expect(store.tabs[0]!.sourceId).toBeUndefined()
  })
  it('closes all tabs while keeping the current owner active and bumping KeepAlive epoch', async () => {
    const { store, router } = await fixture()
    await router.push('/kubernetes/logging?clusterId=1&namespace=apps')
    await router.push('/kubernetes/tracing?clusterId=1')
    const previousEpoch = store.epoch
    store.closeAll()
    expect(store.tabs).toEqual([])
    expect(store.activeId).toBe('')
    expect(store.recent).toEqual({})
    expect(store.owner).toBe('user-1')
    expect(store.epoch).toBe(previousEpoch + 1)
    setActivePinia(createPinia())
    const reloaded = useInvestigationWorkspace(); reloaded.setOwner('user-1')
    expect(reloaded.tabs).toEqual([])
  })
})
describe('account and cluster selection memory', () => {
  it('isolates accounts/clusters and excludes search terms, filters and absolute dates', () => {
    rememberLoggingSelection('user-1', 1, parseLoggingWorkbenchContext({ namespace: 'apps', scope: 'workload', workloadNames: ['api', 'checkout'], keyword: 'secret search', start: 'yesterday', range: 'custom', level: 'error', limit: '200' }))
    const saved = readLoggingSelection('user-1', 1)
    expect(saved).toMatchObject({ namespace: 'apps', scope: 'workload', workloadNames: ['api', 'checkout'], level: 'error', limit: '200', range: '15m' })
    expect(saved).not.toHaveProperty('keyword')
    expect(saved).not.toHaveProperty('start')
    expect(readLoggingSelection('user-2', 1)).toEqual({})
    expect(readLoggingSelection('user-1', 2)).toEqual({})
    clearLoggingSelection('user-1', 1)
    expect(readLoggingSelection('user-1', 1)).toEqual({})
  })
  it('preserves an explicit resource link instead of combining it with remembered selectors', () => {
    rememberLoggingSelection('user-1', 1, parseLoggingWorkbenchContext({ namespace: 'apps', scope: 'workload', workloadNames: ['api'], level: 'error' }))
    const plain = applyLoggingSelection('user-1', { clusterId: '1' })
    expect(plain.remembered).toBe(true)
    expect(plain.query.scope).toBe('workload')
    const linked = applyLoggingSelection('user-1', { clusterId: '1', namespace: 'payments', scope: 'namespace', level: 'info' })
    expect(linked.remembered).toBe(false)
    expect(linked.query).not.toHaveProperty('workloadNames')
    expect(linked.query).toMatchObject({ namespace: 'payments', scope: 'namespace', level: 'info' })
  })
})
