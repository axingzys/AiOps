<template>
  <main class="logging-workbench k8s-page-flow" aria-labelledby="logging-workbench-title">
    <KubernetesPageHeader title-id="logging-workbench-title" title="日志查询" :icon="DocumentChecked">
      <template #caption>
        <div v-if="selectedClusterId" class="connection-inline">
          <span class="connection-source">Loki</span>
          <span class="connection-state" :class="statusTone"><i />{{ statusLabel }}</span>
          <span class="connection-target">
            {{ loggingStatus?.config?.endpoint?.namespace || selectedClusterName }}
            <template v-if="loggingStatus?.config?.endpoint?.serviceName"> / {{ loggingStatus.config.endpoint.serviceName }}</template>
          </span>
          <el-tooltip
            :content="`上次连接验证：${formatDate(loggingStatus?.health?.lastCheckedAt)}。日志范围与保留时间由 Loki 决定。`"
            placement="bottom"
          >
            <button type="button" class="connection-info" aria-label="查看连接说明">
              <el-icon><InfoFilled /></el-icon>
            </button>
          </el-tooltip>
        </div>
        <span v-else>按集群和资源范围查询 Kubernetes 日志</span>
      </template>
      <template #actions>
        <el-button v-if="workloadReturnLocation" link @click="router.push(workloadReturnLocation)">
          <el-icon><ArrowLeft /></el-icon>返回工作负载
        </el-button>
        <el-select
          :model-value="selectedClusterId"
          class="cluster-select"
          :loading="clustersLoading"
          :disabled="clustersLoading || clusters.length === 0"
          placeholder="选择集群"
          aria-label="选择日志工作台集群"
          @change="selectCluster"
          ><el-option
            v-for="cluster in clusters"
            :key="cluster.id"
            :label="cluster.alias || cluster.name"
            :value="cluster.id"
        /></el-select>
        <el-button
          :loading="statusLoading"
          :disabled="!selectedClusterId"
          aria-label="刷新日志工作台"
          @click="refresh"
          ><el-icon><Refresh /></el-icon
        ></el-button>
        <el-button
          v-if="canConfigure && selectedClusterId"
          :aria-expanded="connectionSettings"
          @click="connectionSettings = !connectionSettings"
        >
          <el-icon><Setting /></el-icon
          ><span class="settings-label">{{
            connectionSettings ? '收起设置' : '连接设置'
          }}</span>
        </el-button>
      </template>
    </KubernetesPageHeader>

    <section v-if="isLegacyMigration" class="migration-notice" role="status">
      <strong>旧日志入口已迁移到独立工作台</strong>
      <span>原链接中的集群与查询上下文已经保留。</span>
    </section>

    <section v-if="clusterError" class="error-notice" role="alert">
      <strong>无法读取可访问集群</strong>
      <span>{{ clusterError }}</span>
      <el-button link @click="loadClusters">重试</el-button>
    </section>

    <template v-else-if="selectedClusterId">
      <section v-if="statusError" class="error-notice" role="alert">
        <strong>日志状态读取失败</strong>
        <span>{{ statusError }}</span>
      </section>

      <section v-if="!canConfigure && loggingStatus?.health?.errorCode && !statusError" class="error-notice" role="alert">
        <strong>日志连接需要处理</strong>
        <span>{{ loggingStatus.health.message }}</span>
      </section>

      <section
        v-if="loggingStatus?.accessScope && !loggingStatus.accessScope.allNamespaces && !statusError"
        class="migration-notice"
        role="status"
      >
        <strong>日志查询范围</strong>
        <span>仅可查询已授权的命名空间：{{ loggingStatus.accessScope.namespaces.join('、') }}</span>
      </section>

      <section
        v-if="canConfigure && loggingStatus?.bound && !loggingStatus.config.dataScope?.mode && !statusError"
        class="migration-notice"
        role="status"
      >
        <strong>尚未确认日志数据范围</strong>
        <span>确认 Loki 仅采集当前集群，或设置共享数据源的集群范围后，命名空间成员才能查询日志。</span>
        <el-button link @click="connectionSettings = true">确认数据范围</el-button>
      </section>

      <LoggingConnectionForm
        v-if="
          !statusLoading &&
          !statusError &&
          loggingStatus?.mode !== 'managed' &&
          (!loggingStatus?.bound || connectionSettings || loggingStatus?.readOnlyAccess?.configured === false)
        "
        :cluster-id="selectedClusterId"
        :cluster-name="selectedClusterName"
        :status="loggingStatus"
        @saved="onConnectionSaved"
      />

      <nav aria-label="日志工作台功能" class="workbench-compact-nav">
        <div class="nav-mode-group">
          <button
            v-for="item in primaryModes"
            :key="item.value"
            type="button"
            class="nav-mode-btn"
            :class="{ active: currentView === item.value }"
            :aria-current="currentView === item.value ? 'page' : undefined"
            @click="goToView(item.value)"
          >
            <el-icon aria-hidden="true"><component :is="item.icon" /></el-icon>
            <span>{{ item.label }}</span>
          </button>
        </div>
        <div class="nav-drawer-group">
          <button
            v-for="item in drawerViews"
            :key="item.value"
            type="button"
            class="nav-drawer-btn"
            :class="{ active: currentView === item.value }"
            :aria-current="currentView === item.value ? 'page' : undefined"
            :aria-expanded="currentView === item.value"
            @click="toggleDrawerView(item.value)"
          >
            <el-icon aria-hidden="true"><component :is="item.icon" /></el-icon>
            <span>{{ item.label }}</span>
          </button>
        </div>
      </nav>

      <div
        class="workbench-body"
        :class="{ 'has-open-drawer': isDrawerView, 'has-docked-split': showDockedSplit }"
      >
        <div
          v-if="!isDrawerView || primaryWorkspaceActivated || Boolean(queryResult)"
          v-show="!isDrawerView || showDockedSplit"
          class="workbench-primary-col"
        >
          <KubernetesFilterBar
            as="section"
            stacked
            class="surface context-surface"
            aria-label="日志查询条件"
          >
            <header class="filter-heading">
              <h2>
                <el-icon><Filter /></el-icon>查询条件
                <span class="context-kind">{{ scopeLabel(context.scope) }}</span>
              </h2>
              <div class="filter-tools">
                <button
                  type="button"
                  :disabled="queryLoading || tailing || tailLoading"
                  @click="resetFilters"
                >
                  重置筛选
                </button>
                <button type="button" :disabled="queryLoading || tailing || tailLoading" @click="restoreSelectionDefaults">恢复默认</button>
                <button
                  type="button"
                  :aria-expanded="!filtersCollapsed"
                  @click="filtersCollapsed = !filtersCollapsed"
                >
                  {{ filtersCollapsed ? '展开筛选' : '收起筛选'
                  }}<el-icon
                    ><ArrowDown v-if="filtersCollapsed" /><ArrowUp v-else
                  /></el-icon>
                </button>
              </div>
            </header>
            <p v-if="filtersCollapsed" class="filter-summary">
              {{ context.namespace }} ·
              {{ loggingResourceSummary(context) }}<span v-if="context.keywords.length || context.keyword">
                ·
                {{
                  [context.keyword, ...context.keywords].filter(Boolean).join(' / ')
                }}</span
              ><button
                type="button"
                :disabled="
                  currentView === 'tail'
                    ? tailLoading || !tailAvailable
                    : queryLoading || !queryAvailable
                "
                @click="currentView === 'tail' ? toggleTail() : runQuery(true)"
              >
                {{
                  currentView === 'tail'
                    ? tailing
                      ? '停止跟随'
                      : '开始跟随'
                    : '查询日志'
                }}
              </button>
            </p>
            <form
              ref="filterForm"
              tabindex="-1"
              v-show="!filtersCollapsed"
              class="context-form"
              @submit.prevent="currentView === 'tail' ? toggleTail() : runQuery(true)"
              @keydown.ctrl.enter.prevent="
                currentView === 'tail' ? toggleTail() : runQuery(true)
              "
              @keydown.meta.enter.prevent="
                currentView === 'tail' ? toggleTail() : runQuery(true)
              "
            >
              <LoggingFilters
                :cluster-id="selectedClusterId"
                :context="context"
                :disabled="queryLoading || tailing || tailLoading"
                :live="currentView === 'tail'"
                :validate-remembered="rememberedResources"
                @resource-validity="rememberedSelectionError = $event"
                @selection-change="rememberedResources = false; rememberedSelectionError = ''"
              >
                <div class="form-action">
                  <label v-if="currentView !== 'tail'" class="auto-expand-preference"><input v-model="autoExpand" type="checkbox" />查询成功后自动放大</label>
                  <el-button
                    v-if="currentView !== 'tail'"
                    native-type="submit"
                    class="black-button"
                    :loading="queryLoading"
                    :disabled="!queryAvailable"
                    ><el-icon><Search /></el-icon>查询日志</el-button
                  >
                  <el-button
                    v-else
                    native-type="button"
                    :class="tailing ? 'stop-button' : 'black-button'"
                    :loading="tailLoading"
                    :disabled="!tailAvailable"
                    @click="toggleTail"
                    ><el-icon
                      ><VideoPause v-if="tailing" /><VideoPlay v-else /></el-icon
                    >{{ tailing ? '停止跟随' : '开始跟随' }}</el-button
                  >
                </div>
              </LoggingFilters>
              <p v-if="rememberedSelectionError" class="inline-error" role="alert">{{ rememberedSelectionError }}</p>
            </form>
            <p
              v-if="contextError || operationError"
              class="form-error"
              role="alert"
            >
              {{ contextError || operationError }}
            </p>
          </KubernetesFilterBar>

          <div v-if="investigationReturn && currentView !== 'tail'" class="investigation-notice" role="status">
            <span>正在此容器中继续排查。返回时恢复原查询条件与当时的固定时间范围。</span>
            <el-button :disabled="queryLoading || moreLoading" @click="returnToOriginalQuery">返回原查询</el-button>
          </div>
          <div v-if="stoppedTail && currentView === 'tail'" class="investigation-notice" role="status" data-testid="tail-stopped-notice">
            <div><strong>{{ stoppedTail.reason }}</strong><p>停止时间：{{ formatDate(stoppedTail.at) }}。已接收日志保留在下方；“开始跟随”会开启新会话。</p><p>补查使用停止时的资源和筛选条件，只覆盖停止至点击时刻，可能受保留时间和查询上限影响。</p></div>
            <el-button :disabled="tailLoading || queryLoading || !queryAvailable" @click="prepareTailCatchup">补查停止至今</el-button>
          </div>
          <p v-if="catchupNotice && currentView !== 'tail'" class="dirty-notice" role="status">{{ catchupNotice }}</p>
          <p
            v-if="dirtyQuery && currentView !== 'tail'"
            class="dirty-notice"
            role="status"
          >
            筛选条件已修改，点击查询更新结果。导出仍使用上次查询条件。
          </p>
          <LoggingHistogram
            v-if="currentView !== 'tail' && (queryResult || queryLoading)"
            :result="histogramResult"
            :loading="queryLoading || histogramLoading"
            :error="histogramError"
            :disabled="queryLoading || moreLoading || dirtyQuery"
            :can-zoom-out="rangeHistoryStack.length > 0"
            :can-shift-range="canShiftQueryRange"
            @select-range="selectHistogramRange"
            @zoom-out="zoomOutHistogramRange"
            @shift-range="shiftHistogramRange"
            @retry="retryHistogram"
          />
          <LoggingLogViewer
            :expanded="logsExpanded"
            @update:expanded="setLogsExpanded"
            :lines="queryResult?.lines || []"
            :terms="lastTerms"
            :ignore-case="lastQuery?.ignoreCase"
            :regex="lastQuery?.keywordMode === 'regex'"
            :loading="queryLoading || exportLoading"
            :queried="Boolean(queryResult)"
            :live="tailing"
            :ascending="currentView === 'tail'"
            :truncated="queryResult?.truncated"
            :duration="
              currentView !== 'tail' ? queryResult?.stats.durationMs : undefined
            "
            :warnings="queryResult?.warnings"
            :range-start="currentView !== 'tail' ? lastQuery?.start : undefined"
            :range-end="currentView !== 'tail' ? lastQuery?.end : undefined"
            :has-more="currentView !== 'tail' && Boolean(queryResult?.nextCursor)"
            :more-loading="moreLoading"
            :more-error="moreError"
            :filter-disabled="currentView !== 'query' || dirtyQuery || queryLoading || moreLoading"
            :more-disabled="dirtyQuery || queryLoading"
            :export-limit="lastQuery?.limit"
            :trace-navigation="true"
            @load-more="loadMoreLogs"
            @filter="applyFieldFilter"
            @context="openContext"
            @trace="openTrace"
            @query-identifier="openIdentifierLogs"
            @export="downloadLogs"
          >
            <template #summary>
              <div v-if="lastQuery" class="executed-query-summary"><span>{{ executedQuerySummary }}</span><button class="viewer-slot-action" type="button" @click="editQueryConditions">修改查询条件</button></div>
            </template>
            <template
              v-if="queryResult && !tailing && currentView === 'query'"
              #actions
            >
              <button
                class="viewer-slot-action"
                type="button"
                :disabled="!queryResult.lines.length || queryLoading || moreLoading || exportLoading"
                @click="loadedExportVisible = true"
              >
                导出已加载
              </button>
              <button
                class="viewer-slot-action"
                type="button"
                :disabled="!queryResult.queryId"
                @click="saveCurrentQuery"
              >
                <el-icon><Star /></el-icon>收藏查询
              </button>
              <button
                class="viewer-slot-action"
                type="button"
                :disabled="!queryResult.queryId"
                @click="openShareForCurrentQuery"
              >
                <el-icon><Share /></el-icon>分享查询
              </button>
            </template>
          </LoggingLogViewer>
        </div>

        <aside
          v-if="isDrawerView"
          class="workbench-side-drawer"
          :aria-label="`${viewLabels[currentView]}面板`"
          @keydown.esc="onDrawerEscape"
        >
          <div class="drawer-toolbar">
            <span class="drawer-toolbar-title">
              <el-icon aria-hidden="true"><component :is="viewIcons[currentView]" /></el-icon>
              <span>{{ viewLabels[currentView] }}</span>
            </span>
            <button
              type="button"
              class="drawer-close-btn"
              aria-label="收起面板返回日志检索"
              @click="goToView('query')"
            >
              <el-icon aria-hidden="true"><Close /></el-icon>收起面板
            </button>
          </div>

          <LoggingQueryLibrary v-if="currentView === 'saved'" kind="saved"
            :saved="savedItems" :loading="savedLoading" :error="savedError" :removing-id="removingSavedId"
            @restore-saved="restoreSaved" @remove="removeSaved" @retry="loadSaved()" />
          <LoggingQueryLibrary v-else-if="currentView === 'history'" kind="history"
            :history="historyItems" :loading="historyLoading" :error="historyError"
            @restore-history="restoreHistory" @retry="loadHistory()" />

          <section v-else class="surface share-surface">
            <header class="section-header">
              <div>
                <h2>临时分享</h2>
                <p>
                  分享的是受控查询条件和元数据，不包含 Loki 凭据或完整日志内容。
                </p>
              </div>
            </header>

            <div v-if="pendingShareQueryId" class="share-create">
              <div>
                <strong>当前查询可以生成临时只读链接</strong>
                <span>查询编号 {{ pendingShareQueryId }}</span>
              </div>
              <el-button
                class="black-button"
                :loading="shareCreating"
                @click="createShare"
              >
                生成分享链接
              </el-button>
            </div>

            <form class="share-lookup" @submit.prevent="loadShareFromInput">
              <label for="logging-share-id">分享编号</label>
              <input
                id="logging-share-id"
                v-model.trim="shareIdInput"
                autocomplete="off"
                placeholder="输入分享编号"
              />
              <el-button
                class="black-button"
                native-type="submit"
                :loading="shareLoading"
                :disabled="!shareIdInput"
                >读取</el-button
              >
            </form>

            <div v-if="shareUrl" class="share-link" role="status">
              <label for="logging-share-url">分享链接</label>
              <div>
                <input id="logging-share-url" :value="shareUrl" readonly />
                <el-button @click="copyShareUrl">复制链接</el-button>
              </div>
              <span>{{ shareNotice }}</span>
            </div>

            <div v-if="shareError" class="inline-error" role="alert">
              {{ shareError }}
            </div>
            <article v-else-if="sharedHistory" class="shared-query">
              <div>
                <span>Namespace</span>
                <strong>{{ sharedHistory.namespace }}</strong>
              </div>
              <div>
                <span>范围</span>
                <strong>{{ sharedHistory.scope }}</strong>
              </div>
              <div>
                <span>创建时间</span>
                <strong>{{ formatDate(sharedHistory.createdAt) }}</strong>
              </div>
              <el-button
                :disabled="!canRestoreHistory(sharedHistory)"
                @click="restoreHistory(sharedHistory)"
              >
                恢复到查询
              </el-button>
            </article>
            <LoggingOwnedShares v-if="queryAvailable" :cluster-id="selectedClusterId" :refresh-key="shareUrl" :link-for="canonicalShareUrl"
              @revoked="onShareRevoked" @denied="clearDeniedAccess" />
          </section>
        </aside>
      </div>
    </template>

    <section v-else-if="!clustersLoading" class="surface empty-state">
      当前没有可访问的 Kubernetes 集群。
    </section>
    <section v-else class="surface empty-state" aria-busy="true">
      正在读取集群列表…
    </section>
    <el-dialog
      v-model="contextVisible"
      title="日志上下文"
      class="logging-context-dialog"
      top="16px"
      :z-index="2300"
      width="min(1200px, 96vw)"
      append-to-body
    >
      <p class="context-explainer">
        {{ aroundAnchor?.pod }} / {{ aroundAnchor?.container }} ·
        已移除关键词、级别和字段筛选，高亮行为所选日志。
      </p>
      <p v-if="aroundError" role="alert" class="form-error">
        {{ aroundError }}
      </p>
      <LoggingLogViewer
        compact
        :lines="aroundLines"
        :loading="aroundLoading"
        :queried="!aroundLoading"
        :warnings="aroundWarnings"
        :truncated="aroundTruncated"
        :anchor="aroundAnchor"
      />
      <template #footer>
        <span class="context-followup-note">{{ containerWindowDescription }}；移除关键词、级别和字段筛选。</span>
        <el-button :disabled="aroundLoading || !!aroundError || !aroundAnchor || !queryAvailable" class="black-button" @click="continueInContainer">在此容器中继续查询</el-button>
      </template>
    </el-dialog>
    <el-dialog v-model="catchupRangeVisible" title="补查范围超出限制" width="min(520px, 94vw)" :z-index="2300" append-to-body>
      <p>从停止到现在已超过当前允许的 {{ maximumRangeSeconds }} 秒查询范围。</p>
      <p>可以只查询最近允许范围；更早的缺口不会自动补齐，可之后分段查询。</p>
      <p v-if="catchupProposal" class="context-followup-note">{{ formatDate(catchupProposal.range.clippedStart) }} — {{ formatDate(catchupProposal.range.end) }}</p>
      <template #footer>
        <el-button @click="catchupRangeVisible = false">取消</el-button>
        <el-button class="black-button" :disabled="!queryAvailable || queryLoading" @click="executeTailCatchup(true)">仅补查最近允许范围</el-button>
      </template>
    </el-dialog>
    <el-dialog
      v-model="loadedExportVisible"
      title="导出已加载日志"
      width="min(480px, 94vw)"
      :z-index="2300"
      append-to-body
    >
      <p>当前已加载 <strong>{{ queryResult?.lines.length || 0 }}</strong> 行，将按当前结果顺序保存，包括连续加载的日志。</p>
      <p v-if="queryResult?.truncated" class="loaded-export-notice">查询范围内仍有未加载日志；本次仅导出已加载部分。</p>
      <p class="loaded-export-description">TXT 便于阅读；JSON 包含原始字段、纳秒时间和本次查询条件。本地查找不会减少导出的行数。</p>
      <template #footer>
        <el-button @click="loadedExportVisible = false">取消</el-button>
        <el-button :disabled="!canExportLoaded" @click="downloadLoadedLogs('text')">下载 TXT</el-button>
        <el-button class="black-button" :disabled="!canExportLoaded" @click="downloadLoadedLogs('json')">下载 JSON</el-button>
      </template>
    </el-dialog>
  </main>
