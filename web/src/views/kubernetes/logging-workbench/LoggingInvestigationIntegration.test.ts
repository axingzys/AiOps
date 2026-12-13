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

const global = {
  plugins: [createPinia()],
  stubs: {
    RouterLink: { template: '<a><slot /></a>' },
    ElIcon: { template: '<span><slot /></span>' }, ElOption: true, ElDrawer: true,
    ElDialog: { props: ['modelValue', 'title'], template: '<section v-if="modelValue" role="dialog" :aria-label="title"><slot /><slot name="footer" /></section>' },
    ElDatePicker: true, ElTooltip: { template: '<span><slot /></span>' },
    ElSelect: { template: '<div><slot /></div>' }, ElButton: { template: '<button><slot /></button>' },
  },
}
let wrapper: VueWrapper | undefined
let streamController: ReadableStreamDefaultController<Uint8Array>
const line = { timestamp: '2026-10-13T01:00:00Z', unixNano: '1791853200000000000', namespace: 'apps', pod: 'api', container: 'app', message: 'received log' }
const result = { queryId: 'query-1', lines: [line], truncated: false, stats: { totalLines: 1, durationMs: 5 } }
const status = { bound: true, status: 'Healthy', capabilities: { supportsTail: true }, health: { ready: true }, config: { queryLimits: { maxRangeSeconds: 21600 } } }
async function render(view = 'query') {
  route.query = { clusterId: '7', namespace: 'apps', scope: 'pod', pod: 'api', keyword: 'needle', level: 'error', view }
  wrapper = mount(LoggingWorkbench, { global })
  await flushPromises()
  return wrapper
}
async function click(text: string) { await wrapper!.findAll('button').find(button => button.text() === text)!.trigger('click'); await flushPromises() }
async function emitSse(event: string, data: unknown) {
  streamController.enqueue(new TextEncoder().encode(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`))
  await flushPromises()
}
beforeEach(() => {
  // These cases exercise the inline workbench; expansion has its own cases.
  localStorage.setItem('opshub:logging:reading-preferences:v1', JSON.stringify({ autoExpand: false }))
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date('2026-10-13T02:00:00Z'))
  Object.values(api).forEach(mock => mock.mockReset())
  api.getClusterList.mockResolvedValue([{ id: 7, name: 'cluster-seven', status: 1 }])
  api.getLoggingResources.mockResolvedValue({ items: ['apps'], truncated: false })
  api.getLoggingStatus.mockResolvedValue(status)
  api.queryLoggingContext.mockResolvedValue(result)
  api.queryLoggingContextAround.mockResolvedValue(result)
  api.queryLoggingHistogram.mockResolvedValue({ totalLines: 1, intervalMs: 60000, buckets: [] })
  api.listLoggingHistory.mockResolvedValue({ items: [] })
  api.deleteLoggingTailSession.mockResolvedValue({ status: 'closed' })
  api.createLoggingTailSession.mockResolvedValue({ sessionId: 'tail-1', streamUrl: '/test-tail-stream', warnings: [] })
  const body = new ReadableStream<Uint8Array>({ start(controller) { streamController = controller } })
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, status: 200, body }))
})
afterEach(async () => {
  wrapper?.unmount(); wrapper = undefined
  try { streamController.close() } catch { /* Already closed/cancelled by the viewer. */ }
  await flushPromises()
  vi.useRealTimers(); vi.unstubAllGlobals(); vi.restoreAllMocks()
})

describe('container investigation and stopped-tail recovery', () => {
  it('queries the selected container around its timestamp and returns to the executed absolute window', async () => {
    const workbench = await render()
    await workbench.get('form.context-form').trigger('submit')
    await flushPromises()
    const original = api.queryLoggingContext.mock.calls[0]![1]
    await workbench.get('#logging-keyword').setValue('unexecuted edit')
    workbench.findComponent(LoggingLogViewer).vm.$emit('context', line)
    await flushPromises()
    await click('在此容器中继续查询')
    expect(api.queryLoggingContext).toHaveBeenCalledTimes(2)
    expect(api.queryLoggingContext.mock.calls[1]![1]).toMatchObject({ scope: 'container', namespace: 'apps', pod: 'api', container: 'app', start: '2026-10-13T00:55:00.000Z', end: '2026-10-13T01:05:00.000Z', keyword: undefined, keywords: undefined, filters: undefined, level: undefined })
    expect(workbench.find('[aria-label="日志上下文"]').exists()).toBe(false)
    vi.setSystemTime(new Date('2026-10-13T03:00:00Z'))
    await click('返回原查询')
    expect(api.queryLoggingContext.mock.calls[2]![1]).toEqual(original)
    expect(route.query.range).toBe('custom')
    expect(workbench.text()).not.toContain('返回原查询')
  })

  it('retains received logs on manual stop and catches up with the stopped session filters and a frozen time window', async () => {
    const workbench = await render('tail')
    await click('开始跟随')
    await emitSse('line', line)
    await click('停止跟随')
    expect(workbench.findComponent(LoggingLogViewer).props('lines')).toHaveLength(1)
    expect(workbench.get('[data-testid="tail-stopped-notice"]').text()).toContain('已手动停止')
    await workbench.get('#logging-keyword').setValue('unexecuted changed filter')
    vi.setSystemTime(new Date('2026-10-13T02:02:00Z'))
    await click('补查停止至今')
    expect(api.queryLoggingContext).toHaveBeenCalledTimes(1)
    expect(api.queryLoggingContext.mock.calls[0]![1]).toMatchObject({ keyword: 'needle', level: 'error', start: '2026-10-13T02:00:00.000Z', end: '2026-10-13T02:02:00.000Z' })
    expect(route.query.view).toBe('query')
    expect(api.queryLoggingHistogram.mock.calls[0]![1]).toEqual(api.queryLoggingContext.mock.calls[0]![1])
  })

  it('requires an explicit bounded catch-up when the gap exceeds the backend range and freezes time before confirmation', async () => {
    api.getLoggingStatus.mockResolvedValue({ ...status, config: { queryLimits: { maxRangeSeconds: 60 } } })
    const workbench = await render('tail')
    await click('开始跟随')
    await emitSse('line', line)
    await emitSse('close', { reason: 'expired' })
    expect(workbench.get('[data-testid="tail-stopped-notice"]').text()).toContain('会话已到期')
    vi.setSystemTime(new Date('2026-10-13T03:00:00Z'))
    await click('补查停止至今')
    expect(workbench.find('[aria-label="补查范围超出限制"]').exists()).toBe(true)
    expect(api.queryLoggingContext).not.toHaveBeenCalled()
    vi.setSystemTime(new Date('2026-10-13T04:00:00Z'))
    await click('仅补查最近允许范围')
    expect(api.queryLoggingContext.mock.calls[0]![1]).toMatchObject({ start: '2026-10-13T02:59:00.000Z', end: '2026-10-13T03:00:00.000Z' })
    expect(workbench.text()).toContain('更早的缺口未补齐')
  })

  it('retains received logs and records a network interruption reason', async () => {
    const workbench = await render('tail')
    await click('开始跟随')
    await emitSse('line', line)
    streamController.error(new Error('network connection lost'))
    await flushPromises()
    expect(workbench.findComponent(LoggingLogViewer).props('lines')).toHaveLength(1)
    expect(workbench.get('[data-testid="tail-stopped-notice"]').text()).toContain('network connection lost')
    expect(workbench.findComponent(LoggingLogViewer).props('live')).toBe(false)
  })

  it.each(['close', 'error'])('clears every received line after a permission-revoked %s event', async event => {
    const workbench = await render('tail')
    await click('开始跟随')
    await emitSse('line', line)
    await emitSse(event, event === 'close' ? { reason: 'permission_revoked' } : { errorCode: 'LOGGING_PERMISSION_DENIED', message: 'permission revoked' })
    expect(workbench.findComponent(LoggingLogViewer).props('lines')).toEqual([])
    expect(workbench.find('[data-testid="tail-stopped-notice"]').exists()).toBe(false)
    expect(workbench.text()).not.toContain(line.message)
    expect(api.deleteLoggingTailSession).toHaveBeenCalled()
  })

  it('clears a retained stopped result when a new stream is denied over HTTP', async () => {
    const workbench = await render('tail')
    await click('开始跟随')
    await emitSse('line', line)
    await click('停止跟随')
    vi.mocked(fetch).mockResolvedValueOnce({ ok: false, status: 403 } as Response)
    await click('开始跟随')
    expect(workbench.findComponent(LoggingLogViewer).props('lines')).toEqual([])
    expect(workbench.text()).toContain('实时日志访问权限已失效')
    expect(workbench.find('[data-testid="tail-stopped-notice"]').exists()).toBe(false)
  })
})

afterEach(() => localStorage.removeItem('opshub:logging:reading-preferences:v1'))
