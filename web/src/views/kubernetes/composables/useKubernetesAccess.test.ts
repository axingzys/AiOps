import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, ref } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { getCurrentClusterAccess, type CurrentClusterAccess } from '@/api/memberAccess'
import { resourceRulesAllow, useKubernetesAccess } from './useKubernetesAccess'

vi.mock('@/api/memberAccess', () => ({ getCurrentClusterAccess: vi.fn(), memberAccessError: (error: Error) => error.message }))
const api = vi.mocked(getCurrentClusterAccess)
const snapshot = (clusterId = 4): CurrentClusterAccess => ({
  clusterId, userId: 9, platformAdmin: false, credentialReady: true, allNamespaces: false,
  namespaces: ['dev', 'prod'], clusterActions: ['nodes.view'],
  namespaceActions: { dev: ['workloads.view', 'workloads.update'], prod: ['workloads.view'] },
  namespaceRules: {
    dev: [{ apiGroups: ['apps'], resources: ['deployments'], verbs: ['get', 'list', 'patch'] }],
    prod: [{ apiGroups: ['apps'], resources: ['deployments'], verbs: ['get', 'list'] }],
  }, grants: [], warnings: [],
})
const deferred = <T>() => { let resolve!: (value: T) => void; let reject!: (error: Error) => void; const promise = new Promise<T>((a, b) => { resolve = a; reject = b }); return { promise, resolve, reject } }
let wrappers: VueWrapper[] = []
function setup() {
  const cluster = ref<number | undefined>(4), namespace = ref('')
  let permissions!: ReturnType<typeof useKubernetesAccess>
  wrappers.push(mount(defineComponent({ setup() { permissions = useKubernetesAccess(cluster, namespace); return () => null } })))
  return { permissions, cluster, namespace }
}
beforeEach(() => { api.mockReset(); vi.useFakeTimers(); vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible') })
afterEach(() => { wrappers.forEach(w => w.unmount()); wrappers = []; vi.useRealTimers(); vi.restoreAllMocks() })

describe('resource permission snapshots', () => {
  it('keeps dev mutation and prod read-only permissions distinct in an all-namespace list', async () => {
    api.mockResolvedValue(snapshot()); const { permissions } = setup(); await flushPromises()
    expect(permissions.allows('patch', 'apps', 'deployments', 'dev', 'api')).toBe(true)
    expect(permissions.allows('patch', 'apps', 'deployments', 'prod', 'api')).toBe(false)
    expect(permissions.allows('get', 'apps', 'deployments', 'prod', 'api')).toBe(true)
    expect(permissions.allows('patch', 'apps', 'statefulsets', 'dev', 'db')).toBe(false)
    expect(permissions.can('pods.exec', 'dev')).toBe(false)
    expect(permissions.can('nodes.delete')).toBe(false)
  })
  it('clears the old scope synchronously and ignores late responses from another cluster', async () => {
    const old = deferred<CurrentClusterAccess>(), latest = deferred<CurrentClusterAccess>()
    api.mockReturnValueOnce(old.promise).mockReturnValueOnce(latest.promise)
    const { permissions, cluster } = setup(); cluster.value = 8
    expect(permissions.can('nodes.view')).toBe(false)
    latest.resolve(snapshot(8)); await flushPromises(); old.resolve(snapshot(4)); await flushPromises()
    expect(permissions.access.value?.clusterId).toBe(8)
  })
  it('preserves a valid snapshot during polling and removes it when revoked', async () => {
    const update = deferred<CurrentClusterAccess>()
    api.mockResolvedValueOnce(snapshot()).mockReturnValueOnce(update.promise)
    const { permissions } = setup(); await flushPromises(); await vi.advanceTimersByTimeAsync(60_000)
    expect(permissions.loading.value).toBe(true)
    expect(permissions.can('nodes.view')).toBe(true)
    update.reject(new Error('授权已撤销')); await flushPromises()
    expect(permissions.access.value).toBeNull(); expect(permissions.can('nodes.view')).toBe(false)
    expect(permissions.error.value).toBe('授权已撤销')
  })
  it('refreshes after a rejection only for the affected cluster and accepts the narrowed scope', async () => {
    const narrowed = snapshot(); narrowed.namespaceRules!.dev = narrowed.namespaceRules!.prod!; narrowed.namespaceActions.dev = ['workloads.view']
    api.mockResolvedValueOnce(snapshot()).mockResolvedValueOnce(narrowed)
    const { permissions } = setup(); await flushPromises()
    window.dispatchEvent(new CustomEvent('kubernetes-access-denied', { detail: { clusterId: 8 } })); expect(api).toHaveBeenCalledTimes(1)
    window.dispatchEvent(new CustomEvent('kubernetes-access-denied', { detail: { clusterId: 4 } })); await flushPromises()
    expect(permissions.allows('patch', 'apps', 'deployments', 'dev', 'api')).toBe(false)
  })
  it('never interprets action labels as permission to modify a different workload kind', async () => {
    const value = snapshot(); value.namespaceRules = {}; value.namespaceActions = { '*': ['workloads.update'] }
    api.mockResolvedValue(value); const { permissions } = setup(); await flushPromises()
    expect(permissions.allows('patch', 'batch', 'jobs', 'dev', 'job')).toBe(false)
  })
})

it('matches resourceNames literally and subresources independently', () => {
  const rules = [{ apiGroups: [''], resources: ['pods', 'pods/log'], verbs: ['get'], resourceNames: ['api', '*'] }]
  expect(resourceRulesAllow(rules, 'get', '', 'pods', 'api')).toBe(true)
  expect(resourceRulesAllow(rules, 'get', '', 'pods', 'other')).toBe(false)
  expect(resourceRulesAllow(rules, 'get', '', 'pods')).toBe(false)
  expect(resourceRulesAllow(rules, 'create', '', 'pods/exec', 'api')).toBe(false)
})
