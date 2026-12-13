<template>
  <div class="rw-db-grants">
    <div class="rw-domain-toolbar">
      <div class="rw-domain-toolbar-left">
        <span class="rw-policy-label">全平台策略：</span>
        <DatabasePermissionPolicy
          v-if="policyLoaded"
          v-model="policyMode"
          @update:model-value="handlePolicyModeUpdated"
        />
        <el-tag v-else-if="modeText" effect="plain">{{ modeText }}</el-tag>
      </div>
      <div class="rw-domain-toolbar-right">
        <el-button
          v-if="canManage"
          class="rw-btn-primary"
          :icon="Plus"
          :disabled="loading || Boolean(error)"
          @click="openEditor()"
        >
          添加实例授权
        </el-button>
      </div>
    </div>

    <div v-if="error" class="rw-error-box">
      <el-alert :title="error" type="error" :closable="false" show-icon />
      <el-button style="margin-top: 10px" @click="load">重新加载权限</el-button>
    </div>

    <template v-else>
      <el-table
        v-loading="loading"
        :data="rows"
        class="rw-table"
        stripe
        :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }"
        empty-text="当前角色尚未配置数据库实例授权"
      >
        <el-table-column label="数据库实例" min-width="200">
          <template #default="{ row }">
            <div class="rw-db-name-cell">
              <span class="rw-db-name">{{ row.instanceName }}</span>
              <el-tag v-if="instanceTypeLabel(row.instanceId)" size="small" type="info" effect="plain">
                {{ instanceTypeLabel(row.instanceId) }}
              </el-tag>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="数据库范围" min-width="160">
          <template #default="{ row }">
            <span class="rw-db-scope">{{ scopeLabel(row) }}</span>
          </template>
        </el-table-column>

        <el-table-column label="已授权限" min-width="280">
          <template #default="{ row }">
            <div class="rw-tag-list">
              <el-tag
                v-for="item in databasePermissionOptions.filter(opt => (row.permissions & opt.value) !== 0)"
                :key="item.value"
                size="small"
                :type="permissionTagType(item.value)"
              >
                {{ item.label }}
              </el-tag>
            </div>
          </template>
        </el-table-column>

        <el-table-column v-if="canManage" label="操作" width="120" align="center" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="openEditor(row)">编辑</el-button>
            <el-button link type="danger" :disabled="Boolean(removing)" @click="remove(row)">删除</el-button>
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
    </template>

    <el-dialog
      v-model="editorOpen"
      :title="form.id ? '编辑实例权限' : '添加实例权限'"
      width="min(760px, 95vw)"
      append-to-body
      :close-on-click-modal="false"
      :close-on-press-escape="!saving"
      :show-close="!saving"
      destroy-on-close
    >
      <el-alert v-if="optionsError" :title="optionsError" type="error" :closable="false" show-icon style="margin-bottom: 12px" />
      <el-button v-if="optionsError" style="margin-bottom: 12px" @click="loadInstances">重新加载实例</el-button>

      <el-form v-loading="loadingInstances" label-position="top" :disabled="saving" @submit.prevent="save">
        <div class="rw-db-form-row">
          <el-form-item label="数据库实例" required>
            <el-select
              v-model="form.instanceId"
              :disabled="Boolean(form.id)"
              filterable
              placeholder="请选择数据库实例"
              style="width: 100%"
            >
              <el-option
                v-for="instance in instances"
                :key="instance.id"
                :label="`${instance.name}（${instance.dbTypeText || instance.dbType}）`"
                :value="instance.id"
              />
            </el-select>
          </el-form-item>

          <el-form-item v-if="isPostgres" label="PostgreSQL 库范围">
            <el-select v-model="form.databaseScope" style="width: 100%">
              <el-option label="初始数据库" value="default" />
              <el-option label="指定数据库" value="selected" />
              <el-option label="全部数据库" value="all" />
            </el-select>
          </el-form-item>
        </div>

        <el-form-item v-if="isPostgres && form.databaseScope === 'selected'" label="指定数据库" required>
          <el-select
            v-model="form.databaseNames"
            multiple
            filterable
            allow-create
            default-first-option
            :loading="loadingCatalog"
            placeholder="选择库名，或输入库名后回车"
            style="width: 100%"
          >
            <el-option v-for="name in catalog" :key="name" :label="name" :value="name" />
          </el-select>
        </el-form-item>

        <el-form-item label="操作权限" required>
          <div class="rw-db-perm-groups">
            <div v-for="group in permissionGroups" :key="group.title" class="rw-db-perm-group">
              <div class="rw-db-perm-group-title">{{ group.title }}</div>
              <el-checkbox-group v-model="form.permissions" class="rw-db-perm-list" @change="handlePermissionsChange">
                <el-checkbox v-for="item in group.items" :key="item.value" :value="item.value">
                  {{ item.label }}
                </el-checkbox>
              </el-checkbox-group>
            </div>
          </div>
          <p v-if="queryDependencyNotice" class="rw-dep-hint">{{ queryDependencyNotice }}</p>
        </el-form-item>
      </el-form>

      <template #footer>
        <el-button :disabled="saving" @click="editorOpen = false">取消</el-button>
        <el-button class="rw-btn-primary" :disabled="!canSave" :loading="saving" @click="save">
          保存实例权限
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Plus } from '@element-plus/icons-vue'
import {
  DATABASE_PERMISSION,
  deleteDatabaseInstancePermission,
  listDatabaseInstancePermissions,
  listDatabaseInstances,
  listInstanceDatabases,
  upsertDatabaseInstancePermission,
  type DatabaseInstancePermissionPayload,
  type DatabaseInstanceResult,
} from '@/api/database'
import { normalizeDatabasePermissionMode, type DatabasePermissionMode } from '@/api/system'
import {
  databasePermissionOptions,
  databasePermissionQueryDependency,
} from '@/views/asset/components/database/databasePermissionOptions'
import DatabasePermissionPolicy from '@/views/system/DatabasePermissionPolicy.vue'

