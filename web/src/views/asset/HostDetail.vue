<template>
  <div class="host-workbench">
    <div v-if="baseLoading && !host" class="loading-shell">
      <el-skeleton :rows="8" animated />
    </div>

    <el-result
      v-else-if="loadError || !host"
      icon="warning"
      title="主机详情加载失败"
      :sub-title="loadError || '主机不存在或已被删除'"
    >
      <template #extra>
        <el-button @click="goBack">返回主机列表</el-button>
        <el-button type="primary" @click="loadBaseData">重新加载</el-button>
      </template>
    </el-result>

    <template v-else>
      <div class="workbench-sticky">
        <HostDetailHeader
          :host="host"
          :collecting="collecting"
          :refreshing="refreshing"
          :can-collect="canCollect"
          :can-edit="canEdit"
          :can-terminal="canTerminal"
          @back="goBack"
          @collect="collectHost"
          @edit="editHost"
          @terminal="openTerminal"
          @refresh="refreshCurrentTab"
        />

        <nav class="workbench-tabs" role="tablist" aria-label="主机详情分类">
          <button
            v-for="tab in tabs"
            :key="tab.key"
            type="button"
            role="tab"
            :aria-selected="activeTab === tab.key"
            :class="{ active: activeTab === tab.key }"
            @click="selectTab(tab.key)"
          >
            <el-icon><component :is="tab.icon" /></el-icon>
            <span>{{ tab.label }}</span>
            <span v-if="tab.badge" class="tab-badge" :class="{ 'tab-badge-alert': tab.alertBadge }">{{ tab.badge }}</span>
          </button>
        </nav>
      </div>

      <main class="workbench-content" :class="{ 'inventory-content': activeTab === 'inventory' }">
        <HostOverviewTab
          v-if="activeTab === 'overview'"
          :host="host"
          :latest-inspection="latestInspection"
          @run-inspection="openRunInspection"
          @open-inspection="openLatestInspection"
          @open-history="openInspectionHistory"
          @open-identity="selectTab('identity')"
        />

        <div v-else-if="activeTab === 'performance'" class="tab-stack">
          <section class="workbench-card">
            <div class="card-heading">
              <div><h2>实时资源快照</h2><p>核心资源与最近采集周期的辅助指标</p></div>
              <span>数据截止 {{ host.selfGateway?.lastReportAt || trend.end || host.agentLastReportAt || '-' }}</span>
            </div>
            <div class="card-body compact-body">
              <HostMetricOverviewCards :summary="host" :trend="trend" show-legend />
            </div>
          </section>

          <section class="workbench-card">
            <div class="card-heading">
              <div><h2>性能趋势</h2><p>按资源、负载、网络和磁盘维度切换查看</p></div>
            </div>
            <div class="card-body">
              <HostMetricTrendPanel
                :trend="trend"
                :loading="loading.trend"
                :range="trendRange"
                @change-range="changeTrendRange"
              />
            </div>
          </section>
        </div>

        <section v-else-if="activeTab === 'storage'" class="workbench-card">
          <div class="card-heading">
            <div><h2>磁盘与业务进程</h2><p>异常设备优先展开，关联挂载点、端口和高 IO 进程</p></div>
            <el-button size="small" :loading="loading.trend" @click="loadTrend(true)">
              <el-icon><Refresh /></el-icon>
              刷新数据
            </el-button>
          </div>
          <div class="card-body">
            <HostDiskProcessCorrelationPanel :trend="trend" :loading="loading.trend" />
          </div>
        </section>

        <div v-else-if="activeTab === 'inventory'" class="tab-stack">
          <div class="tab-intro">
            <div>
              <h2>{{ host.selfGateway ? '网关本机采集详情' : 'Agent 采集详情' }}</h2>
              <p>{{ host.selfGateway ? '网络地址、系统配置和本地磁盘' : '配置、磁盘、进程、端口和运行时数据按分类展示' }}</p>
            </div>
            <el-tag :type="lastInventoryReportAt && host.status === 1 ? 'success' : 'info'" effect="plain">
              {{ lastInventoryReportAt ? `最后上报 ${lastInventoryReportAt}` : '暂无上报' }}
            </el-tag>
          </div>
          <AgentInventoryPanel
            :inventory="inventory"
            :loading="loading.inventory"
            fit-table-to-viewport
            @quick-create-process-alert="openProcessAlert"
            @quick-create-port-alert="openPortAlert"
          />
        </div>

        <HostMonitoringCapabilityPanel
          v-else-if="activeTab === 'capability'"
          ref="capabilityPanelRef"
          :capability="capability"
          :loading="loading.capability"
          :host="host"
          :collecting="collecting"
          :can-collect="canCollect"
          :can-edit="canEdit"
          @open-wizard="openMonitoringWizard"
          @collect="collectHost"
          @run-inspection="openRunInspection"
          @refresh="refreshCurrentTab"
          @guard-summary-change="handleGuardSummaryChange"
        />

        <HostIdentityTab
          v-else
          :host="host"
          :events="identityEvents"
          :loading="loading.identity"
          :detecting="identityDetecting"
          :can-detect="canCollect"
          :can-edit="canEdit"
          @detect="detectIdentity"
          @confirm="identityDialogVisible = true"
          @restore="restoreAutomaticIdentity"
        />
      </main>
    </template>

    <HostMonitoringEnablementWizard
      v-if="host"
      v-model:visible="monitoringWizardVisible"
      :host-id="host.id"
      :host-name="host.name"
      :host-ip="host.ip || host.primaryPrivateIp"
      :initial-tab="wizardInitialTab"
      :initial-guard-kind="wizardInitialGuardKind"
      :recommendations="recommendations"
      :inventory="inventory"
      :loading="loading.recommendations"
      @created="handleMonitoringRulesCreated"
    />

    <ProcessAlertRuleQuickCreateDialog
      v-if="host"
      v-model:visible="processAlertVisible"
      :host="alertDialogHost"
      :process="selectedProcess"
      :loading="loading.inventory"
      @created="handleAlertRulesCreated"
    />

    <PortAlertRuleQuickCreateDialog
      v-if="host"
      v-model:visible="portAlertVisible"
      :host="alertDialogHost"
      :port="selectedPort"
      :loading="loading.inventory"
      @created="handleAlertRulesCreated"
    />

    <RunInspectionDialog
      v-if="host"
      v-model="runInspectionVisible"
      :host="host"
      @created="handleInspectionCreated"
    />

    <ReportDetailDrawer
      v-model="inspectionDetailVisible"
      :report-id="inspectionReportId"
    />

    <el-dialog v-model="identityDialogVisible" title="人工确认机器形态" width="460px" append-to-body>
      <el-alert
        title="人工确认后会锁定当前判定；后续自动识别结果仅留档，不会覆盖。"
        type="warning"
        :closable="false"
        show-icon
      />
      <el-form class="identity-form" label-width="90px">
        <el-form-item label="机器形态">
          <el-radio-group v-model="identityForm.machineType">
            <el-radio value="physical">物理机</el-radio>
            <el-radio value="virtual">虚拟机</el-radio>
          </el-radio-group>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="identityDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="identitySubmitting" @click="submitIdentityLock">确认并锁定</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  Coin,
  Collection,
  Connection,
  DataBoard,
  DataLine,
  Monitor,
  Refresh,
  Tickets
} from '@element-plus/icons-vue'
import HostDetailHeader from './components/HostDetailHeader.vue'
import HostOverviewTab from './components/HostOverviewTab.vue'
import HostIdentityTab from './components/HostIdentityTab.vue'
import HostMetricOverviewCards from './components/HostMetricOverviewCards.vue'
import HostMetricTrendPanel from './components/HostMetricTrendPanel.vue'
import HostDiskProcessCorrelationPanel from './components/HostDiskProcessCorrelationPanel.vue'
import HostMonitoringCapabilityPanel from './components/HostMonitoringCapabilityPanel.vue'
import HostMonitoringEnablementWizard, { type WizardTabMode } from './components/HostMonitoringEnablementWizard.vue'
import { computeWorkbenchTabBadge } from './components/hostMonitoringWorkbench'
import AgentInventoryPanel from './components/AgentInventoryPanel.vue'
import ProcessAlertRuleQuickCreateDialog from './components/ProcessAlertRuleQuickCreateDialog.vue'
import type { ProcessAlertRow } from './components/processAlertRuleQuickCreate'
import PortAlertRuleQuickCreateDialog from './components/PortAlertRuleQuickCreateDialog.vue'
import type { PortAlertRow } from './components/portAlertRuleQuickCreate'
import RunInspectionDialog from './host-inspection/RunInspectionDialog.vue'
import ReportDetailDrawer from './host-inspection/ReportDetailDrawer.vue'
import {
  collectHostInfo,
  detectHostMachineIdentity,
  getHost,
  getHostMachineIdentityEvents,
  getHostMetricTrend,
  getHostMonitoringCapabilities,
  getHostMonitoringRecommendations,
  setHostMachineIdentity,
  type HostMachineIdentityEvent,
  type HostMonitoringCapability,
  type HostMonitoringRecommendation
} from '@/api/host'
import { getAgentInventory } from '@/api/agent'
import { getHostInspectionReports } from '@/api/hostInspection'
import { getUserHostPermissions } from '@/api/assetPermission'
import { PERMISSION, hasPermission } from '@/utils/permission'

