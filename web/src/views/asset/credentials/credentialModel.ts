import type {
  CredentialAuditEvent,
  CredentialBinding,
  CredentialPayload,
  CredentialRecord,
  CredentialUsageSummary,
  CredentialValidation,
  CredentialVersion,
  RotateCredentialPayload
} from '@/api/credential'

export type CredentialTone = 'success' | 'warning' | 'danger' | 'info' | 'primary'

export interface CredentialMeta {
  label: string
  shortLabel?: string
  tone: CredentialTone
  description?: string
}

export interface CredentialTemplate {
  key: string
  label: string
  category: string
  targetType: string
  description: string
  authMethods: string[]
  defaultAuthMethod: string
  protocol: string
}

export const categoryOrder = ['all', 'host', 'database', 'middleware', 'platform', 'legacy'] as const

export const categoryMeta: Record<string, CredentialMeta> = {
  all: { label: '全部凭据', shortLabel: '全部', tone: 'info' },
  host: { label: '主机登录', shortLabel: '主机', tone: 'primary', description: 'Linux 与 Windows 远程登录账号' },
  database: { label: '数据服务', shortLabel: '数据服务', tone: 'success', description: '数据库、缓存与搜索服务账号' },
  middleware: { label: '消息与中间件', shortLabel: '中间件', tone: 'warning', description: '消息队列与服务中间件账号' },
  platform: { label: '平台与 API', shortLabel: '平台/API', tone: 'primary', description: '虚拟化平台与 API 访问账号' },
  legacy: { label: '待分类', shortLabel: '待分类', tone: 'info', description: '历史凭据，需确认适用目标' }
}

export const targetMeta: Record<string, CredentialMeta> = {
 http:{label:'HTTP / WebSocket',tone:'primary'},mqtt:{label:'MQTT',tone:'primary'},smtp:{label:'SMTP',tone:'primary'},snmp:{label:'SNMP',tone:'primary'},proxy:{label:'HTTP / SOCKS 代理',tone:'primary'},
  linux: { label: 'Linux', tone: 'success' },
  windows: { label: 'Windows', tone: 'primary' },
  mysql: { label: 'MySQL', tone: 'warning' },
  mariadb: { label: 'MariaDB', tone: 'warning' },
  tidb: { label: 'TiDB', tone: 'primary' },
  oceanbase: { label: 'OceanBase', tone: 'primary' },
  postgresql: { label: 'PostgreSQL', shortLabel: 'PG', tone: 'primary' },
  opengauss: { label: 'openGauss', tone: 'primary' },
  kingbase: { label: 'KingbaseES', tone: 'danger' },
  dameng: { label: '达梦', tone: 'danger' },
  sqlserver: { label: 'SQL Server', tone: 'danger' },
  clickhouse: { label: 'ClickHouse', tone: 'warning' },
  oracle: { label: 'Oracle', tone: 'danger' },
  redis: { label: 'Redis', tone: 'danger' },
  mongodb: { label: 'MongoDB', tone: 'success' },
  elasticsearch: { label: 'Elasticsearch', shortLabel: 'ES', tone: 'warning' },
  opensearch: { label: 'OpenSearch', tone: 'warning' },
  kafka: { label: 'Kafka', tone: 'primary' },
  rabbitmq: { label: 'RabbitMQ', tone: 'warning' },
  rocketmq: { label: 'RocketMQ', tone: 'danger' },
  pulsar: { label: 'Pulsar', tone: 'primary' },
  activemq: { label: 'ActiveMQ', tone: 'success' },
  pve: { label: 'PVE', tone: 'warning' },
  vcenter: { label: 'vCenter / ESXi', shortLabel: 'vCenter', tone: 'success' },
  aliyun: { label: '阿里云', tone: 'warning' },
  tencent: { label: '腾讯云', tone: 'primary' },
  aws: { label: 'AWS', tone: 'warning' },
  generic: { label: '通用', tone: 'info' },
  ssh: { label: 'SSH', tone: 'info' },
  winrm: { label: 'WinRM', tone: 'primary' },
  rdp: { label: 'RDP', tone: 'danger' },
  legacy: { label: '待分类', tone: 'info' }
}