type DatabaseScope = NonNullable<DatabaseInstancePermissionPayload['databaseScope']>
interface DatabaseGrant {
  id: number
  instanceId: number
  instanceName: string
  permissions: number
  databaseScope?: DatabaseScope
  databaseNames?: string[]
}

const props = defineProps<{ roleId: number; canManage: boolean }>()
const emit = defineEmits<{ changed: [] }>()

const readonlyPermissionBits: number[] = [
  DATABASE_PERMISSION.VIEW,
  DATABASE_PERMISSION.QUERY,
  DATABASE_PERMISSION.DIAGNOSIS,
  DATABASE_PERMISSION.TOPOLOGY,
]
const mutationPermissionBits: number[] = [
  DATABASE_PERMISSION.EXPORT,
  DATABASE_PERMISSION.QUERY_UNLIMITED,
  DATABASE_PERMISSION.WRITE,
  DATABASE_PERMISSION.WRITE_EXPLAIN,
  DATABASE_PERMISSION.DDL,
]
const adminPermissionBits: number[] = [
  DATABASE_PERMISSION.BACKUP,
  DATABASE_PERMISSION.RESTORE,
  DATABASE_PERMISSION.MANAGE,
]
const warningTagPermissionBits: number[] = [
  DATABASE_PERMISSION.WRITE,
  DATABASE_PERMISSION.DDL,
  DATABASE_PERMISSION.RESTORE,
]

const permissionGroups = [
  {
    title: '观测与只读',
    items: databasePermissionOptions.filter(item => readonlyPermissionBits.includes(item.value)),
  },
  {
    title: '查询扩展与变更',
    items: databasePermissionOptions.filter(item => mutationPermissionBits.includes(item.value)),
  },
  {
    title: '备份与实例管理',
    items: databasePermissionOptions.filter(item => adminPermissionBits.includes(item.value)),
  },
]

const rows = ref<DatabaseGrant[]>([])
const instances = ref<DatabaseInstanceResult[]>([])
const page = ref(1)
const pageSize = 20
const total = ref(0)
const loading = ref(false)
const error = ref('')
const modeText = ref('')
const policyMode = ref<DatabasePermissionMode>('auto_compat')
const policyLoaded = ref(false)
const editorOpen = ref(false)
const saving = ref(false)
const removing = ref<number>()
const loadingInstances = ref(false)
const optionsError = ref('')
const catalog = ref<string[]>([])
const loadingCatalog = ref(false)
let disposed = false
let requestId = 0

