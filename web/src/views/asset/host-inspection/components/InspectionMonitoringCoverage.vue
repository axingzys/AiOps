<template>
  <section v-if="recordedItems.length" class="monitoring-coverage">
    <h3>规则启用情况</h3>
    <div class="table-scroll">
      <el-table :data="recordedItems" :row-key="row => `${row.source || 'host'}:${row.hostId}:${row.ruleId}`">
        <el-table-column prop="ruleName" label="告警规则" min-width="200" />
        <el-table-column label="作用主机" min-width="155"><template #default="{ row }">{{ row.hostIp || row.hostName || '—' }}</template></el-table-column>
        <el-table-column label="本周期启用区间" min-width="390">
          <template #default="{ row }">
            <div v-for="(period, index) in row.enabledPeriods" :key="index">{{ time(period.start) }} 至 {{ time(period.end) }}</div>
          </template>
        </el-table-column>
        <el-table-column label="本周期启用时长" min-width="160"><template #default="{ row }">{{ duration(row.enabledDurationSeconds) }}</template></el-table-column>
      </el-table>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { InspectionMonitorPeriodItem } from '@/api/hostInspectionWorkflow'
import { formatReportTime as time, formatAlertDuration as duration } from '../reportPresentation'

const props = defineProps<{ items: InspectionMonitorPeriodItem[]; batch?: boolean }>()
const recordedItems = computed(() => props.items
  .map(item => ({ ...item, enabledPeriods: item.enabledPeriods?.filter(period => period.start) }))
  .filter(item => item.enabledPeriods?.length))
</script>

<style scoped>
.monitoring-coverage { margin-top: 32px; }
h3 { margin: 0 0 20px; font-size: 20px; font-weight: 600; }
.table-scroll { overflow-x: auto; }
.el-table { min-width: 920px; font-size: 14px; }
:deep(.el-table__cell) { padding-top: 14px; padding-bottom: 14px; }
</style>
