import { describe, expect, it } from 'vitest'
import { formatMonitorBytes, formatMonitorRate, monitorCPUPaths, monitorPercent, primaryMonitorInterfaces } from './terminalMonitor'

describe('terminal monitor presentation', () => {
  it('distinguishes a zero measurement from unavailable values and an initial rate sample', () => {
    expect(formatMonitorBytes(undefined)).toBe('—')
    expect(formatMonitorBytes(Number.NaN)).toBe('—')
    expect(formatMonitorBytes(-1)).toBe('—')
    expect(formatMonitorBytes(0)).toBe('0 B')
    expect(formatMonitorBytes(1024 ** 3 * 1.5)).toBe('1.50 GiB')
    expect(formatMonitorRate(null)).toBe('采样中')
    expect(formatMonitorRate(0)).toBe('0 B/s')
    expect(monitorPercent(1, 0)).toBeNull()
    expect(monitorPercent(undefined, 10)).toBeNull()
    expect(monitorPercent(0, 10)).toBe(0)
  })

  it('prefers stable primary interfaces while retaining access to virtual-only hosts', () => {
    const devices = ['veth1', 'lo', 'ens18', 'docker0', 'eth0'].map(name => ({ name, receiveBytesPerSecond: 0, transmitBytesPerSecond: 0 }))
    expect(primaryMonitorInterfaces(devices).map(device => device.name)).toEqual(['ens18', 'eth0'])
    expect(primaryMonitorInterfaces(devices.filter(device => ['lo', 'docker0'].includes(device.name))).map(device => device.name)).toEqual(['docker0', 'lo'])
    expect(devices[0]?.name).toBe('veth1')
  })

  it('promotes real incoming or outgoing traffic ahead of idle interfaces', () => {
    const devices = [
      { name: 'eno1', receiveBytesPerSecond: 0, transmitBytesPerSecond: 0 },
      { name: 'eno2', receiveBytesPerSecond: 0, transmitBytesPerSecond: 0 },
      { name: 'lo', receiveBytesPerSecond: 20_000, transmitBytesPerSecond: 20_000 },
      { name: 'bond0', receiveBytesPerSecond: 768, transmitBytesPerSecond: 768 },
      { name: 'br-site', receiveBytesPerSecond: 0, transmitBytesPerSecond: 1280 },
      { name: 'enp3s0', receiveBytesPerSecond: 1024, transmitBytesPerSecond: null },
    ]
    expect(primaryMonitorInterfaces(devices).map(device => device.name)).toEqual(['bond0', 'br-site'])
    expect(primaryMonitorInterfaces([devices[0]!, devices[1]!, devices[5]!]).map(device => device.name)).toEqual(['enp3s0', 'eno1'])
    expect(devices[0]?.name).toBe('eno1')
  })

  it('keeps nearly tied visible interfaces in place and moves the clearly busier one up', () => {
    const interfaces = (download: number) => [
      { name: 'eno1', receiveBytesPerSecond: 1000, transmitBytesPerSecond: 0 },
      { name: 'eno2', receiveBytesPerSecond: download, transmitBytesPerSecond: 0 },
    ]
    const initial = primaryMonitorInterfaces(interfaces(950))
    const nearlyTied = primaryMonitorInterfaces(interfaces(1050), initial)
    expect(nearlyTied.map(device => device.name)).toEqual(['eno1', 'eno2'])
    expect(nearlyTied[1]?.receiveBytesPerSecond).toBe(1050)
    expect(primaryMonitorInterfaces(interfaces(1400), nearlyTied).map(device => device.name)).toEqual(['eno2', 'eno1'])
  })

  it('does not connect CPU samples across failed sampling or a paused period', () => {
    const sample = (second: number, usagePercent: number | null) => ({ sampledAt: `2026-10-14T00:00:${String(second).padStart(2, '0')}Z`, usagePercent })
    const paths = monitorCPUPaths([sample(0, 20), sample(3, 30), sample(6, null), sample(9, 40), sample(12, 50), sample(40, 60)], '2026-10-14T00:01:00Z')
    expect(paths).toHaveLength(3)
    expect(paths.filter(path => path.includes(' L'))).toHaveLength(2)
    expect(monitorCPUPaths([sample(0, 50)], '2026-10-14T00:02:00Z')).toEqual([])
  })
})