const form = reactive({
  id: undefined as number | undefined,
  instanceId: undefined as number | undefined,
  permissions: [] as number[],
  databaseScope: 'default' as DatabaseScope,
  databaseNames: [] as string[],
})

const selectedInstance = computed(() => instances.value.find(instance => instance.id === form.instanceId))
const isPostgres = computed(() => selectedInstance.value?.dbType === 'postgresql')
const queryDependencyNotice = computed(() => databasePermissionQueryDependency(form.permissions))
const canSave = computed(() =>
  !loadingInstances.value &&
  !optionsError.value &&
  Boolean(selectedInstance.value) &&
  form.permissions.length > 0 &&
  (!isPostgres.value || form.databaseScope !== 'selected' || form.databaseNames.length > 0),
)

function permissionTagType(bit: number): 'primary' | 'warning' | 'danger' | 'success' {
  if (warningTagPermissionBits.includes(bit)) return 'warning'
  if (bit === DATABASE_PERMISSION.MANAGE) return 'danger'
  if (bit === DATABASE_PERMISSION.VIEW) return 'success'
  return 'primary'
}

function instanceTypeLabel(instanceId: number) {
  const instance = instances.value.find(item => item.id === instanceId)
  return instance?.dbTypeText || instance?.dbType || ''
}

function scopeLabel(row: DatabaseGrant) {
  if (row.databaseScope === 'all') return '全部数据库'
  if (row.databaseScope === 'selected') return row.databaseNames?.join('、') || '指定数据库'
  const instance = instances.value.find(item => item.id === row.instanceId)
  return instance?.dbType === 'postgresql' ? '初始数据库' : '实例范围'
}

function handlePermissionsChange() {
  const needsQuery = [
    DATABASE_PERMISSION.QUERY_UNLIMITED,
    DATABASE_PERMISSION.WRITE_EXPLAIN,
    DATABASE_PERMISSION.DDL,
  ].some(bit => form.permissions.includes(bit))
  if (needsQuery && !form.permissions.includes(DATABASE_PERMISSION.QUERY)) {
    form.permissions = [...form.permissions, DATABASE_PERMISSION.QUERY]
  }
}

async function handlePolicyModeUpdated() {
  await load()
}

async function load() {
  const currentRequest = ++requestId
  loading.value = true
  error.value = ''
  try {
    const data = await listDatabaseInstancePermissions({ roleId: props.roleId, page: page.value, pageSize })
    if (disposed || currentRequest !== requestId) return
    rows.value = data.list || []
    total.value = data.total || 0
    modeText.value = data.permissionModeText || ''
    if (data.permissionMode) {
      policyMode.value = normalizeDatabasePermissionMode(data.permissionMode)
      policyLoaded.value = true
    }
    const lastPage = Math.max(1, Math.ceil(total.value / pageSize))
    if (page.value > lastPage) {
      page.value = lastPage
      await load()
    }
  } catch (failure: any) {
    if (!disposed && currentRequest === requestId) {
      rows.value = []
      error.value = failure?.message || '加载数据库授权失败'
    }
  } finally {
    if (!disposed && currentRequest === requestId) loading.value = false
  }
}

async function loadInstances() {
  if (loadingInstances.value) return
  loadingInstances.value = true
  optionsError.value = ''
  try {
    const first = await listDatabaseInstances({ page: 1, pageSize: 100 })
    const options: DatabaseInstanceResult[] = [...(first.list || [])]
    const size = first.pageSize || 100
    for (let next = 2; !disposed && options.length < first.total; next++) {
      const result = await listDatabaseInstances({ page: next, pageSize: size })
      if (!result.list?.length) break
      options.push(...result.list)
    }
    if (!disposed) instances.value = options
  } catch (failure: any) {
    if (!disposed) optionsError.value = failure?.message || '加载数据库实例失败'
  } finally {
    if (!disposed) loadingInstances.value = false
  }
}

