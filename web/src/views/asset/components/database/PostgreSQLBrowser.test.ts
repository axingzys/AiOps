import ElementPlus from 'element-plus'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { describe, expect, it, vi, beforeEach } from 'vitest'
import PostgreSQLBrowser from './PostgreSQLBrowser.vue'
const mocks = vi.hoisted(() => ({ browsePostgreSQL: vi.fn(), getPostgreSQLObject: vi.fn() }))
vi.mock('@/api/databaseWorkbench', () => mocks)
const row = (name: string) => ({ oid: 1, kind: 'table', schemaName: 'public', name, signature: '', owner: 'owner', description: '' })
describe('PostgreSQL live navigation', () => {
  beforeEach(() => { vi.resetAllMocks(); mocks.browsePostgreSQL.mockResolvedValue({ items: [], hasMore: false }); mocks.getPostgreSQLObject.mockResolvedValue({ databaseName: 'A', object: row('users'), columns: [], indexes: [], properties: [] }) })
  it('loads only directory pages and reads table details on selection', async () => {
    const wrapper = shallowMount(PostgreSQLBrowser, { global: { plugins: [ElementPlus] }, props: { instanceId: 1, databaseName: 'A', canQuery: true } })
    await flushPromises()
    expect(mocks.browsePostgreSQL.mock.calls.map(([, req]) => req.kind)).toEqual(['schemas', 'tables'])
    expect(mocks.getPostgreSQLObject).not.toHaveBeenCalled()
    const state = (wrapper.vm as any).$.setupState
    await state.openDetail(row('users'))
    expect(mocks.getPostgreSQLObject).toHaveBeenCalledWith(1, expect.objectContaining({ databaseName: 'A', schemaName: 'public', oid: 1 }))
    state.preview(row('a"b'))
    expect(wrapper.emitted('query')?.[0]).toEqual([{ databaseName: 'A', schemaName: 'public', sql: 'SELECT * FROM "public"."a""b" LIMIT 100;' }])
    wrapper.unmount()
  })
  it('ignores late directory and detail responses after a database switch', async () => {
    let finishObjects!: (value: unknown) => void, finishDetail!: (value: unknown) => void
    mocks.browsePostgreSQL.mockImplementation((_id, req) => req.databaseName === 'A' && req.kind === 'tables' ? new Promise(resolve => { finishObjects = resolve }) : Promise.resolve({ items: [row('B-only')], hasMore: false }))
    mocks.getPostgreSQLObject.mockImplementation(() => new Promise(resolve => { finishDetail = resolve }))
    const wrapper = shallowMount(PostgreSQLBrowser, { global: { plugins: [ElementPlus] }, props: { instanceId: 1, databaseName: 'A', canQuery: true } })
    const state = (wrapper.vm as any).$.setupState
    const pending = state.openDetail(row('A-only'))
    await wrapper.setProps({ databaseName: 'B' }); await flushPromises()
    finishObjects({ items: [row('A-only')], hasMore: true }); finishDetail({ databaseName: 'A', object: row('A-only') }); await pending; await flushPromises()
    expect(state.objects.map((item: any) => item.name)).toEqual(['B-only'])
    expect(state.detail).toBeUndefined()
    expect(state.detailVisible).toBe(false)
    wrapper.unmount()
  })
})
