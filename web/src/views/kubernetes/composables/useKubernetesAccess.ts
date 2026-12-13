import { computed, onBeforeUnmount, onMounted, ref, unref, watch, type Ref } from 'vue'
import { getCurrentClusterAccess, memberAccessError, type CurrentClusterAccess, type MemberPolicyRule } from '@/api/memberAccess'

export function resourceRulesAllow(rules: MemberPolicyRule[], verb: string, group: string, resource: string, name = '') {
  const includes = (values: string[] | undefined, value: string) => Boolean(values?.includes('*') || values?.includes(value))
  return rules.some(rule => {
    if (!includes(rule.verbs, verb) || !includes(rule.apiGroups, group)) return false
    if (!includes(rule.resources, resource) && !(resource.includes('/') && rule.resources?.includes(`*/${resource.split('/')[1]}`))) return false
    return !rule.resourceNames?.length || Boolean(name && rule.resourceNames.includes(name))
  })
}

/** Scope-bound snapshots are only a UI hint; all API requests use server RBAC. */
export function useKubernetesAccess(clusterId: Ref<number | undefined>, namespace?: Ref<string | undefined>) {
  const access = ref<CurrentClusterAccess | null>(null)
  const loading = ref(false)
  const error = ref('')
  let generation = 0
  let disposed = false
  let interval: ReturnType<typeof setInterval> | undefined

  async function refresh() {
    const id = unref(clusterId)
    const ns = namespace ? unref(namespace) || '' : ''
    const version = ++generation
    error.value = ''
    loading.value = Boolean(id)
    if (!id) { access.value = null; return }
    try {
      const result = await getCurrentClusterAccess(id, ns)
      if (disposed || version !== generation || id !== unref(clusterId)) return
      if (result.clusterId !== id || !result.credentialReady) throw new Error('当前集群授权尚未就绪')
      access.value = result
    } catch (failure) {
      if (!disposed && version === generation) {
        access.value = null
        error.value = memberAccessError(failure)
      }
    } finally {
      if (!disposed && version === generation) loading.value = false
    }
  }

  function can(action: string, scope?: string) {
    const value = access.value
    if (!value || error.value) return false
    if (value.platformAdmin) return true
    const ns = scope ?? (namespace ? unref(namespace) || '' : '')
    if (value.clusterActions.includes(action)) return true
    if (value.namespaceActions['*']?.includes(action)) return true
    return Boolean(ns && value.namespaceActions[ns]?.includes(action))
  }

  function allows(verb: string, group: string, resource: string, scope?: string, name = '') {
    const value = access.value
    if (!value || error.value) return false
    if (value.platformAdmin) return true
    const ns = scope ?? (namespace ? unref(namespace) || '' : '')
    const rules = [...(value.namespaceRules?.['*'] || []), ...(ns ? value.namespaceRules?.[ns] || [] : [])]
    return resourceRulesAllow(rules, verb, group, resource, name)
  }

  function onDenied(event: Event) {
    const id = (event as CustomEvent<{ clusterId?: number }>).detail?.clusterId
    if (!id || id === unref(clusterId)) void refresh()
  }
  function onVisible() { if (document.visibilityState === 'visible') void refresh() }
  watch([clusterId, () => namespace ? unref(namespace) : ''], () => {
    access.value = null
    void refresh()
  }, { immediate: true, flush: 'sync' })
  onMounted(() => {
    interval = setInterval(() => { if (document.visibilityState !== 'hidden') void refresh() }, 60_000)
    window.addEventListener('kubernetes-access-changed', onVisible)
    window.addEventListener('kubernetes-access-denied', onDenied)
    document.addEventListener('visibilitychange', onVisible)
  })
  onBeforeUnmount(() => {
    disposed = true; generation++
    if (interval) clearInterval(interval)
    window.removeEventListener('kubernetes-access-changed', onVisible)
    window.removeEventListener('kubernetes-access-denied', onDenied)
    document.removeEventListener('visibilitychange', onVisible)
  })
  return { access, loading, error, refresh, can, allows, ready: computed(() => Boolean(access.value) && !error.value) }
}
