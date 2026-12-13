<template>
  <section class="monitoring-summary">
    <header class="section-header">
      <div class="title-group">
        <h3 class="detail-section-title">{{ hasExternalSources ? '监控规则评估' : '主机告警规则评估' }}</h3>
        <div class="rule-chips">
          <span class="rule-chip">已启用 {{ enabledCount }}</span>
          <span v-if="pausedCount" class="rule-chip">已暂停 {{ pausedCount }}</span>
          <span v-if="disabledCount" class="rule-chip">已停用 {{ disabledCount }}</span>
          <span v-if="historicalCount" class="rule-chip">历史 {{ historicalCount }}</span>
        </div>
      </div>
      <el-radio-group v-model="filter" size="small" aria-label="监控检查结果筛选">
        <el-radio-button value="all">全部</el-radio-button>
        <el-radio-button value="failed">异常</el-radio-button>
        <el-radio-button value="skipped">数据不足</el-radio-button>
        <el-radio-button value="passed">正常</el-radio-button>
      </el-radio-group>
    </header>
    <div class="table-box">
      <el-table class="asset-list-table" :data="rows" :row-key="row => `${row.source || 'host'}:${row.hostId}:${row.ruleId}`" empty-text="暂无匹配的监控规则">
        <el-table-column type="expand" width="36"><template #default="{ row }">
          <div class="monitor-details">
            <dl>
              <div><dt>{{ row.snapshotSource === 'alertEngine' ? '评估时间' : '采样时间' }}</dt><dd>{{ time(row.snapshotAt) }}</dd></div>
              <div v-if="row.evaluationReason"><dt>判断依据</dt><dd>{{ row.evaluationReason }}</dd></div>
              <div><dt>规则版本</dt><dd>{{ row.revision || '未记录' }}</dd></div>
              <div><dt>周期末告警中</dt><dd>{{ row.firingAtEnd }}</dd></div>
              <div><dt>周期内恢复</dt><dd>{{ row.recoveredInPeriod }}</dd></div>
              <div><dt>周期内关闭</dt><dd>{{ row.closedInPeriod }}</dd></div>
            </dl>
            <template v-if="row.lifecycle?.length">
              <h4>规则启停与变更</h4>
              <el-table class="asset-list-table" :data="row.lifecycle">
                <el-table-column label="时间" min-width="180"><template #default="{ row: event }">{{ time(event.occurredAt) }}</template></el-table-column>
                <el-table-column label="操作" min-width="125"><template #default="{ row: event }">{{ inspectionRuleAction(event) }}</template></el-table-column>
                <el-table-column label="版本" width="75"><template #default="{ row: event }">{{ event.revision || '—' }}</template></el-table-column>
                <el-table-column prop="target" label="监控对象" min-width="160" />
                <el-table-column prop="condition" label="告警条件" min-width="250" />
              </el-table>
            </template>
          </div>
        </template></el-table-column>
        <el-table-column v-if="hasExternalSources" prop="sourceName" label="监控来源" min-width="130" />
        <el-table-column prop="ruleName" label="告警规则" min-width="190" />
        <el-table-column label="作用主机" min-width="150"><template #default="{ row }">{{ row.hostIp || row.hostName || '—' }}</template></el-table-column>
        <el-table-column prop="monitorObject" label="监控对象" min-width="160" show-overflow-tooltip />
        <el-table-column label="规则状态" width="104"><template #default="{ row }"><el-tag size="small" :type="row.ruleState === 'enabled' ? 'success' : 'info'">{{ row.ruleState === 'enabled' ? '已启用' : row.ruleState === 'paused' ? '已暂停' : row.ruleState === 'disabled' ? '已停用' : '历史规则' }}</el-tag></template></el-table-column>
        <el-table-column prop="condition" label="告警条件" min-width="240" show-overflow-tooltip />
        <el-table-column label="当前检测值" min-width="130"><template #default="{ row }">{{ row.currentValue || '未记录' }}</template></el-table-column>
        <el-table-column label="周期告警" min-width="130"><template #default="{ row }"><div>{{ count(row) }}</div><div v-if="row.alertCount" class="sub-duration">{{ row.alertDurationKnown ? duration(row.alertDurationSeconds) : '持续时间未确认' }}</div></template></el-table-column>
        <el-table-column label="检查结果" width="110"><template #default="{ row }"><el-tag size="small" :type="tone(monitorCheckStatus(row))">{{ row.ruleState === 'paused' ? '已暂停' : status(monitorCheckStatus(row)) }}</el-tag></template></el-table-column>
      </el-table>
    </div>
    <InspectionMonitoringCoverage :items="rows" :batch="batch" />
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { InspectionMonitoringSummary, InspectionMonitorPeriodItem } from '@/api/hostInspectionWorkflow'
import { formatReportTime as time, formatAlertDuration as duration, checkStatusName as status, monitorCheckStatus } from '../reportPresentation'
import InspectionMonitoringCoverage from './InspectionMonitoringCoverage.vue'
import { inspectionRuleAction } from '@/api/inspectionRule'
const props = defineProps<{ summary?: InspectionMonitoringSummary; batch?: boolean; reportId?: number }>()
const filter = ref('all')
const hasExternalSources = computed(() => props.summary?.items?.some(item => item.source && item.source !== 'host'))
const enabledCount = computed(() => props.summary?.items?.filter(item => item.ruleState === 'enabled').length || 0)
const pausedCount = computed(() => props.summary?.items?.filter(item => item.ruleState === 'paused').length || 0)
const disabledCount = computed(() => props.summary?.items?.filter(item => item.ruleState === 'disabled').length || 0)
const historicalCount = computed(() => props.summary?.items?.filter(item => item.ruleState === 'historical').length || 0)
const rows = computed(() => (props.summary?.items || []).filter(item => filter.value === 'all' || monitorCheckStatus(item) === filter.value))
const tone = (value: string) => value === 'passed' ? 'success' : value === 'failed' ? 'danger' : value === 'skipped' ? 'warning' : 'info'
const count = (item: InspectionMonitorPeriodItem) => `${item.alertCount ?? 0} 次`
watch(() => props.reportId, () => { filter.value = 'all' })
</script>

<style scoped>
.monitoring-summary { margin: 24px 0; }
.section-header { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 12px; margin-bottom: 12px; }
.title-group { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; }
.detail-section-title { display: flex; align-items: center; gap: 8px; margin: 0; color: #0f172a; font-size: 16px; font-weight: 600; }
.detail-section-title::before { content: ''; width: 3px; height: 16px; border-radius: 2px; background: #d4af37; }
.rule-chips { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; }
.rule-chip { display: inline-flex; align-items: center; height: 21px; padding: 0 8px; border-radius: 999px; background: #f1f5f9; color: #475569; font-size: 12px; font-variant-numeric: tabular-nums; }
.table-box { border: 1px solid var(--el-border-color-lighter); border-radius: 10px; overflow: hidden; }
.sub-duration { color: #64748b; font-size: 12px; }
.monitor-details { padding: 14px 24px 18px; background: #fafbfc; }
dl { display: flex; flex-wrap: wrap; gap: 16px 36px; margin: 0; font-size: 13.5px; }
dt { color: #64748b; font-size: 12px; margin-bottom: 4px; }
dd { margin: 0; color: #0f172a; }
h4 { font-size: 14px; font-weight: 600; margin: 16px 0 8px; color: #0f172a; }
:deep(.el-table__cell) { padding-block: 12px; }
</style>
