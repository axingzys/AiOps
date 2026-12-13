<template>
  <div v-loading="loadingClusters" class="rw-k8s-grants">
    <div v-if="clusterError" class="rw-k8s-error">
      <el-alert :title="clusterError" type="error" :closable="false" show-icon />
      <el-button style="margin-top: 10px" @click="loadClusters">重新加载集群</el-button>
    </div>

    <div v-else-if="clusters.length" class="rw-k8s-split">
      <!-- Left cluster rail with per-cluster grant counts -->
      <aside class="rw-cluster-rail" aria-label="Kubernetes 集群列表">
        <div class="rw-cluster-rail-head">
          <span>集群列表</span>
          <el-tag size="small" type="info" effect="plain" class="rw-nums">{{ clusters.length }}</el-tag>
        </div>
        <div class="rw-cluster-list">
          <button
            v-for="cluster in clusters"
            :key="cluster.id"
            type="button"
            class="rw-cluster-item"
            :class="{ 'is-active': selectedClusterId === cluster.id }"
            @click="selectedClusterId = cluster.id"
          >
            <span class="rw-cluster-label">{{ cluster.alias || cluster.name }}</span>
            <el-tag
              size="small"
              :type="(clusterGrantCounts[cluster.id] || 0) > 0 ? 'primary' : 'info'"
              :effect="selectedClusterId === cluster.id ? 'dark' : 'plain'"
              class="rw-nums"
            >
              {{ clusterGrantCounts[cluster.id] ?? 0 }}
            </el-tag>
          </button>
        </div>
      </aside>

      <!-- Right active cluster grant table -->
      <div class="rw-cluster-detail">
        <div class="rw-domain-toolbar">
          <div class="rw-domain-toolbar-left">
            <strong class="rw-cluster-title">{{ activeClusterLabel }}</strong>
            <span class="rw-toolbar-note rw-nums">共 {{ mappings.length }} 条授权规则</span>
          </div>
          <div class="rw-domain-toolbar-right">
            <el-tooltip
              v-if="canManage && !roleEnabled"
              content="启用角色后可新增 Kubernetes 授权"
              placement="top"
            >
              <span>
                <el-button class="rw-btn-primary" :icon="Plus" disabled>添加集群授权</el-button>
              </span>
            </el-tooltip>
            <el-button
              v-else-if="canManage"
              class="rw-btn-primary"
              :icon="Plus"
              :disabled="!selectedClusterId || loadingGrants"
              @click="openAddDialog"
            >
              添加集群授权
            </el-button>
          </div>
        </div>

        <el-alert v-if="grantsError" :title="grantsError" type="error" :closable="false" show-icon class="rw-inline-alert" />

        <el-table
          v-loading="loadingGrants"
          :data="mappings"
          class="rw-table"
          stripe
          :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }"
          empty-text="当前角色在此集群暂无授权规则"
        >
          <el-table-column label="授权范围" min-width="170">
            <template #default="{ row }">
              <el-tag v-if="row.roleNamespace" type="info" effect="plain">{{ row.roleNamespace }}</el-tag>
              <el-tag v-else type="warning">整个集群</el-tag>
            </template>
          </el-table-column>

          <el-table-column label="角色模板" min-width="220">
            <template #default="{ row }">
              <div class="rw-tpl-cell">
                <span class="rw-tpl-name">{{ templateDisplay(row.roleName) }}</span>
                <el-tag v-if="templateOf(row.roleName)?.sensitive" size="small" type="warning">敏感能力</el-tag>
              </div>
              <div class="rw-tpl-code">{{ row.roleName }}</div>
            </template>
          </el-table-column>

          <el-table-column label="规则说明" min-width="220">
            <template #default="{ row }">
              <span class="rw-tpl-desc">{{ templateOf(row.roleName)?.description || '平台预置 RBAC 角色模板' }}</span>
            </template>
          </el-table-column>

          <el-table-column label="操作" width="140" align="center" fixed="right">
            <template #default="{ row }">
              <el-button
                v-if="templateOf(row.roleName)"
                link
                type="primary"
                @click="inspectTemplate = templateOf(row.roleName)"
              >
                查看规则
              </el-button>
              <el-button
                v-if="canManage"
                link
                type="danger"
                :disabled="busy"
                @click="removeMapping(row)"
              >
                移除
              </el-button>
            </template>
          </el-table-column>
        </el-table>
      </div>
    </div>

    <el-empty v-else-if="!loadingClusters" description="暂无可配置的 Kubernetes 集群" />

    <!-- Compact Add Grant Dialog -->
    <el-dialog
      v-model="addDialogVisible"
      :title="`添加集群授权 · ${activeClusterLabel}`"
      width="min(760px, 95vw)"
      append-to-body
      :close-on-click-modal="false"
      :close-on-press-escape="!busy"
      :show-close="!busy"
      destroy-on-close
    >
      <el-alert v-if="namespaceError" :title="namespaceError" type="warning" :closable="false" show-icon style="margin-bottom: 12px" />
      <el-alert v-if="formError" :title="formError" type="error" :closable="false" show-icon style="margin-bottom: 12px" />

      <el-form label-position="top" :disabled="busy" class="rw-k8s-form" @submit.prevent="submitGrant">
        <el-form-item label="授权范围" required>
          <el-radio-group v-model="form.scope">
            <el-radio-button value="namespace">指定命名空间</el-radio-button>
            <el-radio-button value="cluster">整个集群</el-radio-button>
          </el-radio-group>
        </el-form-item>

        <el-form-item v-if="form.scope === 'namespace'" label="命名空间" required>
          <el-select
            v-model="form.namespaces"
            multiple
            filterable
            :loading="loadingNamespaces"
            placeholder="选择一个或多个命名空间"
            style="width: 100%"
          >
            <el-option v-for="ns in namespaces" :key="ns.name" :label="ns.name" :value="ns.name" />
          </el-select>
        </el-form-item>

        <el-form-item label="角色模板" required>
          <el-select v-model="form.roleName" filterable placeholder="选择角色模板" style="width: 100%">
            <el-option-group label="常规角色">
              <el-option
                v-for="tpl in scopedTemplates.filter(item => !item.sensitive)"
                :key="tpl.name"
                :label="tpl.displayName"
                :value="tpl.name"
              />
            </el-option-group>
            <el-option-group label="敏感能力（单独确认）">
              <el-option
                v-for="tpl in scopedTemplates.filter(item => item.sensitive)"
                :key="tpl.name"
                :label="tpl.displayName"
                :value="tpl.name"
              />
            </el-option-group>
          </el-select>
        </el-form-item>

        <div v-if="selectedTemplate" class="rw-k8s-rule-box">
          <MemberRoleRules :role="selectedTemplate" />
        </div>

        <el-form-item v-if="selectedTemplate?.sensitive" style="margin-top: 12px; margin-bottom: 0">
          <el-checkbox v-model="confirmedSensitive">
            我确认向该平台角色授予此敏感 Kubernetes 能力
          </el-checkbox>
        </el-form-item>
      </el-form>

      <template #footer>
        <el-button :disabled="busy" @click="addDialogVisible = false">取消</el-button>
        <el-button class="rw-btn-primary" :disabled="!canSubmitGrant" :loading="busy" @click="submitGrant">
          确认授权
        </el-button>
      </template>
    </el-dialog>

    <!-- Rule inspection dialog -->
    <el-dialog
      :model-value="Boolean(inspectTemplate)"
      :title="inspectTemplate?.displayName || '角色模板规则'"
      width="min(700px, 94vw)"
      append-to-body
      @close="inspectTemplate = undefined"
    >
      <MemberRoleRules v-if="inspectTemplate" :role="inspectTemplate" />
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Plus } from '@element-plus/icons-vue'
import { getClusterList, getNamespaces, type Cluster, type NamespaceInfo } from '@/api/kubernetes'
import {
  createPlatformRoleTemplate,
  listMemberRoles,
  listPlatformRoleTemplates,
  memberAccessError,
  removePlatformRoleTemplate,
  type MemberRole,
  type PlatformRoleTemplate,
  type PlatformRoleTemplateRequest,
} from '@/api/memberAccess'
import MemberRoleRules from '@/views/kubernetes/access-control/MemberRoleRules.vue'

