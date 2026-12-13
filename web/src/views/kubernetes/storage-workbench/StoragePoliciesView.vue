<template>
  <div class="storage-view">
    <div class="storage-status-strip">
      <div class="storage-stat-pills" role="group" aria-label="存储类状态摘要">
        <button
          type="button"
          class="storage-stat-pill"
          :class="{ 'is-active': !filters.attention }"
          @click="setAttention(false)"
        >
          全部存储类 <strong>{{ pageData?.total ?? '-' }}</strong>
        </button>
        <span class="storage-stat-pill is-static">
          <i class="storage-dot is-success" aria-hidden="true" />
          默认存储类 <strong>{{ pageData ? defaultCount : '-' }}</strong>
        </span>
        <span class="storage-stat-pill is-static">
          支持扩容 <strong>{{ pageData ? expandableCount : '-' }}</strong>
        </span>
        <button
          type="button"
          class="storage-stat-pill"
          :class="{ 'is-active': filters.attention, 'is-warn': attentionVolumeCount > 0 }"
          @click="setAttention(!filters.attention)"
        >
          <i class="storage-dot" :class="attentionVolumeCount > 0 ? 'is-warning' : 'is-muted'" aria-hidden="true" />
          关联异常卷 <strong>{{ pageData ? attentionVolumeCount : '-' }}</strong>
        </button>
      </div>
    </div>

    <div class="storage-toolbar">
      <el-input
        v-model="filters.q"
        clearable
        placeholder="搜索存储类名称或供应器"
        aria-label="搜索存储类"
        :prefix-icon="Search"
        class="storage-filter-input"
        @change="applyFilters"
      />
      <el-checkbox v-model="filters.attention" @change="applyFilters">仅看含异常卷</el-checkbox>
      <div class="storage-toolbar-actions">
        <el-button v-if="filters.q || filters.attention" link @click="resetFilters">清空筛选</el-button>
      </div>
    </div>

    <el-alert v-if="errorText" class="storage-alert" type="error" :closable="false" show-icon :title="errorText">
      <el-button link @click="loadData">重新加载</el-button>
    </el-alert>

    <el-table
      :data="items"
      v-loading="loading"
      row-key="name"
      class="storage-table policy-table"
      empty-text="当前筛选范围内没有存储类"
      :row-class-name="policyRowClass"
      @row-click="openDetail($event, 'overview')"
    >
      <el-table-column label="存储类" min-width="240" fixed>
        <template #default="{ row }">
          <button type="button" class="storage-resource-name" @click.stop="openDetail(row, 'overview')">
            <span class="storage-resource-icon" :class="{ 'is-gold': row.isDefault }">
              <el-icon aria-hidden="true"><Box /></el-icon>
            </span>
            <span class="storage-cell">
              <span class="storage-subline">
                <strong>{{ row.name }}</strong>
                <span v-if="row.isDefault" class="storage-default-chip">默认</span>
              </span>
              <small>{{ row.provisioner || '未报告供应器' }}</small>
            </span>
          </button>
        </template>
      </el-table-column>

      <el-table-column label="供卷与回收" min-width="190">
        <template #default="{ row }">
          <div class="storage-cell">
            <span>{{ bindingLabel(row.volumeBindingMode) }}</span>
            <small>回收策略 {{ row.reclaimPolicy || '-' }}</small>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="在线扩容" width="118">
        <template #default="{ row }">
          <el-tag :type="row.allowExpansion ? 'success' : 'info'" size="small" effect="light">
            {{ row.allowExpansion ? '允许扩容' : '不支持' }}
          </el-tag>
        </template>
      </el-table-column>

      <el-table-column label="关联存储卷" min-width="180">
        <template #default="{ row }">
          <div class="storage-cell">
            <span class="storage-subline">
              <el-button link type="primary" @click.stop="openVolumes(row, 'all')">{{ relatedVolumesText(row) }}</el-button>
              <el-button
                v-if="row.attentionCount"
                link
                type="warning"
                @click.stop="openVolumes(row, 'attention')"
              >
                {{ row.attentionCount }} 个异常
              </el-button>
            </span>
            <small v-if="!row.attentionCount">运行正常</small>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="操作" width="128" align="right" fixed="right">
        <template #default="{ row }">
          <div class="storage-row-actions" @click.stop>
            <el-button link type="primary" @click="openDetail(row, 'overview')">详情</el-button>
            <el-button link type="primary" @click="openDetail(row, 'yaml')">YAML</el-button>
          </div>
        </template>
      </el-table-column>
    </el-table>

    <div v-if="pageData" class="storage-footer">
      <span>共 {{ pageData.total }} 个存储类</span>
      <span>关联卷数量基于当前账号可见命名空间统计</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, toRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Box, Search } from '@element-plus/icons-vue'
