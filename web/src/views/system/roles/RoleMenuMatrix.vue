<template>
  <div v-loading="loading" class="rw-menu-workbench">
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon class="rw-menu-alert" />

    <div class="rw-domain-toolbar">
      <div class="rw-domain-toolbar-left">
        <el-input
          v-model="keyword"
          placeholder="搜索菜单、页面或动作名称..."
          clearable
          style="width: 260px"
          aria-label="搜索功能菜单与动作"
        >
          <template #prefix>
            <el-icon><Search /></el-icon>
          </template>
        </el-input>
        <span v-if="loaded" class="rw-menu-summary rw-nums">
          已选 <strong>{{ selectedSet.size }}</strong> / {{ totalNodeCount }} 项
        </span>
      </div>
      <div class="rw-domain-toolbar-right">
        <el-button v-if="!loaded" :loading="loading" @click="load">重新加载</el-button>
        <template v-else-if="canManage && activeModule">
          <el-button :disabled="saving" @click="selectModuleReadOnly(activeModule)">仅勾选查看</el-button>
          <el-button :disabled="saving" @click="selectModuleAll(activeModule)">全选本模块</el-button>
          <el-button :disabled="saving" @click="clearModule(activeModule)">清空本模块</el-button>
        </template>
      </div>
    </div>

    <div v-if="loaded && visibleModules.length" class="rw-menu-split">
      <!-- Left module rail -->
      <nav class="rw-module-nav" aria-label="功能模块">
        <button
          v-for="mod in visibleModules"
          :key="mod.id"
          type="button"
          class="rw-module-btn"
          :class="{ 'is-active': activeModuleId === mod.id }"
          @click="activeModuleId = mod.id"
        >
          <span class="rw-module-name">{{ mod.name }}</span>
          <el-tag
            size="small"
            :type="moduleProgress(mod).selected > 0 ? 'primary' : 'info'"
            :effect="activeModuleId === mod.id ? 'dark' : 'plain'"
            class="rw-nums"
          >
            {{ moduleProgress(mod).selected }}/{{ moduleProgress(mod).total }}
          </el-tag>
        </button>
      </nav>

      <!-- Right page & action matrix -->
      <div class="rw-module-content">
        <template v-if="activeModule">
          <div class="rw-module-header">
            <el-checkbox
              :model-value="selectedSet.has(activeModule.id)"
              :disabled="!canManage || saving"
              @change="checked => toggleNode(activeModule!, Boolean(checked))"
            >
              <span class="rw-module-heading">{{ activeModule.name }}</span>
            </el-checkbox>
            <el-tag size="small" type="info" effect="plain">{{ activeModule.code }}</el-tag>
          </div>

          <div v-if="activeModule.children.length === 0" class="rw-leaf-module-note">
            该入口为独立功能模块，勾选上方复选框即授予访问权限。
          </div>

          <div v-else class="rw-page-groups">
            <section v-for="page in filteredChildren(activeModule)" :key="page.id" class="rw-page-group">
              <div class="rw-page-group-head">
                <el-checkbox
                  :model-value="selectedSet.has(page.id)"
                  :disabled="!canManage || saving"
                  @change="checked => toggleNode(page, Boolean(checked))"
                >
                  <span class="rw-page-group-title">{{ page.name }}</span>
                </el-checkbox>
                <div class="rw-page-group-meta">
                  <el-tag size="small" type="info" effect="plain">{{ menuTypes[page.type] || '功能' }}</el-tag>
                  <span v-if="page.code" class="rw-page-code">{{ page.code }}</span>
                </div>
              </div>

              <div v-if="page.children.length" class="rw-action-grid">
                <div
                  v-for="action in collectLeafActions(page)"
                  :key="action.id"
                  class="rw-action-tile"
                  :class="{ 'is-checked': selectedSet.has(action.id) }"
                >
                  <el-checkbox
                    :model-value="selectedSet.has(action.id)"
                    :disabled="!canManage || saving"
                    @change="checked => toggleNode(action, Boolean(checked))"
                  >
                    <span class="rw-action-label">{{ action.name }}</span>
                  </el-checkbox>
                </div>
              </div>
            </section>
          </div>
        </template>
      </div>
    </div>

    <el-empty v-else-if="loaded" :description="keyword ? '未找到匹配的菜单或动作' : '暂无可分配的菜单或动作'" />

    <!-- Sticky bottom confirmation bar only when dirty -->
    <div v-if="loaded && canManage && dirty" class="rw-dirty-bar" role="status" aria-live="polite">
      <div class="rw-dirty-info rw-nums">
        <el-tag type="warning" effect="dark" size="small">未保存</el-tag>
        <span>
          菜单权限变更：
          <strong v-if="diffStats.added" class="rw-diff-add">+{{ diffStats.added }} 新增</strong>
          <span v-if="diffStats.added && diffStats.removed"> / </span>
          <strong v-if="diffStats.removed" class="rw-diff-remove">-{{ diffStats.removed }} 移除</strong>
        </span>
      </div>
      <div class="rw-dirty-actions">
        <el-button :disabled="saving" @click="discardChanges">放弃改动</el-button>
        <el-button class="rw-btn-primary" :loading="saving" @click="save">保存菜单变更</el-button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Search } from '@element-plus/icons-vue'