const props = defineProps<{ roleId: number; roleEnabled: boolean; canManage: boolean }>()
const emit = defineEmits<{ changed: [] }>()

const clusters = ref<Cluster[]>([])
const selectedClusterId = ref<number>()
const loadingClusters = ref(false)
const clusterError = ref('')

const templates = ref<MemberRole[]>([])
const mappings = ref<PlatformRoleTemplate[]>([])
const clusterGrantCounts = ref<Record<number, number>>({})
const loadingGrants = ref(false)
const grantsError = ref('')

const namespaces = ref<NamespaceInfo[]>([])
const loadingNamespaces = ref(false)
const namespaceError = ref('')

const addDialogVisible = ref(false)
const busy = ref(false)
const formError = ref('')
const confirmedSensitive = ref(false)
const inspectTemplate = ref<MemberRole>()

const form = reactive<PlatformRoleTemplateRequest>({
  sourceRoleId: props.roleId,
  roleName: '',
  scope: 'namespace',
  namespaces: [],
})

let disposed = false
let grantsEpoch = 0
let summaryEpoch = 0

const activeClusterLabel = computed(() => {
  const target = clusters.value.find(c => c.id === selectedClusterId.value)
  return target ? (target.alias || target.name) : ''
})

const scopedTemplates = computed(() =>
  templates.value.filter(role => (role.scopes || [role.scope]).includes(form.scope)),
)

