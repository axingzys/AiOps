<template>
  <section v-if="summary || loadError" class="upgrade-task-panel" aria-label="安全升级任务摘要">
    <div class="task-topline">
      <div class="task-identity">
        <h3>安全升级任务</h3>
        <div v-if="summary" class="task-meta task-reference">
          <span class="task-id">#{{ summary.id }}</span>
          <span aria-hidden="true">·</span>
          <span>目标 {{ summary.currentVersion }}</span>
        </div>
      </div>
      <div v-if="summary && summaryOverview" class="task-outcome">
        <p class="task-result">
          <template v-if="summaryOverview.kind === 'success'">
            <el-icon class="success-icon" aria-hidden="true"><CircleCheck /></el-icon>
            <span><strong>{{ summaryOverview.count }} / {{ summary.total }}</strong> 台升级成功</span>
          </template>
          <template v-else-if="summaryOverview.kind === 'skipped'">
            <span>{{ summaryOverview.label }}</span>
            <span class="result-skipped">跳过 <strong>{{ summaryOverview.count }}</strong> 台</span>
          </template>
          <span v-else-if="summaryOverview.kind === 'empty'">{{ summaryOverview.label }}</span>
          <span v-else>{{ summaryOverview.resultLabel }} <strong>{{ summaryOverview.count }} / {{ summary.total }}</strong> 台</span>
        </p>
        <div v-if="summaryOverview.kind === 'active' || summaryOverview.kind === 'finished' || loadError" class="task-meta task-caption">
          <span v-if="summaryOverview.kind === 'active'" class="result-active">{{ summaryOverview.label }}</span>
          <span v-if="summary.failed" class="result-failed">失败 {{ summary.failed }}</span>
          <span v-if="summary.skipped && summaryOverview.kind !== 'skipped'" class="result-skipped">跳过 {{ summary.skipped }}</span>
          <span v-if="loadError">显示上次获取的进度</span>
          <span v-else-if="updatedAt && summaryOverview.kind === 'active'">更新于 {{ upgradeDateTime(updatedAt) }}</span>
        </div>
        <div v-if="summaryOverview.kind === 'active'" class="task-progress" role="progressbar" aria-label="任务处理进度"
          :aria-valuenow="upgradePercentage(summary)" :aria-valuemin="0" :aria-valuemax="100"
          :aria-valuetext="`已处理 ${processedUpgrades(summary)} / ${summary.total} 台，${upgradeResultText(summary)}`">
          <span v-for="state in terminalStates" :key="state" :class="state" :style="{ width: `${summary.total ? summary[state] / summary.total * 100 : 0}%` }" />
        </div>
      </div>
      <div class="task-actions">
        <el-button v-if="batches.length" link type="primary" @click="openHistory">任务历史</el-button>
        <el-button :loading="loading" :icon="Refresh" aria-label="刷新任务" title="刷新任务" @click="emit('refresh')" />
        <el-button v-if="summary" type="primary" plain @click="openDetails(summary.id)">
          {{ summary.failed || summary.skipped ? '查看异常' : '查看详情' }}
        </el-button>
      </div>
    </div>
    <el-alert v-if="loadError" class="task-load-error" :title="loadError" type="warning" :closable="false" show-icon />
  </section>

  <el-drawer v-model="drawerVisible" title="安全升级任务" size="min(920px, 100vw)" append-to-body class="agent-upgrade-drawer">
    <div class="upgrade-drawer-content">
      <div v-if="summary && isUpgradeActive(summary) && (view === 'history' || selectedId !== summary.id)" class="active-task-notice">
        <span>任务 #{{ summary.id }} 正在后台执行</span>
        <el-button link type="primary" @click="openDetails(summary.id, view === 'history' || fromHistory)">查看当前任务</el-button>
      </div>

      <section v-show="view === 'history'" class="task-view" aria-label="升级任务历史">
        <div class="detail-toolbar">
          <h3 ref="historyHeading" tabindex="-1">任务历史</h3>
          <el-button :loading="loading" :icon="Refresh" aria-label="刷新任务" title="刷新任务" @click="emit('refresh')" />
        </div>
        <el-alert v-if="loadError" :title="loadError" type="warning" :closable="false" show-icon />
        <div class="task-search">
          <el-input v-model="historyQuery" :prefix-icon="Search" aria-label="搜索任务编号或目标版本" placeholder="任务编号 / 目标版本" clearable />
          <el-select v-model="historyType" aria-label="任务结果">
            <el-option label="全部结果" value="all" />
            <el-option label="待完成" value="active" />
            <el-option label="全部成功" value="success" />
            <el-option label="有失败" value="failed" />
            <el-option label="有跳过" value="skipped" />
          </el-select>
        </div>
        <div v-if="historyRows.length" ref="historyScroll" class="upgrade-table-scroll" tabindex="0" role="region" aria-label="安全升级任务列表">
          <table class="upgrade-table history-table" role="table" aria-label="安全升级任务">
            <thead role="rowgroup">
              <tr role="row">
                <th scope="col" role="columnheader" class="history-id">任务编号</th>
                <th scope="col" role="columnheader" class="history-date">创建时间</th>
                <th scope="col" role="columnheader" class="history-version">目标版本</th>
                <th scope="col" role="columnheader" class="history-results">状态与结果</th>
                <th scope="col" role="columnheader" class="history-action">操作</th>
              </tr>
            </thead>
            <tbody role="rowgroup">
              <tr v-for="{ task, overview } in historyRows" :key="task.id" class="history-row" role="row">
                <th scope="row" role="rowheader" class="history-id">#{{ task.id }}</th>
                <td role="cell" class="history-date">{{ upgradeDateTime(task.createdAt) }}</td>
                <td role="cell" class="history-version">{{ task.currentVersion }}</td>
                <td role="cell" class="history-results">
                  <div class="history-outcome">
                    <span class="history-state" :class="{ 'result-success': overview.kind === 'success', 'result-active': overview.kind === 'active' }">
                      <el-icon v-if="overview.kind === 'success'" aria-hidden="true"><CircleCheck /></el-icon>
                      {{ overview.label }}
                    </span>
                    <div v-if="overview.kind !== 'empty'" class="history-counts">
                      <span v-if="overview.kind === 'success'">{{ overview.count }} 台</span>
                      <span v-else-if="overview.kind === 'skipped'" class="result-skipped">跳过 {{ overview.count }} 台</span>
                      <span v-else>{{ overview.resultLabel }} {{ overview.count }}/{{ task.total }}<template v-if="overview.kind === 'active'"> 台</template></span>
                      <span v-if="task.failed" class="result-failed">失败 {{ task.failed }}</span>
                      <span v-if="task.skipped && overview.kind !== 'skipped'" class="result-skipped">跳过 {{ task.skipped }}</span>
                    </div>
                  </div>
                </td>
                <td role="cell" class="history-action">
                  <el-button link type="primary" :data-task-id="task.id" :aria-label="`查看任务 #${task.id}`" @click="openDetails(task.id, true)">
                    查看详情
                  </el-button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-else class="task-empty">
          {{ batches.length ? '没有符合条件的任务' : '暂无历史任务' }}
          <el-button v-if="batches.length" link type="primary" @click="historyQuery = ''; historyType = 'all'">清除筛选</el-button>
        </div>
      </section>

      <section v-if="view === 'details'" class="task-view" aria-label="升级主机明细">
        <el-button v-if="fromHistory" class="history-back" link type="primary" :icon="ArrowLeft" @click="openHistory">返回任务历史</el-button>
        <div class="detail-toolbar">
          <div class="task-heading">
            <h3 ref="detailHeading" tabindex="-1">{{ selectedId ? `任务 #${selectedId}` : '任务详情' }}</h3>
            <el-tag v-if="selectedBatch" :type="upgradeBatchState(selectedBatch).type" size="small">{{ upgradeBatchState(selectedBatch).label }}</el-tag>
          </div>
          <div class="task-actions">
            <el-button v-if="!fromHistory && batches.length" link type="primary" @click="openHistory">任务历史</el-button>
            <el-button :loading="detailLoading" :disabled="!selectedId" :icon="Refresh" aria-label="刷新详情" title="刷新详情"
              @click="selectedId && emit('select', selectedId)" />
          </div>
        </div>
        <el-alert v-if="detailError" :title="detailError" type="warning" :closable="false" show-icon />
        <el-skeleton v-if="detailLoading && !selectedBatch" :rows="4" animated />
        <template v-else-if="selectedBatch">
          <div class="detail-meta task-meta">
            <span>目标 {{ selectedBatch.currentVersion }}</span>
            <span>创建于 {{ upgradeDateTime(selectedBatch.createdAt) }}</span>
            <span v-if="detailUpdatedAt">{{ detailError ? '上次成功获取于' : '更新于' }} {{ upgradeDateTime(detailUpdatedAt) }}</span>
          </div>
          <p class="task-result detail-result">
            <strong>已处理 {{ processedUpgrades(selectedBatch) }} / {{ selectedBatch.total }} 台</strong>
            <span class="task-counts">{{ upgradeResultText(selectedBatch) }}</span>
          </p>
          <div class="task-search">
            <el-input v-model="hostQuery" :prefix-icon="Search" aria-label="搜索主机名或主机 ID" placeholder="主机名 / 主机 ID" clearable />
          </div>
          <div class="host-filters" role="group" aria-label="按主机执行状态筛选">
            <button v-for="option in filterOptions" :key="option.value" type="button" :aria-pressed="filter === option.value"
              :class="{ 'filter-failed': option.value === 'failed' && option.count, 'filter-skipped': option.value === 'skipped' && option.count }"
              @click="filter = option.value">
              {{ option.label }} <span>{{ option.count }}</span>
            </button>
          </div>
          <div v-if="visibleItems.length" ref="hostScroll" class="upgrade-table-scroll" tabindex="0" role="region" aria-label="主机执行结果">
            <table class="upgrade-table upgrade-host-list" role="table" aria-label="主机明细">
              <thead role="rowgroup">
                <tr role="row">
                  <th scope="col" role="columnheader" class="host-name">主机</th>
                  <th scope="col" role="columnheader" class="host-status">结果</th>
                  <th scope="col" role="columnheader" class="host-stage">执行阶段</th>
                  <th scope="col" role="columnheader">说明</th>
                </tr>
              </thead>
              <tbody role="rowgroup">
                <template v-for="item in visibleItems" :key="item.id">
                  <tr class="upgrade-host-row" role="row">
                    <th scope="row" role="rowheader" class="host-name">{{ item.hostName || `主机 #${item.hostId}` }}</th>
                    <td role="cell" class="host-status">
                      <el-tag :type="upgradeItemStates[item.status]?.type || 'info'" size="small">{{ upgradeItemStates[item.status]?.label || item.status }}</el-tag>
                    </td>
                    <td role="cell" class="host-stage">{{ upgradeStageText(item.stage) }}</td>
                    <td role="cell" class="host-note">
                      <span class="host-note-text">{{ upgradeMessageSummary(item) }}</span>
                      <el-button v-if="item.message && (item.status === 'failed' || item.status === 'skipped')" link type="primary"
                        :aria-expanded="expandedMessages.has(item.id)" :aria-controls="expandedMessages.has(item.id) ? `upgrade-error-${item.id}` : undefined"
                        @click="toggleMessage(item.id)">
                        {{ expandedMessages.has(item.id) ? '收起原文' : '查看原文' }}
                      </el-button>
                    </td>
                  </tr>
                  <tr v-if="expandedMessages.has(item.id)" :id="`upgrade-error-${item.id}`" class="error-row" role="row">
                    <td colspan="4" role="cell">
                      <div class="error-content">
                        <div class="detail-toolbar">
                          <strong>原始说明</strong>
                          <el-button link type="primary" :icon="CopyDocument" @click="copyMessage(item.message, $event)">复制原文</el-button>
                        </div>
                        <pre>{{ item.message }}</pre>
                      </div>
                    </td>
                  </tr>
                </template>
              </tbody>
            </table>
          </div>
          <div v-else class="task-empty">
            {{ filter === 'all' && !hostQuery.trim() ? '暂无主机明细' : '没有符合条件的主机' }}
            <el-button v-if="filter !== 'all' || hostQuery.trim()" link type="primary" @click="hostQuery = ''; filter = 'all'">清除筛选</el-button>
          </div>
        </template>
        <div v-else-if="!detailError" class="task-empty">请选择一个任务查看主机明细</div>
      </section>
    </div>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { ArrowLeft, CircleCheck, CopyDocument, Refresh, Search } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import type { AgentUpgradeBatch } from '@/api/agent'
