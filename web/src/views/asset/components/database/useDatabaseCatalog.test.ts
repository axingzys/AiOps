import { effectScope, ref, type Ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useDatabaseCatalog } from './useDatabaseCatalog'

const api = vi.hoisted(() => ({ listInstanceDatabases: vi.fn(), refreshInstanceDatabases: vi.fn() }))
vi.mock('@/api/database', () => api)

const scopes: ReturnType<typeof effectScope>[] = []
const catalogRow = (name: string, initial = false) => ({ databaseName: name, instanceId: 7, isInitial: initial, allowsConnections: true, hasConnectPrivilege: true, permissions: 4095 })
const setup = () => {
  const instance = ref({ id: 7, dbType: 'postgresql', defaultDatabase: 'eb', showAllDatabases: true })
  const scope = effectScope()
  scopes.push(scope)
  return { instance, catalog: scope.run(() => useDatabaseCatalog(instance))! }
}

afterEach(() => { scopes.splice(0).forEach(scope => scope.stop()); vi.resetAllMocks() })

describe('PostgreSQL database selection', () => {
  it('preserves an explicit database when the instance list reloads', async () => {
    api.listInstanceDatabases.mockResolvedValue([catalogRow('eb', true), catalogRow('event')])
    const { instance, catalog } = setup()
    await catalog.ensure()
    expect(catalog.databaseName.value).toBe('eb')
    catalog.databaseName.value = 'event'
    instance.value = { ...instance.value }
    await catalog.ensure()
    expect(catalog.databaseName.value).toBe('event')
    expect(api.listInstanceDatabases).toHaveBeenCalledTimes(1)
  })

  it('never redirects a removed or forbidden explicit target to the initial database', async () => {
    api.listInstanceDatabases.mockResolvedValue([catalogRow('eb', true), catalogRow('event')])
    api.refreshInstanceDatabases.mockResolvedValue([catalogRow('eb', true)])
    const { catalog } = setup()
    await catalog.ensure()
    catalog.databaseName.value = 'event'
    await catalog.ensure(true)
    expect(catalog.databaseName.value).toBe('')
    await catalog.ensure(true)
    expect(catalog.databaseName.value).toBe('')
  })

  it('ignores a late response from a different instance and shares concurrent reads', async () => {
    let finishOld!: (rows: unknown[]) => void
    api.listInstanceDatabases.mockImplementationOnce(() => new Promise(resolve => { finishOld = resolve }))
    const { instance, catalog } = setup()
    const old = catalog.ensure()
    const duplicate = catalog.ensure()
    expect(api.listInstanceDatabases).toHaveBeenCalledTimes(1)
    instance.value = { ...instance.value, id: 8, defaultDatabase: 'new' }
    api.listInstanceDatabases.mockResolvedValue([{ ...catalogRow('new', true), instanceId: 8 }])
    await catalog.ensure()
    finishOld([catalogRow('eb', true)])
    await Promise.all([old, duplicate])
    expect(catalog.databases.value.map(row => row.databaseName)).toEqual(['new'])
    expect(catalog.databaseName.value).toBe('new')
    expect(catalog.loading.value).toBe(false)
  })

  it('retains cached metadata when discovery fails', async () => {
    api.listInstanceDatabases.mockResolvedValue([catalogRow('eb', true)])
    api.refreshInstanceDatabases.mockRejectedValue(new Error('connection refused'))
    const { catalog } = setup()
    await catalog.ensure()
    await expect(catalog.ensure(true)).rejects.toThrow('connection refused')
    expect(catalog.databaseName.value).toBe('eb')
    expect(catalog.databases.value).toHaveLength(1)
    expect(catalog.loading.value).toBe(false)
  })

  it('preserves a target restored from a URL, including quoted identifier characters', async () => {
    const name = 'Sales-开发 " '
    api.listInstanceDatabases.mockResolvedValue([catalogRow('eb', true), catalogRow(name)])
    const { catalog } = setup()
    catalog.databaseName.value = name
    await catalog.ensure()
    expect(catalog.databaseName.value).toBe(name)
  })

  it('keeps URL state while the initial instance list is still loading', async () => {
    const instance: Ref<{ id: number; dbType: string } | undefined> = ref()
    const scope = effectScope()
    scopes.push(scope)
    const catalog = scope.run(() => useDatabaseCatalog(instance))!
    catalog.databaseName.value = 'event'
    instance.value = { id: 7, dbType: 'postgresql' }
    api.listInstanceDatabases.mockResolvedValue([catalogRow('eb', true), catalogRow('event')])
    await catalog.ensure()
    expect(catalog.databaseName.value).toBe('event')
  })
})
