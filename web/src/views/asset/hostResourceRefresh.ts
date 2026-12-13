import type { HostResourceSummary, HostSelfGateway } from '@/api/host'

export type { HostResourceSummary } from '@/api/host'

export const HOST_RESOURCE_AUTO_REFRESH_INTERVAL_MS = 60_000

export interface HostResourceRefreshRow {
  id: number
  managementMode?: string
  selfGateway?: HostSelfGateway | null
}

export interface HostResourceRefreshControllerOptions {
  getRows: () => HostResourceRefreshRow[]
  fetchSummaries: (ids: number[], signal: AbortSignal) => Promise<HostResourceSummary[]>
  applySummaries: (summaries: HostResourceSummary[]) => void
  isVisible: () => boolean
}

export interface HostResourceRefreshController {
  start: () => void
  stop: () => void
  refresh: () => Promise<void>
}

const resourceSummaryKeys = [
  'publicNetwork',
  'status',
  'statusText',
  'collectStatus',
  'collectStatusText',
  'collectError',
  'cpuCores',
  'cpuUsage',
  'memoryTotal',
  'memoryUsed',
  'memoryUsage',
  'diskTotal',
  'diskUsed',
  'diskUsage',
  'lastCollectAt',
  'agentLastHeartbeatAt',
  'agentLastReportAt',
  'managementModeText',
  'selfGateway'
] as const

const hasResourceReports = (row: HostResourceRefreshRow) =>
  row.managementMode === 'agent' || !!row.selfGateway

export const agentHostIDsFromRows = (rows: HostResourceRefreshRow[]): number[] =>
  [...new Set(
    rows
      .filter((row) => hasResourceReports(row) && Number.isInteger(row.id) && row.id > 0)
      .map((row) => row.id)
  )]

const resourceFieldsFromSummary = (summary: HostResourceSummary): Partial<HostResourceSummary> => {
  return Object.fromEntries(
    resourceSummaryKeys
      .filter((key) => key in summary)
      .map((key) => [key, summary[key]])
  ) as Partial<HostResourceSummary>
}

export const mergeAgentResourceSummaries = <T extends HostResourceRefreshRow>(
  rows: T[],
  summaries: HostResourceSummary[]
): T[] => {
  const summariesByID = new Map(
    summaries
      .filter((summary) => Number.isInteger(summary.id) && summary.id > 0)
      .map((summary) => [summary.id, summary])
  )

  return rows.map((row) => {
    const summary = summariesByID.get(row.id)
    if (!hasResourceReports(row) || !summary) {
      return row
    }

    return { ...row, ...resourceFieldsFromSummary(summary) } as T
  })
}

// Keep table row identities stable so Element Plus preserves the user's selection
// while an automatic resource refresh updates Agent-only fields.
export const applyAgentResourceSummariesInPlace = <T extends HostResourceRefreshRow>(
  rows: T[],
  summaries: HostResourceSummary[]
): void => {
  const summariesByID = new Map(
    summaries
      .filter((summary) => Number.isInteger(summary.id) && summary.id > 0)
      .map((summary) => [summary.id, summary])
  )

  for (const row of rows) {
    const summary = summariesByID.get(row.id)
    if (hasResourceReports(row) && summary) {
      Object.assign(row, resourceFieldsFromSummary(summary))
    }
  }
}

export const createHostResourceRefreshController = (
  options: HostResourceRefreshControllerOptions
): HostResourceRefreshController => {
  let active = false
  let requestInFlight = false
  let requestController: AbortController | undefined
  let interval: ReturnType<typeof setInterval> | undefined
  let generation = 0

  const refresh = async (): Promise<void> => {
    if (!active || requestInFlight || !options.isVisible()) {
      return
    }

    const ids = agentHostIDsFromRows(options.getRows())
    if (ids.length === 0) {
      return
    }

    const currentGeneration = generation
    const controller = new AbortController()
    requestController = controller
    requestInFlight = true

    try {
      const summaries = await options.fetchSummaries(ids, controller.signal)
      if (active && generation === currentGeneration && !controller.signal.aborted) {
        options.applySummaries(summaries)
      }
    } catch {
      // 自动刷新失败时保留当前页面保存的快照，不打断用户操作。
    } finally {
      if (requestController === controller) {
        requestController = undefined
        requestInFlight = false
      }
    }
  }

  const start = (): void => {
    if (active || !options.isVisible() || agentHostIDsFromRows(options.getRows()).length === 0) {
      return
    }

    active = true
    void refresh()
    interval = setInterval(() => {
      void refresh()
    }, HOST_RESOURCE_AUTO_REFRESH_INTERVAL_MS)
  }

  const stop = (): void => {
    active = false
    generation += 1

    if (interval !== undefined) {
      clearInterval(interval)
      interval = undefined
    }

    const controller = requestController
    requestController = undefined
    requestInFlight = false
    controller?.abort()
  }

  return { start, stop, refresh }
}
