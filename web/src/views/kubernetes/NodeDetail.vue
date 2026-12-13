<template>
  <div class="node-detail-container">
    <header class="node-header panel">
      <div class="header-toolbar">
        <el-button :icon="ArrowLeft" @click="goBack">返回节点列表</el-button>
        <div class="header-actions">
          <el-button :icon="Refresh" :loading="loading" @click="refreshData">刷新</el-button>
          <el-button @click="operationDrawerVisible = true">操作记录</el-button>
          <el-button v-if="can('nodes.update')" :icon="nodeInfo.schedulable ? VideoPause : VideoPlay" :disabled="!nodeFresh || !nodeInfo.uid || submitting" @click="openAction('schedule')">
            {{ nodeInfo.schedulable == null ? '读取调度状态…' : nodeInfo.schedulable ? '暂停调度' : '恢复调度' }}
          </el-button>
          <el-button v-if="can('nodes.drain')" type="danger" plain :icon="Remove" :disabled="!nodeFresh || !nodeInfo.uid || submitting" @click="openAction('drain')">排空节点</el-button>
        </div>
      </div>
      <div class="node-identity">
        <div class="node-emblem"><el-icon aria-hidden="true"><Monitor /></el-icon></div>
        <div class="node-heading">
          <div class="node-title-row">
            <h1>{{ nodeName }}</h1>
            <el-tag v-if="nodeInfo.status" :type="nodeInfo.status === 'Ready' ? 'success' : 'danger'">{{ nodeInfo.status === 'Ready' ? '运行正常' : '节点异常' }}</el-tag>
            <el-tag v-if="nodeInfo.name" :type="nodeInfo.schedulable ? 'info' : 'warning'">{{ nodeInfo.schedulable ? '可调度' : '已暂停调度' }}</el-tag>
          </div>
          <p class="node-meta">{{ clusterName || `集群 ${clusterId}` }} <span>·</span> {{ nodeInfo.internalIP || 'IP 待获取' }} <span>·</span> {{ nodeInfo.version || '版本待获取' }}</p>
          <p v-if="!nodeFresh && nodeInfo.uid" class="loading-status" role="status">{{ loading ? '正在更新节点状态…' : '显示上次信息，请刷新重试' }}</p>
        </div>
      </div>
    </header>

    <el-alert v-if="nodeError" :title="nodeError" type="error" show-icon :closable="false" />
    <el-alert v-if="accessError" :title="accessError" type="warning" show-icon :closable="false" />
    <el-alert v-if="nodeInfo.name && !nodeInfo.schedulable" title="节点已暂停调度" description="普通新 Pod 不会调度到此节点，已有 Pod 会继续运行。维护结束后可恢复调度。" type="warning" show-icon :closable="false" />

    <section class="stats-grid" aria-label="节点运行概况">
      <div class="stat-card panel"><div class="node-stat-label"><el-icon aria-hidden="true"><Cpu /></el-icon>CPU 使用率</div><el-skeleton-item v-if="metricsLoading && cpuUsage == null" variant="text" class="stat-skeleton" /><strong v-else>{{ usageText(cpuUsage) }}</strong><span>容量 {{ formatCPUCapacity(nodeInfo.cpuCapacity) }}</span><span v-if="metricsLoading || metricsError">{{ metricsLoading ? '正在更新指标…' : metricsError }}{{ metricsError && cpuUsage != null ? '（显示上次值）' : '' }}</span></div>
      <div class="stat-card panel"><div class="node-stat-label"><el-icon aria-hidden="true"><Coin /></el-icon>内存使用率</div><el-skeleton-item v-if="metricsLoading && memoryUsage == null" variant="text" class="stat-skeleton" /><strong v-else>{{ usageText(memoryUsage) }}</strong><span>可分配 {{ formatBytes(nodeInfo.memoryAllocatableBytes) }}</span><span v-if="metricsLoading || metricsError">{{ metricsLoading ? '正在更新指标…' : metricsError }}{{ metricsError && memoryUsage != null ? '（显示上次值）' : '' }}</span></div>
      <div class="stat-card panel"><div class="node-stat-label"><el-icon aria-hidden="true"><Box /></el-icon>容器组</div><strong>{{ podCount ?? '—' }} <small>/ {{ nodeInfo.podCapacity ?? '—' }}</small></strong><span>{{ podsLoading ? '正在更新容器组…' : podsError ? '容器组更新失败，请刷新' : '当前节点 Pod / 可分配数量' }}</span></div>
      <div class="stat-card panel"><div class="node-stat-label"><el-icon aria-hidden="true"><Clock /></el-icon>节点创建时长</div><strong>{{ nodeInfo.age || '—' }}</strong><span>{{ nodeInfo.roles || '角色待获取' }}</span></div>
    </section>

    <section class="detail-panel panel">
      <el-tabs v-model="activeTab" class="detail-tabs">
        <el-tab-pane label="基本信息" name="overview">
          <div v-if="!nodeInfo.uid" class="overview-placeholder" :aria-busy="loading">
            <p class="loading-status" role="status">{{ loading ? '正在读取节点信息…' : '节点信息暂不可用' }}</p>
            <div class="info-grid"><el-skeleton :rows="7" /><el-skeleton :rows="6" /></div>
          </div>
          <template v-else>
          <div class="info-grid">
            <section class="info-section"><h2>节点信息</h2><dl>
              <div><dt>节点名称</dt><dd>{{ nodeInfo.name || '—' }}</dd></div>
              <div><dt>内部 IP</dt><dd>{{ nodeInfo.internalIP || '—' }}</dd></div>
              <div><dt>IPTunnelAddr</dt><dd class="tunnel-addresses">
                <div v-for="tunnel in tunnelAddresses" :key="tunnel.key" class="tunnel-address">
                  <code>{{ tunnel.address }}</code><el-tag size="small" type="info">{{ tunnel.type }}</el-tag>
                  <el-button text :icon="CopyDocument" :aria-label="`复制 ${tunnel.type} 隧道地址 ${tunnel.address}`" @click="copyText(tunnel.address, '隧道地址')" />
                </div>
                <span v-if="!tunnelAddresses.length" class="muted">{{ loading || nodeError ? '—' : '未上报' }}</span>
              </dd></div>
              <div><dt>外部 IP</dt><dd>{{ nodeInfo.externalIP || '—' }}</dd></div>
              <div><dt>Pod CIDR</dt><dd>{{ nodeInfo.podCIDR || '—' }}</dd></div>
              <div><dt>Provider ID</dt><dd>{{ nodeInfo.providerID || '—' }}</dd></div>
            </dl></section>
            <section class="info-section"><h2>系统与资源</h2><dl><div><dt>操作系统</dt><dd>{{ nodeInfo.osImage || '—' }}</dd></div><div><dt>内核版本</dt><dd>{{ nodeInfo.kernelVersion || '—' }}</dd></div><div><dt>容器运行时</dt><dd>{{ nodeInfo.containerRuntime || '—' }}</dd></div><div><dt>CPU 可分配</dt><dd>{{ formatCPU(nodeInfo.cpuAllocatableMilli) }}</dd></div><div><dt>内存可分配</dt><dd>{{ formatBytes(nodeInfo.memoryAllocatableBytes) }}</dd></div></dl></section>
          </div>
          <section class="info-section"><h2>标签</h2><div class="metadata-list"><span v-for="(value, key) in nodeInfo.labels" :key="key" class="metadata-item"><b>{{ key }}</b><span>{{ value || '—' }}</span></span><span v-if="!Object.keys(nodeInfo.labels || {}).length" class="muted">暂无标签</span></div></section>
          <section class="info-section"><h2>污点</h2><div class="metadata-list"><span v-for="taint in nodeInfo.taints" :key="`${taint.key}/${taint.effect}`" class="metadata-item"><b>{{ taint.key }}{{ taint.value ? `=${taint.value}` : '' }}</b><el-tag type="warning" size="small">{{ taint.effect }}</el-tag></span><span v-if="!nodeInfo.taints?.length" class="muted">暂无污点</span></div></section>
          <section class="info-section"><h2>注解</h2><div class="metadata-list"><span v-for="(value, key) in nodeInfo.annotations" :key="key" class="metadata-item"><b>{{ key }}</b><span>{{ value || '—' }}</span></span><span v-if="!Object.keys(nodeInfo.annotations || {}).length" class="muted">暂无注解</span></div></section>
          <section class="info-section"><h2>节点状态</h2><el-table :data="nodeInfo.conditions || []" empty-text="暂无节点状态"><el-table-column prop="type" label="条件" min-width="165" /><el-table-column prop="status" label="状态" width="90" /><el-table-column prop="reason" label="原因" min-width="180" /><el-table-column prop="message" label="说明" min-width="270" /><el-table-column prop="lastHeartbeatTime" label="最近心跳" width="180" /><el-table-column prop="lastTransitionTime" label="最近状态变更" width="180" /></el-table></section>
          </template>
          <section class="info-section" :aria-busy="eventsLoading"><div class="section-heading"><h2>最近事件</h2><el-button v-if="eventsError" text :disabled="!nodeFresh" @click="loadEvents">重试事件</el-button></div><el-alert v-if="eventsError" :title="eventsError" type="error" :closable="false" /><p v-if="eventsLoading" class="loading-status" role="status">正在更新节点事件…</p><el-skeleton v-if="!eventsLoaded && eventsLoading" :rows="3" /><el-table v-if="eventsLoaded" :data="events.slice(0, 20)" empty-text="暂无节点事件"><el-table-column prop="type" label="类型" width="100" /><el-table-column prop="reason" label="原因" min-width="160" /><el-table-column prop="message" label="消息" min-width="300" /><el-table-column prop="source" label="来源" min-width="140" /><el-table-column prop="count" label="次数" width="80" /><el-table-column prop="lastTimestamp" label="最后发生时间" width="180" /></el-table></section>
        </el-tab-pane>

        <el-tab-pane :label="podCount == null ? '容器组' : `容器组 (${podCount})`" name="pods">
          <div class="section-heading"><div><h2>资源请求与限制</h2><p>配置值占节点可分配资源的比例；汇总不含已完成和失败的 Pod，与上方实际使用率分别展示。</p></div></div>
          <div class="allocation-grid" aria-label="资源分配汇总">
            <div v-for="item in allocationSummary" :key="item.key" class="allocation-card" :class="{ 'overcommitted': (percentage(item.value, item.resource) || 0) > 100 }">
              <span>{{ item.label }}合计</span>
              <div><strong>{{ !podsLoaded ? '—' : item.resource === 'cpu' ? formatCPU(item.value) : formatBytes(item.value) }}</strong><span v-if="podsLoaded && percentage(item.value, item.resource) != null">{{ percentage(item.value, item.resource) }}%</span></div>
              <div class="allocation-track" aria-hidden="true"><div :style="{ width: `${!podsLoaded ? 0 : Math.min(percentage(item.value, item.resource) || 0, 100)}%` }" /></div>
              <small>{{ item.unbounded ? '包含未设置限制的容器，仅合计已配置值' : `可分配 ${item.resource === 'cpu' ? formatCPU(nodeInfo.cpuAllocatableMilli) : formatBytes(nodeInfo.memoryAllocatableBytes)}` }}</small>
            </div>
          </div>
          <div class="table-toolbar">
            <h2>容器组 <span v-if="podsLoaded" class="count">{{ filteredPods.length }}</span></h2>
            <el-input v-model="podSearch" :prefix-icon="Search" clearable placeholder="搜索容器组或命名空间" aria-label="搜索容器组" class="search-input" />
          </div>
          <el-alert v-if="podsError" :title="podsError" type="error" show-icon :closable="false" />
          <p v-if="podsLoading" class="loading-status" role="status">{{ podsLoaded ? '正在更新容器组，当前显示上次数据…' : '正在读取容器组…' }}</p>
          <el-skeleton v-if="!podsLoaded && podsLoading" :rows="5" aria-label="正在读取容器组" />
          <el-table v-if="podsLoaded" :data="paginatedPods" row-key="uid" class="pod-table" :empty-text="podSearch ? '没有匹配的容器组' : '该节点暂无容器组'">
            <el-table-column prop="namespace" label="命名空间" min-width="150"><template #default="{ row }"><span class="namespace-name">{{ row.namespace }}</span></template></el-table-column>
            <el-table-column prop="name" label="容器组名称（Pod）" min-width="250"><template #default="{ row }">
              <RouterLink v-if="podLocation(row)" :to="podLocation(row)!" class="resource-link pod-name" :aria-label="`查看容器组 ${row.namespace}/${row.name}`">{{ row.name }}</RouterLink>
              <span v-else class="pod-name">{{ row.name }}</span>
            </template></el-table-column>
            <el-table-column label="状态 / 就绪" width="140"><template #default="{ row }"><el-tag :type="podStatusType(row)" size="small">{{ row.terminating ? 'Terminating' : row.status }}</el-tag><div class="pod-secondary">就绪 {{ row.ready }} · 重启 {{ row.restarts }}</div></template></el-table-column>
            <el-table-column prop="ip" label="Pod IP" width="145" />
            <el-table-column v-for="column in allocationColumns" :key="column.key" :label="column.label" :prop="column.key" min-width="145">
              <template #header><button type="button" class="sort-header" :aria-label="`按 ${column.label} 排序，当前${podSort.prop === column.key && podSort.order ? podSort.order === 'ascending' ? '升序' : '降序' : '未排序'}`" @click="sortPods({ prop: column.key, order: podSort.prop === column.key && podSort.order === 'ascending' ? 'descending' : 'ascending' })">{{ column.label }}<el-icon aria-hidden="true"><component :is="podSort.prop === column.key && podSort.order ? podSort.order === 'ascending' ? SortUp : SortDown : Sort" /></el-icon></button></template>
              <template #default="{ row }"><span class="resource-value">{{ allocationText(row, column) }}</span><span v-if="row[column.key] > 0 && percentage(row[column.key], column.resource) != null" class="resource-percent"> ({{ percentage(row[column.key], column.resource) }}%)</span><div v-if="column.limit && row[column.key] > 0 && (column.resource === 'cpu' ? row.cpuUnbounded : row.memoryUnbounded)" class="pod-secondary">部分容器未限制</div></template>
            </el-table-column>
            <el-table-column prop="age" label="创建时长" width="110" />
            <el-table-column label="操作" width="115" fixed="right"><template #default="{ row }"><el-tooltip :content="evictionUnavailable(row)" :disabled="!evictionUnavailable(row)"><span><el-button type="warning" plain size="small" :disabled="!!evictionUnavailable(row) || submitting" @click="openEviction(row)">驱逐</el-button></span></el-tooltip></template></el-table-column>
          </el-table>
          <div v-if="podsLoaded" class="pagination"><el-pagination v-model:current-page="podPage" :page-size="podPageSize" :total="filteredPods.length" layout="total, prev, pager, next" /><el-select v-model="podPageSize" aria-label="每页容器组数量" class="page-size"><el-option v-for="size in [10, 20, 50]" :key="size" :value="size" :label="`${size} 条 / 页`" /></el-select></div>
        </el-tab-pane>

        <el-tab-pane :label="imagesLoaded ? `镜像 (${images.length})` : '镜像'" name="images">
          <div class="section-heading"><div><h2>节点镜像</h2><p>节点上报的本地镜像缓存，同一镜像的标签与摘要合并展示。列表可能受 kubelet 上报数量限制。</p></div><el-button :icon="Refresh" :loading="imagesLoading" @click="loadImages">刷新镜像</el-button></div>
          <div class="table-toolbar"><span class="muted">已上报 {{ images.length }} 个镜像 · 大小合计 {{ formatBytes(images.reduce((sum, item) => sum + (item.sizeBytes || 0), 0)) }}（不代表磁盘实际占用）</span><el-input v-model="imageSearch" :prefix-icon="Search" clearable placeholder="搜索镜像名称、标签或摘要" aria-label="搜索镜像" class="search-input" /></div>
          <el-alert v-if="imagesError" :title="imagesError" type="error" show-icon :closable="false" />
          <el-table v-else :data="paginatedImages" v-loading="imagesLoading" :empty-text="imageSearch ? '没有匹配的镜像' : '节点暂未上报镜像'" class="image-table">
            <el-table-column label="镜像名称 / 标签 / 摘要" min-width="240"><template #default="{ row }"><div class="image-names"><code v-for="name in row.names" :key="name">{{ name }}</code><span v-if="!row.names?.length">未上报名称</span></div></template></el-table-column>
            <el-table-column label="镜像大小" prop="sizeBytes" :width="compact ? 115 : 180"><template #header><button type="button" class="sort-header" :aria-label="`按镜像大小排序，当前${imageSort === 'ascending' ? '升序' : '降序'}`" @click="sortImages({ order: imageSort === 'ascending' ? 'descending' : 'ascending' })">镜像大小<el-icon aria-hidden="true"><component :is="imageSort === 'ascending' ? SortUp : SortDown" /></el-icon></button></template><template #default="{ row }"><strong>{{ formatBytes(row.sizeBytes ?? 0) }}</strong><div v-if="!compact" class="pod-secondary">{{ (row.sizeBytes || 0).toLocaleString() }} Bytes</div></template></el-table-column>
            <el-table-column v-if="!compact" label="操作" width="90"><template #default="{ row }"><el-button link @click="copyImage(row)">复制名称</el-button></template></el-table-column>
          </el-table>
          <div class="pagination"><el-pagination v-model:current-page="imagePage" :page-size="imagePageSize" :total="filteredImages.length" layout="total, prev, pager, next" /><el-select v-model="imagePageSize" aria-label="每页镜像数量" class="page-size"><el-option v-for="size in [10, 20, 50]" :key="size" :value="size" :label="`${size} 条 / 页`" /></el-select></div>
        </el-tab-pane>
      </el-tabs>
    </section>

    <el-dialog v-model="actionVisible" :title="actionTitle" width="min(560px, 94vw)" :close-on-click-modal="!submitting" :close-on-press-escape="!submitting" :show-close="!submitting" class="node-action-dialog">
      <div class="action-target"><span>{{ action === 'evict' ? '目标容器组' : '目标节点' }}</span><strong>{{ action === 'evict' ? `${selectedPod?.namespace}/${selectedPod?.name}` : nodeName }}</strong></div>
      <el-alert :title="actionDescription" type="warning" show-icon :closable="false" />
      <template v-if="action === 'drain'"><p class="dialog-help">预检查通过后暂停调度，并按 Pod 中断预算（PDB）逐个驱逐。跳过 DaemonSet 和静态 Pod；本地卷、无控制器 Pod 会阻止排空。</p><p class="dialog-help">任务提交后可持续查看进度。排空后节点保持不可调度，替代副本是否就绪需到工作负载中确认。</p></template>
      <template v-if="action === 'evict'">
        <p class="dialog-help">驱逐遵守 PDB 与原有终止宽限期。控制器通常会创建替代 Pod；当前节点可调度时，替代 Pod 仍可能回到此节点。</p>
        <p v-if="selectedPod?.ownerKind === 'DaemonSet'" class="dialog-help">该 Pod 由 DaemonSet 管理，驱逐后通常会在同一节点重建。</p>
        <el-checkbox v-if="needsUnmanagedConfirmation" v-model="allowUnmanaged">我确认此 Pod 没有控制器，驱逐后不会自动重建</el-checkbox>
        <el-checkbox v-if="selectedPod?.hasLocalData" v-model="deleteLocalData">我确认 emptyDir 数据会丢失，hostPath 数据可能无法随 Pod 迁移</el-checkbox>
      </template>
      <el-alert v-if="actionError" :title="actionError" type="error" show-icon :closable="false" class="action-error" />
      <template #footer><el-button :disabled="submitting" @click="actionVisible = false">取消</el-button><el-button :type="action === 'schedule' ? 'primary' : 'danger'" :disabled="!actionConfirmed" :loading="submitting" @click="submitAction">{{ actionTitle }}</el-button></template>
    </el-dialog>
    <ResourceOperationsDrawer v-model="operationDrawerVisible" :operation-id="currentOperationId" />
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { ArrowLeft, Box, Clock, Coin, CopyDocument, Cpu, Monitor, Refresh, Remove, Search, Sort, SortUp, SortDown, VideoPause, VideoPlay } from '@element-plus/icons-vue'
import type { PodInfo } from '@/api/kubernetes'
import { evictNodePod, getNodeImages, setNodeScheduling, type NodeImage } from '@/api/nodeDetail'
import { newOperationKey, submitResourceAction } from '@/api/resourceOperations'
import { useNodeDetailData } from './composables/useNodeDetailData'
import { useKubernetesAccess } from './composables/useKubernetesAccess'
import ResourceOperationsDrawer from './components/ResourceOperationsDrawer.vue'
import { requestError } from './resourceExplorerModel'
import { allocationColumns, allocationPercent, allocationText, formatBytes, formatCPU, formatCPUCapacity, nodePodLocation, nodeTunnelAddresses, summarizeAllocations } from './nodeDetailModel'

