<template>
  <main class="traffic-workbench" aria-labelledby="traffic-workbench-title">
    <header class="page-header">
      <div class="header-copy">
        <router-link class="back-link" :to="networkLocation"><span aria-hidden="true">←</span> 返回网络管理</router-link>
        <div class="title-group">
          <div class="title-icon" aria-hidden="true"><el-icon><Connection /></el-icon></div>
          <div>
            <div class="title-line">
              <h1 id="traffic-workbench-title">入口流量治理</h1>
              <span class="readonly-badge">只读快照</span>
            </div>
            <p>查看入口控制器、路由资源、诊断风险与拓扑关系。</p>
          </div>
        </div>
      </div>

      <div class="header-actions">
        <el-select
          :model-value="selectedClusterId"
          class="cluster-select"
          :loading="clustersLoading"
          :disabled="clustersLoading || clusters.length === 0"
          placeholder="选择集群"
          aria-label="选择流量治理集群"
          @change="selectCluster"
        >
          <el-option
            v-for="cluster in clusters"
            :key="cluster.id"
            :label="cluster.alias || cluster.name"
            :value="cluster.id"
          />
        </el-select>
        <el-button
          class="black-button"
          :loading="snapshotLoading || topologyLoading"
          :disabled="!selectedClusterId"
          aria-label="刷新已有流量治理快照"
          @click="refresh"
        >
          <el-icon><Refresh /></el-icon> 刷新快照
        </el-button>
      </div>
    </header>

    <section v-if="isLegacyMigration" class="migration-notice" role="status">
      <strong>旧 Traffic Gateway 入口已迁移</strong>
      <span>原链接中的集群和查看范围已经保留。</span>
    </section>

    <section class="safety-notice" aria-label="只读边界">
      <div>
        <strong>仅查看服务端已有观测快照</strong>
        <p>刷新不会发起扫描、自动修复或 Controller 生命周期操作，也不会修改任何 Kubernetes 资源。</p>
      </div>
      <span>扫描时间：{{ snapshotTime }}</span>
    </section>

    <section v-if="clusterError" class="error-notice" role="alert">
      <strong>无法读取可访问集群</strong><span>{{ clusterError }}</span>
      <el-button link @click="loadClusters">重试</el-button>
    </section>

    <template v-else-if="selectedClusterId">
      <section v-if="snapshotError" class="error-notice" role="alert">
        <strong>流量治理快照读取失败</strong><span>{{ snapshotError }}</span>
        <el-button link @click="refresh">重试</el-button>
      </section>

      <section v-if="overview" class="summary-strip" aria-label="流量治理摘要">
        <div v-for="item in summaryItems" :key="item.key">
          <span>{{ item.label }}</span><strong>{{ item.value }}</strong>
        </div>
      </section>

      <nav class="section-nav" aria-label="流量治理视图">
        <button
          v-for="item in sections"
          :key="item.value"
          type="button"
          :class="{ active: currentSection === item.value }"
          :aria-current="currentSection === item.value ? 'page' : undefined"
          @click="goToSection(item.value)"
        >{{ item.label }}</button>
      </nav>

      <section v-if="snapshotLoading && !overview" class="surface empty-state" aria-busy="true">
        正在读取已有流量快照…
      </section>

      <section v-else-if="snapshotMissing && !overview" class="surface empty-state" role="status">
        <strong>暂无可读取的流量治理快照</strong>
        <span>当前没有观测结果可供展示，数据可用后可刷新查看。</span>
      </section>

      <template v-else-if="overview">
        <section v-if="overview.permissionWarnings?.length" class="permission-notice" role="status">
          <strong>部分资源不可见</strong>
          <ul><li v-for="warning in overview.permissionWarnings" :key="`${warning.resource}:${warning.message}`">{{ warning.resource }}：{{ warning.message }}</li></ul>
        </section>

        <section v-if="currentSection === 'overview'" class="surface overview-surface">
          <header class="section-header">
            <div><h2>治理概览</h2><p>基于最近一次成功或部分成功的观测快照。</p></div>
            <span :class="`tone-${riskTone(overview.status)}`">{{ riskLabel(overview.status) }}</span>
          </header>
          <div class="overview-grid">
            <article>
              <span>Gateway API</span>
              <strong>{{ overview.gatewayApiAvailable ? '已发现' : '未发现' }}</strong>
              <p>{{ overview.gatewayApiDiscovery?.message || `首选版本 ${overview.gatewayApiDiscovery?.preferredVersion || '待确认'}` }}</p>
            </article>
            <article>
              <span>最近扫描</span>
              <strong>{{ overview.lastScan?.partial ? '部分完成' : scanStatusLabel }}</strong>
              <p>{{ overview.lastScan?.durationMs || 0 }} ms · {{ formatDate(overview.lastScan?.finishedAt) }}</p>
            </article>
            <article>
              <span>日志关联</span>
              <strong>{{ overview.observability?.logsEnabled ? '已启用' : '未启用' }}</strong>
              <p>{{ overview.observability?.message || `匹配状态 ${overview.observability?.matchStatus || '待确认'}` }}</p>
            </article>
          </div>
          <div v-if="overview.gatewayRecommendation" class="recommendation">
            <strong>{{ overview.gatewayRecommendation.title || '入口建议' }}</strong>
            <p>{{ overview.gatewayRecommendation.message || '暂无附加说明。' }}</p>
            <ul v-if="overview.gatewayRecommendation.reasons?.length">
              <li v-for="reason in overview.gatewayRecommendation.reasons" :key="reason">{{ reason }}</li>
            </ul>
          </div>
          <div class="risk-list">
            <div v-for="item in riskEntries" :key="item.key">
              <span :class="`risk-dot tone-${riskTone(item.key)}`" aria-hidden="true" />
              <span>{{ riskLabel(item.key) }}</span>
              <strong>{{ item.value }}</strong>
            </div>
            <p v-if="!riskEntries.length">当前快照没有风险分类数据。</p>
          </div>
        </section>

        <section v-else-if="currentSection === 'controllers'" class="surface">
          <header class="section-header"><div><h2>入口控制器</h2><p>只展示识别结果和健康摘要。</p></div><span>{{ controllers.length }} 项</span></header>
          <ul v-if="controllers.length" class="resource-list">
            <li v-for="controller in controllers" :key="`${controller.namespace}:${controller.name}:${controller.type}`">
              <div class="resource-name"><strong>{{ controller.name || controller.controllerName || controller.type }}</strong><span>{{ controller.namespace || '集群级' }} · {{ controller.type }}</span></div>
              <span>{{ controller.version || '版本待确认' }}</span>
              <span>{{ controller.ingressCount || 0 }} Ingress / {{ controller.gatewayCount || 0 }} Gateway</span>
              <span class="state-label" :class="`tone-${riskTone(controller.riskLevel || controller.health)}`">{{ riskLabel(controller.riskLevel || controller.health) }}</span>
            </li>
          </ul>
          <div v-else class="empty-state">当前快照未识别到入口控制器。</div>
        </section>

        <section v-else-if="currentSection === 'ingresses'" class="surface">
          <header class="section-header"><div><h2>Ingress 路由</h2><p>核对 Host、TLS、后端健康和兼容性。</p></div><span>{{ ingresses.length }} 项</span></header>
          <ul v-if="ingresses.length" class="resource-list">
            <li v-for="ingress in ingresses" :key="`${ingress.namespace}:${ingress.name}`">
              <div class="resource-name"><strong>{{ ingress.name }}</strong><span>{{ ingress.namespace }} · {{ ingress.ingressClass || '未指定 IngressClass' }}</span></div>
              <span>{{ ingress.hosts?.join(', ') || '未声明 Host' }}</span>
              <span>TLS {{ ingress.tls?.length || 0 }} · 后端 {{ ingress.paths?.length || 0 }}</span>
              <span class="state-label" :class="`tone-${riskTone(ingress.riskLevel || ingress.health)}`">{{ riskLabel(ingress.riskLevel || ingress.health) }}</span>
            </li>
          </ul>
          <div v-else class="empty-state">当前快照没有 Ingress。</div>
        </section>

        <section v-else-if="currentSection === 'gateway-api'" class="surface">
          <header class="section-header"><div><h2>Gateway API</h2><p>展示 GatewayClass、Gateway、HTTPRoute 等已发现资源。</p></div><span>{{ gatewayResources.length }} 项</span></header>
          <ul v-if="gatewayResources.length" class="resource-list">
            <li v-for="resource in gatewayResources" :key="`${resource.kind}:${resource.namespace}:${resource.name}`">
              <div class="resource-name"><strong>{{ resource.name }}</strong><span>{{ resource.kind }} · {{ resource.namespace || '集群级' }}</span></div>
              <span>{{ resource.apiVersion }}</span>
              <span>{{ resource.hosts?.join(', ') || resource.addresses?.join(', ') || '未提供地址' }}</span>
              <span class="state-label" :class="`tone-${riskTone(resource.riskLevel || resource.health)}`">{{ riskLabel(resource.riskLevel || resource.health) }}</span>
            </li>
          </ul>
          <div v-else class="empty-state">当前快照没有 Gateway API 资源。</div>
        </section>

        <section v-else-if="currentSection === 'diagnostics'" class="surface">
          <header class="section-header"><div><h2>风险诊断</h2><p>这里只读展示诊断，不提供确认、忽略或自动修复操作。</p></div><span>{{ diagnostics.length }} 项</span></header>
          <ul v-if="diagnostics.length" class="diagnostic-list">
            <li v-for="item in diagnostics" :key="item.id || item.fingerprint">
              <span class="severity" :class="`tone-${riskTone(item.severity)}`">{{ riskLabel(item.severity) }}</span>
              <div><strong>{{ item.title }}</strong><p>{{ item.message }}</p><small>{{ item.recommendation }}</small></div>
            </li>
          </ul>
          <div v-else class="empty-state">当前快照没有诊断项。</div>
        </section>

        <section v-else class="surface topology-surface">
          <header class="section-header"><div><h2>入口拓扑</h2><p>按已有快照展示资源节点和关联边。</p></div><span>{{ topologyStats.nodes }} 节点 / {{ topologyStats.edges }} 连线</span></header>
          <div v-if="topologyError" class="inline-error" role="alert">{{ topologyError }}</div>
          <div v-else-if="topologyLoading" class="empty-state" aria-busy="true">正在读取拓扑快照…</div>
          <template v-else-if="topology">
            <ul v-if="topology.degradedPermissions?.length" class="topology-warning">
              <li v-for="warning in topology.degradedPermissions" :key="`${warning.resource}:${warning.message}`">{{ warning.resource }}：{{ warning.message }}</li>
            </ul>
            <div class="topology-columns">
              <div>
                <h3>节点</h3>
                <ul class="topology-list">
                  <li v-for="node in topology.nodes" :key="node.id"><strong>{{ node.title || node.name }}</strong><span>{{ node.kind }} · {{ node.namespace || '集群级' }}</span></li>
                </ul>
              </div>
              <div>
                <h3>关联</h3>
                <ul class="topology-list">
                  <li v-for="(edge, index) in topology.edges" :key="`${edge.source}:${edge.target}:${index}`"><strong>{{ edge.source }} → {{ edge.target }}</strong><span>{{ edge.label || edge.type }}</span></li>
                </ul>
              </div>
            </div>
          </template>
          <div v-else class="empty-state">当前快照没有拓扑数据。</div>
        </section>
      </template>
    </template>

    <section v-else-if="!clustersLoading" class="surface empty-state">当前没有可访问的 Kubernetes 集群。</section>
    <section v-else class="surface empty-state" aria-busy="true">正在读取集群列表…</section>
  </main>
