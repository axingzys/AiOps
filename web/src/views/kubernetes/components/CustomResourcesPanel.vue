<template>
  <section class="crd-browser" aria-label="扩展资源浏览器">
    <div class="crd-top-toolbar">
      <div class="cluster-picker">
        <span class="field-caption">集群</span>
        <el-select v-model="clusterId" placeholder="选择集群" aria-label="扩展资源集群">
          <el-option v-for="cluster in clusters" :key="cluster.id" :label="cluster.alias || cluster.name" :value="cluster.id" />
        </el-select>
      </div>

      <div class="ecosystem-pills" role="toolbar" aria-label="扩展 API 生态分类">
        <button
          v-for="eco in ecosystemPills"
          :key="eco.key"
          type="button"
          class="pill-btn"
          :class="{ active: category === eco.key }"
          :aria-pressed="category === eco.key"
          @click="category = eco.key"
        >
          {{ eco.label }}
        </button>
      </div>

      <div class="top-actions">
        <el-button
          v-if="selectedType?.apiGroup === 'gateway.networking.k8s.io' && clusterId"
          size="small"
          @click="goTrafficGovernance"
        >
          入口流量治理
        </el-button>
        <el-button :disabled="!clusterId" :loading="typesLoading" @click="loadTypes">刷新 API 发现</el-button>
      </div>
    </div>

    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
    <el-alert v-for="warning in discovery?.warnings || []" :key="warning" :title="warning" type="warning" :closable="false" />
    <p v-if="discovery?.partial" class="hint">资源类型发现不完整；只能显示当前用户可读取的范围。</p>

    <el-empty
      v-if="discovery && !availableTypes.length"
      :description="
        category === 'gateway'
          ? '未发现可用 Gateway API；可能未安装、已移除或当前发现权限受限。'
          : '当前分类下没有可发现的扩展资源类型。'
      "
    />

    <div v-else-if="availableTypes.length" class="crd-split-layout">
      <aside class="crd-directory" aria-label="扩展 API 类型目录">
        <div class="directory-search">
          <el-input
            v-model="typeKeyword"
            clearable
            placeholder="搜索 Kind 或 API Group..."
            aria-label="搜索扩展资源类型"
          />
        </div>

        <div v-if="groupedSections.length" class="directory-groups">
          <div v-for="section in groupedSections" :key="section.apiGroup" class="api-group-block">
            <div class="api-group-header">
              <span class="api-group-name" :title="section.apiGroup">{{ section.apiGroup }}</span>
              <span class="api-group-tag">{{ section.ecosystemLabel }}</span>
            </div>
            <button
              v-for="item in section.items"
              :key="item.groupResourceKey"
              type="button"
              class="kind-nav-item"
              :class="{ active: selectedGroupResourceKey === item.groupResourceKey }"
              @click="selectDefinition(item)"
            >
              <div class="kind-nav-main">
                <strong>{{ item.kind }}</strong>
                <span v-if="item.editable" class="editable-dot" title="支持受控编辑">可编辑</span>
              </div>
              <div class="kind-nav-meta">
                <span>{{ item.namespaced ? '命名空间级' : '集群级' }}</span>
                <span>·</span>
                <span>{{ item.defaultType.version }}{{ item.versions.length > 1 ? ` (+${item.versions.length - 1})` : '' }}</span>
              </div>
            </button>
          </div>
        </div>
        <el-empty v-else description="没有匹配的 API 类型" :image-size="56" />
      </aside>

      <div class="crd-content">
        <div v-if="selectedType" class="selected-crd-banner">
          <div class="selected-crd-title">
            <h3>{{ selectedType.kind }}</h3>
            <code class="gvr-badge">{{ selectedType.apiGroup }}/{{ selectedType.version }} · {{ selectedType.resource }}</code>
            <span class="meta-pill">{{ selectedType.namespaced ? '命名空间资源' : '集群级资源' }}</span>
            <span class="meta-pill" :class="{ 'is-editable': selectedType.editable }">
              {{ selectedType.editable ? '允许受控编辑' : '只读速览' }}
            </span>
          </div>
          <p class="hint compact-hint">
            {{ selectedType.source === 'crd' ? '来源已通过 CRD 目录确认' : '来源为 API Discovery；可能包含聚合 API，不代表已安装 CRD' }}
          </p>
        </div>

        <form class="instance-filters" @submit.prevent="loadResources()">
          <label v-if="activeDefinition && activeDefinition.versions.length > 1" class="version-filter">
            Served 版本
            <el-select v-model="typeKey" aria-label="扩展资源类型">
              <el-option
                v-for="ver in activeDefinition.versions"
                :key="keyForCustomType(ver)"
                :value="keyForCustomType(ver)"
                :label="`${ver.version}${ver.preferredVersion === ver.version || ver.preferredVersion === true ? ' (首选)' : ''}`"
              />
            </el-select>
          </label>

          <label v-if="selectedType?.namespaced" class="ns-filter">
            命名空间
            <el-autocomplete
              v-model="namespace"
              :fetch-suggestions="queryNamespaceSuggestions"
              clearable
              placeholder="全部授权命名空间"
              aria-label="扩展资源命名空间"
              @focus="ensureNamespacesLoaded"
              @select="loadResources()"
            />
          </label>

          <label class="kw-filter">
            名称过滤
            <el-input
              v-model="instanceKeyword"
              clearable
              placeholder="搜索实例名称 / 命名空间..."
              aria-label="扩展资源名称过滤"
              @keyup.enter="loadResources()"
            />
          </label>

          <el-button native-type="submit" class="black-button" :disabled="!canQuery" :loading="resourcesLoading">
            查询资源
          </el-button>
        </form>

        <el-alert
          v-if="resourceError"
          :title="resourceError"
          description="403 表示当前权限不足（可尝试填写有权限的具体命名空间）；404 可能是资源或扩展 API 已被移除，请刷新发现结果。"
          type="error"
          :closable="false"
          show-icon
        />
        <el-alert
          v-if="resourcesPartial"
          title="资源列表达到单页或权限上限，可按具体命名空间与名称缩小范围。"
          type="warning"
          :closable="false"
          show-icon
        />

        <el-table
          :data="resources"
          v-loading="resourcesLoading"
          :empty-text="selectedType ? '当前范围没有匹配的扩展资源实例' : '请从左侧选择一个扩展 API 类型'"
        >
          <el-table-column label="名称" min-width="200">
            <template #default="{ row }">
              <button type="button" class="name-button" @click="openDetail(row.ref)">{{ row.ref.name }}</button>
            </template>
          </el-table-column>
          <el-table-column label="命名空间" min-width="135">
            <template #default="{ row }">
              <span v-if="row.ref.namespace">{{ row.ref.namespace }}</span>
              <span v-else class="scope-badge">集群级</span>
            </template>
          </el-table-column>
          <el-table-column label="状态" min-width="165">
            <template #default="{ row }">
              <span class="status-pill" :class="`status-pill--${summarizeCustomResourceStatus(row).health}`">
                {{ summarizeCustomResourceStatus(row).label }}
              </span>
            </template>
          </el-table-column>
          <el-table-column label="条件摘要" min-width="210" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="cond-summary">{{ summarizeCustomResourceStatus(row).conditionSummary }}</span>
            </template>
          </el-table-column>
          <el-table-column prop="generation" label="代数" width="75" />
          <el-table-column label="存活" width="95">
            <template #default="{ row }">
              <span :title="row.createdAt ? displayTimestamp(row.createdAt) : ''">{{ formatRelativeAge(row.createdAt) }}</span>
            </template>
          </el-table-column>
          <el-table-column label="查看" width="110">
            <template #default="{ row }">
              <el-button link @click="openDetail(row.ref)">详情</el-button>
            </template>
          </el-table-column>
        </el-table>

        <div class="pagination">
          <el-button :disabled="!priorCursors.length || resourcesLoading" @click="previousPage">上一页</el-button>
          <el-button :disabled="!nextCursor || resourcesLoading" @click="loadResources(nextCursor, 'next')">下一页</el-button>
        </div>
      </div>
    </div>

    <el-drawer v-model="detailVisible" title="扩展资源详情" size="min(860px, 96vw)">
      <el-alert v-if="detailError" :title="detailError" type="error" :closable="false" show-icon />
      <el-skeleton v-if="detailLoading && !detail" :rows="5" animated />
      <template v-if="detail">
        <header class="detail-hero">
          <div class="detail-hero-top">
            <span class="kind-chip">{{ detail.ref.kind }}</span>
            <code class="gvr-badge">{{ detail.ref.apiGroup }}/{{ detail.ref.version }}</code>
            <span class="status-pill" :class="`status-pill--${summarizeCustomResourceStatus(detail).health}`">
              {{ controllerLabel(detail.controllerStatus) }}
            </span>
          </div>
          <p class="context">{{ detail.ref.namespace || '集群级' }} / <strong>{{ detail.ref.name }}</strong></p>
          <p class="hint">UID：{{ detail.ref.uid }} · resourceVersion：{{ detail.ref.resourceVersion }} · 目标代数：{{ detail.generation }}</p>
          <div class="detail-actions">
            <el-button size="small" :loading="detailLoading" @click="openDetail(detail.ref)">刷新控制器状态</el-button>
            <el-button v-if="detail.editable" size="small" class="black-button" @click="readEditor">读取 YAML 并编辑</el-button>
            <span v-else class="hint">此类型未纳入编辑允许列表（可在“只读 YAML”页签查看脱敏配置）。</span>
          </div>
        </header>

        <el-tabs v-model="detailTab" @tab-change="handleDetailTabChange">
          <el-tab-pane label="概览与条件" name="conditions">
            <h3>{{ controllerLabel(detail.controllerStatus) }}</h3>
            <p class="hint">提交资源配置不等于控制器已接收或业务可用；以下条件需结合目标代数核实。</p>
            <el-alert
              v-if="detail.conditionsTruncated"
              title="部分条件已省略；控制器整体状态仍按全部条件计算。"
              type="warning"
              :closable="false"
              show-icon
            />
            <el-table :data="detail.conditions || []" empty-text="控制器尚未报告条件" size="small" border>
              <el-table-column prop="type" label="条件" min-width="140" />
              <el-table-column prop="scope" label="范围" min-width="125" />
              <el-table-column prop="status" label="状态" width="85" />
              <el-table-column prop="reason" label="原因" min-width="160" />
              <el-table-column label="目标代数" min-width="165">
                <template #default="{ row }">
                  {{ row.observedGeneration ?? '未报告' }} / {{ detail.generation }} ·
                  {{ row.current ? '当前观测' : '旧状态或尚未确认' }}
                </template>
              </el-table-column>
            </el-table>

            <div v-if="inspectDetail?.owners?.length" class="meta-section">
              <h4>控制归属 (OwnerReferences)</h4>
              <div class="chip-list">
                <span v-for="owner in inspectDetail.owners" :key="owner.uid || owner.name" class="meta-chip">
                  <strong>{{ owner.kind }}</strong> / {{ owner.name }}
                </span>
              </div>
            </div>

            <div v-if="inspectLabels.length" class="meta-section">
              <h4>标签 (Labels)</h4>
              <div class="chip-list">
                <span v-for="[k, v] in inspectLabels" :key="k" class="meta-chip mono">{{ k }}={{ v }}</span>
              </div>
            </div>
          </el-tab-pane>

          <el-tab-pane name="events">
            <template #label>
              <span>事件</span>
              <span v-if="inspectDetail?.events?.length" class="tab-count">{{ inspectDetail.events.length }}</span>
            </template>
            <el-alert v-if="inspectDetail?.eventsWarning" :title="inspectDetail.eventsWarning" type="info" :closable="false" show-icon />
            <div v-if="inspectDetail?.events?.length" class="event-list">
              <article
                v-for="(ev, idx) in inspectDetail.events"
                :key="`${ev.reason}-${idx}`"
                class="event-card"
                :class="{ 'is-warning': ev.type === 'Warning' }"
              >
                <div class="event-head">
                  <span class="event-tag" :class="ev.type === 'Warning' ? 'is-warning' : 'is-normal'">
                    {{ ev.type === 'Warning' ? '告警' : '正常' }}
                  </span>
                  <strong>{{ ev.reason }}</strong>
                  <span v-if="ev.count > 1" class="muted">×{{ ev.count }}</span>
                  <span class="event-age">{{ ev.lastSeen ? formatRelativeAge(ev.lastSeen) + '前' : '' }}</span>
                </div>
                <p class="event-msg">{{ ev.message }}</p>
              </article>
            </div>
            <el-empty v-else description="最近没有关联的 Kubernetes 事件" :image-size="64" />
          </el-tab-pane>

          <el-tab-pane label="只读 YAML" name="yaml">
            <el-alert
              v-if="inspectDetail?.yamlRedacted"
              title="已自动将疑似敏感字段（password / secret / token / key）脱敏为 <redacted>。"
              type="info"
              :closable="false"
              show-icon
            />
            <div class="yaml-toolbar">
              <span class="hint">按当前用户权限实时只读加载（已剥离 managedFields）</span>
              <div class="yaml-btns">
                <el-button size="small" :loading="yamlLoading" @click="loadReadonlyYaml">重新读取</el-button>
                <el-button size="small" :disabled="!readonlyYaml" @click="copyReadonlyYaml">复制 YAML</el-button>
              </div>
            </div>
            <el-skeleton v-if="yamlLoading && !readonlyYaml" :rows="8" animated />
            <pre v-else-if="readonlyYaml" class="yaml-viewer" aria-label="扩展资源只读 YAML"><code>{{ readonlyYaml }}</code></pre>
            <el-empty v-else description="点击“重新读取”查看当前扩展资源的 YAML 配置" :image-size="64" />
          </el-tab-pane>

          <el-tab-pane label="变更记录" name="history">
            <p class="hint">仅记录当前账号通过平台提交的变更哈希与状态，不保存敏感 YAML 正文。</p>
            <el-alert v-if="historyError" :title="historyError" type="warning" :closable="false" />
            <el-table :data="historyItems" v-loading="historyLoading" empty-text="暂无平台变更审计记录" size="small" border>
              <el-table-column label="时间" min-width="165">
                <template #default="{ row }">{{ displayTimestamp(row.createdAt) }}</template>
              </el-table-column>
              <el-table-column prop="status" label="状态" width="120" />
              <el-table-column prop="resourceVersionAfter" label="新资源版本" width="120" />
              <el-table-column label="请求摘要" min-width="180" show-overflow-tooltip>
                <template #default="{ row }"><code>{{ row.requestDigest }}</code></template>
              </el-table-column>
            </el-table>
          </el-tab-pane>
        </el-tabs>
      </template>
    </el-drawer>

    <el-dialog v-model="editorVisible" title="受控编辑扩展资源" width="min(1050px, 96vw)" :close-on-click-modal="false">
      <p class="hint">YAML 可能包含敏感配置，仅按当前权限显式读取。浏览器不保存草稿；变更历史仅记录哈希与固定摘要，不保存正文。</p>
      <el-alert v-if="editorError" :title="editorError" type="error" :closable="false" />
      <el-skeleton v-if="editorLoading" :rows="5" animated />
      <template v-else-if="editTarget">
        <p class="context">{{ editTarget.namespace || '集群级' }}/{{ editTarget.name }} · UID {{ editTarget.uid }}</p>
        <el-input v-model="yaml" :disabled="previewLoading || submitting" type="textarea" :rows="18" aria-label="扩展资源 YAML" />
        <el-alert v-for="summary in preview?.diffSummary || []" :key="summary" :title="summary" type="info" :closable="false" />
        <el-checkbox v-if="preview" v-model="acknowledged" :disabled="submitting">已核对 YAML 与预检查摘要，确认提交此资源配置。</el-checkbox>
        <el-alert v-if="submitted" title="资源配置已提交，请刷新控制器状态确认接收与生效结果。" type="success" :closable="false" />
      </template>
      <template #footer>
        <el-button @click="editorVisible = false">关闭</el-button>
        <el-button :disabled="!editTarget || !yaml.trim() || submitting" :loading="previewLoading" @click="dryRun">预检查变更</el-button>
        <el-button type="primary" :disabled="!preview || !acknowledged || submitted" :loading="submitting" @click="submitEdit">确认并提交</el-button>
      </template>
    </el-dialog>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import * as k8sApi from '@/api/kubernetes'
