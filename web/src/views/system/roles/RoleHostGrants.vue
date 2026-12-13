<template>
  <div class="rw-host-grants">
    <div class="rw-domain-toolbar">
      <div class="rw-domain-toolbar-left">
        <el-input
          v-model="keyword"
          placeholder="搜索资产分组或主机名..."
          clearable
          style="width: 240px"
          aria-label="搜索主机分组授权"
        >
          <template #prefix>
            <el-icon><Search /></el-icon>
          </template>
        </el-input>
        <span class="rw-toolbar-note rw-nums">共 {{ total }} 条主机分组规则</span>
      </div>
      <div class="rw-domain-toolbar-right">
        <el-button v-if="canManage" class="rw-btn-primary" :icon="Plus" @click="openEditor()">
          添加主机授权
        </el-button>
      </div>
    </div>

    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon class="rw-panel-alert" />

    <el-table
      v-loading="loading"
      :data="filteredRows"
      class="rw-table"
      stripe
      :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }"
      :empty-text="keyword ? '未找到匹配的主机授权规则' : '当前角色尚未配置主机分组授权'"
    >
      <el-table-column label="资产分组" min-width="200">
        <template #default="{ row }">
          <div class="rw-tag-list">
            <el-tag type="success">{{ row.assetGroupName || `分组 #${row.assetGroupId}` }}</el-tag>
            <el-tag v-if="row.includeChildren" size="small" type="info">含子分组</el-tag>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="覆盖范围" min-width="200">
        <template #default="{ row }">
          <el-tag v-if="!row.hostIds || row.hostIds.length === 0" type="info">全部主机</el-tag>
          <div v-else class="rw-host-list">
            <div class="rw-host-names">{{ formatHostLabel(row) }}</div>
            <div class="rw-host-ids">{{ formatHostDetail(row) }}</div>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="操作权限" min-width="260">
        <template #default="{ row }">
          <div class="rw-tag-list">
            <el-tag
              v-for="item in hostPermissionOptions.filter(opt => (row.permissions & opt.value) > 0)"
              :key="item.value"
              size="small"
              :type="item.tagType"
            >
              {{ item.label }}
            </el-tag>
          </div>
        </template>
      </el-table-column>

      <el-table-column v-if="canManage" label="操作" width="120" align="center" fixed="right">
        <template #default="{ row }">
          <el-button link type="primary" @click="openEditor(row)">编辑</el-button>
          <el-button link type="danger" :disabled="deletingId === row.id" @click="handleDelete(row)">删除</el-button>
        </template>
      </el-table-column>
    </el-table>

    <div v-if="total > pageSize" class="rw-table-footer">
      <el-pagination
        v-model:current-page="page"
        v-model:page-size="pageSize"
        :page-sizes="[10, 20, 50]"
        :total="total"
        layout="total, sizes, prev, pager, next"
        @size-change="load"
        @current-change="load"
      />
    </div>

    <!-- Single-layer split dialog with embedded live host preview -->
    <el-dialog
      v-model="editorVisible"
      :title="form.id ? '编辑主机分组授权' : '添加主机分组授权'"
      width="min(900px, 95vw)"
      append-to-body
      :close-on-click-modal="false"
      :close-on-press-escape="!saving"
      :show-close="!saving"
      destroy-on-close
      @close="resetEditor"
    >
      <div class="rw-host-split">
        <el-form label-position="top" :disabled="saving" class="rw-host-form" @submit.prevent="submit">
          <el-form-item label="资产分组" required>
            <el-tree-select
              v-model="form.assetGroupId"
              :data="groupTreeData"
              check-strictly
              :render-after-expand="false"
              :disabled="Boolean(form.id)"
              placeholder="请选择资产分组"
              style="width: 100%"
              @change="handleGroupChange"
            />
          </el-form-item>

          <el-form-item label="分组继承范围">
            <el-checkbox v-model="form.includeChildren" @change="handleScopeChange">
              包含子分组（右侧实时预览覆盖的主机）
            </el-checkbox>
          </el-form-item>

          <el-form-item label="主机范围">
            <el-radio-group v-model="hostSelectionType" @change="handleHostTypeChange">
              <el-radio value="all">全部主机</el-radio>
              <el-radio value="specific">指定主机</el-radio>
            </el-radio-group>
          </el-form-item>

          <el-form-item v-if="hostSelectionType === 'specific'" label="选择目标主机" required>
            <el-select
              v-model="form.hostIds"
              multiple
              filterable
              collapse-tags
              collapse-tags-tooltip
              :loading="loadingHosts"
              placeholder="请选择至少一台主机"
              style="width: 100%"
            >
              <el-option
                v-for="host in candidateHosts"
                :key="host.id"
                :label="`${host.name} (${host.ip})`"
                :value="host.id"
              />
            </el-select>
          </el-form-item>

          <el-form-item label="操作权限" required>
            <div class="rw-presets">
              <span class="rw-presets-label">快捷预设：</span>
              <el-button size="small" @click="applyPreset([1])">只读查看</el-button>
              <el-button size="small" @click="applyPreset([1, 8, 16, 32])">日常排障</el-button>
              <el-button size="small" @click="applyPreset([1, 2, 4, 8, 16, 32, 64])">完全运维</el-button>
            </div>
            <el-checkbox-group v-model="form.permissions" class="rw-host-perm-grid">
              <el-checkbox v-for="item in hostPermissionOptions" :key="item.value" :value="item.value">
                <span class="rw-perm-name">{{ item.label }}</span>
                <span class="rw-perm-desc">{{ item.desc }}</span>
              </el-checkbox>
            </el-checkbox-group>
          </el-form-item>
        </el-form>

        <!-- Embedded live preview pane -->
        <aside class="rw-preview-pane" aria-label="覆盖主机实时预览">
          <div class="rw-preview-header">
            <h4>覆盖主机预览</h4>
            <p v-if="form.assetGroupId" class="rw-nums">
              当前规则将覆盖 <strong>{{ previewTotal }}</strong> 台主机
            </p>
            <p v-else>选择左侧资产分组后自动预览生效主机</p>
          </div>

          <div v-loading="previewLoading" class="rw-preview-body">
            <el-table
              v-if="form.assetGroupId"
              :data="previewHosts"
              size="small"
              max-height="360"
              class="rw-table"
              :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }"
              :empty-text="hostSelectionType === 'specific' && !form.hostIds.length ? '请选择目标主机' : '当前范围下暂无主机'"
            >
              <el-table-column prop="name" label="主机名" min-width="140" show-overflow-tooltip />
              <el-table-column prop="ip" label="IP 地址" width="136" />
            </el-table>
            <div v-else class="rw-preview-placeholder">
              尚未选择资产分组
            </div>
          </div>

          <div v-if="previewTotal > previewPageSize" class="rw-preview-footer">
            <el-pagination
              v-model:current-page="previewPage"
              :page-size="previewPageSize"
              :total="previewTotal"
              layout="total, prev, pager, next"
              size="small"
              @current-change="loadScopePreview"
            />
          </div>
        </aside>
      </div>

      <template #footer>
        <el-button :disabled="saving" @click="editorVisible = false">取消</el-button>
        <el-button class="rw-btn-primary" :disabled="!canSave" :loading="saving" @click="submit">
          {{ form.id ? '保存修改' : '确定' }}
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Plus, Search } from '@element-plus/icons-vue'
import {
  createAssetPermission,
  deleteAssetPermission,
  getAssetPermissionDetail,
  getAssetPermissions,
  previewAssetPermission,
  updateAssetPermission,
  type AssetPermissionPreviewHost,
} from '@/api/assetPermission'
import { getGroupTree } from '@/api/assetGroup'
import { getHostList } from '@/api/host'

