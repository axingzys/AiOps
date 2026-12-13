<template>
  <div class="rw-members-panel">
    <div class="rw-domain-toolbar">
      <div class="rw-domain-toolbar-left">
        <el-input
          v-model="keyword"
          placeholder="搜索用户名、姓名或邮箱..."
          clearable
          style="width: 240px"
          aria-label="搜索角色成员"
          @keyup.enter="handleSearch"
          @clear="handleSearch"
        >
          <template #prefix>
            <el-icon><Search /></el-icon>
          </template>
        </el-input>
        <span class="rw-toolbar-note rw-nums">共 {{ total }} 位成员</span>
      </div>
      <div class="rw-domain-toolbar-right">
        <el-button v-if="canManage" class="rw-btn-primary" :icon="Plus" @click="openAddDialog">
          添加成员
        </el-button>
      </div>
    </div>

    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon class="rw-inline-alert" />

    <el-table
      v-loading="loading"
      :data="members"
      class="rw-table"
      stripe
      :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }"
      :empty-text="keyword ? '未找到匹配的成员' : '当前角色暂无绑定成员'"
    >
      <el-table-column label="用户" min-width="210">
        <template #default="{ row }">
          <div class="rw-user-cell">
            <el-avatar :size="36">{{ initialOf(row) }}</el-avatar>
            <div class="rw-user-meta">
              <div class="rw-user-name">
                <span>{{ row.realName || row.username }}</span>
                <el-tag v-if="row.source === 'ldap'" size="small" type="info">LDAP</el-tag>
              </div>
              <div class="rw-user-account">{{ row.username }}</div>
            </div>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="部门" min-width="140">
        <template #default="{ row }">
          {{ row.department?.name || row.department?.deptName || '-' }}
        </template>
      </el-table-column>

      <el-table-column label="邮箱" min-width="180" show-overflow-tooltip>
        <template #default="{ row }">{{ row.email || '-' }}</template>
      </el-table-column>

      <el-table-column label="状态" width="100" align="center">
        <template #default="{ row }">
          <el-tag :type="row.status === 1 ? 'success' : 'danger'" size="small">
            {{ row.status === 1 ? '启用' : '禁用' }}
          </el-tag>
        </template>
      </el-table-column>

      <el-table-column label="操作" width="170" align="center" fixed="right">
        <template #default="{ row }">
          <el-button v-if="canManage" link type="primary" @click="openEffectivePermissions(row)">生效权限</el-button>
          <el-button
            v-if="canManage"
            link
            type="danger"
            :disabled="removingId === userIdOf(row)"
            @click="handleRemove(row)"
          >
            移出角色
          </el-button>
        </template>
      </el-table-column>
    </el-table>

    <div v-if="total > pageSize" class="rw-table-footer">
      <el-pagination
        v-model:current-page="page"
        :page-size="pageSize"
        :total="total"
        layout="total, prev, pager, next"
        @current-change="load"
      />
    </div>

    <el-dialog
      v-model="addDialogVisible"
      :title="`添加成员到「${roleName}」`"
      width="min(560px, 94vw)"
      append-to-body
      :close-on-click-modal="false"
      destroy-on-close
    >
      <el-form label-position="top" @submit.prevent="submitAdd">
        <el-form-item label="选择平台用户" required>
          <el-select
            v-model="selectedUserIds"
            multiple
            filterable
            remote
            reserve-keyword
            :remote-method="searchCandidateUsers"
            :loading="searchingUsers"
            placeholder="输入用户名、姓名或邮箱搜索..."
            style="width: 100%"
          >
            <el-option
              v-for="user in candidateUsers"
              :key="userIdOf(user)"
              :label="`${user.realName || user.username} (${user.username})`"
              :value="userIdOf(user)"
              :disabled="existingMemberIds.has(userIdOf(user))"
            >
              <div class="rw-candidate-option">
                <span>{{ user.realName || user.username }}</span>
                <span class="rw-candidate-sub">
                  {{ user.username }}{{ existingMemberIds.has(userIdOf(user)) ? ' · 已在角色中' : '' }}
                </span>
              </div>
            </el-option>
          </el-select>
        </el-form-item>
        <p class="rw-add-note">添加成员后，该角色已配置的菜单、主机分组、数据库实例及 Kubernetes 授权将立即对其生效。</p>
      </el-form>

      <template #footer>
        <el-button :disabled="adding" @click="addDialogVisible = false">取消</el-button>
        <el-button
          class="rw-btn-primary"
          :disabled="selectedUserIds.length === 0"
          :loading="adding"
          @click="submitAdd"
        >
          确认添加 ({{ selectedUserIds.length }})
        </el-button>
      </template>
    </el-dialog>

    <UserEffectivePermissionDrawer
      v-if="effectiveUser"
      v-model="effectiveDrawerVisible"
      :user-id="effectiveUser.id"
      :username="effectiveUser.username"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Plus, Search } from '@element-plus/icons-vue'
