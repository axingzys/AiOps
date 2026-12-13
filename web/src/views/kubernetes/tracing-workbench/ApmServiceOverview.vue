<template>
  <div class="apm k8s-page-flow" data-testid="apm-overview">
    <KubernetesFilterBar as="form" aria-label="应用指标筛选" @submit.prevent="apply">
      <label>业务命名空间
        <el-input v-if="allowNamespaceInput" v-model="draftNamespace" :disabled="!ready" maxlength="63" placeholder="输入业务命名空间" aria-label="指标业务命名空间" />
        <el-select v-else :model-value="namespace || undefined" :disabled="!ready" filterable placeholder="选择业务命名空间" aria-label="指标业务命名空间" @change="changeNamespace">
          <el-option v-for="name in namespaces" :key="name" :value="name" :label="name" />
        </el-select>
      </label>
      <label v-if="serviceName && view !== 'topology'" class="apm-service-field">服务
        <el-select :model-value="currentService.key" :disabled="!authorized" filterable remote
          :remote-method="searchServiceOptions" :loading="switchLoading"
          aria-label="切换服务" @visible-change="openServiceOptions" @change="switchService">
          <el-option v-for="option in serviceOptions" :key="option.key" :value="option.key" :label="option.label" />
        </el-select>
        <span v-if="switchFailure" role="status" class="apm-error">{{ switchFailure }}</span>
      </label>
      <label>统计时段
        <el-select v-model="range" aria-label="统计时段" @change="changeRange">
          <el-option label="近 15 分钟" :value="15" /><el-option label="近 1 小时" :value="60" /><el-option label="近 24 小时" :value="1440" /><el-option label="自定义时段" :value="0" />
        </el-select>
      </label>
      <template v-if="range === 0">
        <label>开始时间（北京时间）<input type="datetime-local" step="1" v-model="draftStart" /></label>
        <label>结束时间（北京时间）<input type="datetime-local" step="1" v-model="draftEnd" /></label>
      </template>
      <label v-if="!serviceName && view !== 'topology'">服务名称<el-input v-model="draftSearch" clearable placeholder="搜索服务名" maxlength="256" aria-label="搜索服务名" /></label>
      <template #actions>
        <el-checkbox v-model="live" :disabled="!range || !namespace">每 30 秒刷新</el-checkbox>
        <el-button class="black-button" native-type="submit" :disabled="!ready || !requestedNamespace">查询</el-button>
      </template>
    </KubernetesFilterBar>
    <el-alert v-if="validation" type="warning" :title="validation" :closable="false" />
    <el-alert v-if="denied" type="error" :title="denied" :closable="false" show-icon />
    <section v-else-if="!ready || !namespace" class="apm-panel apm-empty" role="status">
      {{ !ready ? '正在读取可访问的集群和命名空间…' : allowNamespaceInput ? '当前连接未列出命名空间，请输入业务命名空间并按回车查询。' : '请选择业务命名空间以查看服务指标。' }}
    </section>

    <ApmTopology v-else-if="view === 'topology'" :cluster-id="clusterId" :query="serviceQuery" :depth="depth" :trace-ready="traceReady"
      :revision="revision + refreshKey" @select="(name, group) => emit('select', name, group)" @depth="emit('depth', $event)"
      @search="(edge, errorsOnly) => emit('searchTopology', edge, errorsOnly)"
      @open-service-view="openTopologyServiceView"
      @search-service-traces="searchTopologyServiceTraces"
      @open-trace="(traceId, spanId) => emit('openTrace', traceId, spanId)" />

    <template v-else-if="!serviceName">
      <section ref="listPanel" class="apm-panel" aria-label="服务列表" data-testid="apm-list">
        <header class="apm-panel-head">
          <h2>{{ listTitle }}
            <small v-if="services">{{ services.total }} 项</small>
          </h2>
          <span v-if="services?.lastObservedAt" class="apm-note">数据截至 {{ observedTime(services.lastObservedAt) }}</span>
        </header>
        <el-alert v-if="listFailure" type="error" :title="listFailure" :closable="false" show-icon><el-button link @click="reloadList">重试</el-button></el-alert>
        <p v-if="services?.coverage === 'stale'" class="apm-note apm-warn" role="status">指标采集中断，请核对最后成功时间。</p>
        <p v-for="warning in services?.warnings" :key="warning" class="apm-note" role="status">{{ warning }}</p>
        <div v-loading="listLoading" class="apm-scroll">
          <table class="apm-table">
            <thead><tr><th scope="col">服务名称</th>
              <th v-for="column in visibleColumns" :key="column.key" scope="col" :aria-sort="sort === column.key ? (order === 'asc' ? 'ascending' : 'descending') : 'none'">
                <button class="apm-column" type="button" @click="sortList(column.key)">{{ column.title }} <span aria-hidden="true">{{ sort === column.key ? (order === 'asc' ? '↑' : '↓') : '↕' }}</span></button>
              </th>
            </tr></thead>
            <tbody>
              <tr v-for="row in services?.items" :key="JSON.stringify([row.serviceNamespace,row.name])">
                <td><button type="button" class="apm-link" @click="openService(row)">{{ row.name }}</button>
                  <small v-if="row.serviceNamespace" class="apm-group">{{ row.serviceNamespace }}</small></td>
                <td v-for="column in visibleColumns" :key="column.key">
                  <span :class="{ 'apm-error': column.key === 'errorRate' && (row.errorRate ?? 0) > 0 }">{{ metric(row[column.key]) }}</span>
                  <small v-if="column.key === 'errorRate' && row.failedRequests != null" class="apm-group" title="按 Prometheus 抓取估算">{{ requestCount(row.failedRequests) }} 次失败</small>
                </td>
              </tr>
            </tbody>
          </table>
          <p v-if="!listLoading && !listFailure && !services?.items?.length" class="apm-empty">
            {{ view === 'browser' ? '本时段没有匹配的浏览器请求，可调整服务名或统计时段。' : '本时段没有匹配的服务指标，可调整服务名或统计时段。' }}
          </p>
        </div>
        <el-pagination v-if="services && services.total > pageSize" v-model:current-page="page" :page-size="pageSize" :total="services.total" layout="prev, pager, next" />
      </section>
    </template>

    <template v-else-if="view === 'service'">
      <section class="apm-panel" aria-label="服务详情" data-testid="apm-detail">
        <header class="apm-panel-head">
          <div>
            <button type="button" class="apm-link" @click="backToList">← 返回服务列表</button>
            <h2 class="apm-name">{{ serviceName }}</h2>
            <p class="apm-note">{{ namespace }}<template v-if="serviceNamespace && serviceNamespace !== namespace"> · {{ serviceNamespace }}</template> · {{ observedTime(start) }} 至 {{ observedTime(end) }}（北京时间）</p>
          </div>
          <div class="apm-entity-actions">
            <el-button data-testid="apm-service-ai-diagnose" class="black-button" @click="diagnoseCurrentService">✦ AI 全链路研判</el-button>
            <el-button data-testid="apm-service-ai-chat" @click="chatCurrentService">AI 深潜对话</el-button>
            <el-button v-if="traceReady" @click="emit('searchTrace')">查此服务的链路</el-button>
            <span v-else class="apm-note">链路查询尚未就绪</span>
          </div>
        </header>
        <el-alert v-if="detailFailure" type="error" :title="detailFailure" :closable="false" show-icon><el-button link @click="reloadDetail">重试</el-button></el-alert>
        <p v-if="detail?.coverage === 'stale'" class="apm-note apm-warn" role="status">指标采集中断<span v-if="detail.lastObservedAt">，数据截至 {{ observedTime(detail.lastObservedAt) }}</span></p>
        <p v-else-if="!detailLoading && !detailFailure && detail?.coverage === 'empty'" class="apm-note">本时段没有服务指标。</p>
        <p v-for="warning in detail?.warnings" :key="warning" class="apm-note" role="status">{{ warning }}</p>
        <dl v-loading="detailLoading" class="apm-summary">
          <div v-for="item in summaryColumns" :key="item.key">
            <dt :title="item.key === 'apdex' && detail?.apdexThresholdMs ? '满意响应阈值 ' + detail.apdexThresholdMs + ' ms' : undefined">{{ item.title }}</dt>
            <dd :class="{ 'apm-error': item.key === 'errorRate' && (detail?.summary?.failedRequests ?? 0) > 0 }">{{ metric(detail?.summary?.[item.key]) }} <small>{{ item.unit }}</small></dd>
            <dd v-if="item.key === 'errorRate' && detail?.summary?.failedRequests != null" class="apm-summary-note">
              <span title="按 Prometheus 抓取估算">{{ requestCount(detail.summary.failedRequests) }} 次失败 / {{ requestCount(detail.summary.requests) }} 次请求</span>
              <button v-if="traceReady && detail.summary.failedRequests > 0" class="apm-link" type="button" @click="emit('searchTrace', true)">查失败链路</button>
            </dd>
          </div>
        </dl>
      </section>
      <div class="apm-investigation">
        <ApmRankTable :key="serviceKey + '/overview'" kind="endpoints" :cluster-id="clusterId" :query="serviceQuery" :revision="revision + refreshKey"
          @select="emit('view', 'endpoints', $event)" @browse="emit('view', 'endpoints')" />
        <ApmTrends v-if="detail?.trends?.length" view="service" :window="detail.window" :points="detail.trends" />
      </div>
      <section aria-label="实例排行" data-testid="apm-instances">
        <el-alert v-if="rankingFailure" type="error" :title="rankingFailure" :closable="false" show-icon>
          <el-button link @click="reloadRankings">重试实例排行</el-button>
        </el-alert>
        <p v-for="warning in instanceRankings?.warnings" :key="warning" class="apm-note apm-rank-warning" role="status">{{ warning }}</p>
        <div v-loading="rankingLoading" class="apm-instance-ranks">
          <section v-for="rank in instanceRanks" :key="rank.key" class="apm-panel">
            <header class="apm-panel-head">
              <h3>{{ rank.title }}</h3>
              <button type="button" class="apm-link apm-note" @click="emit('view', 'instances')">查看全部</button>
            </header>
            <ol v-if="instanceRankings?.rankings[rank.key]?.length" class="apm-instance-list">
              <li v-for="instance in instanceRankings.rankings[rank.key]" :key="instance.name">
                <button type="button" class="apm-link" @click="emit('view', 'instances', instance.name)">{{ instance.name }}</button>
                <span>{{ metric(instance[rank.key]) }} <small>{{ rank.unit }}</small></span>
              </li>
            </ol>
            <p v-else-if="!rankingLoading && !rankingFailure" class="apm-empty">本时段暂无样本</p>
          </section>
        </div>
      </section>
    </template>

    <ApmBrowser v-else-if="view === 'browser'" :cluster-id="clusterId" :query="serviceQuery" :trace-ready="traceReady"
      :revision="revision + refreshKey" @back="backToList" @search="emit('searchTrace', $event)" />

    <template v-else-if="isApmRankView(view)">
      <ApmRankTable :key="serviceKey + '/' + view" :kind="view" :cluster-id="clusterId" :query="serviceQuery"
        :revision="revision + refreshKey" :selected="entity"
        @select="emit('view', view, $event)" @select-default="emit('selectDefault', view, $event)" />
      <section v-if="entity" class="apm-panel" :aria-label="view === 'instances' ? '实例详情' : '端点详情'" data-testid="apm-entity-detail">
        <header class="apm-panel-head">
          <div class="apm-detail-heading">
            <h2 class="apm-name">{{ entity }}</h2>
            <p class="apm-note">{{ observedTime(start) }} 至 {{ observedTime(end) }}（北京时间）</p>
          </div>
          <div class="apm-entity-actions">
            <el-button data-testid="apm-entity-ai-diagnose" class="black-button" @click="diagnoseCurrentEntity">
              ✦ AI 研判此{{ view === 'instances' ? '实例' : '端点' }}
            </el-button>
            <template v-if="traceReady">
              <el-button @click="searchEntity(false)">查链路</el-button>
              <el-button v-if="(entityResult?.summary?.failedRequests ?? 0) > 0" @click="searchEntity(true)">查失败链路</el-button>
            </template>
            <span v-else class="apm-note">链路查询尚未就绪</span>
          </div>
        </header>
        <el-alert v-if="entityFailure" type="error" :title="entityFailure" :closable="false" show-icon><el-button link @click="reloadEntity">重试</el-button></el-alert>
        <p v-for="warning in entityResult?.warnings" :key="warning" class="apm-note" role="status">{{ warning }}</p>
        <p v-if="entityResult && entityResult.summary?.requests == null" class="apm-note" role="status">本时段没有该{{ view === 'instances' ? '实例' : '端点' }}的指标。</p>
        <dl v-loading="entityLoading" class="apm-summary">
          <div><dt>请求</dt><dd>{{ requestCount(entityResult?.summary?.requests) }}</dd></div>
          <div><dt>失败</dt><dd :class="{ 'apm-error': (entityResult?.summary?.failedRequests ?? 0) > 0 }">{{ requestCount(entityResult?.summary?.failedRequests) }}</dd></div>
          <div><dt>成功率</dt><dd>{{ metric(entityResult?.summary?.successRate) }} <small>%</small></dd></div>
          <div><dt>平均响应时间</dt><dd>{{ metric(entityResult?.summary?.avgMs) }} <small>ms</small></dd></div>
        </dl>
      </section>
      <ApmTrends v-if="entityResult?.trends?.length" :view="view" :window="entityResult.window" :points="entityResult.trends" />
    </template>
  </div>
