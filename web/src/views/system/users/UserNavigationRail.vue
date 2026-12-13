<template>
  <aside
    class="ug-rail"
    :class="{ 'is-collapsed': collapsed, 'is-resizing': isResizing }"
    :style="collapsed ? undefined : { width: `${panelWidth}px` }"
    aria-label="用户组织与角色导航"
  >
    <button
      v-if="collapsed"
      type="button"
      class="ug-rail-expand"
      aria-label="展开组织与角色导航"
      @click="emit('update:collapsed', false)"
    >
      <el-icon><ArrowRight /></el-icon>
      <span>组织<br />视角</span>
    </button>

    <template v-else>
      <div class="ug-rail-header">
        <div class="ug-rail-title">
          <el-icon class="ug-rail-title-icon"><OfficeBuilding /></el-icon>
          <span>用户导航</span>
        </div>
        <div class="ug-rail-tools">
          <el-tooltip
            v-if="perspective === 'departments' && departments.length > 0"
            :content="expandedAll ? '折叠部门树' : '展开全部部门'"
            placement="top"
          >
            <el-button circle size="small" aria-label="展开或折叠部门" @click="toggleExpandAll">
              <el-icon><Sort /></el-icon>
            </el-button>
          </el-tooltip>
          <el-tooltip content="收起导航栏" placement="top">
            <el-button circle size="small" aria-label="收起用户导航" @click="emit('update:collapsed', true)">
              <el-icon><ArrowLeft /></el-icon>
            </el-button>
          </el-tooltip>
        </div>
      </div>

      <div class="ug-rail-tabs" role="tablist" aria-label="用户导航视角">
        <button
          type="button"
          role="tab"
          class="ug-rail-tab"
          :class="{ 'is-active': perspective === 'departments' }"
          :aria-selected="perspective === 'departments'"
          @click="switchPerspective('departments')"
        >
          <span>部门组织</span>
          <span v-if="departmentTotalCount > 0" class="ug-rail-tab-badge">{{ departmentTotalCount }}</span>
        </button>
        <button
          type="button"
          role="tab"
          class="ug-rail-tab"
          :class="{ 'is-active': perspective === 'roles' }"
          :aria-selected="perspective === 'roles'"
          @click="switchPerspective('roles')"
        >
          <span>角色视图</span>
          <span v-if="roles.length > 0" class="ug-rail-tab-badge">{{ roles.length }}</span>
        </button>
      </div>

      <!-- 视角 1：部门组织 -->
      <div v-show="perspective === 'departments'" class="ug-rail-pane">
        <div class="ug-rail-search">
          <el-input
            v-model="deptKeyword"
            placeholder="搜索部门名称..."
            aria-label="搜索部门名称"
            clearable
            size="small"
          >
            <template #prefix><el-icon><Search /></el-icon></template>
          </el-input>
        </div>

        <div class="ug-rail-scroll">
          <div class="ug-virtual-list">
            <button
              type="button"
              class="ug-nav-item"
              :class="{ 'is-active': selection.kind === 'all' }"
              @click="emit('select', { kind: 'all' })"
            >
              <el-icon class="ug-item-icon"><Menu /></el-icon>
              <span class="ug-item-name">全部用户</span>
              <span class="ug-item-count">{{ facets.total }}</span>
            </button>

            <button
              type="button"
              class="ug-nav-item"
              :class="{ 'is-active': selection.kind === 'unassigned-dept' }"
              @click="emit('select', { kind: 'unassigned-dept' })"
            >
              <el-icon class="ug-item-icon is-warn"><FolderRemove /></el-icon>
              <span class="ug-item-name">未分配部门</span>
              <span class="ug-item-count" :class="{ 'is-warn-pill': facets.unassignedDept > 0 }">
                {{ facets.unassignedDept }}
              </span>
            </button>
          </div>

          <div class="ug-section-divider" />

          <el-tree
            v-if="departments.length > 0"
            ref="deptTreeRef"
            :data="departments"
            :props="{ label: 'deptName', children: 'children' }"
            :current-node-key="selection.kind === 'department' ? selection.departmentId : undefined"
            :expand-on-click-node="false"
            :filter-node-method="filterDeptNode"
            :indent="12"
            default-expand-all
            highlight-current
            node-key="id"
            class="ug-dept-tree"
            @node-click="handleDeptClick"
          >
            <template #default="{ data }">
              <div class="ug-tree-node">
                <el-icon
                  class="ug-item-icon"
                  :class="{
                    'is-hq': data.deptType === 1,
                    'is-center': data.deptType === 2,
                    'is-dept': !data.deptType || data.deptType === 3,
                  }"
                >
                  <OfficeBuilding v-if="data.deptType === 1" />
                  <Connection v-else-if="data.deptType === 2" />
                  <Folder v-else />
                </el-icon>
                <span class="ug-item-name" :title="data.deptName || data.name">{{ data.deptName || data.name }}</span>
                <span class="ug-item-count" :title="deptCountTooltip(data)">{{ data.userCount || 0 }}</span>
              </div>
            </template>
          </el-tree>

          <div v-else class="ug-rail-empty">
            暂无部门架构数据
          </div>
        </div>
      </div>

      <!-- 视角 2：角色视图 -->
      <div v-show="perspective === 'roles'" class="ug-rail-pane">
        <div class="ug-rail-search">
          <el-input
            v-model="roleKeyword"
            placeholder="搜索角色名称或编码..."
            aria-label="搜索角色"
            clearable
            size="small"
          >
            <template #prefix><el-icon><Search /></el-icon></template>
          </el-input>
        </div>

        <div class="ug-rail-scroll">
          <div class="ug-virtual-list">
            <button
              type="button"
              class="ug-nav-item"
              :class="{ 'is-active': selection.kind === 'all' }"
              @click="emit('select', { kind: 'all' })"
            >
              <el-icon class="ug-item-icon"><Menu /></el-icon>
              <span class="ug-item-name">全部用户</span>
              <span class="ug-item-count">{{ facets.total }}</span>
            </button>

            <button
              type="button"
              class="ug-nav-item"
              :class="{ 'is-active': selection.kind === 'without-role' }"
              @click="emit('select', { kind: 'without-role' })"
            >
              <el-icon class="ug-item-icon is-warn"><Warning /></el-icon>
              <span class="ug-item-name">未分配角色</span>
              <span class="ug-item-count" :class="{ 'is-warn-pill': facets.withoutRole > 0 }">
                {{ facets.withoutRole }}
              </span>
            </button>
          </div>

          <div class="ug-section-divider" />

          <div v-if="filteredRoles.length > 0" class="ug-role-list" role="listbox" aria-label="按角色筛选用户">
            <button
              v-for="role in filteredRoles"
              :key="role.ID || role.id"
              type="button"
              class="ug-role-card"
              :class="{
                'is-active': selection.kind === 'role' && selection.roleId === Number(role.ID || role.id),
                'is-disabled-role': role.status === 0,
              }"
              @click="handleRoleClick(role)"
            >
              <div class="ug-role-card-top">
                <el-icon class="ug-item-icon" :class="{ 'is-admin': role.code === 'admin' }">
                  <Key v-if="role.code === 'admin'" />
                  <UserFilled v-else />
                </el-icon>
                <span class="ug-item-name" :title="role.name">{{ role.name }}</span>
                <span v-if="typeof role.userCount === 'number'" class="ug-item-count">{{ role.userCount }}</span>
              </div>
              <div class="ug-role-card-sub">
                <span class="ug-role-code">{{ role.code }}</span>
                <span v-if="role.status === 0" class="ug-role-disabled-tag">已停用</span>
              </div>
            </button>
          </div>

          <div v-else class="ug-rail-empty">
            未找到匹配的角色
          </div>
        </div>
      </div>

      <div
        class="ug-rail-resizer"
        role="separator"
        aria-orientation="vertical"
        aria-label="拖拽调整用户导航宽度"
        title="拖拽调整宽度，双击恢复默认宽度"
        @mousedown.prevent="startResize"
        @dblclick="resetWidth"
      />
    </template>
  </aside>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import {
  ArrowLeft,
  ArrowRight,
  Connection,
  Folder,
  FolderRemove,
  Key,
  Menu,
  OfficeBuilding,
  Search,
  Sort,
  UserFilled,
  Warning,
} from '@element-plus/icons-vue'
import type { TreeInstance } from 'element-plus'
import type { UserGovernanceFacets, UserRoleSummary } from '@/api/user'

