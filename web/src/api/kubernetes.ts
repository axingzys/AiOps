import request from '@/utils/request'
import * as yaml from 'js-yaml'

export interface ResourceYamlTarget {
  clusterId: number
  apiGroup: string
  apiVersion: string
  version: string
  resource: string
  kind: string
  name: string
  namespace?: string
  namespaced: boolean
  uid?: string
  resourceVersion?: string
  title?: string
  sensitive?: boolean
}

export interface ResourceYamlRequest {
  target: ResourceYamlTarget
  yaml?: string
  mode?: 'mergePatch' | 'replace' | 'serverSideApply'
  diffSummary?: string[]
}

export interface ResourceYamlResponse {
  yaml: string
  uid?: string
  resourceVersion?: string
  historyId?: number
  needRefresh?: boolean
  redacted?: boolean
  warnings?: string[]
  target?: ResourceYamlTarget
}

export interface ResourceYamlDryRunResponse {
  valid: boolean
  message: string
  rawError?: string
  warnings?: string[]
}

export interface ResourceYamlHistory {
  id: number
  clusterId: number
  apiGroup: string
  apiVersion: string
  version: string
  resource: string
  kind: string
  namespace: string
  resourceName: string
  uid?: string
  operation: string
  operatorId?: number
  operatorName?: string
  beforeYaml?: string
  afterYaml?: string
  yamlHashBefore?: string
  yamlHashAfter?: string
  diffSummary?: string
  resourceVersionBefore?: string
  resourceVersionAfter?: string
  redacted?: boolean
  success: boolean
  errorMessage?: string
  requestId?: string
  clientIp?: string
  createdAt: string
  updatedAt?: string
}

export interface ResourceYamlHistoryListResponse {
  items: ResourceYamlHistory[]
  total: number
  page: number
  pageSize: number
}

const buildResourceYamlParams = (target: ResourceYamlTarget, extra?: Record<string, any>) => ({
  clusterId: target.clusterId,
  apiGroup: target.apiGroup || '',
  apiVersion: target.apiVersion,
  version: target.version,
  resource: target.resource,
  kind: target.kind,
  name: target.name,
  namespace: target.namespace || '',
  namespaced: target.namespaced,
  uid: target.uid || '',
  resourceVersion: target.resourceVersion || '',
  ...extra
})

export function getResourceYAML(target: ResourceYamlTarget) {
  return request<ResourceYamlResponse>({
    url: '/api/v1/plugins/kubernetes/resources/yaml',
    method: 'get',
    params: buildResourceYamlParams(target)
  })
}

export function dryRunResourceYAML(data: ResourceYamlRequest) {
  return request<ResourceYamlDryRunResponse>({
    url: '/api/v1/plugins/kubernetes/resources/yaml/dry-run',
    method: 'post',
    data
  })
}

export function updateResourceYAML(data: ResourceYamlRequest) {
  return request<ResourceYamlResponse>({
    url: '/api/v1/plugins/kubernetes/resources/yaml',
    method: 'put',
    data
  })
}

export function listResourceYAMLHistory(target: ResourceYamlTarget, page = 1, pageSize = 20) {
  return request<ResourceYamlHistoryListResponse>({
    url: '/api/v1/plugins/kubernetes/resources/yaml/history',
    method: 'get',
    params: buildResourceYamlParams(target, { page, pageSize })
  })
}

export function getResourceYAMLHistory(target: ResourceYamlTarget, historyId: number) {
  return request<ResourceYamlHistory>({
    url: `/api/v1/plugins/kubernetes/resources/yaml/history/${historyId}`,
    method: 'get',
    params: buildResourceYamlParams(target)
  })
}

export function rollbackResourceYAML(target: ResourceYamlTarget, historyId: number, resourceVersion?: string) {
  return request<ResourceYamlResponse>({
    url: '/api/v1/plugins/kubernetes/resources/yaml/rollback',
    method: 'post',
    data: {
      target,
      historyId,
      resourceVersion: resourceVersion || target.resourceVersion || ''
    }
  })
}

export interface Cluster {
  id: number
  name: string
  alias: string
  apiEndpoint: string
  version: string
  status: number
  nodeCount: number    // 节点数量（缓存）
  podCount: number     // Pod数量（缓存）
  statusSyncedAt: string | null  // 状态最后同步时间
  region: string
  provider: string
  description: string
  createdAt: string
  updatedAt: string
}

export interface CreateClusterParams {
  name: string
  alias?: string
  apiEndpoint: string
  kubeConfig: string
  region?: string
  provider?: string
  description?: string
}

export interface UpdateClusterParams {
  name?: string
  alias?: string
  apiEndpoint?: string
  kubeConfig?: string
  region?: string
  provider?: string
  description?: string
}

/**
 * 获取集群列表
 */
export function getClusterList(options?: { skipErrorMessage?: boolean; signal?: AbortSignal }) {
  return request<Cluster[]>({
    url: '/api/v1/plugins/kubernetes/clusters',
    method: 'get',
    ...options
  })
}

/**
 * 获取集群详情
 */
export function getClusterDetail(id: number) {
  return request<Cluster>({
    url: `/api/v1/plugins/kubernetes/clusters/${id}`,
    method: 'get'
  })
}

/**
 * 创建集群
 */
export function createCluster(data: CreateClusterParams) {
  return request<Cluster>({
    url: '/api/v1/plugins/kubernetes/clusters',
    method: 'post',
    data
  })
}

/**
 * 更新集群
 */
export function updateCluster(id: number, data: UpdateClusterParams) {
  return request<Cluster>({
    url: `/api/v1/plugins/kubernetes/clusters/${id}`,
    method: 'put',
    data
  })
}

/**
 * 删除集群
 */
export function deleteCluster(id: number) {
  return request({
    url: `/api/v1/plugins/kubernetes/clusters/${id}`,
    method: 'delete'
  })
}

/**
 * 测试集群连接
 */
export function testClusterConnection(id: number) {
  return request<{
    status: string
    version: string
  }>({
    url: `/api/v1/plugins/kubernetes/clusters/${id}/test`,
    method: 'post'
  })
}

/**
 * 获取集群凭证（解密后的 KubeConfig）
 */
export function getClusterConfig(id: number) {
  return request<string>({
    url: `/api/v1/plugins/kubernetes/clusters/${id}/config`,
    method: 'get'
  })
}

// ==================== Kubernetes 资源类型定义 ====================

export interface NodeInfo {
  name: string
  uid?: string
  resourceVersion?: string
  status: string
  roles: string
  age: string
  version: string
  internalIP: string
  externalIP?: string
  osImage: string
  kernelVersion: string
  containerRuntime: string
  labels: Record<string, string>
  annotations: Record<string, string>
  cpuCapacity: string
  memoryCapacity: string
  cpuAllocatableMilli?: number
  memoryAllocatableBytes?: number
  cpuUsed: number
  memoryUsed: number
  podCount: number
  cpuMetricsAvailable?: boolean
  memoryMetricsAvailable?: boolean
  podCountAvailable?: boolean
  podCapacity: number
  schedulable: boolean
  taintCount: number
  taints?: TaintInfo[]
  podCIDR?: string
  providerID?: string
  conditions?: NodeCondition[]
}

export interface NodeCondition {
  type: string
  status: string
  lastHeartbeatTime: string
  lastTransitionTime: string
  reason: string
  message: string
}

export interface TaintInfo {
  key: string
  value: string
  effect: string
}

export interface NamespaceInfo {
  name: string
  status: string
  age: string
  labels: Record<string, string>
}

export interface PodInfo {
  uid?: string
  phase?: string
  ownerKind?: string
  workload?: {
    ref?: import('./resourceExplorer').ResourceRef
    status: 'ready' | 'standalone' | 'static' | 'unsupported' | 'unavailable'
    message?: string
  }
  hasLocalData?: boolean
  terminating?: boolean
  evictionBlockedReason?: string
  cpuRequestMilli?: number
  cpuLimitMilli?: number
  memoryRequestBytes?: number
  memoryLimitBytes?: number
  cpuUnbounded?: boolean
  memoryUnbounded?: boolean
  name: string
  namespace: string
  ready: string
  status: string
  restarts: number
  age: string
  ip: string
  node: string
  labels: Record<string, string>
}

export interface DeploymentInfo {
  name: string
  namespace: string
  ready: string
  upToDate: number
  available: number
  age: string
  replicas: number
  selector: Record<string, string>
  labels: Record<string, string>
}

export interface ClusterStats {
  nodeCount: number
  workloadCount: number
  podCount: number
  cpuUsage: number
  memoryUsage: number
  cpuCapacity: number
  memoryCapacity: number
  cpuAllocatable: number
  memoryAllocatable: number
  cpuUsed: number
  memoryUsed: number
  cpuMetricsAvailable?: boolean
  memoryMetricsAvailable?: boolean
  podCountAvailable?: boolean
  workloadCountAvailable?: boolean
}

export interface ClusterNetworkInfo {
  serviceCIDR: string
  podCIDR: string
  apiServerAddress: string
  networkPlugin: string
  proxyMode: string
  dnsService: string
}

export interface ComponentInfo {
  name: string
  version: string
  status: string
}

export interface RuntimeInfo {
  containerRuntime: string
  version: string
}

export interface StorageInfo {
  name: string
  provisioner: string
  reclaimPolicy: string
}

export interface EventInfo {
  type: string          // 事件类型: Normal, Warning
  reason: string        // 原因
  message: string       // 消息
  source: string        // 来源
  count: number         // 次数
  firstTimestamp: string
  lastTimestamp: string // 最后发生时间
  involvedObject: {
    kind: string
    name: string
    namespace?: string
  }
}

export interface KubernetesAddonCapabilities {
  realtime: boolean
  history: boolean
  targets: boolean
  grafana: boolean
  logging?: boolean
  query?: boolean
  contextQuery?: boolean
  rawLogQL?: boolean
  workloadFallback?: boolean
  hasNamespaceLabel?: boolean
  hasPodLabel?: boolean
  hasContainerLabel?: boolean
  hasWorkloadLabel?: boolean
  hasWorkloadKindLabel?: boolean
  hasLevelLabel?: boolean
}

export interface KubernetesAddon {
  key: string
  name: string
  category?: string
  route?: string
  status: string
  mode: string
  namespace?: string
  version?: string
  lastDetectedAt?: string
  summary: {
    metricsApi?: string
    prometheus?: string
    grafana?: string
    kubeStateMetrics?: string
    alerts?: string
    health?: string
    gatewayApi?: string
    provider?: string
    logicalUrl?: string
    loki?: string
    collector?: string
    retention?: string
    lastError?: string
    queryMode?: string
    managedByOpsHub?: boolean
    targetsUp?: number
    targetsTotal?: number
    ingresses?: number
    gateways?: number
    diagnostics?: number
  }
  capabilities: KubernetesAddonCapabilities
  dependsOn?: string[]
  actions?: Record<string, boolean>
  featureFlags?: {
    addons: boolean
    metricsApi: boolean
    metricsServerInstall?: boolean
    prometheus: string
    managedInstall: boolean
    grafana: boolean
  }
}

export interface KubernetesAddonsResponse {
  addons: KubernetesAddon[]
  featureFlags?: Record<string, any>
}

export interface TrafficGatewayListQuery {
  page?: number
  pageSize?: number
  namespace?: string
  keyword?: string
  health?: string
  riskLevel?: string
  controllerType?: string
  exposure?: string
  compatibility?: string
  sortBy?: string
  sortOrder?: string
  scanId?: string
  severity?: string
  category?: string
  ruleId?: string
  actionState?: string
}

export interface TrafficGatewayListResponse<T> {
  scanId: string
  snapshotTime: string
  total: number
  page: number
  pageSize: number
  items: T[]
}

export interface TrafficGatewayEvidence {
  resource: string
  message: string
}

export interface TrafficGatewayScan {
  scanId: string
  startedAt: string
  finishedAt: string
  durationMs: number
  status: string
  partial: boolean
  resourceCounts: Record<string, number>
  riskCounts: Record<string, number>
  newIssues: number
  resolvedIssues: number
  permissionWarnings: TrafficGatewayEvidence[]
}

export interface TrafficGatewayDiscovery {
  installed: boolean
  preferredVersion: string
  availableResources: string[]
  unavailableResources: string[]
  message?: string
}

export interface TrafficGatewayMetrics {
  ingressCount: number
  ingressClassCount: number
  gatewayClassCount: number
  gatewayCount: number
  httpRouteCount: number
  referenceGrantCount: number
  controllerCount: number
  publicEntryCount: number
  tlsRiskCount: number
  backendRiskCount: number
  ingressNginxRiskCount: number
  diagnosticCount: number
  p0ShouldDiagnosticCount?: number
  bestEffortControllerCount?: number
  acknowledgedRiskCount?: number
  ignoredRiskCount?: number
  expiringIgnoredCount?: number
  logLinkMatchedCount?: number
  logLinkUnmatchedCount?: number
  integrationIssueCount?: number
}

export interface TrafficGatewayCapabilities {
  supportsIngress: boolean
  supportsGatewayAPI: boolean
  supportsGatewayClass: boolean
  supportsHTTPRoute: boolean
  supportsManagedInstall: boolean
  suitableForExistingIngress: string
  suitableForNewGatewayAPI: string
}

export interface TrafficGatewayController {
  controllerType?: string
  controllerName?: string
  type: string
  category: string
  adapter: string
  name: string
  namespace?: string
  workloadRef?: { kind: string; namespace?: string; name: string }
  serviceRefs?: Array<{
    namespace: string
    name: string
    type: string
    addresses: string[]
    exposure: TrafficGatewayExposure
  }>
  workloadKind?: string
  workloadName?: string
  serviceName?: string
  serviceType?: string
  addresses: string[]
  exposure?: TrafficGatewayExposure
  version?: string
  ingressClasses: string[]
  gatewayClasses: string[]
  supportedApis: string[]
  managedResources: Array<{ kind: string; count: number }>
  capabilities: TrafficGatewayCapabilities
  ingressCount: number
  gatewayCount: number
  health: string
  riskLevel: string
  riskReasons: string[]
  confidence: string
  inference: boolean
  recognitionMode?: string
  evidence: string[]
  managedBy?: string
  logs?: {
    nginxSourceId: number
    enabled: boolean
    health: string
  }
}

export interface TrafficGatewayExposure {
  level: string
  confidence: string
  evidence: string[]
}

export interface TrafficGatewayCompatibility {
  level: string
  controller?: string
  reasons: string[]
  risks?: TrafficGatewayAnnotationRisk[]
}

export interface TrafficGatewayAnnotationRisk {
  type: string
  level: string
  controller: string
  annotation: string
  message: string
  evidence: string[]
}

export interface TrafficGatewayIngress {
  namespace: string
  name: string
  hosts: string[]
  paths: Array<{
    host: string
    path: string
    pathType: string
    service?: string
    port?: { type: string; value: string | number }
    backendType: string
    backendHealth: string
    endpointReady: number
    resource?: Record<string, any>
  }>
  defaultBackend?: Record<string, any>
  ingressClass: string
  ingressClassStatus?: string
  controller: {
    type: string
    name: string
    riskLevel: string
    confidence: string
    inference: boolean
    evidence: string[]
  }
  effectiveController?: {
    type: string
    name: string
    riskLevel: string
    confidence: string
    inference: boolean
    evidence: string[]
  }
  addresses: string[]
  exposure: TrafficGatewayExposure
  tls: Array<{
    hosts: string[]
    secretName: string
    status: string
    checkStatus?: string
    notBefore?: string
    notAfter?: string
    subject?: string
    issuer?: string
    dnsNames?: string[]
    ipAddresses?: string[]
    matchedHosts?: string[]
    unmatchedHosts?: string[]
    sanMatched?: string
    permission?: string
    remainingDays?: number
  }>
  tlsStatus?: string
  duplicateRouteStatus?: string
  health: string
  riskLevel: string
  compatibility: TrafficGatewayCompatibility
  annotationRisks?: TrafficGatewayAnnotationRisk[]
  riskReasons: string[]
  age?: string
}

export interface TrafficGatewayAPIResource {
  kind: string
  namespace?: string
  name: string
  apiVersion: string
  health: string
  riskLevel: string
  controller?: string
  hosts?: string[]
  addresses?: string[]
  exposure?: TrafficGatewayExposure
  parents?: Array<Record<string, any>>
  conditions?: Array<{ type: string; status: string; reason?: string; message?: string }>
  listeners?: Array<Record<string, any>>
  gatewayClass?: string
  parentRefs?: Array<Record<string, any>>
  rules?: Array<{
    hostnames?: string[]
    matches?: Array<Record<string, any>>
    backendRefs?: Array<{ kind?: string; namespace?: string; name: string; port?: { type: string; value: string | number }; weight?: number }>
  }>
  tlsSecrets?: Array<{ kind: string; namespace?: string; name: string }>
}

