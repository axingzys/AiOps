import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import ElementPlus, { ElButton, ElSelect } from 'element-plus'
import ClusterDatasourceDialog from './ClusterDatasourceDialog.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), test: vi.fn(), save: vi.fn(), unbind: vi.fn(), confirm: vi.fn() }))
vi.mock('@/api/clusterDatasource', () => ({ getClusterPrometheus: api.get, testClusterPrometheus: api.test, saveClusterPrometheus: api.save, unbindClusterPrometheus: api.unbind }))
vi.mock('@/stores/permission', () => ({ usePermissionStore: () => ({ has: (code: string) => code === 'kubernetes:datasource:manage' }) }))
vi.mock('element-plus', async original => ({ ...await original<typeof import('element-plus')>(), ElMessageBox: { confirm: api.confirm } }))

const binding = { accessMode: 'kube_api_proxy', namespace: 'monitoring', serviceName: 'prometheus', servicePort: 9090, labelMapping: { node: 'instance' } }
const deferred = <T,>() => { let resolve!: (value: T) => void; const promise = new Promise<T>(done => { resolve = done }); return { promise, resolve } }
let wrapper: VueWrapper | undefined
const render = async () => {
  wrapper = mount(ClusterDatasourceDialog, { props: { modelValue: true, clusterId: 4 }, global: { plugins: [ElementPlus] }, attachTo: document.body })
  await flushPromises()
  return wrapper
}
const button = (text: string) => wrapper!.findAllComponents(ElButton).find(item => item.text() === text)!

beforeEach(() => {
  Object.values(api).forEach(mock => mock.mockReset())
  api.get.mockResolvedValue({ bound: true, binding, status: 'Configured' })
  api.confirm.mockResolvedValue('confirm')
})
afterEach(() => { wrapper?.unmount(); wrapper = undefined; document.body.innerHTML = '' })

describe('cluster monitoring datasource', () => {
  it('requires legacy scope confirmation and preserves independent missing-metric results', async () => {
    await render()
    await button('测试并保存').trigger('click')
    expect(api.save).not.toHaveBeenCalled()
    expect(document.body.textContent).toContain('请选择数据范围')
    wrapper!.findAllComponents(ElSelect)[0].vm.$emit('update:modelValue', 'dedicated')
    await flushPromises()
    api.save.mockResolvedValue({ bound: true, message: 'Prometheus 数据源已保存', probe: { checks: [
      { key: 'cpu', name: 'Pod CPU', status: 'success', message: '可查询' },
      { key: 'memory', name: 'Pod 内存', status: 'warning', message: '当前范围暂无内存指标' },
    ] } })
    await button('测试并保存').trigger('click')
    await flushPromises()
    expect(api.save).toHaveBeenCalledWith(4, expect.objectContaining({ scope: 'dedicated', labelMapping: { node: 'instance' } }), expect.any(AbortSignal))
    expect(document.body.textContent).toContain('当前范围暂无内存指标')
    expect(wrapper!.emitted('saved')).toHaveLength(1)
  })

  it('requires shared labels and never sends an unscoped shared query', async () => {
    await render()
    wrapper!.findAllComponents(ElSelect)[0].vm.$emit('update:modelValue', 'shared')
    await flushPromises()
    await button('测试连接').trigger('click')
    expect(api.test).not.toHaveBeenCalled()
    expect(document.body.textContent).toContain('共享数据源还需要集群标签')
  })

  it('ignores old config response after switching clusters', async () => {
    const first = deferred<unknown>()
    api.get.mockReturnValueOnce(first.promise).mockResolvedValueOnce({ bound: false })
    await render()
    await wrapper!.setProps({ clusterId: 5 })
    await flushPromises()
    first.resolve({ bound: true, binding })
    await flushPromises()
    expect(wrapper!.findAllComponents(ElButton).some(item => item.text() === '解除绑定')).toBe(false)
  })

  it('cancels unbinding if the selected cluster changes while confirmation is open', async () => {
    await render()
    const confirm = deferred<string>()
    api.confirm.mockReturnValueOnce(confirm.promise)
    await button('解除绑定').trigger('click')
    api.get.mockResolvedValueOnce({ bound: false })
    await wrapper!.setProps({ clusterId: 5 })
    await flushPromises()
    confirm.resolve('confirm')
    await flushPromises()
    expect(api.unbind).not.toHaveBeenCalled()
  })

  it('unbinds only the OpsHub association and refreshes consumers', async () => {
    await render()
    api.unbind.mockResolvedValue({ bound: false, status: 'Unbound' })
    await button('解除绑定').trigger('click')
    await flushPromises()
    expect(api.confirm.mock.calls[0][0]).toContain('Prometheus 不会被删除')
    expect(api.unbind).toHaveBeenCalledWith(4, expect.any(AbortSignal))
    expect(wrapper!.emitted('saved')).toHaveLength(1)
    expect(wrapper!.findAllComponents(ElButton).some(item => item.text() === '解除绑定')).toBe(false)
  })
})
