import { afterEach, describe, expect, it, vi } from 'vitest'
import request from '../../utils/request'
import {
  agentHostIDsFromRows,
  applyAgentResourceSummariesInPlace,
  createHostResourceRefreshController,
  mergeAgentResourceSummaries,
  type HostResourceSummary
} from './hostResourceRefresh'

const messageError = vi.hoisted(() => vi.fn())

vi.mock('element-plus', () => ({
  ElMessage: {
    error: messageError
  }
}))

const deferred = <T>() => {
  let resolve!: (value: T | PromiseLike<T>) => void
  const promise = new Promise<T>((next) => {
    resolve = next
  })

  return { promise, resolve }
}

const flushPromises = async () => {
  await Promise.resolve()
  await Promise.resolve()
}

describe('host resource refresh', () => {
  afterEach(() => {
    vi.useRealTimers()
  })

  it('sends only unique current-page Agent IDs', () => {
    expect(agentHostIDsFromRows([
      { id: 11, managementMode: 'agent' },
      { id: 11, managementMode: 'agent' },
      { id: 12, managementMode: 'ssh' },
      { id: 0, managementMode: 'agent' }
    ])).toEqual([11])
  })

  it('never overwrites an SSH row when summary IDs collide', () => {
    const rows = mergeAgentResourceSummaries(
      [
        { id: 11, managementMode: 'agent', cpuUsage: 10 },
        { id: 12, managementMode: 'ssh', cpuUsage: 20 }
      ],
      [
        { id: 11, cpuUsage: 40 },
        { id: 12, cpuUsage: 90 }
      ]
    )

    expect(rows.map((row) => row.cpuUsage)).toEqual([40, 20])
  })

  it('updates Agent resources without replacing selected table row identities', () => {
    const selectedAgentRow = { id: 11, managementMode: 'agent', cpuUsage: 10 }
    const sshRow = { id: 12, managementMode: 'ssh', cpuUsage: 20 }
    const rows = [selectedAgentRow, sshRow]

    applyAgentResourceSummariesInPlace(rows, [
      { id: 11, cpuUsage: 40 },
      { id: 12, cpuUsage: 90 }
    ])

    expect(rows[0]).toBe(selectedAgentRow)
    expect(rows[1]).toBe(sshRow)
    expect(rows).toEqual([
      { id: 11, managementMode: 'agent', cpuUsage: 40 },
      { id: 12, managementMode: 'ssh', cpuUsage: 20 }
    ])
  })

  it('starts immediately, skips a pending interval tick, and merges the settled snapshot', async () => {
    vi.useFakeTimers()
    let rows = [{ id: 11, managementMode: 'agent', cpuUsage: 10 }]
    const firstSnapshot = deferred<HostResourceSummary[]>()
    const fetchSummaries = vi.fn(() => firstSnapshot.promise)
    const controller = createHostResourceRefreshController({
      getRows: () => rows,
      fetchSummaries,
      applySummaries: (summaries) => {
        rows = mergeAgentResourceSummaries(rows, summaries)
      },
      isVisible: () => true
    })

    controller.start()

    expect(fetchSummaries).toHaveBeenCalledWith([11], expect.any(AbortSignal))
    vi.advanceTimersByTime(60_000)
    expect(fetchSummaries).toHaveBeenCalledTimes(1)

    firstSnapshot.resolve([{ id: 11, cpuUsage: 40 }])
    await flushPromises()

    expect(rows).toEqual([{ id: 11, managementMode: 'agent', cpuUsage: 40 }])
    controller.stop()
  })

  it('aborts and does not apply a late snapshot after stop', async () => {
    vi.useFakeTimers()
    let rows = [{ id: 11, managementMode: 'agent', cpuUsage: 10 }]
    const lateSnapshot = deferred<HostResourceSummary[]>()
    let requestSignal: AbortSignal | undefined
    const controller = createHostResourceRefreshController({
      getRows: () => rows,
      fetchSummaries: (_ids, signal) => {
        requestSignal = signal
        return lateSnapshot.promise
      },
      applySummaries: (summaries) => {
        rows = mergeAgentResourceSummaries(rows, summaries)
      },
      isVisible: () => true
    })

    controller.start()
    controller.stop()
    lateSnapshot.resolve([{ id: 11, cpuUsage: 99 }])
    await flushPromises()

    expect(requestSignal?.aborted).toBe(true)
    expect(rows).toEqual([{ id: 11, managementMode: 'agent', cpuUsage: 10 }])
  })
})

describe('automatic refresh request errors', () => {
  afterEach(() => {
    messageError.mockClear()
    vi.unstubAllGlobals()
  })

  it('suppresses marked response and transport errors without changing their rejected result', async () => {
    vi.stubGlobal('localStorage', {
      getItem: vi.fn(() => null),
      removeItem: vi.fn()
    })

    await expect(request.get('/api/v1/hosts/resource-summaries', {
      skipErrorMessage: true,
      adapter: async (config) => ({
        data: { code: 500, message: 'summary unavailable' },
        status: 200,
        statusText: 'OK',
        headers: {},
        config
      })
    })).rejects.toMatchObject({ code: 500, message: 'summary unavailable' })

    await expect(request.get('/api/v1/hosts/resource-summaries', {
      skipErrorMessage: true,
      adapter: async (config) => {
        const error = new Error('request canceled') as Error & { config?: unknown }
        error.config = config
        throw error
      }
    })).rejects.toThrow('request canceled')

    expect(messageError).not.toHaveBeenCalled()
  })

  it('continues to show errors for unmarked requests', async () => {
    vi.stubGlobal('localStorage', {
      getItem: vi.fn(() => null),
      removeItem: vi.fn()
    })

    await expect(request.get('/api/v1/hosts/resource-summaries', {
      adapter: async (config) => ({
        data: { code: 500, message: 'summary unavailable' },
        status: 200,
        statusText: 'OK',
        headers: {},
        config
      })
    })).rejects.toMatchObject({ code: 500, message: 'summary unavailable' })

    expect(messageError).toHaveBeenCalledWith('summary unavailable')
  })
})