</template>

<script setup lang="ts">
import { preferenceField, useKubernetesPreferences } from '../composables/useKubernetesPreferences'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import { Connection, Refresh } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import {
  getClusterList,
  getTrafficGatewayOverview,
  getTrafficGatewayTopology,
  type Cluster,
  type TrafficGatewayOverview,
  type TrafficGatewayTopologyResponse
} from '@/api/kubernetes'
import {
  buildNetworkClusterQuery,
  isCanonicalNetworkClusterQuery,
  resolveNetworkClusterId
} from './networkRouteState'
import {
  TRAFFIC_GOVERNANCE_SECTIONS,
  filterTrafficControllersForRoute,
  filterTrafficDiagnosticsForRoute,
  filterTrafficGatewayResourcesForRoute,
  filterTrafficIngressesForRoute,
  isCanonicalTrafficSection,
  parseTrafficGovernanceSection,
  sanitizeTrafficGovernanceQuery,
  topologySummary,
  trafficTopologyFocus,
  trafficRiskLabel,
  trafficRiskTone,
  trafficSummary,
  type TrafficGovernanceSection
} from './trafficGovernanceModel'

const route = useRoute()
const router = useRouter()
const clusters = ref<Cluster[]>([])
const clustersLoading = ref(false)
const clusterError = ref('')
const selectedClusterId = ref<number>()
const overview = ref<TrafficGatewayOverview | null>(null)
const topology = ref<TrafficGatewayTopologyResponse | null>(null)
const snapshotLoading = ref(false)
const topologyLoading = ref(false)
const snapshotError = ref('')
const snapshotMissing = ref(false)
const topologyError = ref('')
let disposed = false
let clusterGeneration = 0
let snapshotGeneration = 0
let topologyGeneration = 0