export type UserNavPerspective = 'departments' | 'roles'

export type UserNavSelection =
  | { kind: 'all' }
  | { kind: 'unassigned-dept' }
  | { kind: 'department'; departmentId: number; departmentName: string; pathLabel: string; hasChildren: boolean; directCount: number; totalCount: number }
  | { kind: 'without-role' }
  | { kind: 'role'; roleId: number; roleName: string; roleCode: string }

export interface DepartmentTreeNode {
  id: number
  parentId?: number
  deptType?: number
  deptName?: string
  name?: string
  code?: string
  userCount?: number
  directUserCount?: number
  children?: DepartmentTreeNode[]
}

const props = defineProps<{
  perspective: UserNavPerspective
  selection: UserNavSelection
  departments: DepartmentTreeNode[]
  roles: UserRoleSummary[]
  facets: UserGovernanceFacets
  collapsed: boolean
}>()

const emit = defineEmits<{
  'update:perspective': [val: UserNavPerspective]
  'update:collapsed': [val: boolean]
  select: [selection: UserNavSelection]
}>()

const DEFAULT_WIDTH = 244
const MIN_WIDTH = 220
const MAX_WIDTH = 400

const panelWidth = ref(DEFAULT_WIDTH)
const isResizing = ref(false)
const expandedAll = ref(true)
const deptKeyword = ref('')
const roleKeyword = ref('')
const deptTreeRef = ref<TreeInstance>()