</template>

<script setup lang="ts">
import KubernetesPageHeader from '../components/KubernetesPageHeader.vue'
import KubernetesFilterBar from '../components/KubernetesFilterBar.vue'
import { computed, nextTick, onActivated, onDeactivated, onBeforeUnmount, onMounted, reactive, ref, toRef, watch } from 'vue'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  Clock,
  Star,
  DocumentChecked,
  Refresh,
  Search,
  Share,
  VideoPause,
  VideoPlay,
  Setting,
  InfoFilled,
  Filter,
  ArrowDown,
  ArrowUp,
  ArrowLeft,
  Close,
} from '@element-plus/icons-vue'
import {
  exportLogging,
  queryLoggingContextAround,
  saveLoggingQuery,
  listLoggingSavedQueries,
  deleteLoggingSavedQuery,
  type LoggingSavedQueryItem,
  type LoggingContextQueryParams,
  type LoggingLogLine,
  createLoggingTailSession,
  deleteLoggingTailSession,
  getClusterList,
  getLoggingShare,
  getLoggingStatus,
  listLoggingHistory,
  queryLoggingContext,
  queryLoggingHistogram,
  shareLoggingQuery,
  type Cluster,
  type LoggingHistoryItem,
  type LoggingQueryResponse,
  type LoggingStatus,
  type LoggingFieldFilter,
  type LoggingHistogramResponse,
} from '@/api/kubernetes'
import {
  buildNetworkClusterQuery,
  isCanonicalNetworkClusterQuery,
  parseNetworkClusterId,
  resolveNetworkClusterId,
} from '../network-components/networkRouteState'
import {
  LOGGING_WORKBENCH_VIEWS,
  buildLoggingQueryPayload,
  loggingContextSignature,
  loggingResourcePayload,
  loggingResourceSummary,
  buildLoggingTailPayload,
  buildLoggingWorkbenchQuery,
  contextFromLoggingHistory,
  firstQueryString,
  parseLoggingLine,
  parseLoggingSseBlock,
  parseLoggingWorkbenchContext,
  parseLoggingWorkbenchView,
  sanitizeLoggingWorkbenchQuery,
  validateLoggingContext,
  type LoggingScope,
  type LoggingWorkbenchView,
  type LoggingWorkbenchContext,
  type LoggingRange,
} from './loggingWorkbenchModel'

import { usePermissionStore } from '@/stores/permission'

