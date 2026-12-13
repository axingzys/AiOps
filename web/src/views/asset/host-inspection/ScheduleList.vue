<template>
  <div class="schedule-list insp-workbench-surface">
    <div class="insp-status-strip" aria-label="巡检计划状态速览">
      <div class="insp-pill-group" role="group" aria-label="按启用状态筛选计划">
        <button
          type="button"
          class="insp-filter-pill"
          :class="{ 'is-active': query.enabled === '' }"
          :aria-pressed="query.enabled === ''"
          @click="selectEnabledFilter('')"
        >
          <span>全部计划</span>
          <strong v-if="query.enabled === ''">{{ total }}</strong>
        </button>
        <button
          type="button"
          class="insp-filter-pill"
          :class="{ 'is-active': query.enabled === true }"
          :aria-pressed="query.enabled === true"
          @click="selectEnabledFilter(true)"
        >
          <i class="insp-dot is-success" aria-hidden="true" />
          <span>启用中</span>
          <strong v-if="query.enabled === true">{{ total }}</strong>
          <strong v-else-if="query.enabled === ''">{{ pageEnabledCount }}</strong>
        </button>
        <button
          type="button"
          class="insp-filter-pill"
          :class="{ 'is-active': query.enabled === false }"
          :aria-pressed="query.enabled === false"
          @click="selectEnabledFilter(false)"
        >
          <i class="insp-dot" aria-hidden="true" />
          <span>已停用</span>
          <strong v-if="query.enabled === false">{{ total }}</strong>
          <strong v-else-if="query.enabled === ''">{{ pageDisabledCount }}</strong>
        </button>
      </div>
      <span v-if="pageFailedCount > 0" class="schedule-alert-note">
        <i class="insp-dot is-danger" aria-hidden="true" />
        当前列表有 {{ pageFailedCount }} 个计划最近一次执行存在异常
      </span>
    </div>

    <div class="insp-toolbar">
      <div class="insp-toolbar-fields">
        <el-input
          v-model="query.keyword"
          placeholder="搜索计划名称"
          aria-label="搜索巡检计划"
          clearable
          class="insp-toolbar-search"
          :prefix-icon="Search"
          @input="handleSearch"
        />
        <el-select
          v-model="query.enabled"
          aria-label="计划启用状态"
          placeholder="全部启用状态"
          clearable
          class="insp-toolbar-select"
          @change="handleFilterChange"
        >
          <el-option label="启用中" :value="true" />
          <el-option label="已停用" :value="false" />
        </el-select>
        <el-select
          v-model="query.status"
          aria-label="计划最近状态"
          placeholder="最近执行状态"
          clearable
          class="insp-toolbar-select"
          @change="handleFilterChange"
        >
          <el-option v-for="option in statusOptions" :key="option.value" :label="option.label" :value="option.value" />
        </el-select>
      </div>
      <div class="insp-toolbar-actions">
        <el-button :icon="Refresh" :loading="loading" aria-label="刷新巡检计划" @click="refresh">刷新</el-button>
        <el-button @click="resetFilters">重置</el-button>
      </div>
    </div>

    <div v-if="loading || schedules.length > 0" class="table-wrapper" v-loading="loading && schedules.length === 0">
      <el-table
        :data="schedules"
        row-key="id"
        class="asset-list-table schedule-table"
      >
        <el-table-column label="计划名称 / 巡检目标" min-width="250">
          <template #default="{ row }">
            <div class="insp-cell-stack">
              <div class="insp-cell-title-row">
                <button type="button" class="schedule-name-btn" @click="openEditDialog(row)">{{ row.name }}</button>
                <el-tag size="small" :type="row.enabled ? 'success' : 'info'">
                  {{ row.enabled ? '启用中' : '已停用' }}
                </el-tag>
              </div>
              <div class="insp-cell-sub">
                <span
                  class="insp-scope-badge"
                  :class="row.targetType === 'site_gateways' ? 'is-site' : 'is-single'"
                >
                  {{ row.targetType === 'site_gateways' ? '站点' : '主机' }}
                </span>
                <span>{{ targetDetailText(row) }}</span>
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="巡检模板 / 策略" min-width="180">
          <template #default="{ row }">
            <div class="insp-cell-stack">
              <span class="cell-medium">{{ row.templateName || '标准巡检' }}</span>
              <div class="insp-cell-sub">
                <span>{{ formatMetricWindow(row.metricWindow) }}</span>
                <span class="insp-sep" aria-hidden="true">·</span>
                <span>并发 {{ row.concurrency || 1 }}</span>
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="调度周期 / 下次执行" min-width="195">
          <template #default="{ row }">
            <div class="insp-cell-stack">
              <span class="cell-medium">{{ formatScheduleCycle(row) }}</span>
              <span v-if="!row.enabled" class="insp-cell-sub paused-text">已停用，暂停自动调度</span>
              <span v-else class="insp-cell-sub insp-mono">
                下次：{{ row.nextRunAt ? formatReportTime(row.nextRunAt) : '待计算' }}
              </span>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="最近一次执行" min-width="205">
          <template #default="{ row }">
            <div v-if="!row.lastStatus && !row.lastRunAt" class="insp-cell-sub">尚未执行</div>
            <div v-else class="insp-cell-stack">
              <div class="insp-cell-title-row">
                <el-tag v-if="row.lastStatus" size="small" :type="statusType(row.lastStatus)">
                  {{ statusText(row.lastStatus) }}
                </el-tag>
                <el-button
                  v-if="row.lastBatchId"
                  link
                  type="primary"
                  size="small"
                  @click="emit('open-batch', row.lastBatchId)"
                >查看报告</el-button>
                <el-tooltip v-if="row.lastError" :content="row.lastError" placement="top">
                  <span class="inline-error-pill">失败原因</span>
                </el-tooltip>
              </div>
              <span class="insp-cell-sub insp-mono">{{ formatReportTime(row.lastRunAt) }}</span>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="通知与自动报告" min-width="195">
          <template #default="{ row }">
            <div v-if="!row.notifyEnabled && !row.notifyEmailReportEnabled" class="insp-cell-sub">
              未开启通知与邮件报告
            </div>
            <div v-else class="insp-cell-stack">
              <div v-if="row.notifyEnabled" class="delivery-item" :title="notifyDetailTitle(row)">
                <i class="insp-dot is-success" aria-hidden="true" />
                <span>告警通知：{{ notifyChannelText(row) }}{{ attachmentBadgeText(row) }}</span>
              </div>
              <div v-if="row.notifyEmailReportEnabled" class="delivery-item" :title="autoEmailReportText(row)">
                <i class="insp-dot is-active" aria-hidden="true" />
                <span>自动邮件：{{ emailReportShortText(row.notifyEmailReportScope) }}</span>
              </div>
              <el-tooltip
                v-if="row.lastNotifyStatus === 'failed' || row.lastNotifyError"
                :content="row.lastNotifyError || '最近一次通知投递失败'"
                placement="top"
              >
                <span class="inline-error-pill">最近通知失败</span>
              </el-tooltip>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="操作" width="196" fixed="right">
          <template #default="{ row }">
            <div class="schedule-actions">
              <el-button
                link
                type="primary"
                aria-label="立即执行巡检计划"
                :loading="runNowId === row.id"
                @click="handleRunNow(row)"
              >立即执行</el-button>
              <el-button
                link
                type="primary"
                aria-label="查看巡检运行记录"
                @click="openRunsDrawer(row)"
              >运行记录</el-button>
              <el-dropdown trigger="click" @command="(cmd: string) => handleRowCommand(row, cmd)">
                <el-button
                  link
                  type="primary"
                  aria-label="更多计划操作"
                  :loading="toggleId === row.id"
                  class="more-action-btn"
                >
                  <el-icon><MoreFilled /></el-icon>
                </el-button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item command="edit" :icon="Edit">编辑计划</el-dropdown-item>
                    <el-dropdown-item command="toggle" :icon="SwitchButton">
                      {{ row.enabled ? '停用计划' : '启用计划' }}
                    </el-dropdown-item>
                    <el-dropdown-item command="delete" :icon="Delete" divided class="danger-menu-item">
                      删除计划
                    </el-dropdown-item>
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
            </div>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-empty
      v-if="schedules.length === 0 && !loading"
      class="surface-empty"
      :description="hasFilters ? '没有符合筛选条件的巡检计划' : '尚未创建定时巡检计划'"
    >
      <el-button v-if="hasFilters" @click="resetFilters">清空筛选条件</el-button>
      <el-button v-else class="asset-primary-action" :icon="Plus" @click="openCreateDialog">新建巡检计划</el-button>
    </el-empty>

    <footer class="insp-table-footer">
      <span>共 <strong>{{ total }}</strong> 个巡检计划</span>
      <el-pagination
        v-model:current-page="query.page"
        v-model:page-size="query.pageSize"
        :total="total"
        :page-sizes="[10, 20, 50, 100]"
        layout="sizes, prev, pager, next"
        @size-change="loadSchedules"
        @current-change="loadSchedules"
      />
    </footer>

    <ScheduleDialog
      v-model="dialogVisible"
      :schedule="editingSchedule"
      @saved="handleSaved"
    />

    <el-drawer
      v-model="runsDrawerVisible"
      :title="runsDrawerTitle"
      size="min(760px, 95vw)"
      @open="loadRuns"
    >
      <div v-loading="runsLoading" class="runs-drawer">
        <div v-if="currentSchedule" class="runs-schedule-summary">
          <div class="summary-block">
            <span class="summary-kicker">巡检目标</span>
            <strong>{{ targetDetailText(currentSchedule) }}</strong>
          </div>
          <div class="summary-block">
            <span class="summary-kicker">调度周期</span>
            <strong>{{ formatScheduleCycle(currentSchedule) }}</strong>
          </div>
          <div class="summary-block">
            <span class="summary-kicker">通知与报告</span>
            <strong>{{ drawerDeliverySummary(currentSchedule) }}</strong>
          </div>
        </div>

        <div class="runs-table-box">
          <el-table v-if="runs.length > 0 || runsLoading" :data="runs" class="asset-list-table">
            <el-table-column label="执行批次 / 时间" min-width="215">
              <template #default="{ row }">
                <div class="insp-cell-stack">
                  <span class="insp-mono cell-medium">{{ row.batchNo || `#${getBatchId(row) || '—'}` }}</span>
                  <div class="insp-cell-sub">
                    <span class="insp-mono">{{ formatReportTime(row.startedAt) }}</span>
                    <template v-if="formatTaskDuration(row.startedAt, row.finishedAt)">
                      <span class="insp-sep" aria-hidden="true">·</span>
                      <span>{{ formatTaskDuration(row.startedAt, row.finishedAt) }}</span>
                    </template>
                  </div>
                </div>
              </template>
            </el-table-column>

            <el-table-column label="状态" width="108">
              <template #default="{ row }">
                <el-tag size="small" :type="statusType(row.status)">{{ statusText(row.status) }}</el-tag>
              </template>
            </el-table-column>

            <el-table-column label="主机执行情况" min-width="220">
              <template #default="{ row }">
                <div class="insp-outcome-row">
                  <span class="run-count-chip">共 {{ row.totalHosts || 0 }} 台</span>
                  <span v-if="row.successCount" class="insp-outcome-chip is-success">完成 {{ row.successCount }}</span>
                  <span v-if="row.failedCount" class="insp-outcome-chip is-danger">失败 {{ row.failedCount }}</span>
                  <span v-if="row.runningCount" class="insp-outcome-chip is-info">执行中 {{ row.runningCount }}</span>
                  <span v-if="row.skippedCount" class="insp-outcome-chip is-warning">跳过 {{ row.skippedCount }}</span>
                </div>
              </template>
            </el-table-column>

            <el-table-column label="操作" width="100" fixed="right">
              <template #default="{ row }">
                <el-button link type="primary" :disabled="!getBatchId(row)" @click="openBatch(row)">
                  查看报告
                </el-button>
              </template>
            </el-table-column>
          </el-table>

          <el-empty v-if="runs.length === 0 && !runsLoading" description="该计划暂无运行记录" />
        </div>

        <div v-if="runTotal > 0" class="runs-footer">
          <span class="insp-cell-sub">共 {{ runTotal }} 次调度记录</span>
          <el-pagination
            v-model:current-page="runQuery.page"
            v-model:page-size="runQuery.pageSize"
            :total="runTotal"
            :page-sizes="[10, 20, 50]"
            small
            layout="sizes, prev, pager, next"
            @size-change="loadRuns"
            @current-change="loadRuns"
          />
        </div>
      </div>
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import './inspectionWorkspace.css'
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Delete, Edit, MoreFilled, Plus, Refresh, Search, SwitchButton } from '@element-plus/icons-vue'
import { getAlertChannels, type AlertChannel } from '@/api/alert-config'
import {
  deleteHostInspectionSchedule,
  getHostInspectionScheduleRuns,
  getHostInspectionSchedules,
  runHostInspectionScheduleNow,
  toggleHostInspectionSchedule,
  type HostInspectionScheduleStatus,
  type HostInspectionScheduleVO
} from '@/api/hostInspection'
import {
  formatMetricWindow,
  formatReportTime,
  formatScheduleCycle,
  formatTaskDuration
} from './reportPresentation'
import ScheduleDialog from './ScheduleDialog.vue'

