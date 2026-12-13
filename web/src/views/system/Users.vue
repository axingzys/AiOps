<template>
  <div class="ug-page">
    <!-- OpsCenter 统一黑金页头 -->
    <header class="ug-topbar">
      <div class="ug-topbar-left">
        <div class="ug-brand-mark" aria-hidden="true">
          <el-icon><UserFilled /></el-icon>
        </div>
        <div>
          <h2 class="ug-title">用户管理</h2>
          <p class="ug-subtitle">统一管理平台账号生命周期、部门组织归属、角色授权、两步验证与会话安全</p>
        </div>
      </div>

      <div class="ug-topbar-right">
        <el-button
          v-if="canOpenRolesPage"
          plain
          :icon="Key"
          @click="jumpToRoles()"
        >
          角色与权限中心
        </el-button>
        <el-button
          v-if="canManageUsers"
          class="ug-btn-primary"
          :icon="Plus"
          @click="handleOpenCreate()"
        >
          新增用户
        </el-button>
      </div>
    </header>

    <!-- 左右双栏工作台 -->
    <section class="ug-shell">
      <UserNavigationRail
        v-model:perspective="navPerspective"
        v-model:collapsed="railCollapsed"
        :selection="navSelection"
        :departments="departmentTree"
        :roles="roleOptions"
        :facets="facets"
        @select="handleNavSelect"
      />

      <main class="ug-main" aria-label="用户治理列表工作区">
        <!-- 第一排：搜索与过滤工具栏（对齐主机管理视觉节奏） -->
        <div class="ug-toolbar">
          <div class="ug-toolbar-filters">
            <el-input
              v-model="filters.keyword"
              placeholder="搜索用户名 / 真实姓名 / 邮箱 / 手机号..."
              aria-label="搜索用户关键词"
              clearable
              class="ug-search-input"
              @input="scheduleKeywordSearch"
              @clear="reloadFirstPage"
              @keyup.enter="reloadFirstPage"
            >
              <template #prefix><el-icon><Search /></el-icon></template>
            </el-input>

            <el-select
              v-if="navSelection.kind !== 'role' && navSelection.kind !== 'without-role'"
              v-model="filters.roleId"
              placeholder="按角色筛选"
              clearable
              filterable
              class="ug-filter-select"
              @change="reloadFirstPage"
            >
              <el-option
                v-for="role in roleOptions"
                :key="role.ID || role.id"
                :label="role.name"
                :value="Number(role.ID || role.id)"
              />
            </el-select>

            <el-select
              v-model="filters.source"
              placeholder="账号来源"
              clearable
              class="ug-source-select"
              @change="reloadFirstPage"
            >
              <el-option label="本地账号" value="local" />
              <el-option label="LDAP 目录" value="ldap" />
            </el-select>
          </div>

          <div class="ug-toolbar-actions">
            <el-button v-if="hasActiveFilters" :icon="RefreshLeft" @click="resetAllFilters">
              重置筛选
            </el-button>
            <el-button :icon="Refresh" :loading="loading" @click="loadUsers">
              刷新列表
            </el-button>
          </div>
        </div>

        <!-- 第二排：紧贴表格的香槟金状态视图胶囊条 -->
        <div class="ug-posture-strip" role="tablist" aria-label="按账号安全与状态快筛">
          <button
            v-for="pill in posturePills"
            :key="pill.key"
            type="button"
            role="tab"
            class="ug-posture-pill"
            :class="[
              { 'is-active': activePosture === pill.key, 'is-zero': pill.key !== 'all' && pill.count === 0 },
              pill.tone ? `is-tone-${pill.tone}` : '',
            ]"
            :aria-selected="activePosture === pill.key"
            @click="togglePosture(pill.key)"
          >
            <span class="ug-posture-label">{{ pill.label }}</span>
            <span class="ug-posture-count">{{ pill.count }}</span>
          </button>
        </div>

        <!-- 当前左侧选中范围面包屑与部门级联开关 -->
        <div v-if="navSelection.kind !== 'all'" class="ug-scope-bar">
          <div class="ug-scope-left">
            <template v-if="navSelection.kind === 'department'">
              <span class="ug-scope-prefix">当前部门：</span>
              <strong class="ug-scope-path">{{ navSelection.pathLabel }}</strong>
              <el-checkbox
                v-if="navSelection.hasChildren"
                v-model="onlyDirectDept"
                size="small"
                class="ug-direct-toggle"
                @change="reloadFirstPage"
              >
                仅本部门（不含子部门）
              </el-checkbox>
            </template>
            <template v-else-if="navSelection.kind === 'unassigned-dept'">
              <span class="ug-scope-prefix">当前范围：</span>
              <strong class="ug-scope-path">未分配部门的用户</strong>
            </template>
            <template v-else-if="navSelection.kind === 'role'">
              <span class="ug-scope-prefix">当前角色：</span>
              <strong class="ug-scope-path">{{ navSelection.roleName }}</strong>
              <code class="ug-scope-code">{{ navSelection.roleCode }}</code>
            </template>
            <template v-else-if="navSelection.kind === 'without-role'">
              <span class="ug-scope-prefix">当前范围：</span>
              <strong class="ug-scope-path">尚未分配任何角色的用户</strong>
            </template>
          </div>

          <div class="ug-scope-right">
            <button
              v-if="navSelection.kind === 'role' && canOpenRolesPage"
              type="button"
              class="ug-scope-link"
              @click="jumpToRoles(navSelection.roleId)"
            >
              配置该角色权限
            </button>
            <button
              v-if="canManageUsers && (navSelection.kind === 'department' || navSelection.kind === 'role')"
              type="button"
              class="ug-scope-link"
              @click="handleOpenCreate()"
            >
              {{ navSelection.kind === 'department' ? '在此部门新增用户' : '新增此角色用户' }}
            </button>
            <button type="button" class="ug-scope-link is-muted" @click="clearNavSelection">
              查看全部用户
            </button>
          </div>
        </div>

        <!-- 批量治理操作栏 -->
        <div v-if="canManageUsers && selectedRows.length > 0" class="ug-batch-bar" role="region" aria-label="批量用户治理">
          <div class="ug-batch-info">
            <span>已选择 <strong>{{ selectedRows.length }}</strong> 名用户</span>
            <el-button link size="small" @click="clearTableSelection">取消勾选</el-button>
          </div>
          <div class="ug-batch-actions">
            <el-button size="small" :icon="OfficeBuilding" @click="batchDialogsRef?.openBatchDepartment(selectedRows)">
              批量划归部门
            </el-button>
            <el-button size="small" :icon="Key" @click="batchDialogsRef?.openBatchRoles(selectedRows)">
              批量分配角色
            </el-button>
            <el-button size="small" plain type="success" @click="handleBatchStatus(1)">
              批量启用
            </el-button>
            <el-button size="small" plain type="danger" @click="handleBatchStatus(0)">
              批量停用
            </el-button>
          </div>
        </div>

        <!-- 高信息密度用户列表 -->
        <div class="ug-table-wrap">
          <el-table
            ref="tableRef"
            v-loading="loading"
            :data="userList"
            row-key="ID"
            class="ug-table"
            :header-cell-style="{ background: '#f8fafc', color: '#475569', fontWeight: '600' }"
            :empty-text="hasActiveFilters ? '没有符合筛选条件的用户' : '暂无用户记录'"
            @selection-change="handleSelectionChange"
          >
            <el-table-column v-if="canManageUsers" type="selection" width="34" align="center" />

            <!-- 1. 用户身份 -->
            <el-table-column label="用户身份" min-width="202">
              <template #default="{ row }">
                <div class="ug-identity-cell">
                  <div
                    class="ug-avatar"
                    :class="[
                      row.isPlatformAdmin ? 'is-admin' : avatarToneClass(row),
                      { 'is-muted': row.status !== 1 },
                    ]"
                  >
                    <img v-if="row.avatar" :src="row.avatar" :alt="row.username" />
                    <span v-else>{{ avatarInitial(row) }}</span>
                  </div>
                  <div class="ug-identity-body">
                    <div class="ug-identity-primary">
                      <button
                        type="button"
                        class="ug-user-link"
                        :class="{ 'ug-mono': !row.realName }"
                        @click="openUserDrawer(row, 'overview')"
                      >
                        {{ row.realName || row.username }}
                      </button>
                      <span v-if="row.isPlatformAdmin" class="ug-badge is-admin" title="拥有启用的超级管理员角色">
                        超管
                      </span>
                      <span v-if="row.source === 'ldap'" class="ug-badge is-ldap">LDAP</span>
                      <span v-if="resolveUserId(row) === currentUserId" class="ug-badge is-self">当前</span>
                    </div>
                    <div v-if="row.realName" class="ug-identity-secondary">
                      <span class="ug-mono">@{{ row.username }}</span>
                    </div>
                  </div>
                </div>
              </template>
            </el-table-column>

            <!-- 2. 角色与岗位 -->
            <el-table-column label="角色与岗位" min-width="126">
              <template #default="{ row }">
                <div class="ug-roles-cell">
                  <div class="ug-role-tags">
                    <template v-if="row.roles?.length">
                      <button
                        v-for="role in row.roles.slice(0, 2)"
                        :key="role.ID || role.id"
                        type="button"
                        class="ug-role-chip"
                        :class="{
                          'is-admin-chip': role.code === 'admin',
                          'is-disabled-chip': role.status === 0,
                        }"
                        :title="canOpenRolesPage ? `点击查看角色「${role.name}」授权配置` : role.name"
                        @click.stop="canOpenRolesPage ? jumpToRoles(Number(role.ID || role.id)) : filterByRole(role)"
                      >
                        {{ role.name }}
                      </button>
                      <el-tooltip
                        v-if="row.roles.length > 2"
                        :content="row.roles.slice(2).map((r: any) => r.name).join('、')"
                        placement="top"
                      >
                        <span class="ug-role-more">+{{ row.roles.length - 2 }}</span>
                      </el-tooltip>
                    </template>
                    <span v-else class="ug-unassigned-role">未分配角色</span>

                    <button
                      v-if="!row.isPlatformAdmin && totalPersonalGrantCount(row) > 0"
                      type="button"
                      class="ug-personal-chip"
                      :title="personalGrantTooltip(row)"
                      @click.stop="openUserDrawer(row, 'personal')"
                    >
                      +个人授权 {{ totalPersonalGrantCount(row) }}
                    </button>
                  </div>

                  <div v-if="row.positions?.length" class="ug-positions-line" :title="positionNames(row)">
                    岗位：{{ positionNames(row) }}
                  </div>
                </div>
              </template>
            </el-table-column>

            <!-- 3. 部门归属 -->
            <el-table-column label="部门" min-width="82" show-overflow-tooltip>
              <template #default="{ row }">
                <span v-if="row.department?.deptName || row.department?.name" class="ug-dept-text">
                  {{ row.department.deptName || row.department.name }}
                </span>
                <span v-else class="ug-empty-dash" title="未分配部门">—</span>
              </template>
            </el-table-column>

            <!-- 4. 联系方式 -->
            <el-table-column label="联系方式" min-width="144">
              <template #default="{ row }">
                <div v-if="row.email || row.phone" class="ug-contact-cell">
                  <div v-if="row.email" class="ug-contact-line ug-mono" :title="row.email">
                    {{ row.email }}
                  </div>
                  <div v-if="row.phone" class="ug-contact-sub ug-mono">
                    {{ row.phone }}
                  </div>
                </div>
                <span v-else class="ug-empty-dash">—</span>
              </template>
            </el-table-column>

            <!-- 5. 安全与状态 -->
            <el-table-column label="安全与状态" min-width="154">
              <template #default="{ row }">
                <div class="ug-security-cell">
                  <span v-if="row.isLocked" class="ug-status-pill is-locked">
                    <i class="ug-status-dot" />
                    锁定中{{ row.remainingSeconds ? ` ${Math.max(1, Math.ceil(row.remainingSeconds / 60))}m` : '' }}
                  </span>
                  <span v-else class="ug-status-pill" :class="row.status === 1 ? 'is-active' : 'is-disabled'">
                    <i class="ug-status-dot" />
                    {{ row.status === 1 ? '启用' : '已停用' }}
                  </span>

                  <span
                    v-if="row.mfaEnabled"
                    class="ug-mfa-pill is-enrolled"
                    title="已绑定两步验证器"
                  >
                    MFA 已绑
                  </span>
                  <span
                    v-else-if="facets.mfaPolicyEnabled"
                    class="ug-mfa-pill is-missing-warn"
                    title="平台已开启两步验证，该账号尚未绑定"
                  >
                    MFA 未绑
                  </span>
                </div>
              </template>
            </el-table-column>

            <!-- 6. 最后登录 -->
            <el-table-column label="最后登录" min-width="124">
              <template #default="{ row }">
                <div v-if="row.lastLoginAt && formatRelativeLoginTime(row.lastLoginAt).relative !== '从未登录'" class="ug-login-cell">
                  <div
                    class="ug-login-rel"
                    :class="{ 'is-stale': formatRelativeLoginTime(row.lastLoginAt).isStale }"
                  >
                    {{ formatRelativeLoginTime(row.lastLoginAt).relative }}
                  </div>
                  <div class="ug-login-exact ug-mono">
                    {{ formatRelativeLoginTime(row.lastLoginAt).exact }}
                  </div>
                </div>
                <span v-else class="ug-empty-dash" title="尚未产生登录记录">—</span>
              </template>
            </el-table-column>

            <!-- 7. 操作 -->
            <el-table-column label="操作" width="156" fixed="right" align="right">
              <template #default="{ row }">
                <div class="ug-row-actions">
                  <button
                    v-if="canAdministerUsers && row.isLocked"
                    type="button"
                    class="ug-act-btn is-warn"
                    @click="handleUnlock(row)"
                  >
                    解锁
                  </button>
                  <button
                    type="button"
                    class="ug-act-btn"
                    @click="openUserDrawer(row, 'overview')"
                  >
                    详情
                  </button>
                  <button
                    v-if="canManageUsers"
                    type="button"
                    class="ug-act-btn"
                    @click="handleOpenEdit(row)"
                  >
                    编辑
                  </button>

                  <el-dropdown
                    trigger="click"
                    placement="bottom-end"
                    @command="(cmd: string) => handleRowCommand(cmd, row)"
                  >
                    <button
                      type="button"
                      class="ug-more-btn"
                      :aria-label="`${row.username} 更多用户操作`"
                    >
                      <el-icon><MoreFilled /></el-icon>
                    </button>
                    <template #dropdown>
                      <el-dropdown-menu>
                        <el-dropdown-item
                          v-if="canManageUsers && !row.isPlatformAdmin"
                          command="personal"
                        >
                          <el-icon><Setting /></el-icon>
                          个人专属授权（主机 / 功能）
                        </el-dropdown-item>
                        <el-dropdown-item v-if="canViewPermissions" command="permissions">
                          <el-icon><Key /></el-icon>
                          查看生效权限及来源
                        </el-dropdown-item>
                        <el-dropdown-item command="audit">
                          <el-icon><Document /></el-icon>
                          登录与操作轨迹
                        </el-dropdown-item>
                        <el-dropdown-item v-if="canManageUsers" command="clone">
                          <el-icon><CopyDocument /></el-icon>
                          参照此用户新建
                        </el-dropdown-item>
                        <el-dropdown-item
                          v-if="canAdministerUsers"
                          divided
                          command="reset-password"
                          :disabled="row.source === 'ldap'"
                        >
                          <el-icon><Lock /></el-icon>
                          {{ row.source === 'ldap' ? '重置密码（LDAP 托管）' : '重置登录密码' }}
                        </el-dropdown-item>
                        <el-dropdown-item v-if="canAdministerUsers" command="revoke-sessions">
                          <el-icon><SwitchButton /></el-icon>
                          结束登录会话
                        </el-dropdown-item>
                        <el-dropdown-item v-if="canAdministerUsers" command="reset-mfa">
                          <el-icon><Refresh /></el-icon>
                          重置两步验证
                        </el-dropdown-item>
                        <el-dropdown-item
                          v-if="canManageUsers"
                          divided
                          command="toggle-status"
                          :disabled="resolveUserId(row) === currentUserId"
                        >
                          <el-icon><CircleClose v-if="row.status === 1" /><CircleCheck v-else /></el-icon>
                          {{ row.status === 1 ? '停用账号' : '启用账号' }}
                        </el-dropdown-item>
                        <el-dropdown-item
                          v-if="canManageUsers"
                          command="delete"
                          :disabled="resolveUserId(row) === currentUserId"
                          class="ug-danger-item"
                        >
                          <el-icon><Delete /></el-icon>
                          删除账号
                        </el-dropdown-item>
                      </el-dropdown-menu>
                    </template>
                  </el-dropdown>
                </div>
              </template>
            </el-table-column>
          </el-table>
        </div>

        <!-- 分页栏 -->
        <div class="ug-pagination">
          <el-pagination
            v-model:current-page="pagination.page"
            v-model:page-size="pagination.pageSize"
            :total="pagination.total"
            :page-sizes="[10, 20, 50, 100]"
            layout="total, sizes, prev, pager, next, jumper"
            @size-change="reloadFirstPage"
            @current-change="loadUsers"
          />
        </div>
      </main>
    </section>

    <!-- 新建 / 编辑用户弹窗 -->
    <UserFormDialog
      ref="userFormDialogRef"
      :department-tree-options="departmentTreeSelectOptions"
      :roles="roleOptions"
      :positions="positionOptions"
      :template-candidates="userList"
      :password-min-length="facets.passwordMinLength"
      :current-user-id="currentUserId"
      :mfa-policy-enabled="facets.mfaPolicyEnabled"
      :mfa-policy-enforced="facets.mfaPolicyEnforced"
      @saved="handleMutationSaved"
      @show-credential="openCredentialNotice"
    />

    <!-- 批量治理与重置密码弹窗 -->
    <UserBatchDialogs
      ref="batchDialogsRef"
      :department-tree-options="departmentTreeSelectOptions"
      :roles="roleOptions"
      :password-min-length="facets.passwordMinLength"
      :mfa-policy-enabled="facets.mfaPolicyEnabled"
      :mfa-policy-enforced="facets.mfaPolicyEnforced"
      @saved="handleMutationSaved"
      @show-credential="openCredentialNotice"
    />

    <!-- 开户 / 重置密码通知凭证复制弹窗 -->
    <UserCredentialNoticeDialog
      v-model="credentialNoticeVisible"
      :notice="credentialNotice"
    />

    <!-- 用户全景详情工作台抽屉 -->
    <UserDetailDrawer
      ref="detailDrawerRef"
      v-model="drawerVisible"
      :user="drawerUser"
      :initial-tab="drawerInitialTab"
      :current-user-id="currentUserId"
      :can-manage-users="canManageUsers"
      :can-administer-users="canAdministerUsers"
      :can-view-permissions="canViewPermissions"
      :can-open-roles-page="canOpenRolesPage"
      :can-read-login-logs="canReadLoginLogs"
      :can-read-operation-logs="canReadOperationLogs"
      :mfa-policy-enabled="facets.mfaPolicyEnabled"
      :mfa-policy-enforced="facets.mfaPolicyEnforced"
      @edit="handleOpenEdit"
      @unlock="handleUnlock"
      @reset-password="row => batchDialogsRef?.openResetPassword(row)"
      @toggle-status="handleToggleUserStatus"
      @revoke-sessions="row => handleSessionAction(row, false)"
      @reset-mfa="row => handleSessionAction(row, true)"
      @clone-user="row => handleOpenCreate(row)"
      @jump-role="jumpToRoles"
      @personal-grants-changed="loadUsers"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox, type TableInstance } from 'element-plus'