export const authMethodMeta: Record<string, CredentialMeta> = {
  password: { label: '账号密码', tone: 'warning' },
  ssh_key: { label: 'SSH 私钥', tone: 'success' },
  windows_password: { label: 'Windows 密码', tone: 'primary' },
  db_password: { label: '数据库密码', tone: 'warning' },
  redis_password: { label: 'Redis 密码', tone: 'danger' },
  redis_acl: { label: 'Redis ACL', tone: 'danger' },
  basic: { label: 'Basic Auth', tone: 'warning' },
  bearer: { label: 'Bearer Token', tone: 'primary' },
  sasl_plain: { label: 'SASL/PLAIN', tone: 'primary' },
  x509: { label: 'mTLS 证书', tone: 'success' },
  oauth2: {label:'OAuth2 Client Credentials',tone:'primary'},
  snmp_community: {label:'SNMP Community',tone:'warning'},
  snmp_v3: {label:'SNMPv3',tone:'primary'},
  key: { label: 'SSH 私钥', tone: 'success' },
  legacy: { label: '历史认证', tone: 'info' }
}

export const environmentMeta: Record<string, CredentialMeta> = {
  prod: { label: '生产', tone: 'danger' },
  production: { label: '生产', tone: 'danger' },
  staging: { label: '预发', tone: 'warning' },
  test: { label: '测试', tone: 'primary' },
  dev: { label: '开发', tone: 'success' }
}