export interface TrafficGatewayConflictGroup {
  type: string
  host?: string
  path?: string
  pathType?: string
  controller?: string
  resources: string[]
  evidence?: string[]
}

export interface TrafficGatewayDiagnostic {
  id: string
  scanId: string
  ruleId: string
  ruleVersion: string
  fingerprint: string
  severity: string
  category: string
  title: string
  message: string
  impact: string
  recommendation: string
  affectedResources: Array<{ kind: string; namespace?: string; name: string }>
  evidence: string[]
  canAutoFix: boolean
  ignored: boolean
  acceptedRisk: boolean
  namespace?: string
  controllerType?: string
  exposure?: string
  health?: string
  actionId?: number
  actionState?: 'active' | 'acknowledged' | 'ignored' | 'expired'
  actionReason?: string
  actionOwner?: string
  actionExpiresAt?: string
  conflictGroup?: TrafficGatewayConflictGroup
}

export interface TrafficGatewayDiagnosticAction {
  id: number
  clusterId: number
  fingerprint: string
  ruleId: string
  resourceRef: Array<{ kind: string; namespace?: string; name: string }>
  action: 'acknowledged' | 'ignored'
  actionState: 'active' | 'acknowledged' | 'ignored' | 'expired'
  reason: string
  owner: string
  createdAt: string
  expiresAt: string
  updatedAt: string
}

export interface TrafficGatewayDiagnosticActionRequest {
  fingerprint: string
  ruleId: string
  resourceRef: Array<{ kind: string; namespace?: string; name: string }>
  action: 'acknowledged' | 'ignored'
  reason: string
  expiresAt: string
}

export interface TrafficGatewayObservability {
  nginxSourceId?: number
  logsEnabled: boolean
  health: string
  matchStatus: string
  confidence: string
  lastCollectAt?: string
  route: string
  message?: string
}

export interface TrafficGatewayPluginResourceSummary {
  kind: string
  group: string
  version: string
  namespaced: boolean
  count: number
  namespaces: string[]
  pluginNames?: string[]
  usesSecretRef: boolean
  usesConfigFrom: boolean
}

export interface TrafficGatewayPluginAnnotationRef {
  kind: string
  namespace?: string
  name: string
  annotation: string
  plugins: string[]
}

export interface TrafficGatewayPluginControllerSummary {
  available: boolean
  resources: TrafficGatewayPluginResourceSummary[]
  annotations: TrafficGatewayPluginAnnotationRef[]
  totalResources: number
}

export interface TrafficGatewayAPIGatewayPlugins {
  kong: TrafficGatewayPluginControllerSummary
  apisix: TrafficGatewayPluginControllerSummary
  totalResources: number
  warnings: string[]
}

export interface TrafficGatewayLogLinksSummary {
  status: string
  matched: number
  partialMatched: number
  multipleCandidates: number
  notConfigured: number
  lowConfidence: number
  message?: string
}

export interface TrafficGatewayLogLinkSource {
  sourceId: string
  sourceType: string
  parser: string
  controllerType: string
  namespace?: string
  workload?: string
  ingressName?: string
  evidence: string[]
  jumpUrl: string
}

export interface TrafficGatewayLogLinkResponse {
  scanId?: string
  snapshotTime?: string
  resourceRef?: { kind: string; namespace?: string; name: string }
  host?: string
  status: string
  confidence: string
  matchedSources: TrafficGatewayLogLinkSource[]
  candidates: TrafficGatewayLogLinkSource[]
  warnings: string[]
  summary?: TrafficGatewayLogLinksSummary
}

export interface TrafficGatewayTopologyNode {
  id: string
  kind: string
  namespace?: string
  name: string
  title: string
  health: string
  riskLevel: string
  exposure?: TrafficGatewayExposure
  metadata?: Record<string, any>
}

export interface TrafficGatewayTopologyEdge {
  source: string
  target: string
  type: string
  label?: string
}

export interface TrafficGatewayTopologyResponse {
  scanId: string
  snapshotTime: string
  root: { kind: string; namespace?: string; name: string }
  nodes: TrafficGatewayTopologyNode[]
  edges: TrafficGatewayTopologyEdge[]
  diagnostics: TrafficGatewayDiagnostic[]
  degradedPermissions: TrafficGatewayEvidence[]
}

export interface TrafficGatewayCertificateLink {
  tlsSecret: { kind: string; namespace?: string; name: string }
  certificate: { kind: string; namespace?: string; name: string }
  issuerRef: { kind: string; namespace?: string; name: string }
  ready: boolean
  notAfter?: string
  renewalTime?: string
}

export interface TrafficGatewayCertManagerSummary {
  available: boolean
  version: string
  certificates: { total: number; ready: number; notReady: number; expiringSoon: number }
  issuers: Record<string, number>
  linkedTlsSecrets: number
  unlinkedTlsSecrets: number
  links?: TrafficGatewayCertificateLink[]
  diagnostics: TrafficGatewayDiagnostic[]
  permissionWarnings?: TrafficGatewayEvidence[]
}

export interface TrafficGatewayExternalDNSSummary {
  available: boolean
  instances: Array<{ namespace: string; name: string; provider: string; sources: string[]; confidence: string; evidence: string[] }>
  supportsIngress: boolean
  supportsGatewayApi: boolean
  linkedHosts: number
  unmanagedHosts: number
  diagnostics: TrafficGatewayDiagnostic[]
}

export interface TrafficGatewayMetricResourceSummary {
  controllerType: string
  namespace: string
  name: string
  metricsStatus: string
  confidence: string
  serviceMonitor?: string
  podMonitor?: string
  metricsPort?: string
  jumpUrl?: string
}

export interface TrafficGatewayMetricsIntegration {
  available: boolean
  operatorDetected: boolean
  serviceMonitors: number
  podMonitors: number
  matchedControllers: number
  unmatchedControllers: number
  resources: TrafficGatewayMetricResourceSummary[]
  diagnostics: TrafficGatewayDiagnostic[]
}

export interface TrafficGatewayEnvoySummary {
  controllers: Array<{
    controllerType: string
    controlPlane: Record<string, any>
    dataPlane: Record<string, any>
    resources: Record<string, number>
  }>
  diagnostics: TrafficGatewayDiagnostic[]
}

export interface TrafficGatewayIntegrations {
  certManager: TrafficGatewayCertManagerSummary
  externalDns: TrafficGatewayExternalDNSSummary
  metrics: TrafficGatewayMetricsIntegration
  apiGateway: TrafficGatewayAPIGatewayPlugins
  envoy: TrafficGatewayEnvoySummary
}

export interface TrafficGatewayCloudLBInferenceSummary {
  internalAnnotationCount: number
  unknownExposureCount: number
  publicInferenceCount: number
  privateInferenceCount: number
  mixedInferenceCount: number
}

export interface TrafficGatewayActionSummary {
  activeCount: number
  acknowledgedCount: number
  ignoredCount: number
  expiredCount: number
  expiringSoonCount: number
}

export interface TrafficGatewayControllerMatrixRow {
  controller: string
  type: string
  recognitionMode: string
  confidence: string
  supportsIngress: boolean
  supportsGatewayApi: boolean
  supportsApiGatewayPlugins: boolean
  supportsMetrics: boolean
  supportsAccessLogs: boolean
  suitableForExistingIngressGovernance: string
  suitableForNewGatewayApiEntry: string
  managedInstallAvailable: boolean
  risk: string
  evidence: string[]
}

export interface TrafficGatewayGatewayRecommendation {
  status: string
  level: string
  title: string
  message: string
  reasons: string[]
  canUseIngress: boolean
  preferGatewayApi: boolean
}

export interface TrafficGatewayOverview {
  clusterId: number
  scanId: string
  snapshotTime: string
  status: string
  mode: string
  gatewayApiAvailable: boolean
  gatewayApiDiscovery: TrafficGatewayDiscovery
  metrics: TrafficGatewayMetrics
  riskSummary: Record<string, number>
  lastScan: TrafficGatewayScan
  controllers: TrafficGatewayController[]
  ingresses: TrafficGatewayIngress[]
  gatewayApiResources: TrafficGatewayAPIResource[]
  diagnostics: TrafficGatewayDiagnostic[]
  observability: TrafficGatewayObservability
  apiGatewayPlugins?: TrafficGatewayAPIGatewayPlugins
  annotationRiskSummary?: Record<string, number>
  cloudLBInferenceSummary?: TrafficGatewayCloudLBInferenceSummary
  actionSummary?: TrafficGatewayActionSummary
  controllerMatrix?: TrafficGatewayControllerMatrixRow[]
  gatewayRecommendation?: TrafficGatewayGatewayRecommendation
  logLinksSummary?: TrafficGatewayLogLinksSummary
  integrations?: TrafficGatewayIntegrations
  permissionWarnings: TrafficGatewayEvidence[]
}

export interface TrafficGatewayManagedChart {
  repo: string
  name: string
  version: string
}

export interface TrafficGatewayManagedFeatures {
  gatewayApiProvider: boolean
  ingressProvider: boolean
  metrics: boolean
  accessLog: boolean
  dashboard: boolean
}

export interface TrafficGatewayManagedController {
  id?: number
  controllerType: string
  installMode: string
  namespace: string
  releaseName: string
  chart: TrafficGatewayManagedChart
  features: TrafficGatewayManagedFeatures
  managedByOpsHub: boolean
  status: string
  health: string
  gatewayClass?: string
  ingressClass?: string
  serviceRef?: string
  lastTaskId?: string
  installedBy?: number
  createdAt?: string
  updatedAt?: string
}

export interface TrafficGatewayManagedInstaller {
  controllerType: string
  name: string
  chart: TrafficGatewayManagedChart
  defaultMode: string
  modes: string[]
  description: string
  warnings?: string[]
  planEnabled: boolean
  dryRunEnabled: boolean
  installEnabled: boolean
  uninstallEnabled: boolean
  adapter: string
  disabledReason?: string
  supportedModes: string[]
  notes?: string[]
}

export interface TrafficGatewayManagedCapabilities {
  permissions: string[]
  installers: TrafficGatewayManagedInstaller[]
  gatewayApi: {
    defaultVersion: string
    strategies: string[]
  }
}

export interface TrafficGatewayManagedRequest {
  controllerType: string
  installMode?: string
  namespace?: string
  releaseName?: string
  serviceType?: string
  serviceAnnotations?: Record<string, string>
  gatewayApiCrdStrategy?: 'UseExisting' | 'InstallStandard' | 'Skip'
  createGatewayClass?: boolean
  gatewayClassName?: string
  createDefaultGateway?: boolean
  gatewayNamespace?: string
  gatewayName?: string
  gatewayTlsSecret?: string
  ingressClassName?: string
  ingressClassDefault?: boolean
  metrics?: boolean
  accessLog?: boolean
  dashboard?: boolean
  resources?: Record<string, any>
  nodeSelector?: Record<string, string>
  tolerations?: Array<Record<string, any>>
  affinity?: Record<string, any>
  idempotencyKey?: string
  confirmText?: string
}

export interface TrafficGatewayManagedPreflightCheck {
  id: string
  severity: string
  blocking: boolean
  message: string
  evidence?: string[]
}

export interface TrafficGatewayManagedPreflight {
  result: string
  checks: TrafficGatewayManagedPreflightCheck[]
  permissions: Record<string, boolean>
  generatedAt: string
}

export interface TrafficGatewayManagedResourcePlan {
  kind: string
  namespace?: string
  name: string
  action: string
  managed: boolean
  message?: string
}

export interface TrafficGatewayManagedPlan {
  planId: string
  controllerType: string
  mode: string
  namespace: string
  releaseName: string
  chart: TrafficGatewayManagedChart
  steps: Array<{ order: number; action: string; target: string }>
  warnings: string[]
  valuesYaml: string
  manifestsPreview: string
  resources: TrafficGatewayManagedResourcePlan[]
  features: TrafficGatewayManagedFeatures
  generatedAt: string
}

export interface TrafficGatewayManagedDryRun {
  planId: string
  result: string
  resources: TrafficGatewayManagedResourcePlan[]
  warnings?: string[]
  permissionErrors: string[]
  conflicts: string[]
  manifestsPreview: string
  generatedAt: string
}

export interface MonitoringDetectResult {
  clusterId: number
  metricsApi: {
    available: boolean
    message?: string
    reason?: string
  }
  prometheus: {
    available: boolean
    status?: string
    reason?: string
    message?: string
    operator?: PrometheusOperatorStatus
    candidates?: PrometheusCandidateStatus[]
    best?: PrometheusCandidateStatus
  }
  mode: string
  capabilities: KubernetesAddonCapabilities
  checks?: Array<{
    key: string
    name: string
    status: string
    message: string
  }>
  recommendation?: {
    mode: string
    reason: string
  }
}

export interface PrometheusOperatorStatus {
  available: boolean
  crdExists: boolean
  prometheusCRs: number
  serviceMonitors: number
  podMonitors: number
  prometheusRules: number
  alertmanagers: number
  unsupported?: boolean
  forbiddenResources?: string[]
  message?: string
}

export interface PrometheusCandidateStatus {
  name: string
  namespace: string
  service: string
  port: number
  portName?: string
  logicalUrl: string
  externalUrl?: string
  hostHeader?: string
  insecureSkipTls?: boolean
  type: string
  source: string
  recommendedAccessMode: string
  availableAccessModes: string[]
  available: boolean
  status: string
  score: number
  endpointCount: number
  capabilities: {
    ready: boolean
    buildInfo: boolean
    targets: boolean
    nodeMetrics: boolean
    podMetrics: boolean
    workloadMetrics: boolean
    kubeStateMetrics: boolean
    storageMetrics?: boolean
  }
  targets: {
    available: boolean
    total: number
    up: number
    down: number
  }
  checks: Array<{
    key: string
    name: string
    status: string
    message?: string
    errorCode?: string
    failureCategory?: string
    recommendedActions?: string[]
  }>
  missingMetrics?: string[]
  errorCode?: string
  failureCategory?: string
  recommendedActions?: string[]
  message?: string
  detectedAt: string
}

export interface MetricsAPIAddonStatus {
  status: string
  available: boolean
  managedByOpsHub: boolean
  provider: {
    namespace?: string
    service?: string
    port?: number
    logical?: string
  }
  apiService: {
    exists: boolean
    available: boolean
    reason?: string
    message?: string
    createdAt?: string
  }
  service: {
    exists: boolean
    endpointCount: number
    reason?: string
  }
  deployment: {
    exists: boolean
    readyReplicas: number
    availableReplicas: number
    replicas: number
    image?: string
  }
  pods: Array<{
    name: string
    phase: string
    ready: boolean
    nodeName?: string
    createdAt?: string
  }>
  metricsQuery: {
    available: boolean
    reason?: string
    message?: string
  }
  conflict: {
    exists: boolean
    requiresTakeover: boolean
    message?: string
  }
  actions?: {
    install: boolean
    repair: boolean
    adopt: boolean
    uninstall: boolean
  }
  capabilities: KubernetesAddonCapabilities
  recommendedAction: string
  recommendedImage: string
  imageSources: MetricsServerImageSource[]
  featureFlags: Record<string, any>
  lastDetectedAt: string
  diagnostics: Array<{
    key: string
    name: string
    status: string
    message?: string
  }>
}

export interface MetricsServerImageSource {
  key: string
  name: string
  image: string
  recommended?: boolean
}

export interface MetricsServerInstallParams {
  imageSource: 'official' | 'china' | 'custom'
  image?: string
  version?: string
  namespace?: string
  kubeletInsecureTls?: boolean
  metricResolution?: string
  kubeletPreferredAddressTypes?: string
  takeoverExistingApiService?: boolean
  takeoverConfirmed?: boolean
  idempotencyKey?: string
}

export interface MetricsServerAdoptParams {
  confirmText: string
  idempotencyKey?: string
}

export interface MetricsServerPreview {
  image: string
  imageSource: string
  version: string
  namespace: string
  yaml: string
  warnings: string[]
  resources: Array<{
    kind: string
    namespace?: string
    name: string
    action: string
  }>
  status: MetricsAPIAddonStatus
  generatedAt: string
}

export interface KubeStateMetricsStatus {
  status: string
  available: boolean
  managedByOpsHub: boolean
  namespace: string
  deployment: {
    exists: boolean
    readyReplicas: number
    availableReplicas: number
    replicas: number
    image?: string
  }
  service: {
    exists: boolean
    endpointCount: number
    reason?: string
  }
  serviceMonitor: {
    supported: boolean
    exists: boolean
    managedByOpsHub: boolean
    selectorLabels?: Record<string, string>
    message?: string
  }
  pods: Array<{
    name: string
    phase: string
    ready: boolean
    nodeName?: string
    createdAt?: string
  }>
  metrics: {
    nodeInfoAvailable: boolean
    podInfoAvailable: boolean
    message?: string
  }
  actions?: {
    install: boolean
    repair: boolean
    uninstall: boolean
  }
  recommendedAction: string
  recommendedImage: string
  imageSources: MetricsServerImageSource[]
  diagnostics: Array<{
    key: string
    name: string
    status: string
    message?: string
  }>
  lastDetectedAt: string
}

