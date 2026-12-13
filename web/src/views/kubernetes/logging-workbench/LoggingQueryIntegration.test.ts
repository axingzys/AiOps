import { createPinia } from 'pinia'
import { computed, reactive } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const api = vi.hoisted(() => ({
  getClusterList: vi.fn(), getLoggingStatus: vi.fn(), getLoggingResources: vi.fn(),
  queryLoggingContext: vi.fn(), queryLoggingHistogram: vi.fn(), queryLoggingContextAround: vi.fn(),
  exportLogging: vi.fn(), saveLoggingQuery: vi.fn(), listLoggingSavedQueries: vi.fn(),
  deleteLoggingSavedQuery: vi.fn(), listLoggingHistory: vi.fn(), getLoggingShare: vi.fn(),
  shareLoggingQuery: vi.fn(), createLoggingTailSession: vi.fn(), deleteLoggingTailSession: vi.fn(),
}))
const route = vi.hoisted(() => ({ query: {} as Record<string, unknown>, hash: '', name: 'K8sLoggingWorkbench' }))
vi.mock('@/api/kubernetes', () => api)
vi.mock('vue-router', async importOriginal => ({
  ...await importOriginal<typeof import('vue-router')>(),
  useRoute: () => reactive(route),
  useRouter: () => ({
    currentRoute: computed(() => reactive(route)),
    replace: async (location: { query?: Record<string, unknown> }) => { if (location.query) reactive(route).query = location.query },
    resolve: () => ({ href: '/kubernetes/logging' }),
  }),
}))

import LoggingWorkbench from './LoggingWorkbench.vue'
import LoggingLogViewer from './LoggingLogViewer.vue'
import LoggingHistogram from './LoggingHistogram.vue'

const global = {
  plugins: [createPinia()],
  stubs: {
    RouterLink: { template: '<a><slot /></a>' },
    ElIcon: { template: '<span><slot /></span>' }, ElOption: true, ElDrawer: true,
    ElDialog: { props: ['modelValue', 'title'], template: '<section v-if="modelValue" role="dialog" :aria-label="title"><slot /><slot name="footer" /></section>' },
    ElDatePicker: true, ElTooltip: { template: '<span><slot /></span>' },
    ElSelect: { template: '<div><slot /></div>' },
    ElButton: { template: '<button><slot /></button>' },
  },
}
let wrapper: VueWrapper | undefined
const line = (message: string) => ({ timestamp: '2026-10-13T01:00:00Z', unixNano: '1', namespace: 'apps', pod: 'api', container: 'app', message })
const queryResult = (message: string, nextCursor?: string) => ({ queryId: message, lines: [line(message)], nextCursor, truncated: !!nextCursor, stats: { totalLines: 1, durationMs: 5 } })
const histogram = (count: number) => ({ totalLines: count, intervalMs: 60000, buckets: [{ start: '2026-10-13T00:00:00Z', end: '2026-10-13T00:01:00Z', count }] })
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}
async function render() {
  wrapper = mount(LoggingWorkbench, { global })
  await flushPromises()
  return wrapper
}
async function submit() { await wrapper!.get('form.context-form').trigger('submit'); await flushPromises() }
beforeEach(() => {
  // These cases exercise the inline workbench; expansion has its own cases.
  localStorage.setItem('opshub:logging:reading-preferences:v1', JSON.stringify({ autoExpand: false }))
  route.query = { clusterId: '7', namespace: 'apps', scope: 'pod', pod: 'api' }
  Object.values(api).forEach(mock => mock.mockReset())
  api.getClusterList.mockResolvedValue([{ id: 7, name: 'cluster-seven', status: 1 }])
  api.getLoggingResources.mockResolvedValue({ items: ['apps'], truncated: false })
  api.getLoggingStatus.mockResolvedValue({ bound: true, status: 'Healthy', capabilities: { supportsTail: true }, health: { ready: true }, config: {} })
  api.queryLoggingContext.mockResolvedValue(queryResult('current log'))
  api.queryLoggingHistogram.mockResolvedValue(histogram(222))
  api.listLoggingHistory.mockResolvedValue({ items: [] })
})
afterEach(() => { wrapper?.unmount(); wrapper = undefined; vi.restoreAllMocks() })