import type { Cluster } from '@/api/kubernetes'
import {
  getCustomResource,
  getCustomResourceEditor,
  getCustomResourceTypes,
  inspectCustomResource,
  listCustomResourceHistory,
  listCustomResources,
  previewCustomResource,
  updateCustomResource,
  type CustomResource,
  type CustomResourceAuditItem,
  type CustomResourceInspectDetail,
  type CustomResourcePreview,
  type CustomResourceType,
} from '@/api/customResources'
import type { ResourceRef } from '@/api/resourceExplorer'
import { preferenceField, useKubernetesPreferences } from '../composables/useKubernetesPreferences'
import {
  buildApiGroupSections,
  controllerStatusText,
  customResourceEcosystems,
  keyForCustomType,
  matchesCustomResourceEcosystem,
  summarizeCustomResourceStatus,
  type CustomResourceEcosystem,
  type GroupedCustomResourceDefinition,
} from '../customResourceModel'
import { displayTimestamp, formatRelativeAge, queryString, requestError } from '../resourceExplorerModel'

const props = withDefaults(
  defineProps<{
    clusters?: Cluster[]
    active?: boolean
  }>(),
  {
    clusters: undefined,
    active: true,
  },
)

const route = useRoute()
const router = useRouter()

const internalClusters = ref<Cluster[]>([])
const clusters = computed(() => (props.clusters && props.clusters.length ? props.clusters : internalClusters.value))

