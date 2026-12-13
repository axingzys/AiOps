<template>
  <div class="storage-workbench storage-ui k8s-page-flow">
    <header class="storage-page-header">
      <div class="storage-page-title">
        <span class="storage-page-emblem" aria-hidden="true">
          <el-icon><Coin /></el-icon>
        </span>
        <div class="storage-page-title-copy">
          <h1>存储管理</h1>
          <p>管理持久卷、存储类与容量挂载状态</p>
        </div>
      </div>
      <div class="storage-page-actions">
        <KubernetesPreferenceResetButton />
        <el-select
          v-model="selectedClusterId"
          class="cluster-select"
          filterable
          placeholder="选择集群"
          aria-label="选择集群"
          :loading="clusterLoading"
          @change="handleClusterChange"
        >
          <el-option
            v-for="cluster in clusterList"
            :key="cluster.id"
            :label="cluster.alias || cluster.name"
            :value="cluster.id"
          />
        </el-select>
        <el-button
          v-if="primaryCreateAction"
          class="storage-primary"
          :icon="Plus"
          :disabled="!selectedClusterId"
          @click="openCreate(primaryCreateAction.action)"
        >
          {{ primaryCreateAction.label }}
        </el-button>
        <el-button
          :icon="Refresh"
          aria-label="刷新"
          title="刷新当前视图"
          :loading="refreshing"
          :disabled="!ready || !selectedClusterId"
          @click="refreshCurrentView"
        />
        <el-dropdown trigger="click" @command="handleMoreCommand">
          <el-button :icon="MoreFilled" :disabled="!selectedClusterId" aria-label="更多操作" title="更多操作" />
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="csi" :icon="Connection">CSI 与挂载诊断</el-dropdown-item>
              <el-dropdown-item v-if="snapshotApiAvailable && !snapshotsSupported" command="snapshots" :icon="Camera">
                快照管理
              </el-dropdown-item>
              <el-dropdown-item command="tasks" :icon="Tickets">我的存储任务</el-dropdown-item>
              <el-dropdown-item command="datasource" :icon="Setting" divided>数据源设置</el-dropdown-item>
              <el-dropdown-item v-if="platformAdmin" command="policies" :icon="SetUp">动作策略</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </div>
    </header>

    <section v-show="!detailTarget && !resolvingIdentity" class="storage-workspace">
      <div class="storage-tab-header">
        <nav class="storage-tabs" role="tablist" aria-label="存储管理视图">
          <button
            v-for="(item, index) in visibleTabs"
            :key="item.value"
            type="button"
            :id="`storage-tab-${item.value}`"
            role="tab"
            :aria-selected="effectiveTab === item.value"
            :tabindex="effectiveTab === item.value ? 0 : -1"
            aria-controls="storage-active-view"
            class="storage-tab-btn"
            :class="{ 'is-active': effectiveTab === item.value }"
            @click="handleTabChange(item.value)"
            @keydown="handleTabKeydown($event, index)"
          >
            <el-icon aria-hidden="true"><component :is="item.icon" /></el-icon>
            <span>{{ item.label }}</span>
            <em v-if="tabCounts[item.value] !== undefined" class="storage-tab-count">{{ tabCounts[item.value] }}</em>
          </button>
        </nav>

        <div v-if="selectedClusterId" class="storage-header-meta" aria-live="polite">
          <el-tag v-if="showDataStatusBadge" :type="dataStatusView.tone" effect="light" size="small">
            {{ dataStatusView.label }}
          </el-tag>
          <span class="storage-sync-time" :title="snapshotText">
            <i class="storage-dot" :class="snapshotDotClass" aria-hidden="true" />
            {{
              snapshotAt
                ? `更新于 ${formatStorageRelativeTime(snapshotAt, nowMs)}`
                : dataStatus === 'error'
                  ? '未获取到资源快照'
                  : '正在加载…'
            }}
          </span>
        </div>
      </div>

      <el-alert
        v-if="unsupportedFilters.length"
        class="storage-alert"
        type="warning"
        :closable="false"
        show-icon
        :title="`部分旧筛选尚未应用：${unsupportedFilters.join('、')}。请核对当前范围后重新选择筛选。`"
      />

      <main
        v-if="ready && selectedClusterId"
        id="storage-active-view"
        role="tabpanel"
        :aria-labelledby="`storage-tab-${effectiveTab}`"
        class="workbench-content"
      >
        <StorageVolumesView
          v-if="effectiveTab === 'volumes'"
          ref="volumesViewRef"
          :cluster-id="selectedClusterId"
          :snapshots-available="snapshotApiAvailable"
          @meta-update="handleMetaUpdate"
          @count-update="tabCounts.volumes = $event"
          @configure-datasource="datasourceVisible = true"
          @open-detail="openDetailDrawer"
          @run-action="openResourceAction"
        />
        <StoragePoliciesView
          v-else-if="effectiveTab === 'policies'"
          ref="policiesViewRef"
          :cluster-id="selectedClusterId"
          @meta-update="handleMetaUpdate"
          @count-update="tabCounts.policies = $event"
          @configure-datasource="datasourceVisible = true"
          @open-detail="openDetailDrawer"
        />
        <StorageSnapshotsView
          v-else-if="effectiveTab === 'snapshots'"
          ref="snapshotsViewRef"
          :cluster-id="selectedClusterId"
          @meta-update="handleMetaUpdate"
          @open-detail="openDetailDrawer"
        />
      </main>
    </section>

    <el-alert v-if="identityError" :title="identityError" type="error" :closable="false" />
    <el-alert v-if="resolvingIdentity" title="正在解析旧链接中的当前资源身份" type="info" :closable="false" />

    <StorageResourceDetail
      v-if="ready && selectedClusterId && detailTarget"
      ref="detailViewRef"
      :target="detailTarget"
    />

    <StorageWorkbenchDetailDrawer
      v-model="drawerVisible"
      :target="drawerTarget"
      :initial-tab="drawerTab"
      :volume="drawerVolume"
      :policy="drawerPolicy"
      :snapshots-available="snapshotApiAvailable"
      @navigate-ref="handleDrawerNavigate"
      @full-detail="openFullDetailFromDrawer"
      @view-volumes="handlePolicyViewVolumes"
      @run-action="openResourceAction"
      @configure-datasource="datasourceVisible = true"
      @open-operation="openOperation"
    />

    <el-drawer
      v-model="csiDrawerVisible"
      title="CSI 与挂载诊断"
      size="min(920px, 96vw)"
      class="storage-ui storage-csi-drawer"
      destroy-on-close
      @close="handleCsiDrawerClose"
    >
      <StorageCSIView
        v-if="selectedClusterId && csiDrawerVisible"
        ref="csiViewRef"
        :cluster-id="selectedClusterId"
        @open-detail="openDetailDrawer"
      />
    </el-drawer>

    <ResourceOperationsDrawer
      :model-value="tasksVisible || !!operationId"
      :operation-id="operationId"
      :storage-admin="platformAdmin"
      @update:model-value="closeOperation"
    />

    <StorageMutationWizard
      v-if="selectedClusterId"
      v-model="wizardVisible"
      :cluster-id="selectedClusterId"
      :action="wizardAction"
      :target="wizardTarget"
      :source="wizardSource"
      :current-capacity="wizardCapacity"
      @submitted="openOperation"
    />

    <StorageActionPolicies v-if="selectedClusterId" v-model="policyVisible" :cluster-id="selectedClusterId" />

    <el-result
      v-if="ready && (clusterErrorText || clusterTargetError)"
      class="empty-state"
      icon="error"
      :title="clusterTargetError ? '目标集群不可访问' : '集群列表加载失败'"
      :sub-title="clusterTargetError || clusterErrorText"
    >
      <template #extra>
        <el-button type="primary" :loading="clusterLoading" @click="loadClusters">重试</el-button>
      </template>
    </el-result>
    <el-empty
      v-else-if="ready && !clusterList.length"
      class="empty-state"
      description="暂无可用集群，请先完成集群接入"
    />
    <el-skeleton v-else-if="!ready" class="loading-state" :rows="8" animated />

    <ClusterDatasourceDialog
      v-model="datasourceVisible"
      :cluster-id="selectedClusterId"
      :cluster-name="clusterList.find((cluster) => cluster.id === selectedClusterId)?.name"
      @saved="refreshCurrentView"
    />
  </div>