import {
  defaultUpgradeFilter, filterUpgradeItems, isUpgradeActive, processedUpgrades, upgradeBatchOverview, upgradeBatchState,
  upgradeDateTime, upgradeItemStates, upgradeMessageSummary, upgradePercentage, upgradeResultText, upgradeStageText,
  type UpgradeFilter,
} from '../agentUpgradePresentation'

const props = defineProps<{
  batches: AgentUpgradeBatch[]
  summary: AgentUpgradeBatch | null
  batch: AgentUpgradeBatch | null
  selectedId?: number
  loading: boolean
  detailLoading: boolean
  loadError: string
  detailError: string
  updatedAt: string
  detailUpdatedAt: string
}>()
const emit = defineEmits<{ select: [id: number]; refresh: [] }>()
const drawerVisible = ref(false)
const view = ref<'details' | 'history'>('details')
const fromHistory = ref(false)
const historyHeading = ref<HTMLElement>()
const detailHeading = ref<HTMLElement>()
const historyScroll = ref<HTMLElement>()
const hostScroll = ref<HTMLElement>()
const historyQuery = ref('')
const historyType = ref('all')
const hostQuery = ref('')
const filter = ref<UpgradeFilter>('all')
const expandedMessages = ref(new Set<number>())
let historyPosition = 0
let historySelection: number | undefined

