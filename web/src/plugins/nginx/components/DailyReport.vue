<template>
  <div class="nginx-daily-report-container">
    <!-- 页面标题和操作按钮 -->
    <div class="page-header">
      <div class="page-title-group">
        <div class="page-title-icon">
          <el-icon><Calendar /></el-icon>
        </div>
        <div>
          <h2 class="page-title">数据日报</h2>
          <p class="page-subtitle">查看 Nginx 每日统计数据汇总</p>
        </div>
      </div>
      <div class="header-actions">
        <el-button @click="openSubscriptions">
          <el-icon style="margin-right: 6px;"><Message /></el-icon>
          报表订阅
        </el-button>
        <el-button @click="exportToPDF" :loading="exporting" type="primary">
          <el-icon style="margin-right: 6px;"><Download /></el-icon>
          导出PDF
        </el-button>
        <el-button @click="refreshData" :loading="refreshing">
          <el-icon style="margin-right: 6px;"><Refresh /></el-icon>
          刷新
        </el-button>
      </div>
    </div>

    <!-- 筛选条件 -->
    <div class="search-bar">
      <div class="search-inputs">
        <el-select v-model="filterForm.sourceId" placeholder="选择数据源" clearable class="search-input">
          <el-option
            v-for="source in sources"
            :key="source.id"
            :label="source.name"
            :value="source.id"
          />
        </el-select>
        <el-select v-model="filterForm.host" placeholder="域名维度" clearable filterable class="search-input">
          <el-option v-for="domain in domainOptions" :key="domain.host" :label="domain.host" :value="domain.host" />
        </el-select>
        <el-date-picker
          v-model="filterForm.dateRange"
          type="daterange"
          range-separator="至"
          start-placeholder="开始日期"
          end-placeholder="结束日期"
          value-format="YYYY-MM-DD"
          class="date-picker"
        />
      </div>
      <div class="search-actions">
        <el-button class="black-button" @click="loadData">查询</el-button>
        <el-button class="reset-btn" @click="handleReset">重置</el-button>
      </div>
    </div>

    <el-alert
      v-if="showRequestTimingNotice"
      class="timing-alert"
      title="当前日报范围未采集 request_time，平均响应时间不可用"
      type="warning"
      show-icon
      :closable="false"
    />

    <!-- 导出内容区域（PDF只导出这部分） -->
    <div ref="reportContainerRef" class="export-content">
      <!-- 表格 -->
      <div class="table-wrapper">
      <el-table :data="tableData" v-loading="loading" class="modern-table" :header-cell-style="{ fontWeight: '600', color: '#303133', backgroundColor: '#f8f9fa' }">
        <template #empty>
          <el-empty description="暂无数据，请选择日期范围后点击查询或刷新" />
        </template>
        <el-table-column label="日期" prop="date" width="120" align="center">
          <template #default="{ row }">
            <span class="date-cell">{{ formatDate(row.date) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="总请求数" prop="totalRequests" min-width="150" align="right">
          <template #default="{ row }">
            <span class="number-cell">{{ formatNumber(row.totalRequests) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="独立访客" prop="uniqueVisitors" min-width="150" align="right">
          <template #default="{ row }">
            <span class="number-cell">{{ formatNumber(row.uniqueVisitors) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="总带宽" prop="totalBandwidth" min-width="150" align="right">
          <template #default="{ row }">
            <span class="number-cell">{{ formatBytes(row.totalBandwidth) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="平均响应时间" prop="avgResponseTime" min-width="140" align="right">
          <template #default="{ row }">
            <span class="number-cell" :class="{ 'response-missing': !hasRecordedRequestTiming(row) }">
              {{ formatAvgResponseTime(row) }}
            </span>
          </template>
        </el-table-column>
        <el-table-column label="2xx" prop="status2xx" min-width="120" align="center">
          <template #default="{ row }">
            <span class="status-cell status-2xx">{{ formatNumber(row.status2xx) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="3xx" prop="status3xx" min-width="120" align="center">
          <template #default="{ row }">
            <span class="status-cell status-3xx">{{ formatNumber(row.status3xx) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="4xx" prop="status4xx" min-width="120" align="center">
          <template #default="{ row }">
            <span class="status-cell status-4xx">{{ formatNumber(row.status4xx) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="5xx" prop="status5xx" min-width="120" align="center">
          <template #default="{ row }">
            <span class="status-cell status-5xx">{{ formatNumber(row.status5xx) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="错误率" min-width="120" align="right">
          <template #default="{ row }">
            <span :class="getErrorRateClass(row)">{{ calculateErrorRate(row) }}%</span>
          </template>
        </el-table-column>
      </el-table>
    </div>

      <!-- 图表区域 -->
      <div class="chart-card">
        <div class="chart-header">
          <h3 class="chart-title">请求趋势</h3>
        </div>
        <div class="chart-content" ref="trendChartRef"></div>
      </div>
    </div>

    <el-drawer v-model="subscriptionsVisible" title="报表订阅" size="720px">
      <el-form label-position="top" class="subscription-form">
        <div class="subscription-grid">
          <el-form-item label="订阅名称">
            <el-input v-model="subscriptionForm.name" placeholder="例如：生产 Nginx 日报" />
          </el-form-item>
          <el-form-item label="数据源">
            <el-select v-model="subscriptionForm.sourceId" placeholder="请选择数据源" filterable>
              <el-option v-for="source in sources" :key="source.id" :label="source.name" :value="source.id" />
            </el-select>
          </el-form-item>
          <el-form-item label="周期">
            <el-select v-model="subscriptionForm.period">
              <el-option label="日报" value="daily" />
              <el-option label="周报" value="weekly" />
              <el-option label="月报" value="monthly" />
            </el-select>
          </el-form-item>
          <el-form-item label="发送时间">
            <el-time-picker v-model="subscriptionSendTime" format="HH:mm" value-format="HH:mm" style="width: 100%" />
          </el-form-item>
          <el-form-item label="监控通道 ID">
            <el-input v-model="subscriptionForm.channelIds" placeholder="为空使用全部启用通道，多个用逗号分隔" />
          </el-form-item>
          <el-form-item label="附件格式">
            <el-checkbox-group v-model="attachmentFormats">
              <el-checkbox label="txt">TXT</el-checkbox>
              <el-checkbox label="csv">CSV</el-checkbox>
              <el-checkbox label="xlsx">Excel</el-checkbox>
              <el-checkbox label="pdf">PDF</el-checkbox>
            </el-checkbox-group>
          </el-form-item>
          <el-form-item label="失败重试">
            <div class="retry-settings">
              <el-checkbox v-model="subscriptionForm.retryEnabled">启用退避重试</el-checkbox>
              <el-input-number v-model="subscriptionForm.maxRetryCount" :min="1" :max="10" size="small" controls-position="right" />
              <span class="retry-label">次，初始间隔</span>
              <el-input-number v-model="subscriptionForm.retryBackoffMinutes" :min="1" :max="1440" size="small" controls-position="right" />
              <span class="retry-label">分钟</span>
            </div>
          </el-form-item>
          <el-form-item label="状态">
            <el-checkbox v-model="subscriptionForm.enabled">启用订阅</el-checkbox>
          </el-form-item>
        </div>
        <div class="form-actions">
          <el-button class="black-button" :loading="savingSubscription" @click="saveSubscription">
            {{ subscriptionForm.id ? '保存订阅' : '创建订阅' }}
          </el-button>
          <el-button v-if="subscriptionForm.id" @click="resetSubscriptionForm">新建</el-button>
          <el-button @click="loadSubscriptions">刷新</el-button>
        </div>
      </el-form>

      <el-table :data="subscriptions" v-loading="subscriptionLoading" class="modern-table">
        <el-table-column label="名称" prop="name" min-width="150" show-overflow-tooltip />
        <el-table-column label="周期" prop="period" width="80">
          <template #default="{ row }">{{ periodText(row.period) }}</template>
        </el-table-column>
        <el-table-column label="发送时间" prop="sendTime" width="100" />
        <el-table-column label="下次执行" prop="nextRunAt" width="170">
          <template #default="{ row }">{{ formatDateTime(row.nextRunAt) }}</template>
        </el-table-column>
        <el-table-column label="状态" width="90">
          <template #default="{ row }">
            <el-tag :type="row.enabled ? 'success' : 'info'" size="small">{{ row.enabled ? '启用' : '停用' }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="最近错误" prop="lastError" min-width="150" show-overflow-tooltip />
        <el-table-column label="操作" width="180" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="editSubscription(row)">编辑</el-button>
            <el-button link type="primary" @click="runSubscription(row)">立即发送</el-button>
            <el-button link type="danger" @click="deleteSubscription(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>

      <div class="task-title">最近推送任务</div>
      <el-table :data="reportTasks" v-loading="reportTaskLoading" class="modern-table" max-height="260">
        <el-table-column label="时间" prop="startedAt" width="170">
          <template #default="{ row }">{{ formatDateTime(row.startedAt) }}</template>
        </el-table-column>
        <el-table-column label="周期" prop="period" width="80">
          <template #default="{ row }">{{ periodText(row.period) }}</template>
        </el-table-column>
        <el-table-column label="状态" prop="status" width="90" />
        <el-table-column label="重试" width="80">
          <template #default="{ row }">{{ row.retryCount || 0 }}</template>
        </el-table-column>
        <el-table-column label="下次重试" width="170">
          <template #default="{ row }">{{ formatDateTime(row.nextRetryAt) }}</template>
        </el-table-column>
        <el-table-column label="通道" prop="channelSummary" min-width="120" show-overflow-tooltip />
        <el-table-column label="错误" prop="errorMessage" min-width="160" show-overflow-tooltip />
        <el-table-column label="操作" width="160" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="exportReportTask(row, 'txt')">TXT</el-button>
            <el-button link type="primary" @click="exportReportTask(row, 'csv')">CSV</el-button>
            <el-button link type="primary" @click="exportReportTask(row, 'xlsx')">Excel</el-button>
            <el-button link type="primary" @click="exportReportTask(row, 'pdf')">PDF</el-button>
            <el-button link type="warning" @click="retryReportTask(row)" :disabled="row.status === 'running'">重试</el-button>
          </template>
        </el-table-column>
      </el-table>

      <div class="task-title">订阅审计</div>
      <el-table :data="subscriptionAudits" v-loading="auditLoading" class="modern-table" max-height="220">
        <el-table-column label="时间" prop="createdAt" width="170">
          <template #default="{ row }">{{ formatDateTime(row.createdAt) }}</template>
        </el-table-column>
        <el-table-column label="动作" prop="action" width="90" />
        <el-table-column label="订阅ID" prop="subscriptionId" width="90" />
        <el-table-column label="用户ID" prop="userId" width="90" />
        <el-table-column label="变更后" prop="after" min-width="220" show-overflow-tooltip />
      </el-table>
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, onMounted, onUnmounted, nextTick } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Calendar, Download, Message, Refresh } from '@element-plus/icons-vue'
import * as echarts from 'echarts'
import {
  collectNginxLogs,
  createNginxReportSubscription,
  deleteNginxReportSubscription,
  exportNginxReportTask,
  getNginxDailyReport,
  getNginxReportSubscriptions,
  getNginxReportSubscriptionAudits,
  getNginxReportTasks,
  getNginxSources,
  getNginxTopDomains,
  retryNginxReportTask,
  runNginxReportSubscription,
  updateNginxReportSubscription,
  type NginxDailyStats,
  type NginxReportSubscription,
  type NginxReportSubscriptionAudit,
  type NginxReportTask,
  type NginxSource,
  type NginxTopDomain,
} from '@/api/nginx'

const loading = ref(false)
const exporting = ref(false)
const refreshing = ref(false)
const subscriptionsVisible = ref(false)
const subscriptionLoading = ref(false)
const savingSubscription = ref(false)
const reportTaskLoading = ref(false)
const auditLoading = ref(false)
const sources = ref<NginxSource[]>([])
const domainOptions = ref<NginxTopDomain[]>([])
const tableData = ref<NginxDailyStats[]>([])
const subscriptions = ref<NginxReportSubscription[]>([])
const reportTasks = ref<NginxReportTask[]>([])
const subscriptionAudits = ref<NginxReportSubscriptionAudit[]>([])
const filterForm = ref({
  sourceId: undefined as number | undefined,
  host: '',
  dateRange: [] as string[],
})

const subscriptionSendTime = ref('09:00')
const attachmentFormats = ref<string[]>(['txt', 'csv'])
const subscriptionForm = ref<NginxReportSubscription>({
  name: 'Nginx 日报',
  sourceId: 0,
  period: 'daily',
  sendTime: '09:00',
  channelIds: '',
  attachmentFormats: 'txt,csv',
  retryEnabled: true,
  maxRetryCount: 3,
  retryBackoffMinutes: 5,
  enabled: true,
})

const trendChartRef = ref<HTMLElement | null>(null)
const reportContainerRef = ref<HTMLElement | null>(null)
let trendChart: echarts.ECharts | null = null

// sessionStorage key
const STORAGE_KEY = 'nginx-daily-report-state'
const STORAGE_DATA_KEY = 'nginx-daily-report-data'
const STORAGE_DATA_VERSION = 2

const showRequestTimingNotice = computed(() => {
  return tableData.value.some(row => row.totalRequests > 0 && row.requestTimingAvailable === false)
})

// 从 sessionStorage 恢复状态
const restoreState = () => {
  try {
    const saved = sessionStorage.getItem(STORAGE_KEY)
    if (saved) {
      return JSON.parse(saved)
    }
  } catch (e) {
    console.error('恢复状态失败:', e)
  }
  return null
}

// 保存状态到 sessionStorage
const saveState = (state: any) => {
  try {
    sessionStorage.setItem(STORAGE_KEY, JSON.stringify(state))
  } catch (e) {
    console.error('保存状态失败:', e)
  }
}

// 从 sessionStorage 恢复缓存数据
const restoreCachedData = () => {
  try {
    if (!filterForm.value.sourceId) return null
    const key = `${STORAGE_DATA_KEY}-${filterForm.value.sourceId}`
    const saved = sessionStorage.getItem(key)
    if (saved) {
      const data = JSON.parse(saved)
      if (data.version !== STORAGE_DATA_VERSION) {
        return null
      }
      // 检查缓存时间戳，如果数据是当前会话的，则使用
      if (data.timestamp && Date.now() - data.timestamp < 24 * 60 * 60 * 1000) {
        return data
      }
    }
  } catch (e) {
    console.error('恢复缓存数据失败:', e)
  }
  return null
}

// 保存数据到 sessionStorage
const saveCachedData = () => {
  try {
    if (!filterForm.value.sourceId) return
    const key = `${STORAGE_DATA_KEY}-${filterForm.value.sourceId}`
    const data = {
      version: STORAGE_DATA_VERSION,
      timestamp: Date.now(),
      sourceId: filterForm.value.sourceId,
      host: filterForm.value.host,
      dateRange: filterForm.value.dateRange,
      tableData: tableData.value,
    }
    sessionStorage.setItem(key, JSON.stringify(data))
  } catch (e) {
    console.error('保存缓存数据失败:', e)
  }
}

// 格式化日期
const formatDate = (dateStr: string) => {
  if (!dateStr) return ''
  // 处理 "2026-01-30" 或 "2026-01-30T00:00:00+08:00" 格式
  const dateOnly = dateStr.split('T')[0]
  return dateOnly
}

const formatDateTime = (value?: string) => {
  if (!value) return '-'
  return new Date(value).toLocaleString('zh-CN')
}

// 格式化数字
const formatNumber = (num: number) => {
  if (num >= 1000000) {
    return (num / 1000000).toFixed(1) + 'M'
  } else if (num >= 1000) {
    return (num / 1000).toFixed(1) + 'K'
  }
  return num.toString()
}

// 格式化字节
const formatBytes = (bytes: number) => {
  if (bytes === 0) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
}

const hasRecordedRequestTiming = (row: NginxDailyStats) => {
  return row.requestTimingAvailable !== false || Number(row.avgResponseTime || 0) > 0
}

const formatAvgResponseTime = (row: NginxDailyStats) => {
  if (!hasRecordedRequestTiming(row)) {
    return '未记录'
  }
  return `${Number(row.avgResponseTime || 0).toFixed(2)}s`
}

// 计算错误率
const calculateErrorRate = (row: NginxDailyStats) => {
  const total = row.status2xx + row.status3xx + row.status4xx + row.status5xx
  if (total === 0) return '0'
  const errors = row.status4xx + row.status5xx
  return ((errors / total) * 100).toFixed(2)
}

// 获取错误率样式
const getErrorRateClass = (row: NginxDailyStats) => {
  const rate = parseFloat(calculateErrorRate(row))
  if (rate < 1) return 'error-rate-low'
  if (rate < 5) return 'error-rate-medium'
  return 'error-rate-high'
}

// 加载数据源列表
const loadSources = async () => {
  try {
    const res = await getNginxSources({ status: 1 })
    // request.ts 拦截器已解包响应
    sources.value = res.list || res || []

    // 恢复之前保存的状态
    const savedState = restoreState()
    if (savedState) {
      // 恢复日期范围
      if (savedState.dateRange && savedState.dateRange.length === 2) {
        filterForm.value.dateRange = savedState.dateRange
      }
      // 恢复数据源（如果还在列表中）
      if (savedState.sourceId && sources.value.some((s: NginxSource) => s.id === savedState.sourceId)) {
        filterForm.value.sourceId = savedState.sourceId
      } else if (sources.value.length > 0) {
        // 没有保存的状态或数据源不存在，选择第一个数据源
        filterForm.value.sourceId = sources.value[0].id
      }
      filterForm.value.host = savedState.host || ''
    } else if (sources.value.length > 0 && !filterForm.value.sourceId) {
      // 首次进入，自动选择第一个数据源
      filterForm.value.sourceId = sources.value[0].id
    }

    // 尝试从缓存恢复数据（缓存键包含数据源ID）
    const cachedData = restoreCachedData()
    if (cachedData) {
      // 使用缓存数据
      tableData.value = cachedData.tableData || []
      await nextTick()
      initTrendChart()
      ElMessage.success('已加载缓存数据')
    }
    // 没有缓存时不自动加载，等用户手动点击刷新
  } catch (error) {
    console.error('获取数据源列表失败:', error)
  }
}

// 加载数据
const loadData = async () => {
  loading.value = true
  try {
    await loadDomainOptions()
    const params: any = {}
    if (filterForm.value.sourceId) {
      params.sourceId = filterForm.value.sourceId
    }
    if (filterForm.value.host) {
      params.host = filterForm.value.host
    }
    // 如果没有选择日期范围，默认查询今天
    if (filterForm.value.dateRange?.length === 2) {
      params.startDate = filterForm.value.dateRange[0]
      params.endDate = filterForm.value.dateRange[1]
    } else {
      const today = new Date().toISOString().split('T')[0]
      params.startDate = today
      params.endDate = today
    }

    const res = await getNginxDailyReport(params)
    // request.ts 拦截器已解包响应，直接返回数组
    tableData.value = res || []
    await nextTick()
    initTrendChart()

    // 保存状态（保存用户实际选择的日期范围，不是默认值）
    saveState({
      sourceId: filterForm.value.sourceId,
      host: filterForm.value.host,
      dateRange: filterForm.value.dateRange,
    })

    // 保存数据到缓存
    saveCachedData()

    if (tableData.value.length === 0) {
      ElMessage.warning('该日期范围内暂无数据')
    } else {
      ElMessage.success('数据加载成功')
    }
  } catch (error) {
    console.error('获取日报数据失败:', error)
    ElMessage.error('获取日报数据失败')
  } finally {
    loading.value = false
  }
}

// 刷新数据（先采集日志再加载数据）
const refreshData = async () => {
  if (!filterForm.value.sourceId) {
    ElMessage.warning('请选择数据源')
    return
  }

  refreshing.value = true
  try {
    // 先触发日志采集
    ElMessage.info('正在采集日志...')
    await collectNginxLogs(filterForm.value.sourceId)
    ElMessage.success('日志采集完成，正在加载数据...')

    // 采集完成后加载数据
    await loadData()
  } catch (error) {
    console.error('采集日志失败:', error)
    ElMessage.error('采集日志失败')
  } finally {
    refreshing.value = false
  }
}

// 重置筛选
const handleReset = () => {
  filterForm.value = {
    sourceId: sources.value.length > 0 ? sources.value[0].id : undefined,
    host: '',
    dateRange: [],
  }
  // 清除保存的状态
  saveState({
    sourceId: filterForm.value.sourceId,
    dateRange: filterForm.value.dateRange,
  })
  loadData()
}

const openSubscriptions = async () => {
  subscriptionForm.value.sourceId = filterForm.value.sourceId || sources.value[0]?.id || 0
  subscriptionsVisible.value = true
  await Promise.all([loadSubscriptions(), loadReportTasks(), loadSubscriptionAudits()])
}

const loadSubscriptions = async () => {
  subscriptionLoading.value = true
  try {
    const res = await getNginxReportSubscriptions({ sourceId: filterForm.value.sourceId, page: 1, pageSize: 50 })
    subscriptions.value = res?.list || []
  } catch (error) {
    console.error('获取报表订阅失败:', error)
    ElMessage.error('获取报表订阅失败')
  } finally {
    subscriptionLoading.value = false
  }
}

const loadReportTasks = async () => {
  reportTaskLoading.value = true
  try {
    const res = await getNginxReportTasks({ sourceId: filterForm.value.sourceId, page: 1, pageSize: 20 })
    reportTasks.value = res?.list || []
  } catch (error) {
    console.error('获取报表任务失败:', error)
  } finally {
    reportTaskLoading.value = false
  }
}

const loadSubscriptionAudits = async () => {
  auditLoading.value = true
  try {
    const res = await getNginxReportSubscriptionAudits({ sourceId: filterForm.value.sourceId, page: 1, pageSize: 20 })
    subscriptionAudits.value = res?.list || []
  } catch (error) {
    console.error('获取报表订阅审计失败:', error)
  } finally {
    auditLoading.value = false
  }
}

const loadDomainOptions = async () => {
  if (!filterForm.value.sourceId) {
    domainOptions.value = []
    return
  }
  try {
    const params: any = { sourceId: filterForm.value.sourceId, limit: 100 }
    if (filterForm.value.dateRange?.length === 2) {
      params.startTime = `${filterForm.value.dateRange[0]} 00:00:00`
      params.endTime = `${filterForm.value.dateRange[1]} 23:59:59`
    }
    domainOptions.value = await getNginxTopDomains(params) || []
    if (filterForm.value.host && !domainOptions.value.some(item => item.host === filterForm.value.host)) {
      filterForm.value.host = ''
    }
  } catch (error) {
    console.error('获取域名选项失败:', error)
    domainOptions.value = []
  }
}

const saveSubscription = async () => {
  if (!subscriptionForm.value.sourceId) {
    ElMessage.warning('请选择数据源')
    return
  }
  if (!subscriptionForm.value.name.trim()) {
    ElMessage.warning('请填写订阅名称')
    return
  }
  savingSubscription.value = true
  try {
    const payload = {
      ...subscriptionForm.value,
      sendTime: subscriptionSendTime.value || '09:00',
      attachmentFormats: attachmentFormats.value.join(',') || 'txt,csv',
    }
    if (subscriptionForm.value.id) {
      await updateNginxReportSubscription(subscriptionForm.value.id, payload)
      ElMessage.success('报表订阅已更新')
    } else {
      await createNginxReportSubscription(payload)
      ElMessage.success('报表订阅已创建')
    }
    resetSubscriptionForm()
    await Promise.all([loadSubscriptions(), loadSubscriptionAudits()])
  } catch (error) {
    console.error('保存报表订阅失败:', error)
    ElMessage.error('保存报表订阅失败')
  } finally {
    savingSubscription.value = false
  }
}

const resetSubscriptionForm = () => {
  subscriptionForm.value = {
    name: 'Nginx 日报',
    sourceId: filterForm.value.sourceId || sources.value[0]?.id || 0,
    period: 'daily',
    sendTime: '09:00',
    channelIds: '',
    attachmentFormats: 'txt,csv',
    retryEnabled: true,
    maxRetryCount: 3,
    retryBackoffMinutes: 5,
    enabled: true,
  }
  subscriptionSendTime.value = '09:00'
  attachmentFormats.value = ['txt', 'csv']
}

const editSubscription = (row: NginxReportSubscription) => {
  subscriptionForm.value = { ...row }
  subscriptionSendTime.value = row.sendTime || '09:00'
  attachmentFormats.value = (row.attachmentFormats || 'txt,csv').split(',').filter(Boolean)
}

const deleteSubscription = async (row: NginxReportSubscription) => {
  if (!row.id) return
  try {
    await ElMessageBox.confirm(`确定删除报表订阅「${row.name}」吗？`, '删除确认', {
      confirmButtonText: '删除',
      cancelButtonText: '取消',
      type: 'warning',
    })
    await deleteNginxReportSubscription(row.id)
    ElMessage.success('报表订阅已删除')
    if (subscriptionForm.value.id === row.id) resetSubscriptionForm()
    await loadSubscriptions()
  } catch (error: any) {
    if (error !== 'cancel') {
      console.error('删除报表订阅失败:', error)
      ElMessage.error('删除报表订阅失败')
    }
  }
}

const runSubscription = async (row: NginxReportSubscription) => {
  if (!row.id) return
  try {
    await runNginxReportSubscription(row.id)
    ElMessage.success('报表已发送')
    await Promise.all([loadSubscriptions(), loadReportTasks(), loadSubscriptionAudits()])
  } catch (error) {
    console.error('发送报表失败:', error)
    ElMessage.error('发送报表失败')
  }
}

const retryReportTask = async (row: NginxReportTask) => {
  try {
    await retryNginxReportTask(row.id)
    ElMessage.success('报表任务已重试')
    await Promise.all([loadSubscriptions(), loadReportTasks()])
  } catch (error) {
    console.error('重试报表任务失败:', error)
    ElMessage.error('重试报表任务失败')
  }
}

const exportReportTask = async (row: NginxReportTask, format: 'txt' | 'csv' | 'xlsx' | 'pdf') => {
  try {
    const blob = await exportNginxReportTask(row.id, format)
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = `nginx-report-${row.id}.${format}`
    link.click()
    URL.revokeObjectURL(url)
  } catch (error) {
    console.error('导出报表附件失败:', error)
    ElMessage.error('导出报表附件失败')
  }
}

const periodText = (period: string) => {
  const map: Record<string, string> = { daily: '日报', weekly: '周报', monthly: '月报' }
  return map[period] || period
}

// 初始化趋势图表
const initTrendChart = () => {
  if (!trendChartRef.value) return

  if (trendChart) {
    trendChart.dispose()
  }

  trendChart = echarts.init(trendChartRef.value)
  const data = [...tableData.value].reverse()

  const option = {
    tooltip: {
      trigger: 'axis',
      axisPointer: {
        type: 'cross',
      },
    },
    legend: {
      data: ['请求数', '访客数'],
    },
    grid: {
      left: '3%',
      right: '4%',
      bottom: '3%',
      containLabel: true,
    },
    xAxis: {
      type: 'category',
      boundaryGap: false,
      data: data.map(item => formatDate(item.date)),
    },
    yAxis: [
      {
        type: 'value',
        name: '请求数',
      },
      {
        type: 'value',
        name: '访客数',
      },
    ],
    series: [
      {
        name: '请求数',
        type: 'line',
        smooth: true,
        data: data.map(item => item.totalRequests),
        lineStyle: { color: '#d4af37' },
        itemStyle: { color: '#d4af37' },
        areaStyle: {
          color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: 'rgba(212, 175, 55, 0.3)' },
            { offset: 1, color: 'rgba(212, 175, 55, 0.1)' }
          ])
        },
      },
      {
        name: '访客数',
        type: 'line',
        smooth: true,
        yAxisIndex: 1,
        data: data.map(item => item.uniqueVisitors),
        lineStyle: { color: '#67c23a' },
        itemStyle: { color: '#67c23a' },
      },
    ],
  }

  trendChart.setOption(option)
}

// 监听窗口大小变化
const handleResize = () => {
  trendChart?.resize()
}

// 导出PDF
const exportToPDF = async () => {
  if (tableData.value.length === 0) {
    ElMessage.warning('暂无数据可导出')
    return
  }

  if (!reportContainerRef.value) {
    ElMessage.error('页面元素未找到')
    return
  }

  exporting.value = true

  try {
    // 动态导入
    const { jsPDF } = await import('jspdf')
    const html2canvas = (await import('html2canvas')).default

    // 获取数据源名称
    const currentSource = sources.value.find(s => s.id === filterForm.value.sourceId)
    const sourceName = currentSource?.name || '全部数据源'

    // 使用 html2canvas 截图
    const canvas = await html2canvas(reportContainerRef.value, {
      scale: 2, // 提高清晰度
      useCORS: true,
      allowTaint: true,
      backgroundColor: '#f5f7fa',
      logging: false,
    })

    // 创建PDF文档 (A4横向)
    const doc = new jsPDF({
      orientation: 'landscape',
      unit: 'mm',
      format: 'a4'
    })

    const pageWidth = doc.internal.pageSize.getWidth()
    const pageHeight = doc.internal.pageSize.getHeight()

    // 计算图片在PDF中的尺寸（保持宽高比）
    const imgWidth = pageWidth - 20 // 左右各留10mm边距
    const imgHeight = (canvas.height * imgWidth) / canvas.width

    // 将截图添加到PDF
    const imgData = canvas.toDataURL('image/png')

    // 如果图片高度超过一页，需要分页
    let yPosition = 10
    let remainingHeight = imgHeight

    while (remainingHeight > 0) {
      const currentPageHeight = Math.min(remainingHeight, pageHeight - 20)

      // 计算裁剪区域
      const sourceY = (imgHeight - remainingHeight) * (canvas.height / imgHeight)
      const sourceHeight = currentPageHeight * (canvas.height / imgHeight)

      // 创建临时canvas用于裁剪
      const tempCanvas = document.createElement('canvas')
      tempCanvas.width = canvas.width
      tempCanvas.height = sourceHeight
      const tempCtx = tempCanvas.getContext('2d')

      if (tempCtx) {
        tempCtx.drawImage(
          canvas,
          0, sourceY, canvas.width, sourceHeight,
          0, 0, canvas.width, sourceHeight
        )

        const pageImgData = tempCanvas.toDataURL('image/png')
        doc.addImage(pageImgData, 'PNG', 10, yPosition, imgWidth, currentPageHeight)
      }

      remainingHeight -= currentPageHeight

      if (remainingHeight > 0) {
        doc.addPage()
        yPosition = 10
      }
    }

    // 保存PDF
    const fileName = `nginx日报_${sourceName}_${new Date().toISOString().slice(0, 10)}.pdf`
    doc.save(fileName)

    ElMessage.success('导出成功')
  } catch (error) {
    console.error('导出PDF失败:', error)
    ElMessage.error('导出PDF失败，请稍后重试')
  } finally {
    exporting.value = false
  }
}

onMounted(() => {
  loadSources()
  window.addEventListener('resize', handleResize)
})

onUnmounted(() => {
  window.removeEventListener('resize', handleResize)
  trendChart?.dispose()
})
</script>

<style scoped>
.nginx-daily-report-container {
  padding: 0;
  background-color: transparent;
}

/* 页面头部 */
.page-header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  margin-bottom: 12px;
  padding: 16px 20px;
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
}

.page-title-group {
  display: flex;
  align-items: flex-start;
  gap: 16px;
}

.page-title-icon {
  width: 48px;
  height: 48px;
  background: linear-gradient(135deg, #000 0%, #1a1a1a 100%);
  border-radius: 10px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #d4af37;
  font-size: 22px;
  flex-shrink: 0;
  border: 1px solid #d4af37;
}

.page-title {
  margin: 0;
  font-size: 20px;
  font-weight: 600;
  color: #303133;
  line-height: 1.3;
}

.page-subtitle {
  margin: 4px 0 0 0;
  font-size: 13px;
  color: #909399;
  line-height: 1.4;
}

.header-actions {
  display: flex;
  gap: 12px;
  align-items: center;
}

/* 搜索栏 */
.search-bar {
  margin-bottom: 12px;
  padding: 12px 16px;
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 16px;
}

.search-inputs {
  display: flex;
  gap: 12px;
  flex: 1;
}

.search-input {
  width: 200px;
}

.date-picker {
  width: 280px;
}

.search-actions {
  display: flex;
  gap: 10px;
}

.black-button {
  background-color: #000000 !important;
  color: #ffffff !important;
  border-color: #000000 !important;
  border-radius: 8px;
  padding: 10px 20px;
  font-weight: 500;
}

.black-button:hover {
  background-color: #333333 !important;
  border-color: #333333 !important;
}

.reset-btn {
  background: #f5f7fa;
  border-color: #dcdfe6;
  color: #606266;
}

.reset-btn:hover {
  background: #e6e8eb;
  border-color: #c0c4cc;
}

.search-bar :deep(.el-input__wrapper) {
  border-radius: 8px;
  box-shadow: 0 2px 4px rgba(0, 0, 0, 0.08);
}

.search-bar :deep(.el-input__wrapper:hover) {
  border-color: #d4af37;
  box-shadow: 0 2px 8px rgba(212, 175, 55, 0.15);
}

.search-bar :deep(.el-input__wrapper.is-focus) {
  border-color: #d4af37;
  box-shadow: 0 2px 12px rgba(212, 175, 55, 0.25);
}

.timing-alert {
  margin-bottom: 12px;
  border-radius: 8px;
}

/* 导出内容区域 */
.export-content {
  background: #f5f7fa;
  padding: 16px;
  border-radius: 8px;
}

/* 表格 */
.table-wrapper {
  background: #fff;
  border-radius: 8px;
  padding: 20px;
  margin-bottom: 12px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
}

.modern-table {
  border-radius: 8px;
  overflow: hidden;
}

.modern-table :deep(.el-table__header) {
  th {
    white-space: nowrap;
  }
}

.modern-table :deep(.el-table__row) {
  td {
    white-space: nowrap;
  }
}

.modern-table :deep(.el-table__row:hover) {
  background-color: #f5f7fa !important;
}

.date-cell {
  font-family: 'Monaco', 'Menlo', 'Ubuntu Mono', monospace;
  font-size: 13px;
  color: #606266;
}

.number-cell {
  font-weight: 500;
  color: #303133;
  font-size: 13px;
}

.response-missing {
  color: #909399;
}

.status-cell {
  font-weight: 500;
  font-size: 13px;
  padding: 4px 8px;
  border-radius: 4px;
}

.status-2xx {
  color: #67c23a;
}

.status-3xx {
  color: #409eff;
}

.status-4xx {
  color: #e6a23c;
}

.status-5xx {
  color: #f56c6c;
}

.retry-settings {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.retry-label {
  color: #606266;
  font-size: 13px;
}

/* 图表 */
.chart-card {
  background: #fff;
  border-radius: 8px;
  padding: 20px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
}

.chart-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 16px;
  padding-bottom: 12px;
  border-bottom: 1px solid #f0f0f0;
}

.chart-title {
  margin: 0;
  font-size: 16px;
  font-weight: 600;
  color: #303133;
}

.chart-content {
  height: 300px;
}

.error-rate-low {
  color: #67c23a;
  font-weight: 500;
}

.error-rate-medium {
  color: #e6a23c;
  font-weight: 500;
}

.error-rate-high {
  color: #f56c6c;
  font-weight: 500;
}
</style>
