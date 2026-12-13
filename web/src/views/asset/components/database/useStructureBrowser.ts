import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { getDatabaseTableDDL, listDatabaseColumns, listDatabaseIndexes, listDatabaseSchemas, listDatabaseTables } from '@/api/database'
import { browsePostgreSQL, getPostgreSQLObject } from '@/api/databaseWorkbench'
import {
  normalizeColumns, normalizeIndexes, normalizeObject, objectGroups,
  type DetailPanel, type ObjectGroup, type StructureColumn, type StructureIndex,
  type StructureLocation, type StructureMode, type StructureObject,
} from './structureBrowserModel'

interface BrowserSource {
  instanceId: number
  databaseName: string
  dbType: string
  mode: StructureMode
  canBrowse: boolean
}
export interface StructureSelection extends StructureLocation {
  object?: StructureObject
  mode: StructureMode
}
export function useStructureBrowser(
  source: () => BrowserSource,
  initialLocation: () => StructureLocation | undefined,
  onSelection: (selection: StructureSelection) => void,
) {
  const schemas = ref<{ name: string; tableCount?: number }[]>([])
  const schemaSearch = ref(''), schemaHasMore = ref(false), schemaLoading = ref(false)
  const schemaName = ref(''), kind = ref<ObjectGroup>('tables'), search = ref('')
  const showSystem = ref(false), objects = ref<StructureObject[]>([]), loading = ref(false)
  const offset = ref(0), hasMore = ref(false), snapshotTotal = ref<number>()
  const selected = ref<StructureObject>(), view = ref<'list' | 'detail'>('list')
  const panel = ref<DetailPanel>('columns'), detailLoading = ref(false), definitionLoading = ref(false)
  const columns = ref<StructureColumn[]>([]), indexes = ref<StructureIndex[]>([])
  const properties = ref<{ name: string; value: string }[]>([]), definition = ref('')
  const error = ref(''), detailError = ref(''), missingObject = ref('')
  const pageSize = 100
  let generation = 0, schemaVersion = 0, listVersion = 0, detailVersion = 0, definitionVersion = 0, revealVersion = 0
  let schemaOffset = 0, snapshotRows: StructureObject[] = [], snapshotSchema = ''
  let requested: StructureLocation | undefined
  let ready: Promise<void> = Promise.resolve()
  let searchTimer: ReturnType<typeof setTimeout> | undefined
  let schemaTimer: ReturnType<typeof setTimeout> | undefined
  let disposed = false
  const live = computed(() => source().dbType === 'postgresql' && source().mode === 'live')
  const unsupported = computed(() => !live.value && !['tables', 'views'].includes(kind.value))
  const unsupportedText = computed(() => '结构快照未保存' + (objectGroups.find(item => item.value === kind.value)?.label || '该类型') + '，请切换实时目录查看。')
  const relational = computed(() => selected.value && ['tables', 'views'].includes(selected.value.group) && source().dbType !== 'redis')
  const panels = computed<DetailPanel[]>(() => {
    if (!selected.value) return ['columns']
    if (source().dbType === 'redis') return ['columns']
    if (!relational.value) return selected.value.group === 'functions' ? ['definition', 'properties'] : ['properties']
    return live.value ? ['columns', 'indexes', 'definition'] : ['columns', 'indexes', 'definition', 'relations']
  })
  const location = (): StructureLocation => ({
    schemaName: schemaName.value, kind: kind.value,
    name: selected.value?.name || requested?.name,
    oid: selected.value?.oid || requested?.oid || undefined,
  })
  function publish() { onSelection({ ...location(), object: selected.value, mode: live.value ? 'live' : 'snapshot' }) }
  function clearDetail() {
    detailVersion++; definitionVersion++
    selected.value = undefined; columns.value = []; indexes.value = []; properties.value = []
    definition.value = ''; detailError.value = ''; missingObject.value = ''
    detailLoading.value = false; definitionLoading.value = false
  }
  function valid(version: number) { return !disposed && version === generation }
  function params() { return { databaseName: source().databaseName || undefined, schemaName: schemaName.value || undefined } }

  async function loadSchemas(append = false) {
    const context = generation, version = ++schemaVersion, target = { ...source() }
    if (!target.canBrowse || (target.dbType === 'postgresql' && !target.databaseName)) return
    schemaLoading.value = true
    if (!append) schemaOffset = 0
    try {
      let rows: { name: string; tableCount?: number }[]
      if (live.value) {
        const result = await browsePostgreSQL(target.instanceId, {
          databaseName: target.databaseName, kind: 'schemas', search: schemaSearch.value,
          showSystem: showSystem.value, offset: schemaOffset, limit: pageSize,
        })
        if (!valid(context) || version !== schemaVersion) return
        rows = result.items.map(item => ({ name: item.name }))
        schemaHasMore.value = result.hasMore
        schemaOffset += result.items.length
      } else {
        const result: any = await listDatabaseSchemas(target.instanceId, target.databaseName || undefined)
        if (!valid(context) || version !== schemaVersion) return
        rows = (Array.isArray(result) ? result : []).map(item => ({ name: item.schemaName, tableCount: item.tableCount }))
          .filter(item => item.name.toLowerCase().includes(schemaSearch.value.toLowerCase()))
        schemaHasMore.value = false
      }
      schemas.value = append ? [...schemas.value, ...rows.filter(item => !schemas.value.some(old => old.name === item.name))] : rows
    } catch (reason: any) {
      if (valid(context) && version === schemaVersion) error.value = reason?.message || 'Schema 加载失败，请重试'
    } finally {
      if (valid(context) && version === schemaVersion) schemaLoading.value = false
    }
  }
  async function loadObjects() {
    const context = generation, version = ++listVersion, target = { ...source() }
    if (!target.canBrowse || !schemaName.value || unsupported.value) {
      objects.value = []; hasMore.value = false; snapshotTotal.value = undefined; loading.value = false
      return
    }
    loading.value = true; error.value = ''
    const schema = schemaName.value, group = kind.value, text = search.value, start = offset.value
    try {
      if (live.value) {
        const result = await browsePostgreSQL(target.instanceId, {
          databaseName: target.databaseName, schemaName: schema, kind: group,
          search: text, offset: start, limit: pageSize, showSystem: showSystem.value,
        })
        if (!valid(context) || version !== listVersion) return
        objects.value = result.items.map(item => normalizeObject(item, true, target.dbType))
        hasMore.value = result.hasMore; snapshotTotal.value = undefined
      } else {
        if (snapshotSchema !== schema) {
          const result: any = await listDatabaseTables(target.instanceId, { databaseName: target.databaseName || undefined, schemaName: schema })
          if (!valid(context) || version !== listVersion) return
          snapshotRows = (Array.isArray(result) ? result : []).map(item => normalizeObject(item, false, target.dbType))
          snapshotSchema = schema
        }
        const matches = snapshotRows.filter(item => item.group === group && item.name.toLowerCase().includes(text.toLowerCase()))
        objects.value = matches.slice(start, start + pageSize)
        snapshotTotal.value = matches.length; hasMore.value = start + pageSize < matches.length
      }
    } catch (reason: any) {
      if (valid(context) && version === listVersion) { objects.value = []; hasMore.value = false; error.value = reason?.message || '对象列表加载失败，请重试' }
    } finally {
      if (valid(context) && version === listVersion) loading.value = false
    }
  }
  async function openObject(object: StructureObject, preservePanel = false) {
    clearDetail()
    const context = generation, version = ++detailVersion, target = { ...source() }, isLive = live.value
    selected.value = object; schemaName.value = object.schemaName; kind.value = object.group
    requested = { schemaName: object.schemaName, name: object.name, kind: object.group, oid: object.oid || undefined }
    view.value = 'detail'; detailLoading.value = true
    if (!preservePanel || !panels.value.includes(panel.value)) panel.value = panels.value[0] || 'columns'
    publish()
    try {
      if (isLive) {
        const result = await getPostgreSQLObject(target.instanceId, {
          databaseName: target.databaseName, schemaName: object.schemaName, kind: object.group,
          oid: object.oid, showSystem: showSystem.value,
        })
        if (!valid(context) || version !== detailVersion) return
        columns.value = normalizeColumns(result.columns || [], true, target.dbType)
        indexes.value = normalizeIndexes(result.indexes || [], true)
        definition.value = result.definition || ''
        const labels: Record<string, string> = { data_type: '数据类型', start_value: '起始值', minimum_value: '最小值', maximum_value: '最大值', increment: '步长', cycle_option: '循环', version: '版本', relocatable: '允许迁移' }
        properties.value = [{ name: '所有者', value: result.object.owner || '—' }, ...Object.entries(result.properties?.[0] || {}).map(([name, value]) => ({ name: labels[name] || name, value: String(value) }))]
      } else {
        const request = { databaseName: target.databaseName || undefined, schemaName: object.schemaName, tableName: object.name }
        const [fieldRows, indexRows]: any[] = await Promise.all([
          listDatabaseColumns(target.instanceId, request),
          target.dbType === 'redis' ? Promise.resolve([]) : listDatabaseIndexes(target.instanceId, request),
        ])
        if (!valid(context) || version !== detailVersion) return
        columns.value = normalizeColumns(Array.isArray(fieldRows) ? fieldRows : [], false, target.dbType)
        indexes.value = normalizeIndexes(Array.isArray(indexRows) ? indexRows : [], false)
      }
      if (panel.value === 'definition') await loadDefinition()
    } catch (reason: any) {
      if (valid(context) && version === detailVersion) detailError.value = reason?.message || '对象详情加载失败'
    } finally {
      if (valid(context) && version === detailVersion) detailLoading.value = false
    }
  }
  async function loadDefinition() {
    if (live.value || !selected.value || definition.value || source().dbType === 'redis') return
    const context = generation, version = ++definitionVersion, target = { ...source() }, object = selected.value
    definitionLoading.value = true; detailError.value = ''
    try {
      const result: any = await getDatabaseTableDDL(target.instanceId, { databaseName: target.databaseName || undefined, schemaName: object.schemaName, tableName: object.name })
      if (valid(context) && version === definitionVersion && selected.value?.key === object.key) definition.value = result.ddl || ''
    } catch (reason: any) {
      if (valid(context) && version === definitionVersion) detailError.value = reason?.message || 'DDL 加载失败，请重试'
    } finally {
      if (valid(context) && version === definitionVersion) definitionLoading.value = false
    }
  }
  async function resolveObject(target: StructureLocation) {
    if (!target.name || unsupported.value) return
    const context = generation, version = listVersion
    let matches = objects.value.filter(item => item.name === target.name && item.schemaName === target.schemaName && (!target.oid || item.oid === target.oid || !live.value))
    if (!matches.length && live.value) {
      try {
        const result = await browsePostgreSQL(source().instanceId, {
          databaseName: source().databaseName, schemaName: target.schemaName,
          kind: target.kind || kind.value, search: target.name, oid: target.oid,
          showSystem: showSystem.value, limit: pageSize,
        })
        if (!valid(context) || version !== listVersion) return
        matches = result.items.filter(item => item.name === target.name && item.schemaName === target.schemaName && (!target.oid || item.oid === target.oid)).map(item => normalizeObject(item, true, source().dbType))
      } catch (reason: any) {
        if (valid(context) && version === listVersion) error.value = reason?.message || '无法定位对象'
        return
      }
    } else if (!matches.length && !live.value) {
      matches = snapshotRows.filter(item => item.name === target.name && item.schemaName === target.schemaName && item.group === (target.kind || kind.value))
    }
    if (!valid(context) || version !== listVersion) return
    if (matches.length === 1) await openObject(matches[0]!, true)
    else {
      clearDetail(); requested = target; view.value = 'detail'
      missingObject.value = matches.length > 1 ? '存在同名重载，请在对象列表中选择具体签名。'
        : live.value ? '对象不存在或当前无权访问，请刷新目录。' : '快照中未找到该对象，请同步本库或切换实时目录。'
      publish()
    }
  }
  async function reload(reset = false) {
    const target = reset ? initialLocation() : location()
    const previousView = view.value
    generation++; schemaVersion++; listVersion++; clearTimeout(searchTimer); clearTimeout(schemaTimer)
    clearDetail(); schemas.value = []; objects.value = []; snapshotRows = []; snapshotSchema = ''
    error.value = ''; schemaHasMore.value = false; hasMore.value = false
    loading.value = false; schemaLoading.value = false; snapshotTotal.value = undefined
    requested = target?.name ? { ...target } : undefined
    schemaName.value = target?.schemaName || ''
    kind.value = target?.kind || 'tables'
    if (reset) { search.value = ''; schemaSearch.value = ''; offset.value = 0; panel.value = 'columns'; view.value = target?.name ? 'detail' : 'list' }
    if (/^(pg_|information_schema$)/.test(schemaName.value)) showSystem.value = true
    const context = generation
    if (!source().canBrowse || (source().dbType === 'postgresql' && !source().databaseName)) return
    await loadSchemas()
    if (!valid(context) || error.value) return
    if (!schemaName.value) schemaName.value = (schemas.value.find(item => item.name === 'public') || schemas.value[0])?.name || ''
    await loadObjects()
    if (!valid(context) || error.value) return
    if (target?.name) await resolveObject({ ...target, schemaName: schemaName.value })
    else publish()
    if (!reset && valid(context)) view.value = previousView
  }
  async function reveal(target: StructureLocation) {
    const context = generation, version = ++revealVersion
    await ready
    if (!valid(context) || version !== revealVersion || !source().canBrowse) return
    if (target.name && selected.value?.name === target.name && selected.value.schemaName === target.schemaName && (!target.oid || selected.value.oid === target.oid)) return
    if (!target.schemaName && !target.name) return
    await selectGroup(target.schemaName || schemaName.value, target.kind || 'tables')
    if (!valid(context) || version !== revealVersion) return
    requested = target.name ? { ...target } : undefined
    if (target.name) await resolveObject({ ...target, schemaName: schemaName.value })
  }
  async function selectGroup(schema: string, group: ObjectGroup) {
    if (schema === schemaName.value && group === kind.value) { view.value = 'list'; return }
    clearDetail(); requested = undefined; schemaName.value = schema; kind.value = group
    search.value = ''; offset.value = 0; objects.value = []; view.value = 'list'
    publish()
    await loadObjects()
  }
  function showList() { view.value = 'list' }
  function showDetail() { if (selected.value || missingObject.value) view.value = 'detail' }
  function selectPanel(value: DetailPanel) { panel.value = value; if (value === 'definition') void loadDefinition() }
  function searchObjects() {
    listVersion++; clearTimeout(searchTimer)
    objects.value = []; offset.value = 0; loading.value = true
    searchTimer = setTimeout(() => { void loadObjects() }, live.value ? 300 : 0)
  }
  function searchSchemas() {
    schemaVersion++; clearTimeout(schemaTimer)
    schemaTimer = setTimeout(() => { void loadSchemas() }, 300)
  }
  async function page(direction: number) { offset.value = Math.max(0, offset.value + direction * pageSize); await loadObjects() }
  async function refresh() { ready = reload(); await ready }
  async function setShowSystem(value: boolean) {
    showSystem.value = value
    if (!value && /^(pg_|information_schema$)/.test(schemaName.value)) {
      clearDetail(); requested = undefined; schemaName.value = ''; kind.value = 'tables'
      search.value = ''; offset.value = 0; view.value = 'list'
    }
    await refresh()
  }
  // Vue updates component props one at a time. Batch this watcher so requests
  // see the new instance, database and permission together, before rendering.
  watch(() => [source().instanceId, source().databaseName, source().dbType, source().mode, source().canBrowse] as const, (next, previous) => {
    const reset = !previous || next[0] !== previous[0] || next[1] !== previous[1] || next[2] !== previous[2]
    ready = reload(reset)
  }, { immediate: true, flush: 'pre' })
  onBeforeUnmount(() => { disposed = true; generation++; clearTimeout(searchTimer); clearTimeout(schemaTimer) })
  return {
    live, schemas, schemaName, schemaSearch, schemaHasMore, schemaLoading, showSystem,
    kind, search, objects, loading, offset, hasMore, snapshotTotal, pageSize,
    selected, view, panel, panels, detailLoading, definitionLoading, columns, indexes, properties,
    definition, error, detailError, missingObject, unsupported, unsupportedText, relational,
    loadSchemas, searchSchemas, selectGroup, openObject, showList, showDetail, selectPanel,
    searchObjects, page, refresh, reveal, loadDefinition, location, setShowSystem,
  }
}
