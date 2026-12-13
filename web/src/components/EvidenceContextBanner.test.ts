import { mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { describe, expect, it, vi } from 'vitest'
const state = vi.hoisted(() => ({ push: vi.fn(), route: {} as any }))
vi.mock('vue-router', () => ({ useRoute: () => state.route, useRouter: () => ({ push: state.push }) }))
import EvidenceContextBanner from './EvidenceContextBanner.vue'
describe('source page evidence context', () => {
  it('displays context without claiming the destination filters data and returns to the fixed application window', async () => {
    state.route = reactive({ path: '/asset/databases', query: { contextId: 'context-id', evidenceApplicationId: 'app-id', evidenceFrom: '2026-10-03T00:00:00Z', evidenceTo: '2026-10-03T01:00:00Z' } })
    const wrapper = mount(EvidenceContextBanner, { global: { stubs: { ElButton: { template: '<button><slot /></button>' } } } })
    expect(wrapper.text()).toContain('本页数据仍按自身筛选条件展示')
    await wrapper.find('button').trigger('click')
    expect(state.push).toHaveBeenCalledWith({ path: '/kubernetes/applications', query: { ...state.route.query, applicationId: 'app-id' } })
    state.route.query.evidenceTo = 'invalid'; await wrapper.vm.$nextTick(); expect(wrapper.find('aside').exists()).toBe(false)
  })
})
