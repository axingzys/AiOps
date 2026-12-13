import { createPinia } from 'pinia'
import { computed, reactive } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const api = vi.hoisted(() => ({
  getClusterList: vi.fn(), getLoggingStatus: vi.fn(), getLoggingResources: vi.fn(),
  queryLoggingContext: vi.fn(), queryLoggingHistogram: vi.fn(), queryLoggingContextAround: vi.fn(),
  exportLogging: vi.fn(), saveLoggingQuery: vi.fn(), listLoggingSavedQueries: vi.fn(),
  deleteLoggingSavedQuery: vi.fn(), listLoggingHistory: vi.fn(), getLoggingShare: vi.fn(),
  shareLoggingQuery: vi.fn(), listLoggingShares: vi.fn(), revokeLoggingShare: vi.fn(),
  createLoggingTailSession: vi.fn(), deleteLoggingTailSession: vi.fn(),
}))
const dialogs = vi.hoisted(() => ({ prompt: vi.fn(), confirm: vi.fn(), success: vi.fn(), error: vi.fn(), warning: vi.fn() }))
const route = vi.hoisted(() => ({ query: {} as Record<string, unknown>, hash: '', name: 'K8sLoggingWorkbench' }))
vi.mock('@/api/kubernetes', () => api)
vi.mock('element-plus', async original => ({
  ...await original<typeof import('element-plus')>(),
  ElMessageBox: { prompt: dialogs.prompt, confirm: dialogs.confirm },
  ElMessage: { success: dialogs.success, error: dialogs.error, warning: dialogs.warning },
}))
vi.mock('vue-router', async importOriginal => ({
  ...await importOriginal<typeof import('vue-router')>(),
  useRoute: () => reactive(route),
  useRouter: () => ({
    currentRoute: computed(() => reactive(route)),
    replace: async (location: { query?: Record<string, unknown> }) => { if (location.query) reactive(route).query = location.query },
    resolve: (location: { query?: Record<string, unknown> }) => ({ href: `/kubernetes/logging?clusterId=${location.query?.clusterId}&shareId=${location.query?.shareId}` }),
  }),
}))
import LoggingWorkbench from './LoggingWorkbench.vue'
import LoggingOwnedShares from './LoggingOwnedShares.vue'

const global = {
  plugins: [createPinia()],
  stubs: {
    RouterLink: { template: '<a><slot /></a>' },
    ElIcon: { template: '<span><slot /></span>' }, ElOption: true, ElDrawer: true,
    ElDialog: { props: ['modelValue', 'title'], template: '<section v-if="modelValue" role="dialog" :aria-label="title"><slot /><slot name="footer" /></section>' },
    ElDatePicker: true, ElTooltip: { template: '<span><slot /></span>' },
    ElSelect: { template: '<div><slot /></div>' },
    ElButton: { props: ['loading'], template: '<button :aria-busy="Boolean(loading)"><slot /></button>' },
  },
}
let wrapper: VueWrapper | undefined
const shareItem = (clusterId = 7) => ({ shareId: `owned-${clusterId}`, queryId: 'query-1', namespace: `protected-cluster-${clusterId}`, scope: 'namespace', createdAt: '2026-10-13T01:00:00Z', expiresAt: '2099-01-01T00:00:00Z' })
function deferred<T>() {
  let resolve!: (value: T) => void, reject!: (reason: unknown) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}