type DetailTabKey = 'overview' | 'performance' | 'storage' | 'inventory' | 'capability' | 'identity'
type TrendRange = '1h' | '24h' | '7d' | '15d' | '30d'

const route = useRoute()
const router = useRouter()

const validTabs: DetailTabKey[] = ['overview', 'performance', 'storage', 'inventory', 'capability', 'identity']
const normalizeTab = (value: unknown): DetailTabKey => validTabs.includes(value as DetailTabKey) ? value as DetailTabKey : 'overview'

const activeTab = ref<DetailTabKey>(normalizeTab(route.query.tab))
const host = ref<any>(null)
const lastInventoryReportAt = computed(() => host.value?.selfGateway?.lastReportAt || host.value?.agentLastReportAt)
const latestInspection = ref<any>(null)
const permissions = ref(0)
const baseLoading = ref(false)
const loadError = ref('')
const collecting = ref(false)
const refreshing = ref(false)

const trendRange = ref<TrendRange>('1h')
const trend = ref<any>(createEmptyTrend())
const inventory = ref<any>(createEmptyInventory())
const capability = ref<HostMonitoringCapability | null>(null)
const recommendations = ref<HostMonitoringRecommendation[]>([])
const identityEvents = ref<HostMachineIdentityEvent[]>([])

