<template>
  <main class="tracing-workbench k8s-page-flow" data-testid="tracing-workbench" aria-labelledby="tracing-title">
    <KubernetesPageHeader
      title-id="tracing-title"
      title="链路追踪"
      description="沿调用链定位问题，关联查看同一次请求的日志。"
      :icon="Connection"
    >
      <template #actions>
        <el-button v-if="context.from === 'logging'" link @click="returnToSourceLogging">
          <el-icon><ArrowLeft /></el-icon>返回日志查询
        </el-button>
        <el-select
          :model-value="context.clusterId || undefined"
          :disabled="clustersLoading"
          class="trace-cluster-select"
          aria-label="选择链路查询集群"
          placeholder="选择集群"
          @change="selectCluster"
        >
          <el-option v-for="cluster in clusters" :key="cluster.id" :value="cluster.id" :label="cluster.alias || cluster.name" />
        </el-select>
        <el-button :icon="Refresh" aria-label="刷新连接状态" :disabled="statusLoading || !context.clusterId" @click="loadCluster(false)" />
        <el-button :icon="Link" :disabled="(context.mode === 'services' ? !context.namespace || !!statusFailure : !trace && !searchResult) || loading || searchLoading" @click="copyLink">{{ copied ? '链接已复制' : '复制链接' }}</el-button>
        <el-button data-testid="tracing-diagnostics-toggle" :disabled="!context.clusterId || statusLoading" :aria-expanded="diagnosticsOpen" @click="diagnosticsOpen = !diagnosticsOpen">接入诊断</el-button>
        <el-button v-if="status?.canManage" :icon="Setting" :aria-expanded="settingsOpen" @click="settingsOpen = !settingsOpen">连接设置</el-button>
      </template>
    </KubernetesPageHeader>
    <p v-if="copiedError" class="inline-error" role="alert">{{ copiedError }}</p>
    <section v-if="clusterError" class="notice error-notice" role="alert"><strong>无法读取可访问集群</strong><p>{{ clusterError }}</p><button type="button" class="trace-button" @click="initialize">重试</button></section>
    <TracingConnectionSettings v-if="settingsOpen && status?.canManage && context.clusterId" :key="context.clusterId" :cluster-id="context.clusterId" :status="status" @saved="connectionSaved" @close="settingsOpen = false" />

    <TracingOnboarding v-if="diagnosticsOpen && context.clusterId && !statusLoading" :key="context.clusterId" :cluster-id="context.clusterId" :namespace="context.namespace" :start="context.start" :end="context.end" :status="status" @denied="diagnosticsDenied" />
    <KubernetesViewBar aria-label="应用观测与链路查询">
      <button v-for="view in apmViews" :key="view.key" type="button" class="k8s-view-tab" :data-testid="view.testId"
        :aria-pressed="context.mode === 'services' && context.apmView === view.key" @click="goApmView(view.key)">{{ view.label }}</button>
      <button type="button" class="k8s-view-tab" data-testid="tracing-mode-id" :aria-pressed="context.mode === 'id'" @click="setQueryMode('id')">链路 ID</button>
      <button type="button" class="k8s-view-tab" data-testid="tracing-mode-search" :aria-pressed="context.mode === 'search'" @click="setQueryMode('search')">条件搜索</button>
    </KubernetesViewBar>
    <ApmServiceOverview v-if="context.mode === 'services'" :key="context.clusterId" :cluster-id="context.clusterId" :namespaces="namespaces"
      :allow-namespace-input="!!status?.allNamespaces && !namespaceOptionsAvailable"
      :ready="!!context.clusterId && !clustersLoading && !statusLoading" :denied="apmDenied"
      :namespace="context.namespace" :start="context.start" :end="context.end" :service-name="context.serviceName"
      :service-namespace="context.serviceNamespace" :trace-ready="traceReady" :refresh-key="apmRevision"
      :view="context.apmView" :entity="context.apmEntity" :depth="context.apmDepth"
      @scope="updateApmScope" @select="selectApmService" @view="goApmView" @select-default="selectDefaultApmEntity"
      @depth="updateApmDepth" @search-topology="searchApmTopology" @search-trace="searchApmTraces"
      @open-trace="openDirectApmTrace" />
    <template v-else>
    <KubernetesFilterBar as="form" stacked class="query-toolbar" aria-label="链路查询条件" data-testid="tracing-query" @submit.prevent="submitQuery">
      <div class="scope-toolbar">
        <label class="namespace-field">
          <span>业务命名空间</span>
          <el-select
            v-model="context.namespace"
            :disabled="statusLoading || !context.clusterId"
            :empty-values="[null, undefined]"
            aria-label="业务命名空间"
            placeholder="选择业务命名空间"
            @change="clearApmSearchScope"
          >
            <el-option v-if="status?.allNamespaces && context.mode === 'id'" value="" label="所有已授权命名空间" />
            <el-option v-for="namespace in namespaces" :key="namespace" :value="namespace" :label="namespace" />
          </el-select>
        </label>
        <div class="capability-status" data-testid="tracing-status" aria-live="polite"><span :class="traceStatusTone"><i aria-hidden="true" />{{ traceStatusLabel }}</span><span :class="loggingStatusTone"><i aria-hidden="true" />{{ loggingStatusLabel }}</span></div>
      </div>
      <div class="trace-query-fields">
        <label v-if="context.mode === 'id'" class="trace-id-field">链路 ID <span class="field-hint">Trace ID</span><input v-model.trim="context.traceId" data-testid="tracing-trace-id" aria-label="链路 ID" placeholder="粘贴 32 位链路 ID" maxlength="128" spellcheck="false" autocomplete="off" :aria-invalid="Boolean(validationError)" /></label>
        <div v-else class="search-fields"><label class="search-service">服务名<input v-model.trim="context.serviceName" :readonly="context.apmSearch" data-testid="tracing-search-service" aria-label="服务名" placeholder="全部已授权服务" maxlength="256" /></label><label>最小总耗时（毫秒）<input v-model="context.minDurationMs" data-testid="tracing-search-min" aria-label="最小总耗时" type="number" min="0" step="0.000001" placeholder="不限" /></label><label>最大总耗时（毫秒）<input v-model="context.maxDurationMs" data-testid="tracing-search-max" aria-label="最大总耗时" type="number" min="0" step="0.000001" placeholder="不限" /></label><label class="error-only"><input v-model="context.errorOnly" data-testid="tracing-search-errors" type="checkbox" />仅错误链路</label></div>
        <div class="time-fields"><label>开始时间<input type="datetime-local" step="1" aria-label="开始时间" :value="localDateTime(context.start)" @change="setTime('start', $event)" /></label><label>结束时间<input type="datetime-local" step="1" aria-label="结束时间" :value="localDateTime(context.end)" @change="setTime('end', $event)" /></label></div>
        <button type="submit" class="trace-button primary query-submit black-button" :data-testid="context.mode === 'search' ? 'tracing-search-submit' : undefined" :disabled="!traceReady || loading || searchLoading || statusLoading">{{ searchLoading ? '正在搜索…' : loading ? '正在查询…' : context.mode === 'search' ? '搜索链路' : '查询链路' }}</button>
      </div>
      <div class="query-bottom"><div class="quick-ranges" aria-label="快捷时间范围"><button type="button" @click="setRange(15)">近 15 分钟</button><button type="button" @click="setRange(60)">近 1 小时</button><button type="button" @click="setRange(1440)">近 24 小时</button></div><span>时间以 {{ timeZone }} 显示 · {{ context.mode === 'search' ? '搜索最多 24 小时' : `最多 ${status?.limits?.maxRangeHours ? status.limits.maxRangeHours / 24 : 7} 天` }}</span></div>
      <div v-if="context.mode === 'search' && context.apmSearch" class="search-condition-hint apm-search-scope">
        <span v-if="context.apmSignal === 'topology'">{{ context.callerServiceName }} → {{ context.serviceName }}</span>
        <span v-else-if="context.apmSignal === 'browser'">浏览器 Fetch / XHR</span>
        <span v-else-if="context.endpoint">端点 {{ context.endpoint }}</span>
        <span v-else-if="context.instance">实例 {{ context.instance }}</span>
        <span v-else>服务入口</span>
        <el-button link type="primary" @click="goApmView(apmSearchView)">{{ apmSearchReturnLabel }}</el-button>
        <el-button link type="primary" @click="removeApmSearchScope">清除指标筛选</el-button>
      </div>
      <p v-if="context.mode === 'search'" class="search-condition-hint">耗时按整条链路计算，服务与错误条件须由同一个片段满足。</p>
      <p v-if="validationError" class="inline-error" role="alert">{{ validationError }}</p>
    </KubernetesFilterBar>

    <div v-if="context.mode === 'id' && apmOriginView === 'topology'" class="search-return">
      <button type="button" class="trace-button" data-testid="tracing-topology-back" @click="goApmView('topology')">← 返回服务拓扑</button>
      <span>已从外部中间件操作分布直达对应调用链瀑布图与目标片段</span>
    </div>
    <div v-if="context.mode === 'search' && (trace || queryFailure || loading)" class="search-return"><button type="button" class="trace-button" data-testid="tracing-search-back" @click="returnToSearch">← 返回搜索结果</button><span>保留服务、耗时、错误状态与时间筛选</span></div>
    <TraceSearchResults v-if="context.mode === 'search' && traceReady && !trace && !loading && !queryFailure && !statusLoading && !clustersLoading" :result="searchResult" :loading="searchLoading" :failure="searchFailure" @select="openSearchTrace" @direct="setQueryMode('id')" />
    <section v-if="statusLoading || clustersLoading" class="empty-panel" aria-live="polite"><span class="loading-line" /><h2>正在读取集群接入状态…</h2></section>
    <section
      v-else-if="!traceReady || queryFailure || (context.mode === 'id' && !trace && !loading)"
      class="empty-panel"
      :class="{ 'empty-panel--ready': traceReady && !queryFailure }"
      data-testid="tracing-empty"
      :role="queryFailure?.status === 403 || statusFailure ? 'alert' : 'status'"
    >
      <span class="empty-symbol" aria-hidden="true"><el-icon><Connection /></el-icon></span>
      <h2>{{ emptyTitle }}</h2>
      <p>{{ emptyDescription }}</p>
      <div v-if="!traceReady || queryFailure || logReady" class="empty-actions">
        <button v-if="status?.canManage && !traceReady" type="button" class="trace-button primary" @click="settingsOpen = true">配置链路连接</button>
        <button v-if="queryFailure && traceReady" type="button" class="trace-button" @click="executeQuery">重新查询</button>
        <button v-if="statusFailure" type="button" class="trace-button" @click="loadCluster(false)">重试连接状态</button>
        <button v-if="logReady" type="button" class="trace-button" @click="openLogging">前往日志查询</button>
        <button v-if="!traceReady" type="button" class="trace-button" @click="openWorkloads">查看容器日志</button>
      </div>
      <details v-if="!statusFailure && !status?.configured" class="access-guide"><summary>接入链路需要什么？</summary><ol><li>部署或接入 Tempo 查询服务，并由平台管理员配置 OpsHub 的只读访问。</li><li>应用通过 OpenTelemetry 等采集方式上报调用链，包含服务与业务命名空间。</li><li>日志输出 Trace ID；需要关联到片段时，同时输出 Span ID。</li></ol><p>未接入的数据不会自动生成。容器日志仍可从工作负载页面查看。</p></details>
    </section>
    <section v-if="loading" class="query-progress" aria-live="polite"><span class="loading-line" /><p>正在查找链路并校验数据范围…</p></section>
    <template v-if="trace">
      <div v-if="trace.warnings?.length" class="notice" role="status"><p v-for="warning in trace.warnings" :key="warning">{{ warning }}</p></div>
      <nav class="mobile-tabs" role="tablist" aria-label="排查视图"><button id="trace-tab" type="button" role="tab" aria-controls="trace-panel" :aria-selected="mobileTab === 'trace'" @click="mobileTab = 'trace'" @keydown.right.prevent="switchMobileTab('logs')">调用链</button><button id="logs-tab" type="button" role="tab" aria-controls="logs-panel" :aria-selected="mobileTab === 'logs'" @click="mobileTab = 'logs'" @keydown.left.prevent="switchMobileTab('trace')">关联日志</button></nav>
      <div ref="workspace" class="investigation-workspace" :class="`mobile-${mobileTab}`" :style="{ '--trace-left': `${splitPercent}%` }">
        <div id="trace-panel" class="trace-panel" aria-label="调用链面板"><nav class="trace-views" aria-label="调用链视图"><button type="button" data-testid="trace-view-waterfall" :aria-pressed="traceView === 'waterfall'" @click="traceView = 'waterfall'">调用瀑布</button><button type="button" data-testid="trace-view-services" :aria-pressed="traceView === 'services'" @click="traceView = 'services'">服务关系</button><div class="trace-ai-actions"><button type="button" class="trace-ai-btn is-diagnose" data-testid="trace-ai-diagnose" @click="diagnoseCurrentTrace">✦ AI 解读此链路</button><button type="button" class="trace-ai-btn" data-testid="trace-ai-chat" @click="chatCurrentTrace">AI 深潜追问</button></div></nav><TraceWaterfall v-if="traceView === 'waterfall'" :trace="trace" :selected-span-id="context.spanId" @select="selectSpan" /><TraceServiceGraph v-else :spans="trace.spans" @select="selectServiceSpan" /></div>
        <div class="split-handle" role="separator" aria-label="调整调用链与日志宽度，使用左右方向键" aria-orientation="vertical" aria-valuemin="35" aria-valuemax="72" :aria-valuenow="splitPercent" tabindex="0" @pointerdown="beginResize" @keydown.left.prevent="splitPercent = Math.max(35, splitPercent - 2)" @keydown.right.prevent="splitPercent = Math.min(72, splitPercent + 2)" @keydown.home.prevent="splitPercent = 35" @keydown.end.prevent="splitPercent = 72"><span /></div>
        <section id="logs-panel" class="logs-panel" data-testid="tracing-log-panel" aria-labelledby="logs-heading">
          <header class="panel-heading"><div><h2 id="logs-heading">关联日志</h2><p>{{ logQuery?.namespace || context.namespace || '选择调用片段后关联' }}</p></div><div class="log-mode" role="group" aria-label="日志关联范围"><button type="button" :aria-pressed="!wholeTraceLogs && !timeOnlyLogs" @click="setLogMode(false)">当前片段</button><button type="button" :aria-pressed="wholeTraceLogs" @click="setLogMode(true)">整条链路</button><button type="button" :aria-pressed="timeOnlyLogs" @click="setLogMode(false, true)">同时间段</button></div></header>
          <div v-if="logQuery" class="association-caption"><strong>{{ wholeTraceLogs ? '当前命名空间中的整条链路' : selectedSpan?.name }}</strong><span>{{ timeOnlyLogs ? '仅按资源与时间查询，不限定链路或片段 ID' : wholeTraceLogs ? '按日志中的链路字段匹配' : '按日志中的链路与片段字段匹配' }}</span><small>{{ wholeTraceLogs ? '覆盖此链路起止时间，前后各扩展 2 秒' : '覆盖所选调用片段，前后各扩展 2 秒' }}</small><small v-if="logFallbackNotice" class="fallback-hint">{{ logFallbackNotice }}<button v-if="downstreamServerSpan" type="button" class="inline-jump-btn" @click="selectSpan(downstreamServerSpan.spanId)">定位下游 {{ downstreamServerSpan.serviceName }}</button></small></div>
          <div v-if="!logReady || !logQuery || logsFailure || (logs && !logs.lines.length)" class="log-state" data-testid="tracing-log-state" :role="logsFailure?.status === 403 ? 'alert' : 'status'"><h3>{{ logStateTitle }}</h3><p>{{ logStateDescription }}</p><button v-if="logsFailure && logReady" type="button" class="trace-button small" @click="loadLogs(false)">重试日志查询</button><button v-if="logs && !logs.lines.length && downstreamServerSpan" type="button" class="trace-button small" @click="viewDownstreamSpanTimeLogs(downstreamServerSpan.spanId)">查看下游 {{ downstreamServerSpan.serviceName }} 同时间段日志</button><button v-if="logs && !logs.lines.length && !wholeTraceLogs" type="button" class="trace-button small" @click="setLogMode(true)">查看整条链路日志</button><button v-if="logs && !logs.lines.length && !timeOnlyLogs" type="button" class="trace-button small" @click="setLogMode(false, true)">查看同时间段日志</button><button v-if="!logReady" type="button" class="trace-button small" @click="openLogging">前往日志查询</button></div>
          <LoggingLogViewer v-if="logReady && logQuery && !logsFailure && (!logs || logs.lines.length)" :key="logResultKey" :lines="logs?.lines || []" :terms="timeOnlyLogs ? [] : wholeTraceLogs ? [trace.traceId] : [trace.traceId, context.spanId]" :ignore-case="true" :loading="logsLoading" :queried="Boolean(logs)" :compact="true" time-zone="Asia/Shanghai" :filter-disabled="true" :truncated="logs?.truncated" :warnings="logs?.warnings" :has-more="Boolean(logs?.nextCursor)" :more-loading="logsMoreLoading" :more-error="logsMoreError" :range-start="logQuery.start" :range-end="logQuery.end" @load-more="loadMoreLogs" />
          <footer v-if="logQuery && logReady" class="logs-footer"><span>{{ logs ? `已加载 ${logs.lines.length} 行` : '查询所选范围' }}</span><button type="button" class="trace-button small" @click="openLogging">在日志工作台继续</button></footer>
        </section>
      </div>
    </template>
    </template>
  </main>