async function render() { wrapper = mount(LoggingWorkbench, { global }); await flushPromises(); return wrapper }
async function submit() { await wrapper!.get('form.context-form').trigger('submit'); await flushPromises() }
async function action(name: string) { await wrapper!.get('.viewer-actions').findAll('button').find(button => button.text() === name)!.trigger('click'); await flushPromises() }
async function navigate(name: string) { await wrapper!.findAll('button').find(button => button.text() === name)!.trigger('click'); await flushPromises() }
async function createShare() { await wrapper!.get('.share-create button').trigger('click'); await flushPromises() }
async function readShare(id: string) { await wrapper!.get('#logging-share-id').setValue(id); await wrapper!.get('form.share-lookup').trigger('submit'); await flushPromises() }
beforeEach(() => {
  // These cases exercise the inline workbench; expansion has its own cases.
  localStorage.setItem('opshub:logging:reading-preferences:v1', JSON.stringify({ autoExpand: false }))
  route.query = { clusterId: '7', namespace: 'apps', scope: 'pod', pod: 'api', range: '6h', keyword: 'executed-filter' }
  Object.values(api).forEach(mock => mock.mockReset())
  Object.values(dialogs).forEach(mock => mock.mockReset())
  dialogs.prompt.mockResolvedValue({ value: '我的收藏' })
  dialogs.confirm.mockResolvedValue(undefined)
  api.getClusterList.mockResolvedValue([{ id: 7, name: 'cluster-seven', status: 1 }, { id: 8, name: 'cluster-eight', status: 1 }])
  api.getLoggingResources.mockResolvedValue({ items: ['apps'], truncated: false })
  api.getLoggingStatus.mockResolvedValue({ bound: true, status: 'Healthy', capabilities: { supportsTail: true }, health: { ready: true }, config: {} })
  api.queryLoggingContext.mockResolvedValue({ queryId: 'executed-query', lines: [{ timestamp: '2026-10-13T01:00:00Z', message: 'log', namespace: 'apps', pod: 'api', container: 'app' }], stats: { totalLines: 1, durationMs: 1 } })
  api.queryLoggingHistogram.mockResolvedValue({ totalLines: 1, intervalMs: 60000, buckets: [] })
  api.listLoggingShares.mockImplementation((clusterId: number) => Promise.resolve({ items: [shareItem(clusterId)], truncated: false }))
  api.getLoggingShare.mockImplementation((_clusterId: number, id: string) => Promise.resolve({ queryId: id, namespace: 'read-result', scope: 'namespace', createdAt: '2026-10-13T01:00:00Z' }))
  api.saveLoggingQuery.mockResolvedValue({ queryId: 'saved' })
  api.listLoggingHistory.mockResolvedValue({ items: [] })
  api.listLoggingSavedQueries.mockResolvedValue({ items: [] })
})
afterEach(() => { wrapper?.unmount(); wrapper = undefined; vi.restoreAllMocks() })