interface ScheduleRun {
  id?: number
  batchId?: number
  batchNo?: string
  status?: string
  totalHosts?: number
  successCount?: number
  failedCount?: number
  runningCount?: number
  skippedCount?: number
  startedAt?: string
  finishedAt?: string
}

interface ListResponse<T> {
  list?: T[]
  total?: number
}

type EnabledFilter = boolean | ''

const emit = defineEmits<{
  (e: 'open-batch', batchId: number): void
}>()

const loading = ref(false)
const schedules = ref<HostInspectionScheduleVO[]>([])
const total = ref(0)
const dialogVisible = ref(false)
const editingSchedule = ref<HostInspectionScheduleVO | null>(null)
const toggleId = ref(0)
const runNowId = ref(0)
const channels = ref<AlertChannel[]>([])
const runsDrawerVisible = ref(false)
const currentSchedule = ref<HostInspectionScheduleVO | null>(null)
const runsLoading = ref(false)
const runs = ref<ScheduleRun[]>([])
const runTotal = ref(0)

const query = reactive({
  page: 1,
  pageSize: 10,
  keyword: '',
  enabled: '' as EnabledFilter,
  status: '' as HostInspectionScheduleStatus
})

const runQuery = reactive({
  page: 1,
  pageSize: 10,
  keyword: '',
  status: ''
})