const initialCategory = (): CustomResourceEcosystem => {
  const raw = queryString(route.query.category)
  if (raw === 'gateway') return 'gateway'
  if (customResourceEcosystems.some(item => item.key === raw)) return raw as CustomResourceEcosystem
  return 'all'
}

const clusterId = ref<number>()
const category = ref<CustomResourceEcosystem>(initialCategory())
const namespace = ref(queryString(route.query.namespace))
const typeKey = ref('')
const typeKeyword = ref('')
const instanceKeyword = ref('')

const ecosystemPills = computed(() => {
  if (category.value === 'gateway') {
    return [...customResourceEcosystems, { key: 'gateway' as const, label: 'Gateway API' }]
  }
  return customResourceEcosystems
})

const allowedCategories: CustomResourceEcosystem[] = [
  'all',
  'gateway',
  'monitoring',
  'networking',
  'security',
  'storage',
  'workload',
  'other',
]

const pagePreferences = useKubernetesPreferences({
  page: 'custom-resources',
  cluster: clusterId,
  namespace,
  active: () => props.active,
  fields: {
    category: preferenceField(category, { query: 'category', default: 'all', values: allowedCategories }),
    typeKey,
  },
})

const discovery = ref<{ items: CustomResourceType[]; warnings: string[]; partial: boolean } | null>(null)
const error = ref('')
const typesLoading = ref(false)
const resourcesLoading = ref(false)
const resources = ref<CustomResource[]>([])
const resourceError = ref('')
const resourcesPartial = ref(false)
const nextCursor = ref('')
const cursor = ref('')
const priorCursors = ref<string[]>([])

