import type { NetworkDevice, NetworkDeviceType } from '@/api/networkDevice'
import type {
  NetworkCollectionStatus,
  NetworkDeviceHealth,
  NetworkMonitoringDevice,
  NetworkPort
} from '@/api/networkDeviceMonitoring'
import { isCollectionIssue } from '@/views/monitor/network-device/presentation'

export type NetworkWorkbenchTab = 'monitor' | 'security' | 'config' | 'settings'
export type NetworkSettingsSection = 'basic' | 'snmp' | 'vpn' | 'alerts'

export interface NetworkWorkbenchTabOption {
  key: NetworkWorkbenchTab
  label: string
  badge?: string | number
  badgeTone?: 'danger' | 'warning' | 'info'
}

export const deviceTypeLabels: Record<NetworkDeviceType, string> = {
  firewall: '防火墙',
  switch: '交换机',
  router: '路由器'
}

export interface TabResolutionContext {
  deviceType?: NetworkDeviceType
  canMonitor: boolean
  canManage: boolean
  keyAbnormalCount?: number
  unsavedConfig?: boolean
}

export function resolveAvailableTabs(ctx: TabResolutionContext): NetworkWorkbenchTabOption[] {
  const tabs: NetworkWorkbenchTabOption[] = []
  if (ctx.canMonitor) {
    tabs.push({
      key: 'monitor',
      label: '监控与接口',
      badge: ctx.keyAbnormalCount && ctx.keyAbnormalCount > 0 ? ctx.keyAbnormalCount : undefined,
      badgeTone: 'danger'
    })
  }
  if (ctx.canMonitor && ctx.deviceType === 'firewall') {
    tabs.push({
      key: 'security',
      label: 'VPN 与安全巡检'
    })
  }
  if (ctx.deviceType === 'firewall' && ctx.canManage) {
    tabs.push({
      key: 'config',
      label: '配置管理',
      badge: ctx.unsavedConfig ? '未保存' : undefined,
      badgeTone: 'warning'
    })
  }
  tabs.push({
    key: 'settings',
    label: '编辑与设置'
  })
  return tabs
}

export function resolveActiveTab(
  requested: unknown,
  tabs: readonly NetworkWorkbenchTabOption[]
): NetworkWorkbenchTab {
  const candidate = typeof requested === 'string' ? requested : ''
  const matched = tabs.find(tab => tab.key === candidate)
  if (matched) return matched.key
  return tabs[0]?.key ?? 'settings'
}

export function resolveConsoleUrl(address?: string | null): string | null {
  if (!address) return null
  const trimmed = address.trim()
  if (!/^https?:\/\//i.test(trimmed)) return null
  try {
    const parsed = new URL(trimmed)
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null
    if (parsed.username || parsed.password) return null
    return parsed.toString()
  } catch {
    return null
  }
}

export function formatUptimeTicks(ticks?: number | null): string {
  if (ticks == null || !Number.isFinite(ticks) || ticks < 0) return '—'
  const seconds = Math.floor(ticks / 100)
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor(seconds / 3600) % 24
  const minutes = Math.floor(seconds / 60) % 60
  if (days > 0) return `${days} 天 ${hours} 小时`
  if (hours > 0) return `${hours} 小时 ${minutes} 分钟`
  if (minutes > 0) return `${minutes} 分钟`
  return `${seconds} 秒`
}

export interface NetworkDeviceListRow extends NetworkDevice {
  monitorStatus?: NetworkCollectionStatus
  lastSuccessAt?: string | null
  lastError?: string
  keyCount: number
  keyAbnormal: number
  health?: NetworkDeviceHealth
  needsAttention: boolean
}

export function mergeDevicesWithMonitoring(
  devices: readonly NetworkDevice[],
  monitors: readonly NetworkMonitoringDevice[]
): NetworkDeviceListRow[] {
  const byId = new Map<number, NetworkMonitoringDevice>()
  for (const item of monitors) {
    byId.set(item.id, item)
  }
  return devices.map(device => {
    const monitor = byId.get(device.id)
    const status = monitor?.status
    const keyAbnormal = monitor?.keyAbnormal ?? 0
    const needsAttention = Boolean(
      keyAbnormal > 0 || (status && isCollectionIssue(status))
    )
    return {
      ...device,
      monitorStatus: status,
      lastSuccessAt: monitor?.lastSuccessAt ?? null,
      lastError: monitor?.lastError || '',
      keyCount: monitor?.keyCount ?? 0,
      keyAbnormal,
      health: monitor?.health,
      needsAttention
    }
  })
}

export function totalPacketCounter(a?: number | null, b?: number | null): number {
  return (a ?? 0) + (b ?? 0)
}

export function hasPortAttention(port: NetworkPort): boolean {
  return (
    port.state === 'down' ||
    port.state === 'missing' ||
    Boolean(port.speedDowngraded) ||
    (port.errorRate ?? 0) > 0 ||
    (port.discardRate ?? 0) > 0 ||
    totalPacketCounter(port.inErrorsTotal, port.outErrorsTotal) > 0 ||
    totalPacketCounter(port.inDiscardsTotal, port.outDiscardsTotal) > 0 ||
    port.trunkStatus === 'Unselect'
  )
}

const virtualOrAuxPortPattern = /^(?:null|inloopback|loopback|lo\d*$|virtual|vlanif1$|register-tunnel)/i

export function selectPortStripItems(
  ports: readonly NetworkPort[],
  expanded: boolean,
  limit = 24
): { items: NetworkPort[]; hiddenCount: number } {
  const usable = ports.filter(port => port.state !== 'missing')
  const ordered = [...usable].sort((a, b) => {
    const aAux = virtualOrAuxPortPattern.test(a.name)
    const bAux = virtualOrAuxPortPattern.test(b.name)
    if (a.key !== b.key) return Number(b.key) - Number(a.key)
    const aDown = a.key && a.state === 'down'
    const bDown = b.key && b.state === 'down'
    if (aDown !== bDown) return Number(bDown) - Number(aDown)
    if (aAux !== bAux) return Number(aAux) - Number(bAux)
    if ((a.state === 'up') !== (b.state === 'up')) return Number(b.state === 'up') - Number(a.state === 'up')
    return a.index - b.index
  })
  if (expanded || ordered.length <= limit) {
    return { items: ordered, hiddenCount: 0 }
  }
  return {
    items: ordered.slice(0, limit),
    hiddenCount: ordered.length - limit
  }
}

export function compactPortLabel(name: string, index: number): string {
  const raw = (name || '').trim()
  if (!raw) return `#${index}`
  return raw
    .replace(/^XGigabitEthernet/i, 'XGE')
    .replace(/^Ten-?GigabitEthernet/i, '10GE')
    .replace(/^FortyGigE/i, '40GE')
    .replace(/^GigabitEthernet/i, 'GE')
    .replace(/^FastEthernet/i, 'FE')
    .replace(/^Eth-Trunk/i, 'Trunk')
    .replace(/^Vlanif/i, 'VLAN')
}
