<template>
  <div class="cluster-workbench">
    <header class="cluster-heading">
      <div class="heading-main">
        <el-button class="back-action" :icon="ArrowLeft" aria-label="返回集群列表" @click="router.push('/kubernetes/clusters')" />
        <div class="heading-identity">
          <div class="heading-title">
            <h1>{{ info?.alias || info?.name || '集群详情' }}</h1>
            <el-tag :type="connectionState.tone" effect="light">{{ connectionState.label }}</el-tag>
          </div>
          <div class="heading-meta">
            <span>{{ info?.version || '版本未获取' }}</span>
            <span v-if="info?.provider">{{ providerLabel(info.provider) }}</span>
            <button v-if="apiEndpoint" class="endpoint-copy" type="button" :title="`复制 ${apiEndpoint}`" @click="copyText(apiEndpoint)">
              {{ apiEndpoint }}<el-icon><CopyDocument /></el-icon>
            </button>
          </div>
        </div>
      </div>
      <div class="heading-actions">
        <span class="refresh-status" aria-live="polite">{{ refreshStatus }}</span>
        <el-button type="primary" :icon="Refresh" :loading="refreshing" @click="refresh">刷新</el-button>
      </div>
    </header>

    <div v-if="errors.info" class="section-error" role="alert">
      <span>{{ errors.info }}</span><el-button @click="refresh">重试</el-button>
    </div>
    <template v-else>
      <section class="cluster-metrics" aria-label="集群资源概况">
        <button type="button" class="cluster-metric metric-link" @click="selectTab('nodes')">
          <span class="metric-label">节点就绪<el-icon><ArrowRight /></el-icon></span>
          <strong>{{ nodeReadyLabel }}</strong>
          <span class="metric-caption" :class="{ 'attention-text': unreadyNodes > 0 }">{{ nodeSummary }}</span>
        </button>
        <button type="button" class="cluster-metric metric-link" :disabled="!info" @click="openWorkloads('deployments')">
          <span class="metric-label">工作负载<el-icon><ArrowRight /></el-icon></span>
          <strong>{{ statCount('workloadCount', 'workloadCountAvailable') }}</strong>
          <span class="metric-caption">工作负载管理</span>
        </button>
        <button type="button" class="cluster-metric metric-link" :disabled="!info" @click="openWorkloads('pods')">
          <span class="metric-label">Pod 总数<el-icon><ArrowRight /></el-icon></span>
          <strong>{{ statCount('podCount', 'podCountAvailable') }}</strong>
          <span class="metric-caption">查看 Pod</span>
        </button>
        <article v-for="metric in resourceMetrics" :key="metric.label" class="cluster-metric">
          <span class="metric-label">{{ metric.label }}</span>
          <strong :class="{ 'metric-unavailable': !metric.available }">{{ metric.value }}</strong>
          <el-progress v-if="metric.available" :percentage="metric.progress" :show-text="false" :stroke-width="5" color="#3b82f6" />
          <span class="metric-caption">{{ metric.detail }}</span>
        </article>
      </section>
      <div v-if="errors.stats" class="section-error compact" role="alert">
        <span>{{ errors.stats }}</span><el-button link type="primary" @click="retry('stats')">重试</el-button>
      </div>

      <nav class="cluster-tab-list" role="tablist" aria-label="集群详情视图">
        <button v-for="(tab, index) in tabOptions" :id="`cluster-tab-${tab.value}`" :key="tab.value" type="button" role="tab" :aria-selected="activeTab === tab.value" :aria-controls="`cluster-panel-${tab.value}`" :tabindex="activeTab === tab.value ? 0 : -1" @click="selectTab(tab.value)" @keydown="handleTabKeydown($event, index)">{{ tab.label }}</button>
      </nav>

      <div v-if="activeTab === 'overview'" class="overview-content" id="cluster-panel-overview" role="tabpanel" aria-labelledby="cluster-tab-overview">
        <div class="overview-grid">
          <section class="cluster-panel">
            <div class="panel-heading"><h2>控制平面</h2><span>{{ components?.components?.length ? `${components.components.length} 个组件` : '' }}</span></div>
            <div v-if="errors.components" class="section-error" role="alert"><span>{{ errors.components }}</span><el-button link type="primary" @click="retry('components')">重试</el-button></div>
            <el-skeleton v-else-if="loading.info || loading.components" class="panel-skeleton" :rows="4" animated />
            <template v-else-if="components">
              <div v-if="components.components?.length" class="control-plane-list">
                <div v-for="component in components.components" :key="component.name" class="control-plane-row">
                  <span>{{ component.name }}</span><span class="component-version">{{ component.version || '—' }}</span>
                  <el-tag size="small" :type="componentTone(component.status)">{{ componentStatus(component.status) }}</el-tag>
                </div>
              </div>
              <p v-else class="quiet-state">暂无组件状态</p>
              <dl class="runtime-details">
                <div><dt>容器运行时</dt><dd>{{ components.runtime?.containerRuntime || '未获取' }}</dd></div>
                <div><dt>Kubelet 版本</dt><dd>{{ components.runtime?.version || '未获取' }}</dd></div>
              </dl>
            </template>
            <p v-else class="quiet-state">组件信息未获取</p>
          </section>

          <section class="cluster-panel">
            <div class="panel-heading"><h2>最近警告</h2><el-button link type="primary" @click="selectTab('events')">查看事件<el-icon><ArrowRight /></el-icon></el-button></div>
            <div v-if="errors.events" class="section-error" role="alert"><span>{{ errors.events }}</span><el-button link type="primary" @click="retry('events')">重试</el-button></div>
            <el-skeleton v-else-if="loading.info || loading.events" class="panel-skeleton" :rows="4" animated />
            <div v-else-if="recentWarnings.length" class="warning-list">
              <button v-for="event in recentWarnings" :key="warningKey(event)" type="button" class="warning-row" @click="selectTab('events')">
                <div class="warning-title"><span>{{ event.reason || '警告' }}</span><time>{{ formatTime(event.lastTimestamp) }}</time></div>
                <p>{{ event.message }}</p>
                <div class="warning-context"><span>{{ event.involvedObject?.namespace ? `${event.involvedObject.namespace} / ` : '' }}{{ event.involvedObject?.name || event.source || '集群' }}</span><span>{{ event.count || 1 }} 次</span></div>
              </button>
              <div class="warning-footer">最近 {{ events.length }} 条事件</div>
            </div>
            <div v-else class="no-warnings"><el-icon><CircleCheck /></el-icon><span>最近事件中暂无警告</span></div>
          </section>
        </div>

        <section class="cluster-panel configuration-panel">
          <div class="panel-heading"><h2>基础信息</h2></div>
          <dl class="configuration-grid">
            <div><dt>集群名称</dt><dd>{{ info?.name || '—' }}</dd></div>
            <div><dt>别名</dt><dd>{{ info?.alias || '—' }}</dd></div>
            <div><dt>区域</dt><dd>{{ info?.region || '—' }}</dd></div>
            <div><dt>创建时间</dt><dd>{{ formatTime(info?.createdAt) }}</dd></div>
            <div class="wide-field" v-if="info?.description"><dt>备注</dt><dd>{{ info.description }}</dd></div>
          </dl>
          <div class="configuration-divider" />
          <div class="panel-heading network-heading"><h2>网络配置</h2><el-button v-if="apiEndpoint" link type="primary" @click="copyText(apiEndpoint)">复制 API 地址</el-button></div>
          <div v-if="errors.network" class="section-error" role="alert"><span>{{ errors.network }}</span><el-button link type="primary" @click="retry('network')">重试</el-button></div>
          <el-skeleton v-else-if="loading.info || loading.network" class="panel-skeleton" :rows="2" animated />
          <dl v-else class="configuration-grid network-grid">
            <div><dt>Service CIDR</dt><dd>{{ network?.serviceCIDR || '未获取' }}</dd></div>
            <div><dt>Pod CIDR</dt><dd>{{ network?.podCIDR || '未获取' }}</dd></div>
            <div><dt>网络插件</dt><dd>{{ network?.networkPlugin || '未获取' }}</dd></div>
            <div><dt>Proxy 模式</dt><dd>{{ network?.proxyMode || '未获取' }}</dd></div>
            <div><dt>DNS 服务</dt><dd>{{ network?.dnsService || '未获取' }}</dd></div>
          </dl>
        </section>
      </div>

      <section v-else-if="activeTab === 'nodes'" class="cluster-panel tab-panel" id="cluster-panel-nodes" role="tabpanel" aria-labelledby="cluster-tab-nodes">
        <div class="panel-heading"><h2>节点</h2><span v-if="!loading.nodes && !errors.nodes">共 {{ nodes.length }} 个</span></div>
        <ClusterNodesPanel :key="clusterId" :cluster-id="clusterId" :nodes="nodes" :loading="loading.info || loading.nodes" :error="errors.nodes" @retry="retry('nodes')" />
      </section>

      <div v-else-if="activeTab === 'storage'" class="storage-content" id="cluster-panel-storage" role="tabpanel" aria-labelledby="cluster-tab-storage">
        <section class="cluster-panel">
          <div class="panel-heading"><h2>存储概况</h2><el-button type="primary" plain @click="openStorage()">存储工作台</el-button></div>
          <div v-if="errors.storage" class="section-error" role="alert"><span>{{ errors.storage }}</span><el-button link type="primary" @click="retry('storage')">重试</el-button></div>
          <el-skeleton v-else-if="loading.info || loading.storage" class="panel-skeleton" :rows="3" animated />
          <template v-else-if="storage">
            <div class="storage-metrics">
              <button v-for="item in storageMetrics" :key="item.label" type="button" @click="openStorage(item.query)"><span>{{ item.label }}</span><strong :class="item.tone">{{ item.value }}</strong></button>
            </div>
            <div class="storage-footnote"><span>用量采集 <el-tag size="small" type="info">{{ storageUsageLabel }}</el-tag></span><button type="button" class="inline-link" @click="openStorage({ usage: 'missing' })">未采集 {{ storage.summary.uncollectedPVCCount }} 个 PVC</button></div>
            <el-alert v-if="storage.degraded" class="storage-notice" type="warning" :closable="false" title="部分存储信息不可用" show-icon />
          </template>
          <p v-else class="quiet-state">存储信息未获取</p>
        </section>
        <section class="cluster-panel">
          <div class="panel-heading"><h2>存储类</h2><el-button link type="primary" @click="openStorage({ tab: 'policies' })">管理存储类</el-button></div>
          <div v-if="errors.components" class="section-error" role="alert"><span>{{ errors.components }}</span><el-button link type="primary" @click="retry('components')">重试</el-button></div>
          <el-table v-else :data="components?.storage || []" v-loading="loading.info || loading.components" empty-text="暂无存储类">
            <el-table-column prop="name" label="名称" min-width="180"><template #default="{ row }"><button type="button" class="inline-link" @click="openStorage({ storageClass: row.name })">{{ row.name }}</button></template></el-table-column>
            <el-table-column prop="provisioner" label="驱动" min-width="300" show-overflow-tooltip />
            <el-table-column label="回收策略" width="150"><template #default="{ row }"><el-tag type="info" size="small">{{ row.reclaimPolicy || '未获取' }}</el-tag></template></el-table-column>
          </el-table>
        </section>
      </div>

      <section v-else class="cluster-panel tab-panel" id="cluster-panel-events" role="tabpanel" aria-labelledby="cluster-tab-events">
        <div class="panel-heading"><h2>集群事件</h2><span>最近 50 条</span></div>
        <ClusterEventsPanel :key="clusterId" :cluster-id="clusterId" :events="events" :loading="loading.info || loading.events" :error="errors.events" @retry="retry('events')" />
      </section>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { ArrowLeft, ArrowRight, CircleCheck, CopyDocument, Refresh } from '@element-plus/icons-vue'
