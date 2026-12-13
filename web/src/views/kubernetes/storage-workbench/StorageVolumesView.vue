<template>
  <div class="storage-view">
    <div class="storage-status-strip">
      <div class="storage-segmented" role="group" aria-label="存储卷范围">
        <button
          v-for="opt in volumeTypeOptions"
          :key="opt.value"
          type="button"
          class="storage-segmented-btn"
          :aria-pressed="filters.volumeType === opt.value"
          @click="selectVolumeType(opt.value)"
        >
          {{ opt.label }}
        </button>
      </div>

      <div class="storage-stat-pills" role="group" aria-label="存储卷状态摘要">
        <button
          type="button"
          class="storage-stat-pill"
          :class="{ 'is-active': activeStat === 'all' }"
          @click="applySummary('all')"
        >
          全部 <strong>{{ summary?.total ?? '-' }}</strong>
        </button>
        <button
          type="button"
          class="storage-stat-pill"
          :class="{ 'is-active': activeStat === 'bound' }"
          @click="applySummary('bound')"
        >
          <i class="storage-dot is-success" aria-hidden="true" />
          已绑定 <strong>{{ boundCountText }}</strong>
        </button>
        <button
          type="button"
          class="storage-stat-pill"
          :class="{ 'is-active': activeStat === 'pending', 'is-warn': (summary?.pending || 0) > 0 }"
          @click="applySummary('pending')"
        >
          <i class="storage-dot" :class="(summary?.pending || 0) > 0 ? 'is-warning' : 'is-muted'" aria-hidden="true" />
          等待绑定 <strong>{{ summary?.pending ?? '-' }}</strong>
        </button>
        <button
          type="button"
          class="storage-stat-pill"
          :class="{ 'is-active': activeStat === 'attention', 'is-warn': (summary?.attention || 0) > 0 }"
          @click="applySummary('attention')"
        >
          <i class="storage-dot" :class="(summary?.attention || 0) > 0 ? 'is-danger' : 'is-muted'" aria-hidden="true" />
          存在异常 <strong>{{ summary?.attention ?? '-' }}</strong>
        </button>
        <button
          v-if="missingUsage"
          type="button"
          class="storage-stat-pill is-active"
          @click="clearMissingUsage"
        >
          用量缺失 ×
        </button>
      </div>
    </div>

    <div class="storage-toolbar">
      <el-input
        v-model="filters.q"
        clearable
        size="default"
        placeholder="搜索 PVC、PV 或使用方"
        aria-label="搜索存储卷"
        :prefix-icon="Search"
        class="storage-filter-input"
        @change="applyFilters"
      />
      <el-select
        v-model="filters.namespace"
        clearable
        filterable
        :disabled="filters.volumeType === 'unpaired-pv'"
        :placeholder="filters.volumeType === 'unpaired-pv' ? '未配对 PV 无命名空间' : '全部命名空间'"
        aria-label="筛选命名空间"
        class="storage-filter-select"
        @change="applyFilters"
      >
        <el-option v-for="item in namespaceFacets" :key="item.value" :label="facetLabel(item)" :value="item.value" />
      </el-select>
      <el-select
        v-model="filters.storageClass"
        clearable
        filterable
        placeholder="全部存储类"
        aria-label="筛选存储类"
        class="storage-filter-select"
        @change="applyFilters"
      >
        <el-option v-for="item in storageClassFacets" :key="item.value" :label="facetLabel(item)" :value="item.value" />
      </el-select>
      <el-select
        v-model="filters.status"
        clearable
        placeholder="全部状态"
        aria-label="筛选存储卷状态"
        class="storage-filter-select-sm"
        @change="applyFilters"
      >
        <el-option
          v-for="item in statusFacets"
          :key="item.value"
          :label="`${phaseDisplayLabel(item.value)} (${item.count})`"
          :value="item.value"
        />
      </el-select>
      <div class="storage-toolbar-actions">
        <el-button v-if="hasActiveFilters" link @click="resetFilters">清空筛选</el-button>
      </div>
    </div>

    <p v-if="pageData?.totalComplete === false" class="storage-note">
      当前资源采集未覆盖全量，摘要与列表仅展示已采集的可见范围。
    </p>
    <el-alert v-if="errorText" class="storage-alert" type="error" :closable="false" show-icon :title="errorText">
      <el-button link @click="loadData">重新加载</el-button>
    </el-alert>

    <el-table
      :data="items"
      v-loading="loading"
      row-key="id"
      class="storage-table volume-table"
      empty-text="当前筛选范围内没有存储卷"
      :row-class-name="volumeRowClass"
      @row-click="openRowDetail($event, 'overview')"
    >
      <el-table-column label="存储卷" min-width="240" fixed>
        <template #default="{ row }">
          <button type="button" class="storage-resource-name" @click.stop="openRowDetail(row, 'overview')">
            <span class="storage-resource-icon" :class="{ 'is-gold': actionableFindings(row).length > 0 }">
              <el-icon aria-hidden="true"><Coin /></el-icon>
            </span>
            <span class="storage-cell">
              <span class="storage-subline">
                <strong :title="primaryTitle(row)">{{ primaryName(row) }}</strong>
                <span v-if="row.kind !== 'claim'" class="storage-kind-chip">PV</span>
              </span>
              <span class="storage-subline">
                <span v-if="row.namespace" class="storage-ns-chip">{{ row.namespace }}</span>
                <small v-if="secondaryRef(row)" :title="secondaryFullRef(row)">{{ secondaryRef(row) }}</small>
              </span>
            </span>
          </button>
        </template>
      </el-table-column>

      <el-table-column label="状态" width="142">
        <template #default="{ row }">
          <div class="storage-diagnostic">
            <el-tag :type="storageWorkbenchStatusTone(row.phase)" size="small" effect="light">
              {{ phaseDisplayLabel(row.phase) }}
            </el-tag>
            <el-tag
              v-if="actionableFindings(row).length"
              :type="storageWorkbenchFindingTone(actionableFindings(row)[0])"
              size="small"
              effect="plain"
              :title="actionableFindings(row).map((f) => f.message).join('；')"
            >
              {{ actionableFindings(row)[0].message }}
            </el-tag>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="容量 / 用量" min-width="195">
        <template #default="{ row }">
          <StorageVolumeUsage :volume="row" />
        </template>
      </el-table-column>

      <el-table-column label="存储类" min-width="165">
        <template #default="{ row }">
          <div class="storage-cell">
            <span class="storage-class-name" :title="row.storageClass || '未指定存储类'">
              {{ row.storageClass || '未指定' }}
            </span>
            <small>{{ relationBadge(row) }}</small>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="使用方" min-width="190">
        <template #default="{ row }">
          <div class="storage-cell">
            <template v-if="row.consumerStatus === 'collected'">
              <template v-if="(row.consumerCount || 0) > 0">
                <span class="storage-subline">
                  <strong class="consumer-primary" :title="consumerDisplay(row).raw">{{ consumerDisplay(row).primary }}</strong>
                  <span class="storage-ns-chip">{{ row.consumerCount }} Pod</span>
                </span>
                <small v-if="consumerSubtext(row)" class="consumer-sub" :title="(row.consumerNames || []).join('\n')">
                  {{ consumerSubtext(row) }}
                </small>
              </template>
              <span v-else class="storage-secondary">未挂载</span>
            </template>
            <span v-else class="storage-secondary">{{ storageWorkbenchConsumerStatusLabel(row.consumerStatus) }}</span>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="操作" width="152" align="right" fixed="right">
        <template #default="{ row }">
          <div class="storage-row-actions" @click.stop>
            <el-button link type="primary" @click="openRowDetail(row, 'overview')">详情</el-button>
            <el-button
              v-if="row.kind === 'claim' && row.ref"
              link
              type="primary"
              :disabled="row.phase !== 'Bound'"
              @click="triggerRowAction(row, 'pvc.expand')"
            >
              扩容
            </el-button>
            <el-dropdown trigger="click" @command="handleRowCommand(row, $event)">
              <el-button link :icon="MoreFilled" :aria-label="`更多操作 ${primaryName(row)}`" />
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item command="events">事件诊断</el-dropdown-item>
                  <el-dropdown-item command="yaml">查看 YAML</el-dropdown-item>
                  <el-dropdown-item v-if="row.kind === 'claim'" command="usage">容量趋势</el-dropdown-item>
                  <el-dropdown-item
                    v-if="row.kind === 'claim' && row.ref && snapshotsAvailable"
                    command="snapshot"
                    divided
                  >
                    创建快照
                  </el-dropdown-item>
                  <el-dropdown-item v-if="row.kind === 'claim' && row.ref" command="metadata" :divided="!snapshotsAvailable">
                    更新标签与注解
                  </el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
          </div>
        </template>
      </el-table-column>
    </el-table>

    <div v-if="pageData" class="storage-footer">
      <span>{{ pageData.totalComplete === false ? '已采集' : '共' }} {{ pageData.total }} 条</span>
      <el-pagination
        v-model:current-page="filters.page"
        :page-size="filters.pageSize"
        :pager-count="5"
        :total="pageData.total"
        layout="slot, prev, pager, next"
        @current-change="changePage"
      >
        <el-select
          v-model="filters.pageSize"
          class="storage-page-size"
          aria-label="每页显示条数"
          @change="changePageSize"
        >
          <el-option v-for="size in [20, 50, 100]" :key="size" :value="size" :label="`${size} 条/页`" />
        </el-select>
      </el-pagination>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, toRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Coin, MoreFilled, Search } from '@element-plus/icons-vue'