export interface KubeStateMetricsInstallParams {
  imageSource: 'official' | 'china' | 'custom'
  image?: string
  version?: string
  namespace?: string
  replicas?: number
  scrapeInterval?: string
  createServiceMonitor?: boolean
  idempotencyKey?: string
}

export interface KubeStateMetricsPreview {
  image: string
  imageSource: string
  version: string
  namespace: string
  yaml: string
  warnings: string[]
  resources: Array<{
    kind: string
    namespace?: string
    name: string
    action: string
  }>
  status: KubeStateMetricsStatus
  generatedAt: string
}

export interface ManagedMonitoringStatus {
  status: string
  available: boolean
  managedByOpsHub: boolean
  namespace: string
  prometheus: {
    exists: boolean
    readyReplicas: number
    replicas: number
    image?: string
    serviceExists: boolean
    endpointCount: number
    configMapExists: boolean
    storageType?: string
    managedByOpsHub: boolean
  }
  nodeExporter: {
    exists: boolean
    desiredNumber: number
    readyNumber: number
    availableNumber: number
    image?: string
    serviceExists: boolean
    endpointCount: number
    managedByOpsHub: boolean
  }
  kubeStateMetrics: KubeStateMetricsStatus
  metrics: {
    prometheusReady: boolean
    nodeExporterCpu: boolean
    nodeExporterMemory: boolean
    kubeNodeInfo: boolean
    kubePodInfo: boolean
    containerCpu: boolean
    message?: string
  }
  actions?: {
    install: boolean
    repair: boolean
  }
  recommendedAction: string
  imageSources: {
    prometheus: MetricsServerImageSource[]
    nodeExporter: MetricsServerImageSource[]
    kubeStateMetrics: MetricsServerImageSource[]
  }
  diagnostics: Array<{
    key: string
    name: string
    status: string
    message?: string
  }>
  warnings?: string[]
  lastDetectedAt: string
}

export interface ManagedMonitoringInstallParams {
  imageSource: 'official' | 'china' | 'custom'
  prometheusImage?: string
  prometheusVersion?: string
  nodeExporterImage?: string
  nodeExporterVersion?: string
  kubeStateMetricsImage?: string
  kubeStateMetricsVersion?: string
  namespace?: string
  prometheusReplicas?: number
  retention?: string
  scrapeInterval?: string
  storageType?: 'emptyDir' | 'pvc'
  storageSize?: string
  switchBinding?: boolean
  idempotencyKey?: string
}

export interface ManagedMonitoringPreview {
  namespace: string
  yaml: string
  warnings: string[]
  resources: Array<{
    kind: string
    namespace?: string
    name: string
    action: string
  }>
  status: ManagedMonitoringStatus
  generatedAt: string
}

export interface ManagedMonitoringLifecycleResource {
  kind: string
  namespace?: string
  name: string
  component: string
  expected: boolean
  exists: boolean
  managedByOpsHub: boolean
  uid?: string
  driftStatus: string
  message?: string
  actionOnUninstall: string
}

export interface ManagedMonitoringDriftSummary {
  clean: number
  modified: number
  missing: number
  unmanaged: number
  unknown: number
}

export interface ManagedMonitoringLifecycle {
  namespace: string
  status: string
  summary: ManagedMonitoringDriftSummary
  resources: ManagedMonitoringLifecycleResource[]
  message?: string
  generatedAt: string
}

export interface ManagedMonitoringUninstallPreview {
  namespace: string
  deleteResources: ManagedMonitoringLifecycleResource[]
  keepResources: ManagedMonitoringLifecycleResource[]
  warnings: string[]
  confirmText: string
  generatedAt: string
}

export interface PrometheusBindingConfig {
  scope?: '' | 'dedicated' | 'shared'
  clusterLabel?: string
  clusterValue?: string
  bound: boolean
  accessMode: string
  namespace: string
  serviceName: string
  servicePort: number
  portName?: string
  logicalUrl: string
  externalUrl?: string
  hostHeader?: string
  insecureSkipTls?: boolean
  type?: string
  source?: string
  labelMapping?: Record<string, string>
  boundBy?: number
  boundAt?: string
  lastTestedAt?: string
}

export interface PrometheusBindingStatus {
  bound: boolean
  status: string
  binding?: PrometheusBindingConfig
  probe?: PrometheusCandidateStatus
  capabilities: KubernetesAddonCapabilities
  message?: string
  updatedAt: string
}

export interface PrometheusBindParams {
  scope?: '' | 'dedicated' | 'shared'
  clusterLabel?: string
  clusterValue?: string
  accessMode: 'kube_api_proxy' | 'direct_external' | 'ingress_http'
  namespace?: string
  serviceName?: string
  servicePort?: number
  portName?: string
  logicalUrl: string
  externalUrl?: string
  hostHeader?: string
  insecureSkipTls?: boolean
  type?: string
  source?: string
  labelMapping?: Record<string, string>
  candidate?: PrometheusCandidateStatus
}

export interface GrafanaDatasourceConfig {
  uid: string
  name?: string
  type?: string
  url?: string
  status?: string
}

export interface GrafanaDashboardMapping {
  uid: string
  slug: string
  variables: Record<string, string>
}

export interface GrafanaDashboardImportState {
  key: string
  uid: string
  slug?: string
  title?: string
  version?: string
  hash?: string
  status: string
  message?: string
  lastImportedAt?: string
  lastCheckedAt?: string
}

export interface GrafanaHealthStatus {
  status: string
  reachable: boolean
  authRequired: boolean
  httpStatus?: number
  version?: string
  message?: string
  testedAt?: string
}

export interface GrafanaAddonConfig {
  bound: boolean
  accessMode: 'external_link' | 'direct_external' | 'kube_api_proxy'
  openMode: 'external_link' | 'backend_proxy'
  externalUrl: string
  namespace?: string
  serviceName?: string
  servicePort?: number
  servicePath?: string
  version?: string
  datasource: GrafanaDatasourceConfig
  dashboardMappings: Record<string, GrafanaDashboardMapping>
  dashboards?: Record<string, GrafanaDashboardImportState>
  health: GrafanaHealthStatus
  lastTestedAt?: string
  updatedAt?: string
}

export interface GrafanaCandidate {
  name: string
  namespace: string
  service: string
  port: number
  portName?: string
  logicalUrl: string
  recommendedAccessMode: string
  available: boolean
  status: string
  endpointCount: number
  message?: string
}

export interface GrafanaStatus {
  bound: boolean
  status: string
  config: GrafanaAddonConfig
  health: GrafanaHealthStatus
  capabilities: KubernetesAddonCapabilities
  candidates?: GrafanaCandidate[]
  message?: string
  updatedAt: string
}

export interface GrafanaBindParams {
  accessMode: 'external_link' | 'direct_external' | 'kube_api_proxy'
  openMode: 'external_link' | 'backend_proxy'
  externalUrl: string
  namespace?: string
  serviceName?: string
  servicePort?: number
  servicePath?: string
  datasource: GrafanaDatasourceConfig
  dashboardMappings: Record<string, GrafanaDashboardMapping>
  candidate?: GrafanaCandidate
}

export interface GrafanaDashboardSyncParams {
  apiToken: string
  prometheusUrl?: string
  datasource: GrafanaDatasourceConfig
  overwrite: boolean
}

export interface GrafanaDashboardSyncResponse {
  datasource: GrafanaDatasourceConfig
  dashboards: GrafanaDashboardImportState[]
  status: string
  message?: string
  updatedAt: string
  config: GrafanaAddonConfig
}

export interface GrafanaLinkParams {
  resourceType: 'cluster' | 'node' | 'pod' | 'workload'
  namespace?: string
  kind?: string
  name?: string
  range?: string
}

export interface GrafanaLinkResponse {
  supported: boolean
  resourceType?: string
  openMode?: string
  url?: string
  fallbackUrl?: string
  errorCode?: string
  message?: string
}

export interface LoggingEndpointConfig {
  type: 'external_url' | 'cluster_service'
  url?: string
  namespace?: string
  serviceName?: string
  servicePort?: number
  portName?: string
  scheme?: 'http' | 'https'
  logicalUrl?: string
}

export interface LoggingTenantConfig {
  mode?: string
  headerName?: string
  defaultTenant?: string
}

export interface LoggingQueryLimits {
  maxRangeSeconds: number
  maxLines: number
  timeoutSeconds: number
  maxPods: number
}

export interface LoggingHealthStatus {
  errorCode?: string
  status: string
  ready: boolean
  httpStatus?: number
  message?: string
  lastError?: string
  lastCheckedAt?: string
}

export interface LoggingCapabilities {
  hasNamespaceLabel: boolean
  hasPodLabel: boolean
  hasContainerLabel: boolean
  hasWorkloadLabel: boolean
  hasWorkloadKindLabel: boolean
  hasLevelLabel: boolean
  supportsTail: boolean
  supportsEvents: boolean
  supportsRawLogQL: boolean
  workloadFallback: boolean
}

export interface LoggingDataScope {
  mode: 'dedicated' | 'shared' | ''
  clusterLabel?: string
  clusterValue?: string
}

export interface LoggingAddonConfig {
  dataScope?: LoggingDataScope
  connectionGeneration?: number
  bound: boolean
  provider: string
  mode: string
  endpoint: LoggingEndpointConfig
  tenant?: LoggingTenantConfig
  queryLimits: LoggingQueryLimits
  labelCompatibility?: Record<string, boolean>
  queryMode?: string
  collector: { mode?: string; status: string }
  retention: { mode?: string; status: string }
  grafanaDatasource: { mode?: string; status: string }
  capabilities: LoggingCapabilities
  health: LoggingHealthStatus
  managed?: LoggingManagedConfig
  lastSuccessfulQueryAt?: string
  boundBy?: number
  boundAt?: string
  lastTestedAt?: string
  updatedAt?: string
}

export interface LoggingManagedConfig {
  namespace: string
  storageClassName?: string
  storageSize: string
  retention: string
  lokiImage: string
  alloyImage: string
  lokiVersion: string
  alloyVersion: string
  imagePullPolicy: 'Always' | 'IfNotPresent' | 'Never'
  collectEvents: boolean
  installedBy?: number
  installedAt?: string
  lastWriteProbeAt?: string
  lastWriteProbeStatus?: string
  production?: LoggingProductionPolicy
}

export interface LoggingDiagnostic {
  key: string
  name: string
  status: 'success' | 'warning' | 'error'
  message?: string
}

export interface LoggingStatus {
  readOnlyAccess?: {
    clusterId: number
    configured: boolean
    errorCode?: string
    message: string
    services?: { namespace: string; name: string; port: string }[]
  }
  accessScope?: { canManage: boolean; allNamespaces: boolean; namespaces: string[] }
  key: string
  displayName: string
  bound: boolean
  status: string
  mode: string
  config: LoggingAddonConfig
  health: LoggingHealthStatus
  capabilities: LoggingCapabilities
  diagnostics?: LoggingDiagnostic[]
  message?: string
  updatedAt: string
}

export interface LoggingBindParams {
  dataScope?: LoggingDataScope
  endpoint: LoggingEndpointConfig
  tenant?: LoggingTenantConfig
  queryLimits?: Partial<LoggingQueryLimits>
}

export interface LoggingLabelsResponse {
  labels: string[]
  capabilities: LoggingCapabilities
  labelCompatibility: Record<string, boolean>
  queryMode: string
  warnings?: string[]
}

export interface LoggingFieldFilter {
  source: 'label' | 'json' | 'logfmt'
  field: string
  operator: 'eq' | 'neq'
  value: string
}

export interface LoggingContextQueryParams {
  scope: 'namespace' | 'workload' | 'pod' | 'container'
  namespace: string
  pod?: string
  container?: string
  workloadKind?: string
  workloadName?: string
  pods?: string[]
  containers?: string[]
  workloadNames?: string[]
  level?: string
  keyword?: string
  keywordMode?: 'contains' | 'regex' | 'exclude'
  keywords?: string[]
  keywordMatch?: 'all' | 'any'
  ignoreCase?: boolean
  filters?: LoggingFieldFilter[]
  cursor?: string
  start: string
  end: string
  limit?: number
  direction?: 'forward' | 'backward'
}

export interface LoggingRangeQueryParams {
  query: string
  start: string
  end: string
  limit?: number
  direction?: 'forward' | 'backward'
}

export interface LoggingLogLine {
  timestamp: string
  unixNano: string
  namespace?: string
  workload?: string
  pod?: string
  container?: string
  level?: string
  message: string
  labels?: Record<string, string>
}

export interface LoggingQueryResponse {
  queryId: string
  executedLogQL?: string
  lines: LoggingLogLine[]
  truncated: boolean
  nextCursor?: string
  stats: {
    totalLines: number
    durationMs: number
    bytesProcessed?: number
  }
  warnings?: string[]
}

export interface LoggingHistogramResponse {
  buckets: { start: string; end: string; count: number }[]
  totalLines: number
  intervalMs: number
  warnings?: string[]
}

export interface LoggingContextAroundParams extends LoggingContextQueryParams {
  timestamp: string
  before?: number
  after?: number
}

export interface LoggingExportParams extends LoggingContextQueryParams {
  format?: 'text' | 'json'
}

export type LoggingTailSessionParams = Omit<LoggingContextQueryParams, 'start' | 'end' | 'direction' | 'cursor'>

export interface LoggingTailSessionResponse {
  sessionId: string
  streamUrl: string
  expiresAt: string
  idleTimeoutSeconds: number
  pollIntervalSeconds: number
  warnings?: string[]
}

export interface LoggingShareResponse {
  queryId: string
  shareId: string
  url: string
  expiresAt: string
}

export interface LoggingOwnedShareItem extends LoggingShareResponse {
  scope: string
  namespace: string
  workloadKind?: string
  workloadName?: string
  pod?: string
  container?: string
  pods?: string[]
  containers?: string[]
  workloadNames?: string[]
  startAt?: string
  endAt?: string
  createdAt: string
}

export interface LoggingHistoryItem {
  queryId: string
  shareId?: string
  action: string
  scope: string
  namespace: string
  workloadKind?: string
  workloadName?: string
  pod?: string
  container?: string
  startAt?: string
  endAt?: string
  limit: number
  direction?: string
  rawLogQL: boolean
  resultLines: number
  truncated: boolean
  durationMs: number
  status: string
  errorCode?: string
  request?: Record<string, any>
  createdAt: string
}

export interface LoggingGrafanaDatasourceSyncParams {
  apiToken: string
  lokiUrl?: string
  datasource?: Partial<GrafanaDatasourceConfig>
}

export interface LoggingGrafanaDatasourceSyncResponse {
  supported: boolean
  datasource: GrafanaDatasourceConfig
  status: string
  message?: string
  updatedAt?: string
}

export interface LoggingGrafanaExploreResponse {
  supported: boolean
  url?: string
  openMode?: string
  datasource?: string
  errorCode?: string
  message?: string
  generatedAt?: string
}

export interface LoggingTimelineItem {
  type: 'log' | 'event'
  timestamp: string
  unixNano?: string
  severity?: string
  reason?: string
  message: string
  namespace?: string
  workloadKind?: string
  workloadName?: string
  pod?: string
  container?: string
  source?: string
  count?: number
  labels?: Record<string, string>
  involvedKind?: string
  involvedName?: string
}

export interface LoggingTimelineResponse {
  items: LoggingTimelineItem[]
  logs: number
  events: number
  truncated: boolean
  warnings?: string[]
  stats: {
    totalLines: number
    durationMs: number
    bytesProcessed?: number
  }
}

export type LoggingSavedRelativeRange = '5m' | '15m' | '1h' | '6h' | 'custom'

export interface LoggingSavedQueryItem {
  queryId: string
  name: string
  relativeRange?: LoggingSavedRelativeRange
  scope: string
  namespace: string
  workloadKind?: string
  workloadName?: string
  pod?: string
  container?: string
  context: LoggingContextQueryParams
  createdAt: string
  updatedAt: string
}

export interface LoggingSaveQueryParams {
  name: string
  relativeRange?: LoggingSavedRelativeRange
  queryId?: string
  context?: LoggingContextQueryParams
}

export interface LoggingManagedInstallParams {
  namespace?: string
  storageClassName?: string
  storageSize?: string
  retention?: string
  lokiImage?: string
  alloyImage?: string
  lokiVersion?: string
  alloyVersion?: string
  imagePullPolicy?: 'Always' | 'IfNotPresent' | 'Never'
  collectEvents?: boolean
  idempotencyKey?: string
}

