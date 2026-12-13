import request from '@/utils/request'

// ==================== 类型定义 ====================

export interface NginxSource {
  id?: number
  name: string
  type: 'host' | 'k8s_ingress'
  description?: string
  status: number
  hostId?: number
  logPath?: string
  logFormat?: string
  clusterId?: number
  namespace?: string
  ingressName?: string
  k8sPodSelector?: string
  k8sContainerName?: string
  logFormatConfig?: string
  parserConfigId?: number
  geoEnabled?: boolean
  sessionEnabled?: boolean
  sessionTimeoutMinutes?: number
  visitorKeyStrategy?: string
  visitorKeyHeader?: string
  visitorKeyCookie?: string
  realIpEnabled?: boolean
  realIpHeaderPriority?: string
  realIpXffMode?: string
  trustedProxyCidrs?: string
  maskIpEnabled?: boolean
  maskQueryEnabled?: boolean
  sensitiveQueryKeys?: string
  collectInterval: number
  retentionDays: number
  retentionAutoCleanupEnabled?: boolean
  retentionCleanupIntervalHour?: number
  lastRetentionCleanupAt?: string
  nextRetentionCleanupAt?: string
  lastCollectAt?: string
  lastCollectLogs?: number
  lastError?: string
  lastFileSize?: number
  lastFileOffset?: number
  lastFileInode?: number
  createdAt?: string
  updatedAt?: string
}

export interface NginxSecurityActionRule {
  id?: number
  sourceId?: number
  action: 'ignore' | 'blacklist'
  scope: 'ip' | 'uri' | 'feature'
  value: string
  reason?: string
  enabled: boolean
  expiresAt?: string
  createdBy?: number
  createdAt?: string
  updatedAt?: string
}

export interface NginxSourceHealth {
  sourceId: number
  sourceName: string
  status: 'healthy' | 'warning' | 'failed' | 'stale' | 'disabled' | 'running'
  storedStatus?: string
  isLocked: boolean
  collectInterval: number
  nextCollectAt?: string
  lastBatchId?: number
  lastCollectAt?: string
  lastSuccessAt?: string
  lastFailureAt?: string
  consecutiveFailures: number
  lastBytesRead: number
  lastLineTotal: number
  lastLineParsed: number
  lastLineInserted: number
  lastLineDuplicate: number
  lastLineFailed: number
  currentOffset: number
  currentInode: number
  logFileSize: number
  collectDelaySeconds: number
  parseFailureRate: number
  lastError?: string
  lockOwner?: string
  lockExpiresAt?: string
  lastBatch?: NginxCollectTask
  checkpoints?: NginxCollectCheckpoint[]
}

export interface NginxCollectCheckpoint {
  id: number
  sourceId: number
  sourceIdentity: string
  filePath: string
  fileInode: number
  fileSize: number
  lastOffset: number
  lastLineHash?: string
  lastCollectAt?: string
  updatedAt?: string
}

export interface NginxCollectTask {
  id: number
  sourceId: number
  sourceName?: string
  triggerType: string
  status: string
  progress: number
  filePath: string
  fileInode: number
  fileSize: number
  offsetStart: number
  offsetEnd: number
  bytesRead: number
  lineTotal: number
  lineParsed: number
  lineInserted: number
  lineDuplicate: number
  lineFailed: number
  errorMessage?: string
  startedAt: string
  finishedAt?: string
  durationSeconds: number
}

export interface ParserTestResult {
  success: boolean
  logFormat: string
  error?: string
  fields?: Record<string, any>
  classification?: Record<string, any>
  userAgent?: Record<string, any>
}

export interface NginxParserConfig {
  id: number
  sourceId: number
  name: string
  parserType: string
  formatText?: string
  jsonMapping?: string
  version: number
  enabled: boolean
  testLine?: string
  testStatus?: string
  testError?: string
  lastTestAt?: string
  createdBy?: number
  createdAt?: string
  updatedAt?: string
}

export interface BackfillResult {
  sourceId: number
  filePath: string
  fileSize: number
  fileInode: number
  startOffset: number
  endOffset: number
  bytesRead: number
  lineTotal: number
  lineParsed: number
  lineMatched: number
  lineInserted: number
  lineDuplicate: number
  lineFailed: number
  aggregationRun: boolean
  startTime?: string
  endTime?: string
}

export interface BackfillResponse {
  dryRun: boolean
  warning?: string
  task?: NginxCollectTask
  result: BackfillResult
}

export interface AggregationRebuildResult {
  sourceId: number
  startTime: string
  endTime: string
  sourceTable?: string
  sourceRows: number
  factRows?: number
  legacyRows?: number
  existingHourlyRows: number
  existingDailyRows: number
  rebuiltHourlyRows: number
  rebuiltDailyRows: number
  rebuiltLegacyHourlyRows: number
  rebuiltLegacyDailyRows: number
  affectedHourBuckets: number
  affectedDateBuckets: number
}

export interface AggregationRebuildResponse {
  dryRun: boolean
  task?: NginxCollectTask
  result: AggregationRebuildResult
}

export interface SemanticBackfillResult {
  sourceId: number
  startTime: string
  endTime: string
  factRows: number
  changedRows: number
  includePvRows: number
  includeSessionRows: number
  includeSecurityRows: number
  includeErrorRows: number
  securityEventRows: number
  sessionRebuildRecommended: boolean
  sessionRebuildRun: boolean
  sessionRebuildJobId?: number
  sessionRebuildError?: string
  aggregationRun: boolean
  aggregationError?: string
}

