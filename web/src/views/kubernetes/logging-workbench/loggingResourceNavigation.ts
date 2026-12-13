/** Resource log shortcuts share the workbench without retaining a second query UI. */
export type ResourceLoggingTarget =
  | { scope: 'workload'; namespace: string; workloadKind: string; workloadName: string }
  | { scope: 'pod'; namespace: string; pod: string }
  | { scope: 'container'; namespace: string; pod: string; container: string }

export interface WorkloadListContext {
  namespace: string
  tab: string
  name: string
}

const workloadTabs = new Set(['deployments', 'statefulsets', 'daemonsets', 'jobs', 'cronjobs', 'pods'])
const namespacePattern = /^[a-z0-9](?:[-a-z0-9]*[a-z0-9])?$/

function returnContext(query: Record<string, unknown>): Record<string, string> | undefined {
  const clusterId = query.returnClusterId
  const tab = query.returnTab
  const namespace = query.returnNamespace ?? ''
  const name = query.returnName ?? ''
  if (typeof clusterId !== 'string' || !/^[1-9]\d*$/.test(clusterId) || !Number.isSafeInteger(Number(clusterId))) return
  if (typeof tab !== 'string' || !workloadTabs.has(tab)) return
  if (typeof namespace !== 'string' || namespace.length > 63 || (namespace && !namespacePattern.test(namespace))) return
  if (typeof name !== 'string' || name.length > 253) return
  return { returnClusterId: clusterId, returnNamespace: namespace, returnTab: tab, returnName: name }
}

/** Preserve only structured return fields; never honor a URL or arbitrary router path. */
export function resourceEntryQuery(query: Record<string, unknown>): Record<string, string> {
  const result = returnContext(query) || {}
  if (query.resourceEntry === '1') result.resourceEntry = '1'
  return result
}

export function buildWorkloadReturnLocation(query: Record<string, unknown>) {
  const context = returnContext(query)
  if (!context) return undefined
  const result: Record<string, string> = { clusterId: context.returnClusterId!, tab: context.returnTab! }
  if (context.returnNamespace) result.namespace = context.returnNamespace
  if (context.returnName) result.name = context.returnName
  return { path: '/kubernetes/workloads', query: result }
}

export function buildResourceLoggingLocation(
  clusterId: number,
  target: ResourceLoggingTarget,
  context: WorkloadListContext,
) {
  return {
    name: 'K8sLoggingWorkbench',
    query: {
      clusterId: String(clusterId),
      view: 'query',
      range: '15m',
      ...target,
      ...resourceEntryQuery({
        resourceEntry: '1',
        returnClusterId: String(clusterId),
        returnNamespace: context.namespace,
        returnTab: context.tab,
        returnName: context.name,
      }),
    },
  }
}
