import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import TracingWorkbench from './TracingWorkbench.vue'

const api = vi.hoisted(() => ({ clusters: vi.fn(), namespaces: vi.fn(), status: vi.fn(), loggingStatus: vi.fn(), trace: vi.fn(), logs: vi.fn(), search: vi.fn(), diagnostics: vi.fn() }))
vi.mock('@/api/kubernetes', () => ({ getClusterList: api.clusters, getNamespaces: api.namespaces }))
vi.mock('@/api/kubernetesTracing', () => ({ getTracingStatus: api.status, getTracingLoggingStatus: api.loggingStatus, queryTrace: api.trace, queryTracingLogs: api.logs, searchTraces: api.search, getTracingDiagnostics: api.diagnostics }))
const traceId = '863ac2e631d154f8928f12fafca6076f', spanId = '0000000000000001'
const status = { configured: true, readOnlyConfigured: true, canManage: false, generation: 1, state: 'configured', message: '', allNamespaces: false, allowedNamespaces: ['apps'], limits: { maxSpans: 5000, maxRangeHours: 168 } }
const result = { traceId, startTime: '2026-10-17T16:44:25.740Z', durationNs: '1000000', spanCount: 1, serviceCount: 1, rootSpanIds: [spanId], warnings: [], spans: [{ spanId, serviceName: 'private-api', name: 'sensitive-result', kind: 'server', status: 'ok', startTime: '2026-10-17T16:44:25.740Z', durationNs: '1000000', offsetNs: '0', attributes: {}, resourceAttributes: {}, events: [], logsContext: { namespace: 'apps', pod: 'pod-a', container: 'app', traceId, spanId, start: '2026-10-17T16:44:23.740Z', end: '2026-10-17T16:44:27.741Z' } }] }
const searchResult = { results: [{ traceId, rootServiceName: 'private-api', rootTraceName: 'sensitive-operation', startTime: result.startTime, durationNs: result.durationNs, spanCount: 1, serviceCount: 1, errorCount: 0 }], warnings: [], truncated: false }
const selectStub = {
  props: ['modelValue', 'disabled'],
  emits: ['change'],
  template: `<select :value="modelValue" :disabled="disabled" @change="$emit('change', Number($event.target.value))"><slot /></select>`,
}
const optionStub = {
  props: ['value', 'label'],
  template: '<option :value="value">{{ label }}</option>',
}
let wrapper: VueWrapper | undefined
beforeEach(() => {
  api.clusters.mockResolvedValue([{ id: 4, name: 'cluster-a' }, { id: 5, name: 'cluster-b' }])
  api.namespaces.mockResolvedValue([{ name: 'apps' }]); api.status.mockResolvedValue(status)
  api.loggingStatus.mockResolvedValue({ bound: true, status: 'Ready', health: {}, capabilities: { hasNamespaceLabel: true }, readOnlyAccess: { configured: true } })
  api.trace.mockResolvedValue(result); api.logs.mockResolvedValue({ lines: [], nextCursor: '', truncated: false, stats: { totalLines: 0, durationMs: 1 } })
  api.search.mockResolvedValue(searchResult)
  api.diagnostics.mockResolvedValue({ checkedAt: result.startTime, state: 'ready', capabilities: { traceById: true, search: true, diagnostics: true }, checks: [], suggestions: [] })
})
afterEach(() => wrapper?.unmount())
async function start(extra = '') {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/kubernetes/tracing', name: 'K8sTracingWorkbench', component: TracingWorkbench }, { path: '/kubernetes/logging', name: 'K8sLoggingWorkbench', component: { template: '<div>Logs</div>' } }] })
  await router.push('/kubernetes/tracing?clusterId=4&namespace=apps&start=2026-10-17T16%3A44%3A00.000Z&end=2026-10-17T16%3A45%3A00.000Z' + extra)
  wrapper = mount(TracingWorkbench, {
    global: {
      plugins: [router],
      stubs: {
        ElIcon: { template: '<span><slot /></span>' },
        ElSelect: selectStub,
        ElOption: optionStub,
        TraceWaterfall: { props: ['trace'], template: '<div data-testid="waterfall">{{ trace.spans[0].name }}</div>' },
        LoggingLogViewer: { props: ['lines'], template: '<div>{{ lines }}</div>' },
        TracingConnectionSettings: true,
      },
    },
  })
  await flushPromises()
  return wrapper
}
async function query(view: VueWrapper) { await view.get('[data-testid="tracing-trace-id"]').setValue(traceId); await view.get('form[data-testid="tracing-query"]').trigger('submit'); await flushPromises() }

