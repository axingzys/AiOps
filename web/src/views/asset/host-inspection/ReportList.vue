<template>
  <div class="inspection-workspace">
    <AssetPageHeader title="主机巡检" description="管理主机巡检报告、定时巡检计划与检查模板">
      <template #icon><el-icon><DocumentChecked /></el-icon></template>
      <template #actions>
        <el-button
          v-if="activeTab === 'tasks'"
          class="asset-primary-action"
          :icon="Plus"
          @click="openHostPicker"
        >发起巡检</el-button>
        <el-button
          v-else-if="activeTab === 'schedules'"
          class="asset-primary-action"
          :icon="Plus"
          aria-label="新建定时巡检"
          @click="openCreateSchedule"
        >新建巡检计划</el-button>
        <el-button
          v-else-if="activeTab === 'templates'"
          class="asset-primary-action"
          :icon="Plus"
          aria-label="新建巡检模板"
          @click="openCreateTemplate"
        >新建巡检模板</el-button>
      </template>
    </AssetPageHeader>

    <el-tabs v-model="activeTab" class="asset-tab-panel asset-tabs inspection-tabs" @tab-change="changeTab">
      <el-tab-pane label="巡检报告" name="tasks">
        <div class="insp-workbench-surface">
          <div class="insp-status-strip" aria-label="巡检结论速览与筛选">
            <div class="insp-pill-group" role="group" aria-label="按巡检结论快速筛选">
              <button
                v-for="pill in summaryPills"
                :key="pill.key"
                type="button"
                class="insp-filter-pill"
                :class="{
                  'is-active': (query.result || '') === pill.value,
                  'is-alert': pill.alert && pill.count > 0
                }"
                :aria-pressed="(query.result || '') === pill.value"
                @click="selectResultFilter(pill.value)"
              >
                <i v-if="pill.dotClass" class="insp-dot" :class="pill.dotClass" aria-hidden="true" />
                <span>{{ pill.label }}</span>
                <strong>{{ pill.count }}</strong>
              </button>
            </div>
            <div class="status-strip-extra">
              <el-tag
                v-if="query.hostId"
                class="host-filter-tag"
                type="info"
                closable
                @close="clearHostFilter"
              >指定主机 #{{ query.hostId }}</el-tag>
              <span v-if="summary.active > 0" class="polling-hint">
                <i class="insp-dot is-active" aria-hidden="true" />
                正在自动刷新执行进度
              </span>
            </div>
          </div>

          <div class="insp-toolbar">
            <div class="insp-toolbar-fields">
              <el-input
                v-model="keyword"
                class="insp-toolbar-search"
                aria-label="搜索巡检报告"
                placeholder="搜索报告名称、主机、IP 或编号"
                clearable
                :prefix-icon="Search"
                @input="searchTasks"
              />
              <el-select
                v-model="query.status"
                class="insp-toolbar-select"
                aria-label="执行状态"
                placeholder="全部执行状态"
                clearable
                @change="resetPage"
              >
                <el-option v-for="(label, value) in statusLabels" :key="value" :label="label" :value="value" />
              </el-select>
              <el-select
                v-model="query.triggerType"
                class="insp-toolbar-select"
                aria-label="触发方式"
                placeholder="全部来源"
                clearable
                @change="resetPage"
              >
                <el-option label="手动发起" value="manual" />
                <el-option label="定时执行" value="schedule" />
              </el-select>
              <el-select
                v-model="query.kind"
                class="insp-toolbar-select"
                aria-label="巡检范围"
                placeholder="全部范围"
                clearable
                @change="resetPage"
              >
                <el-option label="批量 / 站点" value="batch" />
                <el-option label="单机巡检" value="report" />
              </el-select>
            </div>
            <div class="insp-toolbar-actions">
              <el-button :icon="Refresh" :loading="loading" @click="refresh">刷新</el-button>
              <el-button @click="resetFilters">重置</el-button>
            </div>
          </div>

          <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon class="surface-alert">
            <template #default><el-button link type="primary" @click="refresh">重新加载</el-button></template>
          </el-alert>

          <div v-if="loading || tasks.length > 0" class="task-table desktop-tasks" v-loading="loading && tasks.length === 0">
            <el-table
              class="asset-list-table"
              :scrollbar-tabindex="0"
              :data="tasks"
              :row-key="taskKey"
              empty-text="暂无巡检报告"
            >
              <el-table-column label="巡检报告 / 范围" min-width="255">
                <template #default="{ row }">
                  <div class="insp-cell-stack">
                    <div class="insp-cell-title-row">
                      <span class="insp-scope-badge" :class="scopeBadge(row).cls">{{ scopeBadge(row).label }}</span>
                      <button type="button" class="task-name" @click="openTask(row)">{{ row.name || row.no }}</button>
                    </div>
                    <div class="insp-cell-sub">
                      <span>{{ scopeSubtitle(row) }}</span>
                      <template v-if="row.no && row.no !== row.name">
                        <span class="insp-sep" aria-hidden="true">·</span>
                        <span class="insp-mono">{{ row.no }}</span>
                      </template>
                    </div>
                  </div>
                </template>
              </el-table-column>

              <el-table-column label="巡检模板 / 统计窗口" min-width="185">
                <template #default="{ row }">
                  <div class="insp-cell-stack">
                    <div class="insp-cell-title-row">
                      <span class="template-title">{{ row.templateName || '标准巡检' }}</span>
                      <span v-if="row.templateVersion" class="template-ver insp-mono">v{{ row.templateVersion }}</span>
                    </div>
                    <div class="insp-cell-sub">
                      <span>{{ formatCollectMode(row.collectMode) }}</span>
                      <span class="insp-sep" aria-hidden="true">·</span>
                      <span>{{ formatMetricWindow(row.metricWindow) }}</span>
                    </div>
                  </div>
                </template>
              </el-table-column>

              <el-table-column label="状态与巡检结论" min-width="250">
                <template #default="{ row }">
                  <div class="insp-cell-stack">
                    <div class="insp-outcome-row">
                      <el-tag size="small" :type="statusType(row.status)">{{ statusLabels[row.status] || row.status }}</el-tag>
                      <span
                        v-for="chip in buildTaskOutcomeChips(row)"
                        :key="chip.text"
                        class="insp-outcome-chip"
                        :class="`is-${chip.tone}`"
                      >
                        <i class="insp-dot" :class="`is-${chip.tone === 'info' ? 'active' : chip.tone}`" aria-hidden="true" />
                        {{ chip.text }}
                      </span>
                    </div>
                    <div v-if="isActive(row.status)" class="active-progress-box">
                      <span class="insp-cell-sub">已完成 {{ row.completedHosts }} / {{ row.totalHosts }} 台主机</span>
                      <el-progress
                        :percentage="progress(row)"
                        :show-text="false"
                        :stroke-width="5"
                        :status="row.failedHosts ? 'exception' : undefined"
                      />
                    </div>
                  </div>
                </template>
              </el-table-column>

              <el-table-column label="触发来源" width="136">
                <template #default="{ row }">
                  <div class="insp-cell-stack">
                    <span class="source-title">{{ row.triggerType === 'schedule' ? '定时执行' : '手动发起' }}</span>
                    <span class="insp-cell-sub">{{ row.operatorName || (row.triggerType === 'schedule' ? '计划调度' : '—') }}</span>
                  </div>
                </template>
              </el-table-column>

              <el-table-column label="发起时间 / 耗时" width="176">
                <template #default="{ row }">
                  <div class="insp-cell-stack">
                    <span class="insp-mono time-primary">{{ formatReportTime(row.createdAt) }}</span>
                    <span class="insp-cell-sub">{{ taskDurationText(row) }}</span>
                  </div>
                </template>
              </el-table-column>

              <el-table-column label="操作" width="146" fixed="right">
                <template #default="{ row }">
                  <div class="row-actions">
                    <el-button link type="primary" @click="openTask(row)">查看报告</el-button>
                    <el-dropdown
                      v-if="!isActive(row.status)"
                      trigger="click"
                      @command="(cmd: string) => handleQuickExport(row, cmd)"
                    >
                      <el-button link type="primary" :loading="exportingKey === taskKey(row)">
                        导出<el-icon class="el-icon--right"><ArrowDown /></el-icon>
                      </el-button>
                      <template #dropdown>
                        <el-dropdown-menu v-if="row.kind === 'batch'">
                          <el-dropdown-item command="pdf">汇总报告 (PDF)</el-dropdown-item>
                          <el-dropdown-item command="docx">汇总报告 (Word)</el-dropdown-item>
                          <el-dropdown-item command="xlsx">汇总报告 (Excel)</el-dropdown-item>
                          <el-dropdown-item command="all-pdf" divided>全部报告 (PDF ZIP)</el-dropdown-item>
                        </el-dropdown-menu>
                        <el-dropdown-menu v-else>
                          <el-dropdown-item command="pdf">PDF 报告</el-dropdown-item>
                          <el-dropdown-item command="docx">Word 文档</el-dropdown-item>
                          <el-dropdown-item command="xlsx">Excel 表格</el-dropdown-item>
                        </el-dropdown-menu>
                      </template>
                    </el-dropdown>
                  </div>
                </template>
              </el-table-column>
            </el-table>
          </div>

          <div v-if="loading || tasks.length > 0" class="mobile-tasks" v-loading="loading && tasks.length === 0">
            <article v-for="task in tasks" :key="taskKey(task)" class="task-card">
              <div class="task-card-heading">
                <div class="insp-cell-title-row">
                  <span class="insp-scope-badge" :class="scopeBadge(task).cls">{{ scopeBadge(task).label }}</span>
                  <button type="button" class="task-name" @click="openTask(task)">{{ task.name || task.no }}</button>
                </div>
                <el-tag size="small" :type="statusType(task.status)">{{ statusLabels[task.status] || task.status }}</el-tag>
              </div>
              <div class="insp-cell-sub">
                <span>{{ scopeSubtitle(task) }}</span>
                <span class="insp-sep" aria-hidden="true">·</span>
                <span>{{ task.templateName || '标准巡检' }} ({{ formatMetricWindow(task.metricWindow) }})</span>
              </div>
              <div class="insp-outcome-row">
                <span
                  v-for="chip in buildTaskOutcomeChips(task)"
                  :key="chip.text"
                  class="insp-outcome-chip"
                  :class="`is-${chip.tone}`"
                >
                  <i class="insp-dot" :class="`is-${chip.tone === 'info' ? 'active' : chip.tone}`" aria-hidden="true" />
                  {{ chip.text }}
                </span>
              </div>
              <div v-if="isActive(task.status)" class="active-progress-box">
                <span class="insp-cell-sub">已完成 {{ task.completedHosts }} / {{ task.totalHosts }} 台主机</span>
                <el-progress :percentage="progress(task)" :show-text="false" :stroke-width="5" />
              </div>
              <div class="task-card-footer">
                <span class="insp-cell-sub">
                  {{ task.triggerType === 'schedule' ? '定时执行' : '手动发起' }} · {{ formatReportTime(task.createdAt) }}
                </span>
                <el-button link type="primary" @click="openTask(task)">查看报告</el-button>
              </div>
            </article>
          </div>

          <el-empty
            v-if="!loading && !error && !tasks.length"
            class="surface-empty"
            :description="hasFilters ? '没有符合筛选条件的巡检报告' : '暂未生成主机巡检报告'"
          >
            <el-button v-if="hasFilters" @click="resetFilters">清空筛选条件</el-button>
            <el-button v-else class="asset-primary-action" :icon="Plus" @click="openHostPicker">发起首次巡检</el-button>
          </el-empty>

          <footer class="insp-table-footer">
            <span>共 <strong>{{ total }}</strong> 份巡检报告</span>
            <el-pagination
              v-model:current-page="query.page"
              v-model:page-size="query.pageSize"
              :total="total"
              :page-sizes="[10, 20, 50]"
              layout="sizes, prev, pager, next"
              @size-change="resetPage"
            />
          </footer>
        </div>
      </el-tab-pane>

      <el-tab-pane label="巡检计划" name="schedules" lazy>
        <ScheduleList v-if="activeTab === 'schedules'" ref="scheduleListRef" @open-batch="openBatch" />
      </el-tab-pane>

      <el-tab-pane label="巡检模板" name="templates" lazy>
        <TemplateManager v-if="activeTab === 'templates'" ref="templateManagerRef" />
      </el-tab-pane>
    </el-tabs>

    <el-dialog
      v-model="hostPickerVisible"
      title="选择巡检主机"
      width="min(920px, 94vw)"
      class="host-picker-dialog"
      @closed="clearSelection"
    >
      <div class="picker-toolbar">
        <el-input
          v-model="hostKeyword"
          class="picker-search"
          aria-label="搜索主机"
          placeholder="搜索主机名称或 IP 地址"
          clearable
          :prefix-icon="Search"
          @input="searchHosts"
        />
        <div class="picker-toolbar-right">
          <span class="insp-stat-chip">
            已选择 <strong>{{ selectedHosts.length }}</strong> 台
          </span>
          <el-button v-if="selectedHosts.length" link type="primary" @click="clearSelection">清空</el-button>
          <el-button :icon="Refresh" :loading="hostLoading" @click="loadHosts">刷新</el-button>
        </div>
      </div>
      <el-alert v-if="hostError" :title="hostError" type="error" :closable="false" class="picker-alert" />
      <el-table
        ref="hostTable"
        class="asset-list-table"
        :data="hosts"
        v-loading="hostLoading"
        row-key="id"
        @selection-change="selectHosts"
      >
        <el-table-column type="selection" width="48" reserve-selection :selectable="canSelectHost" />
        <el-table-column label="主机" min-width="190">
          <template #default="{ row }">
            <div class="insp-cell-stack">
              <strong class="insp-cell-primary">{{ row.name }}</strong>
              <span class="insp-cell-sub insp-mono">{{ row.ip }}</span>
            </div>
          </template>
        </el-table-column>
        <el-table-column prop="groupName" label="所属分组" min-width="120">
          <template #default="{ row }">{{ row.groupName || '默认分组' }}</template>
        </el-table-column>
        <el-table-column label="在线状态" width="96">
          <template #default="{ row }">
            <el-tag size="small" :type="row.status === 1 ? 'success' : 'info'">
              {{ row.status === 1 ? '在线' : row.status === 0 ? '离线' : '未知' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="当前任务" width="105">
          <template #default="{ row }">
            <el-tag v-if="activeHostIds.has(row.id)" size="small" type="warning">巡检中</el-tag>
            <span v-else class="insp-cell-sub">空闲</span>
          </template>
        </el-table-column>
        <el-table-column prop="os" label="操作系统" min-width="140" show-overflow-tooltip>
          <template #default="{ row }">{{ row.os || '—' }}</template>
        </el-table-column>
      </el-table>
      <div class="list-footer">
        <span class="insp-cell-sub">共 {{ hostTotal }} 台可选主机（巡检中的主机暂不可重复发起）</span>
        <el-pagination
          v-model:current-page="hostPage"
          :page-size="10"
          :total="hostTotal"
          small
          layout="prev, pager, next"
          @current-change="loadHosts"
        />
      </div>
      <template #footer>
        <el-button @click="hostPickerVisible = false">取消</el-button>
        <el-button
          type="primary"
          class="asset-primary-action"
          :disabled="!selectedHosts.length || hostLoading || !!hostError"
          @click="configureInspection"
        >{{ nextStepLabel }}</el-button>
      </template>
    </el-dialog>

    <RunInspectionDialog v-model="runVisible" :host="targetHost" @created="reportCreated" />
    <BatchInspectionDialog v-model="batchVisible" :hosts="targetHosts" @created="batchCreated" />
  </div>
</template>

<script setup lang="ts">
import './inspectionWorkspace.css'
import AssetPageHeader from '../components/AssetPageHeader.vue'
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { ArrowDown, DocumentChecked, Plus, Refresh, Search } from '@element-plus/icons-vue'
import { getHostList } from '@/api/host'
import {
  exportHostInspectionBatch,
  exportHostInspectionReport,
  getHostInspectionReports,
  type HostInspectionExportFormat,
  type HostInspectionTaskQuery,
  type HostInspectionTaskResultFilter,
  type HostInspectionTaskVO
} from '@/api/hostInspection'
import { downloadBlob } from '@/utils/download'
import { useInspectionTasks } from './useInspectionTasks'
import {
  buildTaskOutcomeChips,
  formatCollectMode,
  formatMetricWindow,
  formatReportTime,
  formatTaskDuration
} from './reportPresentation'
import RunInspectionDialog from './RunInspectionDialog.vue'
import BatchInspectionDialog from './BatchInspectionDialog.vue'
import ScheduleList from './ScheduleList.vue'
import TemplateManager from './TemplateManager.vue'

type HostChoice = { id: number; name: string; ip: string; status?: number; groupName?: string; os?: string }

const route = useRoute()
const router = useRouter()
const resolveTab = (value: unknown) => ['schedules', 'templates'].includes(String(value)) ? String(value) : 'tasks'
const activeTab = ref(resolveTab(route.query.tab))

const scheduleListRef = ref<{ openCreateDialog: () => void } | null>(null)
const templateManagerRef = ref<{ openCreate: () => void } | null>(null)
const openCreateSchedule = () => scheduleListRef.value?.openCreateDialog()
const openCreateTemplate = () => templateManagerRef.value?.openCreate()

const query = reactive<HostInspectionTaskQuery>({
  page: 1,
  pageSize: 10,
  keyword: '',
  status: '',
  result: '',
  kind: '',
  triggerType: ''
})
const positiveID = (value: unknown) => { const id = Number(value); return Number.isSafeInteger(id) && id > 0 ? id : undefined }
query.hostId = positiveID(route.query.hostId)
const initialRouteKeyword = typeof route.query.keyword === 'string' ? route.query.keyword.trim() : ''
query.keyword = initialRouteKeyword
const keyword = ref(initialRouteKeyword)
watch(
  () => route.query.keyword,
  val => {
    const nextKw = typeof val === 'string' ? val.trim() : ''
    if (nextKw !== query.keyword) {
      keyword.value = nextKw
      query.keyword = nextKw
      query.page = 1
    }
  }
)
const tasksActive = computed(() => activeTab.value === 'tasks')
const { tasks, total, summary, loading, error, refresh } = useInspectionTasks(query, tasksActive)

const isActive = (status: string) => status === 'pending' || status === 'running'
const hasFilters = computed(() => Boolean(query.keyword || query.status || query.result || query.kind || query.triggerType || query.hostId))

const summaryPills = computed(() => {
  const s = summary.value
  const list: Array<{
    key: string
    label: string
    value: HostInspectionTaskResultFilter
    count: number
    dotClass?: string
    alert?: boolean
  }> = [
    { key: 'all', label: '全部报告', value: '', count: s.total },
    { key: 'risk', label: '有异常', value: 'risk', count: s.risk, dotClass: 'is-danger', alert: true },
    { key: 'insufficient', label: '数据不足', value: 'insufficient', count: s.insufficient, dotClass: 'is-warning' },
    { key: 'failed', label: '执行失败', value: 'failed', count: s.failed, dotClass: 'is-danger' },
    { key: 'clean', label: '全部正常', value: 'clean', count: s.clean, dotClass: 'is-success' }
  ]
  if (s.active > 0 || query.result === 'active') {
    list.splice(1, 0, { key: 'active', label: '执行中', value: 'active', count: s.active, dotClass: 'is-active' })
  }
  return list
})

const selectResultFilter = (value: HostInspectionTaskResultFilter) => {
  query.result = query.result === value && value !== '' ? '' : value
  resetPage()
}

const statusLabels: Record<string, string> = {
  pending: '等待执行',
  running: '执行中',
  success: '执行完成',
  partial_failed: '部分完成',
  failed: '执行失败',
  timeout: '已超时',
  canceled: '已取消'
}
const statusType = (status: string) =>
  status === 'success'
    ? 'success'
    : ['failed', 'timeout'].includes(status)
      ? 'danger'
      : status === 'partial_failed'
        ? 'warning'
        : 'info'

const taskKey = (task: HostInspectionTaskVO) => `${task.kind}-${task.id}`
const progress = (task: HostInspectionTaskVO) =>
  task.totalHosts > 0 ? Math.min(100, Math.round((task.completedHosts / task.totalHosts) * 100)) : 0

const scopeBadge = (row: HostInspectionTaskVO) => {
  if (row.kind === 'batch') {
    if (row.name && row.name.startsWith('站点巡检')) {
      return { label: '站点', cls: 'is-site' }
    }
    return { label: '批量', cls: 'is-batch' }
  }
  return { label: '单机', cls: 'is-single' }
}

const scopeSubtitle = (row: HostInspectionTaskVO) => {
  if (row.kind === 'report') {
    if (row.hostIp && row.hostIp !== row.name) return row.hostIp
    return '1 台主机'
  }
  return `${row.totalHosts || 0} 台主机`
}

const taskDurationText = (row: HostInspectionTaskVO) => {
  if (isActive(row.status)) return '正在执行巡检…'
  const d = formatTaskDuration(row.startedAt || row.createdAt, row.finishedAt || row.generatedAt)
  return d || '已完成归档'
}

const exportingKey = ref('')
const handleQuickExport = async (row: HostInspectionTaskVO, command: string) => {
  if (exportingKey.value) return
  const key = taskKey(row)
  exportingKey.value = key
  try {
    if (row.kind === 'batch') {
      const isAll = command === 'all-pdf'
      const format: HostInspectionExportFormat = isAll ? 'pdf' : (command as HostInspectionExportFormat)
      const scope = isAll ? 'batch_summary_and_single_reports_zip' : 'batch_summary'
      const ext = isAll ? 'zip' : format
      const resp = await exportHostInspectionBatch(row.id, format, scope)
      await downloadBlob(resp as any, `${row.no || `batch-${row.id}`}.${ext}`)
    } else {
      const format = command as HostInspectionExportFormat
      const resp = await exportHostInspectionReport(row.id, format)
      await downloadBlob(resp as any, `${row.no || `report-${row.id}`}.${format}`)
    }
  } catch (cause: any) {
    ElMessage.error(cause?.message || '导出报告失败')
  } finally {
    exportingKey.value = ''
  }
}

const openTask = (task: Pick<HostInspectionTaskVO, 'kind' | 'id'>) =>
  router.push(`/asset/host-inspections/tasks/${task.kind}/${task.id}`)
const openBatch = (id: number) => openTask({ kind: 'batch', id })
const resetPage = () => { query.page = 1 }
const changeTab = () =>
  router.replace({ query: { ...route.query, tab: activeTab.value === 'tasks' ? undefined : activeTab.value } })
const clearHostFilter = () => {
  query.hostId = undefined
  resetPage()
  router.replace({ query: { ...route.query, hostId: undefined } })
}

let searchTimer: ReturnType<typeof setTimeout> | undefined
const searchTasks = () => {
  clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    query.keyword = keyword.value.trim()
    resetPage()
  }, 250)
}
const resetFilters = () => {
  clearTimeout(searchTimer)
  keyword.value = ''
  Object.assign(query, { page: 1, keyword: '', status: '', result: '', kind: '', triggerType: '', hostId: undefined })
  router.replace({ query: { ...route.query, hostId: undefined } })
}
watch(() => route.query.hostId, value => { query.hostId = positiveID(value); resetPage() })
watch(() => route.query.tab, value => { activeTab.value = resolveTab(value) })

