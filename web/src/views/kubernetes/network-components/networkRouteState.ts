import type { LocationQueryRaw } from 'vue-router'

export function parseNetworkClusterId(value: unknown): number | undefined {
  const candidate = Array.isArray(value) ? value[0] : value
  if (typeof candidate === 'number') {
    return Number.isSafeInteger(candidate) && candidate > 0 ? candidate : undefined
  }
  if (typeof candidate !== 'string' || !/^\d+$/.test(candidate.trim())) return undefined
  const parsed = Number(candidate.trim())
  return Number.isSafeInteger(parsed) && parsed > 0 ? parsed : undefined
}

export function isCanonicalNetworkClusterQuery(value: unknown, clusterId: number): boolean {
  return typeof value === 'string' && value === String(clusterId)
}

/** URL wins only after it has been checked against the caller's accessible cluster list. */
export function resolveNetworkClusterId(
  accessibleClusterIds: number[],
  routeClusterId: unknown,
  storedClusterId: unknown
): number | undefined {
  const allowed = new Set(accessibleClusterIds.filter(id => Number.isSafeInteger(id) && id > 0))
  const routeId = parseNetworkClusterId(routeClusterId)
  if (routeId !== undefined && allowed.has(routeId)) return routeId
  const storedId = parseNetworkClusterId(storedClusterId)
  if (storedId !== undefined && allowed.has(storedId)) return storedId
  return accessibleClusterIds.find(id => allowed.has(id))
}

export function buildNetworkClusterQuery(
  currentQuery: Record<string, unknown>,
  clusterId: number
): LocationQueryRaw {
  return { ...currentQuery, clusterId: String(clusterId) } as LocationQueryRaw
}

export type NetworkClusterRouteSyncResult = 'applied' | 'superseded' | 'failed' | 'disposed'

interface NetworkClusterRouteSynchronizerOptions {
  currentQueryValue: () => unknown
  replace: (clusterId: number) => Promise<boolean>
  onFailure?: () => void
}

/**
 * Serializes route replacement so an older pending navigation can never win
 * over the user's latest cluster choice. A later request invalidates queued
 * work, but still runs after an already-started router operation to repair the
 * URL if that older operation completed first.
 */
export function createNetworkClusterRouteSynchronizer(
  options: NetworkClusterRouteSynchronizerOptions
) {
  let generation = 0
  let disposed = false
  let inFlightTarget: number | undefined
  let queue: Promise<void> = Promise.resolve()

  const sync = (clusterId: number): Promise<NetworkClusterRouteSyncResult> => {
    const requestGeneration = ++generation
    const operation = queue.then(async (): Promise<NetworkClusterRouteSyncResult> => {
      if (disposed) return 'disposed'
      if (requestGeneration !== generation) return 'superseded'
      if (isCanonicalNetworkClusterQuery(options.currentQueryValue(), clusterId)) return 'applied'

      inFlightTarget = clusterId
      let replaced = false
      try {
        replaced = await options.replace(clusterId)
      } catch {
        replaced = false
      } finally {
        if (inFlightTarget === clusterId) inFlightTarget = undefined
      }

      if (disposed) return 'disposed'
      if (requestGeneration !== generation) return 'superseded'
      if (!replaced || !isCanonicalNetworkClusterQuery(options.currentQueryValue(), clusterId)) {
        options.onFailure?.()
        return 'failed'
      }
      return 'applied'
    })
    queue = operation.then(() => undefined, () => undefined)
    return operation
  }

  return {
    sync,
    invalidate: () => {
      generation += 1
    },
    dispose: () => {
      disposed = true
      generation += 1
    },
    inFlightTarget: () => inFlightTarget
  }
}