const hasFilters = computed(() => Boolean(query.keyword.trim() || query.enabled !== '' || query.status))
const pageEnabledCount = computed(() => schedules.value.filter(item => item.enabled).length)
const pageDisabledCount = computed(() => schedules.value.filter(item => !item.enabled).length)
const pageFailedCount = computed(() =>
  schedules.value.filter(item => ['partial_failed', 'failed', 'timeout'].includes(item.lastStatus || '')).length
)

const statusOptions: Array<{ label: string; value: HostInspectionScheduleStatus }> = [
  { label: '调度中', value: 'dispatching' },
  { label: '等待执行', value: 'pending' },
  { label: '执行中', value: 'running' },
  { label: '执行成功', value: 'success' },
  { label: '部分完成', value: 'partial_failed' },
  { label: '执行失败', value: 'failed' },
  { label: '执行超时', value: 'timeout' },
  { label: '已跳过', value: 'skipped' },
  { label: '已取消', value: 'canceled' }
]

const runsDrawerTitle = computed(() => (
  currentSchedule.value ? `运行记录 · ${currentSchedule.value.name}` : '运行记录'
))

let searchTimer: number | undefined

const loadSchedules = async () => {
  loading.value = true
  try {
    const params = {
      page: query.page,
      pageSize: query.pageSize,
      keyword: query.keyword.trim() || undefined,
      enabled: query.enabled === '' ? undefined : query.enabled,
      status: query.status || undefined
    }
    const res = await getHostInspectionSchedules(params) as ListResponse<HostInspectionScheduleVO>
    schedules.value = res.list || []
    total.value = res.total || 0
  } catch (error: unknown) {
    const message = error instanceof Error ? error.message : '获取巡检计划失败'
    ElMessage.error(message)
  } finally {
    loading.value = false
  }
}

