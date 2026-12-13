<template>
  <main class="resource-explorer k8s-page-flow" aria-labelledby="explorer-title">
    <KubernetesPageHeader
      title-id="explorer-title"
      title="资源探索"
      :description="explorerMode === 'crd' ? '按生态分组浏览集群扩展资源 (CRD)，查看控制器状态、事件与脱敏 YAML。' : '跨集群检索 Kubernetes 资源、速览实时状态事件与查看依赖拓扑。'"
      :icon="Search"
    >
      <template #actions>
        <div class="mode-segmented" role="tablist" aria-label="资源探索模式">
          <button
            type="button"
            role="tab"
            class="mode-seg-btn"
            :class="{ active: explorerMode === 'standard' }"
            :aria-selected="explorerMode === 'standard'"
            @click="switchExplorerMode('standard')"
          >
            标准资源
          </button>
          <button
            type="button"
            role="tab"
            class="mode-seg-btn"
            :class="{ active: explorerMode === 'crd' }"
            :aria-selected="explorerMode === 'crd'"
            @click="switchExplorerMode('crd')"
          >
            扩展资源 (CRD)
          </button>
        </div>
        <el-button @click="openOperations()">我的操作</el-button>
        <el-button @click="copyLink">
          <el-icon style="margin-right: 4px;"><Link /></el-icon>
          复制视图链接
        </el-button>
      </template>
    </KubernetesPageHeader>

    <el-alert v-if="clusterError" :title="clusterError" type="error" :closable="false" show-icon />
    <el-empty v-else-if="!clustersLoading && !clusters.length" description="当前账号暂无已授权集群" />

    <section v-else-if="explorerMode === 'crd'" class="surface" aria-label="扩展资源探索">
      <CustomResourcesPanel :clusters="clusters" :active="explorerMode === 'crd'" />
    </section>

    <section v-else class="surface" aria-label="跨集群资源检索">
      <div class="quick-pills-bar" role="toolbar" aria-label="资源分类与状态快捷筛选">
        <div class="category-pills">
          <button
            v-for="cat in explorerCategories"
            :key="cat.key"
            type="button"
            class="pill-btn"
            :class="{ active: activeCategory === cat.key }"
            :aria-pressed="activeCategory === cat.key"
            @click="selectCategory(cat.kinds)"
          >
            {{ cat.label }}
          </button>
        </div>
        <div class="health-pills">
          <button
            type="button"
            class="pill-btn"
            :class="{ active: filters.health === '' }"
            :aria-pressed="filters.health === ''"
            @click="selectHealth('')"
          >
            全部状态
          </button>
          <button
            type="button"
            class="pill-btn pill-btn--danger"
            :class="{ active: filters.health === 'abnormal' }"
            :aria-pressed="filters.health === 'abnormal'"
            @click="selectHealth(filters.health === 'abnormal' ? '' : 'abnormal')"
          >
            <span class="dot dot--danger" />
            仅看异常
            <span v-if="abnormalTotal > 0 && filters.health === ''" class="pill-count">{{ abnormalTotal }}</span>
          </button>
        </div>
      </div>

      <KubernetesFilterBar
        as="form"
        class="resource-search-filters"
        aria-label="资源检索筛选条件"
        @submit.prevent="runSearch()"
      >
        <label class="cluster-filter">
          集群
          <el-select
            v-model="filters.clusterIds"
            multiple
            collapse-tags
            collapse-tags-tooltip
            placeholder="选择集群"
            aria-label="选择集群"
          >
            <el-option v-for="cluster in clusters" :key="cluster.id" :label="cluster.alias || cluster.name" :value="cluster.id" />
          </el-select>
        </label>
        <label class="ns-filter">
          命名空间
          <el-autocomplete
            v-model="filters.namespace"
            :fetch-suggestions="queryNamespaceSuggestions"
            clearable
            placeholder="全部授权命名空间"
            aria-label="命名空间"
            @focus="ensureNamespacesLoaded"
            @select="runSearch()"
            @keyup.enter="runSearch()"
          />
        </label>
        <label class="wide-filter">
          资源类型
          <el-select
            v-model="filters.kinds"
            multiple
            collapse-tags
            collapse-tags-tooltip
            placeholder="选择资源类型"
            aria-label="资源类型"
          >
            <el-option v-for="kind in explorerKinds" :key="kind" :label="kind" :value="kind" />
          </el-select>
        </label>
        <label class="label-filter">
          标签选择器
          <el-input
            v-model="filters.labelSelector"
            clearable
            placeholder="如 app=efp,env=prod"
            aria-label="标签选择器"
            @keyup.enter="runSearch()"
          />
        </label>
        <label class="keyword-filter">
          关键词
          <el-input
            v-model="filters.q"
            clearable
            placeholder="名称 / IP / 节点 / 镜像 / 域名"
            aria-label="资源名称"
            @keyup.enter="runSearch()"
          />
        </label>
        <template #actions>
          <el-button
            native-type="submit"
            class="black-button"
            :loading="searchLoading"
            :disabled="!filters.clusterIds.length || !filters.kinds.length"
          >
            查询
          </el-button>
        </template>
      </KubernetesFilterBar>

      <el-alert v-if="searchError" :title="searchError" type="error" :closable="false" show-icon />
      <el-alert
        v-if="searchDirty && searchData"
        title="筛选条件已更改，点击“查询”读取最新快照。"
        type="info"
        :closable="false"
        show-icon
      />

      <div class="result-toolbar">
        <div class="result-toolbar-left">
          <template v-if="searchData">
            <strong class="match-total">匹配 {{ searchData.total }} 项</strong>
            <template v-if="searchData.counts">
              <span class="count-chip count-chip--healthy">正常 {{ searchData.counts.healthy }}</span>
              <button
                v-if="abnormalTotal > 0"
                type="button"
                class="count-chip count-chip--abnormal is-clickable"
                @click="selectHealth(filters.health === 'abnormal' ? '' : 'abnormal')"
              >
                异常 {{ abnormalTotal }}
              </button>
            </template>
            <span class="snapshot-time">快照于 {{ displayTimestamp(searchData.snapshotAt) }}</span>
            <el-tag v-if="searchData.partial" type="warning" size="small">部分结果</el-tag>
          </template>
          <span v-else-if="searchLoading" class="snapshot-time">正在跨集群读取实时快照...</span>
        </div>

        <div class="result-toolbar-right">
          <ResourceLiveStatus
            :query="currentSearchQuery()"
            :active="!graphDrawerVisible"
            :ready="Boolean(searchData) && !searchDirty && !searchLoading"
            @refresh="runSearch()"
            @invalidate="invalidateSearch"
          />
        </div>
      </div>

      <ul v-if="visibleClusterStatuses.length" class="source-status" aria-label="各集群读取状态">
        <li v-for="source in visibleClusterStatuses" :key="source.clusterId">
          <el-tag :type="source.status === 'ready' ? 'success' : 'warning'" size="small">
            {{ clusterName(source.clusterId) }} · {{ sourceStatusLabel(source.status) }}
          </el-tag>
          <span v-if="source.message && source.status !== 'ready'">{{ source.message }}</span>
        </li>
      </ul>

      <el-table
        :data="displayedItems"
        v-loading="searchLoading"
        :empty-text="searchDirty ? '筛选条件已变化，请点击查询读取新结果' : searchError ? '当前没有可展示的结果' : '没有匹配的已授权资源'"
      >
        <el-table-column label="资源" min-width="235">
          <template #default="{ row }">
            <button type="button" class="name-button" @click="inspectResource(row)">{{ row.ref.name }}</button>
            <div class="subline">
              <span class="kind-tag">{{ row.ref.kind }}</span>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="集群" min-width="140">
          <template #default="{ row }">{{ clusterName(row.ref.clusterId) }}</template>
        </el-table-column>
        <el-table-column label="命名空间" min-width="135">
          <template #default="{ row }">
            <span v-if="row.ref.namespace">{{ row.ref.namespace }}</span>
            <span v-else class="scope-badge">集群级</span>
          </template>
        </el-table-column>
        <el-table-column label="状态" min-width="140">
          <template #default="{ row }">
            <span class="status-badge" :class="`status-badge--${inferResourceHealth(row)}`">{{ row.status }}</span>
          </template>
        </el-table-column>
        <el-table-column label="关键摘要" min-width="245" show-overflow-tooltip>
          <template #default="{ row }">
            <span class="summary-cell">{{ row.summary || '—' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="存活" width="100">
          <template #default="{ row }">
            <span class="age-cell" :title="row.createdAt ? displayTimestamp(row.createdAt) : ''">
              {{ formatRelativeAge(row.createdAt) }}
            </span>
          </template>
        </el-table-column>
        <el-table-column label="查看" width="175">
          <template #default="{ row }">
            <el-button link @click="inspectResource(row)">速览</el-button>
            <el-button v-if="graphKinds.includes(row.ref.kind)" link @click="openGraph(row.ref)">资源关系</el-button>
            <el-button v-if="resourceLoggingLocation(row.ref)" link @click="openLogs(row.ref)">日志</el-button>
          </template>
        </el-table-column>
      </el-table>

      <div class="pagination">
        <span>第 {{ pageNumber }} 页</span>
        <el-button :disabled="!previousCursors.length || searchLoading || searchDirty" @click="previousPage">上一页</el-button>
        <el-button :disabled="!searchData?.nextCursor || searchLoading || searchDirty" @click="nextPage">下一页</el-button>
      </div>
    </section>

    <ResourceQuickInspectDrawer
      v-model="resourceDrawerVisible"
      :target="selectedResource"
      :snapshot-item="selectedSnapshotItem"
      :cluster-name="selectedResource ? clusterName(selectedResource.clusterId) : ''"
      @navigate="goToResource"
      @graph="openGraph"
      @logs="openLogs"
      @debug="openDebugSession"
      @service-access="openServiceAccess"
      @ci-credentials="openCICredentials"
      @bind-application="bindToApplication"
      @filter-label="applyLabelFilter"
    />

    <el-drawer
      v-model="graphDrawerVisible"
      title="资源关系"
      size="min(1080px, 96vw)"
      @closed="handleGraphDrawerClosed"
    >
      <div class="graph-drawer-header">
        <div>
          <p class="graph-caption">根据控制归属、选择器和显式引用展示依赖；不代表实际业务调用或流量。</p>
          <p v-if="graphTarget" class="resource-context">
            {{ clusterName(graphTarget.clusterId) }} / {{ graphTarget.namespace || '集群级' }} / {{ graphTarget.kind }} /
            <strong>{{ graphTarget.name }}</strong>
          </p>
        </div>
        <el-button :disabled="!graphTarget" :loading="graphLoading" @click="loadGraph">刷新关系</el-button>
      </div>

      <template v-if="graphTarget">
        <el-alert v-if="graphError" :title="graphError" type="error" :closable="false" show-icon />
        <el-skeleton v-if="graphLoading && !graphData" :rows="8" animated />
        <template v-if="graphData">
          <div class="result-summary">
            <strong>{{ graphData.nodes.length }} 个资源 · {{ graphData.edges.length }} 条关系</strong>
            <span>{{ displayTimestamp(graphData.observedAt) }}</span>
            <el-tag v-if="graphData.partial || graphData.truncated" type="warning" size="small">关系范围不完整</el-tag>
          </div>
          <el-alert v-for="warning in graphData.warnings || []" :key="warning" :title="warning" type="warning" :closable="false" />
          <ResourceRelationGraph v-if="graphData.nodes.length" :graph="graphData" @select="inspectRef" />
          <el-empty v-else description="没有可显示的资源关系" />
          <el-tabs class="graph-tabs">
            <el-tab-pane label="关联资源列表">
              <el-table :data="graphData.nodes" row-key="id" size="small">
                <el-table-column label="名称" min-width="200">
                  <template #default="{ row }">
                    <button type="button" class="name-button" @click="inspectRef(row.ref)">{{ row.ref.name }}</button>
                  </template>
                </el-table-column>
                <el-table-column prop="ref.kind" label="类型" width="160" />
                <el-table-column prop="ref.namespace" label="命名空间" min-width="130" />
                <el-table-column prop="status" label="状态" min-width="120" />
                <el-table-column label="操作" width="160">
                  <template #default="{ row }">
                    <el-button link @click="inspectRef(row.ref)">速览</el-button>
                    <el-button
                      v-if="graphKinds.includes(row.ref.kind) && row.ref.uid && row.ref.uid !== graphTarget?.uid"
                      link
                      @click="openGraph(row.ref)"
                    >
                      切换拓扑
                    </el-button>
                  </template>
                </el-table-column>
              </el-table>
            </el-tab-pane>
            <el-tab-pane label="关系证据">
              <el-table :data="graphData.edges" size="small">
                <el-table-column label="来源" min-width="200">
                  <template #default="{ row }">{{ graphNodeLabel(row.source) }}</template>
                </el-table-column>
                <el-table-column label="关系" width="140">
                  <template #default="{ row }">{{ relationLabel(row.relation) }}</template>
                </el-table-column>
                <el-table-column label="目标" min-width="200">
                  <template #default="{ row }">{{ graphNodeLabel(row.target) }}</template>
                </el-table-column>
              </el-table>
            </el-tab-pane>
          </el-tabs>
        </template>
      </template>
    </el-drawer>

    <ResourceOperationsDrawer v-model="operationsVisible" :operation-id="operationId" />
    <CICredentialsDialog v-model="ciVisible" :target="ciTarget" />
    <DebugSessionDialog v-model="debugVisible" :target="debugTarget" />
    <ServiceAccessDialog v-model="serviceAccessVisible" :target="serviceAccessTarget" />
  </main>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, toRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Link, Search } from '@element-plus/icons-vue'
import * as k8sApi from '@/api/kubernetes'
import type { Cluster } from '@/api/kubernetes'
import {
  getResourceGraph,
  searchResources,
  type ResourceGraph,
  type ResourceRef,
  type ResourceSearchItem,
  type ResourceSearchQuery,
  type ResourceSearchResult,
} from '@/api/resourceExplorer'
import KubernetesPageHeader from './components/KubernetesPageHeader.vue'
import KubernetesFilterBar from './components/KubernetesFilterBar.vue'
import ResourceRelationGraph from './components/ResourceRelationGraph.vue'
import ResourceLiveStatus from './components/ResourceLiveStatus.vue'
import ResourceQuickInspectDrawer from './components/ResourceQuickInspectDrawer.vue'
import CustomResourcesPanel from './components/CustomResourcesPanel.vue'
import ResourceOperationsDrawer from './components/ResourceOperationsDrawer.vue'
import CICredentialsDialog from './components/CICredentialsDialog.vue'
import DebugSessionDialog from './components/DebugSessionDialog.vue'
import ServiceAccessDialog from './components/ServiceAccessDialog.vue'
import { preferenceField, useKubernetesPreferences } from './composables/useKubernetesPreferences'
import { rememberKubernetesContext } from './composables/kubernetesPreferenceStorage'
import { applicationBindingLocation, evidenceContextQuery } from './applicationModel'
import {
  displayTimestamp,
  explorerCategories,
  explorerKinds,
  formatRelativeAge,
  graphKinds,
  graphTargetDefaults,
  inferResourceHealth,
  matchExplorerCategory,
  queryString,
  relationLabel,
  requestError,
  resourceLocation,
  resourceLoggingLocation,
  searchSignature,
} from './resourceExplorerModel'

const route = useRoute()
const router = useRouter()

const clusters = ref<Cluster[]>([])
const clustersLoading = ref(false)
const clusterError = ref('')
const explorerMode = ref<'standard' | 'crd'>(route.query.mode === 'crd' ? 'crd' : 'standard')

const filters = reactive({
  clusterIds: [] as number[],
  namespace: '',
  kinds: [...explorerKinds],
  labelSelector: '',
  q: '',
  health: '' as '' | 'abnormal' | 'healthy',
})

const pagePreferences = useKubernetesPreferences({
  page: 'explorer',
  fields: {
    mode: preferenceField(explorerMode, { query: 'mode', default: 'standard', values: ['standard', 'crd'] }),
    clusterIds: preferenceField(toRef(filters, 'clusterIds'), {
      query: 'clusterIds',
      parse: value => String(value || '').split(',').filter(Boolean).map(Number),
      validate: value => Array.isArray(value) && value.every(id => Number.isSafeInteger(id) && id > 0),
    }),
    namespace: preferenceField(toRef(filters, 'namespace'), { query: 'namespace' }),
    kinds: preferenceField(toRef(filters, 'kinds'), {
      query: 'kinds',
      validate: value => Array.isArray(value) && value.length > 0 && value.every(kind => explorerKinds.includes(kind)),
    }),
    labelSelector: preferenceField(toRef(filters, 'labelSelector'), { query: 'labelSelector', session: true }),
    q: preferenceField(toRef(filters, 'q'), { query: 'q', session: true }),
    health: preferenceField(toRef(filters, 'health'), {
      query: 'health',
      default: '',
      values: ['', 'abnormal', 'healthy'],
      session: true,
    }),
  },
})

const activeCategory = computed(() => matchExplorerCategory(filters.kinds))

const namespaceCache = new Map<number, string[]>()
const candidateNamespaces = ref<string[]>([])

async function ensureNamespacesLoaded() {
  if (filters.clusterIds.length !== 1 || typeof k8sApi.getNamespaces !== 'function') return
  const clusterId = filters.clusterIds[0]!
  if (namespaceCache.has(clusterId)) {
    candidateNamespaces.value = namespaceCache.get(clusterId) || []
    return
  }
  try {
    const list = await k8sApi.getNamespaces(clusterId, { skipErrorMessage: true })
    const names = (list || []).map(item => item.name).filter(Boolean).sort()
    namespaceCache.set(clusterId, names)
    if (filters.clusterIds.length === 1 && filters.clusterIds[0] === clusterId) {
      candidateNamespaces.value = names
    }
  } catch {
    namespaceCache.set(clusterId, [])
  }
}

function queryNamespaceSuggestions(input: string, cb: (items: Array<{ value: string }>) => void) {
  const keyword = (input || '').trim().toLowerCase()
  const pool = filters.clusterIds.length === 1 ? candidateNamespaces.value : []
  const matched = pool
    .filter(name => !keyword || name.toLowerCase().includes(keyword))
    .slice(0, 40)
    .map(value => ({ value }))
  cb(matched)
}

const searchLoading = ref(false)
const searchError = ref('')
const searchData = ref<ResourceSearchResult | null>(null)
const submittedSignature = ref('')
const currentCursor = ref('')
const previousCursors = ref<string[]>([])
const pageNumber = computed(() => previousCursors.value.length + 1)
const searchDirty = computed(() => searchSignature(currentSearchQuery()) !== submittedSignature.value)
const displayedItems = computed(() => (searchDirty.value ? [] : searchData.value?.items || []))
const abnormalTotal = computed(() => (searchData.value?.counts?.abnormal || 0) + (searchData.value?.counts?.warning || 0))
const visibleClusterStatuses = computed(() => {
  const statuses = searchData.value?.statuses || []
  if (!statuses.length) return []
  if (searchData.value?.partial || statuses.length > 1) return statuses
  return []
})
let searchEpoch = 0

const graphTarget = ref<ResourceRef | null>(null)
const graphDrawerVisible = ref(false)
const graphData = ref<ResourceGraph | null>(null)
const graphLoading = ref(false)
const graphError = ref('')
let graphEpoch = 0

const selectedResource = ref<ResourceRef | null>(null)
const selectedSnapshotItem = ref<ResourceSearchItem | null>(null)
const resourceDrawerVisible = ref(false)

let initializingPreferences = true
watch(
  () => filters.clusterIds,
  ids => {
    candidateNamespaces.value = ids.length === 1 ? namespaceCache.get(ids[0]!) || [] : []
    if (!initializingPreferences && ids.length === 1) {
      filters.namespace = pagePreferences.rememberedNamespace(ids[0]!) ?? ''
    }
  },
  { deep: true, flush: 'sync' },
)
watch(
  () => [filters.clusterIds, filters.namespace] as const,
  () => {
    if (!graphDrawerVisible.value && filters.clusterIds.length === 1 && clusters.value.some(c => c.id === filters.clusterIds[0])) {
      rememberKubernetesContext(filters.clusterIds[0]!, filters.namespace)
    }
  },
  { deep: true },
)

const operationsVisible = ref(false)
const operationId = ref('')
const ciVisible = ref(false)
const ciTarget = ref<ResourceRef | null>(null)
const debugVisible = ref(false)
const debugTarget = ref<ResourceRef | null>(null)
const serviceAccessVisible = ref(false)
const serviceAccessTarget = ref<ResourceRef | null>(null)

function openOperations(id = '') {
  operationId.value = id
  operationsVisible.value = true
}
function openCICredentials(target: ResourceRef | null) {
  ciTarget.value = target
  ciVisible.value = true
}
function openDebugSession(target: ResourceRef) {
  debugTarget.value = target
  debugVisible.value = true
}
function openServiceAccess(target: ResourceRef) {
  serviceAccessTarget.value = target
  serviceAccessVisible.value = true
}
function bindToApplication(target: ResourceRef) {
  void router.push(applicationBindingLocation(target))
}
function openLogs(target: ResourceRef) {
  const loc = resourceLoggingLocation(target)
  if (loc) void router.push(loc)
}
function applyLabelFilter(selector: string) {
  filters.labelSelector = selector
  resourceDrawerVisible.value = false
  void runSearch()
}

function selectCategory(kinds: string[]) {
  filters.kinds = [...kinds]
  if (filters.clusterIds.length) void runSearch()
}
function selectHealth(health: '' | 'abnormal' | 'healthy') {
  filters.health = health
  if (filters.clusterIds.length && filters.kinds.length) void runSearch()
}

async function switchExplorerMode(mode: 'standard' | 'crd') {
  if (explorerMode.value === mode) return
  explorerMode.value = mode
  await syncLocation()
  if (mode === 'standard' && !searchData.value && !searchLoading.value && filters.clusterIds.length && filters.kinds.length) {
    await runSearch()
  }
}

function clusterName(id: number) {
  const cluster = clusters.value.find(item => item.id === id)
  return cluster?.alias || cluster?.name || `集群 ${id}`
}
function sourceStatusLabel(status: string) {
  return ({ ready: '已读取', forbidden: '权限受限', unreachable: '无法连接', truncated: '结果受限' } as Record<string, string>)[status] || status
}
function currentSearchQuery(): ResourceSearchQuery {
  return {
    clusterIds: [...filters.clusterIds],
    namespace: filters.namespace.trim(),
    kinds: [...filters.kinds],
    labelSelector: filters.labelSelector.trim(),
    q: filters.q.trim(),
    health: filters.health,
    limit: 50,
  }
}
function invalidateSearch(message: string) {
  searchEpoch++
  searchData.value = null
  searchLoading.value = false
  currentCursor.value = ''
  previousCursors.value = []
  searchError.value = message
}

async function syncLocation() {
  const query: Record<string, string> = { ...evidenceContextQuery(route.query) }
  if (explorerMode.value === 'crd') {
    query.mode = 'crd'
    if (typeof route.query.clusterId === 'string' && route.query.clusterId) query.clusterId = route.query.clusterId
    if (typeof route.query.category === 'string' && route.query.category) query.category = route.query.category
    if (typeof route.query.namespace === 'string' && route.query.namespace) query.namespace = route.query.namespace
  } else if (graphDrawerVisible.value && graphTarget.value) {
    const target = graphTarget.value
    Object.assign(query, {
      view: 'graph',
      clusterId: String(target.clusterId),
      namespace: target.namespace,
      kind: target.kind,
      name: target.name,
      uid: target.uid,
    })
  } else {
    query.clusterIds = filters.clusterIds.join(',')
    query.kinds = filters.kinds.join(',')
    if (filters.namespace.trim()) query.namespace = filters.namespace.trim()
    if (filters.labelSelector.trim()) query.labelSelector = filters.labelSelector.trim()
    if (filters.q.trim()) query.q = filters.q.trim()
    if (filters.health) query.health = filters.health
  }
  await router.replace({ path: '/kubernetes/explorer', query })
}

async function runSearch(cursor = '', mode: 'reset' | 'next' | 'previous' = 'reset') {
  if (!filters.clusterIds.length || !filters.kinds.length) return
  if (filters.clusterIds.some(id => !clusters.value.some(cluster => cluster.id === id))) {
    pagePreferences.notice.value = '所选集群已不存在或当前账号不可访问，请重新选择。'
    return
  }
  const epoch = ++searchEpoch
  const query = currentSearchQuery()
  searchLoading.value = true
  searchError.value = ''
  if (mode === 'reset') {
    currentCursor.value = ''
    previousCursors.value = []
    searchData.value = null
  }
  const priorCursor = currentCursor.value
  try {
    const result = await searchResources({ ...query, cursor: cursor || undefined })
    if (epoch !== searchEpoch) return
    if (searchSignature(query) !== searchSignature(currentSearchQuery())) {
      searchData.value = null
      searchError.value = '筛选条件已变化，请重新查询。'
      return
    }
    if (mode === 'next') previousCursors.value.push(priorCursor)
    if (mode === 'previous') previousCursors.value.pop()
    currentCursor.value = cursor
    submittedSignature.value = searchSignature(query)
    searchData.value = result
    await syncLocation()
  } catch (error: any) {
    if (epoch !== searchEpoch) return
    if (error.response?.status === 410) {
      searchData.value = null
      currentCursor.value = ''
      previousCursors.value = []
      searchError.value = '查询快照已过期，请点击查询重新读取。'
    } else {
      searchData.value = null
      searchError.value = requestError(error)
    }
  } finally {
    if (epoch === searchEpoch) searchLoading.value = false
  }
}

function nextPage() {
  if (searchData.value?.nextCursor && !searchDirty.value) void runSearch(searchData.value.nextCursor, 'next')
}
function previousPage() {
  if (previousCursors.value.length && !searchDirty.value) {
    void runSearch(previousCursors.value[previousCursors.value.length - 1], 'previous')
  }
}
function inspectResource(row: ResourceSearchItem) {
  selectedSnapshotItem.value = row
  selectedResource.value = row.ref
  resourceDrawerVisible.value = true
}
function inspectRef(target: ResourceRef) {
  selectedSnapshotItem.value = searchData.value?.items.find(item => item.ref.uid && item.ref.uid === target.uid) || null
  selectedResource.value = target
  resourceDrawerVisible.value = true
}
function goToResource(target: ResourceRef) {
  const location = resourceLocation(target)
  if (location) void router.push(location)
}

async function openGraph(target: ResourceRef) {
  if (!graphKinds.includes(target.kind) || !target.uid) return
  resourceDrawerVisible.value = false
  graphTarget.value = target
  graphDrawerVisible.value = true
  await syncLocation()
  await loadGraph()
}

async function handleGraphDrawerClosed() {
  graphEpoch++
  graphLoading.value = false
  await syncLocation()
  if (!searchData.value && !searchLoading.value && filters.clusterIds.length && filters.kinds.length) {
    await runSearch()
  }
}

async function loadGraph() {
  const target = graphTarget.value
  if (!target) return
  const epoch = ++graphEpoch
  graphLoading.value = true
  graphError.value = ''
  graphData.value = null
  try {
    const result = await getResourceGraph(target)
    if (epoch === graphEpoch) graphData.value = result
  } catch (error: any) {
    if (epoch === graphEpoch) graphError.value = requestError(error)
  } finally {
    if (epoch === graphEpoch) graphLoading.value = false
  }
}

function graphNodeLabel(id: string) {
  const node = graphData.value?.nodes.find(item => item.id === id)
  return node ? `${node.ref.kind} · ${node.ref.namespace ? `${node.ref.namespace}/` : ''}${node.ref.name}` : '未显示的资源'
}

async function copyLink() {
  await syncLocation()
  try {
    await navigator.clipboard.writeText(window.location.href)
    ElMessage.success('当前视图链接已复制')
  } catch {
    ElMessage.error('无法复制，请从浏览器地址栏复制当前链接')
  }
}

async function loadClusters() {
  if (queryString(route.query.view) === 'helm') {
    const helmQuery: Record<string, string> = {}
    for (const key of ['clusterId', 'namespace', 'storage']) {
      const val = queryString(route.query[key])
      if (val) helmQuery[key] = val
    }
    await router.replace({ path: '/kubernetes/helm', query: helmQuery })
    return
  }

  clustersLoading.value = true
  clusterError.value = ''
  try {
    clusters.value = (await k8sApi.getClusterList()) || []
    const ids = clusters.value.map(cluster => cluster.id)
    if (route.query.clusterIds === undefined && filters.clusterIds.length <= 1) {
      const initial = pagePreferences.resolveCluster(clusters.value)
      filters.clusterIds = initial ? [initial] : []
    }
    if (filters.clusterIds.some(id => !ids.includes(id))) {
      pagePreferences.notice.value = '上次选择的集群已不存在或当前账号不可访问，请重新选择。'
    }
    if (route.query.namespace === undefined && filters.clusterIds.length === 1) {
      filters.namespace = pagePreferences.rememberedNamespace(filters.clusterIds[0]!) ?? ''
    }
    initializingPreferences = false
    await nextTick()

    if (queryString(route.query.view) === 'graph') {
      const clusterId = Number(queryString(route.query.clusterId))
      const kind = queryString(route.query.kind)
      const name = queryString(route.query.name)
      const uid = queryString(route.query.uid)
      if (ids.includes(clusterId) && graphKinds.includes(kind) && name && uid) {
        const defaults = graphTargetDefaults(kind)
        graphTarget.value = {
          clusterId,
          kind,
          name,
          uid,
          namespace: queryString(route.query.namespace),
          apiGroup: defaults.apiGroup,
          version: 'v1',
          resource: defaults.resource,
          resourceVersion: '',
        }
        graphDrawerVisible.value = true
        await loadGraph()
        return
      }
    }

    if (explorerMode.value === 'crd') {
      return
    }

    if (ids.length) await runSearch()
  } catch (error: any) {
    clusters.value = []
    clusterError.value = requestError(error)
  } finally {
    clustersLoading.value = false
  }
}

onMounted(loadClusters)
onBeforeUnmount(() => {
  searchEpoch++
  graphEpoch++
})
</script>

<style scoped>
.resource-explorer {
  color: var(--k8s-text-primary);
}
.mode-segmented {
  display: inline-flex;
  align-items: center;
  background: #f1f5f9;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  padding: 2px;
  gap: 2px;
}
.mode-seg-btn {
  border: 0;
  background: transparent;
  color: #475569;
  font-size: 12.5px;
  font-weight: 600;
  height: 28px;
  padding: 0 12px;
  border-radius: 6px;
  cursor: pointer;
  transition: all 0.15s ease;
}
.mode-seg-btn:hover {
  color: #0f172a;
}
.mode-seg-btn.active {
  background: #fff;
  color: #0f172a;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.08);
}
.surface {
  background: #fff;
  border: 1px solid #e5e7eb;
  border-radius: 10px;
  padding: 18px 22px 22px;
  min-width: 0;
}
.quick-pills-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding-bottom: 14px;
  margin-bottom: 14px;
  border-bottom: 1px solid #f1f5f9;
}
.category-pills,
.health-pills {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}
.pill-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 28px;
  padding: 0 12px;
  border: 1px solid #e2e8f0;
  border-radius: 999px;
  background: #f8fafc;
  color: #475569;
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.15s ease;
}
.pill-btn:hover {
  border-color: #cbd5e1;
  color: #0f172a;
  background: #f1f5f9;
}
.pill-btn.active {
  background: #111827;
  border-color: #111827;
  color: #fff;
}
.pill-btn--danger.active {
  background: #b91c1c;
  border-color: #b91c1c;
  color: #fff;
}
.dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
}
.dot--danger {
  background: #ef4444;
}
.pill-btn--danger.active .dot--danger {
  background: #fecaca;
}
.pill-count {
  padding: 0 5px;
  border-radius: 999px;
  background: #fee2e2;
  color: #b91c1c;
  font-size: 11px;
  font-weight: 700;
}