export interface SemanticBackfillResponse {
  dryRun: boolean
  task?: NginxCollectTask
  result: SemanticBackfillResult
}

export interface RetentionCleanupResult {
 deletionExecutionEnabled?: boolean
 legacyStoredRows?: number
 dailyRows?: number
 securityHighRows?: number
 securityCutoff?: string
 securityHighCutoff?: string
 sessionCutoff?: string
 dailyCutoff?: string
  sourceId: number
  retentionDays: number
  detailCutoff: string
  hourlyCutoff: string
  taskCutoff: string
  parseFailureCutoff: string
  legacyAccessLogRows: number
  factAccessLogRows: number
  legacyHourlyRows: number
  aggHourlyRows: number
  aggDomainDailyRows?: number
  sessionRows: number
  sessionRebuildJobRows: number
  securityEventRows?: number
  securityActionRows?: number
  securityActionExecutionRows?: number
  collectBatchRows: number
  parseFailureRows?: number
  importAuditRows?: number
  exportAuditRows?: number
  reportTaskRows?: number
  reportSubscriptionAuditRows?: number
  retentionAuditRows?: number
  policyAuditRows?: number
  totalRows: number
  deletedRows: number
}

export interface RetentionCleanupResponse {
  dryRun: boolean
  task?: NginxCollectTask
  result: RetentionCleanupResult
}

export interface NginxRetentionPolicy {
  id: number
  name: string
  status: number
  retentionDays: number
 securityRetentionDays?: number
 securityHighRetentionDays?: number
 sessionRetentionDays?: number
 hourlyRetentionDays?: number
 dailyRetentionDays?: number
 taskRetentionDays?: number
  parseFailureRetentionDays: number
  retentionAutoCleanupEnabled: boolean
  nextRetentionCleanupAt?: string
  excludeAgentLogSuccess: boolean
  cleanupStatus: string
  cleanupStartedAt?: string
  cleanupRowsDeleted: number
}

export const getNginxRetentionPolicies = (page: number) =>
  request.get<{ list: NginxRetentionPolicy[]; total: number; page: number; pageSize: number; deletionExecutionEnabled?: boolean }>(
    '/api/v1/plugins/nginx/cleanup/policies', { params: { page } }
  )

export const saveNginxRetentionPolicies = (data: {
  sourceIds: number[]
  retentionDays?: number
 securityRetentionDays?: number
 securityHighRetentionDays?: number
 sessionRetentionDays?: number
 hourlyRetentionDays?: number
 dailyRetentionDays?: number
 taskRetentionDays?: number
  parseFailureRetentionDays?: number
  autoCleanupEnabled?: boolean
  excludeAgentLogSuccess?: boolean
}) => request.put('/api/v1/plugins/nginx/cleanup/policies', data)

export interface NginxExportAudit {
  id: number
  sourceId: number
  userId: number
  username?: string
  exportType: string
  format: string
  rawExport: boolean
  maskedExport: boolean
  filterSummary?: string
  rowCount: number
  status: string
  errorMessage?: string
  startedAt: string
  finishedAt?: string
  expiresAt?: string
  createdAt?: string
}

export interface NginxAlertRule {
  id?: number
  name: string
  sourceId?: number
  metric: string
  operator: string
  threshold: number
  windowMinutes: number
  cooldownMinutes?: number
  severity: string
  enabled: boolean
  channelIds?: string
  silencedUntil?: string
  lastValue?: number
  lastTriggeredAt?: string
  lastEvaluatedAt?: string
  lastError?: string
  createdAt?: string
  updatedAt?: string
}

export interface NginxImportAudit {
  id: number
  sourceId: number
  userId: number
  importType: string
  filePath: string
  fileSize: number
  fileHash?: string
  dryRun: boolean
  status: string
  collectBatchId?: number
  lineTotal: number
  lineParsed: number
  lineInserted: number
  lineDuplicate: number
  lineFailed: number
  errorMessage?: string
  startedAt: string
  finishedAt?: string
  createdAt: string
}

export interface NginxPolicyChangeAudit {
  id: number
  sourceId: number
  userId: number
  action: string
  field: string
  before?: string
  after?: string
  createdAt: string
}

export interface NginxSecurityActionExecution {
  id: number
  ruleId: number
  sourceId?: number
  action: string
  scope: string
  value: string
  provider: string
  mode: string
  dryRun: boolean
  status: string
  requestBody?: string
  responseBody?: string
  errorMessage?: string
  executedBy?: number
  startedAt: string
  finishedAt?: string
  createdAt: string
}

export interface NginxReportSubscription {
  id?: number
  name: string
  sourceId: number
  period: string
  sendTime: string
  channelIds?: string
  attachmentFormats?: string
  retryEnabled?: boolean
  maxRetryCount?: number
  retryBackoffMinutes?: number
  enabled: boolean
  lastRunAt?: string
  nextRunAt?: string
  lastStatus?: string
  lastError?: string
  createdBy?: number
  createdAt?: string
  updatedAt?: string
}

export interface NginxReportTask {
  id: number
  subscriptionId: number
  sourceId: number
  period: string
  reportDate: string
  status: string
  channelSummary?: string
  errorMessage?: string
  summary?: string
  attachmentFormats?: string
  retryOfTaskId?: number
  retryCount?: number
  nextRetryAt?: string
  startedAt: string
  finishedAt?: string
  createdAt?: string
}

export interface NginxReportSubscriptionAudit {
  id: number
  subscriptionId: number
  sourceId: number
  action: string
  userId: number
  before?: string
  after?: string
  createdAt: string
}