const hostPermissionOptions: Array<{
  value: number
  label: string
  desc: string
  tagType: 'success' | 'primary' | 'danger' | 'warning' | 'info'
}> = [
  { value: 1, label: '查看', desc: '主机详情', tagType: 'success' },
  { value: 2, label: '编辑', desc: '修改配置', tagType: 'primary' },
  { value: 4, label: '删除', desc: '删除主机', tagType: 'danger' },
  { value: 8, label: '终端', desc: 'SSH 连接', tagType: 'warning' },
  { value: 16, label: '文件', desc: '上传下载', tagType: 'info' },
  { value: 32, label: '采集', desc: '刷新指标', tagType: 'primary' },
  { value: 64, label: '桌面', desc: 'RDP 桌面', tagType: 'danger' },
]

const props = defineProps<{ roleId: number; canManage: boolean }>()
const emit = defineEmits<{ changed: [] }>()

const loading = ref(false)
const error = ref('')
const rows = ref<any[]>([])
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
const keyword = ref('')
const deletingId = ref(0)

const groupTreeData = ref<any[]>([])
const editorVisible = ref(false)
const saving = ref(false)
const hostSelectionType = ref<'all' | 'specific'>('all')
const loadingHosts = ref(false)
const candidateHosts = ref<Array<{ id: number; name: string; ip: string }>>([])

