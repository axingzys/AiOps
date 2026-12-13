import { mount, type VueWrapper } from '@vue/test-utils'
import { nextTick } from 'vue'
import { afterEach, describe, expect, it } from 'vitest'
import type { LoggingLogLine } from '@/api/kubernetes'
import LoggingLogViewer from './LoggingLogViewer.vue'

let wrapper: VueWrapper | undefined
const lines = (count: number, start = 0): LoggingLogLine[] => Array.from({ length: count }, (_, index) => ({
  unixNano: String(start + index), timestamp: '2026-11-30T09:02:40Z', pod: 'api-a', container: 'api',
  level: 'info', message: `request ${start + index}`,
}))
async function settle() { for (let index = 0; index < 9; index++) await nextTick() }
function render(entries: LoggingLogLine[], live = false) {
  wrapper = mount(LoggingLogViewer, {
    attachTo: document.body, props: { lines: entries, live },
    global: { stubs: { ElIcon: { template: '<span><slot /></span>' }, LoggingLineDetails: true } },
  })
  const viewport = wrapper.get('.log-scroll').element as HTMLElement
  Object.defineProperties(viewport, {
    clientHeight: { configurable: true, value: 260 },
    scrollHeight: { configurable: true, get: () => (wrapper!.props() as { lines: LoggingLogLine[] }).lines.length * 52 },
  })
  return { viewer: wrapper, viewport }
}
afterEach(() => { wrapper?.unmount(); wrapper = undefined })