const loaded = reactive({ trend: false, inventory: false, capability: false, recommendations: false, identity: false })
const loading = reactive({ trend: false, inventory: false, capability: false, recommendations: false, identity: false })

const monitoringWizardVisible = ref(false)
const wizardInitialTab = ref<WizardTabMode>('recommendations')
const wizardInitialGuardKind = ref<'port' | 'process'>('port')
const capabilityPanelRef = ref<InstanceType<typeof HostMonitoringCapabilityPanel> | null>(null)
const guardSummary = reactive({
  firingIncidentCount: 0,
  activeRuleCount: 0,
  logSourceCount: 0
})
const processAlertVisible = ref(false)
const portAlertVisible = ref(false)
const selectedProcess = ref<ProcessAlertRow | null>(null)
const selectedPort = ref<PortAlertRow | null>(null)
const runInspectionVisible = ref(false)
const inspectionDetailVisible = ref(false)
const inspectionReportId = ref(0)

const identityDialogVisible = ref(false)
const identitySubmitting = ref(false)
const identityDetecting = ref(false)
const identityForm = reactive<{ machineType: 'physical' | 'virtual' }>({ machineType: 'physical' })

let baseRequestSerial = 0

const hostId = computed(() => Number(route.params.id || 0))
const canCollect = computed(() => hasPermission(permissions.value, PERMISSION.COLLECT))
const canEdit = computed(() => hasPermission(permissions.value, PERMISSION.EDIT))
const canTerminal = computed(() => {
  const supportsSSH = host.value?.sshAccessEnabled ?? (host.value?.osType !== 'windows' || host.value?.managementMode === 'ssh')
  return supportsSSH && hasPermission(permissions.value, PERMISSION.TERMINAL)
})

const capabilityBadge = computed(() =>
  loaded.capability || guardSummary.firingIncidentCount > 0
    ? computeWorkbenchTabBadge(capability.value, guardSummary.firingIncidentCount)
    : ''
)
const inventoryCount = computed(() => {
  const data = inventory.value
  return (data.disks?.length || 0) + (data.topProcesses?.length || 0) + (data.listeningPorts?.length || 0)
})

