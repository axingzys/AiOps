import request from '@/utils/request'

export type CloudBillingProvider = 'aliyun' | 'tencent' | 'amap'

export interface CloudBillQuery {
  billingMonth?: string
  provider?: CloudBillingProvider | ''
  accountId?: number
  amapSourceId?: number
  product?: string
  region?: string
  keyword?: string
  matchStatus?: 'all' | 'matched' | 'unmatched' | ''
  // Only used by the resource-bill list. The overview and breakdown continue
  // to reflect all provider data, including Tencent Cloud zero-amount lines.
  includeTencentZero?: boolean
  page?: number
  pageSize?: number
}

export interface CloudBillOverview {
  billingMonth: string
  currency: string
  totalAmount: number
  originalAmount: number
  discountAmount: number
  cashAmount: number
  previousAmount: number
  monthOverMonth: number
  recordCount: number
  accountCount: number
  matchedRecordCount: number
  matchedAmount: number
  unmatchedRecordCount: number
  unmatchedAmount: number
  latestSyncedAt?: string
}

export interface CloudBillRecord {
  id: number
  cloudAccountId: number
  amapBillingSourceId?: number
  accountName?: string
  provider: CloudBillingProvider | string
  billingMonth: string
  billingDate?: string
  billingDateEnd?: string
  billingDateCount?: number
  productCode?: string
  productName?: string
  productType?: string
  region?: string
  regionName?: string
  resourceId?: string
  resourceName?: string
  billingItem?: string
  paymentMode?: string
  chargeType?: string
  projectName?: string
  costCenter?: string
  dataQualityStatus?: 'complete' | 'partial' | string
  dataQualityMessage?: string
  usageQuantity?: number
  usageUnit?: string
  freeQuota?: number
  deductionQuantity?: number
  balanceAmount?: number
  packageName?: string
  currency: string
  amount: number
  originalAmount: number
  discountAmount: number
  cashAmount: number
  paymentTime?: string
  usageStartTime?: string
  usageEndTime?: string
  servicePeriod?: string
  servicePeriodUnit?: string
  hostId?: number
  hostName?: string
  syncedAt?: string
}

export interface CloudBillBreakdown {
  dimension: string
  key: string
  name: string
  amount: number
  originalAmount: number
  discountAmount: number
  recordCount: number
}

export interface CloudBillSyncJob {
  id: number
  cloudAccountId: number
  amapBillingSourceId?: number
  accountName?: string
  provider: CloudBillingProvider | string
  billingMonth: string
  triggerType: 'manual' | 'scheduled' | 'scheduled_daily' | 'scheduled_monthly' | 'manual_aliyun_detail' | 'manual_aliyun_bill_date' | 'manual_amap' | string
  status: 'running' | 'success' | 'failed' | 'skipped' | string
  recordCount: number
  startedAt: string
  finishedAt?: string
  errorMessage?: string
  requestId?: string
  createdAt?: string
}

export interface PagedResult<T> {
  list: T[]
  total: number
  page: number
  pageSize: number
}

export interface CloudBillBreakdownResult {
  list: CloudBillBreakdown[]
  dimension: string
}

export interface CloudBillSyncRequest {
  accountIds?: number[]
  billingMonth?: string
  backfillMonths?: number
}

export interface CloudBillSyncResult {
  jobs: CloudBillSyncJob[]
  successCount: number
  failedCount: number
  skippedCount: number
}

export interface AmapBillingSource {
  id: number
  name: string
  provider: 'amap' | string
  authorizationReference: string
  cookieConfigured: boolean
  cookieUpdatedAt?: string
  cookieExpiresAt?: string
  defaultProjectName?: string
  defaultCostCenter?: string
  enabled: boolean
  autoSyncEnabled: boolean
  lastVerifiedAt?: string
  lastSyncAt?: string
  lastProbedAt?: string
  lastProbeSummary?: string
  lastError?: string
  authorizationStatus?: 'active' | 'expiring' | 'expired' | 'attention' | 'unverified' | 'disabled' | 'missing' | string
  authorizationStatusText?: string
  createdAt?: string
  updatedAt?: string
}

export interface AmapBillingSourceRequest {
  name: string
  authorizationReference: string
  // Accepted only when creating a source or deliberately rotating the
  // provider session. The API never returns this field.
  sessionCookie?: string
  cookieExpiresAt?: string
  defaultProjectName?: string
  defaultCostCenter?: string
  enabled: boolean
  autoSyncEnabled: boolean
}

export interface AmapBillingProbeResult {
  endpoint: string
  requestId?: string
  fieldPaths: string[]
  candidateRecordCount: number
  canImport: boolean
  completeMonthlySnapshot: boolean
  summary: string
  canReadServiceUsage: boolean
  serviceUsageEndpoint?: string
  serviceUsageFieldPaths?: string[]
  serviceUsageCount: number
  serviceUsageSummary?: string
}

export interface AmapBillingProbeResponse {
  source: AmapBillingSource
  probe: AmapBillingProbeResult | null
}