</template>
<script setup lang="ts">
import { computed, nextTick, onActivated, onBeforeUnmount, onDeactivated, onMounted, ref, watch } from 'vue'
import { getApmEntity, getApmInstanceRankings, getApmService, getApmServices, type ApmListSort, type ApmRankKind, type ApmRow, type ApmScope, type ApmTopologyEdge } from '@/api/kubernetesApm'
import KubernetesFilterBar from '../components/KubernetesFilterBar.vue'
import ApmBrowser from './ApmBrowser.vue'
import ApmRankTable from './ApmRankTable.vue'
import ApmTopology from './ApmTopology.vue'
import ApmTrends from './ApmTrends.vue'
import { metric, observedTime, requestCount, useApmResult } from './apmPresentation'
import { beijingDateTimeInput, isApmRankView, type ApmView } from './tracingModel'
import { openAIOpsDiagnosis, openAIOpsInvestigationChat } from '@/stores/aiopsDrawer'

const props = defineProps<ApmScope & {
  clusterId: number; namespaces: string[]; allowNamespaceInput: boolean; ready: boolean; denied: string; traceReady: boolean
  serviceName: string; serviceNamespace: string; refreshKey: number
  view: ApmView; entity: string; depth: 1 | 2
}>()
type Entity = { kind: ApmRankKind; name: string }
type ServiceTarget = { name: string; group: string; browser?: boolean; fromTopology?: boolean }
const emit = defineEmits<{
  scope: [value: ApmScope]; select: [name: string, group: string]; searchTrace: [errorsOnly?: boolean, entity?: Entity, serviceTarget?: ServiceTarget]
  view: [view: ApmView, entity?: string, serviceTarget?: { name: string; group: string }]; selectDefault: [kind: ApmRankKind, name: string]
  depth: [value: 1 | 2]; searchTopology: [edge: ApmTopologyEdge, errorsOnly: boolean]; openTrace: [traceId: string, spanId: string]
}>()
const columns: { key: ApmListSort; title: string }[] = [
  { key: 'rpm', title: '流量（RPM）' }, { key: 'errorRate', title: '错误率（%）' },
  { key: 'avgMs', title: '平均耗时（ms）' }, { key: 'p95Ms', title: 'P95（ms）' }, { key: 'apdex', title: 'Apdex' }
]
const browserView = computed(() => props.view === 'browser')
const visibleColumns = computed(() => browserView.value ? columns.filter(column => column.key !== 'apdex') : columns)
const listTitle = computed(() => ({
  service: '服务列表', browser: '浏览器服务',
  endpoints: '选择要查看端点的服务', instances: '选择要查看实例的服务', topology: '服务拓扑',
}[props.view]))
const summaryColumns = [
  { key: 'rpm', title: '流量', unit: 'RPM' }, { key: 'errorRate', title: '错误率', unit: '%' },
  { key: 'avgMs', title: '平均响应时间', unit: 'ms' }, { key: 'apdex', title: 'Apdex', unit: '' }
] as const
const instanceRanks = [
  { key: 'rpm', title: '流量前 10 实例', unit: 'RPM' },
  { key: 'avgMs', title: '耗时最长的 10 个实例', unit: 'ms' },
  { key: 'successRate', title: '成功率最低的 10 个实例', unit: '%' },
] as const
const draftNamespace = ref(props.namespace)
watch(() => props.namespace, name => { draftNamespace.value = name })
const requestedNamespace = computed(() => props.allowNamespaceInput ? draftNamespace.value.trim() : props.namespace)
const draftSearch = ref(''), search = ref('')
const pageSize = 25, page = ref(1)
const sort = ref<ApmListSort>('rpm'), order = ref<'asc' | 'desc'>('desc')
const range = ref(0), draftStart = ref(''), draftEnd = ref(''), validation = ref(''), live = ref(false)
const revision = ref(0), active = ref(true), listPanel = ref<HTMLElement>()
let returnFocusName = '', returnFocusGroup = ''
const scope = computed(() => ({ namespace: props.namespace, start: props.start, end: props.end }))
const serviceQuery = computed(() => ({ ...scope.value, serviceName: props.serviceName, serviceNamespace: props.serviceNamespace }))
const serviceKey = computed(() => JSON.stringify([props.clusterId, props.namespace, props.serviceName, props.serviceNamespace]))
const authorized = computed(() => Boolean(active.value && props.ready && !props.denied && props.clusterId && props.namespace))
const serviceOverview = computed(() => authorized.value && Boolean(props.serviceName) && props.view === 'service')
const { result: services, loading: listLoading, failure: listFailure, refresh: reloadList } = useApmResult(
  () => authorized.value && props.view !== 'topology' && !props.serviceName
    ? JSON.stringify([props.clusterId, scope.value, browserView.value, search.value, sort.value, order.value, page.value]) : '',
  signal => getApmServices(props.clusterId, { ...scope.value, search: search.value, sort: sort.value, order: order.value, page: page.value, pageSize }, signal, browserView.value))