export const credentialTemplates: CredentialTemplate[] = [
  {key:'http',label:'HTTP / WebSocket',category:'platform',targetType:'http',protocol:'ssh',description:'接口认证',authMethods:['basic','bearer','oauth2','x509'],defaultAuthMethod:'basic'},
  {key:'mqtt',label:'MQTT',category:'middleware',targetType:'mqtt',protocol:'ssh',description:'MQTT 账号',authMethods:['basic'],defaultAuthMethod:'basic'},
  {key:'smtp',label:'SMTP',category:'platform',targetType:'smtp',protocol:'ssh',description:'SMTP 账号',authMethods:['basic'],defaultAuthMethod:'basic'},
  {key:'snmp',label:'SNMP',category:'platform',targetType:'snmp',protocol:'ssh',description:'SNMP 访问认证',authMethods:['snmp_community','snmp_v3'],defaultAuthMethod:'snmp_community'},
  {key:'proxy',label:'HTTP / SOCKS 代理',category:'platform',targetType:'proxy',protocol:'ssh',description:'代理账号',authMethods:['basic'],defaultAuthMethod:'basic'},
  {
    key: 'linux', label: 'Linux 主机', category: 'host', targetType: 'linux', protocol: 'ssh',
    description: 'SSH 密码或私钥登录', authMethods: ['password', 'ssh_key'], defaultAuthMethod: 'ssh_key'
  },
  {
    key: 'windows', label: 'Windows 主机', category: 'host', targetType: 'windows', protocol: 'winrm',
    description: 'WinRM、RDP 或兼容 SSH 登录', authMethods: ['windows_password'], defaultAuthMethod: 'windows_password'
  },
  {
    key: 'mysql', label: 'MySQL', category: 'database', targetType: 'mysql', protocol: 'ssh',
    description: '数据库账号密码', authMethods: ['db_password'], defaultAuthMethod: 'db_password'
  },
  {
    key: 'mariadb', label: 'MariaDB', category: 'database', targetType: 'mariadb', protocol: 'ssh',
    description: 'MariaDB 账号密码', authMethods: ['db_password'], defaultAuthMethod: 'db_password'
  },
  {
    key: 'tidb', label: 'TiDB', category: 'database', targetType: 'tidb', protocol: 'ssh',
    description: 'TiDB 账号密码', authMethods: ['db_password'], defaultAuthMethod: 'db_password'
  },
  {
    key: 'oceanbase', label: 'OceanBase', category: 'database', targetType: 'oceanbase', protocol: 'ssh',
    description: 'OceanBase 账号密码', authMethods: ['db_password'], defaultAuthMethod: 'db_password'
  },
  {
    key: 'postgresql', label: 'PostgreSQL', category: 'database', targetType: 'postgresql', protocol: 'ssh',
    description: '数据库账号密码', authMethods: ['db_password'], defaultAuthMethod: 'db_password'
  },
  {
    key: 'opengauss', label: 'openGauss', category: 'database', targetType: 'opengauss', protocol: 'ssh',
    description: 'openGauss 账号密码', authMethods: ['db_password'], defaultAuthMethod: 'db_password'
  },
  {
    key: 'kingbase', label: 'KingbaseES', category: 'database', targetType: 'kingbase', protocol: 'ssh',
    description: 'KingbaseES 账号密码', authMethods: ['db_password'], defaultAuthMethod: 'db_password'
  },
  {
    key: 'dameng', label: '达梦', category: 'database', targetType: 'dameng', protocol: 'ssh',
    description: '达梦数据库账号密码', authMethods: ['db_password'], defaultAuthMethod: 'db_password'
  },
  {
    key: 'sqlserver', label: 'SQL Server', category: 'database', targetType: 'sqlserver', protocol: 'ssh',
    description: 'SQL Server 账号密码', authMethods: ['db_password'], defaultAuthMethod: 'db_password'
  },
  {
    key: 'clickhouse', label: 'ClickHouse', category: 'database', targetType: 'clickhouse', protocol: 'ssh',
    description: 'ClickHouse 账号密码', authMethods: ['db_password'], defaultAuthMethod: 'db_password'
  },
  {
    key: 'oracle', label: 'Oracle', category: 'database', targetType: 'oracle', protocol: 'ssh',
    description: 'Oracle 数据库账号密码', authMethods: ['db_password'], defaultAuthMethod: 'db_password'
  },
  {
    key: 'redis', label: 'Redis', category: 'database', targetType: 'redis', protocol: 'ssh',
    description: '密码或 ACL 账号', authMethods: ['redis_password', 'redis_acl'], defaultAuthMethod: 'redis_acl'
  },
  {
    key: 'mongodb', label: 'MongoDB', category: 'database', targetType: 'mongodb', protocol: 'ssh',
    description: '数据库账号密码', authMethods: ['db_password'], defaultAuthMethod: 'db_password'
  },
  {
    key: 'elasticsearch', label: 'Elasticsearch', category: 'database', targetType: 'elasticsearch', protocol: 'ssh',
    description: 'Elasticsearch Basic Auth', authMethods: ['basic'], defaultAuthMethod: 'basic'
  },
  {
    key: 'opensearch', label: 'OpenSearch', category: 'database', targetType: 'opensearch', protocol: 'ssh',
    description: 'OpenSearch Basic Auth', authMethods: ['basic'], defaultAuthMethod: 'basic'
  },
  {
    key: 'kafka', label: 'Kafka', category: 'middleware', targetType: 'kafka', protocol: 'ssh',
    description: 'SASL/PLAIN 账号', authMethods: ['sasl_plain'], defaultAuthMethod: 'sasl_plain'
  },
  {
    key: 'rabbitmq', label: 'RabbitMQ', category: 'middleware', targetType: 'rabbitmq', protocol: 'ssh',
    description: '消息队列账号密码', authMethods: ['basic'], defaultAuthMethod: 'basic'
  },
  {
    key: 'rocketmq', label: 'RocketMQ', category: 'middleware', targetType: 'rocketmq', protocol: 'ssh',
    description: 'RocketMQ AccessKey / SecretKey', authMethods: ['basic'], defaultAuthMethod: 'basic'
  },
  {
    key: 'activemq', label: 'ActiveMQ', category: 'middleware', targetType: 'activemq', protocol: 'ssh',
    description: 'ActiveMQ 账号密码', authMethods: ['basic'], defaultAuthMethod: 'basic'
  },
  {
    key: 'pulsar', label: 'Pulsar', category: 'middleware', targetType: 'pulsar', protocol: 'ssh',
    description: 'Pulsar Token / 账号认证', authMethods: ['bearer', 'sasl_plain'], defaultAuthMethod: 'bearer'
  },
  {
    key: 'pve', label: 'PVE', category: 'platform', targetType: 'pve', protocol: 'ssh',
    description: 'PVE 平台账号', authMethods: ['password'], defaultAuthMethod: 'password'
  },
  {
    key: 'vcenter', label: 'vCenter / ESXi', category: 'platform', targetType: 'vcenter', protocol: 'ssh',
    description: '虚拟化平台账号', authMethods: ['password'], defaultAuthMethod: 'password'
  },
  {
    key: 'generic', label: '通用账号', category: 'legacy', targetType: 'generic', protocol: 'ssh',
    description: '暂未归类的账号密码', authMethods: ['password', 'ssh_key'], defaultAuthMethod: 'password'
  }
]