export interface LoggingManagedStatus {
  status: string
  available: boolean
  managedByOpsHub: boolean
  namespace: string
  loki: {
    exists: boolean
    readyReplicas: number
    replicas: number
    image?: string
    serviceExists: boolean
    endpointCount: number
    configMapExists: boolean
    pvcExists: boolean
    managedByOpsHub: boolean
  }
  alloy: {
    exists: boolean
    desiredNumber: number
    readyNumber: number
    availableNumber: number
    image?: string
    configMapExists: boolean
    managedByOpsHub: boolean
  }
  retention: {
    enabled: boolean
    period: string
    message?: string
  }
  actions?: {
    install: boolean
    repair: boolean
    uninstall: boolean
  }
  diagnostics: LoggingDiagnostic[]
  warnings?: string[]
  lastDetectedAt: string
}

export interface LoggingManagedPreview {
  namespace: string
  yaml: string
  warnings: string[]
  resources: Array<{
    kind: string
    namespace?: string
    name: string
    action: string
  }>
  status: LoggingManagedStatus
  generatedAt: string
}

export interface LoggingManagedLifecycleResource {
  kind: string
  namespace?: string
  name: string
  component: string
  expected: boolean
  exists: boolean
  managedByOpsHub: boolean
  uid?: string
  message?: string
  actionOnUninstall: string
}

export interface LoggingManagedUninstallPreview {
  namespace: string
  deleteResources: LoggingManagedLifecycleResource[]
  keepResources: LoggingManagedLifecycleResource[]
  warnings: string[]
  confirmText: string
  generatedAt: string
}

export interface LoggingProductionPolicy {
  retention: {
    period: string
    mode: string
  }
  objectStorage: {
    enabled: boolean
    provider: string
    endpoint?: string
    region?: string
    bucketName?: string
    secretRef?: string
    accessKeyField?: string
    secretKeyField?: string
    insecure?: boolean
    forcePathStyle?: boolean
    migrationRequired?: boolean
  }
  tenant: {
    mode: string
    headerName?: string
    defaultTenant?: string
  }
  capacity: {
    dailyIngestGb: number
    compressionRatio: number
    replicationFactor: number
    indexOverheadPercent: number
    safetyFactor: number
  }
}

export interface LoggingCapacityEstimateParams {
  retention?: string
  storageSize?: string
  dailyIngestGb?: number
  compressionRatio?: number
  replicationFactor?: number
  indexOverheadPercent?: number
  safetyFactor?: number
}

export interface LoggingCapacityEstimate {
  retentionHours: number
  retentionDays: number
  dailyIngestGb: number
  estimatedStorageGb: number
  configuredStorageGb: number
  headroomGb: number
  status: string
  message: string
  warnings?: string[]
  generatedAt: string
}

export interface LoggingAlertTemplate {
  key: string
  name: string
  description: string
  scope: string
  severity: string
  logql: string
  duration: string
  labels: Record<string, string>
  annotations: Record<string, string>
}

export interface LoggingManagedDriftResource {
  kind: string
  namespace?: string
  name: string
  component: string
  exists: boolean
  managedByOpsHub: boolean
  expectedHash?: string
  actualHash?: string
  drifted: boolean
  message?: string
}

export interface LoggingManagedDrift {
  status: string
  summary: {
    expected: number
    existing: number
    missing: number
    unmanaged: number
    drifted: number
  }
  resources: LoggingManagedDriftResource[]
  warnings?: string[]
  detectedAt: string
}

export interface LoggingProductionStatus {
  policy: LoggingProductionPolicy
  estimate: LoggingCapacityEstimate
  alerts: LoggingAlertTemplate[]
  drift?: LoggingManagedDrift
  generatedAt: string
}

export interface LoggingUpgradePreview {
  preview: LoggingManagedPreview
  estimate: LoggingCapacityEstimate
  drift: LoggingManagedDrift
}

export interface LoggingScaleComponentPlan {
  component: string
  replicas: number
  role: string
  notes?: string
}

export interface LoggingScaleProfile {
  mode: string
  currentMode: string
  dailyIngestGb: number
  retention: string
  tenants: number
  availability: string
  storageBackend: string
  queryConcurrency: number
  reasons: string[]
  warnings?: string[]
}

export interface LoggingScalePlanParams {
  desiredMode?: string
  dailyIngestGb?: number
  retention?: string
  tenants?: number
  availability?: string
  storageBackend?: string
  queryConcurrency?: number
}

export interface LoggingScalePlan {
  profile: LoggingScaleProfile
  recommendedMode: string
  components: LoggingScaleComponentPlan[]
  migrationSteps: string[]
  validation: string[]
  risks: string[]
  previewOnly: boolean
  generatedAt: string
}

export interface LoggingFederationClusterPlan {
  clusterId: number
  ready: boolean
  status: string
  mode: string
  queryMode?: string
  logicalUrl?: string
  maxLines?: number
  maxRangeSeconds?: number
  capabilities: LoggingCapabilities
  warnings?: string[]
}

export interface LoggingFederationPlanParams {
  clusterIds: number[]
  query: LoggingContextQueryParams
}

export interface LoggingFederationPlan {
  readyClusters: number
  totalClusters: number
  clusters: LoggingFederationClusterPlan[]
  query: LoggingContextQueryParams
  strategy: string
  warnings?: string[]
  generatedAt: string
}

export interface LoggingTraceLinkParams {
  traceId: string
  namespace?: string
  workloadKind?: string
  workloadName?: string
  pod?: string
  container?: string
  start?: string
  end?: string
  labelNames?: string[]
}

export interface LoggingTraceQueryCandidate {
  name: string
  mode: string
  query: string
  description: string
}

export interface LoggingTraceLink {
  traceId: string
  supported: boolean
  candidates: LoggingTraceQueryCandidate[]
  warnings?: string[]
  generatedAt: string
}

export interface LoggingCostAnalysisParams {
  retention?: string
  dailyIngestGb?: number
  compressionRatio?: number
  replicationFactor?: number
  storageUnitCostGbMonth?: number
  ingestUnitCostGb?: number
  queryUnitCostPerThousand?: number
  monthlyQueries?: number
  egressGb?: number
  egressUnitCostGb?: number
  currency?: string
}

export interface LoggingCostAnalysis {
  retentionDays: number
  estimatedStorageGb: number
  monthlyIngestGb: number
  currency: string
  breakdown: {
    storage: number
    ingest: number
    query: number
    egress: number
    total: number
  }
  drivers: string[]
  recommendations: string[]
  generatedAt: string
}

export interface LoggingGovernancePolicy {
  key: string
  name: string
  category: string
  severity: string
  description: string
  signals: string[]
  actions: string[]
}

export interface AddonTask {
  taskId: string
  clusterId: number
  addonKey: string
  action: string
  status: string
  percent: number
  currentStep?: string
  steps: Array<{
    key: string
    name: string
    status: string
    message?: string
    startedAt?: string
    finishedAt?: string
  }>
  logs: string[]
  errorMessage?: string
  startedAt?: string
  finishedAt?: string
  createdAt: string
  updatedAt: string
}

export interface ResourceMetricsStatus {
  state: 'checking' | 'not_provided' | 'forbidden' | 'connection_error' | 'unavailable' | 'unknown' | 'no_sample' | 'partial' | 'stale' | 'ready'
  reasonCode?: string
  message?: string
  sampledAt?: string
  windowSeconds?: number
  fetchedAt?: string
  coverage?: { expected: number; available: number }
}

export interface MonitorHistoryStatus {
  status?: 'ready' | 'partial' | 'no_data' | 'error'
  configured?: boolean
  reasonCode?: string
  message?: string
  aggregationScope?: 'current_pods'
  identityMode?: 'name_time_bounded'
  metrics?: Record<string, { status: string; reasonCode?: string; message?: string }>
}

export interface NodeMonitorOverview {
  monitoring?: { configured: boolean; scopeStatus: string; reasonCode?: string; message?: string; grafanaSupported?: boolean }
  node: {
    uid?: string
    name: string
    status: string
    schedulable: boolean
    internalIP?: string
    externalIP?: string
    roles?: string
    version?: string
  }
  source: {
    mode: string
    metricsApiAvailable: boolean
    prometheusAvailable: boolean
    collectedAt: string
    containerScope?: string
    metricsStatus?: ResourceMetricsStatus
    prometheusConfigured?: boolean
  }
  capabilities: KubernetesAddonCapabilities
  cpu: {
    usedMilli: number | null
    allocatableMilli: number
    capacityMilli: number
    usagePercent: number | null
  }
  memory: {
    usedBytes: number | null
    allocatableBytes: number
    capacityBytes: number
    usagePercent: number | null
  }
  pods: {
    used: number
    capacity: number
    usagePercent: number | null
    namespaceDistribution: Record<string, number>
    phaseDistribution: Record<string, number>
  }
  conditions: NodeCondition[]
  events: EventInfo[]
}

export interface NodeMonitorHistoryPoint {
  time: string
  cpuUsage?: number | null
  memoryUsage?: number | null
}

export interface NodeMonitorHistory extends MonitorHistoryStatus {
  supported: boolean
  nodeName: string
  range: string
  stepSeconds: number
  start: string
  end: string
  source: {
    mode: string
    accessMode: string
    prometheus: string
  }
  labelMapping: Record<string, string>
  labelFilter: string
  points: NodeMonitorHistoryPoint[]
}

export interface MonitorHistoryPoint {
  time: string
  cpuUsedMilli?: number | null
  memoryUsedBytes?: number | null
  readyReplicas?: number | null
  availableReplicas?: number | null
  desiredReplicas?: number | null
}

export interface PodMonitorOverview {
  monitoring?: { configured: boolean; scopeStatus: string; reasonCode?: string; message?: string; grafanaSupported?: boolean }
  pod: {
    uid?: string
    namespace: string
    name: string
    phase: string
    ready: boolean
    nodeName?: string
    podIP?: string
    hostIP?: string
    qosClass?: string
    ownerKind?: string
    ownerName?: string
    createdAt?: string
  }
  source: {
    mode: string
    metricsApiAvailable: boolean
    prometheusAvailable: boolean
    collectedAt: string
    containerScope?: string
    metricsStatus?: ResourceMetricsStatus
    prometheusConfigured?: boolean
  }
  capabilities: {
    realtime: boolean
    history: boolean
    containerHistory: boolean
    events: boolean
  }
  cpu: {
    usedMilli: number | null
    requestPercent?: number | null
    limitPercent?: number | null
    requestMilli: number
    limitMilli: number
    usagePercent: number | null
  }
  memory: {
    usedBytes: number | null
    requestPercent?: number | null
    limitPercent?: number | null
    requestBytes: number
    limitBytes: number
    usagePercent: number | null
  }
  restarts: number
  containers: Array<{
    name: string
    image: string
    ready: boolean
    restartCount: number
    containerScope?: string
    metricsStatus?: ResourceMetricsStatus
    cpuUsedMilli: number | null
    memoryUsedBytes: number | null
    cpuRequestMilli: number
    memoryRequestBytes: number
    cpuLimitMilli: number
    memoryLimitBytes: number
  }>
  conditions: Array<{
    type: string
    status: string
    lastProbeTime?: string
    lastTransitionTime?: string
    reason?: string
    message?: string
  }>
  events: EventInfo[]
}

export interface PodMonitorHistory extends MonitorHistoryStatus {
  supported: boolean
  namespace: string
  podName: string
  containerName?: string
  range: string
  stepSeconds: number
  start: string
  end: string
  source: {
    mode: string
    accessMode: string
    prometheus: string
  }
  points: MonitorHistoryPoint[]
}

export interface WorkloadMonitorOverview {
  monitoring?: { configured: boolean; scopeStatus: string; reasonCode?: string; message?: string; grafanaSupported?: boolean }
  workload: {
    uid?: string
    namespace: string
    kind: string
    name: string
    desiredReplicas: number
    readyReplicas: number
    availableReplicas: number
    updatedReplicas: number
    createdAt?: string
  }
  source: {
    mode: string
    metricsApiAvailable: boolean
    prometheusAvailable: boolean
    collectedAt: string
    containerScope?: string
    metricsStatus?: ResourceMetricsStatus
    prometheusConfigured?: boolean
  }
  capabilities: {
    realtime: boolean
    history: boolean
    replicaHistory: boolean
    events: boolean
  }
  pods: {
    total: number
    ready: number
    phaseDistribution: Record<string, number>
    items: Array<{
      name: string
      namespace: string
      phase: string
      ready: boolean
      restartCount: number
      nodeName?: string
      podIP?: string
      containerScope?: string
    metricsStatus?: ResourceMetricsStatus
    cpuUsedMilli: number | null
      memoryUsedBytes: number | null
      createdAt?: string
    }>
  }
  events: EventInfo[]
}

export interface WorkloadMonitorHistory extends MonitorHistoryStatus {
  supported: boolean
  namespace: string
  kind: string
  name: string
  range: string
  stepSeconds: number
  start: string
  end: string
  source: {
    mode: string
    accessMode: string
    prometheus: string
  }
  podCount: number
  points: MonitorHistoryPoint[]
}

export interface ClusterComponentInfo {
  components: ComponentInfo[]
  runtime: RuntimeInfo
  storage: StorageInfo[]
}

// ==================== Kubernetes 资源 API ====================

/**
 * 获取节点列表
 */
export function getNodes(clusterId: number) {
  return request<NodeInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/nodes',
    method: 'get',
    params: { clusterId }
  })
}

const trafficGovernanceWorkbenchBase = (clusterId: number) => (
  `/api/v1/plugins/kubernetes/clusters/${clusterId}/network/traffic-governance`
)

const loggingWorkbenchBase = (clusterId: number) => (
  `/api/v1/plugins/kubernetes/clusters/${clusterId}/logging-workbench`
)

export function getTrafficGatewayOverview(clusterId: number, scanId?: string) {
  return request<TrafficGatewayOverview>({
    url: `${trafficGovernanceWorkbenchBase(clusterId)}/overview`,
    method: 'get',
    skipErrorMessage: true,
    params: scanId ? { scanId } : undefined
  })
}

export function createTrafficGovernanceSnapshot(clusterId: number, idempotencyKey: string) {
  return request<TrafficGatewayOverview>({
    url: `${trafficGovernanceWorkbenchBase(clusterId)}/scans`,
    method: 'post',
    headers: { 'Idempotency-Key': idempotencyKey }
  })
}

export function getTrafficGovernanceDiagnostics(clusterId: number, params?: TrafficGatewayListQuery) {
  return request<TrafficGatewayListResponse<TrafficGatewayDiagnostic>>({
    url: `${trafficGovernanceWorkbenchBase(clusterId)}/diagnostics`,
    method: 'get',
    params
  })
}

export function getTrafficGatewayTopology(clusterId: number, params?: {
  scanId?: string
  kind?: string
  namespace?: string
  name?: string
  host?: string
}) {
  return request<TrafficGatewayTopologyResponse>({
    url: `${trafficGovernanceWorkbenchBase(clusterId)}/topology`,
    method: 'get',
    params
  })
}

/**
 * 按资源上下文生成 Grafana Dashboard 外链。
 */
export function getGrafanaLink(clusterId: number, params: GrafanaLinkParams, options?: { signal?: AbortSignal }) {
  return request<GrafanaLinkResponse>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/monitoring/grafana/links`,
    method: 'get',
    signal: options?.signal,
    skipErrorMessage: true,
    params
  })
}

export function getLoggingResources(clusterId: number, params: { resource: 'namespace' | 'workload' | 'pod' | 'container'; namespace?: string; kind?: string; pod?: string }) {
  return request<{ items: string[]; truncated: boolean }>({ url: `${loggingWorkbenchBase(clusterId)}/resources`, method: 'get', params })
}

export function listLoggingSavedQueries(clusterId: number) {
  return request<{ items: LoggingSavedQueryItem[] }>({ url: `${loggingWorkbenchBase(clusterId)}/saved-queries`, method: 'get' })
}

export function deleteLoggingSavedQuery(clusterId: number, queryId: string) {
  return request({ url: `${loggingWorkbenchBase(clusterId)}/saved-queries/${encodeURIComponent(queryId)}`, method: 'delete' })
}

export function getLoggingStatus(clusterId: number) {
  return request<LoggingStatus>({
    url: `${loggingWorkbenchBase(clusterId)}/status`,
    method: 'get'
  })
}

export function queryLoggingContext(clusterId: number, data: LoggingContextQueryParams) {
  return request<LoggingQueryResponse>({
    url: `${loggingWorkbenchBase(clusterId)}/context-query`,
    method: 'post',
    data
  })
}

export function queryLoggingHistogram(clusterId: number, data: LoggingContextQueryParams) {
  return request<LoggingHistogramResponse>({
    url: `${loggingWorkbenchBase(clusterId)}/histogram`,
    method: 'post',
    data,
    skipErrorMessage: true
  })
}

export function queryLoggingContextAround(clusterId: number, data: LoggingContextAroundParams) {
  return request<LoggingQueryResponse>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/logging-workbench/context-around`,
    method: 'post',
    data
  })
}

