<template>
  <Teleport to="body" :disabled="!fullscreen">
  <ElFocusTrap :trapped="fullscreen" :loop="fullscreen" :focus-trap-el="viewerRoot" focus-start-el="container" @release-requested="escape">
  <section
    ref="viewerRoot"
    class="log-viewer"
    :role="fullscreen ? 'dialog' : undefined"
    :aria-modal="fullscreen || undefined"
    :tabindex="fullscreen ? -1 : undefined"
    :class="{ fullscreen, compact, dense, 'show-millis': showMillis, 'is-loading': loading }"
    :aria-busy="loading"
    aria-label="日志结果"
    @keydown="onViewerKeydown"
  >
    <header class="viewer-toolbar">
      <div class="viewer-title">
        <el-icon class="terminal-symbol" aria-hidden="true"
          ><Document
        /></el-icon>
        <h2>{{ compact ? '日志上下文' : '日志结果' }}</h2>
        <span class="line-count">{{ lines.length }} 行</span
        ><span v-if="loading" class="loading-label">正在检索…</span
        ><span v-if="live" class="live-indicator"><i />实时接收中</span>
      </div>
      <div class="viewer-actions">
        <slot name="actions" />
        <label v-if="live"
          ><input v-model="autoScroll" type="checkbox" @change="onAutoScrollChange" />自动滚动</label
        >
        <button type="button" :aria-pressed="wrap" @click="wrap = !wrap">
          <el-icon><Check v-if="wrap" /><Rank v-else /></el-icon>自动换行
        </button>
        <button type="button" :aria-pressed="dense" @click="dense = !dense">
          {{ dense ? '紧凑行距' : '舒适行距' }}
        </button>
        <button type="button" :aria-pressed="showMillis" title="切换毫秒级时间戳 (.SSS)" @click="showMillis = !showMillis">
          毫秒
        </button>
        <template v-if="!compact"
          ><button
            type="button"
            :aria-pressed="smartSummary"
            title="提取 JSON 关键字段摘要标签"
            @click="smartSummary = !smartSummary"
          >
            智能摘要</button
          ><button
            type="button"
            :aria-pressed="foldStacks"
            title="自动折叠多行异常堆栈并保留根因行"
            @click="foldStacks = !foldStacks"
          >
            折叠堆栈</button
          ><button
            type="button"
            :disabled="!lines.length || live || loading"
            :title="exportQueryHint"
            @click="emit('export', 'text')"
          >
            导出 TXT</button
          ><button
            type="button"
            :disabled="!lines.length || live || loading"
            :title="exportQueryHint"
            @click="emit('export', 'json')"
          >
            JSON</button
          ><button
            type="button"
            :aria-label="fullscreen ? '退出全屏' : '全屏查看日志'"
            @click="fullscreen = !fullscreen"
          >
            <el-icon
              ><Close v-if="fullscreen" /><FullScreen v-else
            /></el-icon><span v-if="fullscreen">退出放大</span></button
        ></template>
      </div>
    </header>
    <div v-if="fullscreen && $slots.summary" class="executed-summary"><slot name="summary" /></div>
    <div class="log-find" role="search" aria-label="查找已加载日志">
      <label class="log-find-input"><el-icon aria-hidden="true"><Search /></el-icon>
        <input ref="findInput" v-model="findText" type="search" maxlength="256" aria-label="在已加载日志中查找" placeholder="在已加载日志中查找或即时筛选…" @keydown="onFindKeydown" />
      </label>
      <label class="log-find-case"><input v-model="findCaseSensitive" type="checkbox" aria-label="本地查找区分大小写" />区分大小写</label>
      <label class="log-find-case"><input v-model="findRegex" type="checkbox" aria-label="本地查找使用正则" />正则</label>
      <div class="log-find-modes" role="group" aria-label="本地查找模式">
        <button
          v-for="mode in findModes"
          :key="mode.value"
          type="button"
          :class="{ active: findMode === mode.value }"
          :aria-pressed="findMode === mode.value"
          @click="findMode = mode.value"
        >{{ mode.label }}</button>
      </div>
      <span data-testid="log-find-count" class="log-find-count" :class="{ 'is-error': Boolean(localFindError) }" role="status">{{ findCountLabel }}</span>
      <div class="log-find-actions">
        <button type="button" aria-label="上一处匹配" title="上一处匹配（Shift+Enter）" :disabled="findMode === 'exclude' || !findIndexes.length" @click="moveFind(-1)">上一处</button>
        <button type="button" aria-label="下一处匹配" title="下一处匹配（Enter）" :disabled="findMode === 'exclude' || !findIndexes.length" @click="moveFind(1)">下一处</button>
        <button type="button" aria-label="清除本地查找" title="清除本地查找（Esc）" :disabled="!findText && findMode === 'highlight'" @click="clearFind">清除</button>
      </div>
    </div>
    <div
      v-if="lines.length && !compact"
      class="result-summary"
      aria-label="本次已加载日志概况"
    >
      <span
        >已加载 <strong>{{ lines.length }}</strong> 行</span
      ><span
        ><strong>{{ podCount }}</strong> 个 Pod</span
      >
      <LogSeverityNavigation
        v-model:selection="severityLine" :lines="lines" :loading="loading" :live="live"
        :format-timestamp="timestamp" :can-return="Boolean(restoreSeverityPosition)"
        @navigate="navigateSeverity" @return="restoreSeverityReading" @reset="clearSeverityNavigation"
      />
      <span v-if="duration !== undefined">{{ duration }} ms</span>
      <span
        v-if="rangeStart && rangeEnd"
        class="result-range"
        :title="`${rangeStart} — ${rangeEnd}`"
        >{{ rangeLabel }}</span
      >
    </div>
    <LoggingQuickFacets
      v-if="lines.length && !compact"
      :lines="lines"
      :disabled="filterDisabled || loading || live"
      @filter="filterByField"
    />
    <div
      v-if="displayWarnings.length || truncated"
      class="viewer-notice"
      role="status"
    >
      <span v-if="truncated"
        ><el-icon><Warning /></el-icon
        >{{
          compact
            ? '显示所选日志附近的部分上下文。'
            : `当前已加载 ${lines.length} 行，未包含所选时间范围内的全部日志；${hasMore ? '可继续加载更早日志。' : '可缩小时间或资源范围后查询。'}`
        }}</span
      >
      <span v-for="warning in displayWarnings" :key="warning">{{
        warning
      }}</span>
    </div>
    <div v-if="lines.length" class="column-labels" aria-hidden="true">
      <span>时间</span><span>级别</span><span>来源 / POD</span
      ><span>日志内容</span>
    </div>
    <div v-if="live && !autoScroll" class="live-reading" role="status">
      <span>已暂停自动滚动，日志继续接收<span v-if="unreadCount" data-testid="log-unread-count"> · 有 {{ unreadCount }} 条新日志</span></span>
      <button type="button" data-testid="log-return-latest" @click="returnToLatest">回到最新</button>
    </div>
    <div ref="scrollArea" class="log-scroll" :class="{ nowrap: !wrap }" tabindex="0" aria-label="日志内容滚动区域" @scroll="onLogScroll" @wheel.passive="onLogWheel" @keydown="onLogKeydown" @touchstart.passive="onLogTouchStart" @touchmove.passive="onLogTouchMove" @pointerdown="onLogPointerDown">
      <ol v-if="displayedEntries.length" class="log-lines">
        <li v-if="paddingTop" role="presentation" aria-hidden="true" :style="{ height: `${paddingTop}px` }" />
        <li
          v-for="{ line, virtualIndex, originalIndex, messageGroups, jsonBlock, summary, stackInfo, isStackFolded, autoUnfoldForFind } in renderedRows"
          :key="`${line.unixNano}:${originalIndex}`"
          :data-log-index="virtualIndex"
          :data-original-index="originalIndex"
          :aria-posinset="originalIndex + 1"
          :aria-setsize="lines.length"
          :class="[
            'log-entry',
            `level-${level(line)}`,
            { 'anchor-line': isAnchor(line), 'find-current': originalIndex === currentFindIndex, 'severity-current': line === severityLine },
          ]"
          :data-anchor="isAnchor(line) || undefined"
          :data-find-current="originalIndex === currentFindIndex || undefined"
          :data-severity-current="line === severityLine || undefined"
        >
          <div class="log-line">
            <time :datetime="line.timestamp" :title="line.timestamp">{{
              formatRowTimestamp(line)
            }}</time>
            <span class="severity" :class="level(line)">{{
              level(line).toUpperCase()
            }}</span>
            <div
              class="log-origin"
              :title="
                [line.namespace, line.pod, line.container]
                  .filter(Boolean)
                  .join(' / ')
              "
            >
              <div class="log-origin-head">
                <span class="log-origin-pod">{{ line.pod || line.namespace || '—' }}</span>
                <span v-if="!compact && !filterDisabled && !loading && !live && line.pod" class="origin-quick-actions">
                  <button
                    type="button"
                    class="origin-filter-btn"
                    :aria-label="`仅看此行 Pod ${line.pod}`"
                    title="仅看此 Pod"
                    @click.stop="quickFilterPod(line.pod, 'eq')"
                  >+</button>
                  <button
                    type="button"
                    class="origin-filter-btn exclude"
                    :aria-label="`排除此行 Pod ${line.pod}`"
                    title="排除此 Pod"
                    @click.stop="quickFilterPod(line.pod, 'neq')"
                  >−</button>
                </span>
              </div>
              <small>{{ line.container || '—' }}</small>
            </div>
            <div class="log-message">
              <div v-if="summary" class="smart-json-strip" aria-label="结构化摘要">
                <span
                  v-for="(badge, bIdx) in summary.badges"
                  :key="bIdx"
                  class="smart-badge"
                  :class="`tone-${badge.tone}`"
                >{{ badge.label }}</span>
                <span v-if="summary.headline" class="smart-headline">{{ summary.headline }}</span>
              </div>
              <pre
                @mouseup="onIdentifierSelection($event, line)"
                @click="onIdentifierClick($event, line)"
                @contextmenu="onIdentifierContextMenu($event, line)"
                @keydown="onIdentifierKeydown($event, line)"
              ><span
                v-for="(group, gIdx) in messageGroups"
                :key="gIdx"
                :class="{ 'log-id': group.identifier }"
                :data-log-id="group.identifier?.value"
                :data-log-id-kind="group.identifier?.kind"
                :role="group.identifier ? 'button' : undefined"
                :tabindex="group.identifier ? 0 : undefined"
                :aria-label="group.identifier ? (group.identifier.kind === 'trace' ? 'Trace ID ' : 'Span ID ') + group.identifier.value : undefined"
              ><template v-for="(part, partIndex) in group.parts" :key="partIndex"><mark v-if="part.match || part.localMatch" :class="{ 'local-match': part.localMatch }">{{ part.text }}</mark><template v-else-if="group.identifier">{{ part.text }}</template><template v-else><template v-for="(seg, segIdx) in tokenizeDiagnosticText(part.text)" :key="segIdx"><span v-if="seg.kind !== 'plain'" :class="`tok-${seg.kind}`">{{ seg.text }}</span><template v-else>{{ seg.text }}</template></template></template></template></span></pre>
              <button
                v-if="stackInfo?.foldable && !autoUnfoldForFind"
                type="button"
                class="stack-fold-toggle"
                :aria-expanded="!isStackFolded"
                @click="toggleStackExpanded(line)"
              >{{ isStackFolded ? `展开剩余 ${stackInfo.hiddenLineCount} 行堆栈` : '收起堆栈' }}</button>
              <details v-if="jsonBlock" :open="expandedJson.has(line)" @toggle="setJsonExpanded(line, $event)">
                <summary>展开 JSON</summary>
                <pre class="json-content">{{ jsonBlock.pretty }}</pre>
              </details>
            </div>
            <div class="line-actions">
              <button
                v-if="traceNavigation && logTraceReference(line)"
                type="button"
                :aria-label="`查看第 ${originalIndex + 1} 行关联链路`"
                :disabled="loading"
                @click="openTrace(line)"
              >链路</button>
              <button
                type="button"
                :aria-label="`查看第 ${originalIndex + 1} 行详情`"
                @click="openDetails(line)"
              >
                详情
              </button>
              <button
                type="button"
                :aria-label="`复制第 ${originalIndex + 1} 行日志`"
                :disabled="loading"
                @click="copyLine(line.message)"
              >
                <el-icon><CopyDocument /></el-icon></button
              ><button
                v-if="!compact"
                type="button"
                :aria-label="`查看第 ${originalIndex + 1} 行上下文`"
                :disabled="loading"
                @click="emit('context', line)"
              >
                上下文
              </button>
            </div>
          </div>
        </li>
        <li v-if="paddingBottom" role="presentation" aria-hidden="true" :style="{ height: `${paddingBottom}px` }" />
      </ol>
      <div v-else-if="lines.length" class="viewer-empty">
        <span class="empty-symbol" aria-hidden="true"><el-icon><Search /></el-icon></span>
        <strong>当前本地筛选下没有可显示的日志</strong>
        <p>已加载 {{ lines.length }} 行，可调整查找条件或切回“高亮定位”。</p>
        <button type="button" class="reset-local-filter-btn" @click="findMode = 'highlight'">切回高亮定位</button>
      </div>
      <div v-else class="viewer-empty">
        <span class="empty-symbol" aria-hidden="true"
          ><el-icon><Loading v-if="loading" /><Search v-else /></el-icon></span
        ><strong>{{
          loading
            ? '正在检索日志'
            : queried
              ? '没有找到匹配的日志'
              : '从一条日志，找到问题的线索'
        }}</strong>
        <p>
          {{
            loading
              ? '正在查询选定的资源和时间范围…'
              : queried
                ? '试试扩大时间范围，或减少筛选条件。'
                : '选择业务资源和时间范围，开始查询。'
          }}
        </p>
      </div>
    </div>
    <div v-if="!compact && (hasMore || moreLoading || moreError || (exportLimit && lines.length > exportLimit))" class="pagination-controls">
      <span v-if="moreError" role="alert">{{ moreError }}</span>
      <button v-if="hasMore" type="button" :disabled="moreLoading || moreDisabled" @click="emit('load-more')">
        {{ moreLoading ? '正在加载…' : moreError ? '重试加载更早日志' : '加载更早日志' }}
      </button>
      <small v-if="exportLimit && lines.length > exportLimit">导出 TXT / JSON 按原查询获取最近 {{ exportLimit }} 行；保存全部已加载结果请用“导出已加载”。</small>
    </div>
    <footer>
      <span
        ><i :class="live ? 'green-dot' : 'muted-dot'" />{{
          live
            ? '日志持续更新'
            : compact
              ? '按时间顺序展示上下文'
              : ascending
                ? '按时间顺序展示'
                : '按时间倒序展示'
        }}</span
      ><span v-if="lines.length && !compact">统计仅针对当前已加载日志</span
      ><span class="timezone">{{ timezone }}</span>
    </footer>
    <div
      v-if="identifierMenu"
      ref="identifierMenuElement"
      class="log-id-actions"
      role="group"
      :aria-label="identifierMenu.identifier.kind === 'trace' ? 'Trace ID 操作' : 'Span ID 操作'"
      :style="{ left: identifierMenu.x + 'px', top: identifierMenu.y + 'px' }"
    >
      <button type="button" @click="queryIdentifierLogs">{{ identifierMenu.identifier.kind === 'trace' ? '查同 Trace 日志' : '查此 Span 日志' }}</button>
      <button v-if="identifierMenu.trace" type="button" @click="openIdentifierTrace">{{ identifierMenu.identifier.kind === 'trace' ? '查看调用链' : '定位调用片段' }}</button>
      <button type="button" @click="copyIdentifier">复制 ID</button>
    </div>
    <LoggingLineDetails v-model="detailsVisible" :line="selectedLine" :disabled="compact || filterDisabled || loading || live" :trace-navigation="traceNavigation && !loading" :time-zone="timeZone" @filter="filterByField" @trace="openTrace" />
  </section>
  </ElFocusTrap>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, nextTick, onActivated, onDeactivated, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { ElFocusTrap } from 'element-plus/es/components/focus-trap/index'