const refresh = () => {
  loadSchedules()
}

const selectEnabledFilter = (val: EnabledFilter) => {
  query.enabled = query.enabled === val && val !== '' ? '' : val
  query.page = 1
  loadSchedules()
}

const handleSearch = () => {
  query.page = 1
  if (searchTimer) window.clearTimeout(searchTimer)
  searchTimer = window.setTimeout(loadSchedules, 250)
}

const handleFilterChange = () => {
  query.page = 1
  loadSchedules()
}

const resetFilters = () => {
  if (searchTimer) window.clearTimeout(searchTimer)
  query.page = 1
  query.keyword = ''
  query.enabled = ''
  query.status = ''
  loadSchedules()
}

const openCreateDialog = () => {
  editingSchedule.value = null
  dialogVisible.value = true
}

const openEditDialog = (row: HostInspectionScheduleVO) => {
  editingSchedule.value = row
  dialogVisible.value = true
}

const handleSaved = () => {
  loadSchedules()
}

const handleRowCommand = (row: HostInspectionScheduleVO, command: string) => {
  if (command === 'edit') openEditDialog(row)
  else if (command === 'toggle') void handleToggle(row)
  else if (command === 'delete') void handleDelete(row)
}

const handleToggle = async (row: HostInspectionScheduleVO) => {
  toggleId.value = row.id
  try {
    await toggleHostInspectionSchedule(row.id, !row.enabled)
    ElMessage.success(row.enabled ? '巡检计划已停用' : '巡检计划已启用')
    await loadSchedules()
  } catch (error: unknown) {
    const message = error instanceof Error ? error.message : '切换启用状态失败'
    ElMessage.error(message)
  } finally {
    toggleId.value = 0
  }
}