function countDeptNodes(nodes: DepartmentTreeNode[]): number {
  let count = 0
  for (const n of nodes) {
    count += 1
    if (n.children?.length) count += countDeptNodes(n.children)
  }
  return count
}

const departmentTotalCount = computed(() => countDeptNodes(props.departments))

const filteredRoles = computed(() => {
  const kw = roleKeyword.value.trim().toLowerCase()
  if (!kw) return props.roles
  return props.roles.filter(
    r => r.name.toLowerCase().includes(kw) || (r.code || '').toLowerCase().includes(kw)
  )
})

function filterDeptNode(value: string, data: Record<string, any>) {
  if (!value) return true
  const label = String(data.deptName || data.name || '').toLowerCase()
  return label.includes(value)
}

watch([deptKeyword, () => props.departments], async () => {
  await nextTick()
  deptTreeRef.value?.filter(deptKeyword.value.trim().toLowerCase())
})

watch(
  () => props.selection,
  async sel => {
    await nextTick()
    if (sel.kind === 'department') {
      deptTreeRef.value?.setCurrentKey(sel.departmentId)
    } else {
      deptTreeRef.value?.setCurrentKey(undefined)
    }
  }
)

function buildDeptPath(targetId: number, nodes: DepartmentTreeNode[], trail: string[] = []): string[] | null {
  for (const node of nodes) {
    const label = node.deptName || node.name || `部门#${node.id}`
    const nextTrail = [...trail, label]
    if (node.id === targetId) return nextTrail
    if (node.children?.length) {
      const found = buildDeptPath(targetId, node.children, nextTrail)
      if (found) return found
    }
  }
  return null
}

function handleDeptClick(data: DepartmentTreeNode) {
  const label = data.deptName || data.name || `部门#${data.id}`
  const path = buildDeptPath(data.id, props.departments) || [label]
  emit('select', {
    kind: 'department',
    departmentId: data.id,
    departmentName: label,
    pathLabel: path.join(' / '),
    hasChildren: Boolean(data.children?.length),
    directCount: data.directUserCount ?? data.userCount ?? 0,
    totalCount: data.userCount ?? 0,
  })
}

function handleRoleClick(role: UserRoleSummary) {
  const roleId = Number(role.ID || role.id)
  emit('select', {
    kind: 'role',
    roleId,
    roleName: role.name,
    roleCode: role.code,
  })
}

function switchPerspective(next: UserNavPerspective) {
  if (props.perspective === next) return
  emit('update:perspective', next)
}