describe('query library and sharing integration lifetimes', () => {
  it.each(['6h', 'custom'])('saves the executed %s range and query id even after the form is edited', async range => {
    route.query = { ...route.query, range, ...(range === 'custom' ? { start: '2026-10-13T00:00:00Z', end: '2026-10-13T01:00:00Z' } : {}) }
    const workbench = await render()
    await submit()
    await workbench.findAll('button').find(button => button.text() === '5 分钟')!.trigger('click')
    await workbench.get('#logging-keyword').setValue('unsent filter')
    await action('收藏查询')
    expect(api.saveLoggingQuery).toHaveBeenCalledWith(7, { name: '我的收藏', queryId: 'executed-query', relativeRange: range })
    expect(api.queryLoggingContext).toHaveBeenCalledTimes(1)
  })

  it('captures the save target before the naming dialog and cancels a pending save after cluster changes', async () => {
    const prompt = deferred<{ value: string }>()
    dialogs.prompt.mockReturnValueOnce(prompt.promise)
    await render(); await submit(); await action('收藏查询')
    reactive(route).query = { ...route.query, clusterId: '8' }
    await flushPromises()
    prompt.resolve({ value: 'wrong cluster' }); await flushPromises()
    expect(api.saveLoggingQuery).not.toHaveBeenCalled()
  })

  it('loads a newly typed share id on the first submit', async () => {
    await render(); await navigate('查询分享')
    await readShare('first-manual-share')
    expect(api.getLoggingShare).toHaveBeenCalledExactlyOnceWith(7, 'first-manual-share')
    expect(wrapper!.get('.shared-query').text()).toContain('read-result')
  })

  it.each(['success', 'denied'])('ignores a stale share creation %s after switching clusters', async outcome => {
    const pending = deferred<{ shareId: string; expiresAt: string }>()
    api.shareLoggingQuery.mockReturnValueOnce(pending.promise)
    const workbench = await render(); await submit(); await action('分享查询'); await createShare()
    reactive(route).query = { ...route.query, clusterId: '8' }
    await flushPromises()
    if (outcome === 'success') pending.resolve({ shareId: 'stale-created-share', expiresAt: '2099-01-01T00:00:00Z' })
    else pending.reject({ response: { status: 403 }, message: 'stale share denied' })
    await flushPromises()
    expect(route.query.clusterId).toBe('8')
    expect(route.query.shareId).not.toBe('stale-created-share')
    expect(workbench.text()).toContain('protected-cluster-8')
    expect(workbench.text()).not.toMatch(/protected-cluster-7|stale share denied/)
    expect(workbench.find('#logging-share-url').exists()).toBe(false)
  })

  it('does not force the user back to sharing after a late creation response', async () => {
    const pending = deferred<{ shareId: string; expiresAt: string }>()
    api.shareLoggingQuery.mockReturnValueOnce(pending.promise)
    await render(); await submit(); await action('分享查询'); await createShare(); await navigate('日志检索')
    pending.resolve({ shareId: 'stale-share', expiresAt: '2099-01-01T00:00:00Z' }); await flushPromises()
    expect(route.query.view).toBe('query')
    expect(route.query.shareId).toBeUndefined()
  })

  it.each(['success', 'denied'])('ignores a stale share lookup %s after switching clusters', async outcome => {
    const pending = deferred<Record<string, unknown>>()
    api.getLoggingShare.mockReturnValueOnce(pending.promise)
    const workbench = await render(); await navigate('查询分享'); await readShare('old-cluster-share')
    reactive(route).query = { ...route.query, clusterId: '8', shareId: undefined }
    await flushPromises()
    if (outcome === 'success') pending.resolve({ queryId: 'old-share', namespace: 'stale-private-namespace', scope: 'namespace', createdAt: '2026-10-13T01:00:00Z' })
    else pending.reject({ response: { status: 403 }, message: 'stale lookup denied' })
    await flushPromises()
    expect(route.query.clusterId).toBe('8')
    expect(workbench.text()).toContain('protected-cluster-8')
    expect(workbench.text()).not.toMatch(/stale-private-namespace|stale lookup denied/)
    expect(workbench.find('.shared-query').exists()).toBe(false)
    expect(workbench.find('#logging-share-url').exists()).toBe(false)
  })

  it('lets an explicit share lookup supersede creation and releases the create loading state', async () => {
    const pending = deferred<{ shareId: string; expiresAt: string }>()
    api.shareLoggingQuery.mockReturnValueOnce(pending.promise)
    await render(); await submit(); await action('分享查询'); await createShare()
    await readShare('chosen-share')
    expect(wrapper!.get('.share-create button').attributes('aria-busy')).toBe('false')
    pending.resolve({ shareId: 'unwanted-created-share', expiresAt: '2099-01-01T00:00:00Z' }); await flushPromises()
    expect(route.query.shareId).toBe('chosen-share')
    expect((wrapper!.get('#logging-share-url').element as HTMLInputElement).value).toContain('chosen-share')
  })

  it.each(['create', 'read'])('clears the owned list when parent share %s receives an authorization failure', async operation => {
    await render(); await submit(); await action('分享查询')
    expect(wrapper!.text()).toContain('protected-cluster-7')
    const denied = { response: { status: 403 }, message: 'sharing permission revoked' }
    if (operation === 'create') { api.shareLoggingQuery.mockRejectedValueOnce(denied); await createShare() }
    else { api.getLoggingShare.mockRejectedValueOnce(denied); await readShare('forbidden-share') }
    expect(wrapper!.findComponent(LoggingOwnedShares).exists()).toBe(false)
    expect(wrapper!.text()).not.toContain('protected-cluster-7')
    expect(wrapper!.text()).toContain('sharing permission revoked')
  })

  it('keeps loaded log viewer mounted in docked side-drawer mode and supports histogram zoom-out', async () => {
    api.queryLoggingHistogram.mockResolvedValue({
      totalLines: 12,
      intervalMs: 60000,
      buckets: [
        { start: '2026-10-13T00:00:00.000Z', end: '2026-10-13T00:01:00.000Z', count: 5 },
        { start: '2026-10-13T00:01:00.000Z', end: '2026-10-13T00:02:00.000Z', count: 7 },
      ],
    })
    const workbench = await render()
    await submit()
    await workbench.get('[aria-label="在已加载日志中查找"]').setValue('log')
    // Opening saved queries docks the side drawer without unmounting LoggingLogViewer or losing local find text
    await navigate('收藏查询')
    expect(workbench.find('.workbench-side-drawer').exists()).toBe(true)
    expect((workbench.get('[aria-label="在已加载日志中查找"]').element as HTMLInputElement).value).toBe('log')
    await workbench.get('[aria-label="收起面板返回日志检索"]').trigger('click')
    await flushPromises()
    expect(route.query.view).toBe('query')
    expect((workbench.get('[aria-label="在已加载日志中查找"]').element as HTMLInputElement).value).toBe('log')

    // Drill down on first histogram bucket, then zoom out back to previous window
    const initialStart = api.queryLoggingContext.mock.calls[0]![1].start
    const initialEnd = api.queryLoggingContext.mock.calls[0]![1].end
    await workbench.findAll('.histogram-bucket')[0]!.trigger('click')
    await flushPromises()
    expect(api.queryLoggingContext).toHaveBeenCalledTimes(2)
    expect(api.queryLoggingContext.mock.calls[1]![1]).toMatchObject({
      start: '2026-10-13T00:00:00.000Z',
      end: '2026-10-13T00:01:00.000Z',
    })
    await workbench.findAll('button').find(b => b.text().includes('回退上一时段'))!.trigger('click')
    await flushPromises()
    expect(api.queryLoggingContext).toHaveBeenCalledTimes(3)
    expect(api.queryLoggingContext.mock.calls[2]![1]).toMatchObject({
      start: initialStart,
      end: initialEnd,
    })
  })
})

afterEach(() => localStorage.removeItem('opshub:logging:reading-preferences:v1'))
