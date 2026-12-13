<template>
  <div class="rw-page">
    <!-- Classic OpsCenter Page Header -->
    <header class="rw-topbar">
      <div class="rw-topbar-left">
        <div class="rw-brand-mark" aria-hidden="true">
          <el-icon><User /></el-icon>
        </div>
        <div>
          <h2 class="rw-title">角色与权限中心</h2>
          <p class="rw-subtitle">统一管理系统角色的功能菜单、主机分组、数据库实例、Kubernetes 授权与成员归属</p>
        </div>
      </div>

      <div class="rw-topbar-right">
        <div class="rw-segmented" role="tablist" aria-label="权限中心视图">
          <button
            type="button"
            role="tab"
            :aria-selected="activeView === 'roles'"
            class="rw-segmented-btn"
            :class="{ 'is-active': activeView === 'roles' }"
            @click="switchView('roles')"
          >
            按角色授权
          </button>
          <button
            type="button"
            role="tab"
            :aria-selected="activeView === 'resources'"
            class="rw-segmented-btn"
            :class="{ 'is-active': activeView === 'resources' }"
            @click="switchView('resources')"
          >
            资源授权反查
          </button>
        </div>

        <el-button
          v-perm="'platform:permissions:manage'"
          class="rw-btn-primary"
          :icon="Plus"
          @click="openCreateRole"
        >
          新增角色
        </el-button>
      </div>
    </header>

    <!-- View 1: Classic Two-Card Master-Detail Role Authorization Workbench -->
    <section v-if="activeView === 'roles'" class="rw-shell">
      <RoleListRail
        :roles="roles"
        :selected-id="selectedRoleId"
        :loading="loadingRoles"
        @select="handleSelectRole"
      />

      <main class="rw-main" aria-label="角色授权工作区">
        <template v-if="selectedRole">
          <!-- Role identity header -->
          <div class="rw-role-header">
            <div class="rw-role-identity">
              <div class="rw-role-title-row">
                <el-icon class="rw-role-title-icon"><UserFilled /></el-icon>
                <h3 class="rw-role-title">{{ selectedRole.name }}</h3>
                <el-tag size="small" type="info" effect="plain">{{ selectedRole.code }}</el-tag>
                <el-tag
                  size="small"
                  :type="selectedRole.status === 1 ? 'success' : 'danger'"
                  effect="dark"
                >
                  {{ selectedRole.status === 1 ? '启用' : '禁用' }}
                </el-tag>
              </div>
              <p class="rw-role-desc">{{ selectedRole.description || '暂无角色描述' }}</p>
            </div>

            <div v-if="canManagePermissions" class="rw-role-actions">
              <el-button :icon="Edit" @click="openEditRole(selectedRole)">编辑信息</el-button>
              <el-button
                v-if="selectedRole.code !== 'admin'"
                :loading="togglingStatus"
                @click="toggleRoleStatus(selectedRole)"
              >
                {{ selectedRole.status === 1 ? '停用角色' : '启用角色' }}
              </el-button>
              <el-button
                v-if="selectedRole.code !== 'admin'"
                type="danger"
                plain
                :icon="Delete"
                @click="handleDeleteRole(selectedRole)"
              >
                删除
              </el-button>
            </div>
          </div>

          <el-alert
            v-if="selectedRole.status !== 1"
            title="该角色当前已停用，其成员不会继承下方任何权限；已有授权配置已保留，重新启用后立即生效。"
            type="warning"
            :closable="false"
            show-icon
            class="rw-banner"
          />

          <el-alert
            v-else-if="selectedRole.code === 'admin'"
            title="超级管理员默认拥有平台全量管理能力，且不可停用或删除；系统始终保留至少一名启用的管理员账号。"
            type="info"
            :closable="false"
            show-icon
            class="rw-banner"
          />

          <!-- Standard Element Plus Tabs (with OpsCenter gold active indicator) -->
          <div class="rw-tabs-wrap">
            <el-tabs :model-value="activeTab" class="rw-el-tabs" @tab-change="name => switchTab(String(name) as DomainTab)">
              <el-tab-pane v-for="tab in domainTabs" :key="tab.key" :name="tab.key">
                <template #label>
                  <span class="rw-tab-label">
                    <span>{{ tab.label }}</span>
                    <el-tag size="small" type="info" effect="plain" class="rw-tab-count rw-nums">{{ tab.count }}</el-tag>
                  </span>
                </template>
              </el-tab-pane>
            </el-tabs>
          </div>

          <!-- Domain content plane (full width, zero right-side drawer) -->
          <div class="rw-domain-body">
            <RoleMenuMatrix
              v-if="activeTab === 'menus'"
              ref="menuMatrixRef"
              :key="`menus-${selectedRoleId}`"
              :role-id="selectedRoleId!"
              :can-manage="canManagePermissions"
              @changed="refreshRolesQuietly"
              @dirty-change="menuDirty = $event"
            />
            <RoleHostGrants
              v-else-if="activeTab === 'hosts'"
              :key="`hosts-${selectedRoleId}`"
              :role-id="selectedRoleId!"
              :can-manage="canManagePermissions"
              @changed="refreshRolesQuietly"
            />
            <RoleDatabaseGrants
              v-else-if="activeTab === 'databases'"
              :key="`db-${selectedRoleId}`"
              :role-id="selectedRoleId!"
              :can-manage="canManagePermissions"
              @changed="refreshRolesQuietly"
            />
            <RoleKubernetesGrants
              v-else-if="activeTab === 'kubernetes'"
              :key="`k8s-${selectedRoleId}`"
              :role-id="selectedRoleId!"
              :role-enabled="selectedRole.status === 1"
              :can-manage="canManagePermissions"
              @changed="refreshRolesQuietly"
            />
            <RoleMembersPanel
              v-else-if="activeTab === 'members'"
              :key="`members-${selectedRoleId}`"
              :role-id="selectedRoleId!"
              :role-name="selectedRole.name"
              :can-manage="canManagePermissions"
              @changed="refreshRolesQuietly"
            />
          </div>
        </template>

        <div v-else class="rw-empty-main">
          <el-empty :description="loadingRoles ? '正在加载角色列表...' : '请选择左侧角色或新增角色以配置权限'" />
        </div>
      </main>
    </section>

    <!-- View 2: Cross-Role Resource Reverse Lookup -->
    <ResourceReverseLookup
      v-else
      :domain="reverseDomain"
      @update:domain="handleReverseDomainChange"
      @configure-role="jumpToRoleTab"
    />

    <!-- Create / Edit Role Dialog -->
    <el-dialog
      v-model="roleDialogVisible"
      :title="isEditRole ? '编辑角色' : '新增角色'"
      width="min(560px, 94vw)"
      :close-on-click-modal="false"
      destroy-on-close
      @close="resetRoleForm"
    >
      <el-form ref="roleFormRef" :model="roleForm" :rules="roleRules" label-width="100px">
        <el-form-item label="角色名称" prop="name">
          <el-input v-model="roleForm.name" placeholder="请输入角色名称" />
        </el-form-item>

        <el-form-item label="角色编码" prop="code">
          <el-input v-model="roleForm.code" :disabled="editingPlatformAdmin" placeholder="请输入角色编码" />
        </el-form-item>

        <el-form-item label="显示顺序" prop="sort">
          <el-input-number v-model="roleForm.sort" :min="0" />
        </el-form-item>

        <el-form-item label="描述" prop="description">
          <el-input
            v-model="roleForm.description"
            type="textarea"
            :rows="3"
            placeholder="请输入角色描述"
          />
        </el-form-item>

        <el-form-item label="状态" prop="status">
          <el-radio-group v-model="roleForm.status">
            <el-radio :value="1">启用</el-radio>
            <el-radio :value="0" :disabled="editingPlatformAdmin">禁用</el-radio>
          </el-radio-group>
        </el-form-item>
      </el-form>

      <template #footer>
        <el-button :disabled="submittingRole" @click="roleDialogVisible = false">取消</el-button>
        <el-button class="rw-btn-primary" :loading="submittingRole" @click="submitRoleForm">
          确定
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox, type FormInstance, type FormRules } from 'element-plus'
import { Delete, Edit, Plus, User, UserFilled } from '@element-plus/icons-vue'
import { createRole, deleteRole, getRoleList, updateRole, type RoleSummary } from '@/api/role'
import { usePermissionStore } from '@/stores/permission'
import RoleListRail from './roles/RoleListRail.vue'
import RoleMenuMatrix from './roles/RoleMenuMatrix.vue'
import RoleHostGrants from './roles/RoleHostGrants.vue'
import RoleDatabaseGrants from './roles/RoleDatabaseGrants.vue'
import RoleKubernetesGrants from './roles/RoleKubernetesGrants.vue'
import RoleMembersPanel from './roles/RoleMembersPanel.vue'
import ResourceReverseLookup, { type ReverseDomain } from './roles/ResourceReverseLookup.vue'
import './roles/roleWorkbench.css'