const { result: detail, loading: detailLoading, failure: detailFailure, refresh: reloadDetail } = useApmResult(
  () => serviceOverview.value ? JSON.stringify([props.clusterId, serviceQuery.value]) : '',
  signal => getApmService(props.clusterId, serviceQuery.value, signal))
const { result: instanceRankings, loading: rankingLoading, failure: rankingFailure, refresh: reloadRankings } = useApmResult(
  () => serviceOverview.value ? JSON.stringify([props.clusterId, serviceQuery.value]) : '',
  signal => getApmInstanceRankings(props.clusterId, serviceQuery.value, signal))
const { result: entityResult, loading: entityLoading, failure: entityFailure, refresh: reloadEntity } = useApmResult(
  () => authorized.value && props.serviceName && isApmRankView(props.view) && props.entity
    ? JSON.stringify([props.clusterId, props.view, serviceQuery.value, props.entity]) : '',
  signal => getApmEntity(props.clusterId, props.view as ApmRankKind, { ...serviceQuery.value, entity: props.entity }, signal))
const switchOpen = ref(false), switchSearch = ref('')
const { result: switchResults, loading: switchLoading, failure: switchFailure } = useApmResult(
  () => authorized.value && props.view !== 'topology' && props.serviceName && switchOpen.value
    ? JSON.stringify([props.clusterId, scope.value, browserView.value, switchSearch.value]) : '',
  signal => getApmServices(props.clusterId, { ...scope.value, search: switchSearch.value, sort: 'rpm', order: 'desc', page: 1, pageSize: 50 }, signal, browserView.value))