</template>

<script setup lang="ts">
import KubernetesPageHeader from '../components/KubernetesPageHeader.vue'
import KubernetesViewBar from '../components/KubernetesViewBar.vue'
import KubernetesFilterBar from '../components/KubernetesFilterBar.vue'
import { computed, nextTick, onActivated, onDeactivated, onBeforeUnmount, onMounted, reactive, ref, toRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft, Connection, Link, Refresh, Setting } from '@element-plus/icons-vue'
import { getClusterList, getNamespaces, type Cluster, type LoggingContextQueryParams, type LoggingQueryResponse, type LoggingStatus } from '@/api/kubernetes'
import { getTracingLoggingStatus, getTracingStatus, queryTrace, queryTracingLogs, searchTraces, type TraceResult, type TracingStatus, type TracingSearchItem, type TracingSearchResult } from '@/api/kubernetesTracing'
import LoggingLogViewer from '../logging-workbench/LoggingLogViewer.vue'
import { copyLogText } from '../logging-workbench/loggingPresentation'
import TraceWaterfall from './TraceWaterfall.vue'
import ApmServiceOverview from './ApmServiceOverview.vue'
import type { ApmRankKind, ApmScope, ApmTopologyEdge } from '@/api/kubernetesApm'
import TracingConnectionSettings from './TracingConnectionSettings.vue'
import TraceServiceGraph from './TraceServiceGraph.vue'
import TraceSearchResults from './TraceSearchResults.vue'
import { openAIOpsDiagnosis, openAIOpsInvestigationChat } from '@/stores/aiopsDrawer'
import TracingOnboarding from './TracingOnboarding.vue'
import { beijingDateTimeInput as localDateTime, associatedLogQuery, findDownstreamServerSpan, isBrowserTraceSpan, loggingReady, parseTracingRoute, summarizeTraceLogEmptyReason, tracingError, tracingLocation, validateTracingQuery, validTraceId, validateTracingSearch, tracingSearchParams, tracingSearchSignature, type ApmView, type TracingRouteContext } from './tracingModel'
import { useInvestigationSession } from '@/components/investigation/investigationContext'
import { preferenceField, useKubernetesPreferences } from '../composables/useKubernetesPreferences'