describe('logging query request lifetimes', () => {
  it.each([401, 403])('clears loaded logs and the snapshot dialog after export receives %s', async status => {
    const pending = deferred<Blob>()
    api.exportLogging.mockReturnValueOnce(pending.promise)
    const workbench = await render()
    await submit()
    await workbench.findAll('button').find(button => button.text() === '导出已加载')!.trigger('click')
    expect(workbench.find('[aria-label="导出已加载日志"]').exists()).toBe(true)
    workbench.findComponent(LoggingLogViewer).vm.$emit('export', 'json')
    pending.reject({ response: { status }, message: '导出时日志权限已撤销' })
    await flushPromises()
    expect(workbench.findComponent(LoggingLogViewer).props('lines')).toEqual([])
    expect(workbench.find('[aria-label="导出已加载日志"]').exists()).toBe(false)
    expect(workbench.text()).toContain('导出时日志权限已撤销')
  })

  it.each(['success', 'denied'])('ignores a stale export %s after another query succeeds', async outcome => {
    const pending = deferred<Blob>()
    api.exportLogging.mockReturnValueOnce(pending.promise)
    const create = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:logs')
    const workbench = await render()
    await submit()
    workbench.findComponent(LoggingLogViewer).vm.$emit('export', 'json')
    api.queryLoggingContext.mockResolvedValueOnce(queryResult('new query log'))
    await submit()
    if (outcome === 'success') pending.resolve(new Blob(['old exported logs']))
    else pending.reject({ response: { status: 403 }, message: 'old export denied' })
    await flushPromises()
    expect(workbench.findComponent(LoggingLogViewer).props('lines')[0].message).toBe('new query log')
    expect(workbench.text()).not.toContain('old export denied')
    expect(create).not.toHaveBeenCalled()
  })

  it('exports the loaded snapshot with its original query, then releases the dialog after access is revoked', async () => {
    const counts = deferred<ReturnType<typeof histogram>>()
    api.queryLoggingHistogram.mockReturnValueOnce(counts.promise)
    api.queryLoggingContext.mockResolvedValueOnce(queryResult('first page', 'older')).mockResolvedValueOnce(queryResult('older page'))
    let downloaded: Blob | undefined
    vi.spyOn(URL, 'createObjectURL').mockImplementation(blob => { downloaded = blob as Blob; return 'blob:logs' })
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    const workbench = await render()
    await submit()
    const originalQuery = api.queryLoggingContext.mock.calls[0]![1]
    workbench.findComponent(LoggingLogViewer).vm.$emit('load-more')
    await flushPromises()
    await workbench.get('#logging-keyword').setValue('not executed')
    await workbench.get('#logging-keyword').trigger('keydown', { key: 'Enter' })
    const exportButton = () => workbench.findAll('button').find(button => button.text() === '导出已加载')!
    await exportButton().trigger('click')
    const dialog = workbench.get('[aria-label="导出已加载日志"]')
    await dialog.findAll('button').find(button => button.text() === '下载 JSON')!.trigger('click')
    const data = JSON.parse(await downloaded!.text())
    expect(data.metadata.query).toEqual(originalQuery)
    expect(data.lines.map((record: { message: string }) => record.message)).toEqual(['first page', 'older page'])
    expect(api.queryLoggingContext).toHaveBeenCalledTimes(2)
    expect(api.exportLogging).not.toHaveBeenCalled()
    await exportButton().trigger('click')
    counts.reject({ response: { status: 403 }, message: '日志权限已撤销' })
    await flushPromises()
    expect(workbench.find('[aria-label="导出已加载日志"]').exists()).toBe(false)
    expect(exportButton()).toBeUndefined()
  })

  it('clears log data after a histogram permission failure and rejects a late pagination response', async () => {
    const counts = deferred<ReturnType<typeof histogram>>()
    const page = deferred<ReturnType<typeof queryResult>>()
    api.queryLoggingHistogram.mockReturnValueOnce(counts.promise)
    api.queryLoggingContext.mockResolvedValueOnce(queryResult('protected log', 'cursor-1')).mockReturnValueOnce(page.promise)
    const workbench = await render()
    await submit()
    workbench.findComponent(LoggingLogViewer).vm.$emit('load-more')
    await flushPromises()
    expect(api.queryLoggingContext).toHaveBeenCalledTimes(2)
    counts.reject({ response: { status: 403 }, message: '日志权限已撤销' })
    await flushPromises()
    expect(workbench.findComponent(LoggingLogViewer).props('lines')).toEqual([])
    expect(workbench.findComponent(LoggingHistogram).exists()).toBe(false)
    expect(workbench.text()).toContain('日志权限已撤销')
    page.resolve(queryResult('late private log'))
    await flushPromises()
    expect(workbench.findComponent(LoggingLogViewer).props('lines')).toEqual([])
    expect(workbench.text()).not.toContain('late private log')
  })

  it.each(['new query', 'new resource'])('ignores old histogram results after a %s', async change => {
    const oldCounts = deferred<ReturnType<typeof histogram>>()
    api.queryLoggingHistogram.mockReturnValueOnce(oldCounts.promise).mockResolvedValueOnce(histogram(222))
    const workbench = await render()
    await submit()
    if (change === 'new resource') {
      reactive(route).query = { ...route.query, pod: 'api-new' }
      await flushPromises()
    }
    api.queryLoggingContext.mockResolvedValueOnce(queryResult('newest log'))
    await submit()
    expect(workbench.findComponent(LoggingHistogram).props('result').totalLines).toBe(222)
    oldCounts.resolve(histogram(999))
    await flushPromises()
    expect(workbench.findComponent(LoggingHistogram).props('result').totalLines).toBe(222)
    expect(workbench.findComponent(LoggingLogViewer).props('lines')[0].message).toBe('newest log')
  })

  it('ignores a stale histogram error after a new query has succeeded', async () => {
    const oldCounts = deferred<ReturnType<typeof histogram>>()
    api.queryLoggingHistogram.mockReturnValueOnce(oldCounts.promise).mockResolvedValueOnce(histogram(222))
    const workbench = await render()
    await submit()
    await submit()
    oldCounts.reject({ response: { status: 403 }, message: 'stale denied response' })
    await flushPromises()
    expect(workbench.findComponent(LoggingHistogram).props('result').totalLines).toBe(222)
    expect(workbench.findComponent(LoggingLogViewer).props('lines')).toHaveLength(1)
    expect(workbench.text()).not.toContain('stale denied response')
  })
})

