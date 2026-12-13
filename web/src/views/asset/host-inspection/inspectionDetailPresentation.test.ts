import { describe, expect, it } from 'vitest'
import { canShowInspectionRisk, hasInspectionRisk, inspectionDataState, inspectionProgress } from './inspectionDetailPresentation'

describe('inspection assessment presentation', () => {
  it('does not treat an incomplete or historical assessment as a healthy host', () => {
    for (const row of [
      { status: 'pending', healthScore: 100, riskLevel: 'low' },
      { status: 'failed', healthScore: 100, riskLevel: 'low' },
      { status: 'success', healthScore: 100, riskLevel: 'low' },
      { status: 'partial_failed', healthScore: 100, riskLevel: 'low', dataSourceStatus: 'partial', confidenceLevel: 'medium' },
    ]) {
      expect(inspectionDataState(row)).not.toBe('complete')
      expect(canShowInspectionRisk(row)).toBe(false)
    }
    expect(inspectionDataState({ status: 'success' })).toBe('unknown')
  })

  it('keeps actual risks visible despite incomplete data', () => {
    const row = { status: 'success', healthScore: 0, riskLevel: 'critical', dataSourceStatus: 'ok', confidenceLevel: 'high' }
    expect(inspectionDataState(row)).toBe('complete')
    expect(canShowInspectionRisk(row)).toBe(true)
    expect(hasInspectionRisk({ ...row, riskLevel: 'medium', dataSourceStatus: 'partial' })).toBe(true)
    expect(inspectionDataState({ ...row, dataSourceStatus: 'partial' })).toBe('insufficient')
    expect(canShowInspectionRisk({ ...row, dataSourceStatus: 'partial' })).toBe(true)
  })

  it('recognizes warning findings even when the aggregate risk level is low', () => {
    expect(hasInspectionRisk({ status: 'success', riskLevel: 'low', warningCount: 1, highCount: 0, criticalCount: 0 })).toBe(true)
    expect(hasInspectionRisk({ status: 'success', riskLevel: 'high', warningCount: 0, highCount: 0, criticalCount: 0 })).toBe(false)
    expect(hasInspectionRisk({ status: 'running', riskLevel: 'low', warningCount: 1 })).toBe(false)
    expect(hasInspectionRisk({ status: 'success', riskLevel: 'high' })).toBe(true)
  })

  it('includes partial, skipped and canceled items as processed without equating progress with health', () => {
    expect(inspectionProgress({ totalHosts: 5, successCount: 1, failedCount: 1, skippedCount: 1, items: [
      { status: 'success' }, { status: 'partial_failed' }, { status: 'failed' }, { status: 'skipped' }, { status: 'canceled' }
    ] })).toEqual({ total: 5, done: 5, percent: 100 })
    // skippedCount represents hosts excluded before execution, outside totalHosts/items.
    expect(inspectionProgress({ totalHosts: 4, successCount: 1, failedCount: 1, skippedCount: 1 })).toEqual({ total: 4, done: 2, percent: 50 })
    expect(inspectionProgress({ totalHosts: 2, successCount: 8 })).toEqual({ total: 2, done: 2, percent: 100 })
  })
})