import {
  CircleCheck,
  CircleClose,
  CopyDocument,
  Delete,
  Document,
  Key,
  Lock,
  MoreFilled,
  OfficeBuilding,
  Plus,
  Refresh,
  RefreshLeft,
  Search,
  Setting,
  SwitchButton,
  UserFilled,
} from '@element-plus/icons-vue'
import {
  batchUpdateUserStatus,
  deleteUser,
  formatRelativeLoginTime,
  getUserList,
  resetUserMFA,
  resolveUserId,
  revokeUserSessions,
  unlockUser,
  updateUser,
  type UserGovernanceFacets,
  type UserGovernanceItem,
  type UserListQuery,
  type UserPositionSummary,
  type UserRoleSummary,
} from '@/api/user'
import { getDepartmentTree } from '@/api/department'
import { getAllRoles } from '@/api/role'
import { getPositionList } from '@/api/position'
import { usePermissionStore } from '@/stores/permission'
import { useUserStore } from '@/stores/user'
import UserNavigationRail, {
  type DepartmentTreeNode,
  type UserNavPerspective,
  type UserNavSelection,
} from './users/UserNavigationRail.vue'
import UserFormDialog from './users/UserFormDialog.vue'
import UserBatchDialogs from './users/UserBatchDialogs.vue'
import UserCredentialNoticeDialog, { type CredentialNoticePayload } from './users/UserCredentialNoticeDialog.vue'
import UserDetailDrawer, { type UserDrawerTab } from './users/UserDetailDrawer.vue'