.resource-search-filters {
  box-shadow: none;
  padding: 0;
  border: 0;
  background: transparent;
  margin-bottom: 14px;
}
.resource-search-filters label {
  display: flex;
  flex-direction: column;
  gap: 5px;
  font-size: var(--k8s-page-caption-size);
  color: var(--k8s-text-secondary);
  width: 175px;
}
.resource-search-filters .cluster-filter {
  width: 210px;
}
.resource-search-filters .wide-filter {
  width: 220px;
}
.resource-search-filters .keyword-filter {
  width: 220px;
}
.resource-search-filters :deep(.el-select),
.resource-search-filters :deep(.el-autocomplete) {
  width: 100%;
}

.black-button {
  background: #111827;
  border-color: #111827;
  color: #fff;
}
.black-button:hover {
  background: #333;
  border-color: #333;
  color: #fff;
}
.black-button:disabled {
  background: #9ca3af;
  border-color: #9ca3af;
}

.result-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px 16px;
  min-height: 36px;
  padding: 6px 0 10px;
}
.result-toolbar-left {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  font-size: 13px;
}
.match-total {
  color: #0f172a;
  font-weight: 600;
}
.snapshot-time {
  color: #64748b;
  font-size: 12.5px;
}
.count-chip {
  display: inline-flex;
  align-items: center;
  padding: 1px 8px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 600;
  border: 1px solid transparent;
}
.count-chip--healthy {
  background: #f0fdf4;
  color: #15803d;
  border-color: #bbf7d0;
}
.count-chip--abnormal {
  background: #fef2f2;
  color: #b91c1c;
  border-color: #fecaca;
}
.count-chip.is-clickable {
  cursor: pointer;
}
.count-chip.is-clickable:hover {
  background: #fee2e2;
}

