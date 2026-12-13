import { describe, expect, it, vi } from 'vitest'
import {
  databaseRouteInstanceID,
  normalizeDatabaseRouteQuery,
  normalizeDatabaseTab,
  resolveVisibleDatabaseTab,
  useDatabaseRouteQuery,
  type DatabaseWorkbenchTab
} from './useDatabaseRouteQuery'

describe('database route query', () => {
  it('keeps supported tabs and maps the retired replication tab to topology', () => {
    expect(normalizeDatabaseTab('audit')).toBe('audit')
    expect(normalizeDatabaseTab('replication')).toBe('topology')
    expect(normalizeDatabaseTab('unknown')).toBe('instances')
  })

  it('falls back to the first visible tab when a target is not authorized', () => {
    const visible: DatabaseWorkbenchTab[] = ['instances', 'schemas', 'audit']
    expect(resolveVisibleDatabaseTab('backup', visible)).toEqual({ tab: 'instances', redirected: true })
    expect(resolveVisibleDatabaseTab('audit', visible)).toEqual({ tab: 'audit', redirected: false })
    expect(resolveVisibleDatabaseTab('replication', ['instances', 'topology'])).toEqual({
      tab: 'topology',
      redirected: true
    })
  })

  it('only retains filters supported by the target tab', () => {
    expect(normalizeDatabaseRouteQuery(
      { tab: 'audit', instanceId: '8', riskLevel: 'high', schemaName: 'legacy' },
      'diagnosis',
      { performanceRange: '15m', panel: 'capacity' }
    )).toEqual({ tab: 'diagnosis', instanceId: '8', performanceRange: '15m', panel: 'capacity' })
  })

  it('drops invalid instance ids', () => {
    expect(databaseRouteInstanceID('12')).toBe(12)
    expect(databaseRouteInstanceID('-1')).toBeUndefined()
    expect(databaseRouteInstanceID('1.5')).toBeUndefined()
    expect(normalizeDatabaseRouteQuery({}, 'instances', { instanceId: 'not-an-id' })).toEqual({ tab: 'instances' })
  })

  it('keeps exact PostgreSQL database names only on database-aware tabs', () => {
    const name = 'Sales-开发 " '
    expect(normalizeDatabaseRouteQuery({}, 'query', { instanceId: 7, databaseName: name })).toEqual({ tab: 'query', instanceId: '7', databaseName: name })
    expect(normalizeDatabaseRouteQuery({ databaseName: '*' }, 'schemas')).toEqual({ tab: 'schemas', databaseName: '*' })
    expect(normalizeDatabaseRouteQuery({ databaseName: name }, 'topology')).toEqual({ tab: 'topology' })
  })

  it('preserves a validated evidence window when normalizing a database audit deep link', () => {
    const context = { contextId: 'context-id', evidenceApplicationId: 'app-id', evidenceFrom: '2026-10-03T00:00:00Z', evidenceTo: '2026-10-03T01:00:00Z' }
    expect(normalizeDatabaseRouteQuery({ ...context, instanceId: '8', token: 'drop-me' }, 'audit')).toEqual({ ...context, from: context.evidenceFrom, to: context.evidenceTo, tab: 'audit', instanceId: '8' })
  })

  it('supports replace for state sync and push for user navigation', async () => {
    const replace = vi.fn().mockResolvedValue(undefined)
    const push = vi.fn().mockResolvedValue(undefined)
    const route = { query: { tab: 'instances', environment: 'prod' } } as any
    const router = { replace, push } as any
    const navigation = useDatabaseRouteQuery(route, router)

    await navigation.replaceDatabaseRoute('instances', { instanceId: 3 })
    expect(replace).toHaveBeenCalledWith({
      query: { tab: 'instances', environment: 'prod', instanceId: '3' }
    })

    await navigation.pushDatabaseRoute('topology', { instanceId: 3 })
    expect(push).toHaveBeenCalledWith({ query: { tab: 'topology', instanceId: '3' } })
  })
})
