<template>
  <div class="storage-list">
    <el-alert
      v-if="defaultClassNotice"
      class="notice-alert"
      :type="defaultClassNotice.type"
      :closable="false"
      show-icon
      :title="defaultClassNotice.text"
    />

    <div class="toolbar">
      <div class="filters">
        <el-input v-model="keyword" placeholder="搜索 StorageClass / Provisioner" clearable class="filter-wide" @change="reload" />
      </div>
      <el-button class="black-button" :disabled="templateCapabilities?.canGenerate === false" @click="openTemplateDialog">
        <el-icon><DocumentAdd /></el-icon>
        生成 StorageClass YAML
      </el-button>
      <el-button class="black-button" :loading="loading" @click="loadData">
        <el-icon><Refresh /></el-icon>
        刷新
      </el-button>
    </div>

    <el-table :data="filteredItems" v-loading="loading" class="modern-table" empty-text="当前没有 StorageClass">
      <el-table-column label="StorageClass" min-width="260" fixed>
        <template #default="{ row }">
          <div class="name-cell">
            <el-icon class="name-icon"><Box /></el-icon>
            <div>
              <div class="name-line">
                <span class="name-text">{{ row.displayName || row.storageClassName || '未指定 StorageClass' }}</span>
                <el-tag v-if="row.defaultClass || row.isDefault" size="small" type="success">默认</el-tag>
              </div>
              <div class="sub-text">{{ row.provisioner || 'provisioner 未知' }}</div>
            </div>
          </div>
        </template>
      </el-table-column>
      <el-table-column label="绑定 / 回收" min-width="210">
        <template #default="{ row }">
          <div>{{ row.volumeBindingMode || '-' }}</div>
          <div class="sub-text">{{ row.reclaimPolicy || '-' }}</div>
        </template>
      </el-table-column>
      <el-table-column label="扩容" width="110">
        <template #default="{ row }">
          <el-tag :type="row.allowExpansion ? 'success' : 'info'" size="small">
            {{ row.allowExpansion ? 'enabled' : 'disabled' }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column label="PVC / PV" width="130">
        <template #default="{ row }">
          <div>PVC {{ row.pvcCount || 0 }}</div>
          <div class="sub-text">PV {{ row.pvCount || 0 }}</div>
        </template>
      </el-table-column>
      <el-table-column label="申请容量" width="140">
        <template #default="{ row }">{{ formatBytes(row.requestedBytes) }}</template>
      </el-table-column>
      <el-table-column label="参数" min-width="220">
        <template #default="{ row }">
          <div v-if="Object.keys(row.parametersSummary || {}).length" class="param-tags">
            <el-tag v-for="(value, key) in row.parametersSummary" :key="key" size="small" type="info">
              {{ key }}={{ value }}
            </el-tag>
          </div>
          <span v-else class="sub-text">-</span>
          <div v-if="row.redaction?.redactedKeys" class="sub-text">已隐藏 {{ row.redaction.redactedKeys }} 个敏感参数</div>
        </template>
      </el-table-column>
      <el-table-column label="Mount / Topology" min-width="220">
        <template #default="{ row }">
          <div v-if="row.mountOptions?.length" class="param-tags">
            <el-tag v-for="item in row.mountOptions.slice(0, 3)" :key="item" size="small" type="info">{{ item }}</el-tag>
            <span v-if="row.mountOptions.length > 3" class="sub-text">+{{ row.mountOptions.length - 3 }}</span>
          </div>
          <div v-if="row.allowedTopologies?.length" class="sub-text">allowedTopologies {{ row.allowedTopologies.length }} 条</div>
          <span v-if="!row.mountOptions?.length && !row.allowedTopologies?.length" class="sub-text">-</span>
        </template>
      </el-table-column>
      <el-table-column label="诊断项" min-width="220">
        <template #default="{ row }">
          <StorageFindingTags :findings="findingsOf(row)" />
        </template>
      </el-table-column>
      <el-table-column label="存活时间" width="120">
        <template #default="{ row }">{{ formatAge(row.ageSeconds) }}</template>
      </el-table-column>
      <el-table-column label="操作" width="170" fixed="right" align="center">
        <template #default="{ row }">
          <el-button link @click="openDetail(row)">详情</el-button>
          <el-tooltip :content="row.storageClassName ? '查看 YAML' : '未指定 StorageClass 没有 YAML'" placement="top">
            <el-button link class="action-btn" :disabled="!row.storageClassName" @click="openYAML(row)">
              <el-icon :size="18"><Document /></el-icon>
            </el-button>
          </el-tooltip>
        </template>
      </el-table-column>
    </el-table>

    <el-dialog v-model="yamlVisible" :title="`StorageClass YAML - ${selected?.storageClassName || ''}`" width="900px" class="yaml-dialog">
      <pre class="yaml-view">{{ yamlContent }}</pre>
      <template #footer>
        <el-button type="primary" @click="yamlVisible = false">关闭</el-button>
      </template>
    </el-dialog>

    <StorageClassDetailDrawer
      v-model="detailVisible"
      :cluster-id="clusterId"
      :storage-class="selected"
      @open-template="openTemplateDialog"
      @show-p-v-cs="showPVCs"
      @show-p-vs="showPVs"
    />

    <el-dialog v-model="templateVisible" title="生成 StorageClass YAML" width="980px" class="storage-template-dialog">
      <div class="template-layout">
        <el-alert
          class="template-alert"
          type="info"
          :closable="false"
          show-icon
          title="默认只生成 YAML，不直接修改集群。提交创建只有在后端 feature flag、平台管理员和 Kubernetes RBAC 同时满足时才会显示。"
        />
        <el-alert
          v-if="templateCapabilities && !templateCapabilities.canApply"
          class="template-alert"
          type="warning"
          :closable="false"
          show-icon
          :title="templateCapabilityText"
        />

        <div class="template-form-grid">
          <el-form label-position="top">
            <el-form-item label="模板">
              <el-select v-model="templateForm.template" @change="handleTemplateChange">
                <el-option
                  v-for="item in templateOptions"
                  :key="item.key"
                  :label="item.name"
                  :value="item.key"
                >
                  <span>{{ item.name }}</span>
                  <span class="option-sub">{{ item.provisioner || item.description }}</span>
                </el-option>
              </el-select>
            </el-form-item>
          </el-form>
          <el-form label-position="top">
            <el-form-item label="名称">
              <el-input v-model="templateForm.name" placeholder="例如 nfs-client" />
            </el-form-item>
          </el-form>
          <el-form label-position="top">
            <el-form-item label="Provisioner">
              <el-input v-model="templateForm.provisioner" placeholder="CSI driver 或 provisioner 名称" />
            </el-form-item>
          </el-form>
          <el-form label-position="top">
            <el-form-item label="VolumeBindingMode">
              <el-select v-model="templateForm.volumeBindingMode">
                <el-option label="Immediate" value="Immediate" />
                <el-option label="WaitForFirstConsumer" value="WaitForFirstConsumer" />
              </el-select>
            </el-form-item>
          </el-form>
          <el-form label-position="top">
            <el-form-item label="ReclaimPolicy">
              <el-select v-model="templateForm.reclaimPolicy">
                <el-option label="Delete" value="Delete" />
                <el-option label="Retain" value="Retain" />
              </el-select>
            </el-form-item>
          </el-form>
          <el-form label-position="top">
            <el-form-item label="选项">
              <div class="template-switches">
                <el-switch v-model="templateForm.allowVolumeExpansion" active-text="允许扩容" />
                <el-switch v-model="templateForm.setDefault" active-text="默认类" />
              </div>
            </el-form-item>
          </el-form>
        </div>

        <div class="template-params">
          <div class="section-title">参数白名单</div>
          <div v-for="(row, index) in parameterRows" :key="index" class="param-row">
            <el-select v-model="row.key" allow-create filterable default-first-option placeholder="参数名">
              <el-option v-for="key in currentParameterKeys" :key="key" :label="key" :value="key" />
            </el-select>
            <el-input v-model="row.value" placeholder="参数值" />
            <el-button text type="danger" @click="removeParameterRow(index)">移除</el-button>
          </div>
          <el-button text @click="addParameterRow">添加参数</el-button>
        </div>

        <div class="template-actions">
          <el-button @click="renderTemplate" :loading="rendering">重新生成 YAML</el-button>
          <el-button @click="copyTemplateYAML" :disabled="!templateYaml">复制 YAML</el-button>
          <el-button v-if="templateCapabilities?.canDryRun" @click="dryRunTemplate" :loading="dryRunning" :disabled="!templateYaml">
            Dry-run
          </el-button>
          <el-button
            v-if="templateCapabilities?.canApply"
            type="primary"
            class="black-button"
            @click="applyTemplate"
            :loading="applying"
            :disabled="!canSubmitTemplate"
          >
            创建 StorageClass
          </el-button>
        </div>

        <el-alert
          v-if="templateDryRunResult"
          class="template-alert"
          :type="templateDryRunResult.valid ? 'success' : 'error'"
          :closable="false"
          show-icon
          :title="templateDryRunResult.message"
        />
        <el-alert
          v-for="warning in templateWarnings"
          :key="warning"
          class="template-alert"
          type="warning"
          :closable="false"
          show-icon
          :title="warning"
        />

        <el-input
          v-model="templateYaml"
          class="yaml-editor"
          type="textarea"
          :rows="20"
          spellcheck="false"
          @input="markTemplateDirty"
        />
      </div>
      <template #footer>
        <el-button @click="templateVisible = false">关闭</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Box, Document, DocumentAdd, Refresh } from '@element-plus/icons-vue'