import LoggingConnectionForm from './LoggingConnectionForm.vue'
import LoggingFilters from './LoggingFilters.vue'
import { useLogReadingPreferences } from './useLogReadingPreferences'
import { loggingQueryCriteria } from './loggingQueryLibrary'
import LoggingLogViewer from './LoggingLogViewer.vue'
import LoggingHistogram from './LoggingHistogram.vue'
import LoggingQueryLibrary from './LoggingQueryLibrary.vue'
import LoggingOwnedShares from './LoggingOwnedShares.vue'
import { contextFromSavedLoggingQuery } from './loggingQueryLibrary'
import { buildWorkloadReturnLocation } from './loggingResourceNavigation'
import { formatLoadedLogExport } from './loggingLoadedExport'
import { containerInvestigation, contextFromExecutedQuery, loggingCatchupRange, maximumLoggingRangeSeconds, tailAccessRevoked, tailCloseReason, type LoggingCatchupRange } from './loggingInvestigation'
import { loggingQueryFromIdentifier, tracingQueryFromLog, type LogIdentifier, type LogTraceReference } from './loggingTraceNavigation'
import { useInvestigationSession } from '@/components/investigation/investigationContext'
import { applyLoggingSelection, clearLoggingSelection, lastLoggingCluster, rememberLoggingCluster, rememberLoggingSelection } from '@/components/investigation/loggingSelectionPreferences'
import { useKubernetesPreferences } from '../composables/useKubernetesPreferences'

const permissions = usePermissionStore()
const canConfigure = computed(() => permissions.has('kubernetes:logging:manage'))
const route = useRoute()
const router = useRouter()
const investigationSession = useInvestigationSession()
const rememberedResources = ref(investigationSession?.remembered === true)
const rememberedSelectionError = ref('')
let preferencesReady = false
let preferencesPaused = false
const workloadReturnLocation = computed(() => buildWorkloadReturnLocation(route.query))
const clusters = ref<Cluster[]>([])
const clustersLoading = ref(false)
const clusterError = ref('')
const selectedClusterId = ref<number>()
const loggingStatus = ref<LoggingStatus | null>(null)
const statusLoading = ref(false)
const statusError = ref('')
const queryLoading = ref(false)
const queryResult = ref<LoggingQueryResponse | null>(null)
const histogramResult = ref<LoggingHistogramResponse>()
const histogramLoading = ref(false)
const histogramError = ref('')
const moreLoading = ref(false)
const moreError = ref('')
const loadedExportVisible = ref(false)
const canExportLoaded = computed(() => Boolean(
  selectedClusterId.value && lastQuery.value && queryResult.value?.lines.length &&
  currentView.value === 'query' && !queryLoading.value && !moreLoading.value && !exportLoading.value,
))
let histogramGeneration = 0
const operationError = ref('')
const contextError = ref('')
const historyItems = ref<LoggingHistoryItem[]>([])
const historyLoading = ref(false)
const historyError = ref('')
const sharedHistory = ref<LoggingHistoryItem | null>(null)
const shareLoading = ref(false)
const shareCreating = ref(false)
const shareError = ref('')
const shareIdInput = ref('')
const shareUrl = ref('')
const shareNotice = ref('')
const pendingShareQueryId = ref('')
const tailing = ref(false)
const tailLoading = ref(false)
const context = reactive(parseLoggingWorkbenchContext(route.query))
const pagePreferences = useKubernetesPreferences({ page: 'logging', cluster: selectedClusterId, namespace: toRef(context, 'namespace'), namespaceDefault: 'default' })

const connectionSettings = ref(false)
const filtersCollapsed = ref(false)
const filterForm = ref<HTMLElement>()
const logsExpanded = ref(false)
const { autoExpand } = useLogReadingPreferences()
let expansionDismissal = 0
function setLogsExpanded(value: boolean) {
  if (!value) expansionDismissal++
  logsExpanded.value = value
}
async function editQueryConditions() {
  setLogsExpanded(false)
  filtersCollapsed.value = false
  await nextTick()
  filterForm.value?.focus({ preventScroll: true })
  filterForm.value?.scrollIntoView({ block: 'center' })
}
const executedQuerySummary = computed(() => {
  const query = lastQuery.value
  if (!query) return ''
  return [clusters.value.find(cluster => cluster.id === selectedClusterId.value)?.name || `集群 ${selectedClusterId.value}`, query.namespace,
    loggingResourceSummary(query), ...loggingQueryCriteria(parseLoggingWorkbenchContext({ ...query })),
    `${formatDate(query.start)} — ${formatDate(query.end)}`].filter(Boolean).join(' · ')
})
const lastQuery = ref<LoggingContextQueryParams>()
const lastQueryRange = ref<LoggingRange>('15m')
const rangeHistoryStack = ref<Array<{ range: LoggingRange; start: string; end: string }>>([])
const canShiftQueryRange = computed(() => {
  if (!lastQuery.value?.start || !lastQuery.value?.end) return false
  const span = Date.parse(lastQuery.value.end) - Date.parse(lastQuery.value.start)
  return Number.isFinite(span) && span >= 1000
})
const investigationReturn = ref<{ clusterId: number; context: LoggingWorkbenchContext }>()
const aroundQuery = ref<LoggingContextQueryParams>()
const stoppedTail = ref<{ clusterId: number; at: string; reason: string; query: LoggingContextQueryParams }>()
const catchupProposal = ref<{ clusterId: number; query: LoggingContextQueryParams; range: LoggingCatchupRange }>()
const catchupRangeVisible = ref(false)
const catchupNotice = ref('')
const maximumRangeSeconds = computed(() => maximumLoggingRangeSeconds(loggingStatus.value?.config?.queryLimits?.maxRangeSeconds))
const containerWindowDescription = computed(() => maximumRangeSeconds.value >= 600 ? '查询所选日志前后各 5 分钟' : `查询所选日志前后各 ${maximumRangeSeconds.value / 2} 秒（当前范围上限）`)
const lastSignature = ref('')
const dirtyQuery = computed(
  () =>
    Boolean(lastSignature.value) &&
    lastSignature.value !== loggingContextSignature(context),
)
const lastTerms = computed(() =>
  [lastQuery.value?.keyword || '', ...(lastQuery.value?.keywords || [])].filter(
    Boolean,
  ),
)
const exportLoading = ref(false)
const contextVisible = ref(false),
  aroundLoading = ref(false),
  aroundError = ref('')
const aroundLines = ref<LoggingLogLine[]>([]),
  aroundWarnings = ref<string[]>([])
const aroundAnchor = ref<LoggingLogLine>()
const aroundTruncated = ref(false)
const removingSavedId = ref('')
const savedItems = ref<LoggingSavedQueryItem[]>([]),
  savedLoading = ref(false),
  savedError = ref('')
let queryGeneration = 0,
  aroundGeneration = 0,
  savedGeneration = 0
let disposed = false
let clusterGeneration = 0
let statusGeneration = 0
let historyGeneration = 0
let shareGeneration = 0
let shareCreateGeneration = 0
let tailGeneration = 0
let tailAbortController: AbortController | undefined
let tailSession: { clusterId: number; sessionId: string } | undefined
let tailQuerySnapshot: LoggingContextQueryParams | undefined
let consumedResourceEntry = ''
let resourceEntryRunning = false

const viewIcons = {
  query: Search,
  tail: VideoPlay,
  history: Clock,
  share: Share,
  saved: Star,
}
const viewLabels: Record<LoggingWorkbenchView, string> = {
  query: '日志检索',
  tail: '实时跟随',
  history: '查询历史',
  share: '查询分享',
  saved: '收藏查询',
}
const workbenchViews = LOGGING_WORKBENCH_VIEWS.map((value) => ({
  value,
  label: viewLabels[value],
  icon: viewIcons[value],
}))
const primaryModes = workbenchViews.filter(item => item.value === 'query' || item.value === 'tail')
const drawerViews = workbenchViews.filter(item => item.value !== 'query' && item.value !== 'tail')

const currentView = computed(() => parseLoggingWorkbenchView(route.query.view))
const isDrawerView = computed(() => ['history', 'saved', 'share'].includes(currentView.value))
const primaryWorkspaceActivated = ref(false)
watch(currentView, view => {
  if (view === 'query' || view === 'tail') primaryWorkspaceActivated.value = true
}, { immediate: true })
const showDockedSplit = computed(() => isDrawerView.value && Boolean(queryResult.value))
const isLegacyMigration = computed(() =>
  Boolean(firstQueryString(route.query.migratedFrom)),
)
const selectedClusterName = computed(() => {
  const cluster = clusters.value.find(
    (item) => item.id === selectedClusterId.value,
  )
  return cluster ? cluster.alias || cluster.name : '当前集群'
})
const queryAvailable = computed(() =>
  Boolean(
    !statusLoading.value && !statusError.value && loggingStatus.value?.bound &&
      loggingStatus.value?.readOnlyAccess?.configured !== false &&
      !loggingStatus.value?.health?.errorCode &&
      loggingStatus.value?.capabilities?.hasNamespaceLabel !== false &&
      !['NotConfigured', 'Disabled', 'Error'].includes(
        loggingStatus.value.status,
      ) && (!loggingStatus.value.accessScope || loggingStatus.value.accessScope.allNamespaces || loggingStatus.value.accessScope.namespaces.includes(context.namespace)),
  ),
)
const tailAvailable = computed(() =>
  Boolean(
    queryAvailable.value && loggingStatus.value?.capabilities?.supportsTail,
  ),
)
const statusLabel = computed(() => {
  if (statusLoading.value && !loggingStatus.value) return '读取中'
  if (statusError.value && !loggingStatus.value) return '状态待确认'
  if (
    !loggingStatus.value?.bound ||
    loggingStatus.value.status === 'NotConfigured'
  )
    return '尚未接入'
  return (
    (
      {
        Healthy: '已接入',
        Ready: '已接入',
        Degraded: '需要处理',
        Error: '当前不可用',
        Disabled: '当前不可用',
        Progressing: '处理中',
      } as Record<string, string>
    )[loggingStatus.value.status] || '状态待确认'
  )
})
const statusTone = computed(() =>
  queryAvailable.value
    ? 'tone-success'
    : statusError.value
      ? 'tone-neutral'
      : 'tone-warning',
)

function onConnectionSaved(status: LoggingStatus) {
  loggingStatus.value = status
  connectionSettings.value = true
}

function resetFilters() {
  Object.assign(
    context,
    parseLoggingWorkbenchContext({ namespace: context.namespace }),
  )
  rangeHistoryStack.value = []
  contextError.value = ''
  operationError.value = ''
  rememberedResources.value = false
  rememberedSelectionError.value = ''
}

async function restoreSelectionDefaults() {
  if (investigationSession && selectedClusterId.value) clearLoggingSelection(investigationSession.owner, selectedClusterId.value)
  preferencesPaused = true
  Object.assign(context, parseLoggingWorkbenchContext({}))
  rangeHistoryStack.value = []
  rememberedResources.value = false; rememberedSelectionError.value = ''; contextError.value = ''; operationError.value = ''
  await nextTick()
  preferencesPaused = false
  ElMessage.success('已恢复默认筛选。')
}

function errorMessage(error: unknown, fallback: string): string {
  const candidate = error as {
    message?: string
    response?: { data?: { message?: string } }
  }
  return candidate?.response?.data?.message || candidate?.message || fallback
}

function hasResponseStatus(error: unknown, statuses: number[]): boolean {
  const failure = error as { code?: number | string; response?: { status?: number; data?: { code?: number } } }
  return [failure?.response?.status, failure?.response?.data?.code, failure?.code]
    .some(status => statuses.includes(Number(status)))
}

function clearDeniedAccess(error: unknown) {
  statusGeneration++
  statusLoading.value = false
  loggingStatus.value = null
  statusError.value = errorMessage(error, '当前账号无权查询此集群日志。')
  clearResourceQueryResults()
  historyGeneration++
  savedGeneration++
  shareGeneration++
  shareCreateGeneration++
  historyItems.value = []
  savedItems.value = []
  sharedHistory.value = null
  shareUrl.value = ''
  shareIdInput.value = ''
  pendingShareQueryId.value = ''
  historyLoading.value = false
  savedLoading.value = false
  shareLoading.value = false
  shareCreating.value = false
  removingSavedId.value = ''
}

