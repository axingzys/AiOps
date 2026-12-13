<template>
  <div class="asset-group-navigation" v-loading="loading">
    <div class="asset-group-search-row">
      <el-input
        v-model="keyword"
        placeholder="搜索分组..."
        aria-label="搜索资产分组"
        clearable
        size="small"
      >
        <template #prefix><el-icon><Search /></el-icon></template>
      </el-input>
    </div>

    <div v-if="editable && !keyword.trim() && navigation.groups.length > 1" class="asset-group-drag-tip">
      拖拽分组可调整排序或归属层级
    </div>

    <el-tree
      ref="tree"
      :data="nodes"
      :props="{ label: 'name', children: 'children' }"
      :current-node-key="selection"
      :expand-on-click-node="false"
      :indent="12"
      :filter-node-method="filterNode"
      :draggable="canDrag"
      :allow-drag="allowDrag"
      :allow-drop="allowDrop"
      highlight-current
      node-key="id"
      class="asset-group-tree"
      @node-click="select"
      @node-drop="handleNodeDrop"
    >
      <template #default="{ node, data }">
        <div
          class="asset-group-node"
          :class="{
            'is-system-node': typeof data.id !== 'number',
            'is-editable': editable && typeof data.id === 'number',
            'is-menu-open': typeof data.id === 'number' && openMenuGroupId === data.id,
            'is-ungrouped-divider': data.id === 'ungrouped' && navigation.groups.length > 0
          }"
        >
          <el-icon
            class="asset-group-icon"
            :class="[
              `is-cat-${resolveGroupCategory(data)}`,
              { 'is-root-group': typeof data.id === 'number' && !data.parentId }
            ]"
          >
            <Menu v-if="data.id === 'all'" />
            <Files v-else-if="data.id === 'ungrouped'" />
            <DataBoard v-else-if="resolveGroupCategory(data) === 'rack'" />
            <Connection v-else-if="resolveGroupCategory(data) === 'site'" />
            <Cloudy v-else-if="resolveGroupCategory(data) === 'cloud'" />
            <Collection v-else-if="resolveGroupCategory(data) === 'business'" />
            <FolderOpened v-else-if="node.expanded && data.children?.length" />
            <Folder v-else />
          </el-icon>

          <span class="asset-group-name" :title="nodeTooltip(data)">{{ data.name }}</span>

          <span class="asset-group-count" :title="countTooltip(data)">{{ data.hostCount }}</span>

          <div
            v-if="editable && typeof data.id === 'number'"
            class="asset-group-actions"
            @click.stop
            @dragstart.stop.prevent
          >
            <el-tooltip content="新建子分组" placement="top" :show-after="350">
              <button
                type="button"
                class="group-node-btn"
                :aria-label="`在 ${data.name} 下新建子分组`"
                @click.stop="emit('create-child', data)"
              >
                <el-icon><Plus /></el-icon>
              </button>
            </el-tooltip>
            <el-dropdown
              trigger="click"
              placement="bottom-end"
              @visible-change="(visible: boolean) => handleDropdownVisible(visible, data.id)"
              @command="(cmd: string) => handleMenuCommand(cmd, data)"
            >
              <button
                type="button"
                class="group-node-btn"
                :aria-label="`${data.name} 更多操作`"
                @click.stop
              >
                <el-icon><MoreFilled /></el-icon>
              </button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item command="edit">
                    <el-icon><Edit /></el-icon>
                    编辑分组
                  </el-dropdown-item>
                  <el-dropdown-item command="assign-hosts">
                    <el-icon><FolderAdd /></el-icon>
                    移入主机
                  </el-dropdown-item>
                  <el-dropdown-item command="create-child">
                    <el-icon><Plus /></el-icon>
                    新建子分组
                  </el-dropdown-item>
                  <el-dropdown-item
                    v-if="!data.children?.length"
                    command="convert-hypervisor"
                  >
                    <el-icon><DataBoard /></el-icon>
                    转为宿主机拓扑
                  </el-dropdown-item>
                  <el-dropdown-item
                    divided
                    command="move-up"
                    :disabled="!canMoveOffset(data, -1)"
                  >
                    <el-icon><Top /></el-icon>
                    上移
                  </el-dropdown-item>
                  <el-dropdown-item
                    command="move-down"
                    :disabled="!canMoveOffset(data, 1)"
                  >
                    <el-icon><Bottom /></el-icon>
                    下移
                  </el-dropdown-item>
                  <el-dropdown-item divided command="delete" class="group-danger-item">
                    <el-icon><Delete /></el-icon>
                    删除分组
                  </el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
          </div>
        </div>
      </template>
    </el-tree>

    <div v-if="editable && navigation.groups.length === 0 && !loading" class="asset-group-empty">
      <span>尚未创建资产分组</span>
      <el-button link type="primary" size="small" @click="emit('create-root')">立即创建</el-button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import {
  Bottom,
  Cloudy,
  Collection,
  Connection,
  DataBoard,
  Delete,
  Edit,
  Files,
  Folder,
  FolderAdd,
  FolderOpened,
  Menu,
  MoreFilled,
  Plus,
  Search,
  Top
} from '@element-plus/icons-vue'
import type { TreeInstance } from 'element-plus'
import type { AssetGroupCategory, AssetGroupNavigation, AssetGroupNode, AssetGroupReorderPayload } from '@/api/assetGroup'
import type { AssetGroupSelection } from '../useAssetGroupNavigation'

