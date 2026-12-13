import { describe, expect, it } from 'vitest'
import {
  formatStorageBytes,
  formatStorageEvidence,
  storageLifecycleSuggestion,
  storageFindingLabel,
  storageUsageSourceLabel,
  storageUsageStatus,
  storageUsageText
} from './storageDisplay'

describe('storage display helpers', () => {
  it('uses concise Chinese labels for known finding codes and preserves unknown codes', () => {
    expect(storageFindingLabel('usage_metrics_missing')).toBe('指标缺失')
    expect(storageFindingLabel('claim_uid_mismatch')).toBe('UID 不匹配')
    expect(storageFindingLabel('custom_driver_warning')).toBe('custom_driver_warning')
  })

  it('keeps uncollected usage concise and never turns it into zero percent', () => {
    expect(storageUsageStatus({ usageSource: 'none' })).toBe('not_collected')
    expect(storageUsageText('not_collected')).toBe('未采集')
    expect(storageUsageText('collected', 0)).toBe('0%')
  })

  it('calls out shared backend usage without claiming single-PVC ownership', () => {
    expect(storageUsageSourceLabel({
      usageSource: 'prometheus',
      backendType: 'nfs',
      usage: {
        status: 'collected',
        source: 'prometheus:kubelet_volume_stats',
        scope: 'backend',
        sharedBackend: true
      }
    })).toBe('共享后端指标 · Prometheus kubelet')
  })

  it('returns short lifecycle suggestions for risky PV states', () => {
    expect(storageLifecycleSuggestion({
      phase: 'Released',
      reclaimPolicy: 'Retain',
      relationStatus: 'claim_uid_mismatch',
      backend: { type: 'nfs' }
    })).toBe('先核对 claimRef UID，确认业务数据后手动处理。')

    expect(storageLifecycleSuggestion({
      phase: 'Failed',
      reclaimPolicy: 'Delete',
      relationStatus: 'pending',
      backend: { type: 'csi' }
    })).toBe('检查存储后端和 provisioner 日志。')

    expect(storageLifecycleSuggestion({
      phase: 'Bound',
      reclaimPolicy: 'Delete',
      relationStatus: 'bound',
      backend: { type: 'unknown' }
    })).toBe('后端未知，先查看 PV YAML。')
  })

  it('redacts sensitive evidence recursively but leaves mount paths visible', () => {
    const formatted = formatStorageEvidence({
      strongEvidence: {
        token: 'abc',
        volumeHandle: 'driver-secret-handle',
        mountPath: '/var/lib/mysql',
        nested: {
          accessKey: 'key',
          podName: 'mysql-0'
        }
      }
    })

    expect(formatted).toContain('"token": "已脱敏"')
    expect(formatted).toContain('"volumeHandle": "已脱敏"')
    expect(formatted).toContain('"accessKey": "已脱敏"')
    expect(formatted).toContain('"mountPath": "/var/lib/mysql"')
    expect(formatted).toContain('"podName": "mysql-0"')
  })

  it('formats unknown capacity as dash and real zero as zero bytes', () => {
    expect(formatStorageBytes(undefined)).toBe('-')
    expect(formatStorageBytes(0)).toBe('0 B')
    expect(formatStorageBytes(1024 ** 3)).toBe('1.0 GiB')
  })
})
