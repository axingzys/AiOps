import { describe, expect, it } from 'vitest'
import {
  credentialRotationSecretWriteFields,
  credentialSecretLabel,
  credentialSecretSlot,
  credentialSecretWriteFields,
  credentialTemplates,
  credentialHealth,
  isCredentialExpired,
  isCredentialExpiringSoon,
  normalizeCredentialExpiryForRequest,
  normalizeCredential,
  usageBreakdown
} from './credentialModel'

describe('credential center compatibility model', () => {
  it('keeps unclassified legacy SSH credentials explicit instead of guessing their target', () => {
    const credential = normalizeCredential({
      id: 1,
      name: 'historical-ssh',
      protocol: 'ssh',
      type: 'password',
      username: 'root',
      hostCount: 2
    })

    expect(credential.category).toBe('legacy')
    expect(credential.targetType).toBe('legacy')
    expect(credential.totalUsage).toBe(2)
  })

  it('maps old Windows protocols to host credentials without relying on their names', () => {
    const credential = normalizeCredential({
      id: 2,
      name: 'anything',
      protocol: 'winrm',
      type: 'password',
      username: 'Administrator'
    })

    expect(credential.category).toBe('host')
    expect(credential.targetType).toBe('windows')
    expect(credential.authMethod).toBe('windows_password')
  })

  it('preserves modern database metadata and aggregates all resource references', () => {
    const credential = normalizeCredential({
      id: 3,
      name: 'production-postgres',
      category: 'database',
      targetType: 'postgresql',
      authMethod: 'db_password',
      usageSummary: {
        hosts: 1,
        databaseInstances: 3,
        runnerHosts: 1,
        secretProfiles: 1,
        kubernetesScans: 2,
        fileBackupPolicies: 1
      }
    })

    expect(credential.category).toBe('database')
    expect(credential.targetType).toBe('postgresql')
    expect(credential.totalUsage).toBe(9)
    expect(usageBreakdown(credential)).toEqual([
      '主机 1', '数据库 3', 'Runner 1', '配置 1', 'K8s 扫描 2', '文件备份 1'
    ])
  })

  it('never copies plaintext secret fields into the frontend record', () => {
    const credential = normalizeCredential({
      id: 4,
      name: 'unsafe-old-response',
      username: 'ops',
      password: 'plain-password',
      privateKey: 'plain-private-key',
      passphrase: 'plain-passphrase'
    }) as unknown as Record<string, unknown>

    expect(credential).not.toHaveProperty('password')
    expect(credential).not.toHaveProperty('privateKey')
    expect(credential).not.toHaveProperty('passphrase')
  })

  it('classifies expired, expiring and failed credentials consistently', () => {
    const now = new Date('2026-09-05T00:00:00+08:00').getTime()
    const expired = normalizeCredential({ id: 5, name: 'expired', expiresAt: '2026-09-04T00:00:00+08:00', secretConfigured: true })
    const expiring = normalizeCredential({ id: 6, name: 'expiring', expiresAt: '2026-09-15T00:00:00+08:00', secretConfigured: true })
    const failed = normalizeCredential({ id: 7, name: 'failed', verifyStatus: 'failed', secretConfigured: true })

    expect(isCredentialExpired(expired, now)).toBe(true)
    expect(isCredentialExpiringSoon(expiring, now)).toBe(true)
    expect(credentialHealth(failed).key).toBe('failed')
  })

  it('normalizes backend version and audit aliases without inventing missing records', () => {
    const credential = normalizeCredential({
      id: 8,
      name: 'with-history',
      versions: [{ id: 11, version: 2, state: 'current', activatedAt: '2026-09-05', createdBy: 9 }],
      audits: [{ id: 12, action: 'rotate', operatorName: 'admin', message: 'quarterly', clientIp: '192.0.2.1' }]
    })

    expect(credential.versions[0]).toMatchObject({ status: 'current', createdAt: '2026-09-05', createdBy: 9 })
    expect(credential.audits[0]).toMatchObject({ action: 'rotate', operator: 'admin', detail: 'quarterly', clientIp: '192.0.2.1' })
    expect(normalizeCredential({ id: 9, name: 'empty' }).audits).toEqual([])
  })

  it('sends expiry as RFC3339 or null for the Go time contract', () => {
    expect(normalizeCredentialExpiryForRequest('')).toBeNull()
    expect(normalizeCredentialExpiryForRequest('2026-09-05T08:30:00+08:00')).toBe('2026-09-05T00:30:00.000Z')
    expect(normalizeCredentialExpiryForRequest('not-a-date')).toBeNull()
  })

  it('maps SSH keys and bearer tokens to the backend privateKey secret slot', () => {
    expect(credentialSecretSlot('ssh_key')).toBe('privateKey')
    expect(credentialSecretSlot('bearer')).toBe('privateKey')
    expect(credentialSecretSlot('password')).toBe('password')
    expect(credentialSecretSlot('sasl_plain')).toBe('password')
    expect(credentialSecretLabel('ssh_key')).toBe('私钥')
    expect(credentialSecretLabel('bearer')).toBe('访问令牌')
    expect(credentialSecretWriteFields('bearer', { privateKey: 'token-value' }, true)).toEqual({ privateKey: 'token-value' })
    expect(credentialSecretWriteFields('password', { password: 'password-value' }, true)).toEqual({ password: 'password-value' })
    expect(credentialSecretWriteFields('ssh_key', { privateKey: 'key', passphrase: 'phrase' }, true)).toEqual({
      privateKey: 'key',
      passphrase: 'phrase'
    })
  })

  it('can explicitly clear a stored SSH key passphrase during rotation', () => {
    expect(credentialRotationSecretWriteFields('ssh_key', {
      privateKey: 'unencrypted-key',
      clearPassphrase: true
    })).toEqual({
      privateKey: 'unencrypted-key',
      clearPassphrase: true
    })
    expect(credentialRotationSecretWriteFields('ssh_key', {
      privateKey: 'encrypted-key',
      passphrase: 'new-passphrase',
      clearPassphrase: true
    })).toEqual({
      privateKey: 'encrypted-key',
      passphrase: 'new-passphrase'
    })
    expect(credentialRotationSecretWriteFields('password', {
      password: 'new-password',
      clearPassphrase: true
    })).toEqual({ password: 'new-password' })
  })

  it('never adds secret or clear fields to metadata-only edit payloads', () => {
    expect(credentialSecretWriteFields('ssh_key', {
      password: 'must-not-leak',
      privateKey: 'must-not-leak',
      passphrase: 'must-not-leak'
    }, false)).toEqual({})
  })

  it('keeps every supported database and middleware target as a concrete template', () => {
    const targets = new Set(credentialTemplates.map(item => item.targetType))
    const concreteTargets = [
      'mysql', 'mariadb', 'tidb', 'oceanbase', 'postgresql', 'opengauss', 'kingbase', 'dameng',
      'sqlserver', 'clickhouse', 'mongodb', 'elasticsearch', 'opensearch', 'redis',
      'rabbitmq', 'kafka', 'rocketmq', 'activemq', 'pulsar'
    ]
    concreteTargets.forEach(target => expect(targets.has(target), target).toBe(true))
  })
})
