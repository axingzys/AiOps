import { mount, type VueWrapper } from '@vue/test-utils'
import { reactive } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import LoggingFilters from './LoggingFilters.vue'
import { parseLoggingWorkbenchContext } from './loggingWorkbenchModel'

vi.mock('@/api/kubernetes', () => ({ getLoggingResources: vi.fn().mockResolvedValue({ items: [] }) }))
let wrapper: VueWrapper | undefined
const render = (flags: { live?: boolean; disabled?: boolean } = {}) => {
  const context = reactive(parseLoggingWorkbenchContext({ filters: [
    { source: 'label', field: 'pod', operator: 'eq', value: 'api-1' },
    { source: 'json', field: 'status', operator: 'neq', value: '200' },
  ] }))
  wrapper = mount(LoggingFilters, {
    props: { clusterId: 1, context, ...flags },
    global: { stubs: {
      ElSelect: { template: '<span><slot /></span>' }, ElOption: true,
      ElIcon: { template: '<span><slot /></span>' },
      ElDatePicker: { props: ['modelValue', 'format', 'valueFormat'], template: '<input class="date-stub" :value="modelValue" :data-format="format" />' },
    } },
  })
  return { context, filters: wrapper }
}
afterEach(() => wrapper?.unmount())

describe('field filter chips', () => {
  it('identifies source and operator and lets users remove or clear filters', async () => {
    const { context, filters } = render()
    expect(filters.get('[aria-label="字段筛选条件"]').text()).toContain('标签 · pod = "api-1"')
    expect(filters.get('[aria-label="字段筛选条件"]').text()).toContain('JSON · status ≠ "200"')
    await filters.get('.field-filter-chip button').trigger('click')
    expect(context.filters).toEqual([{ source: 'json', field: 'status', operator: 'neq', value: '200' }])
    await filters.get('.clear-field-filters').trigger('click')
    expect(context.filters).toEqual([])
    expect(filters.find('[aria-label="字段筛选条件"]').exists()).toBe(false)
  })

  it.each([{ live: true, disabled: true }, { disabled: true }])('locks chips when %j', async flags => {
    const { context, filters } = render(flags)
    for (const button of filters.findAll('.field-filters button')) {
      expect(button.attributes('disabled')).toBeDefined()
      await button.trigger('click')
    }
    expect(context.filters).toHaveLength(2)
  })

  it('allows editing filters before starting or after pausing live tail', async () => {
    const { context, filters } = render({ live: true })
    await filters.get('.clear-field-filters').trigger('click')
    expect(context.filters).toEqual([])
  })

  it('preserves and displays sub-minute histogram ranges without rounding the picker values', async () => {
    const { context, filters } = render()
    context.range = 'custom'
    context.start = '2026-10-13T01:02:03.100Z'
    context.end = '2026-10-13T01:02:03.200Z'
    await filters.vm.$nextTick()
    const inputs = filters.findAll<HTMLInputElement>('.date-stub')
    expect(inputs[0]!.element.value).toMatch(/:03\.100$/)
    expect(inputs[1]!.element.value).toMatch(/:03\.200$/)
    expect(inputs[0]!.attributes('data-format')).toBe('YYYY-MM-DD HH:mm:ss.SSS')
  })

  it('warns on invalid regex keywords and converts to contains mode with one click', async () => {
    const { context, filters } = render()
    context.keywordMode = 'regex'
    await filters.vm.$nextTick()
    const input = filters.get('#logging-keyword')
    await input.setValue('error([500')
    expect(filters.get('[data-testid="regex-syntax-warning"]').text()).toContain('不是合法正则表达式')
    await filters.get('[data-testid="regex-syntax-warning"] button').trigger('click')
    expect(context.keywordMode).toBe('contains')
    expect(filters.find('[data-testid="regex-syntax-warning"]').exists()).toBe(false)
  })

  it('adds keyword chip on non-empty Enter and submits enclosing form on empty Enter', async () => {
    const context = reactive(parseLoggingWorkbenchContext({}))
    let submitted = 0
    wrapper = mount({
      components: { LoggingFilters },
      setup: () => ({ context, onSubmit: () => { submitted++ } }),
      template: '<form @submit.prevent="onSubmit"><LoggingFilters :cluster-id="1" :context="context" /></form>',
    }, {
      global: { stubs: {
        ElSelect: { template: '<span><slot /></span>' }, ElOption: true,
        ElIcon: { template: '<span><slot /></span>' }, ElDatePicker: true,
      } },
    })
    const input = wrapper.get('#logging-keyword')
    await input.setValue('timeout')
    await input.trigger('keydown', { key: 'Enter' })
    expect(context.keywords).toEqual(['timeout'])
    expect(submitted).toBe(0)
    await input.trigger('keydown', { key: 'Enter' })
    expect(submitted).toBe(1)
  })
})
