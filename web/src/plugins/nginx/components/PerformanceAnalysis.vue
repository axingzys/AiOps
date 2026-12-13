<template>
  <div class="nginx-analysis-container">
    <div class="page-header">
      <div class="page-title-group">
        <div class="page-title-icon">
          <el-icon><TrendCharts /></el-icon>
        </div>
        <div>
          <h2 class="page-title">性能分析</h2>
          <p class="page-subtitle">基于 request_time 和 upstream_time 定位慢请求、状态码延迟和响应时间趋势</p>
        </div>
      </div>
      <div class="header-actions">
        <el-select v-model="filters.sourceId" placeholder="全部数据源" clearable filterable class="filter-source">
          <el-option v-for="source in sources" :key="source.id" :label="source.name" :value="source.id" />
        </el-select>
        <el-date-picker
          v-model="dateRange"
          type="datetimerange"
          range-separator="至"
          start-placeholder="开始时间"
          end-placeholder="结束时间"
          value-format="YYYY-MM-DD HH:mm:ss"
          class="filter-range"
        />
        <el-input-number
          v-model="filters.slowThreshold"
          :min="0.1"
          :max="60"
          :step="0.1"
          controls-position="right"
          class="filter-threshold"
        />
        <el-button class="black-button" :loading="loading" @click="loadData">
          <el-icon style="margin-right: 6px;"><Refresh /></el-icon>
          刷新
        </el-button>

      </div>
    </div>

    <el-alert
      v-if="summary?.sourceTable"
      class="source-alert"
      type="info"
      :closable="false"
      show-icon
      :title="`当前查询来源：${summary.sourceTable}，慢请求阈值：${summary.slowThreshold}s`"
    />

    <div class="metric-grid">
      <div class="metric-panel">
        <span class="metric-label">请求数</span>
        <strong>{{ formatNumber(summary?.totalRequests) }}</strong>
      </div>
      <div class="metric-panel">
        <span class="metric-label">平均响应</span>
        <strong>{{ formatMs(summary?.avgResponseTime) }}</strong>
      </div>
      <div class="metric-panel">
        <span class="metric-label">P95</span>
        <strong>{{ formatMs(summary?.p95ResponseTime) }}</strong>
      </div>
      <div class="metric-panel">
        <span class="metric-label">P99</span>
        <strong>{{ formatMs(summary?.p99ResponseTime) }}</strong>
      </div>
      <div class="metric-panel warning">
        <span class="metric-label">慢请求</span>
        <strong>{{ formatNumber(summary?.slowRequestCount) }}</strong>
        <small>{{ formatPercent(summary?.slowRequestRate) }}</small>
      </div>
      <div class="metric-panel">
        <span class="metric-label">慢上游</span>
        <strong>{{ formatNumber(summary?.upstreamSlowCount) }}</strong>
      </div>
    </div>

    <div class="content-section" v-loading="loading">
      <div class="section-header">
        <h3>慢请求 Top URI</h3>
      </div>
      <el-table :data="summary?.topSlowUris || []" class="modern-table" empty-text="暂无慢请求数据">
        <el-table-column label="URI" prop="uri" min-width="320" show-overflow-tooltip />
        <el-table-column label="Host" prop="host" min-width="160" show-overflow-tooltip />
        <el-table-column label="请求数" prop="requests" width="110" align="right" />
        <el-table-column label="慢请求" prop="slowRequests" width="110" align="right" />
        <el-table-column label="慢请求占比" width="130" align="right">
          <template #default="{ row }">{{ formatPercent(row.slowRate) }}</template>
        </el-table-column>
        <el-table-column label="平均响应" width="130" align="right">
          <template #default="{ row }">{{ formatMs(row.avgResponseTime) }}</template>
        </el-table-column>
        <el-table-column label="P95" width="120" align="right">
          <template #default="{ row }">{{ formatMs(row.p95ResponseTime) }}</template>
        </el-table-column>
        <el-table-column label="最大响应" width="130" align="right">
          <template #default="{ row }">{{ formatMs(row.maxResponseTime) }}</template>
        </el-table-column>
      </el-table>
    </div>

    <div class="split-section">
      <div class="content-section half">
        <div class="section-header">
          <h3>状态码响应矩阵</h3>
        </div>
        <el-table :data="summary?.statusLatency || []" class="modern-table" empty-text="暂无状态码数据">
          <el-table-column label="状态码段" prop="statusGroup" width="110">
            <template #default="{ row }">
              <el-tag :type="statusType(row.statusGroup)" effect="dark">{{ row.statusGroup }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="请求数" prop="requests" align="right" />
          <el-table-column label="慢请求" prop="slowRequests" align="right" />
          <el-table-column label="平均响应" align="right">
            <template #default="{ row }">{{ formatMs(row.avgResponseTime) }}</template>
          </el-table-column>
          <el-table-column label="P95" align="right">
            <template #default="{ row }">{{ formatMs(row.p95ResponseTime) }}</template>
          </el-table-column>
        </el-table>
      </div>

      <div class="content-section half">
        <div class="section-header">
          <h3>小时趋势</h3>
        </div>
        <el-table :data="summary?.trend || []" class="modern-table" empty-text="暂无趋势数据" max-height="360">
          <el-table-column label="时间" prop="time" min-width="160" />
          <el-table-column label="请求数" prop="requests" width="100" align="right" />
          <el-table-column label="慢请求" prop="slowRequests" width="100" align="right" />
          <el-table-column label="平均响应" width="120" align="right">
            <template #default="{ row }">{{ formatMs(row.avgResponseTime) }}</template>
          </el-table-column>
          <el-table-column label="P95" width="110" align="right">
            <template #default="{ row }">{{ formatMs(row.p95ResponseTime) }}</template>
          </el-table-column>
        </el-table>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Refresh, TrendCharts } from '@element-plus/icons-vue'
