import request from '@/utils/request'

export type CredentialCategory = 'host' | 'database' | 'middleware' | 'platform' | 'legacy' | string
export type CredentialAuthMethod =
  | 'password'
  | 'ssh_key'
  | 'windows_password'
  | 'db_password'
  | 'redis_password'
  | 'redis_acl'
  | 'basic'
  | 'bearer'
  | 'sasl_plain'
  | 'x509'
  | 'legacy'
  | string

export interface CredentialUsageSummary {
  hosts: number
  databaseInstances: number
  runnerHosts: number
  secretProfiles: number
  kubernetesScans: number
  fileBackupPolicies: number
  availabilityMonitors?: number
  networkDevices?: number
  total: number
}

export interface CredentialBinding {
  resourceType: string
  resourceId: number
  resourceName: string
  purpose: string
  targetType: string
  status: string
  lastVerifiedAt?: string
  verifyStatus?: string
}

export interface CredentialVersion {
  id?: number | string
  version?: number | string
  status?: string
  createdAt?: string
  createdBy?: string | number
  remark?: string
}

export interface CredentialValidation {
  id?: number | string
  status?: string
  targetName?: string
  message?: string
  createdAt?: string
}

export interface CredentialVerificationResult {
  status: string
  message: string
  verifiedAt: string
}

export interface CredentialAuditEvent {
  id?: number | string
  action?: string
  actionText?: string
  operator?: string
  createdAt?: string
  detail?: string
  result?: string
  operatorName?: string
  clientIp?: string
  message?: string
}

export interface CredentialRecord {
  id: number
  name: string
  protocol: string
  type: string
  typeText: string
  category: CredentialCategory
  targetType: string
  authMethod: CredentialAuthMethod
  username: string
  domain: string
  description: string
  status: string
  owner: string
  environment: string
  tags: string
  expiresAt: string
  lastVerifiedAt: string
  verifyStatus: string
  secretConfigured: boolean
  hasPassword: boolean
  hasPrivateKey: boolean
  hasPassphrase: boolean
  totalUsage: number
  hostCount: number
  usageSummary: CredentialUsageSummary
  bindings: CredentialBinding[]
  versions: CredentialVersion[]
  validations: CredentialValidation[]
  audits: CredentialAuditEvent[]
  createTime: string
  updateTime: string
}

export interface CredentialOption {
  id: number
  name: string
  category?: CredentialCategory
  targetType?: string
  authMethod?: CredentialAuthMethod
  protocol?: string
  type?: string
  typeText?: string
  username?: string
  domain?: string
  status?: string
  verifyStatus?: string
  secretConfigured?: boolean
}

export interface CredentialListResponse {
  list: Array<Partial<CredentialRecord> & Record<string, unknown>>
  total: number
  page: number
  pageSize: number
}

export interface CredentialQuery {
  page?: number
  pageSize?: number
  keyword?: string
  category?: string
  targetType?: string
  authMethod?: string
  status?: string
  verifyStatus?: string
  usageState?: string
}

export interface CredentialPayload {
  id?: number
  name: string
  category: string
  targetType: string
  authMethod: string
  protocol?: string
  type?: string
  username?: string
  domain?: string
  password?: string
  privateKey?: string
  passphrase?: string
  owner?: string
  environment?: string
  tags?: string
  expiresAt?: string | null
  status?: string
  description?: string
}

export interface RotateCredentialPayload {
  password?: string
  privateKey?: string
  passphrase?: string
  clearPassphrase?: boolean
  remark?: string
}

export const getCredentialCenterList = (params: CredentialQuery) =>
  request.get<CredentialListResponse>('/api/v1/credentials', { params })

export const getCredentialCenterDetail = (id: number) =>
  request.get<CredentialRecord>(`/api/v1/credentials/${id}`, { skipErrorMessage: true })

export const getCredentialBindings = (id: number) =>
  request.get<CredentialBinding[]>(`/api/v1/credentials/${id}/bindings`, { skipErrorMessage: true })

export const getCredentialOptions = (params: { targetType?: string; purpose?: string; protocol?: string; keyword?: string } = {}) =>
  request.get<CredentialOption[]>('/api/v1/credentials/options', { params, skipErrorMessage: true })

export const createCredentialRecord = (data: CredentialPayload) =>
  request.post<CredentialRecord>('/api/v1/credentials', data)

export const updateCredentialRecord = (id: number, data: CredentialPayload) =>
  request.put<void>(`/api/v1/credentials/${id}`, data)

export const rotateCredentialSecret = (id: number, data: RotateCredentialPayload) =>
  request.post<void>(`/api/v1/credentials/${id}/rotate`, data)

export const verifyCredentialIntegrity = (id: number) =>
  request.post<CredentialVerificationResult>(`/api/v1/credentials/${id}/verify`, {})

export const deleteCredentialRecord = (id: number) =>
  request.delete<void>(`/api/v1/credentials/${id}`)