const availableTypes = computed(() =>
  (discovery.value?.items || []).filter(type => matchesCustomResourceEcosystem(type, category.value)),
)
const groupedSections = computed(() => buildApiGroupSections(availableTypes.value, typeKeyword.value))
const selectedType = computed(() => availableTypes.value.find(type => keyForCustomType(type) === typeKey.value))
const selectedGroupResourceKey = computed(() =>
  selectedType.value ? `${selectedType.value.apiGroup}/${selectedType.value.resource}` : '',
)
const activeDefinition = computed(() => {
  for (const sec of groupedSections.value) {
    const found = sec.items.find(item => item.groupResourceKey === selectedGroupResourceKey.value)
    if (found) return found
  }
  return undefined
})
const canQuery = computed(() => Boolean(clusterId.value && selectedType.value))

const namespaceCache = new Map<number, string[]>()
const candidateNamespaces = ref<string[]>([])

async function ensureNamespacesLoaded() {
  if (!clusterId.value || typeof k8sApi.getNamespaces !== 'function') return
  const id = clusterId.value
  if (namespaceCache.has(id)) {
    candidateNamespaces.value = namespaceCache.get(id) || []
    return
  }
  try {
    const list = await k8sApi.getNamespaces(id, { skipErrorMessage: true })
    const names = (list || []).map(item => item.name).filter(Boolean).sort()
    namespaceCache.set(id, names)
    if (clusterId.value === id) candidateNamespaces.value = names
  } catch {
    namespaceCache.set(id, [])
  }
}

