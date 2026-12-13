import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { defineComponent, ref } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import * as api from '@/api/nodeDetail'
import type { NodeMetadata } from '@/api/nodeDetail'
import type { PodInfo } from '@/api/kubernetes'
import { useNodeDetailData } from './useNodeDetailData'
import { readNodeSnapshot, rememberNodeSnapshot } from '../nodeDetailSnapshot'

vi.mock('@/api/nodeDetail', () => ({ getNodeDetail: vi.fn(), getNodeEvents: vi.fn(), getNodePods: vi.fn(), getNodeUsage: vi.fn() }))
const deferred = <T>() => { let resolve!: (value: T) => void; let reject!: (error: unknown) => void; const promise = new Promise<T>((a, b) => { resolve = a; reject = b }); return { promise, resolve, reject } }
const node = (name = 'one') => ({ name, uid: `uid-${name}`, internalIP: '192.168.1.20', version: 'v1.30', schedulable: true }) as NodeMetadata
const pod = (uid = 'pod-uid') => ({ name: 'api', namespace: 'apps', uid, status: 'Running' }) as PodInfo
let wrappers: VueWrapper[] = []
let login = 0
function setup() {
  const clusterId = ref(4), name = ref('one')
  let data!: ReturnType<typeof useNodeDetailData>
  wrappers.push(mount(defineComponent({ setup() { data = useNodeDetailData(clusterId, name); return () => null } })))
  return { data, name }
}
beforeEach(() => {
  vi.resetAllMocks(); localStorage.setItem('token', `session-${++login}`)
  vi.mocked(api.getNodeDetail).mockResolvedValue(node())
  vi.mocked(api.getNodePods).mockResolvedValue([pod()])
  vi.mocked(api.getNodeEvents).mockResolvedValue([])
  vi.mocked(api.getNodeUsage).mockResolvedValue({ cpuUsage: 0, memoryUsage: 0.24 })
})
afterEach(() => { wrappers.forEach(w => w.unmount()); wrappers = []; vi.restoreAllMocks() })

it('renders metadata and metrics while Pods are still pending without reporting a false zero', async () => {
  const pending = deferred<PodInfo[]>(); vi.mocked(api.getNodePods).mockReturnValue(pending.promise)
  const { data } = setup(); await flushPromises()
  expect(data.nodeInfo.value.internalIP).toBe('192.168.1.20')
  expect(data.cpuUsage.value).toBe(0); expect(data.memoryUsage.value).toBe(24)
  expect(data.nodeLoading.value).toBe(false); expect(data.podsLoading.value).toBe(true)
  expect(data.podCount.value).toBeUndefined(); expect(data.podsLoaded.value).toBe(false)
  expect(api.getNodeEvents).toHaveBeenCalledWith(4, 'one', 'uid-one', expect.any(AbortSignal))
  pending.resolve([pod()]); await flushPromises()
  expect(data.podCount.value).toBe(1)
})

it('shows a navigation snapshot synchronously, then waits for fresh status before enabling actions', async () => {
  rememberNodeSnapshot(4, { ...node(), podCount: 83 })
  const pending = deferred<NodeMetadata>(); vi.mocked(api.getNodeDetail).mockReturnValue(pending.promise)
  const { data } = setup()
  expect(data.nodeInfo.value.internalIP).toBe('192.168.1.20'); expect(data.podCount.value).toBe(83)
  expect(data.nodeFresh.value).toBe(false)
  pending.resolve({ ...node(), schedulable: false }); await flushPromises()
  expect(data.nodeFresh.value).toBe(true); expect(data.nodeInfo.value.schedulable).toBe(false)
})

it('retains data during refresh and partial failures, and invalidates it on permission loss', async () => {
  const { data } = setup(); await flushPromises()
  const pending = deferred<NodeMetadata>(); vi.mocked(api.getNodeDetail).mockReturnValueOnce(pending.promise)
  vi.mocked(api.getNodePods).mockRejectedValueOnce(new Error('Pods unavailable'))
  vi.mocked(api.getNodeUsage).mockRejectedValueOnce(new Error('metrics unavailable'))
  const refresh = data.refreshData(); await flushPromises()
  expect(data.nodeFresh.value).toBe(false); expect(data.nodeInfo.value.uid).toBe('uid-one')
  expect(data.pods.value).toHaveLength(1); expect(data.podsFresh.value).toBe(false)
  expect(data.cpuUsage.value).toBe(0); expect(data.metricsError.value).not.toBe('')
  pending.reject({ code: 403, response: { status: 200, data: { code: 403 } }, message: 'Forbidden' })
  await refresh; await flushPromises()
  expect(data.nodeInfo.value).toEqual({}); expect(data.pods.value).toEqual([])
  expect(data.cpuUsage.value).toBeUndefined(); expect(readNodeSnapshot(4, 'one')).toBeUndefined()
})

it('aborts stale requests and ignores results after navigating to another node', async () => {
  const pending = deferred<NodeMetadata>()
  vi.mocked(api.getNodeDetail).mockReturnValueOnce(pending.promise).mockResolvedValueOnce(node('two'))
  const { data, name } = setup()
  const signal = vi.mocked(api.getNodeDetail).mock.calls[0]?.[2]
  name.value = 'two'; await flushPromises()
  expect(signal?.aborted).toBe(true); expect(data.nodeInfo.value.name).toBe('two')
  pending.resolve(node('one')); await flushPromises()
  expect(data.nodeInfo.value.name).toBe('two')
})

it('expires snapshots and isolates them by login session and cluster', () => {
  let now = 1000; vi.spyOn(Date, 'now').mockImplementation(() => now)
  rememberNodeSnapshot(4, node())
  expect(readNodeSnapshot(8, 'one')).toBeUndefined()
  now += 30001; expect(readNodeSnapshot(4, 'one')).toBeUndefined()
  rememberNodeSnapshot(4, node()); localStorage.setItem('token', 'different-user')
  expect(readNodeSnapshot(4, 'one')).toBeUndefined()
})

it('does not cache an old user response after the login session changes', async () => {
  const pending = deferred<NodeMetadata>(); vi.mocked(api.getNodeDetail).mockReturnValue(pending.promise)
  const { data } = setup()
  localStorage.setItem('token', 'new-session')
  pending.resolve(node()); await flushPromises()
  expect(data.nodeInfo.value).toEqual({})
  expect(data.nodeFresh.value).toBe(false)
  expect(readNodeSnapshot(4, 'one')).toBeUndefined()
})
