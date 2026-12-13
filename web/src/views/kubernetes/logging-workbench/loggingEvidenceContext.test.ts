import { describe, expect, it } from 'vitest'
import { buildLoggingWorkbenchQuery, parseLoggingWorkbenchContext, sanitizeLoggingWorkbenchQuery } from './loggingWorkbenchModel'
describe('logging evidence navigation context', () => {
  it('keeps a validated fixed evidence window through query normalization without granting a logging filter', () => {
    const context = { contextId: 'evidence-context', evidenceApplicationId: 'application-id', evidenceFrom: '2026-10-03T00:00:00Z', evidenceTo: '2026-10-03T01:00:00Z' }
    const query = { ...context, clusterId: '4', scope: 'pod', namespace: 'apps', pod: 'checkout', start: context.evidenceFrom, end: context.evidenceTo, range: 'custom', token: 'must-not-propagate' }
    const result = buildLoggingWorkbenchQuery(query, parseLoggingWorkbenchContext(query), 'query')
    expect(result).toMatchObject({ ...context, clusterId: '4', scope: 'pod', start: context.evidenceFrom, end: context.evidenceTo, range: 'custom' })
    expect(result.token).toBeUndefined()
    expect(sanitizeLoggingWorkbenchQuery({ ...context, evidenceTo: 'invalid' }).contextId).toBeUndefined()
  })
})