function deptCountTooltip(data: DepartmentTreeNode): string {
  const total = data.userCount ?? 0
  const direct = data.directUserCount ?? total
  if (data.children?.length && direct !== total) {
    return `本部门直属 ${direct} 人 · 含下级部门共 ${total} 人`
  }
  return `${total} 名用户`
}

function setNodesExpanded(expanded: boolean, nodes: DepartmentTreeNode[]) {
  for (const item of nodes) {
    const treeNode = deptTreeRef.value?.getNode(item.id)
    if (treeNode && item.children?.length) {
      if (expanded) treeNode.expand()
      else treeNode.collapse()
      setNodesExpanded(expanded, item.children)
    }
  }
}

function toggleExpandAll() {
  expandedAll.value = !expandedAll.value
  setNodesExpanded(expandedAll.value, props.departments)
}

let startX = 0
let startWidth = DEFAULT_WIDTH

function onMouseMove(event: MouseEvent) {
  if (!isResizing.value) return
  const delta = event.clientX - startX
  panelWidth.value = Math.min(MAX_WIDTH, Math.max(MIN_WIDTH, startWidth + delta))
}

function stopResize() {
  if (!isResizing.value) return
  isResizing.value = false
  window.removeEventListener('mousemove', onMouseMove)
  window.removeEventListener('mouseup', stopResize)
}

function startResize(event: MouseEvent) {
  isResizing.value = true
  startX = event.clientX
  startWidth = panelWidth.value
  window.addEventListener('mousemove', onMouseMove)
  window.addEventListener('mouseup', stopResize)
}

function resetWidth() {
  panelWidth.value = DEFAULT_WIDTH
}

onBeforeUnmount(() => {
  stopResize()
})
</script>

<style scoped>
.ug-rail {
  position: relative;
  width: 244px;
  flex-shrink: 0;
  background: #fff;
  border-radius: 10px;
  box-shadow: 0 2px 12px rgba(15, 23, 42, 0.04);
  border: 1px solid #ebeef5;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  transition: width 0.18s ease;
}

.ug-rail.is-resizing {
  transition: none;
  user-select: none;
}

.ug-rail.is-collapsed {
  width: 44px;
}

.ug-rail-expand {
  appearance: none;
  width: 100%;
  height: 100%;
  border: 0;
  background: #fff;
  color: #475569;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: flex-start;
  gap: 10px;
  padding: 16px 0;
  cursor: pointer;
  font: inherit;
  font-size: 12px;
  line-height: 1.5;
  letter-spacing: 1px;
  transition: color 0.18s ease, background-color 0.18s ease;
}

.ug-rail-expand:hover {
  color: #1d4ed8;
  background: #eff6ff;
}

.ug-rail-header {
  padding: 14px 14px 12px;
  border-bottom: 1px solid #f1f5f9;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.ug-rail-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 15px;
  font-weight: 600;
  color: #0f172a;
}

.ug-rail-title-icon {
  font-size: 17px;
  color: #3b82f6;
}

.ug-rail-tools {
  display: flex;
  align-items: center;
  gap: 6px;
}

.ug-rail-tabs {
  margin: 10px 10px 0;
  padding: 3px;
  border-radius: 8px;
  background: #f1f5f9;
  border: 1px solid #e2e8f0;
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 3px;
}

.ug-rail-tab {
  appearance: none;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: #475569;
  padding: 6px 8px;
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  white-space: nowrap;
  transition: all 0.16s ease;
}

.ug-rail-tab:hover {
  color: #0f172a;
}

.ug-rail-tab.is-active {
  background: #ffffff;
  color: #0f172a;
  font-weight: 600;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.08);
}

.ug-rail-tab-badge {
  padding: 0 5px;
  border-radius: 8px;
  background: rgba(15, 23, 42, 0.07);
  color: #475569;
  font-size: 11px;
  line-height: 16px;
  font-variant-numeric: tabular-nums;
}

.ug-rail-tab.is-active .ug-rail-tab-badge {
  background: #eff6ff;
  color: #1d4ed8;
  font-weight: 600;
}

.ug-rail-pane {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  padding: 10px 10px 12px;
}

.ug-rail-search {
  margin-bottom: 8px;
}

.ug-rail-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding-right: 2px;
}

.ug-virtual-list,
.ug-role-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.ug-section-divider {
  height: 1px;
  background: #f1f5f9;
  margin: 7px 4px;
}