const sectionLabels: Record<TrafficGovernanceSection, string> = {
  overview: '概览', controllers: '控制器', ingresses: 'Ingress',
  'gateway-api': 'Gateway API', diagnostics: '风险诊断', topology: '拓扑'
}
const sections = TRAFFIC_GOVERNANCE_SECTIONS.map(value => ({ value, label: sectionLabels[value] }))
const currentSection = ref(parseTrafficGovernanceSection(route.query.section))
const pagePreferences = useKubernetesPreferences({ page: 'traffic-governance', cluster: selectedClusterId, fields: { currentSection: preferenceField(currentSection, { query: 'section', default: 'overview', values: TRAFFIC_GOVERNANCE_SECTIONS }) }, onReset: () => goToSection('overview') })
const isLegacyMigration = computed(() => {
  const value = Array.isArray(route.query.migratedFrom) ? route.query.migratedFrom[0] : route.query.migratedFrom
  return typeof value === 'string' && Boolean(value.trim())
})
const networkLocation = computed(() => ({
  name: 'K8sNetwork',
  query: selectedClusterId.value ? { clusterId: String(selectedClusterId.value) } : {}
}))
const snapshotTime = computed(() => formatDate(overview.value?.snapshotTime))
const summaryItems = computed(() => overview.value ? trafficSummary(overview.value) : [])
const controllers = computed(() => filterTrafficControllersForRoute(overview.value?.controllers || [], route.query))
const ingresses = computed(() => filterTrafficIngressesForRoute(overview.value?.ingresses || [], route.query))
const gatewayResources = computed(() => filterTrafficGatewayResourcesForRoute(overview.value?.gatewayApiResources || [], route.query))
const diagnostics = computed(() => filterTrafficDiagnosticsForRoute(overview.value?.diagnostics || [], route.query))
const topologyStats = computed(() => topologySummary(topology.value))
const riskEntries = computed(() => Object.entries(overview.value?.riskSummary || {})
  .map(([key, value]) => ({ key, value: Number(value) || 0 }))
  .sort((left, right) => right.value - left.value || left.key.localeCompare(right.key)))