export interface NginxParseFailureSample {
  id: number
  sourceId: number
  collectBatchId: number
  parserConfigId?: number
  parserConfigVersion: number
  filePath: string
  fileInode: number
  lineOffset: number
  lineHash: string
  rawLine: string
  failureReason: string
  status: string
  resolvedParserConfigId?: number
  resolvedAt?: string
  createdAt: string
}

export interface NginxRetentionCleanupAudit {
  id: number
  sourceId: number
  mode: string
  collectBatchId: number
  retentionDays: number
  detailCutoff: string
  hourlyCutoff: string
  taskCutoff: string
  rowsMatched: number
  rowsDeleted: number
  status: string
  errorMessage?: string
  startedAt: string
  finishedAt?: string
  createdAt: string
}

export interface NginxAlertHistory {
  id: number
  alertType: string
  resourceType: string
  resourceId: number
  resourceName: string
  metric: string
  severity: string
  currentValue?: number
  thresholdValue?: number
  alertRuleId?: number
  status: string
  message: string
  channelType?: string
  errorMsg?: string
  sentAt: string
  createdAt: string
}

export interface NginxTopDomain {
  host: string
  requestCount: number
  pvCount: number
  status4xx: number
  status5xx: number
  avgRequestSec: number
  bandwidth: number
}

export interface NginxDomainCompareRow {
  sourceId: number
  sourceName: string
  host: string
  requestCount: number
  pvCount: number
  uniqueIps: number
  status4xx: number
  status5xx: number
  bandwidth: number
  avgRequestSec: number
}

export interface NginxSessionPathAggregation {
  path: string
  sessionCount: number
  stepCount: number
}

export interface NginxAnomalySession {
  sessionId: string
  requestCount: number
  status4xx: number
  status5xx: number
  slowCount: number
  maxRequestSec: number
  firstSeenAt: string
  lastSeenAt: string
}

export interface NginxAccessLog {
  id: number
  sourceId: number
  timestamp: string
  remoteAddr: string
  originalRemoteAddr?: string
  realIpSource?: string
  remoteUser?: string
  request: string
  method: string
  uri: string
  protocol: string
  status: number
  bodyBytesSent: number
  httpReferer?: string
  httpUserAgent?: string
  requestTime: number
  upstreamTime?: number
  host: string
  ingressName?: string
  serviceName?: string
  createdAt: string
}

export interface AccessLogView {
  id: number
  timestamp: string
  remoteAddr: string
  country?: string
  city?: string
  method: string
  uri: string
  host: string
  protocol: string
  status: number
  bodyBytesSent: number
  requestTime: number
  httpReferer?: string
  browser?: string
  os?: string
  deviceType?: string
  isBot?: boolean
}

export interface NginxDailyStats {
  id: number
  sourceId: number
  date: string
  totalRequests: number
  uniqueVisitors: number
  totalBandwidth: number
  avgResponseTime: number
  requestTimingAvailable?: boolean
  requestTimingObserved?: boolean
  status2xx: number
  status3xx: number
  status4xx: number
  status5xx: number
  topURIs?: string
  topIPs?: string
  topReferers?: string
  topUserAgents?: string
  createdAt: string
  updatedAt: string
}

export interface NginxHourlyStats {
  id: number
  sourceId: number
  hour: string
  totalRequests: number
  uniqueVisitors: number
  totalBandwidth: number
  avgResponseTime: number
  status2xx: number
  status3xx: number
  status4xx: number
  status5xx: number
  createdAt: string
}

export interface OverviewStats {
  totalSources: number
  activeSources: number
  todayRequests: number
  todayVisitors: number
  todayBandwidth: number
  todayPv?: number
  todayErrorRate: number
  avgResponseTime?: number
  requestsTrend?: TrendPoint[]
  bandwidthTrend?: TrendPoint[]
  statusDistribution: Record<string, number>
}

export interface TrendPoint {
  time: string
  value: number
}

export interface TimeSeriesPoint {
  time: string
  requests: number
  bandwidth: number
  uniqueIps: number
  avgResponseTime: number
  errorRate: number
}

export interface GeoStats {
  country: string
  province?: string
  city?: string
  count: number
  percent: number
}

export interface BrowserStats {
  browser: string
  version?: string
  count: number
  percent: number
}

export interface DeviceStats {
  deviceType: string
  count: number
  percent: number
}

export interface TopIPWithGeo {
  ip: string
  country?: string
  province?: string
  city?: string
  count: number
}

export interface NginxPerformanceTrendPoint {
  time: string
  requests: number
  slowRequests: number
  avgResponseTime: number
  p95ResponseTime: number
}

export interface NginxStatusLatencyItem {
  statusGroup: string
  requests: number
  slowRequests: number
  avgResponseTime: number
  p95ResponseTime: number
  maxResponseTime: number
}

export interface NginxTopSlowURI {
  uri: string
  host?: string
  requests: number
  slowRequests: number
  slowRate: number
  avgResponseTime: number
  p95ResponseTime: number
  maxResponseTime: number
  slowThreshold: number
}

export interface NginxPerformanceSummary {
  sourceTable: string
  startTime: string
  endTime: string
  totalRequests: number
  avgResponseTime: number
  p50ResponseTime: number
  p90ResponseTime: number
  p95ResponseTime: number
  p99ResponseTime: number
  maxResponseTime: number
  slowThreshold: number
  slowRequestCount: number
  slowRequestRate: number
  upstreamSlowCount: number
  topSlowUris: NginxTopSlowURI[]
  statusLatency: NginxStatusLatencyItem[]
  trend: NginxPerformanceTrendPoint[]
}

export interface NginxSecurityFeatureItem {
  feature: string
  count: number
}