const hostPickerVisible = ref(false)
const hostLoading = ref(false)
const hostError = ref('')
const hosts = ref<HostChoice[]>([])
const selectedHosts = ref<HostChoice[]>([])
const hostTable = ref<{ clearSelection: () => void }>()
const hostKeyword = ref('')
const hostPage = ref(1)
const hostTotal = ref(0)
const activeHostIds = ref(new Set<number>())
let hostRequest = 0
let hostTimer: ReturnType<typeof setTimeout> | undefined
const clearSelection = () => { selectedHosts.value = []; hostTable.value?.clearSelection() }
const canSelectHost = (host: HostChoice) => !activeHostIds.value.has(host.id)
const selectHosts = (rows: HostChoice[]) => { selectedHosts.value = rows.filter(canSelectHost) }
const nextStepLabel = computed(() => {
  const n = selectedHosts.value.length
  if (!n) return '下一步'
  return n === 1 ? '下一步 · 单机巡检' : `下一步 · 批量巡检 (${n} 台)`
})
const loadActiveHosts = async () => {
  const running = await Promise.all(['pending', 'running'].map(async status => {
    const ids: number[] = []
    for (let page = 1; ; page++) {
      const result: any = await getHostInspectionReports({ page, pageSize: 100, status })
      const list = result.list || []
      ids.push(...list.map((report: { hostId: number }) => report.hostId))
      if (!list.length || page * 100 >= result.total) break
    }
    return ids
  }))
  return new Set(running.flat())
}
const loadHosts = async () => {
  const request = ++hostRequest
  hostLoading.value = true
  try {
    const [result, running]: [any, Set<number>] = await Promise.all([
      getHostList({ page: hostPage.value, pageSize: 10, keyword: hostKeyword.value.trim() }),
      loadActiveHosts()
    ])
    if (request !== hostRequest) return
    hosts.value = result.list || []
    hostTotal.value = result.total || 0
    activeHostIds.value = running
    selectedHosts.value = selectedHosts.value.filter(canSelectHost)
    hostError.value = ''
  } catch (cause: any) {
    if (request === hostRequest) hostError.value = cause?.message || '获取主机失败，请重试'
  } finally {
    if (request === hostRequest) hostLoading.value = false
  }
}
const searchHosts = () => {
  clearTimeout(hostTimer)
  hostRequest++
  hostTimer = setTimeout(() => { hostPage.value = 1; loadHosts() }, 250)
}
const openHostPicker = () => {
  clearSelection()
  hostPage.value = 1
  hostKeyword.value = ''
  hostPickerVisible.value = true
  loadHosts()
}
const targetHost = ref<HostChoice | null>(null)
const targetHosts = ref<HostChoice[]>([])
const runVisible = ref(false)
const batchVisible = ref(false)
const configureInspection = () => {
  if (!selectedHosts.value.length) return
  const selection = selectedHosts.value.filter(canSelectHost)
  if (!selection.length || hostLoading.value || hostError.value) return
  hostPickerVisible.value = false
  if (selection.length === 1) {
    targetHost.value = selection[0]!
    runVisible.value = true
  } else {
    targetHosts.value = selection
    batchVisible.value = true
  }
}
const reportCreated = (result: any) => {
  const id = positiveID(result.reportId || result.id)
  if (id) openTask({ kind: 'report', id })
  else refresh()
}
const batchCreated = (result: any) => {
  const id = positiveID(result.batchId || result.id)
  if (id) openBatch(id)
  else refresh()
}
onBeforeUnmount(() => { clearTimeout(searchTimer); clearTimeout(hostTimer); hostRequest++ })
</script>