export interface AmapBillingSyncRequest {
  sourceIds?: number[]
  billingMonth?: string
  backfillMonths?: number
}

// Non-financial Amap service quota snapshot. These counters are intentionally
// separate from CloudBillRecord and must not be summed as CNY cost.
export interface AmapServiceUsageSnapshot {
  id: number
  amapBillingSourceId: number
  sourceName?: string
  observedDate: string
  observedAt: string
  serviceName: string
  productCode?: string
  usedQuantity: number
  totalQuantity: number
  remainingQuantity: number
  usagePercent: number
  usageUnit?: string
  purchaseChannel?: string
  availableApis?: string
  billingPeriod?: string
  expiresAt?: string
  dataQualityStatus?: string
  dataQualityMessage?: string
  sourceEndpoint?: string
}

export interface AmapServiceUsageSyncResult {
  sourceId: number
  sourceName: string
  snapshotCount: number
  observedAt?: string
  summary: string
}

export interface AliyunBillTimingApplyResult {
  matchedCount: number
  appliedCount: number
  alreadyPresentCount: number
  unmatchedCount: number
  ambiguousCount: number
  noTimingCount: number
}

export interface AliyunBillDetailAccountResult {
  cloudAccountId: number
  accountName: string
  billingMonth: string
  syncJobId?: number
  status: 'success' | 'failed' | 'skipped' | string
  summaryRecordCount: number
  summaryAmount: number
  detailRecordCount: number
  detailAmount: number
  amountDelta: number
  stagedCount: number
  validatedCount: number
  rejectedCount: number
  timingApplyResult?: AliyunBillTimingApplyResult
  providerRequestId?: string
  errorMessage?: string
}

export interface AliyunBillDetailSyncResult {
  results: AliyunBillDetailAccountResult[]
  successCount: number
  failedCount: number
  skippedCount: number
}

export interface AliyunBillDetailSyncRequest {
  accountIds: number[]
  billingMonth: string
}

export interface AliyunBillDateApplyResult {
  matchedCount: number
  appliedCount: number
  alreadyPresentCount: number
  unmatchedCount: number
  ambiguousCount: number
  invalidDateCount: number
}

export interface AliyunBillDateAccountResult {
  cloudAccountId: number
  accountName: string
  billingMonth: string
  syncJobId?: number
  status: 'success' | 'failed' | 'skipped' | string
  summaryRecordCount: number
  dailyRecordCount: number
  dateApplyResult?: AliyunBillDateApplyResult
  providerRequestId?: string
  errorMessage?: string
}

export interface AliyunBillDateSyncResult {
  results: AliyunBillDateAccountResult[]
  successCount: number
  failedCount: number
  skippedCount: number
}

export interface AliyunBillDateSyncRequest {
  accountIds: number[]
  billingMonth: string
}

export type AliyunBillOSSFileFormat = 'v2_consume_detail' | 'legacy_instance_detail'

export interface AliyunBillOSSSource {
  id: number
  name: string
  readerCloudAccountId: number
  readerAccountName?: string
  targetCloudAccountId: number
  targetAccountName?: string
  expectedAccountUid: string
  bucket: string
  endpoint: string
  pathPrefix?: string
  fileFormat: AliyunBillOSSFileFormat
  enabled: boolean
  lastScannedAt?: string
  lastImportedAt?: string
  lastError?: string
}

export interface AliyunBillOSSSourceRequest {
  name?: string
  readerCloudAccountId: number
  targetCloudAccountId: number
  expectedAccountUid: string
  bucket: string
  endpoint: string
  pathPrefix?: string
  fileFormat: AliyunBillOSSFileFormat
  enabled?: boolean
}

export interface AliyunBillOSSObject {
  key: string
  etag?: string
  versionId?: string
  size: number
  lastModified?: string
}

export interface AliyunBillOSSImport {
  id: number
  sourceId: number
  cloudAccountId: number
  billingMonth: string
  objectKey: string
  objectEtag?: string
  objectVersionId?: string
  contentSha256?: string
  fileFormat: AliyunBillOSSFileFormat
  status: string
  startedAt: string
  finishedAt?: string
  fileCount: number
  lineCount: number
  parsedCount: number
  stagedCount: number
  validatedCount: number
  rejectedCount: number
  matchedCount: number
  appliedCount: number
  alreadyPresentCount: number
  unmatchedCount: number
  ambiguousCount: number
  errorMessage?: string
}

export interface AliyunBillOSSImportResult {
  imports: AliyunBillOSSImport[]
  successCount: number
  failedCount: number
  skippedCount: number
}

export const getCloudBillOverview = (params: CloudBillQuery) => {
  return request.get<CloudBillOverview>('/api/v1/cloud-billing/overview', { params })
}

export const getCloudBillRecords = (params: CloudBillQuery) => {
  return request.get<PagedResult<CloudBillRecord>>('/api/v1/cloud-billing/records', { params })
}

export const getCloudBillBreakdown = (params: CloudBillQuery & { dimension: string; limit?: number }) => {
  return request.get<CloudBillBreakdownResult>('/api/v1/cloud-billing/breakdown', { params })
}

