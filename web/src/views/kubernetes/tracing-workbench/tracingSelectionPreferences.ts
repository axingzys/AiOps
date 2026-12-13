import type { LocationQueryRaw } from 'vue-router'
import { hasPreferenceKey, readKubernetesContext, readKubernetesPage, rememberedKubernetesNamespace } from '../composables/kubernetesPreferenceStorage'

export function applyTracingSelection(owner: string, incoming: LocationQueryRaw): LocationQueryRaw {
  const clusterId = Number(incoming.clusterId || readKubernetesContext(owner).clusterId)
  const saved = clusterId > 0 ? readKubernetesPage('tracing', clusterId, owner) : {}
  const query: LocationQueryRaw = clusterId > 0 ? { clusterId: String(clusterId) } : {}
  const namespace = rememberedKubernetesNamespace(clusterId, owner)
  if (namespace !== undefined) query.namespace = namespace
  for (const key of ['mode', 'serviceName', 'minDurationMs', 'maxDurationMs', 'errorOnly']) {
    const value = saved[key]
    if (typeof value === 'string') query[key] = value
    else if (typeof value === 'boolean') query[key] = value ? 'true' : 'false'
  }
  // A log/trace link describes its own query mode and cannot inherit an old search form.
  if (incoming.mode === 'services') { delete query.serviceName; delete query.minDurationMs; delete query.maxDurationMs; delete query.errorOnly }
  if (incoming.traceId) { query.mode = 'id'; delete query.serviceName; delete query.minDurationMs; delete query.maxDurationMs; delete query.errorOnly }
  if (!hasPreferenceKey(incoming, 'start') && !hasPreferenceKey(incoming, 'end')) {
    const minutes = incoming.mode === 'services' ? 60 : ['15m', '60m', '1440m'].includes(saved.relativeRange) ? Number(saved.relativeRange.slice(0, -1)) : 15
    const now = Date.now()
    query.start = new Date(now - minutes * 60_000).toISOString(); query.end = new Date(now).toISOString()
  }
  return { ...query, ...incoming }
}
