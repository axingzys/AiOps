import type { LocationQueryRaw } from 'vue-router'
import { buildLoggingWorkbenchQuery, parseLoggingWorkbenchContext, type LoggingWorkbenchContext } from '@/views/kubernetes/logging-workbench/loggingWorkbenchModel'
import { clearKubernetesPage, readKubernetesContext, readKubernetesPage, rememberedKubernetesNamespace, rememberKubernetesContext, writeKubernetesPage } from '@/views/kubernetes/composables/kubernetesPreferenceStorage'

const prefix = 'opshub:logging:selection:v1:'
const resources = ['namespace', 'scope', 'workloadKind', 'workloadName', 'workloadNames', 'pod', 'pods', 'container', 'containers']
const controls = [...resources, 'level', 'keywordMode', 'keywordMatch', 'ignoreCase', 'range', 'limit']
const hasOwn = (value: object, name: string) => Object.prototype.hasOwnProperty.call(value, name)

function key(owner: string, clusterId: number) { return `${prefix}${encodeURIComponent(owner)}:${clusterId}` }
export function lastLoggingCluster(owner: string): string | null {
  const id = readKubernetesContext(owner).clusterId
  return id ? String(id) : null
}
export function rememberLoggingCluster(owner: string, clusterId: number) {
  if (!owner || !clusterId) return
  try { localStorage.setItem(`${prefix}${encodeURIComponent(owner)}:cluster`, String(clusterId)) } catch { /* Storage may be disabled. */ }
  rememberKubernetesContext(clusterId, undefined, owner)
}
export function readLoggingSelection(owner: string, clusterId: number): LocationQueryRaw {
  try {
    const current = readKubernetesPage('logging', clusterId, owner)
    const saved = Object.keys(current).length ? current : JSON.parse(localStorage.getItem(key(owner, clusterId)) || 'null')
    if (!saved || typeof saved !== 'object' || Array.isArray(saved)) return {}
    const query: LocationQueryRaw = {}
    for (const name of controls) if (hasOwn(saved, name)) query[name] = saved[name]
    const normalized = buildLoggingWorkbenchQuery({}, parseLoggingWorkbenchContext(query), 'query')
    return Object.fromEntries(controls.filter(name => name in normalized).map(name => [name, normalized[name]]))
  } catch { return {} }
}
export function rememberLoggingSelection(owner: string, clusterId: number, context: LoggingWorkbenchContext) {
  if (!owner || !clusterId) return
  const query = buildLoggingWorkbenchQuery({}, context, 'query')
  const selection = Object.fromEntries(controls.filter(name => name in query).map(name => [name, query[name]]))
  // Absolute dates, search terms and field filters belong to the individual tab.
  if (selection.range === 'custom') selection.range = '15m'
  try { localStorage.setItem(key(owner, clusterId), JSON.stringify(selection)) } catch { /* Best effort. */ }
  writeKubernetesPage('logging', clusterId, selection, owner)
  rememberKubernetesContext(clusterId, context.namespace, owner)
  rememberLoggingCluster(owner, clusterId)
}
export function clearLoggingSelection(owner: string, clusterId: number) {
  try { localStorage.removeItem(key(owner, clusterId)) } catch { /* Best effort. */ }
  clearKubernetesPage('logging', clusterId, owner)
}
export function applyLoggingSelection(owner: string, query: LocationQueryRaw): { query: LocationQueryRaw; remembered: boolean } {
  const clusterId = Number(query.clusterId || lastLoggingCluster(owner))
  const saved = Number.isSafeInteger(clusterId) && clusterId > 0 ? readLoggingSelection(owner, clusterId) : {}
  // A resource link is a complete resource scope. Never mix its namespace with a remembered workload or Pod.
  const explicitResources = resources.some(name => hasOwn(query, name)) || Boolean(query.shareId)
  const defaults = Object.fromEntries(Object.entries(saved).filter(([name]) => !explicitResources || !resources.includes(name)))
  const namespace = rememberedKubernetesNamespace(clusterId, owner)
  if (!explicitResources && namespace && namespace !== saved.namespace) {
    for (const name of resources) delete defaults[name]
    defaults.namespace = namespace; defaults.scope = 'namespace'
  }
  return {
    query: { ...(clusterId > 0 ? { clusterId: String(clusterId) } : {}), ...defaults, ...query },
    remembered: !explicitResources && (Boolean(namespace) || resources.some(name => name in saved)),
  }
}