const route = useRoute(), router = useRouter()
const investigationSession = useInvestigationSession()
const context = reactive(parseTracingRoute(route.query))
const clusters = ref<Cluster[]>([]), clustersLoading = ref(false), clusterError = ref('')
const status = ref<TracingStatus | null>(null), loggingStatus = ref<LoggingStatus | null>(null)
const namespaces = ref<string[]>([]), statusLoading = ref(false), settingsOpen = ref(false)
const namespaceOptionsAvailable = ref(false)
type Failure = ReturnType<typeof tracingError>
const statusFailure = ref<Failure | null>(null), loggingStatusFailure = ref<Failure | null>(null), queryFailure = ref<Failure | null>(null), logsFailure = ref<Failure | null>(null)
const trace = ref<TraceResult | null>(null), loading = ref(false), validationError = ref('')
const searchResult = ref<TracingSearchResult | null>(null), searchLoading = ref(false), searchFailure = ref<Failure | null>(null)
const diagnosticsOpen = ref(false), traceView = ref<'waterfall' | 'services'>('waterfall')
const logs = ref<LoggingQueryResponse | null>(null), logsLoading = ref(false), logsMoreLoading = ref(false), logsMoreError = ref(''), logQuery = ref<LoggingContextQueryParams | null>(null), logResultKey = ref(0)
const wholeTraceLogs = ref(false), timeOnlyLogs = ref(false), logFallbackNotice = ref(''), mobileTab = ref<'trace' | 'logs'>('trace'), splitPercent = ref(58), workspace = ref<HTMLElement>()
const copied = ref(false), copiedError = ref('')
const relativeRange = ref(context.mode === 'services' ? '60m' : '15m')
const apmRevision = ref(0)
const apmOriginView = ref<ApmView | ''>('')
const apmTopologyFocus = ref<{ name: string; group: string; depth: 1 | 2 }>({ name: '', group: '', depth: 1 })
const apmViews = [
  { key: 'service', label: '服务概览', testId: 'tracing-mode-services' },
  { key: 'browser', label: '浏览器请求', testId: 'tracing-mode-browser' },
  { key: 'endpoints', label: '端点', testId: 'tracing-mode-endpoints' },
  { key: 'instances', label: '实例', testId: 'tracing-mode-instances' },
  { key: 'topology', label: '服务拓扑', testId: 'tracing-mode-topology' },
] as const
const apmSearchView = computed<ApmView>(() => (context.apmSearch && apmOriginView.value ? apmOriginView.value : '') || context.apmSignal || (context.endpoint ? 'endpoints' : context.instance ? 'instances' : 'service'))
const apmSearchReturnLabel = computed(() => '返回' + apmViews.find(view => view.key === apmSearchView.value)!.label)
const apmDenied = computed(() => [401, 403, 404].includes(statusFailure.value?.status || 0) ? statusFailure.value!.message : clusterError.value)
const pagePreferences = useKubernetesPreferences({
  page: 'tracing', cluster: toRef(context, 'clusterId'), namespace: toRef(context, 'namespace'), rememberedNamespace: investigationSession?.remembered === true,
  fields: {
    mode: preferenceField(toRef(context, 'mode'), { query: 'mode', default: 'id', values: ['id', 'search', 'services'] }),
    serviceName: preferenceField(toRef(context, 'serviceName'), { query: 'serviceName', default: '' }),
    minDurationMs: preferenceField(toRef(context, 'minDurationMs'), { query: 'minDurationMs', default: '' }),
    maxDurationMs: preferenceField(toRef(context, 'maxDurationMs'), { query: 'maxDurationMs', default: '' }),
    errorOnly: preferenceField(toRef(context, 'errorOnly'), { query: 'errorOnly', default: false }),
    relativeRange: preferenceField(relativeRange, { values: ['15m', '60m', '1440m'] }),
    traceView: preferenceField(traceView, { values: ['waterfall', 'services'] }),
  },
  onReset: async () => { clearApmSearchScope(); setRange(15); clearTrace(); clearSearch(); await writeRoute() },
})
if (route.query.mode === 'services' && !route.query.serviceName) context.serviceName = ''
const timeZone = 'Asia/Shanghai（北京时间）'
let initialized = false, disposed = false, clusterGeneration = 0, initializeGeneration = 0
let searchController: AbortController | undefined
let statusController: AbortController | undefined, traceController: AbortController | undefined, logController: AbortController | undefined, moreController: AbortController | undefined
let resizeCleanup: (() => void) | undefined, copiedTimer: ReturnType<typeof setTimeout> | undefined
const traceReady = computed(() => Boolean(status.value?.configured && status.value.readOnlyConfigured && status.value.state !== 'unavailable' && !statusFailure.value))
const logReady = computed(() => loggingReady(loggingStatus.value) && !loggingStatusFailure.value)
const selectedSpan = computed(() => trace.value?.spans.find(span => span.spanId === context.spanId))
const downstreamServerSpan = computed(() => trace.value && selectedSpan.value && isBrowserTraceSpan(selectedSpan.value) ? findDownstreamServerSpan(trace.value, selectedSpan.value) : null)
const traceStatusLabel = computed(() => statusLoading.value ? '链路状态读取中' : statusFailure.value?.status === 403 ? '链路无权限' : statusFailure.value || status.value?.state === 'unavailable' ? '链路连接不可用' : status.value?.configured ? '链路已配置' : '链路未接入')
const traceStatusTone = computed(() => traceReady.value ? 'available' : statusFailure.value || status.value?.state === 'unavailable' ? 'unavailable' : '')
const loggingStatusLabel = computed(() => statusLoading.value ? '日志状态读取中' : loggingStatusFailure.value?.status === 403 ? '日志无权限' : loggingStatusFailure.value ? '日志状态读取失败' : logReady.value ? '日志已接入' : loggingStatus.value?.bound ? '日志连接不可用' : '日志未接入')
const loggingStatusTone = computed(() => logReady.value ? 'available' : loggingStatusFailure.value || loggingStatus.value?.bound ? 'unavailable' : '')
const emptyTitle = computed(() => {
  if (!context.clusterId) return '请选择一个集群'
  if (statusFailure.value?.status === 403) return '无权访问当前集群的链路'
  if (statusFailure.value) return '链路状态读取失败'
  if (status.value?.state === 'unavailable' || status.value?.configured && !status.value.readOnlyConfigured) return '链路连接不可用'
  if (!status.value?.configured) return '尚未接入链路数据源'
  if (queryFailure.value?.status === 403) return '无权查看此链路'
  if (queryFailure.value?.code === 'TRACE_NOT_FOUND' || queryFailure.value?.status === 404) return '未找到链路'
  if (queryFailure.value?.status === 503 || queryFailure.value?.status === 502) return '链路连接不可用'
  if (queryFailure.value) return '链路查询失败'
  return '输入链路 ID，开始排查'
})
const emptyDescription = computed(() => {
  if (statusFailure.value) return statusFailure.value.message
  if (queryFailure.value?.status === 404) return '此时间范围内没有找到对应链路。可扩大时间范围，或检查应用是否上报、是否采样及数据是否已过期。'
  if (queryFailure.value) return queryFailure.value.message
  if (status.value?.state === 'unavailable') return status.value.message || '只读连接尚未就绪，请检查集群访问配置。'
  if (!status.value?.configured) return logReady.value ? '当前集群已接入日志，可继续检索日志。接入链路数据后，即可查看调用耗时与上下游关系。' : '当前集群尚未接入链路数据。仍可在工作负载中查看容器日志；需要历史检索和调用链时再接入对应数据源。'
  return '粘贴日志中的 Trace ID，按请求发生的时间范围查询。'
})
const logStateTitle = computed(() => logsFailure.value?.status === 403 || loggingStatusFailure.value?.status === 403 ? '无权查询关联日志' : logsFailure.value ? '关联日志查询失败' : loggingStatusFailure.value ? '日志状态读取失败' : !logReady.value ? loggingStatus.value?.bound ? '日志连接不可用' : '尚未接入日志数据源' : !logQuery.value ? '缺少日志关联信息' : timeOnlyLogs.value ? '此时间段暂无日志' : '没有匹配的关联日志')
const logStateDescription = computed(() => logsFailure.value?.message || loggingStatusFailure.value?.message || (!logReady.value ? '调用链仍可查看。接入可用的 Loki 后，可在这里关联查看日志。' : !logQuery.value ? '此调用片段缺少有效的业务命名空间或资源信息，无法安全定位日志。' : timeOnlyLogs.value ? '该调用片段对应的资源和时间范围内没有日志。可在日志工作台扩大时间范围。' : wholeTraceLogs.value ? summarizeTraceLogEmptyReason(trace.value, selectedSpan.value) : '日志可能未携带 Span ID。可查看整条链路日志，或查看同时间段日志，或在日志工作台扩大范围。'))

