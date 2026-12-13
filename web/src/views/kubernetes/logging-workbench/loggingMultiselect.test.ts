import { describe, expect, it } from 'vitest'
import { buildLoggingQueryPayload, buildLoggingTailPayload, buildLoggingWorkbenchQuery, contextFromLoggingHistory, loggingContextSignature, loggingResourceSummary, parseLoggingWorkbenchContext, validateLoggingContext } from './loggingWorkbenchModel'
import { containerInvestigation } from './loggingInvestigation'
import { loggingLibraryTarget } from './loggingQueryLibrary'
import type { LoggingHistoryItem } from '@/api/kubernetes'

describe('multi-resource query compatibility', () => {
  it.each([
    { scope: 'workload', workloadKind: 'Deployment', workloadNames: ['billing', 'api'] },
    { scope: 'pod', pods: ['api-2', 'api-1'] },
    { scope: 'container', pods: ['api-1'], containers: ['sidecar', 'app'] },
  ])('round trips $scope through URLs, history, tail and export snapshots', selection => {
    const context = parseLoggingWorkbenchContext({ namespace: 'apps', ...selection, keywords: ['timeout'] })
    expect(validateLoggingContext(context)).toBeUndefined()
    const query = buildLoggingQueryPayload(context)
    const route = buildLoggingWorkbenchQuery({ password: 'secret', pod: 'stale', workloadName: 'stale' }, context, 'query')
    expect(route).not.toHaveProperty('password')
    const restored = parseLoggingWorkbenchContext(route)
    expect(loggingContextSignature(restored)).toBe(loggingContextSignature(context))
    expect(buildLoggingTailPayload(restored)).toMatchObject(selection.scope === 'container' ? { scope: 'container', pod: 'api-1', containers: ['app', 'sidecar'] } : selection.scope === 'pod' ? { pods: ['api-1', 'api-2'] } : { workloadNames: ['api', 'billing'] })
    const history = { request: query } as unknown as LoggingHistoryItem
    expect(buildLoggingQueryPayload(contextFromLoggingHistory(history)!)).toEqual(query)
    expect(loggingLibraryTarget({ namespace: 'apps', request: query })).not.toContain('整个命名空间')
  })

  it('preserves old Pod + container constraints and rejects conflicts and oversized selections', () => {
    const legacy = parseLoggingWorkbenchContext({ scope: 'pod', namespace: 'apps', pod: 'api', container: 'app' })
    expect(legacy.scope).toBe('container')
    expect(buildLoggingQueryPayload(legacy)).toMatchObject({ pod: 'api', container: 'app' })
    expect(validateLoggingContext(parseLoggingWorkbenchContext({ scope: 'pod', pod: 'a', pods: ['a', 'b'] }))).toContain('冲突')
    expect(validateLoggingContext(parseLoggingWorkbenchContext({ scope: 'container', pods: ['a', 'b'], containers: ['app'] }))).toContain('一个 Pod')
    expect(validateLoggingContext(parseLoggingWorkbenchContext({ scope: 'pod', pods: Array.from({ length: 51 }, (_, index) => `p-${index}`) }))).toContain('50')
    expect(validateLoggingContext(parseLoggingWorkbenchContext({ scope: 'pod', pods: ['api|.*'] }))).toContain('无效')
    expect(validateLoggingContext(parseLoggingWorkbenchContext({ scope: 'pod', pods: [] }))).toContain('需要填写')
    const conflict = parseLoggingWorkbenchContext({ scope: 'pod', pod: 'a', pods: ['a', 'b'] })
    const canonical = parseLoggingWorkbenchContext(buildLoggingWorkbenchQuery({}, conflict, 'query'))
    expect(validateLoggingContext(canonical)).toContain('冲突')
    const emptyConflict = parseLoggingWorkbenchContext({ scope: 'pod', pod: 'a', pods: [] })
    expect(validateLoggingContext(parseLoggingWorkbenchContext(buildLoggingWorkbenchQuery({}, emptyConflict, 'query')))).toBeDefined()
  })

  it('narrows a multi-pod investigation to the clicked container and preserves the original query', () => {
    const original = buildLoggingQueryPayload(parseLoggingWorkbenchContext({ scope: 'pod', pods: ['a', 'b'], namespace: 'apps' }))
    const narrowed = containerInvestigation(original, { timestamp: '2026-10-14T10:00:00Z', unixNano: '1', pod: 'b', container: 'app', message: 'needle' })!
    const request = buildLoggingQueryPayload(narrowed)
    expect(request).toMatchObject({ scope: 'container', pod: 'b', container: 'app' })
    expect(request.pods).toBeUndefined()
    expect(original.pods).toEqual(['a', 'b'])
  })

  it('summarizes only the active resource scope after switching from workloads to pods', () => {
    expect(loggingResourceSummary({ scope: 'pod', pods: ['api-1', 'api-2'], workloadNames: ['old-workload'] })).toBe('api-1、api-2')
  })
})
