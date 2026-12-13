import { ref, watch, type Ref } from 'vue'
import { listInstanceDatabases, refreshInstanceDatabases, type DatabaseCatalogResult } from '@/api/database'

type Instance = { id: number; dbType: string; defaultDatabase?: string; credentialId?: number; showAllDatabases?: boolean; showTemplateDatabases?: boolean; showUnavailableDatabases?: boolean }

export function useDatabaseCatalog(instance: Readonly<Ref<Instance | undefined>>) {
  const databases = ref<DatabaseCatalogResult[]>([])
  const databaseName = ref('')
  const loading = ref(false)
  let generation = 0
  let loaded = false
  let pending: Promise<void> | undefined

  watch(() => instance.value ? JSON.stringify([instance.value.id, instance.value.dbType, instance.value.defaultDatabase, instance.value.credentialId, instance.value.showAllDatabases, instance.value.showTemplateDatabases, instance.value.showUnavailableDatabases]) : undefined, (_key, previousKey) => {
    // Route state can arrive before the asynchronous instance list.
    const restoredName = previousKey === undefined ? databaseName.value : ''
    generation++
    databases.value = []
    databaseName.value = restoredName
    loaded = false
    pending = undefined
    loading.value = false
  }, { flush: 'sync' })

  async function ensure(refresh = false, reload = false): Promise<void> {
    const source = instance.value
    if (!source || source.dbType !== 'postgresql') return
    if (pending) return pending
    if (loaded && !refresh && !reload) return
    const version = generation
    loading.value = true
    pending = (async () => {
      try {
        const rows = await (refresh ? refreshInstanceDatabases(source.id) : listInstanceDatabases(source.id))
        if (generation !== version) return
        databases.value = rows
        if (databaseName.value) {
          // Keep an unavailable explicit target visibly unselected; never silently
          // redirect the next execution to the initial database.
          if (!rows.some(row => row.databaseName === databaseName.value)) databaseName.value = ''
        } else if (!loaded) {
          const available = rows.filter(row => row.allowsConnections && row.hasConnectPrivilege)
          databaseName.value = (available.find(row => row.isInitial) || available[0])?.databaseName || ''
        }
        loaded = true
      } finally {
        if (generation === version) { loading.value = false; pending = undefined }
      }
    })()
    return pending
  }

  return { databases, databaseName, loading, ensure }
}