afterEach(() => localStorage.removeItem('opshub:logging:reading-preferences:v1'))

describe('manual query auto expansion', () => {
  beforeEach(() => localStorage.removeItem('opshub:logging:reading-preferences:v1'))
  it('expands immediately on a successful manual query without waiting for the histogram, and stays closed during pagination', async () => {
    const counts = deferred<ReturnType<typeof histogram>>()
    api.queryLoggingHistogram.mockReturnValueOnce(counts.promise)
    api.queryLoggingContext.mockResolvedValueOnce(queryResult('first', 'next')).mockResolvedValueOnce(queryResult('older'))
    const workbench = await render()
    const viewer = () => workbench.findComponent(LoggingLogViewer)
    expect(viewer().props('expanded')).toBe(false)
    await submit()
    expect(viewer().props('expanded')).toBe(true)
    viewer().vm.$emit('update:expanded', false)
    await flushPromises()
    viewer().vm.$emit('load-more')
    await flushPromises()
    counts.resolve(histogram(2))
    await flushPromises()
    expect(viewer().props('expanded')).toBe(false)
    expect(viewer().props('lines')).toHaveLength(2)
    await submit()
    expect(viewer().props('expanded')).toBe(true)
  })
  it.each(['empty', 'failure', 'hidden', 'disabled'])('does not expand for %s results', async scenario => {
    if (scenario === 'empty') api.queryLoggingContext.mockResolvedValueOnce({ ...queryResult('empty'), lines: [] })
    if (scenario === 'failure') api.queryLoggingContext.mockRejectedValueOnce(new Error('unavailable'))
    if (scenario === 'hidden') vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    if (scenario === 'disabled') localStorage.setItem('opshub:logging:reading-preferences:v1', '{"autoExpand":false}')
    const workbench = await render()
    await submit()
    expect(workbench.findComponent(LoggingLogViewer).props('expanded')).toBe(false)
  })
  it('does not reopen after a user exits while the manual request is still pending', async () => {
    const pending = deferred<ReturnType<typeof queryResult>>()
    api.queryLoggingContext.mockReturnValueOnce(pending.promise)
    const workbench = await render()
    await workbench.get('form.context-form').trigger('submit')
    await flushPromises()
    const viewer = workbench.findComponent(LoggingLogViewer)
    viewer.vm.$emit('update:expanded', true)
    viewer.vm.$emit('update:expanded', false)
    pending.resolve(queryResult('late'))
    await flushPromises()
    expect(viewer.props('expanded')).toBe(false)
    expect(viewer.props('lines')).toHaveLength(1)
  })
  it('ignores stale manual results when the resource changes', async () => {
    const pending = deferred<ReturnType<typeof queryResult>>()
    api.queryLoggingContext.mockReturnValueOnce(pending.promise)
    const workbench = await render()
    await workbench.get('form.context-form').trigger('submit')
    await flushPromises()
    reactive(route).query = { ...route.query, pod: 'another' }
    await flushPromises()
    pending.resolve(queryResult('stale'))
    await flushPromises()
    expect(workbench.findComponent(LoggingLogViewer).props('expanded')).toBe(false)
    expect(workbench.findComponent(LoggingLogViewer).props('lines')).toEqual([])
  })
})

it('submits changed container arrays after restoring a multi-container URL', async () => {
  route.query = { clusterId: '7', scope: 'container', namespace: 'apps', pod: 'api', containers: ['app', 'sidecar'] }
  const workbench = await render()
  const filters = workbench.findComponent({ name: 'LoggingFilters' })
  filters.props('context').containers = ['app', 'old-container', 'sidecar']
  await submit()
  expect(api.queryLoggingContext).toHaveBeenCalledWith(7, expect.objectContaining({ pod: 'api', containers: ['app', 'old-container', 'sidecar'] }))
})