const form = reactive({
  id: null as number | null,
  assetGroupId: null as number | null,
  includeChildren: false,
  hostIds: [] as number[],
  permissions: [1] as number[],
})

const previewLoading = ref(false)
const previewHosts = ref<AssetPermissionPreviewHost[]>([])
const previewTotal = ref(0)
const previewPage = ref(1)
const previewPageSize = 15

let disposed = false
let listEpoch = 0
let previewEpoch = 0

const filteredRows = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  if (!kw) return rows.value
  return rows.value.filter(row =>
    `${row.assetGroupName || ''} ${(row.hostNames || []).join(' ')}`.toLowerCase().includes(kw),
  )
})

const canSave = computed(() =>
  Boolean(form.assetGroupId) &&
  form.permissions.length > 0 &&
  (hostSelectionType.value === 'all' || form.hostIds.length > 0),
)

const normalizeHostIds = (hostIds: unknown): number[] => {
  if (!Array.isArray(hostIds)) return []
  return hostIds.map(Number).filter(id => Number.isInteger(id) && id > 0)
}

const formatHostLabel = (row: any) => {
  const ids = normalizeHostIds(row.hostIds)
  if (Array.isArray(row.hostNames) && row.hostNames.length > 0) {
    return row.hostNames.join('、')
  }
  return `已选 ${ids.length} 台主机`
}

const formatHostDetail = (row: any) => {
  const ids = normalizeHostIds(row.hostIds)
  return ids.length ? `ID: ${ids.join(', ')}` : ''
}

const convertTreeData = (nodes: any[]): any[] =>
  nodes.map(node => ({
    value: node.id,
    label: node.name,
    children: node.children ? convertTreeData(node.children) : undefined,
  }))

async function loadGroups() {
  try {
    const data = await getGroupTree()
    if (!disposed) groupTreeData.value = convertTreeData(data || [])
  } catch {
    // non-fatal until editor opens
  }
}

async function load() {
  const epoch = ++listEpoch
  loading.value = true
  error.value = ''
  try {
    const res = await getAssetPermissions({
      page: page.value,
      pageSize: pageSize.value,
      roleId: props.roleId,
    })
    if (disposed || epoch !== listEpoch) return
    rows.value = (res.list || []).map((item: any) => ({
      ...item,
      hostIds: normalizeHostIds(item.hostIds),
    }))
    total.value = res.total || 0
  } catch (failure: any) {
    if (!disposed && epoch === listEpoch) {
      rows.value = []
      error.value = failure?.message || '加载主机分组授权失败'
    }
  } finally {
    if (!disposed && epoch === listEpoch) loading.value = false
  }
}