function clearLogs() { logController?.abort(); moreController?.abort(); logs.value = null; logQuery.value = null; logsFailure.value = null; logsLoading.value = false; logsMoreLoading.value = false; logsMoreError.value = ''; logResultKey.value++ }
function clearSearch() { searchController?.abort(); searchResult.value = null; searchLoading.value = false; searchFailure.value = null }
function clearTrace() { traceController?.abort(); trace.value = null; loading.value = false; queryFailure.value = null; copied.value = false; clearLogs() }
async function writeRoute() { await router.replace(tracingLocation(context)) }
function setTime(key: 'start' | 'end', event: Event) { relativeRange.value = 'custom'; const value = (event.target as HTMLInputElement).value; const date = new Date(value ? `${value}+08:00` : ''); context[key] = Number.isFinite(date.getTime()) ? date.toISOString() : '' }
function setRange(minutes: number) { relativeRange.value = `${minutes}m`; const end = Date.now(); context.start = new Date(end - minutes * 60_000).toISOString(); context.end = new Date(end).toISOString() }

async function initialize() {
  const generation = ++initializeGeneration; clustersLoading.value = true; clusterError.value = ''
  try {
    const result = await getClusterList(); if (disposed || generation !== initializeGeneration) return
    clusters.value = result
    initialized = true
    const clusterId = pagePreferences.resolveCluster(result)
    if (!clusterId) { context.clusterId = 0; clearTrace(); return }
    context.clusterId = clusterId
    clustersLoading.value = false
    if (context.clusterId) await loadCluster(!investigationSession?.restored)
  } catch (cause) { if (!disposed && generation === initializeGeneration) clusterError.value = tracingError(cause).message }
  finally { if (!disposed && generation === initializeGeneration) clustersLoading.value = false }
}

async function selectCluster(id: number) {
  if (id === context.clusterId) return
  const wasServices = context.mode === 'services'
  context.clusterId = id
  clearApmSearchScope()
  if (wasServices) { context.serviceName = ''; context.serviceNamespace = ''; context.apmEntity = '' }
  context.traceId = ''; context.spanId = ''; context.from = ''; settingsOpen.value = false; diagnosticsOpen.value = false; clearSearch()
  setRange(Number(relativeRange.value.slice(0, -1)) || 15)
  await writeRoute(); await loadCluster(false)
}

async function loadCluster(autoQuery = false) {
  const clusterId = context.clusterId; if (!clusterId) return
  const generation = ++clusterGeneration; statusController?.abort(); const controller = new AbortController(); statusController = controller
  clearTrace(); clearSearch(); status.value = null; loggingStatus.value = null; namespaces.value = []; statusFailure.value = null; loggingStatusFailure.value = null; statusLoading.value = true
  const [traceState, logState, namespaceState] = await Promise.allSettled([
    getTracingStatus(clusterId, controller.signal),
    getTracingLoggingStatus(clusterId, controller.signal),
    getNamespaces(clusterId, { signal: controller.signal, skipErrorMessage: true }),
  ])
  if (disposed || controller.signal.aborted || generation !== clusterGeneration || clusterId !== context.clusterId) return
  namespaceOptionsAvailable.value = namespaceState.status === 'fulfilled' && namespaceState.value.length > 0
  if (traceState.status === 'fulfilled') {
    status.value = traceState.value
    const available = namespaceState.status === 'fulfilled' ? namespaceState.value.map(item => item.name) : []
    namespaces.value = traceState.value.allNamespaces ? [...new Set([...available, ...traceState.value.allowedNamespaces])].sort() : [...traceState.value.allowedNamespaces].sort()
    if (namespaceState.status === 'fulfilled' && (namespaceOptionsAvailable.value || !traceState.value.allNamespaces) && !pagePreferences.validateNamespaces(available)) statusFailure.value = { status: 403, code: 'TRACE_SCOPE_DENIED', message: pagePreferences.notice.value }
    if (context.namespace && !namespaces.value.includes(context.namespace) && traceState.value.allNamespaces) namespaces.value.push(context.namespace)
    if (!traceState.value.allNamespaces && context.namespace && !namespaces.value.includes(context.namespace)) statusFailure.value = { status: 403, code: 'TRACE_SCOPE_DENIED', message: '当前账号无权查询链接指定的业务命名空间。' }
    if (!context.namespace && (!traceState.value.allNamespaces || context.mode === 'services')) context.namespace = namespaces.value[0] || ''
  } else {
    statusFailure.value = tracingError(traceState.reason)
    if (![401,403,404].includes(statusFailure.value.status) && namespaceState.status === 'fulfilled') {
      namespaces.value = namespaceState.value.map(item => item.name).sort()
      if (!context.namespace && context.mode === 'services') context.namespace = namespaces.value[0] || ''
    }
  }
  if (logState.status === 'fulfilled') loggingStatus.value = logState.value
  else loggingStatusFailure.value = tracingError(logState.reason)
  statusLoading.value = false
  apmRevision.value++
  if (autoQuery && traceReady.value) {
    if (validTraceId(context.traceId)) await executeQuery()
    else if (context.mode === 'search') await executeSearch()
  }
}

async function connectionSaved(value: TracingStatus) { status.value = value; settingsOpen.value = false; clearTrace(); await loadCluster(false) }

