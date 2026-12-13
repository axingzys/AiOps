import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { defineComponent } from 'vue'
import MonitorSplitHistory from './MonitorSplitHistory.vue'
const chart = vi.hoisted(() => ({ setOption: vi.fn(), resize: vi.fn(), dispose: vi.fn() }))
vi.mock('echarts', () => ({ init: vi.fn(() => chart) }))
const global = { directives: { loading: () => undefined }, stubs: { ElAlert: defineComponent({ props: ['title'], template: '<div>{{ title }}</div>' }), ElEmpty: defineComponent({ props: ['description'], template: '<div>{{ description }}</div>' }), ElButton: defineComponent({ template: '<button><slot /></button>' }) } }
beforeEach(() => vi.clearAllMocks())
describe('split monitoring trends', () => {
  it('uses independent axes, time coordinates and replica steps without filling missing values', async () => {
    const wrapper = mount(MonitorSplitHistory, { global, props: { workload: true, points: [
      { time: '2026-10-11T00:00:00Z', cpuUsedMilli: 0.07, memoryUsedBytes: 0, readyReplicas: 3 },
      { time: '2026-10-11T00:01:00Z', cpuUsedMilli: null, memoryUsedBytes: null, readyReplicas: 2 },
    ] } })
    await flushPromises()
    const option = chart.setOption.mock.lastCall![0]
    expect(option.grid).toHaveLength(3)
    expect(new Set(option.xAxis.map((axis: any) => axis.min)).size).toBe(1)
    expect(new Set(option.xAxis.map((axis: any) => axis.max)).size).toBe(1)
    expect(option.xAxis[0].min).toBe(Date.parse('2026-10-11T00:00:00Z'))
    expect(option.series[0].data).toEqual([[Date.parse('2026-10-11T00:00:00Z'), 0.07], [Date.parse('2026-10-11T00:01:00Z'), null]])
    expect(option.series[1].yAxisIndex).toBe(1)
    expect(option.series[1].data[0][1]).toBe(0)
    expect(option.series[2].step).toBe('end')
    expect(option.series.every((series: any) => !series.connectNulls)).toBe(true)
    expect(wrapper.text()).toContain('0.07m')
    wrapper.unmount()
    expect(chart.dispose).toHaveBeenCalled()
  })
  it('keeps query failures distinct from an empty successful result', async () => {
    const wrapper = mount(MonitorSplitHistory, { global, props: { points: [], metrics: { cpu: { status: 'error', message: '查询被拒绝' } } } })
    await flushPromises()
    expect(wrapper.text()).toContain('查询被拒绝')
    expect(wrapper.text()).not.toContain('所选时间范围暂无历史样本')
    expect(chart.setOption).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})