import { preferenceField, useKubernetesPreferences } from '../composables/useKubernetesPreferences'
import {
  getStorageWorkbenchVolumes,
  isStorageWorkbenchRequestCanceled,
  type StorageWorkbenchDataStatus,
  type StorageWorkbenchFacetValue,
  type StorageWorkbenchVolume,
  type StorageWorkbenchVolumePage,
  type StorageWorkbenchVolumeQuery
} from '@/api/storageWorkbench'
import type { StorageAction } from '@/api/storagePlans'
import type { StorageDrawerOpenPayload, StorageResourceActionPayload } from '../Storage.vue'
import StorageVolumeUsage from './StorageVolumeUsage.vue'
import {
  formatStorageConsumerDisplay,
  normalizeStorageWorkbenchRouteQuery,
  normalizeStorageWorkbenchTab,
  parseStorageWorkbenchVolumeQuery,
  shortStorageResourceName,
  storageWorkbenchConsumerStatusLabel,
  storageWorkbenchErrorMessage,
  storageWorkbenchFindingTone,
  storageWorkbenchStatusLabel,
  storageWorkbenchStatusTone
} from './storageWorkbenchModel'

const props = defineProps<{ clusterId?: number; snapshotsAvailable?: boolean }>()
const emit = defineEmits<{
  (event: 'meta-update', value: { snapshotAt?: string; dataStatus?: StorageWorkbenchDataStatus | 'error' }): void
  (event: 'count-update', value: number): void
  (event: 'configure-datasource'): void
  (event: 'open-detail', payload: StorageDrawerOpenPayload): void
  (event: 'run-action', payload: StorageResourceActionPayload): void
}>()