import {
  Close,
  CopyDocument,
  FullScreen,
  Document,
  Search,
  Loading,
  Warning,
  Check,
  Rank,
} from '@element-plus/icons-vue'
import type { LoggingLogLine } from '@/api/kubernetes'
import { useInvestigationSession } from '@/components/investigation/investigationContext'
import LoggingLineDetails from './LoggingLineDetails.vue'
import LogSeverityNavigation from './LogSeverityNavigation.vue'
import LoggingQuickFacets from './LoggingQuickFacets.vue'
import { createLoggingFieldFilter } from './loggingFieldFilters'
import { copyLogText, normalizeLogLevel } from './loggingPresentation'
import { isSameLoggingLine } from './loggingWorkbenchModel'
import { useVirtualLogRows } from './useVirtualLogRows'
import { countAddedLogRows, findLogRowIndexes, groupLogHighlights } from './logViewerReading'
import { useLogReadingPreferences } from './useLogReadingPreferences'
import {
  analyzeStackFolding,
  buildSmartJsonSummary,
  compileLocalFindPattern,
  extractEmbeddedJson,
  formatLogTimestamp,
  tokenizeDiagnosticText,
  useLogViewerDisplayPreferences,
  type LocalFindMode,
} from './loggingEnhancements'
import { logIdentifierRanges, logIdentifierTrace, logTraceReference, type LogIdentifier, type LogTraceReference } from './loggingTraceNavigation'
import type { LoggingFieldFilter } from '@/api/kubernetes'
const props = withDefaults(defineProps<{
  lines: LoggingLogLine[]
  terms?: string[]
  ignoreCase?: boolean
  regex?: boolean
  loading?: boolean
  live?: boolean
  queried?: boolean
  truncated?: boolean
  duration?: number
  warnings?: string[]
  compact?: boolean
  ascending?: boolean
  anchor?: LoggingLogLine
  rangeStart?: string
  rangeEnd?: string
  hasMore?: boolean
  moreLoading?: boolean
  moreError?: string
  moreDisabled?: boolean
  filterDisabled?: boolean
  exportLimit?: number
  expanded?: boolean
  traceNavigation?: boolean
  timeZone?: string
}>(), { expanded: undefined })
const emit = defineEmits<{
  context: [line: LoggingLogLine]
  trace: [line: LoggingLogLine, reference?: LogTraceReference]
  'query-identifier': [line: LoggingLogLine, identifier: LogIdentifier]
  export: [format: 'text' | 'json']
  'load-more': []
  filter: [filter: LoggingFieldFilter]
  'update:expanded': [value: boolean]
}>()
const { wrap, dense } = useLogReadingPreferences()
const { showMillis, smartSummary, foldStacks } = useLogViewerDisplayPreferences()
const findModes: Array<{ value: LocalFindMode; label: string }> = [
  { value: 'highlight', label: '高亮定位' },
  { value: 'include', label: '仅看匹配' },
  { value: 'exclude', label: '隐藏匹配' },
]
const internalExpanded = ref(false)
const viewerActive = ref(true)
const fullscreen = computed({ get: () => viewerActive.value && (props.expanded ?? internalExpanded.value), set: value => { internalExpanded.value = value; emit('update:expanded', value) } })
const autoScroll = ref(true)
const viewerRoot = ref<HTMLElement>()
let restoreBackground: (() => void) | undefined
watch(fullscreen, expanded => {
  restoreBackground?.()
  restoreBackground = undefined
  if (!expanded || !viewerRoot.value) return
  let background: HTMLElement = viewerRoot.value
  while (background.parentElement && background.parentElement !== document.body) background = background.parentElement
  const inert = background.inert
  const overflow = document.body.style.overflow
  // Teleport moves the existing viewer out of this application root on the
  // same render. Other teleported dialogs keep their own focus-trap stack.
  if (background !== viewerRoot.value && background !== document.body) background.inert = true
  document.body.style.overflow = 'hidden'
  restoreBackground = () => { background.inert = inert; document.body.style.overflow = overflow }
})
const detailsVisible = ref(false)
const selectedLine = ref<LoggingLogLine>()
function openTrace(line: LoggingLogLine, reference?: LogTraceReference) {
  if (!props.traceNavigation || props.loading || !(reference || logTraceReference(line))) return
  detailsVisible.value = false
  if (reference) emit('trace', line, reference)
  else emit('trace', line)
}
const expandedJson = ref(new Set<LoggingLogLine>())
const expandedStacks = ref(new Set<LoggingLogLine>())
function setJsonExpanded(line: LoggingLogLine, event: Event) {
  if ((event.target as HTMLDetailsElement).open) expandedJson.value.add(line)
  else expandedJson.value.delete(line)
}
function toggleStackExpanded(line: LoggingLogLine) {
  const next = new Set(expandedStacks.value)
  if (next.has(line)) next.delete(line)
  else next.add(line)
  expandedStacks.value = next
}
const findText = ref('')
const findCaseSensitive = ref(false)
const findRegex = ref(false)
const findMode = ref<LocalFindMode>('highlight')
const findPosition = ref(0)
const compiledLocalFind = computed(() =>
  compileLocalFindPattern(findText.value, {
    caseSensitive: findCaseSensitive.value,
    regex: findRegex.value,
    global: true,
  }),
)
const localPattern = computed(() => compiledLocalFind.value.pattern)
const localFindError = computed(() => compiledLocalFind.value.error)
const findIndexes = computed(() =>
  localFindError.value || !findText.value
    ? []
    : findLogRowIndexes(props.lines, findText.value, findCaseSensitive.value, localPattern.value),
)
const isFilteringRows = computed(
  () => findMode.value !== 'highlight' && Boolean(findText.value) && !localFindError.value && Boolean(localPattern.value),
)
const displayedEntries = computed<Array<{ line: LoggingLogLine; originalIndex: number }>>(() => {
  if (!isFilteringRows.value) {
    return props.lines.map((line, originalIndex) => ({ line, originalIndex }))
  }
  const matchedSet = new Set(findIndexes.value)
  const keepMatch = findMode.value === 'include'
  const entries: Array<{ line: LoggingLogLine; originalIndex: number }> = []
  for (let i = 0; i < props.lines.length; i++) {
    if (matchedSet.has(i) === keepMatch) {
      entries.push({ line: props.lines[i]!, originalIndex: i })
    }
  }
  return entries
})
const displayedLines = computed(() => displayedEntries.value.map(entry => entry.line))
const findCountLabel = computed(() => {
  if (localFindError.value) return `正则有误：${localFindError.value}`
  if (!findText.value) return '仅查找已加载内容'
  if (findMode.value === 'include') {
    return `筛选显示 ${displayedEntries.value.length} / ${props.lines.length} 行`
  }
  if (findMode.value === 'exclude') {
    return `已隐藏 ${findIndexes.value.length} 行（显示 ${displayedEntries.value.length} 行）`
  }
  return `${findIndexes.value.length ? findPosition.value + 1 : 0} / ${findIndexes.value.length} 行匹配`
})
const currentFindIndex = computed(() => (findMode.value === 'exclude' ? undefined : findIndexes.value[findPosition.value]))
const currentFindLine = shallowRef<LoggingLogLine>()