const tabs = computed(() => [
  { key: 'overview' as const, label: '总览', icon: DataBoard, badge: '', alertBadge: false },
  { key: 'performance' as const, label: '性能趋势', icon: DataLine, badge: '', alertBadge: false },
  { key: 'storage' as const, label: '磁盘与进程', icon: Coin, badge: '', alertBadge: false },
  { key: 'inventory' as const, label: '资产清单', icon: Collection, badge: loaded.inventory && inventoryCount.value ? String(inventoryCount.value) : '', alertBadge: false },
  { key: 'capability' as const, label: '监控与守护', icon: Connection, badge: capabilityBadge.value, alertBadge: Boolean(capabilityBadge.value) },
  { key: 'identity' as const, label: '识别记录', icon: Tickets, badge: loaded.identity && identityEvents.value.length ? String(identityEvents.value.length) : '', alertBadge: false }
])

const alertDialogHost = computed(() => ({
  id: host.value?.id,
  name: host.value?.name,
  ip: host.value?.ip,
  primaryPrivateIp: host.value?.primaryPrivateIp,
  primaryPublicIp: host.value?.primaryPublicIp
}))

function createEmptyTrend() {
  return {
    hostId: 0,
    range: '1h' as TrendRange,
    stepSeconds: 0,
    start: '',
    end: '',
    points: [],
    diskPressureDevices: [],
    diskProcessCorrelations: []
  }
}

function createEmptyInventory() {
  return {
    hostId: 0,
    privateIps: [],
    publicIps: [],
    publicIpHistory: [],
    disks: [],
    topProcesses: [],
    topIoProcesses: [],
    listeningPorts: [],
    watchResults: [],
    configSummary: {},
    collectedAt: ''
  }
}

const resetTabData = () => {
  Object.assign(loaded, { trend: false, inventory: false, capability: false, recommendations: false, identity: false })
  Object.assign(loading, { trend: false, inventory: false, capability: false, recommendations: false, identity: false })
  trendRange.value = '1h'
  trend.value = createEmptyTrend()
  inventory.value = createEmptyInventory()
  capability.value = null
  recommendations.value = []
  identityEvents.value = []
  Object.assign(guardSummary, { firingIncidentCount: 0, activeRuleCount: 0, logSourceCount: 0 })
}

const loadLatestInspection = async (id: number) => {
  try {
    const response: any = await getHostInspectionReports({ page: 1, pageSize: 1, hostId: id })
    if (hostId.value === id) latestInspection.value = (response.list || [])[0] || null
  } catch {
    if (hostId.value === id) latestInspection.value = null
  }
}

const loadPermission = async (id: number) => {
  try {
    const response: any = await getUserHostPermissions(id)
    if (hostId.value === id) permissions.value = Number(response?.permissions || 0)
  } catch {
    if (hostId.value === id) permissions.value = 0
  }
}

const loadBaseData = async () => {
  const id = hostId.value
  const requestSerial = ++baseRequestSerial
  if (!Number.isInteger(id) || id <= 0) {
    host.value = null
    loadError.value = '主机 ID 无效'
    return
  }

  baseLoading.value = true
  loadError.value = ''
  host.value = null
  latestInspection.value = null
  permissions.value = 0
  resetTabData()

  try {
    const [hostResult] = await Promise.all([
      getHost(id),
      loadLatestInspection(id),
      loadPermission(id)
    ])
    if (requestSerial !== baseRequestSerial || hostId.value !== id) return
    host.value = hostResult
    await ensureTabData(activeTab.value)
  } catch (error: any) {
    if (requestSerial === baseRequestSerial) {
      loadError.value = error.message || '无法获取主机详情'
      host.value = null
    }
  } finally {
    if (requestSerial === baseRequestSerial) baseLoading.value = false
  }
}

const loadTrend = async (force = false) => {
  const id = hostId.value
  if ((!force && loaded.trend) || loading.trend || !id) return
  loading.trend = true
  try {
    const data: any = await getHostMetricTrend(id, { range: trendRange.value })
    if (hostId.value !== id) return
    trend.value = {
      ...createEmptyTrend(),
      ...data,
      hostId: data.hostId || id,
      range: data.range || trendRange.value,
      points: data.points || [],
      diskPressureDevices: data.diskPressureDevices || [],
      diskProcessCorrelations: data.diskProcessCorrelations || []
    }
    loaded.trend = true
  } catch (error: any) {
    if (hostId.value === id) {
      trend.value = createEmptyTrend()
      ElMessage.warning(error.message || '获取主机趋势失败')
    }
  } finally {
    if (hostId.value === id) loading.trend = false
  }
}

