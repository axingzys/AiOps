import request from '@/utils/request'

// 获取所有配置
export const getAllConfig = () => {
  return request.get('/api/v1/system/config')
}

// 获取基础配置
export const getBasicConfig = () => {
  return request.get('/api/v1/system/config/basic')
}

// 保存基础配置
export const saveBasicConfig = (data: {
  systemName: string
  systemLogo: string
  systemDescription: string
}) => {
  return request.put('/api/v1/system/config/basic', data)
}

// 获取安全配置
export const getSecurityConfig = () => {
  return request.get('/api/v1/system/config/security')
}

export const getMFAPolicy = () =>
  request.get<{ mfaEnforced: boolean }>('/api/v1/system/mfa-policy')

// 保存安全配置
export const saveSecurityConfig = (data: {
  passwordMinLength: number
  sessionTimeout: number
  enableCaptcha: boolean
  maxLoginAttempts: number
  lockoutDuration: number
  // MFA配置
  mfaEnabled: boolean
  mfaEnforced: boolean
  mfaType: string
  mfaSkipDuration: number
}) => {
  return request.put('/api/v1/system/config/security', data)
}

export interface MonitoringConfig {
  prometheusRetentionDays: number
  prometheusBaseUrl?: string
  currentPrometheusRetention?: string
}

export interface AuditLogConfig {
 criticalRetentionDays?: number
 transportRetentionDays?: number
  enabled: boolean
  retentionDays: number
  autoCleanupEnabled: boolean
  excludedPathPrefixes: string[]
}

export type DatabasePermissionMode = 'open_compat' | 'auto_compat' | 'whitelist'

export function normalizeDatabasePermissionMode(mode: unknown): DatabasePermissionMode {
  return mode === 'whitelist' || mode === 'open_compat' ? mode : 'auto_compat'
}

export interface DatabaseConfig {
  writeEnabled: boolean
  writeExplainEnabled: boolean
  ddlEnabled: boolean
  ddlHighRiskRequiresConfirm: boolean
  ddlReasonRequired: boolean
  ddlRequireBackupHint: boolean
  highRiskRequiresConfirm: boolean
  operationReasonRequired: boolean
  maxAffectedRows: number
  defaultBackupRetentionDays: number
  backupStoragePath: string
  instancePermissionMode: DatabasePermissionMode
  replicationCheckCleanupEnabled: boolean
  replicationCheckRoutineRetentionDays: number
  replicationCheckCleanupBatchSize: number
  replicationCheckCleanupMaxBatches: number
}

export const getMonitoringConfig = () => {
  return request.get('/api/v1/system/config/monitoring')
}

export const saveMonitoringConfig = (data: MonitoringConfig) => {
  return request.put('/api/v1/system/config/monitoring', data)
}

export const getAuditLogConfig = () => {
  return request.get('/api/v1/system/config/audit-log')
}

export const saveAuditLogConfig = (data: AuditLogConfig) => {
  return request.put('/api/v1/system/config/audit-log', data)
}

export interface MySQLStorageUsage {
  supported: boolean
  collectedAt?: string
  tables?: Array<{ table: string; dataIndexBytes: number; allocatedBytes: number | null; reusableBytes?: number }>
  binlog?: { enabled: boolean; retentionSeconds: number; sizeBytes: number | null; fileCount: number | null } | null
}

export const getMySQLStorageUsage = () => request.get<MySQLStorageUsage>('/api/v1/system/config/storage-usage')

export const getDatabaseConfig = () => {
  return request.get('/api/v1/system/config/database')
}

export const getDatabaseRuntimePolicy = () =>
  request.get<Partial<DatabaseConfig>>('/api/v1/system/database-policy')

export const saveDatabasePermissionMode = (mode: DatabasePermissionMode) =>
  request.put<{ mode: DatabasePermissionMode }>('/api/v1/system/config/database/permission-mode', { mode })

export const saveDatabaseConfig = ({ instancePermissionMode: _mode, ...data }: DatabaseConfig) => {
  return request.put('/api/v1/system/config/database', data)
}

// 上传Logo
export const uploadLogo = (file: File) => {
  const formData = new FormData()
  formData.append('file', file)
  return request.post('/api/v1/system/config/logo', formData, {
    headers: {
      'Content-Type': 'multipart/form-data'
    }
  })
}

// 获取公开配置（无需认证）
export const getPublicConfig = () => {
  return request.get('/api/v1/public/config')
}

// ============ LDAP 配置 ============

// LDAP 配置类型
export interface LDAPConfig {
  enabled: boolean
  host: string
  port: number
  useTls: boolean
  startTls: boolean
  skipVerify: boolean
  bindDn: string
  bindPassword: string
  baseDn: string
  userFilter: string
  attrUsername: string
  attrEmail: string
  attrRealName: string
  attrPhone: string
  defaultRoleId: number
  defaultDeptId: number
  autoCreateUser: boolean
}

// 获取LDAP配置
export const getLDAPConfig = () => {
  return request.get('/api/v1/system/config/ldap')
}

// 保存LDAP配置
export const saveLDAPConfig = (data: LDAPConfig) => {
  return request.put('/api/v1/system/config/ldap', data)
}

// 测试LDAP连接
export const testLDAPConnection = (data: LDAPConfig) => {
  return request.post('/api/v1/system/config/ldap/test', data)
}

export interface AuditRetentionPreview { dryRun: boolean; deletionExecutionEnabled: boolean; capacityDeletionEnabled?: boolean; replicaDeletionEnabled?: boolean; totalRows: number; buckets: Array<{class:string;days:number;cutoff:string;rows:number}> }
export const getAuditRetentionPreview=()=>request.get<AuditRetentionPreview>('/api/v1/system/config/audit-log/preview')

export interface DatabaseHistoryPolicy {
 capacityAutoCleanup:boolean; replicaAutoCleanup:boolean;
 capacityTrendDays:number; capacityDetailDays:number; replicaRoutineDays:number; replicaEventDays:number; replicaLegacyDays:number;
 batchSize:number; maxBatches:number;
}
export interface DatabaseHistorySettings { policy:DatabaseHistoryPolicy; deletionExecutionEnabled:boolean; capacityDeletionEnabled?:boolean; replicaDeletionEnabled?:boolean; tableDetailLimit:number }
export interface DatabaseHistoryPreview {
 dryRun:boolean; deletionExecutionEnabled:boolean; capacityDeletionEnabled?:boolean; replicaDeletionEnabled?:boolean; totalRows:number; generatedAt:string;
 buckets:Array<{kind:string;table:string;days:number;cutoff:string;rows:number;protectedRows:number;autoCleanup:boolean}>;
}
export interface HistoricalLogPreview {
 dryRun:boolean; generatedAt:string;
 buckets:Array<{kind:string;table:string;rows:number|null;storedRows?:number;protectedRows?:number;complete:boolean;reviewRequired:boolean;note:string}>;
}
export const getDatabaseHistorySettings=()=>request.get<DatabaseHistorySettings>('/api/v1/system/config/database-history')
export const saveDatabaseHistorySettings=(data:DatabaseHistoryPolicy)=>request.put<DatabaseHistorySettings>('/api/v1/system/config/database-history',data)
export const getDatabaseHistoryPreview=()=>request.get<DatabaseHistoryPreview>('/api/v1/system/config/database-history/preview',{timeout:30000})
export const getHistoricalLogPreview=()=>request.get<HistoricalLogPreview>('/api/v1/system/config/log-history-preview',{timeout:45000})