const scrollArea = ref<HTMLElement>()
const investigationSession = useInvestigationSession()
const { rows: visibleRows, paddingTop, paddingBottom, onScroll, onUserScrollIntent, scrollToIndex, scrollToBottom, captureScrollPosition } = useVirtualLogRows(
  () => displayedLines.value,
  scrollArea,
  () => `${wrap.value}/${dense.value}/${fullscreen.value}/${showMillis.value}/${smartSummary.value}/${foldStacks.value}`,
)
watch(scrollArea, (element, _, onCleanup) => {
  if (element && investigationSession) onCleanup(investigationSession.registerScrollArea(element, captureScrollPosition))
}, { flush: 'post' })
const exportQueryHint = computed(() => `按原查询重新获取最近 ${props.exportLimit || 200} 行；保存全部已加载结果请用“导出已加载”。`)
const findInput = ref<HTMLInputElement>()
const severityLine = shallowRef<LoggingLogLine>()
const restoreSeverityPosition = shallowRef<() => boolean>()
function navigateSeverity(index: number) {
  if (!restoreSeverityPosition.value) restoreSeverityPosition.value = captureScrollPosition()
  if (isFilteringRows.value && !displayedEntries.value.some(entry => entry.originalIndex === index)) {
    findMode.value = 'highlight'
  }
  pauseAutoScroll()
  closeIdentifierMenu()
  const virtualIndex = isFilteringRows.value
    ? displayedEntries.value.findIndex(entry => entry.originalIndex === index)
    : index
  void scrollToIndex(virtualIndex >= 0 ? virtualIndex : index)
}
function clearSeverityNavigation() {
  severityLine.value = undefined
  restoreSeverityPosition.value = undefined
}
function restoreSeverityReading() {
  pauseAutoScroll()
  if (restoreSeverityPosition.value?.() === false) ElMessage.info('原阅读位置已移出已加载范围')
  clearSeverityNavigation()
}
const unreadCount = ref(0)
let lastScrollTop = 0
let touchY: number | undefined