const scanStatusLabel = computed(() => riskLabel(overview.value?.lastScan?.status || 'unknown'))

function riskTone(value?: string) { return trafficRiskTone(value) }
function riskLabel(value?: string) { return trafficRiskLabel(value) }

function formatDate(value?: string): string {
  if (!value) return '尚未获取'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '尚未获取' : date.toLocaleString('zh-CN', { hour12: false })
}

function errorMessage(error: unknown, fallback: string): string {
  const candidate = error as { message?: string; response?: { data?: { message?: string } } }
  return candidate?.response?.data?.message || candidate?.message || fallback
}

async function replaceQuery(query: LocationQueryRaw): Promise<boolean> {
  try {
    await router.replace({ query })
    return true
  } catch {
    ElMessage.warning('页面地址同步失败，请重试。')
    return false
  }
}

async function canonicalizeSection() {
  const section = currentSection.value
  if (!isCanonicalTrafficSection(route.query.section, section)) {
    await replaceQuery(sanitizeTrafficGovernanceQuery(route.query, section))
  }
}

async function reconcileClusterFromRoute() {
  if (!clusters.value.length) {
    selectedClusterId.value = undefined
    return
  }
  const clusterId = pagePreferences.resolveCluster(clusters.value)
  if (!clusterId) { selectedClusterId.value = undefined; return }
  if (selectedClusterId.value !== clusterId) selectedClusterId.value = clusterId
  if (!isCanonicalNetworkClusterQuery(route.query.clusterId, clusterId)) {
    await replaceQuery(sanitizeTrafficGovernanceQuery(buildNetworkClusterQuery(route.query, clusterId), currentSection.value))
  }
}