function queryNamespaceSuggestions(input: string, cb: (items: Array<{ value: string }>) => void) {
  const kw = (input || '').trim().toLowerCase()
  cb(
    candidateNamespaces.value
      .filter(name => !kw || name.toLowerCase().includes(kw))
      .slice(0, 40)
      .map(value => ({ value })),
  )
}

const detail = ref<CustomResource | null>(null)
const inspectDetail = ref<CustomResourceInspectDetail | null>(null)
const detailVisible = ref(false)
const detailTab = ref<'conditions' | 'events' | 'yaml' | 'history'>('conditions')
const detailLoading = ref(false)
const detailError = ref('')
const readonlyYaml = ref('')
const yamlLoading = ref(false)
const historyItems = ref<CustomResourceAuditItem[]>([])
const historyLoading = ref(false)
const historyError = ref('')

const editorVisible = ref(false)
const editorLoading = ref(false)
const editTarget = ref<ResourceRef | null>(null)
const yaml = ref('')
const editorError = ref('')
const preview = ref<CustomResourcePreview | null>(null)
const previewLoading = ref(false)
const submitting = ref(false)
const submitted = ref(false)
const acknowledged = ref(false)

let typesEpoch = 0
let resourcesEpoch = 0
let detailEpoch = 0
let editorEpoch = 0

const controllerLabel = controllerStatusText
const inspectLabels = computed(() => Object.entries(inspectDetail.value?.labels || {}).sort(([a], [b]) => a.localeCompare(b)))

function goTrafficGovernance() {
  if (!clusterId.value) return
  void router.push({ path: '/kubernetes/network/traffic-governance', query: { clusterId: String(clusterId.value) } })
}

function clearResources() {
  resourcesEpoch++
  resources.value = []
  resourceError.value = ''
  resourcesLoading.value = false
  resourcesPartial.value = false
  cursor.value = ''
  nextCursor.value = ''
  priorCursors.value = []
}

function selectDefinition(item: GroupedCustomResourceDefinition) {
  typeKey.value = keyForCustomType(item.defaultType)
  void loadResources()
}

async function loadTypes() {
  if (!clusterId.value) return
  const id = clusterId.value
  const wanted = typeKey.value
  const current = ++typesEpoch
  typesLoading.value = true
  discovery.value = null
  error.value = ''
  clearResources()
  try {
    const result = await getCustomResourceTypes(id)
    if (current !== typesEpoch) return
    discovery.value = result
    if (wanted && availableTypes.value.some(type => keyForCustomType(type) === wanted)) {
      typeKey.value = wanted
    } else {
      if (wanted) {
        pagePreferences.notice.value = '上次选择的 API 类型已不存在或当前账号不可见，请重新选择。'
      }
      const firstSection = buildApiGroupSections(availableTypes.value)[0]
      const firstDefault = firstSection?.items[0]?.defaultType || availableTypes.value[0]
      typeKey.value = firstDefault ? keyForCustomType(firstDefault) : ''
    }
  } catch (err: any) {
    if (current === typesEpoch) error.value = requestError(err)
  } finally {
    if (current === typesEpoch) typesLoading.value = false
  }
}