</template>

<script setup lang="ts">
import { preferenceField, useKubernetesPreferences } from './composables/useKubernetesPreferences'
import { readKubernetesPage, rememberKubernetesContext } from './composables/kubernetesPreferenceStorage'
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch, type Component } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Camera, Coin, Connection, Files, MoreFilled, Plus, Refresh, Setting, SetUp, Tickets } from '@element-plus/icons-vue'
import './storage-workbench/storageWorkbench.css'
import { getClusterList, type Cluster } from '@/api/kubernetes'
import type { ResourceRef } from '@/api/resourceExplorer'
import {
  resolveStorageResourceIdentity,
  type StorageWorkbenchDataStatus,
  type StorageWorkbenchPolicy,
  type StorageWorkbenchVolume
} from '@/api/storageWorkbench'
import { getStorageCapabilities, type StorageAction } from '@/api/storagePlans'
import { getStorageSnapshots } from '@/api/storageSnapshots'
import StorageMutationWizard from './storage-workbench/StorageMutationWizard.vue'
import StorageActionPolicies from './storage-workbench/StorageActionPolicies.vue'
import { requestError } from './resourceExplorerModel'
import StorageSnapshotsView from './storage-workbench/StorageSnapshotsView.vue'
import StorageCSIView from './storage-workbench/StorageCSIView.vue'
import StoragePoliciesView from './storage-workbench/StoragePoliciesView.vue'
import ClusterDatasourceDialog from './components/ClusterDatasourceDialog.vue'
import KubernetesPreferenceResetButton from '@/components/KubernetesPreferenceResetButton.vue'
import StorageVolumesView from './storage-workbench/StorageVolumesView.vue'
import StorageResourceDetail from './storage-workbench/StorageResourceDetail.vue'
import StorageWorkbenchDetailDrawer from './storage-workbench/StorageWorkbenchDetailDrawer.vue'
import ResourceOperationsDrawer from './components/ResourceOperationsDrawer.vue'
import {
  formatStorageRelativeTime,
  formatStorageWorkbenchTime,
  normalizeStorageWorkbenchRouteQuery,
  normalizeStorageWorkbenchTab,
  storageDetailRef,
  storageDetailRoute,
  storageUnsupportedLegacyFilters,
  storageWorkbenchDataStatusPresentation,
  storageWorkbenchPolicyVolumeRoute,
  type StorageWorkbenchTab
} from './storage-workbench/storageWorkbenchModel'