export function exportLogging(clusterId: number, data: LoggingExportParams) {
  return request<Blob>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/logging-workbench/export`,
    method: 'post',
    data,
    responseType: 'blob'
  })
}

export function createLoggingTailSession(clusterId: number, data: LoggingTailSessionParams) {
  return request<LoggingTailSessionResponse>({
    url: `${loggingWorkbenchBase(clusterId)}/tail/sessions`,
    method: 'post',
    data
  })
}

export function deleteLoggingTailSession(clusterId: number, sessionId: string) {
  return request<{ sessionId: string; status: string }>({
    url: `${loggingWorkbenchBase(clusterId)}/tail/sessions/${sessionId}`,
    method: 'delete'
  })
}

export function shareLoggingQuery(clusterId: number, queryId: string) {
  return request<LoggingShareResponse>({
    url: `${loggingWorkbenchBase(clusterId)}/share`,
    method: 'post',
    data: { queryId }
  })
}

export function getLoggingShare(clusterId: number, shareId: string) {
  return request<LoggingHistoryItem>({
    url: `${loggingWorkbenchBase(clusterId)}/shares/${encodeURIComponent(shareId)}`,
    method: 'get'
  })
}

export function listLoggingShares(clusterId: number) {
  return request<{ items: LoggingOwnedShareItem[]; truncated: boolean }>({
    url: `${loggingWorkbenchBase(clusterId)}/shares`,
    method: 'get'
  })
}

export function revokeLoggingShare(clusterId: number, shareId: string) {
  return request<{ shareId: string; revoked: boolean }>({
    url: `${loggingWorkbenchBase(clusterId)}/shares/${encodeURIComponent(shareId)}`,
    method: 'delete'
  })
}

export function listLoggingHistory(clusterId: number, limit = 20) {
  return request<{ items: LoggingHistoryItem[] }>({
    url: `${loggingWorkbenchBase(clusterId)}/history`,
    method: 'get',
    params: { limit }
  })
}

export function getLoggingGrafanaExploreLink(clusterId: number, data: LoggingContextQueryParams) {
  return request<LoggingGrafanaExploreResponse>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/logging-workbench/grafana/explore-link`,
    method: 'post',
    data
  })
}

export function queryLoggingTimeline(clusterId: number, data: LoggingContextQueryParams) {
  return request<LoggingTimelineResponse>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/logging-workbench/timeline`,
    method: 'post',
    data
  })
}

export function saveLoggingQuery(clusterId: number, data: LoggingSaveQueryParams) {
  return request<LoggingSavedQueryItem>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/logging-workbench/saved-queries`,
    method: 'post',
    data
  })
}

/**
 * 获取节点监控实时概览
 */
export function getNodeMonitorOverview(clusterId: number, nodeName: string, options?: { signal?: AbortSignal; includeDetails?: boolean }) {
  return request<NodeMonitorOverview>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/nodes/${encodeURIComponent(nodeName)}/monitor/overview`,
    signal: options?.signal,
    params: options?.includeDetails === false ? { includeDetails: false } : undefined,
    skipErrorMessage: true,
    method: 'get'
  })
}

/**
 * 获取节点监控历史趋势。
 */
export function getNodeMonitorHistory(clusterId: number, nodeName: string, range = '1h', options?: { signal?: AbortSignal }) {
  return request<NodeMonitorHistory>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/nodes/${encodeURIComponent(nodeName)}/monitor/history`,
    signal: options?.signal,
    skipErrorMessage: true,
    method: 'get',
    params: { range }
  })
}

/**
 * 获取 Pod 监控实时概览。
 */
export function getPodMonitorOverview(clusterId: number, namespace: string, podName: string, options?: { signal?: AbortSignal; includeDetails?: boolean }) {
  return request<PodMonitorOverview>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/pods/${encodeURIComponent(namespace)}/${encodeURIComponent(podName)}/monitor/overview`,
    signal: options?.signal,
    params: options?.includeDetails === false ? { includeDetails: false } : undefined,
    skipErrorMessage: true,
    method: 'get'
  })
}

/**
 * 获取 Pod 监控历史趋势。
 */
export function getPodMonitorHistory(clusterId: number, namespace: string, podName: string, range = '1h', options?: { signal?: AbortSignal }) {
  return request<PodMonitorHistory>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/pods/${encodeURIComponent(namespace)}/${encodeURIComponent(podName)}/monitor/history`,
    signal: options?.signal,
    skipErrorMessage: true,
    method: 'get',
    params: { range }
  })
}

/**
 * 获取容器监控历史趋势。
 */
export function getPodContainerMonitorHistory(clusterId: number, namespace: string, podName: string, containerName: string, range = '1h', options?: { signal?: AbortSignal }) {
  return request<PodMonitorHistory>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/pods/${encodeURIComponent(namespace)}/${encodeURIComponent(podName)}/containers/${encodeURIComponent(containerName)}/monitor/history`,
    signal: options?.signal,
    skipErrorMessage: true,
    method: 'get',
    params: { range }
  })
}

/**
 * 获取工作负载监控实时概览。
 */
export function getWorkloadMonitorOverview(clusterId: number, namespace: string, kind: string, name: string, options?: { signal?: AbortSignal; includeDetails?: boolean }) {
  return request<WorkloadMonitorOverview>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/workloads/${encodeURIComponent(namespace)}/${encodeURIComponent(kind)}/${encodeURIComponent(name)}/monitor/overview`,
    signal: options?.signal,
    params: options?.includeDetails === false ? { includeDetails: false } : undefined,
    skipErrorMessage: true,
    method: 'get'
  })
}

/**
 * 获取工作负载监控历史趋势。
 */
export function getWorkloadMonitorHistory(clusterId: number, namespace: string, kind: string, name: string, range = '1h', options?: { signal?: AbortSignal }) {
  return request<WorkloadMonitorHistory>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/workloads/${encodeURIComponent(namespace)}/${encodeURIComponent(kind)}/${encodeURIComponent(name)}/monitor/history`,
    signal: options?.signal,
    skipErrorMessage: true,
    method: 'get',
    params: { range }
  })
}

/**
 * 获取命名空间列表
 */
export function getNamespaces(clusterId: number, options?: { signal?: AbortSignal; skipErrorMessage?: boolean }) {
  return request<NamespaceInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/namespaces',
    method: 'get',
    params: { clusterId },
    ...options,
  })
}

/**
 * 获取 Pod 列表
 */
export function getPods(clusterId: number, namespace?: string, nodeName?: string) {
  return request<PodInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/pods',
    method: 'get',
    params: { clusterId, namespace, nodeName }
  })
}

/**
 * 获取 Pod 详情
 */
export function getPodDetail(clusterId: number, namespace: string, podName: string) {
  return request<any>({
    url: `/api/v1/plugins/kubernetes/resources/pods/${namespace}/${podName}`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 获取 Pod 事件
 */
export function getPodEvents(clusterId: number, namespace: string, podName: string) {
  return request<{ events: EventInfo[] }>({
    url: `/api/v1/plugins/kubernetes/resources/pods/${namespace}/${podName}/events`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 获取 Deployment 列表
 */
export function getDeployments(clusterId: number, namespace?: string) {
  return request<DeploymentInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/deployments',
    method: 'get',
    params: { clusterId, namespace }
  })
}

/**
 * 获取集群统计信息
 */
export function getClusterStats(clusterId: number) {
  return request<ClusterStats>({
    url: '/api/v1/plugins/kubernetes/resources/stats',
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 获取集群网络信息
 */
export function getClusterNetworkInfo(clusterId: number) {
  return request<ClusterNetworkInfo>({
    url: '/api/v1/plugins/kubernetes/resources/network',
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 获取集群组件信息
 */
export function getClusterComponentInfo(clusterId: number) {
  return request<ClusterComponentInfo>({
    url: '/api/v1/plugins/kubernetes/resources/components',
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 获取集群事件列表
 */
export function getClusterEvents(clusterId: number, namespace?: string) {
  return request<EventInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/events',
    method: 'get',
    params: { clusterId, namespace }
  })
}

/**
 * 获取集群API组列表
 */
export function getAPIGroups(clusterId: number) {
  return request<string[]>({
    url: '/api/v1/plugins/kubernetes/resources/api-groups',
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 根据API组获取资源列表
 */
export function getResourcesByAPIGroup(clusterId: number, apiGroups: string[] | string) {
  // 确保 apiGroups 是数组
  const groups = Array.isArray(apiGroups) ? apiGroups : [apiGroups]
  return request<string[]>({
    url: '/api/v1/plugins/kubernetes/resources/api-resources',
    method: 'get',
    params: { clusterId, apiGroups: groups.join(',') }
  })
}

/**
 * 生成集群 KubeConfig 凭据
 */
export function generateKubeConfig(clusterId: number, username: string) {
  return request<{ kubeconfig: string; username: string }>({
    url: '/api/v1/plugins/kubernetes/clusters/kubeconfig',
    method: 'post',
    data: { clusterId, username }
  })
}

/**
 * 吊销集群 KubeConfig 凭据
 */
export function revokeKubeConfig(clusterId: number, username: string) {
  return request({
    url: '/api/v1/plugins/kubernetes/clusters/kubeconfig',
    method: 'delete',
    data: { clusterId, username }
  })
}

/**
 * 完全吊销用户凭据（删除 SA、RoleBinding 和数据库记录）
 */
export function revokeCredentialFully(clusterId: number, serviceAccount: string, username: string) {
  return request({
    url: '/api/v1/plugins/kubernetes/clusters/kubeconfig/revoke',
    method: 'delete',
    data: { clusterId, serviceAccount, username }
  })
}

// ==================== Kubernetes 角色相关 ====================

export interface Role {
  name: string
  namespace?: string
  labels: Record<string, string>
  age: string
  rules: any[]
  isCustom?: boolean // 是否为自定义角色（系统角色和默认角色为 false）
}

export interface RoleDetail {
  name: string
  namespace?: string
  labels: Record<string, string>
  age: string
  rules: any[]
}

/**
 * 获取集群角色列表
 */
export function getClusterRoles(clusterId: number) {
  return request<Role[]>({
    url: '/api/v1/plugins/kubernetes/resources/clusterroles',
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 创建默认集群角色
 */
export function createDefaultClusterRoles(clusterId: number) {
  return request<{
    created: string[]
    existing: string[]
  }>({
    url: '/api/v1/plugins/kubernetes/roles/create-defaults',
    method: 'post',
    params: { clusterId }
  })
}

/**
 * 创建默认命名空间角色（ClusterRole）
 */
export function createDefaultNamespaceRoles(clusterId: number, namespace?: string) {
  return request<{
    created: string[]
    existing: string[]
  }>({
    url: '/api/v1/plugins/kubernetes/roles/create-defaults-namespace',
    method: 'post',
    params: { clusterId, namespace }
  })
}

/**
 * 获取命名空间列表（用于角色管理）
 */
export function getNamespacesForRoles(clusterId: number) {
  return request<{ name: string; podCount?: number }[]>({
    url: '/api/v1/plugins/kubernetes/roles/namespaces',
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 获取命名空间角色列表
 */
export function getNamespaceRoles(clusterId: number, namespace: string) {
  return request<Role[]>({
    url: '/api/v1/plugins/kubernetes/roles/namespace',
    method: 'get',
    params: { clusterId, namespace }
  })
}

/**
 * 获取角色详情
 */
export function getRoleDetail(clusterId: number, namespace: string, roleName: string) {
  // 当 namespace 为空时（集群角色），使用 'cluster' 代替空字符串避免双斜杠问题
  const ns = namespace || 'cluster'
  return request<RoleDetail>({
    url: `/api/v1/plugins/kubernetes/roles/${ns}/${roleName}`,
    method: 'get',
    params: { clusterId }
  })
}

// ==================== Kubernetes 角色绑定相关 ====================

export interface BindUserToRoleParams {
  clusterId: number
  userId: number
  roleName: string
  roleNamespace: string
  roleType: string
}

export interface UnbindUserFromRoleParams {
  clusterId: number
  userId: number
  roleName: string
  roleNamespace: string
}

export interface AvailableUser {
  id: number
  username: string
  realName: string
  email: string
}

export interface BoundUser {
  userId: number
  username: string
  realName: string
  boundAt: string
}

/**
 * 绑定用户到K8s角色
 */
export function bindUserToRole(data: BindUserToRoleParams) {
  return request({
    url: '/api/v1/plugins/kubernetes/role-bindings/bind',
    method: 'post',
    data
  })
}

/**
 * 解绑用户K8s角色
 */
export function unbindUserFromRole(data: UnbindUserFromRoleParams) {
  return request({
    url: '/api/v1/plugins/kubernetes/role-bindings/unbind',
    method: 'delete',
    data
  })
}

/**
 * 获取角色已绑定的用户列表
 */
export function getRoleBoundUsers(clusterId: number, roleName: string, roleNamespace: string) {
  return request<BoundUser[]>({
    url: '/api/v1/plugins/kubernetes/role-bindings/users',
    method: 'get',
    params: { clusterId, roleName, roleNamespace }
  })
}

/**
 * 获取可绑定的用户列表
 */
export function getAvailableUsers(keyword: string, page: number = 1, pageSize: number = 20) {
  return request<{
    list: AvailableUser[]
    total: number
    page: number
    pageSize: number
  }>({
    url: '/api/v1/plugins/kubernetes/role-bindings/available-users',
    method: 'get',
    params: { keyword, page, pageSize }
  })
}

/**
 * 删除角色
 */
export function deleteRole(clusterId: number, namespace: string, roleName: string) {
  // 当 namespace 为空时（集群角色），使用 'cluster' 代替空字符串避免双斜杠问题
  const ns = namespace || 'cluster'
  return request({
    url: `/api/v1/plugins/kubernetes/roles/${ns}/${roleName}`,
    method: 'delete',
    params: { clusterId }
  })
}

/**
 * 删除角色绑定
 */
export function deleteRoleBinding(clusterId: number, namespace: string, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/rolebindings/${namespace}/${name}`,
    method: 'delete',
    params: { clusterId }
  })
}

/**
 * 删除集群角色
 */
export function deleteClusterRole(clusterId: number, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/clusterroles/${name}`,
    method: 'delete',
    params: { clusterId }
  })
}

/**
 * 删除集群角色绑定
 */
export function deleteClusterRoleBinding(clusterId: number, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/clusterrolebindings/${name}`,
    method: 'delete',
    params: { clusterId }
  })
}

/**
 * 删除服务账户
 */
export function deleteServiceAccount(clusterId: number, namespace: string, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/serviceaccounts/${namespace}/${name}`,
    method: 'delete',
    params: { clusterId }
  })
}

/**
 * 创建角色请求接口
 */
export interface CreateRoleRequest {
  namespace: string
  name: string
  rules: {
    apiGroups: string[]
    resources: string[]
    resourceNames: string[]
    verbs: string[]
  }[]
}

/**
 * 创建角色
 */
export function createRole(clusterId: number, data: CreateRoleRequest) {
  return request({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/roles`,
    method: 'post',
    data
  })
}

/**
 * 凭据用户接口
 */
export interface CredentialUser {
  username: string       // 平台用户名
  serviceAccount: string // K8s ServiceAccount 完整名称
  namespace: string      // 命名空间
  userId: number         // 平台用户ID
  createdAt: string      // 创建时间
}

/**
 * 获取集群的凭据用户列表
 */
