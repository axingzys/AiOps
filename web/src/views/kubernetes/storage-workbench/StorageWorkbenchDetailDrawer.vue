<template>
  <el-drawer
    :model-value="modelValue"
    size="min(780px, 96vw)"
    class="storage-ui storage-unified-drawer"
    :show-close="false"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <template #header>
      <div class="drawer-head">
        <div class="drawer-head-main">
          <el-button
            v-if="historyStack.length"
            size="small"
            :icon="ArrowLeft"
            @click="goBack"
          >
            返回上一项
          </el-button>
          <div class="drawer-title-group">
            <div class="drawer-title-line">
              <h3>{{ displayName }}</h3>
              <span class="storage-kind-chip">{{ kindLabel }}</span>
              <span v-if="displayNamespace" class="storage-ns-chip">{{ displayNamespace }}</span>
              <el-tag v-if="statusTag" :type="statusTag.tone" size="small" effect="light">{{ statusTag.label }}</el-tag>
              <span v-if="isDefaultClass" class="storage-default-chip">默认</span>
            </div>
            <small v-if="detail?.observedAt" class="drawer-subtitle">
              核实于 {{ formatStorageWorkbenchTime(detail.observedAt) }}
              <template v-if="activeRef?.uid"> · UID {{ activeRef.uid }}</template>
            </small>
          </div>
        </div>

        <div class="drawer-head-actions">
          <template v-if="activeRef && resourceActions.length">
            <el-tooltip
              v-for="action in resourceActions"
              :key="action"
              :content="actionReason(action)"
              :disabled="!actionReason(action)"
            >
              <span>
                <el-button
                  size="small"
                  :class="action === 'pvc.expand' || action === 'snapshot.restore' ? 'storage-primary' : undefined"
                  :type="action === 'snapshot.delete' ? 'danger' : undefined"
                  :plain="action === 'snapshot.delete'"
                  :disabled="!!actionReason(action)"
                  @click="triggerAction(action)"
                >
                  {{ storageActionLabel(action) }}
                </el-button>
              </span>
            </el-tooltip>
          </template>
          <el-button
            v-if="activeRef?.kind === 'StorageClass'"
            size="small"
            @click="emit('view-volumes', activeRef.name, 'all')"
          >
            查看关联卷
          </el-button>
          <el-button
            size="small"
            :icon="Refresh"
            aria-label="刷新详情"
            title="刷新详情"
            :loading="loading"
            @click="reload"
          />
          <el-button
            v-if="activeRef"
            size="small"
            :icon="FullScreen"
            aria-label="全屏查看完整详情"
            title="全屏查看完整详情"
            @click="emit('full-detail', activeRef, activeTab)"
          />
          <el-button
            size="small"
            :icon="Close"
            aria-label="关闭详情"
            title="关闭"
            @click="emit('update:modelValue', false)"
          />
        </div>
      </div>
    </template>

    <div class="drawer-body">
      <el-alert
        v-if="error"
        type="error"
        :closable="false"
        :title="error"
        description="请刷新重试或核对当前集群访问权限。"
        show-icon
      />

      <div v-if="findings.length" class="drawer-findings">
        <el-alert
          v-for="(finding, index) in findings"
          :key="finding.code || index"
          :type="finding.severity === 'error' ? 'error' : finding.severity === 'warning' ? 'warning' : 'info'"
          :closable="false"
          :title="finding.message"
          :description="finding.suggestion"
          show-icon
        />
      </div>

      <el-tabs v-model="activeTab" class="drawer-tabs" @tab-change="handleTabChange">
        <el-tab-pane label="概览与挂载" name="overview">
          <el-skeleton v-if="loading && !detail && !volume && !policy" :rows="6" animated />

          <div v-else class="drawer-stack">
            <section v-if="effectiveVolumeUsage" class="storage-section">
              <h4>容量与用量</h4>
              <StorageVolumeUsage :volume="effectiveVolumeUsage" detailed />
            </section>

            <section v-if="detail?.relations?.length" class="storage-section">
              <h4>关联对象</h4>
              <div class="relation-chips">
                <button
                  v-for="relation in detail.relations"
                  :key="`${relation.ref.kind}-${relation.ref.uid}`"
                  type="button"
                  class="relation-chip"
                  @click="navigateToRef(relation.ref)"
                >
                  <span class="relation-role">{{ relationLabels[relation.relation] || relation.relation }}</span>
                  <strong>{{ relation.ref.kind }} / {{ relation.ref.namespace ? `${relation.ref.namespace}/` : '' }}{{ relation.ref.name }}</strong>
                </button>
              </div>
            </section>

            <section v-if="showConsumersSection" class="storage-section">
              <div class="section-head">
                <h4>使用方挂载（{{ detail ? detail.consumers.length : volume?.consumerCount || 0 }}）</h4>
              </div>
              <el-table
                v-if="detail"
                :data="detail.consumers"
                size="small"
                class="storage-table"
                empty-text="当前没有活跃容器挂载此卷"
              >
                <el-table-column label="Pod / 工作负载" min-width="200">
                  <template #default="{ row }">
                    <div class="storage-cell">
                      <el-button link type="primary" @click="navigateToExternalOrInternal(row.pod)">
                        {{ row.pod.name }}
                      </el-button>
                      <el-button v-if="row.workload" link @click="navigateToExternalOrInternal(row.workload)">
                        <small>{{ row.workload.kind }}/{{ row.workload.name }}</small>
                      </el-button>
                    </div>
                  </template>
                </el-table-column>
                <el-table-column label="容器与挂载路径" min-width="200">
                  <template #default="{ row }">
                    <div class="storage-cell">
                      <span>{{ row.container }}</span>
                      <small>{{ row.mountPath || row.devicePath || '-' }}{{ row.readOnly ? '（只读）' : '' }}</small>
                    </div>
                  </template>
                </el-table-column>
                <el-table-column label="节点" min-width="130">
                  <template #default="{ row }">
                    <el-button v-if="row.node" link type="primary" @click="navigateToExternalOrInternal(row.node)">
                      {{ row.node.name }}
                    </el-button>
                    <span v-else class="storage-secondary">-</span>
                  </template>
                </el-table-column>
              </el-table>
              <el-skeleton v-else :rows="2" animated />
            </section>

            <section v-if="detail?.overview && Object.keys(detail.overview).length" class="storage-section">
              <h4>配置与属性</h4>
              <StorageOverviewFields :overview="detail.overview" />
            </section>

            <section v-else-if="policy" class="storage-section">
              <h4>供卷配置</h4>
              <dl class="storage-facts">
                <div class="wide-fact">
                  <dt>供应器</dt>
                  <dd>{{ policy.provisioner || '-' }}</dd>
                </div>
                <div>
                  <dt>绑定模式</dt>
                  <dd>{{ policy.volumeBindingMode || '-' }}</dd>
                </div>
                <div>
                  <dt>回收策略</dt>
                  <dd>{{ policy.reclaimPolicy || '-' }}</dd>
                </div>
                <div>
                  <dt>在线扩容</dt>
                  <dd>{{ policy.allowExpansion ? '允许扩容' : '不支持' }}</dd>
                </div>
                <div>
                  <dt>关联卷</dt>
                  <dd>{{ policy.volumeCount }} 个</dd>
                </div>
              </dl>
            </section>

            <details v-if="dataGaps.length" class="storage-evidence">
              <summary>数据采集说明（{{ dataGaps.length }}）</summary>
              <div class="storage-evidence-content">
                <div v-for="gap in dataGaps" :key="gap.code" class="gap-item">
                  <strong>{{ gap.message }}</strong>
                  <p>{{ gap.suggestion }}</p>
                </div>
                <el-button
                  v-if="storageWorkbenchNeedsDatasourceConfiguration(dataGaps)"
                  link
                  type="primary"
                  @click="emit('configure-datasource')"
                >
                  打开数据源设置
                </el-button>
              </div>
            </details>
          </div>
        </el-tab-pane>

        <el-tab-pane v-if="activeRef?.kind === 'PersistentVolumeClaim'" label="容量趋势" name="usage">
          <StorageUsageHistoryPanel
            v-if="activeRef"
            :cluster-id="activeRef.clusterId"
            :namespace="activeRef.namespace"
            :pvc-name="activeRef.name"
            :uid="activeRef.uid"
            :active="modelValue && activeTab === 'usage'"
          />
        </el-tab-pane>

        <el-tab-pane label="事件诊断" name="events">
          <el-alert v-if="eventsError" type="warning" :closable="false" :title="eventsError" show-icon />
          <el-skeleton v-if="eventsLoading" :rows="4" animated />
          <el-empty v-else-if="!events.length" description="近期暂无相关 Kubernetes 事件" :image-size="64" />
          <el-timeline v-else class="drawer-timeline">
            <el-timeline-item
              v-for="event in events"
              :key="event.uid"
              :timestamp="formatStorageWorkbenchTime(event.lastTimestamp || event.receivedAt)"
              :type="event.type === 'Warning' ? 'warning' : 'info'"
            >
              <strong>{{ event.reason }}<template v-if="event.count > 1"> · {{ event.count }} 次</template></strong>
              <p class="event-message">{{ event.message }}</p>
            </el-timeline-item>
          </el-timeline>
        </el-tab-pane>

        <el-tab-pane label="YAML" name="yaml">
          <div class="yaml-toolbar">
            <span class="storage-secondary">只读脱敏投影（敏感凭据已隐藏）</span>
            <el-button size="small" :icon="CopyDocument" :disabled="!detail?.yaml" @click="copyYAML">复制 YAML</el-button>
          </div>
          <el-skeleton v-if="loading && !detail" :rows="6" animated />
          <pre v-else-if="detail?.yaml" class="storage-code" tabindex="0">{{ detail.yaml }}</pre>
          <el-empty v-else description="当前来源未提供 YAML 内容" :image-size="64" />
        </el-tab-pane>
      </el-tabs>
    </div>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { ArrowLeft, Close, CopyDocument, FullScreen, Refresh } from '@element-plus/icons-vue'