const route = useRoute()
const router = useRouter()

const volumeTypeOptions = [
  { value: 'pvc', label: 'PVC' },
  { value: 'pv', label: '全部 PV' },
  { value: 'unpaired-pv', label: '未配对 PV' }
] as const

const filters = reactive(parseStorageWorkbenchVolumeQuery(route.query as Record<string, unknown>))
const pagePreferences = useKubernetesPreferences({
  page: 'storage-volumes',
  cluster: toRef(props, 'clusterId'),
  publishContext: false,
  fields: {
    pageSize: preferenceField(toRef(filters, 'pageSize'), {
      query: 'pageSize',
      default: 20,
      validate: (value) => Number.isInteger(value) && value > 0 && value <= 100
    })
  },
  onReset: () => {
    Object.assign(filters, {
      volumeType: 'pvc',
      q: '',
      namespace: '',
      status: '',
      storageClass: '',
      attention: false,
      usage: '',
      page: 1
    })
    return syncRouteAndLoad()
  }
})

const missingUsage = computed({
  get: () => filters.usage === 'missing',
  set: (value: boolean) => {
    filters.usage = value ? 'missing' : ''
  }
})

const pageData = ref<StorageWorkbenchVolumePage | null>(null)
const loading = ref(false)
const errorText = ref('')
let requestSequence = 0
let activeController: AbortController | undefined
let routeSyncInProgress = false
let scheduledLoad: number | undefined

