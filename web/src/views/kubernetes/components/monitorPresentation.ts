import type { WorkloadMonitorOverview } from '@/api/kubernetes'

export function formatMonitorCPU(value?: number | null): string {
  if (value == null || !Number.isFinite(value) || value < 0) return '—'
  if (value === 0) return '0m'
  if (value < 0.01) return '<0.01m'
  if (value < 1000) return `${Number(value.toFixed(2))}m`
  return `${Number((value / 1000).toFixed(2))} 核`
}

export type MonitorPod = WorkloadMonitorOverview['pods']['items'][number]
export function sortMonitorPods(pods: MonitorPod[], query: string, order: string): MonitorPod[] {
  const filtered = pods.filter(pod => `${pod.name} ${pod.nodeName || ''} ${pod.phase}`.toLowerCase().includes(query.trim().toLowerCase()))
  return [...filtered].sort((a, b) => {
    if (order === 'name') return a.name.localeCompare(b.name)
    if (order === 'abnormal') return Number(!b.ready) - Number(!a.ready) || b.restartCount - a.restartCount || a.name.localeCompare(b.name)
    const key = order === 'memory' ? 'memoryUsedBytes' : order === 'restarts' ? 'restartCount' : 'cpuUsedMilli'
    const av = a[key], bv = b[key]
    const validA = typeof av === 'number' && Number.isFinite(av)
    const validB = typeof bv === 'number' && Number.isFinite(bv)
    return validA && validB ? bv - av || a.name.localeCompare(b.name) : Number(validB) - Number(validA) || a.name.localeCompare(b.name)
  })
}

export function sumPodMetric(pods: MonitorPod[], key: 'cpuUsedMilli' | 'memoryUsedBytes'): number | null {
  const values = pods.map(pod => pod[key]).filter((value): value is number => typeof value === 'number' && Number.isFinite(value))
  return values.length ? values.reduce((a, b) => a + b, 0) : null
}