function pauseAutoScroll() {
  if (!props.live) return
  autoScroll.value = false
  onUserScrollIntent()
}
function returnToLatest() {
  clearSeverityNavigation()
  autoScroll.value = true
  unreadCount.value = 0
  void scrollToBottom()
}
function onAutoScrollChange() {
  if (autoScroll.value) returnToLatest()
  else onUserScrollIntent()
}
function onLogScroll() {
  closeIdentifierMenu()
  const programmatic = onScroll()
  const element = scrollArea.value
  if (!element) return
  if (props.live && !programmatic) {
    if (element.scrollHeight - element.clientHeight - element.scrollTop <= 2) {
      returnToLatest()
    } else if (element.scrollTop < lastScrollTop - 1) {
      pauseAutoScroll()
    }
  }
  lastScrollTop = element.scrollTop
}
function onLogWheel(event: WheelEvent) {
  onUserScrollIntent()
  if (event.deltaY < 0) pauseAutoScroll()
}
function onLogPointerDown(event: PointerEvent) {
  const element = scrollArea.value
  if (element && event.target === element && event.clientX >= element.getBoundingClientRect().left + element.clientWidth) onUserScrollIntent()
}
function onLogKeydown(event: KeyboardEvent) {
  if (event.target !== scrollArea.value) return
  if (['ArrowUp', 'PageUp', 'Home'].includes(event.key) || (event.key === ' ' && event.shiftKey)) pauseAutoScroll()
  else if (['ArrowDown', 'PageDown', 'End', ' '].includes(event.key)) onUserScrollIntent()
}
function onLogTouchStart(event: TouchEvent) {
  touchY = event.touches[0]?.clientY
  onUserScrollIntent()
}
function onLogTouchMove(event: TouchEvent) {
  const nextY = event.touches[0]?.clientY
  if (nextY !== undefined && touchY !== undefined && nextY > touchY) pauseAutoScroll()
  touchY = nextY
}
function selectFind(position: number, jump = true) {
  const indexes = findIndexes.value
  findPosition.value = indexes.length ? (position + indexes.length) % indexes.length : 0
  const index = indexes[findPosition.value]
  currentFindLine.value = index === undefined ? undefined : props.lines[index]
  if (jump && index !== undefined && findMode.value !== 'exclude') {
    const virtualIndex = isFilteringRows.value
      ? displayedEntries.value.findIndex(entry => entry.originalIndex === index)
      : index
    if (virtualIndex >= 0) {
      pauseAutoScroll()
      void scrollToIndex(virtualIndex)
    }
  }
}
function moveFind(direction: number) { selectFind(findPosition.value + direction) }
function clearFind() {
  findText.value = ''
  findMode.value = 'highlight'
}
function onFindKeydown(event: KeyboardEvent) {
  if (event.isComposing) return
  if (event.key === 'Enter') {
    event.preventDefault()
    event.stopPropagation()
    moveFind(event.shiftKey ? -1 : 1)
  } else if (event.key === 'Escape' && (findText.value || findMode.value !== 'highlight')) {
    event.preventDefault()
    event.stopPropagation()
    clearFind()
  }
}
function onViewerKeydown(event: KeyboardEvent) {
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'f') {
    event.preventDefault()
    findInput.value?.focus()
    findInput.value?.select()
  }
}
watch([findText, findCaseSensitive, findRegex, findMode], () => {
  if (!findIndexes.value.length && currentFindLine.value) onUserScrollIntent()
  selectFind(0, findMode.value === 'highlight')
})
watch(() => props.lines, (current, previous) => {
  if (props.live && !autoScroll.value) unreadCount.value += countAddedLogRows(previous, current)
  const position = findIndexes.value.findIndex(index => props.lines[index] === currentFindLine.value)
  selectFind(position >= 0 ? position : 0, false)
})
watch(() => props.live, () => {
  unreadCount.value = 0
  autoScroll.value = true
  if (props.live) void nextTick(() => { if (autoScroll.value) void scrollToBottom() })
})
function filterByField(filter: LoggingFieldFilter) {
  if (props.compact || props.filterDisabled || props.loading || props.live) return
  detailsVisible.value = false
  emit('filter', filter)
}
function quickFilterPod(podName: string, operator: LoggingFieldFilter['operator']) {
  const filter = createLoggingFieldFilter('label', 'pod', podName, operator)
  if (filter) filterByField(filter)
}
const timezone = computed(() => props.timeZone || Intl.DateTimeFormat().resolvedOptions().timeZone)
const podCount = computed(
  () => new Set(props.lines.map((line) => line.pod).filter(Boolean)).size,
)
const rangeLabel = computed(() =>
  [props.rangeStart, props.rangeEnd]
    .filter(Boolean)
    .map((value) =>
      new Date(value!).toLocaleTimeString('zh-CN', { hour12: false, timeZone: timezone.value }),
    )
    .join(' — '),
)
const displayWarnings = computed(() =>
  (props.warnings || []).filter(
    (warning) => !warning.includes('查询结果超过限制'),
  ),
)
function isAnchor(line: LoggingLogLine) {
  return Boolean(props.anchor && isSameLoggingLine(line, props.anchor))
}
function openDetails(line: LoggingLogLine) {
  selectedLine.value = line
  detailsVisible.value = true
}
const searchPattern = computed(() => {
  if (props.regex) return undefined
  const terms = (props.terms || [])
    .filter(Boolean)
    .slice(0, 8)
    .map((term) => term.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))
  return terms.length
    ? new RegExp(`(${terms.join('|')})`, props.ignoreCase ? 'gi' : 'g')
    : undefined
})
const renderedRows = computed(() =>
  visibleRows.value.map(({ line, index: virtualIndex }) => {
    const originalIndex = displayedEntries.value[virtualIndex]?.originalIndex ?? virtualIndex
    const jsonBlock = extractEmbeddedJson(line.message)
    const summary = !props.compact && smartSummary.value ? buildSmartJsonSummary(line.message) : undefined
    const stackInfo = !props.compact && foldStacks.value ? analyzeStackFolding(line.message) : undefined
    const autoUnfoldForFind = Boolean(
      stackInfo?.foldable &&
        localPattern.value &&
        findIndexes.value.includes(originalIndex) &&
        !findLogRowIndexes([{ ...line, message: stackInfo.previewText }], findText.value, findCaseSensitive.value, localPattern.value).length,
    )
    const isStackFolded = Boolean(stackInfo?.foldable && !expandedStacks.value.has(line) && !autoUnfoldForFind)
    const displayMessage = isStackFolded && stackInfo ? stackInfo.previewText : line.message
    return {
      line,
      virtualIndex,
      originalIndex,
      jsonBlock,
      summary,
      stackInfo,
      isStackFolded,
      autoUnfoldForFind,
      messageGroups: groupLogHighlights(
        displayMessage,
        props.traceNavigation && !props.loading ? logIdentifierRanges(displayMessage) : [],
        searchPattern.value,
        localPattern.value,
      ),
    }
  }),
)