import { useKubernetesPreferences } from '../composables/useKubernetesPreferences'
import {
  getStorageWorkbenchPolicies,
  isStorageWorkbenchRequestCanceled,
  type StorageWorkbenchDataStatus,
  type StorageWorkbenchPolicy,
  type StorageWorkbenchPolicyPage
} from '@/api/storageWorkbench'
import type { StorageDrawerOpenPayload } from '../Storage.vue'
import {
  normalizeStorageWorkbenchRouteQuery,
  normalizeStorageWorkbenchTab,
  storageWorkbenchErrorMessage,
  storageWorkbenchPolicyVolumeRoute,
  storageWorkbenchRelatedVolumesStatusLabel
} from './storageWorkbenchModel'

const props = defineProps<{ clusterId?: number }>()
const emit = defineEmits<{
  (event: 'meta-update', value: { snapshotAt?: string; dataStatus?: StorageWorkbenchDataStatus | 'error' }): void
  (event: 'count-update', value: number): void
  (event: 'configure-datasource'): void
  (event: 'open-detail', payload: StorageDrawerOpenPayload): void
}>()

const route = useRoute()
const router = useRouter()

function routeText(value: unknown): string {
  const candidate = Array.isArray(value) ? value[0] : value
  return typeof candidate === 'string' ? candidate.trim() : ''
}
function routeBoolean(value: unknown): boolean {
  return ['true', '1', 'yes', 'on'].includes(routeText(value).toLowerCase())
}

const filters = reactive({
  q: routeText(route.query.q) || routeText(route.query.keyword) || '',
  attention: routeBoolean(route.query.attention) || routeText(route.query.riskLevel) === 'problem'
})

const pagePreferences = useKubernetesPreferences({
  page: 'storage-policies',
  cluster: toRef(props, 'clusterId'),
  publishContext: false,
  onReset: () => {
    filters.q = ''
    filters.attention = false
    return syncRouteAndLoad()
  }
})

const pageData = ref<StorageWorkbenchPolicyPage | null>(null)
const loading = ref(false)
const errorText = ref('')
let requestSequence = 0
let activeController: AbortController | undefined
let routeSyncInProgress = false
let scheduledLoad: number | undefined

const items = computed(() => pageData.value?.items || [])
const defaultCount = computed(() => items.value.filter((item) => item.isDefault).length)
const expandableCount = computed(() => items.value.filter((item) => item.allowExpansion).length)
const attentionVolumeCount = computed(() => items.value.reduce((sum, item) => sum + (item.attentionCount || 0), 0))

const bindingLabel = (value?: string) =>
  ({ Immediate: '立即绑定', WaitForFirstConsumer: '等待首次使用方' })[value || ''] || value || '-'

const actionableFindings = (row: StorageWorkbenchPolicy) =>
  (row.findings || []).filter((item) => item.severity === 'error' || item.severity === 'warning')
const policyRowClass = ({ row }: { row: StorageWorkbenchPolicy }) =>
  row.attentionCount > 0 || actionableFindings(row).length ? 'attention-row' : ''

const relatedVolumesText = (row: StorageWorkbenchPolicy) => {
  if (row.relatedVolumesStatus === 'complete') return `${row.volumeCount} 个卷`
  if (row.relatedVolumesStatus === 'partial') return `已见 ${row.volumeCount} 个卷`
  return storageWorkbenchRelatedVolumesStatusLabel(row.relatedVolumesStatus) || `${row.volumeCount} 个卷`
}

