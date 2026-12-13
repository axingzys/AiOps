<template>
  <div class="nginx-session-container">
    <div class="page-header">
      <div class="page-title-group">
        <div class="page-title-icon">
          <el-icon><User /></el-icon>
        </div>
        <div>
          <h2 class="page-title">会话分析</h2>
          <p class="page-subtitle">查看访客会话、跳出率和单次访问路径</p>
        </div>
      </div>
      <div class="header-actions">
        <el-button @click="openJobs" :loading="jobsLoading">
          <el-icon><Tickets /></el-icon>
          重算任务
        </el-button>
        <el-button @click="openPathAggregation" :loading="pathAggLoading">
          路径聚合
        </el-button>
        <el-button @click="openAnomalies" :loading="anomalyLoading">
          异常会话
        </el-button>
        <el-button @click="handleRebuild" :loading="rebuildLoading">
          <el-icon><Refresh /></el-icon>
          重算会话
        </el-button>
        <el-button class="black-button" @click="loadData" :loading="loading">
          <el-icon><Search /></el-icon>
          查询
        </el-button>
      </div>
    </div>

    <div class="filter-bar">
      <el-select v-model="query.sourceId" placeholder="数据源" clearable filterable style="width: 220px">
        <el-option v-for="source in sources" :key="source.id" :label="source.name" :value="source.id" />
      </el-select>
      <el-date-picker
        v-model="dateRange"
        type="daterange"
        unlink-panels
        value-format="YYYY-MM-DD"
        start-placeholder="开始日期"
        end-placeholder="结束日期"
        style="width: 260px"
      />
      <el-input v-model="query.ip" clearable placeholder="IP" style="width: 180px" />
      <el-input v-model="query.entryUrl" clearable placeholder="入口页" style="width: 220px" />
      <el-input v-model="query.exitUrl" clearable placeholder="退出页" style="width: 220px" />
      <el-select v-model="query.isBounce" clearable placeholder="跳出" style="width: 120px">
        <el-option label="跳出" :value="true" />
        <el-option label="非跳出" :value="false" />
      </el-select>
      <el-select v-model="query.isBot" clearable placeholder="Bot" style="width: 120px">
        <el-option label="Bot" :value="true" />
        <el-option label="正常访客" :value="false" />
      </el-select>
    </div>

    <div class="summary-grid" v-loading="summaryLoading">
      <div class="summary-card">
        <span class="summary-label">会话数</span>
        <strong>{{ formatNumber(summary.sessionCount) }}</strong>
        <span class="summary-sub">访客 {{ formatNumber(summary.visitorCount) }}</span>
      </div>
      <div class="summary-card">
        <span class="summary-label">跳出率</span>
        <strong>{{ summary.bounceRate.toFixed(1) }}%</strong>
        <span class="summary-sub">跳出 {{ formatNumber(summary.bounceCount) }}</span>
      </div>
      <div class="summary-card">
        <span class="summary-label">平均停留</span>
        <strong>{{ formatDuration(summary.avgSessionDuration) }}</strong>
        <span class="summary-sub">页/会话 {{ summary.avgPagesPerSession.toFixed(2) }}</span>
      </div>
      <div class="summary-card">
        <span class="summary-label">新/老访客</span>
        <strong>{{ formatNumber(summary.newVisitorCount) }} / {{ formatNumber(summary.returningVisitorCount) }}</strong>
        <span class="summary-sub">新访客 {{ summary.newVisitorRate.toFixed(1) }}%</span>
      </div>
    </div>

    <div class="table-card">
      <el-table :data="sessions" v-loading="loading" stripe>
        <el-table-column prop="startedAt" label="开始时间" width="170">
          <template #default="{ row }">{{ formatTime(row.startedAt) }}</template>
        </el-table-column>
        <el-table-column prop="ip" label="IP" width="140" />
        <el-table-column prop="entryUrl" label="入口页" min-width="220" show-overflow-tooltip />
        <el-table-column prop="exitUrl" label="退出页" min-width="220" show-overflow-tooltip />
        <el-table-column prop="pageViewCount" label="PV" width="80" />
        <el-table-column prop="requestCount" label="请求" width="90" />
        <el-table-column prop="durationSeconds" label="停留" width="100">
          <template #default="{ row }">{{ formatDuration(row.durationSeconds) }}</template>
        </el-table-column>
        <el-table-column prop="isBounce" label="跳出" width="80">
          <template #default="{ row }">
            <el-tag :type="row.isBounce ? 'warning' : 'success'" size="small">
              {{ row.isBounce ? '是' : '否' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="deviceType" label="设备" width="100" />
        <el-table-column label="操作" width="110" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="openPath(row)">路径</el-button>
          </template>
        </el-table-column>
      </el-table>

      <div class="pagination-wrapper">
        <el-pagination
          v-model:current-page="pagination.page"
          v-model:page-size="pagination.pageSize"
          :page-sizes="[10, 20, 50, 100]"
          layout="total, sizes, prev, pager, next"
          :total="pagination.total"
          @size-change="loadData"
          @current-change="loadData"
        />
      </div>
    </div>

    <el-drawer v-model="pathVisible" title="会话访问路径" size="620px">
      <div v-if="currentSession" class="drawer-session-info">
        <div>{{ currentSession.ip || '-' }}</div>
        <div>{{ formatTime(currentSession.startedAt) }} - {{ formatTime(currentSession.lastSeenAt) }}</div>
      </div>
      <el-timeline v-loading="pathLoading">
        <el-timeline-item
          v-for="item in sessionPath"
          :key="item.factId"
          :timestamp="formatTime(item.time)"
        >
          <div class="path-item">
            <div class="path-main">
              <el-tag size="small">{{ item.method }}</el-tag>
              <span class="path-url">{{ item.url }}</span>
            </div>
            <div class="path-meta">
              <span>状态 {{ item.status }}</span>
              <span>{{ item.requestTime.toFixed(3) }}s</span>
              <span>{{ item.requestType || '-' }}</span>
            </div>
          </div>
        </el-timeline-item>
      </el-timeline>
      <el-empty v-if="!pathLoading && sessionPath.length === 0" description="暂无访问路径" />
    </el-drawer>

    <el-drawer v-model="jobsVisible" title="会话重算任务" size="760px">
      <el-table :data="jobs" v-loading="jobsLoading" stripe>
        <el-table-column prop="id" label="任务 ID" width="90" />
        <el-table-column prop="status" label="状态" width="100">
          <template #default="{ row }">
            <el-tag :type="jobStatusType(row.status)" size="small">{{ jobStatusText(row.status) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="factRows" label="扫描日志" width="100" />
        <el-table-column prop="updatedFactRows" label="回写日志" width="100" />
        <el-table-column prop="sessionRows" label="会话" width="90" />
        <el-table-column prop="visitorRows" label="访客" width="90" />
        <el-table-column prop="startedAt" label="开始时间" width="170">
          <template #default="{ row }">{{ formatTime(row.startedAt) }}</template>
        </el-table-column>
        <el-table-column prop="finishedAt" label="结束时间" width="170">
          <template #default="{ row }">{{ formatTime(row.finishedAt) }}</template>
        </el-table-column>
        <el-table-column prop="errorMessage" label="错误" min-width="180" show-overflow-tooltip />
      </el-table>
      <div class="pagination-wrapper">
        <el-pagination
          v-model:current-page="jobPagination.page"
          v-model:page-size="jobPagination.pageSize"
          :page-sizes="[10, 20, 50]"
          layout="total, sizes, prev, pager, next"
          :total="jobPagination.total"
          @size-change="loadJobs"
          @current-change="loadJobs"
        />
      </div>
    </el-drawer>

    <el-drawer v-model="pathAggVisible" title="会话路径聚合" size="720px">
      <el-table :data="pathAggregations" v-loading="pathAggLoading" stripe>
        <el-table-column prop="path" label="路径" min-width="420" show-overflow-tooltip />
        <el-table-column prop="sessionCount" label="会话数" width="110" align="right" />
        <el-table-column prop="stepCount" label="步数" width="90" align="right" />
      </el-table>
    </el-drawer>

    <el-drawer v-model="anomalyVisible" title="异常会话" size="820px">
      <el-table :data="anomalySessions" v-loading="anomalyLoading" stripe>
        <el-table-column prop="sessionId" label="Session" min-width="180" show-overflow-tooltip />
        <el-table-column prop="requestCount" label="请求" width="90" align="right" />
        <el-table-column prop="status4xx" label="4xx" width="80" align="right" />
        <el-table-column prop="status5xx" label="5xx" width="80" align="right" />
        <el-table-column prop="slowCount" label="慢请求" width="90" align="right" />
        <el-table-column prop="maxRequestSec" label="最大耗时" width="110" align="right">
          <template #default="{ row }">{{ Number(row.maxRequestSec || 0).toFixed(3) }}s</template>
        </el-table-column>
        <el-table-column prop="firstSeenAt" label="首次" width="170">
          <template #default="{ row }">{{ formatTime(row.firstSeenAt) }}</template>
        </el-table-column>
        <el-table-column prop="lastSeenAt" label="最近" width="170">
          <template #default="{ row }">{{ formatTime(row.lastSeenAt) }}</template>
        </el-table-column>
      </el-table>
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Refresh, Search, Tickets, User } from '@element-plus/icons-vue'
import {
  getNginxSources,
  getNginxSessionSummary,
  getNginxSessions,
  getNginxSessionPath,
  rebuildNginxSessions,
  getNginxSessionRebuildJobs,
  getNginxSessionPathAggregation,
  getNginxAnomalySessions,
  type NginxAnomalySession,
  type NginxSessionPathAggregation,
  type NginxSource,
  type NginxSessionRebuildJob,
  type NginxSessionItem,
  type NginxSessionPathItem,
  type NginxSessionSummary,
} from '@/api/nginx'

const loading = ref(false)
const summaryLoading = ref(false)
const rebuildLoading = ref(false)
const jobsLoading = ref(false)
const pathAggLoading = ref(false)
const anomalyLoading = ref(false)
const pathLoading = ref(false)
const pathVisible = ref(false)
const jobsVisible = ref(false)
const pathAggVisible = ref(false)
const anomalyVisible = ref(false)
const sources = ref<NginxSource[]>([])
const sessions = ref<NginxSessionItem[]>([])
const sessionPath = ref<NginxSessionPathItem[]>([])
const jobs = ref<NginxSessionRebuildJob[]>([])
const pathAggregations = ref<NginxSessionPathAggregation[]>([])
const anomalySessions = ref<NginxAnomalySession[]>([])
const currentSession = ref<NginxSessionItem | null>(null)
const dateRange = ref<string[]>([])

const query = ref({
  sourceId: undefined as number | undefined,
  ip: '',
  entryUrl: '',
  exitUrl: '',
  isBounce: undefined as boolean | undefined,
  isBot: undefined as boolean | undefined,
})

const pagination = ref({
  page: 1,
  pageSize: 20,
  total: 0,
})

const jobPagination = ref({
  page: 1,
  pageSize: 10,
  total: 0,
})

const emptySummary = (): NginxSessionSummary => ({
  sourceId: 0,
  startTime: '',
  endTime: '',
  sessionCount: 0,
  visitorCount: 0,
  newVisitorCount: 0,
  returningVisitorCount: 0,
  newVisitorRate: 0,
  returningVisitorRate: 0,
  bounceCount: 0,
  bounceRate: 0,
  avgSessionDuration: 0,
  avgPagesPerSession: 0,
  totalPageViews: 0,
  totalSessionRequests: 0,
  trackedFactCount: 0,
  untrackedFactCount: 0,
  sessionEnabledSourceCount: 0,
})

const summary = ref<NginxSessionSummary>(emptySummary())

const buildParams = () => {
  const params: any = {
    sourceId: query.value.sourceId,
    ip: query.value.ip || undefined,
    entryUrl: query.value.entryUrl || undefined,
    exitUrl: query.value.exitUrl || undefined,
    isBounce: query.value.isBounce,
    isBot: query.value.isBot,
  }
  if (dateRange.value?.length === 2) {
    params.startDate = dateRange.value[0]
    params.endDate = dateRange.value[1]
  }
  return params
}

const loadSources = async () => {
  const res = await getNginxSources({ pageSize: 100 })
  sources.value = res?.list || []
  if (!query.value.sourceId && sources.value.length > 0) {
    query.value.sourceId = sources.value[0].id
  }
}

const loadSummary = async () => {
  if (!query.value.sourceId) {
    summary.value = emptySummary()
    return
  }
  summaryLoading.value = true
  try {
    summary.value = await getNginxSessionSummary(buildParams()) || emptySummary()
  } finally {
    summaryLoading.value = false
  }
}

const loadData = async () => {
  loading.value = true
  try {
    const res = await getNginxSessions({
      ...buildParams(),
      page: pagination.value.page,
      pageSize: pagination.value.pageSize,
    })
    sessions.value = res?.list || []
    pagination.value.total = res?.total || 0
    await loadSummary()
  } catch (error) {
    console.error('获取会话列表失败:', error)
    ElMessage.error('获取会话列表失败')
  } finally {
    loading.value = false
  }
}

const handleRebuild = async () => {
  if (!query.value.sourceId) {
    ElMessage.warning('请先选择数据源')
    return
  }
  rebuildLoading.value = true
  try {
    const payload = {
      sourceId: query.value.sourceId,
      startDate: dateRange.value?.[0],
      endDate: dateRange.value?.[1],
    }
    const preview: any = await rebuildNginxSessions({
      ...payload,
      dryRun: true,
    })
    await ElMessageBox.confirm(
      `将扫描 ${formatNumber(preview?.factRows || 0)} 行访问日志，时间范围从 ${formatTime(preview?.scanStartTime)} 到 ${formatTime(preview?.endTime)}。确认执行会话重算？`,
      '确认重算会话',
      {
        confirmButtonText: '执行重算',
        cancelButtonText: '取消',
        type: 'warning',
      }
    )
    await rebuildNginxSessions(payload)
    ElMessage.success('会话重算完成')
    await loadJobs()
    await loadData()
  } catch (error) {
    if (error === 'cancel' || error === 'close') return
    console.error('会话重算失败:', error)
    ElMessage.error('会话重算失败')
  } finally {
    rebuildLoading.value = false
  }
}

const loadJobs = async () => {
  jobsLoading.value = true
  try {
    const res = await getNginxSessionRebuildJobs({
      sourceId: query.value.sourceId,
      page: jobPagination.value.page,
      pageSize: jobPagination.value.pageSize,
    })
    jobs.value = res?.list || []
    jobPagination.value.total = res?.total || 0
  } catch (error) {
    console.error('获取会话重算任务失败:', error)
    ElMessage.error('获取会话重算任务失败')
  } finally {
    jobsLoading.value = false
  }
}

const openJobs = async () => {
  jobsVisible.value = true
  await loadJobs()
}

const openPath = async (row: NginxSessionItem) => {
  currentSession.value = row
  pathVisible.value = true
  pathLoading.value = true
  try {
    sessionPath.value = await getNginxSessionPath(row.id) || []
  } catch (error) {
    console.error('获取会话路径失败:', error)
    sessionPath.value = []
  } finally {
    pathLoading.value = false
  }
}

const openPathAggregation = async () => {
  if (!query.value.sourceId) {
    ElMessage.warning('请先选择数据源')
    return
  }
  pathAggVisible.value = true
  pathAggLoading.value = true
  try {
    const res = await getNginxSessionPathAggregation({ ...buildParams(), limit: 30 })
    pathAggregations.value = res?.list || []
  } catch (error) {
    console.error('获取路径聚合失败:', error)
    ElMessage.error('获取路径聚合失败')
  } finally {
    pathAggLoading.value = false
  }
}

const openAnomalies = async () => {
  if (!query.value.sourceId) {
    ElMessage.warning('请先选择数据源')
    return
  }
  anomalyVisible.value = true
  anomalyLoading.value = true
  try {
    const res = await getNginxAnomalySessions({ ...buildParams(), requestThreshold: 100, slowThreshold: 1 })
    anomalySessions.value = res?.list || []
  } catch (error) {
    console.error('获取异常会话失败:', error)
    ElMessage.error('获取异常会话失败')
  } finally {
    anomalyLoading.value = false
  }
}

const formatNumber = (num: number) => {
  if (!num) return '0'
  if (num >= 1000000) return `${(num / 1000000).toFixed(1)}M`
  if (num >= 1000) return `${(num / 1000).toFixed(1)}K`
  return String(num)
}

const formatDuration = (seconds: number) => {
  if (!seconds) return '0s'
  if (seconds < 60) return `${seconds.toFixed(0)}s`
  const minutes = Math.floor(seconds / 60)
  const rest = Math.floor(seconds % 60)
  if (minutes < 60) return `${minutes}m ${rest}s`
  const hours = Math.floor(minutes / 60)
  return `${hours}h ${minutes % 60}m`
}

const formatTime = (time?: string) => {
  if (!time) return '-'
  return new Date(time).toLocaleString('zh-CN')
}

const jobStatusText = (status: string) => {
  const map: Record<string, string> = {
    running: '执行中',
    success: '成功',
    failed: '失败',
  }
  return map[status] || status || '-'
}

const jobStatusType = (status: string) => {
  const map: Record<string, 'success' | 'warning' | 'danger' | 'info'> = {
    running: 'warning',
    success: 'success',
    failed: 'danger',
  }
  return map[status] || 'info'
}

onMounted(async () => {
  await loadSources()
  await loadData()
  await loadJobs()
})
</script>

<style scoped>
.nginx-session-container {
  padding: 0;
}

.page-header,
.filter-bar,
.table-card {
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
}

.page-header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  margin-bottom: 12px;
  padding: 16px 20px;
}

.page-title-group {
  display: flex;
  gap: 16px;
}

.page-title-icon {
  width: 48px;
  height: 48px;
  background: #000;
  border-radius: 8px;
  color: #d4af37;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 22px;
}

.page-title {
  margin: 0;
  font-size: 20px;
  font-weight: 600;
  color: #303133;
}

.page-subtitle {
  margin: 4px 0 0;
  font-size: 13px;
  color: #909399;
}

.header-actions,
.filter-bar {
  display: flex;
  align-items: center;
  gap: 12px;
}

.filter-bar {
  padding: 14px 16px;
  margin-bottom: 12px;
  flex-wrap: wrap;
}

.black-button {
  background: #000;
  border-color: #000;
  color: #fff;
}

.summary-grid {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 12px;
  margin-bottom: 12px;
}

.summary-card {
  background: #fff;
  border-radius: 8px;
  padding: 16px 18px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  border: 1px solid #f0f0f0;
}

.summary-label,
.summary-sub {
  display: block;
  font-size: 12px;
  color: #909399;
}

.summary-card strong {
  display: block;
  margin: 8px 0;
  font-size: 24px;
  color: #303133;
}

.table-card {
  padding: 12px;
}

.pagination-wrapper {
  display: flex;
  justify-content: flex-end;
  padding-top: 12px;
}

.drawer-session-info {
  padding: 12px 14px;
  margin-bottom: 16px;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  color: #606266;
  background: #fafafa;
}

.path-main {
  display: flex;
  align-items: center;
  gap: 8px;
}

.path-url {
  color: #303133;
  word-break: break-all;
}

.path-meta {
  display: flex;
  gap: 12px;
  margin-top: 6px;
  font-size: 12px;
  color: #909399;
}
</style>