import { dump } from 'js-yaml'
import {
  applyStorageClassTemplate,
  dryRunStorageClassTemplate,
  getStorageClassGroups,
  getStorageClassYAML,
  getStorageClassTemplateCapabilities,
  renderStorageClassTemplate,
  type StorageClassGroup,
  type StorageClassTemplateCapabilities,
  type StorageClassTemplateDryRunResponse,
  type StorageClassTemplateRequest,
  type StorageDefaultClassDiagnostics,
  type StorageFinding
} from '@/api/kubernetes'
import {
  formatStorageBytes,
  normalizeStorageFindings
} from '../components/storage/storageDisplay'
import StorageClassDetailDrawer from '../components/storage/StorageClassDetailDrawer.vue'
import StorageFindingTags from '../components/storage/StorageFindingTags.vue'
import { normalizeStorageRouteQuery } from '../components/storage/useStorageRouteQuery'

const props = defineProps<{ clusterId?: number }>()
const emit = defineEmits(['refresh', 'count-update'])
const route = useRoute()
const router = useRouter()

const loading = ref(false)
const keyword = ref('')
const items = ref<StorageClassGroup[]>([])
const defaultDiagnostics = ref<StorageDefaultClassDiagnostics | undefined>()
const yamlVisible = ref(false)
const detailVisible = ref(false)
const yamlContent = ref('')
const selected = ref<StorageClassGroup | null>(null)
const templateVisible = ref(false)
const templateCapabilities = ref<StorageClassTemplateCapabilities>()
const rendering = ref(false)
const dryRunning = ref(false)
const applying = ref(false)
const templateYaml = ref('')
const templateYamlDirty = ref(false)
const templateWarnings = ref<string[]>([])
const templateDryRunResult = ref<StorageClassTemplateDryRunResponse | null>(null)
const parameterRows = ref<Array<{ key: string; value: string }>>([])
const templateForm = reactive<StorageClassTemplateRequest>({
  template: 'nfs-subdir',
  name: 'nfs-client-generated',
  provisioner: 'cluster.local/nfs-subdir-external-provisioner',
  reclaimPolicy: 'Delete',
  volumeBindingMode: 'Immediate',
  allowVolumeExpansion: true,
  setDefault: false,
  parameters: {},
  mountOptions: [],
  labels: {},
  annotations: {}
})