import { getMenuTree } from '@/api/menu'
import { assignRoleMenus, getRoleMenus } from '@/api/role'

interface RawMenu {
  ID?: number
  id?: number
  name: string
  code: string
  type: number
  status: number
  visible?: number
  children?: RawMenu[]
}

interface MenuNode extends Omit<RawMenu, 'id' | 'children'> {
  id: number
  children: MenuNode[]
}

const props = defineProps<{ roleId: number; canManage: boolean }>()
const emit = defineEmits<{ changed: []; 'dirty-change': [dirty: boolean] }>()

const menus = ref<MenuNode[]>([])
const selected = ref<number[]>([])
const saved = ref<number[]>([])
const preserved = ref<number[]>([])
const loaded = ref(false)
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const keyword = ref('')
const activeModuleId = ref<number>()

const menuTypes: Record<number, string> = { 1: '目录', 2: '页面', 3: '动作' }
const parents = new Map<number, number>()
const nodeById = new Map<number, MenuNode>()
let disposed = false
let loadEpoch = 0

const retiredPermissionCodes = new Set([
  'database:replica:incident-guide',
  'database:replica:pause-apply',
  'database:replica:resume-apply',
  'asset_permission',
])

const permissionNameOverrides: Record<string, string> = {
  'database:audit:view': '查看操作审计',
  'database:audit:export': '导出操作审计',
  'database:replica:view': '查看复制状态',
  'database:replica:check': '采集复制状态',
  'database:replica:delete-record': '解除复制关系',
}

const selectedSet = computed(() => new Set(selected.value))
const savedSet = computed(() => new Set(saved.value))
const dirty = computed(() =>
  selected.value.length !== saved.value.length || selected.value.some(id => !savedSet.value.has(id)),
)

const diffStats = computed(() => {
  let added = 0
  let removed = 0
  for (const id of selectedSet.value) {
    if (!savedSet.value.has(id)) added++
  }
  for (const id of savedSet.value) {
    if (!selectedSet.value.has(id)) removed++
  }
  return { added, removed }
})

const totalNodeCount = computed(() => nodeById.size)

function buildTree(items: RawMenu[], visibleIds: Set<number>, parentId?: number): MenuNode[] {
  return items.flatMap(item => {
    const id = Number(item.ID || item.id || 0)
    if (!id || item.status === 0 || retiredPermissionCodes.has(item.code)) return []
    visibleIds.add(id)
    if (parentId) parents.set(id, parentId)
    const node: MenuNode = {
      ...item,
      id,
      name: permissionNameOverrides[item.code] || item.name,
      children: buildTree(item.children ?? [], visibleIds, id),
    }
    nodeById.set(id, node)
    return [node]
  })
}

function collectSubtreeIds(node: MenuNode): number[] {
  const result = [node.id]
  for (const child of node.children) {
    result.push(...collectSubtreeIds(child))
  }
  return result
}

function nodeMatchesKeyword(node: MenuNode, kw: string): boolean {
  if ((node.name || '').toLowerCase().includes(kw) || (node.code || '').toLowerCase().includes(kw)) {
    return true
  }
  return node.children.some(child => nodeMatchesKeyword(child, kw))
}

const visibleModules = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  if (!kw) return menus.value
  return menus.value.filter(mod => nodeMatchesKeyword(mod, kw))
})

const activeModule = computed(() =>
  visibleModules.value.find(mod => mod.id === activeModuleId.value) ?? visibleModules.value[0],
)

function filteredChildren(mod: MenuNode): MenuNode[] {
  const kw = keyword.value.trim().toLowerCase()
  if (!kw) return mod.children
  if ((mod.name || '').toLowerCase().includes(kw) || (mod.code || '').toLowerCase().includes(kw)) {
    return mod.children
  }
  return mod.children.filter(child => nodeMatchesKeyword(child, kw))
}