const numberValue = (...values: unknown[]) => {
  for (const value of values) {
    const number = Number(value)
    if (Number.isFinite(number) && number >= 0) return number
  }
  return 0
}

const stringValue = (...values: unknown[]) => {
  for (const value of values) {
    if (typeof value === 'string' && value.trim()) return value.trim()
  }
  return ''
}

const booleanValue = (value: unknown): boolean | undefined => {
  if (typeof value === 'boolean') return value
  if (value === 1 || value === '1' || value === 'true') return true
  if (value === 0 || value === '0' || value === 'false') return false
  return undefined
}

const normalizeUsageSummary = (raw: Record<string, any>, hostCount: number): CredentialUsageSummary => {
  const source = raw.usageSummary || raw.usage || {}
  const summary = {
    hosts: numberValue(source.hosts, source.hostCount, hostCount),
    databaseInstances: numberValue(source.databaseInstances, source.databases, source.databaseCount),
    runnerHosts: numberValue(source.runnerHosts, source.runners, source.runnerCount),
    secretProfiles: numberValue(source.secretProfiles, source.profiles, source.secretProfileCount),
    kubernetesScans: numberValue(source.kubernetesScans, source.k8sScans, source.kubernetesScanCount),
    fileBackupPolicies: numberValue(source.fileBackupPolicies, source.backupPolicies, source.fileBackupPolicyCount),
    availabilityMonitors: numberValue(source.availabilityMonitors),
    networkDevices: numberValue(source.networkDevices),
    total: 0
  }
  const calculated = summary.hosts
    + summary.databaseInstances
    + summary.runnerHosts
    + summary.secretProfiles
    + summary.kubernetesScans
    + summary.fileBackupPolicies
    + summary.availabilityMonitors
    + summary.networkDevices
  summary.total = numberValue(raw.totalUsage, source.total, calculated)
  if (summary.total === 0 && calculated > 0) summary.total = calculated
  return summary
}

const normalizeBindings = (raw: unknown): CredentialBinding[] => {
  if (!Array.isArray(raw)) return []
  return raw.map((item: any) => ({
    resourceType: stringValue(item.resourceType, item.type, item.kind, 'unknown'),
    resourceId: numberValue(item.resourceId, item.id),
    resourceName: stringValue(item.resourceName, item.name, item.displayName, `#${item.resourceId || item.id || '-'}`),
    purpose: stringValue(item.purpose, item.role, item.usage),
    targetType: stringValue(item.targetType, item.provider, item.protocol),
    status: stringValue(item.status, 'enabled'),
    lastVerifiedAt: stringValue(item.lastVerifiedAt, item.verifiedAt),
    verifyStatus: stringValue(item.verifyStatus, item.validationStatus)
  }))
}

