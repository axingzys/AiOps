import { flushPromises, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import ElementPlus from 'element-plus'
const api = vi.hoisted(() => ({ loadYaml: vi.fn(), dryRunYaml: vi.fn(), saveYaml: vi.fn(), loadHistory: vi.fn(), loadHistoryDetail: vi.fn(), rollbackYaml: vi.fn(), get: vi.fn(), put: vi.fn(), post: vi.fn(), confirm: vi.fn() }))
vi.mock('@/views/kubernetes/composables/useResourceYaml', () => ({ useResourceYaml: () => api }))
vi.mock('axios', () => ({ default: { get: api.get, put: api.put, post: api.post } }))
vi.mock('element-plus', async original => { const module = await original<typeof import('element-plus')>(); return { ...module, ElMessageBox: { ...module.ElMessageBox, confirm: api.confirm } } })
import ResourceYamlDialog from './ResourceYamlDialog.vue'
import WorkloadYamlDialog from './WorkloadYamlDialog.vue'
import YamlHistoryDrawer from './YamlHistoryDrawer.vue'
const target = { clusterId: 4, apiGroup: '', apiVersion: 'v1', version: 'v1', resource: 'nodes', kind: 'Node', namespaced: false, name: 'worker-one' }
const nodeYaml = "apiVersion: v1\nkind: Node\nmetadata:\n  name: worker-one\n  uid: node-uid\n  resourceVersion: '1'\n"
const workloadYaml = "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: api\n  namespace: apps\n  resourceVersion: '1'\nspec:\n  replicas: 1\n"
const global = { plugins: [ElementPlus] }
function deferred<T>() { let resolve!: (value: T) => void; let reject!: (reason: Error) => void; const promise = new Promise<T>((done, fail) => { resolve = done; reject = fail }); return { promise, resolve, reject } }
describe('YAML readonly authorization', () => {
  beforeEach(() => { Object.values(api).forEach(mock => mock.mockReset()); api.loadYaml.mockResolvedValue({ yaml: nodeYaml, uid: 'node-uid', resourceVersion: '1' }); api.get.mockResolvedValue({ data: { code: 0, data: { items: { apiVersion: 'apps/v1', kind: 'Deployment', metadata: { name: 'api', namespace: 'apps', resourceVersion: '1' }, spec: { replicas: 1 } }, resourceVersion: '1' } } }); api.confirm.mockResolvedValue('confirm') })
  it('rejects direct dry-run, save and rollback calls for readonly generic resources', async () => {
    const wrapper = shallowMount(ResourceYamlDialog, { props: { target, visible: false, readonly: true }, global }); await wrapper.setProps({ visible: true }); await flushPromises()
    const vm = wrapper.vm as any; await vm.handleDryRun(); await vm.handleSaveYaml(); await vm.rollbackHistory({ id: 1, success: true })
    expect(api.loadYaml).toHaveBeenCalled(); expect(api.dryRunYaml).not.toHaveBeenCalled(); expect(api.saveYaml).not.toHaveBeenCalled(); expect(api.rollbackYaml).not.toHaveBeenCalled(); expect(api.confirm).not.toHaveBeenCalled(); wrapper.unmount()
  })
  it('rechecks resource permission after a pending risk confirmation', async () => {
    const confirmation = deferred<string>(); api.confirm.mockReturnValueOnce(confirmation.promise)
    const wrapper = shallowMount(ResourceYamlDialog, { props: { target, visible: false, readonly: false }, global }); await wrapper.setProps({ visible: true }); await flushPromises()
    const vm = wrapper.vm as any; vm.yamlContent = nodeYaml + '  labels:\n    team: payments\n'; vm.mode = 'edit'; await flushPromises()
    const save = vm.handleSaveYaml(); await flushPromises(); expect(api.confirm).toHaveBeenCalledTimes(1)
    await wrapper.setProps({ readonly: true }); confirmation.resolve('confirm'); await save
    expect(api.saveYaml).not.toHaveBeenCalled(); expect(vm.mode).toBe('view'); wrapper.unmount()
  })
  it('rejects direct writes and rollback for readonly workload YAML', async () => {
    const wrapper = shallowMount(WorkloadYamlDialog, { props: { clusterId: 4, workload: { type: 'Deployment', namespace: 'apps', name: 'api' }, visible: false, readonly: true }, global }); await wrapper.setProps({ visible: true }); await flushPromises()
    const vm = wrapper.vm as any; await vm.handleDryRun(); await vm.handleSaveYaml(); await vm.rollbackHistory({ id: 1, success: true })
    expect(api.get).toHaveBeenCalled(); expect(api.put).not.toHaveBeenCalled(); expect(api.post).not.toHaveBeenCalled(); expect(api.confirm).not.toHaveBeenCalled(); wrapper.unmount()
  })
  it('rechecks workload permission after confirmation before sending a save', async () => {
    const confirmation = deferred<string>(); api.confirm.mockReturnValueOnce(confirmation.promise)
    const wrapper = shallowMount(WorkloadYamlDialog, { props: { clusterId: 4, workload: { type: 'Deployment', namespace: 'apps', name: 'api' }, visible: false, readonly: false }, global }); await wrapper.setProps({ visible: true }); await flushPromises()
    const vm = wrapper.vm as any; vm.yamlContent = workloadYaml.replace('replicas: 1', 'replicas: 2'); vm.mode = 'edit'; await flushPromises()
    const save = vm.handleSaveYaml(); await flushPromises(); expect(api.confirm).toHaveBeenCalledTimes(1)
    await wrapper.setProps({ readonly: true }); confirmation.resolve('confirm'); await save
    expect(api.put).not.toHaveBeenCalled(); expect(vm.mode).toBe('view'); wrapper.unmount()
  })
  it('does not roll back when permission is removed while preflight is pending', async () => {
    const preflight = deferred<any>()
    const wrapper = shallowMount(WorkloadYamlDialog, { props: { clusterId: 4, workload: { type: 'Deployment', namespace: 'apps', name: 'api' }, visible: false, readonly: false }, global }); await wrapper.setProps({ visible: true }); await flushPromises()
    api.get.mockResolvedValueOnce({ data: { data: { id: 1, afterYaml: workloadYaml } } }); api.post.mockReturnValueOnce(preflight.promise)
    const rollback = (wrapper.vm as any).rollbackHistory({ id: 1, success: true }); await flushPromises(); expect(api.post).toHaveBeenCalledTimes(1)
    await wrapper.setProps({ readonly: true }); preflight.resolve({ data: { code: 0, message: '通过' } }); await rollback
    expect(api.post).toHaveBeenCalledTimes(1); expect(api.post.mock.calls[0]?.[0]).toContain('/yaml/dry-run'); expect((wrapper.vm as any).dryRunResult).toBeNull(); wrapper.unmount()
  })
  it('history does not emit rollback commands in readonly mode', () => {
    const wrapper = shallowMount(YamlHistoryDrawer, { props: { visible: true, readonly: true, items: [], total: 0, page: 1, pageSize: 20 }, global })
    ;(wrapper.vm as any).handleCommand('rollback', { id: 1, success: true }); expect(wrapper.emitted('rollback')).toBeUndefined(); wrapper.unmount()
  })
  it('ignores generic YAML returned after switching resource targets', async () => {
    const old = deferred<any>(); api.loadYaml.mockReturnValueOnce(old.promise).mockResolvedValueOnce({ yaml: nodeYaml.replace(/worker-one/g, 'worker-two'), resourceVersion: '2' })
    const wrapper = shallowMount(ResourceYamlDialog, { props: { target, visible: false }, global }); await wrapper.setProps({ visible: true }); await flushPromises()
    await wrapper.setProps({ target: { ...target, name: 'worker-two' } }); await flushPromises()
    old.resolve({ yaml: nodeYaml, resourceVersion: '1' }); await flushPromises()
    const vm = wrapper.vm as any; expect(vm.yamlContent).toContain('worker-two'); expect(vm.yamlContent).not.toContain('worker-one'); expect(vm.resourceVersion).toBe('2'); wrapper.unmount()
  })
  it('ignores workload YAML returned after switching namespaces', async () => {
    const old = deferred<any>(); api.get.mockReturnValueOnce(old.promise).mockResolvedValueOnce({ data: { data: { items: { apiVersion: 'apps/v1', kind: 'Deployment', metadata: { namespace: 'prod', name: 'api' } }, resourceVersion: '2' } } })
    const wrapper = shallowMount(WorkloadYamlDialog, { props: { clusterId: 4, workload: { type: 'Deployment', namespace: 'apps', name: 'api' }, visible: false }, global }); await wrapper.setProps({ visible: true }); await flushPromises()
    await wrapper.setProps({ workload: { type: 'Deployment', namespace: 'prod', name: 'api' }, readonly: true }); await flushPromises()
    old.resolve({ data: { data: { items: { kind: 'Deployment', metadata: { namespace: 'apps', name: 'api' } }, resourceVersion: '1' } } }); await flushPromises()
    const vm = wrapper.vm as any; expect(vm.yamlContent).toContain('namespace: prod'); expect(vm.yamlContent).not.toContain('namespace: apps'); expect(vm.resourceVersion).toBe('2'); wrapper.unmount()
  })
  it('does not display a generic dry-run failure from a prior resource', async () => {
    const old = deferred<any>(); api.dryRunYaml.mockReturnValueOnce(old.promise)
    const wrapper = shallowMount(ResourceYamlDialog, { props: { target, visible: false }, global }); await wrapper.setProps({ visible: true }); await flushPromises()
    const vm = wrapper.vm as any, pending = vm.handleDryRun(); await flushPromises(); expect(api.dryRunYaml).toHaveBeenCalledOnce()
    api.loadYaml.mockResolvedValueOnce({ yaml: nodeYaml.replace(/worker-one/g, 'worker-two') }); await wrapper.setProps({ target: { ...target, name: 'worker-two' } }); await flushPromises()
    old.reject(new Error('old target forbidden')); await pending; await flushPromises()
    expect(vm.dryRunResult).toBeNull(); expect(vm.serverError).toBe(''); expect(vm.yamlContent).toContain('worker-two'); wrapper.unmount()
  })
  it('does not apply a history comparison returned after switching workloads', async () => {
    const wrapper = shallowMount(WorkloadYamlDialog, { props: { clusterId: 4, workload: { type: 'Deployment', namespace: 'apps', name: 'api' }, visible: false }, global }); await wrapper.setProps({ visible: true }); await flushPromises()
    const old = deferred<any>(); api.get.mockReturnValueOnce(old.promise)
    const vm = wrapper.vm as any, pending = vm.compareHistory({ id: 1 }); await flushPromises()
    api.get.mockResolvedValueOnce({ data: { data: { items: { kind: 'Deployment', metadata: { namespace: 'prod', name: 'api' } } } } }); await wrapper.setProps({ workload: { type: 'Deployment', namespace: 'prod', name: 'api' } }); await flushPromises()
    old.resolve({ data: { data: { beforeYaml: workloadYaml, afterYaml: workloadYaml.replace('replicas: 1', 'replicas: 7') } } }); await pending; await flushPromises()
    expect(vm.historyCompareActive).toBe(false); expect(vm.yamlContent).toContain('namespace: prod'); expect(vm.yamlContent).not.toContain('replicas: 7'); wrapper.unmount()
  })
})