const getBatchId = (row: ScheduleRun | Record<string, unknown>) => {
  const batchId = Number((row as ScheduleRun).batchId || (row as ScheduleRun).id || (row as Record<string, unknown>).batchID)
  return Number.isInteger(batchId) && batchId > 0 ? batchId : 0
}

const handleRunNow = async (row: HostInspectionScheduleVO) => {
  runNowId.value = row.id
  try {
    const res = await runHostInspectionScheduleNow(row.id) as Record<string, unknown>
    const batchId = getBatchId(res)
    ElMessage.success('已触发巡检任务')
    await loadSchedules()
    if (batchId) {
      emit('open-batch', batchId)
    }
  } catch (error: unknown) {
    const message = error instanceof Error ? error.message : '立即执行失败'
    ElMessage.error(message)
  } finally {
    runNowId.value = 0
  }
}

const openRunsDrawer = (row: HostInspectionScheduleVO) => {
  currentSchedule.value = row
  runQuery.page = 1
  runsDrawerVisible.value = true
  loadRuns()
}

const loadRuns = async () => {
  if (!currentSchedule.value?.id) return
  runsLoading.value = true
  try {
    const res = await getHostInspectionScheduleRuns(currentSchedule.value.id, runQuery) as ListResponse<ScheduleRun>
    runs.value = res.list || []
    runTotal.value = res.total || 0
  } catch (error: unknown) {
    const message = error instanceof Error ? error.message : '获取运行记录失败'
    ElMessage.error(message)
  } finally {
    runsLoading.value = false
  }
}