function scopeLabel(scope: LoggingScope): string {
  return {
    namespace: '命名空间',
    workload: '工作负载',
    pod: 'Pod',
    container: '容器',
  }[scope]
}

function formatDate(value?: string): string {
  if (!value) return '尚未获取'
  const date = new Date(value)
  return Number.isNaN(date.getTime())
    ? '尚未获取'
    : date.toLocaleString('zh-CN', { hour12: false })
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

async function canonicalizeRoute() {
  const view = currentView.value
  const query = buildLoggingWorkbenchQuery(
    route.query,
    parseLoggingWorkbenchContext(route.query),
    view,
  )
  await replaceQuery(query)
}

async function reconcileClusterFromRoute() {
  if (route.query.clusterId !== undefined) {
    const explicitClusterId = parseNetworkClusterId(route.query.clusterId)
    if (!explicitClusterId || !clusters.value.some(cluster => cluster.id === explicitClusterId)) {
      selectedClusterId.value = undefined
      clusterError.value = '链接指定的集群不存在或当前账号无权访问，请返回工作负载或选择可访问的集群。'
      return
    }
  }
  clusterError.value = ''
  if (!clusters.value.length) {
    selectedClusterId.value = undefined
    return
  }
  const target = pagePreferences.resolveCluster(clusters.value)
  if (!target) return
  if (selectedClusterId.value !== target) selectedClusterId.value = target
  if (investigationSession?.active.value) rememberLoggingCluster(investigationSession.owner, target)
  if (!isCanonicalNetworkClusterQuery(route.query.clusterId, target)) {
    await replaceQuery(
      sanitizeLoggingWorkbenchQuery(
        buildNetworkClusterQuery(route.query, target),
      ),
    )
  }
}

async function loadClusters() {
  const generation = ++clusterGeneration
  clustersLoading.value = true
  clusterError.value = ''
  try {
    const result = await getClusterList()
    if (disposed || generation !== clusterGeneration) return
    clusters.value = (Array.isArray(result) ? result : []).filter(
      (cluster) =>
        Number.isSafeInteger(cluster?.id) &&
        cluster.id > 0 &&
        Boolean(cluster.name?.trim()),
    )
    await reconcileClusterFromRoute()
  } catch (error) {
    if (disposed || generation !== clusterGeneration) return
    clusters.value = []
    selectedClusterId.value = undefined
    clusterError.value = errorMessage(error, '集群列表加载失败。')
  } finally {
    if (!disposed && generation === clusterGeneration)
      clustersLoading.value = false
  }
}

async function selectCluster(value: string | number) {
  const clusterId = Number(value)
  if (
    !Number.isSafeInteger(clusterId) ||
    !clusters.value.some((cluster) => cluster.id === clusterId)
  ) {
    ElMessage.warning('所选集群当前不可访问。')
    return
  }
  if (
    clusterId === selectedClusterId.value &&
    isCanonicalNetworkClusterQuery(route.query.clusterId, clusterId)
  )
    return
  const selected = investigationSession ? applyLoggingSelection(investigationSession.owner, { clusterId: String(clusterId) }) : { query: {}, remembered: false }
  const next = parseLoggingWorkbenchContext(selected.query)
  rememberedResources.value = selected.remembered
  rememberedSelectionError.value = ''
  await replaceQuery({
    ...buildLoggingWorkbenchQuery({}, next, currentView.value),
    clusterId: String(clusterId),
  })
}

async function loadStatus(clusterId: number) {
  const generation = ++statusGeneration
  const hadSnapshot = Boolean(loggingStatus.value)
  statusLoading.value = true
  statusError.value = ''
  try {
    const result = await getLoggingStatus(clusterId)
    if (
      disposed ||
      generation !== statusGeneration ||
      selectedClusterId.value !== clusterId
    )
      return
    loggingStatus.value = result
    if (result.accessScope && !result.accessScope.allNamespaces && lastQuery.value && !result.accessScope.namespaces.includes(lastQuery.value.namespace)) {
      clearResourceQueryResults()
      historyItems.value = []; savedItems.value = []; sharedHistory.value = null
      contextError.value = '日志访问范围已变更，已清除原查询结果。请重新选择可访问的命名空间。'
    }
    if (result.readOnlyAccess?.configured === false || !result.bound) clearResourceQueryResults()
  } catch (error) {
    if (
      disposed ||
      generation !== statusGeneration ||
      selectedClusterId.value !== clusterId
    )
      return
    const denied = hasResponseStatus(error, [401, 403, 404])
    if (!hadSnapshot || denied) loggingStatus.value = null
    if (denied) clearDeniedAccess(error)
    const message = errorMessage(error, '无法读取日志连接状态。')
    statusError.value = hadSnapshot && !denied
      ? `刷新失败，继续显示上次结果：${message}`
      : message
  } finally {
    if (!disposed && generation === statusGeneration)
      statusLoading.value = false
  }
}

async function loadHistory(clusterId = selectedClusterId.value) {
  if (!clusterId) return
  const generation = ++historyGeneration
  historyLoading.value = true
  historyError.value = ''
  try {
    const result = await listLoggingHistory(clusterId, 50)
    if (
      disposed ||
      generation !== historyGeneration ||
      selectedClusterId.value !== clusterId
    )
      return
    historyItems.value = Array.isArray(result?.items) ? result.items : []
  } catch (error) {
    if (
      disposed ||
      generation !== historyGeneration ||
      selectedClusterId.value !== clusterId
    )
      return
    if (hasResponseStatus(error, [401, 403])) { clearDeniedAccess(error); return }
    historyItems.value = []
    historyError.value = errorMessage(error, '查询历史加载失败。')
  } finally {
    if (!disposed && generation === historyGeneration)
      historyLoading.value = false
  }
}

async function loadShare(shareId: string, clusterId = selectedClusterId.value) {
  if (!clusterId || !shareId.trim()) return
  const generation = ++shareGeneration
  shareLoading.value = true
  shareError.value = ''
  sharedHistory.value = null
  try {
    const result = await getLoggingShare(clusterId, shareId.trim())
    if (
      disposed ||
      generation !== shareGeneration ||
      selectedClusterId.value !== clusterId
    )
      return
    sharedHistory.value = result
    shareUrl.value = canonicalShareUrl(shareId.trim())
    shareNotice.value = '已读取临时分享；过期时间由服务端策略控制。'
  } catch (error) {
    if (
      disposed ||
      generation !== shareGeneration ||
      selectedClusterId.value !== clusterId
    )
      return
    shareUrl.value = ''
    if (hasResponseStatus(error, [401, 403])) { clearDeniedAccess(error); return }
    shareError.value = errorMessage(error, '分享链接不可用或已经过期。')
  } finally {
    if (!disposed && generation === shareGeneration) shareLoading.value = false
  }
}

async function loadViewData() {
  const clusterId = selectedClusterId.value
  if (!clusterId) return
  if (currentView.value === 'history') await loadHistory(clusterId)
  if (currentView.value === 'saved') await loadSaved(clusterId)
  if (currentView.value === 'share') {
    const shareId = firstQueryString(route.query.shareId)
    if (shareId) {
      shareIdInput.value = shareId
      await loadShare(shareId, clusterId)
    }
  }
}

async function refresh() {
  const clusterId = selectedClusterId.value
  if (!clusterId) return
  await Promise.all([loadStatus(clusterId), loadViewData()])
}

async function goToView(view: LoggingWorkbenchView) {
  if (view !== 'tail' && (tailing.value || tailLoading.value)) await stopTail()
  const query = sanitizeLoggingWorkbenchQuery({ ...route.query, view })
  if (view !== 'share') delete query.shareId
  await replaceQuery(query)
}

async function toggleDrawerView(view: LoggingWorkbenchView) {
  if (currentView.value === view) {
    await goToView('query')
  } else {
    await goToView(view)
  }
}

function onDrawerEscape(event: KeyboardEvent) {
  if (event.defaultPrevented) return
  const target = event.target as HTMLInputElement | null
  if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA') && target.value) return
  event.preventDefault()
  void goToView('query')
}

async function syncContextToRoute(view = currentView.value) {
  await replaceQuery(buildLoggingWorkbenchQuery(route.query, context, view))
}

function resourceIdentity(value: typeof context) {
  return JSON.stringify([value.scope, value.namespace, loggingResourcePayload(value)])
}

function clearResourceQueryResults() {
  setLogsExpanded(false)
  clearQueryExtras()
  queryGeneration++
  aroundGeneration++
  queryLoading.value = false
  queryResult.value = null
  lastQuery.value = undefined
  lastQueryRange.value = '15m'
  rangeHistoryStack.value = []
  investigationReturn.value = undefined
  aroundQuery.value = undefined
  stoppedTail.value = undefined
  catchupProposal.value = undefined
  catchupRangeVisible.value = false
  catchupNotice.value = ''
  tailQuerySnapshot = undefined
  lastSignature.value = ''
  contextVisible.value = false
  aroundLines.value = []
  aroundAnchor.value = undefined
  aroundLoading.value = false
  operationError.value = ''
  contextError.value = ''
  if (tailing.value || tailLoading.value) void stopTail()
}

function clearQueryExtras() {
  histogramGeneration++
  histogramResult.value = undefined
  histogramLoading.value = false
  histogramError.value = ''
  moreLoading.value = false
  moreError.value = ''
}

async function loadHistogram(clusterId: number, payload: LoggingContextQueryParams, queryVersion: number) {
  const generation = ++histogramGeneration
  histogramLoading.value = true
  histogramError.value = ''
  try {
    const result = await queryLoggingHistogram(clusterId, payload)
    if (disposed || generation !== histogramGeneration || queryVersion !== queryGeneration || selectedClusterId.value !== clusterId) return
    histogramResult.value = result
  } catch (error) {
    if (disposed || generation !== histogramGeneration || queryVersion !== queryGeneration || selectedClusterId.value !== clusterId) return
    if (hasResponseStatus(error, [401, 403])) {
      clearDeniedAccess(error)
      return
    }
    histogramError.value = errorMessage(error, '日志量统计暂不可用，仍可查看下方日志。')
  } finally {
    if (generation === histogramGeneration) histogramLoading.value = false
  }
}

function retryHistogram() {
  if (!selectedClusterId.value || !lastQuery.value || queryLoading.value || histogramLoading.value || dirtyQuery.value) return
  void loadHistogram(selectedClusterId.value, lastQuery.value, queryGeneration)
}

async function selectHistogramRange(range: { start: string; end: string }) {
  if (queryLoading.value || moreLoading.value || dirtyQuery.value) return
  if (lastQuery.value?.start && lastQuery.value?.end) {
    rangeHistoryStack.value = [
      ...rangeHistoryStack.value.slice(-9),
      {
        range: lastQueryRange.value,
        start: lastQuery.value.start,
        end: lastQuery.value.end,
      },
    ]
  }
  context.range = 'custom'
  context.start = range.start
  context.end = range.end
  await runQuery()
}

async function zoomOutHistogramRange() {
  if (queryLoading.value || moreLoading.value || dirtyQuery.value || !rangeHistoryStack.value.length) return
  const previous = rangeHistoryStack.value[rangeHistoryStack.value.length - 1]!
  rangeHistoryStack.value = rangeHistoryStack.value.slice(0, -1)
  context.range = 'custom'
  context.start = previous.start
  context.end = previous.end
  await runQuery()
}

async function shiftHistogramRange(direction: -1 | 1) {
  if (queryLoading.value || moreLoading.value || dirtyQuery.value || !lastQuery.value) return
  const prevStart = Date.parse(lastQuery.value.start)
  const prevEnd = Date.parse(lastQuery.value.end)
  const span = prevEnd - prevStart
  if (!Number.isFinite(span) || span < 1000) return
  let nextStart = prevStart + direction * span
  let nextEnd = prevEnd + direction * span
  const nowMs = Date.now()
  if (direction > 0 && nextEnd > nowMs) {
    nextEnd = nowMs
    nextStart = Math.max(0, nextEnd - span)
  }
  rangeHistoryStack.value = [
    ...rangeHistoryStack.value.slice(-9),
    { range: lastQueryRange.value, start: lastQuery.value.start, end: lastQuery.value.end },
  ]
  context.range = 'custom'
  context.start = new Date(nextStart).toISOString()
  context.end = new Date(nextEnd).toISOString()
  await runQuery()
}

async function applyFieldFilter(filter: LoggingFieldFilter) {
  if (currentView.value !== 'query' || queryLoading.value || moreLoading.value || dirtyQuery.value) return
  const filters = context.filters || []
  if (filters.some(item => item.source === filter.source && item.field === filter.field && item.operator === filter.operator && item.value === filter.value)) return
  if (filters.length >= 8) {
    ElMessage.warning('最多添加 8 个字段筛选，请先移除部分条件。')
    return
  }
  context.filters = [...filters, { ...filter }]
  if (lastQuery.value) {
    context.range = 'custom'
    context.start = lastQuery.value.start
    context.end = lastQuery.value.end
  }
  filtersCollapsed.value = false
  await runQuery()
}

async function loadMoreLogs() {
  const clusterId = selectedClusterId.value
  const current = queryResult.value
  if (!clusterId || !current?.nextCursor || !lastQuery.value || queryLoading.value || moreLoading.value || dirtyQuery.value || currentView.value !== 'query') return
  const generation = queryGeneration
  const cursor = current.nextCursor
  moreLoading.value = true
  moreError.value = ''
  try {
    const result = await queryLoggingContext(clusterId, { ...lastQuery.value, cursor })
    if (disposed || generation !== queryGeneration || selectedClusterId.value !== clusterId || queryResult.value !== current) return
    if (result.nextCursor === cursor) {
      moreError.value = '日志分页未能继续，请缩小时间范围后重新查询。'
      current.nextCursor = undefined
      return
    }
    // The server cursor accounts for duplicate occurrences at the boundary.
    // Do not deduplicate equal messages here: identical log entries can be real.
    queryResult.value = {
      ...current,
      lines: [...current.lines, ...result.lines],
      nextCursor: result.nextCursor,
      truncated: result.truncated,
      warnings: [...new Set([...(current.warnings || []), ...(result.warnings || [])])],
      stats: { ...current.stats, totalLines: current.lines.length + result.lines.length },
    }
  } catch (error) {
    if (disposed || generation !== queryGeneration || selectedClusterId.value !== clusterId) return
    if (hasResponseStatus(error, [401, 403])) {
      clearDeniedAccess(error)
      return
    }
    moreError.value = errorMessage(error, '加载更早日志失败，可重试。')
  } finally {
    if (generation === queryGeneration) moreLoading.value = false
  }
}

async function queryResourceEntry() {
  if (disposed || resourceEntryRunning || route.query.resourceEntry !== '1' ||
      !workloadReturnLocation.value || currentView.value !== 'query' ||
      !queryAvailable.value || queryLoading.value || clusterError.value) return
  const clusterId = selectedClusterId.value
  if (!clusterId || parseNetworkClusterId(route.query.clusterId) !== clusterId ||
      parseNetworkClusterId(route.query.returnClusterId) !== clusterId) return
  const entryContext = parseLoggingWorkbenchContext(route.query)
  if (!['workload', 'pod', 'container'].includes(entryContext.scope) || validateLoggingContext(entryContext)) return
  const signature = loggingContextSignature(entryContext)
  if (loggingContextSignature(context) !== signature) return
  const key = `${clusterId}/${signature}`
  if (consumedResourceEntry === key) return
  consumedResourceEntry = key
  resourceEntryRunning = true
  try {
    const query = sanitizeLoggingWorkbenchQuery(route.query)
    delete query.resourceEntry
    if (!await replaceQuery(query)) return
    if (!disposed && selectedClusterId.value === clusterId &&
        currentView.value === 'query' && queryAvailable.value && loggingContextSignature(context) === signature) {
      await runQuery()
    }
  } finally {
    resourceEntryRunning = false
    // A newer resource can arrive while the previous navigation is finishing.
    if (!disposed && route.query.resourceEntry === '1') void queryResourceEntry()
  }
}

async function runQuery(manual = false) {
  const dismissal = expansionDismissal
  const clusterId = selectedClusterId.value
  contextError.value = rememberedSelectionError.value || validateLoggingContext(context) || ''
  operationError.value = ''
  if (!clusterId || contextError.value || !queryAvailable.value || queryLoading.value) return
  if (manual) rangeHistoryStack.value = []
  const generation = ++queryGeneration
  clearQueryExtras()
  const payload = buildLoggingQueryPayload(context)
  const range = context.range
  const signature = loggingContextSignature(context)
  queryLoading.value = true
  try {
    await syncContextToRoute('query')
    if (
      disposed ||
      generation !== queryGeneration ||
      selectedClusterId.value !== clusterId || loggingContextSignature(context) !== signature
    )
      return
    const result = await queryLoggingContext(clusterId, payload)
    if (
      disposed ||
      generation !== queryGeneration ||
      selectedClusterId.value !== clusterId || loggingContextSignature(context) !== signature
    )
      return
    queryResult.value = result
    lastQuery.value = payload
    lastQueryRange.value = range
    lastSignature.value = signature
    investigationSession?.updateDraft({ ...buildLoggingWorkbenchQuery({}, { ...context, range: 'custom', start: payload.start, end: payload.end }, currentView.value), clusterId: String(clusterId) })
    void loadHistogram(clusterId, payload, generation)
    if (manual && autoExpand.value && result.lines.length > 0 && dismissal === expansionDismissal && document.visibilityState !== 'hidden' && currentView.value === 'query' && (!investigationSession || investigationSession.active.value)) {
      logsExpanded.value = true
    }
  } catch (error) {
    if (
      disposed ||
      generation !== queryGeneration ||
      selectedClusterId.value !== clusterId || loggingContextSignature(context) !== signature
    )
      return
    if (hasResponseStatus(error, [401, 403])) {
      clearDeniedAccess(error)
      return
    }
    queryResult.value = null
    setLogsExpanded(false)
    operationError.value = errorMessage(error, '日志查询失败。')
  } finally {
    if (generation === queryGeneration) queryLoading.value = false
  }
}

function openTrace(line: LoggingLogLine, reference?: LogTraceReference) {
  const query = tracingQueryFromLog(selectedClusterId.value || 0, line, lastQuery.value || undefined, reference)
  if (!query) return
  if (!investigationSession) setLogsExpanded(false)
  void router.push({ path: '/kubernetes/tracing', query })
}

function openIdentifierLogs(line: LoggingLogLine, identifier: LogIdentifier) {
  const query = loggingQueryFromIdentifier(
    selectedClusterId.value || 0, line, identifier, lastQuery.value || undefined, maximumRangeSeconds.value,
  )
  if (!query || !investigationSession) return
  void router.push({
    path: '/kubernetes/logging',
    query: { ...query, newWorkspace: '1', sourceWorkspace: investigationSession.id },
  })
}

async function openContext(line: LoggingLogLine) {
  const clusterId = selectedClusterId.value
  if (!clusterId || !lastQuery.value) return
  if (!line.pod || !line.container) {
    ElMessage.warning('这条日志缺少 Pod 或容器标签，无法准确定位上下文')
    return
  }
  const generation = ++aroundGeneration
  aroundQuery.value = { ...lastQuery.value, filters: lastQuery.value.filters?.map(filter => ({ ...filter })), keywords: lastQuery.value.keywords?.slice() }
  contextVisible.value = true
  aroundAnchor.value = line
  aroundLoading.value = true
  aroundLines.value = []
  aroundError.value = ''
  aroundWarnings.value = []
  aroundTruncated.value = false
  try {
    const result = await queryLoggingContextAround(clusterId, {
      ...lastQuery.value,
      scope: 'container',
      namespace: line.namespace || lastQuery.value.namespace,
      pod: line.pod,
      container: line.container,
      pods: undefined, containers: undefined, workloadNames: undefined, workloadName: undefined, workloadKind: undefined,
      keyword: undefined,
      keywords: [],
      filters: [],
      cursor: undefined,
      level: undefined,
      timestamp: line.unixNano || line.timestamp,
      before: 30,
      after: 30,
    })
    if (
      disposed ||
      generation !== aroundGeneration ||
      selectedClusterId.value !== clusterId
    )
      return
    aroundLines.value = result.lines
    aroundWarnings.value = result.warnings || []
    aroundTruncated.value = result.truncated
  } catch (error) {
    if (disposed || generation !== aroundGeneration || selectedClusterId.value !== clusterId) return
    if (hasResponseStatus(error, [401, 403])) {
      clearDeniedAccess(error)
      return
    }
    aroundError.value = errorMessage(error, '上下文读取失败')
  } finally {
    if (generation === aroundGeneration) aroundLoading.value = false
  }
}

async function continueInContainer() {
  const clusterId = selectedClusterId.value, query = aroundQuery.value, line = aroundAnchor.value
  if (!clusterId || !query || !line || aroundLoading.value || aroundError.value || !queryAvailable.value) return
  const next = containerInvestigation(query, line, maximumRangeSeconds.value)
  if (!next) { ElMessage.warning('这条日志缺少有效的时间、Pod 或容器，无法继续查询。'); return }
  const original = investigationReturn.value || { clusterId, context: contextFromExecutedQuery(query) }
  await stopTail()
  clearResourceQueryResults()
  Object.assign(context, next)
  await syncContextToRoute('query')
  await nextTick()
  if (selectedClusterId.value !== clusterId || !queryAvailable.value) return
  investigationReturn.value = original
  await runQuery()
}

async function returnToOriginalQuery() {
  const original = investigationReturn.value
  if (!original || original.clusterId !== selectedClusterId.value || queryLoading.value || moreLoading.value || !queryAvailable.value) return
  clearResourceQueryResults()
  Object.assign(context, original.context)
  await runQuery()
}

function rememberTailStop(reason: string) {
  if (!tailQuerySnapshot || !selectedClusterId.value || stoppedTail.value) return
  stoppedTail.value = { clusterId: selectedClusterId.value, query: tailQuerySnapshot, at: new Date().toISOString(), reason }
}

function prepareTailCatchup() {
  const stopped = stoppedTail.value
  if (!stopped || stopped.clusterId !== selectedClusterId.value || !queryAvailable.value || queryLoading.value || tailLoading.value || tailing.value) return
  const range = loggingCatchupRange(stopped.at, maximumRangeSeconds.value)
  if (!range) return
  catchupProposal.value = { clusterId: stopped.clusterId, query: stopped.query, range }
  if (range.exceedsLimit) catchupRangeVisible.value = true
  else void executeTailCatchup(false)
}

async function executeTailCatchup(clip: boolean) {
  const proposal = catchupProposal.value
  if (!proposal || proposal.clusterId !== selectedClusterId.value || !queryAvailable.value || queryLoading.value || tailing.value || (proposal.range.exceedsLimit && !clip)) return
  catchupRangeVisible.value = false
  const { range } = proposal
  const next = contextFromExecutedQuery({ ...proposal.query, start: clip ? range.clippedStart : range.start, end: range.end, cursor: undefined })
  clearResourceQueryResults()
  Object.assign(context, next)
  await syncContextToRoute('query')
  await nextTick()
  if (proposal.clusterId !== selectedClusterId.value || !queryAvailable.value) return
  catchupNotice.value = clip ? '已按当前上限截取补查范围；更早的缺口未补齐。结果仅覆盖上方固定时间范围，可继续加载更早日志。' : '正在查询停止至点击时刻的固定时间范围；结果可能受保留时间和行数上限影响，可继续加载更早日志。'
  await runQuery()
}

function downloadLoadedLogs(format: 'text' | 'json') {
  if (!canExportLoaded.value || !selectedClusterId.value || !lastQuery.value || !queryResult.value) return
  try {
    const file = formatLoadedLogExport({
      clusterId: selectedClusterId.value,
      queryId: queryResult.value.queryId,
      query: lastQuery.value,
      lines: queryResult.value.lines,
      truncated: queryResult.value.truncated,
    }, format)
    saveLogFile(new Blob([file.content], { type: file.mimeType }), `logs-loaded-${selectedClusterId.value}-${Date.now()}.${file.extension}`)
    loadedExportVisible.value = false
  } catch (error) {
    ElMessage.error(errorMessage(error, '导出已加载日志失败'))
  }
}

function saveLogFile(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob)
  try {
    const link = document.createElement('a')
    link.href = url
    link.download = filename
    link.click()
  } finally {
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  }
}