const filteredItems = computed(() => {
  const key = keyword.value.trim().toLowerCase()
  if (!key) return items.value
  return items.value.filter(item =>
    (item.storageClassName || '').toLowerCase().includes(key) ||
    (item.displayName || '').toLowerCase().includes(key) ||
    (item.provisioner || '').toLowerCase().includes(key)
  )
})

const defaultClassNotice = computed(() => {
  const diagnostics = defaultDiagnostics.value
  if (!diagnostics) return null
  if (diagnostics.count === 0) {
    return { type: 'warning' as const, text: '当前集群没有默认 StorageClass，未指定 storageClassName 的 PVC 可能无法动态供应。' }
  }
  if (diagnostics.count > 1) {
    return {
      type: 'warning' as const,
      text: `存在多个默认 StorageClass，当前实际默认类：${diagnostics.effectiveDefaultClass || '-'}`
    }
  }
  return null
})

const templateOptions = computed(() => templateCapabilities.value?.templates || [
  {
    key: 'nfs-subdir',
    name: 'NFS Subdir',
    provisioner: 'cluster.local/nfs-subdir-external-provisioner',
    description: '生成 NFS 动态供应 StorageClass YAML',
    parameters: ['archiveOnDelete', 'onDelete', 'pathPattern']
  },
  {
    key: 'local-path',
    name: 'local-path',
    provisioner: 'rancher.io/local-path',
    description: '生成 local-path StorageClass YAML',
    parameters: ['nodePath']
  },
  {
    key: 'csi-generic',
    name: '通用 CSI',
    description: '生成通用 CSI StorageClass YAML',
    parameters: ['type', 'fsType', 'encrypted', 'iops', 'throughput', 'csi.storage.k8s.io/fstype']
  }
])

