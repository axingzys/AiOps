import { describe, expect, it } from 'vitest'
import {
  buildNetworkClusterQuery,
  createNetworkClusterRouteSynchronizer,
  isCanonicalNetworkClusterQuery,
  parseNetworkClusterId,
  resolveNetworkClusterId
} from './networkRouteState'

describe('network cluster URL state', () => {
  it.each([
    ['42', 42],
    [' 7 ', 7],
    [8, 8],
    [['9', '10'], 9],
    ['', undefined],
    ['0', undefined],
    ['-1', undefined],
    ['1.5', undefined],
    ['not-a-cluster', undefined],
    [Number.MAX_SAFE_INTEGER + 1, undefined]
  ])('parses %j as a positive safe cluster id', (value, expected) => {
    expect(parseNetworkClusterId(value)).toBe(expected)
  })

  it('uses accessible URL state before validated storage and the first cluster', () => {
    expect(resolveNetworkClusterId([1, 2, 3], '2', '3')).toBe(2)
    expect(resolveNetworkClusterId([1, 2, 3], '999', '3')).toBe(3)
    expect(resolveNetworkClusterId([1, 2, 3], '999', '998')).toBe(1)
    expect(resolveNetworkClusterId([], '1', '1')).toBeUndefined()
  })

  it('preserves unrelated query state while normalizing clusterId', () => {
    expect(buildNetworkClusterQuery({ tab: 'ingresses', q: 'api' }, 12)).toEqual({
      tab: 'ingresses',
      q: 'api',
      clusterId: '12'
    })
  })

  it('recognizes only the canonical URL representation', () => {
    expect(isCanonicalNetworkClusterQuery('12', 12)).toBe(true)
    expect(isCanonicalNetworkClusterQuery('012', 12)).toBe(false)
    expect(isCanonicalNetworkClusterQuery(['12'], 12)).toBe(false)
  })

  it('repairs an older pending navigation so the latest cluster wins', async () => {
    let currentQuery: unknown = '1'
    const replacements: number[] = []
    const resolvers: Array<() => void> = []
    const synchronizer = createNetworkClusterRouteSynchronizer({
      currentQueryValue: () => currentQuery,
      replace: clusterId => new Promise(resolve => {
        replacements.push(clusterId)
        resolvers.push(() => {
          currentQuery = String(clusterId)
          resolve(true)
        })
      })
    })

    const first = synchronizer.sync(2)
    await Promise.resolve()
    const latest = synchronizer.sync(1)
    expect(replacements).toEqual([2])

    resolvers.shift()?.()
    await expect(first).resolves.toBe('superseded')
    await Promise.resolve()
    expect(replacements).toEqual([2, 1])

    resolvers.shift()?.()
    await expect(latest).resolves.toBe('applied')
    expect(currentQuery).toBe('1')
  })

  it('reports only a current replacement failure', async () => {
    let failures = 0
    const synchronizer = createNetworkClusterRouteSynchronizer({
      currentQueryValue: () => '1',
      replace: async () => false,
      onFailure: () => { failures += 1 }
    })

    await expect(synchronizer.sync(2)).resolves.toBe('failed')
    expect(failures).toBe(1)
    synchronizer.dispose()
    await expect(synchronizer.sync(3)).resolves.toBe('disposed')
    expect(failures).toBe(1)
  })

  it('lets a newer external route invalidate a pending internal navigation', async () => {
    let currentQuery: unknown = '1'
    let resolveReplacement: ((value: boolean) => void) | undefined
    let failures = 0
    const synchronizer = createNetworkClusterRouteSynchronizer({
      currentQueryValue: () => currentQuery,
      replace: () => new Promise(resolve => { resolveReplacement = resolve }),
      onFailure: () => { failures += 1 }
    })

    const pending = synchronizer.sync(2)
    await Promise.resolve()
    expect(synchronizer.inFlightTarget()).toBe(2)

    currentQuery = '3'
    synchronizer.invalidate()
    resolveReplacement?.(false)

    await expect(pending).resolves.toBe('superseded')
    await expect(synchronizer.sync(3)).resolves.toBe('applied')
    expect(currentQuery).toBe('3')
    expect(failures).toBe(0)
  })

  it('supersedes queued work before navigation starts', async () => {
    const replacements: number[] = []
    const synchronizer = createNetworkClusterRouteSynchronizer({
      currentQueryValue: () => '1',
      replace: async clusterId => {
        replacements.push(clusterId)
        return true
      }
    })

    const older = synchronizer.sync(2)
    const latest = synchronizer.sync(3)
    await expect(older).resolves.toBe('superseded')
    await expect(latest).resolves.toBe('failed')
    expect(replacements).toEqual([3])
  })

  it('turns a rejected router replacement into a controlled failure', async () => {
    let failures = 0
    const synchronizer = createNetworkClusterRouteSynchronizer({
      currentQueryValue: () => '1',
      replace: async () => { throw new Error('navigation rejected') },
      onFailure: () => { failures += 1 }
    })

    await expect(synchronizer.sync(2)).resolves.toBe('failed')
    expect(failures).toBe(1)
  })

  it('returns disposed when teardown happens during an active navigation', async () => {
    let finish: ((value: boolean) => void) | undefined
    const synchronizer = createNetworkClusterRouteSynchronizer({
      currentQueryValue: () => '1',
      replace: () => new Promise(resolve => { finish = resolve })
    })

    const pending = synchronizer.sync(2)
    await Promise.resolve()
    synchronizer.dispose()
    finish?.(true)
    await expect(pending).resolves.toBe('disposed')
    expect(synchronizer.inFlightTarget()).toBeUndefined()
  })
})