type WorkbenchView = 'roles' | 'resources'
type DomainTab = 'menus' | 'hosts' | 'databases' | 'kubernetes' | 'members'

const validTabs: DomainTab[] = ['menus', 'hosts', 'databases', 'kubernetes', 'members']
const validDomains: ReverseDomain[] = ['hosts', 'databases', 'kubernetes']

const route = useRoute()
const router = useRouter()
const permissionStore = usePermissionStore()
const canManagePermissions = computed(() => permissionStore.has('platform:permissions:manage'))

const loadingRoles = ref(false)
const roles = ref<RoleSummary[]>([])
const selectedRoleId = ref<number>()
const activeView = ref<WorkbenchView>('roles')
const activeTab = ref<DomainTab>('menus')
const reverseDomain = ref<ReverseDomain>('hosts')
const menuDirty = ref(false)
const menuMatrixRef = ref<InstanceType<typeof RoleMenuMatrix>>()
const togglingStatus = ref(false)

const roleDialogVisible = ref(false)
const isEditRole = ref(false)
const editingPlatformAdmin = ref(false)
const submittingRole = ref(false)
const roleFormRef = ref<FormInstance>()

const roleForm = reactive({
  id: 0,
  name: '',
  code: '',
  description: '',
  status: 1,
  sort: 0,
})

