<template>
  <div class="host-monitor-container">
    <AssetPageHeader title="主机监控" description="查看 Agent 主机的实时摘要、趋势和库存快照，支持 Linux / Windows">
      <template #icon><el-icon><Monitor /></el-icon></template>
      <template #actions>
        <el-button :icon="Refresh" :loading="loading" @click="loadData">刷新</el-button>
      </template>
    </AssetPageHeader>

    <div class="monitor-summary">
      <div class="stat-card">
        <div class="stat-icon stat-icon-primary" aria-hidden="true"><el-icon><Grid /></el-icon></div>
        <div class="stat-content">
          <div class="stat-label">监控主机</div>
          <div class="stat-value">{{ stats.totalHosts }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-success" aria-hidden="true"><el-icon><CircleCheck /></el-icon></div>
        <div class="stat-content">
          <div class="stat-label">健康</div>
          <div class="stat-value">{{ stats.healthyHosts }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-warning" aria-hidden="true"><el-icon><Warning /></el-icon></div>
        <div class="stat-content">
          <div class="stat-label">告警</div>
          <div class="stat-value">{{ stats.warningHosts }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-danger" aria-hidden="true"><el-icon><Bell /></el-icon></div>
        <div class="stat-content">
          <div class="stat-label">严重</div>
          <div class="stat-value">{{ stats.criticalHosts }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-muted" aria-hidden="true"><el-icon><CircleClose /></el-icon></div>
        <div class="stat-content">
          <div class="stat-label">离线</div>
          <div class="stat-value">{{ stats.offlineHosts }}</div>
        </div>
      </div>
    </div>

    <div class="asset-filter-bar">
      <div class="asset-filter-fields">
        <el-input
          v-model="searchForm.keyword"
          placeholder="搜索主机名/IP"
          clearable
          class="asset-filter-search"
          @keyup.enter="handleSearch"
        >
          <template #prefix>
            <el-icon><Search /></el-icon>
          </template>
        </el-input>

        <el-select
          v-model="searchForm.osType"
          placeholder="操作系统"
          clearable
          class="asset-filter-select"
        >
          <el-option label="Linux" value="linux" />
          <el-option label="Windows" value="windows" />
        </el-select>

        <el-select
          v-model="searchForm.health"
          placeholder="健康状态"
          clearable
          class="asset-filter-select"
        >
          <el-option label="健康" value="healthy" />
          <el-option label="告警" value="warning" />
          <el-option label="严重" value="critical" />
          <el-option label="离线" value="offline" />
        </el-select>
      </div>

      <div class="asset-filter-actions">
        <el-button type="primary" @click="handleSearch">
          <el-icon style="margin-right: 6px;"><Search /></el-icon>
          搜索
        </el-button>
        <el-button @click="handleReset">
          <el-icon style="margin-right: 6px;"><RefreshLeft /></el-icon>
          重置
        </el-button>
      </div>
    </div>

    <div class="asset-table-panel">
      <el-table
        v-loading="loading"
        :data="tableData"
        class="asset-list-table"
      >
        <el-table-column label="主机" min-width="220">
          <template #default="{ row }">
            <div class="host-cell">
              <div class="host-name-row">
                <span class="host-name">{{ row.name }}</span>
                <el-tag
                  size="small"
                  effect="plain"
                  :type="row.osType === 'windows' ? 'primary' : 'success'"
                >
                  {{ row.osType === 'windows' ? 'Windows' : 'Linux' }}
                </el-tag>
              </div>
              <div class="host-ip-row">
                <span>{{ row.ip }}</span>
                <span v-if="row.primaryPrivateIp" class="host-ip-extra">内网 {{ row.primaryPrivateIp }}</span>
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="健康状态" width="120" align="center">
          <template #default="{ row }">
            <el-tag :type="getHealthTagType(row.healthStatus)">
              {{ row.healthStatusText || '-' }}
            </el-tag>
          </template>
        </el-table-column>

        <el-table-column label="版本" width="172" prop="agentVersion" show-overflow-tooltip />

        <el-table-column label="CPU" min-width="160">
          <template #default="{ row }">
            <div class="metric-cell">
              <span>{{ row.cpuCores || 0 }} 核</span>
              <span>{{ formatPercent(row.cpuUsage) }}</span>
            </div>
            <el-progress :percentage="normalizePercent(row.cpuUsage)" :stroke-width="8" :show-text="false" />
          </template>
        </el-table-column>

        <el-table-column label="内存" min-width="180">
          <template #default="{ row }">
            <div class="metric-cell">
              <span>{{ formatBytes(row.memoryUsed) }} / {{ formatBytes(row.memoryTotal) }}</span>
              <span>{{ formatPercent(row.memoryUsage) }}</span>
            </div>
            <el-progress :percentage="normalizePercent(row.memoryUsage)" :stroke-width="8" :show-text="false" />
          </template>
        </el-table-column>

        <el-table-column label="磁盘" min-width="180">
          <template #default="{ row }">
            <div class="metric-cell">
              <span>{{ formatBytes(row.diskUsed) }} / {{ formatBytes(row.diskTotal) }}</span>
              <span>{{ formatPercent(row.diskUsage) }}</span>
            </div>
            <el-progress :percentage="normalizePercent(row.diskUsage)" :stroke-width="8" :show-text="false" />
          </template>
        </el-table-column>

        <el-table-column label="触发规则" width="110" align="center">
          <template #default="{ row }">
            <el-tag :type="row.triggeredRuleCount > 0 ? 'danger' : 'info'">
              {{ row.triggeredRuleCount || 0 }}
            </el-tag>
          </template>
        </el-table-column>

        <el-table-column label="最后上报" prop="lastReportAt" width="180" show-overflow-tooltip />

        <el-table-column label="操作" width="175" fixed="right" align="center">
          <template #default="{ row }">
            <div style="display: inline-flex; align-items: center; gap: 6px;">
              <AIOpsTriggerButton
                mode="table"
                label="研判"
                :highlight="row.triggeredRuleCount > 0 || row.status === 0"
                :target="{
                  scenario: 'host_incident',
                  hostId: Number(row.hostId || row.id),
                }"
              />
              <el-button link type="primary" @click="handleView(row)">
                <el-icon><View /></el-icon>
                <span style="margin-left: 4px;">详情</span>
              </el-button>
            </div>
          </template>
        </el-table-column>
      </el-table>

      <div class="asset-table-footer">
        <el-pagination
          v-model:current-page="pagination.page"
          v-model:page-size="pagination.pageSize"
          :page-sizes="[10, 20, 50, 100]"
          :total="pagination.total"
          layout="total, sizes, prev, pager, next, jumper"
          @size-change="loadData"
          @current-change="loadData"
        />
      </div>
    </div>

    <el-drawer
      v-model="detailVisible"
      title="主机监控详情"
      size="70%"
      destroy-on-close
    >
      <div v-loading="detailLoading" class="detail-wrapper">
        <template v-if="currentOverview?.host">
          <div class="detail-summary">
            <div class="summary-card">
              <span class="summary-label">主机</span>
              <span class="summary-value">{{ currentOverview.host.name }}</span>
            </div>
            <div class="summary-card">
              <span class="summary-label">目标</span>
              <span class="summary-value">{{ currentOverview.host.primaryPrivateIp || currentOverview.host.ip || '-' }}</span>
            </div>
            <div class="summary-card">
              <span class="summary-label">系统</span>
              <span class="summary-value">{{ currentOverview.host.os || '-' }}</span>
            </div>
            <div class="summary-card">
              <span class="summary-label">最后上报</span>
              <span class="summary-value">{{ currentOverview.host.lastReportAt || '-' }}</span>
            </div>
          </div>

          <div class="detail-section">
            <div class="detail-section-title">资源摘要</div>
            <HostMetricOverviewCards
              :summary="currentOverview.host"
              :trend="currentHistory"
            />
          </div>

          <div class="detail-section">
            <div class="detail-section-title">当前告警</div>
            <el-table
              v-if="currentOverview.activeAlertIncidents?.length"
              :data="currentOverview.activeAlertIncidents"
              size="small"
              class="asset-list-table"
            >
              <el-table-column label="指标" width="130">
                <template #default="{ row }">
                  <div class="incident-metric">
                    <span>{{ getMetricText(row.metric) }}</span>
                    <small v-if="row.dimensionKey && row.dimensionValue">{{ row.dimensionKey }}={{ row.dimensionValue }}</small>
                  </div>
                </template>
              </el-table-column>
              <el-table-column label="级别" width="90" align="center">
                <template #default="{ row }">
                  <el-tag :type="row.severity === 'critical' ? 'danger' : 'warning'">
                    {{ row.severity === 'critical' ? '严重' : '告警' }}
                  </el-tag>
                </template>
              </el-table-column>
              <el-table-column label="当前值" width="120">
                <template #default="{ row }">{{ formatIncidentValue(row.metric, row.currentValue) }}</template>
              </el-table-column>
              <el-table-column label="阈值" width="120">
                <template #default="{ row }">{{ formatIncidentValue(row.metric, row.thresholdValue) }}</template>
              </el-table-column>
              <el-table-column label="开始时间" prop="startsAt" width="180" />
              <el-table-column label="摘要" prop="summary" min-width="240" show-overflow-tooltip />
            </el-table>
            <el-empty v-else description="暂无当前告警" :image-size="50" />
          </div>

          <div class="detail-section">
            <HostMetricTrendPanel
              :trend="currentHistory"
              :loading="historyLoading"
              :range="historyRange"
              @change-range="handleRangeChange"
            />
          </div>

          <div class="detail-section">
            <div class="detail-section-title">Agent 采集详情</div>
            <AgentInventoryPanel :inventory="currentOverview.inventory" :loading="detailLoading" />
          </div>
        </template>
      </div>
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import AssetPageHeader from '@/views/asset/components/AssetPageHeader.vue'
import { onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage } from 'element-plus'
import {
  Bell,
  CircleCheck,
  CircleClose,
  Grid,
  Monitor,
  Refresh,
  RefreshLeft,
  Search,
  View,
  Warning
} from '@element-plus/icons-vue'
import {
  getMonitorHostHistory,
  getMonitorHostOverview,
  getMonitorHosts
} from '@/api/monitor-host'
import AgentInventoryPanel from '@/views/asset/components/AgentInventoryPanel.vue'
import HostMetricOverviewCards from '@/views/asset/components/HostMetricOverviewCards.vue'
import HostMetricTrendPanel from '@/views/asset/components/HostMetricTrendPanel.vue'
import AIOpsTriggerButton from '@/components/aiops/AIOpsTriggerButton.vue'

const route = useRoute()
const loading = ref(false)
const detailLoading = ref(false)
const historyLoading = ref(false)
const detailVisible = ref(false)
const currentOverview = ref<any>(null)
const currentHistory = ref<any>(null)
const historyRange = ref<'1h' | '24h' | '7d' | '15d' | '30d'>('1h')
const autoRefreshTimer = ref<number>()

const searchForm = reactive({
  keyword: '',
  osType: '',
  health: ''
})

const stats = reactive({
  totalHosts: 0,
  healthyHosts: 0,
  warningHosts: 0,
  criticalHosts: 0,
  offlineHosts: 0
})

const pagination = reactive({
  page: 1,
  pageSize: 10,
  total: 0
})

const tableData = ref<any[]>([])

const formatBytes = (value?: number) => {
  if (!value) return '-'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let current = value
  let index = 0
  while (current >= 1024 && index < units.length - 1) {
    current /= 1024
    index += 1
  }
  return `${current.toFixed(current >= 10 || index === 0 ? 0 : 1)} ${units[index]}`
}

const formatPercent = (value?: number) => {
  if (value === undefined || value === null) return '-'
  return `${Number(value).toFixed(1)}%`
}

const normalizePercent = (value?: number) => {
  if (value === undefined || value === null) return 0
  return Math.min(Math.max(Number(value), 0), 100)
}

const getHealthTagType = (health: string) => {
  switch (health) {
    case 'healthy':
      return 'success'
    case 'warning':
      return 'warning'
    case 'critical':
      return 'danger'
    case 'offline':
      return 'info'
    default:
      return 'info'
  }
}

const getMetricText = (metric: string) => {
  const metricMap: Record<string, string> = {
    cpu_usage: 'CPU 使用率',
    memory_usage: '内存使用率',
    memory_available_percent: '内存可用率',
    disk_usage: '磁盘使用率',
    load_per_core: 'Load per core',
    agent_offline: 'Agent 离线',
    agent_report_stale: 'Agent 上报超时',
    prometheus_target_down: 'Prometheus 抓取可用率',
    agent_metrics_stale: 'Agent metrics 时间戳过期',
    process_missing: '关键进程数量',
    process_cpu_usage: '关键进程 CPU',
    process_memory_usage: '关键进程内存',
    port_listen: '关键端口监听'
  }
  return metricMap[metric] || metric
}

const formatIncidentValue = (metric: string, value?: number) => {
  if (value === undefined || value === null) return '-'
  if (metric === 'agent_offline' || metric === 'agent_report_stale' || metric === 'agent_metrics_stale') {
    return `${Number(value).toFixed(0)} 秒`
  }
  if (metric === 'prometheus_target_down' || metric === 'load_per_core') {
    return `${Number(value).toFixed(2)}`
  }
  if (metric === 'process_missing') {
    return `${Number(value).toFixed(0)} 个`
  }
  if (metric === 'port_listen') {
    return Number(value) >= 1 ? '监听' : '未监听'
  }
  return `${Number(value).toFixed(2)}%`
}

const loadData = async () => {
  loading.value = true
  try {
    const data = await getMonitorHosts({
      page: pagination.page,
      pageSize: pagination.pageSize,
      keyword: searchForm.keyword || undefined,
      osType: (searchForm.osType || undefined) as 'linux' | 'windows' | undefined,
      health: searchForm.health || undefined
    })
    tableData.value = data?.list || []
    pagination.total = data?.total || 0
    Object.assign(stats, data?.stats || {
      totalHosts: 0,
      healthyHosts: 0,
      warningHosts: 0,
      criticalHosts: 0,
      offlineHosts: 0
    })
  } catch (error: any) {
    ElMessage.error('加载主机监控列表失败')
  } finally {
    loading.value = false
  }
}

const loadHistory = async (hostId: number) => {
  historyLoading.value = true
  try {
    currentHistory.value = await getMonitorHostHistory(hostId, { range: historyRange.value })
  } catch (error: any) {
    currentHistory.value = null
    ElMessage.error('加载主机趋势失败')
  } finally {
    historyLoading.value = false
  }
}

const handleView = async (row: any) => {
  detailVisible.value = true
  detailLoading.value = true
  currentOverview.value = null
  currentHistory.value = null
  historyRange.value = '1h'
  try {
    const [overview, history] = await Promise.all([
      getMonitorHostOverview(row.id),
      getMonitorHostHistory(row.id, { range: '1h' })
    ])
    currentOverview.value = overview
    currentHistory.value = history
  } catch (error: any) {
    ElMessage.error('加载主机监控详情失败')
  } finally {
    detailLoading.value = false
  }
}

const handleRangeChange = async (value: '1h' | '24h' | '7d' | '15d' | '30d') => {
  historyRange.value = value
  if (currentOverview.value?.host?.id) {
    await loadHistory(currentOverview.value.host.id)
  }
}

const handleSearch = () => {
  pagination.page = 1
  loadData()
}

const handleReset = () => {
  searchForm.keyword = ''
  searchForm.osType = ''
  searchForm.health = ''
  pagination.page = 1
  loadData()
}

const applyRouteFilters = () => {
  const validHealth = new Set(['healthy', 'warning', 'critical', 'offline'])
  const qHealth = typeof route.query.health === 'string' ? route.query.health.trim() : ''
  const qKeyword = typeof route.query.keyword === 'string' ? route.query.keyword.trim() : ''
  const qOs = typeof route.query.osType === 'string' ? route.query.osType.trim() : ''
  if (validHealth.has(qHealth)) {
    searchForm.health = qHealth
  }
  if (qKeyword) {
    searchForm.keyword = qKeyword
  }
  if (qOs === 'linux' || qOs === 'windows') {
    searchForm.osType = qOs
  }
}

watch(
  () => [route.query.health, route.query.keyword, route.query.osType],
  () => {
    applyRouteFilters()
    pagination.page = 1
    loadData()
  }
)

onMounted(() => {
  applyRouteFilters()
  loadData()
  autoRefreshTimer.value = window.setInterval(() => {
    loadData()
  }, 30000)
})

onBeforeUnmount(() => {
  if (autoRefreshTimer.value) {
    window.clearInterval(autoRefreshTimer.value)
  }
})
</script>

<style scoped>
.incident-metric {
  display: flex;
  flex-direction: column;
  gap: 2px;
  line-height: 1.3;
}

.incident-metric small {
  color: #909399;
  font-size: 12px;
}

.host-cell {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.host-name-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.host-name {
  font-weight: 600;
  color: #303133;
}

.host-ip-row {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  font-size: 12px;
  color: #909399;
}

.host-ip-extra {
  color: #409eff;
}

.metric-cell {
  display: flex;
  justify-content: space-between;
  margin-bottom: 6px;
  font-size: 12px;
  color: #606266;
}

.detail-wrapper {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.detail-summary {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
}

.summary-card {
  padding: 16px;
  border-radius: 12px;
  background: #f8fafc;
  border: 1px solid #e5e7eb;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.summary-label {
  font-size: 12px;
  color: #6b7280;
}

.summary-value {
  font-size: 15px;
  font-weight: 600;
  color: #111827;
}

.detail-section {
  background: #fff;
  border: 1px solid #ebeef5;
  border-radius: 16px;
  padding: 18px;
}

.detail-section-title {
  margin-bottom: 14px;
  font-size: 15px;
  font-weight: 600;
  color: #111827;
}

@media (max-width: 1440px) {
  .detail-summary { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}

@media (max-width: 560px) {
  .detail-summary { grid-template-columns: 1fr; }
}
</style>