async function loadClusters() {
  const generation = ++clusterGeneration
  clustersLoading.value = true
  clusterError.value = ''
  try {
    const result = await getClusterList()
    if (disposed || generation !== clusterGeneration) return
    clusters.value = (Array.isArray(result) ? result : []).filter(cluster => (
      Number.isSafeInteger(cluster?.id) && cluster.id > 0 && Boolean(cluster.name?.trim())
    ))
    await reconcileClusterFromRoute()
  } catch (error) {
    if (disposed || generation !== clusterGeneration) return
    clusters.value = []
    selectedClusterId.value = undefined
    clusterError.value = errorMessage(error, '集群列表加载失败。')
  } finally {
    if (!disposed && generation === clusterGeneration) clustersLoading.value = false
  }
}

async function selectCluster(value: string | number) {
  const clusterId = Number(value)
  if (!Number.isSafeInteger(clusterId) || !clusters.value.some(cluster => cluster.id === clusterId)) {
    ElMessage.warning('所选集群当前不可访问。')
    return
  }
  await replaceQuery(sanitizeTrafficGovernanceQuery(buildNetworkClusterQuery(route.query, clusterId), currentSection.value))
}

async function loadSnapshot(clusterId = selectedClusterId.value) {
  if (!clusterId) return
  const generation = ++snapshotGeneration
  snapshotLoading.value = true
  snapshotError.value = ''
  snapshotMissing.value = false
  try {
    const requestedScanId = Array.isArray(route.query.scanId) ? route.query.scanId[0] : route.query.scanId
    const result = await getTrafficGatewayOverview(clusterId, typeof requestedScanId === 'string' ? requestedScanId : undefined)
    if (disposed || generation !== snapshotGeneration || selectedClusterId.value !== clusterId) return
    overview.value = result
  } catch (error) {
    if (disposed || generation !== snapshotGeneration || selectedClusterId.value !== clusterId) return
    const response = (error as { response?: { status?: number; data?: { errorCode?: string } } })?.response
    if (!overview.value && response?.status === 404 && response.data?.errorCode === 'TRAFFIC_SNAPSHOT_NOT_FOUND') {
      snapshotMissing.value = true
    } else if (!overview.value) snapshotError.value = errorMessage(error, '无法读取流量治理快照。')
    else snapshotError.value = `刷新失败，继续显示上次结果：${errorMessage(error, '未知错误')}`
  } finally {
    if (!disposed && generation === snapshotGeneration) snapshotLoading.value = false
  }
}