export function getClusterCredentialUsers(clusterId: number) {
  return request<CredentialUser[]>({
    url: '/api/v1/plugins/kubernetes/role-bindings/credential-users',
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 获取用户现有的KubeConfig
 */
export function getExistingKubeConfig(clusterId: number) {
  return request<{
    kubeconfig: string
    username: string
  }>({
    url: '/api/v1/plugins/kubernetes/clusters/kubeconfig/existing',
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 根据ServiceAccount获取KubeConfig
 */
export function getServiceAccountKubeConfig(clusterId: number, serviceAccount: string) {
  return request<{
    kubeconfig: string
  }>({
    url: '/api/v1/plugins/kubernetes/clusters/kubeconfig/sa',
    method: 'post',
    data: { clusterId, serviceAccount }
  })
}

// ==================== 用户角色绑定 ====================

export interface UserRoleBinding {
  id: number
  clusterId: number
  clusterName: string
  userId: number
  username: string
  realName: string
  roleName: string
  roleNamespace: string
  roleType: 'ClusterRole' | 'Role'
  createdAt: string
}

/**
 * 获取用户的所有K8s角色绑定
 */
export function getUserRoleBindings(clusterId: number, userId?: number) {
  return request<UserRoleBinding[]>({
    url: '/api/v1/plugins/kubernetes/role-bindings/user-bindings',
    method: 'get',
    params: { clusterId, userId }
  })
}

/**
 * 同步单个集群状态
 */
export function syncClusterStatus(id: number) {
  return request({
    url: `/api/v1/plugins/kubernetes/clusters/${id}/sync`,
    method: 'post',
    skipErrorMessage: true
  })
}

/**
 * 同步所有集群状态
 */
export function syncAllClustersStatus() {
  return request({
    url: '/api/v1/plugins/kubernetes/clusters/sync-all',
    method: 'post',
    skipErrorMessage: true
  })
}

/**
 * 更新工作负载
 * 请求体直接是 Kubernetes 对象，参数通过 URL 查询参数传递
 */
export interface UpdateWorkloadParams {
  cluster: string
  namespace: string
  type: string
  name: string
  yaml: string
}

export function updateWorkload(params: UpdateWorkloadParams) {
  // 将 YAML 字符串解析为对象
  const kubernetesObject = yaml.load(params.yaml)

  return request({
    url: '/api/v1/plugins/kubernetes/workloads/update',
    method: 'post',
    params: {
      cluster: params.cluster,
      namespace: params.namespace,
      type: params.type,
      name: params.name
    },
    data: kubernetesObject  // 直接发送 Kubernetes 对象，而不是包装在请求体中
  })
}

// ==================== 网络资源相关 ====================

// -------------------- Service --------------------

export interface ServicePort {
  name?: string
  appProtocol?: string
  protocol: string
  port: number
  targetPort?: string
  nodePort?: number
}

export interface ServiceInfo {
  name: string
  uid?: string
  resourceVersion?: string
  namespace: string
  type: 'ClusterIP' | 'NodePort' | 'LoadBalancer' | 'ExternalName'
  clusterIP: string
  externalIP: string
  ports: ServicePort[]
  selector: Record<string, string>
  sessionAffinity: string
  age: string
  labels: Record<string, string>
  endpoints: number
}

/**
 * 获取服务列表
 */
export function getServices(clusterId: number, namespace?: string) {
  return request<ServiceInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/services',
    method: 'get',
    params: { clusterId, namespace }
  })
}

/**
 * 获取服务 YAML
 */
export function getServiceYAML(clusterId: number, namespace: string, name: string) {
  return request<{ items: Record<string, any> }>({
    url: `/api/v1/plugins/kubernetes/resources/services/${namespace}/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 更新服务 YAML
 */
export function updateServiceYAML(clusterId: number, namespace: string, name: string, data: any) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/services/${namespace}/${name}/yaml`,
    method: 'put',
    data: { clusterId, ...data }
  })
}

/**
 * 创建服务
 */
export function createService(clusterId: number, namespace: string, data: {
  name: string
  type: string
  clusterIP?: string
  ports: ServicePort[]
  selector?: Record<string, string>
  sessionAffinity?: string
}) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/services/${namespace}/${data.name}`,
    method: 'post',
    data: { clusterId, namespace, ...data }
  })
}

/**
 * 创建服务 (从 YAML)
 */
export function createServiceYAML(clusterId: number, namespace: string, data: any) {
  // 从 YAML 对象转换为 CreateServiceRequest 格式
  const spec = data.spec || {}
  const metadata = data.metadata || {}

  const convertedData = {
    clusterId,
    namespace: metadata.namespace || namespace,
    name: metadata.name,
    type: spec.type || 'ClusterIP',
    clusterIP: spec.clusterIP,
    ports: (spec.ports || []).map((port: any) => ({
      name: port.name || '',
      protocol: port.protocol || 'TCP',
      port: port.port,
      targetPort: port.targetPort ? String(port.targetPort) : '',
      nodePort: port.nodePort || 0
    })),
    selector: spec.selector || {},
    sessionAffinity: spec.sessionAffinity || ''
  }

  return request({
    url: `/api/v1/plugins/kubernetes/resources/services/${namespace}/yaml`,
    method: 'post',
    data: convertedData
  })
}

/**
 * 删除服务
 */
export function deleteService(clusterId: number, namespace: string, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/services/${namespace}/${name}`,
    method: 'delete',
    data: { clusterId }
  })
}

// -------------------- Ingress --------------------

export interface IngressBackend {
  service: string
  port: number
  portName?: string
  resource?: { apiGroup?: string | null; kind: string; name: string }
}

export interface IngressPath extends IngressBackend {
  host: string
  path: string
  pathType: string
}

export interface IngressTLS {
  hosts: string[]
  secretName: string
}

export interface IngressInfo {
  name: string
  namespace: string
  hosts: string[]
  paths: IngressPath[]
  tls: IngressTLS[]
  ingressClass: string
  age: string
  labels: Record<string, string>
  addresses: string[]
  defaultBackend?: IngressBackend
  regexPaths?: boolean
}

/**
 * 获取 Ingress 列表
 */
export function getIngresses(clusterId: number, namespace?: string) {
  return request<IngressInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/ingresses',
    method: 'get',
    params: { clusterId, namespace }
  })
}

/**
 * 获取 Ingress YAML
 */
export function getIngressYAML(clusterId: number, namespace: string, name: string) {
  return request<{ items: Record<string, any> }>({
    url: `/api/v1/plugins/kubernetes/resources/ingresses/${namespace}/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 更新 Ingress YAML
 */
export function updateIngressYAML(clusterId: number, namespace: string, name: string, data: any) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/ingresses/${namespace}/${name}/yaml`,
    method: 'put',
    data: { clusterId, ...data }
  })
}

/**
 * 创建 Ingress
 */
export function createIngress(clusterId: number, namespace: string, data: {
  name: string
  ingressClass?: string
  rules: Array<{
    host?: string
    paths: Array<{
      path: string
      pathType: string
      service: string
      port: number
    }>
  }>
  tls?: Array<{
    hosts: string[]
    secretName: string
  }>
}) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/ingresses/${namespace}/${data.name}`,
    method: 'post',
    data: { clusterId, namespace, ...data }
  })
}

/**
 * 创建 Ingress (从 YAML)
 */
export function createIngressYAML(clusterId: number, namespace: string, data: any) {
  // 从 YAML 对象转换为 CreateIngressRequest 格式
  const spec = data.spec || {}
  const metadata = data.metadata || {}

  const convertedData = {
    clusterId,
    namespace: metadata.namespace || namespace,
    name: metadata.name,
    ingressClass: spec.ingressClassName || spec.ingressClass || '',
    rules: (spec.rules || []).map((rule: any) => ({
      host: rule.host || '',
      paths: (rule.http?.paths || []).map((path: any) => ({
        path: path.path || '',
        pathType: path.pathType || 'Prefix',
        service: path.backend?.service?.name || '',
        port: path.backend?.service?.port?.number || 0
      }))
    })),
    tls: (spec.tls || []).map((tls: any) => ({
      hosts: tls.hosts || [],
      secretName: tls.secretName || ''
    }))
  }

  return request({
    url: `/api/v1/plugins/kubernetes/resources/ingresses/${namespace}/yaml`,
    method: 'post',
    data: convertedData
  })
}

/**
 * 删除 Ingress
 */
export function deleteIngress(clusterId: number, namespace: string, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/ingresses/${namespace}/${name}`,
    method: 'delete',
    data: { clusterId }
  })
}

// -------------------- Endpoints --------------------

export interface EndpointAddress {
  ip: string
  hostname?: string
  nodeName?: string
  targetRef?: string
  ready: boolean
}

export interface EndpointPort {
  name?: string
  protocol: string
  port: number
}

export interface EndpointSubset {
  addresses: EndpointAddress[]
  notReadyAddresses: EndpointAddress[]
  ports: EndpointPort[]
}

export interface EndpointsInfo {
  name: string
  namespace: string
  subsets: EndpointSubset[]
  age: string
  labels: Record<string, string>
}

/**
 * 获取端点列表
 */
export function getEndpoints(clusterId: number, namespace?: string) {
  return request<EndpointsInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/endpoints',
    method: 'get',
    params: { clusterId, namespace }
  })
}

/**
 * 获取端点详情
 */
export function getEndpointsDetail(clusterId: number, namespace: string, name: string) {
  return request<EndpointsInfo>({
    url: `/api/v1/plugins/kubernetes/resources/endpoints/${namespace}/${name}`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 创建端点 (从 YAML)
 */
export function createEndpointYAML(clusterId: number, namespace: string, data: any) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/endpoints/${namespace}/yaml`,
    method: 'post',
    data: { clusterId, ...data }
  })
}

/**
 * 删除端点
 */
export function deleteEndpoint(clusterId: number, namespace: string, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/endpoints/${namespace}/${name}`,
    method: 'delete',
    data: { clusterId }
  })
}

/**
 * 获取端点 YAML
 */
export function getEndpointYAML(clusterId: number, namespace: string, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/endpoints/${namespace}/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 更新端点 YAML
 */
export function updateEndpointYAML(clusterId: number, namespace: string, name: string, data: any) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/endpoints/${namespace}/${name}/yaml`,
    method: 'put',
    data: { clusterId, ...data }
  })
}

// -------------------- NetworkPolicy --------------------

export interface PolicyPort {
  protocol?: string
  port?: string | number
}

export interface PolicyPeer {
  podSelector?: Record<string, string>
  namespaceSelector?: Record<string, string>
  ipBlock?: {
    cidr: string
    except?: string[]
  }
}

export interface PolicyRule {
  ports: PolicyPort[]
  from?: PolicyPeer[]
  to?: PolicyPeer[]
}

export interface NetworkPolicyDetailInfo {
  name: string
  namespace: string
  podSelector: Record<string, string>
  ingress: PolicyRule[]
  egress: PolicyRule[]
  age: string
  labels: Record<string, string>
}

/**
 * 获取网络策略列表
 */
export function getNetworkPolicies(clusterId: number, namespace?: string) {
  return request<NetworkPolicyDetailInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/networkpolicies',
    method: 'get',
    params: { clusterId, namespace }
  })
}

/**
 * 获取网络策略 YAML
 */
export function getNetworkPolicyYAML(clusterId: number, namespace: string, name: string) {
  return request<{ items: Record<string, any> }>({
    url: `/api/v1/plugins/kubernetes/resources/networkpolicies/${namespace}/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 更新网络策略 YAML
 */
export function updateNetworkPolicyYAML(clusterId: number, namespace: string, name: string, data: any) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/networkpolicies/${namespace}/${name}/yaml`,
    method: 'put',
    data: { clusterId, ...data }
  })
}

/**
 * 创建网络策略
 */
export function createNetworkPolicy(clusterId: number, namespace: string, data: {
  name: string
  podSelector?: Record<string, string>
  policyTypes?: string[]
  ingress?: Array<{
    ports?: Array<{
      protocol?: string
      port?: number
      endPort?: number
      namedPort?: string
    }>
    from?: Array<{
      podSelector?: Record<string, string>
      namespaceSelector?: Record<string, string>
      ipBlock?: {
        cidr: string
        except?: string[]
      }
    }>
  }>
  egress?: Array<{
    ports?: Array<{
      protocol?: string
      port?: number
      endPort?: number
      namedPort?: string
    }>
    to?: Array<{
      podSelector?: Record<string, string>
      namespaceSelector?: Record<string, string>
      ipBlock?: {
        cidr: string
        except?: string[]
      }
    }>
  }>
}) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/networkpolicies/${namespace}/${data.name}`,
    method: 'post',
    data: { clusterId, namespace, ...data }
  })
}

/**
 * 创建网络策略 (从 YAML)
 */
export function createNetworkPolicyYAML(clusterId: number, namespace: string, data: any) {
  // 从 YAML 对象转换为 CreateNetworkPolicyRequest 格式
  const spec = data.spec || {}

  const convertedData = {
    clusterId,
    namespace: namespace,
    podSelector: spec.podSelector || {},
    policyTypes: spec.policyTypes || [],
    ingress: (spec.ingress || []).map((rule: any) => ({
      ports: (rule.ports || []).map((port: any) => ({
        protocol: port.protocol || '',
        port: port.port || null,
        endPort: port.endPort || null,
        namedPort: port.name || ''
      })),
      from: (rule.from || []).map((peer: any) => ({
        podSelector: peer.podSelector || {},
        namespaceSelector: peer.namespaceSelector || {},
        ipBlock: peer.ipBlock ? {
          cidr: peer.ipBlock.cidr || '',
          except: peer.ipBlock.except || []
        } : null
      }))
    })),
    egress: (spec.egress || []).map((rule: any) => ({
      ports: (rule.ports || []).map((port: any) => ({
        protocol: port.protocol || '',
        port: port.port || null,
        endPort: port.endPort || null,
        namedPort: port.name || ''
      })),
      to: (rule.to || []).map((peer: any) => ({
        podSelector: peer.podSelector || {},
        namespaceSelector: peer.namespaceSelector || {},
        ipBlock: peer.ipBlock ? {
          cidr: peer.ipBlock.cidr || '',
          except: peer.ipBlock.except || []
        } : null
      }))
    }))
  }

  return request({
    url: `/api/v1/plugins/kubernetes/resources/networkpolicies/${namespace}/yaml`,
    method: 'post',
    data: convertedData
  })
}

/**
 * 删除网络策略
 */
export function deleteNetworkPolicy(clusterId: number, namespace: string, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/networkpolicies/${namespace}/${name}`,
    method: 'delete',
    data: { clusterId }
  })
}

// ==================== ConfigMaps ====================

export interface ConfigMapInfo {
  name: string
  namespace: string
  dataCount: number
  age: string
  createdAt?: string
}

/**
 * 获取 ConfigMap 列表
 */
export function getConfigMaps(clusterId: number, namespace?: string) {
  return request<ConfigMapInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/configmaps',
    method: 'get',
    params: { clusterId, namespace }
  })
}

/**
 * 获取 ConfigMap YAML
 */
export function getConfigMapYAML(clusterId: number, namespace: string, name: string) {
  return request<{ items: Record<string, any> }>({
    url: `/api/v1/plugins/kubernetes/resources/configmaps/${namespace}/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 更新 ConfigMap YAML
 */
export function updateConfigMapYAML(clusterId: number, namespace: string, name: string, yaml: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/configmaps/${namespace}/${name}/yaml`,
    method: 'put',
    data: { clusterId, yaml }
  })
}

/**
 * 删除 ConfigMap
 */
export function deleteConfigMap(clusterId: number, namespace: string, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/configmaps/${namespace}/${name}`,
    method: 'delete',
    data: { clusterId }
  })
}

// ==================== Secrets ====================

export interface SecretInfo {
  name: string
  namespace: string
  type: string
  dataCount: number
  age: string
}

/**
 * 获取 Secret 列表
 */
export function getSecrets(clusterId: number, namespace?: string) {
  return request<SecretInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/secrets',
    method: 'get',
    params: { clusterId, namespace }
  })
}

/**
 * 获取 Secret YAML
 */
export function getSecretYAML(clusterId: number, namespace: string, name: string) {
  return request<{ items: Record<string, any> }>({
    url: `/api/v1/plugins/kubernetes/resources/secrets/${namespace}/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 更新 Secret YAML
 */
export function updateSecretYAML(clusterId: number, namespace: string, name: string, yaml: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/secrets/${namespace}/${name}/yaml`,
    method: 'put',
    data: { clusterId, yaml }
  })
}

/**
 * 删除 Secret
 */
export function deleteSecret(clusterId: number, namespace: string, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/secrets/${namespace}/${name}`,
    method: 'delete',
    data: { clusterId }
  })
}

// ==================== 访问控制相关 ====================

export interface ServiceAccountInfo {
  name: string
  namespace: string
  secrets: string[]
  age: string
  labels: Record<string, string>
}

export interface RoleInfo {
  name: string
  namespace: string
  age: string
  labels: Record<string, string>
  rules: any[]
}

export interface RoleBindingInfo {
  name: string
  namespace: string
  roleKind: string // Role 或 ClusterRole
  roleName: string
  subjects: any[]
  age: string
  labels: Record<string, string>
}

export interface ClusterRoleInfo {
  name: string
  age: string
  labels: Record<string, string>
  rules: any[]
}

export interface ClusterRoleBindingInfo {
  name: string
  roleName: string
  subjects: any[]
  age: string
  labels: Record<string, string>
}

export interface PodSecurityPolicyInfo {
  name: string
  age: string
  labels: Record<string, string>
  spec: any
}

/**
 * 获取 ServiceAccount 列表
 */
export function getServiceAccounts(clusterId: number, namespace?: string) {
  return request<ServiceAccountInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/serviceaccounts',
    method: 'get',
    params: { clusterId, namespace }
  })
}

/**
 * 获取命名空间 Roles 列表
 */
export function getRoles(clusterId: number, namespace?: string) {
  const params: Record<string, any> = { clusterId }
  if (namespace) {
    params.namespace = namespace
  }
  return request<RoleInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/roles',
    method: 'get',
    params
  })
}

/**
 * 获取 RoleBindings 列表
 */
export function getRoleBindings(clusterId: number, namespace?: string) {
  const params: Record<string, any> = { clusterId }
  if (namespace) {
    params.namespace = namespace
  }
  return request<RoleBindingInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/rolebindings',
    method: 'get',
    params
  })
}

/**
 * 获取 ClusterRoleBindings 列表
 */
export function getClusterRoleBindings(clusterId: number) {
  return request<ClusterRoleBindingInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/clusterrolebindings',
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 获取 PodSecurityPolicies 列表
 */
export function getPodSecurityPolicies(clusterId: number) {
  return request<PodSecurityPolicyInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/podsecuritypolicies',
    method: 'get',
    params: { clusterId }
  })
}

// ==================== 访问控制资源创建 ====================

/**
 * 创建 Role (从 YAML)
 */
export function createRoleFromYAML(clusterId: number, namespace: string, data: any) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/roles/${namespace}/yaml`,
    method: 'post',
    params: { clusterId },
    data
  })
}