export interface NginxAttackIPItem {
  ip: string
  country?: string
  requests: number
  status4xx: number
  status5xx: number
  features: string[]
  firstSeen: string
  lastSeen: string
}

export interface NginxAttackPathItem {
  uri: string
  requests: number
  features: string[]
}

export interface NginxSecurityTrendPoint {
  time: string
  count: number
}

export interface NginxSecuritySummary {
  sourceTable: string
  startTime: string
  endTime: string
  totalRequests: number
  suspiciousRequests: number
  suspiciousRate: number
  attackIpCount: number
  badRequestCount: number
  probeCount: number
  sensitivePathHits: number
  high404IpCount: number
  scannerUaHits: number
  overseasRequests: number
  featureDistribution: NginxSecurityFeatureItem[]
  securityEventDistribution: NginxSecurityFeatureItem[]
  topAttackIps: NginxAttackIPItem[]
  topAttackPaths: NginxAttackPathItem[]
  timeDistribution: NginxSecurityTrendPoint[]
  actionRules?: NginxSecurityActionRule[]
  blacklistRules?: NginxSecurityActionRule[]
  ignoredRules?: NginxSecurityActionRule[]
}

export interface NginxSessionSummary {
  sourceId: number
  startTime: string
  endTime: string
  sessionCount: number
  visitorCount: number
  newVisitorCount: number
  returningVisitorCount: number
  newVisitorRate: number
  returningVisitorRate: number
  bounceCount: number
  bounceRate: number
  avgSessionDuration: number
  avgPagesPerSession: number
  totalPageViews: number
  totalSessionRequests: number
  trackedFactCount: number
  untrackedFactCount: number
  sessionEnabledSourceCount: number
}

export interface NginxSessionItem {
  id: number
  sourceId: number
  sourceName: string
  sessionKey: string
  visitorKeyHash: string
  visitorKeyType: string
  startedAt: string
  lastSeenAt: string
  durationSeconds: number
  requestCount: number
  pageViewCount: number
  entryUrl: string
  exitUrl: string
  referer: string
  ip: string
  userAgent: string
  deviceType: string
  status: string
  isBounce: boolean
  isBot: boolean
}

export interface NginxSessionPathItem {
  seq: number
  time: string
  method: string
  url: string
  status: number
  requestTime: number
  bodyBytesSent: number
  referer: string
  requestType: string
  isPv: boolean
  isStaticAsset: boolean
  isApiRequest: boolean
  isHealthCheck: boolean
  isBot: boolean
  collectBatchId: number
  factId: number
}

export interface NginxSessionRebuildJob {
  id: number
  sourceId: number
  status: string
  startTime: string
  endTime: string
  scanStartTime: string
  timeoutMinutes: number
  factRows: number
  updatedFactRows: number
  sessionRows: number
  visitorRows: number
  errorMessage?: string
  startedAt: string
  finishedAt?: string
}

// ==================== 数据源管理 ====================

// 获取数据源列表
export const getNginxSources = (params?: { page?: number; pageSize?: number; type?: string; status?: number; clusterId?: number; namespace?: string }) => {
  return request.get('/api/v1/plugins/nginx/sources', { params })
}

// 获取数据源详情
export const getNginxSource = (id: number) => {
  return request.get(`/api/v1/plugins/nginx/sources/${id}`)
}

// 创建数据源
export const createNginxSource = (data: NginxSource) => {
  return request.post('/api/v1/plugins/nginx/sources', data)
}

// 更新数据源
export const updateNginxSource = (id: number, data: NginxSource) => {
  return request.put(`/api/v1/plugins/nginx/sources/${id}`, data)
}

// 删除数据源
export const deleteNginxSource = (id: number) => {
  return request.delete(`/api/v1/plugins/nginx/sources/${id}`)
}

// 获取数据源采集健康状态
export const getNginxSourceHealth = (id: number) => {
  return request.get<NginxSourceHealth>(`/api/v1/plugins/nginx/sources/${id}/health`)
}

// 手动采集单个数据源
export const collectNginxSource = (id: number) => {
  return request.post(`/api/v1/plugins/nginx/sources/${id}/collect`)
}

// ==================== 概况统计 ====================

// 获取概况统计
export const getNginxOverview = () => {
  return request.get('/api/v1/plugins/nginx/overview')
}

// 获取请求趋势
export const getNginxRequestsTrend = (params?: { sourceId?: number; hours?: number }) => {
  return request.get('/api/v1/plugins/nginx/overview/trend', { params })
}

// ==================== 概况页面新增接口 ====================

// 核心指标类型
export interface CoreMetrics {
  today: MetricSet
  yesterday: MetricSet
  predictToday: MetricSet
  yesterdayNow: MetricSet
}

export interface MetricSet {
  statusHits: number
  pv: number
  uv: number
  realtimeOps: number
  peakOps: number
  status2xx: number
  status3xx: number
  status4xx: number
  status5xx: number
}

export interface VisitorComparison {
  todayNew: number
  todayReturning: number
  todayNewPct: number
  todayRetPct: number
  yesterdayNew: number
  yesterdayReturning: number
  yesterdayNewPct: number
  yesterdayRetPct: number
}

export interface OverviewTrendPoint {
  time: string
  pv: number
  uv: number
}

export interface RefererItem {
  domain: string
  visitors: number
}

export interface PageItem {
  path: string
  count: number
}

export interface NginxOverviewFilterParams {
  sourceId: number
  scope?: string
  domain?: string
}