import { assignRoleUsers, getRoleUsers, removeRoleUser, type RoleMemberItem } from '@/api/role'
import { getUserList } from '@/api/user'
import UserEffectivePermissionDrawer from '@/views/system/permissions/UserEffectivePermissionDrawer.vue'

const props = defineProps<{ roleId: number; roleName: string; canManage: boolean }>()
const emit = defineEmits<{ changed: [] }>()

const loading = ref(false)
const error = ref('')
const members = ref<RoleMemberItem[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = 20
const keyword = ref('')
const removingId = ref(0)

const addDialogVisible = ref(false)
const adding = ref(false)
const searchingUsers = ref(false)
const candidateUsers = ref<RoleMemberItem[]>([])
const selectedUserIds = ref<number[]>([])

const effectiveDrawerVisible = ref(false)
const effectiveUser = ref<{ id: number; username: string }>()

let disposed = false
let listEpoch = 0
let searchEpoch = 0

const userIdOf = (user: RoleMemberItem) => Number(user.ID ?? user.id ?? 0)
const initialOf = (user: RoleMemberItem) => (user.realName || user.username || '?').slice(0, 1).toUpperCase()
const existingMemberIds = computed(() => new Set(members.value.map(userIdOf)))

async function load() {
  const epoch = ++listEpoch
  loading.value = true
  error.value = ''
  try {
    const res = await getRoleUsers(props.roleId, {
      page: page.value,
      pageSize,
      keyword: keyword.value.trim() || undefined,
    })
    if (disposed || epoch !== listEpoch) return
    members.value = res.list || []
    total.value = res.total || 0
  } catch (failure: any) {
    if (!disposed && epoch === listEpoch) {
      members.value = []
      error.value = failure?.message || '加载角色成员失败'
    }
  } finally {
    if (!disposed && epoch === listEpoch) loading.value = false
  }
}

function handleSearch() {
  page.value = 1
  void load()
}

async function searchCandidateUsers(query = '') {
  const epoch = ++searchEpoch
  searchingUsers.value = true
  try {
    const res = await getUserList({ page: 1, pageSize: 50, keyword: query })
    if (!disposed && epoch === searchEpoch) {
      candidateUsers.value = res.list || []
    }
  } catch {
    if (!disposed && epoch === searchEpoch) candidateUsers.value = []
  } finally {
    if (!disposed && epoch === searchEpoch) searchingUsers.value = false
  }
}

function openAddDialog() {
  selectedUserIds.value = []
  addDialogVisible.value = true
  void searchCandidateUsers('')
}

async function submitAdd() {
  if (!selectedUserIds.value.length || adding.value) return
  adding.value = true
  try {
    await assignRoleUsers(props.roleId, selectedUserIds.value)
    if (disposed) return
    ElMessage.success(`已添加 ${selectedUserIds.value.length} 位成员`)
    addDialogVisible.value = false
    await load()
    emit('changed')
  } catch (failure: any) {
    ElMessage.error(failure?.message || '添加成员失败')
  } finally {
    if (!disposed) adding.value = false
  }
}

async function handleRemove(user: RoleMemberItem) {
  const uid = userIdOf(user)
  if (!uid || removingId.value) return
  try {
    await ElMessageBox.confirm(
      `将「${user.realName || user.username}」从角色「${props.roleName}」移出？移出后该用户不再继承此角色权限。`,
      '移出角色成员',
      { type: 'warning', confirmButtonText: '确认移出', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  removingId.value = uid
  try {
    await removeRoleUser(props.roleId, uid)
    if (disposed) return
    ElMessage.success('成员已移出角色')
    await load()
    emit('changed')
  } catch (failure: any) {
    ElMessage.error(failure?.message || '移出成员失败')
  } finally {
    if (!disposed) removingId.value = 0
  }
}

function openEffectivePermissions(user: RoleMemberItem) {
  effectiveUser.value = {
    id: userIdOf(user),
    username: user.username,
  }
  effectiveDrawerVisible.value = true
}

watch(() => props.roleId, () => {
  page.value = 1
  keyword.value = ''
  void load()
})

onMounted(load)
onBeforeUnmount(() => { disposed = true })
</script>

<style scoped>
.rw-members-panel {
  display: flex;
  flex-direction: column;
}

.rw-toolbar-note {
  font-size: 13px;
  color: #909399;
}

.rw-inline-alert {
  margin: 12px 20px;
}

.rw-user-cell {
  display: flex;
  align-items: center;
  gap: 10px;
}

.rw-user-meta {
  min-width: 0;
}

.rw-user-name {
  display: flex;
  align-items: center;
  gap: 6px;
  font-weight: 500;
  color: #303133;
}

.rw-user-account {
  font-size: 12px;
  color: #909399;
}

.rw-candidate-option {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.rw-candidate-sub {
  font-size: 12px;
  color: #909399;
}

.rw-add-note {
  margin: 0;
  font-size: 13px;
  color: #606266;
  line-height: 1.5;
}
</style>
