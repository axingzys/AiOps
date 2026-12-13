import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { beforeEach, describe, expect, it, vi } from 'vitest'
const debug = vi.hoisted(() => ({ images: vi.fn(), pod: vi.fn(), create: vi.fn(), get: vi.fn(), close: vi.fn() }))
const access = vi.hoisted(() => ({ config: vi.fn(), create: vi.fn(), get: vi.fn(), close: vi.fn(), bootstrap: vi.fn(), services: vi.fn() }))
vi.mock('@/api/debugSessions', async original => ({ ...await original<typeof import('@/api/debugSessions')>(), getDebugImages: debug.images, getDebugPod: debug.pod, createDebugSession: debug.create, getDebugSession: debug.get, closeDebugSession: debug.close }))
vi.mock('@/api/serviceAccess', async original => ({ ...await original<typeof import('@/api/serviceAccess')>(), getServiceAccessConfig: access.config, createServiceAccessSession: access.create, getServiceAccessSession: access.get, closeServiceAccessSession: access.close, createServiceAccessBootstrap: access.bootstrap }))
vi.mock('@/api/kubernetes', () => ({ getServices: access.services }))
vi.mock('./DebugTerminal.vue', () => ({ default: { template: '<div>test terminal</div>' } }))
import DebugSessionDialog from './DebugSessionDialog.vue'
import ServiceAccessDialog from './ServiceAccessDialog.vue'
const target = { clusterId: 4, apiGroup: '', version: 'v1', resource: 'pods', kind: 'Pod', namespace: 'apps', name: 'api', uid: 'original-uid', resourceVersion: '12' }
const global = { plugins: [ElementPlus], stubs: { ElDialog: { template: '<section><slot /><slot name="footer" /></section>' } } }
const findButton = (wrapper: any, text: string) => wrapper.findAll('button').find((button: any) => button.text() === text)
describe('controlled diagnostic sessions', () => {
  beforeEach(() => { Object.values(debug).forEach(mock => mock.mockReset()); Object.values(access).forEach(mock => mock.mockReset()); debug.images.mockResolvedValue({ enabled: true, items: [{ id: 'approved', image: 'local/debug@sha256:123' }], maxSessionSeconds: 900, warnings: [] }); debug.pod.mockResolvedValue({ target, containers: ['api'] }) })
  it('keeps debug connections disabled until Running and does not call closing a process stop', async () => {
    const waiting = { id: 'session', clusterId: 4, status: 'Waiting', containerName: 'debugger', targetContainer: 'api', expiresAt: '2099-01-01', warnings: [] }
    debug.create.mockResolvedValue(waiting); debug.get.mockResolvedValue({ ...waiting, status: 'Running' }); debug.close.mockResolvedValue({ ...waiting, status: 'Closed' })
    const wrapper = mount(DebugSessionDialog, { props: { modelValue: true, target }, global }); await flushPromises()
    await wrapper.find('input[type="checkbox"]').setValue(true)
    await findButton(wrapper, '提交临时调试').trigger('click'); await flushPromises()
    expect(debug.create).toHaveBeenCalledWith(4, expect.objectContaining({ podUid: 'original-uid', resourceVersion: '12', imageId: 'approved', targetContainer: 'api' }))
    expect(findButton(wrapper, '连接调试终端').attributes('disabled')).toBeDefined()
    await findButton(wrapper, '刷新状态').trigger('click'); await flushPromises()
    expect(findButton(wrapper, '连接调试终端').attributes('disabled')).toBeUndefined()
    await findButton(wrapper, '关闭会话').trigger('click'); await flushPromises()
    expect(wrapper.text()).toContain('会话已关闭')
    expect(wrapper.text()).toContain('不能据此判断调试进程已经停止')
    wrapper.unmount()
  })
  it('explains an unconfigured debug image catalog without a fallback image', async () => {
    debug.images.mockResolvedValue({ enabled: false, items: [], warnings: [], maxSessionSeconds: 900 })
    const wrapper = mount(DebugSessionDialog, { props: { modelValue: true, target }, global }); await flushPromises()
    expect(wrapper.text()).toContain('未配置允许使用的镜像')
    expect(findButton(wrapper, '提交临时调试').attributes('disabled')).toBeDefined()
    expect(debug.create).not.toHaveBeenCalled()
    wrapper.unmount()
  })
  it('blocks unconfigured or same-host service access before creating a session', async () => {
    access.config.mockResolvedValue({ enabled: false, origin: '', warnings: [] })
    const wrapper = mount(ServiceAccessDialog, { props: { modelValue: true, target }, global }); await flushPromises()
    expect(wrapper.text()).toContain('尚未配置完整的独立访问域名')
    expect(access.services).not.toHaveBeenCalled()
    await wrapper.setProps({ modelValue: false }); access.config.mockResolvedValue({ enabled: true, origin: window.location.origin, warnings: [] }); await wrapper.setProps({ modelValue: true }); await flushPromises()
    expect(wrapper.text()).toContain('独立 HTTPS 域名')
    expect(access.create).not.toHaveBeenCalled()
    wrapper.unmount()
  })
  it('puts a one-use service ticket only in an isolated native POST form and clears it when closed', async () => {
    access.config.mockResolvedValue({ enabled: true, origin: 'https://access.example', warnings: [], maxSessionSeconds: 900 })
    access.services.mockResolvedValue([{ name: 'api', namespace: 'apps', uid: target.uid, ports: [{ name: 'http', port: 80, protocol: 'TCP' }] }])
    access.create.mockResolvedValue({ session: { id: 'access-id', clusterId: 4, status: 'Active', expiresAt: '2099-01-01' }, bootstrap: { url: 'https://access.example/bootstrap', method: 'POST', fields: { ticket: 'one-use-secret' } } })
    const wrapper = mount(ServiceAccessDialog, { props: { modelValue: true, target: { ...target, resource: 'services', kind: 'Service' } }, global }); await flushPromises()
    await findButton(wrapper, '创建临时访问').trigger('click'); await flushPromises()
    expect(wrapper.find('form[action]').attributes()).toMatchObject({ action: 'https://access.example/bootstrap', method: 'post', target: '_blank', rel: 'noopener noreferrer' })
    expect(wrapper.find('input[name="ticket"]').attributes('value')).toBe('one-use-secret')
    expect(wrapper.find('form[action]').attributes('action')).not.toContain('one-use-secret')
    await wrapper.setProps({ modelValue: false }); await flushPromises()
    expect(wrapper.find('input[name="ticket"]').exists()).toBe(false)
    wrapper.unmount()
  })
})
