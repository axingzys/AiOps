<template>
  <section class="storage-detail" aria-label="存储资源完整详情">
    <header class="detail-heading">
      <div class="detail-title">
        <el-button :icon="ArrowLeft" @click="close">返回列表</el-button>
        <div>
          <span class="storage-secondary">{{ target.kind }} · {{ target.namespace || '集群级资源' }}</span>
          <h3>{{ target.name }}</h3>
          <small>UID {{ target.uid }} · {{ formatStorageWorkbenchTime(detail?.observedAt) }}</small>
        </div>
      </div>
      <div class="detail-actions">
        <el-tooltip
          v-for="action in resourceActions"
          :key="action"
          :content="actionReason(action)"
          :disabled="!actionReason(action)"
          ><span
            ><el-button
              :type="action === 'snapshot.delete' ? 'danger' : undefined"
              :plain="action === 'snapshot.delete'"
              :disabled="!!actionReason(action)"
              @click="openAction(action)"
              >{{ storageActionLabel(action) }}</el-button
            ></span
          ></el-tooltip
        ><el-button :icon="Refresh" :loading="loading" @click="reload">刷新详情</el-button>
      </div>
    </header>
    <p v-if="actionHints.length" class="detail-action-hints">{{ actionHints.join('；') }}</p>
    <el-alert
      v-if="route.query.identityNotice === 'current_resolved'"
      type="info"
      :closable="false"
      title="旧链接已解析为当前同名对象；原历史对象身份尚未核实。请核对 UID，变更仍需重新预检查。"
    />
    <el-alert
      v-if="error"
      :type="stale ? 'warning' : 'error'"
      :closable="false"
      :title="error"
      :description="stale ? '下面保留的是上次读取的快照，当前状态尚未核实。' : '请重新选择资源或核对当前权限。'"
      show-icon
    />
    <el-skeleton v-if="loading && !detail" :rows="8" animated />
    <template v-if="detail">
      <details v-if="detail.dataGaps.length" class="detail-data-gaps">
        <summary>部分数据不可用（{{ detail.dataGaps.length }}） · 查看缺失原因</summary>
        <div class="gap-list">
          <el-alert
            v-for="gap in detail.dataGaps"
            :key="gap.code"
            type="info"
            :closable="false"
            :title="gap.message"
            :description="gap.suggestion"
          />
        </div>
      </details>
      <el-tabs v-model="tab" @tab-change="changeTab">
        <el-tab-pane label="概览" name="overview">
          <div class="findings">
            <el-alert
              v-for="(finding, i) in detail.findings"
              :key="finding.code || i"
              :type="finding.severity === 'error' ? 'error' : finding.severity === 'warning' ? 'warning' : 'info'"
              :closable="false"
              :title="finding.message"
              :description="finding.suggestion"
              show-icon
            />
          </div>
          <section v-if="detail.volumeUsage" class="storage-section">
            <h4>容量与用量</h4>
            <StorageVolumeUsage :volume="detail.volumeUsage" detailed />
          </section>
          <StorageOverviewFields :overview="detail.overview" />
        </el-tab-pane>
        <el-tab-pane label="绑定关系" name="relations">
          <el-empty v-if="!detail.relations.length" description="当前可见来源未核实到关联对象" />
          <div v-for="relation in detail.relations" :key="`${relation.ref.kind}-${relation.ref.uid}`" class="relation">
            <span>{{ relationLabels[relation.relation] || relation.relation }}</span
            ><el-button link type="primary" :disabled="stale" @click="navigate(relation.ref)"
              >{{ relation.ref.kind }} / {{ relation.ref.namespace ? `${relation.ref.namespace}/` : ''
              }}{{ relation.ref.name }}</el-button
            ><small>核实于 {{ formatStorageWorkbenchTime(relation.verifiedAt) }}</small>
          </div>
        </el-tab-pane>
        <el-tab-pane
          v-if="['PersistentVolumeClaim', 'PersistentVolume'].includes(target.kind)"
          label="使用方"
          name="consumers"
        >
          <p class="hint">挂载配置来自当前可见 Pod；没有记录不代表卷内没有数据，也不代表可安全删除。</p>
          <el-table class="storage-table" :data="detail.consumers" empty-text="当前来源未发现容器挂载配置"
            ><el-table-column label="Pod / 工作负载" min-width="220"
              ><template #default="{ row }"
                ><el-button link type="primary" :disabled="stale" @click="navigate(row.pod)">{{
                  row.pod.name
                }}</el-button
                ><br /><el-button v-if="row.workload" link :disabled="stale" @click="navigate(row.workload)"
                  >{{ row.workload.kind }}/{{ row.workload.name }}</el-button
                ></template
              ></el-table-column
            ><el-table-column label="容器" min-width="150"
              ><template #default="{ row }"
                >{{ row.container }}<small> · {{ row.containerType }}</small></template
              ></el-table-column
            ><el-table-column label="挂载 / 设备路径" min-width="180"
              ><template #default="{ row }"
                >{{ row.mountPath || row.devicePath || '-' }}{{ row.readOnly ? '（只读）' : '' }}</template
              ></el-table-column
            ><el-table-column label="节点" min-width="160"
              ><template #default="{ row }"
                ><el-button v-if="row.node" link type="primary" :disabled="stale" @click="navigate(row.node)">{{
                  row.node.name
                }}</el-button
                ><span v-else>未调度或权限不可见</span></template
              ></el-table-column
            ></el-table
          >
        </el-tab-pane>
        <el-tab-pane label="事件诊断" name="events"
          ><el-alert v-if="tabError" type="warning" :closable="false" :title="tabError" />
          <p class="hint">按资源 UID 读取，最多显示 50 条。Kubernetes 事件有保留期限，聚合次数不等于完整历史。</p>
          <el-alert
            v-if="eventsTruncated"
            type="warning"
            :closable="false"
            title="事件达到展示或扫描上限，当前时间窗可能不完整"
          /><el-empty v-if="!events.length && !tabLoading" description="当前窗口没有可见事件" /><el-timeline
            v-loading="tabLoading"
            ><el-timeline-item
              v-for="event in events"
              :key="event.uid"
              :timestamp="formatStorageWorkbenchTime(event.lastTimestamp || event.receivedAt)"
              :type="event.type === 'Warning' ? 'warning' : 'info'"
              ><strong>{{ event.reason }} · {{ event.count || 1 }} 次</strong>
              <p class="event-message">{{ event.message }}</p>
              <small
                >时间依据 {{ event.timeBasis || '未知' }} · 采集于
                {{ formatStorageWorkbenchTime(event.collectedAt) }}</small
              ></el-timeline-item
            ></el-timeline
          ></el-tab-pane
        >
        <el-tab-pane v-if="target.kind === 'PersistentVolumeClaim'" label="容量趋势" name="usage"
          ><p class="hint">
            目录用量按当前 PVC / PV 绑定和路径查询；历史从启用采集后开始记录。共享后端指标会单独标注范围。
          </p>
          <StorageUsageHistoryPanel
            :cluster-id="target.clusterId"
            :namespace="target.namespace"
            :pvc-name="target.name"
            :uid="target.uid"
            :active="tab === 'usage' && !stale"
            :from="context?.window.from"
            :to="context?.window.to"
        /></el-tab-pane>
        <el-tab-pane label="YAML" name="yaml"
          ><p class="hint">脱敏只读投影，凭据及注解值不会显示；请勿作为完整清单应用。</p>
          <el-button :disabled="stale || !detail.yaml" @click="copyYAML">复制 YAML</el-button>
          <pre class="yaml-view storage-code" tabindex="0">{{ detail.yaml }}</pre>
        </el-tab-pane>
        <el-tab-pane label="变更记录" name="changes"
          ><p class="hint">
            这里只显示当前账号有权读取的本人任务，最多检查最近 100 条。新建任务的目标 UID 在写入后由结果补充。
          </p>
          <el-alert v-if="tabError" type="warning" :closable="false" :title="tabError" /><el-table
            class="storage-table"
            :data="changes"
            v-loading="tabLoading"
            empty-text="没有可见的存储任务"
            ><el-table-column prop="kind" label="动作" min-width="180" /><el-table-column label="状态" min-width="120"
              ><template #default="{ row }">{{ operationStatusLabel(row.status) }}</template></el-table-column
            ><el-table-column label="时间" min-width="160"
              ><template #default="{ row }">{{ formatStorageWorkbenchTime(row.createdAt) }}</template></el-table-column
            ><el-table-column label="任务" min-width="120"
              ><template #default="{ row }"
                ><el-button link type="primary" @click="openOperation(row.id)">查看任务</el-button></template
              ></el-table-column
            ></el-table
          >
          <h4>YAML 配置记录（本人）</h4>
          <el-table class="storage-table" :data="yamlHistory" empty-text="没有可见的配置记录"
            ><el-table-column prop="operation" label="操作" /><el-table-column label="结果"
              ><template #default="{ row }">{{ row.success ? '已提交' : '失败' }}</template></el-table-column
            ><el-table-column label="记录时间"
              ><template #default="{ row }">{{ formatStorageWorkbenchTime(row.createdAt) }}</template></el-table-column
            ><el-table-column prop="yamlHashAfter" label="配置摘要" min-width="180" show-overflow-tooltip /></el-table
        ></el-tab-pane>
      </el-tabs>
      <StorageSourceCoverage :sources="detail.sources" />
    </template>
    <StorageMutationWizard
      v-model="wizardVisible"
      :cluster-id="target.clusterId"
      :action="wizardAction"
      :target="detail?.ref"
      :current-capacity="detail?.overview.requestedBytes as string"
      :source="['snapshot.create', 'snapshot.restore'].includes(wizardAction) ? detail?.ref : undefined"
      @submitted="openOperation"
    />
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import type { ResourceRef } from '@/api/resourceExplorer'
import {
  getStorageResourceDetail,
  getStorageResourceEvents,
  getStorageResourceChanges,
  isStorageWorkbenchRequestCanceled,
  type StorageResourceDetail,
  type StorageResourceEvent
} from '@/api/storageWorkbench'
import { operationStatusLabel, type ResourceOperation } from '@/api/resourceOperations'
import { resourceLocation } from '../resourceExplorerModel'
import { evidenceContextQuery, readEvidenceContext } from '../applicationModel'
import StorageMutationWizard from './StorageMutationWizard.vue'
import {
  getStorageCapabilities,
  storageActionLabel,
  type StorageCapabilities,
  type StorageAction
} from '@/api/storagePlans'
import { ArrowLeft, Refresh } from '@element-plus/icons-vue'
import StorageOverviewFields from './StorageOverviewFields.vue'
import StorageVolumeUsage from './StorageVolumeUsage.vue'
import StorageSourceCoverage from './StorageSourceCoverage.vue'
import StorageUsageHistoryPanel from '../components/storage/StorageUsageHistoryPanel.vue'
import {
  formatStorageWorkbenchTime,
  normalizeStorageWorkbenchRouteQuery,
  storageDetailRoute,
  storageWorkbenchErrorMessage
} from './storageWorkbenchModel'

