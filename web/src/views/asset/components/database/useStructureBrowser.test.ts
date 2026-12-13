import { defineComponent, reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useStructureBrowser } from './useStructureBrowser'
import { normalizeObject, normalizeColumns, previewStructureSQL, type StructureLocation, type StructureMode } from './structureBrowserModel'

const api = vi.hoisted(() => ({ browsePostgreSQL: vi.fn(), getPostgreSQLObject: vi.fn(), listDatabaseSchemas: vi.fn(), listDatabaseTables: vi.fn(), listDatabaseColumns: vi.fn(), listDatabaseIndexes: vi.fn(), getDatabaseTableDDL: vi.fn() }))
vi.mock('@/api/databaseWorkbench', () => api)
vi.mock('@/api/database', () => api)
const object = (name = 'users', oid = 11, kind = 'table') => ({ oid, name, kind, schemaName: 'public', owner: 'postgres', signature: '', description: '' })
const cleanups: (() => void)[] = []
function setup(mode: StructureMode = 'live', initial?: StructureLocation, canBrowse = true) {
  const source = reactive({ instanceId: 1, databaseName: 'A', dbType: 'postgresql', mode, canBrowse })
  const selection = vi.fn()
  let browser!: ReturnType<typeof useStructureBrowser>
  const wrapper = mount(defineComponent({ setup() { browser = useStructureBrowser(() => source, () => initial, selection); return () => null } }))
  cleanups.push(() => wrapper.unmount())
  return { browser, source, selection }
}
beforeEach(() => {
  vi.resetAllMocks()
  api.browsePostgreSQL.mockImplementation((_id, req) => Promise.resolve({ items: req.kind === 'schemas' ? [{ name: 'public' }] : [object()], hasMore: false }))
  api.getPostgreSQLObject.mockResolvedValue({ object: object(), columns: [{ name: 'id', type: 'bigint', nullable: 'false' }], indexes: [], properties: [] })
  api.listDatabaseSchemas.mockResolvedValue([{ schemaName: 'public', tableCount: 1 }])
  api.listDatabaseTables.mockResolvedValue([{ schemaName: 'public', tableName: 'users', tableType: 'BASE TABLE', rowCount: 0 }])
  api.listDatabaseColumns.mockResolvedValue([{ columnName: 'id', dataType: 'bigint(64,0)', columnKey: 'PRI', isNullable: false }])
  api.listDatabaseIndexes.mockResolvedValue([])
  api.getDatabaseTableDDL.mockResolvedValue({ ddl: 'CREATE TABLE users (id bigint);' })
})
afterEach(() => { cleanups.splice(0).forEach(cleanup => cleanup()); vi.useRealTimers() })