async function setQueryMode(mode: 'id' | 'search') {
  if (context.mode === mode) return
  if (context.mode === 'services') {
    context.serviceName = ''; context.serviceNamespace = ''
  }
  clearApmSearchScope()
  context.mode = mode; context.traceId = ''; context.spanId = ''
  context.apmView = 'service'; context.apmEntity = ''
  await writeRoute()
}
async function goApmView(view: ApmView, entity = '', serviceTarget?: { name: string; group: string }) {
  if (context.mode === 'services') {
    if (context.apmView === view && (!entity || context.apmEntity === entity) && (!serviceTarget || (context.serviceName === serviceTarget.name && context.serviceNamespace === serviceTarget.group))) return
    const changesBrowserScope = (context.apmView === 'browser') !== (view === 'browser')
    await router.push(tracingLocation({
      ...context, apmView: view, apmEntity: entity,
      ...(serviceTarget
        ? { serviceName: serviceTarget.name, serviceNamespace: serviceTarget.group }
        : changesBrowserScope ? { serviceName: '', serviceNamespace: '' } : {}),
    }))
    return
  }
  const now = Date.now()
  const fromApm = context.apmSearch
  const viaTopologyOrigin = view === 'topology' && apmOriginView.value === 'topology'
  const restoreTopology = view === 'topology' && (context.apmSignal === 'topology' || viaTopologyOrigin)
  const restoredFocusName = context.apmSignal === 'topology' ? context.apmFocus : apmTopologyFocus.value.name
  const restoredFocusGroup = context.apmSignal === 'topology' ? context.apmFocusGroup : apmTopologyFocus.value.group
  const restoredDepth = context.apmSignal === 'topology' ? context.apmDepth : viaTopologyOrigin ? apmTopologyFocus.value.depth : context.apmDepth
  const keepService = fromApm && ((view === 'browser') === (context.apmSignal === 'browser'))
  apmOriginView.value = ''; apmTopologyFocus.value = { name: '', group: '', depth: 1 }
  if (!fromApm) relativeRange.value = '60m'
  await router.push(tracingLocation({
    ...context, mode: 'services', traceId: '', spanId: '', apmView: view, apmDepth: restoredDepth, apmSearch: false,
    apmEntity: fromApm ? (view === 'endpoints' ? context.endpoint : view === 'instances' ? context.instance : '') : '',
    namespace: context.namespace || namespaces.value[0] || '',
    serviceName: restoreTopology ? restoredFocusName : keepService ? context.serviceName : '',
    serviceNamespace: restoreTopology ? restoredFocusGroup : keepService ? context.serviceNamespace : '',
    start: fromApm ? context.start : new Date(now - 3600_000).toISOString(),
    end: fromApm ? context.end : new Date(now).toISOString(),
  }))
}
async function updateApmScope(scope: ApmScope) {
  if (context.namespace !== scope.namespace) { context.serviceName = ''; context.serviceNamespace = ''; context.apmEntity = '' }
  Object.assign(context, scope)
  await writeRoute()
}
async function selectApmService(name: string, group: string) {
  await router.push(tracingLocation({ ...context, serviceName: name, serviceNamespace: group, apmEntity: '' }))
}
async function updateApmDepth(depth: 1 | 2) {
  await router.replace(tracingLocation({ ...context, apmDepth: depth }))
}
async function selectDefaultApmEntity(view: ApmRankKind, name: string) {
  if (context.mode === 'services' && context.apmView === view && context.serviceName && !context.apmEntity) {
    await router.replace(tracingLocation({ ...context, apmEntity: name }))
  }
}
function clearApmSearchScope() {
  if (context.apmSearch) context.serviceNamespace = ''
  context.apmSearch = false
  context.endpoint = ''; context.instance = ''
  context.apmSignal = ''; context.callerServiceName = ''; context.callerServiceNamespace = ''
  context.apmFocus = ''; context.apmFocusGroup = ''
  apmOriginView.value = ''
  apmTopologyFocus.value = { name: '', group: '', depth: 1 }
}
async function removeApmSearchScope() {
  clearApmSearchScope()
  context.traceId = ''; context.spanId = ''
  await executeSearch()
}
async function searchApmTraces(
  errorsOnly = false,
  entity?: { kind: ApmRankKind; name: string },
  serviceTarget?: { name: string; group: string; browser?: boolean; fromTopology?: boolean },
) {
  apmOriginView.value = serviceTarget?.fromTopology ? 'topology' : ''
  apmTopologyFocus.value = serviceTarget?.fromTopology ? { name: context.serviceName, group: context.serviceNamespace, depth: context.apmDepth } : { name: '', group: '', depth: 1 }
  const isBrowser = serviceTarget ? Boolean(serviceTarget.browser) : context.apmView === 'browser'
  await openApmSearch(errorsOnly, {
    ...(serviceTarget ? {
      serviceName: serviceTarget.name,
      serviceNamespace: serviceTarget.group,
    } : {}),
    apmSignal: isBrowser ? 'browser' : '',
    endpoint: entity?.kind === 'endpoints' ? entity.name : '', instance: entity?.kind === 'instances' ? entity.name : '',
  })
}
async function searchApmTopology(edge: ApmTopologyEdge, errorsOnly: boolean) {
  apmOriginView.value = 'topology'
  await openApmSearch(errorsOnly, {
    apmSignal: 'topology', apmFocus: context.serviceName, apmFocusGroup: context.serviceNamespace,
    serviceName: edge.target.name, serviceNamespace: edge.target.serviceNamespace,
    callerServiceName: edge.source.name, callerServiceNamespace: edge.source.serviceNamespace,
  })
}
async function openDirectApmTrace(traceId: string, spanId = '') {
  if (!validTraceId(traceId)) return
  apmOriginView.value = 'topology'
  apmTopologyFocus.value = { name: context.serviceName, group: context.serviceNamespace, depth: context.apmDepth }
  context.apmSearch = false
  context.apmSignal = 'topology'
  context.mode = 'id'
  context.traceId = traceId
  context.spanId = spanId
  await executeQuery()
}
async function openApmSearch(errorOnly: boolean, scope: Partial<TracingRouteContext>) {
  await router.push(tracingLocation({
    ...context, mode: 'search', apmSearch: true, errorOnly, minDurationMs: '', maxDurationMs: '', traceId: '', spanId: '',
    endpoint: '', instance: '', ...scope,
  }))
}
function submitQuery() { return context.mode === 'search' ? executeSearch() : executeQuery() }
async function executeSearch() {
  validationError.value = validateTracingSearch(context)
  if (validationError.value || !traceReady.value || !context.clusterId) return
  clearTrace(); clearSearch(); context.traceId = ''; context.spanId = ''
  const clusterId = context.clusterId, signature = tracingSearchSignature(context), params = tracingSearchParams(context)
  const controller = new AbortController(); searchController = controller; searchLoading.value = true
  await writeRoute()
  try {
    const result = await searchTraces(clusterId, params, controller.signal)
    if (!disposed && !controller.signal.aborted && signature === tracingSearchSignature(context)) searchResult.value = result
  } catch (cause) {
    if (!disposed && !controller.signal.aborted && signature === tracingSearchSignature(context)) {
      searchResult.value = null; searchFailure.value = tracingError(cause)
      if (searchFailure.value.status === 403) clearTrace()
    }
  } finally { if (searchController === controller) searchLoading.value = false }
}
async function openSearchTrace(item: TracingSearchItem) {
  if (!validTraceId(item.traceId)) return
  context.traceId = item.traceId; context.spanId = item.matchingSpanId || ''
  await executeQuery()
}
async function returnToSearch() {
  clearTrace(); context.traceId = ''; context.spanId = ''
  await writeRoute()
  if (!searchResult.value && !searchFailure.value) await executeSearch()
}
function selectServiceSpan(spanId: string) { traceView.value = 'waterfall'; void selectSpan(spanId) }
function diagnosticsDenied() { clearTrace(); clearSearch() }

async function executeQuery() {
  validationError.value = validateTracingQuery(context.traceId, context.start, context.end, status.value?.limits?.maxRangeHours)
  if (validationError.value || !traceReady.value || !context.clusterId) return
  context.traceId = context.traceId.trim().toLowerCase()
  const wantedSpan = context.spanId, clusterId = context.clusterId, traceId = context.traceId
  clearTrace(); queryFailure.value = null; const controller = new AbortController(); traceController = controller; loading.value = true
  await writeRoute()
  try {
    const result = await queryTrace(clusterId, traceId, {
      start: context.start, end: context.end, namespace: context.namespace || undefined,
      apmSignal: context.apmSignal || undefined,
    }, controller.signal)
    if (disposed || controller.signal.aborted || clusterId !== context.clusterId || traceId !== context.traceId) return
    if (!result.spans?.length) { queryFailure.value = { status: 404, code: 'TRACE_NOT_FOUND', message: '未找到调用片段。' }; return }
    trace.value = result
    context.spanId = result.spans.some(span => span.spanId === wantedSpan) ? wantedSpan : result.rootSpanIds?.find(id => result.spans.some(span => span.spanId === id)) || result.spans[0]!.spanId
    mobileTab.value = 'trace'; await prepareSpanLogMode(); await writeRoute(); await loadLogs(!wholeTraceLogs.value)
  } catch (cause) { if (!disposed && !controller.signal.aborted) { clearLogs(); trace.value = null; queryFailure.value = tracingError(cause); if (queryFailure.value.status === 403) clearSearch() } }
  finally { if (traceController === controller) loading.value = false }
}

async function prepareSpanLogMode() {
  timeOnlyLogs.value = false
  if (isBrowserTraceSpan(selectedSpan.value)) {
    wholeTraceLogs.value = true
    logFallbackNotice.value = '当前所选为浏览器端请求片段（无容器标准输出日志），已自动切换为检索整条链路日志。'
  } else {
    wholeTraceLogs.value = false
    logFallbackNotice.value = ''
  }
}

