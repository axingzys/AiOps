import type { DashboardGovernanceItem } from '@/api/dashboard'
import type { MonitorOverviewPulseResult } from '@/api/monitorOverview'

export type DashboardThemeMode = 'dark' | 'light'

export interface PermissionChecker {
  ready?: boolean
  has: (code: string) => boolean
  allowsNavigation: (path: string) => boolean
}

export interface QuickLaunchItem {
  key: string
  title: string
  subtitle: string
  path: string
  group: '远程连接' | '监控与AI' | '容器云原生' | '资产与作业'
  accent: string
  iconName: string
  permissionCodes?: string[]
  pinned?: boolean
}

export const QUICK_LAUNCH_CATALOG: readonly Omit<QuickLaunchItem, 'pinned'>[] = [
  {
    key: 'connections',
    title: '连接工作台',
    subtitle: 'Web SSH 与 RDP 远程桌面',
    path: '/asset/connections',
    group: '远程连接',
    accent: '#22d3ee',
    iconName: 'Monitor',
    permissionCodes: ['host-management']
  },
  {
    key: 'monitor-overview',
    title: '监控大盘',
    subtitle: '实时态势与 NOC 值班投屏',
    path: '/monitor/overview',
    group: '监控与AI',
    accent: '#38bdf8',
    iconName: 'DataBoard',
    permissionCodes: ['_monitor_monitor_overview']
  },
  {
    key: 'aiops',
    title: '智能研判',
    subtitle: '5 层拓扑穿透与 AI 排障对话',
    path: '/monitor/aiops',
    group: '监控与AI',
    accent: '#d4af37',
    iconName: 'MagicStick',
    permissionCodes: ['_monitor_monitor_aiops']
  },
  {
    key: 'hosts',
    title: '主机管理',
    subtitle: '服务器台账、资源与进程分析',
    path: '/asset/hosts',
    group: '远程连接',
    accent: '#60a5fa',
    iconName: 'OfficeBuilding',
    permissionCodes: ['host-management']
  },
  {
    key: 'host-inspections',
    title: '主机巡检',
    subtitle: '自动化健康体检与问题闭环',
    path: '/asset/host-inspections',
    group: '资产与作业',
    accent: '#34d399',
    iconName: 'DocumentChecked',
    permissionCodes: ['asset_host_inspections']
  },
  {
    key: 'network-devices',
    title: '网络设备',
    subtitle: '防火墙、交换机监控与配置预检',
    path: '/asset/network-devices',
    group: '资产与作业',
    accent: '#f59e0b',
    iconName: 'Share',
    permissionCodes: ['asset_network_devices']
  },
  {
    key: 'k8s-explorer',
    title: '资源探索',
    subtitle: '跨集群 K8s 资源与 CRD 检索',
    path: '/kubernetes/explorer',
    group: '容器云原生',
    accent: '#a78bfa',
    iconName: 'Compass',
    permissionCodes: ['_kubernetes_kubernetes_explorer']
  },
  {
    key: 'k8s-tracing',
    title: '链路追踪',
    subtitle: '微服务 APM 拓扑与慢调用下钻',
    path: '/kubernetes/tracing',
    group: '容器云原生',
    accent: '#818cf8',
    iconName: 'Connection',
    permissionCodes: ['_kubernetes_kubernetes_tracing']
  },
  {
    key: 'databases',
    title: '数据库管理',
    subtitle: '实例纳管、SQL 工作台与诊断',
    path: '/asset/databases',
    group: '资产与作业',
    accent: '#2dd4bf',
    iconName: 'Coin',
    permissionCodes: ['database:instance:view']
  },
  {
    key: 'task-execute',
    title: '执行任务',
    subtitle: '批量命令下发与自动化编排',
    path: '/task/execute',
    group: '资产与作业',
    accent: '#fb923c',
    iconName: 'Promotion',
    permissionCodes: ['_task_task_execute']
  },
  {
    key: 'ssl-certs',
    title: 'SSL 证书',
    subtitle: '域名证书签发与自动续期部署',
    path: '/ssl-cert/certificates',
    group: '资产与作业',
    accent: '#4ade80',
    iconName: 'Lock',
    permissionCodes: ['_ssl_cert_ssl_cert_certificates']
  },
  {
    key: 'credentials',
    title: '凭据中心',
    subtitle: 'SSH/数据库/SNMP 凭据安全托管',
    path: '/asset/credentials',
    group: '资产与作业',
    accent: '#f472b6',
    iconName: 'Key',
    permissionCodes: ['credential:view']
  }
]

export function isQuickLaunchAuthorized(
  item: Omit<QuickLaunchItem, 'pinned'>,
  permissions: PermissionChecker,
  canViewMonitorOverview = false
): boolean {
  if (permissions.has('platform:administer')) return true
  if (item.path === '/monitor/overview' && canViewMonitorOverview) return true
  if (permissions.allowsNavigation(item.path)) return true
  if (item.permissionCodes?.some(code => permissions.has(code))) return true
  return false
}

