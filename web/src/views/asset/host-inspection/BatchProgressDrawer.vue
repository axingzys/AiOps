<template>
  <InspectionDetailShell :model-value="modelValue" :embedded="embedded" title="巡检汇总报告" @close="handleClose">
    <article v-loading="loading" class="batch-report">
      <el-alert v-if="loadError" :title="loadError" type="error" :closable="false" class="detail-error" />
      <template v-if="batch">
        <header class="batch-heading">
          <div class="heading-main">
            <div class="heading-title-row">
              <h2>{{ batch.batchName || '巡检汇总报告' }}</h2>
              <el-tag :type="statusType(batch.status)">{{ statusText(batch.status) }}</el-tag>
            </div>
            <div class="heading-sub-strip">
              <span v-if="batch.batchNo" class="insp-mono">编号 {{ batch.batchNo }}</span>
              <template v-if="batch.operatorName">
                <span class="insp-sep" aria-hidden="true">·</span>
                <span>发起人：{{ batch.operatorName }}</span>
              </template>
              <template v-if="batch.siteGatewayNames?.length">
                <span class="insp-sep" aria-hidden="true">·</span>
                <span>站点网关：{{ batch.siteGatewayNames.join('、') }}</span>
              </template>
            </div>
          </div>
          <div class="batch-actions">
            <el-button v-if="failedCount && isInspectionTerminal(batch.status)" :loading="retrying" @click="retryFailed">
              重试失败主机 ({{ failedCount }})
            </el-button>
            <el-button :disabled="!canEmailBatch" @click="handleEmail">发送邮件</el-button>
            <el-dropdown @command="handleCommand">
              <el-button type="primary" class="asset-primary-action" :disabled="!canExportBatch" :loading="exporting">
                导出报告<el-icon class="dropdown-icon"><ArrowDown /></el-icon>
              </el-button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item v-for="option in exportOptions" :key="option.command" :command="option.command" :divided="option.divided">
                    {{ option.label }}
                  </el-dropdown-item>
                  <el-dropdown-item command="email-logs" divided>邮件发送记录</el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
          </div>
        </header>

        <el-alert v-if="batch.errorMessage" :title="batch.errorMessage" type="error" :closable="false" class="detail-error" />

        <div v-if="isInspectionActive(batch.status)" class="execution-progress">
          <div class="progress-text-row">
            <span>正在执行批量巡检</span>
            <strong>已完成 {{ progress.done }} / {{ progress.total }} 台主机</strong>
          </div>
          <el-progress :percentage="progress.percent" :stroke-width="6" />
        </div>

        <InspectionAIOpsCard
          v-if="batch?.id && !isInspectionActive(batch.status)"
          :inspection-id="Number(batch.id)"
          :is-batch="true"
        />

        <InspectionOverview
          :generated-at="batch.finishedAt || batch.createdAt"
          :template-name="batch.templateName"
          :history="batch.alertHistory"
          :coverage="batch.coverage"
          :hosts="batch.totalHosts"
        />

        <section class="host-results">
          <header class="section-header">
            <h3 class="detail-section-title">
              主机检查汇总
              <span class="section-count-pill">{{ filteredItems.length }} / {{ items.length }} 台</span>
            </h3>
            <el-radio-group v-model="itemFilter" size="small" aria-label="筛选主机结果">
              <el-radio-button value="all">全部</el-radio-button>
              <el-radio-button value="risk">有异常</el-radio-button>
              <el-radio-button value="insufficient">数据不足</el-radio-button>
              <el-radio-button value="failed">执行失败</el-radio-button>
            </el-radio-group>
          </header>

          <div class="table-box">
            <el-table class="asset-list-table" :data="filteredItems" row-key="id" empty-text="没有符合筛选条件的主机">
              <el-table-column label="主机" min-width="170">
                <template #default="{ row }">
                  <div class="insp-cell-stack">
                    <strong class="host-primary">{{ row.hostName }}</strong>
                    <span v-if="row.hostIp && row.hostIp !== row.hostName" class="insp-cell-sub insp-mono">{{ row.hostIp }}</span>
                  </div>
                </template>
              </el-table-column>
              <el-table-column v-if="hasSiteGateway" label="站点网关" min-width="124">
                <template #default="{ row }">
                  <span v-if="row.siteGatewayName" class="site-gateway-cell">
                    <span>{{ row.siteGatewayName }}</span>
                    <el-tag v-if="row.siteGatewayRole === 'self'" size="small" effect="plain" type="info">本机</el-tag>
                  </span>
                  <span v-else class="site-gateway-direct">直连</span>
                </template>
              </el-table-column>
              <el-table-column label="操作系统" prop="os" min-width="148" show-overflow-tooltip>
                <template #default="{ row }">{{ row.os || '—' }}</template>
              </el-table-column>
              <el-table-column label="执行状态" width="94">
                <template #default="{ row }">
                  <el-tag size="small" :type="statusType(row.status)">{{ statusText(row.status) }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column label="检查项" width="74">
                <template #default="{ row }"><span class="insp-mono">{{ row.coverage?.applicable ?? '—' }}</span></template>
              </el-table-column>
              <el-table-column label="正常" width="68">
                <template #default="{ row }"><span class="insp-mono num-pass">{{ row.coverage?.passed ?? '—' }}</span></template>
              </el-table-column>
              <el-table-column label="异常" width="66">
                <template #default="{ row }">
                  <span class="insp-mono" :class="row.coverage?.failed > 0 ? 'num-danger' : 'num-zero'">
                    {{ row.coverage?.failed ?? '—' }}
                  </span>
                </template>
              </el-table-column>
              <el-table-column label="数据不足" width="84">
                <template #default="{ row }">
                  <span class="insp-mono" :class="row.coverage?.skipped > 0 ? 'num-warning' : 'num-zero'">
                    {{ row.coverage?.skipped ?? '—' }}
                  </span>
                </template>
              </el-table-column>
              <el-table-column label="进程数" width="90">
                <template #default="{ row }">
                  <span class="insp-mono">
                    {{ row.processCount ?? '—' }}{{ row.processCount != null && !row.processComplete ? '（部分）' : '' }}
                  </span>
                </template>
              </el-table-column>
              <el-table-column label="启用规则" width="84">
                <template #default="{ row }"><span class="insp-mono">{{ row.enabledRuleCount ?? 0 }}</span></template>
              </el-table-column>
              <el-table-column label="周期告警" width="84">
                <template #default="{ row }">
                  <span class="insp-mono" :class="(row.alertHistory?.total ?? 0) > 0 ? 'num-danger' : 'num-zero'">
                    {{ row.alertHistory?.total ?? 0 }}
                  </span>
                </template>
              </el-table-column>
              <el-table-column label="操作" width="90" fixed="right">
                <template #default="{ row }">
                  <el-button link type="primary" :disabled="!row.reportId" @click="emit('open-report', row.reportId)">
                    查看报告
                  </el-button>
                </template>
              </el-table-column>
            </el-table>
          </div>
        </section>

        <InspectionBatchExceptions :items="batch.exceptions" :batch-id="batchId" @open-report="emit('open-report', $event)" />
        <InspectionAlertHistory :history="batch.alertHistory" batch compact :refreshing="refreshing" @refresh="loadBatch" />

        <el-collapse class="report-appendix">
          <el-collapse-item title="报告归档信息" name="info">
            <dl class="batch-meta">
              <div><dt>报告编号</dt><dd class="insp-mono">{{ batch.batchNo }}</dd></div>
              <div v-if="batch.siteGatewayNames?.length"><dt>站点网关</dt><dd>{{ batch.siteGatewayNames.join('、') }}</dd></div>
              <div><dt>发起人</dt><dd>{{ batch.operatorName || '—' }}</dd></div>
            </dl>
          </el-collapse-item>
          <el-collapse-item title="报告发送与投递记录" name="deliveries">
            <InspectionDeliveries :batch-id="batch.id" :active="isInspectionActive(batch.status)" />
          </el-collapse-item>
        </el-collapse>
      </template>
    </article>
  </InspectionDetailShell>
  <EmailReportDialog v-model="emailDialogVisible" target-type="batch" :target-id="emailBatchId" :target-meta="emailTargetMeta" />
  <EmailLogDrawer v-model="emailLogVisible" target-type="batch" :target-id="emailBatchId" />
</template>

<script setup lang="ts">
import './inspectionWorkspace.css'
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { ArrowDown } from '@element-plus/icons-vue'
import { getHostInspectionBatch, exportHostInspectionBatch, type HostInspectionEmailReportScope, type HostInspectionExportFormat } from '@/api/hostInspection'
import { retryFailedInspection } from '@/api/hostInspectionWorkflow'
import { createIdempotencyKey } from '@/utils/idempotency'
import InspectionDeliveries from './components/InspectionDeliveries.vue'
import { downloadBlob } from '@/utils/download'
import InspectionDetailShell from './components/InspectionDetailShell.vue'
import InspectionBatchExceptions from './components/InspectionBatchExceptions.vue'
import InspectionAlertHistory from './components/InspectionAlertHistory.vue'
import InspectionOverview from './components/InspectionOverview.vue'
import EmailReportDialog from './EmailReportDialog.vue'
import EmailLogDrawer from './EmailLogDrawer.vue'
import InspectionAIOpsCard from '@/components/aiops/InspectionAIOpsCard.vue'
import { useInspectionDetail } from './useInspectionDetail'
import { hasInspectionFailure, isInspectionActive, isInspectionTerminal, inspectionProgress, inspectionStatusText as statusText, inspectionStatusType as statusType } from './inspectionDetailPresentation'

const props = defineProps<{ modelValue: boolean; batchId?: number; embedded?: boolean }>()
const emit = defineEmits<{ (e: 'update:modelValue', value: boolean): void; (e: 'open-report', reportId: number): void; (e: 'open-batch', batchId: number): void }>()
const { data: batch, loading, refreshing, error: loadError, refresh: loadBatch } = useInspectionDetail<any>({
  id: () => props.batchId,
  enabled: () => props.modelValue,
  fetch: getHostInspectionBatch,
  status: result => result?.status,
  keepPolling: result => result?.alertHistory?.firing > 0,
  errorMessage: '获取巡检汇总失败'
})
const retrying = ref(false)
const retryFailed = async () => {
  if (!props.batchId || retrying.value) return
  retrying.value = true
  try {
    const result = await retryFailedInspection(props.batchId, createIdempotencyKey('inspection-retry'))
    ElMessage.success(`重试任务已创建，接受 ${result.acceptedHostCount} 台，跳过 ${result.skippedHostCount} 台`)
    emit('open-batch', result.batchId)
  } catch (cause: any) { ElMessage.error(cause?.message || '创建重试任务失败') }
  finally { retrying.value = false }
}
const emailDialogVisible = ref(false)
const emailLogVisible = ref(false)
const itemFilter = ref('all')
const items = computed<any[]>(() => batch.value?.items || [])
const hasSiteGateway = computed(() => Boolean(batch.value?.siteGatewayNames?.length) || items.value.some(item => Boolean(item.siteGatewayName)))
const failedCount = computed(() => items.value.filter(hasInspectionFailure).length)
const filteredItems = computed(() => items.value.filter(item => {
  if (itemFilter.value === 'risk') return item.coverage?.failed > 0 || item.monitoringSummary?.failed > 0 || item.alertHistory?.firing > 0
  if (itemFilter.value === 'failed') return hasInspectionFailure(item)
  if (itemFilter.value === 'insufficient') return item.coverage?.skipped > 0 || item.monitoringSummary?.skipped > 0
  return true
}))
const progress = computed(() => inspectionProgress(batch.value))
const canExportBatch = computed(() => isInspectionTerminal(batch.value?.status))
const canEmailBatch = computed(() => isInspectionTerminal(batch.value?.status))
const emailBatchId = computed(() => Number(batch.value?.id || props.batchId || 0))
const emailTargetMeta = computed(() => ({ batchNo: batch.value?.batchNo || '', status: statusText(batch.value?.status) }))

const handleClose = () => emit('update:modelValue', false)
const exporting = ref(false)
const exportOptions: { command: string; label: string; format: HostInspectionExportFormat; scope: HostInspectionEmailReportScope; divided?: boolean }[] = [
  { command: 'pdf', label: '汇总报告 · PDF（推荐交付）', format: 'pdf', scope: 'batch_summary' },
  { command: 'single-pdf', label: '单机详细报告 · PDF ZIP', format: 'pdf', scope: 'single_reports_zip' },
  { command: 'all-pdf', label: '全部报告 · PDF ZIP', format: 'pdf', scope: 'batch_summary_and_single_reports_zip' },
  { command: 'docx', label: '汇总报告 · Word', format: 'docx', scope: 'batch_summary', divided: true },
  { command: 'single-docx', label: '单机详细报告 · Word ZIP', format: 'docx', scope: 'single_reports_zip' },
  { command: 'all-docx', label: '全部报告 · Word ZIP', format: 'docx', scope: 'batch_summary_and_single_reports_zip' },
  { command: 'xlsx', label: '汇总报告 · Excel', format: 'xlsx', scope: 'batch_summary', divided: true },
  { command: 'single-xlsx', label: '单机详细报告 · Excel ZIP', format: 'xlsx', scope: 'single_reports_zip' },
  { command: 'all-xlsx', label: '全部报告 · Excel ZIP', format: 'xlsx', scope: 'batch_summary_and_single_reports_zip' }
]
const handleCommand = async (command: string) => {
  if (command === 'email-logs') { handleEmailLogs(); return }
  const option = exportOptions.find(item => item.command === command)
  if (!option) return
  if (!props.batchId || !canExportBatch.value || exporting.value) return
  exporting.value = true
  try {
    const response = await exportHostInspectionBatch(props.batchId, option.format, option.scope)
    const extension = option.scope === 'batch_summary' ? option.format : 'zip'
    await downloadBlob(response as any, `${batch.value?.batchNo || 'inspection'}.${extension}`)
  } catch (error: any) { ElMessage.error(error.message || '导出失败') }
  finally { exporting.value = false }
}
const handleEmail = () => { if (canEmailBatch.value && emailBatchId.value) emailDialogVisible.value = true }
const handleEmailLogs = () => { if (emailBatchId.value) emailLogVisible.value = true }
watch(() => [props.modelValue, props.batchId], () => {
  itemFilter.value = 'all'
  emailDialogVisible.value = false
  emailLogVisible.value = false
})
</script>

<style scoped>
.batch-report {
  min-height: 240px;
  color: var(--el-text-color-primary);
}

.detail-error {
  margin-bottom: 14px;
}

.batch-heading {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 16px;
  padding-bottom: 16px;
  border-bottom: 1px solid var(--el-border-color-lighter);
}

.heading-main {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.heading-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.heading-title-row h2 {
  margin: 0;
  color: #0f172a;
  font-size: 21px;
  font-weight: 600;
  line-height: 1.35;
}

.heading-sub-strip {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 8px;
  color: #64748b;
  font-size: 13px;
}

.batch-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.batch-actions .el-button {
  margin: 0;
}

.dropdown-icon {
  margin-left: 6px;
}

.execution-progress {
  margin: 16px 0 4px;
  padding: 14px 16px;
  border: 1px solid #bfdbfe;
  border-radius: 10px;
  background: #eff6ff;
}

.progress-text-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 8px;
  font-size: 13.5px;
  color: #1e40af;
}

.host-results {
  margin: 24px 0;
}

.section-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
  margin-bottom: 12px;
}