const terminalStates = ['success', 'failed', 'skipped'] as const
const summaryOverview = computed(() => props.summary && upgradeBatchOverview(props.summary))
const selectedBatch = computed(() => props.batch?.id === props.selectedId ? props.batch : null)
const visibleItems = computed(() => {
  const keyword = hostQuery.value.trim().toLowerCase().replace(/^#/, '')
  const items = filterUpgradeItems(selectedBatch.value?.items || [], filter.value)
  return items.filter(item => !keyword || String(item.hostId).includes(keyword) || item.hostName?.toLowerCase().includes(keyword))
})
const filterOptions = computed(() => {
  const batch = selectedBatch.value
  return [
    { value: 'all' as const, label: '全部', count: batch?.total || 0 },
    { value: 'active' as const, label: '待完成', count: (batch?.pending || 0) + (batch?.running || 0) },
    { value: 'attention' as const, label: '异常', count: (batch?.failed || 0) + (batch?.skipped || 0) },
    { value: 'failed' as const, label: '失败', count: batch?.failed || 0 },
    { value: 'skipped' as const, label: '跳过', count: batch?.skipped || 0 },
    { value: 'success' as const, label: '成功', count: batch?.success || 0 },
  ]
})
const historyRows = computed(() => {
  const keyword = historyQuery.value.trim().toLowerCase().replace(/^#/, '')
  return props.batches.filter(task => {
    if (keyword && !String(task.id).includes(keyword) && !task.currentVersion.toLowerCase().includes(keyword)) return false
    switch (historyType.value) {
      case 'active': return isUpgradeActive(task)
      case 'success': return upgradeBatchState(task).type === 'success'
      case 'failed': return task.failed > 0
      case 'skipped': return task.skipped > 0
      default: return true
    }
  }).map(task => ({ task, overview: upgradeBatchOverview(task) }))
})

watch([historyQuery, historyType], () => {
  historyPosition = 0
  if (historyScroll.value) historyScroll.value.scrollTop = 0
})
watch([hostQuery, filter], () => {
  if (hostScroll.value) hostScroll.value.scrollTop = 0
})

function openDetails(id: number, backToHistory = false) {
  const wasOpen = drawerVisible.value
  if (wasOpen && view.value === 'history') {
    historyPosition = historyScroll.value?.scrollTop ?? 0
    historySelection = id
  }
  const task = props.batches.find(batch => batch.id === id) ?? (props.batch?.id === id ? props.batch : null)
  filter.value = defaultUpgradeFilter(task)
  hostQuery.value = ''
  expandedMessages.value.clear()
  if (hostScroll.value) hostScroll.value.scrollTop = 0
  fromHistory.value = backToHistory
  view.value = 'details'
  drawerVisible.value = true
  emit('select', id)
  if (wasOpen) void nextTick(() => detailHeading.value?.focus({ preventScroll: true }))
}

async function openHistory() {
  const wasOpen = drawerVisible.value
  const returning = wasOpen && fromHistory.value
  view.value = 'history'
  drawerVisible.value = true
  await nextTick()
  if (historyScroll.value) historyScroll.value.scrollTop = historyPosition
  if (!wasOpen) return
  const previousTask = returning ? historyScroll.value?.querySelector<HTMLElement>(`[data-task-id="${historySelection}"]`) : null
  const focusTarget = previousTask || historyHeading.value
  focusTarget?.focus({ preventScroll: true })
}

function toggleMessage(id: number) {
  if (expandedMessages.value.has(id)) expandedMessages.value.delete(id)
  else expandedMessages.value.add(id)
}

async function copyMessage(message: string, event: MouseEvent) {
  const button = event.currentTarget as HTMLElement
  if (window.isSecureContext && navigator.clipboard) {
    const copied = await navigator.clipboard.writeText(message).then(() => true, () => false)
    if (copied) {
      ElMessage.success('已复制原文')
      return
    }
  }
  const input = document.createElement('textarea')
  input.value = message
  input.readOnly = true
  input.style.cssText = 'position: fixed; inset: 0 auto auto 0; opacity: 0; pointer-events: none;'
  button.parentElement?.append(input)
  try {
    input.select()
    if (!document.execCommand('copy')) throw new Error('copy failed')
    ElMessage.success('已复制原文')
  } catch {
    ElMessage.error('复制失败，请选中原文后手动复制')
  } finally {
    input.remove()
    button.focus({ preventScroll: true })
  }
}

defineExpose({ openDetails })
</script>

<style scoped>
.upgrade-task-panel, .upgrade-drawer-content {
  --upgrade-action-color: color-mix(in srgb, var(--el-color-primary) 55%, var(--el-text-color-primary));
  --upgrade-success-text: color-mix(in srgb, var(--el-color-success-dark-2) 72%, var(--el-text-color-primary));
  --upgrade-failed-text: color-mix(in srgb, var(--el-color-danger-dark-2) 75%, var(--el-text-color-primary));
  --upgrade-skipped-text: color-mix(in srgb, var(--el-color-warning-dark-2) 62%, var(--el-text-color-primary));
  color: var(--el-text-color-primary);
  font-size: 14px;
}
.upgrade-task-panel {
  container-type: inline-size;
  margin: 18px 0;
  padding: 14px 18px;
  border: 1px solid var(--el-border-color-light);
  border-radius: 10px;
  background: var(--el-bg-color);
}
.task-topline { display: flex; align-items: center; gap: 12px 22px; }
.task-identity, .task-outcome { min-width: 0; }
.task-identity h3 { font-size: 16px; }
.task-reference { margin-top: 5px; overflow-wrap: anywhere; }
.task-reference > span + span { margin-inline-start: 6px; }
.task-outcome { border-inline-start: 1px solid var(--el-border-color-light); padding-inline-start: 20px; }
.task-topline > .task-actions { flex-shrink: 0; margin-inline-start: auto; }
.task-outcome .task-result strong { font-size: 18px; font-weight: 700; }
.task-caption { display: flex; flex-wrap: wrap; gap: 3px 9px; margin-top: 2px; }
.task-caption > span { white-space: nowrap; }
.detail-toolbar, .active-task-notice {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px 16px;
  flex-wrap: wrap;
}
.task-heading, .task-actions, .task-result, .detail-meta, .task-search {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 10px;
  min-width: 0;
}
.task-actions { flex-wrap: nowrap; }
.task-actions :deep(.el-button + .el-button) { margin-left: 0; }
h3 { margin: 0; font-size: 15px; font-weight: 650; }
.task-id, .history-id { font-weight: 600; font-variant-numeric: tabular-nums; }
.task-meta, .history-date, .host-stage { color: var(--el-text-color-regular); font-size: 13px; }
.task-meta, .task-result, .history-outcome, .history-date { font-variant-numeric: tabular-nums; }
.task-result { margin: 0; line-height: 1.5; }
.task-result strong { font-weight: 650; }
.task-counts { color: var(--el-text-color-regular); }
.success-icon, .result-success { color: var(--upgrade-success-text); }
.result-active { color: var(--upgrade-action-color); }
.result-failed { color: var(--upgrade-failed-text); font-weight: 600; }
.result-skipped { color: var(--upgrade-skipped-text); font-weight: 600; }
.task-progress { display: flex; height: 5px; max-width: 240px; margin-top: 7px; overflow: hidden; border-radius: 3px; background: var(--el-fill-color); }
.task-progress .success { background: var(--el-color-success-dark-2); }
.task-progress .failed { background: var(--el-color-danger-dark-2); }
.task-progress .skipped { background: var(--el-color-warning-dark-2); }
.task-load-error { margin-top: 10px; }

:global(.agent-upgrade-drawer .el-drawer__header) { margin-bottom: 0; padding: 16px 20px; border-bottom: 1px solid var(--el-border-color-lighter); }
:global(.agent-upgrade-drawer .el-drawer__title) { color: var(--el-text-color-primary); font-size: 15px; font-weight: 600; }
:global(.agent-upgrade-drawer .el-drawer__body) { display: flex; min-height: 0; padding: 14px 20px 16px; }
.upgrade-drawer-content, .task-view { display: flex; flex: 1; flex-direction: column; min-width: 0; min-height: 0; gap: 10px; }
.task-view > :not(.upgrade-table-scroll) { flex-shrink: 0; }
.active-task-notice {
  padding: 7px 10px;
  background: var(--el-color-primary-light-9);
  border-radius: 6px;
  font-size: 13px;
}
.detail-toolbar h3 { font-size: 17px; }
.history-back { align-self: flex-start; }
.detail-meta { gap: 3px 14px; }
.detail-result { padding: 7px 10px; border-radius: 6px; background: var(--el-fill-color-light); }
.task-search :deep(.el-input) { width: 240px; max-width: 100%; }
.task-search :deep(.el-select) { width: 128px; }

.host-filters { display: flex; gap: 6px; flex-wrap: wrap; }
.host-filters button {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 9px;
  min-height: 32px;
  border: 1px solid var(--el-border-color-light);
  border-radius: 5px;
  color: var(--el-text-color-regular);
  background: var(--el-bg-color);
  font: inherit;
  font-size: 13px;
  cursor: pointer;
}
.host-filters button span { font-variant-numeric: tabular-nums; font-weight: 600; }
.host-filters button:hover { background: var(--el-fill-color-light); }
.host-filters button[aria-pressed='true'] {
  color: var(--el-text-color-primary);
  border-color: var(--upgrade-action-color);
  background: var(--el-color-primary-light-9);
}
.filter-failed span { color: var(--upgrade-failed-text); }
.filter-skipped span { color: var(--upgrade-skipped-text); }

.upgrade-table-scroll {
  min-height: 0;
  overflow: auto;
  border: 1px solid var(--el-border-color-light);
  border-radius: 7px;
}
.upgrade-table { width: 100%; table-layout: fixed; border-spacing: 0; text-align: left; }
.upgrade-table thead { position: sticky; top: 0; z-index: 1; background: var(--el-fill-color-light); }
.upgrade-table thead th { color: var(--el-text-color-regular); font-size: 13px; }
.upgrade-table th, .upgrade-table td { padding: 10px 12px; overflow-wrap: anywhere; vertical-align: top; }
.upgrade-table tr > * { border-bottom: 1px solid var(--el-border-color-lighter); }
.upgrade-table tbody tr:last-child > * { border-bottom: 0; }
.upgrade-table tbody th { font-weight: 600; }
.history-table thead .history-id { width: 12%; }
.history-table thead .history-date { width: 20%; }
.history-table thead .history-version { width: 18%; }
.history-table thead .history-action { width: 13%; }
.history-row > * { vertical-align: middle; }
.history-action { text-align: right; }
.history-action :deep(.el-button), .host-note :deep(.el-button) { height: auto; line-height: 1.5; }
.history-outcome { display: grid; grid-template-columns: 78px minmax(0, 1fr); align-items: baseline; gap: 8px; font-size: 13px; line-height: 1.5; }
.history-state { display: inline-flex; align-items: center; gap: 4px; font-weight: 600; white-space: nowrap; }
.history-counts { display: flex; flex-wrap: wrap; gap: 2px 10px; }
.history-counts > span { white-space: nowrap; }
.upgrade-host-list thead .host-name { width: 25%; }
.upgrade-host-list thead .host-status { width: 13%; }
.upgrade-host-list thead .host-stage { width: 17%; }
.host-note { color: var(--el-text-color-regular); line-height: 1.45; }
.host-note-text { display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.host-note :deep(.el-button) { margin-top: 3px; font-size: 13px; }
.error-content { background: var(--el-fill-color-light); padding: 9px 11px; border-radius: 5px; }
.error-content strong { font-size: 13px; font-weight: 600; }
.error-content pre { margin: 4px 0 0; font-size: 12px; line-height: 1.6; white-space: pre-wrap; overflow-wrap: anywhere; user-select: text; }
.task-empty { padding: 28px 12px; text-align: center; color: var(--el-text-color-regular); }

.host-filters button:focus-visible, .upgrade-table-scroll:focus-visible { outline: 2px solid var(--upgrade-action-color); outline-offset: -2px; }
.upgrade-drawer-content :deep(.el-tag),
.upgrade-task-panel :deep(.el-alert__title), .upgrade-drawer-content :deep(.el-alert__title) { color: var(--el-text-color-primary); }
.upgrade-task-panel :deep(.el-button), .upgrade-drawer-content :deep(.el-button) {
  --el-button-hover-text-color: var(--upgrade-action-color);
  --el-button-active-text-color: var(--upgrade-action-color);
}
.upgrade-task-panel :deep(.el-button--primary), .upgrade-drawer-content :deep(.el-button--primary) { --el-button-text-color: var(--upgrade-action-color); }
.upgrade-task-panel :deep(.el-button.is-link:hover), .upgrade-drawer-content :deep(.el-button.is-link:hover) {
  color: var(--upgrade-action-color);
  text-decoration: underline;
}
.upgrade-task-panel :deep(.el-button:focus-visible), .upgrade-drawer-content :deep(.el-button:focus-visible) { outline-color: var(--upgrade-action-color); }
.task-actions :deep(.el-button--primary.is-plain) {
  --el-button-border-color: var(--upgrade-action-color);
  --el-button-hover-border-color: var(--upgrade-action-color);
  --el-button-active-border-color: var(--upgrade-action-color);
  --el-button-hover-bg-color: var(--el-color-primary-light-9);
  --el-button-active-bg-color: var(--el-color-primary-light-9);
}

@container (max-width: 620px) {
  .task-topline { flex-wrap: wrap; }
  .task-outcome { flex-basis: 100%; padding-inline-start: 0; border-inline-start: 0; }
  .task-topline > .task-actions { margin-inline-start: 0; }
}

@media (max-width: 680px) {
  .upgrade-task-panel { padding: 12px; }
  :global(.agent-upgrade-drawer .el-drawer__header) { padding: 12px 14px; }
  :global(.agent-upgrade-drawer .el-drawer__body) { padding: 12px 14px; }
  .upgrade-table, .upgrade-table tbody { display: block; }
  .upgrade-table thead { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
  .upgrade-table tbody tr { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 4px 10px; padding: 9px 10px; }
  .upgrade-table tbody tr:not(:last-child) { border-bottom: 1px solid var(--el-border-color-lighter); }
  .upgrade-table tbody tr > * { padding: 0; border-bottom: 0; }
  .host-status { text-align: right; }
  .host-note, .host-stage, .error-row td, .history-results { grid-column: 1 / -1; }
  .history-action { grid-column: 2; grid-row: 1; }
  .history-date { grid-row: 2; }
  .history-version { grid-column: 2; grid-row: 2; }
  .task-search :deep(.el-input) { width: auto; min-width: 120px; flex: 1; }
}

@media (pointer: coarse) {
  .host-filters button, .task-actions :deep(.el-button) { min-height: 44px; }
}
</style>
