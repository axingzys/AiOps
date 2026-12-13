import { describe, expect, it } from 'vitest'
import { normalizeCredential } from './credentialModel'
import { credentialAuthProtocol, credentialExpiryPresentation } from './credentialPresentation'

const day = 24 * 60 * 60 * 1000
const now = new Date(2026, 9, 13, 12, 0, 0).getTime()
const withExpiry = (expiresAt: string) => normalizeCredential({ id: 1, name: 'credential', expiresAt })

describe('credential expiry presentation', () => {
  it('distinguishes an unset expiry from an invalid date', () => {
    expect(credentialExpiryPresentation(withExpiry(''), now)).toEqual({
      label: '未设置', hint: '', tone: 'neutral', datetime: '', tooltip: '未设置到期时间'
    })
    expect(credentialExpiryPresentation(withExpiry('not-a-date'), now)).toEqual({
      label: '日期异常', hint: '', tone: 'danger', datetime: '', tooltip: '到期时间格式无效，请检查凭据配置'
    })
  })

  it('keeps the full year and local date while providing an ISO datetime', () => {
    const expiry = new Date(2027, 0, 2, 3, 4, 5)
    const result = credentialExpiryPresentation(withExpiry(expiry.toISOString()), now)

    expect(result).toEqual({
      label: '2027-01-02',
      hint: '',
      tone: 'neutral',
      datetime: expiry.toISOString(),
      tooltip: '2027-01-02 03:04:05（本地时间）'
    })
  })

  it.each([
    { offset: -1, hint: '已过期不足 1 天' },
    { offset: -day + 1, hint: '已过期不足 1 天' },
    { offset: -day, hint: '已过期 1 天' },
    { offset: -2.5 * day, hint: '已过期 2 天' }
  ])('shows elapsed expiry time without rounding it up ($offset ms)', ({ offset, hint }) => {
    const expiry = new Date(now + offset).toISOString()
    expect(credentialExpiryPresentation(withExpiry(expiry), now)).toMatchObject({ tone: 'danger', hint })
  })

  it.each([
    { offset: 0, hint: '不足 1 天', tone: 'warning' },
    { offset: 1, hint: '不足 1 天', tone: 'warning' },
    { offset: day - 1, hint: '不足 1 天', tone: 'warning' },
    { offset: day, hint: '剩余 1 天', tone: 'warning' },
    { offset: 1.5 * day, hint: '剩余 2 天', tone: 'warning' },
    { offset: 30 * day, hint: '剩余 30 天', tone: 'warning' },
    { offset: 30 * day + 1, hint: '', tone: 'neutral' }
  ])('uses the inclusive 30-day warning window without remaining zero days ($offset ms)', ({ offset, hint, tone }) => {
    const expiry = new Date(now + offset).toISOString()
    expect(credentialExpiryPresentation(withExpiry(expiry), now)).toMatchObject({ tone, hint })
  })
})

describe('credential authentication protocol presentation', () => {
  it.each([
    { category: 'host', protocol: 'ssh', authMethod: 'password', label: 'SSH' },
    { category: 'host', protocol: 'rdp', authMethod: 'windows_password', label: 'RDP' },
    { category: 'host', protocol: 'WINRM', authMethod: 'windows_password', label: 'WinRM' },
    { category: 'legacy', protocol: 'ssh', authMethod: 'password', label: 'SSH' },
    { category: 'host', protocol: 'ssh', authMethod: 'ssh_key', label: '' },
    { category: 'legacy', protocol: 'ssh', authMethod: 'key', label: '' },
    { category: 'database', protocol: 'ssh', authMethod: 'db_password', label: '' },
    { category: 'middleware', protocol: 'ssh', authMethod: 'basic', label: '' },
    { category: 'platform', protocol: 'ssh', authMethod: 'bearer', label: '' },
    { category: 'host', protocol: 'http', authMethod: 'password', label: '' }
  ])('shows meaningful protocol context for $category / $protocol / $authMethod', ({ label, ...fields }) => {
    const credential = normalizeCredential({ id: 1, name: 'credential', ...fields })
    expect(credentialAuthProtocol(credential)).toBe(label)
  })
})