const items = computed(() => pageData.value?.items || [])
const summary = computed(() => pageData.value?.summary)

const boundCountText = computed(() => {
  const s = summary.value
  if (!s) return '-'
  const boundFacet = pageData.value?.facets?.statuses?.find((item) => item.value === 'Bound')
  if (boundFacet) return boundFacet.count
  return Math.max(0, s.total - s.pending - s.lost - s.released - s.failed)
})

const activeStat = computed(() => {
  if (filters.attention) return 'attention'
  if (filters.status === 'Pending') return 'pending'
  if (filters.status === 'Bound') return 'bound'
  if (!filters.status && !filters.usage) return 'all'
  return ''
})

const hasActiveFilters = computed(() =>
  Boolean(filters.q || filters.namespace || filters.status || filters.storageClass || filters.attention || filters.usage)
)

const withSelectedFacet = (list: StorageWorkbenchFacetValue[] | null | undefined, value?: string) => {
  const values = list || []
  if (!value || values.some((item) => item.value === value)) return values
  return [{ value, count: 0 }, ...values]
}
const namespaceFacets = computed(() => withSelectedFacet(pageData.value?.facets?.namespaces, filters.namespace))
const storageClassFacets = computed(() => withSelectedFacet(pageData.value?.facets?.storageClasses, filters.storageClass))
const statusFacets = computed(() => {
  const values = pageData.value?.facets?.statuses || []
  if (values.length) return withSelectedFacet(values, filters.status)
  return withSelectedFacet(
    ['Bound', 'Pending', 'Lost', 'Available', 'Released', 'Failed'].map((value) => ({ value, count: 0 })),
    filters.status
  )
})

const facetLabel = (item: StorageWorkbenchFacetValue) =>
  item.count > 0 ? `${item.value || '未指定'} (${item.count})` : item.value || '未指定'

const phaseLabels: Record<string, string> = {
  Bound: '已绑定',
  Pending: '等待绑定',
  Available: '可用',
  Released: '已释放',
  Lost: '已丢失',
  Failed: '失败'
}
const phaseDisplayLabel = (phase?: string) => phaseLabels[phase || ''] || storageWorkbenchStatusLabel(phase)

const primaryName = (row: StorageWorkbenchVolume) => {
  if (row.kind === 'claim') return row.name
  return row.pvcName || row.name
}
const primaryTitle = (row: StorageWorkbenchVolume) =>
  row.kind === 'claim' ? row.name : row.pvcName ? `${row.pvcName} (PV: ${row.name})` : row.name

const secondaryRef = (row: StorageWorkbenchVolume) => {
  if (row.kind === 'claim') return row.pvName ? `PV ${shortStorageResourceName(row.pvName, 22)}` : ''
  return row.pvcName ? shortStorageResourceName(row.name, 26) : '未绑定 PVC'
}
const secondaryFullRef = (row: StorageWorkbenchVolume) => (row.kind === 'claim' ? row.pvName || '' : row.name)