// 获取活跃访客
export const getActiveVisitors = (params: number | NginxOverviewFilterParams) => {
  const requestParams = typeof params === 'number' ? { sourceId: params } : params
  return request.get('/api/v1/plugins/nginx/overview/active-visitors', { params: requestParams })
}

// 获取核心指标
export const getCoreMetrics = (params: number | NginxOverviewFilterParams) => {
  const requestParams = typeof params === 'number' ? { sourceId: params } : params
  return request.get('/api/v1/plugins/nginx/overview/core-metrics', { params: requestParams })
}

// 获取概况趋势（UV+PV）
export const getOverviewTrend = (params: { sourceId: number; mode?: 'hour' | 'day'; date?: string; scope?: string; domain?: string }) => {
  return request.get('/api/v1/plugins/nginx/overview/overview-trend', { params })
}

// 获取新老访客对比
export const getNewVsReturning = (params: number | NginxOverviewFilterParams) => {
  const requestParams = typeof params === 'number' ? { sourceId: params } : params
  return request.get('/api/v1/plugins/nginx/overview/new-vs-returning', { params: requestParams })
}

// 获取来路排行
export const getTopReferers = (params: { sourceId: number; limit?: number; scope?: string; domain?: string }) => {
  return request.get('/api/v1/plugins/nginx/overview/top-referers', { params })
}

// 获取受访页面排行
export const getTopPages = (params: { sourceId: number; limit?: number; scope?: string; domain?: string }) => {
  return request.get('/api/v1/plugins/nginx/overview/top-pages', { params })
}

// 获取入口页面排行
export const getTopEntryPages = (params: { sourceId: number; limit?: number; scope?: string; domain?: string }) => {
  return request.get('/api/v1/plugins/nginx/overview/top-entry-pages', { params })
}

// 获取概况地域分布
export const getOverviewGeo = (params: { sourceId: number; scope?: string; metricScope?: string; domain?: string }) => {
  return request.get('/api/v1/plugins/nginx/overview/geo', { params })
}

// 获取概况终端设备分布
export const getOverviewDevices = (params: number | { sourceId: number; metricScope?: string; domain?: string }) => {
  const requestParams = typeof params === 'number' ? { sourceId: params } : params
  return request.get('/api/v1/plugins/nginx/overview/devices', { params: requestParams })
}

// 获取概况页所有数据（组合接口，提升性能）
export interface OverviewAllData {
  activeVisitors: number | null
  coreMetrics: CoreMetrics | null
  trend: OverviewTrendPoint[] | null
  visitors: VisitorComparison | null
  topReferers: RefererItem[] | null
  topPages: PageItem[] | null
  topEntryPages: PageItem[] | null
  geo: GeoStats[] | null
  devices: DeviceStats[] | null
  sessionSummary: NginxSessionSummary | null
  scopeMetrics?: Record<string, number> | null
}

export const getOverviewAll = (params: { sourceId: number; trendMode?: 'hour' | 'day'; trendDate?: string; scope?: string; domain?: string; refresh?: boolean }) => {
  return request.get<OverviewAllData>('/api/v1/plugins/nginx/overview/all', { params })
}

// ==================== 数据日报 ====================

// 获取日报数据
export const getNginxDailyReport = (params: { sourceId?: number; startDate?: string; endDate?: string; host?: string }) => {
  return request.get('/api/v1/plugins/nginx/daily-report', { params })
}

// ==================== 访问明细 ====================

// 获取访问日志列表
export const getNginxAccessLogs = (params: {
  sourceId: number
  page?: number
  pageSize?: number
  startTime?: string
  endTime?: string
  remoteAddr?: string
  uri?: string
  status?: number
  method?: string
  host?: string
}) => {
  return request.get('/api/v1/plugins/nginx/access-logs', { params })
}

// 获取带维度信息的访问日志
export const getNginxLogs = (params: {
  sourceId: number
  page?: number
  pageSize?: number
  startTime?: string
  endTime?: string
  remoteAddr?: string
  uri?: string
  status?: number
  method?: string
  host?: string
}) => {
  return request.get('/api/v1/plugins/nginx/logs', { params })
}

// 获取 Top URI
export const getNginxTopURIs = (params: { sourceId: number; startTime?: string; endTime?: string; limit?: number; scope?: string }) => {
  return request.get('/api/v1/plugins/nginx/access-logs/top-uris', { params })
}

// 获取 Top IP
export const getNginxTopIPs = (params: { sourceId: number; startTime?: string; endTime?: string; limit?: number; scope?: string }) => {
  return request.get('/api/v1/plugins/nginx/access-logs/top-ips', { params })
}

export const getNginxTopDomains = (params?: { sourceId?: number; startTime?: string; endTime?: string; domain?: string; limit?: number; scope?: string }) => {
  return request.get<NginxTopDomain[]>('/api/v1/plugins/nginx/access-logs/top-domains', { params })
}

export interface NginxDomainTrendPoint {
  time: string
  host: string
  requestCount: number
  pvCount: number
  status4xx: number
  status5xx: number
  avgRequestSec: number
}

export const getNginxDomainTrend = (params?: { sourceId?: number; startTime?: string; endTime?: string; interval?: 'hour' | 'day'; domains?: string; limit?: number; scope?: string }) => {
  return request.get<NginxDomainTrendPoint[]>('/api/v1/plugins/nginx/access-logs/domain-trend', { params })
}

export const getNginxDomainCompare = (params?: {
  sourceId?: number
  sourceIds?: string
  startTime?: string
  endTime?: string
  domains?: string
  limit?: number
  scope?: string
}) => {
  return request.get<NginxDomainCompareRow[]>('/api/v1/plugins/nginx/access-logs/domain-compare', { params })
}

