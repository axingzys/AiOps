import type { CredentialRecord } from '@/api/credential'

export const credentialAuthProtocol = (credential: CredentialRecord): string => {
  if (!['host', 'legacy'].includes(credential.category)) return ''

  const protocol = credential.protocol.trim().toLowerCase()
  const authMethod = credential.authMethod.trim().toLowerCase()
  if (protocol === 'ssh' && ['ssh_key', 'key'].includes(authMethod)) return ''

  const labels: Record<string, string> = { ssh: 'SSH', rdp: 'RDP', winrm: 'WinRM' }
  return labels[protocol] || ''
}

export interface CredentialExpiryPresentation {
  label: string
  hint: string
  tone: 'neutral' | 'warning' | 'danger'
  datetime: string
  tooltip: string
}

const dayMilliseconds = 24 * 60 * 60 * 1000
const pad = (value: number) => String(value).padStart(2, '0')

export const credentialExpiryPresentation = (
  credential: CredentialRecord,
  now = Date.now()
): CredentialExpiryPresentation => {
  const source = credential.expiresAt.trim()
  if (!source) {
    return { label: '未设置', hint: '', tone: 'neutral', datetime: '', tooltip: '未设置到期时间' }
  }

  const expiry = new Date(source)
  const timestamp = expiry.getTime()
  if (!Number.isFinite(timestamp)) {
    return { label: '日期异常', hint: '', tone: 'danger', datetime: '', tooltip: '到期时间格式无效，请检查凭据配置' }
  }

  const label = `${expiry.getFullYear()}-${pad(expiry.getMonth() + 1)}-${pad(expiry.getDate())}`
  const result: CredentialExpiryPresentation = {
    label,
    hint: '',
    tone: 'neutral',
    datetime: expiry.toISOString(),
    tooltip: `${label} ${pad(expiry.getHours())}:${pad(expiry.getMinutes())}:${pad(expiry.getSeconds())}（本地时间）`
  }
  const remaining = timestamp - now
  if (remaining < 0) {
    const elapsedDays = Math.floor(-remaining / dayMilliseconds)
    result.tone = 'danger'
    result.hint = elapsedDays < 1 ? '已过期不足 1 天' : `已过期 ${elapsedDays} 天`
  } else if (remaining <= 30 * dayMilliseconds) {
    result.tone = 'warning'
    result.hint = remaining < dayMilliseconds ? '不足 1 天' : `剩余 ${Math.ceil(remaining / dayMilliseconds)} 天`
  }
  return result
}