type PostureKey = 'all' | 'active' | 'disabled' | 'locked' | 'mfa-missing' | 'without-role' | 'inactive-30d'

const router = useRouter()
const permissionStore = usePermissionStore()
const userStore = useUserStore()

const currentUserId = computed(() => Number(userStore.userInfo?.ID || userStore.userInfo?.id || 0))
const canAdministerUsers = computed(() => permissionStore.has('platform:administer'))
const canManagePermissions = computed(() => permissionStore.has('platform:permissions:manage'))
const canManageUsers = computed(() => canAdministerUsers.value || canManagePermissions.value)
const canViewPermissions = computed(() => canManagePermissions.value || canAdministerUsers.value)
const canOpenRolesPage = computed(
  () => permissionStore.has('roles') || canManagePermissions.value || canAdministerUsers.value
)
const canReadLoginLogs = computed(() => permissionStore.has('login-logs') || canAdministerUsers.value)
const canReadOperationLogs = computed(() => permissionStore.has('operation-logs') || canAdministerUsers.value)

const loading = ref(false)
const railCollapsed = ref(false)
const navPerspective = ref<UserNavPerspective>('departments')
const navSelection = ref<UserNavSelection>({ kind: 'all' })
const onlyDirectDept = ref(false)
const activePosture = ref<PostureKey>('all')

