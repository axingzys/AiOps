import { describe, expect, it } from 'vitest'
import type { StorageWorkbenchVolume } from '@/api/storageWorkbench'
import {
  formatStorageConsumerDisplay,
  formatStorageRelativeTime,
  formatStorageWorkbenchBytes,
  normalizeStorageWorkbenchRouteQuery,
  normalizeStorageWorkbenchTab,
  parseStorageWorkbenchVolumeQuery,
  shortStorageResourceName,
  storageWorkbenchConsumerStatusLabel,
  storageWorkbenchDataStatusPresentation,
  storageWorkbenchRelatedVolumesStatusLabel,
  storageWorkbenchUsageIsShared,
  storageWorkbenchUsageScopeLabel,
  storageWorkbenchPolicyVolumeRoute,
  storageWorkbenchObservationLabel,
  storageWorkbenchVolumeDataGaps,
  storageWorkbenchVolumeUsageReasonLabel,
  storageWorkbenchNeedsDatasourceConfiguration
} from './storageWorkbenchModel'

describe('storage workbench model', () => {
  it.each([
    ['overview', 'volumes'],
    ['pvcs', 'volumes'],
    ['pvs', 'volumes'],
    ['namespaces', 'volumes'],
    ['storageclasses', 'policies'],
    ['policies', 'policies'],
    ['unknown', 'volumes']
  ])('maps legacy tab %s to %s', (input, expected) => {
    expect(normalizeStorageWorkbenchTab(input)).toBe(expected)
  })

  it('converts legacy filters to the canonical volume query', () => {
    expect(parseStorageWorkbenchVolumeQuery({
      keyword: 'data',
      namespace: 'prod',
      phase: 'Pending',
      riskLevel: 'problem',
      storageClass: 'fast',
      page: '2',
      pageSize: '50'
    })).toEqual({
      volumeType: 'pvc',
      usage: '',
      q: 'data',
      namespace: 'prod',
      status: 'Pending',
      attention: true,
      storageClass: 'fast',
      page: 2,
      pageSize: 50
    })
  })

  it('migrates old scope and preserves unsupported filters for a visible warning', () => {
    expect(normalizeStorageWorkbenchRouteQuery({
      clusterId: '7',
      tab: 'pvs',
      keyword: 'cache',
      phase: 'Released',
      riskLevel: 'problem',
      usageStatus: 'not_collected',
      riskCode: 'legacy'
    })).toEqual({
      clusterId: '7',
      tab: 'volumes',
      q: 'cache',
      status: 'Released',
      attention: 'true',
      volumeType: 'pv',
      riskCode: 'legacy',
      usage: 'missing'
    })
  })

  it('preserves validated application context and UID detail across filtering', () => {
    const result = normalizeStorageWorkbenchRouteQuery({
      clusterId: '7', detailKind: 'PersistentVolumeClaim', detailName: 'data', detailNamespace: 'prod', detailUID: 'original',
      contextId: 'context-1', evidenceApplicationId: 'app-1', evidenceFrom: '2026-10-04T01:00:00Z', evidenceTo: '2026-10-04T02:00:00Z'
    }, 'volumes', { q: 'data' })
    expect(result.detailUID).toBe('original')
    expect(result.open).toBe('detail')
    expect(result.contextId).toBe('context-1')
    expect(result.evidenceFrom).toBe('2026-10-04T01:00:00Z')
    expect(normalizeStorageWorkbenchRouteQuery({ contextId: 'c', evidenceApplicationId: 'a', evidenceFrom: 'bad', evidenceTo: 'bad' }).contextId).toBeUndefined()
  })

  it('removes volume-only filters when switching to policies', () => {
    expect(normalizeStorageWorkbenchRouteQuery({
      clusterId: '7',
      tab: 'volumes',
      q: 'nfs',
      namespace: 'prod',
      status: 'Pending',
      storageClass: 'standard'
    }, 'policies', { tab: 'policies' })).toEqual({
      clusterId: '7',
      tab: 'policies',
      q: 'nfs'
    })
  })

  it('links a policy to its missing metrics without retaining unrelated filters', () => {
    expect(storageWorkbenchPolicyVolumeRoute(7, 'fast', 'missing')).toEqual({
      clusterId: '7', tab: 'volumes', storageClass: 'fast', usage: 'missing'
    })
    expect(storageWorkbenchPolicyVolumeRoute(7, 'fast', 'attention')).toEqual({
      clusterId: '7', tab: 'volumes', storageClass: 'fast', attention: 'true'
    })
    expect(parseStorageWorkbenchVolumeQuery({ usage: 'missing' }).usage).toBe('missing')
    expect(parseStorageWorkbenchVolumeQuery({ usage: 'anything' }).usage).toBe('')
    expect(normalizeStorageWorkbenchRouteQuery({ usage: 'missing' }, 'policies')).toEqual({ tab: 'policies' })
  })

  it('qualifies the absence of findings when observation data is missing', () => {
    const volume = { id: 'claim:data', kind: 'claim' as const, name: 'data', phase: 'Bound', consumerStatus: 'collected', consumerCount: 1, findings: [] }
    expect(storageWorkbenchObservationLabel(volume)).toBe('未发现异常')
    expect(storageWorkbenchObservationLabel({ ...volume, dataGaps: [{ code: 'usage_metrics_missing', message: '缺少用量', suggestion: '检查采集' }] })).toBe('已检查项未发现异常')
  })

  it('describes degraded metrics without treating the Kubernetes API as failed', () => {
    expect(storageWorkbenchDataStatusPresentation({ kubernetesApi: 'ok', metrics: 'partial' })).toEqual({
      label: '指标降级',
      tone: 'warning'
    })
    expect(storageWorkbenchDataStatusPresentation({ kubernetesApi: 'error', metrics: 'error' }).tone).toBe('danger')
    expect(storageWorkbenchDataStatusPresentation({ kubernetesApi: 'partial', metrics: 'not_configured' })).toEqual({
      label: '部分资源不可见',
      tone: 'warning'
    })
  })

  it('distinguishes successful queries with incomplete coverage from connection and access failures', () => {
    expect(storageWorkbenchDataStatusPresentation({ kubernetesApi: 'ok', prometheus: 'ok', metrics: 'partial' })).toEqual({
      label: '部分卷暂无完整用量', tone: 'info'
    })
    expect(storageWorkbenchDataStatusPresentation({ kubernetesApi: 'ok', prometheus: 'ok', metrics: 'not_collected' }).label).toBe('暂无实时用量')
    expect(storageWorkbenchDataStatusPresentation({ kubernetesApi: 'ok', prometheus: 'ok', metrics: 'error' }).tone).toBe('warning')
    expect(storageWorkbenchDataStatusPresentation({ kubernetesApi: 'ok', prometheus: 'error', metrics: 'partial' }).tone).toBe('warning')
    expect(storageWorkbenchDataStatusPresentation({ kubernetesApi: 'denied', prometheus: 'ok', metrics: 'partial' }).label).toBe('权限受限')
  })

  const inactiveVolume: StorageWorkbenchVolume = {
    id: 'claim:archive', kind: 'claim', name: 'archive', phase: 'Bound', consumerStatus: 'collected', consumerCount: 0,
    usage: { status: 'not_collected', reason: 'usage_metrics_missing', scope: 'backend', sharedBackend: true },
    findings: [], dataGaps: [{ code: 'usage_metrics_missing', message: '缺少 PVC 用量指标', suggestion: '检查采集' }]
  }

  it('explains missing usage for inactive PVCs without replacing unknown usage with zero or changing evidence', () => {
    const before = structuredClone(inactiveVolume)
    expect(storageWorkbenchVolumeUsageReasonLabel(inactiveVolume)).toBe('无活跃使用方，暂无实时用量')
    const gaps = storageWorkbenchVolumeDataGaps(inactiveVolume)
    expect(gaps[0].suggestion).toContain('重新保存数据源不会补齐')
    expect(gaps[0].suggestion).toContain('未采集不代表用量为 0')
    expect(storageWorkbenchNeedsDatasourceConfiguration(gaps)).toBe(false)
    expect(inactiveVolume).toEqual(before)
    expect(inactiveVolume.usage?.usedBytes).toBeUndefined()
    expect(storageWorkbenchUsageScopeLabel(inactiveVolume.usage)).toBe('共享后端指标')
  })

  it('does not infer inactive PVCs from incomplete consumer observations or hide query failures', () => {
    for (const consumerStatus of ['denied', 'unknown', 'not_applicable']) {
      const volume = { ...inactiveVolume, consumerStatus }
      expect(storageWorkbenchVolumeUsageReasonLabel(volume)).toBe('当前 PVC 指标缺失')
      expect(storageWorkbenchVolumeDataGaps(volume)).toEqual(inactiveVolume.dataGaps)
    }
    expect(storageWorkbenchVolumeUsageReasonLabel({ ...inactiveVolume, consumerCount: 1 })).toBe('当前 PVC 指标缺失')
    expect(storageWorkbenchVolumeUsageReasonLabel({ ...inactiveVolume, usage: { status: 'error', reason: 'usage_metrics_error' } })).toBe('用量指标查询失败')
    expect(storageWorkbenchVolumeUsageReasonLabel({ ...inactiveVolume, usage: { status: 'not_collected', reason: 'prometheus_not_configured' } })).toBe('Prometheus 未配置')
    expect(storageWorkbenchVolumeUsageReasonLabel({ ...inactiveVolume, usage: { status: 'partial', reason: 'partial_metrics' } })).toBe('用量指标不完整')
  })

  it('offers datasource configuration only for missing configuration or failed queries', () => {
    for (const code of ['prometheus_not_configured', 'usage_metrics_error']) {
      expect(storageWorkbenchNeedsDatasourceConfiguration([{ code, message: '', suggestion: '' }])).toBe(true)
    }
    for (const code of ['usage_metrics_missing', 'partial_metrics', 'pod_read_denied']) {
      expect(storageWorkbenchNeedsDatasourceConfiguration([{ code, message: '', suggestion: '' }])).toBe(false)
    }
  })

  it('uses IEC units for storage capacity', () => {
    expect(formatStorageWorkbenchBytes(10 * 1024 ** 3)).toBe('10 GiB')
    expect(formatStorageWorkbenchBytes(undefined)).toBe('-')
  })

  it('marks backend and non-PVC usage scopes as shared metrics', () => {
    expect(storageWorkbenchUsageIsShared({ status: 'collected', scope: 'pvc' })).toBe(false)
    expect(storageWorkbenchUsageIsShared({ status: 'collected', scope: 'backend' })).toBe(true)
    expect(storageWorkbenchUsageIsShared({ status: 'collected', scope: 'mount' })).toBe(true)
    expect(storageWorkbenchUsageIsShared({ status: 'collected', scope: 'pvc', sharedBackend: true })).toBe(true)
    expect(storageWorkbenchUsageIsShared(undefined)).toBe(false)
    expect(storageWorkbenchUsageScopeLabel({ status: 'collected', scope: 'backend' })).toBe('共享后端指标')
    expect(storageWorkbenchUsageScopeLabel({ status: 'collected', scope: 'mount' })).toBe('非 PVC 级指标')
  })

  it('does not present unavailable relationship data as a zero result', () => {
    expect(storageWorkbenchConsumerStatusLabel('collected')).toBe('')
    expect(storageWorkbenchConsumerStatusLabel('denied')).toBe('权限不可见')
    expect(storageWorkbenchConsumerStatusLabel('unknown')).toBe('数据不可用')
    expect(storageWorkbenchConsumerStatusLabel('not_applicable')).toBe('不适用')
    expect(storageWorkbenchRelatedVolumesStatusLabel('complete')).toBe('')
    expect(storageWorkbenchRelatedVolumesStatusLabel('partial')).toBe('数据不完整')
    expect(storageWorkbenchRelatedVolumesStatusLabel('denied')).toBe('权限不可见')
  })

  it('formats verbose Kubernetes consumer strings into readable workload labels', () => {
    expect(
      formatStorageConsumerDisplay(
        'ids-service-dev/ReplicaSet/opscenter-apm-pilot-56959bd99d (Pod/opscenter-apm-pilot-56959bd99d-76qrv)'
      )
    ).toEqual({
      primary: 'opscenter-apm-pilot',
      secondary: 'opscenter-apm-pilot-56959bd99d-76qrv',
      kind: 'Deployment',
      raw: 'ids-service-dev/ReplicaSet/opscenter-apm-pilot-56959bd99d (Pod/opscenter-apm-pilot-56959bd99d-76qrv)'
    })
    expect(formatStorageConsumerDisplay('prod/StatefulSet/mysql (Pod/mysql-0)')).toEqual({
      primary: 'mysql',
      secondary: 'mysql-0',
      kind: 'StatefulSet',
      raw: 'prod/StatefulSet/mysql (Pod/mysql-0)'
    })
    expect(formatStorageConsumerDisplay('mysql-0')).toEqual({
      primary: 'mysql-0',
      secondary: undefined,
      kind: undefined,
      raw: 'mysql-0'
    })
  })

  it('abbreviates long PV UUID names and formats relative timestamps cleanly', () => {
    const shortened = shortStorageResourceName('pvc-32a98c52-1e14-4660-88a4-d7ce51fabdbd', 24)
    expect(shortened.length).toBeLessThanOrEqual(24)
    expect(shortened).toContain('…')
    expect(shortStorageResourceName('short-pv', 24)).toBe('short-pv')

    const now = Date.parse('2026-12-10T16:30:00Z')
    expect(formatStorageRelativeTime('2026-12-10T16:29:30Z', now)).toBe('刚刚')
    expect(formatStorageRelativeTime('2026-12-10T16:25:00Z', now)).toBe('5 分钟前')
    expect(formatStorageRelativeTime('2026-12-10T14:00:00Z', now)).toBe('2 小时前')
    expect(formatStorageRelativeTime('2026-12-08T16:30:00Z', now)).toBe('2 天前')
  })
})