const loadData = async () => {
  if (!props.clusterId) return
  if (scheduledLoad !== undefined) {
    window.clearTimeout(scheduledLoad)
    scheduledLoad = undefined
  }
  activeController?.abort()
  const controller = new AbortController()
  activeController = controller
  const sequence = ++requestSequence
  loading.value = true
  errorText.value = ''
  try {
    const data = await getStorageWorkbenchPolicies(
      props.clusterId,
      { q: filters.q || undefined, attention: filters.attention || undefined },
      { signal: controller.signal }
    )
    if (sequence !== requestSequence || controller.signal.aborted) return
    pageData.value = data
    emit('meta-update', { snapshotAt: data.snapshotAt, dataStatus: data.dataStatus })
    emit('count-update', data.total ?? data.items.length)
  } catch (error) {
    if (isStorageWorkbenchRequestCanceled(error) || controller.signal.aborted || sequence !== requestSequence) return
    pageData.value = null
    errorText.value = storageWorkbenchErrorMessage(error, '存储类加载失败')
    emit('meta-update', { dataStatus: 'error' })
  } finally {
    if (sequence === requestSequence) loading.value = false
  }
}

const syncRouteAndLoad = async () => {
  if (!props.clusterId) return
  routeSyncInProgress = true
  try {
    await router.replace({
      query: normalizeStorageWorkbenchRouteQuery(route.query as Record<string, unknown>, 'policies', {
        clusterId: props.clusterId,
        tab: 'policies',
        q: filters.q,
        attention: filters.attention
      })
    })
  } finally {
    routeSyncInProgress = false
  }
  await loadData()
}

const applyFilters = () => {
  void syncRouteAndLoad()
}

const setAttention = (value: boolean) => {
  filters.attention = value
  applyFilters()
}

const resetFilters = () => {
  filters.q = ''
  filters.attention = false
  applyFilters()
}

const openDetail = (row: StorageWorkbenchPolicy, tab: 'overview' | 'yaml' = 'overview') => {
  emit('open-detail', { ref: row.ref, tab, policy: row })
}

const openVolumes = (row: StorageWorkbenchPolicy, view: 'all' | 'attention' | 'missing') => {
  void router.push({ query: storageWorkbenchPolicyVolumeRoute(props.clusterId, row.name, view) })
}

const scheduleLoad = () => {
  if (!props.clusterId) return
  if (scheduledLoad !== undefined) window.clearTimeout(scheduledLoad)
  scheduledLoad = window.setTimeout(() => {
    scheduledLoad = undefined
    void loadData()
  }, 0)
}

watch(
  () => props.clusterId,
  (clusterId, previous) => {
    if (!clusterId || clusterId === previous) return
    if (previous) {
      pageData.value = null
      filters.q = routeText(route.query.q) || routeText(route.query.keyword) || ''
      filters.attention = routeBoolean(route.query.attention) || routeText(route.query.riskLevel) === 'problem'
    }
    scheduleLoad()
  }
)

watch(
  () => route.query,
  (query) => {
    if (routeSyncInProgress || !props.clusterId || normalizeStorageWorkbenchTab(query.tab) !== 'policies') return
    const nextQ = routeText(query.q) || routeText(query.keyword) || ''
    const nextAttention = routeBoolean(query.attention) || routeText(query.riskLevel) === 'problem'
    if (nextQ === filters.q && nextAttention === filters.attention) return
    filters.q = nextQ
    filters.attention = nextAttention
    scheduleLoad()
  }
)

onMounted(() => {
  void pagePreferences
  if (props.clusterId) scheduleLoad()
})

onBeforeUnmount(() => {
  if (scheduledLoad !== undefined) window.clearTimeout(scheduledLoad)
  activeController?.abort()
})

defineExpose({ reload: loadData })
</script>

<style scoped>
.storage-stat-pill.is-static {
  cursor: default;
}
.storage-stat-pill.is-static:hover {
  border-color: transparent;
  background: var(--storage-soft);
}
</style>
