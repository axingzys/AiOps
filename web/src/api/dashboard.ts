import request from '@/utils/request'

export interface DashboardAccountSecurity {
  mfaEnabled: boolean
  expiringPersonalGrants: number
  isPlatformAdmin: boolean
}

export interface DashboardComputeDomain {
  authorized: boolean
  totalHosts: number
  onlineHosts: number
  offlineHosts: number
  linuxHosts: number
  windowsHosts: number
  totalGateways: number
  onlineGateways: number
  totalAgents: number
  healthyAgents: number
}

export interface DashboardKubernetesDomain {
  authorized: boolean
  totalClusters: number
  healthyClusters: number
  abnormalClusters: number
  totalNodes: number
  totalPods: number
}

export interface DashboardDataVirtDomain {
  authorized: boolean
  databasesAuthorized: boolean
  totalDatabases: number
  enabledDatabases: number
  engineBreakdown?: Record<string, number>
  virtAuthorized: boolean
  totalVirtPlatforms: number
  totalVirtGuests: number
}

export interface DashboardNetworkCertDomain {
  authorized: boolean
  networkAuthorized: boolean
  totalNetworkDevices: number
  firewallCount: number
  switchRouterCount: number
  sslAuthorized: boolean
  totalCertificates: number
  expiringCertificates: number
  credentialsAuthorized: boolean
  totalCredentials: number
  riskCredentials: number
}

export interface DashboardCloudBillingDomain {
  authorized: boolean
  cloudAuthorized: boolean
  totalCloudAccounts: number
  enabledCloudAccounts: number
  billingAuthorized: boolean
  billingMonth: string
  monthlyAmount: number
  currency: string
}

export interface DashboardOperationsDomain {
  authorized: boolean
  inspectionsAuthorized: boolean
  inspectedHosts7d: number
  riskHosts7d: number
  totalReports7d: number
  tasksAuthorized: boolean
  totalTasks7d: number
  successTasks7d: number
  failedTasks7d: number
}

export interface DashboardDomains {
  compute: DashboardComputeDomain
  kubernetes: DashboardKubernetesDomain
  dataAndVirt: DashboardDataVirtDomain
  networkAndCerts: DashboardNetworkCertDomain
  cloudAndBilling: DashboardCloudBillingDomain
  operations?: DashboardOperationsDomain
}

export type GovernanceCategory =
  | 'alert'
  | 'cert_cred'
  | 'inspection_task'
  | 'network_agent'
  | 'security'

export interface DashboardGovernanceItem {
  key: string
  category: GovernanceCategory | string
  categoryLabel: string
  severity: 'critical' | 'warning' | 'info' | string
  title: string
  target: string
  detail: string
  occurredAt?: string
  jumpPath: string
  jumpQuery?: Record<string, string>
  hostId?: number
  clusterId?: number
  databaseId?: number
}

export interface DashboardDayPoint {
  date: string
  fullDate: string
  total: number
  mutations: number
}

export interface DashboardAuditItem {
  id: number
  username: string
  module: string
  action: string
  description: string
  method: string
  status: number
  createdAt: string
}

export interface DashboardActivityPulse {
  authorized: boolean
  todayTotal: number
  todayMutations: number
  weekTotal: number
  weekMutations: number
  trend: DashboardDayPoint[]
  recentChanges: DashboardAuditItem[]
}

export interface DashboardFootprintItem {
  key: string
  kind: 'ssh' | 'inspection' | 'task' | string
  kindLabel: string
  title: string
  subtitle: string
  status: 'ok' | 'warning' | 'danger' | 'running' | string
  timestamp: string
  jumpPath: string
  hostId?: number
}

export interface DashboardSummaryResponse {
  generatedAt: string
  accountSecurity: DashboardAccountSecurity
  domains: DashboardDomains
  governance: DashboardGovernanceItem[]
  activityPulse: DashboardActivityPulse
  recentFootprints: DashboardFootprintItem[]
}

export const getDashboardSummary = () =>
  request.get<DashboardSummaryResponse>('/api/v1/dashboard/summary', {
    skipErrorMessage: true
  })