import type { ResourceRef } from '@/api/resourceExplorer'
import {
  getStorageResourceDetail,
  getStorageResourceEvents,
  isStorageWorkbenchRequestCanceled,
  type StorageResourceDetail,
  type StorageResourceEvent,
  type StorageWorkbenchPolicy,
  type StorageWorkbenchVolume
} from '@/api/storageWorkbench'
import {
  getStorageCapabilities,
  storageActionLabel,
  type StorageAction,
  type StorageCapabilities
} from '@/api/storagePlans'
import { resourceLocation } from '../resourceExplorerModel'
import StorageOverviewFields from './StorageOverviewFields.vue'
import StorageVolumeUsage from './StorageVolumeUsage.vue'
import StorageUsageHistoryPanel from '../components/storage/StorageUsageHistoryPanel.vue'
import type { StorageResourceActionPayload } from '../Storage.vue'
import {
  formatStorageWorkbenchTime,
  storageWorkbenchErrorMessage,
  storageWorkbenchNeedsDatasourceConfiguration,
  storageWorkbenchStatusLabel,
  storageWorkbenchStatusTone,
  storageWorkbenchVolumeDataGaps
} from './storageWorkbenchModel'

const props = defineProps<{
  modelValue: boolean
  target?: ResourceRef | null
  initialTab?: 'overview' | 'usage' | 'events' | 'yaml'
  volume?: StorageWorkbenchVolume | null
  policy?: StorageWorkbenchPolicy | null
  snapshotsAvailable?: boolean
}>()