const departmentTree = ref<DepartmentTreeNode[]>([])
const roleOptions = ref<UserRoleSummary[]>([])
const positionOptions = ref<UserPositionSummary[]>([])
const userList = ref<UserGovernanceItem[]>([])
const selectedRows = ref<UserGovernanceItem[]>([])

const facets = reactive<UserGovernanceFacets>({
  total: 0,
  active: 0,
  disabled: 0,
  locked: 0,
  unassignedDept: 0,
  withoutRole: 0,
  mfaEnabled: 0,
  mfaUnenrolled: 0,
  inactive30d: 0,
  ldap: 0,
  mfaPolicyEnabled: false,
  mfaPolicyEnforced: false,
  passwordMinLength: 6,
})

const filters = reactive({
  keyword: '',
  roleId: undefined as number | undefined,
  source: '' as '' | 'local' | 'ldap',
})

const pagination = reactive({
  page: 1,
  pageSize: 20,
  total: 0,
})

const tableRef = ref<TableInstance>()
const userFormDialogRef = ref<InstanceType<typeof UserFormDialog>>()
const batchDialogsRef = ref<InstanceType<typeof UserBatchDialogs>>()
const detailDrawerRef = ref<InstanceType<typeof UserDetailDrawer>>()

const credentialNoticeVisible = ref(false)
const credentialNotice = ref<CredentialNoticePayload | null>(null)

const drawerVisible = ref(false)
const drawerUser = ref<UserGovernanceItem | null>(null)
const drawerInitialTab = ref<UserDrawerTab>('overview')

const posturePills = computed(() => {
  const pills: Array<{ key: PostureKey; label: string; count: number; tone: string }> = [
    { key: 'all', label: '全部用户', count: facets.total, tone: '' },
    { key: 'active', label: '启用中', count: facets.active, tone: 'emerald' },
    { key: 'disabled', label: '已停用', count: facets.disabled, tone: facets.disabled > 0 ? 'slate' : '' },
    { key: 'locked', label: '登录锁定', count: facets.locked, tone: facets.locked > 0 ? 'amber' : '' },
  ]
  if (facets.mfaPolicyEnabled || facets.mfaEnabled > 0 || activePosture.value === 'mfa-missing') {
    pills.push({
      key: 'mfa-missing',
      label: facets.mfaPolicyEnforced ? '未绑 MFA (强制)' : '未绑 MFA',
      count: facets.mfaUnenrolled,
      tone: facets.mfaPolicyEnabled && facets.mfaUnenrolled > 0 ? 'amber' : '',
    })
  }
  pills.push(
    {
      key: 'without-role',
      label: '未分配角色',
      count: facets.withoutRole,
      tone: facets.withoutRole > 0 ? 'amber' : '',
    },
    { key: 'inactive-30d', label: '30天未活跃', count: facets.inactive30d, tone: '' }
  )
  return pills
})