import type { EventInfo } from '@/api/kubernetes'
import ClusterNodesPanel from './cluster-detail/ClusterNodesPanel.vue'
import ClusterEventsPanel from './cluster-detail/ClusterEventsPanel.vue'
import { useClusterDetail } from './cluster-detail/useClusterDetail'

const route = useRoute(), router = useRouter()
const clusterId = computed(() => Number(route.params.id))
const { info, stats, nodes, events, network, components, storage, loading, errors, refreshing, updatedAt, refresh, retry } = useClusterDetail(clusterId)
const tabOptions = [{ value: 'overview', label: '概览' }, { value: 'nodes', label: '节点' }, { value: 'storage', label: '存储' }, { value: 'events', label: '事件' }]
const tabs = tabOptions.map(tab => tab.value)
const activeTab = computed(() => typeof route.query.tab === 'string' && tabs.includes(route.query.tab) ? route.query.tab : 'overview')
async function selectTab(tab: string) {
  if (tabs.includes(tab)) await router.replace({ query: { ...route.query, tab } })
}
async function handleTabKeydown(event: KeyboardEvent, index: number) {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  event.preventDefault()
  const next = event.key === 'Home' ? 0 : event.key === 'End' ? tabs.length - 1 : (index + (event.key === 'ArrowRight' ? 1 : -1) + tabs.length) % tabs.length
  const tab = tabs[next]!
  await selectTab(tab)
  await nextTick()
  document.getElementById(`cluster-tab-${tab}`)?.focus()
}
const apiEndpoint = computed(() => info.value?.apiEndpoint || network.value?.apiServerAddress || '')
const connectionState = computed(() => {
  if (loading.info) return { label: '加载中', tone: 'info' as const }
  if (errors.info) return { label: '信息不可用', tone: 'info' as const }
  if (info.value?.status === 1) return { label: '连接正常', tone: 'success' as const }
  if (info.value?.status === 2) return { label: '连接失败', tone: 'danger' as const }
  return { label: '连接状态未知', tone: 'info' as const }
})
const refreshStatus = computed(() => refreshing.value ? '正在更新' : updatedAt.value ? `更新于 ${formatTime(updatedAt.value, true)}` : info.value ? '部分信息未获取' : '')
const nodeReadyCount = computed(() => nodes.value.filter(node => node.status === 'Ready').length)
const unreadyNodes = computed(() => errors.nodes || loading.nodes || loading.info ? 0 : nodes.value.length - nodeReadyCount.value)
const nodeReadyLabel = computed(() => loading.info || loading.nodes ? '—' : errors.nodes ? '未获取' : `${nodeReadyCount.value} / ${nodes.value.length}`)
const nodeSummary = computed(() => loading.info || loading.nodes ? '加载中' : errors.nodes ? '节点列表不可用' : unreadyNodes.value ? `${unreadyNodes.value} 个节点未就绪` : nodes.value.length ? '全部就绪' : '暂无节点')
function statCount(key: 'workloadCount' | 'podCount', available: 'workloadCountAvailable' | 'podCountAvailable') {
  if (loading.info || loading.stats) return '—'
  return stats.value?.[available] === true && Number.isFinite(stats.value[key]) ? stats.value[key] : '未获取'
}
function formatBytes(bytes?: number) {
  if (bytes == null || !Number.isFinite(bytes) || bytes < 0) return '—'
  if (bytes === 0) return '0 B'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  const index = Math.max(0, Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1))
  return `${Number((bytes / 1024 ** index).toFixed(2))} ${units[index]}`
}
const resourceMetrics = computed(() => {
  const value = stats.value
  return ['cpu', 'memory'].map(kind => {
    const isCPU = kind === 'cpu'
    const percent = isCPU ? value?.cpuUsage : value?.memoryUsage
    const available = (isCPU ? value?.cpuMetricsAvailable : value?.memoryMetricsAvailable) === true && Number.isFinite(percent)
    const pending = loading.info || loading.stats
    return {
      label: isCPU ? 'CPU 使用率' : '内存使用率', available,
      value: pending ? '—' : available ? `${Number(percent!.toFixed(1))}%` : '未采集',
      progress: available ? Math.min(100, Math.max(0, percent!)) : 0,
      detail: pending ? '加载中' : available ? isCPU ? `${value!.cpuUsed.toFixed(2)} / ${value!.cpuAllocatable.toFixed(2)} 核可分配` : `${formatBytes(value!.memoryUsed)} / ${formatBytes(value!.memoryAllocatable)} 可分配` : errors.stats ? '资源统计不可用' : '暂无完整有效采样'
    }
  })
})
const recentWarnings = computed(() => {
  const unique = new Map<string, EventInfo>()
  for (const event of [...events.value].filter(item => item.type === 'Warning').sort((a, b) => eventTime(b.lastTimestamp) - eventTime(a.lastTimestamp))) {
    const key = warningKey(event)
    if (!unique.has(key)) unique.set(key, event)
  }
  return [...unique.values()].slice(0, 3)
})
function warningKey(event: EventInfo) { return JSON.stringify([event.involvedObject?.kind, event.involvedObject?.namespace, event.involvedObject?.name, event.reason, event.type]) }
function eventTime(value?: string) { const time = value ? new Date(value).getTime() : 0; return Number.isFinite(time) ? time : 0 }
function formatTime(value?: string, timeOnly = false) {
  if (!value) return '—'
  const date = new Date(value)
  if (!Number.isFinite(date.getTime())) return value
  return new Intl.DateTimeFormat('zh-CN', { ...(timeOnly ? {} : { year: 'numeric', month: '2-digit', day: '2-digit' } as const), hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false }).format(date).replace(/\//g, '-')
}
function providerLabel(value: string) { return ({ native: '自建集群', aliyun: '阿里云 ACK', tencent: '腾讯云 TKE', aws: 'AWS EKS' } as Record<string, string>)[value] || value }
function componentTone(value: string) { return value === 'Running' ? 'success' : ['Failed', 'Error', 'CrashLoopBackOff'].includes(value) ? 'danger' : value && value !== 'Unknown' ? 'warning' : 'info' }
function componentStatus(value: string) { return ({ Running: '运行中', Pending: '等待中', Failed: '异常', Unknown: '未知' } as Record<string, string>)[value] || value || '未知' }
function openWorkloads(tab: string) { void router.push({ path: '/kubernetes/workloads', query: { clusterId: String(clusterId.value), namespace: '', name: '', tab } }) }
function openStorage(query: Record<string, string> = {}) {
  void router.push({ path: '/kubernetes/storage', query: { clusterId: String(clusterId.value), tab: 'volumes', volumeType: 'pvc', attention: 'false', namespace: '', q: '', status: '', usage: '', storageClass: '', ...query } })
}
const storageUsageLabel = computed(() => ({ collected: '已采集', partial: '部分采集', error: '采集异常' } as Record<string, string>)[storage.value?.dataSources?.metrics || ''] || '未采集')
const storageMetrics = computed(() => {
  const summary = storage.value?.summary
  if (!summary) return []
  const risk = storage.value?.riskSummary?.riskObjectCount ?? summary.riskVolumeCount
  return [
    { label: 'PV', value: summary.pvCount, query: { volumeType: 'pv' }, tone: '' },
    { label: 'PVC', value: summary.pvcCount, query: { volumeType: 'pvc' }, tone: '' },
    { label: '已绑定 PVC', value: summary.boundPVCCount, query: { status: 'Bound' }, tone: '' },
    { label: '待绑定 PVC', value: summary.pendingPVCCount, query: { status: 'Pending' }, tone: summary.pendingPVCCount ? 'attention-text' : '' },
    { label: '申请容量', value: formatBytes(summary.totalRequestedBytes), query: {}, tone: '' },
    { label: '风险对象', value: risk, query: { attention: 'true' }, tone: risk ? 'danger-text' : '' }
  ] as { label: string; value: string | number; query: Record<string, string>; tone: string }[]
})
async function copyText(value: string) {
  try {
    if (navigator.clipboard && window.isSecureContext) await navigator.clipboard.writeText(value)
    else {
      const field = document.createElement('textarea')
      field.value = value; field.style.position = 'fixed'; field.style.left = '-9999px'; document.body.appendChild(field)
      try { field.select(); if (!document.execCommand('copy')) throw new Error('copy failed') } finally { field.remove() }
    }
    ElMessage.success('已复制')
  } catch { ElMessage.error('复制失败，请手动复制') }
}
watch(clusterId, () => { if (activeTab.value !== 'overview') selectTab('overview') })
</script>

<style scoped>
.cluster-workbench {
  --cluster-text: #1f2937; --cluster-muted: #526174; --cluster-border: #e3e9f1; --cluster-blue: #2563eb;
  --k8s-action: #2563eb; --k8s-action-hover: #1d4ed8; --el-color-primary: #2563eb;
  --el-color-primary-light-3: #6693f2; --el-color-primary-light-5: #a3bff7; --el-color-primary-light-7: #cbdcfc; --el-color-primary-light-9: #eff5ff;
  --el-color-success: #23844d; --el-color-success-light-9: #eff9f2; --el-color-success-light-8: #d9efdf;
  --el-color-warning: #a86509; --el-color-warning-light-9: #fff8eb; --el-color-warning-light-8: #f5e5c6;
  --el-color-danger: #d13939; --el-color-danger-light-9: #fff2f2; --el-color-danger-light-8: #f7dada;
  --el-color-info: #637184; --el-text-color-primary: #1f2937; --el-text-color-regular: #526174;
  min-width: 0; color: var(--cluster-text); background: #f5f7fb; font-size: 14px; line-height: 1.5; padding: 4px;
}
.cluster-workbench button, .cluster-workbench a { font: inherit; }
.cluster-workbench button:focus-visible, .cluster-workbench a:focus-visible { outline: 2px solid var(--cluster-blue); outline-offset: 3px; }
.cluster-heading { display: flex; align-items: center; justify-content: space-between; gap: 20px; padding: 18px 20px; margin-bottom: 16px; background: #fff; border: 1px solid var(--cluster-border); border-radius: 8px; }
.heading-main { display: flex; align-items: center; gap: 16px; min-width: 0; }
.heading-identity { min-width: 0; }
.heading-title { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.heading-title h1 { margin: 0; font-size: 23px; line-height: 32px; font-weight: 650; overflow-wrap: anywhere; }
.heading-meta { display: flex; align-items: center; gap: 16px; flex-wrap: wrap; margin-top: 6px; color: var(--cluster-muted); }
.back-action { width: 34px; height: 34px; flex-shrink: 0; padding: 0; }
.endpoint-copy { border: 0; padding: 0; background: transparent; display: inline-flex; align-items: center; gap: 8px; color: var(--cluster-muted); text-align: left; overflow-wrap: anywhere; cursor: pointer; }
.endpoint-copy:hover { color: var(--cluster-blue); }
.heading-actions { display: flex; align-items: center; gap: 16px; flex-shrink: 0; }
.refresh-status { color: var(--cluster-muted); font-size: 13px; min-width: 105px; text-align: right; }
.cluster-metrics { display: grid; grid-template-columns: repeat(5, minmax(0, 1fr)); border: 1px solid var(--cluster-border); border-radius: 8px; background: #fff; overflow: hidden; margin-bottom: 16px; }
.cluster-metric { display: flex; flex-direction: column; align-items: stretch; min-width: 0; padding: 18px 20px; gap: 6px; text-align: left; border: 0; background: #fff; color: var(--cluster-text); }
.cluster-metric + .cluster-metric { border-left: 1px solid var(--cluster-border); }
.metric-link { cursor: pointer; }.metric-link:hover:not(:disabled) { background: #f8faff; }.metric-link:disabled { cursor: default; }
.metric-label { display: flex; align-items: center; justify-content: space-between; color: var(--cluster-muted); }
.metric-label .el-icon { color: #6b7c91; }
.cluster-metric strong { font-size: 28px; line-height: 38px; font-weight: 600; font-variant-numeric: tabular-nums; }
.cluster-metric .metric-unavailable { font-size: 23px; color: var(--cluster-muted); }
.metric-caption { color: var(--cluster-muted); font-size: 13px; line-height: 20px; margin-top: auto; }
.cluster-metric :deep(.el-progress) { margin: 1px 0 3px; }
.cluster-tab-list { display: flex; gap: 28px; border-bottom: 1px solid var(--cluster-border); margin-bottom: 16px; padding: 0 4px; }
.cluster-tab-list button { min-height: 44px; padding: 0 12px; border: 0; border-bottom: 2px solid transparent; background: transparent; color: var(--cluster-muted); font-size: 15px; cursor: pointer; }
.cluster-tab-list button[aria-selected='true'] { color: var(--cluster-blue); font-weight: 600; border-bottom-color: var(--cluster-blue); }
.cluster-tab-list button:hover { color: var(--cluster-blue); }
.overview-content, .storage-content { display: flex; flex-direction: column; gap: 16px; }
.overview-grid { display: grid; grid-template-columns: minmax(0, 0.9fr) minmax(0, 1.1fr); gap: 16px; }
.cluster-panel { min-width: 0; padding: 20px; background: #fff; border: 1px solid var(--cluster-border); border-radius: 8px; }
.panel-heading { display: flex; align-items: center; justify-content: space-between; gap: 14px; margin-bottom: 16px; min-height: 28px; }
.panel-heading h2 { margin: 0; font-size: 16px; font-weight: 600; color: var(--cluster-text); }
.panel-heading > span { color: var(--cluster-muted); font-size: 13px; }
.panel-heading .el-button { margin: 0; }.panel-heading .el-button .el-icon { margin-left: 4px; }
.control-plane-row { display: grid; grid-template-columns: minmax(0, 1fr) minmax(90px, 0.6fr) auto; align-items: center; gap: 12px; min-height: 44px; border-bottom: 1px solid #edf0f5; }
.control-plane-row:last-child { border-bottom: 0; }.component-version { color: var(--cluster-muted); }
.runtime-details { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; margin: 16px 0 0; padding-top: 16px; border-top: 1px solid var(--cluster-border); }
.runtime-details dt, .configuration-grid dt { margin-bottom: 5px; color: var(--cluster-muted); }
.runtime-details dd, .configuration-grid dd { margin: 0; overflow-wrap: anywhere; font-weight: 500; }
.warning-list { display: flex; flex-direction: column; }
.warning-row { display: block; width: 100%; background: #fff; color: var(--cluster-text); padding: 12px 0; border: 0; border-bottom: 1px solid #edf0f5; text-align: left; cursor: pointer; }
.warning-row:first-child { padding-top: 0; }.warning-row:hover { background: #f8faff; }
.warning-title { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; }.warning-title > span { color: #9b600e; font-weight: 600; }
.warning-title time { flex-shrink: 0; font-size: 13px; color: var(--cluster-muted); }
.warning-row p { margin: 7px 0; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; overflow-wrap: anywhere; line-height: 1.6; }
.warning-context { display: flex; justify-content: space-between; gap: 10px; font-size: 13px; color: var(--cluster-muted); }.warning-context > span:first-child { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }.warning-context > span:last-child { flex-shrink: 0; }
.warning-footer { text-align: right; margin-top: 12px; font-size: 13px; color: var(--cluster-muted); }
.no-warnings { min-height: 215px; display: flex; align-items: center; justify-content: center; gap: 10px; color: var(--cluster-muted); }.no-warnings .el-icon { font-size: 22px; color: #23844d; }
.configuration-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 16px 24px; margin: 0; }.configuration-grid .wide-field { grid-column: 1 / -1; }
.configuration-divider { height: 1px; margin: 20px 0 16px; background: var(--cluster-border); }.network-grid { grid-template-columns: repeat(5, minmax(0, 1fr)); }
.section-error { padding: 18px; display: flex; align-items: center; justify-content: space-between; gap: 16px; background: #fff8eb; border-radius: 6px; color: #84530b; }.section-error.compact { margin-bottom: 12px; padding: 10px 16px; }
.panel-skeleton { padding: 12px 0; }.quiet-state { color: var(--cluster-muted); padding: 24px 0; text-align: center; }
.storage-metrics { display: grid; grid-template-columns: repeat(6, minmax(0, 1fr)); gap: 12px; }.storage-metrics button { border: 1px solid var(--cluster-border); border-radius: 6px; background: #fff; padding: 16px; text-align: left; cursor: pointer; color: var(--cluster-text); }.storage-metrics button:hover { background: #f8faff; border-color: #b7cef5; }.storage-metrics span { display: block; color: var(--cluster-muted); margin-bottom: 8px; }.storage-metrics strong { font-size: 24px; font-weight: 600; font-variant-numeric: tabular-nums; }
.storage-footnote { display: flex; align-items: center; flex-wrap: wrap; gap: 24px; margin-top: 18px; color: var(--cluster-muted); }.storage-footnote .el-tag { margin-left: 8px; }.storage-notice { margin-top: 16px; }
.inline-link { padding: 0; border: 0; background: transparent; color: var(--cluster-blue); cursor: pointer; text-align: left; }.inline-link:hover { text-decoration: underline; }
.attention-text { color: #a86509; }.danger-text { color: #d13939; }
.cluster-workbench :deep(.el-table) { --el-table-header-bg-color: #f5f7fb; --el-table-header-text-color: #526174; --el-table-text-color: #334155; --el-table-border-color: #e8edf4; --el-table-row-hover-bg-color: #f8faff; font-size: 14px; }
.cluster-workbench :deep(.el-table__cell) { padding: 13px 0; }.cluster-workbench :deep(.el-tag) { font-size: 13px; }
.cluster-workbench :deep(.el-button) { min-height: 32px; box-shadow: none; }.cluster-workbench :deep(.el-button + .el-button) { margin-left: 0; }
.cluster-workbench :deep(.el-button.is-link) { color: var(--cluster-blue); }.cluster-workbench :deep(.el-button--primary.is-plain) { background: #eff5ff !important; color: var(--cluster-blue) !important; border-color: #c7d9fc !important; }
@media (max-width: 1200px) { .heading-actions { gap: 10px; }.refresh-status { display: none; }.cluster-metric { padding: 16px 14px; }.storage-metrics { grid-template-columns: repeat(3, minmax(0, 1fr)); }.network-grid { grid-template-columns: repeat(3, minmax(0, 1fr)); } }
@media (max-width: 900px) { .overview-grid { grid-template-columns: 1fr; }.cluster-heading { align-items: flex-start; }.heading-meta { gap: 8px 14px; }.configuration-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }.cluster-metrics { grid-template-columns: repeat(3, minmax(0, 1fr)); }.cluster-metric:nth-child(4) { border-left: 0; }.cluster-metric:nth-child(n+4) { border-top: 1px solid var(--cluster-border); } }
@media (max-width: 600px) { .cluster-workbench { padding: 0; }.cluster-heading { padding: 14px; gap: 10px; }.heading-main { gap: 10px; align-items: flex-start; }.heading-title h1 { font-size: 20px; }.heading-actions .el-button { min-width: 34px; }.endpoint-copy { font-size: 13px; }.cluster-metrics { grid-template-columns: repeat(2, minmax(0, 1fr)); }.cluster-metric:nth-child(n) { border-left: 0; }.cluster-metric:nth-child(even) { border-left: 1px solid var(--cluster-border); }.cluster-metric:nth-child(n+3) { border-top: 1px solid var(--cluster-border); }.cluster-metric:last-child { grid-column: 1 / -1; }.cluster-panel { padding: 14px; }.storage-metrics { grid-template-columns: repeat(2, minmax(0, 1fr)); }.warning-title { flex-wrap: wrap; gap: 4px; }.runtime-details { grid-template-columns: 1fr; }.cluster-tab-list { gap: 12px; }.configuration-grid { gap: 16px; } }
</style>
