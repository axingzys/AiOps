import { userPreferenceScope } from '@/utils/userPreferenceScope'

const prefix = 'opshub:kubernetes:preferences:v1:'
export const hasPreferenceKey = (value: object, name: string) => Object.prototype.hasOwnProperty.call(value, name)
export const preferenceClusterId = (value: unknown): number | undefined => {
  const id = Number(value)
  return Number.isSafeInteger(id) && id > 0 ? id : undefined
}
function read(key: string, session = false): Record<string, any> {
  try {
    const value = JSON.parse((session ? sessionStorage : localStorage).getItem(key) || '{}')
    return value && typeof value === 'object' && !Array.isArray(value) ? value : {}
  } catch { return {} }
}
function write(key: string, value: object, session = false) {
  try { (session ? sessionStorage : localStorage).setItem(key, JSON.stringify(value)) } catch { /* Browser storage is optional. */ }
}
export function readKubernetesContext(owner = userPreferenceScope()): { clusterId?: number; namespaces: Record<string, string> } {
  if (!owner) return { namespaces: {} }
  const saved = read(`${prefix}${owner}:context`)
  // The previous log preferences were already isolated by account, so they can be migrated safely.
  let legacy: string | null = null
  try { legacy = localStorage.getItem(`opshub:logging:selection:v1:${encodeURIComponent(owner)}:cluster`) } catch { /* Best effort. */ }
  return { clusterId: preferenceClusterId(saved.clusterId) || preferenceClusterId(legacy), namespaces: saved.namespaces && typeof saved.namespaces === 'object' && !Array.isArray(saved.namespaces) ? saved.namespaces : {} }
}
export function rememberKubernetesContext(clusterId: number, namespace?: string, owner = userPreferenceScope()) {
  if (!owner || !preferenceClusterId(clusterId)) return
  const saved = readKubernetesContext(owner)
  saved.clusterId = clusterId
  if (typeof namespace === 'string' && namespace.length <= 253) saved.namespaces[String(clusterId)] = namespace
  write(`${prefix}${owner}:context`, saved)
}
export function rememberedKubernetesNamespace(clusterId: number, owner = userPreferenceScope()): string | undefined {
  const saved = readKubernetesContext(owner).namespaces[String(clusterId)]
  if (typeof saved === 'string') return saved
  try {
    const legacy = read(`opshub:logging:selection:v1:${encodeURIComponent(owner)}:${clusterId}`)
    return typeof legacy.namespace === 'string' ? legacy.namespace : undefined
  } catch { return undefined }
}
const pageKey = (page: string, clusterId: number | undefined, owner: string) => `${prefix}${owner}:page:${page}:${clusterId || 'global'}`
export function readKubernetesPage(page: string, clusterId?: number, owner = userPreferenceScope(), session = false) {
  return owner ? read(pageKey(page, clusterId, owner), session) : {}
}
export function writeKubernetesPage(page: string, clusterId: number | undefined, value: object, owner = userPreferenceScope(), session = false) {
  if (owner) write(pageKey(page, clusterId, owner), value, session)
}
export function clearKubernetesPage(page: string, clusterId?: number, owner = userPreferenceScope()) {
  if (!owner) return
  try { localStorage.removeItem(pageKey(page, clusterId, owner)); sessionStorage.removeItem(pageKey(page, clusterId, owner)) } catch { /* Best effort. */ }
}