const departmentTreeSelectOptions = computed(() => {
  const convert = (nodes: DepartmentTreeNode[]): Array<{ id: number; label: string; children?: any[] }> =>
    nodes.map(n => ({
      id: n.id,
      label: n.deptName || n.name || `部门#${n.id}`,
      children: n.children?.length ? convert(n.children) : [],
    }))
  return convert(departmentTree.value)
})

const hasActiveFilters = computed(
  () =>
    Boolean(filters.keyword.trim()) ||
    Boolean(filters.roleId) ||
    Boolean(filters.source) ||
    activePosture.value !== 'all' ||
    navSelection.value.kind !== 'all'
)

function buildQuery(): UserListQuery {
  const q: UserListQuery = {
    page: pagination.page,
    pageSize: pagination.pageSize,
    keyword: filters.keyword.trim() || undefined,
    source: filters.source || undefined,
  }

  const sel = navSelection.value
  if (sel.kind === 'department') {
    q.departmentId = sel.departmentId
    q.deptScope = onlyDirectDept.value ? 'direct' : 'subtree'
  } else if (sel.kind === 'unassigned-dept') {
    q.deptScope = 'unassigned'
  } else if (sel.kind === 'role') {
    q.roleId = sel.roleId
  } else if (sel.kind === 'without-role') {
    q.withoutRole = true
  }

  if (!q.roleId && !q.withoutRole && filters.roleId) {
    q.roleId = filters.roleId
  }

  switch (activePosture.value) {
    case 'active':
      q.status = 'active'
      break
    case 'disabled':
      q.status = 'disabled'
      break
    case 'locked':
      q.status = 'locked'
      break
    case 'mfa-missing':
      q.mfa = 'disabled'
      break
    case 'without-role':
      q.withoutRole = true
      delete q.roleId
      break
    case 'inactive-30d':
      q.inactive = '30d'
      break
  }

  return q
}

async function loadUsers() {
  loading.value = true
  try {
    const res = await getUserList(buildQuery())
    userList.value = res?.list || []
    pagination.total = res?.total ?? 0
    if (res?.facets) {
      Object.assign(facets, res.facets)
    } else {
      facets.total = pagination.total
    }
    if (drawerVisible.value && drawerUser.value) {
      const updated = userList.value.find(u => resolveUserId(u) === resolveUserId(drawerUser.value))
      if (updated) drawerUser.value = updated
    }
  } catch {
    // request helper displays errors
  } finally {
    loading.value = false
  }
}

async function loadDepartmentTree() {
  try {
    const res = await getDepartmentTree()
    departmentTree.value = Array.isArray(res) ? res : []
  } catch {
    departmentTree.value = []
  }
}

async function loadRoleOptions() {
  try {
    const res = await getAllRoles()
    roleOptions.value = Array.isArray(res) ? res : []
  } catch {
    roleOptions.value = []
  }
}

async function loadPositionOptions() {
  try {
    const res = await getPositionList({ page: 1, pageSize: 500 })
    positionOptions.value = res?.list || []
  } catch {
    positionOptions.value = []
  }
}

async function handleMutationSaved() {
  clearTableSelection()
  await Promise.all([loadUsers(), loadDepartmentTree(), loadRoleOptions()])
  if (drawerVisible.value) {
    void detailDrawerRef.value?.refreshDetail()
  }
}

function reloadFirstPage() {
  pagination.page = 1
  void loadUsers()
}

let searchTimer: ReturnType<typeof setTimeout> | undefined
function scheduleKeywordSearch() {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    reloadFirstPage()
  }, 260)
}

onBeforeUnmount(() => {
  if (searchTimer) clearTimeout(searchTimer)
})

function handleNavSelect(sel: UserNavSelection) {
  navSelection.value = sel
  onlyDirectDept.value = false
  if (sel.kind === 'role' || sel.kind === 'without-role') {
    filters.roleId = undefined
    if (activePosture.value === 'without-role' && sel.kind === 'role') {
      activePosture.value = 'all'
    }
  }
  reloadFirstPage()
}

function clearNavSelection() {
  navSelection.value = { kind: 'all' }
  onlyDirectDept.value = false
  reloadFirstPage()
}

function togglePosture(key: PostureKey) {
  activePosture.value = activePosture.value === key ? 'all' : key
  if (activePosture.value === 'without-role' && navSelection.value.kind === 'role') {
    navSelection.value = { kind: 'all' }
  }
  reloadFirstPage()
}

function resetAllFilters() {
  filters.keyword = ''
  filters.roleId = undefined
  filters.source = ''
  activePosture.value = 'all'
  navSelection.value = { kind: 'all' }
  onlyDirectDept.value = false
  reloadFirstPage()
}

function filterByRole(role: UserRoleSummary) {
  const rid = Number(role.ID || role.id)
  if (!rid) return
  filters.roleId = rid
  reloadFirstPage()
}

function handleSelectionChange(rows: UserGovernanceItem[]) {
  selectedRows.value = rows
}

function clearTableSelection() {
  selectedRows.value = []
  tableRef.value?.clearSelection()
}

function avatarInitial(row: UserGovernanceItem): string {
  const s = (row.realName || row.username || '?').trim()
  return s.slice(0, 1).toUpperCase()
}

function avatarToneClass(row: UserGovernanceItem): string {
  const seed = row.username || String(resolveUserId(row))
  let hash = 0
  for (let i = 0; i < seed.length; i++) {
    hash = (hash * 31 + seed.charCodeAt(i)) | 0
  }
  const idx = Math.abs(hash) % 5
  return `is-tone-${idx}`
}

function positionNames(row: UserGovernanceItem): string {
  return (row.positions || []).map(p => p.postName).filter(Boolean).join('、')
}

function totalPersonalGrantCount(row: UserGovernanceItem): number {
  return (row.personalHostGrantCount || 0) + (row.personalMenuGrantCount || 0)
}

function personalGrantTooltip(row: UserGovernanceItem): string {
  const parts: string[] = []
  if (row.personalHostGrantCount) parts.push(`${row.personalHostGrantCount} 条个人主机授权`)
  if (row.personalMenuGrantCount) parts.push(`${row.personalMenuGrantCount} 项附加功能权限`)
  return `已配置 ${parts.join('、')}，点击管理`
}

function handleOpenCreate(templateUser?: UserGovernanceItem) {
  const sel = navSelection.value
  userFormDialogRef.value?.openCreate({
    departmentId: sel.kind === 'department' ? sel.departmentId : null,
    roleId: sel.kind === 'role' ? sel.roleId : filters.roleId || null,
    templateUser,
  })
}

