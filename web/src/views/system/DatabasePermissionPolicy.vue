<template>
  <div class="database-policy-controls">
    <el-tag effect="plain">{{ modeLabels[modelValue] }}</el-tag>
    <template v-if="isAdmin">
      <el-button @click="openPreview">权限预演</el-button>
      <el-button
        v-if="modelValue !== 'auto_compat'"
        :loading="saving"
        @click="changeMode('auto_compat')"
      >切回自动兼容</el-button>
      <el-button
        v-if="modelValue !== 'open_compat'"
        type="warning"
        plain
        :loading="saving"
        @click="changeMode('open_compat')"
      >切回开放兼容</el-button>
    </template>
  </div>
  <el-dialog v-model="dialogOpen" title="数据库权限预演" width="min(960px, 94vw)" append-to-body>
    <div class="database-policy-controls">
      <el-select
        v-model="userId"
        filterable
        remote
        :remote-method="loadUsers"
        placeholder="搜索代表性账号"
        style="width: 220px"
        @change="preview = undefined"
      >
        <el-option v-for="user in users" :key="user.id" :label="user.username" :value="user.id" />
      </el-select>
      <el-select
        v-model="instanceId"
        filterable
        remote
        :remote-method="loadInstances"
        placeholder="搜索数据库实例"
        style="width: 240px"
        @change="preview = undefined"
      >
        <el-option v-for="instance in instances" :key="instance.id" :label="instance.name" :value="instance.id" />
      </el-select>
      <el-button type="primary" :disabled="!userId || !instanceId" :loading="loading" @click="runPreview">
        对比白名单模式
      </el-button>
    </div>
    <p class="database-policy-note">预演读取已保存的数据库目录，按账号的功能权限和全局写入开关计算授权。</p>
    <template v-if="preview">
      <p class="database-policy-note">
        当前模式 {{ modeLabels[normalizeDatabasePermissionMode(preview.currentMode)] }}
        · SQL 写入 {{ preview.writeEnabled ? '开启' : '关闭' }}
        · DDL {{ preview.ddlEnabled ? '开启' : '关闭' }}
        <template v-if="preview.instanceStatus === 'disabled'"> · 实例已停用</template>
      </p>
      <el-table :data="preview.rows" max-height="440" border>
        <el-table-column label="数据库" min-width="130">
          <template #default="{ row }">{{ row.databaseName || '实例级' }}</template>
        </el-table-column>
        <el-table-column label="当前允许" min-width="185">
          <template #default="{ row }">{{ row.currentOperations.join('、') || '无' }}</template>
        </el-table-column>
        <el-table-column label="白名单允许" min-width="185">
          <template #default="{ row }">{{ row.whitelistOperations.join('、') || '无' }}</template>
        </el-table-column>
        <el-table-column label="权限变化" min-width="180">
          <template #default="{ row }">
            <div v-if="row.removedOperations.length">移除 {{ row.removedOperations.join('、') }}</div>
            <div v-if="row.addedOperations.length">新增 {{ row.addedOperations.join('、') }}</div>
            <span v-if="!row.removedOperations.length && !row.addedOperations.length">无变化</span>
          </template>
        </el-table-column>
      </el-table>
    </template>
    <template #footer>
      <el-button @click="dialogOpen = false">关闭</el-button>
      <el-button
        v-if="modelValue !== 'whitelist'"
        type="primary"
        :disabled="!preview || loading"
        :loading="saving"
        @click="changeMode('whitelist')"
      >切换全平台白名单模式</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { getDatabasePermissionPreview, listDatabaseInstances, type DatabasePermissionPreview } from '@/api/database'
import { normalizeDatabasePermissionMode, saveDatabasePermissionMode, type DatabasePermissionMode } from '@/api/system'
import { getUserList, resolveUserId } from '@/api/user'
import { usePermissionStore } from '@/stores/permission'

const props = defineProps<{ modelValue: DatabasePermissionMode }>()
const emit = defineEmits<{ 'update:modelValue': [mode: DatabasePermissionMode] }>()
const permissions = usePermissionStore()
const isAdmin = computed(() => permissions.has('database:permissions:manage'))
const modeLabels: Record<DatabasePermissionMode, string> = {
  auto_compat: '自动兼容',
  open_compat: '开放兼容',
  whitelist: '白名单',
}

const dialogOpen = ref(false)
const userId = ref<number>()
const instanceId = ref<number>()
const users = ref<Array<{ id: number; username: string; status: number }>>([])
const instances = ref<Array<{ id: number; name: string }>>([])
const preview = ref<DatabasePermissionPreview>()
const loading = ref(false)
const saving = ref(false)
let userSearch = 0
let instanceSearch = 0

async function loadUsers(keyword: string) {
  const revision = ++userSearch
  try {
    const result = await getUserList({ page: 1, pageSize: 50, keyword })
    if (revision === userSearch) {
      users.value = (result.list ?? [])
        .map(user => ({
          id: resolveUserId(user),
          username: user.username,
          status: Number(user.status ?? 0),
        }))
        .filter(user => user.id > 0 && user.status === 1)
    }
  } catch {
    if (revision === userSearch) users.value = []
  }
}

async function loadInstances(keyword: string) {
  const revision = ++instanceSearch
  try {
    const result = await listDatabaseInstances({ page: 1, pageSize: 50, keyword })
    if (revision === instanceSearch) instances.value = result.list ?? []
  } catch {
    if (revision === instanceSearch) instances.value = []
  }
}

function openPreview() {
  preview.value = undefined
  dialogOpen.value = true
  void loadUsers('')
  void loadInstances('')
}

async function runPreview() {
  const user = userId.value
  const instance = instanceId.value
  if (!user || !instance) return
  loading.value = true
  preview.value = undefined
  try {
    const result = await getDatabasePermissionPreview({ userId: user, instanceId: instance })
    if (dialogOpen.value && user === userId.value && instance === instanceId.value) preview.value = result
  } finally {
    loading.value = false
  }
}

async function changeMode(mode: DatabasePermissionMode) {
  if (saving.value || mode === props.modelValue) return
  if (mode === 'whitelist') {
    try {
      await ElMessageBox.confirm('切换后，所有非管理员账号仅可访问显式授权的数据库实例和库。确认已核对代表性账号？', '切换数据库权限模式', { type: 'warning' })
    } catch {
      return
    }
  }
  saving.value = true
  try {
    const result = await saveDatabasePermissionMode(mode)
    emit('update:modelValue', result.mode)
    dialogOpen.value = false
    ElMessage.success(`数据库权限模式已切换为${modeLabels[result.mode]}`)
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.database-policy-controls {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.database-policy-controls :deep(.el-button + .el-button) {
  margin-left: 0;
}

.database-policy-note {
  margin: 12px 0;
  color: var(--el-text-color-secondary);
}
</style>