async function selectSpan(id: string) { if (!trace.value?.spans.some(span => span.spanId === id)) return; clearLogs(); context.spanId = id; await prepareSpanLogMode(); await writeRoute(); await loadLogs(!wholeTraceLogs.value) }
async function viewDownstreamSpanTimeLogs(id: string) { if (!trace.value?.spans.some(span => span.spanId === id)) return; clearLogs(); context.spanId = id; wholeTraceLogs.value = false; timeOnlyLogs.value = true; logFallbackNotice.value = ''; await writeRoute(); await loadLogs(false) }
async function setLogMode(whole: boolean, timeOnly = false) { if (wholeTraceLogs.value === whole && timeOnlyLogs.value === timeOnly) return; wholeTraceLogs.value = whole; timeOnlyLogs.value = timeOnly; logFallbackNotice.value = ''; await loadLogs(false) }
async function loadLogs(allowWholeTraceFallback = false) {
  clearLogs(); if (!trace.value || !selectedSpan.value) return
  logQuery.value = associatedLogQuery(trace.value, selectedSpan.value, wholeTraceLogs.value, context.namespace, timeOnlyLogs.value)
  if (!logQuery.value || !logReady.value) return
  const data = { ...logQuery.value }, clusterId = context.clusterId, controller = new AbortController(); logController = controller; logsLoading.value = true
  try {
    const result = await queryTracingLogs(clusterId, data, controller.signal)
    if (disposed || controller.signal.aborted || clusterId !== context.clusterId) return
    if (!result.lines.length && allowWholeTraceFallback && !wholeTraceLogs.value && !timeOnlyLogs.value && trace.value && selectedSpan.value) {
      const wholeQuery = associatedLogQuery(trace.value, selectedSpan.value, true, context.namespace, false)
      if (wholeQuery) {
        wholeTraceLogs.value = true
        logQuery.value = wholeQuery
        const fallbackResult = await queryTracingLogs(clusterId, { ...wholeQuery }, controller.signal)
        if (!disposed && !controller.signal.aborted && clusterId === context.clusterId) {
          logs.value = fallbackResult
          logFallbackNotice.value = fallbackResult.lines.length
            ? '当前片段未匹配到独立 Span ID 日志，已自动回退展示整条链路日志。'
            : ''
        }
        return
      }
    }
    logs.value = result
  }
  catch (cause) { if (!disposed && !controller.signal.aborted) { logs.value = null; logsFailure.value = tracingError(cause) } }
  finally { if (logController === controller) logsLoading.value = false }
}
async function loadMoreLogs() {
  if (!logs.value?.nextCursor || !logQuery.value || logsMoreLoading.value) return
  moreController?.abort(); const controller = new AbortController(); moreController = controller; const cursor = logs.value.nextCursor, result = logs.value
  logsMoreLoading.value = true; logsMoreError.value = ''
  try { const next = await queryTracingLogs(context.clusterId, { ...logQuery.value, cursor }, controller.signal); if (!disposed && !controller.signal.aborted && logs.value === result) { if (next.nextCursor === cursor) { logsMoreError.value = '日志分页未能继续，请在日志工作台缩小范围后查询。'; return }; logs.value = { ...next, lines: [...result.lines, ...next.lines] } } }
  catch (cause) { if (!disposed && !controller.signal.aborted) { const failure = tracingError(cause); if (failure.status === 403) { logs.value = null; logsFailure.value = failure } else logsMoreError.value = failure.message } }
  finally { if (moreController === controller) logsMoreLoading.value = false }
}

function openLogging() {
  const query = logQuery.value
  void router.push({ name: 'K8sLoggingWorkbench', query: { clusterId: String(context.clusterId), namespace: query?.namespace || context.namespace, view: 'query', scope: query?.scope || 'namespace', pod: query?.pod, container: query?.container, start: query?.start || context.start, end: query?.end || context.end, range: 'custom', keyword: query ? undefined : trace.value?.traceId || context.traceId, keywords: query?.keywords, keywordMatch: query?.keywordMatch, keywordMode: query?.keywordMode || 'contains', ignoreCase: query?.ignoreCase ? 'true' : undefined, resourceEntry: '1' } })
}
function returnToSourceLogging() {
  if (!investigationSession?.returnToSource()) openLogging()
}
function openWorkloads() { void router.push({ path: '/kubernetes/workloads', query: { clusterId: String(context.clusterId), namespace: context.namespace, tab: 'pods' } }) }
function currentWindowMinutes(): number {
  const diff = Math.round((Date.parse(context.end) - Date.parse(context.start)) / 60000)
  return Number.isFinite(diff) && diff >= 15 && diff <= 360 ? diff : 45
}
function diagnoseCurrentTrace() {
  if (!trace.value || !context.clusterId) return
  openAIOpsDiagnosis({
    scenario: 'k8s_trace',
    clusterId: context.clusterId,
    namespace: context.namespace || selectedSpan.value?.logsContext?.namespace || 'default',
    traceId: trace.value.traceId,
    spanId: context.spanId || undefined,
    windowMinutes: currentWindowMinutes(),
  })
}
function chatCurrentTrace() {
  if (!trace.value || !context.clusterId) return
  const ns = context.namespace || selectedSpan.value?.logsContext?.namespace || 'default'
  const target = {
    scenario: 'k8s_trace' as const,
    clusterId: context.clusterId,
    namespace: ns,
    traceId: trace.value.traceId,
    spanId: context.spanId || undefined,
    windowMinutes: currentWindowMinutes(),
  }
  const spanHint = selectedSpan.value ? `（重点关注片段 ${selectedSpan.value.serviceName} :: ${selectedSpan.value.name}）` : ''
  openAIOpsInvestigationChat(
    `请帮我解包并深潜分析集群 #${context.clusterId} 命名空间 ${ns} 的调用链 TraceID ${trace.value.traceId}${spanHint}，找出独占耗时最高的瓶颈 Span 与报错原因，若涉及外部中间件或宿主机请继续联动核查`,
    target
  )
}
async function copyLink() { copiedError.value = ''; await writeRoute(); const url = new URL(router.resolve(tracingLocation(context)).href, window.location.origin).href; copied.value = await copyLogText(url); if (!copied.value) copiedError.value = '无法自动复制，请复制浏览器地址栏中的链接。'; clearTimeout(copiedTimer); copiedTimer = setTimeout(() => { copied.value = false }, 2500) }
function beginResize(event: PointerEvent) {
  if (event.button !== 0 || !workspace.value) return
  event.preventDefault(); resizeCleanup?.(); const element = workspace.value
  const move = (e: PointerEvent) => { const rect = element.getBoundingClientRect(); if (rect.width > 0) splitPercent.value = Math.round(Math.min(72, Math.max(35, (e.clientX - rect.left) / rect.width * 100))) }
  const end = () => { document.removeEventListener('pointermove', move); document.removeEventListener('pointerup', end); document.removeEventListener('pointercancel', end); resizeCleanup = undefined }
  document.addEventListener('pointermove', move); document.addEventListener('pointerup', end); document.addEventListener('pointercancel', end); resizeCleanup = end
}
async function switchMobileTab(tab: 'trace' | 'logs') { mobileTab.value = tab; await nextTick(); document.getElementById(tab === 'trace' ? 'trace-tab' : 'logs-tab')?.focus() }

