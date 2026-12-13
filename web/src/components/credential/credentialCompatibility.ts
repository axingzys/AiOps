import type { CredentialOption } from '@/api/credential'

export type CredentialPurpose =
  | 'host.management'
  | 'host.desktop'
  | 'database.connection'
  | 'runner.execution'
  | string

export interface CompatibleCredentialOption extends CredentialOption {
  compatibleTargetTypes?: string[]
  targetTypes?: string[]
  purposes?: string[]
}

const mysqlFamily = new Set(['mysql', 'mariadb', 'tidb', 'oceanbase'])
const postgresFamily = new Set(['postgresql', 'postgres', 'opengauss', 'kingbase'])
const searchFamily = new Set(['elasticsearch', 'opensearch'])

const normalized = (value: unknown) => String(value || '').trim().toLowerCase()

export const isCredentialOptionsEndpointUnavailable = (error: unknown) => {
  const candidate = error as { status?: unknown; response?: { status?: unknown } } | null
  const status = Number(candidate?.response?.status ?? candidate?.status)
  return status === 404 || status === 405 || status === 501
}

const sameTargetFamily = (left: string, right: string) => {
  if (!left || !right) return false
  if (left === right) return true
  return [mysqlFamily, postgresFamily, searchFamily].some(family => family.has(left) && family.has(right))
}

const optionTargets = (option: CompatibleCredentialOption) => {
  const values = [option.targetType, ...(option.targetTypes || []), ...(option.compatibleTargetTypes || [])]
  return values.map(normalized).filter(Boolean)
}

const isEnabled = (option: CompatibleCredentialOption) => {
  const status = normalized(option.status)
  return !status || status === 'enabled' || status === 'active'
}

const isModernOption = (option: CompatibleCredentialOption) =>
  Boolean(normalized(option.category) || normalized(option.targetType) || normalized(option.authMethod))

const legacyProtocolMatches = (option: CompatibleCredentialOption, protocol?: string) => {
  const expected = normalized(protocol)
  const actual = normalized(option.protocol) || 'ssh'
  return !expected || actual === expected
}

/**
 * Client-side compatibility is deliberately conservative. It is only a fallback
 * for older servers that do not expose /credentials/options; the server remains
 * the authority whenever that endpoint is available.
 */
export const isCredentialCompatible = (
  option: CompatibleCredentialOption,
  targetType: string,
  purpose: CredentialPurpose,
  protocol?: string
) => {
  if (!option || !isEnabled(option)) return false

  const target = normalized(targetType)
  const normalizedPurpose = normalized(purpose)
  const purposes = (option.purposes || []).map(normalized).filter(Boolean)
  if (purposes.length > 0 && normalizedPurpose && !purposes.includes(normalizedPurpose)) return false

  if (isModernOption(option)) {
    const targets = optionTargets(option)
    if (targets.length > 0 && target && !targets.some(item => sameTargetFamily(item, target))) return false

    const expectedProtocol = normalized(protocol)
    const actualProtocol = normalized(option.protocol)
    if (expectedProtocol && actualProtocol && actualProtocol !== expectedProtocol) return false
    return true
  }

  if (normalizedPurpose === 'host.management' || normalizedPurpose === 'host.desktop' || normalizedPurpose === 'runner.execution') {
    return legacyProtocolMatches(option, protocol || (normalizedPurpose === 'host.desktop' ? 'rdp' : 'ssh'))
  }

  if (normalizedPurpose === 'database.connection') {
    // An unclassified SSH password is not proof that it belongs to this
    // database. Existing bindings remain visible separately, but new fallback
    // selections require explicit metadata to prevent credential forwarding.
    return false
  }

  return legacyProtocolMatches(option, protocol)
}

export const filterCompatibleCredentials = (
  options: readonly CompatibleCredentialOption[],
  targetType: string,
  purpose: CredentialPurpose,
  protocol?: string
) => options.filter(option => isCredentialCompatible(option, targetType, purpose, protocol))

export const credentialOptionLabel = (option: CompatibleCredentialOption) => {
  const principal = [option.domain, option.username].filter(Boolean).join('\\')
  const auth = option.typeText || option.authMethod || option.type
  const details = [principal, auth].filter(Boolean).join(' · ')
  return details ? `${option.name} (${details})` : option.name
}

export const credentialTargetLabel = (targetType: string, purpose: CredentialPurpose, protocol?: string) => {
  const target = normalized(targetType)
  const normalizedProtocol = normalized(protocol)
  if (purpose === 'host.desktop') return 'Windows RDP'
  if (purpose === 'host.management') {
    if (normalizedProtocol === 'winrm') return 'Windows WinRM'
    if (normalizedProtocol === 'ssh' && target === 'windows') return 'Windows SSH'
    return 'Linux SSH'
  }
  if (purpose === 'runner.execution') return 'SSH Runner'
  if (purpose === 'database.connection') return targetType || '数据库'
  return targetType || '当前用途'
}
