import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const api = vi.hoisted(() => ({
  types: vi.fn(),
  list: vi.fn(),
  detail: vi.fn(),
  inspect: vi.fn(),
  history: vi.fn(),
  edit: vi.fn(),
  preview: vi.fn(),
  update: vi.fn(),
  clusters: vi.fn(),
  namespaces: vi.fn(),
}))
const route = vi.hoisted(() => ({ path: '/kubernetes/explorer', query: { namespace: 'apps' } as Record<string, string> }))
const router = vi.hoisted(() => ({
  currentRoute: { value: route },
  replace: vi.fn(async () => undefined),
  push: vi.fn(async () => undefined),
}))

vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => router }))
vi.mock('@/api/kubernetes', () => ({ getClusterList: api.clusters, getNamespaces: api.namespaces }))
vi.mock('@/api/customResources', () => ({
  getCustomResourceTypes: api.types,
  listCustomResources: api.list,
  getCustomResource: api.detail,
  inspectCustomResource: api.inspect,
  listCustomResourceHistory: api.history,
  getCustomResourceEditor: api.edit,
  previewCustomResource: api.preview,
  updateCustomResource: api.update,
}))

import CustomResources from './CustomResources.vue'

const ref = {
  clusterId: 4,
  apiGroup: 'gateway.networking.k8s.io',
  version: 'v1',
  resource: 'httproutes',
  kind: 'HTTPRoute',
  namespace: 'apps',
  name: 'checkout',
  uid: 'route-original',
  resourceVersion: '12',
}
const resource = {
  ref,
  generation: 2,
  createdAt: '2026-10-02T01:00:00Z',
  conditions: [{ type: 'Accepted', status: 'True', observedGeneration: 1, current: false, scope: 'parent/gateway' }],
  controllerStatus: 'Pending' as const,
  conditionsTruncated: true,
  editable: true,
}

const mountPage = () =>
  mount(CustomResources, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        ElDialog: { props: ['modelValue'], template: '<section v-if="modelValue"><slot /><slot name="footer" /></section>' },
        ElDrawer: { props: ['modelValue'], template: '<section v-if="modelValue"><slot /></section>' },
      },
    },
  })

const button = (wrapper: ReturnType<typeof mountPage>, text: string) =>
  wrapper.findAll('button').find(item => item.text().trim() === text)!

async function openResource(wrapper: ReturnType<typeof mountPage>) {
  await flushPromises()
  await wrapper.find('form').trigger('submit')
  await flushPromises()
  await button(wrapper, 'checkout').trigger('click')
  await flushPromises()
}

describe('served custom resources browser, all-namespace query, and controlled YAML updates', () => {
  beforeEach(() => {
    Object.values(api).forEach(mock => mock.mockReset())
    route.query = { namespace: 'apps' }
    api.clusters.mockResolvedValue([{ id: 4, name: 'cluster' }])
    api.namespaces.mockResolvedValue([{ name: 'apps' }, { name: 'monitoring' }])
    api.types.mockResolvedValue({
      items: [
        {
          apiGroup: ref.apiGroup,
          version: 'v1',
          resource: 'httproutes',
          kind: 'HTTPRoute',
          namespaced: true,
          preferredVersion: 'v1',
          editable: true,
          source: 'discovery',
        },
        {
          apiGroup: 'monitoring.coreos.com',
          version: 'v1',
          resource: 'servicemonitors',
          kind: 'ServiceMonitor',
          namespaced: true,
          preferredVersion: 'v1',
          editable: false,
          source: 'crd',
        },
      ],
      warnings: [],
      partial: false,
    })
    api.list.mockResolvedValue({ items: [resource], partial: false })
    api.detail.mockResolvedValue(resource)
    api.inspect.mockResolvedValue({
      ...resource,
      labels: { app: 'checkout' },
      events: [{ type: 'Warning', reason: 'InvalidRef', message: 'backend service not found', count: 1 }],
      yaml: 'apiVersion: gateway.networking.k8s.io/v1\nkind: HTTPRoute\nspec:\n  password: <redacted>\n',
      yamlRedacted: true,
    })
    api.history.mockResolvedValue({ items: [], storesContent: false })
    api.edit.mockResolvedValue({ ref, yaml: 'kind: HTTPRoute\nspec: {}', sensitive: true, historyStoresContent: false })
    api.preview.mockResolvedValue({ ref, digest: 'reviewed-digest', diffSummary: ['资源配置有变更'], submitted: false })
    api.update.mockResolvedValue({ ...resource, submitted: true })
  })

  it('loads sensitive YAML only by explicit request, invalidates a review after editing, and reports submission separately from controller readiness', async () => {
    const wrapper = mountPage()
    await openResource(wrapper)
    expect(api.detail).toHaveBeenCalledWith(expect.objectContaining({ uid: 'route-original' }))
    expect(api.edit).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('旧状态或尚未确认')
    expect(wrapper.text()).toContain('部分条件已省略')
    await button(wrapper, '读取 YAML 并编辑').trigger('click')
    await flushPromises()
    await button(wrapper, '预检查变更').trigger('click')
    await flushPromises()
    await wrapper.find('input[type="checkbox"]').setValue(true)
    await wrapper.find('textarea').setValue('kind: HTTPRoute\nspec: {changed: true}')
    expect(button(wrapper, '确认并提交').attributes('disabled')).toBeDefined()
    await button(wrapper, '预检查变更').trigger('click')
    await flushPromises()
    await wrapper.find('input[type="checkbox"]').setValue(true)
    await button(wrapper, '确认并提交').trigger('click')
    await flushPromises()
    expect(api.update).toHaveBeenCalledWith(ref, 'kind: HTTPRoute\nspec: {changed: true}', 'reviewed-digest')
    expect(wrapper.text()).toContain('资源配置已提交，请刷新控制器状态')
    expect(wrapper.text()).toContain('等待控制器观测')
    wrapper.unmount()
  })

  it('does not confuse absent Gateway APIs with an installed CRD', async () => {
    route.query = { category: 'gateway' }
    api.types.mockResolvedValue({ items: [], warnings: ['发现范围受限'], partial: true })
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.text()).toContain('未发现可用 Gateway API')
    expect(wrapper.text()).toContain('发现范围受限')
    expect(api.list).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('allows querying across all authorized namespaces when namespace is empty and clears sensitive YAML on 403 authorization loss', async () => {
    route.query = {}
    const wrapper = mountPage()
    await flushPromises()
    expect(button(wrapper, '查询资源').attributes('disabled')).toBeUndefined()
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(api.list).toHaveBeenCalledWith(expect.objectContaining({ namespace: '', allNamespaces: true }))

    await button(wrapper, 'checkout').trigger('click')
    await flushPromises()
    await button(wrapper, '读取 YAML 并编辑').trigger('click')
    await flushPromises()
    api.preview.mockRejectedValue({ response: { status: 403, data: { message: '编辑授权已失效' } } })
    await button(wrapper, '预检查变更').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('编辑授权已失效')
    expect(wrapper.find('textarea').exists()).toBe(false)
    expect(api.update).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('groups CRDs by API group and ecosystem and loads instances on directory click', async () => {
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.text()).toContain('monitoring.coreos.com')
    expect(wrapper.text()).toContain('ServiceMonitor')
    const smBtn = wrapper.findAll('.kind-nav-item').find(item => item.text().includes('ServiceMonitor'))!
    await smBtn.trigger('click')
    await flushPromises()
    expect(api.list).toHaveBeenCalledWith(
      expect.objectContaining({ apiGroup: 'monitoring.coreos.com', resource: 'servicemonitors' }),
    )
    wrapper.unmount()
  })
})