const openBatch = (row: ScheduleRun) => {
  const batchId = getBatchId(row)
  if (batchId) {
    emit('open-batch', batchId)
  }
}

const handleDelete = async (row: HostInspectionScheduleVO) => {
  try {
    await ElMessageBox.confirm(`确定删除巡检计划「${row.name}」吗？历史已生成的报告不会被删除。`, '删除巡检计划', {
      type: 'warning',
      confirmButtonText: '确认删除',
      cancelButtonText: '取消'
    })
    await deleteHostInspectionSchedule(row.id)
    ElMessage.success('巡检计划已删除')
    await loadSchedules()
  } catch (error: unknown) {
    if (error === 'cancel' || error === 'close') return
    const message = error instanceof Error ? error.message : '删除巡检计划失败'
    ElMessage.error(message)
  }
}

const loadChannels = async () => {
  try {
    const res = await getAlertChannels()
    const list = Array.isArray(res) ? res : ((res as { list?: AlertChannel[] }).list || [])
    channels.value = list.filter(item => item.id)
  } catch {
    // non-fatal
  }
}

const targetDetailText = (row: HostInspectionScheduleVO) => {
  if (row.targetType === 'site_gateways') {
    const names = row.siteGatewayNames?.length
      ? row.siteGatewayNames.join('、')
      : `${row.siteGatewayIds?.length || 0} 个站点`
    const selfText = row.includeGatewaySelf === false ? '不含本机' : '含本机'
    return `${names}（${selfText}）· ${row.hostCount || 0} 台主机`
  }
  return `指定 ${row.hostCount || row.hostIds?.length || 0} 台主机`
}

const notifyChannelText = (row: HostInspectionScheduleVO) => {
  if (!row.notifyChannelIds?.length) return '全部启用通道'
  const names = row.notifyChannelIds
    .map(id => channels.value.find(item => item.id === id)?.name)
    .filter(Boolean)
  if (names.length > 1) return `${names[0]} 等 ${names.length} 个通道`
  return names.length ? String(names[0]) : `${row.notifyChannelIds.length} 个通道`
}

const attachmentBadgeText = (row: HostInspectionScheduleVO) => {
  if (!row.notifyEnabled || !row.notifyEmailAttachmentEnabled) return ''
  return ` · 附 ${(row.notifyEmailAttachmentFormat || 'docx').toUpperCase()}`
}

const notifyDetailTitle = (row: HostInspectionScheduleVO) => {
  const ch = !row.notifyChannelIds?.length
    ? '全部启用通道'
    : (row.notifyChannelIds.map(id => channels.value.find(item => item.id === id)?.name).filter(Boolean).join('、') || `${row.notifyChannelIds.length} 个通道`)
  return `通知通道：${ch}${attachmentBadgeText(row)}`
}

const emailReportShortText = (scope?: string) => {
  const map: Record<string, string> = {
    batch_summary: '仅汇总报告',
    single_reports_zip: '单机报告 ZIP',
    batch_summary_and_single_reports_zip: '汇总 + 单机 ZIP'
  }
  return map[scope || ''] || '汇总 + 单机 ZIP'
}

