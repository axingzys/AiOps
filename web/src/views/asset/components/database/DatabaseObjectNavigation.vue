<template>
  <nav class="object-navigation" aria-label="数据库对象导航">
    <div class="navigation-title">
      <strong>{{ dbType === 'redis' ? '逻辑 DB' : '对象导航' }}</strong>
      <el-button class="navigation-width-toggle" link aria-label="切换导航宽度" title="切换导航宽度，也可拖动分隔线" @click="emit('resize')"><el-icon><ScaleToOriginal /></el-icon></el-button>
      <el-button v-if="dbType === 'postgresql'" link :loading="catalogLoading" aria-label="刷新数据库列表" @click="emit('refresh-databases')"><el-icon><Refresh /></el-icon></el-button>
    </div>
    <el-input :model-value="schemaSearch" clearable placeholder="筛选当前库 Schema" aria-label="筛选当前库 Schema" :prefix-icon="Search" @update:model-value="emit('search-schemas', String($event))" />
    <el-tree
      ref="tree" class="object-tree" :data="nodes" node-key="id" highlight-current
      :expand-on-click-node="false" :default-expanded-keys="expandedKeys"
      :props="{ label: 'label', children: 'children', disabled: 'disabled' }"
      :current-node-key="currentKey" :aria-busy="schemaLoading"
      @node-click="select" @node-expand="expand" @keydown="activateWithKeyboard"
    >
      <template #default="{ data }">
        <el-tooltip :content="data.reason || data.label" placement="right" :show-after="400">
          <span class="navigation-node" :class="{ unavailable: data.disabled }" :aria-disabled="data.disabled || undefined">
            <el-icon><component :is="data.kind === 'database' ? Coin : data.kind === 'schema' ? FolderOpened : data.kind === 'object' ? Grid : Folder" /></el-icon>
            <span class="node-label">{{ data.label }}</span>
            <span v-if="data.status" class="node-status">{{ data.status }}</span>
          </span>
        </el-tooltip>
      </template>
    </el-tree>
    <el-button v-if="schemaHasMore" link type="primary" :loading="schemaLoading" @click="emit('more-schemas')">加载更多 Schema</el-button>
    <span v-if="schemaLoading" class="navigation-hint">正在读取目录…</span>
    <div v-if="dbType === 'postgresql'" class="navigation-options">
      <el-checkbox v-model="showTemplates">显示模板库</el-checkbox>
      <el-checkbox v-if="mode === 'live'" :model-value="showSystem" @update:model-value="emit('show-system', Boolean($event))">显示系统 Schema</el-checkbox>
    </div>
  </nav>
</template>
<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { Coin, Folder, FolderOpened, Grid, Refresh, ScaleToOriginal, Search } from '@element-plus/icons-vue'
import type { DatabaseCatalogResult } from '@/api/database'
import { objectGroups, type ObjectGroup, type StructureObject } from './structureBrowserModel'