const identifierMenu = shallowRef<{
  line: LoggingLogLine; identifier: LogIdentifier; trace?: LogTraceReference
  x: number; y: number; trigger?: HTMLElement
}>()
const identifierMenuElement = ref<HTMLElement>()
function closeIdentifierMenu() { identifierMenu.value = undefined }

interface IdentifierTarget { trigger: HTMLElement; identifier: LogIdentifier }
function identifierAt(element: Element): IdentifierTarget | undefined {
  const trigger = element.closest<HTMLElement>('[data-log-id]')
  const value = trigger?.dataset.logId, kind = trigger?.dataset.logIdKind
  return trigger && value && (kind === 'trace' || kind === 'span')
    ? { trigger, identifier: { kind, value } }
    : undefined
}

function showIdentifierMenu(
  line: LoggingLogLine,
  target: IdentifierTarget,
  point?: { x: number; y: number },
) {
  const bounds = target.trigger.getBoundingClientRect()
  const menu = {
    line, identifier: target.identifier, trace: logIdentifierTrace(line, target.identifier),
    x: point?.x ?? bounds.left, y: (point?.y ?? bounds.bottom) + 5,
    trigger: point ? undefined : target.trigger,
  }
  identifierMenu.value = menu
  void nextTick(() => {
    if (identifierMenu.value !== menu || !identifierMenuElement.value) return
    const { width, height } = identifierMenuElement.value.getBoundingClientRect()
    identifierMenu.value = {
      ...menu,
      x: Math.max(6, Math.min(menu.x, window.innerWidth - width - 6)),
      y: Math.max(6, menu.y + height + 6 <= window.innerHeight ? menu.y : menu.y - height - 10),
    }
    if (menu.trigger) identifierMenuElement.value.querySelector('button')?.focus({ preventScroll: true })
  })
}

function pointAt(event: MouseEvent) { return { x: event.clientX, y: event.clientY } }
function eventIdentifier(event: Event) {
  if (props.traceNavigation && !props.loading && event.target instanceof Element) return identifierAt(event.target)
}

function onIdentifierSelection(event: MouseEvent, line: LoggingLogLine) {
  if (event.button !== 0 || !props.traceNavigation || props.loading) return
  const selection = window.getSelection()
  if (!selection || selection.isCollapsed || selection.rangeCount !== 1) return
  const range = selection.getRangeAt(0)
  const message = event.currentTarget as HTMLElement
  if (!message.contains(range.startContainer) || !message.contains(range.endContainer)) return
  const value = selection.toString().trim().toLowerCase()
  for (const element of message.querySelectorAll<HTMLElement>('[data-log-id]')) {
    if (element.dataset.logId !== value || !range.intersectsNode(element)) continue
    const target = identifierAt(element)
    if (target) showIdentifierMenu(line, target, pointAt(event))
    break
  }
}
function onIdentifierClick(event: MouseEvent, line: LoggingLogLine) {
  if (window.getSelection()?.isCollapsed === false) return
  const target = eventIdentifier(event)
  if (target) showIdentifierMenu(line, target, pointAt(event))
}
function onIdentifierContextMenu(event: MouseEvent, line: LoggingLogLine) {
  const target = eventIdentifier(event)
  if (!target) { closeIdentifierMenu(); return }
  event.preventDefault()
  showIdentifierMenu(line, target, pointAt(event))
}
function onIdentifierKeydown(event: KeyboardEvent, line: LoggingLogLine) {
  if (!['Enter', ' ', 'ContextMenu'].includes(event.key) && !(event.shiftKey && event.key === 'F10')) return
  const target = eventIdentifier(event)
  if (!target) return
  event.preventDefault()
  event.stopPropagation()
  showIdentifierMenu(line, target)
}
watch(() => Boolean(identifierMenu.value), (open, _, onCleanup) => {
  if (!open) return
  const dismissOutside = (event: PointerEvent) => {
    if (event.target instanceof Node && !identifierMenuElement.value?.contains(event.target)) closeIdentifierMenu()
  }
  const dismissWithEscape = (event: KeyboardEvent) => {
    if (event.key !== 'Escape' || !identifierMenu.value) return
    const trigger = identifierMenu.value.trigger
    event.preventDefault()
    event.stopPropagation()
    closeIdentifierMenu()
    trigger?.focus({ preventScroll: true })
  }
  document.addEventListener('pointerdown', dismissOutside, true)
  document.addEventListener('keydown', dismissWithEscape, true)
  window.addEventListener('resize', closeIdentifierMenu)
  onCleanup(() => {
    document.removeEventListener('pointerdown', dismissOutside, true)
    document.removeEventListener('keydown', dismissWithEscape, true)
    window.removeEventListener('resize', closeIdentifierMenu)
  })
})
watch([fullscreen, () => props.loading, () => props.traceNavigation], closeIdentifierMenu)

