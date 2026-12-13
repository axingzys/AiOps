<template>
  <div class="inspection-overview">
    <div class="overview-meta-strip" aria-label="巡检信息">
      <div v-for="item in metadata" :key="item.label" class="meta-item" :class="{ 'is-wide': item.wide }">
        <span class="meta-label">{{ item.label }}</span>
        <strong class="meta-value">{{ item.value }}</strong>
      </div>
    </div>

    <div class="overview-kpi-grid" aria-label="检查汇总">
      <div
        v-for="kpi in totals"
        :key="kpi.label"
        class="kpi-card"
        :class="kpi.tone ? `is-${kpi.tone}` : ''"
      >
        <span class="kpi-label">{{ kpi.label }}</span>
        <strong class="kpi-value">{{ kpi.value }}</strong>
      </div>
    </div>

    <InspectionBasicInformation v-if="basicInformation?.length" :items="basicInformation" />
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { InspectionAlertHistory, InspectionCoverage } from '@/api/hostInspectionWorkflow'
import { formatReportTime } from '../reportPresentation'
import InspectionBasicInformation from './InspectionBasicInformation.vue'

const props = defineProps<{
  generatedAt?: string
  templateName?: string
  history?: InspectionAlertHistory
  coverage?: InspectionCoverage
  hosts?: number
  basicInformation?: { key: string; label: string; value: string | number }[]
}>()

const periodText = computed(() => {
  const start = formatReportTime(props.history?.periodStart)
  const end = formatReportTime(props.history?.periodEnd)
  if (start === '—' && end === '—') return '—'
  return `${start} 至 ${end}`
})

const metadata = computed(() => [
  { label: '巡检时间', value: formatReportTime(props.generatedAt) },
  { label: '巡检模板', value: props.templateName || '标准巡检' },
  { label: '统计周期', value: periodText.value, wide: true }
])

const totals = computed(() => [
  ...(props.hosts !== undefined ? [{ label: '主机数量', value: props.hosts, tone: '' }] : []),
  { label: '适用检查项', value: props.coverage?.applicable ?? '—', tone: '' },
  { label: '检查正常', value: props.coverage?.passed ?? '—', tone: props.coverage?.passed ? 'success' : '' },
  { label: '发现异常', value: props.coverage?.failed ?? '—', tone: props.coverage?.failed ? 'danger' : '' },
  { label: '数据不足', value: props.coverage?.skipped ?? '—', tone: props.coverage?.skipped ? 'warning' : '' }
])
</script>

<style scoped>
.inspection-overview {
  display: flex;
  flex-direction: column;
  gap: 14px;
  margin-top: 18px;
}

.overview-meta-strip {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  gap: 12px 20px;
  padding: 13px 16px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 10px;
  background: #f8fafc;
}

.meta-item {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
}

.meta-item.is-wide {
  grid-column: span 2;
}

.meta-label {
  color: #64748b;
  font-size: 12px;
}

.meta-value {
  color: #0f172a;
  font-size: 13.5px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.overview-kpi-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(140px, 1fr));
  gap: 12px;
}

.kpi-card {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 14px 16px;
  border: 1px solid var(--el-border-color-lighter);
  border-left: 3px solid #cbd5e1;
  border-radius: 10px;
  background: #fff;
}

.kpi-label {
  color: #64748b;
  font-size: 12.5px;
}

.kpi-value {
  color: #0f172a;
  font-size: 22px;
  font-weight: 700;
  line-height: 1.2;
  font-variant-numeric: tabular-nums;
}

.kpi-card.is-success {
  border-left-color: #16a34a;
}

.kpi-card.is-success .kpi-value {
  color: #15803d;
}

.kpi-card.is-danger {
  border-left-color: #dc2626;
  background: #fffafa;
  border-color: #fecaca;
}

.kpi-card.is-danger .kpi-value {
  color: #b42318;
}

.kpi-card.is-warning {
  border-left-color: #d97706;
  background: #fffdf7;
  border-color: #fde68a;
}

.kpi-card.is-warning .kpi-value {
  color: #b45309;
}

@media (max-width: 720px) {
  .meta-item.is-wide {
    grid-column: span 1;
  }
}
</style>
