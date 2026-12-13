import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { createIdempotencyKey } from '@/utils/idempotency'
import { userPreferenceScope } from '@/utils/userPreferenceScope'
import { clearKubernetesPage, hasPreferenceKey, preferenceClusterId, readKubernetesContext, readKubernetesPage, rememberedKubernetesNamespace, rememberKubernetesContext, writeKubernetesPage } from './kubernetesPreferenceStorage'
import { kubernetesPreferenceRegistrations, type KubernetesPreferenceRegistration } from './kubernetesPreferenceRegistry'

export { kubernetesPreferenceRegistrations, type KubernetesPreferenceRegistration }

type Model = { value: any }
export interface KubernetesPreferenceField {
  model: Model
  query?: string
  aliases?: string[]
  values?: readonly any[]
  default?: any
  session?: boolean
  parse?: (value: unknown) => any
  validate?: (value: any) => boolean
}
export const preferenceField = (model: Model, options: Omit<KubernetesPreferenceField, 'model'> = {}): KubernetesPreferenceField => ({ model, ...options })
const clone = (value: any) => value === undefined ? undefined : JSON.parse(JSON.stringify(value))

export function useKubernetesPreferences(options: {
  page: string
  cluster?: Model
  namespace?: Model
  namespaceDefault?: string
  rememberedNamespace?: boolean
  fields?: Record<string, Model | KubernetesPreferenceField>
  onReset?: () => void | Promise<void>
  publishContext?: boolean
  active?: () => boolean
}) {
  const route = useRoute(), router = useRouter(), owner = userPreferenceScope()
  const path = route.path, registrationId = createIdempotencyKey('pref'), notice = ref('')
  const fields = Object.fromEntries(Object.entries(options.fields || {}).map(([key, value]) => [key, 'model' in value ? value as KubernetesPreferenceField : preferenceField(value)]))
  const defaults = Object.fromEntries(Object.entries(fields).map(([key, field]) => [key, clone(hasPreferenceKey(field, 'default') ? field.default : field.model.value)]))
  const namespaceDefault = options.namespaceDefault ?? ''
  let scope: number | undefined, restoring = false, revision = 0, firstScope = true, namespaceFromMemory = false, mounted = true
  const active = () => router.currentRoute.value.path === path && (!route.query.workspaceId || router.currentRoute.value.query.workspaceId === route.query.workspaceId) && (options.active?.() ?? true)
  const valid = (field: KubernetesPreferenceField, value: any, fallback: any) => {
    if (field.validate && !field.validate(value)) return false
    if (field.values) return field.values.some(item => JSON.stringify(item) === JSON.stringify(value))
    if (Array.isArray(fallback)) return Array.isArray(value) && value.length <= 100 && value.every(item => ['string', 'number'].includes(typeof item))
    return typeof value === typeof fallback && (typeof value !== 'string' || value.length <= 1000) && (typeof value !== 'number' || Number.isFinite(value))
  }
  function routeValue(field: KubernetesPreferenceField, value: any, fallback: any) {
    if (field.parse) return field.parse(value)
    if (typeof fallback === 'boolean') return value === 'true' || value === '1' || value === true
    if (typeof fallback === 'number') return Number(value)
    if (Array.isArray(fallback)) return Array.isArray(value) ? value : String(value || '').split(',').filter(Boolean)
    return typeof value === 'string' ? value : fallback
  }
  function persist() {
    if (!owner || restoring || !active()) return
    const local: Record<string, any> = {}, session: Record<string, any> = {}
    for (const [key, field] of Object.entries(fields)) {
      const value = field.model.value
      if (valid(field, value, defaults[key])) (field.session ? session : local)[key] = clone(value)
    }
    writeKubernetesPage(options.page, scope, local, owner)
    writeKubernetesPage(options.page, scope, session, owner, true)
  }
  function restoreCluster(id = preferenceClusterId(options.cluster?.value), incoming = firstScope) {
    const ticket = ++revision
    restoring = true; scope = id; notice.value = ''
    const local = readKubernetesPage(options.page, id, owner), session = readKubernetesPage(options.page, id, owner, true)
    if (options.namespace) {
      const explicit = incoming && hasPreferenceKey(route.query, 'namespace')
      const saved = id ? rememberedKubernetesNamespace(id, owner) : undefined
      namespaceFromMemory = saved !== undefined && (!explicit || options.rememberedNamespace === true)
      options.namespace.value = explicit && typeof route.query.namespace === 'string' ? route.query.namespace : saved ?? namespaceDefault
    }
    for (const [key, field] of Object.entries(fields)) {
      const saved = field.session ? session : local
      let value = hasPreferenceKey(saved, key) ? saved[key] : defaults[key]
      const queryKey = [field.query, ...(field.aliases || [])].find(name => name && hasPreferenceKey(route.query, name))
      if (incoming && queryKey) value = routeValue(field, route.query[queryKey], defaults[key])
      field.model.value = clone(valid(field, value, defaults[key]) ? value : defaults[key])
    }
    firstScope = false
    void nextTick().then(() => {
      if (ticket !== revision) return
      restoring = false
      if (Object.keys(fields).length) persist()
    })
  }
  function resolveCluster(clusters: { id: number }[], explicit: unknown = route.query.clusterId): number | undefined {
    const desired = explicit !== undefined ? preferenceClusterId(explicit) : readKubernetesContext(owner).clusterId
    if (desired && clusters.some(cluster => cluster.id === desired)) {
      if (active() && options.publishContext !== false) rememberKubernetesContext(desired, preferenceClusterId(options.cluster?.value) === desired ? options.namespace?.value : undefined, owner)
      return desired
    }
    if (explicit !== undefined || desired) {
      notice.value = '记住的集群或链接指定的集群不存在，或当前账号无权访问，请重新选择。'
      return undefined
    }
    const initial = clusters[0]?.id
    if (initial && active() && options.publishContext !== false) rememberKubernetesContext(initial, undefined, owner)
    return initial
  }
  function validateNamespaces(items: { name: string }[] | string[]): boolean {
    const namespace = options.namespace?.value
    if (!namespaceFromMemory || !namespace || items.some(item => (typeof item === 'string' ? item : item.name) === namespace)) return true
    notice.value = `上次选择的命名空间 ${namespace} 已不存在或当前账号无权访问，请重新选择。`
    return false
  }
  async function reset() {
    if (!mounted || !active()) return
    restoring = true; revision++
    clearKubernetesPage(options.page, scope, owner)
    for (const [key, field] of Object.entries(fields)) field.model.value = clone(defaults[key])
    if (options.namespace) options.namespace.value = namespaceDefault
    namespaceFromMemory = false; notice.value = ''
    const query = { ...route.query }
    for (const field of Object.values(fields)) for (const key of [field.query, ...(field.aliases || [])]) if (key) delete query[key]
    if (options.namespace) query.namespace = namespaceDefault
    await router.replace({ path: route.path, query })
    await nextTick(); restoring = false
    if (scope && options.publishContext !== false) rememberKubernetesContext(scope, options.namespace?.value, owner)
    await options.onReset?.()
  }
  if (options.cluster) {
    watch(() => options.cluster!.value, value => {
      const id = preferenceClusterId(value)
      if (!id) return
      restoreCluster(id)
      if (owner && active() && options.publishContext !== false) rememberKubernetesContext(id, options.namespace?.value, owner)
    }, { flush: 'sync' })
  }
  restoreCluster(preferenceClusterId(options.cluster?.value))
  // The first valid cluster still needs the route's explicit resource scope.
  if (options.cluster && !scope) firstScope = true
  if (options.namespace) watch(() => options.namespace!.value, value => {
    if (restoring || !active()) return
    namespaceFromMemory = false; notice.value = ''
    if (scope && options.publishContext !== false) rememberKubernetesContext(scope, value, owner)
  })
  if (Object.keys(fields).length) watch(() => Object.values(fields).map(field => field.model.value), persist, { deep: true })
  if (options.active) watch(options.active, (visible, previous) => { if (visible && !previous) restoreCluster(undefined, false) })
  if (owner) kubernetesPreferenceRegistrations.set(registrationId, { active, notice, reset })
  onBeforeUnmount(() => { mounted = false; revision++; kubernetesPreferenceRegistrations.delete(registrationId) })
  return { resolveCluster, restoreCluster, validateNamespaces, reset, notice, persist, rememberedNamespace: (id: number) => rememberedKubernetesNamespace(id, owner), contextCluster: computed(() => readKubernetesContext(owner).clusterId) }
}