const route = useRoute(), router = useRouter()
const clusterId = computed(() => Number(route.params.clusterId))
const nodeName = computed(() => String(route.params.nodeName || ''))
const clusterName = computed(() => String(route.query.clusterName || ''))
const scope = computed(() => `${clusterId.value}/${nodeName.value}`)
const { can, error: accessError } = useKubernetesAccess(clusterId)
const activeTab = computed({
  get: () => ['pods', 'images'].includes(String(route.query.tab)) ? String(route.query.tab) : 'overview',
  set: tab => { void router.replace({ query: { ...route.query, tab } }) },
})
const compact = ref(window.innerWidth < 640)
function onResize() { compact.value = window.innerWidth < 640 }
window.addEventListener('resize', onResize)
const { nodeInfo, pods, events, nodeLoading: loading, podsLoading, eventsLoading, metricsLoading, nodeFresh, podsFresh, podsLoaded, eventsLoaded, nodeError, podsError, eventsError, metricsError, cpuUsage, memoryUsage, podCount, refreshData: refreshNodeData, loadEvents } = useNodeDetailData(clusterId, nodeName)
const imagesLoading = ref(false), images = ref<NodeImage[]>([])
const imagesError = ref('')
const tunnelAddresses = computed(() => nodeTunnelAddresses(nodeInfo.value.annotations))
const podLocation = (pod: PodInfo) => nodePodLocation(clusterId.value, pod)
const imagesLoaded = ref(false), podSearch = ref(''), imageSearch = ref('')
const podPage = ref(1), podPageSize = ref(10), imagePage = ref(1), imagePageSize = ref(10)
const filteredPods = computed(() => pods.value.filter(pod => `${pod.name} ${pod.namespace}`.toLowerCase().includes(podSearch.value.trim().toLowerCase())))
const podSort = ref<{ prop: typeof allocationColumns[number]['key']; order: string | null }>({ prop: 'cpuRequestMilli', order: null })
const sortedPods = computed(() => podSort.value.order ? [...filteredPods.value].sort((a, b) => ((a[podSort.value.prop] ?? -1) - (b[podSort.value.prop] ?? -1)) * (podSort.value.order === 'ascending' ? 1 : -1)) : filteredPods.value)
function sortPods(sort: { prop: typeof allocationColumns[number]['key']; order: string | null }) { podSort.value = sort; podPage.value = 1 }
const paginatedPods = computed(() => sortedPods.value.slice((podPage.value - 1) * podPageSize.value, podPage.value * podPageSize.value))
const filteredImages = computed(() => images.value.filter(item => item.names?.some(name => name.toLowerCase().includes(imageSearch.value.trim().toLowerCase())) || !imageSearch.value.trim()))
const imageSort = ref<string | null>('descending')
const sortedImages = computed(() => imageSort.value ? [...filteredImages.value].sort((a, b) => ((a.sizeBytes || 0) - (b.sizeBytes || 0)) * (imageSort.value === 'ascending' ? 1 : -1)) : filteredImages.value)
function sortImages(sort: { order: string | null }) { imageSort.value = sort.order; imagePage.value = 1 }
const paginatedImages = computed(() => sortedImages.value.slice((imagePage.value - 1) * imagePageSize.value, imagePage.value * imagePageSize.value))
const allocationSummary = computed(() => summarizeAllocations(pods.value))
watch([podSearch, podPageSize], () => { podPage.value = 1 })
watch([imageSearch, imagePageSize], () => { imagePage.value = 1 })
watch(() => filteredPods.value.length, length => { podPage.value = Math.min(podPage.value, Math.max(1, Math.ceil(length / podPageSize.value))) })
watch(() => filteredImages.value.length, length => { imagePage.value = Math.min(imagePage.value, Math.max(1, Math.ceil(length / imagePageSize.value))) })
const percentage = (value: number | undefined, resource: string) => allocationPercent(value, resource === 'cpu' ? nodeInfo.value.cpuAllocatableMilli : nodeInfo.value.memoryAllocatableBytes)
const usageText = (value?: number) => value == null ? '—' : `${value}%`
const podStatusType = (pod: PodInfo) => pod.terminating ? 'warning' : pod.status === 'Running' ? 'success' : pod.status === 'Failed' ? 'danger' : 'info'