function handleOpenEdit(row: UserGovernanceItem) {
  userFormDialogRef.value?.openEdit(row)
}

function openCredentialNotice(payload: CredentialNoticePayload) {
  credentialNotice.value = payload
  credentialNoticeVisible.value = true
}

function openUserDrawer(row: UserGovernanceItem, tab: UserDrawerTab = 'overview') {
  drawerUser.value = row
  drawerInitialTab.value = tab
  drawerVisible.value = true
}

function jumpToRoles(roleId?: number) {
  if (roleId) {
    void router.push({ path: '/roles', query: { roleId: String(roleId) } })
  } else {
    void router.push({ path: '/roles' })
  }
}

async function handleUnlock(row: UserGovernanceItem) {
  try {
    await ElMessageBox.confirm(`确认立即解除账号「${row.username}」的登录防爆破锁定？`, '解除登录锁定', {
      type: 'warning',
    })
  } catch {
    return
  }
  await unlockUser(resolveUserId(row))
  ElMessage.success('账号已解除锁定')
  await handleMutationSaved()
}

async function handleSessionAction(row: UserGovernanceItem, isResetMFA: boolean) {
  const title = isResetMFA ? '重置两步验证' : '结束登录会话'
  const msg = isResetMFA
    ? `重置「${row.username}」的两步验证将清除验证器密钥与全部信任设备，并强制该账号重新登录。是否继续？`
    : `结束「${row.username}」的当前浏览器会话，并主动断开正在进行的 SSH / 远程桌面连接。是否继续？`
  try {
    await ElMessageBox.confirm(msg, title, { type: 'warning' })
  } catch {
    return
  }
  const uid = resolveUserId(row)
  if (isResetMFA) await resetUserMFA(uid)
  else await revokeUserSessions(uid)
  ElMessage.success(`${title}已执行`)
  await handleMutationSaved()
}

async function handleToggleUserStatus(row: UserGovernanceItem) {
  const uid = resolveUserId(row)
  if (uid === currentUserId.value) {
    ElMessage.warning('不能停用当前正在登录的账号')
    return
  }
  const nextStatus = row.status === 1 ? 0 : 1
  const verb = nextStatus === 1 ? '启用' : '停用'
  const msg =
    nextStatus === 0
      ? `确定停用账号「${row.username}」？停用后将立即吊销该账号的所有在线会话、断开活跃终端连接并冻结访问权限（历史审计记录保留）。`
      : `确定重新启用账号「${row.username}」？启用后该账号原有角色权限将恢复生效。`
  try {
    await ElMessageBox.confirm(msg, `${verb}账号`, {
      type: 'warning',
      confirmButtonText: `确认${verb}`,
    })
  } catch {
    return
  }
  await updateUser(uid, { status: nextStatus })
  ElMessage.success(`账号已${verb}`)
  await handleMutationSaved()
}

async function handleDeleteUser(row: UserGovernanceItem) {
  const uid = resolveUserId(row)
  if (uid === currentUserId.value) {
    ElMessage.warning('不能删除当前正在登录的账号')
    return
  }
  try {
    await ElMessageBox.confirm(
      `确定永久删除账号「${row.username}」吗？若仅需冻结离职人员访问并保留完整归属信息，建议优先使用「停用账号」。`,
      '删除账号确认',
      {
        type: 'warning',
        confirmButtonText: '确认删除',
        cancelButtonText: '取消',
      }
    )
  } catch {
    return
  }
  await deleteUser(uid)
  ElMessage.success('账号已删除')
  if (drawerVisible.value && resolveUserId(drawerUser.value) === uid) {
    drawerVisible.value = false
  }
  await handleMutationSaved()
}

async function handleBatchStatus(nextStatus: 0 | 1) {
  const verb = nextStatus === 1 ? '启用' : '停用'
  if (nextStatus === 0 && selectedRows.value.some(u => resolveUserId(u) === currentUserId.value)) {
    ElMessage.warning('勾选列表中包含当前登录账号，请先取消勾选自己后再批量停用')
    return
  }
  const ids = selectedRows.value.map(resolveUserId).filter(id => id > 0)
  if (!ids.length) return

  const msg =
    nextStatus === 0
      ? `确定批量停用已勾选的 ${ids.length} 个账号？停用将同步吊销这些账号的在线会话并冻结全部访问权限。`
      : `确定批量启用已勾选的 ${ids.length} 个账号？`
  try {
    await ElMessageBox.confirm(msg, `批量${verb}账号`, {
      type: 'warning',
      confirmButtonText: `确认批量${verb}`,
    })
  } catch {
    return
  }
  await batchUpdateUserStatus(ids, nextStatus)
  ElMessage.success(`已批量${verb} ${ids.length} 个账号`)
  await handleMutationSaved()
}

function handleRowCommand(command: string, row: UserGovernanceItem) {
  switch (command) {
    case 'personal':
      openUserDrawer(row, 'personal')
      break
    case 'permissions':
      openUserDrawer(row, 'permissions')
      break
    case 'audit':
      openUserDrawer(row, 'audit')
      break
    case 'clone':
      handleOpenCreate(row)
      break
    case 'reset-password':
      batchDialogsRef.value?.openResetPassword(row)
      break
    case 'revoke-sessions':
      void handleSessionAction(row, false)
      break
    case 'reset-mfa':
      void handleSessionAction(row, true)
      break
    case 'toggle-status':
      void handleToggleUserStatus(row)
      break
    case 'delete':
      void handleDeleteUser(row)
      break
  }
}

onMounted(() => {
  if (!userStore.userInfo && userStore.isLogin) {
    void userStore.getProfile().catch(() => {})
  }
  void loadDepartmentTree()
  void loadRoleOptions()
  void loadPositionOptions()
  void loadUsers()
})
</script>

<style scoped>
.ug-page {
  display: flex;
  flex-direction: column;
  gap: 12px;
  color: #0f172a;
}

/* OpsCenter 标准黑金顶栏 */
.ug-topbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 14px;
  padding: 16px 20px;
  background: #fff;
  border-radius: 10px;
  border: 1px solid #ebeef5;
  box-shadow: 0 2px 12px rgba(15, 23, 42, 0.04);
}

.ug-topbar-left {
  display: flex;
  align-items: center;
  gap: 14px;
  min-width: 0;
}

