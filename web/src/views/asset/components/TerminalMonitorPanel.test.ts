import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import TerminalMonitorPanel from './TerminalMonitorPanel.vue'
import type { TerminalMonitorSnapshot } from '../terminalMonitor'

const sampledAt = '2026-10-14T00:00:00Z'
const snapshot: TerminalMonitorSnapshot = {
  sampledAt,
  system: { hostname: 'production-node', os: 'Debian GNU/Linux 12', architecture: 'x86_64', kernel: '6.1', uptimeSeconds: 99999 },
  cpu: { usagePercent: null, cores: 8, load1: 0.8, load5: 0.4, load15: 0.2 },
  memory: { totalBytes: 1024 ** 3 * 8, availableBytes: 1024 ** 3 * 6, usedBytes: 1024 ** 3 * 2, cachedBytes: 1024 ** 3, swapTotalBytes: 0, swapUsedBytes: 0 },
  network: ['lo', 'eth0', 'docker0'].map(name => ({ name, receiveBytesPerSecond: null, transmitBytesPerSecond: null })),
  disks: ['/', '/data', '/backup'].map(mount => ({ mount, filesystem: 'ext4', totalBytes: 1024 ** 3 * 50, usedBytes: 1024 ** 3 * 25, availableBytes: 1024 ** 3 * 25, usagePercent: 50 })),
  disksSampledAt: sampledAt,
}
let wrapper: VueWrapper | undefined
function render(extraProps = {}) {
  wrapper = mount(TerminalMonitorPanel, { props: { hostName: 'production', hostAddress: '192.168.1.188', connected: true, paused: false, status: 'ready', snapshot, history: [], ...extraProps } })
  return wrapper
}
beforeEach(() => { vi.useFakeTimers(); vi.setSystemTime(new Date(sampledAt)) })
afterEach(() => { wrapper?.unmount(); vi.useRealTimers() })

describe('terminal monitor panel', () => {
  it('shows initial deltas as sampling, preserves stable data, and discloses additional interfaces and disks', async () => {
    const panel = render()
    const network = panel.get('section[aria-label="网络"]')
    expect(network.text()).toContain('eth0')
    expect(network.text()).toContain('采样中')
    expect(network.text()).not.toContain('0 B/s')
    expect(network.text()).not.toContain('docker0')
    await network.get('button').trigger('click')
    expect(network.text()).toContain('docker0')
    expect(network.get('button').attributes('aria-expanded')).toBe('true')
    const disks = panel.get('section[aria-label="磁盘"]')
    expect(disks.findAll('.disk-item')).toHaveLength(2)
    await disks.get('button').trigger('click')
    expect(disks.findAll('.disk-item')).toHaveLength(3)
    expect(panel.get('section[aria-label="内存"]').text()).toContain('25.0%')
    expect(panel.get('section[aria-label="内存"]').text()).toContain('未启用')
  })

  it('marks stale samples without changing the last measurement to zero', async () => {
    const panel = render()
    await vi.advanceTimersByTimeAsync(16_000)
    expect(panel.get('[role="status"]').text()).toContain('数据已过期')
    expect(panel.get('section[aria-label="内存"]').text()).toContain('25.0%')
    await panel.setProps({ status: 'error', message: '采集超时' })
    expect(panel.text()).toContain('监控暂不可用')
    expect(panel.text()).toContain('采集超时')
    expect(panel.text()).toContain('25.0%')
  })

  it('shows partial errors in their section and never fills absent metrics with zero', () => {
    const panel = render({ snapshot: { sampledAt, errors: { memory: '无法读取内存信息' } } })
    expect(panel.get('[role="status"]').text()).toContain('部分指标不可用')
    expect(panel.get('section[aria-label="内存"]').text()).toContain('暂不可用')
    expect(panel.get('section[aria-label="内存"]').text()).toContain('无法读取内存信息')
    expect(panel.text()).not.toContain('0.0%')
  })

  it('exposes pause and close controls and describes stopped sampling', async () => {
    const panel = render()
    await panel.get('button[aria-label="暂停监控采样"]').trigger('click')
    expect(panel.emitted('togglePause')).toHaveLength(1)
    await panel.setProps({ paused: true, pauseReason: '页面在后台，已暂停采样' })
    expect(panel.text()).toContain('页面在后台，已暂停采样')
    expect(panel.find('button[aria-label="恢复监控采样"]').exists()).toBe(true)
    await panel.setProps({ connected: false })
    expect(panel.get('[role="status"]').text()).toContain('已断开')
    expect(panel.get('button[aria-label="恢复监控采样"]').attributes('disabled')).toBeDefined()
    await panel.get('button[aria-label="关闭主机监控"]').trigger('click')
    expect(panel.emitted('close')).toHaveLength(1)
    panel.unmount()
    expect(vi.getTimerCount()).toBe(0)
  })
})
