import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import type { LoggingHistogramResponse } from '@/api/kubernetes'
import LoggingHistogram from './LoggingHistogram.vue'

const epoch = Date.parse('2026-10-13T01:00:00Z')
function resultFor(counts: number[]): LoggingHistogramResponse {
  return {
    buckets: counts.map((count, index) => ({
      start: new Date(epoch + index * 60_000).toISOString(),
      end: new Date(epoch + (index + 1) * 60_000).toISOString(),
      count,
    })),
    totalLines: counts.reduce((sum, count) => sum + count, 0),
    intervalMs: 60_000,
  }
}
let wrapper: VueWrapper | undefined
function render(props: InstanceType<typeof LoggingHistogram>['$props'] = {}) {
  wrapper = mount(LoggingHistogram, { props, attachTo: document.body })
  return wrapper
}
function setChartBounds(view: VueWrapper) {
  vi.spyOn(view.get('.histogram-chart').element, 'getBoundingClientRect').mockReturnValue({
    left: 0, right: 400, top: 0, bottom: 100, width: 400, height: 100, x: 0, y: 0,
    toJSON: () => ({}),
  })
}
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

describe('LoggingHistogram', () => {
  it('distinguishes millisecond buckets in their accessible labels', () => {
    const result = resultFor([1, 2])
    result.intervalMs = 100
    result.buckets = [
      { start: '2026-10-13T01:00:00.100Z', end: '2026-10-13T01:00:00.200Z', count: 1 },
      { start: '2026-10-13T01:00:00.200Z', end: '2026-10-13T01:00:00.300Z', count: 2 },
    ]
    const view = render({ result })
    const label = view.findAll('.histogram-bucket')[0]!.attributes('aria-label')
    expect(label).toContain('.100')
    expect(label).toContain('.200')
  })

  it('distinguishes all matching logs from returned rows and preserves bucket boundaries on activation', async () => {
    const result = resultFor([20, 600, 0, 100])
    const view = render({ result })
    expect(view.text()).toContain('全查询时段的匹配日志量，不受下方返回行数限制')
    expect(view.get('.histogram-total').text()).toContain('720')
    expect(view.text()).toContain('每 1 分钟')
    expect(view.findAll('.histogram-bucket')).toHaveLength(4)
    await view.findAll('.histogram-bucket')[1]!.trigger('click')
    expect(view.emitted('select-range')).toEqual([[{
      start: result.buckets[1]!.start, end: result.buckets[1]!.end,
    }]])
  })

  it('supports a pointer drag in either direction and emits only once for the generated click', async () => {
    const result = resultFor([4, 3, 2, 1])
    const view = render({ result })
    setChartBounds(view)
    const buttons = view.findAll('.histogram-bucket')
    const chart = view.get('.histogram-chart')
    await buttons[3]!.trigger('pointerdown', { button: 0, pointerId: 1, clientX: 350 })
    await chart.trigger('pointermove', { pointerId: 1, clientX: 150 })
    expect(view.findAll('.is-selected')).toHaveLength(3)
    await chart.trigger('pointerup', { pointerId: 1, clientX: 150 })
    await buttons[1]!.trigger('click', { detail: 1 })
    expect(view.emitted('select-range')).toEqual([[{
      start: result.buckets[1]!.start, end: result.buckets[3]!.end,
    }]])
    expect(view.findAll('.is-selected')).toHaveLength(0)

    await buttons[0]!.trigger('pointerdown', { button: 0, pointerId: 2, clientX: 10 })
    await chart.trigger('pointerup', { pointerId: 2, clientX: 210 })
    expect(view.emitted('select-range')?.[1]).toEqual([{
      start: result.buckets[0]!.start, end: result.buckets[2]!.end,
    }])
  })

  it('queries a single bucket on a mouse click and clamps a drag to the chart edges', async () => {
    const result = resultFor([4, 3, 2, 1])
    const view = render({ result })
    setChartBounds(view)
    const buttons = view.findAll('.histogram-bucket')
    const chart = view.get('.histogram-chart')
    await buttons[1]!.trigger('pointerdown', { button: 0, pointerId: 1, clientX: 150 })
    await chart.trigger('pointerup', { pointerId: 1, clientX: 150 })
    expect(view.emitted('select-range')?.[0]).toEqual([{
      start: result.buckets[1]!.start, end: result.buckets[1]!.end,
    }])
    await buttons[0]!.trigger('pointerdown', { button: 0, pointerId: 2, clientX: 10 })
    await chart.trigger('pointerup', { pointerId: 2, clientX: 500 })
    expect(view.emitted('select-range')?.[1]).toEqual([{
      start: result.buckets[0]!.start, end: result.buckets[3]!.end,
    }])
  })

  it('cancels a pointer selection without running a query', async () => {
    const view = render({ result: resultFor([1, 2, 3]) })
    const button = view.findAll('.histogram-bucket')[1]!
    await button.trigger('pointerdown', { button: 0, pointerId: 1 })
    await view.get('.histogram-chart').trigger('pointercancel', { pointerId: 1 })
    await view.get('.histogram-chart').trigger('pointerup', { pointerId: 1 })
    expect(view.emitted('select-range')).toBeUndefined()
    expect(view.findAll('.is-selected')).toHaveLength(0)
  })

  it('offers keyboard navigation and initially collapsed native range controls as alternatives to dragging', async () => {
    const result = resultFor([1, 2, 3, 4])
    const view = render({ result })
    const buttons = view.findAll('.histogram-bucket')
    expect(buttons.filter(button => button.attributes('tabindex') === '0')).toHaveLength(1)
    await buttons[0]!.trigger('keydown', { key: 'ArrowRight' })
    expect(document.activeElement).toBe(buttons[1]!.element)
    await buttons[1]!.trigger('keydown', { key: 'End' })
    expect(document.activeElement).toBe(buttons[3]!.element)
    await buttons[3]!.trigger('keydown', { key: 'Home' })
    expect(document.activeElement).toBe(buttons[0]!.element)

    const disclosure = view.get('details')
    expect(disclosure.element.open).toBe(false)
    expect(view.get('summary').text()).toContain('选择时间范围')
    view.get('summary').element.click()
    expect(disclosure.element.open).toBe(true)
    const selects = view.findAll('select')
    await selects[0]!.setValue('1')
    await selects[1]!.setValue('2')
    await view.get('form').trigger('submit')
    expect(view.emitted('select-range')).toEqual([[{
      start: result.buckets[1]!.start, end: result.buckets[2]!.end,
    }]])
  })

  it('hides prior counts while loading or after failure and exposes a retry', async () => {
    const view = render({ result: resultFor([100]), loading: true })
    expect(view.get('[role="status"]').text()).toContain('正在统计')
    expect(view.find('.histogram-total').exists()).toBe(false)
    expect(view.find('.histogram-chart').exists()).toBe(false)
    await view.setProps({ loading: false, error: '请求超时' })
    expect(view.get('[role="alert"]').text()).toContain('请求超时')
    expect(view.find('.histogram-total').exists()).toBe(false)
    expect(view.find('.histogram-chart').exists()).toBe(false)
    await view.get('.range-button').trigger('click')
    expect(view.emitted('retry')).toHaveLength(1)
  })

  it('distinguishes no query, no matching logs, and unavailable distribution, and displays warnings', async () => {
    const view = render()
    expect(view.text()).toContain('查询后显示日志量趋势')
    await view.setProps({ result: { ...resultFor([0, 0]), warnings: ['日志存储返回了统计提示'] } })
    expect(view.text()).toContain('此查询时段内没有匹配日志')
    expect(view.text()).toContain('日志存储返回了统计提示')
    expect(view.text()).not.toContain('统计失败')
    expect(view.findAll('.bucket-fill.is-empty')).toHaveLength(2)
    expect(view.html()).not.toContain('NaN')
    await view.setProps({ result: { ...resultFor([]), totalLines: 8 } })
    expect(view.text()).toContain('暂无时间分布数据')
    expect(view.text()).not.toContain('没有匹配日志')
  })

  it('disables querying and drops an in-progress selection when the result changes', async () => {
    const view = render({ result: resultFor([1, 2, 3]) })
    await view.findAll('.histogram-bucket')[2]!.trigger('pointerdown', { button: 0, pointerId: 1 })
    const next = resultFor([7])
    await view.setProps({ result: next })
    await view.get('.histogram-chart').trigger('pointerup', { pointerId: 1 })
    expect(view.emitted('select-range')).toBeUndefined()
    expect(view.findAll('.is-selected')).toHaveLength(0)
    await view.get('form').trigger('submit')
    expect(view.emitted('select-range')).toEqual([[{ start: next.buckets[0]!.start, end: next.buckets[0]!.end }]])
    await view.setProps({ disabled: true })
    expect(view.findAll('button').every(button => button.attributes('disabled') !== undefined)).toBe(true)
    expect(view.findAll('select').every(select => select.attributes('disabled') !== undefined)).toBe(true)
    await view.get('form').trigger('submit')
    expect(view.emitted('select-range')).toHaveLength(1)
  })

  it('merges large results into at most 60 columns without losing counts or boundary coverage', async () => {
    const result = resultFor(Array.from({ length: 121 }, () => 1))
    const view = render({ result })
    const buttons = view.findAll('.histogram-bucket')
    expect(buttons).toHaveLength(60)
    expect(view.text()).toContain('相邻时间段已合并展示')
    const counts = buttons.map(button => Number(button.attributes('aria-label')?.match(/，(\d+) 条日志/)?.[1]))
    expect(counts.reduce((total, count) => total + count, 0)).toBe(121)
    await view.get('form').trigger('submit')
    expect(view.emitted('select-range')).toEqual([[{
      start: result.buckets[0]!.start, end: result.buckets[120]!.end,
    }]])
  })

  it('exposes zoom-out and time-shift buttons and disables all controls when disabled', async () => {
    const view = render({ result: resultFor([10, 20]), canZoomOut: true, canShiftRange: true })
    await view.findAll('button').find(b => b.text().includes('回退上一时段'))!.trigger('click')
    await view.get('[aria-label="前移一个时间窗口"]').trigger('click')
    await view.get('[aria-label="后移一个时间窗口"]').trigger('click')
    expect(view.emitted('zoom-out')).toHaveLength(1)
    expect(view.emitted('shift-range')).toEqual([[-1], [1]])

    await view.setProps({ disabled: true })
    expect(view.findAll('button').every(button => button.attributes('disabled') !== undefined)).toBe(true)
  })
})