const currentTemplate = computed(() => templateOptions.value.find(item => item.key === templateForm.template))
const currentParameterKeys = computed(() => currentTemplate.value?.parameters || [])
const templateCapabilityText = computed(() => {
  const reasons = templateCapabilities.value?.disabledReasons || []
  if (!reasons.length) return '当前仅开放 YAML 生成，未开放直接创建。'
  return `当前仅开放 YAML 生成：${reasons.join('；')}`
})
const canSubmitTemplate = computed(() =>
  Boolean(templateYaml.value.trim()) &&
  Boolean(templateDryRunResult.value?.valid) &&
  !templateYamlDirty.value
)

const loadData = async () => {
  if (!props.clusterId) return
  loading.value = true
  try {
    const data = await getStorageClassGroups(props.clusterId)
    items.value = data.items || []
    defaultDiagnostics.value = data.defaultClassDiagnostics
    emit('count-update', items.value.length)
  } catch {
    ElMessage.error('加载 StorageClass 失败')
    items.value = []
    defaultDiagnostics.value = undefined
    emit('count-update', 0)
  } finally {
    loading.value = false
  }
}

const applyRouteQuery = () => {
  if (route.query.tab !== 'storageclasses') return
  keyword.value = typeof route.query.keyword === 'string' ? route.query.keyword : ''
}

const syncRouteQuery = () => {
  if (route.query.tab !== 'storageclasses') return
  router.replace({
    query: normalizeStorageRouteQuery(route.query as Record<string, unknown>, 'storageclasses', {
      tab: 'storageclasses',
      keyword: keyword.value
    })
  })
}

const reload = () => {
  syncRouteQuery()
  loadData()
}

const loadTemplateCapabilities = async () => {
  if (!props.clusterId) return
  try {
    templateCapabilities.value = await getStorageClassTemplateCapabilities(props.clusterId)
  } catch {
    templateCapabilities.value = undefined
  }
}