/**
 * 更新 Role (从 YAML)
 */
export function updateRoleFromYAML(clusterId: number, namespace: string, name: string, data: any) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/roles/${namespace}/${name}/yaml`,
    method: 'put',
    params: { clusterId },
    data
  })
}

/**
 * 创建 RoleBinding (从 YAML)
 */
export function createRoleBindingFromYAML(clusterId: number, namespace: string, data: any) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/rolebindings/${namespace}/yaml`,
    method: 'post',
    params: { clusterId },
    data
  })
}

/**
 * 更新 RoleBinding (从 YAML)
 */
export function updateRoleBindingFromYAML(clusterId: number, namespace: string, name: string, data: any) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/rolebindings/${namespace}/${name}/yaml`,
    method: 'put',
    params: { clusterId },
    data
  })
}

/**
 * 创建 ClusterRole (从 YAML)
 */
export function createClusterRoleFromYAML(clusterId: number, data: any) {
  return request({
    url: '/api/v1/plugins/kubernetes/resources/clusterroles/yaml',
    method: 'post',
    params: { clusterId },
    data
  })
}

/**
 * 更新 ClusterRole (从 YAML)
 */
export function updateClusterRoleFromYAML(clusterId: number, name: string, data: any) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/clusterroles/${name}/yaml`,
    method: 'put',
    params: { clusterId },
    data
  })
}

/**
 * 创建 ClusterRoleBinding (从 YAML)
 */
export function createClusterRoleBindingFromYAML(clusterId: number, data: any) {
  return request({
    url: '/api/v1/plugins/kubernetes/resources/clusterrolebindings/yaml',
    method: 'post',
    params: { clusterId },
    data
  })
}

/**
 * 更新 ClusterRoleBinding (从 YAML)
 */
export function updateClusterRoleBindingFromYAML(clusterId: number, name: string, data: any) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/clusterrolebindings/${name}/yaml`,
    method: 'put',
    params: { clusterId },
    data
  })
}

/**
 * 获取 Role YAML
 */
export function getRoleYAML(clusterId: number, namespace: string, name: string) {
  return request<{ yaml: string }>({
    url: `/api/v1/plugins/kubernetes/resources/roles/${namespace}/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 获取 RoleBinding YAML
 */
export function getRoleBindingYAML(clusterId: number, namespace: string, name: string) {
  return request<{ yaml: string }>({
    url: `/api/v1/plugins/kubernetes/resources/rolebindings/${namespace}/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 获取 ClusterRole YAML
 */
export function getClusterRoleYAML(clusterId: number, name: string) {
  return request<{ yaml: string }>({
    url: `/api/v1/plugins/kubernetes/resources/clusterroles/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 获取 ClusterRoleBinding YAML
 */
export function getClusterRoleBindingYAML(clusterId: number, name: string) {
  return request<{ yaml: string }>({
    url: `/api/v1/plugins/kubernetes/resources/clusterrolebindings/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

// ==================== Storage Types ====================

export interface PVCInfo {
  name: string
  namespace: string
  status: string
  capacity: string
  accessModes: string[]
  volumeMode?: string
  storageClass: string
  volumeName: string
  age: string
  labels: Record<string, string>
}

export interface PVInfo {
  name: string
  capacity: string
  accessModes: string[]
  reclaimPolicy: string
  status: string
  claim: string
  storageClass: string
  reason: string
  age: string
  labels: Record<string, string>
}

export interface StorageClassInfo {
  name: string
  provisioner: string
  reclaimPolicy: string
  volumeBindingMode: string
  allowVolumeExpansion: boolean
  age: string
  labels: Record<string, string>
}

export type VolumePhase = 'Bound' | 'Pending' | 'Lost' | 'Released' | 'Failed' | 'Unknown'

export type UsageSource = 'prometheus' | 'none' | 'unknown'
export type StorageSeverity = 'error' | 'warning' | 'info'
export type StorageDataSourceStatus = 'ok' | 'not_configured' | 'not_collected' | 'missing' | 'denied' | 'partial' | 'collected' | 'error' | 'unknown'
export type StoragePermissionStatus = 'allowed' | 'denied' | 'unknown'
export type StorageUsageStatus = 'not_collected' | 'partial' | 'collected' | 'error' | 'not_supported'
export type StorageRelationStatus = 'bound' | 'pending' | 'pv_denied' | 'pv_not_found' | 'claim_uid_mismatch' | 'storage_class_denied' | 'storage_class_not_found'
export type StorageRiskLevel = 'problem' | 'notice' | 'all'

export interface StorageFinding {
  code: string
  severity: StorageSeverity
  scope: 'cluster' | 'storageClass' | 'pv' | 'pvc' | 'pod' | 'metrics' | 'permission'
  message: string
  suggestion?: string
  evidence?: Record<string, unknown>
  type?: string
  level?: 'info' | 'warning' | 'danger'
}

export type VolumeRiskReason = StorageFinding

export interface StorageOverviewQuery {
  namespace?: string
  storageClass?: string
  phase?: string
  provisioner?: string
  accessMode?: string
  volumeMode?: string
  usageStatus?: StorageUsageStatus | 'uncollected'
  riskType?: string
  riskLevel?: StorageRiskLevel
  riskSeverity?: StorageSeverity
  riskCode?: string
  keyword?: string
  page?: number
  pageSize?: number
  limit?: number
  continue?: string
  sortBy?: string
  sortOrder?: 'asc' | 'desc'
  summaryOnly?: boolean
  warningUsagePercent?: number
  criticalUsagePercent?: number
  pendingAgeHours?: number
  retainRisk?: boolean
  unmountedRisk?: boolean
}

export interface StorageOverviewResponse {
  generatedAt?: string
  scope?: StorageScope
  degraded?: boolean
  degradedReasons?: StorageDegradedReason[]
  dataSources?: StorageDataSources
  permissions?: StoragePermissions
  defaultClassDiagnostics?: StorageDefaultClassDiagnostics
  summary: StorageSummary
  storageClassGroups?: StorageClassGroup[]
  groups: StorageClassGroup[]
  riskSummary?: StorageRiskSummary
  findingSummary?: StorageFindingSummary[]
  usageSummary?: StorageUsageSummary
  topRiskItems?: StorageVolumeCardItem[]
  preview?: StorageOverviewPreview
  page: number
  pageSize: number
  total: number
}

export interface StorageSummaryResponse {
  generatedAt?: string
  scope?: StorageScope
  degraded?: boolean
  degradedReasons?: StorageDegradedReason[]
  dataSources?: StorageDataSources
  permissions?: StoragePermissions
  defaultClassDiagnostics?: StorageDefaultClassDiagnostics
  summary: StorageSummary
  riskSummary?: StorageRiskSummary
  findingSummary?: StorageFindingSummary[]
  usageSummary?: StorageUsageSummary
}

export interface StorageScope {
  namespace: string
  allNamespaces: boolean
}

export interface StorageDegradedReason {
  code: string
  scope: string
  message: string
}

export interface StorageDataSources {
  kubernetesApi: StorageDataSourceStatus
  prometheus: StorageDataSourceStatus
  metrics: StorageDataSourceStatus
}

export interface StoragePermissions {
  persistentVolumeClaims: StoragePermissionStatus
  persistentVolumes: StoragePermissionStatus
  storageClasses: StoragePermissionStatus
  pods: StoragePermissionStatus
  events: StoragePermissionStatus
}

export interface StorageDefaultClassDiagnostics {
  count: number
  effectiveDefaultClass?: string
  reason: 'no_default_class' | 'single_default' | 'multiple_defaults_latest_created_wins' | string
  items?: Array<{
    name: string
    creationTimestamp: string
  }>
}

export interface StorageRiskSummary {
  errorCount: number
  warningCount: number
  noticeCount: number
  riskObjectCount: number
  noticeObjectCount: number
}

export interface StorageFindingSummary {
  code: string
  severity: StorageSeverity
  resource: 'pvc' | 'pv' | 'storageclass' | string
  count: number
  label?: string
}

export interface StorageUsageSummary {
  total: number
  collectedCount: number
  partialCount: number
  notCollectedCount: number
  errorCount: number
}

export interface StorageNamespaceSummary {
  namespace: string
  pvcCount: number
  boundPVCCount: number
  pendingPVCCount: number
  lostPVCCount: number
  requestedBytes: number
  pvCapacityBytes?: number
  usedBytes?: number
  usageCollectedCount: number
  usagePartialCount: number
  usageNotCollectedCount: number
  usageErrorCount: number
  riskObjectCount: number
  noticeObjectCount: number
}

export interface StorageListPage<T> {
  items: T[]
  limit: number
  continue?: string
  totalEstimated?: number
}

export interface StorageOverviewPreview {
  persistentVolumeClaims: StorageListPage<StorageVolumeCardItem>
  persistentVolumes: StorageListPage<StoragePVListItem>
}

export interface StorageSummary {
  storageClassCount: number
  pvCount: number
  pvcCount: number
  boundPVCCount: number
  pendingPVCCount: number
  totalRequestedBytes: number
  totalUsedBytes?: number
  uncollectedPVCCount: number
  riskVolumeCount: number
  noticeVolumeCount?: number
  usageSource: UsageSource
  lostPVCCount?: number
  releasedPVCount?: number
  failedPVCount?: number
  retainPVCount?: number
  unmountedPVCCount?: number
  highUsagePVCCount?: number
  rbacLimitedCount?: number
}

export interface StorageClassGroup {
  storageClassName: string
  displayName: string
  provisioner?: string
  reclaimPolicy?: string
  volumeBindingMode?: string
  allowExpansion: boolean
  isDefault: boolean
  defaultClass?: boolean
  pvCount: number
  pvcCount: number
  boundCount: number
  pendingCount: number
  failedCount: number
  requestedBytes: number
  usedBytes?: number
  usageSource: UsageSource
  usageCollectedCount?: number
  usagePartialCount?: number
  usageNotCollectedCount?: number
  usageErrorCount?: number
  riskCounts?: Record<StorageSeverity, number>
  findings?: StorageFinding[]
  riskReasons?: StorageFinding[]
  parametersSummary?: Record<string, string>
  redaction?: StorageRedaction
  mountOptions?: string[]
  allowedTopologies?: string[]
  ageSeconds?: number
  volumes?: StorageVolumeCardItem[]
}

export interface StorageVolumeCardItem {
  uid?: string
  resourceVersion?: string
  creationTimestamp?: string
  pvcName: string
  name?: string
  namespace: string
  pvName?: string
  storageClassName?: string
  storageClass?: StorageClassRef
  relationStatus?: StorageRelationStatus
  relationDegraded?: boolean
  relationDegradedReasons?: string[]
  phase: VolumePhase | string
  requestedBytes: number
  pvCapacityBytes?: number
  usedBytes?: number
  capacityBytes?: number
  availableBytes?: number
  usagePercent?: number
  usageSource: UsageSource
  usageCollectedAt?: string
  usageUnavailableReason?: string
  usage?: StorageRuntimeUsage
  accessModes: string[]
  volumeMode?: string
  podCount: number
  podRefs?: StoragePodRefs
  backendType?: 'nfs' | 'csi' | 'local' | 'hostPath' | 'unknown' | string
  backendSummary?: string
  createdAt?: string
  ageSeconds?: number
  findings?: StorageFinding[]
  riskReasons?: StorageFinding[]
}

export interface StorageClassRef {
  name: string
  state: 'set' | 'unset' | 'empty' | 'denied' | 'not_found'
  resolvedDefaultClass?: string
}

export interface StorageRuntimeUsage {
  status: StorageUsageStatus
  reason?: string
  usedBytes?: number
  availableBytes?: number
  capacityBytes?: number
  usagePercent?: number
  source?: string
  scope?: 'pvc' | 'mount' | 'backend' | 'unknown'
  sharedBackend?: boolean
  collectedAt?: string
}

export interface StoragePodRefs {
  status: 'collected' | 'denied' | 'unknown'
  activePods: number
  terminatingPods: number
  terminalPods: number
  totalPods: number
  items?: StoragePodRef[]
}

export interface StorageRedaction {
  redactedKeys: number
  hiddenByPolicy: boolean
}

export interface StoragePVListItem {
  uid: string
  resourceVersion: string
  creationTimestamp: string
  name: string
  phase: string
  storageClassName?: string
  claimRef?: { namespace?: string; name?: string; uid?: string }
  relationStatus: StorageRelationStatus
  capacityBytes?: number
  volumeMode?: string
  accessModes: string[]
  reclaimPolicy?: string
  backend: StorageBackendInfo
  findings?: StorageFinding[]
  riskReasons?: StorageFinding[]
}

export interface StorageVolumeDetail {
  pvc: StoragePVCDetail
  pv?: StoragePVDetail
  storageClass?: StorageClassDetail
  backend: StorageBackendInfo
  pods: StoragePodRef[]
  volumeUses?: StoragePodVolumeUse[]
  events: StorageEvent[]
  usage: StorageUsage
  permissions: StorageVolumePermissions
  source?: StoragePVCSource
  findings?: StorageFinding[]
  riskReasons?: StorageFinding[]
}

export interface StoragePodVolumeUse {
  podNamespace: string
  podName: string
  workloadKind?: string
  workloadName?: string
  containerName?: string
  volumeName: string
  mountPath?: string
  devicePath?: string
  readOnly?: boolean
  nodeName?: string
  phase?: string
  terminating?: boolean
}

export interface StoragePVCSource {
  dataSource?: Record<string, string>
  dataSourceRef?: Record<string, string>
  selector?: Record<string, unknown>
  volumeName?: string
  bindingMode: 'dynamic' | 'static-volume-name' | 'static-selector' | 'unknown'
}

export interface StorageUsageHistoryPoint {
  time: string
  usedBytes?: number | string
  capacityBytes?: number | string
  usagePercent?: number
}

export interface StorageUsageHistorySummary {
  latestUsedBytes?: number | string
  latestCapacityBytes?: number | string
  latestUsagePercent?: number
  peakUsedBytes?: number | string
  peakUsagePercent?: number
  peakTime?: string
  pointCount: number
}

export interface StorageUsageHistoryResponse {
  measurement?: string
  uid?:string
  identityMode?:string
  metricScope?:string
  sharedScope?:boolean|null
  scopeNote?:string
  supported: boolean
  status: StorageUsageStatus
  reason?: string
  namespace: string
  pvcName: string
  range: string
  stepSeconds: number
  start?: string
  end?: string
  source?: Record<string, string>
  summary: StorageUsageHistorySummary
  points: StorageUsageHistoryPoint[]
}

export interface StoragePVCDetail {
  uid?: string
  resourceVersion?: string
  name: string
  namespace: string
  phase: string
  requestedBytes: number
  capacityBytes?: number
  accessModes: string[]
  volumeMode?: string
  volumeAttributesClassName?: string
  storageClassName?: string
  storageClass?: StorageClassRef
  pvName?: string
  relationStatus?: StorageRelationStatus
  createdAt?: string
  conditions?: StoragePVCCondition[]
  allocatedResources?: Record<string, number>
  allocatedResourceStatuses?: Record<string, string>
  labels?: Record<string, string>
  annotations?: Record<string, string>
}

export interface StoragePVCCondition {
  type: string
  status: string
  reason?: string
  message?: string
  lastTransitionTime?: string
}

export interface StoragePVDetail {
  uid?: string
  resourceVersion?: string
  name: string
  phase: string
  capacityBytes?: number
  accessModes: string[]
  reclaimPolicy?: string
  storageClassName?: string
  volumeMode?: string
  claimRef?: { namespace?: string; name?: string; uid?: string }
  nodeAffinity?: Array<{ key: string; operator: string; values?: string[] }>
  createdAt?: string
}

export interface StorageClassDetail {
  name: string
  provisioner?: string
  reclaimPolicy?: string
  volumeBindingMode?: string
  allowVolumeExpansion: boolean
  isDefault: boolean
  defaultClass?: boolean
  createdAt?: string
  parametersSummary?: Record<string, string>
  redaction?: StorageRedaction
  mountOptions?: string[]
  allowedTopologies?: string[]
}

export interface StorageClassDetailResponse {
  storageClass?: StorageClassDetail
  pvcPreview?: StorageVolumeCardItem[]
  pvPreview?: StoragePVListItem[]
  findings?: StorageFinding[]
  permissions?: StorageVolumePermissions
}

export interface StorageClassTemplateFeatureFlags {
  templateEnabled: boolean
  dryRunEnabled: boolean
  applyEnabled: boolean
}

export interface StorageClassTemplateRBAC {
  createStorageClasses: 'allowed' | 'denied' | 'unknown'
  reason?: string
}

export interface StorageClassTemplateOption {
  key: string
  name: string
  provisioner?: string
  description: string
  parameters?: string[]
}

export interface StorageClassTemplateCapabilities {
  featureFlags: StorageClassTemplateFeatureFlags
  platformAdmin: boolean
  rbac: StorageClassTemplateRBAC
  canGenerate: boolean
  canDryRun: boolean
  canApply: boolean
  disabledReasons: string[]
  templates: StorageClassTemplateOption[]
}

export interface StorageClassTemplateRequest {
  template: string
  name: string
  provisioner?: string
  reclaimPolicy?: string
  volumeBindingMode?: string
  allowVolumeExpansion?: boolean
  setDefault?: boolean
  parameters?: Record<string, string>
  mountOptions?: string[]
  labels?: Record<string, string>
  annotations?: Record<string, string>
}

export interface StorageClassTemplateRenderResponse {
  yaml: string
  warnings?: string[]
  template: string
  name: string
}

export interface StorageClassTemplateDryRunResponse {
  valid: boolean
  message: string
  storageClassName?: string
  yamlHash?: string
  warnings?: string[]
  rawError?: string
}

export interface StorageClassTemplateApplyResponse {
  storageClassName: string
  uid: string
  resourceVersion: string
  historyId: number
  yamlHash: string
  warnings?: string[]
}

export interface StorageBackendInfo {
  type: string
  summary?: string
  fields?: Record<string, string>
}

export interface StoragePodRef {
  namespace: string
  name: string
  nodeName?: string
  phase?: string
  workload?: string
  createdAt?: string
  terminating?: boolean
}

export interface StorageEvent {
  type: string
  reason: string
  message: string
  source?: string
  count: number
  firstTimestamp?: string
  lastTimestamp?: string
  involvedKind?: string
  involvedName?: string
  involvedNamespace?: string
}

export interface StorageUsage {
  requestedBytes: number
  usedBytes?: number
  capacityBytes?: number
  availableBytes?: number
  usagePercent?: number
  usageSource: UsageSource
  usageCollectedAt?: string
  usageUnavailableReason?: string
  status?: StorageUsageStatus
  reason?: string
  source?: string
  scope?: 'pvc' | 'mount' | 'backend' | 'unknown'
  sharedBackend?: boolean
  collectedAt?: string
}

export interface StorageVolumePermissions {
  persistentVolumes?: StoragePermissionStatus
  storageClasses?: StoragePermissionStatus
  pods?: StoragePermissionStatus
  events?: StoragePermissionStatus
  reason?: string
}

export interface StorageDiagnosticsResponse {
  summary: {
    pvcCount: number
    uncollectedPVCCount: number
    riskVolumeCount: number
    pendingPVCCount: number
    retainPVCount: number
    unmountedPVCCount: number
    lostPVCCount?: number
    releasedPVCount?: number
    failedPVCount?: number
    highUsagePVCCount?: number
    rbacLimitedCount?: number
  }
  checks: Array<{
    key: string
    title: string
    status: string
    message: string
    severity: string
  }>
}

// ==================== Storage Overview Functions ====================

export function getStorageOverview(clusterId: number, params?: StorageOverviewQuery) {
  return request<StorageOverviewResponse>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/storage/overview`,
    method: 'get',
    params
  })
}

export function getStorageSummary(clusterId: number, params?: StorageOverviewQuery) {
  return request<StorageSummaryResponse>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/storage/summary`,
    method: 'get',
    params
  })
}

export function getStoragePVCs(clusterId: number, params?: StorageOverviewQuery) {
  return request<StorageListPage<StorageVolumeCardItem>>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/storage/pvcs`,
    method: 'get',
    params
  })
}

export function getStoragePVs(clusterId: number, params?: StorageOverviewQuery) {
  return request<StorageListPage<StoragePVListItem>>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/storage/pvs`,
    method: 'get',
    params
  })
}

export interface StorageClassGroupResponse {
  items: StorageClassGroup[]
  defaultClassDiagnostics?: StorageDefaultClassDiagnostics
}

export interface StorageNamespaceSummaryResponse {
  items: StorageNamespaceSummary[]
}

export function getStorageClassGroups(clusterId: number, params?: StorageOverviewQuery) {
  return request<StorageClassGroupResponse>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/storage/storage-classes`,
    method: 'get',
    params
  })
}