const props = defineProps<{
  instanceId: number; dbType: string; databaseName: string; mode: string
  databases: DatabaseCatalogResult[]; catalogLoading?: boolean
  schemas: { name: string; tableCount?: number }[]; schemaName: string
  schemaSearch: string; schemaLoading: boolean; schemaHasMore: boolean; showSystem: boolean
  objects: StructureObject[]; group: ObjectGroup; selectedKey?: string
}>()
const emit = defineEmits<{
  database: [name: string]
  group: [schema: string, kind: ObjectGroup]
  object: [object: StructureObject]
  'search-schemas': [text: string]
  'more-schemas': []
  'show-system': [value: boolean]
  'refresh-databases': []
  resize: []
}>()
type Node = { id: string; label: string; kind: string; schema?: string; group?: ObjectGroup; object?: StructureObject; database?: string; disabled?: boolean; reason?: string; status?: string; children?: Node[] }
const tree = ref<any>(), showTemplates = ref(false)
const key = (...parts: unknown[]) => JSON.stringify([props.instanceId, props.databaseName, ...parts])
const databaseKey = (name: string) => JSON.stringify([props.instanceId, 'database', name])
const currentKey = computed(() => props.selectedKey ? key('object', props.selectedKey) : key('group', props.schemaName, props.group))
const expandedKeys = computed(() => [databaseKey(props.databaseName), key('schema', props.schemaName), key('group', props.schemaName, props.group)])
const groups = computed(() => props.dbType === 'redis' ? [{ value: 'tables' as ObjectGroup, label: 'Keys' }] : objectGroups.filter(item => props.dbType === 'postgresql' || ['tables', 'views'].includes(item.value)))
const nodes = computed<Node[]>(() => {
  const schemaNodes = props.schemas.map(schema => ({
    id: key('schema', schema.name), label: schema.name, kind: 'schema', schema: schema.name,
    children: groups.value.map(group => ({
      id: key('group', schema.name, group.value), label: group.label, kind: 'group', schema: schema.name, group: group.value,
      status: props.mode !== 'live' && !['tables', 'views'].includes(group.value) ? '仅实时' : '',
      children: schema.name === props.schemaName && group.value === props.group ? props.objects.map(object => ({
        id: key('object', object.key), label: object.name + (object.group === 'functions' ? '(' + object.signature + ')' : ''), kind: 'object', object,
      })) : [],
    })),
  }))
  if (props.dbType !== 'postgresql') return schemaNodes
  return props.databases.filter(db => !db.isTemplate || showTemplates.value || db.databaseName === props.databaseName).map(db => {
    const reason = !db.allowsConnections ? '数据库不允许连接' : !db.hasConnectPrivilege ? '账号缺少 CONNECT 权限' : !(db.permissions & 1) ? '无数据库查看权限' : ''
    return {
      id: databaseKey(db.databaseName), label: db.databaseName, database: db.databaseName,
      kind: 'database', disabled: !!reason, reason,
      status: reason ? '不可访问' : db.syncStatus === 'failed' ? '同步失败' : '',
      children: db.databaseName === props.databaseName ? schemaNodes : undefined,
    }
  })
})
function select(node: Node) {
  if (node.disabled) return
  if (node.kind === 'database') { if (node.database !== props.databaseName) emit('database', node.database!); return }
  if (node.kind === 'object') { emit('object', node.object!); return }
  emit('group', node.schema!, node.group || 'tables')
}
function expand(node: Node) {
  if (node.kind === 'schema' && node.schema !== props.schemaName) select(node)
  else if (node.kind === 'group' && (node.schema !== props.schemaName || node.group !== props.group)) select(node)
}
function activateWithKeyboard(event: KeyboardEvent) {
  const item = (event.target as HTMLElement)?.closest<HTMLElement>('[role="treeitem"]')
  if (!item || !['Enter', ' ', 'ArrowLeft', 'ArrowRight'].includes(event.key)) return
  event.preventDefault(); event.stopImmediatePropagation()
  const node = tree.value?.getNode(item.dataset.key)
  if (!node || node.data.disabled) return
  if (event.key === 'ArrowRight') { node.expand(); expand(node.data) }
  else if (event.key === 'ArrowLeft') { if (node.expanded) node.collapse(); else item.parentElement?.closest<HTMLElement>('[role="treeitem"]')?.focus() }
  else select(node.data)
}
watch(() => [nodes.value, currentKey.value], async () => {
  await nextTick()
  tree.value?.setCurrentKey(currentKey.value, false)
  for (const id of expandedKeys.value) tree.value?.getNode(id)?.expand()
  await nextTick()
  // Element Plus initializes the tree tab stop only at mount; directories arrive later.
  const root = tree.value?.$el as HTMLElement | undefined
  root?.querySelectorAll('[role="treeitem"][tabindex="0"]').forEach(item => item.setAttribute('tabindex', '-1'))
  const current = root?.querySelector('.is-current[role="treeitem"]') || root?.querySelector('.is-focusable[role="treeitem"]')
  current?.setAttribute('tabindex', '0')
}, { flush: 'post' })
</script>
<style scoped>
.object-navigation { min-width: 0; height: 100%; display: flex; flex-direction: column; padding: 12px; gap: 10px; background: var(--el-fill-color-extra-light); }
.navigation-title { display: flex; align-items: center; justify-content: space-between; min-height: 30px; font-size: 14px; }
.navigation-width-toggle { margin-left: auto; }
.navigation-title .el-button { min-width: 24px; min-height: 24px; }
@media (max-width: 1100px) { .navigation-width-toggle { display: none; } }
.object-tree { flex: 1; min-height: 160px; overflow: auto; background: transparent; --el-tree-node-hover-bg-color: var(--el-color-primary-light-9); }
.object-tree :deep(.el-tree-node__content) { height: 36px; border-radius: 4px; padding-right: 5px; }
.object-tree :deep(.el-tree-node.is-current > .el-tree-node__content) { background: var(--el-color-primary-light-9); color: var(--el-color-primary); font-weight: 600; }
.navigation-node { display: flex; align-items: center; gap: 7px; min-width: 0; width: 100%; font-size: 13px; }
.node-label { flex: 1; min-width: 0; text-overflow: ellipsis; overflow: hidden; white-space: nowrap; }
.node-status { font-size: 12px; color: var(--el-text-color-secondary); }
.unavailable { color: var(--el-text-color-secondary); cursor: not-allowed; }
.navigation-options { border-top: 1px solid var(--el-border-color-lighter); display: flex; flex-direction: column; padding-top: 8px; gap: 2px; }
.navigation-hint { color: var(--el-text-color-secondary); font-size: 12px; }
</style>