watch([() => queryResult.value?.queryId, currentView, selectedClusterId], () => {
  loadedExportVisible.value = false
})

async function downloadLogs(format: 'text' | 'json') {
  const clusterId = selectedClusterId.value
  if (!clusterId || !lastQuery.value || exportLoading.value) return
  const generation = queryGeneration
  exportLoading.value = true
  try {
    const blob = await exportLogging(clusterId, { ...lastQuery.value, format })
    if (disposed || generation !== queryGeneration || selectedClusterId.value !== clusterId) return
    saveLogFile(blob, `logs-${clusterId}-${Date.now()}.${format === 'json' ? 'json' : 'log'}`)
  } catch (error) {
    if (disposed || generation !== queryGeneration || selectedClusterId.value !== clusterId) return
    if (hasResponseStatus(error, [401, 403])) {
      clearDeniedAccess(error)
      return
    }
    ElMessage.error(errorMessage(error, '导出失败'))
  } finally {
    exportLoading.value = false
  }
}

async function loadSaved(clusterId = selectedClusterId.value) {
  if (!clusterId) return
  const generation = ++savedGeneration
  savedLoading.value = true
  savedError.value = ''
  try {
    const result = await listLoggingSavedQueries(clusterId)
    if (
      !disposed &&
      generation === savedGeneration &&
      selectedClusterId.value === clusterId
    )
      savedItems.value = result.items
  } catch (error) {
    if (disposed || generation !== savedGeneration || selectedClusterId.value !== clusterId) return
    savedItems.value = []
    if (hasResponseStatus(error, [401, 403])) { clearDeniedAccess(error); return }
    savedError.value = errorMessage(error, '收藏加载失败')
  } finally {
    if (generation === savedGeneration) savedLoading.value = false
  }
}
async function saveCurrentQuery() {
  const clusterId = selectedClusterId.value,
    queryId = queryResult.value?.queryId
  const relativeRange = lastQueryRange.value, generation = savedGeneration
  if (!clusterId || !queryId) return
  try {
    const { value } = await ElMessageBox.prompt(
      '为这组筛选条件取个名字',
      '收藏查询',
      {
        inputPlaceholder: '例如：订单服务超时',
        inputValidator: (v) =>
          (Boolean(v?.trim()) && Array.from(v.trim()).length <= 40) || '请输入 1–40 个字符',
      },
    )
    if (disposed || selectedClusterId.value !== clusterId || generation !== savedGeneration) return
    await saveLoggingQuery(clusterId, { name: value.trim(), queryId, relativeRange })
    if (!disposed && selectedClusterId.value === clusterId && generation === savedGeneration) ElMessage.success('已收藏查询')
  } catch (error) {
    if (disposed || selectedClusterId.value !== clusterId || generation !== savedGeneration) return
    if (hasResponseStatus(error, [401, 403])) { clearDeniedAccess(error); return }
    if (error !== 'cancel' && error !== 'close') ElMessage.error(errorMessage(error, '收藏失败'))
  }
}
async function restoreSaved(item: LoggingSavedQueryItem) {
  const restored = contextFromSavedLoggingQuery(item)
  Object.assign(context, restored)
  await replaceQuery(buildLoggingWorkbenchQuery(route.query, restored, 'query'))
}
async function removeSaved(item: LoggingSavedQueryItem) {
  const clusterId = selectedClusterId.value, generation = savedGeneration
  if (!clusterId || removingSavedId.value) return
  removingSavedId.value = item.queryId
  try {
    await deleteLoggingSavedQuery(clusterId, item.queryId)
    if (!disposed && selectedClusterId.value === clusterId && generation === savedGeneration) await loadSaved(clusterId)
  } catch (error) {
    if (disposed || selectedClusterId.value !== clusterId || generation !== savedGeneration) return
    if (hasResponseStatus(error, [401, 403])) { clearDeniedAccess(error); return }
    ElMessage.error(errorMessage(error, '删除失败'))
  } finally { if (removingSavedId.value === item.queryId) removingSavedId.value = '' }
}