const wizardVisible = ref(false),
  wizardAction = ref<StorageAction>('pvc.expand')
const props = defineProps<{ target: ResourceRef }>()
const route = useRoute(),
  router = useRouter()
const detail = ref<StorageResourceDetail | null>(null),
  loading = ref(false),
  error = ref(''),
  stale = ref(false)
const tab = ref('overview'),
  events = ref<StorageResourceEvent[]>([]),
  eventsTruncated = ref(false),
  changes = ref<ResourceOperation[]>([]),
  yamlHistory = ref<
    {
      id: number
      operation: string
      success: boolean
      yamlHashBefore: string
      yamlHashAfter: string
      createdAt: string
    }[]
  >([]),
  tabError = ref(''),
  tabLoading = ref(false)
const context = computed(() => readEvidenceContext(route.query))
let epoch = 0,
  controller: AbortController | undefined,
  tabEpoch = 0,
  tabController: AbortController | undefined
const allowedTabs = ['overview', 'relations', 'consumers', 'events', 'usage', 'yaml', 'changes']
const relationLabels: Record<string, string> = {
  'bound-to': '绑定到',
  'claimed-by': '申请者',
  'provisioned-by': '使用存储类',
  'used-by': '关联资源'
}
const capabilities = ref<StorageCapabilities>()
function openAction(action: StorageAction) {
  wizardAction.value = action
  wizardVisible.value = true
}
const capabilityError = ref('')
let capabilityEpoch = 0,
  capabilityController: AbortController | undefined
