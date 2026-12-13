import { mount, type VueWrapper } from '@vue/test-utils'
import { defineComponent, h, nextTick, ref, shallowRef } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { LoggingLogLine } from '@/api/kubernetes'
import { useVirtualLogRows } from './useVirtualLogRows'

class TestResizeObserver {
  static instances: TestResizeObserver[] = []
  targets = new Set<Element>()
  disconnected = false
  callback: ResizeObserverCallback
  constructor(callback: ResizeObserverCallback) {
    this.callback = callback
    TestResizeObserver.instances.push(this)
  }
  observe(target: Element) { this.targets.add(target) }
  unobserve(target: Element) { this.targets.delete(target) }
  disconnect() { this.disconnected = true }
  deliver(targets = [...this.targets]) {
    this.callback(targets.map(target => ({ target }) as ResizeObserverEntry), this as unknown as ResizeObserver)
  }
}
const latestObserver = (predicate: (observer: TestResizeObserver) => boolean) =>
  [...TestResizeObserver.instances].reverse().find(predicate)

const logLines = (count: number) => Array.from({ length: count }, (_, index): LoggingLogLine => ({
  unixNano: String(index), timestamp: '2026-10-13T01:00:00Z', message: `line ${index}`,
}))
let wrapper: VueWrapper | undefined
const measuredHeights = new Map<number, number>()
async function settle() { await nextTick(); await nextTick(); await nextTick() }

async function render(count = 400) {
  const lines = shallowRef(logLines(count))
  const layout = ref('wrapped')
  const viewport = ref<HTMLElement>()
  let virtual!: ReturnType<typeof useVirtualLogRows>
  wrapper = mount(defineComponent({
    setup() {
      virtual = useVirtualLogRows(() => lines.value, viewport, () => layout.value)
      return () => h('div', { ref: viewport }, virtual.rows.value.map(({ index }) => h('div', { 'data-log-index': index })))
    },
  }))
  await settle()
  Object.defineProperties(viewport.value!, {
    clientHeight: { configurable: true, value: 260 },
    clientWidth: { configurable: true, value: 800 },
  })
  const viewportObserver = () => latestObserver(observer => !observer.disconnected && observer.targets.has(viewport.value!))!
  viewportObserver().deliver()
  await settle()
  async function scroll(top: number) {
    viewport.value!.scrollTop = top
    virtual.onScroll()
    await settle()
  }
  async function measure(index: number, height: number) {
    const row = viewport.value!.querySelector<HTMLElement>(`[data-log-index="${index}"]`)!
    expect(row).not.toBeNull()
    measuredHeights.set(index, height)
    const observer = latestObserver(candidate => !candidate.disconnected && candidate.targets.has(row))!
    expect(observer).toBeDefined()
    observer.deliver([row])
    await settle()
    return observer
  }
  return { lines, layout, viewport, virtual, scroll, measure, viewportObserver }
}

beforeEach(() => {
  TestResizeObserver.instances = []
  measuredHeights.clear()
  vi.stubGlobal('ResizeObserver', TestResizeObserver)
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    return { height: measuredHeights.get(Number(this.dataset.logIndex)) || 52 } as DOMRect
  })
})
afterEach(() => { wrapper?.unmount(); wrapper = undefined })

