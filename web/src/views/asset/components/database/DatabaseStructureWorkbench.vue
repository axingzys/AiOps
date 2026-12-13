<template>
  <section class="structure-workbench" :style="{ ...structureColors, '--navigation-width': navigationWidth + 'px' }" aria-label="结构浏览工作台">
    <aside class="desktop-navigation"><DatabaseObjectNavigation v-bind="navigationProps" v-on="navigationEvents" /></aside>
    <div class="navigation-resizer" role="separator" tabindex="0" aria-label="调整对象导航宽度" aria-orientation="vertical" :aria-valuenow="navigationWidth" :aria-valuemin="224" :aria-valuemax="360" @keydown="resizeWithKeyboard" @pointerdown="startResize" />
    <div class="structure-workspace">
      <div class="workspace-path">
        <el-button class="open-navigation" :icon="Menu" @click="navigationOpen = true">对象导航</el-button>
        <span class="breadcrumb" :title="breadcrumb">{{ breadcrumb }}</span>
        <el-tag size="small" :type="live ? 'success' : 'info'">{{ live ? '实时目录' : '结构快照' }}</el-tag>
        <el-button :icon="Refresh" link :loading="loading || schemaLoading" aria-label="刷新当前对象目录" @click="refresh" />
      </div>
      <div class="workspace-views" role="tablist" aria-label="工作区视图">
        <button type="button" role="tab" :aria-selected="view === 'list'" @click="showList">对象列表</button>
        <button v-if="selected || missingObject" type="button" role="tab" :aria-selected="view === 'detail'" @click="showDetail">{{ selected?.name || initialLocation?.name || '对象详情' }}</button>
      </div>
      <div class="workspace-body">
        <el-empty v-if="!canBrowse" description="当前数据库不可访问，请在对象导航中选择有查看权限的数据库。" />
        <el-empty v-else-if="dbType === 'postgresql' && !databaseName" description="请在对象导航中选择数据库" />
        <div v-else-if="error" class="workbench-message"><el-alert :title="error" type="error" :closable="false" show-icon /><el-button @click="refresh">重新加载</el-button></div>
        <div v-else-if="unsupported" class="workbench-message"><el-empty :description="unsupportedText"><el-button type="primary" @click="emit('update:mode', 'live')">切换实时目录</el-button></el-empty></div>
        <template v-else-if="view === 'list'">
          <div class="object-list-toolbar">
            <strong>{{ dbType === 'redis' ? 'Keys' : groupLabel }}</strong>
            <el-input v-model="search" clearable :prefix-icon="Search" placeholder="搜索当前分类中的对象" aria-label="搜索当前分类中的对象" @input="searchObjects" />
            <span v-if="snapshotTotal !== undefined" class="object-count">{{ snapshotTotal }} 个对象</span>
          </div>
          <el-table class="structure-data-table object-list" :data="objects" row-key="key" height="100%" v-loading="loading || schemaLoading" highlight-current-row :current-row-key="selected?.key" @row-click="row => openObject(row)" @row-contextmenu="contextmenu">
            <el-table-column label="名称" min-width="230" show-overflow-tooltip><template #default="{ row }"><el-button link type="primary" class="object-name" @click.stop="openObject(row)">{{ row.name }}<span v-if="row.group === 'functions'">({{ row.signature }})</span></el-button></template></el-table-column>
            <el-table-column label="类型" width="108"><template #default="{ row }">{{ objectKindLabel(row.kind) }}</template></el-table-column>
            <el-table-column v-if="live" prop="owner" label="所有者" min-width="130" show-overflow-tooltip />
            <template v-else-if="dbType !== 'redis'">
              <el-table-column v-if="['mysql', 'mariadb'].includes(dbType)" label="引擎" width="100"><template #default="{ row }">{{ row.raw.engine || '—' }}</template></el-table-column>
              <el-table-column label="行数估算" min-width="100" align="right"><template #default="{ row }">{{ row.raw.rowCount == null ? '—' : Number(row.raw.rowCount).toLocaleString() }}</template></el-table-column>
              <el-table-column label="容量" min-width="110" align="right"><template #default="{ row }">{{ formatStructureBytes(row.raw.dataSizeBytes == null && row.raw.indexSizeBytes == null ? undefined : Number(row.raw.dataSizeBytes || 0) + Number(row.raw.indexSizeBytes || 0)) }}</template></el-table-column>
            </template>
            <el-table-column prop="description" label="注释" min-width="180" show-overflow-tooltip />
            <el-table-column label="操作" width="90" fixed="right"><template #default="{ row }"><el-button v-if="canQuery && dbType !== 'redis' && ['tables', 'views'].includes(row.group)" link type="primary" @click.stop="query(row)">查询</el-button><el-button v-else link @click.stop="openObject(row)">详情</el-button></template></el-table-column>
            <template #empty><el-empty :image-size="64" :description="loading || schemaLoading ? '正在读取对象…' : search ? '未找到匹配的对象' : !schemaName ? (live ? '当前库没有可见的 Schema' : '暂无结构快照，请先同步本库') : '当前分类暂无对象'" /></template>
          </el-table>
          <div class="object-pagination">
            <span>{{ live ? '按需读取目录' : '来自已同步的元数据' }}</span>
            <span>第 {{ Math.floor(offset / pageSize) + 1 }} 页</span>
            <el-button size="small" :disabled="offset === 0 || loading" @click="page(-1)">上一页</el-button>
            <el-button size="small" :disabled="!hasMore || loading" @click="page(1)">下一页</el-button>
          </div>
        </template>
        <el-empty v-else-if="missingObject" :description="missingObject"><el-button @click="showList">返回对象列表</el-button><el-button type="primary" @click="emit('update:mode', live ? 'snapshot' : 'live')">{{ live ? '查看结构快照' : '切换实时目录' }}</el-button></el-empty>
        <DatabaseObjectDetails v-else-if="selected" :object="selected" :mode="live ? 'live' : 'snapshot'" :db-type="dbType" :panel="panel" :panels="panels" :columns="columns" :indexes="indexes" :properties="properties" :definition="definition" :loading="detailLoading" :definition-loading="definitionLoading" :error="detailError" :sync-time="syncTime" :can-query="canQuery" :can-export="canExport" :exporting="exporting" @panel="selectPanel" @query="query(selected)" @export="emit('export')" @retry="openObject(selected, true)" @snapshot="emit('update:mode', 'snapshot')"><template #relations><slot name="relations" /></template></DatabaseObjectDetails>
      </div>
      <div class="workspace-footer"><span>{{ live ? '实时读取 · 按当前账号权限显示' : '快照同步：' + formatStructureTime(syncTime) }}</span><span v-if="schemaName">{{ schemaName }} · {{ groupLabel }}</span></div>
    </div>
    <el-drawer :style="structureColors" v-model="navigationOpen" title="对象导航" direction="ltr" size="min(340px, 92vw)" append-to-body class="structure-navigation-drawer"><DatabaseObjectNavigation v-bind="navigationProps" v-on="navigationEvents" /></el-drawer>
  </section>
