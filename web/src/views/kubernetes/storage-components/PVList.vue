<template>
  <div class="storage-list">
    <div class="toolbar">
      <div class="filters">
        <el-input v-model="query.keyword" placeholder="搜索 PV / Claim / Backend" clearable class="filter-wide" @change="reload" />
        <el-select v-model="query.phase" placeholder="Phase" clearable class="filter" @change="reload">
          <el-option label="Available" value="Available" />
          <el-option label="Bound" value="Bound" />
          <el-option label="Released" value="Released" />
          <el-option label="Failed" value="Failed" />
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

    <div class="quick-filter-row">
      <button type="button" class="quick-chip" @click="applyLifecycleFilter({ phase: 'Released', riskCode: '' })">Released</button>
      <button type="button" class="quick-chip" @click="applyLifecycleFilter({ phase: 'Failed', riskCode: '' })">Failed</button>
      <button type="button" class="quick-chip" @click="applyLifecycleFilter({ phase: '', riskCode: 'retain_released' })">Retain</button>
      <button type="button" class="quick-chip" @click="applyLifecycleFilter({ phase: '', riskCode: 'claim_uid_mismatch' })">UID 不匹配</button>
      <button type="button" class="quick-chip" @click="applyLifecycleFilter({ keyword: 'local' })">local PV</button>
      <button type="button" class="quick-chip" @click="applyLifecycleFilter({ riskCode: 'host_path_volume' })">hostPath</button>
    </div>

    <el-table :data="items" v-loading="loading" class="modern-table">
      <el-table-column label="PV" min-width="260" fixed>
        <template #default="{ row }">
          <div class="name-cell">
            <el-icon class="name-icon"><Folder /></el-icon>
            <div>
              <div class="name-text">{{ row.name }}</div>
              <div class="sub-text">{{ row.uid || '-' }}</div>
            </div>
          </div>
        </template>
      </el-table-column>
      <el-table-column label="Phase" width="120">
        <template #default="{ row }">
          <el-tag :type="phaseTag(row.phase)" size="small">{{ row.phase }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="StorageClass" prop="storageClassName" min-width="160" />
      <el-table-column label="Claim" min-width="220">
        <template #default="{ row }">
          <div>{{ row.claimRef?.namespace || '-' }} / {{ row.claimRef?.name || '-' }}</div>
          <el-tag size="small" :type="relationTag(row.relationStatus)">{{ relationText(row.relationStatus) }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="容量" width="130">
        <template #default="{ row }">{{ formatBytes(row.capacityBytes) }}</template>
      </el-table-column>
      <el-table-column label="访问模式" width="150">
        <template #default="{ row }">
          <span>{{ (row.accessModes || []).join(', ') || '-' }}</span>
        </template>
      </el-table-column>
      <el-table-column label="回收策略" prop="reclaimPolicy" width="120" />
      <el-table-column label="Backend" min-width="220">
        <template #default="{ row }">
          <div>{{ row.backend?.type || '-' }}</div>
          <div class="sub-text">{{ row.backend?.summary || '' }}</div>
        </template>
      </el-table-column>
      <el-table-column label="建议" min-width="220">
        <template #default="{ row }">
          <span class="sub-text">{{ storageLifecycleSuggestion(row) }}</span>
        </template>
      </el-table-column>
      <el-table-column label="诊断项" min-width="220">
        <template #default="{ row }">
          <StorageFindingTags :findings="findingsOf(row)" />
        </template>
      </el-table-column>
      <el-table-column label="操作" width="210" fixed="right" align="center">
        <template #default="{ row }">
          <el-button link @click="openDetail(row)">详情</el-button>
          <el-tooltip content="查看 YAML" placement="top">
            <el-button link class="action-btn" @click="openYAML(row)">
              <el-icon :size="18"><Document /></el-icon>
            </el-button>
          </el-tooltip>
          <el-button link @click="copyKubectl(row)">kubectl</el-button>
          <el-button link :disabled="!row.claimRef?.name" @click="jumpClaim(row)">Claim</el-button>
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

    <el-dialog v-model="yamlVisible" :title="`PV YAML - ${selected?.name}`" width="900px">
      <pre class="yaml-view">{{ yamlContent }}</pre>
      <template #footer>
        <el-button type="primary" @click="yamlVisible = false">关闭</el-button>
      </template>
    </el-dialog>

    <StoragePVDetailDrawer
      v-model="detailVisible"
      :cluster-id="clusterId"
      :pv="selected"
    />
  </div>
</template>

<script setup lang="ts">
import { nextTick, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Document, Folder, Refresh } from '@element-plus/icons-vue'
import { dump } from 'js-yaml'
import {
  getPersistentVolumeYAML,
  getStoragePVs,
  type StorageFinding,
  type StorageListPage,
  type StorageOverviewQuery,
  type StoragePVListItem
} from '@/api/kubernetes'
import {
  formatStorageBytes,
  normalizeStorageFindings,
  storageLifecycleSuggestion,
  storagePhaseTagType,
  storageRelationTagType,
  storageRelationText
} from '../components/storage/storageDisplay'
import StorageFindingTags from '../components/storage/StorageFindingTags.vue'
import StoragePVDetailDrawer from '../components/storage/StoragePVDetailDrawer.vue'
import { normalizeStorageRouteQuery } from '../components/storage/useStorageRouteQuery'

const props = defineProps<{ clusterId?: number }>()
const emit = defineEmits(['refresh', 'count-update'])
const route = useRoute()
const router = useRouter()
const routeKeys = ['storageClass', 'phase', 'riskLevel', 'riskSeverity', 'riskCode', 'keyword', 'sortBy', 'sortOrder']

const loading = ref(false)
const items = ref<StoragePVListItem[]>([])
const page = ref<StorageListPage<StoragePVListItem>>({ items: [], limit: 50, totalEstimated: 0 })
const continueStack = ref<string[]>([])
const yamlVisible = ref(false)
const detailVisible = ref(false)
const yamlContent = ref('')
const selected = ref<StoragePVListItem | null>(null)
let routeSyncInProgress = false

const query = reactive<StorageOverviewQuery>({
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
  if (route.query.tab !== 'pvs') return
  for (const key of routeKeys) {
    const value = route.query[key]
    ;(query as any)[key] = typeof value === 'string' ? value : undefined
  }
  query.limit = query.limit || 50
  query.sortBy = query.sortBy || 'risk'
  query.sortOrder = query.sortOrder || 'desc'
  query.continue = ''
  continueStack.value = []
}

const syncRouteQuery = () => {
  if (route.query.tab !== 'pvs') return
  const next = normalizeStorageRouteQuery(route.query as Record<string, unknown>, 'pvs', { ...query, tab: 'pvs' })
  routeSyncInProgress = true
  router.replace({ query: next }).finally(() => {
    nextTick(() => {
      routeSyncInProgress = false
    })
  })
}

const loadData = async (showSuccess = false) => {
  if (!props.clusterId) return
  loading.value = true
  try {
    const data = await getStoragePVs(props.clusterId, {
      ...query,
      keyword: query.keyword || undefined,
      phase: query.phase || undefined,
      riskCode: query.riskCode || undefined
    })
    page.value = data
    items.value = data.items || []
    emit('count-update', data.totalEstimated || data.items?.length || 0)
    if (showSuccess) ElMessage.success('刷新成功')
  } catch {
    ElMessage.error('获取 PV 列表失败')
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

const applyLifecycleFilter = (patch: Partial<StorageOverviewQuery>) => {
  Object.assign(query, patch)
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

const openYAML = async (row: StoragePVListItem) => {
  if (!props.clusterId) return
  selected.value = row
  try {
    yamlContent.value = dump(await getPersistentVolumeYAML(props.clusterId, row.name), { indent: 2, lineWidth: -1 })
    yamlVisible.value = true
  } catch {
    ElMessage.error('获取 YAML 失败')
  }
}

const openDetail = (row: StoragePVListItem) => {
  selected.value = row
  detailVisible.value = true
}

const copyKubectl = async (row: StoragePVListItem) => {
  await navigator.clipboard.writeText(`kubectl describe pv ${row.name}`)
  ElMessage.success('kubectl 已复制')
}

const jumpClaim = (row: StoragePVListItem) => {
  if (!row.claimRef?.name) return
  router.replace({
    query: normalizeStorageRouteQuery(route.query as Record<string, unknown>, 'pvcs', {
      tab: 'pvcs',
      namespace: row.claimRef.namespace,
      keyword: row.claimRef.name
    })
  })
}

const findingsOf = (row: StoragePVListItem): StorageFinding[] => normalizeStorageFindings(row.findings, row.riskReasons)
const phaseTag = storagePhaseTagType
const relationText = storageRelationText
const relationTag = storageRelationTagType
const formatBytes = formatStorageBytes

watch(() => props.clusterId, () => { applyRouteQuery() })
watch(() => route.query, () => {
  if (route.query.tab !== 'pvs') return
  if (routeSyncInProgress) return
  applyRouteQuery()
  loadData()
})
onMounted(() => { applyRouteQuery() })
defineExpose({ loadData })
</script>

<style scoped>
.storage-list { width: 100%; }
.toolbar { display: flex; justify-content: space-between; gap: 12px; margin-bottom: 12px; padding: 12px 16px; background: #fff; border-radius: 8px; box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04); }
.filters { display: flex; flex-wrap: wrap; gap: 10px; flex: 1; }
.filter { width: 150px; }
.filter-wide { width: 260px; }
.quick-filter-row { display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 12px; }
.quick-chip { background: #fff; border: 1px solid #dcdfe6; border-radius: 6px; color: #606266; cursor: pointer; font-size: 12px; padding: 7px 10px; }
.quick-chip:hover { border-color: #d4af37; color: #111; }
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