async function loadResources(continuation = '', mode: 'reset' | 'next' | 'previous' = 'reset') {
  const type = selectedType.value
  const id = clusterId.value
  if (!id || !type || !canQuery.value) return
  if (mode === 'reset') clearResources()
  const current = ++resourcesEpoch
  const oldCursor = cursor.value
  resourcesLoading.value = true
  resourceError.value = ''
  const trimmedNS = type.namespaced ? namespace.value.trim() : ''
  try {
    const result = await listCustomResources({
      clusterId: id,
      apiGroup: type.apiGroup,
      version: type.version,
      resource: type.resource,
      kind: type.kind,
      namespace: trimmedNS,
      allNamespaces: type.namespaced && !trimmedNS,
      q: instanceKeyword.value.trim() || undefined,
      continue: continuation,
    })
    if (current === resourcesEpoch) {
      if (mode === 'next') priorCursors.value.push(oldCursor)
      if (mode === 'previous') priorCursors.value.pop()
      cursor.value = continuation
      nextCursor.value = result.continue || ''
      resources.value = result.items || []
      resourcesPartial.value = result.partial
    }
  } catch (err: any) {
    if (current === resourcesEpoch) {
      resources.value = []
      nextCursor.value = ''
      resourceError.value = requestError(err)
    }
  } finally {
    if (current === resourcesEpoch) resourcesLoading.value = false
  }
}

function previousPage() {
  if (priorCursors.value.length) void loadResources(priorCursors.value[priorCursors.value.length - 1], 'previous')
}

async function openDetail(target: ResourceRef) {
  const current = ++detailEpoch
  detailVisible.value = true
  detailTab.value = 'conditions'
  detailLoading.value = true
  detail.value = null
  inspectDetail.value = null
  readonlyYaml.value = ''
  historyItems.value = []
  historyError.value = ''
  detailError.value = ''
  try {
    const result = await getCustomResource(target)
    if (current !== detailEpoch) return
    detail.value = result
    if (typeof inspectCustomResource === 'function') {
      try {
        const extra = await inspectCustomResource(target, false)
        if (current === detailEpoch && extra) inspectDetail.value = extra
      } catch {
        // Optional enrichment; base detail remains usable.
      }
    }
  } catch (err: any) {
    if (current === detailEpoch) detailError.value = requestError(err)
  } finally {
    if (current === detailEpoch) detailLoading.value = false
  }
}

async function loadReadonlyYaml() {
  const target = detail.value?.ref
  if (!target || typeof inspectCustomResource !== 'function') return
  const current = detailEpoch
  yamlLoading.value = true
  try {
    const res = await inspectCustomResource(target, true)
    if (current === detailEpoch) {
      inspectDetail.value = res
      readonlyYaml.value = res.yaml || ''
    }
  } catch (err: any) {
    if (current === detailEpoch) detailError.value = requestError(err)
  } finally {
    if (current === detailEpoch) yamlLoading.value = false
  }
}

async function loadHistory() {
  const target = detail.value?.ref
  if (!target || typeof listCustomResourceHistory !== 'function') return
  const current = detailEpoch
  historyLoading.value = true
  historyError.value = ''
  try {
    const res = await listCustomResourceHistory(target)
    if (current === detailEpoch) historyItems.value = res.items || []
  } catch (err: any) {
    if (current === detailEpoch) historyError.value = requestError(err)
  } finally {
    if (current === detailEpoch) historyLoading.value = false
  }
}

function handleDetailTabChange(tab: string | number) {
  if (tab === 'yaml' && !readonlyYaml.value && !yamlLoading.value) void loadReadonlyYaml()
  if (tab === 'history' && !historyItems.value.length && !historyLoading.value) void loadHistory()
}

async function copyReadonlyYaml() {
  if (!readonlyYaml.value) return
  try {
    await navigator.clipboard.writeText(readonlyYaml.value)
    ElMessage.success('YAML 已复制')
  } catch {
    ElMessage.error('无法自动复制，请手动选择文本复制')
  }
}

function clearEditor() {
  editorEpoch++
  yaml.value = ''
  editTarget.value = null
  preview.value = null
  acknowledged.value = false
  submitted.value = false
  editorError.value = ''
  editorLoading.value = false
  previewLoading.value = false
  submitting.value = false
}

async function readEditor() {
  const target = detail.value
  if (!target?.editable) return
  clearEditor()
  editorVisible.value = true
  editorLoading.value = true
  const current = editorEpoch
  try {
    const result = await getCustomResourceEditor(target.ref)
    if (current === editorEpoch) {
      editTarget.value = result.ref
      yaml.value = result.yaml
    }
  } catch (err: any) {
    if (current === editorEpoch) editorError.value = requestError(err)
  } finally {
    if (current === editorEpoch) editorLoading.value = false
  }
}

async function dryRun() {
  const target = editTarget.value
  const current = editorEpoch
  const content = yaml.value
  if (!target || previewLoading.value) return
  previewLoading.value = true
  editorError.value = ''
  try {
    const result = await previewCustomResource(target, content)
    if (current === editorEpoch && content === yaml.value) {
      preview.value = result
      acknowledged.value = false
    }
  } catch (err: any) {
    if (current === editorEpoch) {
      preview.value = null
      editorError.value = requestError(err)
      if ([401, 403].includes(err.response?.status)) {
        yaml.value = ''
        editTarget.value = null
      }
    }
  } finally {
    if (current === editorEpoch) previewLoading.value = false
  }
}

