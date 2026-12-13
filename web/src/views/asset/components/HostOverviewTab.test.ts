import { mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { describe, expect, it } from 'vitest'
import HostOverviewTab from './HostOverviewTab.vue'

describe('host overview inspection assessment', () => {
  it('uses known risk and finding counts even if an old report contains a score', () => {
    const wrapper = mount(HostOverviewTab, { props: { host: { status: 1 }, latestInspection: { status: 'success', riskLevel: 'high', findingTotal: 3, healthScore: 99 } }, global: { plugins: [ElementPlus] } })
    expect(wrapper.text()).toContain('巡检风险')
    expect(wrapper.text()).toContain('发现 3 项异常')
    expect(wrapper.text()).not.toContain('健康分')
    expect(wrapper.get('.inspection-badge').text()).toBe('高风险')
    expect(wrapper.get('.inspection-badge').classes()).toContain('is-danger')
    wrapper.unmount()
  })

  it('shows an incomplete low-risk report as requiring verification', () => {
    const wrapper = mount(HostOverviewTab, { props: { host: { status: 1 }, latestInspection: { status: 'success', riskLevel: 'low', dataSourceStatus: 'partial' } }, global: { plugins: [ElementPlus] } })
    expect(wrapper.get('.inspection-badge').text()).toBe('待核实')
    expect(wrapper.get('.inspection-badge').classes()).toContain('is-neutral')
    wrapper.unmount()
  })

  it('shows a pending self report without treating the gateway host as offline', () => {
    const wrapper = mount(HostOverviewTab, {
      props: {
        host: {
          status: -1,
          statusText: '待上报',
          collectStatusText: '待上报',
          managementModeText: '站点网关自采集',
          selfGateway: { name: 'dev-win9', enabled: true, online: true },
          diskUsage: 89.4,
          lastCollectAt: '2026-11-27 19:07:09'
        }
      },
      global: { plugins: [ElementPlus] }
    })
    expect(wrapper.text()).toContain('待上报')
    expect(wrapper.text()).toContain('资源数据采集于 2026-11-27 19:07:09')
    expect(wrapper.text()).not.toContain('主机离线')
    expect(wrapper.text()).not.toContain('未安装')
    expect(wrapper.findAll('.attention-tag')).toHaveLength(1)
    wrapper.unmount()
  })
})