const resourceActions = computed<StorageAction[]>(() =>
  props.target.kind === 'PersistentVolumeClaim'
    ? ['pvc.expand', 'snapshot.create']
    : props.target.kind === 'VolumeSnapshot'
      ? ['snapshot.restore', 'snapshot.delete']
      : []
)
function actionReason(action: StorageAction) {
  if (stale.value || !detail.value) return '当前资源状态尚未核实'
  if (detail.value.overview.deleting) return '资源正在删除'
  if (action === 'snapshot.restore' && !detail.value.overview.readyToUse) return '快照尚未就绪'
  if (capabilityError.value) return capabilityError.value
  if (!capabilities.value) return '正在检查操作权限'
  const capability = capabilities.value.actions[action]
  return capability?.available ? '' : capability?.message || '此动作当前不可用'
}
const actionHints = computed(() =>
  resourceActions.value
    .map((action) => ({ action, reason: actionReason(action) }))
    .filter((item) => item.reason && item.reason !== '正在检查操作权限')
    .map((item) => `${storageActionLabel(item.action)}：${item.reason}`)
)
async function loadCapabilities() {
  const current = ++capabilityEpoch
  capabilityController?.abort()
  capabilities.value = undefined
  capabilityError.value = ''
  if (!resourceActions.value.length) return
  capabilityController = new AbortController()
  const signal = capabilityController.signal
  try {
    const result = await getStorageCapabilities(
      props.target.clusterId,
      props.target.namespace,
      props.target.name,
      signal
    )
    if (current === capabilityEpoch && !signal.aborted) capabilities.value = result
  } catch (error) {
    if (current === capabilityEpoch && !signal.aborted)
      capabilityError.value = storageWorkbenchErrorMessage(error, '操作权限读取失败，请刷新重试')
  }
}
function deniedOrGone(e: any) {
  return [403, 404, 409].includes(e?.response?.status)
}
async function reload() {
  void loadCapabilities()
  controller?.abort()
  tabController?.abort()
  const current = ++epoch
  ++tabEpoch
  controller = new AbortController()
  const signal = controller.signal
  loading.value = true
  error.value = ''
  events.value = []
  changes.value = []
  yamlHistory.value = []
  tabError.value = ''
  try {
    const data = await getStorageResourceDetail(props.target, { signal })
    if (current !== epoch || signal.aborted) return
    detail.value = data
    stale.value = false
    await loadTab()
  } catch (e) {
    if (current !== epoch || isStorageWorkbenchRequestCanceled(e)) return
    error.value = storageWorkbenchErrorMessage(e, '详情读取失败')
    if (deniedOrGone(e)) {
      detail.value = null
      events.value = []
      changes.value = []
      yamlHistory.value = []
      stale.value = false
    } else stale.value = !!detail.value
  } finally {
    if (current === epoch) loading.value = false
  }
}
async function loadTab() {
  tabController?.abort()
  const current = ++tabEpoch
  tabController = new AbortController()
  const signal = tabController.signal
  tabError.value = ''
  tabLoading.value = false
  if (!detail.value || stale.value) return
  try {
    tabLoading.value = true
    if (tab.value === 'events') {
      const data = await getStorageResourceEvents(props.target, context.value?.window || {}, { signal })
      if (current !== tabEpoch) return
      events.value = data.items || []
      eventsTruncated.value = data.truncated
    } else if (tab.value === 'changes') {
      const data = await getStorageResourceChanges(props.target, { signal })
      if (current !== tabEpoch) return
      changes.value = data.items || []
      yamlHistory.value = data.yamlHistory || []
    }
  } catch (e) {
    if (current !== tabEpoch || isStorageWorkbenchRequestCanceled(e)) return
    events.value = []
    changes.value = []
    yamlHistory.value = []
    tabError.value = storageWorkbenchErrorMessage(e, '当前来源不可用')
    if (deniedOrGone(e) && [404, 409].includes((e as any)?.response?.status)) {
      detail.value = null
      error.value = tabError.value
    }
  } finally {
    if (current === tabEpoch) tabLoading.value = false
  }
}
function close() {
  const query = normalizeStorageWorkbenchRouteQuery(route.query, undefined, {
    identityNotice: undefined,
    open: undefined,
    detailKind: undefined,
    detailName: undefined,
    detailNamespace: undefined,
    detailUID: undefined,
    detailTab: undefined
  })
  void router.replace({ query })
}
function changeTab(value: string | number) {
  void router.replace({ query: { ...route.query, detailTab: String(value) } })
}
function navigate(target: ResourceRef) {
  if (
    [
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
    ].includes(target.kind)
  ) {
    void router.push({ query: storageDetailRoute(route.query, target) })
    return
  }
  const location = resourceLocation(target)
  if (location) void router.push({ ...location, query: { ...location.query, ...evidenceContextQuery(route.query) } })
}
function openOperation(id: string) {
  void router.replace({ query: { ...route.query, operationId: id } })
}
async function copyYAML() {
  if (!detail.value?.yaml || stale.value) return
  try {
    await navigator.clipboard.writeText(detail.value.yaml)
    ElMessage.success('已复制脱敏 YAML')
  } catch {
    ElMessage.error('复制失败，请在文本区手动选择复制')
  }
}
watch(
  () => JSON.stringify(props.target),
  () => {
    wizardVisible.value = false
    detail.value = null
    stale.value = false
    events.value = []
    changes.value = []
    yamlHistory.value = []
    void reload()
  },
  { immediate: true }
)
watch(
  () => route.query.detailTab,
  (value) => {
    tab.value = allowedTabs.includes(String(value)) ? String(value) : 'overview'
    void loadTab()
  },
  { immediate: true }
)
watch(
  () => JSON.stringify(context.value?.window),
  () => {
    events.value = []
    void loadTab()
  }
)
onBeforeUnmount(() => {
  ++capabilityEpoch
  capabilityController?.abort()
  ++epoch
  ++tabEpoch
  controller?.abort()
  tabController?.abort()
})
defineExpose({ reload })
</script>