const openYAML = async (row: StorageClassGroup) => {
  if (!props.clusterId || !row.storageClassName) return
  selected.value = row
  try {
    const data = await getStorageClassYAML(props.clusterId, row.storageClassName)
    yamlContent.value = dump(data, { indent: 2, lineWidth: -1 })
    yamlVisible.value = true
  } catch {
    ElMessage.error('获取 YAML 失败')
  }
}

const openDetail = (row: StorageClassGroup) => {
  selected.value = row
  detailVisible.value = true
}

const showPVCs = (storageClass?: string) => {
  router.replace({ query: normalizeStorageRouteQuery(route.query as Record<string, unknown>, 'pvcs', { tab: 'pvcs', storageClass }) })
}

const showPVs = (storageClass?: string) => {
  router.replace({ query: normalizeStorageRouteQuery(route.query as Record<string, unknown>, 'pvs', { tab: 'pvs', storageClass }) })
}

const findingsOf = (row: StorageClassGroup): StorageFinding[] => normalizeStorageFindings(row.findings, row.riskReasons)

const openTemplateDialog = async () => {
  if (!props.clusterId) return
  if (!templateCapabilities.value) {
    await loadTemplateCapabilities()
  }
  templateVisible.value = true
  if (!templateYaml.value) {
    resetTemplateDefaults(templateForm.template || 'nfs-subdir')
    await renderTemplate()
  }
}

const handleTemplateChange = async () => {
  resetTemplateDefaults(templateForm.template || 'nfs-subdir')
  await renderTemplate()
}

const resetTemplateDefaults = (template: string) => {
  templateForm.template = template
  templateForm.reclaimPolicy = 'Delete'
  templateForm.setDefault = false
  templateForm.mountOptions = []
  templateForm.labels = {}
  templateForm.annotations = {}
  templateDryRunResult.value = null
  templateYamlDirty.value = false

  if (template === 'local-path') {
    templateForm.name = 'local-path-generated'
    templateForm.provisioner = 'rancher.io/local-path'
    templateForm.volumeBindingMode = 'WaitForFirstConsumer'
    templateForm.allowVolumeExpansion = false
    parameterRows.value = []
  } else if (template === 'csi-generic') {
    templateForm.name = 'csi-storage-generated'
    templateForm.provisioner = ''
    templateForm.volumeBindingMode = 'WaitForFirstConsumer'
    templateForm.allowVolumeExpansion = true
    parameterRows.value = [{ key: 'fsType', value: 'ext4' }]
  } else {
    templateForm.name = 'nfs-client-generated'
    templateForm.provisioner = 'cluster.local/nfs-subdir-external-provisioner'
    templateForm.volumeBindingMode = 'Immediate'
    templateForm.allowVolumeExpansion = true
    parameterRows.value = [{ key: 'archiveOnDelete', value: 'true' }]
  }
}

const buildTemplateRequest = (): StorageClassTemplateRequest => {
  const parameters: Record<string, string> = {}
  parameterRows.value.forEach(row => {
    const key = row.key.trim()
    const value = row.value.trim()
    if (key && value) parameters[key] = value
  })
  return {
    ...templateForm,
    parameters
  }
}

const renderTemplate = async () => {
  if (!props.clusterId) return
  rendering.value = true
  try {
    const data = await renderStorageClassTemplate(props.clusterId, buildTemplateRequest())
    templateYaml.value = data.yaml
    templateWarnings.value = data.warnings || []
    templateDryRunResult.value = null
    templateYamlDirty.value = false
  } catch {
    // request 拦截器已经提示错误
  } finally {
    rendering.value = false
  }
}

const markTemplateDirty = () => {
  templateYamlDirty.value = true
  templateDryRunResult.value = null
}

const dryRunTemplate = async () => {
  if (!props.clusterId || !templateYaml.value.trim()) return
  dryRunning.value = true
  try {
    const data = await dryRunStorageClassTemplate(props.clusterId, templateYaml.value)
    templateDryRunResult.value = data
    templateYamlDirty.value = false
    ElMessage.success('StorageClass dry-run 通过')
  } catch (error: any) {
    templateDryRunResult.value = error?.response?.data?.data || {
      valid: false,
      message: error?.message || 'StorageClass dry-run 未通过'
    }
  } finally {
    dryRunning.value = false
  }
}