function collectLeafActions(page: MenuNode): MenuNode[] {
  const kw = keyword.value.trim().toLowerCase()
  const result: MenuNode[] = []
  const walk = (items: MenuNode[]) => {
    for (const item of items) {
      result.push(item)
      if (item.children.length) walk(item.children)
    }
  }
  walk(page.children)
  if (!kw) return result
  if ((page.name || '').toLowerCase().includes(kw) || (page.code || '').toLowerCase().includes(kw)) {
    return result
  }
  const matched = result.filter(
    item => (item.name || '').toLowerCase().includes(kw) || (item.code || '').toLowerCase().includes(kw),
  )
  return matched.length ? matched : result
}

function moduleProgress(mod: MenuNode) {
  const ids = collectSubtreeIds(mod)
  let count = 0
  for (const id of ids) {
    if (selectedSet.value.has(id)) count++
  }
  return { selected: count, total: ids.length }
}

function toggleNode(node: MenuNode, checked: boolean) {
  if (!props.canManage || saving.value) return
  const next = new Set(selected.value)
  if (checked) {
    next.add(node.id)
    let parent = parents.get(node.id)
    while (parent) {
      next.add(parent)
      parent = parents.get(parent)
    }
  } else {
    for (const id of collectSubtreeIds(node)) {
      next.delete(id)
    }
  }
  selected.value = [...next]
}

function isReadOnlyAction(node: MenuNode): boolean {
  if (node.type === 1 || node.type === 2) return true
  const code = (node.code || '').toLowerCase()
  const name = node.name || ''
  if (code.endsWith(':view') || code.endsWith(':list') || code.endsWith(':read') || code.includes(':query')) {
    return !code.includes('write') && !code.includes('ddl') && !code.includes('export')
  }
  return name.startsWith('查看') || name.startsWith('浏览') || name.startsWith('检索')
}

function selectModuleReadOnly(mod: MenuNode) {
  if (!props.canManage || saving.value) return
  const next = new Set(selected.value)
  const allIds = collectSubtreeIds(mod)
  for (const id of allIds) next.delete(id)
  for (const id of allIds) {
    const node = nodeById.get(id)
    if (node && isReadOnlyAction(node)) {
      next.add(id)
      let parent = parents.get(id)
      while (parent) {
        next.add(parent)
        parent = parents.get(parent)
      }
    }
  }
  selected.value = [...next]
}

function selectModuleAll(mod: MenuNode) {
  if (!props.canManage || saving.value) return
  const next = new Set(selected.value)
  for (const id of collectSubtreeIds(mod)) {
    next.add(id)
  }
  selected.value = [...next]
}

function clearModule(mod: MenuNode) {
  if (!props.canManage || saving.value) return
  const next = new Set(selected.value)
  for (const id of collectSubtreeIds(mod)) {
    next.delete(id)
  }
  selected.value = [...next]
}

function discardChanges() {
  selected.value = [...saved.value]
}

async function load() {
  const epoch = ++loadEpoch
  loading.value = true
  error.value = ''
  loaded.value = false
  try {
    const [tree, role] = await Promise.all([getMenuTree(), getRoleMenus(props.roleId)])
    if (disposed || epoch !== loadEpoch) return
    if (!Array.isArray(tree) || Number(role?.ID || role?.id) !== props.roleId) {
      throw new Error('无法核对角色与菜单数据，请重新加载')
    }
    const visibleIds = new Set<number>()
    parents.clear()
    nodeById.clear()
    menus.value = buildTree(tree, visibleIds)
    const assigned = (role.menus as RawMenu[] | undefined)
      ?.map(item => Number(item.ID || item.id || 0))
      .filter(id => id > 0) ?? []
    saved.value = assigned.filter(id => visibleIds.has(id))
    selected.value = [...saved.value]
    preserved.value = assigned.filter(id => !visibleIds.has(id))
    activeModuleId.value = menus.value[0]?.id
    loaded.value = true
  } catch (failure) {
    if (!disposed && epoch === loadEpoch) {
      error.value = failure instanceof Error ? failure.message : '加载菜单与动作失败'
    }
  } finally {
    if (!disposed && epoch === loadEpoch) loading.value = false
  }
}