export function resolveQuickLaunchItems(
  permissions: PermissionChecker,
  pinnedKeys: readonly string[],
  canViewMonitorOverview = false
): QuickLaunchItem[] {
  const pinnedSet = new Set(pinnedKeys)
  const authorized = QUICK_LAUNCH_CATALOG
    .filter(item => isQuickLaunchAuthorized(item, permissions, canViewMonitorOverview))
    .map(item => ({
      ...item,
      pinned: pinnedSet.has(item.key)
    }))

  return authorized.sort((a, b) => {
    if (Boolean(a.pinned) !== Boolean(b.pinned)) {
      return Number(Boolean(b.pinned)) - Number(Boolean(a.pinned))
    }
    if (a.pinned && b.pinned) {
      return pinnedKeys.indexOf(a.key) - pinnedKeys.indexOf(b.key)
    }
    return 0
  })
}

export function mergeGovernanceInbox(
  backendItems: readonly DashboardGovernanceItem[],
  pulse?: MonitorOverviewPulseResult | null
): DashboardGovernanceItem[] {
  const list: DashboardGovernanceItem[] = []

  if (pulse && pulse.activeAlertTotal > 0) {
    const isCrit = pulse.criticalAlertCount > 0
    list.push({
      key: 'pulse:active-alerts',
      category: 'alert',
      categoryLabel: '实时告警',
      severity: isCrit ? 'critical' : 'warning',
      title: `全网当前有 ${pulse.activeAlertTotal} 条未恢复监控告警`,
      target: `紧急 ${pulse.criticalAlertCount} · 警告 ${pulse.warningAlertCount}`,
      detail: '与监控大盘实时同源，建议优先核查未确认的紧急基础设施与拨测异常',
      occurredAt: pulse.generatedAt,
      jumpPath: '/monitor/overview'
    })
  }

  if (pulse && pulse.offlineSiteGateways > 0) {
    list.push({
      key: 'pulse:offline-gateways',
      category: 'network_agent',
      categoryLabel: '网络与接入',
      severity: 'critical',
      title: `${pulse.offlineSiteGateways} 个专网站点网关连接中断`,
      target: `在线 ${pulse.onlineSiteGateways} / ${pulse.totalSiteGateways}`,
      detail: '站点网关离线会导致对应专网区域主机遥测上报与远程终端中继中断',
      occurredAt: pulse.generatedAt,
      jumpPath: '/asset/agents'
    })
  }

  for (const item of backendItems) {
    list.push(item)
  }

  const sevRank: Record<string, number> = { critical: 1, warning: 2, info: 3 }
  return list.sort((a, b) => (sevRank[a.severity] ?? 9) - (sevRank[b.severity] ?? 9))
}

export function resolveTimeGreeting(hour = new Date().getHours()): string {
  if (hour < 6) return '夜班值守辛苦了'
  if (hour < 12) return '早上好'
  if (hour < 14) return '中午好'
  if (hour < 19) return '下午好'
  return '晚上好'
}

export function formatRelativeTime(iso?: string | null, nowMs = Date.now()): string {
  if (!iso) return ''
  const normalized = iso.includes(' ') && !iso.includes('T') ? iso.replace(' ', 'T') : iso
  const ts = Date.parse(normalized)
  if (!Number.isFinite(ts)) return ''
  const diffSec = Math.max(0, Math.floor((nowMs - ts) / 1000))
  if (diffSec < 60) return '刚刚'
  const diffMin = Math.floor(diffSec / 60)
  if (diffMin < 60) return `${diffMin} 分钟前`
  const diffHour = Math.floor(diffMin / 60)
  if (diffHour < 24) return `${diffHour} 小时前`
  const diffDay = Math.floor(diffHour / 24)
  if (diffDay < 30) return `${diffDay} 天前`
  return new Date(ts).toLocaleDateString('zh-CN')
}

export function formatCompactCurrency(amount: number, currency = 'CNY'): string {
  const symbol = currency.toUpperCase() === 'USD' ? '$' : '¥'
  if (!Number.isFinite(amount)) return `${symbol}0.00`
  if (Math.abs(amount) >= 10000) {
    return `${symbol}${(amount / 10000).toFixed(2)} 万`
  }
  return `${symbol}${amount.toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`
}

export const AIOPS_INSPIRATION_PROMPTS: readonly string[] = [
  '排查当前未恢复告警与关联主机负载异常根因',
  '分析近期 Kubernetes 微服务慢调用与外部依赖瓶颈',
  '检查高危主机巡检项、磁盘空间水位与异常进程',
  '梳理专网站点网关在线状态与 Agent 心跳健康度'
]

export const AIOPS_QUICK_CHIPS: readonly { label: string; prompt: string }[] = [
  { label: '未恢复告警根因', prompt: '排查当前未恢复告警与关联主机负载异常根因' },
  { label: 'K8s 慢调用瓶颈', prompt: '分析近期 Kubernetes 微服务慢调用与外部依赖瓶颈' },
  { label: '高危巡检与磁盘', prompt: '检查高危主机巡检项、磁盘空间水位与异常进程' },
  { label: '专网网关健康度', prompt: '梳理专网站点网关在线状态与 Agent 心跳健康度' }
]