let imagesGeneration = 0
function refreshData() {
  if (activeTab.value === 'images' || imagesLoaded.value) void loadImages()
  return refreshNodeData()
}
async function loadImages() {
  const current = ++imagesGeneration, currentScope = scope.value
  imagesLoading.value = true; imagesError.value = ''
  try {
    const result = await getNodeImages(clusterId.value, nodeName.value)
    if (current !== imagesGeneration || currentScope !== scope.value) return
    images.value = result || []; imagesLoaded.value = true
  } catch (error) {
    if (current === imagesGeneration && currentScope === scope.value) { images.value = []; imagesLoaded.value = false; imagesError.value = requestError(error) }
  } finally { if (current === imagesGeneration) imagesLoading.value = false }
}
watch(activeTab, tab => { if (tab === 'images' && !imagesLoaded.value && !imagesLoading.value) void loadImages() })
async function copyImage(item: NodeImage) {
  await copyText(item.names.join('\n'), '镜像名称')
}
async function copyText(value: string, label: string) {
  try {
    if (navigator.clipboard?.writeText) await navigator.clipboard.writeText(value)
    else {
      // The console can be served over HTTP, where Clipboard API is unavailable.
      const input = document.createElement('textarea'), focused = document.activeElement
      input.value = value; input.readOnly = true; input.style.cssText = 'position:fixed;opacity:0;pointer-events:none'
      document.body.appendChild(input)
      try { input.select(); if (!document.execCommand('copy')) throw new Error('copy failed') }
      finally { input.remove(); if (focused instanceof HTMLElement) focused.focus() }
    }
    ElMessage.success(`已复制${label}`)
  } catch { ElMessage.warning(`复制失败，请选择${label}手动复制`) }
}
function goBack() { void router.push({ name: 'K8sNodes', query: { clusterId: clusterId.value } }) }