const loadInventory = async (force = false) => {
  const id = hostId.value
  if ((!force && loaded.inventory) || loading.inventory || !id) return
  loading.inventory = true
  try {
    const data: any = await getAgentInventory(id)
    if (hostId.value !== id) return
    inventory.value = {
      ...createEmptyInventory(),
      ...data,
      hostId: data.hostId || id,
      privateIps: data.privateIps || [],
      publicIps: data.publicIps || [],
      publicIpHistory: data.publicIpHistory || [],
      disks: data.disks || [],
      topProcesses: data.topProcesses || [],
      topIoProcesses: data.topIoProcesses || [],
      listeningPorts: data.listeningPorts || [],
      watchResults: data.watchResults || [],
      configSummary: data.configSummary || {}
    }
    loaded.inventory = true
  } catch (error: any) {
    if (hostId.value === id) {
      inventory.value = createEmptyInventory()
      ElMessage.warning(error.message || '获取 Agent 采集详情失败')
    }
  } finally {
    if (hostId.value === id) loading.inventory = false
  }
}

const loadCapability = async (force = false) => {
  const id = hostId.value
  if ((!force && loaded.capability) || loading.capability || !id) return
  loading.capability = true
  try {
    const data = await getHostMonitoringCapabilities(id)
    if (hostId.value !== id) return
    capability.value = data
    loaded.capability = true
  } catch (error: any) {
    if (hostId.value === id) {
      capability.value = null
      ElMessage.warning(error.message || '获取监控能力自检失败')
    }
  } finally {
    if (hostId.value === id) loading.capability = false
  }
}

const loadRecommendations = async (force = false) => {
  const id = hostId.value
  if ((!force && loaded.recommendations) || loading.recommendations || !id) return
  loading.recommendations = true
  try {
    const data = await getHostMonitoringRecommendations(id)
    if (hostId.value !== id) return
    recommendations.value = data || []
    loaded.recommendations = true
  } catch (error: any) {
    if (hostId.value === id) {
      recommendations.value = []
      ElMessage.warning(error.message || '获取监控启用建议失败')
    }
  } finally {
    if (hostId.value === id) loading.recommendations = false
  }
}

const loadIdentityEvents = async (force = false) => {
  const id = hostId.value
  if ((!force && loaded.identity) || loading.identity || !id) return
  loading.identity = true
  try {
    const data = await getHostMachineIdentityEvents(id, 50)
    if (hostId.value !== id) return
    identityEvents.value = data.list || []
    loaded.identity = true
  } catch (error: any) {
    if (hostId.value === id) {
      identityEvents.value = []
      ElMessage.warning(error.message || '获取识别记录失败')
    }
  } finally {
    if (hostId.value === id) loading.identity = false
  }
}

const ensureTabData = async (tab: DetailTabKey, force = false) => {
  if (tab === 'performance' || tab === 'storage') await loadTrend(force)
  else if (tab === 'inventory') await loadInventory(force)
  else if (tab === 'capability') await loadCapability(force)
  else if (tab === 'identity') await loadIdentityEvents(force)
}

const selectTab = async (tab: DetailTabKey) => {
  activeTab.value = tab
  const query = { ...route.query }
  if (tab === 'overview') delete query.tab
  else query.tab = tab
  await router.replace({ name: 'AssetHostDetail', params: { id: hostId.value }, query })
  await ensureTabData(tab)
  document.querySelector('.host-workbench')?.scrollIntoView({ block: 'start' })
}

const refreshBaseSnapshot = async () => {
  const id = hostId.value
  const [hostData] = await Promise.all([getHost(id), loadLatestInspection(id), loadPermission(id)])
  if (hostId.value === id) host.value = hostData
}

const refreshCurrentTab = async () => {
  refreshing.value = true
  try {
    await refreshBaseSnapshot()
    await ensureTabData(activeTab.value, true)
    ElMessage.success('当前页面已刷新')
  } catch (error: any) {
    ElMessage.error(error.message || '刷新失败')
  } finally {
    refreshing.value = false
  }
}

const collectHost = async () => {
  if (!host.value?.id) return
  collecting.value = true
  try {
    await collectHostInfo(host.value.id)
    resetTabData()
    await refreshBaseSnapshot()
    await ensureTabData(activeTab.value, true)
    ElMessage.success('采集成功')
  } catch (error: any) {
    ElMessage.error(error.message || '采集失败')
  } finally {
    collecting.value = false
  }
}