function appendTailLine(
  line: NonNullable<LoggingQueryResponse['lines']>[number],
) {
  if (!queryResult.value) {
    queryResult.value = {
      queryId: tailSession?.sessionId || '',
      lines: [],
      truncated: false,
      stats: { totalLines: 0, durationMs: 0 },
    }
  }
  const maxLines = tailQuerySnapshot?.limit || 500
  queryResult.value.lines = [...queryResult.value.lines, line].slice(-maxLines)
  queryResult.value.stats.totalLines = queryResult.value.lines.length
}

function handleTailBlock(block: string) {
  const event = parseLoggingSseBlock(block)
  if (!event) return true
  if (event.event === 'line') {
    const line = parseLoggingLine(event.data)
    if (line) appendTailLine(line)
    return true
  }
  if (event.event === 'close') {
    let detail: { reason?: string; errorCode?: string; code?: string | number } = {}
    try { detail = JSON.parse(event.data) || {} } catch { /* Unknown close payload gets a neutral explanation. */ }
    if (tailAccessRevoked(detail)) {
      clearDeniedAccess({ message: '日志查询权限已撤销，已清除当前日志。' })
    } else {
      rememberTailStop(tailCloseReason(detail.reason))
      operationError.value = ''
    }
    return false
  }
  if (event.event === 'error') {
    try {
      const detail = JSON.parse(event.data) as { message?: string; reason?: string; errorCode?: string; code?: string | number }
      if (detail && tailAccessRevoked(detail)) {
        clearDeniedAccess({ message: detail.message || '日志查询权限已撤销，已清除当前日志。' })
        return false
      }
      operationError.value = detail.message || '实时跟随查询失败。'
    } catch {
      operationError.value = '实时跟随查询失败。'
    }
  }
  return true
}

async function deleteTailSession(clusterId: number, sessionId: string) {
  try {
    await deleteLoggingTailSession(clusterId, sessionId)
  } catch {
    // Session cleanup is best effort; it may already have expired server-side.
  }
}

async function streamTail(
  streamUrl: string,
  generation: number,
  signal: AbortSignal,
) {
  try {
    const headers: Record<string, string> = {}
    const token = localStorage.getItem('token')
    if (token) headers.Authorization = `Bearer ${token}`
    const response = await fetch(streamUrl, {
      headers,
      signal,
      credentials: 'include',
    })
    if (disposed || generation !== tailGeneration) return
    if ([401, 403].includes(response.status)) {
      clearDeniedAccess({ response: { status: response.status }, message: '实时日志访问权限已失效，已清除当前日志。' })
      return
    }
    if (!response.ok || !response.body)
      throw new Error(`实时跟随连接失败（HTTP ${response.status}）。`)
    const reader = response.body.getReader()
    const decoder = new TextDecoder()
    let buffer = ''
    while (!disposed && tailing.value && generation === tailGeneration) {
      const { done, value } = await reader.read()
      if (disposed || generation !== tailGeneration || !tailing.value) break
      if (done) {
        rememberTailStop(operationError.value || '实时连接已结束，接收已停止。')
        operationError.value = ''
        break
      }
      buffer += decoder.decode(value, { stream: true }).replace(/\r\n/g, '\n')
      const blocks = buffer.split('\n\n')
      buffer = blocks.pop() || ''
      let closed = false
      for (const block of blocks) {
        if (generation !== tailGeneration || !handleTailBlock(block)) { closed = true; break }
      }
      if (closed) {
        void reader.cancel().catch(() => {})
        break
      }
    }
  } catch (error) {
    if (
      (error as { name?: string })?.name !== 'AbortError' &&
      generation === tailGeneration
    ) {
      rememberTailStop(errorMessage(error, '实时跟随连接已经中断。'))
      operationError.value = ''
    }
  } finally {
    if (generation === tailGeneration) {
      rememberTailStop(operationError.value || '实时连接已结束，接收已停止。')
      const session = tailSession
      tailSession = undefined
      tailing.value = false
      tailAbortController = undefined
      if (session) void deleteTailSession(session.clusterId, session.sessionId)
    }
  }
}

async function startTail() {
  const clusterId = selectedClusterId.value
  contextError.value =
    rememberedSelectionError.value || validateLoggingContext({ ...context, range: '15m' }) || ''
  operationError.value = ''
  if (!clusterId || contextError.value || !tailAvailable.value || tailLoading.value || tailing.value) return
  const snapshot = buildLoggingQueryPayload({ ...context, range: '15m' })
  const payload = buildLoggingTailPayload(context)
  const signature = loggingContextSignature(context)
  tailLoading.value = true
  const generation = ++tailGeneration
  try {
    await syncContextToRoute('tail')
    if (disposed || generation !== tailGeneration || selectedClusterId.value !== clusterId || loggingContextSignature(context) !== signature) return
    const session = await createLoggingTailSession(
      clusterId,
      payload,
    )
    if (
      disposed ||
      generation !== tailGeneration ||
      selectedClusterId.value !== clusterId || loggingContextSignature(context) !== signature
    ) {
      await deleteTailSession(clusterId, session.sessionId)
      return
    }
    stoppedTail.value = undefined
    catchupProposal.value = undefined
    catchupRangeVisible.value = false
    catchupNotice.value = ''
    investigationReturn.value = undefined
    tailQuerySnapshot = snapshot
    lastQuery.value = snapshot
    lastQueryRange.value = '15m'
    tailSession = { clusterId, sessionId: session.sessionId }
    tailing.value = true
    queryResult.value = {
      queryId: session.sessionId,
      lines: [],
      truncated: false,
      stats: { totalLines: 0, durationMs: 0 },
      warnings: session.warnings || [],
    }
    tailAbortController = new AbortController()
    void streamTail(session.streamUrl, generation, tailAbortController.signal)
  } catch (error) {
    if (!disposed && generation === tailGeneration) {
      if (hasResponseStatus(error, [401, 403])) clearDeniedAccess(error)
      else operationError.value = errorMessage(error, '启动实时跟随失败。')
    }
  } finally {
    if (!disposed && generation === tailGeneration) tailLoading.value = false
  }
}

async function stopTail(recordStop = false) {
  if (recordStop) rememberTailStop('已手动停止跟随，接收已停止。')
  const session = tailSession
  tailGeneration += 1
  tailing.value = false
  tailLoading.value = false
  tailAbortController?.abort()
  tailAbortController = undefined
  tailSession = undefined
  if (session) void deleteTailSession(session.clusterId, session.sessionId)
}

async function toggleTail() {
  if (tailing.value) await stopTail(true)
  else await startTail()
}

function canRestoreHistory(item: LoggingHistoryItem): boolean {
  return Boolean(contextFromLoggingHistory(item))
}