<style scoped>
.storage-detail {
  background: var(--storage-surface);
  border: 1px solid var(--storage-border);
  border-radius: var(--storage-radius);
  padding: 24px;
  display: flex;
  flex-direction: column;
  gap: 16px;
  min-width: 0;
}
.detail-heading {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  flex-wrap: wrap;
}
.detail-title {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 16px;
  min-width: 0;
}
.detail-title h3 {
  margin: 4px 0 6px;
  font-size: 23px;
  overflow-wrap: anywhere;
}
.detail-title small {
  color: var(--storage-muted);
  font-size: 12px;
  overflow-wrap: anywhere;
}
.detail-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.detail-action-hints {
  margin: 0;
  color: var(--storage-muted);
  font-size: 12px;
}
.detail-data-gaps {
  padding: 12px 16px;
  border: 1px solid var(--storage-border);
  background: var(--storage-soft);
  border-radius: 6px;
}
.detail-data-gaps summary {
  cursor: pointer;
  font-size: 13px;
}
.gap-list {
  display: grid;
  gap: 8px;
  margin-top: 12px;
}
.findings {
  display: grid;
  gap: 10px;
  margin-bottom: 16px;
}
.findings:empty {
  display: none;
}
.relation {
  display: grid;
  grid-template-columns: 120px minmax(0, 1fr) auto;
  align-items: center;
  gap: 12px;
  padding: 16px;
  border: 1px solid var(--storage-border);
  border-radius: 6px;
  margin-bottom: 10px;
}
.relation .el-button {
  justify-self: start;
  white-space: normal;
  height: auto;
  text-align: left;
}
.relation small {
  color: var(--storage-muted);
}
.hint {
  color: var(--storage-muted);
  font-size: 12px;
  line-height: 1.7;
  margin: 0 0 16px;
}
.event-message {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.storage-detail :deep(.el-tabs__content) {
  overflow: visible;
}
.storage-detail :deep(.el-tabs__header) {
  max-width: 100%;
  margin-bottom: 20px;
}
.storage-detail :deep(.el-timeline) {
  padding-left: 8px;
}
@media (max-width: 900px) {
  .relation {
    grid-template-columns: 1fr;
    gap: 8px;
  }
}
@media (max-width: 640px) {
  .storage-detail {
    padding: 16px;
  }
  .detail-title h3 {
    font-size: 20px;
  }
  .storage-detail :deep(.el-tabs__item) {
    padding: 0 12px;
  }
}
</style>
