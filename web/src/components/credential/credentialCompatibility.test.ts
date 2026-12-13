import { describe, expect, it } from 'vitest'
import {
  filterCompatibleCredentials,
  isCredentialCompatible,
  isCredentialOptionsEndpointUnavailable
} from './credentialCompatibility'

const legacyOptions = [
  { id: 1, name: 'linux-password', protocol: 'ssh', type: 'password' },
  { id: 2, name: 'linux-key', protocol: 'ssh', type: 'key' },
  { id: 3, name: 'windows-winrm', protocol: 'winrm', type: 'password' },
  { id: 4, name: 'windows-rdp', protocol: 'rdp', type: 'password' }
]

describe('credentialCompatibility', () => {
  it('filters legacy host credentials by management protocol', () => {
    expect(filterCompatibleCredentials(legacyOptions, 'linux', 'host.management', 'ssh').map(item => item.id))
      .toEqual([1, 2])
    expect(filterCompatibleCredentials(legacyOptions, 'windows', 'host.management', 'winrm').map(item => item.id))
      .toEqual([3])
    expect(filterCompatibleCredentials(legacyOptions, 'windows', 'host.desktop', 'rdp').map(item => item.id))
      .toEqual([4])
  })

  it('rejects unclassified legacy credentials for new database bindings', () => {
    expect(filterCompatibleCredentials(legacyOptions, 'postgresql', 'database.connection').map(item => item.id))
      .toEqual([])
  })

  it('matches compatible database families for modern options', () => {
    const option = {
      id: 10,
      name: 'mysql-compatible',
      category: 'database',
      targetType: 'mysql',
      authMethod: 'db_password',
      status: 'enabled'
    }
    expect(isCredentialCompatible(option, 'mariadb', 'database.connection')).toBe(true)
    expect(isCredentialCompatible(option, 'postgresql', 'database.connection')).toBe(false)
  })

  it('excludes disabled modern options', () => {
    expect(isCredentialCompatible({
      id: 11,
      name: 'disabled',
      targetType: 'redis',
      authMethod: 'redis_acl',
      status: 'disabled'
    }, 'redis', 'database.connection')).toBe(false)
  })

  it('falls back only when the scoped options endpoint is genuinely unsupported', () => {
    expect(isCredentialOptionsEndpointUnavailable({ response: { status: 404 } })).toBe(true)
    expect(isCredentialOptionsEndpointUnavailable({ response: { status: 405 } })).toBe(true)
    expect(isCredentialOptionsEndpointUnavailable({ response: { status: 501 } })).toBe(true)
    expect(isCredentialOptionsEndpointUnavailable({ response: { status: 401 } })).toBe(false)
    expect(isCredentialOptionsEndpointUnavailable({ response: { status: 403 } })).toBe(false)
    expect(isCredentialOptionsEndpointUnavailable({ response: { status: 500 } })).toBe(false)
    expect(isCredentialOptionsEndpointUnavailable(new Error('network down'))).toBe(false)
  })
})