watch(() => [context.traceId, context.namespace, context.start, context.end], () => { clearTrace(); validationError.value = '' }, { flush: 'sync' })
watch(() => tracingSearchSignature(context), () => { clearSearch(); clearTrace(); validationError.value = '' }, { flush: 'sync' })
watch(() => context.namespace, namespace => {
  if (statusFailure.value?.code === 'TRACE_SCOPE_DENIED' && status.value && (status.value.allNamespaces || status.value.allowedNamespaces.includes(namespace))) statusFailure.value = null
})
watch(() => route.query, async query => {
  if (!initialized) return
  const next = parseTracingRoute(query), previous = { ...context }
  if (JSON.stringify(next) === JSON.stringify(previous)) return
  Object.assign(context, next)
  if (next.clusterId !== previous.clusterId) {
    if (!clusters.value.some(cluster => cluster.id === next.clusterId)) { clearTrace(); status.value = null; statusFailure.value = { status: 403, code: 'CLUSTER_DENIED', message: '当前账号无权访问链接指定的集群。' }; return }
    await loadCluster(true)
  } else if (next.traceId !== previous.traceId || next.namespace !== previous.namespace || next.start !== previous.start || next.end !== previous.end) {
    if (validTraceId(next.traceId) && traceReady.value) await executeQuery()
    else if (context.mode === 'search' && traceReady.value && !searchResult.value) await executeSearch()
  }
  else if (tracingSearchSignature(next) !== tracingSearchSignature(previous)) { if (context.mode === 'search' && traceReady.value) await executeSearch() }
  else if (next.spanId !== previous.spanId && trace.value) { await prepareSpanLogMode(); await loadLogs(!wholeTraceLogs.value) }
})
function accessDenied(event: Event) {
  const id = (event as CustomEvent<{ clusterId?: number }>).detail?.clusterId
  if (id !== undefined && id !== context.clusterId) return
  // Query handlers classify their own failures. External revocation invalidates retained evidence.
  if (loading.value || searchLoading.value || logsLoading.value || logsMoreLoading.value || statusLoading.value) return
  clearTrace(); clearSearch(); statusFailure.value = { status: 403, code: 'ACCESS_REVOKED', message: '集群访问权限可能已变更，已清除当前结果。请刷新连接状态后重试。' }
}
watch(context, () => investigationSession?.updateDraft(tracingLocation(context).query), { deep: true })
let firstActivation = true
onActivated(async () => {
  if (firstActivation) { firstActivation = false; return }
  if (!context.clusterId) return
  const clusterId = context.clusterId, generation = clusterGeneration
  const [traceState, logState] = await Promise.allSettled([getTracingStatus(clusterId), getTracingLoggingStatus(clusterId)])
  if (disposed || generation !== clusterGeneration || clusterId !== context.clusterId) return
  if (traceState.status === 'fulfilled') {
    if (status.value && status.value.generation !== traceState.value.generation) { clearTrace(); clearSearch() }
    status.value = traceState.value
    if ((!traceState.value.readOnlyConfigured && context.mode !== 'services') || !traceState.value.allNamespaces && (!context.namespace || !traceState.value.allowedNamespaces.includes(context.namespace))) {
      clearTrace(); clearSearch(); statusFailure.value = { status: 403, code: 'TRACE_SCOPE_DENIED', message: '查询范围或访问权限已变更，请重新选择范围后查询。' }
    }
  } else if ([401, 403, 404].includes(tracingError(traceState.reason).status)) {
    clearTrace(); clearSearch(); statusFailure.value = tracingError(traceState.reason)
  }
  if (logState.status === 'fulfilled') {
    loggingStatus.value = logState.value
    const scope = logState.value.accessScope
    if (!loggingReady(logState.value) || scope && !scope.allNamespaces && logQuery.value && !scope.namespaces.includes(logQuery.value.namespace)) { logs.value = null; logQuery.value = null }
  } else if ([401, 403, 404].includes(tracingError(logState.reason).status)) {
    logs.value = null; logQuery.value = null; loggingStatusFailure.value = tracingError(logState.reason)
  }
})
onDeactivated(() => { resizeCleanup?.(); settingsOpen.value = false })
onMounted(() => { void initialize(); window.addEventListener('kubernetes-access-denied', accessDenied) })
onBeforeUnmount(() => { disposed = true; initializeGeneration++; clusterGeneration++; searchController?.abort(); statusController?.abort(); traceController?.abort(); logController?.abort(); moreController?.abort(); resizeCleanup?.(); clearTimeout(copiedTimer); window.removeEventListener('kubernetes-access-denied', accessDenied) })
</script>