export const getCloudBillSyncJobs = (params: {
  billingMonth?: string
  accountId?: number
  amapSourceId?: number
  status?: string
  page?: number
  pageSize?: number
}) => {
  return request.get<PagedResult<CloudBillSyncJob>>('/api/v1/cloud-billing/sync-jobs', { params })
}

export const syncCloudBills = (data: CloudBillSyncRequest) => {
  return request.post<CloudBillSyncResult>('/api/v1/cloud-billing/sync', data, {
    timeout: 30 * 60 * 1000
  })
}

export const getAmapBillingSources = () => {
  return request.get<{ list: AmapBillingSource[] }>('/api/v1/cloud-billing/amap-sources')
}

export const createAmapBillingSource = (data: AmapBillingSourceRequest) => {
  return request.post<AmapBillingSource>('/api/v1/cloud-billing/amap-sources', data)
}

export const updateAmapBillingSource = (id: number, data: AmapBillingSourceRequest) => {
  return request.put<AmapBillingSource>(`/api/v1/cloud-billing/amap-sources/${id}`, data)
}

export const deleteAmapBillingSource = (id: number) => {
  return request.delete<void>(`/api/v1/cloud-billing/amap-sources/${id}`)
}

export const verifyAmapBillingSource = (id: number) => {
  return request.post<AmapBillingSource>(`/api/v1/cloud-billing/amap-sources/${id}/verify`, {}, {
    timeout: 30 * 1000
  })
}

export const probeAmapBillingSource = (id: number, billingMonth?: string) => {
  return request.post<AmapBillingProbeResponse>(`/api/v1/cloud-billing/amap-sources/${id}/probe`, { billingMonth })
}

export const syncAmapBilling = (data: AmapBillingSyncRequest) => {
  return request.post<CloudBillSyncResult>('/api/v1/cloud-billing/amap-sources/sync', data, {
    timeout: 120000
  })
}

export const getAmapServiceUsage = (sourceId?: number) => {
  return request.get<{ list: AmapServiceUsageSnapshot[] }>('/api/v1/cloud-billing/amap-service-usage', {
    params: sourceId ? { sourceId } : undefined
  })
}

export const syncAmapServiceUsage = (id: number) => {
  return request.post<AmapServiceUsageSyncResult>(`/api/v1/cloud-billing/amap-sources/${id}/service-usage/sync`, {}, {
    timeout: 120000
  })
}

// QueryBill has a different granularity from the regular resource snapshot.
// The backend stages and validates it before it may fill blank timing fields;
// it never writes detailed amounts into the cost overview.
export const syncAliyunBillDetails = (data: AliyunBillDetailSyncRequest) => {
  return request.post<AliyunBillDetailSyncResult>('/api/v1/cloud-billing/aliyun-details/sync', data, {
    timeout: 30 * 60 * 1000
  })
}

// DescribeInstanceBill with DAILY granularity provides a bill date at the
// resource level. It is intentionally separate from QueryBill/OSS workflows,
// which are the only paths that can provide a precise timestamp.
export const syncAliyunBillDates = (data: AliyunBillDateSyncRequest) => {
  return request.post<AliyunBillDateSyncResult>('/api/v1/cloud-billing/aliyun-bill-dates/sync', data, {
    timeout: 30 * 60 * 1000
  })
}

export const getAliyunBillOSSSources = () => {
  return request.get<{ list: AliyunBillOSSSource[] }>('/api/v1/cloud-billing/aliyun-oss-sources')
}

export const createAliyunBillOSSSource = (data: AliyunBillOSSSourceRequest) => {
  return request.post<AliyunBillOSSSource>('/api/v1/cloud-billing/aliyun-oss-sources', data)
}

export const updateAliyunBillOSSSource = (id: number, data: AliyunBillOSSSourceRequest) => {
  return request.put<AliyunBillOSSSource>(`/api/v1/cloud-billing/aliyun-oss-sources/${id}`, data)
}

export const deleteAliyunBillOSSSource = (id: number) => {
  return request.delete<void>(`/api/v1/cloud-billing/aliyun-oss-sources/${id}`)
}

export const scanAliyunBillOSSObjects = (sourceId: number, billingMonth: string) => {
  return request.post<{ list: AliyunBillOSSObject[] }>(`/api/v1/cloud-billing/aliyun-oss-sources/${sourceId}/scan`, { billingMonth }, {
    timeout: 2 * 60 * 1000
  })
}

export const getAliyunBillOSSImports = (params: { sourceId?: number; billingMonth?: string; page?: number; pageSize?: number }) => {
  return request.get<PagedResult<AliyunBillOSSImport>>('/api/v1/cloud-billing/aliyun-oss-imports', { params })
}

export const importAliyunBillOSSDetails = (data: { sourceId: number; billingMonth: string; objectKeys: string[] }) => {
  return request.post<AliyunBillOSSImportResult>('/api/v1/cloud-billing/aliyun-oss-imports', data, {
    timeout: 30 * 60 * 1000
  })
}