describe('variable-height log virtualization', () => {
  it('renders a bounded window and retains the reading position when rows above it expand or shrink', async () => {
    const view = await render()
    await view.scroll(52 * 100 + 17)
    expect(view.virtual.rows.value[0]?.index).toBe(88)
    expect(view.virtual.rows.value.length).toBeLessThan(40)
    await view.measure(90, 260)
    expect(view.viewport.value!.scrollTop).toBe(52 * 100 + 17 + 208)
    expect(view.virtual.rows.value[0]?.index).toBe(88)
    await view.measure(90, 52)
    expect(view.viewport.value!.scrollTop).toBe(52 * 100 + 17)
  })

  it('preserves the current line and its within-row offset across width and density changes', async () => {
    const view = await render()
    await view.scroll(52 * 100)
    await view.measure(90, 260)
    await view.measure(100, 700)
    await view.scroll(52 * 100 + 208 + 350)
    view.layout.value = 'dense'
    await settle()
    expect(view.viewport.value!.scrollTop).toBe(52 * 100 + 350)
    expect(view.virtual.rows.value[0]?.index).toBe(88)
    await view.measure(90, 104)
    expect(view.viewport.value!.scrollTop).toBe(52 * 100 + 52 + 350)
    Object.defineProperty(view.viewport.value!, 'clientWidth', { configurable: true, value: 500 })
    view.viewportObserver().deliver()
    await settle()
    expect(view.viewport.value!.scrollTop).toBe(52 * 100 + 350)
    expect(view.virtual.rows.value[0]?.index).toBe(88)
  })

  it('keeps measured rows and scroll position when older pages append, then resets for a new result', async () => {
    const view = await render()
    await view.scroll(52 * 100 + 10)
    await view.measure(90, 104)
    const top = view.viewport.value!.scrollTop
    view.lines.value = [...view.lines.value, ...logLines(100)]
    await settle()
    expect(view.viewport.value!.scrollTop).toBe(top)
    expect(view.virtual.rows.value[0]?.index).toBe(88)
    view.lines.value = logLines(500)
    await settle()
    expect(view.viewport.value!.scrollTop).toBe(0)
    expect(view.virtual.rows.value[0]?.index).toBe(0)
    expect(view.virtual.paddingTop.value).toBe(0)
  })

  it('keeps a retained reading anchor when the live buffer evicts older entries', async () => {
    const view = await render()
    await view.scroll(52 * 100 + 17)
    await view.measure(90, 260)
    const anchor = view.lines.value[100]
    const top = view.viewport.value!.scrollTop
    view.lines.value = [...view.lines.value.slice(1), ...logLines(1)]
    await settle()
    expect(view.viewport.value!.scrollTop).toBe(top - 52)
    expect(view.lines.value[99]).toBe(anchor)
    expect(view.virtual.rows.value[0]?.index).toBe(87)
    // Evict the anchor itself: resume at the nearest surviving line.
    view.lines.value = [...view.lines.value.slice(100), ...logLines(100)]
    await settle()
    expect(view.viewport.value!.scrollTop).toBe(0)
    expect(view.virtual.rows.value[0]?.index).toBe(0)
  })

  it('ignores stale observer callbacks after result replacement and unmount', async () => {
    const view = await render()
    await view.scroll(52 * 100)
    const oldRow = view.viewport.value!.querySelector<HTMLElement>('[data-log-index="90"]')!
    const oldObserver = latestObserver(candidate => !candidate.disconnected && candidate.targets.has(oldRow))!
    view.lines.value = logLines(400)
    await settle()
    measuredHeights.set(90, 1200)
    oldObserver.deliver([oldRow])
    await settle()
    expect(view.viewport.value!.scrollTop).toBe(0)
    await view.scroll(52 * 100)
    expect(view.virtual.rows.value[0]?.index).toBe(88)
    const element = view.viewport.value!
    const widthObserver = view.viewportObserver()
    wrapper!.unmount()
    wrapper = undefined
    Object.defineProperty(element, 'clientWidth', { configurable: true, value: 300 })
    widthObserver.deliver()
    oldObserver.deliver([oldRow])
    await settle()
    expect(element.scrollTop).toBe(52 * 100)
    expect(TestResizeObserver.instances.every(observer => observer.disconnected)).toBe(true)
  })

  it('does not overwrite a user scroll that arrives before a queued measurement adjustment', async () => {
    const view = await render()
    await view.scroll(52 * 100)
    const row = view.viewport.value!.querySelector<HTMLElement>('[data-log-index="90"]')!
    const observer = latestObserver(candidate => !candidate.disconnected && candidate.targets.has(row))!
    measuredHeights.set(90, 260)
    observer.deliver([row])
    view.viewport.value!.scrollTop = 7000
    view.virtual.onScroll()
    await settle()
    expect(view.viewport.value!.scrollTop).toBe(7000)
  })

  it('renders all small result sets and clears virtual spacers on access removal', async () => {
    const view = await render(200)
    expect(view.virtual.rows.value).toHaveLength(200)
    expect(view.virtual.paddingTop.value).toBe(0)
    expect(view.virtual.paddingBottom.value).toBe(0)
    view.lines.value = [...view.lines.value, ...logLines(1)]
    await settle()
    expect(view.virtual.rows.value.length).toBeLessThan(40)
    await view.scroll(5000)
    view.lines.value = []
    await settle()
    expect(view.virtual.rows.value).toEqual([])
    expect(view.virtual.paddingTop.value).toBe(0)
    expect(view.virtual.paddingBottom.value).toBe(0)
    expect(view.viewport.value!.scrollTop).toBe(0)
  })

  it('does not disturb DOM-based context centering while a small variable-height list is measured or resized', async () => {
    const view = await render(100)
    // The context viewer sets scrollTop directly from real element rectangles.
    view.viewport.value!.scrollTop = 1800
    await view.measure(0, 700)
    await view.measure(5, 300)
    expect(view.viewport.value!.scrollTop).toBe(1800)
    view.layout.value = 'comfortable'
    await settle()
    expect(view.viewport.value!.scrollTop).toBe(1800)
    Object.defineProperty(view.viewport.value!, 'clientWidth', { configurable: true, value: 500 })
    view.viewportObserver().deliver()
    await settle()
    expect(view.viewport.value!.scrollTop).toBe(1800)
    expect(view.viewport.value!.style.overflowAnchor).not.toBe('none')
  })

  it('measures tall rows before refining a jump outside the rendered window', async () => {
    const view = await render(520)
    vi.mocked(HTMLElement.prototype.getBoundingClientRect).mockImplementation(function (this: HTMLElement) {
      if (this === view.viewport.value) return { top: 0, height: 260 } as DOMRect
      const rows = [...view.viewport.value!.querySelectorAll<HTMLElement>('[data-log-index]')]
      const index = rows.indexOf(this)
      return { top: view.virtual.paddingTop.value + index * 110 - view.viewport.value!.scrollTop, height: 110 } as DOMRect
    })
    await view.virtual.scrollToIndex(449)
    await settle()
    const target = view.viewport.value!.querySelector<HTMLElement>('[data-log-index="449"]')
    expect(target).not.toBeNull()
    expect(target!.getBoundingClientRect().top).toBe(75)
    expect(view.virtual.rows.value.length).toBeLessThan(40)
    expect(view.virtual.onScroll()).toBe(true)
  })

  it('cancels an in-flight jump when the user scrolls or results are replaced', async () => {
    const view = await render(520)
    const jump = view.virtual.scrollToIndex(449)
    view.virtual.onUserScrollIntent()
    await view.scroll(1500)
    await jump
    await settle()
    expect(view.viewport.value!.scrollTop).toBe(1500)
    const staleJump = view.virtual.scrollToIndex(449)
    view.lines.value = logLines(520)
    await staleJump
    await settle()
    expect(view.viewport.value!.scrollTop).toBe(0)
  })

  it('keeps the latest row visible through delayed height measurements and identifies its own scroll writes', async () => {
    const view = await render(400)
    Object.defineProperty(view.viewport.value!, 'scrollHeight', { configurable: true, get: () => 400 * 52 + [...measuredHeights.values()].reduce((sum, value) => sum + value - 52, 0) })
    await view.virtual.scrollToBottom()
    await settle()
    expect(view.viewport.value!.scrollTop).toBe(400 * 52 - 260)
    expect(view.virtual.onScroll()).toBe(true)
    await view.measure(397, 200)
    expect(view.viewport.value!.scrollTop).toBe(400 * 52 + 148 - 260)
    expect(view.virtual.onScroll()).toBe(true)
    view.virtual.onUserScrollIntent()
    view.viewport.value!.scrollTop -= 100
    expect(view.virtual.onScroll()).toBe(false)
  })
})