.detail-section-title {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0;
  color: #0f172a;
  font-size: 16px;
  font-weight: 600;
}

.detail-section-title::before {
  content: '';
  width: 3px;
  height: 16px;
  border-radius: 2px;
  background: #d4af37;
}

.section-count-pill {
  display: inline-flex;
  align-items: center;
  height: 21px;
  padding: 0 8px;
  border-radius: 999px;
  background: #f1f5f9;
  color: #475569;
  font-size: 12px;
  font-weight: 500;
  font-variant-numeric: tabular-nums;
}

.table-box {
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 10px;
  overflow: hidden;
}

.host-primary {
  color: #111827;
  font-size: 13.5px;
  font-weight: 600;
}

.num-pass {
  color: #15803d;
}

.num-danger {
  color: #b42318;
  font-weight: 700;
}

.num-warning {
  color: #b45309;
  font-weight: 600;
}

.num-zero {
  color: #94a3b8;
}

.site-gateway-cell {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.site-gateway-direct {
  color: #64748b;
}

.report-appendix {
  margin-top: 24px;
}

.batch-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 14px 36px;
  margin: 8px 0;
  font-size: 13.5px;
}

.batch-meta > div {
  display: flex;
  gap: 10px;
}

.batch-meta dt {
  color: #64748b;
}

.batch-meta dd {
  margin: 0;
  color: #0f172a;
}

:deep(.el-table__cell) {
  padding-block: 12px;
}

@media (max-width: 760px) {
  .heading-title-row h2 {
    font-size: 19px;
  }
}
</style>