type TreeNodeItem = AssetGroupNode | { id: 'all' | 'ungrouped'; name: string; hostCount: number; children?: AssetGroupNode[] }

const props = withDefaults(
  defineProps<{
    navigation: AssetGroupNavigation
    selection: AssetGroupSelection
    loading: boolean
    editable?: boolean
  }>(),
  { editable: false }
)

const emit = defineEmits<{
  select: [selection: AssetGroupSelection]
  'create-root': []
  'create-child': [parent: AssetGroupNode]
  edit: [group: AssetGroupNode]
  delete: [group: AssetGroupNode]
  'assign-hosts': [group: AssetGroupNode]
  'convert-hypervisor': [group: AssetGroupNode]
  reorder: [payload: AssetGroupReorderPayload]
}>()

const tree = ref<TreeInstance>()
const keyword = ref('')
const openMenuGroupId = ref<number | null>(null)

function handleDropdownVisible(visible: boolean, groupId: number) {
  if (visible) {
    openMenuGroupId.value = groupId
  } else if (openMenuGroupId.value === groupId) {
    openMenuGroupId.value = null
  }
}

function cloneGroups(items: AssetGroupNode[]): AssetGroupNode[] {
  return items.map(item => ({
    ...item,
    children: item.children?.length ? cloneGroups(item.children) : undefined
  }))
}

const nodes = computed<TreeNodeItem[]>(() => [
  { id: 'all', name: '全部主机', hostCount: props.navigation.hostCount },
  { id: 'ungrouped', name: '未分组', hostCount: props.navigation.ungroupedHostCount },
  ...cloneGroups(props.navigation.groups)
])

const canDrag = computed(() => props.editable && !keyword.value.trim())

const filterNode = (value: string, data: { id: AssetGroupSelection; name: string }) =>
  typeof data.id !== 'number' || data.name.toLowerCase().includes(value)

const select = ({ id }: { id: AssetGroupSelection }) => emit('select', id)

function resolveGroupCategory(data: TreeNodeItem): AssetGroupCategory | 'system' {
  if (typeof data.id !== 'number') return 'system'
  if (data.category && data.category !== 'general') return data.category
  const name = (data.name || '').toLowerCase()
  if (name.includes('机柜') || name.includes('机房') || name.includes('esxi') || name.includes('pve')) return 'rack'
  if (name.includes('云') || name.includes('cloud') || name.includes('aliyun') || name.includes('aws')) return 'cloud'
  if (name.includes('消防') || name.includes('站点') || name.includes('专网') || name.includes('驻点')) return 'site'
  return data.category || 'general'
}