async function submitEdit() {
  const target = editTarget.value
  const plan = preview.value
  const current = editorEpoch
  if (!target || !plan || !acknowledged.value || submitting.value || submitted.value) return
  submitting.value = true
  editorError.value = ''
  try {
    const result = await updateCustomResource(target, yaml.value, plan.digest)
    if (current === editorEpoch) {
      submitted.value = true
      preview.value = null
      detail.value = result
    }
  } catch (err: any) {
    if (current === editorEpoch) {
      preview.value = null
      editorError.value = requestError(err)
      if ([401, 403].includes(err.response?.status)) {
        yaml.value = ''
        editTarget.value = null
      }
    }
  } finally {
    if (current === editorEpoch) submitting.value = false
  }
}

watch(yaml, () => {
  preview.value = null
  acknowledged.value = false
  submitted.value = false
})
watch([typeKey, namespace], clearResources)
watch(category, () => {
  if (typeKey.value && discovery.value && !availableTypes.value.some(type => keyForCustomType(type) === typeKey.value)) {
    const first = buildApiGroupSections(availableTypes.value)[0]?.items[0]?.defaultType || availableTypes.value[0]
    typeKey.value = first ? keyForCustomType(first) : ''
  }
  clearResources()
})
watch(clusterId, id => {
  candidateNamespaces.value = id ? namespaceCache.get(id) || [] : []
  detailVisible.value = false
  editorVisible.value = false
  detailEpoch++
  clearEditor()
  if (props.active && id) void loadTypes()
})
watch(
  () => props.active,
  isActive => {
    if (isActive && clusterId.value && !discovery.value && !typesLoading.value) {
      void loadTypes()
    }
  },
)
watch(
  clusters,
  list => {
    if (list.length && (!clusterId.value || !list.some(item => item.id === clusterId.value))) {
      clusterId.value = pagePreferences.resolveCluster(list)
    }
  },
  { immediate: true },
)
watch(detailVisible, visible => {
  if (!visible) {
    detailEpoch++
    detail.value = null
    inspectDetail.value = null
    readonlyYaml.value = ''
  }
})
watch(editorVisible, visible => {
  if (!visible) clearEditor()
})

onMounted(async () => {
  if (!props.clusters) {
    try {
      internalClusters.value = (await k8sApi.getClusterList()) || []
      clusterId.value = pagePreferences.resolveCluster(internalClusters.value)
    } catch (err: any) {
      error.value = requestError(err)
    }
  }
})

onBeforeUnmount(() => {
  typesEpoch++
  resourcesEpoch++
  detailEpoch++
  clearEditor()
})
</script>