const selectedTemplate = computed(() =>
  scopedTemplates.value.find(role => role.name === form.roleName),
)

const canSubmitGrant = computed(() =>
  !busy.value &&
  props.roleEnabled &&
  Boolean(selectedClusterId.value) &&
  Boolean(selectedTemplate.value) &&
  (form.scope === 'cluster' || form.namespaces.length > 0) &&
  (!selectedTemplate.value?.sensitive || confirmedSensitive.value),
)

function templateOf(name: string) {
  return templates.value.find(item => item.name === name)
}

function templateDisplay(name: string) {
  return templateOf(name)?.displayName || name
}

async function refreshAllClusterCounts() {
  const epoch = ++summaryEpoch
  if (!clusters.value.length) return
  const pairs = await Promise.all(
    clusters.value.map(async cluster => {
      try {
        const list = await listPlatformRoleTemplates(cluster.id)
        const count = (list || []).filter(item => item.sourceRoleId === props.roleId).length
        return [cluster.id, count] as const
      } catch {
        return [cluster.id, clusterGrantCounts.value[cluster.id] ?? 0] as const
      }
    }),
  )
  if (!disposed && epoch === summaryEpoch) {
    clusterGrantCounts.value = Object.fromEntries(pairs)
  }
}

async function loadClusters() {
  if (loadingClusters.value) return
  loadingClusters.value = true
  clusterError.value = ''
  try {
    const [clusterData, roleTemplates] = await Promise.all([
      getClusterList({ skipErrorMessage: true }),
      listMemberRoles().catch(() => [] as MemberRole[]),
    ])
    if (disposed) return
    clusters.value = clusterData || []
    templates.value = roleTemplates || []
    if (!selectedClusterId.value || !clusters.value.some(c => c.id === selectedClusterId.value)) {
      selectedClusterId.value = clusters.value[0]?.id
    }
    void refreshAllClusterCounts()
  } catch (failure) {
    if (!disposed) clusterError.value = memberAccessError(failure)
  } finally {
    if (!disposed) loadingClusters.value = false
  }
}

async function loadClusterGrants() {
  const clusterId = selectedClusterId.value
  if (!clusterId) {
    mappings.value = []
    return
  }
  const epoch = ++grantsEpoch
  loadingGrants.value = true
  grantsError.value = ''
  try {
    const [rows, roleTemplates] = await Promise.all([
      listPlatformRoleTemplates(clusterId),
      templates.value.length ? Promise.resolve(templates.value) : listMemberRoles(),
    ])
    if (disposed || epoch !== grantsEpoch) return
    templates.value = roleTemplates || []
    mappings.value = (rows || []).filter(row => row.sourceRoleId === props.roleId)
    clusterGrantCounts.value = {
      ...clusterGrantCounts.value,
      [clusterId]: mappings.value.length,
    }
  } catch (failure) {
    if (!disposed && epoch === grantsEpoch) {
      mappings.value = []
      grantsError.value = memberAccessError(failure)
    }
  } finally {
    if (!disposed && epoch === grantsEpoch) loadingGrants.value = false
  }
}

async function loadNamespaces(clusterId: number) {
  loadingNamespaces.value = true
  namespaceError.value = ''
  namespaces.value = []
  try {
    const data = await getNamespaces(clusterId, { skipErrorMessage: true })
    if (!disposed && selectedClusterId.value === clusterId) {
      namespaces.value = data || []
    }
  } catch (failure) {
    if (!disposed && selectedClusterId.value === clusterId) {
      namespaceError.value = `命名空间加载失败：${memberAccessError(failure)}`
    }
  } finally {
    if (!disposed) loadingNamespaces.value = false
  }
}

