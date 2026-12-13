import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { describe, expect, it, vi } from 'vitest'
import TaskDetail from './TaskDetail.vue'

vi.mock('@/api/hostInspection', () => ({}))

async function openTask(path: string) {
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/asset/host-inspections/tasks/:kind/:id', component: TaskDetail },
    { path: '/asset/host-inspections', component: { template: '<div>任务列表</div>' } },
  ] })
  await router.push(path)
  await router.isReady()
  const wrapper = mount(TaskDetail, { global: {
    plugins: [router],
    stubs: {
      BatchProgressDrawer: true,
      ReportDetailDrawer: true,
      RunInspectionDialog: true,
      EmailReportDialog: true,
      EmailLogDrawer: true,
      ElButton: { template: '<button><slot /></button>' },
      ElResult: { props: ['title'], template: '<div>{{ title }}<slot name="extra" /></div>' },
    },
  } })
  return { router, wrapper }
}

describe('inspection task deep links', () => {
  it('opens a report directly and returns to its parent batch', async () => {
    const { router, wrapper } = await openTask('/asset/host-inspections/tasks/report/42?batchId=7')
    expect(wrapper.findComponent({ name: 'ReportDetailDrawer' }).props()).toMatchObject({ modelValue: true, embedded: true, reportId: 42 })
    await wrapper.find('button').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/asset/host-inspections/tasks/batch/7')
    expect(wrapper.findComponent({ name: 'BatchProgressDrawer' }).props('batchId')).toBe(7)
    wrapper.unmount()
  })

  it('navigates from a batch to a report and opens the newly created rerun', async () => {
    const { router, wrapper } = await openTask('/asset/host-inspections/tasks/batch/7')
    wrapper.findComponent({ name: 'BatchProgressDrawer' }).vm.$emit('open-report', 42)
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/asset/host-inspections/tasks/report/42')
    expect(router.currentRoute.value.query.batchId).toBe('7')
    wrapper.findComponent({ name: 'ReportDetailDrawer' }).vm.$emit('rerun', { id: 9, name: 'db' })
    await flushPromises()
    expect(wrapper.findComponent({ name: 'RunInspectionDialog' }).props('modelValue')).toBe(true)
    wrapper.findComponent({ name: 'RunInspectionDialog' }).vm.$emit('created', { id: 43 })
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/asset/host-inspections/tasks/report/43')
    expect(wrapper.findComponent({ name: 'ReportDetailDrawer' }).props('reportId')).toBe(43)
    expect(wrapper.findComponent({ name: 'RunInspectionDialog' }).props('modelValue')).toBe(false)
    wrapper.unmount()
  })

  it('rejects invalid routes without requesting report or batch detail', async () => {
    const { wrapper } = await openTask('/asset/host-inspections/tasks/report/NaN')
    expect(wrapper.text()).toContain('无效的巡检报告')
    expect(wrapper.findComponent({ name: 'ReportDetailDrawer' }).exists()).toBe(false)
    expect(wrapper.findComponent({ name: 'BatchProgressDrawer' }).exists()).toBe(false)
    wrapper.unmount()
  })
})