</template>
<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { Menu, Refresh, Search } from '@element-plus/icons-vue'
import type { DatabaseCatalogResult } from '@/api/database'
import DatabaseObjectNavigation from './DatabaseObjectNavigation.vue'
import DatabaseObjectDetails from './DatabaseObjectDetails.vue'
import { useStructureBrowser, type StructureSelection } from './useStructureBrowser'
import { structureColors, formatStructureBytes, formatStructureTime, objectGroups, objectKindLabel, previewStructureSQL, type StructureLocation, type StructureMode, type StructureObject, type ObjectGroup } from './structureBrowserModel'

const props = defineProps<{
  instanceId: number; instanceName: string; dbType: string; databaseName: string; mode: StructureMode
  databases: DatabaseCatalogResult[]; catalogLoading?: boolean; canBrowse: boolean; canQuery: boolean; canExport: boolean
  exporting?: boolean; syncTime?: string; initialLocation?: StructureLocation
}>()
const emit = defineEmits<{
  selection: [value: StructureSelection]
  'update:databaseName': [value: string]
  'update:mode': [value: StructureMode]
  'refresh-databases': []
  query: [value: { instanceId: number; databaseName: string; schemaName: string; sql: string }]
  export: []
  relations: []
  contextmenu: [object: StructureObject, event: MouseEvent]
}>()
const browser = useStructureBrowser(() => ({ instanceId: props.instanceId, databaseName: props.databaseName, dbType: props.dbType, mode: props.mode, canBrowse: props.canBrowse }), () => props.initialLocation, selection => emit('selection', selection))
const { live, schemas, schemaName, schemaSearch, schemaHasMore, schemaLoading, showSystem, kind, search, objects, loading, offset, hasMore, snapshotTotal, pageSize, selected, view, panel, panels, detailLoading, definitionLoading, columns, indexes, properties, definition, error, detailError, missingObject, unsupported, unsupportedText, loadSchemas, searchSchemas, selectGroup, openObject, showList, showDetail, selectPanel, searchObjects, page, refresh, reveal } = browser
const navigationOpen = ref(false), navigationWidth = ref(260)
const groupLabel = computed(() => objectGroups.find(group => group.value === kind.value)?.label || '对象')
const breadcrumb = computed(() => [props.instanceName, props.databaseName, schemaName.value, view.value === 'detail' ? selected.value?.name : ''].filter(Boolean).join(' / '))
const navigationProps = computed(() => ({ instanceId: props.instanceId, dbType: props.dbType, databaseName: props.databaseName, mode: props.mode, databases: props.databases, catalogLoading: props.catalogLoading, schemas: schemas.value, schemaName: schemaName.value, schemaSearch: schemaSearch.value, schemaLoading: schemaLoading.value, schemaHasMore: schemaHasMore.value, showSystem: showSystem.value, objects: objects.value, group: kind.value, selectedKey: view.value === 'detail' ? selected.value?.key : undefined }))
const navigationEvents = {
  database: (name: string) => emit('update:databaseName', name),
  group: (schema: string, group: ObjectGroup) => { void selectGroup(schema, group); navigationOpen.value = false },
  object: (object: StructureObject) => { void openObject(object); navigationOpen.value = false },
  'search-schemas': (value: string) => { schemaSearch.value = value; searchSchemas() },
  'more-schemas': () => loadSchemas(true),
  'show-system': (value: boolean) => browser.setShowSystem(value),
  'refresh-databases': () => emit('refresh-databases'),
  resize: () => { navigationWidth.value = navigationWidth.value < 320 ? 320 : 260 },
}
function query(object: StructureObject) {
  if (!props.canQuery || props.dbType === 'redis' || !['tables', 'views'].includes(object.group)) return
  emit('query', { instanceId: props.instanceId, databaseName: props.databaseName, schemaName: object.schemaName, sql: previewStructureSQL(props.dbType, object) })
}
function contextmenu(object: StructureObject, _column: unknown, event: MouseEvent) {
  if (live.value) return
  event.preventDefault(); void openObject(object); emit('contextmenu', object, event)
}
watch([selected, panel, view, detailLoading], () => {
  if (selected.value && panel.value === 'relations' && view.value === 'detail' && !detailLoading.value) emit('relations')
})
const clampWidth = (value: number) => Math.min(360, Math.max(224, value))
function resizeWithKeyboard(event: KeyboardEvent) {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  event.preventDefault()
  navigationWidth.value = event.key === 'Home' ? 224 : event.key === 'End' ? 360 : clampWidth(navigationWidth.value + (event.key === 'ArrowLeft' ? -16 : 16))
}
let stopResize = () => {}
function startResize(event: PointerEvent) {
  if (event.button !== 0) return
  event.preventDefault(); stopResize()
  const initial = navigationWidth.value, start = event.clientX
  const move = (next: PointerEvent) => { navigationWidth.value = clampWidth(initial + next.clientX - start) }
  stopResize = () => { window.removeEventListener('pointermove', move); window.removeEventListener('pointerup', stopResize); window.removeEventListener('pointercancel', stopResize) }
  window.addEventListener('pointermove', move); window.addEventListener('pointerup', stopResize); window.addEventListener('pointercancel', stopResize)
}
onBeforeUnmount(() => stopResize())
defineExpose({ refresh, reveal })
</script>
<style scoped>
.structure-workbench { display: grid; grid-template-columns: var(--navigation-width) 5px minmax(0, 1fr); height: clamp(480px, calc(100dvh - 380px), 960px); min-width: 0; border: 1px solid var(--el-border-color-light); border-radius: 8px; overflow: hidden; background: var(--el-bg-color); }
.desktop-navigation { min-height: 0; background: var(--el-fill-color-extra-light); }
.navigation-resizer { cursor: col-resize; background: var(--el-border-color-lighter); touch-action: none; }
.navigation-resizer:hover, .navigation-resizer:focus-visible { background: var(--el-color-primary); outline: 2px solid var(--el-color-primary); outline-offset: -2px; }
.structure-workspace { display: flex; flex-direction: column; min-width: 0; min-height: 0; }
.workspace-path { display: flex; align-items: center; gap: 10px; min-height: 44px; padding: 6px 16px; border-bottom: 1px solid var(--el-border-color-lighter); }
.breadcrumb { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 12px; color: var(--el-text-color-regular); }
.workspace-views { display: flex; gap: 8px; padding: 0 16px; border-bottom: 1px solid var(--el-border-color-light); overflow-x: auto; flex-shrink: 0; }
.workspace-views button { min-height: 38px; padding: 0 10px; border: none; border-bottom: 2px solid transparent; background: transparent; color: var(--el-text-color-regular); font: inherit; font-size: 13px; cursor: pointer; white-space: nowrap; }
.workspace-views button[aria-selected='true'] { color: var(--el-color-primary); border-bottom-color: var(--el-color-primary); font-weight: 600; }
.workspace-views button:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: -3px; }
.workspace-body { flex: 1; display: flex; flex-direction: column; min-height: 0; min-width: 0; padding: 16px 16px 0; overflow: hidden; }
.object-list-toolbar { display: flex; align-items: center; gap: 16px; margin-bottom: 12px; min-width: 0; flex-wrap: wrap; font-size: 14px; }
.object-list-toolbar .el-input { flex: 1; min-width: 140px; max-width: 340px; }
.object-count { margin-left: auto; font-size: 12px; color: var(--el-text-color-regular); }
.object-list { flex: 1; min-height: 0; }
.object-name { font: 13px ui-monospace, SFMono-Regular, Consolas, monospace; max-width: 100%; }
.object-name :deep(span) { overflow: hidden; text-overflow: ellipsis; }
.object-pagination { display: flex; align-items: center; justify-content: flex-end; gap: 8px; min-height: 44px; font-size: 12px; color: var(--el-text-color-regular); flex-wrap: wrap; }
.object-pagination > span:first-child { margin-right: auto; }
.workspace-footer { display: flex; justify-content: space-between; gap: 8px; padding: 8px 16px; border-top: 1px solid var(--el-border-color-lighter); font-size: 12px; color: var(--el-text-color-regular); flex-wrap: wrap; }
.workbench-message { padding: 20px 0; display: grid; justify-items: start; gap: 16px; }
.open-navigation { display: none; }
:deep(.structure-data-table .el-table__row) { height: 36px; }
:deep(.structure-data-table .el-table__cell) { padding: 6px 0; }
:deep(.structure-data-table .cell) { line-height: 23px; font-size: 13px; white-space: nowrap; }
:deep(.structure-data-table .el-table__header .cell) { color: var(--el-text-color-regular); font-weight: 600; }
:deep(.structure-data-table .el-table__header th) { background: var(--el-fill-color-light); }
:deep(.structure-data-table .el-table__body tr) { cursor: pointer; }
:deep(.object-details .el-table__body tr) { cursor: default; }
@media (max-width: 1100px) { .structure-workbench { grid-template-columns: minmax(0, 1fr); } .desktop-navigation, .navigation-resizer { display: none; } .open-navigation { display: inline-flex; } }
@media (max-width: 600px) { .structure-workbench { height: 600px; } .workspace-path { padding: 8px; flex-wrap: wrap; } .workspace-body { padding: 12px 8px 0; } .workspace-views { padding: 0 8px; } .workspace-footer { padding: 8px; } .object-pagination > span:first-child { display: none; } .workspace-path .el-tag { display: none; } }
</style>
