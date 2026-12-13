<template>
  <div class="storage-list">
    <div class="toolbar">
      <div class="filters">
        <el-input v-model="query.keyword" placeholder="搜索 Namespace" clearable class="filter-wide" @change="reload" />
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
        <el-select v-model="query.sortBy" placeholder="排序" class="filter" @change="reload">
          <el-option label="申请容量" value="requestedBytes" />
          <el-option label="风险" value="risk" />
          <el-option label="PVC 数量" value="pvcCount" />
          <el-option label="Namespace" value="namespace" />
        </el-select>
      </div>
      <el-button class="black-button" :loading="loading" @click="reload">
        <el-icon><Refresh /></el-icon>
        刷新
      </el-button>
    </div>

    <el-table :data="items" v-loading="loading" class="modern-table" empty-text="当前范围内没有 Namespace 容量数据">
      <el-table-column label="Namespace" min-width="200" fixed>
        <template #default="{ row }">
          <div class="name-cell">
            <el-icon class="name-icon"><Collection /></el-icon>
            <div>
              <div class="name-text">{{ row.namespace || '-' }}</div>
              <div class="sub-text">PVC {{ row.pvcCount || 0 }}</div>
            </div>
          </div>
        </template>
      </el-table-column>
      <el-table-column label="PVC" width="150">
        <template #default="{ row }">
          <div>Bound {{ row.boundPVCCount || 0 }}</div>
          <div class="sub-text">Pending {{ row.pendingPVCCount || 0 }} / Lost {{ row.lostPVCCount || 0 }}</div>
        </template>
      </el-table-column>
      <el-table-column label="申请容量" width="140">
        <template #default="{ row }">{{ formatStorageBytes(row.requestedBytes) }}</template>
      </el-table-column>
      <el-table-column label="采集率" width="150">
        <template #default="{ row }">
          <div>{{ usageRatioText(row) }}</div>
          <div class="sub-text">已采集 {{ collectedCount(row) }} / {{ row.pvcCount || 0 }}</div>
        </template>
      </el-table-column>
      <el-table-column label="风险" width="130">
        <template #default="{ row }">
          <el-tag :type="row.riskObjectCount ? 'warning' : 'success'" size="small">
            {{ row.riskObjectCount || 0 }}
          </el-tag>
          <span class="sub-text"> 提示 {{ row.noticeObjectCount || 0 }}</span>
        </template>
      </el-table-column>
      <el-table-column type="expand">
        <template #default="{ row }">
          <div class="expand-grid">
            <span>PV 容量 {{ formatStorageBytes(row.pvCapacityBytes) }}</span>
            <span>已用 {{ formatStorageBytes(row.usedBytes) }}</span>
            <span>未采集 {{ row.usageNotCollectedCount || 0 }}</span>
            <span>采集异常 {{ row.usageErrorCount || 0 }}</span>
          </div>
        </template>
      </el-table-column>
      <el-table-column label="操作" width="120" fixed="right" align="center">
        <template #default="{ row }">
          <el-button link @click="openPVCs(row.namespace)">查看 PVC</el-button>
        </template>
      </el-table-column>
    </el-table>
  </div>
</template>

<script setup lang="ts">
import { nextTick, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Collection, Refresh } from '@element-plus/icons-vue'
import {
  getStorageNamespaceSummaries,
  type StorageNamespaceSummary,
  type StorageOverviewQuery
} from '@/api/kubernetes'
import { formatStorageBytes } from '../components/storage/storageDisplay'
import { normalizeStorageRouteQuery } from '../components/storage/useStorageRouteQuery'

const props = defineProps<{ clusterId?: number }>()
const emit = defineEmits(['refresh', 'count-update'])
const route = useRoute()
const router = useRouter()

const loading = ref(false)
const items = ref<StorageNamespaceSummary[]>([])
let routeSyncInProgress = false

const query = reactive<StorageOverviewQuery>({
  keyword: '',
  usageStatus: undefined,
  riskLevel: undefined,
  sortBy: 'requestedBytes',
  sortOrder: 'desc'
})

const applyRouteQuery = () => {
  if (route.query.tab !== 'namespaces') return
  query.keyword = typeof route.query.keyword === 'string' ? route.query.keyword : ''
  query.usageStatus = typeof route.query.usageStatus === 'string' ? route.query.usageStatus as any : undefined
  query.riskLevel = typeof route.query.riskLevel === 'string' ? route.query.riskLevel as any : undefined
  query.sortBy = typeof route.query.sortBy === 'string' ? route.query.sortBy : 'requestedBytes'
  query.sortOrder = route.query.sortOrder === 'asc' || route.query.sortOrder === 'desc' ? route.query.sortOrder : 'desc'
}

const syncRouteQuery = () => {
  const next = normalizeStorageRouteQuery(route.query as Record<string, unknown>, 'namespaces', { ...query, tab: 'namespaces' })
  routeSyncInProgress = true
  router.replace({ query: next }).finally(() => {
    nextTick(() => {
      routeSyncInProgress = false
    })
  })
}

const loadData = async () => {
  if (!props.clusterId) return
  loading.value = true
  try {
    const data = await getStorageNamespaceSummaries(props.clusterId, {
      ...query,
      keyword: query.keyword || undefined
    })
    items.value = data.items || []
    emit('count-update', items.value.length)
  } catch {
    ElMessage.error('获取 Namespace 容量治理失败')
    items.value = []
    emit('count-update', 0)
  } finally {
    loading.value = false
  }
}

const reload = () => {
  syncRouteQuery()
  loadData()
}

const collectedCount = (row: StorageNamespaceSummary) => (row.usageCollectedCount || 0) + (row.usagePartialCount || 0)

const usageRatioText = (row: StorageNamespaceSummary) => {
  if (!row.pvcCount) return '-'
  return `${Math.round((collectedCount(row) / row.pvcCount) * 100)}%`
}

const openPVCs = (namespace: string) => {
  router.replace({ query: normalizeStorageRouteQuery(route.query as Record<string, unknown>, 'pvcs', { tab: 'pvcs', namespace }) })
}

watch(() => props.clusterId, () => { applyRouteQuery() })
watch(() => route.query, () => {
  if (route.query.tab !== 'namespaces') return
  if (routeSyncInProgress) return
  applyRouteQuery()
  loadData()
})

onMounted(() => {
  applyRouteQuery()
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
.expand-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 10px; color: #606266; font-size: 12px; }

@media (max-width: 1023px) {
  .toolbar { align-items: stretch; flex-direction: column; }
  .filter,
  .filter-wide { width: 100%; }
  .expand-grid { grid-template-columns: 1fr; }
}
</style>
