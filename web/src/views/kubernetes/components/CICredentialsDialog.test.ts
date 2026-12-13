import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { beforeEach, describe, expect, it, vi } from 'vitest'
const api = vi.hoisted(() => ({ list: vi.fn(), target: vi.fn(), create: vi.fn(), revoke: vi.fn() }))
vi.mock('@/api/ciCredentials', () => ({ listCICredentials: api.list, getDeploymentCITarget: api.target, createCICredential: api.create, revokeCICredential: api.revoke }))
import CICredentialsDialog from './CICredentialsDialog.vue'
const target = { clusterId: 4, apiGroup: 'apps', version: 'v1', resource: 'deployments', kind: 'Deployment', namespace: 'apps', name: 'checkout', uid: 'original-uid', resourceVersion: '12' }
const global = { plugins: [ElementPlus], stubs: { ElDialog: { template: '<section><slot /><slot name="footer" /></section>' } } }
describe('one-time scoped CI credentials', () => {
  beforeEach(() => { Object.values(api).forEach(mock => mock.mockReset()); api.list.mockResolvedValue({ items: [] }); api.target.mockResolvedValue({ target: { ...target, resourceVersion: '16' }, containers: ['api'] }); api.create.mockResolvedValue({ token: 'oci_once-only', credential: { id: 'ci-id', target, container: 'api', name: 'checkout-ci', expiresAt: '2099-01-01' } }) })
  it('issues only a fresh UID/RV-bound container credential and clears its one-time token on close', async () => {
    const wrapper = mount(CICredentialsDialog, { props: { modelValue: true, target }, global }); await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '签发短期凭证')!.trigger('click'); await flushPromises()
    expect(api.create).toHaveBeenCalledWith({ name: 'checkout-ci', target: { ...target, resourceVersion: '16' }, container: 'api', ttlSeconds: 3600 })
    expect(wrapper.find('textarea').element.value).toBe('oci_once-only')
    expect(wrapper.find('pre').text()).toContain('/api/v1/public/kubernetes/ci/target')
    expect(wrapper.find('pre').text()).toContain('$OPSHUB_CI_TOKEN')
    expect(wrapper.find('pre').text()).not.toContain('oci_once-only')
    expect(JSON.stringify(localStorage)).not.toContain('oci_once-only')
    await wrapper.setProps({ modelValue: false }); await flushPromises()
    expect(wrapper.find('textarea').exists()).toBe(false)
    wrapper.unmount()
  })
  it('does not offer issuance when the selected Deployment identity changed', async () => {
    api.target.mockRejectedValue(new Error('Deployment 已删除或重建，请重新选择目标'))
    const wrapper = mount(CICredentialsDialog, { props: { modelValue: true, target }, global }); await flushPromises()
    expect(wrapper.text()).toContain('已删除或重建')
    expect(wrapper.findAll('button').some(button => button.text() === '签发短期凭证')).toBe(false)
    expect(api.create).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})