export const rebuildNginxDomainAggregates = (data: {
  sourceId?: number
  startTime: string
  endTime: string
  dryRun?: boolean
}) => {
  return request.post('/api/v1/plugins/nginx/access-logs/domain-aggregates/rebuild', data)
}

// ==================== 统计分析 ====================

// 获取时间序列数据
export const getNginxTimeSeries = (params?: {
  sourceId?: number
  startTime?: string
  endTime?: string
  interval?: 'hour' | 'day'
}) => {
  return request.get('/api/v1/plugins/nginx/stats/timeseries', { params })
}

// 获取地理分布统计
export const getNginxGeoDistribution = (params?: {
  sourceId?: number
  startTime?: string
  endTime?: string
  level?: 'country' | 'province' | 'city'
}) => {
  return request.get('/api/v1/plugins/nginx/stats/geo', { params })
}

// 获取浏览器分布统计
export const getNginxBrowserDistribution = (params?: {
  sourceId?: number
  startTime?: string
  endTime?: string
}) => {
  return request.get('/api/v1/plugins/nginx/stats/browsers', { params })
}

// 获取设备分布统计
export const getNginxDeviceDistribution = (params?: {
  sourceId?: number
  startTime?: string
  endTime?: string
}) => {
  return request.get('/api/v1/plugins/nginx/stats/devices', { params })
}

// 获取 Top URLs (新接口)
export const getNginxTopURLs = (params: { sourceId: number; startTime?: string; endTime?: string; limit?: number; scope?: string }) => {
  return request.get('/api/v1/plugins/nginx/stats/top-urls', { params })
}

// 获取 Top IPs 带地理信息
export const getNginxTopIPsWithGeo = (params: { sourceId: number; startTime?: string; endTime?: string; limit?: number; scope?: string }) => {
  return request.get('/api/v1/plugins/nginx/stats/top-ips', { params })
}

// 获取性能分析摘要
export const getNginxPerformanceSummary = (params?: {
  sourceId?: number
  startTime?: string
  endTime?: string
  slowThreshold?: number
}) => {
  return request.get<NginxPerformanceSummary>('/api/v1/plugins/nginx/performance/summary', { params })
}

// 获取安全分析摘要
export const getNginxSecuritySummary = (params?: {
  sourceId?: number
  startTime?: string
  endTime?: string
  high404Threshold?: number
}) => {
  return request.get<NginxSecuritySummary>('/api/v1/plugins/nginx/security/summary', { params })
}

export const getNginxSecurityActionRules = (params?: { sourceId?: number; action?: string; scope?: string; page?: number; pageSize?: number }) => {
  return request.get('/api/v1/plugins/nginx/security/rules', { params })
}

export const createNginxSecurityActionRule = (data: NginxSecurityActionRule) => {
  return request.post<NginxSecurityActionRule>('/api/v1/plugins/nginx/security/rules', data)
}

export const updateNginxSecurityActionRule = (id: number, data: NginxSecurityActionRule) => {
  return request.put<NginxSecurityActionRule>(`/api/v1/plugins/nginx/security/rules/${id}`, data)
}

export const deleteNginxSecurityActionRule = (id: number) => {
  return request.delete(`/api/v1/plugins/nginx/security/rules/${id}`)
}

export const getNginxSecurityActionExecutions = (params?: {
  sourceId?: number
  ruleId?: number
  status?: string
  provider?: string
  page?: number
  pageSize?: number
}) => {
  return request.get('/api/v1/plugins/nginx/security/executions', { params })
}

export const executeNginxSecurityActionRule = (id: number, data: {
  provider?: string
  mode?: string
  dryRun?: boolean
  requestBody?: Record<string, any>
}) => {
  return request.post<NginxSecurityActionExecution>(`/api/v1/plugins/nginx/security/rules/${id}/execute`, data)
}

// 获取会话摘要
export const getNginxSessionSummary = (params: {
  sourceId: number
  startDate?: string
  endDate?: string
  startTime?: string
  endTime?: string
}) => {
  return request.get<NginxSessionSummary>('/api/v1/plugins/nginx/sessions/summary', { params })
}

// 获取会话列表
export const getNginxSessions = (params?: {
  sourceId?: number
  startDate?: string
  endDate?: string
  startTime?: string
  endTime?: string
  visitorKeyHash?: string
  ip?: string
  entryUrl?: string
  exitUrl?: string
  isBounce?: boolean
  isBot?: boolean
  page?: number
  pageSize?: number
}) => {
  return request.get('/api/v1/plugins/nginx/sessions', { params })
}

// 获取会话详情
export const getNginxSessionDetail = (id: number | string) => {
  return request.get<NginxSessionItem>(`/api/v1/plugins/nginx/sessions/${id}`)
}

// 获取会话访问路径
export const getNginxSessionPath = (id: number | string) => {
  return request.get<NginxSessionPathItem[]>(`/api/v1/plugins/nginx/sessions/${id}/path`)
}

export const getNginxSessionPathAggregation = (params: {
  sourceId: number
  startDate?: string
  endDate?: string
  startTime?: string
  endTime?: string
  limit?: number
}) => {
  return request.get<{ list: NginxSessionPathAggregation[]; sourceId: number; sessionSample: number }>('/api/v1/plugins/nginx/sessions/path-aggregation', { params })
}

export const getNginxAnomalySessions = (params: {
  sourceId: number
  startDate?: string
  endDate?: string
  startTime?: string
  endTime?: string
  requestThreshold?: number
  slowThreshold?: number
}) => {
  return request.get<{ list: NginxAnomalySession[]; sourceId: number }>('/api/v1/plugins/nginx/sessions/anomalies', { params })
}