<style scoped>
.crd-browser {
  color: var(--k8s-text-primary);
}
.crd-top-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
  padding-bottom: 14px;
  margin-bottom: 14px;
  border-bottom: 1px solid #f1f5f9;
}
.cluster-picker {
  display: flex;
  align-items: center;
  gap: 8px;
}
.cluster-picker :deep(.el-select) {
  width: 200px;
}
.field-caption {
  font-size: 12.5px;
  color: #64748b;
  white-space: nowrap;
}
.ecosystem-pills {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  flex: 1;
}
.pill-btn {
  height: 28px;
  padding: 0 11px;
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
.top-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.crd-split-layout {
  display: grid;
  grid-template-columns: 270px minmax(0, 1fr);
  gap: 18px;
  align-items: start;
}
.crd-directory {
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #fafbfc;
  padding: 10px;
  max-height: 68vh;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.directory-groups {
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding-right: 2px;
}
.api-group-block {
  display: flex;
  flex-direction: column;
  gap: 3px;
}
.api-group-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  padding: 2px 6px;
}
.api-group-name {
  font-size: 11.5px;
  font-weight: 600;
  color: #64748b;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.api-group-tag {
  font-size: 10.5px;
  color: #475569;
  background: #e2e8f0;
  padding: 0 5px;
  border-radius: 4px;
  flex-shrink: 0;
}
.kind-nav-item {
  width: 100%;
  text-align: left;
  border: 1px solid transparent;
  background: transparent;
  border-radius: 6px;
  padding: 7px 9px;
  cursor: pointer;
  transition: background 0.14s, border-color 0.14s;
}
.kind-nav-item:hover {
  background: #f1f5f9;
}
.kind-nav-item.active {
  background: #fff;
  border-color: #cbd5e1;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.05);
}
.kind-nav-main {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  font-size: 13px;
  color: #0f172a;
}
.editable-dot {
  font-size: 10.5px;
  color: #15803d;
  background: #dcfce7;
  padding: 0 5px;
  border-radius: 4px;
  font-weight: 600;
}
.kind-nav-meta {
  display: flex;
  align-items: center;
  gap: 5px;
  margin-top: 2px;
  font-size: 11.5px;
  color: #64748b;
}

.crd-content {
  min-width: 0;
}
.selected-crd-banner {
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  padding: 12px 14px;
  margin-bottom: 14px;
}
.selected-crd-title {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.selected-crd-title h3 {
  margin: 0;
  font-size: 16px;
  color: #0f172a;
}
.gvr-badge {
  font-size: 12px;
  background: #e2e8f0;
  color: #1e293b;
  padding: 2px 7px;
  border-radius: 5px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}
.meta-pill {
  font-size: 11.5px;
  color: #475569;
  background: #fff;
  border: 1px solid #e2e8f0;
  padding: 1px 7px;
  border-radius: 999px;
}
.meta-pill.is-editable {
  color: #15803d;
  background: #f0fdf4;
  border-color: #bbf7d0;
}
.compact-hint {
  margin: 6px 0 0;
}

.instance-filters {
  display: flex;
  align-items: flex-end;
  flex-wrap: wrap;
  gap: 12px;
  margin-bottom: 14px;
}
.instance-filters label {
  display: flex;
  flex-direction: column;
  gap: 5px;
  font-size: 12.5px;
  color: #475569;
}
.version-filter { width: 150px; }
.ns-filter { width: 210px; }
.kw-filter { width: 230px; }
.instance-filters :deep(.el-select),
.instance-filters :deep(.el-autocomplete) {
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
.scope-badge {
  font-size: 12px;
  color: #64748b;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  padding: 1px 6px;
  border-radius: 4px;
}
.status-pill {
  display: inline-flex;
  align-items: center;
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 600;
}
.status-pill--healthy { background: #dcfce7; color: #15803d; }
.status-pill--warning { background: #fef3c7; color: #b45309; }
.status-pill--abnormal { background: #fee2e2; color: #b91c1c; }
.status-pill--neutral { background: #f1f5f9; color: #475569; }
.cond-summary {
  font-size: 12px;
  color: #475569;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.pagination,
.detail-actions {
  display: flex;
  gap: 10px;
  justify-content: flex-end;
  margin-top: 16px;
  flex-wrap: wrap;
  align-items: center;
}
.detail-hero {
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  border-radius: 10px;
  padding: 14px 16px;
  margin-bottom: 14px;
}
.detail-hero .detail-actions {
  justify-content: flex-start;
  margin-top: 10px;
}
.detail-hero-top {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.kind-chip {
  font-size: 12px;
  font-weight: 600;
  background: #0f172a;
  color: #fff;
  padding: 2px 8px;
  border-radius: 5px;
}
.context,
.hint {
  font-size: 13px;
  color: #64748b;
  line-height: 1.6;
  overflow-wrap: anywhere;
  margin: 6px 0;
}
.context strong {
  color: #0f172a;
}
.meta-section {
  margin-top: 18px;
}
.meta-section h4 {
  margin: 0 0 8px;
  font-size: 13px;
  color: #334155;
}
.chip-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.meta-chip {
  font-size: 12px;
  background: #f1f5f9;
  border: 1px solid #e2e8f0;
  padding: 3px 8px;
  border-radius: 6px;
  color: #334155;
}
.meta-chip.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}
.tab-count {
  margin-left: 5px;
  background: #e2e8f0;
  color: #334155;
  border-radius: 999px;
  padding: 0 6px;
  font-size: 11px;
}
.event-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.event-card {
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  padding: 10px 12px;
}
.event-card.is-warning {
  border-color: #fecaca;
  background: #fffafa;
}
.event-head {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
}
.event-tag {
  font-size: 11px;
  font-weight: 600;
  padding: 1px 6px;
  border-radius: 4px;
}
.event-tag.is-warning { background: #fee2e2; color: #b91c1c; }
.event-tag.is-normal { background: #f1f5f9; color: #475569; }
.event-age {
  margin-left: auto;
  font-size: 12px;
  color: #64748b;
}
.event-msg {
  margin: 6px 0 0;
  font-size: 12.5px;
  color: #334155;
}
.yaml-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 10px;
  flex-wrap: wrap;
}
.yaml-btns {
  display: flex;
  gap: 8px;
}
.yaml-viewer {
  margin: 0;
  padding: 14px;
  background: #0f172a;
  color: #e2e8f0;
  border-radius: 8px;
  font-size: 12px;
  line-height: 1.55;
  max-height: 60vh;
  overflow: auto;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}
.muted {
  color: #64748b;
  font-size: 12px;
}
:deep(.el-alert) {
  margin: 10px 0;
}
:deep(.el-textarea__inner) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}
:deep(.el-checkbox__label) {
  white-space: normal;
}
@media (max-width: 900px) {
  .crd-split-layout {
    grid-template-columns: 1fr;
  }
  .crd-directory {
    max-height: 260px;
  }
}
</style>
