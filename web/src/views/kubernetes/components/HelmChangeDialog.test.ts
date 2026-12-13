import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { beforeEach, describe, expect, it, vi } from 'vitest'
const api = vi.hoisted(() => ({ create: vi.fn(), submit: vi.fn() }))
vi.mock('@/api/helmChanges', () => ({ createHelmPlan: api.create, submitHelmPlan: api.submit }))
import HelmChangeDialog from './HelmChangeDialog.vue'

const context = { clusterId: 2, namespace: 'prod', releaseName: 'api', action: 'rollback' as const, targetRevision: 2 }
const plan = { id: 'plan-1', digest: 'digest-1', expiresAt: '2099-01-01T00:00:00Z', action: 'rollback', namespace: 'prod', releaseName: 'api', chart: { name: 'api-chart', version: '1.2' }, baseRevision: 4, targetRevision: 2, changes: [{ kind: 'Deployment', namespace: 'prod', name: 'api', change: 'update' }], risks: ['目标修订会替换当前配置'], summary: { creates: 0, updates: 1, deletes: 0 }, redacted: true }
const mountDialog = () => mount(HelmChangeDialog, { props: { modelValue: true, context, clusterName: 'Production' }, global: { plugins: [ElementPlus], stubs: { ElDialog: { template: '<section><slot /><slot name="footer" /></section>' } } } })
const button = (wrapper: ReturnType<typeof mountDialog>, text: string) => wrapper.findAll('button').find(button => button.text() === text)!

describe('Helm plan review and submission', () => {
  beforeEach(() => { api.create.mockReset().mockResolvedValue(plan); api.submit.mockReset().mockResolvedValue({ id: 'operation-1', status: 'Pending' }) })
  it('requires reviewing the plan and exact Release name before submitting the plan digest', async () => {
    const wrapper = mountDialog()
    await button(wrapper, '生成变更计划').trigger('click'); await flushPromises()
    expect(api.create).toHaveBeenCalledWith(2, { action: 'rollback', namespace: 'prod', releaseName: 'api', targetRevision: 2, timeoutSeconds: 300 })
    expect(api.submit).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('目标修订会替换当前配置')
    expect(button(wrapper, '确认并提交任务').attributes('disabled')).toBeDefined()
    await wrapper.find('input[type="checkbox"]').setValue(true)
    await wrapper.find('input[aria-label="确认 Release 名称"]').setValue('wrong-release')
    expect(button(wrapper, '确认并提交任务').attributes('disabled')).toBeDefined()
    await wrapper.find('input[aria-label="确认 Release 名称"]').setValue('api')
    await button(wrapper, '确认并提交任务').trigger('click'); await flushPromises()
    expect(api.submit).toHaveBeenCalledWith(2, expect.objectContaining({ planId: 'plan-1', planDigest: 'digest-1', idempotencyKey: expect.any(String) }))
    expect(wrapper.emitted('submitted')).toEqual([['operation-1']])
    expect(wrapper.text()).not.toContain('业务健康')
    wrapper.unmount()
  })
  it('retains the same idempotency key on an ambiguous failed submission', async () => {
    api.submit.mockRejectedValueOnce(new Error('连接中断'))
    const wrapper = mountDialog()
    await button(wrapper, '生成变更计划').trigger('click'); await flushPromises()
    await wrapper.find('input[type="checkbox"]').setValue(true)
    await wrapper.find('input[aria-label="确认 Release 名称"]').setValue('api')
    await button(wrapper, '确认并提交任务').trigger('click'); await flushPromises()
    expect(wrapper.text()).toContain('连接中断')
    await button(wrapper, '确认并提交任务').trigger('click'); await flushPromises()
    expect(api.submit.mock.calls[0][1].idempotencyKey).toBe(api.submit.mock.calls[1][1].idempotencyKey)
    wrapper.unmount()
  })
  it('prevents submitting an expired plan and clears it when the scope changes', async () => {
    api.create.mockResolvedValue({ ...plan, expiresAt: '2000-01-01T00:00:00Z' })
    const wrapper = mountDialog()
    await button(wrapper, '生成变更计划').trigger('click'); await flushPromises()
    await wrapper.find('input[type="checkbox"]').setValue(true)
    await wrapper.find('input[aria-label="确认 Release 名称"]').setValue('api')
    expect(button(wrapper, '确认并提交任务').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('计划已过期')
    await wrapper.setProps({ context: { ...context, clusterId: 3 } })
    expect(wrapper.text()).not.toContain('目标修订会替换当前配置')
    expect(button(wrapper, '生成变更计划').exists()).toBe(true)
    expect(api.submit).not.toHaveBeenCalled()
    wrapper.unmount()
  })
  it('displays a backend configuration failure without offering execution', async () => {
    api.create.mockRejectedValue({ response: { status: 503, data: { message: 'Helm 变更需要配置计划加密密钥' } } })
    const wrapper = mountDialog()
    await button(wrapper, '生成变更计划').trigger('click'); await flushPromises()
    expect(wrapper.text()).toContain('需要配置计划加密密钥')
    expect(wrapper.findAll('button').some(button => button.text() === '确认并提交任务')).toBe(false)
    wrapper.unmount()
  })
})