function nodeTooltip(data: TreeNodeItem): string {
  if (typeof data.id !== 'number') return data.name
  return data.description ? `${data.name} — ${data.description}` : data.name
}

function countTooltip(data: TreeNodeItem): string {
  if (typeof data.id !== 'number') return `${data.hostCount} 台主机`
  if (data.children?.length && data.directHostCount !== data.hostCount) {
    return `本组直属 ${data.directHostCount} 台 · 含子分组共 ${data.hostCount} 台`
  }
  return `${data.hostCount} 台主机`
}

function findSiblings(parentId: number, groups: AssetGroupNode[] = props.navigation.groups): AssetGroupNode[] {
  if (!parentId) return groups
  for (const g of groups) {
    if (g.id === parentId) return g.children || []
    if (g.children?.length) {
      const found = findSiblings(parentId, g.children)
      if (found.length) return found
    }
  }
  return []
}

function canMoveOffset(group: AssetGroupNode, delta: -1 | 1): boolean {
  const siblings = findSiblings(group.parentId || 0)
  const idx = siblings.findIndex(item => item.id === group.id)
  if (idx < 0) return false
  const target = idx + delta
  return target >= 0 && target < siblings.length
}

function moveByOffset(group: AssetGroupNode, delta: -1 | 1) {
  const parentId = group.parentId || 0
  const siblings = findSiblings(parentId).map(item => item.id)
  const idx = siblings.indexOf(group.id)
  const nextIdx = idx + delta
  if (idx < 0 || nextIdx < 0 || nextIdx >= siblings.length) return
  const reordered = [...siblings]
  const [removed] = reordered.splice(idx, 1)
  reordered.splice(nextIdx, 0, removed)
  emit('reorder', {
    id: group.id,
    parentId,
    orderedSiblingIds: reordered
  })
}

function handleMenuCommand(command: string, group: AssetGroupNode) {
  switch (command) {
    case 'edit':
      emit('edit', group)
      break
    case 'assign-hosts':
      emit('assign-hosts', group)
      break
    case 'create-child':
      emit('create-child', group)
      break
    case 'convert-hypervisor':
      emit('convert-hypervisor', group)
      break
    case 'move-up':
      moveByOffset(group, -1)
      break
    case 'move-down':
      moveByOffset(group, 1)
      break
    case 'delete':
      emit('delete', group)
      break
  }
}

const allowDrag = (draggingNode: any) => typeof draggingNode?.data?.id === 'number'

const allowDrop = (_draggingNode: any, dropNode: any, _type: string) =>
  typeof dropNode?.data?.id === 'number'

function handleNodeDrop(draggingNode: any, dropNode: any, dropType: 'before' | 'after' | 'inner') {
  const movedId = draggingNode?.data?.id
  const targetId = dropNode?.data?.id
  if (typeof movedId !== 'number' || typeof targetId !== 'number') return

  let newParentId = 0
  let siblingNodes: any[] = []

  if (dropType === 'inner') {
    newParentId = targetId
    siblingNodes = dropNode.childNodes || []
  } else {
    const parentData = dropNode.parent?.data
    newParentId = typeof parentData?.id === 'number' ? parentData.id : 0
    siblingNodes = dropNode.parent?.childNodes || []
  }

  const orderedSiblingIds = siblingNodes
    .map((n: any) => n?.data?.id)
    .filter((id: unknown): id is number => typeof id === 'number')

  emit('reorder', {
    id: movedId,
    parentId: newParentId,
    orderedSiblingIds
  })
}

watch([keyword, nodes], async () => {
  await nextTick()
  tree.value?.filter(keyword.value.trim().toLowerCase())
})

function setExpanded(expanded: boolean, groups: AssetGroupNode[] = props.navigation.groups) {
  for (const group of groups) {
    const node = tree.value?.getNode(group.id)
    if (node && group.children?.length) {
      if (expanded) node.expand()
      else node.collapse()
      setExpanded(expanded, group.children)
    }
  }
}
defineExpose({ setExpanded })
</script>