const autoEmailReportText = (row: HostInspectionScheduleVO) => {
  if (!row.notifyEmailReportEnabled) return '未开启'
  const statuses = (row.notifyEmailReportStatuses?.length ? row.notifyEmailReportStatuses : ['success'])
    .map(statusText)
    .join('、')
  return `${emailReportShortText(row.notifyEmailReportScope)}（触发条件：${statuses}）`
}

const drawerDeliverySummary = (row: HostInspectionScheduleVO) => {
  const parts: string[] = []
  if (row.notifyEnabled) parts.push(`告警通知 (${notifyChannelText(row)})`)
  if (row.notifyEmailReportEnabled) parts.push(`自动邮件 (${emailReportShortText(row.notifyEmailReportScope)})`)
  return parts.length ? parts.join(' · ') : '未开启通知与邮件报告'
}

const statusText = (status?: string) => {
  const map: Record<string, string> = {
    dispatching: '调度中',
    skipped: '已跳过',
    pending: '等待执行',
    running: '执行中',
    success: '执行成功',
    partial_failed: '部分完成',
    failed: '执行失败',
    timeout: '执行超时',
    canceled: '已取消'
  }
  return map[status || ''] || status || '—'
}

const statusType = (status?: string) => {
  if (status === 'success') return 'success'
  if (status === 'partial_failed' || status === 'skipped') return 'warning'
  if (status === 'failed' || status === 'timeout') return 'danger'
  return 'info'
}

defineExpose({ refresh, openCreateDialog })

onMounted(() => {
  loadSchedules()
  loadChannels()
})

onBeforeUnmount(() => {
  if (searchTimer) window.clearTimeout(searchTimer)
})
</script>

<style scoped>
.schedule-list {
  min-width: 0;
}

.schedule-alert-note {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: #b42318;
  font-size: 12.5px;
}

.table-wrapper {
  min-width: 0;
}

.schedule-table :deep(.el-table__cell) {
  padding: 13px 0;
}

.schedule-name-btn {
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

.schedule-name-btn:hover {
  color: var(--el-color-primary);
}

.schedule-name-btn:focus-visible {
  outline: 2px solid #d4af37;
  outline-offset: 2px;
  border-radius: 3px;
}

.cell-medium {
  color: #1e293b;
  font-size: 13.5px;
  font-weight: 500;
}

.paused-text {
  color: #94a3b8;
}

.inline-error-pill {
  display: inline-flex;
  align-items: center;
  height: 20px;
  padding: 0 7px;
  border-radius: 999px;
  background: #fef2f2;
  border: 1px solid #fecaca;
  color: #b42318;
  font-size: 11.5px;
  font-weight: 500;
  cursor: help;
}

.delivery-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: #334155;
  font-size: 12.5px;
  line-height: 1.45;
  max-width: 100%;
}

.delivery-item span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.schedule-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: nowrap;
}

.schedule-actions :deep(.el-button + .el-button) {
  margin-left: 0;
}

.more-action-btn {
  padding: 2px 4px;
  color: #64748b;
}

.more-action-btn:hover {
  color: #0f172a;
}

:deep(.danger-menu-item) {
  color: var(--el-color-danger);
}

.surface-empty {
  padding: 40px 16px;
}

.runs-drawer {
  display: flex;
  flex-direction: column;
  gap: 16px;
  min-height: 240px;
}

.runs-schedule-summary {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
  padding: 14px 16px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 10px;
  background: #f8fafc;
}

.summary-block {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.summary-kicker {
  color: #64748b;
  font-size: 12px;
}

.summary-block strong {
  color: #0f172a;
  font-size: 13.5px;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.runs-table-box {
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 10px;
  overflow: hidden;
}

.run-count-chip {
  display: inline-flex;
  align-items: center;
  height: 23px;
  padding: 0 9px;
  border-radius: 999px;
  background: #f1f5f9;
  color: #475569;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.runs-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding-top: 4px;
}

@media (max-width: 720px) {
  .runs-schedule-summary {
    grid-template-columns: 1fr;
  }
}
</style>
