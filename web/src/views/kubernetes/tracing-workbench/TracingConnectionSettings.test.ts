import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import TracingConnectionSettings from './TracingConnectionSettings.vue'
import type { TracingStatus } from '@/api/kubernetesTracing'

const api = vi.hoisted(() => ({ test: vi.fn(), save: vi.fn(), unbind: vi.fn() }))
vi.mock('@/api/kubernetesTracing', () => ({ testTracingConnection: api.test, saveTracingConnection: api.save, unbindTracingConnection: api.unbind }))
const status: TracingStatus = { configured: true, canManage: true, generation: 7, readOnlyConfigured: true, state: 'configured', message: '', allowedNamespaces: ['apps'], allNamespaces: true, limits: { maxSpans: 5000, maxRangeHours: 168 }, connection: { namespace: 'observability', serviceName: 'tempo', port: 3200, dataScope: { mode: 'dedicated' } } }
let wrapper: VueWrapper | undefined
const button = (text: string) => wrapper!.findAll('button').find(node => node.text() === text)!
beforeEach(() => { api.test.mockResolvedValue({ ...status, tested: true }); api.save.mockResolvedValue({ ...status, generation: 8 }); api.unbind.mockResolvedValue({ ...status, generation: 8, configured: false, state: 'unconfigured' }) })
afterEach(() => wrapper?.unmount())
const start = () => wrapper = mount(TracingConnectionSettings, { props: { clusterId: 4, status } })

describe('trace connection administration', () => {
  it('selects external sources from the controlled catalog and never submits service fields or credentials', async () => {
    const source = { id: 'central-tempo', name: '集中链路', endpointOrigin: 'https://tempo.example.test', tenantConfigured: true, authMode: 'bearer' as const, tlsMode: 'system' as const, dataScope: { mode: 'shared' as const, clusterAttribute: 'k8s.cluster.name', clusterValue: 'production-a' } }
    wrapper = mount(TracingConnectionSettings, { props: { clusterId: 4, status: { ...status, externalSources: [source], externalSourcesState: 'ready' } } })
    await wrapper.get('select[name="tracing-source-kind"]').setValue('external')
    await wrapper.get('select[name="tracing-external-source"]').setValue(source.id)
    expect(wrapper.find('input[type="password"]').exists()).toBe(false)
    expect(wrapper.find('input[placeholder="例如 tempo-query-frontend"]').exists()).toBe(false)
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(api.test.mock.lastCall?.[1]).toEqual({ kind: 'external', externalSourceId: source.id, dataScope: source.dataScope })
    await button('保存连接').trigger('click'); await flushPromises()
    expect(api.save.mock.lastCall?.[1]).toEqual({ kind: 'external', externalSourceId: source.id, dataScope: source.dataScope, expectedGeneration: 7 })
  })
  it('does not permit arbitrary external targets when no platform source is registered', async () => {
    start(); await wrapper!.get('select[name="tracing-source-kind"]').setValue('external')
    expect(button('测试连接').attributes('disabled')).toBeDefined()
    expect(wrapper!.text()).toContain('当前集群没有可选的外部数据源')
  })
  it('selects configurable approved services and requires a new test after switching', async () => {
    wrapper = mount(TracingConnectionSettings, { props: { clusterId: 4, status: { ...status, availableServices: [
      { namespace: 'observability', name: 'tempo', port: '3200' },
      { namespace: 'another-namespace', name: 'another-tempo', port: '3210' },
    ] } } })
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(button('保存连接').attributes('disabled')).toBeUndefined()
    await wrapper.get('select[name="tempo-service"]').setValue('another-namespace/another-tempo:3210')
    expect(button('保存连接').attributes('disabled')).toBeDefined()
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(api.test.mock.lastCall?.slice(0, 2)).toEqual([4, { namespace: 'another-namespace', serviceName: 'another-tempo', port: 3210, dataScope: { mode: 'dedicated' } }])
  })
  it('allows replacing a saved target that is no longer approved', async () => {
    wrapper = mount(TracingConnectionSettings, { props: { clusterId: 4, status: { ...status, readOnlyConfigured: false, state: 'unavailable', availableServices: [{ namespace: 'replacement', name: 'tempo-query', port: '3201' }] } } })
    expect(wrapper.get('fieldset').attributes('disabled')).toBeUndefined()
    await wrapper.get('select[name="tempo-service"]').setValue('replacement/tempo-query:3201')
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(api.test.mock.lastCall?.[1]).toMatchObject({ namespace: 'replacement', serviceName: 'tempo-query', port: 3201 })
  })
  it('prefills a single approved target for a new connection and keeps unconfigured clusters disabled', async () => {
    wrapper = mount(TracingConnectionSettings, { props: { clusterId: 4, status: { ...status, configured: false, connection: undefined, availableServices: [{ namespace: 'configured-ns', name: 'configured-tempo', port: '3211' }] } } })
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(api.test.mock.lastCall?.[1]).toMatchObject({ namespace: 'configured-ns', serviceName: 'configured-tempo', port: 3211 })
    await wrapper.setProps({ clusterId: 5, status: { ...status, configured: false, connection: undefined, readOnlyConfigured: false } })
    expect(wrapper.get('fieldset').attributes('disabled')).toBeDefined()
    expect(button('测试连接').attributes('disabled')).toBeDefined()
    expect(button('保存连接').attributes('disabled')).toBeDefined()
  })
  it('requires a fresh successful test after any connection field changes', async () => {
    start()
    expect(button('保存连接').attributes('disabled')).toBeDefined()
    await wrapper!.get('form').trigger('submit'); await flushPromises()
    expect(button('保存连接').attributes('disabled')).toBeUndefined()
    await wrapper!.get('input[placeholder="例如 tempo-query-frontend"]').setValue('tempo-query')
    expect(button('保存连接').attributes('disabled')).toBeDefined()
    expect(wrapper!.text()).not.toContain('连接测试通过，可以保存')
  })
  it('sends the current generation when saving and unbinding', async () => {
    start()
    await wrapper!.get('form').trigger('submit'); await flushPromises()
    await button('保存连接').trigger('click'); await flushPromises()
    expect(api.save.mock.calls[0]!.slice(0, 2)).toEqual([4, { ...status.connection, expectedGeneration: 7 }])
    expect(wrapper!.emitted('saved')?.[0]?.[0]).toMatchObject({ generation: 8 })
    await button('解绑连接').trigger('click')
    expect(api.unbind).not.toHaveBeenCalled()
    await button('确认解绑').trigger('click'); await flushPromises()
    expect(api.unbind.mock.calls[0]!.slice(0, 2)).toEqual([4, 7])
  })
  it('does not approve saving a different cluster when an old test finishes', async () => {
    let resolve!: (value: unknown) => void
    api.test.mockImplementationOnce(() => new Promise(done => { resolve = done }))
    start(); await wrapper!.get('form').trigger('submit'); await flushPromises()
    await wrapper!.setProps({ clusterId: 5 })
    resolve({ ...status, tested: true }); await flushPromises()
    expect(button('保存连接').attributes('disabled')).toBeDefined()
    expect(wrapper!.text()).not.toContain('连接测试通过，可以保存')
  })
})