.ug-nav-item {
  appearance: none;
  width: 100%;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: #334155;
  padding: 7px 8px;
  display: flex;
  align-items: center;
  gap: 7px;
  cursor: pointer;
  text-align: left;
  font-size: 13px;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.ug-nav-item:hover {
  background: #f8fafc;
  color: #0f172a;
}

.ug-nav-item.is-active {
  background: #eff6ff;
  color: #1d4ed8;
  font-weight: 600;
}

.ug-nav-item.is-active .ug-item-icon {
  color: #2563eb;
}

.ug-nav-item.is-active .ug-item-count:not(.is-warn-pill) {
  background: #dbeafe;
  color: #1e40af;
  font-weight: 600;
}

.ug-dept-tree {
  background: transparent;
}

.ug-dept-tree :deep(.el-tree-node__content) {
  height: 33px;
  border-radius: 6px;
  margin-bottom: 2px;
  padding-right: 4px;
}

.ug-dept-tree :deep(.el-tree-node__content:hover) {
  background-color: #f8fafc;
}

.ug-dept-tree :deep(.el-tree-node.is-current > .el-tree-node__content) {
  background-color: #eff6ff;
  font-weight: 600;
  color: #1d4ed8;
}

.ug-dept-tree :deep(.el-tree-node__expand-icon) {
  padding: 4px 2px;
  font-size: 12px;
}

.ug-dept-tree :deep(.el-tree-node__expand-icon.is-leaf) {
  width: 8px;
  padding: 0;
}

.ug-tree-node {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 6px;
  padding-right: 2px;
}

.ug-item-icon {
  flex-shrink: 0;
  color: #64748b;
  font-size: 14px;
}

.ug-item-icon.is-hq {
  color: #334155;
}

.ug-item-icon.is-center {
  color: #2563eb;
}

.ug-item-icon.is-dept {
  color: #64748b;
}

.ug-item-icon.is-warn {
  color: #ea580c;
}

.ug-item-icon.is-admin {
  color: #4f46e5;
}

.ug-item-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
}

.ug-item-count {
  flex-shrink: 0;
  min-width: 20px;
  padding: 1px 6px;
  border-radius: 10px;
  background: #f1f5f9;
  color: #64748b;
  font-size: 11.5px;
  line-height: 16px;
  text-align: center;
  font-variant-numeric: tabular-nums;
}

.ug-item-count.is-warn-pill {
  background: #ffedd5;
  color: #c2410c;
  font-weight: 600;
}

.ug-role-card {
  appearance: none;
  width: 100%;
  border: 1px solid transparent;
  border-radius: 7px;
  background: transparent;
  padding: 7px 8px;
  display: flex;
  flex-direction: column;
  gap: 3px;
  cursor: pointer;
  text-align: left;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}

.ug-role-card:hover {
  background: #f8fafc;
  border-color: #e2e8f0;
}

.ug-role-card.is-active {
  background: #eff6ff;
  border-color: #bfdbfe;
  color: #1d4ed8;
}

.ug-role-card.is-disabled-role {
  opacity: 0.72;
}

.ug-role-card-top {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 6px;
}

.ug-role-card-sub {
  display: flex;
  align-items: center;
  gap: 6px;
  padding-left: 20px;
}

.ug-role-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11px;
  color: #64748b;
}

.ug-role-disabled-tag {
  padding: 0 4px;
  border-radius: 4px;
  background: #fee2e2;
  color: #b91c1c;
  font-size: 10px;
  line-height: 15px;
}

.ug-rail-empty {
  padding: 20px 8px;
  text-align: center;
  font-size: 12px;
  color: #94a3b8;
}

.ug-rail-resizer {
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  width: 6px;
  cursor: col-resize;
  z-index: 4;
}

.ug-rail-resizer::after {
  content: '';
  position: absolute;
  top: 18px;
  bottom: 18px;
  right: 1px;
  width: 2px;
  border-radius: 2px;
  background: transparent;
  transition: background-color 0.15s ease;
}

.ug-rail-resizer:hover::after,
.ug-rail.is-resizing .ug-rail-resizer::after {
  background: #cbd5e1;
}
</style>
