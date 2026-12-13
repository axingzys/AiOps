import { describe, expect, it } from 'vitest'
import { formatMonitorCPU, sortMonitorPods, sumPodMetric, type MonitorPod } from './monitorPresentation'

const pod = (name: string, cpuUsedMilli: number | null, ready = true): MonitorPod => ({ name, namespace: 'prod', phase: 'Running', ready, restartCount: 0, cpuUsedMilli, memoryUsedBytes: null })
describe('monitor values and ranking', () => {
  it('distinguishes zero, sub-millicore usage and missing samples', () => {
    expect([null, NaN, 0, 0.001, 0.07, 1300].map(formatMonitorCPU)).toEqual(['—', '—', '0m', '<0.01m', '0.07m', '1.3 核'])
    expect(sumPodMetric([pod('a', null), pod('b', NaN)], 'cpuUsedMilli')).toBeNull()
    expect(sumPodMetric([pod('a', 0), pod('b', null)], 'cpuUsedMilli')).toBe(0)
  })
  it('ranks the entire set before pagination and keeps unknown usage after zero', () => {
    const pods = Array.from({ length: 12 }, (_, index) => pod(`pod-${index}`, index))
    pods.unshift(pod('unknown', null))
    expect(sortMonitorPods(pods, '', 'cpu')[0]?.name).toBe('pod-11')
    expect(sortMonitorPods(pods, '', 'cpu').slice(-1)[0]?.name).toBe('unknown')
    expect(sortMonitorPods(pods, 'pod-11', 'cpu')).toHaveLength(1)
    expect(pods[0]?.name).toBe('unknown')
    expect(sortMonitorPods([pod('ready', 1), pod('pending', null, false)], '', 'abnormal')[0]?.name).toBe('pending')
  })
})
