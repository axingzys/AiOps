export type TerminalMonitorStatus = 'idle' | 'loading' | 'ready' | 'error' | 'unsupported'

export interface TerminalMonitorSnapshot {
  sampledAt: string
  system?: {
    hostname: string
    os: string
    architecture: string
    kernel: string
    uptimeSeconds: number
  }
  cpu?: {
    usagePercent: number | null
    cores: number
    load1: number
    load5: number
    load15: number
  }
  memory?: {
    totalBytes: number
    availableBytes: number
    usedBytes: number
    cachedBytes: number
    swapTotalBytes: number
    swapUsedBytes: number
  }
  network?: Array<{
    name: string
    receiveBytesPerSecond: number | null
    transmitBytesPerSecond: number | null
  }>
  disks?: Array<{
    mount: string
    filesystem: string
    totalBytes: number
    usedBytes: number
    availableBytes: number
    usagePercent: number
  }>
  disksSampledAt?: string
  errors?: Record<string, string>
}

export interface TerminalMonitorMessage {
  type: 'monitor'
  subscriptionId: string
  status: 'ready' | 'error' | 'unsupported'
  message?: string
  snapshot?: TerminalMonitorSnapshot
}

export interface TerminalMonitorHistoryPoint {
  sampledAt: string
  usagePercent: number | null
}

export function formatMonitorBytes(bytes: number | null | undefined): string {
  if (bytes == null || !Number.isFinite(bytes) || bytes < 0) return '—'
  if (bytes === 0) return '0 B'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']
  const unit = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1)
  const index = Math.max(0, unit)
  const value = bytes / 1024 ** index
  return `${value.toFixed(index === 0 ? 0 : value < 10 ? 2 : 1)} ${units[index]}`
}

export function formatMonitorRate(bytes: number | null | undefined): string {
  if (bytes == null) return '采样中'
  const formatted = formatMonitorBytes(bytes)
  return formatted === '—' ? formatted : `${formatted}/s`
}

export function formatMonitorUptime(seconds: number | undefined): string {
  if (seconds == null || !Number.isFinite(seconds) || seconds < 0) return '—'
  const minutes = Math.floor(seconds / 60)
  const hours = Math.floor(minutes / 60)
  const days = Math.floor(hours / 24)
  if (days > 0) return `${days} 天 ${hours % 24} 小时`
  if (hours > 0) return `${hours} 小时 ${minutes % 60} 分钟`
  return `${minutes} 分钟`
}

export function monitorPercent(used: number | undefined, total: number | undefined): number | null {
  if (used == null || total == null || !Number.isFinite(used) || !Number.isFinite(total) || used < 0 || total <= 0) return null
  return Math.min(100, Math.max(0, used / total * 100))
}

export function formatMonitorPercent(value: number | null | undefined): string {
  return value == null || !Number.isFinite(value) ? '—' : `${Math.min(100, Math.max(0, value)).toFixed(1)}%`
}

type TerminalMonitorInterfaces = NonNullable<TerminalMonitorSnapshot['network']>

function measuredNetworkRate(rate: number | null) {
  return rate != null && Number.isFinite(rate) && rate > 0 ? rate : 0
}

export function primaryMonitorInterfaces(network: TerminalMonitorInterfaces, previous?: TerminalMonitorInterfaces) {
  const ranked = network.map(item => ({
    item,
    rate: measuredNetworkRate(item.transmitBytesPerSecond) + measuredNetworkRate(item.receiveBytesPerSecond),
  })).sort((a, b) => b.rate - a.rate || a.item.name.localeCompare(b.item.name))
  const active = ranked.filter(({ item, rate }) => item.name !== 'lo' && rate > 0)
  const preferred = ranked.filter(({ item }) => !/^(lo$|docker|veth|br-|virbr|cni|flannel|cali|kube)/.test(item.name))
  const fallback = preferred.length ? preferred : ranked
  const visible = [...active, ...fallback.filter(entry => !active.includes(entry))].slice(0, 2)
  const [first, second] = visible

  // Keep the same two rows in place when their rates are within 10% of each other.
  if (first && second && second.rate > 0 && first.rate - second.rate <= first.rate / 10 &&
    previous?.[0]?.name === second.item.name && previous[1]?.name === first.item.name) {
    return [second.item, first.item]
  }
  return visible.map(({ item }) => item)
}

/** Time-scaled paths, preserving missing samples and gaps instead of drawing invented continuity. */
export function monitorCPUPaths(history: TerminalMonitorHistoryPoint[], sampledAt: string): string[] {
  const end = Date.parse(sampledAt)
  if (!Number.isFinite(end)) return []
  const start = end - 60_000
  const points = history
    .map(point => ({ at: Date.parse(point.sampledAt), value: point.usagePercent }))
    .filter(point => Number.isFinite(point.at) && point.at >= start && point.at <= end)
    .sort((a, b) => a.at - b.at)
  const paths: string[] = []
  let path = ''
  let lastTime: number | undefined
  for (const point of points) {
    if (point.value == null || !Number.isFinite(point.value)) {
      if (path) paths.push(path)
      path = ''
      lastTime = undefined
      continue
    }
    if (lastTime != null && point.at - lastTime > 10_000) {
      if (path) paths.push(path)
      path = ''
    }
    const x = 2 + (point.at - start) / 60_000 * 276
    const y = 46 - Math.min(100, Math.max(0, point.value)) / 100 * 42
    path += `${path ? ' L' : 'M'}${x.toFixed(1)},${y.toFixed(1)}`
    lastTime = point.at
  }
  if (path) paths.push(path)
  return paths
}
