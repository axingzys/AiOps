import { createPinia, setActivePinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, markRaw, ref } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import KubernetesPreferenceBar from './KubernetesPreferenceBar.vue'
import InvestigationHeaderCapsule from './investigation/InvestigationHeaderCapsule.vue'
import KubernetesPageHeader from '@/views/kubernetes/components/KubernetesPageHeader.vue'
import { kubernetesPreferenceRegistrations } from '@/views/kubernetes/composables/useKubernetesPreferences'
import { useInvestigationWorkspace } from '@/stores/investigationWorkspace'

vi.mock('element-plus', () => ({
  ElMessage: {
    success: vi.fn(),
    error: vi.fn(),
  },
}))

const DummyIcon = markRaw(defineComponent({ template: '<span />' }))

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  kubernetesPreferenceRegistrations.clear()
  setActivePinia(createPinia())
})

afterEach(() => {
  kubernetesPreferenceRegistrations.clear()
})

function buildRouter() {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: { template: '<div />' } },
      { path: '/kubernetes/workloads', component: { template: '<div />' } },
      { path: '/kubernetes/logging', component: { template: '<div />' } },
      { path: '/kubernetes/tracing', component: { template: '<div />' } },
    ],
  })
}

describe('Kubernetes preference chrome and investigation header capsule', () => {
  it('hides the top preference bar when there is no notice and embeds reset inside KubernetesPageHeader', async () => {
    const router = buildRouter()
    await router.push('/kubernetes/workloads')
    await router.isReady()

    const notice = ref('')
    const resetSpy = vi.fn().mockResolvedValue(undefined)
    kubernetesPreferenceRegistrations.set('workloads-pref', {
      active: () => router.currentRoute.value.path === '/kubernetes/workloads',
      notice,
      reset: resetSpy,
    })

    const bar = mount(KubernetesPreferenceBar, { global: { plugins: [router] } })
    expect(bar.find('.kubernetes-preference-bar').exists()).toBe(false)

    const header = mount(KubernetesPageHeader, {
      props: { title: '工作负载', description: '管理工作负载', icon: DummyIcon },
      slots: { actions: '<button type="button" class="refresh-btn">刷新</button>' },
      global: { plugins: [router], stubs: { ElIcon: true } },
    })

    const resetButton = header.find('[data-testid="k8s-preference-reset"]')
    expect(resetButton.exists()).toBe(true)
    expect(resetButton.text()).toBe('恢复默认')
    await resetButton.trigger('click')
    await flushPromises()
    expect(resetSpy).toHaveBeenCalledTimes(1)

    notice.value = '上次选择的命名空间 demo 已不存在或当前账号无权访问，请重新选择。'
    await bar.vm.$nextTick()
    expect(bar.find('.kubernetes-preference-bar').exists()).toBe(true)
    expect(bar.text()).toContain('上次选择的命名空间 demo 已不存在')

    await router.push('/kubernetes/logging')
    await flushPromises()
    kubernetesPreferenceRegistrations.set('logging-pref', {
      active: () => router.currentRoute.value.path === '/kubernetes/logging',
      notice: ref('记住的集群不存在'),
      reset: resetSpy,
    })
    await header.vm.$nextTick()
    await bar.vm.$nextTick()
    expect(header.find('[data-testid="k8s-preference-reset"]').exists()).toBe(false)
    expect(bar.find('button').exists()).toBe(false)
  })

  it('shows the investigation capsule with open tabs and supports switching or closing without leaving current route', async () => {
    const router = buildRouter()
    const store = useInvestigationWorkspace()
    store.setOwner('user-1')
    router.beforeEach(to => store.navigate(to))

    await router.push('/kubernetes/logging?clusterId=1&workloadName=pfb-service-pro')
    await router.push('/kubernetes/tracing?clusterId=1')
    await router.push('/kubernetes/workloads')
    await router.isReady()

    const capsule = mount(InvestigationHeaderCapsule, {
      global: { plugins: [router] },
    })

    const trigger = capsule.find('[data-testid="investigation-header-capsule"]')
    expect(trigger.exists()).toBe(true)
    expect(trigger.text()).toContain('排查页签')
    expect(trigger.text()).toContain('2')

    await trigger.trigger('click')
    expect(capsule.find('[role="dialog"]').exists()).toBe(true)
    expect(capsule.text()).toContain('日志 · pfb-service-pro')
    expect(capsule.text()).toContain('链路追踪')

    // Closing one tab stays on /kubernetes/workloads
    await capsule.findAll('.popover-tab-close')[0]!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/kubernetes/workloads')
    expect(store.tabs).toHaveLength(1)
    expect(trigger.text()).toContain('1')

    // Closing all tabs hides the capsule and stays on /kubernetes/workloads
    await capsule.get('[data-testid="investigation-capsule-close-all"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/kubernetes/workloads')
    expect(store.tabs).toHaveLength(0)
    expect(capsule.find('[data-testid="investigation-header-capsule"]').exists()).toBe(false)
  })
})
