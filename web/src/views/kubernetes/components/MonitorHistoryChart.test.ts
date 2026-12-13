import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import MonitorHistoryChart from './MonitorHistoryChart.vue'
import MonitorCapabilityAlert from './MonitorCapabilityAlert.vue'
import MonitorMetricCards from './MonitorMetricCards.vue'

const chart = vi.hoisted(() => ({ setOption: vi.fn(), resize: vi.fn(), dispose: vi.fn() }))
vi.mock('echarts', () => ({ init: vi.fn(() => chart) }))
const global = {
  directives: { loading: () => undefined },
  stubs: {
    ElAlert: defineComponent({ props: ['title'], template: '<div>{{ title }}<slot /></div>' }),
    ElEmpty: defineComponent({ props: ['description'], template: '<div>{{ description }}</div>' }),
    ElButton: defineComponent({ template: '<button><slot /></button>' }),
    ElProgress: true
  }
}
beforeEach(() => vi.clearAllMocks())

describe('resource monitoring presentation', () => {
  it('plots valid zero CPU and memory values and preserves missing points as gaps', async () => {
    const wrapper = mount(MonitorHistoryChart, { global, props: { points: [
      { time: '2026-10-06T00:00:00Z', cpuUsedMilli: 0, memoryUsedBytes: 0 },
      { time: '2026-10-06T00:01:00Z', cpuUsedMilli: null, memoryUsedBytes: null },
      { time: '2026-10-06T00:02:00Z', cpuUsedMilli: 100, memoryUsedBytes: 1048576 }
    ] } })
    await flushPromises()
    const option = chart.setOption.mock.calls[chart.setOption.mock.calls.length - 1]![0]
    expect(option.series[0].data).toEqual([0, null, 100])
    expect(option.series[1].data).toEqual([0, null, 1])
    expect(option.series[1].connectNulls).toBe(false)
    expect(option.yAxis[1].name).toBe('内存(MiB)')
    expect(wrapper.text()).not.toContain('暂无历史样本')
    wrapper.unmount()
  })

  it('distinguishes empty successful queries from failed queries', async () => {
    const wrapper = mount(MonitorHistoryChart, { global, props: {
      points: [{ time: '2026-10-06T00:00:00Z' }],
      metrics: { cpu: { status: 'no_data' }, memory: { status: 'no_data' } }
    } })
    await flushPromises()
    expect(wrapper.text()).toContain('所选时间范围暂无历史样本')
    await wrapper.setProps({ metrics: { cpu: { status: 'error', message: '当前用户没有查询权限' }, memory: { status: 'no_data' } } })
    expect(wrapper.text()).not.toContain('所选时间范围暂无历史样本')
    expect(wrapper.text()).toContain('CPU：当前用户没有查询权限')
    expect(chart.setOption).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('keeps a valid curve when the other metric fails', async () => {
    const wrapper = mount(MonitorHistoryChart, { global, props: {
      points: [{ time: '2026-10-06T00:00:00Z', cpuUsedMilli: 0 }],
      metrics: { cpu: { status: 'ready' }, memory: { status: 'error', message: '查询超时' } }
    } })
    await flushPromises()
    expect(chart.setOption).toHaveBeenCalled()
    expect(wrapper.text()).toContain('内存：查询超时')
    expect(wrapper.text()).toContain('已有曲线继续展示')
    wrapper.unmount()
  })

  it('offers compatibility documentation only when absence is confirmed, not for permission failures', async () => {
    const wrapper = mount(MonitorCapabilityAlert, { global, props: { version: 'v1.28.0', status: { state: 'forbidden' } } })
    expect(wrapper.text()).toContain('没有读取此资源指标的权限')
    expect(wrapper.find('a').exists()).toBe(false)
    await wrapper.setProps({ status: { state: 'not_provided' } })
    expect(wrapper.get('a').attributes('href')).toContain('compatibility-matrix')
    expect(wrapper.text()).toContain('v1.28.0')
    expect(wrapper.text()).toContain('无需填写 Metrics Server 地址')
    await wrapper.get('button').trigger('click')
    expect(wrapper.emitted('retry')).toHaveLength(1)
    wrapper.unmount()
  })

  it('does not cap the displayed request percentage at 100%', () => {
    const wrapper = mount(MonitorMetricCards, { global, props: { cards: [{ label: 'CPU', value: '250m', progress: 250, progressLabel: '占 Request' }] } })
    expect(wrapper.text()).toContain('占 Request 250.0%')
    expect(wrapper.getComponent({ name: 'ElProgress' }).attributes('percentage')).toBe('100')
    wrapper.unmount()
  })
})