const currentService = computed(() => serviceOption(props.serviceName, props.serviceNamespace))
const serviceOptions = computed(() => [
  currentService.value,
  ...((switchResults.value?.items ?? [])
    .map(row => serviceOption(row.name, row.serviceNamespace || ''))
    .filter(option => option.key !== currentService.value.key)),
])
watch(() => props.refreshKey, reload)
watch(browserView, () => {
  draftSearch.value = ''; search.value = ''; page.value = 1; sort.value = 'rpm'; order.value = 'desc'
})
watch(() => [props.start, props.end], () => {
  draftStart.value = beijingDateTimeInput(props.start); draftEnd.value = beijingDateTimeInput(props.end)
  const minutes = (Date.parse(props.end) - Date.parse(props.start)) / 60000
  // Historic deep links stay fixed even when their length matches a preset.
  range.value = Math.abs(Date.now() - Date.parse(props.end)) < 90000 && [15,60,1440].includes(minutes) ? minutes : 0
}, { immediate: true })
watch(() => [props.clusterId, props.namespace], () => { draftSearch.value = ''; search.value = ''; page.value = 1; validation.value = '' })
watch(() => services.value, async value => {
  if (!value || !returnFocusName) return
  const index = value.items?.findIndex(row => row.name === returnFocusName && row.serviceNamespace === returnFocusGroup)
  returnFocusName = ''
  await nextTick()
  if (index >= 0) listPanel.value?.querySelectorAll<HTMLButtonElement>('tbody button')[index]?.focus()
})
function changeNamespace(namespace: string) {
  validation.value = ''
  emit('scope', { ...scope.value, namespace })
}
function changeRange(minutes: number) {
  if (!minutes) { live.value = false; return }
  const end = Date.now()
  page.value = 1
  emit('scope', { namespace: props.namespace, start: new Date(end - minutes * 60000).toISOString(), end: new Date(end).toISOString() })
}
function apply() {
  validation.value = ''
  const namespace = requestedNamespace.value
  if (props.allowNamespaceInput && (namespace.length > 63 || !/^[a-z0-9](?:[-a-z0-9]*[a-z0-9])?$/.test(namespace))) {
    validation.value = '命名空间可包含小写字母、数字和连字符，最多 63 个字符，首尾为字母或数字。'
    return
  }
  const end = range.value ? Date.now() : Date.parse(draftEnd.value + '+08:00')
  const start = range.value ? end - range.value * 60000 : Date.parse(draftStart.value + '+08:00')
  if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start || end - start > 86400000) {
    validation.value = '请选择有效的起止时间，单次查询最多 24 小时。'; return
  }
  page.value = 1; search.value = draftSearch.value.trim()
  if (namespace === props.namespace && start === Date.parse(props.start) && end === Date.parse(props.end)) {
    reload(); revision.value++
  } else emit('scope', { namespace, start: new Date(start).toISOString(), end: new Date(end).toISOString() })
}
function sortList(column: ApmListSort) {
  order.value = sort.value === column && order.value === 'desc' ? 'asc' : 'desc'
  sort.value = column; page.value = 1
}
function openService(row: ApmRow) { emit('select', row.name, row.serviceNamespace || '') }
function openTopologyServiceView(name: string, group: string, targetView: 'service' | 'endpoints' | 'instances') {
  emit('view', targetView, '', { name, group })
}
function searchTopologyServiceTraces(name: string, group: string, errorsOnly: boolean, browser = false) {
  emit('searchTrace', errorsOnly, undefined, { name, group, browser, fromTopology: true })
}
function reload() { reloadList(); reloadDetail(); reloadRankings(); reloadEntity() }
function searchEntity(errorsOnly: boolean) {
  if (isApmRankView(props.view) && props.entity) emit('searchTrace', errorsOnly, { kind: props.view, name: props.entity })
}
function serviceOption(name: string, group: string) {
  return { key: JSON.stringify([group, name]), name, group, label: group && group !== props.namespace ? name + ' (' + group + ')' : name }
}
function openServiceOptions(open: boolean) {
  switchOpen.value = open
  if (!open) switchSearch.value = ''
}
function searchServiceOptions(value: string) {
  if (switchOpen.value) switchSearch.value = value.trim().slice(0, 256)
}
function switchService(key: string) {
  const option = serviceOptions.value.find(item => item.key === key)
  if (option && option.key !== currentService.value.key) emit('select', option.name, option.group)
}
function backToList() { returnFocusName = props.serviceName; returnFocusGroup = props.serviceNamespace; emit('select', '', '') }
function currentWindowMinutes(): number {
  const diff = Math.round((Date.parse(props.end) - Date.parse(props.start)) / 60000)
  return Number.isFinite(diff) && diff >= 15 && diff <= 360 ? diff : 45
}
function diagnoseCurrentService() {
  if (!props.clusterId || !props.namespace || !props.serviceName) return
  openAIOpsDiagnosis({
    scenario: 'k8s_trace',
    clusterId: props.clusterId,
    namespace: props.namespace,
    serviceName: props.serviceName,
    serviceNamespace: props.serviceNamespace || undefined,
    windowMinutes: currentWindowMinutes(),
  })
}
function chatCurrentService() {
  if (!props.clusterId || !props.namespace || !props.serviceName) return
  const target = {
    scenario: 'k8s_trace' as const,
    clusterId: props.clusterId,
    namespace: props.namespace,
    serviceName: props.serviceName,
    serviceNamespace: props.serviceNamespace || undefined,
    windowMinutes: currentWindowMinutes(),
  }
  openAIOpsInvestigationChat(
    `请帮我深潜排查集群 #${props.clusterId} 命名空间 ${props.namespace} 下微服务 ${props.serviceName} 的 APM 性能指标、拓扑下游依赖与慢/错调用链，并联动检查关联 Pod 日志和底层资源`,
    target
  )
}
function diagnoseCurrentEntity() {
  if (!props.clusterId || !props.namespace || !props.serviceName || !props.entity) return
  if (props.view === 'instances') {
    openAIOpsDiagnosis({
      scenario: 'k8s_pod',
      clusterId: props.clusterId,
      namespace: props.namespace,
      resourceKind: 'Pod',
      resourceName: props.entity,
      serviceName: props.serviceName,
      serviceNamespace: props.serviceNamespace || undefined,
      windowMinutes: currentWindowMinutes(),
    })
    return
  }
  openAIOpsDiagnosis({
    scenario: 'k8s_trace',
    clusterId: props.clusterId,
    namespace: props.namespace,
    serviceName: props.serviceName,
    serviceNamespace: props.serviceNamespace || undefined,
    endpoint: props.entity,
    windowMinutes: currentWindowMinutes(),
  })
}
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => { timer = setInterval(() => { if (active.value && live.value && range.value && !document.hidden && !props.denied) changeRange(range.value) }, 30000) })
onActivated(() => { active.value = true })
onDeactivated(() => { active.value = false })
onBeforeUnmount(() => clearInterval(timer))
</script>
<style>
.apm { color-scheme: light; font-family: inherit; color: var(--k8s-text-primary); min-width: 0; container-type: inline-size }
.apm .k8s-filter-fields label { display: grid; gap: 5px; font-size: 13px; color: var(--k8s-text-secondary) }
.apm .k8s-filter-fields .el-select { width: 185px; max-width: 100% }
.apm .k8s-filter-fields .apm-service-field .el-select { width: 310px }
.apm .k8s-filter-fields input[type=datetime-local] { height: 32px; border: 1px solid var(--k8s-border); color: inherit; border-radius: 4px; padding: 0 8px }
.apm .black-button { background: var(--k8s-action); border-color: var(--k8s-action); color: white }
.apm .apm-panel { min-width: 0; background: var(--k8s-surface); border: 1px solid var(--k8s-border-soft); border-radius: var(--k8s-page-radius); padding: 14px var(--k8s-page-padding); }
.apm .apm-panel-head { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: 8px 12px; margin-bottom: 12px }
.apm .apm-detail-heading { flex: 1 1 275px; min-width: 0 }
.apm h2,.apm h3 { color: var(--k8s-text-primary); font-size: 15px; font-weight: 600; line-height: 1.5 }
.apm h2 small,.apm h3 small,.apm .apm-note,.apm .apm-unit { color: var(--k8s-text-secondary); font-size: 12px; font-weight: 400 }
.apm .apm-name { margin: 6px 0 2px; overflow-wrap: anywhere }
.apm .apm-warn { color: #875c1b }
.apm .apm-empty { text-align: center; padding: 30px 12px; color: var(--k8s-text-secondary) }
.apm .apm-scroll { overflow: auto; min-width: 0; max-width: 100% }
.apm .apm-table { width: 100%; border-collapse: collapse; font-size: 14px; color: var(--k8s-text-regular); font-variant-numeric: tabular-nums }
.apm .apm-table th,.apm .apm-table td { padding: 10px 12px; text-align: right; white-space: nowrap; border-bottom: 1px solid var(--k8s-border-soft) }
.apm .apm-table th { background: var(--k8s-surface-soft); color: var(--k8s-text-secondary); font-weight: 600 }
.apm .apm-table th:first-child,.apm .apm-table td:first-child { text-align: left }
.apm .apm-column,.apm .apm-link { background: transparent; border: 0; padding: 0; font: inherit }
.apm .apm-link { color: #245e99; text-align: left; overflow-wrap: anywhere; white-space: normal }
.apm .apm-link:hover { text-decoration: underline }
.apm .apm-column span { color: var(--k8s-text-muted) }
.apm .apm-group { display: block; font-size: 12px; color: var(--k8s-text-secondary) }
.apm .apm-error { color: #b42318; font-weight: 600 }
.apm .apm-rank-controls { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; margin-bottom: 10px }
.apm .apm-rank-controls .el-input { width: 146px; max-width: 100% }
.apm .apm-rank-tabs { display: flex; flex-wrap: wrap; gap: 3px; padding: 3px; border-radius: 6px; background: var(--k8s-surface-muted) }
.apm .apm-rank-tabs button { padding: 4px 8px; border: 1px solid transparent; border-radius: 4px; background: transparent; font: inherit; font-size: 12px; color: var(--k8s-text-secondary) }
.apm .apm-rank-tabs button[aria-pressed=true] { color: var(--k8s-text-primary); background: var(--k8s-surface); border-color: var(--k8s-border-soft); font-weight: 600 }
.apm .apm-rank-tabs button:focus-visible,.apm .apm-link:focus-visible { outline: 2px solid #245e99; outline-offset: 2px }
.apm .apm-rank-scroll { max-height: 398px }
.apm .apm-rank-scroll th { position: sticky; top: 0 }
.apm .apm-rank-scroll td:first-child button { display: block; max-width: 100% }
.apm .apm-selected-row { background: var(--k8s-surface-muted) }
.apm .apm-selected-row .apm-link { color: var(--k8s-text-primary); font-weight: 600 }
.apm .el-pagination { margin-top: 12px; justify-content: flex-end }
.apm .apm-summary { min-height: 72px; display: grid; grid-template-columns: repeat(4, minmax(0,1fr)); gap:12px; border-top: 1px solid var(--k8s-border-soft); padding-top: 14px }
.apm .apm-summary dt,.apm .apm-summary dd small { font-size: 13px; color: var(--k8s-text-secondary); font-weight: 400 }
.apm .apm-summary dd { font-size: 21px; font-weight: 600; font-variant-numeric: tabular-nums }
.apm .apm-summary .apm-summary-note { display: flex; flex-wrap: wrap; gap: 4px 10px; font-size: 12px; font-weight: 400; color: var(--k8s-text-secondary) }
.apm .apm-charts,.apm .apm-instance-ranks,.apm .apm-investigation { display: grid; gap: var(--k8s-page-gap); min-width: 0 }
.apm .apm-charts,.apm .apm-instance-ranks { grid-template-columns: repeat(3, minmax(0,1fr)) }
.apm .apm-wide-chart { grid-column: 1 / -1 }
.apm .apm-overview-charts .apm-wide-chart { grid-column: span 2 }
.apm .apm-investigation { grid-template-columns: minmax(290px, 1fr) minmax(0, 3fr) }
.apm .apm-investigation .apm-rank-scroll .apm-table { table-layout: fixed }
.apm .apm-investigation .apm-rank-scroll th,.apm .apm-investigation .apm-rank-scroll td { padding-inline: 8px }
.apm .apm-investigation .apm-rank-scroll th:nth-child(2) { width: 58px }
.apm .apm-investigation .apm-rank-scroll th:nth-child(3) { width: 52px }
.apm .apm-investigation .apm-rank-scroll th:nth-child(4) { width: 70px }
.apm .apm-investigation .apm-rank-name { display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; overflow: hidden }
.apm .apm-trends,.apm .apm-instance-ranks > section { min-width: 0 }
.apm .apm-trend-window,.apm .apm-rank-warning { margin-bottom: 8px }
.apm .apm-instance-list { list-style: none; margin: 0; padding: 0 }
.apm .apm-instance-list li { display: grid; grid-template-columns: minmax(0,1fr) auto; align-items: baseline; gap: 12px; padding: 9px 0; border-top: 1px solid var(--k8s-border-soft); font-size: 13px }
.apm .apm-instance-list li span { font-variant-numeric: tabular-nums; white-space: nowrap }
.apm .apm-instance-list small { color: var(--k8s-text-secondary); font-size: 12px }
.apm .apm-entity-actions { display: flex; gap: 8px; flex-wrap: wrap }
.apm .apm-entity-actions .el-button { margin: 0 }
@container (max-width: 1050px) {
  .apm .apm-investigation { grid-template-columns: minmax(0,1fr) }
}
@container (max-width: 760px) {
  .apm .apm-charts { grid-template-columns: repeat(2, minmax(0,1fr)) }
  .apm .apm-overview-charts .apm-wide-chart { order: 1 }
  .apm .apm-instance-ranks { grid-template-columns: minmax(0,1fr) }
}
@container (max-width: 560px) {
  .apm .apm-summary { grid-template-columns: repeat(2,minmax(0,1fr)) }
  .apm .apm-charts { grid-template-columns: minmax(0,1fr) }
  .apm .apm-overview-charts .apm-wide-chart { grid-column: 1 / -1 }
}
</style>
