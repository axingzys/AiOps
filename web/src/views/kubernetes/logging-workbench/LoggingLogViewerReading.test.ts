import { mount, type VueWrapper } from '@vue/test-utils'
import { nextTick } from 'vue'
import { afterEach, describe, expect, it } from 'vitest'
import type { LoggingLogLine } from '@/api/kubernetes'
import LoggingLogViewer from './LoggingLogViewer.vue'
import { LOG_VIEWER_DISPLAY_KEY } from './loggingEnhancements'

const logLines = (count: number, start = 0) => Array.from({ length: count }, (_, index): LoggingLogLine => ({
  unixNano: String(index + start), timestamp: '2026-10-13T01:00:00Z', message: `line ${index + start}`,
}))
let wrapper: VueWrapper | undefined
async function settle() { for (let index = 0; index < 7; index++) await nextTick() }

function render(lines: LoggingLogLine[], live = false) {
  wrapper = mount(LoggingLogViewer, {
    attachTo: document.body,
    props: { lines, live, terms: ['ERROR'] },
    global: { stubs: { ElIcon: { template: '<span><slot /></span>' }, LoggingLineDetails: true } },
  })
  const viewport = wrapper.get('.log-scroll').element as HTMLElement
  Object.defineProperties(viewport, {
    clientHeight: { configurable: true, value: 260 },
    scrollHeight: { configurable: true, get: () => (wrapper!.props() as { lines: LoggingLogLine[] }).lines.length * 52 },
  })
  return { viewer: wrapper, viewport }
}
afterEach(() => { wrapper?.unmount(); wrapper = undefined; localStorage.removeItem(LOG_VIEWER_DISPLAY_KEY) })