describe('shared structure browser', () => {
  it('loads only a directory page until an object is selected, with explicit database scope', async () => {
    const { browser } = setup()
    await flushPromises()
    expect(api.browsePostgreSQL.mock.calls.map(([, request]) => request.kind)).toEqual(['schemas', 'tables'])
    expect(api.getPostgreSQLObject).not.toHaveBeenCalled()
    await browser.openObject(browser.objects.value[0]!)
    expect(api.getPostgreSQLObject).toHaveBeenCalledWith(1, expect.objectContaining({ databaseName: 'A', schemaName: 'public', oid: 11 }))
    expect(browser.columns.value[0]?.nullable).toBe('否')
  })
  it('retains object and compatible detail panel between sources; DDL is loaded only from snapshots', async () => {
    const { browser, source } = setup()
    await flushPromises(); await browser.openObject(browser.objects.value[0]!)
    browser.selectPanel('definition'); await flushPromises()
    expect(api.getDatabaseTableDDL).not.toHaveBeenCalled()
    source.mode = 'snapshot'; await flushPromises()
    expect(browser.selected.value?.name).toBe('users')
    expect(browser.panel.value).toBe('definition')
    expect(api.getDatabaseTableDDL).toHaveBeenCalledWith(1, { databaseName: 'A', schemaName: 'public', tableName: 'users' })
    expect(browser.columns.value[0]).toMatchObject({ type: 'bigint', key: '主键' })
    source.mode = 'live'; await flushPromises()
    expect(browser.selected.value?.oid).toBe(11)
    expect(browser.definition.value).toBe('')
  })
  it('shows a missing snapshot object rather than selecting an unrelated first row', async () => {
    const { browser, source } = setup()
    await flushPromises(); await browser.openObject(browser.objects.value[0]!)
    api.listDatabaseTables.mockResolvedValue([{ schemaName: 'public', tableName: 'other', tableType: 'BASE TABLE' }])
    source.mode = 'snapshot'; await flushPromises()
    expect(browser.selected.value).toBeUndefined()
    expect(browser.missingObject.value).toContain('快照中未找到')
    expect(api.listDatabaseColumns).not.toHaveBeenCalled()
    source.mode = 'live'; await flushPromises()
    expect(browser.selected.value?.name).toBe('users')
  })
  it('keeps unsupported functions recognizable in snapshot mode and restores the overload by OID', async () => {
    api.browsePostgreSQL.mockImplementation((_id, request) => Promise.resolve({ items: request.kind === 'schemas' ? [{ name: 'public' }] : request.kind === 'functions' ? [object('calc', 11, 'function'), object('calc', 12, 'function')] : [], hasMore: false }))
    const { browser, source } = setup('live', { schemaName: 'public', kind: 'functions', name: 'calc', oid: 12 })
    await flushPromises()
    expect(browser.selected.value?.oid).toBe(12)
    source.mode = 'snapshot'; await flushPromises()
    expect(browser.unsupported.value).toBe(true)
    expect(api.listDatabaseTables).not.toHaveBeenCalled()
    source.mode = 'live'; await flushPromises()
    expect(browser.selected.value?.oid).toBe(12)
  })
  it('discards stale directory and detail responses after a database switch', async () => {
    let finishDirectory!: (result: any) => void, finishDetail!: (result: any) => void
    api.browsePostgreSQL.mockImplementation((_id, request) => request.kind === 'schemas' ? Promise.resolve({ items: [{ name: 'public' }] }) : request.databaseName === 'A' ? new Promise(resolve => { finishDirectory = resolve }) : Promise.resolve({ items: [object('B-only')], hasMore: false }))
    api.getPostgreSQLObject.mockImplementation(() => new Promise(resolve => { finishDetail = resolve }))
    const { browser, source } = setup()
    await flushPromises()
    const pending = browser.openObject(normalizeObject(object('A-only'), true, 'postgresql'))
    source.databaseName = 'B'; await flushPromises()
    finishDirectory({ items: [object('A-only')], hasMore: true })
    finishDetail({ object: object('A-only'), columns: [{ name: 'private' }] })
    await pending; await flushPromises()
    expect(browser.objects.value.map(row => row.name)).toEqual(['B-only'])
    expect(browser.columns.value).toEqual([])
    expect(browser.selected.value).toBeUndefined()
    expect(browser.view.value).toBe('list')
  })
  it('does not request a denied database, and clears visible details when access is revoked', async () => {
    const { browser, source } = setup('live', undefined, false)
    await flushPromises()
    expect(api.browsePostgreSQL).not.toHaveBeenCalled()
    source.canBrowse = true; await flushPromises()
    await browser.openObject(browser.objects.value[0]!)
    source.canBrowse = false; await flushPromises()
    expect(browser.selected.value).toBeUndefined()
    expect(browser.columns.value).toEqual([])
    expect(api.browsePostgreSQL).toHaveBeenCalledTimes(2)
  })
  it('preserves list search and list view when returning from details or refreshing', async () => {
    const { browser } = setup('snapshot')
    await flushPromises()
    browser.search.value = 'use'; browser.searchObjects(); await new Promise(resolve => setTimeout(resolve, 1)); await flushPromises()
    await browser.openObject(browser.objects.value[0]!); browser.showList()
    await browser.refresh()
    expect(browser.search.value).toBe('use')
    expect(browser.view.value).toBe('list')
    expect(browser.objects.value.map(row => row.name)).toEqual(['users'])
  })
  it('keeps same-named schemas in different databases scoped independently', async () => {
    const { browser, source } = setup('snapshot')
    await flushPromises(); await browser.openObject(browser.objects.value[0]!)
    source.databaseName = 'B'; await flushPromises(); await browser.openObject(browser.objects.value[0]!)
    expect(api.listDatabaseTables.mock.calls.map(([, req]) => req.databaseName)).toEqual(['A', 'B'])
    expect(api.listDatabaseColumns.mock.calls.map(([, req]) => req.databaseName)).toEqual(['A', 'B'])
  })
  it('returns to a user schema when system schemas are hidden', async () => {
    const { browser } = setup('live', { schemaName: 'pg_catalog', kind: 'tables' })
    await flushPromises()
    expect(browser.showSystem.value).toBe(true)
    await browser.setShowSystem(false)
    expect(browser.schemaName.value).toBe('public')
    expect(browser.showSystem.value).toBe(false)
    expect(api.browsePostgreSQL.mock.calls.slice(-1)[0]?.[1]).toMatchObject({ schemaName: 'public', showSystem: false })
  })
})

describe('database object presentation', () => {
  it('quotes identifiers without losing embedded punctuation and keeps dialect limits', () => {
    const row = normalizeObject({ tableName: 'a"b', schemaName: 'odd.schema' }, false, 'postgresql')
    expect(previewStructureSQL('postgresql', row)).toBe('SELECT * FROM "odd.schema"."a""b" LIMIT 100;')
    expect(previewStructureSQL('sqlserver', { ...row, name: 'a]b' })).toBe('SELECT TOP (100) * FROM [odd.schema].[a]]b];')
    expect(previewStructureSQL('oracle', row)).toContain('FETCH FIRST 100 ROWS ONLY;')
  })
  it('preserves zero and false defaults and the precision of numeric columns', () => {
    expect(normalizeColumns([{ columnName: 'amount', dataType: 'numeric(18,2)', defaultValue: 0 }, { columnName: 'enabled', dataType: 'boolean', defaultValue: false }], false, 'postgresql')).toMatchObject([{ type: 'numeric(18,2)', defaultValue: '0' }, { defaultValue: 'false' }])
  })
})