const emit = defineEmits<{
  (event: 'update:modelValue', value: boolean): void
  (event: 'navigate-ref', ref: ResourceRef): void
  (event: 'full-detail', target: ResourceRef, tab: string): void
  (event: 'view-volumes', storageClass: string, view: 'all' | 'attention' | 'missing'): void
  (event: 'run-action', payload: StorageResourceActionPayload): void
  (event: 'configure-datasource'): void
  (event: 'open-operation', id: string): void
}>()

const router = useRouter()

const activeTab = ref<'overview' | 'usage' | 'events' | 'yaml'>('overview')
const historyStack = ref<ResourceRef[]>([])
const detail = ref<StorageResourceDetail | null>(null)
const loading = ref(false)
const error = ref('')
const events = ref<StorageResourceEvent[]>([])
const eventsLoading = ref(false)
const eventsError = ref('')
const capabilities = ref<StorageCapabilities>()
const capabilityError = ref('')

let detailEpoch = 0
let detailController: AbortController | undefined
let eventsEpoch = 0
let eventsController: AbortController | undefined
let capEpoch = 0
let capController: AbortController | undefined

const activeRef = computed<ResourceRef | null>(() => props.target || props.volume?.ref || props.policy?.ref || null)

const displayName = computed(() => {
  if (activeRef.value?.name) return activeRef.value.name
  if (props.volume) return props.volume.name
  if (props.policy) return props.policy.name
  return '存储资源详情'
})