const action = ref<'schedule' | 'drain' | 'evict'>('schedule')
const actionVisible = ref(false), actionError = ref(''), submitting = ref(false)
const selectedPod = ref<PodInfo>(), allowUnmanaged = ref(false), deleteLocalData = ref(false)
const operationDrawerVisible = ref(false), currentOperationId = ref('')
let actionScope = '', drainAttempt = { signature: '', key: '' }
const actionTitle = computed(() => action.value === 'evict' ? '驱逐容器组' : action.value === 'drain' ? '排空节点' : nodeInfo.value.schedulable ? '暂停调度' : '恢复调度')
const actionDescription = computed(() => action.value === 'drain' ? '排空会中断该节点上可驱逐的 Pod，请确认其他节点有足够资源承载工作负载。' : action.value === 'evict' ? '驱逐会终止当前 Pod，请确认业务可以承受此次中断。' : nodeInfo.value.schedulable ? '暂停后普通新 Pod 不会调度到该节点，已有 Pod 不受影响。' : '恢复后，该节点将重新接受普通新 Pod 的调度。')
const needsUnmanagedConfirmation = computed(() => !!selectedPod.value && !selectedPod.value.ownerKind && !['Succeeded', 'Failed'].includes(selectedPod.value.phase || selectedPod.value.status))
const actionConfirmed = computed(() => action.value !== 'evict' || ((!needsUnmanagedConfirmation.value || allowUnmanaged.value) && (!selectedPod.value?.hasLocalData || deleteLocalData.value)))
function evictionUnavailable(pod: PodInfo) {
  if (!can('pods.evict', pod.namespace)) return '当前账号没有驱逐此命名空间 Pod 的权限'
  if (!nodeFresh.value || !podsFresh.value) return '正在确认节点和 Pod 状态，请稍候或刷新重试'
  if (!pod.uid) return 'Pod 身份缺失，请刷新后重试'
  return pod.evictionBlockedReason || (pod.terminating ? 'Pod 正在终止，请等待完成' : '')
}
function openAction(value: 'schedule' | 'drain') {
  if (!nodeFresh.value || !nodeInfo.value.uid) return
  action.value = value; selectedPod.value = undefined; actionError.value = ''; actionScope = scope.value; actionVisible.value = true
}
function openEviction(pod: PodInfo) {
  if (evictionUnavailable(pod)) return
  action.value = 'evict'; selectedPod.value = pod; allowUnmanaged.value = false; deleteLocalData.value = false; actionError.value = ''; actionScope = scope.value; actionVisible.value = true
}
async function submitAction() {
  if (submitting.value || !actionConfirmed.value || actionScope !== scope.value) return
  if (!nodeFresh.value || (action.value === 'evict' && !podsFresh.value)) { actionError.value = '请等待最新状态确认后重试'; return }
  const kind = action.value, pod = selectedPod.value, id = clusterId.value, name = nodeName.value, currentScope = scope.value
  if (!can(kind === 'schedule' ? 'nodes.update' : kind === 'drain' ? 'nodes.drain' : 'pods.evict', pod?.namespace)) { actionError.value = '当前权限不足，请刷新页面后重试'; return }
  submitting.value = true; actionError.value = ''
  try {
    if (kind === 'schedule') {
      await setNodeScheduling(id, name, !nodeInfo.value.schedulable)
    } else if (kind === 'drain') {
      const node = nodeInfo.value
      if (!node.uid || !node.resourceVersion) throw new Error('节点身份缺失，请刷新后重试')
      const target = { clusterId: id, apiGroup: '', version: 'v1', resource: 'nodes', kind: 'Node', namespace: '', name, uid: node.uid, resourceVersion: node.resourceVersion }
      const signature = JSON.stringify(target)
      if (drainAttempt.signature !== signature) drainAttempt = { signature, key: newOperationKey() }
      const operation = await submitResourceAction(id, { action: 'node-drain', target, parameters: {}, idempotencyKey: drainAttempt.key })
      drainAttempt = { signature: '', key: '' }
      if (currentScope === scope.value) { currentOperationId.value = operation.id; operationDrawerVisible.value = true }
    } else {
      if (!pod?.uid) throw new Error('Pod 身份缺失，请刷新后重试')
      await evictNodePod(id, name, pod.namespace, pod.name, { uid: pod.uid, allowUnmanaged: allowUnmanaged.value, deleteLocalData: deleteLocalData.value })
    }
    if (currentScope !== scope.value) return
    actionVisible.value = false
    ElMessage.success(kind === 'drain' ? '排空任务已提交，可在操作记录中查看进度' : kind === 'evict' ? '驱逐请求已接受，请刷新检查 Pod 和替代副本状态' : '调度状态已更新')
    await refreshData()
  } catch (error) { if (currentScope === scope.value) actionError.value = requestError(error) }
  finally { submitting.value = false }
}
watch(operationDrawerVisible, (visible, old) => { if (old && !visible) void refreshData() })
watch(scope, () => {
  images.value = []; imagesLoaded.value = false
  imagesGeneration++; imagesLoading.value = false; imagesError.value = ''; actionVisible.value = false; operationDrawerVisible.value = false
  currentOperationId.value = ''; podSearch.value = ''; imageSearch.value = ''; podPage.value = 1; imagePage.value = 1
  if (activeTab.value === 'images') void loadImages()
}, { immediate: true })
onBeforeUnmount(() => { imagesGeneration++; window.removeEventListener('resize', onResize) })
</script>