interface WorkbenchTabItem {
  label: string
  value: Exclude<StorageWorkbenchTab, 'csi'>
  icon: Component
}

interface WorkbenchViewRef {
  reload: () => Promise<void> | void
}

export interface StorageDrawerOpenPayload {
  ref?: ResourceRef
  tab?: 'overview' | 'usage' | 'events' | 'yaml'
  volume?: StorageWorkbenchVolume | null
  policy?: StorageWorkbenchPolicy | null
}

export interface StorageResourceActionPayload {
  action: StorageAction
  target?: ResourceRef
  source?: ResourceRef
  currentCapacity?: string
}

const route = useRoute()
const router = useRouter()

const csiViewRef = ref<WorkbenchViewRef>()
const snapshotsViewRef = ref<WorkbenchViewRef>()
const volumesViewRef = ref<WorkbenchViewRef>()
const policiesViewRef = ref<WorkbenchViewRef>()
const detailViewRef = ref<WorkbenchViewRef>()

const snapshotApiAvailable = ref(false)
const snapshotsSupported = ref(false)
const csiDrawerVisible = ref(false)
const tabCounts = reactive<Partial<Record<Exclude<StorageWorkbenchTab, 'csi'>, number>>>({})

const clusterList = ref<Cluster[]>([])
const selectedClusterId = ref<number>()
const activeTab = ref<StorageWorkbenchTab>(normalizeStorageWorkbenchTab(route.query.tab))
const effectiveTab = computed<Exclude<StorageWorkbenchTab, 'csi'>>(() =>
  activeTab.value === 'csi' ? 'volumes' : activeTab.value
)

const visibleTabs = computed<WorkbenchTabItem[]>(() => {
  const list: WorkbenchTabItem[] = [
    { label: '存储卷', value: 'volumes', icon: Files },
    { label: '存储类', value: 'policies', icon: SetUp }
  ]
  if (snapshotsSupported.value || activeTab.value === 'snapshots') {
    list.push({ label: '快照', value: 'snapshots', icon: Camera })
  }
  return list
})

const tasksVisible = ref(false)
const wizardVisible = ref(false)
const policyVisible = ref(false)
const platformAdmin = ref(false)
const wizardAction = ref<StorageAction>('pvc.create')
const wizardTarget = ref<ResourceRef>()
const wizardSource = ref<ResourceRef>()
const wizardCapacity = ref<string>()

