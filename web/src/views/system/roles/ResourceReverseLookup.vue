<template>
  <section class="rw-reverse-card">
    <div class="rw-domain-toolbar">
      <div class="rw-domain-toolbar-left">
        <div class="rw-segmented" role="tablist" aria-label="按资源域反查">
          <button
            v-for="item in domains"
            :key="item.value"
            type="button"
            role="tab"
            :aria-selected="activeDomain === item.value"
            class="rw-segmented-btn"
            :class="{ 'is-active': activeDomain === item.value }"
            @click="switchDomain(item.value)"
          >
            {{ item.label }}
          </button>
        </div>

        <el-tree-select
          v-if="activeDomain === 'hosts'"
          v-model="selectedGroupId"
          :data="groupTreeData"
          check-strictly
          clearable
          :render-after-expand="false"
          placeholder="筛选资产分组"
          style="width: 220px"
          @change="loadHostGrants"
        />

        <el-select
          v-if="activeDomain === 'databases'"
          v-model="selectedInstanceId"
          clearable
          filterable
          placeholder="筛选数据库实例"
          style="width: 220px"
          @change="loadDatabaseGrants"
        >
          <el-option
            v-for="item in dbInstances"
            :key="item.id"
            :label="item.name"
            :value="item.id"
          />
        </el-select>

        <el-select
          v-if="activeDomain === 'kubernetes'"
          v-model="selectedClusterId"
          filterable
          placeholder="选择 Kubernetes 集群"
          style="width: 240px"
          @change="loadK8sGrants"
        >
          <el-option
            v-for="cluster in clusters"
            :key="cluster.id"
            :label="cluster.alias || cluster.name"
            :value="cluster.id"
          />
        </el-select>

        <el-input
          v-model="keyword"
          placeholder="搜索角色、资源名或命名空间..."
          clearable
          style="width: 240px"
          @keyup.enter="reloadCurrent"
          @clear="reloadCurrent"
        >
          <template #prefix>
            <el-icon><Search /></el-icon>
          </template>
        </el-input>
      </div>

      <div class="rw-domain-toolbar-right">
        <span class="rw-reverse-hint">点击角色名可跳转至该角色的授权工作区修改</span>
      </div>
    </div>

    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon class="rw-inline-alert" />

    <!-- Host Group Reverse Table -->
    <template v-if="activeDomain === 'hosts'">
      <el-table
        v-loading="loading"
        :data="filteredHostRows"
        class="rw-table"
        stripe
        :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }"
        empty-text="暂无匹配的主机分组授权"
      >
        <el-table-column label="资产分组" min-width="190">
          <template #default="{ row }">
            <div class="rw-tag-list">
              <el-tag type="success">{{ row.assetGroupName || `分组 #${row.assetGroupId}` }}</el-tag>
              <el-tag v-if="row.includeChildren" size="small" type="info">含子分组</el-tag>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="授权角色" min-width="160">
          <template #default="{ row }">
            <el-button link type="primary" @click="emit('configure-role', row.roleId, 'hosts')">
              {{ row.roleName || `角色 #${row.roleId}` }}
            </el-button>
          </template>
        </el-table-column>
        <el-table-column label="主机范围" min-width="180">
          <template #default="{ row }">
            <el-tag v-if="!row.hostIds || row.hostIds.length === 0" type="info">全部主机</el-tag>
            <span v-else>{{ Array.isArray(row.hostNames) && row.hostNames.length ? row.hostNames.join('、') : `指定 ${row.hostIds.length} 台主机` }}</span>
          </template>
        </el-table-column>
        <el-table-column label="操作权限" min-width="250">
          <template #default="{ row }">
            <div class="rw-tag-list">
              <el-tag
                v-for="item in hostPermLabels.filter(opt => (row.permissions & opt.bit) > 0)"
                :key="item.bit"
                size="small"
                :type="item.tagType"
              >
                {{ item.label }}
              </el-tag>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="120" align="center" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="emit('configure-role', row.roleId, 'hosts')">
              配置此角色
            </el-button>
          </template>
        </el-table-column>
      </el-table>
      <div v-if="hostTotal > pageSize" class="rw-table-footer">
        <el-pagination
          v-model:current-page="hostPage"
          :page-size="pageSize"
          :total="hostTotal"
          layout="total, prev, pager, next"
          @current-change="loadHostGrants"
        />
      </div>
    </template>

    <!-- Database Instance Reverse Table -->
    <template v-else-if="activeDomain === 'databases'">
      <el-table
        v-loading="loading"
        :data="dbRows"
        class="rw-table"
        stripe
        :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }"
        empty-text="暂无匹配的数据库实例授权"
      >
        <el-table-column label="数据库实例" min-width="190">
          <template #default="{ row }">
            <span class="rw-strong">{{ row.instanceName || `实例 #${row.instanceId}` }}</span>
          </template>
        </el-table-column>
        <el-table-column label="授权角色" min-width="180">
          <template #default="{ row }">
            <div class="rw-inline-flex">
              <el-button link type="primary" @click="emit('configure-role', row.roleId, 'databases')">
                {{ row.roleName || `角色 #${row.roleId}` }}
              </el-button>
              <el-tag v-if="row.roleCode" size="small" type="info" effect="plain">{{ row.roleCode }}</el-tag>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="数据库范围" min-width="160">
          <template #default="{ row }">
            {{ row.databaseScope === 'all' ? '全部数据库' : row.databaseScope === 'selected' ? (row.databaseNames || []).join('、') : '初始数据库' }}
          </template>
        </el-table-column>
        <el-table-column label="操作权限" min-width="260">
          <template #default="{ row }">
            <div class="rw-tag-list">
              <el-tag
                v-for="item in databasePermissionOptions.filter(opt => (row.permissions & opt.value) !== 0)"
                :key="item.value"
                size="small"
                type="primary"
              >
                {{ item.label }}
              </el-tag>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="120" align="center" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="emit('configure-role', row.roleId, 'databases')">
              配置此角色
            </el-button>
          </template>
        </el-table-column>
      </el-table>
      <div v-if="dbTotal > pageSize" class="rw-table-footer">
        <el-pagination
          v-model:current-page="dbPage"
          :page-size="pageSize"
          :total="dbTotal"
          layout="total, prev, pager, next"
          @current-change="loadDatabaseGrants"
        />
      </div>
    </template>

    <!-- Kubernetes Cluster Reverse Table -->
    <template v-else>
      <el-table
        v-loading="loading"
        :data="filteredK8sRows"
        class="rw-table"
        stripe
        :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }"
        empty-text="当前集群暂无平台角色授权"
      >
        <el-table-column label="授权角色" min-width="180">
          <template #default="{ row }">
            <div class="rw-inline-flex">
              <el-button link type="primary" @click="emit('configure-role', row.sourceRoleId, 'kubernetes')">
                {{ row.platformRoleName || `角色 #${row.sourceRoleId}` }}
              </el-button>
              <el-tag v-if="row.platformRoleStatus !== 1" size="small" type="info">已停用</el-tag>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="授权范围" min-width="170">
          <template #default="{ row }">
            <el-tag v-if="row.roleNamespace" type="info" effect="plain">{{ row.roleNamespace }}</el-tag>
            <el-tag v-else type="warning">整个集群</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="角色模板" min-width="230">
          <template #default="{ row }">
            <span class="rw-strong">{{ k8sTemplateLabel(row.roleName) }}</span>
            <el-tag size="small" type="info" effect="plain" style="margin-left: 8px">{{ row.roleName }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="120" align="center" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="emit('configure-role', row.sourceRoleId, 'kubernetes')">
              配置此角色
            </el-button>
          </template>
        </el-table-column>
      </el-table>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Search } from '@element-plus/icons-vue'