// 会话重算
export const rebuildNginxSessions = (data: {
  sourceId: number
  startDate?: string
  endDate?: string
  startTime?: string
  endTime?: string
  dryRun?: boolean
}) => {
  return request.post('/api/v1/plugins/nginx/sessions/rebuild', data)
}

// 会话重算任务
export const getNginxSessionRebuildJobs = (params?: {
  sourceId?: number
  status?: string
  page?: number
  pageSize?: number
}) => {
  return request.get('/api/v1/plugins/nginx/sessions/rebuild/jobs', { params })
}

// ==================== 日志采集 ====================

// 手动触发日志采集
export const collectNginxLogs = (sourceId?: number) => {
  const params = sourceId ? { sourceId } : {}
  return request.post('/api/v1/plugins/nginx/collect', null, { params })
}

// 获取采集任务列表
export const getNginxCollectTasks = (params?: {
  sourceId?: number
  status?: string
  triggerType?: string
  page?: number
  pageSize?: number
}) => {
  return request.get('/api/v1/plugins/nginx/collect/tasks', { params })
}

// 获取采集任务详情
export const getNginxCollectTask = (id: number) => {
  return request.get<NginxCollectTask>(`/api/v1/plugins/nginx/collect/tasks/${id}`)
}

// 重试采集任务
export const retryNginxCollectTask = (id: number) => {
  return request.post(`/api/v1/plugins/nginx/collect/tasks/${id}/retry`)
}

// 取消采集任务
export const cancelNginxCollectTask = (id: number) => {
  return request.post(`/api/v1/plugins/nginx/collect/tasks/${id}/cancel`)
}

// 测试解析规则
export const testNginxParser = (data: {
  sourceId?: number
  logFormat?: string
  line: string
  formatText?: string
  jsonMapping?: string
  visitorKeyHeader?: string
  visitorKeyCookie?: string
}) => {
  return request.post<ParserTestResult>('/api/v1/plugins/nginx/parser/test', data)
}

// 解析规则版本
export const getNginxParserConfigs = (params?: { sourceId?: number; enabled?: boolean }) => {
  return request.get('/api/v1/plugins/nginx/parser/configs', { params })
}

export const createNginxParserConfig = (data: Partial<NginxParserConfig> & { sourceId: number; name: string; parserType: string; testLine?: string }) => {
  return request.post<NginxParserConfig>('/api/v1/plugins/nginx/parser/configs', data)
}

export const updateNginxParserConfig = (id: number, data: Partial<NginxParserConfig>) => {
  return request.put<NginxParserConfig>(`/api/v1/plugins/nginx/parser/configs/${id}`, data)
}

export const testNginxParserConfig = (id: number, data?: { line?: string }) => {
  return request.post(`/api/v1/plugins/nginx/parser/configs/${id}/test`, data || {})
}

export const enableNginxParserConfig = (id: number) => {
  return request.post(`/api/v1/plugins/nginx/parser/configs/${id}/enable`)
}

export const getNginxParseFailureSamples = (params?: {
  sourceId?: number
  collectBatchId?: number
  status?: string
  page?: number
  pageSize?: number
}) => {
  return request.get('/api/v1/plugins/nginx/parser/failures', { params })
}

export const retryNginxParseFailureSample = (id: number) => {
  return request.post(`/api/v1/plugins/nginx/parser/failures/${id}/retry`)
}

export const replayNginxParseFailureSamples = (data: {
  sourceId: number
  collectBatchId?: number
  limit?: number
  rebuildAggregation?: boolean
  dryRun?: boolean
}) => {
  return request.post('/api/v1/plugins/nginx/parser/failures/replay', data)
}

// 聚合重算
export const rebuildNginxAggregation = (data: {
  sourceId: number
  startDate?: string
  endDate?: string
  startTime?: string
  endTime?: string
  dryRun?: boolean
}) => {
  return request.post<AggregationRebuildResponse>('/api/v1/plugins/nginx/aggregation/rebuild', data)
}

// 事实日志统计口径回填
export const backfillNginxSemantics = (data: {
  sourceId: number
  startDate?: string
  endDate?: string
  startTime?: string
  endTime?: string
  dryRun?: boolean
  rebuildAggregation?: boolean
  rebuildSessions?: boolean
}) => {
  return request.post<SemanticBackfillResponse>('/api/v1/plugins/nginx/semantic/backfill', data)
}

// 数据保留清理
export const cleanupNginxRetention = (data: {
  sourceId: number
  retentionDays?: number
  dryRun?: boolean
}) => {
  return request.post<RetentionCleanupResponse>('/api/v1/plugins/nginx/cleanup/retention', data)
}

// 历史补采
export const backfillNginxSource = (sourceId: number, data: {
  filePath?: string
  startOffset?: number
  endOffset?: number
  startTime?: string
  endTime?: string
  dryRun?: boolean
  rebuildAggregation?: boolean
}) => {
  return request.post<BackfillResponse>(`/api/v1/plugins/nginx/sources/${sourceId}/backfill`, data)
}

export const importNginxAccessLogFile = (sourceId: number, data: FormData) => {
  return request.post<BackfillResponse>(`/api/v1/plugins/nginx/sources/${sourceId}/import-file`, data, {
    headers: { 'Content-Type': 'multipart/form-data' },
  })
}

