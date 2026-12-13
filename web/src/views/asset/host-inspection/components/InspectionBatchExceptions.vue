<template>
  <section class="batch-exceptions">
    <header class="section-header">
      <h3 class="detail-section-title">
        异常与数据不足明细
        <span v-if="items.length" class="section-count-pill">{{ filteredRows.length }} 项</span>
      </h3>
      <el-radio-group v-if="items.length" v-model="filter" size="small" aria-label="筛选异常明细">
        <el-radio-button value="all">全部</el-radio-button>
        <el-radio-button value="failed">异常</el-radio-button>
        <el-radio-button value="skipped">数据不足</el-radio-button>
        <el-radio-button value="execution_failed">执行失败</el-radio-button>
      </el-radio-group>
    </header>
    <div v-if="!items.length" class="clean-pass-banner">
      <i class="pass-dot" aria-hidden="true" />
      <span>本次巡检全部检查项正常，无异常或数据不足记录</span>
    </div>
    <template v-else>
      <div class="table-box">
        <el-table class="asset-list-table" :data="pageRows" empty-text="没有符合筛选条件的记录">
          <el-table-column label="主机" min-width="160">
            <template #default="{ row }">
              <div class="insp-cell-stack">
                <strong class="host-name">{{ row.hostName || row.hostIp }}</strong>
                <span v-if="row.hostIp && row.hostIp !== row.hostName" class="insp-cell-sub insp-mono">{{ row.hostIp }}</span>
              </div>
            </template>
          </el-table-column>
          <el-table-column prop="title" label="检查项" min-width="200" />
          <el-table-column prop="monitorObject" label="监控对象" min-width="170" show-overflow-tooltip />
          <el-table-column label="当前检测值" min-width="180">
            <template #default="{ row }">{{ row.currentValue || row.reason || '—' }}</template>
          </el-table-column>
          <el-table-column label="判定标准" min-width="210">
            <template #default="{ row }">{{ readableThreshold(row.threshold) }}</template>
          </el-table-column>
          <el-table-column label="状态" width="108">
            <template #default="{ row }">
              <el-tag size="small" :type="row.status === 'skipped' ? 'warning' : 'danger'">
                {{ row.status === 'execution_failed' ? '执行失败' : checkStatusName(row.status) }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="96" fixed="right">
            <template #default="{ row }">
              <el-button link type="primary" :disabled="!row.reportId" @click="$emit('open-report', row.reportId)">查看报告</el-button>
            </template>
          </el-table-column>
        </el-table>
      </div>
      <el-pagination
        v-if="filteredRows.length > pageSize"
        v-model:current-page="page"
        :page-size="pageSize"
        :total="filteredRows.length"
        small
        layout="total, prev, pager, next"
      />
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { HostInspectionBatchException } from '@/api/hostInspection'
import { checkStatusName, readableThreshold } from '../reportPresentation'
const props = withDefaults(defineProps<{ items?: HostInspectionBatchException[]; batchId?: number }>(), { items: () => [] })
defineEmits<{ (event: 'open-report', id: number): void }>()
const filter = ref('all')
const page = ref(1)
const pageSize = 50
const filteredRows = computed(() => props.items.filter(item => filter.value === 'all' || item.status === filter.value))
const pageRows = computed(() => filteredRows.value.slice((page.value - 1) * pageSize, page.value * pageSize))
watch(() => props.batchId, () => { filter.value = 'all'; page.value = 1 })
watch(filter, () => { page.value = 1 })
watch(() => filteredRows.value.length, length => { page.value = Math.min(page.value, Math.max(1, Math.ceil(length / pageSize))) })
</script>

<style scoped>
.batch-exceptions { margin: 24px 0; }
.section-header { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 12px; margin-bottom: 12px; }
.detail-section-title { display: flex; align-items: center; gap: 8px; margin: 0; color: #0f172a; font-size: 16px; font-weight: 600; }
.detail-section-title::before { content: ''; width: 3px; height: 16px; border-radius: 2px; background: #d4af37; }
.section-count-pill { display: inline-flex; align-items: center; height: 21px; padding: 0 8px; border-radius: 999px; background: #fef2f2; color: #b42318; font-size: 12px; font-weight: 500; font-variant-numeric: tabular-nums; }
.clean-pass-banner { display: flex; align-items: center; gap: 8px; padding: 12px 16px; border: 1px solid #bbf7d0; border-radius: 10px; background: #f0fdf4; color: #15803d; font-size: 13.5px; }
.pass-dot { width: 8px; height: 8px; border-radius: 50%; background: #16a34a; flex-shrink: 0; }
.table-box { border: 1px solid var(--el-border-color-lighter); border-radius: 10px; overflow: hidden; }
.host-name { color: #111827; font-size: 13.5px; font-weight: 600; }
.el-pagination { margin-top: 14px; justify-content: flex-end; }
:deep(.el-table__cell) { padding-block: 12px; }
</style>
