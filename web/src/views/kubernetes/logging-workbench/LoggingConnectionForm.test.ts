import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { LoggingStatus } from '@/api/kubernetes'
import LoggingConnectionForm from './LoggingConnectionForm.vue'

const api = vi.hoisted(() => ({ test: vi.fn(), save: vi.fn() }))
vi.mock('@/api/kubernetes', () => ({ testExistingLokiConnection: api.test, saveExistingLokiConnection: api.save }))
vi.mock('@/stores/permission', () => ({ usePermissionStore: () => ({ has: (code: string) => code === 'kubernetes:logging:manage' }) }))

const status = (clusterId: number, configured = true) => ({
  bound: false, config: { connectionGeneration: 0 },
  readOnlyAccess: {
    clusterId, configured,
    message: configured ? '已配置专用只读访问' : `集群 ID ${clusterId}：当前集群尚未配置日志专用只读访问`,
    errorCode: configured ? undefined : 'LOGGING_READONLY_NOT_CONFIGURED',
    services: configured ? [{ namespace: 'logs', name: 'loki-stack', port: '3100' }] : [],
  },
}) as unknown as LoggingStatus

let wrapper: VueWrapper
const render = (value = status(1), clusterId = 1) => wrapper = mount(LoggingConnectionForm, { props: { clusterId, clusterName: '生产集群', status: value } })
const testButton = () => wrapper.get('button[type="submit"]')
const saveButton = () => wrapper.findAll('button').find(button => button.text() === '保存连接')!
const selectTarget = async () => {
  await wrapper.get('[aria-label="已授权的 Loki Service"]').setValue('0')
  await wrapper.get('[aria-label="数据范围"]').setValue('dedicated')
}

beforeEach(() => { api.test.mockReset(); api.save.mockReset() })
afterEach(() => wrapper?.unmount())

describe('per-cluster Loki connection setup', () => {
  it('requires an actual target and submits the selected authorized Service', async () => {
    render()
    const inputs = wrapper.findAll('input')
    expect((inputs[0].element as HTMLInputElement).value).toBe('')
    expect((inputs[1].element as HTMLInputElement).value).toBe('')
    expect(testButton().attributes('disabled')).toBeDefined()
    await selectTarget()
    api.test.mockResolvedValue(status(1))
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.test).toHaveBeenCalledWith(1, expect.objectContaining({ endpoint: { type: 'cluster_service', namespace: 'logs', serviceName: 'loki-stack', servicePort: 3100, scheme: 'http' } }))
    expect(saveButton().attributes('disabled')).toBeUndefined()
  })

  it('blocks test and save and names the missing production cluster', async () => {
    render(status(2, false), 2)
    expect(wrapper.get('[role="alert"]').text()).toContain('生产集群（ID 2）')
    expect(wrapper.text()).toContain('--cluster-id 2')
    expect(wrapper.get('fieldset').attributes('disabled')).toBeDefined()
    expect(testButton().attributes('disabled')).toBeDefined()
    expect(saveButton().attributes('disabled')).toBeDefined()
    await wrapper.get('form').trigger('submit')
    expect(api.test).not.toHaveBeenCalled()
    expect(api.save).not.toHaveBeenCalled()
  })

  it('discards an in-flight development test after switching to an unconfigured cluster', async () => {
    render()
    let complete!: (value: LoggingStatus) => void
    api.test.mockImplementation(() => new Promise(resolve => { complete = resolve }))
    await selectTarget()
    await wrapper.get('form').trigger('submit')
    await wrapper.setProps({ clusterId: 2, status: status(2, false) })
    complete(status(1))
    await flushPromises()
    expect(wrapper.text()).not.toContain('连接测试通过')
    expect(wrapper.text()).not.toContain('logs / loki-stack')
    expect((wrapper.findAll('input')[1].element as HTMLInputElement).value).toBe('')
    expect(saveButton().attributes('disabled')).toBeDefined()
    expect(api.save).not.toHaveBeenCalled()
  })

  it('keeps credential errors actionable and never enables save after failure', async () => {
    render()
    await selectTarget()
    api.test.mockRejectedValue({ response: { data: { errorCode: 'LOGGING_READONLY_CREDENTIAL_INVALID', message: '日志专用只读凭据认证失败，请更新凭据后重启后端' } } })
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('凭据认证失败')
    expect(saveButton().attributes('disabled')).toBeDefined()
  })
})