const relationBadge = (row: StorageWorkbenchVolume) => {
  if (row.relationStatus) return storageWorkbenchStatusLabel(row.relationStatus)
  return row.kind === 'orphan_pv' ? '未配对' : '-'
}

const consumerDisplay = (row: StorageWorkbenchVolume) => {
  const first = (row.consumerNames || [])[0]
  if (!first) return { primary: '已挂载', raw: '' }
  return formatStorageConsumerDisplay(first)
}

const consumerSubtext = (row: StorageWorkbenchVolume) => {
  const names = row.consumerNames || []
  if (!names.length) return ''
  const first = formatStorageConsumerDisplay(names[0])
  if (names.length > 1) {
    return first.secondary ? `${shortStorageResourceName(first.secondary, 22)} 等 ${names.length} 个` : `共 ${names.length} 个使用方`
  }
  return first.secondary ? shortStorageResourceName(first.secondary, 26) : ''
}

const actionableFindings = (row: StorageWorkbenchVolume) =>
  (row.findings || []).filter((item) => item.severity === 'error' || item.severity === 'warning')
const volumeRowClass = ({ row }: { row: StorageWorkbenchVolume }) => (actionableFindings(row).length ? 'attention-row' : '')

const requestParams = (reuseSnapshot = false): StorageWorkbenchVolumeQuery => ({
  volumeType: filters.volumeType,
  snapshotId: reuseSnapshot ? pageData.value?.snapshotId : undefined,
  usage: filters.usage || undefined,
  q: filters.q || undefined,
  namespace: filters.volumeType === 'unpaired-pv' ? undefined : filters.namespace || undefined,
  status: filters.status || undefined,
  attention: filters.attention || undefined,
  storageClass: filters.storageClass || undefined,
  page: filters.page,
  pageSize: filters.pageSize
})

const isSnapshotExpiredError = (error: unknown) => {
  if (!error || typeof error !== 'object') return false
  const resp = (error as { response?: { status?: number; data?: { reasonCode?: string } } }).response
  return resp?.status === 409 && resp?.data?.reasonCode === 'SNAPSHOT_EXPIRED'
}

const loadData = async (reuseSnapshot = false) => {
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
    let data: StorageWorkbenchVolumePage
    try {
      data = await getStorageWorkbenchVolumes(props.clusterId, requestParams(reuseSnapshot), {
        signal: controller.signal
      })
    } catch (firstError) {
      if (reuseSnapshot && isSnapshotExpiredError(firstError) && !controller.signal.aborted) {
        data = await getStorageWorkbenchVolumes(props.clusterId, requestParams(false), {
          signal: controller.signal
        })
      } else {
        throw firstError
      }
    }
    if (sequence !== requestSequence || controller.signal.aborted) return
    pageData.value = data
    filters.page = data.page || filters.page
    filters.pageSize = data.pageSize || filters.pageSize
    emit('meta-update', { snapshotAt: data.snapshotAt, dataStatus: data.dataStatus })
    emit('count-update', data.summary?.total ?? data.total ?? 0)
  } catch (error) {
    if (isStorageWorkbenchRequestCanceled(error) || controller.signal.aborted || sequence !== requestSequence) return
    pageData.value = null
    errorText.value = storageWorkbenchErrorMessage(error, '存储卷列表加载失败')
    emit('meta-update', { dataStatus: 'error' })
  } finally {
    if (sequence === requestSequence) loading.value = false
  }
}

const syncRouteAndLoad = async (reuseSnapshot = false) => {
  if (!props.clusterId) return
  routeSyncInProgress = true
  try {
    await router.replace({
      query: normalizeStorageWorkbenchRouteQuery(route.query as Record<string, unknown>, 'volumes', {
        clusterId: props.clusterId,
        tab: 'volumes',
        volumeType: filters.volumeType,
        usage: filters.usage,
        q: filters.q,
        namespace: filters.volumeType === 'unpaired-pv' ? '' : filters.namespace,
        status: filters.status,
        storageClass: filters.storageClass,
        attention: filters.attention,
        page: filters.page,
        pageSize: filters.pageSize
      })
    })
  } finally {
    routeSyncInProgress = false
  }
  await loadData(reuseSnapshot)
}

