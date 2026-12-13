import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import type { LoggingSavedQueryItem } from '@/api/kubernetes'
import LoggingQueryLibrary from './LoggingQueryLibrary.vue'
import { contextFromSavedLoggingQuery } from './loggingQueryLibrary'
import { buildLoggingQueryPayload } from './loggingWorkbenchModel'

const item: LoggingSavedQueryItem = {
  queryId: 'saved-1', name: '订单服务超时', scope: 'namespace', namespace: 'orders',
  createdAt: '2026-10-13T01:00:00Z', updatedAt: '2026-10-13T01:00:00Z', relativeRange: '1h',
  context: { scope: 'namespace', namespace: 'orders', start: '2026-10-10T00:00:00Z', end: '2026-10-10T01:00:00Z',
    keywords: ['timeout'], filters: [{ source: 'json', field: 'request_id', operator: 'eq', value: 'req-123' }] },
}
describe('query library', () => {
  it('recomputes a saved relative window at execution time and preserves a custom window exactly', () => {
    const context = contextFromSavedLoggingQuery(item)
    const query = buildLoggingQueryPayload(context, new Date('2026-10-13T03:00:00Z'))
    expect(query).toMatchObject({ start: '2026-10-13T02:00:00.000Z', end: '2026-10-13T03:00:00.000Z', keywords: ['timeout'], filters: item.context.filters })
    expect(context.start).toBe('')
    const fixed = contextFromSavedLoggingQuery({ ...item, relativeRange: 'custom' })
    expect(fixed).toMatchObject({ range: 'custom', start: item.context.start, end: item.context.end })
    expect(contextFromSavedLoggingQuery({ ...item, relativeRange: undefined }).range).toBe('15m')
  })

  it('searches structured criteria and restores the complete saved entry without executing it', async () => {
    const wrapper = mount(LoggingQueryLibrary, { props: { kind: 'saved', saved: [item, { ...item, queryId: 'other', name: '库存', namespace: 'stock', context: { ...item.context, keywords: [], filters: [] } }] } })
    await wrapper.get('input[type="search"]').setValue('req-123')
    expect(wrapper.findAll('.library-list > li')).toHaveLength(1)
    expect(wrapper.text()).toContain('最近 1 小时（执行时计算）')
    await wrapper.findAll('button').find(button => button.text() === '使用条件')!.trigger('click')
    expect(wrapper.emitted('restore-saved')?.[0]).toEqual([item])
    await wrapper.get('input[type="search"]').setValue('missing')
    expect(wrapper.text()).toContain('没有匹配的记录')
    await wrapper.findAll('button').find(button => button.text() === '清除搜索')!.trigger('click')
    expect(wrapper.findAll('.library-list > li')).toHaveLength(2)
    wrapper.unmount()
  })
})