async function loadTopology(clusterId = selectedClusterId.value) {
  if (!clusterId || !overview.value || overview.value.clusterId !== clusterId || currentSection.value !== 'topology') return
  const generation = ++topologyGeneration
  topologyLoading.value = true
  topologyError.value = ''
  try {
    const result = await getTrafficGatewayTopology(clusterId, {
      scanId: overview.value?.scanId,
      ...trafficTopologyFocus(route.query)
    })
    if (disposed || generation !== topologyGeneration || selectedClusterId.value !== clusterId) return
    topology.value = result
  } catch (error) {
    if (disposed || generation !== topologyGeneration || selectedClusterId.value !== clusterId) return
    topologyError.value = errorMessage(error, '无法读取入口拓扑快照。')
  } finally {
    if (!disposed && generation === topologyGeneration) topologyLoading.value = false
  }
}

async function refresh() {
  const clusterId = selectedClusterId.value
  if (!clusterId) return
  await loadSnapshot(clusterId)
  await loadTopology(clusterId)
}

async function goToSection(section: TrafficGovernanceSection) {
  currentSection.value = section
  await replaceQuery(sanitizeTrafficGovernanceQuery(route.query, section))
}

watch(() => route.query.clusterId, () => {
  if (clusters.value.length) void reconcileClusterFromRoute()
})

watch(selectedClusterId, async clusterId => {
  snapshotGeneration += 1
  topologyGeneration += 1
  topologyLoading.value = false
  overview.value = null
  snapshotMissing.value = false
  topology.value = null
  snapshotError.value = ''
  topologyError.value = ''
  if (clusterId) {
    await loadSnapshot(clusterId)
    await loadTopology(clusterId)
  }
})

watch(() => route.query.section, async () => {
  currentSection.value = parseTrafficGovernanceSection(route.query.section)
  await canonicalizeSection()
  if (currentSection.value === 'topology' && !topology.value) await loadTopology()
})

watch(() => [route.query.kind, route.query.namespace, route.query.name, route.query.host, route.query.scanId], async () => {
  if (currentSection.value === 'topology' && overview.value) await loadTopology()
})

onMounted(async () => {
  await loadClusters()
  await canonicalizeSection()
})

onBeforeUnmount(() => {
  disposed = true
  clusterGeneration += 1
  snapshotGeneration += 1
  topologyGeneration += 1
})
</script>

