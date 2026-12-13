import type { NetworkCollectionStatus, NetworkPort, NetworkPortState } from '@/api/networkDeviceMonitoring'

export const deviceTypes = { firewall: '防火墙', switch: '交换机', router: '路由器' }
export const collectionLabel: Record<NetworkCollectionStatus, string> = {
  disabled: '未接入', paused: '已暂停', waiting: '等待采集', ok: '采集正常', stale: '数据过期', failed: '采集失败'
}
export const collectionTone: Record<NetworkCollectionStatus, 'info' | 'success' | 'warning' | 'danger'> = {
  disabled: 'info', paused: 'info', waiting: 'info', ok: 'success', stale: 'warning', failed: 'danger'
}
export const portLabel: Record<NetworkPortState, string> = {
  up: '链路正常', down: '链路中断', disabled: '已停用', unknown: '状态未知', missing: '接口未找到'
}
export const portTone: Record<NetworkPortState, 'info' | 'success' | 'danger'> = {
  up: 'success', down: 'danger', disabled: 'info', unknown: 'info', missing: 'danger'
}
export const isCollectionIssue = (state: NetworkCollectionStatus) => state === 'failed' || state === 'stale'
export const portName = (port: NetworkPort) => port.name || `接口 ${port.index}`
export const timeText = (value: string | null | undefined) => value ? new Date(value).toLocaleString('zh-CN', { hour12: false }) : '—'

export function durationSinceText(value: string | null | undefined, now = Date.now()): string {
  if (!value) return '—'
  const start = Date.parse(value)
  if (!Number.isFinite(start)) return '—'
  const totalMinutes = Math.max(0, Math.floor((now - start) / 60000))
  const days = Math.floor(totalMinutes / 1440)
  const hours = Math.floor((totalMinutes % 1440) / 60)
  const minutes = totalMinutes % 60
  if (days > 0) return `${days}天${hours}时`
  if (hours > 0) return `${hours}时${minutes}分`
  return `${minutes}分`
}

const auxiliaryPortName = /^(?:null|inloopback|loopback|lo\d+$|virtual|meth|management|mgmt)/i
const ethernetTypes = [6, 62, 69, 117, 161]
const businessPortName = /^(?:(?:\d+)?ge\d|(?:x?gigabit|fast|\d+giga)?ethernet|eth-trunk|port-channel|bond|lag)/i

function busiestPort(ports: NetworkPort[]) {
  let busiest: NetworkPort | undefined
  let peak = 0
  for (const port of ports) {
    const rate = Math.max(port.inBps ?? 0, port.outBps ?? 0)
    if (rate > peak) {
      peak = rate
      busiest = port
    }
  }
  return busiest
}

export function defaultNetworkPort(ports: NetworkPort[]) {
  const online = ports.filter(port => port.state === 'up')
  const candidates = online.filter(port => !auxiliaryPortName.test(port.name))
  const business = candidates.filter(port =>
    ethernetTypes.includes(port.interfaceType ?? 0) || businessPortName.test(port.name) ||
    (port.interfaceType == null && port.speed > 0)
  )
  return online.find(port => port.key) ?? busiestPort(business) ?? busiestPort(candidates) ??
    business[0] ?? candidates[0] ?? online[0] ?? ports.find(port => port.key) ?? ports[0]
}

const decimal = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 2 })
const integer = new Intl.NumberFormat('zh-CN')

export function bitRate(value: number | null | undefined) {
  if (value == null) return '—'
  if (value >= 1e9) return `${decimal.format(value / 1e9)} Gbps`
  if (value >= 1e6) return `${decimal.format(value / 1e6)} Mbps`
  if (value >= 1e3) return `${decimal.format(value / 1e3)} Kbps`
  return `${decimal.format(value)} bps`
}
export const packetRate = (value: number | null | undefined) => value == null ? '—' : `${decimal.format(value)} 包/秒`
export const countText = (value: number | null | undefined) => value == null ? '—' : integer.format(value)
export const mbText = (value: number | null | undefined) => value == null ? '—' : `${decimal.format(value)} MB`

export function utilization(port: NetworkPort): number | null {
  if (!port.speed || (port.inBps == null && port.outBps == null)) return null
  return Math.max(port.inBps ?? 0, port.outBps ?? 0) / port.speed * 100
}
export const utilizationText = (port: NetworkPort) => {
  const value = utilization(port)
  return value == null ? '—' : `${decimal.format(value)}%`
}

export function discardReasonLabel(reason: string): string {
  const map: Record<string, string> = {
    'TTL exceed packets discarded': 'TTL 超限丢包',
    'Overload CTRL-CAR packets discarded': '控制面过载 CAR 限速',
    'CAR - UDP': 'UDP 限速丢包',
    'CAR - TCP': 'TCP 限速丢包',
    'DP2MP car packets discarded': '转发至主控 CAR 限速',
    'IPv4 service-manage deny packets discarded': '管理面访问策略拒绝',
    'Zero port packets discarded': '零端口报文丢弃',
    'SLB trans destination error packets discarded': 'SLB 目的转换失败',
    'SLB vserver overload error packets discarded': 'SLB 虚服务过载',
    'Session length limit packets discarded': '会话数/长度超限丢包',
    'NAT port alloc fail packets discarded': 'NAT 端口分配失败',
    'Rev port conflict packets discarded': 'NAT 端口冲突',
    'Block packets discarded': '黑名单/阻断丢包',
    'Fib miss packets discarded': '路由 FIB 未命中'
  }
  return map[reason] || reason
}