const applyTemplate = async () => {
  if (!props.clusterId || !canSubmitTemplate.value) return
  try {
    await ElMessageBox.confirm(
      '该操作会在集群中创建 StorageClass。请确认 YAML 已 dry-run 通过，并且这是管理员有意提交的存储供应策略。',
      '确认创建 StorageClass',
      { type: 'warning', confirmButtonText: '创建', cancelButtonText: '取消' }
    )
  } catch {
    return
  }
  applying.value = true
  try {
    const data = await applyStorageClassTemplate(props.clusterId, templateYaml.value)
    ElMessage.success(`StorageClass ${data.storageClassName} 已创建`)
    templateVisible.value = false
    await loadData()
  } finally {
    applying.value = false
  }
}

const copyTemplateYAML = async () => {
  if (!templateYaml.value) return
  try {
    await navigator.clipboard.writeText(templateYaml.value)
    ElMessage.success('YAML 已复制')
  } catch {
    ElMessage.error('复制失败，请手动选择 YAML 内容')
  }
}

const addParameterRow = () => {
  parameterRows.value.push({ key: '', value: '' })
}

const removeParameterRow = (index: number) => {
  parameterRows.value.splice(index, 1)
}

const formatBytes = formatStorageBytes

const formatAge = (seconds?: number) => {
  if (!seconds) return '-'
  const days = Math.floor(seconds / 86400)
  if (days > 0) return `${days}d`
  const hours = Math.floor(seconds / 3600)
  if (hours > 0) return `${hours}h`
  const minutes = Math.floor(seconds / 60)
  return `${minutes || 1}m`
}

watch(() => props.clusterId, () => {
  applyRouteQuery()
  loadTemplateCapabilities()
})
watch(() => route.query, () => {
  if (route.query.tab !== 'storageclasses') return
  applyRouteQuery()
})
onMounted(() => {
  applyRouteQuery()
  loadTemplateCapabilities()
})
defineExpose({ loadData })
</script>

<style scoped>
.storage-list {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.notice-alert {
  border-radius: 8px;
}

.toolbar {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  align-items: center;
  margin-bottom: 12px;
}

.filters {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}

.filter-wide {
  width: 280px;
}

.name-cell,
.name-line,
.param-tags,
.finding-tags {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.name-icon {
  color: #d4af37;
}

.name-text {
  font-weight: 600;
  color: #303133;
}

.sub-text {
  font-size: 12px;
  color: #909399;
}

.yaml-view {
  max-height: 560px;
  overflow: auto;
  padding: 12px;
  margin: 0;
  background: #1f2937;
  color: #f9fafb;
  border-radius: 6px;
  font-size: 12px;
  line-height: 1.6;
}

.storage-template-dialog :deep(.el-dialog__body) {
  padding-top: 8px;
}

.template-layout {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.template-alert {
  border-radius: 8px;
}

.template-form-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px 12px;
}

.template-switches {
  display: flex;
  align-items: center;
  gap: 14px;
  min-height: 32px;
}

.template-params {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 10px;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  background: #fafafa;
}

.section-title {
  font-size: 13px;
  font-weight: 600;
  color: #303133;
}

.param-row {
  display: grid;
  grid-template-columns: 240px minmax(0, 1fr) 70px;
  gap: 8px;
  align-items: center;
}

.template-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.yaml-editor :deep(textarea) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  font-size: 12px;
  line-height: 1.55;
}

.option-sub {
  float: right;
  margin-left: 16px;
  max-width: 420px;
  overflow: hidden;
  color: #909399;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (max-width: 980px) {
  .template-form-grid {
    grid-template-columns: 1fr;
  }

  .param-row {
    grid-template-columns: 1fr;
  }
}
</style>
