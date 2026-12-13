<template>
  <section class="process-inventory">
    <header class="section-header">
      <div class="title-group">
        <h3 class="detail-section-title">进程资源明细</h3>
        <span class="section-count-pill">{{ snapshot.total || snapshot.complete ? `${snapshot.items.length} 条` : '—' }}</span>
        <el-tag v-if="!snapshot.complete" size="small" type="warning">采集不完整</el-tag>
      </div>
      <span v-if="snapshot.collectedAt && !snapshot.collectedAt.startsWith('0001-')" class="collected-hint">
        采集于 {{ time(snapshot.collectedAt) }}
      </span>
    </header>
    <el-alert v-if="snapshot.error" :title="snapshot.error" type="warning" :closable="false" class="proc-alert" />
    <div class="table-box">
      <div class="process-filters">
        <el-input v-model="search" placeholder="搜索进程名称或 PID" clearable aria-label="搜索进程" />
        <el-radio-group v-model="filter" size="small">
          <el-radio-button value="all">全部</el-radio-button>
          <el-radio-button value="failed">异常</el-radio-button>
          <el-radio-button value="skipped">数据不足</el-radio-button>
          <el-radio-button value="passed">正常</el-radio-button>
        </el-radio-group>
      </div>
      <el-table class="asset-list-table" :data="pageItems" row-key="pid" @sort-change="changeSort" empty-text="暂无匹配的进程记录">
        <el-table-column type="expand" width="36"><template #default="{ row }"><dl class="process-cpu-details">
          <div><dt>单核累计 CPU</dt><dd>{{ percent(rawCPU(row)) }}</dd></div>
          <div><dt>占用核数</dt><dd>{{ cores(row) }}</dd></div>
          <div v-if="snapshot.logicalCpuCount"><dt>主机逻辑核数</dt><dd>{{ snapshot.logicalCpuCount }}</dd></div>
        </dl></template></el-table-column>
        <el-table-column label="序号" width="76"><template #default="{ $index }">{{ (page - 1) * pageSize + $index + 1 }}</template></el-table-column>
        <el-table-column label="进程名称" min-width="210"><template #default="{ row }">{{ row.displayName || row.name }}</template></el-table-column>
        <el-table-column prop="pid" label="PID" width="110" sortable="custom" />
        <el-table-column prop="cpuPercent" :label="snapshot.cpuPercentBasis === 'host' ? 'CPU 使用率（整机）' : 'CPU 使用率（单核累计）'" min-width="180" sortable="custom"><template #default="{ row }">{{ percent(row.cpuPercent) }}</template></el-table-column>
        <el-table-column prop="memoryPercent" label="内存使用率" min-width="140" sortable="custom"><template #default="{ row }">{{ percent(row.memoryPercent) }}</template></el-table-column>
        <el-table-column prop="threshold" label="判定标准" min-width="220"><template #default="{ row }">{{ row.threshold || '—' }}</template></el-table-column>
        <el-table-column label="状态" width="116"><template #default="{ row }"><el-tag size="small" :type="row.status === 'failed' ? 'danger' : row.status === 'passed' ? 'success' : 'info'">{{ row.observationOnly ? '按告警规则' : status(row.status) }}</el-tag></template></el-table-column>
      </el-table>
    </div>
    <el-pagination v-if="filtered.length" v-model:current-page="page" v-model:page-size="pageSize" :total="filtered.length" :page-sizes="[20, 50, 100, 200]" small layout="total, sizes, prev, pager, next" />
  </section>
</template>
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { InspectionProcessSnapshot } from '@/api/hostInspectionWorkflow'
import { formatReportTime as time, checkStatusName as status } from '../reportPresentation'
const props = defineProps<{ snapshot: InspectionProcessSnapshot; reportId?: number }>()
const search = ref(''), filter = ref('all'), page = ref(1), pageSize = ref(20)
const sort = ref<{ prop: 'pid' | 'cpuPercent' | 'memoryPercent'; order: string | null }>({ prop: 'pid', order: null })
const percent = (value: number | null) => value == null ? '—' : `${value.toFixed(2)}%`
type ProcessItem = InspectionProcessSnapshot['items'][number]
const rawCPU = (row: ProcessItem) => row.rawCpuPercent ?? (props.snapshot.cpuPercentBasis === 'host' ? null : row.cpuPercent)
const cores = (row: ProcessItem) => {
  const raw = rawCPU(row)
  const used = row.cpuCoresUsed ?? (raw == null ? null : raw / 100)
  return used == null ? '—' : `${used.toFixed(2)} 核`
}
const changeSort = (value: typeof sort.value) => { sort.value = value; page.value = 1 }
const filtered = computed(() => {
  const query = search.value.trim().toLowerCase()
  const rows = props.snapshot.items.filter(item => (filter.value === 'all' || item.status === filter.value) && (!query || `${item.name} ${item.displayName || ''} ${item.pid}`.toLowerCase().includes(query)))
  if (sort.value.order) {
    const key = sort.value.prop, sign = sort.value.order === 'ascending' ? 1 : -1
    rows.sort((a, b) => a[key] == null ? (b[key] == null ? a.pid - b.pid : 1) : b[key] == null ? -1 : ((a[key] as number) - (b[key] as number)) * sign || a.pid - b.pid)
  }
  return rows
})
const pageItems = computed(() => filtered.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value))
watch([search, filter, pageSize, () => props.reportId], () => { page.value = 1 })
</script>
<style scoped>
.process-inventory { margin: 24px 0; }
.section-header { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; margin-bottom: 12px; }
.title-group { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.detail-section-title { display: flex; align-items: center; gap: 8px; margin: 0; color: #0f172a; font-size: 16px; font-weight: 600; }
.detail-section-title::before { content: ''; width: 3px; height: 16px; border-radius: 2px; background: #d4af37; }
.section-count-pill { display: inline-flex; align-items: center; height: 21px; padding: 0 8px; border-radius: 999px; background: #f1f5f9; color: #475569; font-size: 12px; font-variant-numeric: tabular-nums; }
.collected-hint { color: #64748b; font-size: 12.5px; }
.proc-alert { margin-bottom: 12px; }
.table-box { border: 1px solid var(--el-border-color-lighter); border-radius: 10px; overflow: hidden; }
.process-filters { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; padding: 12px 14px; background: #fafbfc; border-bottom: 1px solid var(--el-border-color-lighter); }
.process-filters .el-input { width: min(280px, 100%); }
.el-pagination { margin-top: 14px; justify-content: flex-end; }
.process-cpu-details { display: flex; flex-wrap: wrap; gap: 18px 36px; margin: 0; padding: 12px 24px; background: #fafbfc; font-size: 13.5px; }
.process-cpu-details dt { margin-bottom: 4px; color: #64748b; font-size: 12px; }
.process-cpu-details dd { margin: 0; color: #0f172a; }
:deep(.el-table__cell) { padding: 12px 0; }
</style>