.source-status {
  list-style: none;
  padding: 0;
  margin: 0 0 10px;
  display: flex;
  flex-wrap: wrap;
  gap: 8px 14px;
}
.source-status li {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: #6b7280;
}

.name-button {
  border: 0;
  padding: 0;
  background: none;
  cursor: pointer;
  font: inherit;
  font-weight: 600;
  color: #111827;
  text-align: left;
  overflow-wrap: anywhere;
}
.name-button:hover {
  text-decoration: underline;
  color: #2563eb;
}
.subline {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 3px;
}
.kind-tag {
  font-size: 11.5px;
  color: #64748b;
  background: #f1f5f9;
  padding: 0 6px;
  border-radius: 4px;
  line-height: 18px;
}
.scope-badge {
  font-size: 12px;
  color: #64748b;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  padding: 1px 6px;
  border-radius: 4px;
}
.status-badge {
  display: inline-flex;
  align-items: center;
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 600;
  white-space: nowrap;
}
.status-badge--healthy {
  background: #dcfce7;
  color: #15803d;
}
.status-badge--warning {
  background: #fef3c7;
  color: #b45309;
}
.status-badge--abnormal {
  background: #fee2e2;
  color: #b91c1c;
}
.status-badge--neutral {
  background: #f1f5f9;
  color: #475569;
}
.summary-cell {
  font-size: 12.5px;
  color: #475569;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}
.age-cell {
  font-size: 12.5px;
  color: #475569;
  font-variant-numeric: tabular-nums;
}

.pagination {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  margin-top: 16px;
  font-size: 13px;
  color: #6b7280;
}
.pagination span {
  margin-right: auto;
}

.graph-drawer-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 12px;
}
.graph-caption {
  margin: 0 0 6px;
  font-size: 13px;
  color: #64748b;
}
.resource-context {
  margin: 0;
  font-size: 13px;
  overflow-wrap: anywhere;
  color: #334155;
}
.result-summary {
  display: flex;
  gap: 12px;
  align-items: center;
  flex-wrap: wrap;
  margin: 12px 0;
  font-size: 13px;
}
.result-summary span {
  color: #64748b;
}
.graph-tabs {
  margin-top: 12px;
}
:deep(.el-alert) {
  margin: 10px 0;
}
:deep(.el-table__empty-text) {
  line-height: 1.6;
  padding: 22px;
}
@media (max-width: 768px) {
  .surface {
    padding: 14px;
  }
  .resource-search-filters label,
  .resource-search-filters .cluster-filter,
  .resource-search-filters .wide-filter,
  .resource-search-filters .keyword-filter {
    width: 100%;
  }
  .graph-drawer-header {
    flex-direction: column;
  }
  .pagination {
    flex-wrap: wrap;
  }
}
</style>