async function loadCandidateHosts(groupId: number) {
  loadingHosts.value = true
  try {
    const res = await getHostList({
      page: 1,
      pageSize: 1000,
      groupId,
      groupScope: form.includeChildren ? undefined : 'direct',
    })
    if (!disposed) {
      candidateHosts.value = (res.list || []).map((item: any) => ({
        id: item.id,
        name: item.name,
        ip: item.ip,
      }))
    }
  } catch (failure: any) {
    ElMessage.error(failure?.message || '加载候选主机失败')
  } finally {
    if (!disposed) loadingHosts.value = false
  }
}

async function loadScopePreview() {
  if (!editorVisible.value || !form.assetGroupId) {
    previewHosts.value = []
    previewTotal.value = 0
    return
  }
  if (hostSelectionType.value === 'specific' && !form.hostIds.length) {
    previewHosts.value = []
    previewTotal.value = 0
    return
  }
  const epoch = ++previewEpoch
  previewLoading.value = true
  try {
    const data = await previewAssetPermission({
      assetGroupId: form.assetGroupId,
      includeChildren: form.includeChildren,
      hostIds: hostSelectionType.value === 'all' ? [] : [...form.hostIds],
      page: previewPage.value,
      pageSize: previewPageSize,
    })
    if (!disposed && epoch === previewEpoch) {
      previewHosts.value = data.list || []
      previewTotal.value = data.total || 0
    }
  } catch {
    if (!disposed && epoch === previewEpoch) {
      previewHosts.value = []
      previewTotal.value = 0
    }
  } finally {
    if (!disposed && epoch === previewEpoch) previewLoading.value = false
  }
}

function applyPreset(bits: number[]) {
  form.permissions = [...bits]
}

function resetEditor() {
  previewEpoch++
  form.id = null
  form.assetGroupId = null
  form.includeChildren = false
  form.hostIds = []
  form.permissions = [1]
  hostSelectionType.value = 'all'
  candidateHosts.value = []
  previewHosts.value = []
  previewTotal.value = 0
  previewPage.value = 1
}

async function openEditor(row?: any) {
  resetEditor()
  if (!groupTreeData.value.length) await loadGroups()
  if (row) {
    try {
      const detail = await getAssetPermissionDetail(row.id)
      form.id = detail.id
      form.assetGroupId = detail.assetGroupId
      form.includeChildren = Boolean(detail.includeChildren)
      form.hostIds = normalizeHostIds(detail.hostIds)
      form.permissions = hostPermissionOptions
        .filter(opt => (detail.permissions & opt.value) > 0)
        .map(opt => opt.value)
      hostSelectionType.value = form.hostIds.length ? 'specific' : 'all'
      editorVisible.value = true
      if (hostSelectionType.value === 'specific' && form.assetGroupId) {
        await loadCandidateHosts(form.assetGroupId)
      }
      await loadScopePreview()
    } catch (failure: any) {
      ElMessage.error(failure?.message || '加载授权详情失败')
    }
    return
  }
  editorVisible.value = true
}

function handleGroupChange(groupId: number) {
  form.hostIds = []
  candidateHosts.value = []
  previewPage.value = 1
  if (groupId && hostSelectionType.value === 'specific') {
    void loadCandidateHosts(groupId)
  }
  void loadScopePreview()
}

function handleScopeChange() {
  if (!form.includeChildren) form.hostIds = []
  previewPage.value = 1
  if (hostSelectionType.value === 'specific' && form.assetGroupId) {
    void loadCandidateHosts(form.assetGroupId)
  }
  void loadScopePreview()
}

function handleHostTypeChange(val: string | number | boolean | undefined) {
  previewPage.value = 1
  if (val === 'specific' && form.assetGroupId) {
    void loadCandidateHosts(form.assetGroupId)
  } else {
    form.hostIds = []
  }
  void loadScopePreview()
}