const drawerVisible = ref(false)
const drawerTarget = ref<ResourceRef | null>(null)
const drawerTab = ref<'overview' | 'usage' | 'events' | 'yaml'>('overview')
const drawerVolume = ref<StorageWorkbenchVolume | null>(null)
const drawerPolicy = ref<StorageWorkbenchPolicy | null>(null)

const primaryCreateAction = computed<{ action: StorageAction; label: string } | null>(() => {
  if (effectiveTab.value === 'volumes') return { action: 'pvc.create', label: '创建 PVC' }
  if (effectiveTab.value === 'policies' && platformAdmin.value) {
    return { action: 'storageclass.create', label: '创建存储类' }
  }
  return null
})

function openCreate(action: StorageAction) {
  wizardAction.value = action
  wizardTarget.value = undefined
  wizardSource.value = undefined
  wizardCapacity.value = undefined
  wizardVisible.value = true
}

function openResourceAction(payload: StorageResourceActionPayload) {
  wizardAction.value = payload.action
  wizardTarget.value = payload.target
  wizardSource.value = payload.source
  wizardCapacity.value = payload.currentCapacity
  wizardVisible.value = true
}

function openDetailDrawer(payload: StorageDrawerOpenPayload) {
  drawerTarget.value = payload.ref || payload.volume?.ref || payload.policy?.ref || null
  drawerTab.value = payload.tab || 'overview'
  drawerVolume.value = payload.volume ?? null
  drawerPolicy.value = payload.policy ?? null
  drawerVisible.value = true
}

function handleDrawerNavigate(ref: ResourceRef) {
  drawerTarget.value = ref
  drawerTab.value = 'overview'
  drawerVolume.value = null
  drawerPolicy.value = null
}

function openFullDetailFromDrawer(target: ResourceRef, tab = 'overview') {
  drawerVisible.value = false
  void router.push({ query: storageDetailRoute(route.query, target, tab) })
}

function handlePolicyViewVolumes(storageClass: string, view: 'all' | 'attention' | 'missing') {
  drawerVisible.value = false
  void router.push({ query: storageWorkbenchPolicyVolumeRoute(selectedClusterId.value, storageClass, view) })
}

function handleMoreCommand(command: string) {
  if (command === 'csi') csiDrawerVisible.value = true
  else if (command === 'snapshots') void handleTabChange('snapshots')
  else if (command === 'tasks') tasksVisible.value = true
  else if (command === 'policies') policyVisible.value = true
  else datasourceVisible.value = true
}

function handleCsiDrawerClose() {
  if (route.query.tab === 'csi') {
    activeTab.value = 'volumes'
    void syncRoute('volumes', { csiResource: undefined })
  }
}

async function handleTabKeydown(event: KeyboardEvent, index: number) {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  event.preventDefault()
  const list = visibleTabs.value
  const next =
    event.key === 'Home'
      ? 0
      : event.key === 'End'
        ? list.length - 1
        : (index + (event.key === 'ArrowRight' ? 1 : -1) + list.length) % list.length
  const item = list[next]
  if (!item) return
  await handleTabChange(item.value)
  await nextTick()
  document.getElementById(`storage-tab-${item.value}`)?.focus()
}

function openOperation(id: string) {
  tasksVisible.value = true
  void router.replace({ query: { ...route.query, operationId: id } })
}

let capabilityEpoch = 0
let snapshotProbeController: AbortController | undefined

watch(selectedClusterId, async (id) => {
  const current = ++capabilityEpoch
  snapshotProbeController?.abort()
  platformAdmin.value = false
  snapshotApiAvailable.value = false
  snapshotsSupported.value = false
  wizardVisible.value = false
  policyVisible.value = false
  drawerVisible.value = false
  tabCounts.volumes = undefined
  tabCounts.policies = undefined
  tabCounts.snapshots = undefined
  if (!id) return
  snapshotProbeController = new AbortController()
  const signal = snapshotProbeController.signal
  void getStorageCapabilities(id)
    .then((c) => {
      if (current === capabilityEpoch) platformAdmin.value = c.platformAdmin
    })
    .catch(() => {})
  try {
    const classesRes = await getStorageSnapshots(id, true, '', 1, signal)
    if (current !== capabilityEpoch || signal.aborted) return
    snapshotApiAvailable.value = true
    if ((classesRes?.total || 0) > 0 || (classesRes?.items?.length || 0) > 0) {
      snapshotsSupported.value = true
      return
    }
    const snapsRes = await getStorageSnapshots(id, false, '', 1, signal).catch(() => null)
    if (current === capabilityEpoch && !signal.aborted) {
      snapshotsSupported.value = Boolean((snapsRes?.total || 0) > 0 || (snapsRes?.items?.length || 0) > 0)
    }
  } catch {
    if (current === capabilityEpoch && !signal.aborted) {
      snapshotApiAvailable.value = false
      snapshotsSupported.value = false
    }
  }
})

