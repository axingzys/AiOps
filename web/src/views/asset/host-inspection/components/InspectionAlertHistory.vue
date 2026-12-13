<template>
  <section class="alert-history">
    <header class="section-heading">
      <h3 class="detail-section-title">{{ compact ? '统计周期告警记录' : '周期告警记录' }}</h3>
      <div class="history-tools">
        <span v-if="history?.updatedAt" class="updated-hint">更新于 {{ formatTime(history.updatedAt) }}</span>
        <el-tag v-if="history?.dataStatus === 'unavailable'" size="small" type="warning">告警数据不可用</el-tag>
        <el-button size="small" :loading="refreshing" @click="$emit('refresh')">刷新</el-button>
      </div>
    </header>
    <div v-if="compact && !history?.items?.length" class="clean-pass-banner">
      <i class="pass-dot" aria-hidden="true" />
      <span>统计周期内告警 0 次</span>
    </div>
    <template v-else>
      <div class="alert-stat-strip">
        <div v-for="stat in totals" :key="stat.label" class="alert-stat-item" :class="stat.tone ? `is-${stat.tone}` : ''">
          <span>{{ stat.label }}</span>
          <strong>{{ stat.value }}</strong>
        </div>
      </div>
      <div class="table-box">
        <el-table class="asset-list-table" :data="history?.items || []" :row-key="row => `${row.source || 'host'}:${row.episodeKey}`" :empty-text="history?.dataStatus === 'unavailable' ? '暂时无法读取告警记录' : '统计周期内无告警记录'">
          <el-table-column v-if="!compact" type="expand" width="36">
            <template #default="{ row }">
              <dl class="record-details">
                <div><dt>触发阈值</dt><dd>{{ row.threshold || '—' }}</dd></div>
                <div><dt>恢复阈值</dt><dd>{{ row.recoveryThreshold || '—' }}</dd></div>
                <div v-if="row.closedAt"><dt>关闭时间</dt><dd>{{ formatTime(row.closedAt) }}</dd></div>
                <div v-if="row.closeReason"><dt>关闭原因</dt><dd>{{ row.closeReason }}</dd></div>
                <div v-if="row.historySource === 'legacy'"><dt>记录来源</dt><dd>历史告警快照</dd></div>
              </dl>
            </template>
          </el-table-column>
          <el-table-column v-if="batch" label="主机" min-width="150"><template #default="{ row }">{{ row.hostIp || row.hostName }}</template></el-table-column>
          <el-table-column v-if="history?.items?.some(item => item.source && item.source !== 'host')" prop="sourceName" label="监控来源" min-width="130" />
          <el-table-column prop="ruleName" label="告警名称" min-width="180" show-overflow-tooltip />
          <el-table-column v-if="!compact" prop="monitorObject" label="监控对象" min-width="150" show-overflow-tooltip />
          <el-table-column v-if="!compact" label="触发值" width="110"><template #default="{ row }">{{ row.triggerValue || '未记录' }}</template></el-table-column>
          <el-table-column v-if="!compact" label="恢复值" width="110"><template #default="{ row }">{{ row.recoveryValue || '—' }}</template></el-table-column>
          <el-table-column label="状态" width="116"><template #default="{ row }"><el-tag size="small" :type="row.status === 'firing' ? 'danger' : row.status === 'resolved' ? 'success' : 'info'">{{ statusName(row.status) }}</el-tag><div v-if="row.recoveredAfterPeriod" class="after-note">报告后恢复</div><div v-else-if="row.closedAfterPeriod" class="after-note">报告后关闭</div></template></el-table-column>
          <el-table-column label="发现时间" width="174"><template #default="{ row }">{{ formatTime(row.startsAt) }}</template></el-table-column>
          <el-table-column label="恢复 / 关闭时间" width="174"><template #default="{ row }">{{ row.recoveredAt || row.closedAt ? formatTime(row.recoveredAt || row.closedAt) : row.status === 'firing' ? '尚未恢复' : '—' }}</template></el-table-column>
          <el-table-column label="周期内持续" min-width="110"><template #default="{ row }">{{ duration(row.periodDurationSeconds) }}</template></el-table-column>
        </el-table>
      </div>
    </template>
  </section>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import type { InspectionAlertHistory } from '@/api/hostInspectionWorkflow'
import { formatReportTime as formatTime, formatAlertDuration as duration, alertStatusName as statusName } from '../reportPresentation'
const props = defineProps<{ history?: InspectionAlertHistory; refreshing?: boolean; batch?: boolean; compact?: boolean }>()
defineEmits<{ (event: 'refresh'): void }>()
const totals = computed(() => {
  const h = props.history
  return [
    { label: '告警次数', value: h?.total ?? '—', tone: '' },
    { label: '告警中', value: h?.firing ?? '—', tone: h?.firing ? 'danger' : '' },
    { label: '已恢复', value: h?.recovered ?? '—', tone: '' },
    { label: '已关闭', value: h?.closed ?? '—', tone: '' },
    ...(h?.unknown ? [{ label: '恢复待核实', value: h.unknown, tone: 'warning' }] : []),
    ...(!props.compact && h?.dataStatus === 'partial' ? [{ label: '完整记录起始', value: h.recordedSince ? formatTime(h.recordedSince) : '未记录', tone: '' }] : [])
  ]
})
</script>
<style scoped>
.alert-history { margin: 24px 0; }
.section-heading, .history-tools { display: flex; align-items: center; flex-wrap: wrap; gap: 10px 16px; }
.section-heading { justify-content: space-between; margin-bottom: 12px; }
.detail-section-title { display: flex; align-items: center; gap: 8px; margin: 0; color: #0f172a; font-size: 16px; font-weight: 600; }
.detail-section-title::before { content: ''; width: 3px; height: 16px; border-radius: 2px; background: #d4af37; }
.updated-hint { color: #64748b; font-size: 12.5px; }
.clean-pass-banner { display: flex; align-items: center; gap: 8px; padding: 12px 16px; border: 1px solid #e2e8f0; border-radius: 10px; background: #f8fafc; color: #475569; font-size: 13.5px; }
.pass-dot { width: 8px; height: 8px; border-radius: 50%; background: #16a34a; flex-shrink: 0; }
.alert-stat-strip { display: flex; flex-wrap: wrap; gap: 10px; margin-bottom: 12px; }
.alert-stat-item { display: inline-flex; align-items: center; gap: 8px; padding: 8px 14px; border: 1px solid var(--el-border-color-lighter); border-radius: 8px; background: #f8fafc; font-size: 13px; color: #64748b; }
.alert-stat-item strong { color: #0f172a; font-size: 15px; font-weight: 600; font-variant-numeric: tabular-nums; }
.alert-stat-item.is-danger { background: #fffafa; border-color: #fecaca; }
.alert-stat-item.is-danger strong { color: #b42318; }
.table-box { border: 1px solid var(--el-border-color-lighter); border-radius: 10px; overflow: hidden; }
.after-note { color: #64748b; font-size: 11.5px; margin-top: 2px; }
.record-details { padding: 12px 24px; margin: 0; background: #fafbfc; display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 16px; font-size: 13.5px; }
.record-details dt { color: #64748b; font-size: 12px; margin-bottom: 4px; }
.record-details dd { margin: 0; color: #0f172a; overflow-wrap: anywhere; }
:deep(.el-table__cell) { padding-block: 12px; }
</style>
