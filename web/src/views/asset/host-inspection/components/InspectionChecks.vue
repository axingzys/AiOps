<template>
  <section class="checks">
    <header class="section-header">
      <h3 class="detail-section-title">
        基础巡检项
        <span class="section-count-pill">{{ filtered.length }} 项</span>
      </h3>
      <el-radio-group v-model="filter" size="small" aria-label="检查结果筛选">
        <el-radio-button value="all">全部</el-radio-button>
        <el-radio-button value="failed">异常</el-radio-button>
        <el-radio-button value="skipped">数据不足</el-radio-button>
        <el-radio-button value="passed">正常</el-radio-button>
      </el-radio-group>
    </header>
    <div class="table-box">
      <el-table class="asset-list-table" :data="filtered" :row-key="row => `${row.checkKey}:${row.resourceKey}`" empty-text="暂无符合条件的检查记录">
        <el-table-column type="expand" width="36">
          <template #default="{ row }">
            <dl class="check-details">
              <div><dt>判断依据</dt><dd>{{ row.reason || '—' }}</dd></div>
              <div><dt>数据来源</dt><dd>{{ sourceName(row.source) }}</dd></div>
              <div><dt>采集时间</dt><dd>{{ formatTime(row.collectedAt) }}</dd></div>
            </dl>
          </template>
        </el-table-column>
        <el-table-column prop="title" label="检查项" min-width="190" />
        <el-table-column label="监控对象" min-width="170" show-overflow-tooltip>
          <template #default="{ row }">{{ row.monitorObject || '主机' }}</template>
        </el-table-column>
        <el-table-column label="当前检测值" min-width="200">
          <template #default="{ row }">{{ row.currentValue || '未记录' }}</template>
        </el-table-column>
        <el-table-column label="判定标准" min-width="180">
          <template #default="{ row }">{{ readableThreshold(row.threshold) }}</template>
        </el-table-column>
        <el-table-column label="结果" width="120">
          <template #default="{ row }">
            <el-tag size="small" :type="row.status === 'passed' ? 'success' : row.status === 'failed' ? 'danger' : row.status === 'skipped' ? 'warning' : 'info'">
              {{ row.observationOnly && row.status !== 'skipped' ? '按告警规则' : checkStatusName(row.status) }}
            </el-tag>
          </template>
        </el-table-column>
      </el-table>
    </div>
  </section>
</template>
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { InspectionCheck, InspectionCoverage, InspectionTemplate } from '@/api/hostInspectionWorkflow'
import { formatReportTime as formatTime, checkStatusName, readableThreshold } from '../reportPresentation'
const props = defineProps<{ reportId: number; checks: InspectionCheck[]; coverage?: InspectionCoverage; snapshot?: Pick<InspectionTemplate, 'name' | 'version' | 'categories' | 'thresholds'>; excludeProcesses?: boolean }>()
const filter = ref('all')
const rank: Record<string, number> = { failed: 0, skipped: 1, passed: 2 }
const filtered = computed(() => (props.checks || []).filter(item => !item.monitorRuleId && !(props.excludeProcesses && item.checkKey === 'process_resource_usage') && (item.observationOnly || item.status !== 'not_applicable') && (filter.value === 'all' || item.status === filter.value)).sort((a, b) => (rank[a.status] ?? 3) - (rank[b.status] ?? 3)))
const sourceName = (value: string) => (({ hostSnapshot: '主机采样', db_snapshot: '主机采样', inventory: 'Agent 采样', processSnapshot: '进程快照', prometheus: 'Prometheus', combined: '主机与历史指标', liveCollect: '实时采集', alerts: '主机告警', alertEngine: '告警引擎' } as Record<string, string>)[value] || value || '—')
watch(() => props.reportId, () => { filter.value = 'all' })
</script>
<style scoped>
.checks { margin: 24px 0; }
.section-header { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 12px; margin-bottom: 12px; }
.detail-section-title { display: flex; align-items: center; gap: 8px; margin: 0; color: #0f172a; font-size: 16px; font-weight: 600; }
.detail-section-title::before { content: ''; width: 3px; height: 16px; border-radius: 2px; background: #d4af37; }
.section-count-pill { display: inline-flex; align-items: center; height: 21px; padding: 0 8px; border-radius: 999px; background: #f1f5f9; color: #475569; font-size: 12px; font-weight: 500; font-variant-numeric: tabular-nums; }
.table-box { border: 1px solid var(--el-border-color-lighter); border-radius: 10px; overflow: hidden; }
.check-details { display: flex; flex-wrap: wrap; gap: 18px 36px; margin: 0; padding: 12px 24px; background: #fafbfc; font-size: 13.5px; }
.check-details dt { margin-bottom: 4px; color: #64748b; font-size: 12px; }
.check-details dd { margin: 0; color: #0f172a; max-width: 640px; overflow-wrap: anywhere; }
:deep(.el-table__cell) { padding-block: 12px; }
</style>