import { getAssetPermissions } from '@/api/assetPermission'
import { getGroupTree } from '@/api/assetGroup'
import {
  listDatabaseInstancePermissions,
  listDatabaseInstances,
  type DatabaseInstanceResult,
} from '@/api/database'
import { getClusterList, type Cluster } from '@/api/kubernetes'
import {
  listMemberRoles,
  listPlatformRoleTemplates,
  memberAccessError,
  type MemberRole,
  type PlatformRoleTemplate,
} from '@/api/memberAccess'
import { databasePermissionOptions } from '@/views/asset/components/database/databasePermissionOptions'

export type ReverseDomain = 'hosts' | 'databases' | 'kubernetes'

const props = withDefaults(defineProps<{ domain?: ReverseDomain }>(), { domain: 'hosts' })
const emit = defineEmits<{
  'update:domain': [domain: ReverseDomain]
  'configure-role': [roleId: number, tab: 'hosts' | 'databases' | 'kubernetes']
}>()

const domains = [
  { value: 'hosts' as const, label: '主机分组' },
  { value: 'databases' as const, label: '数据库实例' },
  { value: 'kubernetes' as const, label: 'Kubernetes 集群' },
]

const hostPermLabels: Array<{
  bit: number
  label: string
  tagType: 'success' | 'primary' | 'danger' | 'warning' | 'info'
}> = [
  { bit: 1, label: '查看', tagType: 'success' },
  { bit: 2, label: '编辑', tagType: 'primary' },
  { bit: 4, label: '删除', tagType: 'danger' },
  { bit: 8, label: '终端', tagType: 'warning' },
  { bit: 16, label: '文件', tagType: 'info' },
  { bit: 32, label: '采集', tagType: 'primary' },
  { bit: 64, label: '桌面', tagType: 'danger' },
]

const activeDomain = ref<ReverseDomain>(props.domain)
const keyword = ref('')
const loading = ref(false)
const error = ref('')
const pageSize = 20

const groupTreeData = ref<any[]>([])
const selectedGroupId = ref<number>()
const hostRows = ref<any[]>([])
const hostPage = ref(1)
const hostTotal = ref(0)