<style scoped>
.asset-group-search-row {
  display: flex;
  align-items: center;
  gap: 6px;
}

.asset-group-drag-tip {
  margin-top: 6px;
  padding: 0 4px;
  font-size: 11px;
  color: var(--el-text-color-placeholder);
  line-height: 1.4;
}

.asset-group-tree {
  margin-top: 6px;
  background: transparent;
}

.asset-group-tree :deep(.el-tree-node__content) {
  height: 33px;
  border-radius: 6px;
  margin-bottom: 2px;
  padding-right: 2px;
  transition: background-color 0.15s ease;
}

.asset-group-tree :deep(.el-tree-node__expand-icon) {
  padding: 4px 2px;
  margin-right: 1px;
  font-size: 12px;
}

.asset-group-tree :deep(.el-tree-node__expand-icon.is-leaf) {
  width: 8px;
  padding: 0;
  margin-right: 2px;
}

.asset-group-node {
  position: relative;
  display: flex;
  align-items: center;
  gap: 6px;
  flex: 1;
  min-width: 0;
  padding-inline-end: 4px;
}

.asset-group-node.is-ungrouped-divider {
  position: relative;
}

.asset-group-icon {
  flex-shrink: 0;
  color: var(--el-text-color-secondary);
}

.asset-group-icon.is-root-group {
  color: #b78628;
}

.asset-group-icon.is-cat-rack {
  color: #0369a1;
}

.asset-group-icon.is-cat-site {
  color: #047857;
}

.asset-group-icon.is-cat-cloud {
  color: #4338ca;
}

.asset-group-icon.is-cat-business {
  color: #334155;
}

.asset-group-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
  font-variant-numeric: tabular-nums;
}

.asset-group-actions {
  position: absolute;
  right: 2px;
  top: 50%;
  transform: translateY(-50%);
  z-index: 2;
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding-left: 14px;
  border-radius: 4px;
  background: linear-gradient(90deg, rgba(245, 247, 250, 0) 0%, #f5f7fa 28%, #f5f7fa 100%);
  opacity: 0;
  pointer-events: none;
  transition: opacity 0.15s ease;
}

.asset-group-tree :deep(.el-tree-node.is-current > .el-tree-node__content) .asset-group-actions {
  background: linear-gradient(90deg, rgba(236, 245, 255, 0) 0%, #ecf5ff 28%, #ecf5ff 100%);
}

.asset-group-tree :deep(.el-tree-node__content:hover) .asset-group-node.is-editable .asset-group-actions,
.asset-group-node.is-editable:focus-within .asset-group-actions,
.asset-group-node.is-editable.is-menu-open .asset-group-actions {
  opacity: 1;
  pointer-events: auto;
}

.asset-group-tree :deep(.el-tree-node__content:hover) .asset-group-node.is-editable .asset-group-count,
.asset-group-node.is-editable:focus-within .asset-group-count,
.asset-group-node.is-editable.is-menu-open .asset-group-count {
  opacity: 0;
  pointer-events: none;
}

.asset-group-count {
  flex-shrink: 0;
  min-width: 20px;
  padding: 1px 6px;
  border-radius: 10px;
  background: var(--el-fill-color-light);
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 16px;
  text-align: center;
  font-variant-numeric: tabular-nums;
  transition: opacity 0.15s ease;
}

.group-node-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  padding: 0;
  border: none;
  border-radius: 4px;
  background: transparent;
  color: var(--el-text-color-regular);
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.group-node-btn:hover {
  background: rgba(15, 23, 42, 0.08);
  color: var(--el-text-color-primary);
}

.asset-group-empty {
  margin-top: 12px;
  padding: 12px 10px;
  border-radius: 8px;
  border: 1px dashed var(--el-border-color);
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

:deep(.group-danger-item) {
  color: var(--el-color-danger);
}
</style>