const pagePreferences = useKubernetesPreferences({
  page: 'storage',
  cluster: selectedClusterId,
  publishContext: false,
  fields: {
    activeTab: preferenceField(activeTab, {
      query: 'tab',
      parse: normalizeStorageWorkbenchTab,
      default: 'volumes',
      values: ['volumes', 'policies', 'csi', 'snapshots']
    })
  },
  onReset: () =>
    syncRoute('volumes', {
      q: '',
      namespace: '',
      status: '',
      storageClass: '',
      attention: false,
      usage: '',
      page: 1,
      pageSize: 20,
      volumeType: 'pvc'
    })
})

function preferenceQuery(tab: StorageWorkbenchTab): Record<string, unknown> {
  const id = selectedClusterId.value
  const saved = readKubernetesPage(`storage-${tab}`, id)
  return {
    q: '',
    namespace: '',
    status: '',
    storageClass: '',
    attention: false,
    usage: '',
    volumeType: 'pvc',
    page: 1,
    pageSize: saved.pageSize || 20,
    csiResource: 'drivers',
    snapshotView: 'snapshots'
  }
}

const snapshotAt = ref('')
const dataStatus = ref<StorageWorkbenchDataStatus | 'ok' | 'error'>()
const nowMs = ref(Date.now())
const clusterLoading = ref(false)
const clusterErrorText = ref('')
const clusterTargetError = ref('')
const refreshing = ref(false)
const ready = ref(false)
const datasourceVisible = ref(false)
const detailTarget = computed(() => storageDetailRef(route.query))
const operationId = computed(() => (typeof route.query.operationId === 'string' ? route.query.operationId : undefined))

const closeOperation = (visible: boolean) => {
  if (!visible) {
    tasksVisible.value = false
    void syncRoute(effectiveTab.value, { operationId: undefined })
  }
}

let routeSyncInProgress = false
const unsupportedFilters = computed(() => storageUnsupportedLegacyFilters(route.query as Record<string, unknown>))
const snapshotText = computed(() => formatStorageWorkbenchTime(snapshotAt.value))
const dataStatusView = computed(() => storageWorkbenchDataStatusPresentation(dataStatus.value))

// Only surface a warning/error badge in the tab bar when API/permission/metrics actually degraded,
// avoiding noisy "部分卷暂无完整用量" labels on healthy shared-NFS clusters.
const showDataStatusBadge = computed(() => {
  const s = dataStatus.value
  if (!s) return false
  if (s === 'error') return true
  if (typeof s === 'object') {
    return (
      ['error', 'denied', 'partial'].includes(s.kubernetesApi) ||
      s.metrics === 'error'
    )
  }
  return false
})

const snapshotDotClass = computed(() => {
  if (dataStatus.value === 'error') return 'is-danger'
  if (typeof dataStatus.value === 'object' && ['error', 'denied', 'partial'].includes(dataStatus.value.kubernetesApi)) {
    return 'is-warning'
  }
  return snapshotAt.value ? 'is-success' : 'is-muted'
})

const resolveClusterId = () => {
  const id = pagePreferences.resolveCluster(clusterList.value)
  clusterTargetError.value = id ? '' : pagePreferences.notice.value
  return id
}

const resetHeaderMeta = () => {
  snapshotAt.value = ''
  dataStatus.value = undefined
}

const syncRoute = async (tab: StorageWorkbenchTab, patch: Record<string, unknown> = {}) => {
  routeSyncInProgress = true
  try {
    await router.replace({
      query: normalizeStorageWorkbenchRouteQuery(route.query as Record<string, unknown>, tab, {
        clusterId: selectedClusterId.value,
        tab,
        ...patch
      })
    })
  } finally {
    routeSyncInProgress = false
  }
}