function openAddDialog() {
  if (!selectedClusterId.value) return
  form.sourceRoleId = props.roleId
  form.scope = 'namespace'
  form.namespaces = []
  form.roleName = ''
  formError.value = ''
  confirmedSensitive.value = false
  addDialogVisible.value = true
  void loadNamespaces(selectedClusterId.value)
}

async function submitGrant() {
  if (!canSubmitGrant.value || !selectedClusterId.value) return
  busy.value = true
  formError.value = ''
  try {
    await createPlatformRoleTemplate(selectedClusterId.value, {
      sourceRoleId: props.roleId,
      roleName: form.roleName,
      scope: form.scope,
      namespaces: form.scope === 'cluster' ? [] : [...form.namespaces],
    })
    if (disposed) return
    ElMessage.success('平台角色授权已生效')
    addDialogVisible.value = false
    await loadClusterGrants()
    emit('changed')
  } catch (failure) {
    if (!disposed) formError.value = memberAccessError(failure)
  } finally {
    if (!disposed) busy.value = false
  }
}

async function removeMapping(row: PlatformRoleTemplate) {
  if (!selectedClusterId.value || busy.value) return
  const label = templateDisplay(row.roleName)
  try {
    await ElMessageBox.confirm(
      `移除该角色在「${row.roleNamespace || '整个集群'}」的「${label}」授权？`,
      '移除平台角色授权',
      { type: 'warning', confirmButtonText: '移除授权', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  busy.value = true
  grantsError.value = ''
  try {
    await removePlatformRoleTemplate(selectedClusterId.value, row.id)
    if (disposed) return
    ElMessage.success('平台角色授权已移除')
    await loadClusterGrants()
    emit('changed')
  } catch (failure) {
    if (!disposed) grantsError.value = memberAccessError(failure)
  } finally {
    if (!disposed) busy.value = false
  }
}

watch(() => form.scope, () => {
  if (!selectedTemplate.value) form.roleName = ''
  confirmedSensitive.value = false
})
watch(() => form.roleName, () => {
  confirmedSensitive.value = false
})
watch(selectedClusterId, () => {
  void loadClusterGrants()
})
watch(() => props.roleId, () => {
  form.sourceRoleId = props.roleId
  void loadClusterGrants()
  void refreshAllClusterCounts()
})

onMounted(loadClusters)
onBeforeUnmount(() => { disposed = true })
</script>

<style scoped>
.rw-k8s-grants {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-height: 400px;
}

.rw-k8s-error {
  padding: 16px 20px;
}

.rw-k8s-split {
  display: grid;
  grid-template-columns: 224px minmax(0, 1fr);
  flex: 1;
  min-height: 420px;
}

.rw-cluster-rail {
  display: flex;
  flex-direction: column;
  border-right: 1px solid #ebeef5;
  background: #fafafa;
}

.rw-cluster-rail-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 14px;
  font-size: 13px;
  font-weight: 600;
  color: #303133;
  border-bottom: 1px solid #ebeef5;
}

.rw-cluster-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 10px 8px;
  overflow-y: auto;
}

.rw-cluster-item {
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

.rw-cluster-item:hover {
  background: #f0f2f5;
  color: #303133;
}

.rw-cluster-item.is-active {
  background: #fff;
  border-color: #d4af37;
  color: #303133;
  font-weight: 600;
  box-shadow: 0 2px 6px rgba(0, 0, 0, 0.04);
}

.rw-cluster-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rw-cluster-detail {
  min-width: 0;
  display: flex;
  flex-direction: column;
}

.rw-cluster-title {
  font-size: 15px;
  font-weight: 600;
  color: #303133;
}

.rw-toolbar-note {
  font-size: 13px;
  color: #909399;
}

.rw-inline-alert {
  margin: 12px 20px;
}

.rw-tpl-cell {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.rw-tpl-name {
  font-weight: 500;
  color: #303133;
}

.rw-tpl-code {
  margin-top: 2px;
  font-size: 12px;
  color: #909399;
}

.rw-tpl-desc {
  font-size: 13px;
  color: #606266;
}

.rw-k8s-form {
  max-width: 680px;
}

.rw-k8s-rule-box {
  padding: 12px;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  background: #fafafa;
}

@media (max-width: 820px) {
  .rw-k8s-split {
    grid-template-columns: 1fr;
  }

  .rw-cluster-rail {
    border-right: none;
    border-bottom: 1px solid #ebeef5;
  }

  .rw-cluster-list {
    flex-direction: row;
    overflow-x: auto;
  }

  .rw-cluster-item {
    width: auto;
    flex: none;
  }
}
</style>