const normalizeVersions = (raw: unknown): CredentialVersion[] => {
  if (!Array.isArray(raw)) return []
  return raw.map((item: any) => ({
    id: item.id,
    version: item.version,
    status: stringValue(item.status, item.state),
    createdAt: stringValue(item.createdAt, item.activatedAt),
    createdBy: item.createdBy ?? item.operatorName,
    remark: stringValue(item.remark, item.message)
  }))
}

const normalizeAudits = (raw: unknown): CredentialAuditEvent[] => {
  if (!Array.isArray(raw)) return []
  return raw.map((item: any) => ({
    id: item.id,
    action: stringValue(item.action),
    actionText: stringValue(item.actionText),
    operator: stringValue(item.operator, item.operatorName),
    createdAt: stringValue(item.createdAt),
    detail: stringValue(item.detail, item.message),
    result: stringValue(item.result),
    operatorName: stringValue(item.operatorName),
    clientIp: stringValue(item.clientIp, item.clientIP),
    message: stringValue(item.message)
  }))
}

export const normalizeCredential = (input: Record<string, any>): CredentialRecord => {
  const protocol = stringValue(input.protocol, 'ssh').toLowerCase()
  const explicitCategory = stringValue(input.category).toLowerCase()
  const category = explicitCategory || (protocol === 'rdp' || protocol === 'winrm' ? 'host' : 'legacy')
  const targetType = stringValue(
    input.targetType,
    protocol === 'rdp' || protocol === 'winrm' ? 'windows' : '',
    explicitCategory ? 'generic' : 'legacy'
  ).toLowerCase()
  const type = stringValue(input.type, 'password').toLowerCase()
  const authMethod = stringValue(
    input.authMethod,
    type === 'key' ? 'ssh_key' : '',
    protocol === 'winrm' || protocol === 'rdp' ? 'windows_password' : '',
    'password'
  ).toLowerCase()
  const hostCount = numberValue(input.hostCount)
  const usageSummary = normalizeUsageSummary(input, hostCount)
  const hasPassword = booleanValue(input.hasPassword) ?? false
  const hasPrivateKey = booleanValue(input.hasPrivateKey) ?? false
  const hasPassphrase = booleanValue(input.hasPassphrase) ?? false
  const explicitSecret = booleanValue(input.secretConfigured)

  return {
    id: numberValue(input.id),
    name: stringValue(input.name, '未命名凭据'),
    protocol,
    type,
    typeText: stringValue(input.typeText, type === 'key' ? '密钥' : '密码'),
    category,
    targetType,
    authMethod,
    username: stringValue(input.username),
    domain: stringValue(input.domain),
    description: stringValue(input.description, input.remark),
    status: stringValue(input.status, 'enabled').toLowerCase(),
    owner: stringValue(input.owner),
    environment: stringValue(input.environment).toLowerCase(),
    tags: Array.isArray(input.tags) ? input.tags.join(',') : stringValue(input.tags),
    expiresAt: stringValue(input.expiresAt, input.expireAt, input.expiredAt),
    lastVerifiedAt: stringValue(input.lastVerifiedAt, input.verifiedAt),
    verifyStatus: stringValue(input.verifyStatus, input.validationStatus, 'pending').toLowerCase(),
    secretConfigured: explicitSecret ?? (hasPassword || hasPrivateKey || type === 'key' || !!stringValue(input.username)),
    hasPassword,
    hasPrivateKey,
    hasPassphrase,
    totalUsage: usageSummary.total,
    hostCount,
    usageSummary,
    bindings: normalizeBindings(input.bindings),
    versions: normalizeVersions(input.versions),
    validations: Array.isArray(input.validations) ? input.validations as CredentialValidation[] : [],
    audits: normalizeAudits(input.audits),
    createTime: stringValue(input.createTime, input.createdAt),
    updateTime: stringValue(input.updateTime, input.updatedAt, input.createTime, input.createdAt)
  }
}