async function submit() {
  if (!canSave.value || saving.value || !form.assetGroupId) return
  const mask = form.permissions.reduce((acc, bit) => acc | bit, 0)
  const hostIds = hostSelectionType.value === 'all' ? [] : [...form.hostIds]
  saving.value = true
  try {
    if (form.id) {
      await updateAssetPermission(form.id, {
        roleId: props.roleId,
        assetGroupId: form.assetGroupId,
        includeChildren: form.includeChildren,
        hostIds,
        permissions: mask,
      })
      ElMessage.success('主机分组授权已更新')
    } else {
      await createAssetPermission({
        roleId: props.roleId,
        assetGroupId: form.assetGroupId,
        includeChildren: form.includeChildren,
        hostIds,
        permissions: mask,
      })
      ElMessage.success('主机分组授权已添加')
    }
    editorVisible.value = false
    await load()
    emit('changed')
  } catch (failure: any) {
    ElMessage.error(failure?.message || '保存主机授权失败')
  } finally {
    if (!disposed) saving.value = false
  }
}

async function handleDelete(row: any) {
  try {
    await ElMessageBox.confirm(
      `确定移除该角色对「${row.assetGroupName || `分组 #${row.assetGroupId}`}」的主机授权？`,
      '提示',
      { type: 'warning', confirmButtonText: '确定', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  deletingId.value = row.id
  try {
    await deleteAssetPermission(row.id)
    ElMessage.success('删除成功')
    await load()
    emit('changed')
  } catch (failure: any) {
    ElMessage.error(failure?.message || '删除失败')
  } finally {
    if (!disposed) deletingId.value = 0
  }
}

watch(() => form.hostIds, () => {
  if (editorVisible.value && hostSelectionType.value === 'specific') {
    previewPage.value = 1
    void loadScopePreview()
  }
}, { deep: true })

watch(() => props.roleId, () => {
  page.value = 1
  keyword.value = ''
  void load()
})

onMounted(() => {
  void load()
  void loadGroups()
})

onBeforeUnmount(() => {
  disposed = true
})
</script>

<style scoped>
.rw-host-grants {
  display: flex;
  flex-direction: column;
}

.rw-toolbar-note {
  font-size: 13px;
  color: #909399;
}

.rw-panel-alert {
  margin: 12px 20px;
}

.rw-host-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.rw-host-names {
  color: #303133;
  font-size: 14px;
}

.rw-host-ids {
  font-size: 12px;
  color: #909399;
}

.rw-host-split {
  display: grid;
  grid-template-columns: minmax(0, 1.05fr) minmax(0, 0.95fr);
  gap: 20px;
  align-items: start;
}

.rw-host-form {
  min-width: 0;
}

.rw-presets {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 10px;
  width: 100%;
}

.rw-presets .el-button + .el-button {
  margin-left: 0;
}

.rw-presets-label {
  font-size: 13px;
  color: #606266;
}

.rw-host-perm-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 6px 12px;
  width: 100%;
}

.rw-host-perm-grid :deep(.el-checkbox) {
  margin-right: 0;
  height: auto;
  align-items: flex-start;
}

.rw-perm-name {
  font-weight: 500;
  color: #303133;
}

.rw-perm-desc {
  margin-left: 4px;
  font-size: 12px;
  color: #909399;
}

.rw-preview-pane {
  display: flex;
  flex-direction: column;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  background: #fafafa;
  overflow: hidden;
  min-height: 320px;
}

.rw-preview-header {
  padding: 12px 16px;
  border-bottom: 1px solid #ebeef5;
  background: #fff;
}

.rw-preview-header h4 {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
  color: #303133;
}

.rw-preview-header p {
  margin: 4px 0 0;
  font-size: 13px;
  color: #606266;
}

.rw-preview-body {
  flex: 1;
  background: #fff;
}

.rw-preview-placeholder {
  display: grid;
  place-items: center;
  height: 220px;
  color: #909399;
  font-size: 14px;
}

.rw-preview-footer {
  display: flex;
  justify-content: flex-end;
  padding: 8px 12px;
  border-top: 1px solid #ebeef5;
  background: #fff;
}

@media (max-width: 760px) {
  .rw-host-split {
    grid-template-columns: 1fr;
  }
}
</style>