const roleRules: FormRules = {
  name: [
    { required: true, message: '请输入角色名称', trigger: 'blur' },
    { min: 2, max: 50, message: '角色名称长度在 2 到 50 个字符', trigger: 'blur' },
  ],
  code: [
    { required: true, message: '请输入角色编码', trigger: 'blur' },
    { min: 2, max: 50, message: '角色编码长度在 2 到 50 个字符', trigger: 'blur' },
  ],
}

const roleIdOf = (role: RoleSummary) => Number(role.ID ?? role.id ?? 0)

const selectedRole = computed(() =>
  roles.value.find(role => roleIdOf(role) === selectedRoleId.value),
)

const domainTabs = computed(() => {
  const role = selectedRole.value
  return [
    { key: 'menus' as const, label: '功能菜单与动作', count: role?.menuCount ?? 0 },
    { key: 'hosts' as const, label: '主机与分组', count: role?.assetGrantCount ?? 0 },
    { key: 'databases' as const, label: '数据库实例', count: role?.databaseGrantCount ?? 0 },
    { key: 'kubernetes' as const, label: 'Kubernetes', count: role?.k8sGrantCount ?? 0 },
    { key: 'members' as const, label: '角色成员', count: role?.userCount ?? 0 },
  ]
})

function syncQuery() {
  const query: Record<string, string> = {}
  if (activeView.value === 'resources') {
    query.view = 'resources'
    query.domain = reverseDomain.value
  } else {
    if (selectedRoleId.value) query.roleId = String(selectedRoleId.value)
    if (activeTab.value !== 'menus') query.tab = activeTab.value
  }
  const current = route.query
  const same =
    String(current.view || '') === (query.view || '') &&
    String(current.roleId || '') === (query.roleId || '') &&
    String(current.tab || '') === (query.tab || '') &&
    String(current.domain || '') === (query.domain || '')
  if (!same) {
    void router.replace({ path: '/roles', query })
  }
}