describe('tracing evidence lifetime', () => {
  it('restores search filters from URL and retains results while opening a trace and returning', async () => {
    const view = await start('&mode=search&serviceName=orders&minDurationMs=0&maxDurationMs=300&errorOnly=true')
    expect(api.search.mock.calls[0]?.[1]).toMatchObject({ namespace: 'apps', serviceName: 'orders', minDurationMs: 0, maxDurationMs: 300, errorOnly: true })
    await view.get(`[data-testid="tracing-search-row-${traceId}"]`).trigger('click'); await flushPromises()
    expect(view.get('[data-testid="waterfall"]').text()).toContain('sensitive-result')
    await view.get('[data-testid="tracing-search-back"]').trigger('click'); await flushPromises()
    expect(view.get(`[data-testid="tracing-search-row-${traceId}"]`).text()).toContain('sensitive-operation')
    expect((view.get('[data-testid="tracing-search-service"]').element as HTMLInputElement).value).toBe('orders')
    expect(api.search).toHaveBeenCalledTimes(1)
  })
  it('discards pending search results when cluster changes even if cancellation is ignored', async () => {
    let resolve!: (value: unknown) => void
    api.search.mockImplementationOnce(() => new Promise(done => { resolve = done }))
    const view = await start('&mode=search')
    expect((view.get('[aria-label="选择链路查询集群"]').element as HTMLSelectElement).disabled).toBe(false)
    await view.get('[aria-label="选择链路查询集群"]').setValue('5'); await flushPromises()
    resolve(searchResult); await flushPromises()
    expect(view.text()).not.toContain('sensitive-operation')
    expect(view.find(`[data-testid="tracing-search-row-${traceId}"]`).exists()).toBe(false)
  })
  it('clears previous search evidence on 403 and leaves criteria editable', async () => {
    const view = await start('&mode=search&serviceName=orders')
    expect(view.text()).toContain('sensitive-operation')
    api.search.mockRejectedValueOnce({ response: { status: 403, data: { errorCode: 'TRACE_SCOPE_DENIED', message: '查询范围未授权' } } })
    await view.get('form').trigger('submit'); await flushPromises()
    expect(view.text()).not.toContain('sensitive-operation')
    expect(view.text()).toContain('无权搜索当前范围')
    expect((view.get('[data-testid="tracing-search-service"]').element as HTMLInputElement).value).toBe('orders')
  })
  it('offers direct Trace ID lookup when the source does not support controlled search', async () => {
    api.search.mockRejectedValueOnce({ response: { status: 501, data: { errorCode: 'TRACE_SEARCH_UNSUPPORTED', message: '此数据源未提供搜索接口' } } })
    const view = await start('&mode=search')
    expect(view.text()).toContain('当前数据源暂不支持条件搜索')
    await view.findAll('button').find(node => node.text() === '使用链路 ID 查询')!.trigger('click'); await flushPromises()
    expect(view.find('[data-testid="tracing-trace-id"]').exists()).toBe(true)
  })
  it('displays and submits datetime inputs in Beijing time regardless of browser timezone', async () => {
    const view = await start()
    expect((view.get('[aria-label="开始时间"]').element as HTMLInputElement).value).toBe('2026-10-18T00:44')
    await view.get('[aria-label="开始时间"]').setValue('2026-10-18T00:44:01')
    await view.get('[aria-label="开始时间"]').trigger('change')
    await query(view)
    expect(api.trace.mock.calls[0]?.[2]).toMatchObject({ start: '2026-10-17T16:44:01.000Z' })
  })
  it('discards an old cluster response even when its transport ignores cancellation', async () => {
    let resolve!: (value: unknown) => void
    api.trace.mockImplementationOnce(() => new Promise(done => { resolve = done }))
    const view = await start(); await query(view)
    await view.get('[aria-label="选择链路查询集群"]').setValue('5'); await flushPromises()
    resolve(result); await flushPromises()
    expect(view.text()).not.toContain('sensitive-result')
    expect(view.find('[data-testid="waterfall"]').exists()).toBe(false)
    expect(api.logs).not.toHaveBeenCalled()
  })
  it('keeps permitted trace details when only log access is denied', async () => {
    api.logs.mockRejectedValueOnce({ response: { status: 403, data: { errorCode: 'LOG_SCOPE_DENIED', message: '无权查询该命名空间日志' } } })
    const view = await start(); await query(view)
    expect(view.get('[data-testid="waterfall"]').text()).toContain('sensitive-result')
    expect(view.get('[data-testid="tracing-log-state"]').text()).toContain('无权查询关联日志')
  })
  it('clears prior evidence on a denied trace query while keeping editable criteria', async () => {
    const view = await start(); await query(view)
    expect(view.find('[data-testid="waterfall"]').exists()).toBe(true)
    api.trace.mockRejectedValueOnce({ response: { status: 403, data: { errorCode: 'TRACE_SCOPE_DENIED', message: '链路包含未授权命名空间' } } })
    await view.get('form[data-testid="tracing-query"]').trigger('submit'); await flushPromises()
    expect(view.find('[data-testid="waterfall"]').exists()).toBe(false)
    expect(view.get('[data-testid="tracing-empty"]').text()).toContain('无权查看此链路')
    expect((view.get('[data-testid="tracing-trace-id"]').element as HTMLInputElement).value).toBe(traceId)
  })
  it('auto-switches browser spans to whole-trace logs and falls back when span-level logs are empty', async () => {
    const browserSpanId = 'c787845678717b84', serverSpanId = '6a4629c2b3dc3547'
    api.trace.mockResolvedValueOnce({
      ...result,
      spanCount: 2,
      serviceCount: 2,
      rootSpanIds: [browserSpanId],
      spans: [
        {
          spanId: browserSpanId, parentSpanId: '', serviceName: 'ids-seat-web', name: 'POST', kind: 'client', status: 'error',
          startTime: result.startTime, durationNs: '12000000', offsetNs: '0',
          attributes: { 'http.response.status_code': '412' },
          resourceAttributes: { 'ids.telemetry.role': 'browser', 'service.name': 'ids-seat-web' },
          events: [],
          logsContext: { namespace: 'apps', pod: 'ids-seat-web-1', container: '', traceId, spanId: browserSpanId, start: result.startTime, end: result.startTime },
        },
        {
          spanId: serverSpanId, parentSpanId: browserSpanId, serviceName: 'ids-bff-client', name: 'POST /api/v1/auth/heartbeat', kind: 'server', status: 'unset',
          startTime: result.startTime, durationNs: '2383004', offsetNs: '100000',
          attributes: { 'http.response.status_code': '412' },
          resourceAttributes: { 'service.name': 'ids-bff-client' },
          events: [],
          logsContext: { namespace: 'apps', pod: 'ids-bff-client-1', container: 'app', traceId, spanId: serverSpanId, start: result.startTime, end: result.startTime },
        },
      ],
    })
    const view = await start()
    await query(view)
    // Browser root span goes straight to whole-trace namespace query (1 keyword = traceId only) and displays HTTP 412 hint
    expect(api.logs).toHaveBeenCalledTimes(1)
    expect(api.logs.mock.calls[0]?.[1]).toMatchObject({ scope: 'namespace', namespace: 'apps' })
    expect(api.logs.mock.calls[0]?.[1].keywords).toHaveLength(1)
    expect(view.get('[data-testid="tracing-log-state"]').text()).toContain('HTTP 412')
    expect(view.text()).toContain('查看下游 ids-bff-client 同时间段日志')

    // Backend span whose span-level query returns 0 lines automatically retries whole-trace once
    api.logs.mockClear()
    api.logs
      .mockResolvedValueOnce({ lines: [], nextCursor: '', truncated: false, stats: { totalLines: 0, durationMs: 1 } })
      .mockResolvedValueOnce({ lines: [{ timestamp: result.startTime, unixNano: '1', namespace: 'apps', pod: 'ids-bff-client-1', container: 'app', message: 'trace matched line' }], nextCursor: '', truncated: false, stats: { totalLines: 1, durationMs: 2 } })
    const jumpBtn = view.findAll('button').find(b => b.text().includes('定位下游 ids-bff-client'))!
    await jumpBtn.trigger('click')
    await flushPromises()
    expect(api.logs).toHaveBeenCalledTimes(2)
    expect(api.logs.mock.calls[0]?.[1].keywords).toHaveLength(2)
    expect(api.logs.mock.calls[1]?.[1].keywords).toHaveLength(1)
    expect(view.text()).toContain('已自动回退展示整条链路日志')
  })
})
