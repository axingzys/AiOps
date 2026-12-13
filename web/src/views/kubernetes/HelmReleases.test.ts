import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const api = vi.hoisted(() => ({
  listHelmReleases: vi.fn(),
  getHelmRelease: vi.fn(),
  getHelmReleaseHistory: vi.fn(),
}))
const getClusterList = vi.hoisted(() => vi.fn())
const route = vi.hoisted(() => ({ path: '/kubernetes/helm', query: {} as Record<string, string> }))
const router = vi.hoisted(() => ({
  currentRoute: { value: route },
  replace: vi.fn(async () => undefined),
  push: vi.fn(async () => undefined),
}))

vi.mock('@/api/kubernetes', () => ({ getClusterList }))
vi.mock('@/api/resourceExplorer', () => api)
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => router }))

import HelmReleases from './HelmReleases.vue'

describe('HelmReleases standalone page', () => {
  beforeEach(() => {
    route.query = {}
    Object.values(api).forEach(mock => mock.mockReset())
    getClusterList.mockResolvedValue([
      { id: 7, name: 'prod' },
      { id: 9, name: 'staging' },
    ])
    api.listHelmReleases.mockResolvedValue({ items: [], total: 0, storage: 'secrets', warnings: [] })
    router.replace.mockClear()
  })

  it('initializes Helm filters from query and shows namespace access guidance on 403', async () => {
    route.query = { clusterId: '9', namespace: 'team', storage: 'configmaps' }
    api.listHelmReleases.mockRejectedValue({ response: { data: { message: '权限不足' } } })
    const wrapper = mount(HelmReleases, {
      global: {
        plugins: [ElementPlus],
        stubs: { ElDrawer: { props: ['modelValue'], template: '<section v-if="modelValue"><slot /></section>' } },
      },
    })
    await flushPromises()
    expect(api.listHelmReleases).toHaveBeenCalledWith(9, 'team', 'configmaps')
    expect(wrapper.text()).toContain('权限不足')
    expect(wrapper.text()).toContain('填写可访问的命名空间')
    wrapper.unmount()
  })
})