import {
  getNginxPerformanceSummary,
  getNginxSources,
  type NginxPerformanceSummary,
  type NginxSource,
} from '@/api/nginx'

const loading = ref(false)
const sources = ref<NginxSource[]>([])
const summary = ref<NginxPerformanceSummary | null>(null)
const dateRange = ref<[string, string] | null>(null)
const filters = ref({
  sourceId: undefined as number | undefined,
  slowThreshold: 1,
})

const loadSources = async () => {
  const res = await getNginxSources({ page: 1, pageSize: 1000 })
  sources.value = res?.list || []
}

const loadData = async () => {
  loading.value = true
  try {
    summary.value = await getNginxPerformanceSummary({
      sourceId: filters.value.sourceId,
      startTime: dateRange.value?.[0],
      endTime: dateRange.value?.[1],
      slowThreshold: filters.value.slowThreshold,
    })
  } catch (error) {
    console.error('获取性能分析失败:', error)
    ElMessage.error('获取性能分析失败')
  } finally {
    loading.value = false
  }
}

const formatNumber = (value?: number) => Number(value || 0).toLocaleString()
const formatMs = (value?: number) => `${Math.round(Number(value || 0) * 1000)} ms`
const formatPercent = (value?: number) => `${Number(value || 0).toFixed(2)}%`

const statusType = (statusGroup: string) => {
  if (statusGroup === '2xx') return 'success'
  if (statusGroup === '3xx') return 'info'
  if (statusGroup === '4xx') return 'warning'
  if (statusGroup === '5xx') return 'danger'
  return ''
}

onMounted(async () => {
  await loadSources()
  await loadData()
})
</script>

<style scoped>
.nginx-analysis-container {
  padding: 24px;
  background: #f5f7fa;
  min-height: 100vh;
}

.page-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 16px;
  margin-bottom: 20px;
}

.page-title-group {
  display: flex;
  align-items: center;
  gap: 14px;
}

.page-title-icon {
  width: 48px;
  height: 48px;
  border-radius: 8px;
  background: #111827;
  color: #fff;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 24px;
}

.page-title {
  margin: 0;
  font-size: 24px;
  font-weight: 700;
  color: #111827;
}

.page-subtitle {
  margin: 4px 0 0;
  color: #6b7280;
  font-size: 14px;
}

.header-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  justify-content: flex-end;
}

.filter-source {
  width: 180px;
}

.filter-range {
  width: 360px;
}

.filter-threshold {
  width: 116px;
}

.black-button {
  background: #111827;
  border-color: #111827;
  color: #fff;
}

.black-button:hover {
  background: #374151;
  border-color: #374151;
  color: #fff;
}

.source-alert {
  margin-bottom: 16px;
}

.metric-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
  gap: 14px;
  margin-bottom: 18px;
}

.metric-panel {
  background: #fff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 16px;
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-height: 94px;
}

.metric-panel.warning {
  border-color: #f59e0b;
}

.metric-label {
  color: #6b7280;
  font-size: 13px;
}

.metric-panel strong {
  font-size: 26px;
  color: #111827;
  line-height: 1.2;
}

.metric-panel small {
  color: #f59e0b;
  font-weight: 600;
}

.content-section {
  background: #fff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 18px;
  margin-bottom: 18px;
}

.section-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 14px;
}

.section-header h3 {
  margin: 0;
  font-size: 16px;
  color: #111827;
}

.split-section {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 18px;
}

.split-section .content-section {
  min-width: 0;
}

@media (max-width: 1100px) {
  .page-header {
    align-items: flex-start;
    flex-direction: column;
  }

  .header-actions {
    justify-content: flex-start;
  }

  .split-section {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 720px) {
  .nginx-analysis-container {
    padding: 16px;
  }

  .filter-source,
  .filter-range,
  .filter-threshold {
    width: 100%;
  }
}
</style>
