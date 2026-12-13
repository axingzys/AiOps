import { describe, expect, it } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { defineComponent } from 'vue'
import HostNetworkAddresses from './HostNetworkAddresses.vue'
const global = { stubs: { ElPopover: defineComponent({ template: '<div><slot name="reference" /><slot /></div>' }) } }
describe('host network provenance', () => {
  it('shows a public connection even without any agent observation', () => {
    const wrapper = mount(HostNetworkAddresses, { global, props: { host: { ip: '103.137.215.79', port: 40328, publicNetwork: { connectionKind: 'public_ipv4', ipv4: { state: 'unknown' }, ipv6: { state: 'unknown' } } } } })
    expect(wrapper.text()).toContain('连接 · 公网 IPv4')
    expect(wrapper.text()).toContain('103.137.215.79:40328')
    expect(wrapper.text()).toContain('未采集')
    expect(wrapper.text()).not.toContain('已观测')
  })
  it('keeps failed egress history distinct from an interface IPv6 address', async () => {
    const wrapper = mount(HostNetworkAddresses, { global, props: { host: { ip: '10.0.0.1', publicNetwork: { connectionKind: 'private_ipv4', ipv4: { state: 'failed', address: '8.8.8.8', source: 'egress_probe', observedAt: '2026-10-10T00:00:00Z' }, ipv6: { state: 'ready', address: '2606:4700::1111', source: 'interface' } } } } })
    await flushPromises()
    expect(wrapper.text()).toContain('出口 IPv4')
    expect(wrapper.text()).toContain('公网 IPv6')
    expect(wrapper.text()).toContain('主机网卡')
    expect(wrapper.text()).toContain('本次未获取地址，保留上次结果')
    expect(wrapper.text()).not.toContain('出口 IPv6')
  })
})