.ug-brand-mark {
  width: 46px;
  height: 46px;
  flex-shrink: 0;
  border-radius: 10px;
  background: linear-gradient(135deg, #000000 0%, #1e293b 100%);
  border: 1px solid #d4af37;
  color: #d4af37;
  font-size: 21px;
  display: flex;
  align-items: center;
  justify-content: center;
}

.ug-title {
  margin: 0;
  font-size: 19px;
  font-weight: 600;
  color: #0f172a;
  line-height: 1.3;
}

.ug-subtitle {
  margin: 3px 0 0;
  font-size: 13px;
  color: #64748b;
  line-height: 1.4;
}

.ug-topbar-right {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.el-button.ug-btn-primary {
  background-color: #000000 !important;
  border-color: #000000 !important;
  color: #ffffff !important;
  border-radius: 8px;
  font-weight: 500;
}

.el-button.ug-btn-primary:hover {
  background-color: #1e293b !important;
  border-color: #1e293b !important;
}

/* 主双栏容器 */
.ug-shell {
  display: flex;
  align-items: stretch;
  gap: 12px;
  min-height: calc(100vh - 210px);
}

.ug-main {
  flex: 1;
  min-width: 0;
  background: #fff;
  border-radius: 10px;
  border: 1px solid #ebeef5;
  box-shadow: 0 2px 12px rgba(15, 23, 42, 0.04);
  padding: 16px 18px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

/* 紧贴表格的清爽现代浅色状态筛选胶囊条 */
.ug-posture-strip {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.ug-posture-pill {
  appearance: none;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #ffffff;
  color: #475569;
  min-height: 31px;
  padding: 4px 11px;
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 7px;
  transition: all 0.16s ease;
}

.ug-posture-pill.is-zero:not(.is-active) {
  opacity: 0.6;
}

.ug-posture-pill:hover {
  border-color: #cbd5e1;
  color: #0f172a;
  background: #f8fafc;
  opacity: 1;
}

.ug-posture-count {
  min-width: 20px;
  padding: 0 6px;
  border-radius: 999px;
  background: #f1f5f9;
  color: #64748b;
  font-size: 11px;
  line-height: 18px;
  text-align: center;
  font-variant-numeric: tabular-nums;
}

.ug-posture-pill.is-tone-amber:not(.is-active) {
  border-color: #fed7aa;
  background: #fffaf5;
}

.ug-posture-pill.is-tone-amber .ug-posture-count {
  background: #ffedd5;
  color: #c2410c;
  font-weight: 600;
}

.ug-posture-pill.is-tone-emerald .ug-posture-count {
  background: #ecfdf5;
  color: #047857;
}

.ug-posture-pill.is-active {
  background: #eff6ff;
  border-color: #93c5fd;
  color: #1d4ed8;
  font-weight: 600;
  box-shadow: 0 0 0 2px rgba(59, 130, 246, 0.08);
}

.ug-posture-pill.is-active .ug-posture-count {
  background: #dbeafe;
  color: #1e40af;
  font-weight: 600;
}

/* 当前范围条 */
.ug-scope-bar {
  padding: 8px 12px;
  border-radius: 8px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
  font-size: 13px;
}

.ug-scope-link {
  appearance: none;
  border: 0;
  padding: 0;
  background: transparent;
  color: #2563eb;
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
}

.ug-scope-link:hover {
  color: #1d4ed8;
  text-decoration: underline;
}

.ug-scope-link.is-muted {
  color: #64748b;
}

.ug-scope-left,
.ug-scope-right {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
}

.ug-scope-prefix {
  color: #64748b;
}

.ug-scope-path {
  color: #0f172a;
}

.ug-scope-code {
  padding: 1px 6px;
  border-radius: 4px;
  background: #e2e8f0;
  color: #475569;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11.5px;
}

.ug-direct-toggle {
  margin-left: 4px;
}

/* 搜索工具栏 */
.ug-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
}

.ug-toolbar-filters {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  flex: 1;
  min-width: 0;
}

.ug-search-input {
  width: 280px;
  max-width: 100%;
}

.ug-filter-select {
  width: 165px;
}

.ug-source-select {
  width: 138px;
}

.ug-toolbar-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

/* 批量治理栏 */
.ug-batch-bar {
  padding: 8px 14px;
  border-radius: 8px;
  background: #eff6ff;
  border: 1px solid #bfdbfe;
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 14px;
}

.ug-batch-info {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 13px;
  color: #1e3a8a;
}

.ug-batch-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.ug-batch-actions .el-button + .el-button {
  margin-left: 0;
}

/* 表格主体 */
.ug-table-wrap {
  flex: 1;
  min-height: 0;
}

.ug-table :deep(.el-table__cell) {
  padding: 9px 0;
}

.ug-table :deep(.cell) {
  padding: 0 8px;
}

.ug-identity-cell {
  display: flex;
  align-items: center;
  gap: 9px;
  min-width: 0;
}

/* 清爽低饱和现代浅色头像体系（彻底去除黑金沉重块） */
.ug-avatar {
  width: 34px;
  height: 34px;
  border-radius: 9px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 13.5px;
  font-weight: 600;
  overflow: hidden;
  background: #eff6ff;
  border: 1px solid #bfdbfe;
  color: #1d4ed8;
}

.ug-avatar img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.ug-avatar.is-tone-0 {
  background: #eff6ff;
  border-color: #bfdbfe;
  color: #1d4ed8;
}

.ug-avatar.is-tone-1 {
  background: #ecfeff;
  border-color: #a5f3fc;
  color: #0e7490;
}

.ug-avatar.is-tone-2 {
  background: #ecfdf5;
  border-color: #a7f3d0;
  color: #047857;
}

.ug-avatar.is-tone-3 {
  background: #f1f5f9;
  border-color: #cbd5e1;
  color: #334155;
}

.ug-avatar.is-tone-4 {
  background: #f5f3ff;
  border-color: #ddd6fe;
  color: #6d28d9;
}

.ug-avatar.is-admin {
  background: linear-gradient(145deg, #eef2ff 0%, #e0e7ff 100%);
  border: 1px solid #c7d2fe;
  color: #3730a3;
  font-weight: 700;
}

.ug-avatar.is-muted {
  opacity: 0.5;
  filter: grayscale(0.6);
}

.ug-identity-body {
  min-width: 0;
  flex: 1;
}

.ug-identity-primary {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
}

.ug-user-link {
  appearance: none;
  border: 0;
  padding: 0;
  background: transparent;
  color: #0f172a;
  font-size: 13.5px;
  font-weight: 600;
  cursor: pointer;
  text-align: left;
  transition: color 0.15s ease;
}

.ug-user-link:hover {
  color: #2563eb;
}

.ug-badge {
  padding: 0 5px;
  border-radius: 4px;
  font-size: 10.5px;
  font-weight: 600;
  line-height: 17px;
  letter-spacing: 0.2px;
  flex-shrink: 0;
}

.ug-badge.is-admin {
  background: #eef2ff;
  border: 1px solid #c7d2fe;
  color: #4338ca;
}

.ug-badge.is-ldap {
  background: #f1f5f9;
  border: 1px solid #cbd5e1;
  color: #475569;
}

.ug-badge.is-self {
  background: #eff6ff;
  border: 1px solid #bfdbfe;
  color: #1d4ed8;
}

.ug-identity-secondary {
  margin-top: 2px;
  display: flex;
  align-items: center;
  gap: 5px;
  font-size: 12px;
  color: #71717a;
}

.ug-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-variant-numeric: tabular-nums;
}

/* 角色与岗位列 */
.ug-roles-cell {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.ug-role-tags {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
}

.ug-role-chip {
  appearance: none;
  border: 1px solid #e2e8f0;
  border-radius: 5px;
  background: #f8fafc;
  color: #334155;
  padding: 2px 8px;
  font-size: 12px;
  line-height: 17px;
  cursor: pointer;
  transition: all 0.15s ease;
}

.ug-role-chip:hover {
  border-color: #93c5fd;
  background: #eff6ff;
  color: #1d4ed8;
}

/* 超管角色采用清爽皇家靛蓝浅色胶囊 */
.ug-role-chip.is-admin-chip {
  background: #eef2ff;
  border-color: #c7d2fe;
  color: #3730a3;
  font-weight: 600;
}

.ug-role-chip.is-admin-chip:hover {
  background: #e0e7ff;
  border-color: #a5b4fc;
  color: #312e81;
}

.ug-role-chip.is-disabled-chip {
  opacity: 0.6;
  text-decoration: line-through;
}

.ug-role-more {
  padding: 1px 6px;
  border-radius: 5px;
  background: #f1f5f9;
  color: #64748b;
  font-size: 11.5px;
  cursor: default;
}

.ug-personal-chip {
  appearance: none;
  border: 1px solid #a5f3fc;
  border-radius: 5px;
  background: #ecfeff;
  color: #0e7490;
  padding: 1px 7px;
  font-size: 11.5px;
  font-weight: 600;
  line-height: 17px;
  cursor: pointer;
  transition: all 0.15s ease;
}

.ug-personal-chip:hover {
  background: #cffafe;
  border-color: #67e8f9;
  color: #155e75;
}

.ug-unassigned-role {
  display: inline-block;
  align-self: flex-start;
  padding: 1px 7px;
  border-radius: 5px;
  background: #fff7ed;
  border: 1px solid #fed7aa;
  color: #c2410c;
  font-size: 11.5px;
}

.ug-positions-line {
  font-size: 11.5px;
  color: #64748b;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* 部门、联系、安全、登录时间列 */
.ug-dept-text {
  font-size: 13px;
  color: #334155;
}

.ug-empty-dash {
  color: #cbd5e1;
  font-size: 13px;
  user-select: none;
}

.ug-contact-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.ug-contact-line {
  font-size: 12.5px;
  color: #27272a;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ug-contact-sub {
  font-size: 11.5px;
  color: #71717a;
}

.ug-security-cell {
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 4px;
}

.ug-status-pill,
.ug-mfa-pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 1px 7px;
  border-radius: 999px;
  font-size: 11.5px;
  line-height: 19px;
  font-weight: 500;
  white-space: nowrap;
}

.ug-status-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  display: inline-block;
}

.ug-status-pill.is-active {
  background: #ecfdf5;
  color: #065f46;
}

.ug-status-pill.is-active .ug-status-dot {
  background: #10b981;
}

.ug-status-pill.is-disabled {
  background: #fef2f2;
  color: #991b1b;
}

.ug-status-pill.is-disabled .ug-status-dot {
  background: #ef4444;
}

.ug-status-pill.is-locked {
  background: #fffbeb;
  color: #92400e;
}

.ug-status-pill.is-locked .ug-status-dot {
  background: #f59e0b;
}

.ug-mfa-pill.is-enrolled {
  background: #ecfeff;
  border: 1px solid #a5f3fc;
  color: #0e7490;
}

.ug-mfa-pill.is-missing-warn {
  background: #fff7ed;
  border: 1px solid #fed7aa;
  color: #c2410c;
}

.ug-login-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.ug-login-rel {
  font-size: 12.5px;
  color: #334155;
}

.ug-login-rel.is-stale {
  color: #94a3b8;
}

.ug-login-exact {
  font-size: 11px;
  color: #94a3b8;
  white-space: nowrap;
}

/* 行内操作：去刺眼亮蓝，统一深石板灰 + 黑金悬停微光 */
.ug-row-actions {
  display: inline-flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: nowrap;
  gap: 3px;
}

.ug-act-btn {
  appearance: none;
  flex-shrink: 0;
  white-space: nowrap;
  border: 1px solid transparent;
  border-radius: 6px;
  background: transparent;
  color: #475569;
  padding: 3px 5px;
  font-size: 12.5px;
  font-weight: 500;
  line-height: 18px;
  cursor: pointer;
  transition: all 0.15s ease;
}

.ug-act-btn:hover {
  background: #eff6ff;
  border-color: #bfdbfe;
  color: #1d4ed8;
}

.ug-act-btn.is-warn {
  background: #fff7ed;
  border-color: #fed7aa;
  color: #c2410c;
}

.ug-act-btn.is-warn:hover {
  background: #ffedd5;
  color: #9a3412;
}

.ug-more-btn {
  appearance: none;
  flex-shrink: 0;
  width: 26px;
  height: 26px;
  border: 1px solid transparent;
  border-radius: 6px;
  background: transparent;
  color: #64748b;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: all 0.15s ease;
}

.ug-more-btn:hover {
  background: #eff6ff;
  border-color: #bfdbfe;
  color: #1d4ed8;
}

:deep(.ug-danger-item) {
  color: var(--el-color-danger);
}

.ug-pagination {
  padding-top: 6px;
  display: flex;
  justify-content: flex-end;
}

@media (max-width: 960px) {
  .ug-shell {
    flex-direction: column;
  }
  .ug-rail:not(.is-collapsed) {
    width: 100% !important;
  }
}
</style>