const changeTrendRange = async (range: TrendRange) => {
  trendRange.value = range
  loaded.trend = false
  await loadTrend(true)
}

const goBack = () => router.push('/asset/hosts')
const editHost = () => router.push({ path: '/asset/hosts', query: { editHostId: hostId.value } })

const openTerminal = () => {
  if (!host.value) return
  const pendingHosts = JSON.parse(sessionStorage.getItem('dblClickHosts') || '[]')
  pendingHosts.push(host.value)
  sessionStorage.setItem('dblClickHosts', JSON.stringify(pendingHosts))
  window.open(`${window.location.origin}/terminal`, '_blank')
}

const openRunInspection = () => { runInspectionVisible.value = true }
const openLatestInspection = () => {
  if (!latestInspection.value?.id) {
    ElMessage.info('暂无巡检报告')
    return
  }
  inspectionReportId.value = latestInspection.value.id
  inspectionDetailVisible.value = true
}
const openInspectionHistory = () => router.push({ path: '/asset/host-inspections', query: { hostId: hostId.value } })
const handleInspectionCreated = async (report: any) => {
  await loadLatestInspection(hostId.value)
  if (report?.reportId) {
    inspectionReportId.value = report.reportId
    inspectionDetailVisible.value = true
  }
}

const handleGuardSummaryChange = (summary: {
  firingIncidentCount: number
  activeRuleCount: number
  logSourceCount: number
}) => {
  Object.assign(guardSummary, summary)
}

const openMonitoringWizard = async (
  tab: WizardTabMode = 'recommendations',
  guardKind: 'port' | 'process' = 'port'
) => {
  wizardInitialTab.value = tab
  wizardInitialGuardKind.value = guardKind
  monitoringWizardVisible.value = true
  const tasks: Promise<any>[] = [loadRecommendations()]
  if (tab === 'process_port') {
    tasks.push(loadInventory())
  }
  await Promise.all(tasks)
}
const handleMonitoringRulesCreated = async () => {
  loaded.capability = false
  loaded.recommendations = false
  await Promise.all([
    loadCapability(true),
    loadRecommendations(true),
    capabilityPanelRef.value?.refreshGuards()
  ])
}

const openProcessAlert = (row: ProcessAlertRow) => {
  selectedProcess.value = row
  processAlertVisible.value = true
}
const openPortAlert = (row: PortAlertRow) => {
  selectedPort.value = row
  portAlertVisible.value = true
}
const handleAlertRulesCreated = async () => {
  loaded.inventory = false
  loaded.capability = false
  loaded.recommendations = false
  await Promise.all([
    loadInventory(true),
    loadCapability(true),
    loadRecommendations(true),
    capabilityPanelRef.value?.refreshGuards()
  ])
}

const refreshIdentity = async () => {
  const id = hostId.value
  const data = await getHost(id)
  if (hostId.value === id) host.value = data
  loaded.identity = false
  await loadIdentityEvents(true)
}

const detectIdentity = async () => {
  if (!host.value?.id) return
  identityDetecting.value = true
  try {
    const result: any = await detectHostMachineIdentity(host.value.id)
    if (result.conflict) ElMessage.warning(result.conflictMessage || '识别完成，但证据与当前判定冲突')
    else if (result.machineType === 'unknown') ElMessage.info('暂未获得足够识别证据')
    else ElMessage.success(`识别结果：${result.machineTypeText}（${result.confidence}%）`)
    await refreshIdentity()
  } catch (error: any) {
    ElMessage.error(error.message || '机器形态识别失败')
  } finally {
    identityDetecting.value = false
  }
}

watch(identityDialogVisible, visible => {
  if (visible) identityForm.machineType = host.value?.machineType === 'virtual' ? 'virtual' : 'physical'
})

const submitIdentityLock = async () => {
  if (!host.value?.id) return
  identitySubmitting.value = true
  try {
    await setHostMachineIdentity(host.value.id, { locked: true, machineType: identityForm.machineType })
    identityDialogVisible.value = false
    ElMessage.success('人工判定已确认并锁定')
    await refreshIdentity()
  } catch (error: any) {
    ElMessage.error(error.message || '保存人工判定失败')
  } finally {
    identitySubmitting.value = false
  }
}

