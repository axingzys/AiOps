import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import TracingOnboarding from './TracingOnboarding.vue'
import type { TracingStatus } from '@/api/kubernetesTracing'
const api = vi.hoisted(() => ({ diagnostics: vi.fn(), copy: vi.fn() }))
vi.mock('@/api/kubernetesTracing', () => ({ getTracingDiagnostics: api.diagnostics }))
vi.mock('../logging-workbench/loggingPresentation', () => ({ copyLogText: api.copy }))
let wrapper: VueWrapper | undefined
afterEach(() => wrapper?.unmount())
const props = { clusterId: 4, namespace: 'apps', start: '2026-10-18T00:00:00Z', end: '2026-10-18T00:15:00Z', status: null }
const emptyDiagnostics = { checkedAt: props.end, state: 'degraded', checks: [{ key: 'data', status: 'unknown', title: '资源归属', message: '选定范围未观察到可用于校验的链路数据' }], suggestions: ['检查时间和采样配置'] }

describe('tracing diagnostics and onboarding', () => {
  it('keeps empty-data checks uncertain and generates a copyable Kubernetes environment example', async () => {
    api.diagnostics.mockResolvedValue(emptyDiagnostics); api.copy.mockResolvedValue(true)
    wrapper = mount(TracingOnboarding, { props }); await flushPromises()
    expect(wrapper.text()).toContain('待确认')
    expect(wrapper.text()).toContain('没有查到数据时，需要结合采样')
    await wrapper.get('[data-testid="tracing-guide-copy"]').trigger('click'); await flushPromises()
    expect(api.copy.mock.lastCall?.[0]).toContain('fieldPath: metadata.namespace')
    expect(api.copy.mock.lastCall?.[0]).toContain('OTEL_EXPORTER_OTLP_ENDPOINT')
    expect(wrapper.text()).toContain('不执行安装或修改集群')
  })
  it('drops stale diagnostic evidence when the selected scope changes', async () => {
    let resolve!: (value: unknown) => void
    api.diagnostics.mockImplementationOnce(() => new Promise(done => { resolve = done })).mockResolvedValue({ ...emptyDiagnostics, checks: [] })
    wrapper = mount(TracingOnboarding, { props }); await wrapper.setProps({ clusterId: 5 }); await flushPromises()
    resolve({ ...emptyDiagnostics, checks: [{ key: 'private', status: 'pass', title: 'old-private-check', message: 'old detail' }] }); await flushPromises()
    expect(wrapper.text()).not.toContain('old-private-check')
  })
  it.each(['production,other=wrong', 'production=other', '$(OTHER_CLUSTER)'])('does not offer an invalid resource environment example for %s', async clusterValue => {
    api.diagnostics.mockResolvedValue(emptyDiagnostics)
    const status: TracingStatus = { configured: true, canManage: true, readOnlyConfigured: true, generation: 1, state: 'configured', message: '', allNamespaces: true, allowedNamespaces: [], limits: { maxSpans: 5000, maxRangeHours: 168 }, connection: { kind: 'external', externalSourceId: 'shared-tempo', dataScope: { mode: 'shared', clusterAttribute: 'k8s.cluster.name', clusterValue } } }
    wrapper = mount(TracingOnboarding, { props: { ...props, status } }); await flushPromises()
    expect(wrapper.text()).toContain('无法安全生成环境变量示例')
    expect(wrapper.find('pre').exists()).toBe(false)
    expect((wrapper.get('[data-testid="tracing-guide-copy"]').element as HTMLButtonElement).disabled).toBe(true)
    await wrapper.get('[data-testid="tracing-guide-copy"]').trigger('click')
    expect(api.copy).not.toHaveBeenCalled()
  })
  it('clears diagnostic details and signals the parent when access is denied', async () => {
    api.diagnostics.mockRejectedValue({ response: { status: 403, data: { message: '当前命名空间未授权' } } })
    wrapper = mount(TracingOnboarding, { props }); await flushPromises()
    expect(wrapper.emitted('denied')).toHaveLength(1)
    expect(wrapper.text()).toContain('当前命名空间未授权')
  })
})