const loadClusters = async () => {
  ready.value = false
  clusterLoading.value = true
  clusterErrorText.value = ''
  clusterTargetError.value = ''
  resetHeaderMeta()
  datasourceVisible.value = false
  try {
    clusterList.value = (await getClusterList()) || []
    selectedClusterId.value = resolveClusterId()
    if (route.query.tab !== undefined) activeTab.value = normalizeStorageWorkbenchTab(route.query.tab)
    if (activeTab.value === 'csi') {
      csiDrawerVisible.value = true
    }
    if (selectedClusterId.value && typeof route.query.namespace === 'string') {
      rememberKubernetesContext(selectedClusterId.value, route.query.namespace)
    }
  } catch (error) {
    clusterList.value = []
    selectedClusterId.value = undefined
    clusterErrorText.value =
      error instanceof Error && error.message ? error.message : '无法读取当前账号可访问的集群，请稍后重试'
  } finally {
    clusterLoading.value = false
    ready.value = true
  }
}

const handleClusterChange = async () => {
  if (!selectedClusterId.value) return
  clusterTargetError.value = ''
  ready.value = false
  resetHeaderMeta()
  const targetTab = activeTab.value === 'snapshots' || activeTab.value === 'csi' ? 'volumes' : activeTab.value
  activeTab.value = targetTab
  await syncRoute(targetTab, {
    ...preferenceQuery(targetTab),
    open: undefined,
    detailKind: undefined,
    detailNamespace: undefined,
    detailName: undefined,
    detailUID: undefined,
    detailTab: undefined,
    operationId: undefined
  })
  ready.value = true
}

const handleTabChange = async (tab: Exclude<StorageWorkbenchTab, 'csi'>) => {
  if (tab === effectiveTab.value && activeTab.value !== 'csi') return
  ready.value = false
  activeTab.value = tab
  resetHeaderMeta()
  await syncRoute(tab, {
    ...preferenceQuery(tab),
    open: undefined,
    detailKind: undefined,
    detailNamespace: undefined,
    detailName: undefined,
    detailUID: undefined,
    detailTab: undefined
  })
  ready.value = true
}

const refreshCurrentView = async () => {
  nowMs.value = Date.now()
  const target = detailTarget.value
    ? detailViewRef.value
    : effectiveTab.value === 'volumes'
      ? volumesViewRef.value
      : effectiveTab.value === 'snapshots'
        ? snapshotsViewRef.value
        : policiesViewRef.value
  if (!target?.reload) return
  refreshing.value = true
  try {
    await target.reload()
  } finally {
    refreshing.value = false
  }
}

const handleMetaUpdate = (meta: { snapshotAt?: string; dataStatus?: StorageWorkbenchDataStatus | 'ok' | 'error' }) => {
  nowMs.value = Date.now()
  snapshotAt.value = meta.snapshotAt || ''
  dataStatus.value = meta.dataStatus
}

watch(
  () => route.query.tab,
  async (value) => {
    if (!ready.value || routeSyncInProgress) return
    const mapped = normalizeStorageWorkbenchTab(value)
    if (mapped === 'csi') {
      csiDrawerVisible.value = true
      activeTab.value = 'csi'
      return
    }
    const changed = mapped !== activeTab.value
    if (changed) {
      activeTab.value = mapped
      resetHeaderMeta()
    }
    if (value !== mapped) await syncRoute(mapped)
  }
)

watch(
  () => route.query.clusterId,
  async () => {
    if (!ready.value || routeSyncInProgress) return
    const next = resolveClusterId()
    if (next === selectedClusterId.value) return
    selectedClusterId.value = next
    resetHeaderMeta()
    datasourceVisible.value = false
    await nextTick()
  }
)

const identityError = ref('')
const resolvingIdentity = ref(false)
let identityEpoch = 0
let identityController: AbortController | undefined