function hydrateFromRoute() {
  const viewParam = String(route.query.view || '')
  activeView.value = viewParam === 'resources' ? 'resources' : 'roles'

  const tabParam = String(route.query.tab || '') as DomainTab
  if (validTabs.includes(tabParam)) {
    activeTab.value = tabParam
  }

  const domainParam = String(route.query.domain || '') as ReverseDomain
  if (validDomains.includes(domainParam)) {
    reverseDomain.value = domainParam
  }

  const queryRoleId = Number(route.query.roleId)
  if (Number.isInteger(queryRoleId) && queryRoleId > 0 && roles.value.some(r => roleIdOf(r) === queryRoleId)) {
    selectedRoleId.value = queryRoleId
  }
}

async function confirmDiscardIfDirty(): Promise<boolean> {
  if (!menuDirty.value) return true
  try {
    await ElMessageBox.confirm(
      '当前角色的「功能菜单与动作」有未保存的修改，切换后将放弃这些修改。确认继续？',
      '提示',
      { type: 'warning', confirmButtonText: '放弃并切换', cancelButtonText: '留在当前页' },
    )
    menuDirty.value = false
    return true
  } catch {
    return false
  }
}

async function loadRoles(preferredRoleId?: number) {
  loadingRoles.value = true
  try {
    const res = await getRoleList({ page: 1, pageSize: 200 })
    roles.value = res.list || []
    const requested = preferredRoleId ?? Number(route.query.roleId)
    if (requested && roles.value.some(r => roleIdOf(r) === requested)) {
      selectedRoleId.value = requested
    } else if (selectedRoleId.value && roles.value.some(r => roleIdOf(r) === selectedRoleId.value)) {
      // keep current selection
    } else {
      selectedRoleId.value = roles.value[0] ? roleIdOf(roles.value[0]) : undefined
    }
    syncQuery()
  } catch {
    ElMessage.error('获取角色列表失败')
  } finally {
    loadingRoles.value = false
  }
}

async function refreshRolesQuietly() {
  try {
    const res = await getRoleList({ page: 1, pageSize: 200 })
    roles.value = res.list || []
  } catch {
    // non-fatal background refresh
  }
}

async function handleSelectRole(roleId: number) {
  if (roleId === selectedRoleId.value) return
  if (!await confirmDiscardIfDirty()) return
  selectedRoleId.value = roleId
  syncQuery()
}

async function switchTab(tab: DomainTab) {
  if (tab === activeTab.value || !validTabs.includes(tab)) return
  if (!await confirmDiscardIfDirty()) return
  activeTab.value = tab
  syncQuery()
}

async function switchView(view: WorkbenchView) {
  if (view === activeView.value) return
  if (!await confirmDiscardIfDirty()) return
  activeView.value = view
  syncQuery()
}

function handleReverseDomainChange(domain: ReverseDomain) {
  reverseDomain.value = domain
  syncQuery()
}

async function jumpToRoleTab(roleId: number, tab: 'hosts' | 'databases' | 'kubernetes') {
  if (!roles.value.some(r => roleIdOf(r) === roleId)) {
    await loadRoles(roleId)
  }
  selectedRoleId.value = roleId
  activeTab.value = tab
  activeView.value = 'roles'
  syncQuery()
}

function resetRoleForm() {
  roleForm.id = 0
  roleForm.name = ''
  roleForm.code = ''
  roleForm.description = ''
  roleForm.status = 1
  roleForm.sort = 0
  roleFormRef.value?.clearValidate()
}

function openCreateRole() {
  resetRoleForm()
  isEditRole.value = false
  editingPlatformAdmin.value = false
  roleDialogVisible.value = true
}

function openEditRole(role: RoleSummary) {
  Object.assign(roleForm, {
    id: roleIdOf(role),
    name: role.name,
    code: role.code,
    description: role.description || '',
    status: role.status,
    sort: role.sort || 0,
  })
  isEditRole.value = true
  editingPlatformAdmin.value = role.code === 'admin'
  roleDialogVisible.value = true
}

