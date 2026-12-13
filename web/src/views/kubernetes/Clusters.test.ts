import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import ElementPlus, { ElButton, ElTable } from 'element-plus'
import Clusters from './Clusters.vue'

const api = vi.hoisted(() => ({
  list: vi.fn(), sync: vi.fn(), syncAll: vi.fn(), confirm: vi.fn(),
  info: vi.fn(), success: vi.fn(), error: vi.fn(), close: vi.fn(), canManageClusters: true,
}))
vi.mock('@/api/kubernetes', async original => ({
  ...await original<typeof import('@/api/kubernetes')>(),
  getClusterList: api.list, syncClusterStatus: api.sync, syncAllClustersStatus: api.syncAll,
}))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn(), replace: vi.fn() }), useRoute: () => ({ path: '/kubernetes/clusters', query: {} }) }))
vi.mock('@/stores/permission', () => ({ usePermissionStore: () => ({ has: (code: string) => code === 'kubernetes:cluster:manage' && api.canManageClusters }) }))
vi.mock('element-plus', async original => ({
  ...await original<typeof import('element-plus')>(),
  ElMessage: { info: api.info, success: api.success, error: api.error },
  ElMessageBox: { confirm: api.confirm },
}))

const cluster = { id: 7, name: 'k8s', alias: '', status: 1, nodeCount: 17, podCount: 402, version: 'v1.22.2', provider: 'native' }
const deferred = <T,>() => {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(done => { resolve = done })
  return { promise, resolve }
}
let wrapper: VueWrapper | undefined
const render = async () => {
  wrapper = mount(Clusters, {
    global: { plugins: [ElementPlus], stubs: { ClusterDatasourceDialog: true, ElTooltip: { template: '<span><slot /></span>' } } },
    attachTo: document.body,
  })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  Object.values(api).forEach(value => { if (vi.isMockFunction(value)) value.mockReset() })
  api.canManageClusters = true
  api.list.mockResolvedValue([cluster])
  api.sync.mockResolvedValue(undefined)
  api.syncAll.mockResolvedValue(undefined)
  api.confirm.mockResolvedValue('confirm')
  api.info.mockReturnValue({ close: api.close })
})
afterEach(() => { wrapper?.unmount(); wrapper = undefined; document.body.innerHTML = '' })

describe('cluster statistics synchronization', () => {
  it('waits for the result, refreshes immediately, and prevents duplicate cluster requests', async () => {
    const pending = deferred<void>()
    api.sync.mockReturnValue(pending.promise)
    await render()
    const button = wrapper!.get('.action-sync')
    await button.trigger('click')
    await button.trigger('click')
    expect(api.sync).toHaveBeenCalledTimes(1)
    expect(api.success).not.toHaveBeenCalled()
    expect(api.list).toHaveBeenCalledTimes(1)
    expect(wrapper!.get('.action-sync').classes()).toContain('is-loading')
    pending.resolve()
    await flushPromises()
    expect(api.list).toHaveBeenCalledTimes(2)
    expect(api.success).toHaveBeenCalledWith('同步成功')
    expect(api.close).toHaveBeenCalledOnce()
    expect(wrapper!.get('.action-sync').classes()).not.toContain('is-loading')
  })

  it('reports the real error and closes the progress message on a failed sync', async () => {
    api.sync.mockRejectedValue({ response: { data: { message: '同步失败: x509: certificate signed by unknown authority' } } })
    await render()
    await wrapper!.get('.action-sync').trigger('click')
    await flushPromises()
    expect(api.error).toHaveBeenCalledWith('同步失败: x509: certificate signed by unknown authority')
    expect(api.success).not.toHaveBeenCalled()
    expect(api.close).toHaveBeenCalledOnce()
    expect(wrapper!.get('.action-sync').classes()).not.toContain('is-loading')
  })

  it('refreshes completed clusters and reports partial failure when syncing all', async () => {
    api.syncAll.mockRejectedValue(new Error('production: pods forbidden'))
    await render()
    await wrapper!.get('.sync-button').trigger('click')
    await flushPromises()
    expect(api.list).toHaveBeenCalledTimes(2)
    expect(api.error).toHaveBeenCalledWith('production: pods forbidden')
    expect(api.success).not.toHaveBeenCalled()
    expect(wrapper!.get('.sync-button').classes()).not.toContain('is-loading')
  })

  it('waits for every selected cluster and closes progress after partial failure', async () => {
    const pending = deferred<void>()
    const second = { ...cluster, id: 8, name: 'production' }
    api.list.mockResolvedValue([cluster, second])
    api.sync.mockRejectedValueOnce(new Error('pods forbidden')).mockReturnValueOnce(pending.promise)
    await render()
    wrapper!.findComponent(ElTable).vm.$emit('selection-change', [cluster, second])
    await flushPromises()
    const button = wrapper!.findAllComponents(ElButton).find(item => item.text() === '批量同步')!
    await button.trigger('click')
    await flushPromises()
    expect(api.close).not.toHaveBeenCalled()
    expect(api.list).toHaveBeenCalledTimes(1)
    pending.resolve()
    await flushPromises()
    expect(api.list).toHaveBeenCalledTimes(2)
    expect(api.error).toHaveBeenCalledWith('1 个集群同步失败：pods forbidden')
    expect(api.close).toHaveBeenCalledOnce()
    expect(api.success).not.toHaveBeenCalled()
  })

  it('keeps privileged synchronization controls hidden for read-only members', async () => {
    api.canManageClusters = false
    await render()
    expect(wrapper!.find('.sync-button').exists()).toBe(false)
    expect(wrapper!.find('.action-sync').exists()).toBe(false)
  })
})