export const categoryInfo = (category: string) => categoryMeta[category] || categoryMeta.legacy
export const targetInfo = (targetType: string) => targetMeta[targetType] || { label: targetType || '待分类', tone: 'info' as const }
export const authMethodInfo = (authMethod: string) => authMethodMeta[authMethod] || { label: authMethod || '未知认证', tone: 'info' as const }
export const environmentInfo = (environment: string) => environmentMeta[environment] || { label: environment || '', tone: 'info' as const }

export const credentialPrincipal = (credential: CredentialRecord) => {
  if (credential.domain && credential.username) return `${credential.domain}\\${credential.username}`
  return credential.username || '无账号标识'
}

export const credentialTags = (credential: CredentialRecord) =>
  credential.tags.split(',').map(item => item.trim()).filter(Boolean)

export const usageBreakdown = (credential: CredentialRecord) => {
  const summary = credential.usageSummary
  return [
    summary.hosts ? `主机 ${summary.hosts}` : '',
    summary.databaseInstances ? `数据库 ${summary.databaseInstances}` : '',
    summary.runnerHosts ? `Runner ${summary.runnerHosts}` : '',
    summary.secretProfiles ? `配置 ${summary.secretProfiles}` : '',
    summary.kubernetesScans ? `K8s 扫描 ${summary.kubernetesScans}` : '',
    summary.fileBackupPolicies ? `文件备份 ${summary.fileBackupPolicies}` : '',
    summary.availabilityMonitors ? `可用性监控 ${summary.availabilityMonitors}` : '',
    summary.networkDevices ? `网络设备 ${summary.networkDevices}` : ''
  ].filter(Boolean)
}

export const isCredentialExpired = (credential: CredentialRecord, now = Date.now()) => {
  if (!credential.expiresAt) return false
  const timestamp = new Date(credential.expiresAt).getTime()
  return Number.isFinite(timestamp) && timestamp < now
}

export const isCredentialExpiringSoon = (credential: CredentialRecord, now = Date.now(), days = 30) => {
  if (!credential.expiresAt) return false
  const timestamp = new Date(credential.expiresAt).getTime()
  return Number.isFinite(timestamp) && timestamp >= now && timestamp <= now + days * 24 * 60 * 60 * 1000
}

export const normalizeCredentialExpiryForRequest = (value: string): string | null => {
  const source = value.trim()
  if (!source) return null
  const normalized = /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/.test(source)
    ? source.replace(' ', 'T')
    : source
  const timestamp = new Date(normalized)
  return Number.isFinite(timestamp.getTime()) ? timestamp.toISOString() : null
}

export type CredentialSecretSlot = 'password' | 'privateKey'

export const credentialSecretSlot = (authMethod: string, legacyType = ''): CredentialSecretSlot => {
  const method = authMethod.toLowerCase()
  return method === 'ssh_key' || method === 'bearer' || method === 'x509' || (!method && legacyType === 'key')
    ? 'privateKey'
    : 'password'
}

export const credentialSecretLabel = (authMethod: string) => {
  if (authMethod === 'x509') return '客户端证书与私钥'
  if (authMethod === 'ssh_key') return '私钥'
  if (authMethod === 'bearer') return '访问令牌'
  if (authMethod === 'snmp_community') return 'Community'
  if (authMethod === 'snmp_v3') return '认证密码'
  if (authMethod === 'oauth2') return 'Client Secret'
  if (authMethod === 'sasl_plain') return 'SASL 密码'
  return '密码'
}