const restoreAutomaticIdentity = async () => {
  if (!host.value?.id) return
  try {
    await ElMessageBox.confirm('恢复后会重新采用当前最可信的自动识别证据，是否继续？', '恢复自动识别', {
      type: 'warning',
      confirmButtonText: '恢复并重新识别',
      cancelButtonText: '取消'
    })
    identityDetecting.value = true
    await setHostMachineIdentity(host.value.id, { locked: false })
    ElMessage.success('已恢复自动识别')
    await refreshIdentity()
  } catch (error: any) {
    if (error !== 'cancel' && error !== 'close') ElMessage.error(error.message || '恢复自动识别失败')
  } finally {
    identityDetecting.value = false
  }
}

watch(
  () => route.params.id,
  () => { loadBaseData() },
  { immediate: true }
)

watch(
  () => route.query.tab,
  value => {
    const nextTab = normalizeTab(value)
    if (nextTab !== activeTab.value) activeTab.value = nextTab
    if (host.value) ensureTabData(nextTab)
  }
)
</script>

<style scoped>
.host-workbench {
  width: 100%;
  min-height: 100%;
  color: #0f172a;
}

.loading-shell {
  min-height: 620px;
  padding: 24px;
  border: 1px solid #e5e7eb;
  border-radius: 12px;
  background: #fff;
}

.workbench-sticky {
  position: sticky;
  top: -1px;
  z-index: 20;
  border-radius: 12px 12px 0 0;
  box-shadow: 0 5px 18px rgba(15, 23, 42, 0.06);
}

/* Cover the scrollable padding above and beside the sticky header. */
.workbench-sticky::before {
  content: '';
  position: absolute;
  inset: calc(-1 * var(--layout-content-padding)) calc(-1 * var(--layout-content-padding)) 0;
  z-index: -1;
  background: var(--layout-content-background);
}

.workbench-tabs {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: 3px;
  min-height: 48px;
  padding: 6px 12px;
  overflow-x: auto;
  border: 1px solid #e5e7eb;
  border-top: 0;
  background: #fff;
}

.workbench-tabs button {
  appearance: none;
  display: inline-flex;
  min-height: 34px;
  flex: 0 0 auto;
  align-items: center;
  gap: 7px;
  padding: 6px 12px;
  border: 1px solid transparent;
  border-radius: 7px;
  color: #64748b;
  background: transparent;
  font: inherit;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
}

.workbench-tabs button:hover {
  color: #1d4ed8;
  background: #f8fafc;
}

.workbench-tabs button.active {
  border-color: #bfdbfe;
  color: #1d4ed8;
  background: #eff6ff;
}

.tab-badge {
  display: inline-flex;
  min-width: 19px;
  height: 19px;
  align-items: center;
  justify-content: center;
  padding: 0 5px;
  border-radius: 999px;
  color: #64748b;
  background: #e2e8f0;
  font-size: 10px;
}

.active .tab-badge {
  color: #1d4ed8;
  background: #dbeafe;
}

.tab-badge-alert,
.active .tab-badge-alert {
  color: #b91c1c;
  background: #fee2e2;
  font-weight: 700;
}

.workbench-content {
  min-height: 560px;
  padding: 16px;
  border: 1px solid #e5e7eb;
  border-top: 0;
  border-radius: 0 0 12px 12px;
  background: #f8fafc;
}

.inventory-content {
  min-height: 0;
}

.tab-stack {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.workbench-card,
.tab-intro {
  border: 1px solid #e5e7eb;
  border-radius: 10px;
  background: #fff;
}

.card-heading,
.tab-intro {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
}

.card-heading {
  min-height: 64px;
  padding: 12px 16px;
  border-bottom: 1px solid #eef2f7;
}

.tab-intro {
  padding: 14px 16px;
}

.card-heading h2,
.tab-intro h2 {
  margin: 0;
  color: #0f172a;
  font-size: 15px;
}

.card-heading p,
.tab-intro p {
  margin: 3px 0 0;
  color: #94a3b8;
  font-size: 11px;
}

.card-heading > span {
  flex: 0 0 auto;
  color: #94a3b8;
  font-size: 11px;
}

.card-body {
  padding: 16px;
}

.compact-body {
  padding-bottom: 14px;
}

.identity-form {
  margin-top: 20px;
}

@media (max-width: 900px) {
  .workbench-sticky {
    position: static;
  }

  .workbench-sticky::before {
    content: none;
  }

  .workbench-content {
    padding: 12px;
  }

  .card-heading,
  .tab-intro {
    align-items: flex-start;
    flex-direction: column;
  }
}
</style>
