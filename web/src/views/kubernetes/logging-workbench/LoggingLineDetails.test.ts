import { mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import type { LoggingLogLine } from '@/api/kubernetes'
import LoggingLineDetails from './LoggingLineDetails.vue'

const line: LoggingLogLine = {
  timestamp: '2026-10-13T01:00:00Z', unixNano: '1', namespace: 'apps',
  pod: 'api-1', container: 'app', labels: { app: 'api', 'bad-key': 'unsupported' },
  message: '{"status":500,"healthy":false,"nested":{"x":1},"list":[1],"nullish":null,"bad.key":"value"}',
}
let wrapper: VueWrapper | undefined
const render = (value = line, disabled = false) => wrapper = mount(LoggingLineDetails, {
  props: { modelValue: true, line: value, disabled },
  global: { stubs: { ElDrawer: { template: '<section><slot /></section>' }, ElIcon: { template: '<span><slot /></span>' } } },
})
afterEach(() => wrapper?.unmount())

describe('log details field query actions', () => {
  it('emits exact include and exclude filters from resource, JSON, and label rows', async () => {
    const detail = render()
    await detail.get('[aria-label="仅看此值：Pod api-1"]').trigger('click')
    await detail.get('[aria-label="排除此值：status 500"]').trigger('click')
    await detail.get('[aria-label="仅看此值：标签 app api"]').trigger('click')
    expect(detail.emitted('filter')).toEqual([
      [{ source: 'label', field: 'pod', operator: 'eq', value: 'api-1' }],
      [{ source: 'json', field: 'status', operator: 'neq', value: '500' }],
      [{ source: 'label', field: 'app', operator: 'eq', value: 'api' }],
    ])
    for (const key of ['nested', 'list', 'nullish', 'bad.key', 'bad-key']) {
      expect(detail.findAll('.field-actions button').some(button => button.attributes('aria-label')?.includes(key))).toBe(false)
    }
    expect(detail.text()).toContain('nested')
    expect(detail.text()).toContain('bad.key')
  })

  it('emits logfmt values and blocks filter actions while disabled', async () => {
    const detail = render({ ...line, message: 'request_id=" a b " status=500' })
    await detail.get('[aria-label="仅看此值：request_id  a b "]').trigger('click')
    expect(detail.emitted('filter')).toEqual([[{ source: 'logfmt', field: 'request_id', operator: 'eq', value: ' a b ' }]])
    await detail.setProps({ disabled: true })
    for (const button of detail.findAll('.field-actions button')) {
      expect(button.attributes('disabled')).toBeDefined()
    }
    await detail.get('[aria-label="排除此值：status 500"]').trigger('click')
    expect(detail.emitted('filter')).toHaveLength(1)
  })
})
