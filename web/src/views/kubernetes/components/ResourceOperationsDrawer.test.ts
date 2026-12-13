import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { beforeEach, describe, expect, it, vi } from 'vitest'
const api = vi.hoisted(() => ({ list: vi.fn(), get: vi.fn(), events: vi.fn(), cancel: vi.fn(), resolve: vi.fn() }))
vi.mock('@/api/resourceOperations', async importOriginal => ({ ...await importOriginal<typeof import('@/api/resourceOperations')>(), listResourceOperations: api.list, getResourceOperation: api.get, getResourceOperationEvents: api.events, cancelResourceOperation: api.cancel, resolveResourceOperation: api.resolve }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }), useRoute: () => ({ query: {} }) }))
import ResourceOperationsDrawer from './ResourceOperationsDrawer.vue'
const operation = { id: 'op-1', kind: 'deployment-rollback', target: { clusterId: 2, kind: 'Deployment', namespace: 'prod', name: 'api', uid: 'old-uid' }, status: 'Running', cancelRequested: false, createdAt: '2026-10-03T00:00:00Z', updatedAt: '2026-10-03T00:00:02Z' }
const mountDrawer = () => mount(ResourceOperationsDrawer, { props: { modelValue: true, operationId: 'op-1' }, global: { plugins: [ElementPlus], stubs: { ElDrawer: { template: '<section><slot /></section>' } } } })
describe('durable operation progress', () => {
  beforeEach(() => { api.list.mockReset().mockResolvedValue({ items: [operation] }); api.get.mockReset().mockResolvedValue(operation); api.events.mockReset().mockResolvedValue({ items: [{ sequence: 1, type: 'progress', message: '等待目标副本就绪', createdAt: '2026-10-03T00:00:02Z' }] }); api.cancel.mockReset(); api.resolve.mockReset() })
  it('restores task progress and clears it after current access is revoked', async () => {
    const wrapper = mountDrawer(); await flushPromises()
    expect(api.get).toHaveBeenCalledWith('op-1')
    expect(wrapper.text()).toContain('等待目标副本就绪')
    expect(wrapper.text()).toContain('不会回滚已提交的变更')
    api.get.mockRejectedValue({ response: { status: 403, data: { message: '权限已撤销' } } })
    await wrapper.findAll('button').find(button => button.text() === '刷新任务')!.trigger('click'); await flushPromises()
    expect(wrapper.text()).toContain('权限已撤销')
    expect(wrapper.text()).not.toContain('等待目标副本就绪')
    wrapper.unmount()
  })
  it('ignores a pending response for a previously selected operation', async () => {
    let resolve!: (result: unknown) => void
    api.get.mockImplementationOnce(() => new Promise(done => { resolve = done }))
    const wrapper = mountDrawer(); await flushPromises()
    await wrapper.setProps({ operationId: 'op-2' }); await flushPromises()
    resolve({ ...operation, errorMessage: 'old response must not show' }); await flushPromises()
    expect(wrapper.text()).not.toContain('old response must not show')
    wrapper.unmount()
  })
  it('records manual verification only after the stopped-execution and state acknowledgements', async () => {
    api.get.mockResolvedValue({ ...operation, status: 'NeedsAttention' })
    api.resolve.mockResolvedValue({ ...operation, status: 'NeedsAttention', resolvedAt: '2026-10-03T01:00:00Z' })
    const wrapper = mountDrawer(); await flushPromises()
    const submit = wrapper.findAll('button').find(button => button.text() === '记录核实并解除占用')!
    expect(submit.attributes('disabled')).toBeDefined()
    await wrapper.find('input[aria-label="人工核实 UID"]').setValue('current-uid')
    await wrapper.find('input[aria-label="人工核实资源版本"]').setValue('42')
    const checkboxes = wrapper.findAll('input[type="checkbox"]')
    await checkboxes[1].setValue(true)
    expect(submit.attributes('disabled')).toBeDefined()
    await checkboxes[2].setValue(true)
    await submit.trigger('click'); await flushPromises()
    expect(api.resolve).toHaveBeenCalledWith('op-1', { acknowledgement: 'I_VERIFIED_EXTERNAL_STATE', expectedTargetUID: 'old-uid', observedUID: 'current-uid', observedResourceVersion: '42', resourceAbsent: false, executionStopped: true })
    expect(wrapper.text()).toContain('需要人工确认')
    expect(wrapper.text()).toContain('不改变原执行结果')
    wrapper.unmount()
  })
  it('displays per-Pod drain failures without asserting replacement workload health', async () => {
    api.get.mockResolvedValue({ ...operation, kind: 'node-drain', status: 'NeedsAttention', result: { message: '排空未全部完成', cordoned: true, timedOut: true, pods: [{ namespace: 'prod', name: 'protected-pod', status: 'pdb-blocked', message: 'Pod 处理状态：pdb-blocked' }] } })
    const wrapper = mountDrawer(); await flushPromises()
    expect(wrapper.text()).toContain('protected-pod')
    expect(wrapper.text()).toContain('pdb-blocked')
    expect(wrapper.text()).toContain('替代副本健康需要在工作负载中核实')
    wrapper.unmount()
  })
})
