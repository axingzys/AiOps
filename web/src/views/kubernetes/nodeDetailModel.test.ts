import { describe, expect, it } from 'vitest'
import type { PodInfo } from '@/api/kubernetes'
import { allocationColumns, allocationPercent, allocationText, formatBytes, nodePodLocation, nodeTunnelAddresses, summarizeAllocations } from './nodeDetailModel'

const pod = (overrides: Partial<PodInfo>) => ({ name: 'app', namespace: 'apps', status: 'Running', cpuRequestMilli: 100, cpuLimitMilli: 200, memoryRequestBytes: 1024, memoryLimitBytes: 2048, ...overrides }) as PodInfo

describe('node allocation display', () => {
  it('excludes terminal pods but retains terminating running pods in totals', () => {
    const totals = summarizeAllocations([pod({}), pod({ status: 'Failed' }), pod({ status: 'Succeeded' }), pod({ terminating: true, cpuUnbounded: true })])
    expect(totals.map(item => item.value)).toEqual([200, 400, 2048, 4096])
    expect(totals[1].unbounded).toBe(true)
  })
  it('keeps unknown distinct from zero and preserves overcommit percentages', () => {
    expect(summarizeAllocations([pod({ cpuRequestMilli: undefined })])[0].value).toBeUndefined()
    expect(allocationPercent(100, 0)).toBeUndefined()
    expect(allocationPercent(0, 100)).toBe(0)
    expect(allocationPercent(1500, 1000)).toBe(150)
    expect(allocationText(pod({ cpuLimitMilli: 0 }), allocationColumns[1])).toBe('未限制')
    expect(allocationText(pod({ cpuLimitMilli: undefined }), allocationColumns[1])).toBe('—')
    expect(formatBytes(1536)).toBe('1.5 KiB')
  })
})

describe('node resource navigation', () => {
  it('preserves cluster, namespace and UID for same-name pods', () => {
    expect(nodePodLocation(4, pod({ name: 'api', namespace: 'team-a', uid: 'pod-a' }))?.query).toMatchObject({ clusterId: '4', namespace: 'team-a', name: 'api', uid: 'pod-a', tab: 'pods', open: 'detail' })
    expect(nodePodLocation(4, pod({ uid: undefined }))).toBeNull()
  })
  it('shows only reported tunnel addresses, preserving protocol and IP family', () => {
    expect(nodeTunnelAddresses({ 'projectcalico.org/IPv4Address': '192.168.1.20/24', 'projectcalico.org/IPv4IPIPTunnelAddr': ' ' })).toEqual([])
    expect(nodeTunnelAddresses({ 'projectcalico.org/IPv4IPIPTunnelAddr': '10.244.1.1', 'projectcalico.org/IPv6VXLANTunnelAddr': 'fd00::2' })).toMatchObject([{ address: '10.244.1.1', type: 'IPIP · IPv4' }, { address: 'fd00::2', type: 'VXLAN · IPv6' }])
  })
})