<style scoped>
.inspection-workspace {
  min-width: 0;
  color: var(--el-text-color-primary);
}

.inspection-tabs :deep(.el-tabs__header) {
  margin-bottom: 14px;
}

.status-strip-extra {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.polling-hint {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: #2563eb;
  font-size: 12.5px;
}

.surface-alert {
  margin: 12px 16px 0;
}

.surface-empty {
  padding: 40px 16px;
}

.task-name {
  display: inline;
  border: 0;
  background: none;
  padding: 0;
  text-align: left;
  font: inherit;
  font-size: 14px;
  font-weight: 600;
  color: #111827;
  cursor: pointer;
  overflow-wrap: anywhere;
  transition: color 0.15s ease;
}

.task-name:hover {
  color: var(--el-color-primary);
}

.task-name:focus-visible {
  outline: 2px solid #d4af37;
  outline-offset: 2px;
  border-radius: 3px;
}

.template-title,
.source-title {
  color: #1e293b;
  font-size: 13.5px;
  font-weight: 500;
}

.template-ver {
  display: inline-flex;
  align-items: center;
  height: 18px;
  padding: 0 5px;
  border-radius: 4px;
  background: #f1f5f9;
  color: #64748b;
  font-size: 11px;
}

.time-primary {
  color: #1e293b;
  font-size: 13px;
}

.active-progress-box {
  display: flex;
  flex-direction: column;
  gap: 5px;
  max-width: 240px;
  margin-top: 2px;
}

.row-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: nowrap;
}

.row-actions :deep(.el-button + .el-button) {
  margin-left: 0;
}

.desktop-tasks :deep(.el-table__cell) {
  padding: 13px 0;
}

.mobile-tasks {
  display: none;
  padding: 12px;
}

.task-card {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 14px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 8px;
  background: #fff;
  margin-bottom: 10px;
}

.task-card:last-child {
  margin-bottom: 0;
}

.task-card-heading {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 10px;
}

.task-card-footer {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 10px;
  padding-top: 8px;
  border-top: 1px dashed var(--el-border-color-lighter);
}

.picker-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
  margin-bottom: 14px;
}

.picker-search {
  width: min(320px, 100%);
}

.picker-toolbar-right {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-inline-start: auto;
}

.picker-alert {
  margin-bottom: 12px;
}

.list-footer {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
  padding-top: 14px;
}

@media (max-width: 820px) {
  .desktop-tasks {
    display: none;
  }

  .mobile-tasks {
    display: block;
  }

  .insp-table-footer :deep(.el-pagination__sizes) {
    display: none;
  }
}
</style>