<style scoped>
.node-detail-container { display: flex; flex-direction: column; gap: 20px; min-width: 0; color: var(--el-text-color-primary); }
.loading-status { color: var(--el-text-color-regular); font-size: 13px; line-height: 1.6; margin: 8px 0; }
.stat-skeleton { height: 39px; width: 90px; }
.overview-placeholder { min-height: 310px; margin-bottom: 24px; }
.panel { background: var(--el-bg-color); border: 1px solid var(--el-border-color-light); border-radius: 12px; }
.node-header { padding: 24px; }
.header-toolbar, .header-actions, .node-identity, .node-title-row { display: flex; align-items: center; gap: 12px; }
.header-toolbar { justify-content: space-between; flex-wrap: wrap; margin-bottom: 24px; }
.header-actions { flex-wrap: wrap; gap: 8px; }
.header-actions :deep(.el-button + .el-button) { margin-left: 0; }
.node-emblem { display: grid; place-items: center; flex-shrink: 0; width: 52px; height: 52px; border-radius: 12px; background: var(--el-fill-color-light); color: var(--el-color-primary); font-size: 26px; }
.node-heading { min-width: 0; }
.node-title-row { flex-wrap: wrap; }
h1 { font-size: 24px; line-height: 1.4; margin: 0; overflow-wrap: anywhere; }
h2 { font-size: 16px; line-height: 1.5; margin: 0; font-weight: 600; }
.node-meta { margin: 8px 0 0; font-size: 13px; color: var(--el-text-color-regular); overflow-wrap: anywhere; }
.node-meta span { margin: 0 8px; }
.stats-grid, .allocation-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 16px; }
.stat-card { min-height: 156px; box-sizing: border-box; padding: 20px; display: flex; flex-direction: column; gap: 10px; min-width: 0; }
.node-stat-label { display: flex; align-items: center; gap: 8px; font-size: 14px; color: var(--el-text-color-regular); }
.stat-card > strong { font-size: 28px; font-weight: 600; font-variant-numeric: tabular-nums; }
.stat-card small { font-size: 16px; color: var(--el-text-color-regular); font-weight: 400; }
.stat-card > span { font-size: 12px; color: var(--el-text-color-regular); }
.detail-panel { padding: 0 24px 24px; min-width: 0; }
.detail-tabs :deep(.el-tabs__header) { margin-bottom: 24px; }
.detail-tabs :deep(.el-tabs__item) { height: 54px; font-size: 15px; }
.detail-tabs :deep(.el-tabs__content) { overflow: hidden; }
.info-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 32px; }
.info-section { padding: 0 0 24px; margin-bottom: 24px; border-bottom: 1px solid var(--el-border-color-lighter); min-width: 0; }
.info-section h2 { margin-bottom: 16px; }
dl { margin: 0; }
dl > div { display: grid; grid-template-columns: 110px minmax(0, 1fr); gap: 16px; padding: 8px 0; font-size: 14px; }
dt { color: var(--el-text-color-regular); } dd { margin: 0; overflow-wrap: anywhere; }
.tunnel-addresses { display: flex; flex-direction: column; gap: 8px; }
.tunnel-address { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; min-width: 0; }
.tunnel-address code { font-size: 13px; overflow-wrap: anywhere; }
.tunnel-address :deep(.el-button) { min-width: 36px; min-height: 36px; padding: 6px; }
.metadata-list { display: flex; flex-wrap: wrap; gap: 10px; }
.metadata-item { display: inline-flex; align-items: center; flex-wrap: wrap; gap: 8px; padding: 8px 12px; background: var(--el-fill-color-light); border: 1px solid var(--el-border-color-lighter); border-radius: 6px; font-size: 12px; overflow-wrap: anywhere; max-width: 100%; }
.metadata-item b { font-weight: 500; }
.section-heading, .table-toolbar { display: flex; justify-content: space-between; align-items: center; gap: 16px; flex-wrap: wrap; margin-bottom: 20px; }
.section-heading p { margin: 6px 0 0; line-height: 1.6; font-size: 13px; color: var(--el-text-color-regular); }
.allocation-grid { margin-bottom: 28px; }
.allocation-card { padding: 16px; border-radius: 8px; border: 1px solid var(--el-border-color-light); background: var(--el-fill-color-blank); }
.allocation-card > span { font-size: 13px; color: var(--el-text-color-regular); }
.allocation-card > div:not(.allocation-track) { display: flex; align-items: baseline; justify-content: space-between; flex-wrap: wrap; gap: 8px; margin: 12px 0; font-variant-numeric: tabular-nums; }
.allocation-card strong { font-size: 21px; font-weight: 600; }
.allocation-card small { display: block; font-size: 12px; line-height: 1.5; color: var(--el-text-color-regular); margin-top: 10px; }
.allocation-track { height: 5px; background: var(--el-fill-color); border-radius: 3px; overflow: hidden; }
.allocation-track div { height: 100%; background: var(--el-color-primary); }
.overcommitted .allocation-track div { background: var(--el-color-warning); }
.search-input { width: min(320px, 100%); }
.muted { color: var(--el-text-color-regular); font-size: 13px; line-height: 1.6; }
.count { font-size: 13px; font-weight: 400; margin-left: 6px; color: var(--el-text-color-regular); }
.pod-name { font-weight: 500; overflow-wrap: anywhere; line-height: 1.6; }
.namespace-name { overflow-wrap: anywhere; }
.resource-link { display: inline-block; max-width: 100%; color: var(--el-text-color-primary); text-decoration: underline; text-decoration-color: var(--el-color-primary); text-underline-offset: 4px; overflow-wrap: anywhere; line-height: 1.6; padding: 4px 0; }
.resource-link:hover { background: var(--el-fill-color-light); text-decoration-thickness: 2px; }
.resource-link:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: 2px; border-radius: 3px; }
.pod-secondary { color: var(--el-text-color-regular); font-size: 12px; line-height: 1.6; margin-top: 4px; }
.resource-value, .sort-header { display: flex; align-items: center; gap: 6px; min-height: 32px; border: 0; padding: 0; background: transparent; color: inherit; font: inherit; cursor: pointer; }
.sort-header:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: 2px; border-radius: 3px; }
.resource-percent { font-variant-numeric: tabular-nums; white-space: nowrap; }
.resource-percent { font-size: 12px; color: var(--el-text-color-regular); }
:deep(.el-table th.el-table__cell) { background: var(--el-fill-color-light); color: var(--el-text-color-regular); font-weight: 500; }
:deep(.el-table td.el-table__cell) { padding: 12px 0; }
.pagination { display: flex; flex-wrap: wrap; align-items: center; gap: 12px; justify-content: flex-end; margin-top: 20px; }
.page-size { width: 120px; }
.image-names { display: flex; flex-direction: column; gap: 6px; padding: 4px 0; }
.image-names code { font-family: var(--el-font-family); font-size: 13px; line-height: 1.7; overflow-wrap: anywhere; white-space: normal; }
.action-target { display: flex; flex-direction: column; gap: 8px; padding: 16px; background: var(--el-fill-color-light); border-radius: 8px; margin-bottom: 20px; }
.action-target span { font-size: 12px; color: var(--el-text-color-regular); }
.action-target strong { overflow-wrap: anywhere; }
.dialog-help { color: var(--el-text-color-regular); line-height: 1.7; }
.action-error { margin-top: 16px; }
:deep(.el-tag) { --el-tag-text-color: var(--el-text-color-regular); }
:deep(.el-button--danger.is-plain), :deep(.el-button--warning.is-plain) { --el-button-text-color: var(--el-text-color-primary); --el-button-hover-text-color: var(--el-text-color-primary); --el-button-hover-bg-color: var(--el-fill-color-light); }
:deep(.el-alert__title), :deep(.el-alert__description) { color: var(--el-text-color-primary); }
:deep(.el-dialog__footer .el-button--danger) { --el-button-bg-color: var(--el-text-color-primary); --el-button-border-color: var(--el-text-color-primary); --el-button-text-color: var(--el-bg-color); --el-button-hover-bg-color: var(--el-text-color-regular); --el-button-hover-border-color: var(--el-text-color-regular); --el-button-hover-text-color: var(--el-bg-color); }
:deep(.el-checkbox) { height: auto; min-height: 36px; margin-top: 12px; align-items: flex-start; }
:deep(.el-checkbox__label) { white-space: normal; line-height: 1.6; }
@media (max-width: 1100px) { .stats-grid, .allocation-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@media (max-width: 640px) {
  .node-detail-container { gap: 12px; }
  .node-header { padding: 16px; }
  .header-toolbar { gap: 16px; }
  .header-actions { width: 100%; }
  .header-actions :deep(.el-button) { min-height: 36px; }
  .node-emblem { display: none; }
  h1 { font-size: 20px; }
  .stat-card { padding: 14px; }
  .stat-card > strong { font-size: 24px; }
  .stats-grid, .allocation-grid { gap: 10px; }
  .detail-panel { padding: 0 12px 16px; }
  .info-grid { grid-template-columns: 1fr; gap: 0; }
  .allocation-card { padding: 12px; }
  .allocation-card strong { font-size: 18px; }
  .table-toolbar { align-items: stretch; }
  .search-input { width: 100%; }
  .resource-link { min-height: 44px; display: inline-flex; align-items: center; box-sizing: border-box; }
  .tunnel-address :deep(.el-button) { min-width: 44px; min-height: 44px; }
  .pagination { justify-content: center; }
  .pagination :deep(.el-pagination) { flex-wrap: wrap; gap: 8px; justify-content: center; }
  .pagination .page-size { display: none; }
  .detail-tabs :deep(.el-table__fixed-right) { box-shadow: none; }
}
</style>
