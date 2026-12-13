import { describe, expect, it } from 'vitest'
import {
  applyStoragePresetQuery,
  normalizeStorageRouteQuery,
  storageTabQueryKeys
} from './useStorageRouteQuery'

describe('useStorageRouteQuery helpers', () => {
  it('keeps only tab-supported filters and removes transient pagination state', () => {
    expect(normalizeStorageRouteQuery({
      clusterId: '4',
      tab: 'overview',
      namespace: 'default',
      usageStatus: 'not_collected',
      phase: 'Pending',
      continue: '2',
      page: '5'
    }, 'pvs', { tab: 'pvs', phase: 'Released' })).toEqual({
      clusterId: '4',
      tab: 'pvs',
      phase: 'Released'
    })
  })

  it('normalizes filter conflicts with riskCode taking precedence', () => {
    expect(normalizeStorageRouteQuery({
      clusterId: '4',
      tab: 'pvcs',
      riskLevel: 'problem',
      riskSeverity: 'warning',
      riskCode: 'usage_metrics_missing'
    }, 'pvcs')).toEqual({
      clusterId: '4',
      tab: 'pvcs',
      riskCode: 'usage_metrics_missing'
    })
  })

  it('normalizes riskSeverity before riskLevel when no riskCode exists', () => {
    expect(normalizeStorageRouteQuery({
      clusterId: '4',
      tab: 'pvcs',
      riskLevel: 'problem',
      riskSeverity: 'warning'
    }, 'pvcs')).toEqual({
      clusterId: '4',
      tab: 'pvcs',
      riskSeverity: 'warning'
    })
  })

  it('removes empty values and wildcard namespace from shareable URLs', () => {
    expect(normalizeStorageRouteQuery({
      clusterId: '4',
      tab: 'pvcs',
      namespace: '*',
      keyword: '',
      storageClass: undefined
    }, 'pvcs')).toEqual({
      clusterId: '4',
      tab: 'pvcs'
    })
  })

  it('returns short preset query patches for the diagnostic preset row', () => {
    expect(applyStoragePresetQuery('pending')).toEqual({ tab: 'pvcs', phase: 'Pending' })
    expect(applyStoragePresetQuery('released')).toEqual({ tab: 'pvs', phase: 'Released' })
    expect(applyStoragePresetQuery('metrics_missing')).toEqual({ tab: 'pvcs', usageStatus: 'not_collected' })
    expect(applyStoragePresetQuery('multiple_defaults')).toEqual({ tab: 'storageclasses', riskCode: 'multiple_default_storage_classes' })
  })

  it('declares the namespaces tab as a first-class storage tab', () => {
    expect(storageTabQueryKeys.namespaces).toContain('sortBy')
    expect(storageTabQueryKeys.namespaces).toContain('riskLevel')
  })
})