const displayNamespace = computed(() => activeRef.value?.namespace || props.volume?.namespace || '')

const kindLabels: Record<string, string> = {
  PersistentVolumeClaim: 'PVC',
  PersistentVolume: 'PV',
  StorageClass: '存储类',
  VolumeSnapshot: '卷快照',
  VolumeSnapshotClass: '快照类',
  CSIDriver: 'CSI 驱动',
  CSINode: '节点驱动',
  VolumeAttachment: '卷附加',
  CSIStorageCapacity: '拓扑容量'
}
const kindLabel = computed(() => {
  const kind = activeRef.value?.kind
  if (kind) return kindLabels[kind] || kind
  if (props.volume) return props.volume.kind === 'claim' ? 'PVC' : 'PV'
  return props.policy ? '存储类' : '资源'
})

const isDefaultClass = computed(() => Boolean(props.policy?.isDefault || detail.value?.overview?.isDefault))

const phaseLabels: Record<string, string> = {
  Bound: '已绑定',
  Pending: '等待绑定',
  Available: '可用',
  Released: '已释放',
  Lost: '已丢失',
  Failed: '失败'
}

const statusTag = computed(() => {
  const phase = String(detail.value?.overview?.phase || props.volume?.phase || '')
  if (phase) return { label: phaseLabels[phase] || storageWorkbenchStatusLabel(phase), tone: storageWorkbenchStatusTone(phase) }
  if (activeRef.value?.kind === 'VolumeSnapshot' && detail.value?.overview) {
    if (detail.value.overview.error) return { label: '控制器报错', tone: 'danger' as const }
    return detail.value.overview.readyToUse
      ? { label: '就绪', tone: 'success' as const }
      : { label: '准备中', tone: 'info' as const }
  }
  return null
})

const effectiveVolumeUsage = computed(() => detail.value?.volumeUsage || props.volume || null)
const showConsumersSection = computed(() => {
  const kind = activeRef.value?.kind
  return kind === 'PersistentVolumeClaim' || kind === 'PersistentVolume' || Boolean(props.volume)
})

const findings = computed(() => detail.value?.findings || props.volume?.findings || props.policy?.findings || [])
const dataGaps = computed(() => {
  if (detail.value?.dataGaps) return detail.value.dataGaps
  if (props.volume) return storageWorkbenchVolumeDataGaps(props.volume)
  return props.policy?.dataGaps || []
})