export const credentialSecretWriteFields = (
  authMethod: string,
  values: { password?: string; privateKey?: string; passphrase?: string },
  allowSecretWrite: boolean
): Partial<Pick<CredentialPayload, 'password' | 'privateKey' | 'passphrase'>> => {
  if (!allowSecretWrite) return {}
  if (credentialSecretSlot(authMethod) === 'privateKey') {
    return {
      ...(values.privateKey ? { privateKey: values.privateKey } : {}),
      ...(['ssh_key','snmp_v3'].includes(authMethod) && values.passphrase ? { passphrase: values.passphrase } : {}),
      ...(authMethod === 'x509' && values.password ? {password:values.password} : {})
    }
  }
  return { ...(values.password ? {password:values.password}:{}), ...(authMethod==='snmp_v3'&&values.passphrase?{passphrase:values.passphrase}:{}) }
}

export const credentialRotationSecretWriteFields = (
  authMethod: string,
  values: { password?: string; privateKey?: string; passphrase?: string; clearPassphrase?: boolean }
): RotateCredentialPayload => {
  const fields: RotateCredentialPayload = credentialSecretWriteFields(authMethod, values, true)
  if (['ssh_key','snmp_v3'].includes(authMethod) && values.clearPassphrase && !values.passphrase) {
    fields.clearPassphrase = true
  }
  return fields
}

export const credentialHealth = (credential: CredentialRecord): CredentialMeta & { key: string } => {
  if (credential.status === 'disabled') return { key: 'disabled', label: '已停用', tone: 'info' }
  if (isCredentialExpired(credential)) return { key: 'expired', label: '已过期', tone: 'danger' }
  if (['failed', 'failure', 'error', 'unhealthy'].includes(credential.verifyStatus)) {
    return { key: 'failed', label: '完整性异常', tone: 'danger' }
  }
  if (!credential.secretConfigured) return { key: 'missing', label: '秘密缺失', tone: 'warning' }
  if (isCredentialExpiringSoon(credential)) return { key: 'expiring', label: '即将到期', tone: 'warning' }
  if (['success', 'passed', 'healthy', 'verified'].includes(credential.verifyStatus)) {
    return { key: 'healthy', label: '完整性正常', tone: 'success' }
  }
  return { key: 'pending', label: '待校验', tone: 'info' }
}

export const secretStateText = (credential: CredentialRecord) => {
  if (!credential.secretConfigured) return '未配置秘密'
  if (credential.authMethod === 'bearer') return '访问令牌已配置'
  if (credential.authMethod === 'ssh_key' || credential.type === 'key') {
    return credential.hasPassphrase ? '私钥 · 已配置口令' : '私钥已配置'
  }
  return '秘密已配置'
}

const resourceTypeLabels: Record<string, string> = {
  host: '主机',
  database: '数据库实例',
  database_instance: '数据库实例',
  runner_host: 'Runner 主机',
  secret_profile: '秘密配置',
  k8s_governance_scan: 'K8s 治理扫描',
  file_backup_policy: '文件备份策略',
  availability_monitor: '可用性监控',
  network_device: '网络设备',
  virtualization_platform: '虚拟化平台',
  cloud_account: '云账号'
}

export const resourceTypeLabel = (value: string) => resourceTypeLabels[value] || value || '资源'

const purposeLabels: Record<string, string> = {
  'host.ssh': 'SSH 登录',
  'host.management': '管理通道',
  'host.desktop': '桌面通道',
  'network_device.management': '设备管理',
  'network_device.snmp': '设备 SNMP 采集',
  'network_device.vpn': 'VPN 在线用户采集',
  'database.connection': '数据库连接',
  'runner.login': 'Runner 登录',
  'runner.execution': 'Runner 执行',
  'kubernetes.governance.scan': 'K8s 治理扫描',
  'backup.source': '备份源访问',
  'monitor.http': 'HTTP 接口认证',
 'monitor.availability': '可用性检测认证',
  'backup.secret': '备份目标访问',
  management: '管理通道',
  desktop: '桌面通道',
  connection: '连接认证'
}

export const purposeLabel = (value: string) => purposeLabels[value] || value || '连接认证'