<style scoped>
.tracing-workbench { --trace-bg:#f5f6f8; --trace-panel:#fff; --trace-ink:#202b35; --trace-muted:#596977; --trace-line:#dfe5eb; --trace-active:#29465d; --trace-on-active:#fff; --trace-tint:#edf3f7; --trace-subtle:#f7f9fb; --trace-bar:#51839f; --trace-error:#b93e42; --trace-success:#277457; --trace-warn:#855b20; --trace-warn-bg:#fbf6ec; --trace-mono:ui-monospace,SFMono-Regular,Consolas,monospace; color:var(--trace-ink); font-size:14px; line-height:1.5; min-width:0; padding-bottom:20px; }
.tracing-workbench :deep(button),.tracing-workbench :deep(select),.tracing-workbench :deep(input) { font-family:inherit; }.tracing-workbench :deep(button) { cursor:pointer; }.tracing-workbench :deep(button:disabled) { cursor:not-allowed; opacity:.5; }.tracing-workbench :deep(:is(button,input,select,summary,[tabindex]):focus-visible) { outline:2px solid var(--trace-bar); outline-offset:3px; }.tracing-workbench :deep(.trace-button) { display:inline-flex; align-items:center; justify-content:center; gap:6px; min-height:36px; padding:7px 12px; border:1px solid var(--trace-line); border-radius:6px; background:var(--trace-panel); color:var(--trace-ink); font-size:12px; font-weight:500; line-height:1.4; }.tracing-workbench :deep(.trace-button:hover:not(:disabled)) { border-color:var(--trace-bar); background:var(--trace-tint); }.tracing-workbench :deep(.trace-button.primary) { background:var(--trace-active); color:var(--trace-on-active); border-color:var(--trace-active); }.tracing-workbench :deep(.trace-button.primary:hover:not(:disabled)) { background:#365a75; }.tracing-workbench :deep(.trace-button.small) { min-height:32px; padding:5px 9px; font-size:12px; }.tracing-workbench :deep(.trace-button.danger) { color:var(--trace-error); }
.trace-cluster-select { width: 200px; }
.tracing-workbench :deep(.k8s-page-actions .el-button) {
  --el-button-hover-text-color: #245e99;
}
.trace-views { display:flex; gap:6px; align-items:center; flex-wrap:wrap; }.trace-views button { padding:8px 14px; border:1px solid var(--trace-line); border-radius:5px; background:var(--trace-panel); color:var(--trace-muted); font-size:12px; }.trace-views button[aria-pressed=true] { color:var(--trace-on-active); background:var(--trace-active); border-color:var(--trace-active); }.trace-views { padding:10px 16px; border-bottom:1px solid var(--trace-line); }.trace-views button { padding:5px 10px; }.trace-ai-actions { margin-left:auto; display:inline-flex; gap:6px; align-items:center; }.trace-views .trace-ai-btn { border-color:#cbd5e1; color:#1e293b; font-weight:600; background:#f8fafc; }.trace-views .trace-ai-btn:hover { border-color:#0f172a; background:#f1f5f9; }.trace-views .trace-ai-btn.is-diagnose { background:#0f172a; border-color:#0f172a; color:#f8fafc; }.trace-views .trace-ai-btn.is-diagnose:hover { background:#1e293b; border-color:#1e293b; }.search-fields { display:flex; flex:1 1 100%; flex-wrap:wrap; align-items:end; gap:12px; }.search-fields label { flex:1 1 150px; }.search-fields .search-service { flex:2 1 220px; }.search-fields .error-only { flex:0 1 auto; display:flex; flex-direction:row; align-items:center; min-height:38px; padding-bottom:2px; }.search-fields .error-only input { width:15px; height:15px; accent-color:var(--trace-active); }.search-condition-hint { width:100%; color:var(--trace-muted); font-size:11px; line-height:1.7; }.search-return { display:flex; flex-wrap:wrap; align-items:center; gap:12px; }.search-return span { color:var(--trace-muted); font-size:12px; }
.scope-toolbar { display:flex; align-items:center; flex-wrap:wrap; gap:10px 14px; padding-bottom:12px; border-bottom:1px solid var(--k8s-border-soft); }
.scope-toolbar .namespace-field { flex-direction:row; align-items:center; gap:10px; flex-wrap:wrap; }
.namespace-field :deep(.el-select) { width:200px; max-width:100%; }
.capability-status { margin-left:auto; display:flex; flex-wrap:wrap; gap:14px; font-size:12px; color:var(--trace-muted); }.capability-status span { display:flex; align-items:center; gap:6px; }.capability-status i { width:6px; height:6px; border-radius:50%; background:currentColor; }.capability-status .available { color:var(--trace-success); }.capability-status .unavailable { color:var(--trace-error); }
.query-toolbar.k8s-filter-stacked {
  --trace-muted: var(--k8s-text-secondary);
  --trace-active: #29465d;
  --trace-bar: #51839f;
  --trace-error: #b93e42;
  --trace-success: #277457;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 12px;
  padding: 12px var(--k8s-page-padding);
  color: var(--k8s-text-primary);
  color-scheme: light;
}
.trace-query-fields { display:flex; flex-wrap:wrap; align-items:end; gap:12px; min-width:0; }.query-toolbar label { display:flex; flex-direction:column; gap:6px; font-size:var(--k8s-page-caption-size); color:var(--k8s-text-secondary); }.trace-id-field { position:relative; flex:1 1 280px; }.field-hint { position:absolute; top:0; right:0; color:var(--trace-muted); font-size:11px; }.trace-query-fields input:not([type='checkbox']) { min-width:0; width:100%; height:32px; padding:0 10px; border:1px solid var(--k8s-border); border-radius:var(--el-border-radius-base); background:var(--k8s-surface); color:var(--k8s-text-regular); font-size:var(--k8s-page-control-size); }.trace-id-field input { font-family:var(--trace-mono); }.time-fields { display:flex; gap:10px; }.query-toolbar .query-submit { min-height:32px; font-size:var(--k8s-page-control-size); }.query-bottom { width:100%; display:flex; flex-wrap:wrap; gap:8px; align-items:center; justify-content:space-between; font-size:11px; color:var(--trace-muted); }.quick-ranges { display:flex; gap:12px; }.quick-ranges button { padding:0; background:transparent; border:0; color:var(--trace-muted); font-size:11px; }.quick-ranges button:hover { color:var(--trace-active); text-decoration:underline; }.inline-error { font-size:12px; color:var(--trace-error); width:100%; }
.notice { padding:12px 14px; border:1px solid var(--trace-line); background:var(--trace-warn-bg); color:var(--trace-warn); border-radius:6px; font-size:12px; line-height:1.7; }.error-notice { color:var(--trace-error); }.empty-panel { border:1px solid var(--trace-line); border-radius:8px; background:var(--trace-panel); padding:42px 28px; }.empty-symbol { display:inline-grid; place-items:center; width:40px; height:40px; color:var(--trace-muted); border:1px solid var(--trace-line); border-radius:10px; margin-bottom:16px; font-size:20px; }.empty-panel h2 { font-size:18px; font-weight:500; }.empty-panel>p { max-width:720px; margin-top:9px; font-size:13px; color:var(--trace-muted); line-height:1.8; }.empty-actions { display:flex; flex-wrap:wrap; gap:8px; margin-top:20px; }.access-guide { margin-top:24px; padding-top:18px; border-top:1px solid var(--trace-line); color:var(--trace-muted); font-size:12px; max-width:850px; }.access-guide summary { cursor:pointer; color:var(--trace-ink); }.access-guide ol { margin:10px 0 10px 20px; line-height:1.9; }.query-progress { background:var(--trace-panel); border:1px solid var(--trace-line); border-radius:8px; padding:30px; color:var(--trace-muted); font-size:13px; }.loading-line { display:block; width:45%; height:3px; background:var(--trace-bar); margin-bottom:16px; }
.investigation-workspace { display:grid; grid-template-columns:minmax(0,var(--trace-left)) 14px minmax(0,1fr); align-items:start; min-width:0; }.trace-panel,.logs-panel { background:var(--trace-panel); border:1px solid var(--trace-line); border-radius:8px; min-width:0; overflow:hidden; }.split-handle { align-self:stretch; min-height:300px; cursor:col-resize; display:flex; justify-content:center; align-items:center; touch-action:none; }.split-handle span { width:3px; height:40px; background:var(--trace-line); border-radius:2px; }.split-handle:hover span,.split-handle:focus-visible span { background:var(--trace-bar); }.logs-panel>.panel-heading { padding:16px; display:flex; align-items:center; justify-content:space-between; gap:10px; flex-wrap:wrap; border-bottom:1px solid var(--trace-line); }.logs-panel h2 { font-size:15px; font-weight:600; }.logs-panel .panel-heading p { font-size:11px; color:var(--trace-muted); margin-top:4px; overflow-wrap:anywhere; }.log-mode { display:flex; gap:2px; border:1px solid var(--trace-line); padding:3px; border-radius:6px; }.log-mode button { padding:4px 7px; background:transparent; color:var(--trace-muted); border:0; border-radius:3px; font-size:11px; }.log-mode button[aria-pressed=true] { background:var(--trace-tint); color:var(--trace-ink); }.association-caption { display:flex; flex-wrap:wrap; gap:4px 8px; padding:12px 16px; background:var(--trace-subtle); border-bottom:1px solid var(--trace-line); font-size:11px; color:var(--trace-muted); }.association-caption strong { color:var(--trace-ink); font-weight:500; overflow-wrap:anywhere; }.association-caption small { display:block; width:100%; font-size:11px; }.log-state { padding:28px 18px; }.log-state h3 { font-size:14px; font-weight:500; }.log-state .trace-button { margin:0 6px 6px 0; }.log-state p { color:var(--trace-muted); font-size:12px; line-height:1.8; margin:9px 0 16px; }.logs-footer { display:flex; justify-content:space-between; align-items:center; gap:8px; border-top:1px solid var(--trace-line); padding:12px 14px; font-size:11px; color:var(--trace-muted); }.logs-panel :deep(.log-viewer) { border:0; border-radius:0; }.logs-panel :deep(.log-viewer .viewer-toolbar) { flex-wrap:wrap; gap:8px; }.logs-panel :deep(.log-viewer .viewer-actions) { flex-wrap:wrap; }.logs-panel :deep(.log-viewer .log-find) { flex-wrap:wrap; }.logs-panel :deep(.log-viewer .log-find-input) { flex-basis:180px; }.mobile-tabs { display:none; }
.empty-panel.empty-panel--ready {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  min-height: 168px;
  padding: 16px 20px;
  text-align: center;
}

.empty-panel--ready .empty-symbol {
  width: 34px;
  height: 34px;
  margin: 0 0 8px;
  font-size: 18px;
}

.empty-panel--ready h2 {
  margin: 0;
  font-size: 16px;
  font-weight: 600;
  line-height: 1.4;
}

.empty-panel--ready > p {
  max-width: 32rem;
  margin: 4px 0 0;
  line-height: 1.55;
}

.empty-panel--ready .empty-actions {
  justify-content: center;
  margin-top: 12px;
}

/* Embedded logs use stacked rows at every viewport: panel width can change independently. */
.logs-panel :deep(.log-viewer .column-labels) { display:none; }
.logs-panel :deep(.log-viewer .log-line) { grid-template-columns:minmax(0,1fr) auto auto; gap:6px 10px; }
.logs-panel :deep(.log-viewer .log-line time) { grid-column:1; grid-row:1; }
.logs-panel :deep(.log-viewer .severity) { grid-column:2; grid-row:1; }
.logs-panel :deep(.log-viewer .line-actions) { grid-column:3; grid-row:1; justify-content:flex-end; }
.logs-panel :deep(.log-viewer .log-origin) { grid-column:1 / -1; grid-row:2; display:flex; align-items:baseline; flex-wrap:wrap; gap:4px 8px; }
.logs-panel :deep(.log-viewer .log-origin span) { max-width:100%; }
.logs-panel :deep(.log-viewer .log-message) { grid-column:1 / -1; grid-row:3; min-width:0; }
@media(max-width:1200px) { .capability-status { margin-left:0; }.scope-toolbar .icon-button { margin-left:auto; }.time-fields { flex:1 1 400px; }.time-fields label { flex:1; min-width:0; }.investigation-workspace { grid-template-columns:minmax(0,var(--trace-left)) 12px minmax(0,1fr); } }
@media(max-width:900px) { .mobile-tabs { display:flex; gap:4px; border:1px solid var(--trace-line); border-radius:7px; padding:4px; background:var(--trace-panel); }.mobile-tabs button { flex:1; min-height:36px; padding:7px; border:0; border-radius:4px; background:transparent; color:var(--trace-muted); font-size:13px; }.mobile-tabs button[aria-selected=true] { background:var(--trace-active); color:var(--trace-on-active); }.investigation-workspace { display:block; }.split-handle { display:none; }.mobile-trace .logs-panel,.mobile-logs .trace-panel { display:none; } }
@media(max-width:600px) { .capability-status { flex-basis:100%; margin-left:0; font-size:12px; }.trace-id-field { flex-basis:100%; }.time-fields { flex-basis:100%; flex-wrap:wrap; min-width:0; }.time-fields label { flex-basis:100%; }.query-toolbar .query-submit { width:100%; }.query-bottom { gap:10px; }.empty-panel { padding:24px 18px; }.empty-panel h2 { font-size:17px; }.logs-panel>.panel-heading { padding:12px; }.logs-panel :deep(.log-viewer .column-labels) { display:none; } }
@media(pointer:coarse) { .tracing-workbench :deep(button),.tracing-workbench :deep(select),.tracing-workbench :deep(input),.tracing-workbench :deep(summary) { min-height:44px; } .tracing-workbench .span-row { height:52px; } .tracing-workbench .collapse-span { min-height:40px; } }
@media(prefers-color-scheme:dark) { .tracing-workbench { --trace-bg:#151c24; --trace-panel:#1d2630; --trace-ink:#e8eef4; --trace-muted:#abb9c8; --trace-line:#3d4a59; --trace-active:#aac9e0; --trace-on-active:#17232d; --trace-tint:#2c3b49; --trace-subtle:#232e39; --trace-bar:#91bdd7; --trace-error:#ffa2a4; --trace-success:#96d6b7; --trace-warn:#e9c389; --trace-warn-bg:#342d23; background:var(--trace-bg); padding:16px; border-radius:8px; color-scheme:dark; } .tracing-workbench :deep(.trace-button.primary:hover:not(:disabled)) { background:#c2d9ea; } .tracing-workbench .logs-panel :deep(.log-viewer) { color-scheme:light; } }
@media(prefers-reduced-motion:reduce) { .tracing-workbench * { scroll-behavior:auto !important; transition:none !important; } }
.apm-search-scope { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 10px; overflow-wrap: anywhere }
.fallback-hint { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; color: var(--trace-warn); margin-top: 2px; }
.inline-jump-btn { padding: 1px 6px; border: 1px solid var(--trace-line); border-radius: 4px; background: var(--trace-panel); color: var(--trace-ink); font-size: 11px; line-height: 1.4; }
.inline-jump-btn:hover { border-color: var(--trace-bar); background: var(--trace-tint); }
</style>