function queryIdentifierLogs() {
  const menu = identifierMenu.value
  if (!menu) return
  closeIdentifierMenu()
  emit('query-identifier', menu.line, menu.identifier)
}
function openIdentifierTrace() {
  const menu = identifierMenu.value
  if (!menu?.trace) return
  closeIdentifierMenu()
  openTrace(menu.line, menu.trace)
}
async function copyIdentifier() {
  const menu = identifierMenu.value
  if (!menu) return
  closeIdentifierMenu()
  if (await copyLogText(menu.identifier.value)) ElMessage.success('ID 已复制')
  else ElMessage.warning('复制失败，请选中 ID 后复制')
}
function level(line: LoggingLogLine) {
  return normalizeLogLevel(line.level)
}
function timestamp(value: string) {
  return formatLogTimestamp(value, { timeZone: timezone.value, showMillis: showMillis.value })
}
function formatRowTimestamp(line: LoggingLogLine) {
  return formatLogTimestamp(line.timestamp, {
    timeZone: timezone.value,
    showMillis: showMillis.value,
    unixNano: line.unixNano,
  })
}
async function copyLine(value: string) {
  if (await copyLogText(value)) ElMessage.success('日志已复制')
  else ElMessage.warning('复制失败，请选中文本后复制')
}
function escape(event: KeyboardEvent) {
  if (event.key === 'Escape' && !event.defaultPrevented && !detailsVisible.value) {
    event.preventDefault()
    fullscreen.value = false
  }
}
watch(
  () => props.lines,
  (lines) => {
    if (!lines.length) clearSeverityNavigation()
    const retained = new Set(lines)
    expandedJson.value = new Set([...expandedJson.value].filter(line => retained.has(line)))
    expandedStacks.value = new Set([...expandedStacks.value].filter(line => retained.has(line)))
    if (selectedLine.value && !lines.includes(selectedLine.value)) {
      detailsVisible.value = false
      selectedLine.value = undefined
    }
    if (identifierMenu.value && !lines.includes(identifierMenu.value.line)) closeIdentifierMenu()
  },
  { deep: 1 },
)
watch(
  () => [props.lines, props.anchor],
  async () => {
    await nextTick()
    if (props.anchor && scrollArea.value) {
      const anchor = scrollArea.value.querySelector<HTMLElement>(
        '[data-anchor="true"]',
      )
      if (anchor)
        scrollArea.value.scrollTop +=
          anchor.getBoundingClientRect().top -
          scrollArea.value.getBoundingClientRect().top -
          scrollArea.value.clientHeight / 2 +
          anchor.clientHeight / 2
      return
    }
    if (props.live && autoScroll.value) {
      void scrollToBottom()
    }
  },
  { immediate: true },
)
onActivated(() => { viewerActive.value = true })
onDeactivated(() => { viewerActive.value = false; detailsVisible.value = false; closeIdentifierMenu(); restoreBackground?.() })
onBeforeUnmount(() => restoreBackground?.())
</script>