const relationLabels: Record<string, string> = {
  'bound-to': '绑定到',
  'claimed-by': '关联 PVC',
  'provisioned-by': '存储类',
  'used-by': '关联资源'
}

const resourceActions = computed<StorageAction[]>(() => {
  const kind = activeRef.value?.kind
  if (kind === 'PersistentVolumeClaim') {
    return props.snapshotsAvailable ? ['pvc.expand', 'snapshot.create'] : ['pvc.expand']
  }
  if (kind === 'VolumeSnapshot') {
    return ['snapshot.restore', 'snapshot.delete']
  }
  return []
})

function actionReason(action: StorageAction) {
  if (!detail.value) return '正在读取最新状态'
  if (detail.value.overview.deleting) return '资源正在删除'
  if (action === 'snapshot.restore' && !detail.value.overview.readyToUse) return '快照尚未就绪'
  if (capabilityError.value) return capabilityError.value
  if (!capabilities.value) return '正在检查操作权限'
  const cap = capabilities.value.actions[action]
  return cap?.available ? '' : cap?.message || '此动作当前不可用'
}

function triggerAction(action: StorageAction) {
  if (!detail.value?.ref) return
  emit('run-action', {
    action,
    target: ['snapshot.create', 'snapshot.restore'].includes(action) ? undefined : detail.value.ref,
    source: ['snapshot.create', 'snapshot.restore'].includes(action) ? detail.value.ref : undefined,
    currentCapacity: detail.value.overview.requestedBytes ? String(detail.value.overview.requestedBytes) : undefined
  })
}

async function loadCapabilities(refTarget: ResourceRef) {
  const current = ++capEpoch
  capController?.abort()
  capabilities.value = undefined
  capabilityError.value = ''
  if (!resourceActions.value.length) return
  capController = new AbortController()
  const signal = capController.signal
  try {
    const res = await getStorageCapabilities(refTarget.clusterId, refTarget.namespace, refTarget.name, signal)
    if (current === capEpoch && !signal.aborted) capabilities.value = res
  } catch (err) {
    if (current === capEpoch && !signal.aborted) {
      capabilityError.value = storageWorkbenchErrorMessage(err, '权限检查失败')
    }
  }
}

async function loadEvents(refTarget: ResourceRef) {
  const current = ++eventsEpoch
  eventsController?.abort()
  eventsController = new AbortController()
  const signal = eventsController.signal
  eventsLoading.value = true
  eventsError.value = ''
  try {
    const res = await getStorageResourceEvents(refTarget, {}, { signal })
    if (current === eventsEpoch && !signal.aborted) {
      events.value = res.items || []
    }
  } catch (err) {
    if (current === eventsEpoch && !isStorageWorkbenchRequestCanceled(err)) {
      events.value = []
      eventsError.value = storageWorkbenchErrorMessage(err, '事件读取失败')
    }
  } finally {
    if (current === eventsEpoch) eventsLoading.value = false
  }
}

async function reload() {
  const refTarget = activeRef.value
  if (!refTarget) return
  detailController?.abort()
  eventsController?.abort()
  const current = ++detailEpoch
  detailController = new AbortController()
  const signal = detailController.signal
  loading.value = true
  error.value = ''
  events.value = []
  eventsError.value = ''
  void loadCapabilities(refTarget)
  try {
    const data = await getStorageResourceDetail(refTarget, { signal })
    if (current !== detailEpoch || signal.aborted) return
    detail.value = data
    if (activeTab.value === 'events') void loadEvents(refTarget)
  } catch (err) {
    if (current !== detailEpoch || isStorageWorkbenchRequestCanceled(err)) return
    error.value = storageWorkbenchErrorMessage(err, '详情读取失败')
  } finally {
    if (current === detailEpoch) loading.value = false
  }
}

function handleTabChange(next: string | number) {
  const tab = String(next) as 'overview' | 'usage' | 'events' | 'yaml'
  if (tab === 'events' && activeRef.value && !events.value.length && !eventsLoading.value) {
    void loadEvents(activeRef.value)
  }
}