const selectVolumeType = (value: 'pvc' | 'pv' | 'unpaired-pv') => {
  if (filters.volumeType === value) return
  filters.volumeType = value
  if (value === 'unpaired-pv') filters.namespace = ''
  filters.page = 1
  void syncRouteAndLoad(false)
}

const applyFilters = () => {
  filters.page = 1
  void syncRouteAndLoad(false)
}

const applySummary = (key: 'all' | 'bound' | 'pending' | 'attention') => {
  filters.page = 1
  filters.usage = ''
  if (key === 'all') {
    filters.attention = false
    filters.status = ''
  } else if (key === 'bound') {
    filters.attention = false
    filters.status = filters.status === 'Bound' ? '' : 'Bound'
  } else if (key === 'pending') {
    filters.attention = false
    filters.status = filters.status === 'Pending' ? '' : 'Pending'
  } else if (key === 'attention') {
    filters.status = ''
    filters.attention = !filters.attention
  }
  void syncRouteAndLoad(false)
}

const clearMissingUsage = () => {
  filters.usage = ''
  applyFilters()
}

const resetFilters = () => {
  Object.assign(filters, { q: '', namespace: '', status: '', storageClass: '', attention: false, usage: '' })
  applyFilters()
}

const changePage = (page: number) => {
  filters.page = page
  void syncRouteAndLoad(true)
}

const changePageSize = (size: number) => {
  filters.pageSize = size
  filters.page = 1
  void syncRouteAndLoad(false)
}

const openRowDetail = (row: StorageWorkbenchVolume, tab: 'overview' | 'usage' | 'events' | 'yaml' = 'overview') => {
  emit('open-detail', { ref: row.ref, tab, volume: row })
}

const triggerRowAction = (row: StorageWorkbenchVolume, action: StorageAction) => {
  if (!row.ref) return
  emit('run-action', {
    action,
    target: action === 'snapshot.create' ? undefined : row.ref,
    source: action === 'snapshot.create' ? row.ref : undefined,
    currentCapacity: row.requestedBytes !== undefined ? String(row.requestedBytes) : undefined
  })
}

const handleRowCommand = (row: StorageWorkbenchVolume, command: string) => {
  if (command === 'events' || command === 'yaml' || command === 'usage') {
    openRowDetail(row, command)
  } else if (command === 'snapshot') {
    triggerRowAction(row, 'snapshot.create')
  } else if (command === 'metadata') {
    triggerRowAction(row, 'metadata.update')
  }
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
      Object.assign(filters, parseStorageWorkbenchVolumeQuery(route.query as Record<string, unknown>))
    }
    scheduleLoad()
  }
)

watch(
  () => route.query,
  (query) => {
    if (routeSyncInProgress || !props.clusterId || normalizeStorageWorkbenchTab(query.tab) !== 'volumes') return
    const next = parseStorageWorkbenchVolumeQuery(query as Record<string, unknown>)
    const changed =
      next.volumeType !== filters.volumeType ||
      next.usage !== filters.usage ||
      next.q !== filters.q ||
      next.namespace !== filters.namespace ||
      next.status !== filters.status ||
      next.storageClass !== filters.storageClass ||
      next.attention !== filters.attention ||
      next.page !== filters.page ||
      next.pageSize !== filters.pageSize
    if (!changed) return
    Object.assign(filters, next)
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

defineExpose({ reload: () => loadData(false) })
</script>

<style scoped>
.storage-class-name {
  color: var(--storage-text);
  font-weight: 500;
  overflow-wrap: anywhere;
}

.consumer-primary {
  font-size: 13px;
  font-weight: 500;
  color: var(--storage-text);
  overflow-wrap: anywhere;
}

.consumer-sub {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 220px;
}
</style>