export function getStorageNamespaceSummaries(clusterId: number, params?: StorageOverviewQuery) {
  return request<StorageNamespaceSummaryResponse>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/storage/namespaces`,
    method: 'get',
    params
  })
}

export function getStorageClassDetail(clusterId: number, name: string) {
  return request<StorageClassDetailResponse>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/storage/storage-classes/${name}`,
    method: 'get'
  })
}

export function getStorageVolumeDetail(clusterId: number, namespace: string, pvcName: string) {
  return request<StorageVolumeDetail>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/storage/pvcs/${namespace}/${pvcName}`,
    method: 'get'
  })
}

export function getStorageVolumeUsageHistory(clusterId: number, namespace: string, pvcName: string, range = '24h', identity?: {uid: string; from?: string; to?: string}) {
  return request<StorageUsageHistoryResponse>({
    url: identity ? `/api/v1/plugins/kubernetes/clusters/${clusterId}/storage/v3/resources/PersistentVolumeClaim/${encodeURIComponent(pvcName)}/usage-history` : `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/storage/volumes/${namespace}/${pvcName}/usage-history`,
    method: 'get',
    params: { range, ...(identity ? {namespace, ...identity} : {}) },
    skipErrorMessage: true
  })
}

export function getStoragePVCDetail(clusterId: number, namespace: string, pvcName: string) {
  return getStorageVolumeDetail(clusterId, namespace, pvcName)
}

export function getStoragePVDetail(clusterId: number, name: string) {
  return request<StoragePVListItem>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/storage/pvs/${name}`,
    method: 'get'
  })
}

export function getStorageDiagnostics(clusterId: number, params?: StorageOverviewQuery) {
  return request<StorageDiagnosticsResponse>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/storage/diagnostics`,
    method: 'get',
    params
  })
}

export function getStorageClassTemplateCapabilities(clusterId: number) {
  return request<StorageClassTemplateCapabilities>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/storage/storage-classes/template-capabilities`,
    method: 'get'
  })
}

export function renderStorageClassTemplate(clusterId: number, data: StorageClassTemplateRequest) {
  return request<StorageClassTemplateRenderResponse>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/storage/storage-classes/template`,
    method: 'post',
    data
  })
}

export function dryRunStorageClassTemplate(clusterId: number, yamlText: string) {
  return request<StorageClassTemplateDryRunResponse>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/storage/storage-classes/template/dry-run`,
    method: 'post',
    data: { yaml: yamlText }
  })
}

export function applyStorageClassTemplate(clusterId: number, yamlText: string) {
  return request<StorageClassTemplateApplyResponse>({
    url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/resources/storage/storage-classes/template/apply`,
    method: 'post',
    data: { yaml: yamlText }
  })
}

// ==================== PVC Functions ====================

/**
 * 获取 PVC 列表
 */
export function getPersistentVolumeClaims(clusterId: number, namespace?: string) {
  return request<PVCInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/persistentvolumeclaims',
    method: 'get',
    params: { clusterId, namespace }
  })
}

/**
 * 获取 PVC YAML
 */
export function getPersistentVolumeClaimYAML(clusterId: number, namespace: string, name: string) {
  return request<any>({
    url: `/api/v1/plugins/kubernetes/resources/persistentvolumeclaims/${namespace}/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 更新 PVC YAML
 */
export function updatePersistentVolumeClaimYAML(clusterId: number, namespace: string, name: string, data: any) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/persistentvolumeclaims/${namespace}/${name}/yaml`,
    method: 'put',
    params: { clusterId },
    data: data
  })
}

/**
 * 删除 PVC
 */
export function deletePersistentVolumeClaim(clusterId: number, namespace: string, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/persistentvolumeclaims/${namespace}/${name}`,
    method: 'delete',
    params: { clusterId }
  })
}

/**
 * 通过 YAML 创建 PVC
 */
export function createPersistentVolumeClaimYAML(clusterId: number, namespace: string, data: any) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/persistentvolumeclaims/${namespace}/yaml`,
    method: 'post',
    params: { clusterId },
    data: data
  })
}

// ==================== PV Functions ====================

/**
 * 获取 PV 列表
 */
export function getPersistentVolumes(clusterId: number) {
  return request<PVInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/persistentvolumes',
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 获取 PV YAML
 */
export function getPersistentVolumeYAML(clusterId: number, name: string) {
  return request<any>({
    url: `/api/v1/plugins/kubernetes/resources/persistentvolumes/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 更新 PV YAML
 */
export function updatePersistentVolumeYAML(clusterId: number, name: string, data: any) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/persistentvolumes/${name}/yaml`,
    method: 'put',
    params: { clusterId },
    data: data
  })
}

/**
 * 删除 PV
 */
export function deletePersistentVolume(clusterId: number, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/persistentvolumes/${name}`,
    method: 'delete',
    params: { clusterId }
  })
}

/**
 * 通过 YAML 创建 PV
 */
export function createPersistentVolumeYAML(clusterId: number, data: any) {
  return request({
    url: '/api/v1/plugins/kubernetes/resources/persistentvolumes/yaml',
    method: 'post',
    params: { clusterId },
    data: data
  })
}

// ==================== StorageClass Functions ====================

/**
 * 获取 StorageClass 列表
 */
export function getStorageClasses(clusterId: number) {
  return request<StorageClassInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/storageclasses',
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 获取 StorageClass YAML
 */
export function getStorageClassYAML(clusterId: number, name: string) {
  return request<any>({
    url: `/api/v1/plugins/kubernetes/resources/storageclasses/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 更新 StorageClass YAML
 */
export function updateStorageClassYAML(clusterId: number, name: string, data: any) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/storageclasses/${name}/yaml`,
    method: 'put',
    params: { clusterId },
    data: data
  })
}

/**
 * 删除 StorageClass
 */
export function deleteStorageClass(clusterId: number, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/storageclasses/${name}`,
    method: 'delete',
    params: { clusterId }
  })
}

/**
 * 通过 YAML 创建 StorageClass
 */
export function createStorageClassYAML(clusterId: number, data: any) {
  return request({
    url: '/api/v1/plugins/kubernetes/resources/storageclasses/yaml',
    method: 'post',
    params: { clusterId },
    data: data
  })
}

// ==================== ResourceQuota ====================

export interface ResourceQuotaInfo {
  name: string
  namespace: string
  requestsCpu?: string
  requestsMemory?: string
  limitsCpu?: string
  limitsMemory?: string
  age: string
  createdAt?: string
}

/**
 * 获取 ResourceQuota 列表
 */
export function getResourceQuotas(clusterId: number, namespace?: string) {
  return request<ResourceQuotaInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/resourcequotas',
    method: 'get',
    params: { clusterId, namespace }
  })
}

/**
 * 获取 ResourceQuota YAML
 */
export function getResourceQuotaYAML(clusterId: number, namespace: string, name: string) {
  return request<{ items: Record<string, any> }>({
    url: `/api/v1/plugins/kubernetes/resources/resourcequotas/${namespace}/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 更新 ResourceQuota YAML
 */
export function updateResourceQuotaYAML(clusterId: number, namespace: string, name: string, yaml: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/resourcequotas/${namespace}/${name}/yaml`,
    method: 'put',
    data: { clusterId, yaml }
  })
}

/**
 * 删除 ResourceQuota
 */
export function deleteResourceQuota(clusterId: number, namespace: string, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/resourcequotas/${namespace}/${name}`,
    method: 'delete',
    data: { clusterId }
  })
}

// ==================== LimitRange ====================

export interface LimitRangeInfo {
  name: string
  namespace: string
  type?: string
  resource?: string
  min?: string
  max?: string
  defaultLimit?: string
  defaultRequest?: string
  maxLimitRequestRatio?: string
  age: string
}

/**
 * 获取 LimitRange 列表
 */
export function getLimitRanges(clusterId: number, namespace?: string) {
  return request<LimitRangeInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/limitranges',
    method: 'get',
    params: { clusterId, namespace }
  })
}

/**
 * 获取 LimitRange YAML
 */
export function getLimitRangeYAML(clusterId: number, namespace: string, name: string) {
  return request<{ items: Record<string, any> }>({
    url: `/api/v1/plugins/kubernetes/resources/limitranges/${namespace}/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 更新 LimitRange YAML
 */
export function updateLimitRangeYAML(clusterId: number, namespace: string, name: string, yaml: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/limitranges/${namespace}/${name}/yaml`,
    method: 'put',
    data: { clusterId, yaml }
  })
}

/**
 * 删除 LimitRange
 */
export function deleteLimitRange(clusterId: number, namespace: string, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/limitranges/${namespace}/${name}`,
    method: 'delete',
    data: { clusterId }
  })
}

// ==================== HorizontalPodAutoscaler ====================

export interface HPAInfo {
  name: string
  namespace: string
  referenceTarget?: string
  minReplicas?: number
  maxReplicas?: number
  currentReplicas?: number
  targetCPU?: string
  targetMemory?: string
  age: string
  createdAt?: string
}

/**
 * 获取 HPA 列表
 */
export function getHorizontalPodAutoscalers(clusterId: number, namespace?: string) {
  return request<HPAInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/horizontalpodautoscalers',
    method: 'get',
    params: { clusterId, namespace }
  })
}

/**
 * 获取 HPA YAML
 */
export function getHorizontalPodAutoscalerYAML(clusterId: number, namespace: string, name: string) {
  return request<{ items: Record<string, any> }>({
    url: `/api/v1/plugins/kubernetes/resources/horizontalpodautoscalers/${namespace}/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 更新 HPA YAML
 */
export function updateHorizontalPodAutoscalerYAML(clusterId: number, namespace: string, name: string, yaml: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/horizontalpodautoscalers/${namespace}/${name}/yaml`,
    method: 'put',
    data: { clusterId, yaml }
  })
}

/**
 * 删除 HPA
 */
export function deleteHorizontalPodAutoscaler(clusterId: number, namespace: string, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/horizontalpodautoscalers/${namespace}/${name}`,
    method: 'delete',
    data: { clusterId }
  })
}

// ==================== PodDisruptionBudget ====================

export interface PDBInfo {
  name: string
  namespace: string
  minAvailable?: string
  maxUnavailable?: string
  allowedDisruptions?: number
  currentHealthy?: number
  desiredHealthy?: number
  age: string
  createdAt?: string
}

/**
 * 获取 PodDisruptionBudget 列表
 */
export function getPodDisruptionBudgets(clusterId: number, namespace?: string) {
  return request<PDBInfo[]>({
    url: '/api/v1/plugins/kubernetes/resources/poddisruptionbudgets',
    method: 'get',
    params: { clusterId, namespace }
  })
}

/**
 * 获取 PodDisruptionBudget YAML
 */
export function getPodDisruptionBudgetYAML(clusterId: number, namespace: string, name: string) {
  return request<{ items: Record<string, any> }>({
    url: `/api/v1/plugins/kubernetes/resources/poddisruptionbudgets/${namespace}/${name}/yaml`,
    method: 'get',
    params: { clusterId }
  })
}

/**
 * 更新 PodDisruptionBudget YAML
 */
export function updatePodDisruptionBudgetYAML(clusterId: number, namespace: string, name: string, yaml: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/poddisruptionbudgets/${namespace}/${name}/yaml`,
    method: 'put',
    data: { clusterId, yaml }
  })
}

/**
 * 删除 PodDisruptionBudget
 */
export function deletePodDisruptionBudget(clusterId: number, namespace: string, name: string) {
  return request({
    url: `/api/v1/plugins/kubernetes/resources/poddisruptionbudgets/${namespace}/${name}`,
    method: 'delete',
    data: { clusterId }
  })
}

export function testExistingLokiConnection(clusterId: number, data: LoggingBindParams) {
 return request<LoggingStatus>({url: `${loggingWorkbenchBase(clusterId)}/connection/test`, method:'post',data,skipErrorMessage:true})
}
export function saveExistingLokiConnection(clusterId: number, data: LoggingBindParams, expectedGeneration: number) {
 return request<LoggingStatus>({url: `${loggingWorkbenchBase(clusterId)}/connection`, method:'put',data:{...data,expectedGeneration},skipErrorMessage:true})
}