const dbInstances = ref<DatabaseInstanceResult[]>([])
const selectedInstanceId = ref<number>()
const dbRows = ref<any[]>([])
const dbPage = ref(1)
const dbTotal = ref(0)

const clusters = ref<Cluster[]>([])
const selectedClusterId = ref<number>()
const k8sRows = ref<PlatformRoleTemplate[]>([])
const k8sTemplates = ref<MemberRole[]>([])

let disposed = false
let epoch = 0

const filteredHostRows = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  if (!kw) return hostRows.value
  return hostRows.value.filter(row =>
    `${row.roleName || ''} ${row.assetGroupName || ''} ${(row.hostNames || []).join(' ')}`.toLowerCase().includes(kw),
  )
})

const filteredK8sRows = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  if (!kw) return k8sRows.value
  return k8sRows.value.filter(row =>
    `${row.platformRoleName || ''} ${row.roleNamespace || '整个集群'} ${row.roleName} ${k8sTemplateLabel(row.roleName)}`.toLowerCase().includes(kw),
  )
})

function k8sTemplateLabel(name: string) {
  return k8sTemplates.value.find(t => t.name === name)?.displayName || name
}

const convertTree = (nodes: any[]): any[] =>
  nodes.map(n => ({ value: n.id, label: n.name, children: n.children ? convertTree(n.children) : undefined }))

async function loadHostGrants() {
  const cur = ++epoch
  loading.value = true
  error.value = ''
  try {
    if (!groupTreeData.value.length) {
      const tree = await getGroupTree().catch(() => [])
      if (!disposed) groupTreeData.value = convertTree(tree || [])
    }
    const res = await getAssetPermissions({
      page: hostPage.value,
      pageSize,
      assetGroupId: selectedGroupId.value,
    })
    if (disposed || cur !== epoch) return
    hostRows.value = res.list || []
    hostTotal.value = res.total || 0
  } catch (failure: any) {
    if (!disposed && cur === epoch) error.value = failure?.message || '加载主机分组授权失败'
  } finally {
    if (!disposed && cur === epoch) loading.value = false
  }
}

async function loadDatabaseGrants() {
  const cur = ++epoch
  loading.value = true
  error.value = ''
  try {
    if (!dbInstances.value.length) {
      const inst = await listDatabaseInstances({ page: 1, pageSize: 100 }).catch(() => ({ list: [] }))
      if (!disposed) dbInstances.value = inst.list || []
    }
    const res = await listDatabaseInstancePermissions({
      page: dbPage.value,
      pageSize,
      instanceId: selectedInstanceId.value,
      keyword: keyword.value.trim() || undefined,
    })
    if (disposed || cur !== epoch) return
    dbRows.value = res.list || []
    dbTotal.value = res.total || 0
  } catch (failure: any) {
    if (!disposed && cur === epoch) error.value = failure?.message || '加载数据库实例授权失败'
  } finally {
    if (!disposed && cur === epoch) loading.value = false
  }
}

async function loadK8sGrants() {
  const cur = ++epoch
  loading.value = true
  error.value = ''
  try {
    if (!clusters.value.length) {
      const [clusterList, roles] = await Promise.all([
        getClusterList({ skipErrorMessage: true }),
        listMemberRoles().catch(() => [] as MemberRole[]),
      ])
      if (disposed || cur !== epoch) return
      clusters.value = clusterList || []
      k8sTemplates.value = roles || []
      if (!selectedClusterId.value) selectedClusterId.value = clusters.value[0]?.id
    }
    if (!selectedClusterId.value) {
      k8sRows.value = []
      return
    }
    const rows = await listPlatformRoleTemplates(selectedClusterId.value)
    if (disposed || cur !== epoch) return
    k8sRows.value = rows || []
  } catch (failure) {
    if (!disposed && cur === epoch) error.value = memberAccessError(failure)
  } finally {
    if (!disposed && cur === epoch) loading.value = false
  }
}

function reloadCurrent() {
  if (activeDomain.value === 'hosts') {
    hostPage.value = 1
    void loadHostGrants()
  } else if (activeDomain.value === 'databases') {
    dbPage.value = 1
    void loadDatabaseGrants()
  } else {
    void loadK8sGrants()
  }
}

function switchDomain(next: ReverseDomain) {
  if (activeDomain.value === next) return
  activeDomain.value = next
  keyword.value = ''
  emit('update:domain', next)
  reloadCurrent()
}

watch(() => props.domain, value => {
  if (value && value !== activeDomain.value) {
    activeDomain.value = value
    reloadCurrent()
  }
})

onMounted(reloadCurrent)
onBeforeUnmount(() => { disposed = true })
</script>

<style scoped>
.rw-reverse-card {
  background: #fff;
  border-radius: 12px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  overflow: hidden;
}

.rw-inline-alert {
  margin: 12px 20px;
}

.rw-inline-flex {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.rw-strong {
  font-weight: 500;
  color: #303133;
}

.rw-reverse-hint {
  font-size: 13px;
  color: #909399;
}
</style>