const internalKinds = new Set([
  'PersistentVolumeClaim',
  'PersistentVolume',
  'StorageClass',
  'CSIDriver',
  'CSINode',
  'VolumeAttachment',
  'CSIStorageCapacity',
  'VolumeSnapshot',
  'VolumeSnapshotClass',
  'VolumeSnapshotContent'
])

function navigateToRef(nextRef: ResourceRef) {
  if (activeRef.value) {
    historyStack.value = [...historyStack.value, activeRef.value]
  }
  emit('navigate-ref', nextRef)
}

function goBack() {
  const prev = historyStack.value[historyStack.value.length - 1]
  if (!prev) return
  historyStack.value = historyStack.value.slice(0, -1)
  emit('navigate-ref', prev)
}

function navigateToExternalOrInternal(nextRef: ResourceRef) {
  if (internalKinds.has(nextRef.kind)) {
    navigateToRef(nextRef)
    return
  }
  const location = resourceLocation(nextRef)
  if (location) {
    emit('update:modelValue', false)
    void router.push(location)
  }
}

async function copyYAML() {
  if (!detail.value?.yaml) return
  try {
    await navigator.clipboard.writeText(detail.value.yaml)
    ElMessage.success('已复制 YAML')
  } catch {
    ElMessage.error('复制失败，请手动复制')
  }
}

watch(
  () => [props.modelValue, activeRef.value?.kind, activeRef.value?.namespace, activeRef.value?.name, activeRef.value?.uid],
  ([visible]) => {
    if (!visible) {
      historyStack.value = []
      detailController?.abort()
      eventsController?.abort()
      capController?.abort()
      return
    }
    const desired = props.initialTab || 'overview'
    activeTab.value = desired === 'usage' && activeRef.value?.kind !== 'PersistentVolumeClaim' ? 'overview' : desired
    detail.value = null
    events.value = []
    if (activeRef.value) void reload()
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  detailController?.abort()
  eventsController?.abort()
  capController?.abort()
})
</script>

<style scoped>
.drawer-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px 14px;
  width: 100%;
}

.drawer-head-main {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
  min-width: 0;
  flex: 1 1 280px;
}

.drawer-title-group {
  min-width: 0;
  width: 100%;
}

.drawer-title-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 8px;
}

.drawer-title-line h3 {
  margin: 0;
  font-size: 17px;
  font-weight: 600;
  color: var(--storage-text);
  overflow-wrap: anywhere;
}

.drawer-subtitle {
  display: block;
  margin-top: 3px;
  color: var(--storage-muted);
  font-size: 12px;
  overflow-wrap: anywhere;
}

.drawer-head-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.drawer-body {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.drawer-findings {
  display: grid;
  gap: 8px;
}

.drawer-stack {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 8px;
}

.section-head h4 {
  margin: 0;
}

.relation-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.relation-chip {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 6px 10px;
  border: 1px solid var(--storage-border);
  border-radius: 7px;
  background: var(--storage-soft);
  color: var(--storage-text);
  font: inherit;
  font-size: 12.5px;
  cursor: pointer;
  transition: border-color 140ms ease, background-color 140ms ease;
}

.relation-chip:hover {
  border-color: var(--storage-gold-border);
  background: var(--storage-gold-soft);
}

.relation-role {
  color: var(--storage-muted);
  font-size: 11.5px;
}

.relation-chip strong {
  color: var(--storage-link);
  font-weight: 600;
  overflow-wrap: anywhere;
}

.yaml-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 10px;
}

.drawer-timeline {
  padding-left: 6px;
}

.event-message {
  margin: 4px 0 0;
  color: var(--storage-text);
  font-size: 13px;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.gap-item strong {
  display: block;
  font-size: 12.5px;
}

.gap-item p {
  margin: 2px 0 0;
  color: var(--storage-muted);
}
</style>