async function save() {
  if (!loaded.value || saving.value || !dirty.value || !props.canManage) return
  const snapshot = [...selected.value]
  saving.value = true
  error.value = ''
  try {
    await assignRoleMenus(props.roleId, [...new Set([...snapshot, ...preserved.value])])
    if (disposed) return
    saved.value = snapshot
    ElMessage.success('菜单与动作已保存')
    emit('changed')
  } catch (failure) {
    if (!disposed) error.value = failure instanceof Error ? failure.message : '保存菜单与动作失败'
  } finally {
    if (!disposed) saving.value = false
  }
}

watch(visibleModules, list => {
  if (list.length && !list.some(item => item.id === activeModuleId.value)) {
    activeModuleId.value = list[0].id
  }
})

watch(dirty, value => emit('dirty-change', value), { immediate: true })
watch(() => props.roleId, () => {
  keyword.value = ''
  void load()
})

onMounted(load)
onBeforeUnmount(() => {
  disposed = true
  emit('dirty-change', false)
})

defineExpose({ dirty, discardChanges })
</script>

<style scoped>
.rw-menu-workbench {
  position: relative;
  display: flex;
  flex-direction: column;
  flex: 1;
  min-height: 440px;
}

.rw-menu-alert {
  margin: 12px 20px 0;
}

.rw-menu-summary {
  font-size: 13px;
  color: #606266;
}

.rw-menu-summary strong {
  color: #303133;
}

.rw-menu-split {
  display: grid;
  grid-template-columns: 210px minmax(0, 1fr);
  flex: 1;
  min-height: 420px;
}

.rw-module-nav {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 12px 10px;
  border-right: 1px solid #ebeef5;
  background: #fafafa;
  overflow-y: auto;
}

.rw-module-btn {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  padding: 10px 12px;
  border: 1px solid transparent;
  border-radius: 8px;
  background: transparent;
  color: #606266;
  font-family: inherit;
  font-size: 14px;
  text-align: left;
  cursor: pointer;
  transition: all 0.2s ease;
}

.rw-module-btn:hover {
  background: #f0f2f5;
  color: #303133;
}

.rw-module-btn.is-active {
  background: #fff;
  border-color: #d4af37;
  color: #303133;
  font-weight: 600;
  box-shadow: 0 2px 6px rgba(0, 0, 0, 0.04);
}

.rw-module-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rw-module-content {
  padding: 16px 20px 24px;
  min-width: 0;
  overflow-y: auto;
}

.rw-module-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding-bottom: 12px;
  margin-bottom: 14px;
  border-bottom: 1px solid #ebeef5;
}

.rw-module-heading {
  font-size: 15px;
  font-weight: 600;
  color: #303133;
}

.rw-leaf-module-note {
  padding: 14px 16px;
  border-radius: 8px;
  background: #f5f7fa;
  color: #606266;
  font-size: 14px;
}

.rw-page-groups {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.rw-page-group {
  border: 1px solid #ebeef5;
  border-radius: 8px;
  overflow: hidden;
  background: #fff;
}

.rw-page-group-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
  padding: 10px 16px;
  background: #fafbfc;
  border-bottom: 1px solid #ebeef5;
}

.rw-page-group-title {
  font-size: 14px;
  font-weight: 600;
  color: #303133;
}

.rw-page-group-meta {
  display: flex;
  align-items: center;
  gap: 8px;
}

.rw-page-code {
  font-size: 12px;
  color: #909399;
}

.rw-action-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(190px, 1fr));
  gap: 8px;
  padding: 12px 16px;
}

.rw-action-tile {
  padding: 6px 10px;
  border: 1px solid #ebeef5;
  border-radius: 6px;
  background: #fff;
  transition: all 0.15s ease;
}

.rw-action-tile.is-checked {
  border-color: #b3d8ff;
  background: #f0f9ff;
}

.rw-action-label {
  font-size: 14px;
  color: #303133;
}

.rw-dirty-bar {
  position: sticky;
  bottom: 0;
  z-index: 5;
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
  padding: 12px 20px;
  background: #fff;
  border-top: 1px solid #ebeef5;
  box-shadow: 0 -4px 12px rgba(0, 0, 0, 0.05);
}

.rw-dirty-info {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 14px;
  color: #303133;
}

.rw-diff-add {
  color: #67c23a;
}

.rw-diff-remove {
  color: #f56c6c;
}

.rw-dirty-actions {
  display: flex;
  align-items: center;
  gap: 10px;
}

@media (max-width: 820px) {
  .rw-menu-split {
    grid-template-columns: 1fr;
  }

  .rw-module-nav {
    flex-direction: row;
    overflow-x: auto;
    border-right: none;
    border-bottom: 1px solid #ebeef5;
  }

  .rw-module-btn {
    width: auto;
    flex: none;
  }
}
</style>