describe('loaded log severity navigation', () => {
  it('navigates structured levels across virtual rows, preserves keyword search and restores the reading position', async () => {
    const entries = lines(520)
    entries[4]!.level = 'ERROR'
    entries[449]!.level = 'fatal'
    entries[500]!.level = 'warning'
    entries[100]!.message = 'keyword with error in ordinary INFO text'
    const { viewer, viewport } = render(entries)
    const search = viewer.get('[aria-label="在已加载日志中查找"]')
    await search.setValue('keyword')
    await settle()
    const originalTop = viewport.scrollTop
    await viewer.get('[aria-label="定位 ERROR 日志（已加载 2 条）"]').trigger('click')
    await settle()
    expect(viewer.get('[data-severity-current="true"]').attributes('data-log-index')).toBe('4')
    expect(viewer.get('[data-testid="log-severity-position"]').text()).toBe('ERROR 第 1 / 2 条')
    expect(viewer.get('[aria-label="上一条 ERROR"]').attributes('disabled')).toBeDefined()
    await viewer.get('[aria-label="下一条 ERROR"]').trigger('click')
    await settle()
    expect(viewer.get('[data-severity-current="true"]').attributes('data-log-index')).toBe('449')
    expect(viewer.get('[aria-label="下一条 ERROR"]').attributes('disabled')).toBeDefined()
    expect(viewer.get('[data-testid="log-severity-position"]').text()).toContain('已到最后一条')
    expect((search.element as HTMLInputElement).value).toBe('keyword')
    expect(viewer.get('[data-testid="log-find-count"]').text()).toBe('1 / 1 行匹配')
    expect(viewer.findAll('.log-entry').length).toBeLessThan(100)
    await viewer.get('[aria-label="定位 WARN 日志（已加载 1 条）"]').trigger('click')
    await settle()
    expect(viewer.get('[data-severity-current="true"]').attributes('data-log-index')).toBe('500')
    expect(viewer.get('[aria-label="下一条 WARN"]').attributes('disabled')).toBeDefined()
    await viewer.findAll('button').find(button => button.text() === '返回原阅读位置')!.trigger('click')
    await settle()
    expect(viewport.scrollTop).toBe(originalTop)
    expect(viewer.find('[data-severity-current="true"]').exists()).toBe(false)
    expect(viewer.find('[data-testid="log-severity-position"]').exists()).toBe(false)
    expect(viewer.emitted('filter')).toBeUndefined()
    expect(viewer.emitted('load-more')).toBeUndefined()
  })

  it('pages large error lists, escapes summaries and dismisses the list with Escape', async () => {
    const entries = lines(520)
    for (let index = 0; index < 65; index++) entries[index * 7]!.level = 'error'
    entries[0]!.message = '<img src=x onerror=alert(1)> failure\nstack frame'
    const { viewer } = render(entries)
    await viewer.get('[aria-label="定位 ERROR 日志（已加载 65 条）"]').trigger('click')
    await viewer.get('[aria-label="ERROR 日志列表"]').trigger('click')
    await settle()
    expect(viewer.findAll('.severity-list-row')).toHaveLength(20)
    expect(viewer.get('.severity-list-row .severity-list-message').text()).toContain('<img src=x onerror=alert(1)>')
    expect(viewer.findAll('.severity-list img')).toHaveLength(0)
    await viewer.get('[aria-label="下一页日志级别列表"]').trigger('click')
    await viewer.get('[aria-label="定位第 21 条 ERROR"]').trigger('click')
    await settle()
    expect(viewer.get('[data-severity-current="true"]').attributes('data-log-index')).toBe('140')
    expect(viewer.find('.severity-list').exists()).toBe(false)
    await viewer.get('[aria-label="ERROR 日志列表"]').trigger('click')
    await settle()
    expect(viewer.get('[aria-label="定位第 21 条 ERROR"]').attributes('aria-current')).toBe('true')
    await viewer.get('[aria-label="定位第 21 条 ERROR"]').trigger('keydown', { key: 'Escape' })
    expect(viewer.find('.severity-list').exists()).toBe(false)
    expect(document.activeElement).toBe(viewer.get('[aria-label="ERROR 日志列表"]').element)
  })

  it('retains the selected occurrence while more pages and earlier rows are added', async () => {
    const entries = lines(260)
    entries[220]!.level = 'error'
    const { viewer, viewport } = render(entries)
    await viewer.get('[aria-label="定位 ERROR 日志（已加载 1 条）"]').trigger('click')
    await settle()
    const top = viewport.scrollTop
    const more = lines(10, 260)
    more[9]!.level = 'error'
    await viewer.setProps({ lines: [...entries, ...more] })
    await settle()
    expect(viewer.get('[data-severity-current="true"]').attributes('data-log-index')).toBe('220')
    expect(viewer.get('[data-testid="log-severity-position"]').text()).toBe('ERROR 第 1 / 2 条')
    expect(viewport.scrollTop).toBe(top)
    const earlier = lines(3, 270)
    earlier[1]!.level = 'error'
    await viewer.setProps({ lines: [...earlier, ...entries, ...more] })
    await settle()
    expect(viewer.get('[data-severity-current="true"]').attributes('data-log-index')).toBe('223')
    expect(viewer.get('[data-testid="log-severity-position"]').text()).toBe('ERROR 第 2 / 3 条')
  })

  it('pauses live scrolling while reading errors and resumes only after returning to latest', async () => {
    const entries = lines(320)
    entries[10]!.level = 'error'
    entries[220]!.level = 'error'
    const { viewer, viewport } = render(entries, true)
    await settle()
    await viewer.get('[aria-label="定位 ERROR 日志（已加载 2 条）"]').trigger('click')
    await viewer.get('[aria-label="下一条 ERROR"]').trigger('click')
    await settle()
    const top = viewport.scrollTop
    expect(viewer.find('[data-testid="log-return-latest"]').exists()).toBe(true)
    const more = lines(3, 320)
    more[0]!.level = 'error'
    await viewer.setProps({ lines: [...entries, ...more] })
    await settle()
    expect(viewport.scrollTop).toBe(top)
    expect(viewer.get('[data-severity-current="true"]').attributes('data-log-index')).toBe('220')
    expect(viewer.get('[data-testid="log-severity-position"]').text()).toBe('ERROR 第 2 / 3 条')
    expect(viewer.get('[data-testid="log-unread-count"]').text()).toContain('3 条新日志')
    await viewer.get('[data-testid="log-return-latest"]').trigger('click')
    await settle()
    expect(viewer.find('[data-severity-current="true"]').exists()).toBe(false)
    expect(viewer.find('[data-testid="log-return-latest"]').exists()).toBe(false)
    expect(viewport.scrollTop).toBe(323 * 52 - 260)
  })

  it('reports an evicted live selection and releases previous resource data on a fresh query', async () => {
    const entries = lines(260)
    entries[0]!.level = 'error'
    entries[220]!.level = 'error'
    const { viewer } = render(entries, true)
    await viewer.get('[aria-label="定位 ERROR 日志（已加载 2 条）"]').trigger('click')
    await settle()
    await viewer.setProps({ lines: entries.slice(1) })
    await settle()
    expect(viewer.find('[data-severity-current="true"]').exists()).toBe(false)
    expect(viewer.get('[data-testid="log-severity-position"]').text()).toContain('选中日志已移出已加载范围')
    await viewer.get('[aria-label="下一条 ERROR"]').trigger('click')
    await settle()
    expect(viewer.get('[data-severity-current="true"]').attributes('data-log-index')).toBe('219')
    await viewer.setProps({ live: false })
    await viewer.setProps({ lines: lines(5, 999) })
    await settle()
    expect(viewer.find('[data-testid="log-severity-position"]').exists()).toBe(false)
    expect(viewer.find('.severity-list').exists()).toBe(false)
    expect(viewer.find('[data-severity-current="true"]').exists()).toBe(false)
    expect(viewer.find('[aria-label^="定位 ERROR 日志"]').exists()).toBe(false)
  })

  it('disables navigation during a new query and releases selection when authorization clears results', async () => {
    const entries = lines(20)
    entries[1]!.level = 'error'
    entries[10]!.level = 'error'
    const { viewer } = render(entries)
    await viewer.get('[aria-label="定位 ERROR 日志（已加载 2 条）"]').trigger('click')
    await viewer.get('[aria-label="ERROR 日志列表"]').trigger('click')
    await viewer.setProps({ loading: true })
    expect(viewer.find('.severity-list').exists()).toBe(false)
    expect(viewer.get('[aria-label="下一条 ERROR"]').attributes('disabled')).toBeDefined()
    await viewer.setProps({ lines: [] })
    await settle()
    expect(viewer.find('[data-severity-current="true"]').exists()).toBe(false)
    expect(viewer.find('.severity-navigation').exists()).toBe(false)
  })
})
