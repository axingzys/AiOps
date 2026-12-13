import ElementPlus from 'element-plus'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import DatabaseStructureWorkbench from './DatabaseStructureWorkbench.vue'
import DatabaseObjectNavigation from './DatabaseObjectNavigation.vue'

const api = vi.hoisted(() => ({ browsePostgreSQL: vi.fn(), getPostgreSQLObject: vi.fn() }))
vi.mock('@/api/databaseWorkbench', () => api)
beforeEach(() => {
  vi.resetAllMocks()
  api.browsePostgreSQL.mockImplementation((_id, request) => Promise.resolve({ items: request.kind === 'schemas' ? [{ name: 'public' }] : [], hasMore: false }))
})
const props = { instanceId: 1, instanceName: 'PG', dbType: 'postgresql', databaseName: 'A', mode: 'live' as const, databases: [], canBrowse: true, canQuery: true, canExport: true }

describe('structure workbench integration', () => {
  it('does not reload the directory when the parent persists selection or receives sync timestamps', async () => {
    const wrapper = shallowMount(DatabaseStructureWorkbench, { props, global: { plugins: [ElementPlus] } })
    await flushPromises()
    expect(api.browsePostgreSQL).toHaveBeenCalledTimes(2)
    await wrapper.setProps({ initialLocation: { schemaName: 'public', kind: 'tables' }, syncTime: '2026-10-10T14:00:00Z', catalogLoading: true })
    await flushPromises()
    expect(api.browsePostgreSQL).toHaveBeenCalledTimes(2)
    expect(wrapper.emitted('selection')).toHaveLength(1)
    wrapper.unmount()
  })
  it('loads only the new instance and database together when the parent switches both props', async () => {
    const wrapper = shallowMount(DatabaseStructureWorkbench, { props, global: { plugins: [ElementPlus] } })
    await flushPromises()
    api.browsePostgreSQL.mockClear()
    await wrapper.setProps({ instanceId: 2, databaseName: 'B' })
    await flushPromises()
    expect(api.browsePostgreSQL.mock.calls.map(([id, request]) => [id, request.databaseName, request.kind])).toEqual([
      [2, 'B', 'schemas'], [2, 'B', 'tables'],
    ])
    api.browsePostgreSQL.mockClear()
    await wrapper.setProps({ instanceId: 1, databaseName: 'A' })
    await flushPromises()
    expect(api.browsePostgreSQL.mock.calls.map(([id, request]) => [id, request.databaseName, request.kind])).toEqual([
      [1, 'A', 'schemas'], [1, 'A', 'tables'],
    ])
    wrapper.unmount()
  })
  it('waits for the new instance catalog and permission before reading its directory', async () => {
    const wrapper = shallowMount(DatabaseStructureWorkbench, { props, global: { plugins: [ElementPlus] } })
    await flushPromises()
    api.browsePostgreSQL.mockClear()
    await wrapper.setProps({ instanceId: 2, databaseName: '', canBrowse: false, catalogLoading: true })
    await flushPromises()
    expect(api.browsePostgreSQL).not.toHaveBeenCalled()
    await wrapper.setProps({ databaseName: 'B', catalogLoading: false })
    await flushPromises()
    expect(api.browsePostgreSQL).not.toHaveBeenCalled()
    await wrapper.setProps({ canBrowse: true })
    await flushPromises()
    expect(api.browsePostgreSQL.mock.calls.map(([id, request]) => [id, request.databaseName, request.kind])).toEqual([
      [2, 'B', 'schemas'], [2, 'B', 'tables'],
    ])
    wrapper.unmount()
  })
  it('offers pointer and keyboard alternatives to dragging the navigation divider', async () => {
    const wrapper = shallowMount(DatabaseStructureWorkbench, { props, global: { plugins: [ElementPlus] } })
    await flushPromises()
    const divider = wrapper.get('[role="separator"]')
    expect(divider.attributes('aria-valuenow')).toBe('260')
    await divider.trigger('keydown', { key: 'ArrowRight' })
    expect(divider.attributes('aria-valuenow')).toBe('276')
    await divider.trigger('keydown', { key: 'End' })
    expect(divider.attributes('aria-valuenow')).toBe('360')
    wrapper.findComponent(DatabaseObjectNavigation).vm.$emit('resize')
    await flushPromises()
    expect(divider.attributes('aria-valuenow')).toBe('260')
    wrapper.unmount()
  })
})