async function submitRoleForm() {
  if (!roleFormRef.value) return
  const valid = await roleFormRef.value.validate().catch(() => false)
  if (!valid) return

  submittingRole.value = true
  try {
    if (isEditRole.value) {
      await updateRole(roleForm.id, { ...roleForm })
      ElMessage.success('更新成功')
      roleDialogVisible.value = false
      await loadRoles(roleForm.id)
    } else {
      const created: any = await createRole({ ...roleForm })
      ElMessage.success('创建成功')
      roleDialogVisible.value = false
      const createdId = Number(created?.ID ?? created?.id ?? 0) || undefined
      activeView.value = 'roles'
      await loadRoles(createdId)
    }
  } catch (error: any) {
    ElMessage.error(error?.message || (isEditRole.value ? '更新失败' : '创建失败'))
  } finally {
    submittingRole.value = false
  }
}

async function toggleRoleStatus(role: RoleSummary) {
  const nextStatus = role.status === 1 ? 0 : 1
  const verb = nextStatus === 1 ? '启用' : '停用'
  try {
    await ElMessageBox.confirm(
      nextStatus === 0
        ? `确定停用角色「${role.name}」？停用后该角色所有成员将立即失去该角色授予的平台与集群权限。`
        : `确定重新启用角色「${role.name}」？启用后原有授权规则将重新生效。`,
      `${verb}角色`,
      { type: 'warning', confirmButtonText: `确认${verb}`, cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  togglingStatus.value = true
  try {
    const id = roleIdOf(role)
    await updateRole(id, {
      id,
      name: role.name,
      code: role.code,
      description: role.description || '',
      sort: role.sort || 0,
      status: nextStatus,
    })
    ElMessage.success(`角色已${verb}`)
    await loadRoles(id)
  } catch (error: any) {
    ElMessage.error(error?.message || `${verb}角色失败`)
  } finally {
    togglingStatus.value = false
  }
}

async function handleDeleteRole(role: RoleSummary) {
  try {
    await ElMessageBox.confirm(
      `确定要删除角色「${role.name}」吗？删除将同步清理该角色的菜单、成员及 Kubernetes 角色模板绑定。`,
      '提示',
      { type: 'warning', confirmButtonText: '确定', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  try {
    const id = roleIdOf(role)
    await deleteRole(id)
    ElMessage.success('删除成功')
    menuDirty.value = false
    if (selectedRoleId.value === id) selectedRoleId.value = undefined
    await loadRoles()
  } catch (error: any) {
    ElMessage.error(error?.message || '删除失败')
  }
}

watch(() => route.query, hydrateFromRoute)

onMounted(() => {
  hydrateFromRoute()
  void loadRoles()
})
</script>

<style scoped>
.rw-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  background: #fff;
  border-radius: 12px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  overflow: hidden;
}

.rw-role-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px 20px;
  padding: 18px 20px 14px;
  border-bottom: 1px solid #ebeef5;
}

.rw-role-identity {
  min-width: 0;
  flex: 1;
}

.rw-role-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.rw-role-title-icon {
  font-size: 20px;
  color: #409eff;
}

.rw-role-title {
  margin: 0;
  font-size: 18px;
  font-weight: 600;
  color: #303133;
  line-height: 1.3;
}

.rw-role-desc {
  margin: 6px 0 0;
  font-size: 13px;
  color: #606266;
  line-height: 1.5;
}

.rw-role-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.rw-role-actions .el-button + .el-button {
  margin-left: 0;
}

.rw-tabs-wrap {
  padding: 0 20px;
  background: #fff;
}

.rw-el-tabs :deep(.el-tabs__header) {
  margin-bottom: 0;
}

.rw-tab-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.rw-tab-count {
  padding: 0 6px;
  height: 20px;
  line-height: 18px;
  font-size: 12px;
}

.rw-domain-body {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-width: 0;
}

.rw-empty-main {
  display: grid;
  place-items: center;
  min-height: 360px;
}
</style>