export const importNginxAccessLogPath = (sourceId: number, data: {
  filePath: string
  startTime?: string
  endTime?: string
  dryRun?: boolean
  rebuildAggregation?: boolean
}) => {
  return request.post<BackfillResponse>(`/api/v1/plugins/nginx/sources/${sourceId}/import-path`, data)
}

export const importNginxAccessLogURL = (sourceId: number, data: {
  url: string
  startTime?: string
  endTime?: string
  dryRun?: boolean
  rebuildAggregation?: boolean
}) => {
  return request.post<BackfillResponse>(`/api/v1/plugins/nginx/sources/${sourceId}/import-url`, data)
}

export const getNginxImportAudits = (sourceId: number, params?: {
  status?: string
  importType?: string
  page?: number
  pageSize?: number
}) => {
  return request.get(`/api/v1/plugins/nginx/sources/${sourceId}/import-audits`, { params })
}

export const reconcileNginxK8sSource = (sourceId: number) => {
  return request.get(`/api/v1/plugins/nginx/sources/${sourceId}/k8s-reconcile`)
}

// 访问日志导出与审计
export const exportNginxAccessLogs = (params: {
  sourceId: number
  startTime?: string
  endTime?: string
  remoteAddr?: string
  uri?: string
  status?: number
  method?: string
  host?: string
  raw?: boolean
  limit?: number
}) => {
  return request.get<Blob>('/api/v1/plugins/nginx/access-logs/export', { params, responseType: 'blob' })
}

export const getNginxExportAudits = (params?: {
  sourceId?: number
  exportType?: string
  page?: number
  pageSize?: number
}) => {
  return request.get('/api/v1/plugins/nginx/access-logs/exports', { params })
}

// 告警规则
export const getNginxAlertRules = (params?: { sourceId?: number }) => {
  return request.get('/api/v1/plugins/nginx/alert-rules', { params })
}

export const createNginxAlertRule = (data: NginxAlertRule) => {
  return request.post<NginxAlertRule>('/api/v1/plugins/nginx/alert-rules', data)
}

export const updateNginxAlertRule = (id: number, data: NginxAlertRule) => {
  return request.put<NginxAlertRule>(`/api/v1/plugins/nginx/alert-rules/${id}`, data)
}

export const deleteNginxAlertRule = (id: number) => {
  return request.delete(`/api/v1/plugins/nginx/alert-rules/${id}`)
}

export const evaluateNginxAlertRule = (id: number) => {
  return request.post(`/api/v1/plugins/nginx/alert-rules/${id}/evaluate`)
}

export const getNginxAlertHistory = (params?: {
  sourceId?: number
  metric?: string
  status?: string
  severity?: string
  page?: number
  pageSize?: number
}) => {
  return request.get('/api/v1/plugins/nginx/alert-rules/history', { params })
}

// 报表订阅和推送任务
export const getNginxReportSubscriptions = (params?: { sourceId?: number; enabled?: boolean; page?: number; pageSize?: number }) => {
  return request.get('/api/v1/plugins/nginx/reports/subscriptions', { params })
}

export const createNginxReportSubscription = (data: NginxReportSubscription) => {
  return request.post<NginxReportSubscription>('/api/v1/plugins/nginx/reports/subscriptions', data)
}

export const updateNginxReportSubscription = (id: number, data: NginxReportSubscription) => {
  return request.put<NginxReportSubscription>(`/api/v1/plugins/nginx/reports/subscriptions/${id}`, data)
}

export const deleteNginxReportSubscription = (id: number) => {
  return request.delete(`/api/v1/plugins/nginx/reports/subscriptions/${id}`)
}

export const runNginxReportSubscription = (id: number) => {
  return request.post<NginxReportTask>(`/api/v1/plugins/nginx/reports/subscriptions/${id}/run`)
}

export const getNginxReportSubscriptionAudits = (params?: { sourceId?: number; subscriptionId?: number; action?: string; page?: number; pageSize?: number }) => {
  return request.get('/api/v1/plugins/nginx/reports/subscriptions/audits', { params })
}

export const getNginxReportTasks = (params?: { sourceId?: number; subscriptionId?: number; status?: string; page?: number; pageSize?: number }) => {
  return request.get('/api/v1/plugins/nginx/reports/tasks', { params })
}

export const retryNginxReportTask = (id: number) => {
  return request.post<NginxReportTask>(`/api/v1/plugins/nginx/reports/tasks/${id}/retry`)
}

export const exportNginxReportTask = (id: number, format: 'txt' | 'csv' | 'xlsx' | 'pdf' = 'txt') => {
  return request.get<Blob>(`/api/v1/plugins/nginx/reports/tasks/${id}/export`, { params: { format }, responseType: 'blob' })
}

// 数据保留清理任务列表
export const getNginxRetentionCleanupTasks = (params?: {
  sourceId?: number
  status?: string
  page?: number
  pageSize?: number
}) => {
  return request.get('/api/v1/plugins/nginx/cleanup/tasks', { params })
}

export const getNginxRetentionCleanupAudits = (params?: {
  sourceId?: number
  status?: string
  mode?: string
  page?: number
  pageSize?: number
}) => {
  return request.get('/api/v1/plugins/nginx/cleanup/audits', { params })
}

export const getNginxPolicyChangeAudits = (params?: {
  sourceId?: number
  field?: string
  page?: number
  pageSize?: number
}) => {
  return request.get('/api/v1/plugins/nginx/policy-audits', { params })
}

// 聚合重算任务列表
export const getNginxAggregationRebuildTasks = (params?: {
  sourceId?: number
  status?: string
  page?: number
  pageSize?: number
}) => {
  return request.get('/api/v1/plugins/nginx/aggregation/rebuild/tasks', { params })
}