async function restoreHistory(item: LoggingHistoryItem) {
  const restored = contextFromLoggingHistory(item)
  if (!restored) {
    ElMessage.warning('该记录不包含可恢复的受控查询条件。')
    return
  }
  Object.assign(context, restored)
  pendingShareQueryId.value = ''
  await replaceQuery(buildLoggingWorkbenchQuery(route.query, restored, 'query'))
  ElMessage.success('查询条件已恢复，请确认后执行。')
}

async function openShareForCurrentQuery() {
  const queryId = queryResult.value?.queryId
  if (!queryId) return
  pendingShareQueryId.value = queryId
  await goToView('share')
}

function canonicalShareUrl(shareId: string): string {
  const href = router.resolve({
    name: 'K8sLoggingWorkbench',
    query: {
      clusterId: selectedClusterId.value
        ? String(selectedClusterId.value)
        : undefined,
      view: 'share',
      shareId,
    },
  }).href
  return new URL(href, window.location.origin).toString()
}

async function createShare() {
  const clusterId = selectedClusterId.value
  if (!clusterId || !pendingShareQueryId.value || shareCreating.value) return
  const generation = ++shareCreateGeneration, queryId = pendingShareQueryId.value
  shareGeneration++
  shareLoading.value = false
  shareCreating.value = true
  shareError.value = ''
  try {
    const result = await shareLoggingQuery(clusterId, queryId)
    if (disposed || generation !== shareCreateGeneration || selectedClusterId.value !== clusterId) return
    shareIdInput.value = result.shareId
    shareUrl.value = canonicalShareUrl(result.shareId)
    shareNotice.value = `有效期至 ${formatDate(result.expiresAt)}`
    await replaceQuery(
      sanitizeLoggingWorkbenchQuery({
        ...route.query,
        view: 'share',
        shareId: result.shareId,
      }),
    )
  } catch (error) {
    if (disposed || generation !== shareCreateGeneration || selectedClusterId.value !== clusterId) return
    if (hasResponseStatus(error, [401, 403])) { clearDeniedAccess(error); return }
    shareError.value = errorMessage(error, '生成分享链接失败。')
  } finally {
    if (generation === shareCreateGeneration) shareCreating.value = false
  }
}

async function onShareRevoked(shareId: string) {
  if (shareId !== shareIdInput.value && shareId !== firstQueryString(route.query.shareId)) return
  shareGeneration++
  shareCreateGeneration++
  sharedHistory.value = null
  shareUrl.value = ''; shareNotice.value = ''; shareIdInput.value = ''
  shareLoading.value = false; shareCreating.value = false
  shareError.value = '该分享链接已撤销。'
  const query = sanitizeLoggingWorkbenchQuery(route.query)
  delete query.shareId
  await replaceQuery(query)
}

async function loadShareFromInput() {
  const shareId = shareIdInput.value.trim()
  if (!shareId) return
  shareCreateGeneration++
  shareCreating.value = false
  const alreadyCurrent = firstQueryString(route.query.shareId) === shareId
  await replaceQuery(
    sanitizeLoggingWorkbenchQuery({ ...route.query, view: 'share', shareId }),
  )
  if (alreadyCurrent) await loadShare(shareId)
}

async function copyShareUrl() {
  if (!shareUrl.value) return
  try {
    await navigator.clipboard.writeText(shareUrl.value)
    shareNotice.value = '分享链接已复制。'
  } catch {
    shareNotice.value = '无法自动复制，请手动复制上方链接。'
  }
}

watch(
  () => route.query.clusterId,
  () => {
    if (clusters.value.length) void reconcileClusterFromRoute()
  },
)

watch(selectedClusterId, async (clusterId, previous) => {
  setLogsExpanded(false)
  clearQueryExtras()
  investigationReturn.value = undefined
  aroundQuery.value = undefined
  stoppedTail.value = undefined
  catchupProposal.value = undefined
  catchupRangeVisible.value = false
  catchupNotice.value = ''
  tailQuerySnapshot = undefined
  lastQueryRange.value = '15m'
  rangeHistoryStack.value = []
  if (
    previous &&
    previous !== clusterId &&
    (tailing.value || tailLoading.value)
  )
    await stopTail()
  queryGeneration += 1
  aroundGeneration += 1
  savedGeneration += 1
  queryLoading.value = false
  lastQuery.value = undefined
  lastSignature.value = ''
  contextVisible.value = false
  savedItems.value = []
  statusGeneration += 1
  historyGeneration += 1
  shareGeneration += 1
  shareCreateGeneration += 1
  loggingStatus.value = null
  statusError.value = ''
  queryResult.value = null
  historyItems.value = []
  sharedHistory.value = null
  shareUrl.value = ''
  shareIdInput.value = ''; shareNotice.value = ''; shareError.value = ''
  shareCreating.value = false; shareLoading.value = false; removingSavedId.value = ''
  pendingShareQueryId.value = ''
  operationError.value = ''
  contextError.value = ''
  if (!clusterId) return
  await Promise.all([loadStatus(clusterId), loadViewData()])
})

watch(
  () => route.query.view,
  async (view, previous) => {
    if (view !== previous) setLogsExpanded(false)
    if (previous === 'share' && view !== 'share') {
      shareGeneration++; shareCreateGeneration++
      shareLoading.value = false; shareCreating.value = false
    }
    if (view !== 'query') investigationReturn.value = undefined
    if (view === 'tail' || previous === 'tail') {
      queryGeneration++
      queryLoading.value = false
      clearQueryExtras()
      queryResult.value = null
      lastQuery.value = undefined
      lastSignature.value = ''
      rangeHistoryStack.value = []
      stoppedTail.value = undefined
      catchupProposal.value = undefined
      catchupRangeVisible.value = false
      catchupNotice.value = ''
      tailQuerySnapshot = undefined
    }
    await canonicalizeRoute()
    if (currentView.value !== 'tail' && (tailing.value || tailLoading.value))
      await stopTail()
    await loadViewData()
  },
)

watch(
  () => route.query.shareId,
  (value) => {
    if (currentView.value !== 'share') return
    const shareId = firstQueryString(value)
    if (shareId) {
      shareCreateGeneration++
      shareCreating.value = false
      shareIdInput.value = shareId
      void loadShare(shareId)
    }
  },
)

watch(
  () => [
    route.query.scope,
    route.query.namespace,
    route.query.pod,
    route.query.container,
    route.query.workloadKind,
    route.query.workloadName,
    route.query.workloadNames,
    route.query.pods,
    route.query.containers,
    route.query.level,
    route.query.keyword,
    route.query.keywordMode,
    route.query.range,
    route.query.limit,
    route.query.keywords,
    route.query.keywordMatch,
    route.query.ignoreCase,
    route.query.start,
    route.query.end,
    route.query.filters,
  ],
  () => {
    const incoming = parseLoggingWorkbenchContext(route.query)
    if (resourceIdentity(incoming) !== resourceIdentity(context)) clearResourceQueryResults()
    Object.assign(context, incoming)
  },
)

watch(
  () => [route.query.resourceEntry, route.query.clusterId, resourceIdentity(parseLoggingWorkbenchContext(route.query)),
    selectedClusterId.value, queryAvailable.value, currentView.value, loggingContextSignature(context)],
  () => { void queryResourceEntry() },
  { flush: 'post' },
)

watch(() => loggingContextSignature(context), () => {
  if (!investigationSession || !preferencesReady || !selectedClusterId.value || Number(route.query.clusterId) !== selectedClusterId.value) return
  investigationSession.updateDraft({ ...buildLoggingWorkbenchQuery({}, context, currentView.value), clusterId: String(selectedClusterId.value) })
  if (investigationSession.active.value && !preferencesPaused && !rememberedSelectionError.value) rememberLoggingSelection(investigationSession.owner, selectedClusterId.value, context)
})

let derivedQueryPending = investigationSession?.autoQuery === true && !investigationSession.restored
watch([queryAvailable, selectedClusterId], () => {
  if (!derivedQueryPending || !queryAvailable.value || !selectedClusterId.value) return
  derivedQueryPending = false
  void runQuery()
}, { flush: 'post' })

let firstActivation = true
let resumeExpanded = false
onDeactivated(() => {
  resumeExpanded = logsExpanded.value
  logsExpanded.value = false
  contextVisible.value = false
  catchupRangeVisible.value = false
  loadedExportVisible.value = false
  if (tailing.value || tailLoading.value) {
    rememberTailStop('已切换页签，实时跟随已暂停。返回后可继续跟随或补查日志。')
    void stopTail()
  }
})
onActivated(() => {
  if (firstActivation) { firstActivation = false; return }
  if (resumeExpanded) logsExpanded.value = true
  if (selectedClusterId.value) void loadStatus(selectedClusterId.value)
})

onMounted(async () => {
  await canonicalizeRoute()
  await loadClusters()
  preferencesReady = true
  if (investigationSession && selectedClusterId.value) investigationSession.updateDraft({ ...buildLoggingWorkbenchQuery({}, context, currentView.value), clusterId: String(selectedClusterId.value) })
})

onBeforeUnmount(() => {
  clearQueryExtras()
  disposed = true
  clusterGeneration += 1
  queryGeneration += 1
  aroundGeneration += 1
  savedGeneration += 1
  queryLoading.value = false
  lastQuery.value = undefined
  lastSignature.value = ''
  contextVisible.value = false
  savedItems.value = []
  statusGeneration += 1
  historyGeneration += 1
  shareGeneration += 1
  shareCreateGeneration += 1
  void stopTail()
})
</script>

