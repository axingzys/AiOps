import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import TopAnalysis from './TopAnalysis.vue'

const apiMocks = vi.hoisted(() => ({
  getNginxSources: vi.fn(),
  getNginxTopURLs: vi.fn(),
  getNginxTopIPsWithGeo: vi.fn(),
  getNginxTopDomains: vi.fn(),
  getNginxDomainTrend: vi.fn(),
  getNginxBrowserDistribution: vi.fn(),
  getNginxDeviceDistribution: vi.fn(),
  collectNginxLogs: vi.fn(),
}))

const chartMocks = vi.hoisted(() => {
  const state = { element: null as HTMLElement | null }
  const chart = {
    getDom: vi.fn(() => state.element),
    setOption: vi.fn(),
    resize: vi.fn(),
    dispose: vi.fn(),
  }
  const init = vi.fn((element: HTMLElement) => {
    state.element = element
    return chart
  })
  return { state, chart, init }
})

const messageMocks = vi.hoisted(() => ({
  info: vi.fn(),
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
}))

vi.mock('@/api/nginx', () => apiMocks)
vi.mock('echarts', () => ({ init: chartMocks.init }))
vi.mock('element-plus', () => ({ ElMessage: messageMocks }))

const passthroughStub = { template: '<div><slot /></div>' }
const silentStub = { template: '<div />' }

const mountTopAnalysis = () => mount(TopAnalysis, {
  attachTo: document.body,
  global: {
    stubs: {
      ElTabs: passthroughStub,
      ElTabPane: passthroughStub,
      ElTable: silentStub,
      ElTableColumn: silentStub,
      ElSelect: silentStub,
      ElOption: silentStub,
      ElDatePicker: silentStub,
      ElButton: passthroughStub,
      ElEmpty: silentStub,
      ElTag: passthroughStub,
      ElIcon: passthroughStub,
    },
    directives: {
      loading: {},
    },
  },
})

const domainRows = [
  { host: 'a.example.com', requestCount: 30, pvCount: 20, status4xx: 0, status5xx: 0, avgRequestSec: 0.1, bandwidth: 300 },
  { host: 'b.example.com', requestCount: 20, pvCount: 10, status4xx: 1, status5xx: 0, avgRequestSec: 0.2, bandwidth: 200 },
  { host: 'c.example.com', requestCount: 10, pvCount: 5, status4xx: 0, status5xx: 0, avgRequestSec: 0.3, bandwidth: 100 },
]

describe('Nginx TopAnalysis domain trend chart', () => {
  let resizeObserverCallback: ResizeObserverCallback | undefined
  const observe = vi.fn()
  const disconnect = vi.fn()

  beforeEach(() => {
    sessionStorage.clear()
    chartMocks.state.element = null
    resizeObserverCallback = undefined
    observe.mockClear()
    disconnect.mockClear()

    class ResizeObserverMock {
      constructor(callback: ResizeObserverCallback) {
        resizeObserverCallback = callback
      }

      observe = observe
      disconnect = disconnect
      unobserve = vi.fn()
    }
    vi.stubGlobal('ResizeObserver', ResizeObserverMock)

    apiMocks.getNginxSources.mockResolvedValue({ list: [{ id: 7, name: 'edge-nginx', status: 1 }] })
    apiMocks.getNginxTopURLs.mockResolvedValue([])
    apiMocks.getNginxTopIPsWithGeo.mockResolvedValue([])
    apiMocks.getNginxTopDomains.mockResolvedValue(domainRows)
    apiMocks.getNginxDomainTrend.mockResolvedValue([
      { time: '2026-09-05', host: 'a.example.com', requestCount: 30 },
      { time: '2026-09-05', host: 'b.example.com', requestCount: 20 },
      { time: '2026-09-05', host: 'c.example.com', requestCount: 10 },
    ])
    apiMocks.getNginxBrowserDistribution.mockResolvedValue([])
    apiMocks.getNginxDeviceDistribution.mockResolvedValue([])
    apiMocks.collectNginxLogs.mockResolvedValue(undefined)
  })

  it('waits for the domain tab, uses the visible width, resizes, and disposes cleanly', async () => {
    const wrapper = mountTopAnalysis()
    await flushPromises()
    const setupState = (wrapper.vm as any).$?.setupState || wrapper.vm

    await setupState.refreshData()
    await flushPromises()

    expect(apiMocks.getNginxDomainTrend).toHaveBeenCalledWith(expect.objectContaining({
      domains: 'a.example.com,b.example.com,c.example.com',
    }))
    expect(chartMocks.init).not.toHaveBeenCalled()

    const chartElement = wrapper.get('.domain-trend-chart').element as HTMLElement
    vi.spyOn(chartElement, 'getBoundingClientRect').mockReturnValue({
      x: 0,
      y: 0,
      top: 0,
      left: 0,
      right: 1200,
      bottom: 280,
      width: 1200,
      height: 280,
      toJSON: () => ({}),
    })

    setupState.activeTab = 'domains'
    await nextTick()
    await flushPromises()

    expect(chartMocks.init).toHaveBeenCalledTimes(1)
    expect(chartMocks.init).toHaveBeenCalledWith(chartElement)
    expect(chartMocks.chart.resize).toHaveBeenCalledWith({ width: 1200, height: 280 })
    expect(chartMocks.chart.setOption).toHaveBeenCalledTimes(1)

    chartMocks.chart.resize.mockClear()
    resizeObserverCallback?.([
      { contentRect: { width: 1200, height: 280 } } as ResizeObserverEntry,
    ], {} as ResizeObserver)
    expect(chartMocks.chart.resize).toHaveBeenCalledWith({ width: 1200, height: 280 })

    wrapper.unmount()
    expect(disconnect).toHaveBeenCalled()
    expect(chartMocks.chart.dispose).toHaveBeenCalled()
  })
})