<style scoped>
.log-viewer {
  --log-border: #29313e;
  background: #141b26;
  border: 1px solid #242d3b;
  border-radius: 10px;
  overflow: hidden;
  color: #d8dee8;
  min-width: 0;
  box-shadow: 0 8px 24px #1118270a;
}
.viewer-toolbar {
  flex-shrink: 0;
  min-height: 50px;
  padding: 10px 16px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  border-bottom: 1px solid var(--log-border);
  background: #1a2230;
}
.executed-summary { padding: 8px 16px; border-bottom: 1px solid var(--log-border); color: #c0cad9; font-size: 12px; overflow-wrap: anywhere; max-height: 100px; overflow: auto; flex-shrink: 0; }
.viewer-title {
  display: flex;
  align-items: center;
  gap: 12px;
}
.viewer-title h2 {
  font-size: 14px;
  font-weight: 600;
  white-space: nowrap;
  margin: 0;
  color: #f1f4f9;
}
.terminal-symbol {
  font:
    20px ui-monospace,
    monospace;
  color: #e2bd65;
}
.line-count {
  font-size: 11px;
  color: #bac4d5;
  background: #2a3444;
  padding: 3px 7px;
  border-radius: 4px;
  white-space: nowrap;
}
.viewer-actions {
  display: flex;
  gap: 7px;
  align-items: center;
  flex-wrap: wrap;
}
.viewer-actions button,
.line-actions button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  min-height: 28px;
  background: transparent;
  border: 1px solid #3c4657;
  border-radius: 5px;
  padding: 4px 9px;
  color: #cbd4e3;
  font-size: 11px;
  cursor: pointer;
}
.viewer-actions button:hover,
.line-actions button:hover {
  background: #2d3748;
  color: white;
}
.viewer-actions button[aria-pressed='true'] {
  border-color: #60789e;
  background: #253247;
  color: #eef4fc;
}
.viewer-actions button:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}
.viewer-actions label {
  font-size: 11px;
  display: flex;
  gap: 5px;
  align-items: center;
  color: #cbd4e3;
}
.log-find {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  padding: 9px 16px;
  border-bottom: 1px solid var(--log-border);
  color: #bbc7d9;
  font-size: 11px;
}
.log-find-input {
  display: flex;
  align-items: center;
  gap: 7px;
  flex: 1 1 220px;
  max-width: 360px;
  padding: 0 9px;
  border: 1px solid #48566b;
  border-radius: 5px;
  background: #101722;
}
.log-find-input:focus-within { outline: 2px solid #a6c7ff; outline-offset: 1px; }
.log-find-input input {
  min-width: 0;
  width: 100%;
  min-height: 30px;
  padding: 4px 0;
  border: 0;
  outline: none;
  background: transparent;
  color: #eef3fb;
  font: inherit;
}
.log-find-input input::placeholder { color: #a3afc1; }
.log-find-case { display: flex; align-items: center; gap: 4px; white-space: nowrap; }
.log-find-modes {
  display: inline-flex;
  align-items: center;
  border: 1px solid #48566b;
  border-radius: 5px;
  background: #101722;
  padding: 2px;
  gap: 2px;
}
.log-find-modes button {
  min-height: 24px;
  border: 0;
  border-radius: 4px;
  padding: 2px 8px;
  background: transparent;
  color: #c2cee0;
  font-size: 11px;
  cursor: pointer;
  white-space: nowrap;
}
.log-find-modes button:hover {
  color: #ffffff;
  background: #1d293b;
}
.log-find-modes button.active {
  background: #304463;
  color: #f1f6fd;
  font-weight: 600;
}
.log-find-count { min-width: 90px; font-variant-numeric: tabular-nums; }
.log-find-count.is-error { color: #ffb4b8; }
.log-find-actions { display: flex; gap: 5px; }
.log-find-actions button, .live-reading button {
  min-height: 30px;
  border: 1px solid #48566b;
  border-radius: 5px;
  padding: 4px 9px;
  background: #253146;
  color: #dfe9f8;
  font-size: 11px;
  cursor: pointer;
}
.log-find-actions button:hover, .live-reading button:hover { background: #34465f; }
.log-find-actions button:disabled { opacity: .45; cursor: not-allowed; }
.log-find-actions button:focus-visible, .live-reading button:focus-visible, .log-scroll:focus-visible { outline: 2px solid #a6c7ff; outline-offset: -2px; }
.live-reading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  padding: 8px 16px;
  border-bottom: 1px solid #47596b;
  background: #202f43;
  color: #d7e5f6;
  font-size: 11px;
}
.log-entry.find-current { border-left-color: #96bfff; background: #253751; }
.log-entry.find-current .log-origin small { color: #b5c3d8; }
.log-message mark.local-match { background: #b9d5ff; color: #122037; }
.column-labels {
  display: grid;
  grid-template-columns: 115px 55px 175px 1fr;
  gap: 12px;
  padding: 8px 16px;
  background: #171f2c;
  color: #a3afc1;
  font-size: 10px;
  letter-spacing: 0.7px;
  border-bottom: 1px solid var(--log-border);
}
.show-millis .column-labels {
  grid-template-columns: 134px 55px 175px 1fr;
}
.log-scroll {
  height: clamp(330px, calc(100dvh - 430px), 720px);
  overflow: auto;
  scrollbar-color: #485569 #18202d;
}
.pagination-controls {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-wrap: wrap;
  gap: 10px;
  padding: 12px;
  border-top: 1px solid #354257;
  color: #d1daea;
}
.pagination-controls button {
  border: 1px solid #66758c;
  border-radius: 6px;
  padding: 7px 14px;
  background: #263348;
  color: #eef3fb;
  cursor: pointer;
}
.pagination-controls button:disabled { opacity: .55; cursor: not-allowed; }
.pagination-controls small { width: 100%; text-align: center; color: #a0adc0; }
.pagination-controls [role='alert'] { color: #ffabb0; }
.log-lines {
  padding: 0;
  margin: 0;
  list-style: none;
}
.log-entry {
  border-bottom: 1px solid #252e3c;
  border-left: 2px solid transparent;
}
.log-entry:hover {
  background: #1d2736;
}
.log-entry.level-error {
  border-left-color: #d8797d;
  background: #48273122;
}
.log-entry.severity-current { border-left-color: #ffb1b8; background: #3b2937; box-shadow: inset 0 0 0 1px #c8818a; }
.log-entry.level-warn.severity-current { border-left-color: #f3cd87; background: #3a3228; box-shadow: inset 0 0 0 1px #c9a565; }
.log-line {
  display: grid;
  grid-template-columns: 113px 55px 175px minmax(0, 1fr) 116px;
  gap: 12px;
  align-items: start;
  padding: 12px 14px;
  font:
    12px/1.75 ui-monospace,
    SFMono-Regular,
    Menlo,
    Consolas,
    monospace;
}
.show-millis .log-line {
  grid-template-columns: 132px 55px 175px minmax(0, 1fr) 116px;
}
.log-line time {
  color: #a0adc0;
  font-size: 11px;
}
.severity {
  width: fit-content;
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 10px;
  font-weight: 600;
  color: #b8c4d7;
  background: #2b374b;
}
.severity.error {
  color: #ffabb0;
  background: #4a2e3c;
}
.severity.warn {
  color: #f3cd87;
  background: #493e2c;
}
.severity.info {
  color: #89d5c3;
  background: #253e3e;
}
.severity.debug {
  color: #a9bdfa;
  background: #2d3650;
}
.log-origin {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.log-origin-head {
  display: flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
}
.log-origin-pod,
.log-origin small {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.log-origin-pod {
  color: #b6c4db;
  min-width: 0;
  flex: 1;
}
.origin-quick-actions {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  flex-shrink: 0;
  opacity: 0;
  transition: opacity 0.12s ease;
}
.log-entry:hover .origin-quick-actions,
.log-entry:focus-within .origin-quick-actions {
  opacity: 1;
}
.origin-filter-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 18px;
  min-height: 18px;
  padding: 0 4px;
  border: 1px solid #485b78;
  border-radius: 4px;
  background: #233044;
  color: #b5d4ff;
  font: inherit;
  font-size: 11px;
  font-weight: 700;
  line-height: 1;
  cursor: pointer;
}
.origin-filter-btn.exclude {
  color: #ffc2c6;
}
.origin-filter-btn:hover {
  background: #334663;
  color: #ffffff;
}
.log-origin small {
  font-size: 10px;
  color: #93a3ba;
}
.log-message {
  min-width: 0;
}
.log-message pre {
  margin: 0;
  font: inherit;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  color: #dee5ef !important;
  background: transparent !important;
  border: 0;
  padding: 0;
}
.nowrap .log-message pre {
  white-space: pre;
  overflow: auto;
}
.log-message mark {
  color: #ffe1a0;
  background: #675125;
  border-radius: 2px;
}
.smart-json-strip {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px 7px;
  margin-bottom: 4px;
  font-family: system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
  font-size: 11px;
  line-height: 1.4;
}
.smart-badge {
  display: inline-flex;
  align-items: center;
  padding: 1px 6px;
  border-radius: 4px;
  font-family: ui-monospace, SFMono-Regular, Consolas, monospace;
  font-size: 10.5px;
  font-weight: 600;
  white-space: nowrap;
}
.smart-badge.tone-method { background: #1f334d; color: #b8daff; border: 1px solid #385880; }
.smart-badge.tone-ok { background: #1a3832; color: #9ce6cf; border: 1px solid #2f6357; }
.smart-badge.tone-warn { background: #3d311b; color: #f8d694; border: 1px solid #6b542b; }
.smart-badge.tone-err { background: #47232c; color: #ffc0c5; border: 1px solid #783b4a; }
.smart-badge.tone-slow { background: #422c1b; color: #ffd09e; border: 1px solid #734d2e; }
.smart-badge.tone-latency { background: #232f42; color: #c8d6eb; border: 1px solid #3e516e; }
.smart-badge.tone-meta { background: #252f3f; color: #cbd7ea; border: 1px solid #3d4d66; }
.smart-headline {
  color: #eef3fb;
  font-weight: 500;
  min-width: 0;
  overflow-wrap: anywhere;
}
.tok-exception { color: #ffb8be; font-weight: 600; }
.tok-httpErr { color: #ffd19a; font-weight: 600; }
.tok-latencySlow { color: #ffd59e; text-decoration: underline dotted #e5a95c; }
.tok-latency { color: #9fe3d0; }
.stack-fold-toggle {
  display: inline-flex;
  align-items: center;
  margin-top: 5px;
  margin-right: 10px;
  min-height: 22px;
  padding: 2px 8px;
  border: 1px solid #445670;
  border-radius: 4px;
  background: #1d2838;
  color: #b4d2ff;
  font-size: 11px;
  cursor: pointer;
}
.stack-fold-toggle:hover {
  background: #2a3a52;
  color: #ffffff;
}
.reset-local-filter-btn {
  margin-top: 10px;
  min-height: 32px;
  padding: 5px 12px;
  border: 1px solid #526684;
  border-radius: 6px;
  background: #253348;
  color: #eaf1fc;
  font-size: 12px;
  cursor: pointer;
}
.reset-local-filter-btn:hover {
  background: #334663;
}
.log-id:hover,
.log-id:focus-visible {
  cursor: context-menu;
  text-decoration: underline;
  text-decoration-color: #8bbaf1;
  text-underline-offset: 3px;
}
.log-id-actions {
  position: fixed;
  z-index: 2200;
  display: grid;
  gap: 2px;
  min-width: 150px;
  max-width: calc(100vw - 12px);
  padding: 4px;
  background: #1e2938;
  border: 1px solid #40506a;
  border-radius: 6px;
  box-shadow: 0 8px 24px #080d17a0;
}
.log-viewer .log-id-actions button {
  justify-content: flex-start;
  min-height: 28px;
  padding: 4px 10px;
  border: 0;
  background: transparent;
  color: #e1e9f5;
  text-align: left;
}
.log-viewer .log-id-actions button:hover,
.log-viewer .log-id-actions button:focus-visible {
  background: #30425c;
}
.line-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  justify-content: end;
}
.line-actions button {
  font-size: 10px;
  padding: 3px 5px;
  min-height: 26px;
}
.log-message details {
  margin-top: 6px;
}
.log-message summary {
  color: #a8bddd;
  cursor: pointer;
  font-size: 10px;
}
.log-message .json-content {
  margin-top: 6px;
  border-radius: 4px;
  color: #9ed6c7 !important;
  background: #101722 !important;
  padding: 12px;
}
footer {
  display: flex;
  gap: 18px;
  align-items: center;
  flex-wrap: wrap;
  padding: 10px 16px;
  border-top: 1px solid var(--log-border);
  font-size: 10px;
  color: #a1aec2;
  background: #1a2230;
}
footer > span {
  display: flex;
  gap: 7px;
  align-items: center;
}
.timezone {
  margin-left: auto;
}
.green-dot,
.muted-dot,
.live-indicator i {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  display: inline-block;
  background: #65c5a9;
}
.muted-dot {
  background: #8a99af;
}
.live-indicator {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 10px;
  color: #8ce0c1;
  white-space: nowrap;
}
.viewer-empty {
  height: 100%;
  min-height: 230px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  text-align: center;
  padding: 24px;
  box-sizing: border-box;
}
.empty-symbol {
  width: 56px;
  height: 56px;
  display: grid;
  place-items: center;
  border: 1px solid #364254;
  border-radius: 13px;
  color: #d7b261;
  font:
    26px ui-monospace,
    monospace;
  margin-bottom: 20px;
  background: #1d2837;
}
.viewer-empty strong {
  color: #d6dfed;
  font-size: 14px;
  font-weight: 500;
}
.viewer-empty p {
  color: #94a3b8;
  font-size: 12px;
  line-height: 1.8;
}
.viewer-notice {
  display: grid;
  gap: 5px;
  padding: 8px 16px;
  background: #3d3527;
  color: #edd2a2;
  font-size: 12px;
}
.truncated {
  color: #edd2a2;
}
.fullscreen {
  position: fixed;
  inset: 16px;
  z-index: 2100;
  display: flex;
  flex-direction: column;
  box-shadow: 0 0 0 25px #0e142bcc;
}
.fullscreen .log-scroll {
  flex: 1;
  height: auto;
}
.compact .log-scroll {
  height: min(52vh, 520px);
}
:focus-visible {
  outline: 2px solid #dfbd75;
  outline-offset: 2px;
}
.result-summary {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 18px;
  padding: 8px 16px;
  border-bottom: 1px solid var(--log-border);
  color: #a9b6c9;
  background: #192230;
  font-size: 11px;
}
.result-summary strong {
  font-weight: 600;
  color: #e2e9f1;
}
.result-range {
  margin-left: auto;
  font-variant-numeric: tabular-nums;
}
.loading-label {
  color: #c8d4e5;
  font-size: 11px;
}
.dense .log-line {
  padding-top: 7px;
  padding-bottom: 7px;
}
.log-entry.anchor-line {
  background: #443d2b;
  border-left-color: #e0bf72;
  box-shadow: inset 0 0 0 1px #c7a95866;
}
.log-entry.anchor-line .log-origin small {
  color: #b5c1d3;
}
.viewer-notice > span {
  display: flex;
  align-items: baseline;
  gap: 7px;
  line-height: 1.5;
}
.viewer-notice .el-icon {
  flex-shrink: 0;
}
.viewer-title {
  flex-wrap: wrap;
  gap: 9px;
}
.viewer-actions {
  justify-content: flex-end;
}
.viewer-actions button,
.line-actions button {
  white-space: nowrap;
}
.is-loading .log-lines {
  opacity: 0.6;
}
@media (max-width: 1100px) {
  .log-line {
    grid-template-columns: 115px 50px minmax(0, 1fr) 116px;
    gap: 8px;
  }
  .show-millis .log-line {
    grid-template-columns: 132px 50px minmax(0, 1fr) 116px;
  }
  .log-origin {
    display: flex;
    grid-column: 1 / -1;
    grid-row: 2;
    flex-direction: row;
    gap: 8px;
  }
  .log-message {
    grid-column: 3;
    grid-row: 1;
  }
  .line-actions {
    grid-column: 4;
    grid-row: 1;
  }
  .column-labels {
    grid-template-columns: 115px 50px 1fr;
    gap: 8px;
  }
  .column-labels span:nth-child(3) {
    display: none;
  }
}
@media (max-width: 600px) {
  .show-millis .log-line {
    grid-template-columns: 1fr auto;
  }
  .viewer-toolbar {
    align-items: start;
    flex-direction: column;
    padding: 12px;
  }
  .viewer-actions {
    gap: 6px;
    justify-content: flex-start;
  }
  .result-summary {
    padding: 8px 12px;
    gap: 8px 12px;
  }
  .result-range {
    margin-left: 0;
    flex-basis: 100%;
  }
  .column-labels {
    display: none;
  }
  .log-line {
    grid-template-columns: 1fr auto;
    padding: 12px;
    gap: 6px;
  }
  .log-message {
    grid-column: 1/-1;
    grid-row: 3;
  }
  .line-actions {
    grid-column: 1/-1;
    grid-row: 4;
    flex-wrap: nowrap;
    justify-content: start;
  }
  .log-scroll {
    height: 390px;
  }
  .fullscreen {
    inset: 0;
    border-radius: 0;
  }
  .timezone {
    margin-left: 0;
  }
  footer {
    padding: 10px 12px;
    gap: 10px;
  }
}
</style>
