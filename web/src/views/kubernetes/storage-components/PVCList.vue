<template>
  <div class="storage-list">
    <div class="toolbar">
      <div class="filters">
        <el-input v-model="query.keyword" placeholder="搜索 PVC / PV / StorageClass" clearable class="filter-wide" @change="reload" />
        <el-select v-model="query.namespace" placeholder="Namespace" clearable class="filter" @change="reload">
          <el-option label="全部" value="" />
          <el-option v-for="ns in namespaces" :key="ns.name" :label="ns.name" :value="ns.name" />
        </el-select>
        <el-select v-model="query.phase" placeholder="Phase" clearable class="filter" @change="reload">
          <el-option label="Bound" value="Bound" />
          <el-option label="Pending" value="Pending" />
          <el-option label="Lost" value="Lost" />
        </el-select>
        <el-select v-model="query.usageStatus" placeholder="用量采集" clearable class="filter" @change="reload">
          <el-option label="未采集" value="not_collected" />
          <el-option label="部分采集" value="partial" />
          <el-option label="已采集" value="collected" />
          <el-option label="采集异常" value="error" />
          <el-option label="不支持" value="not_supported" />
        </el-select>
        <el-select v-model="query.riskLevel" placeholder="风险范围" clearable class="filter" @change="reload">
          <el-option label="只看风险" value="problem" />
          <el-option label="只看提示" value="notice" />
        </el-select>
        <el-select v-model="query.riskSeverity" placeholder="诊断级别" clearable class="filter" @change="reload">
          <el-option label="Error" value="error" />
          <el-option label="Warning" value="warning" />
          <el-option label="Info" value="info" />
        </el-select>
        <el-input v-model="query.riskCode" placeholder="诊断代码" clearable class="filter" @change="reload" />
      </div>
      <el-button class="black-button" :loading="loading" @click="reload">
        <el-icon><Refresh /></el-icon>
        刷新
      </el-button>
    </div>

    <el-table :data="items" v-loading="loading" class="modern-table">
      <el-table-column label="PVC" min-width="260" fixed>
        <template #default="{ row }">
          <div class="name-cell">
            <el-icon class="name-icon"><Coin /></el-icon>
            <div>
              <div class="name-text">{{ row.pvcName || row.name }}</div>
              <div class="sub-text">{{ row.namespace }}</div>
            </div>
          </div>
        </template>
      </el-table-column>
      <el-table-column label="Phase" width="110">
        <template #default="{ row }">
          <el-tag :type="phaseTag(row.phase)" size="small">{{ row.phase }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="StorageClass" min-width="180">
        <template #default="{ row }">
          <span>{{ storageClassText(row) }}</span>
        </template>
      </el-table-column>
      <el-table-column label="PV / 关系" min-width="220">
        <template #default="{ row }">
          <div>{{ row.pvName || '-' }}</div>
          <el-tag size="small" :type="relationTag(row.relationStatus)">{{ relationText(row.relationStatus) }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="容量" min-width="180">
        <template #default="{ row }">
          <div>申请 {{ formatBytes(row.requestedBytes) }}</div>
          <div class="sub-text">PV {{ formatBytes(row.pvCapacityBytes) }}</div>
        </template>
      </el-table-column>
      <el-table-column label="用量" min-width="170">
        <template #default="{ row }">
          <StorageUsageCell :row="row" />
        </template>
      </el-table-column>
      <el-table-column label="Pod" width="120">
        <template #default="{ row }">
          <span v-if="row.podRefs?.status === 'collected'">{{ row.podRefs.activePods }} / {{ row.podRefs.totalPods }}</span>
          <el-tag v-else size="small" type="info">{{ row.podRefs?.status || 'unknown' }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="诊断项" min-width="240">
        <template #default="{ row }">
          <StorageFindingTags :findings="findingsOf(row)" />
        </template>
      </el-table-column>
      <el-table-column label="操作" width="180" fixed="right" align="center">
        <template #default="{ row }">
          <el-button link @click="openDetail(row)">详情</el-button>
          <el-tooltip content="查看 YAML" placement="top">
            <el-button link class="action-btn" @click="openYAML(row)">
              <el-icon :size="18"><Document /></el-icon>
            </el-button>
          </el-tooltip>
          <el-button link @click="copyKubectl(row)">kubectl</el-button>
        </template>
      </el-table-column>
    </el-table>

    <div class="pager">
      <span class="sub-text">估算总数 {{ page.totalEstimated || items.length }}</span>
      <el-select v-model="query.limit" class="limit-select" @change="reload">
        <el-option :value="25" label="25 条" />
        <el-option :value="50" label="50 条" />
        <el-option :value="100" label="100 条" />
      </el-select>
      <el-button :disabled="!continueStack.length || loading" @click="prevPage">上一页</el-button>
      <el-button :disabled="!page.continue || loading" @click="nextPage">下一页</el-button>
    </div>

    <el-dialog v-model="yamlVisible" :title="`PVC YAML - ${selected?.namespace}/${selected?.pvcName || selected?.name}`" width="900px" class="yaml-dialog">
      <pre class="yaml-view">{{ yamlContent }}</pre>
      <template #footer>
        <el-button type="primary" @click="yamlVisible = false">关闭</el-button>
      </template>
    </el-dialog>

    <StorageVolumeDetailDrawer
      v-model="detailVisible"
      :cluster-id="clusterId"
      :volume="selected"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Coin, Document, Refresh } from '@element-plus/icons-vue'
import { dump } from 'js-yaml'
import {
  getNamespaces,
  getPersistentVolumeClaimYAML,
  getStoragePVCs,
  type StorageFinding,
  type StorageListPage,
  type StorageOverviewQuery,
  type StorageVolumeCardItem
} from '@/api/kubernetes'
import {
  formatStorageBytes,
  normalizeStorageFindings,
  storagePhaseTagType,
  storageRelationTagType,
  storageRelationText
} from '../components/storage/storageDisplay'
import StorageFindingTags from '../components/storage/StorageFindingTags.vue'
import StorageUsageCell from '../components/storage/StorageUsageCell.vue'
import StorageVolumeDetailDrawer from '../components/storage/StorageVolumeDetailDrawer.vue'
import { normalizeStorageRouteQuery } from '../components/storage/useStorageRouteQuery'

const props = defineProps<{ clusterId?: number; namespace?: string }>()
const emit = defineEmits(['refresh', 'count-update'])
const route = useRoute()
const router = useRouter()
const routeKeys = ['namespace', 'storageClass', 'phase', 'usageStatus', 'riskLevel', 'riskSeverity', 'riskCode', 'keyword', 'sortBy', 'sortOrder']

const loading = ref(false)
const namespaces = ref<Array<{ name: string }>>([])
const items = ref<StorageVolumeCardItem[]>([])
const page = ref<StorageListPage<StorageVolumeCardItem>>({ items: [], limit: 50, totalEstimated: 0 })
const continueStack = ref<string[]>([])
const yamlVisible = ref(false)
const detailVisible = ref(false)
const yamlContent = ref('')
const selected = ref<StorageVolumeCardItem | null>(null)
let routeSyncInProgress = false

const query = reactive<StorageOverviewQuery>({
  namespace: '',
  keyword: '',
  phase: '',
  riskSeverity: undefined,
  riskCode: '',
  limit: 50,
  continue: '',
  sortBy: 'risk',
  sortOrder: 'desc'
})

const applyRouteQuery = () => {
  if (route.query.tab !== 'pvcs') return
  for (const key of routeKeys) {
    const value = route.query[key]
    ;(query as any)[key] = typeof value === 'string' ? value : key === 'sortBy' ? query.sortBy : undefined
  }
  query.namespace = typeof route.query.namespace === 'string' ? route.query.namespace : ''
  query.limit = query.limit || 50
  query.sortBy = query.sortBy || 'risk'
  query.sortOrder = query.sortOrder || 'desc'
  query.continue = ''
  continueStack.value = []
}

const syncRouteQuery = () => {
  if (route.query.tab !== 'pvcs') return
  const next = normalizeStorageRouteQuery(route.query as Record<string, unknown>, 'pvcs', { ...query, tab: 'pvcs' })
  routeSyncInProgress = true
  router.replace({ query: next }).finally(() => {
    nextTick(() => {
      routeSyncInProgress = false
    })
  })
}

const requestParams = computed<StorageOverviewQuery>(() => ({
  ...query,
  namespace: props.namespace || query.namespace || undefined,
  keyword: query.keyword || undefined,
  phase: query.phase || undefined,
  riskCode: query.riskCode || undefined
}))

const loadNamespaces = async () => {
  if (!props.clusterId) return
  try {
    namespaces.value = await getNamespaces(props.clusterId)
  } catch {
    namespaces.value = []
  }
}

const loadData = async (showSuccess = false) => {
  if (!props.clusterId) return
  loading.value = true
  try {
    const data = await getStoragePVCs(props.clusterId, requestParams.value)
    page.value = data
    items.value = data.items || []
    emit('count-update', data.totalEstimated || data.items?.length || 0)
    if (showSuccess) ElMessage.success('刷新成功')
  } catch {
    ElMessage.error('获取 PVC 列表失败')
  } finally {
    loading.value = false
  }
}

const reload = () => {
  query.continue = ''
  continueStack.value = []
  syncRouteQuery()
  loadData()
}

const nextPage = () => {
  if (!page.value.continue) return
  continueStack.value.push(query.continue || '')
  query.continue = page.value.continue
  loadData()
}

const prevPage = () => {
  query.continue = continueStack.value.pop() || ''
  loadData()
}

const openYAML = async (row: StorageVolumeCardItem) => {
  if (!props.clusterId) return
  selected.value = row
  try {
    yamlContent.value = dump(await getPersistentVolumeClaimYAML(props.clusterId, row.namespace, row.pvcName || row.name || ''), { indent: 2, lineWidth: -1 })
    yamlVisible.value = true
  } catch {
    ElMessage.error('获取 YAML 失败')
  }
}

const openDetail = (row: StorageVolumeCardItem) => {
  selected.value = row
  detailVisible.value = true
}

const copyKubectl = async (row: StorageVolumeCardItem) => {
  const command = `kubectl describe pvc -n ${row.namespace} ${row.pvcName || row.name}`
  await navigator.clipboard.writeText(command)
  ElMessage.success('kubectl 已复制')
}

const findingsOf = (row: StorageVolumeCardItem): StorageFinding[] => normalizeStorageFindings(row.findings, row.riskReasons)
const storageClassText = (row: StorageVolumeCardItem) => row.storageClass?.name || row.storageClassName || '-'
const relationText = storageRelationText
const relationTag = storageRelationTagType
const phaseTag = storagePhaseTagType
const formatBytes = formatStorageBytes

watch(() => props.clusterId, () => { applyRouteQuery(); loadNamespaces() })
watch(() => props.namespace, reload)
watch(() => route.query, () => {
  if (route.query.tab !== 'pvcs') return
  if (routeSyncInProgress) return
  applyRouteQuery()
  loadData()
})

onMounted(() => {
  applyRouteQuery()
  loadNamespaces()
})

defineExpose({ loadData })
</script>

<style scoped>
.storage-list { width: 100%; }
.toolbar { display: flex; justify-content: space-between; gap: 12px; margin-bottom: 12px; padding: 12px 16px; background: #fff; border-radius: 8px; box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04); }
.filters { display: flex; flex-wrap: wrap; gap: 10px; flex: 1; }
.filter { width: 150px; }
.filter-wide { width: 260px; }
.black-button { background: #000 !important; color: #fff !important; border-color: #000 !important; border-radius: 8px; }
.modern-table { border-radius: 8px; overflow: hidden; }
.name-cell { display: flex; align-items: center; gap: 10px; }
.name-icon { width: 34px; height: 34px; background: #111; color: #d4af37; border-radius: 8px; display: inline-flex; align-items: center; justify-content: center; border: 1px solid #d4af37; }
.name-text { font-weight: 600; color: #303133; }
.sub-text { color: #909399; font-size: 12px; }
.finding-tags { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; }
.action-btn { color: #d4af37; }
.pager { display: flex; justify-content: flex-end; align-items: center; gap: 10px; margin-top: 12px; }
.limit-select { width: 100px; }
.yaml-view { margin: 0; padding: 16px; max-height: 620px; overflow: auto; background: #0d0d0d; color: #d4af37; border-radius: 6px; font-family: Monaco, Menlo, Consolas, monospace; font-size: 13px; line-height: 1.6; }
</style>