function openEditor(row?: DatabaseGrant) {
  form.id = row?.id
  form.instanceId = row?.instanceId
  form.permissions = row
    ? databasePermissionOptions.filter(item => (row.permissions & item.value) !== 0).map(item => item.value)
    : [DATABASE_PERMISSION.VIEW]
  form.databaseScope = row?.databaseScope || 'default'
  form.databaseNames = [...(row?.databaseNames || [])]
  editorOpen.value = true
  if (!instances.value.length) void loadInstances()
}

async function save() {
  if (!canSave.value || saving.value || !form.instanceId) return
  const dependency = databasePermissionQueryDependency(form.permissions)
  if (dependency) {
    ElMessage.warning(dependency)
    return
  }
  const instanceId = form.instanceId
  const scope = isPostgres.value ? form.databaseScope : 'default'
  saving.value = true
  try {
    if (!form.id) {
      const existing = await listDatabaseInstancePermissions({ roleId: props.roleId, instanceId, page: 1, pageSize: 1 })
      if (disposed) return
      if (existing.total > 0) {
        ElMessage.warning('此实例已有授权，请在列表中编辑')
        return
      }
    }
    await upsertDatabaseInstancePermission({
      roleId: props.roleId,
      instanceId,
      permissions: form.permissions.reduce((mask, bit) => mask | bit, 0),
      databaseScope: scope,
      databaseNames: scope === 'selected' ? [...form.databaseNames] : [],
    })
    if (disposed) return
    ElMessage.success('实例权限已保存')
    editorOpen.value = false
    await load()
    emit('changed')
  } finally {
    if (!disposed) saving.value = false
  }
}

async function remove(row: DatabaseGrant) {
  if (removing.value) return
  try {
    await ElMessageBox.confirm(`删除此角色对「${row.instanceName}」的实例权限？`, '删除实例授权', {
      confirmButtonText: '删除授权',
      cancelButtonText: '取消',
      type: 'warning',
    })
  } catch {
    return
  }
  if (disposed || removing.value) return
  removing.value = row.id
  try {
    await deleteDatabaseInstancePermission(row.id)
    if (disposed) return
    ElMessage.success('实例权限已删除')
    await load()
    emit('changed')
  } finally {
    if (!disposed) removing.value = undefined
  }
}

watch([editorOpen, () => form.instanceId, () => form.databaseScope, isPostgres], async ([open, id, scope, postgres], _, onCleanup) => {
  catalog.value = []
  loadingCatalog.value = false
  if (!open || !id || scope !== 'selected' || !postgres) return
  let current = true
  onCleanup(() => { current = false })
  loadingCatalog.value = true
  try {
    const databases = await listInstanceDatabases(id)
    if (current) catalog.value = databases.map(database => database.databaseName)
  } catch {
    // Allow manual input when catalog is unavailable.
  } finally {
    if (current) loadingCatalog.value = false
  }
})

watch(() => props.roleId, () => {
  page.value = 1
  void load()
})

onMounted(() => {
  void load()
  void loadInstances()
})

onBeforeUnmount(() => { disposed = true })
</script>

<style scoped>
.rw-db-grants {
  display: flex;
  flex-direction: column;
}

.rw-policy-label {
  font-size: 14px;
  color: #606266;
}

.rw-error-box {
  padding: 16px 20px;
}

.rw-db-name-cell {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.rw-db-name {
  font-weight: 500;
  color: #303133;
}

.rw-db-scope {
  overflow-wrap: anywhere;
  color: #606266;
}

.rw-db-form-row {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
  gap: 0 16px;
}

.rw-db-perm-groups {
  display: flex;
  flex-direction: column;
  gap: 10px;
  width: 100%;
}

.rw-db-perm-group {
  padding: 12px 14px;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  background: #fafafa;
}

.rw-db-perm-group-title {
  margin-bottom: 8px;
  font-size: 13px;
  font-weight: 600;
  color: #606266;
}

.rw-db-perm-list {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(120px, 1fr));
  gap: 6px 10px;
}

.rw-db-perm-list :deep(.el-checkbox) {
  margin-right: 0;
}

.rw-dep-hint {
  margin: 8px 0 0;
  font-size: 13px;
  color: #e6a23c;
}
</style>