describe('loaded log find and live reading', () => {
  it('finds and navigates unmounted rows with keyboard shortcuts without rendering log HTML', async () => {
    const lines = logLines(520)
    lines[4]!.message = 'NEEDLE ERROR'
    lines[449]!.message = '<img src=x onerror=alert(1)> needle ERROR needle'
    const { viewer, viewport } = render(lines)
    await settle()
    expect(viewer.find('[data-log-index="449"]').exists()).toBe(false)
    const input = viewer.get('[aria-label="在已加载日志中查找"]')
    await input.setValue('needle')
    await settle()
    expect(viewer.get('[data-testid="log-find-count"]').text()).toBe('1 / 2 行匹配')
    expect(viewer.get('[data-find-current="true"]').attributes('data-log-index')).toBe('4')
    await viewer.get('[aria-label="下一处匹配"]').trigger('click')
    await settle()
    expect(viewer.get('[data-find-current="true"]').attributes('data-log-index')).toBe('449')
    expect(viewer.get('[data-find-current="true"] .log-message').text()).toContain('<img src=x onerror=alert(1)>')
    expect(viewer.findAll('.log-message img')).toHaveLength(0)
    expect(viewer.findAll('.log-entry').length).toBeLessThan(100)
    await input.trigger('keydown', { key: 'Enter', shiftKey: true })
    await settle()
    expect(viewer.get('[data-find-current="true"]').attributes('data-log-index')).toBe('4')
    await input.trigger('keydown', { key: 'Enter' })
    await settle()
    expect(viewer.get('[data-find-current="true"]').attributes('data-log-index')).toBe('449')
    await viewer.get('[aria-label="本地查找区分大小写"]').setValue(true)
    await settle()
    expect(viewer.get('[data-testid="log-find-count"]').text()).toBe('1 / 1 行匹配')
    const top = viewport.scrollTop
    await input.trigger('keydown', { key: 'Escape' })
    await settle()
    expect((input.element as HTMLInputElement).value).toBe('')
    expect(viewer.find('[data-find-current="true"]').exists()).toBe(false)
    expect(viewport.scrollTop).toBe(top)
    expect(viewer.get('[data-log-index="449"] mark').text()).toBe('ERROR')
  })

  it('keeps the active find row during appended pages and handles no matches without moving the viewport', async () => {
    const lines = logLines(250)
    lines[220]!.message = 'needle'
    const { viewer, viewport } = render(lines)
    const input = viewer.get('[aria-label="在已加载日志中查找"]')
    await input.setValue('needle')
    await settle()
    const top = viewport.scrollTop
    await viewer.setProps({ lines: [...lines, ...logLines(10, 250)] })
    await settle()
    expect(viewer.get('[data-find-current="true"]').attributes('data-log-index')).toBe('220')
    expect(viewport.scrollTop).toBe(top)
    await input.setValue('missing')
    await settle()
    expect(viewer.get('[data-testid="log-find-count"]').text()).toBe('0 / 0 行匹配')
    expect(viewer.get('[aria-label="下一处匹配"]').attributes('disabled')).toBeDefined()
    expect(viewport.scrollTop).toBe(top)
    await viewer.get('.log-viewer').trigger('keydown', { key: 'f', ctrlKey: true })
    expect(document.activeElement).toBe(input.element)
  })

  it('pauses on the first upward wheel, counts live arrivals and ring-buffer replacements, then resumes at the latest', async () => {
    const initial = logLines(320)
    const { viewer, viewport } = render(initial, true)
    await settle()
    await viewer.get('.log-scroll').trigger('scroll')
    expect(viewport.scrollTop).toBe(320 * 52 - 260)
    await viewer.get('.log-scroll').trigger('wheel', { deltaY: -700 })
    viewport.scrollTop -= 700
    await viewer.get('.log-scroll').trigger('scroll')
    const top = viewport.scrollTop
    expect(viewer.find('[data-testid="log-return-latest"]').exists()).toBe(true)
    const appended = [...initial, ...logLines(3, 320)]
    await viewer.setProps({ lines: appended })
    await settle()
    expect(viewport.scrollTop).toBe(top)
    expect(viewer.get('[data-testid="log-unread-count"]').text()).toBe('· 有 3 条新日志')
    await viewer.setProps({ lines: [...appended.slice(3), ...logLines(3, 323)] })
    await settle()
    expect(viewer.get('[data-testid="log-unread-count"]').text()).toBe('· 有 6 条新日志')
    expect(viewport.scrollTop).toBe(top - 3 * 52)
    await viewer.get('[data-testid="log-return-latest"]').trigger('click')
    await settle()
    expect(viewer.find('[data-testid="log-unread-count"]').exists()).toBe(false)
    expect(viewport.scrollTop).toBe(323 * 52 - 260)
    await viewer.get('.log-scroll').trigger('wheel', { deltaY: -400 })
    viewport.scrollTop -= 400
    await viewer.get('.log-scroll').trigger('scroll')
    await viewer.get('.log-scroll').trigger('wheel', { deltaY: 400 })
    viewport.scrollTop += 400
    await viewer.get('.log-scroll').trigger('scroll')
    await settle()
    expect(viewer.find('[data-testid="log-return-latest"]').exists()).toBe(false)
  })

  it('supports local regex filtering (include/exclude), quick Pod/Facet filters, millisecond toggle, smart JSON summary, and stack folding', async () => {
    const stackMsg = [
      'java.lang.IllegalStateException: Order gateway failed',
      '\tat com.ids.order.OrderController.submit(OrderController.java:74)',
      '\tat com.ids.order.OrderFilter.doFilter(OrderFilter.java:32)',
      '\tat org.apache.catalina.core.ApplicationFilterChain.doFilter(ApplicationFilterChain.java:166)',
      '\tat org.apache.catalina.core.StandardWrapperValve.invoke(StandardWrapperValve.java:199)',
      'Caused by: java.net.ConnectException: Connection refused',
      '\tat java.base/sun.nio.ch.Net.connect0(Native Method)',
    ].join('\n')
    const lines: LoggingLogLine[] = [
      { unixNano: '1796914865042000000', timestamp: '2026-12-10T15:01:05.042Z', pod: 'ids-bff-1', container: 'app', level: 'info', message: 'health check passed in 8ms' },
      { unixNano: '1796914866189000000', timestamp: '2026-12-10T15:01:06.189Z', pod: 'ids-bff-1', container: 'app', level: 'error', message: '2026-12-10 INFO {"method":"POST","path":"/api/orders","status":502,"costMs":1320,"msg":"bad gateway"}' },
      { unixNano: '1796914867905000000', timestamp: '2026-12-10T15:01:07.905Z', pod: 'ids-order-2', container: 'worker', level: 'error', message: stackMsg },
    ]
    const { viewer } = render(lines)
    await settle()

    // 1. Milliseconds toggle
    expect(viewer.find('time').text()).not.toContain('.042')
    await viewer.findAll('.viewer-actions button').find(b => b.text() === '毫秒')!.trigger('click')
    expect(viewer.find('time').text()).toContain('.042')

    // 2. Smart JSON summary + prefixed JSON pretty-print
    expect(viewer.find('.smart-json-strip').text()).toContain('POST /api/orders')
    expect(viewer.find('.smart-json-strip').text()).toContain('status=502')
    expect(viewer.find('.smart-json-strip').text()).toContain('bad gateway')
    expect(viewer.find('.json-content').text()).toContain('"status": 502')

    // 3. Stack trace folding & toggle
    const foldBtn = viewer.get('.stack-fold-toggle')
    expect(foldBtn.text()).toContain('展开剩余')
    await foldBtn.trigger('click')
    expect(viewer.get('.stack-fold-toggle').text()).toBe('收起堆栈')

    // 4. Local regex + include/exclude instant filtering preserving 1-based original row index
    await viewer.get('[aria-label="本地查找使用正则"]').setValue(true)
    await viewer.get('[aria-label="在已加载日志中查找"]').setValue('status":502|IllegalStateException')
    await viewer.findAll('.log-find-modes button').find(b => b.text() === '仅看匹配')!.trigger('click')
    await settle()
    expect(viewer.findAll('.log-entry')).toHaveLength(2)
    // Original row 2 and row 3 preserve their 1-based line numbers (第 2 行, 第 3 行)
    expect(viewer.find('[aria-label="查看第 2 行详情"]').exists()).toBe(true)
    expect(viewer.find('[aria-label="查看第 3 行详情"]').exists()).toBe(true)

    await viewer.findAll('.log-find-modes button').find(b => b.text() === '隐藏匹配')!.trigger('click')
    await settle()
    expect(viewer.findAll('.log-entry')).toHaveLength(1)
    expect(viewer.find('[aria-label="查看第 1 行详情"]').exists()).toBe(true)

    // 5. Origin quick Pod filter & Quick Facets filter
    await viewer.get('[aria-label="清除本地查找"]').trigger('click')
    await settle()
    await viewer.get('[aria-label="仅看此行 Pod ids-order-2"]').trigger('click')
    expect(viewer.emitted('filter')?.[0]).toEqual([{ source: 'label', field: 'pod', operator: 'eq', value: 'ids-order-2' }])

    await viewer.get('[aria-label="排除 Pod ids-bff-1"]').trigger('click')
    expect(viewer.emitted('filter')?.[1]).toEqual([{ source: 'label', field: 'pod', operator: 'neq', value: 'ids-bff-1' }])
  })
})