<style scoped>
.traffic-workbench { display: grid; width: min(100%, 1360px); min-width: 0; gap: 12px; margin: 0 auto; color: #303133; }
.page-header, .surface, .summary-strip, .section-nav, .safety-notice { min-width: 0; border: 1px solid #e4e7ed; border-radius: 8px; background: #fff; box-shadow: 0 2px 12px rgb(0 0 0 / 4%); }.page-header { display: flex; align-items: center; justify-content: space-between; gap: 28px; padding: 16px 20px; }.header-copy { min-width: 0; }.back-link { display: inline-flex; gap: 6px; margin-bottom: 9px; color: #606266; font-size: 13px; text-decoration: none; }.back-link:hover { color: #111827; }
.title-group, .title-line, .header-actions, .section-header, .safety-notice { display: flex; align-items: center; }.title-group { min-width: 0; gap: 14px; }.title-icon { display: grid; width: 48px; height: 48px; flex: 0 0 48px; place-items: center; border: 1px solid #000; border-radius: 10px; background: #111827; color: #d4af37; font-size: 25px; }.title-line { flex-wrap: wrap; gap: 10px; }.title-line h1 { margin: 0; color: #111827; font-size: clamp(22px, 2vw, 28px); }.title-group p { margin: 4px 0 0; color: #606266; font-size: 14px; }.readonly-badge { display: inline-flex; min-height: 24px; align-items: center; padding: 0 9px; border-radius: 999px; background: #f4f4f5; color: #4b5563; font-size: 12px; font-weight: 650; }
.header-actions { flex: 0 0 auto; gap: 10px; }.cluster-select { width: 280px; }.black-button { border-color: #000 !important; background: #000 !important; color: #fff !important; }.black-button:hover, .black-button:focus-visible { border-color: #333 !important; background: #333 !important; }.black-button:disabled { border-color: #909399 !important; background: #909399 !important; }
.migration-notice, .error-notice, .permission-notice { display: flex; min-width: 0; align-items: center; gap: 10px; padding: 12px 14px; border-left: 3px solid #d4af37; border-radius: 6px; background: #fffbeb; color: #4b5563; font-size: 13px; }.migration-notice strong, .error-notice strong, .permission-notice strong { flex: none; color: #303133; }.error-notice { border-left-color: #dc2626; background: #fff1f2; }.permission-notice { align-items: flex-start; border-left-color: #d97706; }.permission-notice ul { margin: 0; padding-left: 18px; }
.safety-notice { justify-content: space-between; gap: 20px; padding: 12px 16px; }.safety-notice strong { color: #111827; font-size: 14px; }.safety-notice p { margin: 3px 0 0; color: #606266; font-size: 13px; }.safety-notice > span { flex: none; color: #606266; font-size: 12px; }
.summary-strip { display: grid; grid-template-columns: repeat(6, minmax(0, 1fr)); padding: 0 20px; }.summary-strip > div { display: grid; gap: 3px; padding: 13px 16px; }.summary-strip > div:first-child { padding-left: 0; }.summary-strip > div + div { border-left: 1px solid #e4e7ed; }.summary-strip span { color: #606266; font-size: 12px; }.summary-strip strong { color: #111827; font-size: 18px; }
.section-nav { display: flex; gap: 4px; padding: 6px; overflow-x: auto; }.section-nav button { min-width: 112px; min-height: 42px; padding: 0 14px; border: 0; border-radius: 7px; background: transparent; color: #606266; cursor: pointer; font: inherit; font-size: 14px; font-weight: 650; }.section-nav button:hover { background: #f5f7fa; color: #111827; }.section-nav button.active { background: #111827; color: #fff; }.section-nav button:focus-visible, .back-link:focus-visible { outline: 2px solid #111827; outline-offset: 2px; }
.surface { overflow: hidden; }.section-header { min-height: 62px; align-items: flex-start; justify-content: space-between; gap: 16px; padding: 14px 20px; border-bottom: 1px solid #e4e7ed; }.section-header h2 { margin: 0; color: #111827; font-size: 17px; }.section-header p { margin: 3px 0 0; color: #606266; font-size: 13px; }.section-header > span { color: #606266; font-size: 12px; font-weight: 650; }
.overview-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); }.overview-grid article { min-height: 116px; padding: 18px 20px; }.overview-grid article + article { border-left: 1px solid #e4e7ed; }.overview-grid span { color: #606266; font-size: 12px; }.overview-grid strong { display: block; margin-top: 7px; color: #111827; font-size: 18px; }.overview-grid p { margin: 7px 0 0; color: #606266; font-size: 13px; line-height: 1.5; }.recommendation { margin: 0 20px 16px; padding: 14px; border-left: 3px solid #d4af37; border-radius: 6px; background: #fffbeb; }.recommendation strong { color: #303133; }.recommendation p { margin: 4px 0; color: #4b5563; }.recommendation ul { margin: 7px 0 0; padding-left: 18px; color: #606266; font-size: 13px; }.risk-list { display: flex; flex-wrap: wrap; gap: 8px; padding: 0 20px 18px; }.risk-list > div { display: inline-flex; min-height: 32px; align-items: center; gap: 7px; padding: 0 10px; border: 1px solid #e4e7ed; border-radius: 999px; }.risk-list p { color: #606266; }.risk-dot { width: 7px; height: 7px; border-radius: 50%; background: currentcolor; }.risk-list span { color: #606266; font-size: 12px; }.risk-list strong { color: #303133; }
.resource-list, .diagnostic-list, .topology-list { margin: 0; padding: 0; list-style: none; }.resource-list li { display: grid; min-height: 66px; grid-template-columns: minmax(190px, 1.25fr) minmax(130px, .8fr) minmax(180px, 1fr) 110px; align-items: center; gap: 14px; padding: 10px 20px; color: #606266; font-size: 13px; }.resource-list li + li, .diagnostic-list li + li { border-top: 1px solid #e4e7ed; }.resource-name { display: grid; min-width: 0; gap: 3px; }.resource-name strong { color: #111827; font-size: 14px; overflow-wrap: anywhere; }.resource-name span { color: #606266; font-size: 12px; }.state-label, .severity { font-weight: 650; }.tone-success { color: #14734c !important; }.tone-warning { color: #8a5400 !important; }.tone-danger { color: #b42318 !important; }.tone-neutral { color: #606266 !important; }
.diagnostic-list li { display: grid; grid-template-columns: 90px minmax(0, 1fr); gap: 14px; padding: 14px 20px; }.diagnostic-list strong { color: #111827; }.diagnostic-list p { margin: 4px 0; color: #4b5563; }.diagnostic-list small { color: #606266; }.topology-columns { display: grid; grid-template-columns: 1fr 1fr; gap: 18px; padding: 18px 20px; }.topology-columns h3 { margin: 0 0 10px; color: #111827; font-size: 15px; }.topology-list { max-height: 420px; overflow: auto; border: 1px solid #e4e7ed; border-radius: 7px; }.topology-list li { display: grid; gap: 3px; padding: 10px 12px; }.topology-list li + li { border-top: 1px solid #e4e7ed; }.topology-list strong { color: #303133; font-size: 13px; overflow-wrap: anywhere; }.topology-list span { color: #606266; font-size: 12px; }.topology-warning { margin: 14px 20px 0; padding: 11px 11px 11px 30px; border-radius: 6px; background: #fffbeb; color: #745d38; font-size: 13px; }.inline-error { margin: 16px 20px; padding: 11px 12px; border-left: 3px solid #dc2626; border-radius: 6px; background: #fff1f2; color: #7f1d1d; }.empty-state { min-height: 130px; display: grid; place-items: center; padding: 24px; color: #606266; text-align: center; }
@media (max-width: 1024px) { .summary-strip { grid-template-columns: repeat(3, minmax(0, 1fr)); padding: 0; }.summary-strip > div { padding-left: 16px !important; }.summary-strip > div:nth-child(4) { border-left: 0; }.summary-strip > div:nth-child(n + 4) { border-top: 1px solid #e4e7ed; }.resource-list li { grid-template-columns: minmax(170px, 1fr) minmax(160px, 1fr) 110px; }.resource-list li > :nth-child(2) { display: none; } }
@media (max-width: 768px) { .page-header, .safety-notice, .migration-notice, .error-notice { align-items: stretch; flex-direction: column; }.header-actions { width: 100%; }.cluster-select { width: min(100%, 420px); flex: 1; }.header-actions :deep(.el-button) { min-height: 44px; }.overview-grid { grid-template-columns: 1fr; }.overview-grid article + article { border-top: 1px solid #e4e7ed; border-left: 0; }.resource-list li { grid-template-columns: minmax(0, 1fr) auto; gap: 7px 12px; padding: 14px 16px; }.resource-list li > * { grid-column: 1 / -1; }.resource-list li > :nth-child(2) { display: block; }.resource-list .state-label { grid-column: 2; grid-row: 1; }.resource-name { grid-column: 1 !important; }.topology-columns { grid-template-columns: 1fr; }.section-header { padding: 14px 16px; } }
@media (max-width: 480px) { .page-header { padding: 15px 16px; }.title-icon { width: 44px; height: 44px; flex-basis: 44px; }.header-actions { flex-direction: column; }.cluster-select { width: 100%; }.section-nav button { min-width: 104px; min-height: 44px; }.summary-strip { grid-template-columns: repeat(2, minmax(0, 1fr)); }.summary-strip > div:nth-child(3), .summary-strip > div:nth-child(5) { border-left: 0; }.summary-strip > div:nth-child(3) { border-top: 1px solid #e4e7ed; }.section-header { align-items: stretch; flex-direction: column; }.diagnostic-list li { grid-template-columns: 1fr; padding: 14px 16px; }.topology-columns { padding: 16px; } }
</style>