watch(
  () => [
    ready.value,
    selectedClusterId.value,
    route.query.open,
    route.query.detailKind,
    route.query.detailName,
    route.query.detailNamespace,
    route.query.detailUID
  ],
  async () => {
    const current = ++identityEpoch
    identityController?.abort()
    identityError.value = ''
    resolvingIdentity.value = false
    if (
      !ready.value ||
      !selectedClusterId.value ||
      route.query.open !== 'detail' ||
      route.query.detailUID ||
      !route.query.detailKind ||
      !route.query.detailName
    ) {
      return
    }
    identityController = new AbortController()
    resolvingIdentity.value = true
    try {
      const result = await resolveStorageResourceIdentity(
        selectedClusterId.value,
        String(route.query.detailKind),
        String(route.query.detailName),
        String(route.query.detailNamespace || ''),
        identityController.signal
      )
      if (current !== identityEpoch) return
      await router.replace({ query: { ...route.query, detailUID: result.ref.uid, identityNotice: 'current_resolved' } })
    } catch (e) {
      if (current === identityEpoch && !identityController.signal.aborted) identityError.value = requestError(e)
    } finally {
      if (current === identityEpoch) resolvingIdentity.value = false
    }
  }
)

let relativeClock: number | undefined
onMounted(() => {
  void loadClusters()
  relativeClock = window.setInterval(() => {
    nowMs.value = Date.now()
  }, 30_000)
})

onBeforeUnmount(() => {
  if (relativeClock !== undefined) window.clearInterval(relativeClock)
  ++capabilityEpoch
  ++identityEpoch
  snapshotProbeController?.abort()
  identityController?.abort()
})
</script>

<style scoped>
.storage-page-header {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px 16px;
  margin-bottom: 12px;
  padding: 14px 18px;
  border: 1px solid var(--storage-border);
  border-radius: var(--storage-radius);
  background: var(--storage-surface);
}

.storage-page-title {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
}

.storage-page-emblem {
  display: grid;
  place-items: center;
  flex: none;
  width: 40px;
  height: 40px;
  border: 1px solid var(--storage-gold);
  border-radius: 10px;
  background: var(--storage-ink);
  color: var(--storage-gold);
  font-size: 20px;
}

.storage-page-title-copy {
  min-width: 0;
}

.storage-page-title-copy h1 {
  margin: 0;
  color: var(--storage-text);
  font-size: 18px;
  font-weight: 600;
  line-height: 1.3;
}

.storage-page-title-copy p {
  margin: 2px 0 0;
  color: var(--storage-muted);
  font-size: 12.5px;
  line-height: 1.4;
}

.storage-page-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
  min-width: 0;
}

.cluster-select {
  width: 196px;
}

.storage-workspace {
  min-width: 0;
  background: var(--storage-surface);
  border: 1px solid var(--storage-border);
  border-radius: var(--storage-radius);
  overflow: hidden;
}

.storage-tab-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 16px;
  padding: 0 16px;
  border-bottom: 1px solid var(--storage-border);
  background: var(--storage-surface);
}

.storage-tabs {
  display: flex;
  align-items: stretch;
  gap: 4px;
  min-width: 0;
}

.storage-tab-btn {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 12px 14px;
  border: 0;
  background: transparent;
  color: var(--storage-muted);
  font: inherit;
  font-size: 14px;
  font-weight: 500;
  cursor: pointer;
  transition: color 140ms ease;
}

.storage-tab-btn:hover {
  color: var(--storage-text);
}

.storage-tab-btn.is-active {
  color: var(--storage-text);
  font-weight: 600;
}

.storage-tab-btn.is-active::after {
  content: '';
  position: absolute;
  left: 10px;
  right: 10px;
  bottom: 0;
  height: 2px;
  border-radius: 2px 2px 0 0;
  background: var(--storage-gold);
}

.storage-tab-count {
  padding: 0 6px;
  border-radius: 999px;
  background: var(--storage-soft);
  color: var(--storage-muted);
  font-style: normal;
  font-size: 11.5px;
  line-height: 18px;
  font-variant-numeric: tabular-nums;
}

.storage-tab-btn.is-active .storage-tab-count {
  background: var(--storage-gold-soft);
  color: #854d0e;
}

.storage-header-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding: 8px 0;
}

.storage-sync-time {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--storage-muted);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.workbench-content {
  min-width: 0;
}

.empty-state,
.loading-state {
  background: var(--storage-surface);
  border: 1px solid var(--storage-border);
  border-radius: var(--storage-radius);
  padding: 32px;
}

@media (max-width: 640px) {
  .storage-page-header {
    padding: 12px;
  }
  .storage-page-actions {
    width: 100%;
    justify-content: flex-start;
  }
  .cluster-select {
    width: 100%;
  }
  .storage-tab-header {
    padding: 0 10px;
  }
  .storage-tab-btn {
    padding: 10px;
    font-size: 13px;
  }
}
</style>