<style scoped>
.auto-expand-preference { display: inline-flex; align-items: center; gap: 5px; font-size: 12px; color: #596579; white-space: nowrap; }
.executed-query-summary { display: flex; align-items: center; gap: 12px; justify-content: space-between; }
.executed-query-summary button { flex-shrink: 0; }
.logging-workbench {
  display: grid;
  min-width: 0;
  margin: 0 auto;
  color: #303947;
  width: 100%;
  gap: 8px;
  padding-bottom: 14px;
}
.logging-workbench :deep(.k8s-page-header) {
  padding: 10px var(--k8s-page-padding);
  margin-bottom: 0;
  align-items: center;
}
.logging-workbench :deep(.k8s-page-heading) {
  align-items: center;
  gap: 12px;
}
.logging-workbench :deep(.k8s-page-icon) {
  width: 38px;
  height: 38px;
  flex: 0 0 38px;
  font-size: 19px;
}
.logging-workbench :deep(.k8s-page-header .el-button:not(.black-button):hover),
.logging-workbench :deep(.k8s-page-header .el-button:not(.black-button):focus),
.logging-workbench :deep(.k8s-page-header .el-button:not(.black-button):focus-visible) {
  color: #1e293b;
  background-color: #f3f5f8;
  border-color: #9aa8bc;
}
.logging-workbench :deep(.k8s-filter-bar) {
  margin-bottom: 0;
}
.workbench-compact-nav {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
  min-width: 0;
  padding: 5px 10px;
  border: 1px solid #dfe5ee;
  border-radius: 8px;
  background: #ffffff;
}
.nav-mode-group {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 3px;
  padding: 2px;
  border: 1px solid #dfe4ec;
  border-radius: 7px;
  background: #f3f5f8;
}
.nav-mode-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-height: 30px;
  padding: 4px 12px;
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: #465366;
  font: inherit;
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
}
.nav-mode-btn:hover {
  color: #1e293b;
}
.nav-mode-btn.active {
  background: #252d3b;
  color: #ffffff;
  box-shadow: 0 1px 2px #0f172a22;
}
.nav-drawer-group {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}
.nav-drawer-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  min-height: 30px;
  padding: 4px 11px;
  border: 1px solid #d7dfe9;
  border-radius: 6px;
  background: #f8fafc;
  color: #364356;
  font: inherit;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
}
.nav-drawer-btn:hover {
  border-color: #9aa8bc;
  background: #eef2f7;
  color: #1e293b;
}
.nav-drawer-btn.active {
  border-color: #252d3b;
  background: #252d3b;
  color: #ffffff;
}
.workbench-body {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 8px;
  min-width: 0;
  align-items: start;
}
.workbench-body.has-docked-split {
  grid-template-columns: minmax(0, 1fr) minmax(420px, 470px);
  gap: 12px;
}
.workbench-primary-col {
  display: grid;
  gap: 8px;
  min-width: 0;
}
.workbench-side-drawer {
  display: grid;
  gap: 8px;
  min-width: 0;
}
.drawer-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 8px 14px;
  border: 1px solid #dce3ed;
  border-radius: 8px;
  background: #ffffff;
  color: #243044;
}
.drawer-toolbar-title {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 13px;
  font-weight: 600;
}
.drawer-close-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-height: 28px;
  padding: 3px 10px;
  border: 1px solid #c6d0de;
  border-radius: 6px;
  background: #f8fafc;
  color: #334155;
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}
.drawer-close-btn:hover {
  background: #edf2f7;
  color: #1e293b;
}
.has-docked-split .share-lookup {
  grid-template-columns: minmax(0, 1fr) auto;
}
.has-docked-split .share-lookup label {
  grid-column: 1 / -1;
}
.has-docked-split .shared-query {
  grid-template-columns: 1fr 1fr;
}
.has-docked-split .shared-query :deep(.el-button) {
  grid-column: 1 / -1;
}
.has-docked-split .share-create {
  flex-direction: column;
  align-items: stretch;
}
@media (max-width: 1179px) {
  .workbench-body.has-docked-split {
    grid-template-columns: minmax(0, 1fr);
  }
  .workbench-body.has-open-drawer .workbench-primary-col {
    display: none;
  }
}
.investigation-notice {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  border: 1px solid #cbd7e6;
  border-radius: 8px;
  padding: 12px 16px;
  background: #f1f6fc;
  color: #40516b;
  font-size: 12px;
}
.investigation-notice p { margin: 5px 0 0; line-height: 1.65; }
.context-followup-note { color: #53627a; font-size: 12px; line-height: 1.7; margin-right: 12px; }
:global(.logging-context-dialog) { display: flex; flex-direction: column; max-height: calc(100dvh - 32px); margin-bottom: 16px; }
:global(.logging-context-dialog .el-dialog__body) { min-height: 0; overflow: auto; }
:global(.logging-context-dialog .el-dialog__footer) { flex-shrink: 0; display: flex; flex-wrap: wrap; justify-content: flex-end; align-items: center; gap: 8px; }
.settings-label { margin-inline-start: 5px; }
.cluster-select { width: 200px; }
.connection-inline { display: flex; gap: 4px 8px; align-items: center; flex-wrap: wrap; }
.connection-source { font-weight: 600; color: var(--k8s-text-secondary); }
.connection-state {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  white-space: nowrap;
}
.connection-state i {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}
.tone-success {
  color: #247757;
}
.tone-warning {
  color: #946522;
}
.tone-neutral {
  color: #697586;
}
.connection-target {
  color: #627087;
  font-family: ui-monospace, monospace;
}
.connection-info {
  display: inline-flex;
  padding: 3px;
  border: 0;
  background: transparent;
  color: #718096;
  cursor: help;
}
.surface {
  min-width: 0;
  background: #fff;
  border: 1px solid #e1e6ed;
  border-radius: 9px;
  overflow: hidden;
}
.filter-heading,
.section-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.filter-heading {
  padding: 7px var(--k8s-page-padding);
  border-bottom: 1px solid #eef0f3;
}
.filter-heading h2 {
  display: flex;
  align-items: center;
  gap: 7px;
  margin: 0;
  font-size: 13px;
  font-weight: 600;
  color: #354051;
}
.context-kind {
  padding: 2px 7px;
  background: #f1f3f6;
  border-radius: 4px;
  font-size: 10px;
  color: #59677b;
  font-weight: 400;
}
.filter-tools {
  display: flex;
  gap: 14px;
}
.filter-tools button,
.filter-summary button {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 0;
  border: 0;
  background: transparent;
  color: #647187;
  font-size: 11px;
  cursor: pointer;
}
.filter-tools button:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
.filter-summary {
  display: flex;
  align-items: center;
  gap: 5px;
  flex-wrap: wrap;
  font-size: 12px;
  margin: 0;
  padding: 12px 18px;
  color: #566378;
}
.filter-summary button {
  margin-left: auto;
  font-weight: 600;
  color: #806225;
}
.context-form {
  display: block;
  padding: 0;
}
.form-action {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}
.form-action :deep(.el-button) {
  min-width: 106px;
  min-height: 32px;
  margin: 0;
  font-size: 12px;
  border-radius: 6px;
}
.form-action :deep(.el-icon) {
  margin-right: 5px;
}
.black-button {
  color: #fff !important;
  background: #252d3b !important;
  border-color: #252d3b !important;
}
.black-button:hover {
  background: #394355 !important;
}
.black-button:disabled {
  opacity: 0.55;
}
.stop-button {
  border-color: #b33b40 !important;
  color: #a92f35 !important;
}
.viewer-slot-action {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-height: 29px;
  padding: 4px 8px;
  border: 1px solid #3c4657;
  border-radius: 5px;
  background: transparent;
  color: #cbd4e3;
  font-size: 11px;
  cursor: pointer;
}
.viewer-slot-action:hover {
  background: #2d3748;
  color: #fff;
}
.dirty-notice {
  margin: 0;
  padding: 8px 12px;
  border: 1px solid #e9dfc4;
  border-radius: 6px;
  background: #fffaf0;
  color: #7b5c22;
  font-size: 12px;
}
.section-header {
  padding: 18px 20px;
  border-bottom: 1px solid #e7ebf0;
}
.section-header h2 {
  margin: 0;
  font-size: 15px;
  color: #243044;
}
.section-header p {
  margin: 5px 0 0;
  color: #697587;
  font-size: 12px;
}
.section-header > span {
  color: #677184;
  font-size: 12px;
}
.migration-notice,
.error-notice {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  padding: 10px 14px;
  border-left: 3px solid #b38e43;
  border-radius: 6px;
  background: #fffbef;
  color: #596579;
  font-size: 12px;
}
.error-notice {
  border-left-color: #c53b4d;
  background: #fff2f4;
}
.error-notice span {
  overflow-wrap: anywhere;
  min-width: 0;
}
.form-error,
.inline-error {
  margin: 10px 18px;
  padding: 10px 12px;
  border-left: 3px solid #c53b4d;
  border-radius: 5px;
  background: #fff2f4;
  color: #8d2338;
  font-size: 12px;
}
.history-list {
  margin: 0;
  padding: 0;
  list-style: none;
}
.history-list li {
  display: grid;
  min-height: 76px;
  grid-template-columns: minmax(190px, 1.2fr) minmax(210px, 1fr) auto;
  align-items: center;
  gap: 16px;
  padding: 14px 20px;
}
.history-list li + li {
  border-top: 1px solid #edf0f4;
}
.history-list li:hover {
  background: #fafbfd;
}
.history-main {
  display: grid;
  min-width: 0;
  gap: 5px;
}
.history-main strong {
  color: #2b3649;
  font-size: 13px;
  font-weight: 600;
}
.history-main span,
.history-stats {
  color: #687487;
  font-size: 12px;
  overflow-wrap: anywhere;
}
.history-stats {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 16px;
}
.saved-actions {
  display: flex;
  gap: 10px;
  margin-left: auto;
}
.empty-state {
  min-height: 160px;
  display: grid;
  place-items: center;
  padding: 24px;
  color: #697487;
  text-align: center;
  font-size: 13px;
}
.share-surface {
  padding-bottom: 18px;
}
.share-surface .section-header p {
  color: #526176;
}
.share-create {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  margin: 18px 20px 0;
  padding: 16px;
  border: 1px solid #e4e7ed;
  border-radius: 7px;
  background: #f8fafc;
}
.share-create > div {
  display: grid;
  gap: 4px;
}
.share-create strong {
  color: #263044;
  font-size: 13px;
}
.share-create span {
  color: #657185;
  font-size: 12px;
}
.share-lookup {
  display: grid;
  grid-template-columns: 120px minmax(150px, 1fr) auto;
  align-items: center;
  gap: 10px;
  margin: 18px 20px;
}
.share-lookup label,
.share-link label {
  color: #4b5563;
  font-size: 13px;
  font-weight: 600;
}
.share-lookup input,
.share-link input {
  width: 100%;
  min-width: 0;
  height: 36px;
  padding: 0 11px;
  border: 1px solid #dce1e8;
  border-radius: 6px;
  background: #fff;
  color: #303947;
  box-sizing: border-box;
  font: inherit;
}
.share-link {
  display: grid;
  gap: 8px;
  margin: 0 20px 18px;
  padding: 14px;
  border-left: 3px solid #37866a;
  border-radius: 6px;
  background: #eef9f3;
}
.share-link > div {
  display: flex;
  gap: 8px;
}
.share-link > span {
  color: #5d6879;
  font-size: 12px;
}
.shared-query {
  display: grid;
  grid-template-columns: repeat(3, minmax(100px, 1fr)) auto;
  align-items: center;
  gap: 16px;
  margin: 0 20px;
  padding: 16px;
  border: 1px solid #e4e7ed;
  border-radius: 7px;
}
.shared-query > div {
  display: grid;
  gap: 4px;
}
.shared-query span {
  color: #647083;
  font-size: 12px;
}
.shared-query strong {
  color: #303947;
  font-size: 13px;
  overflow-wrap: anywhere;
}
.context-explainer {
  color: #637084;
  font-size: 12px;
  line-height: 1.6;
  margin: 0 0 14px;
  overflow-wrap: anywhere;
}
.loaded-export-notice {
  padding: 10px 12px;
  border-radius: 6px;
  background: var(--el-color-warning-light-9);
  color: var(--el-text-color-regular);
}
.loaded-export-description {
  color: var(--el-text-color-regular);
  line-height: 1.7;
}
:focus-visible {
  outline: 2px solid #b28b3f;
  outline-offset: 2px;
}
:global(.el-message--error .el-message__content) {
  color: #b42318;
}
@media (max-width: 900px) {
  .cluster-select {
    width: 180px;
  }
  .history-list li {
    grid-template-columns: minmax(160px, 1fr) auto;
  }
  .history-stats {
    grid-column: 1 / -1;
    grid-row: 2;
  }
}
@media (max-width: 600px) {
  .cluster-select { width: min(180px, 100%); }
  .nav-mode-btn,
  .nav-drawer-btn,
  .drawer-close-btn {
    min-height: 38px;
  }
  .filter-heading {
    padding: 10px 12px;
    flex-wrap: wrap;
  }
  .filter-tools {
    gap: 12px;
  }
  .filter-tools button {
    min-height: 26px;
  }
  .context-kind {
    display: none;
  }
  .history-list li {
    padding: 14px;
    grid-template-columns: 1fr;
  }
  .history-stats {
    grid-column: 1;
    grid-row: auto;
  }
  .history-list :deep(.el-button) {
    min-height: 38px;
  }
  .saved-actions {
    margin-left: 0;
  }
  .section-header {
    padding: 14px;
  }
  .share-create {
    align-items: stretch;
    flex-direction: column;
    margin: 14px;
  }
  .share-lookup,
  .shared-query {
    grid-template-columns: 1fr;
    margin: 14px;
  }
  .share-link {
    margin: 14px;
  }
  .share-link > div {
    flex-direction: column;
  }
  .migration-notice,
  .error-notice {
    align-items: start;
    flex-direction: column;
  }
}
</style>
