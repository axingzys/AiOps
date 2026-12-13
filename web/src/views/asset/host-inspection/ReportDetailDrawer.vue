<template>
  <InspectionDetailShell :model-value="modelValue" :embedded="embedded" title="巡检报告" @close="emit('update:modelValue', false)">
    <article v-loading="loading" class="inspection-report">
      <el-alert v-if="loadError" :title="loadError" type="error" :closable="false" class="detail-error">
        <el-button link type="primary" @click="loadDetail">重试</el-button>
      </el-alert>
      <template v-if="detail?.report">
        <header class="report-heading">
          <div class="heading-main">
            <div class="heading-title-row">
              <h2>{{ detail.report.hostName || detail.report.hostIp }}</h2>
              <el-tag :type="statusType(detail.report.status)">{{ statusText(detail.report.status) }}</el-tag>
            </div>
            <div class="heading-sub-strip">
              <span v-if="detail.report.hostIp && detail.report.hostIp !== detail.report.hostName" class="insp-mono">
                {{ detail.report.hostIp }}
              </span>
              <template v-if="detail.report.reportNo">
                <span v-if="detail.report.hostIp && detail.report.hostIp !== detail.report.hostName" class="insp-sep" aria-hidden="true">·</span>
                <span class="insp-mono">编号 {{ detail.report.reportNo }}</span>
              </template>
              <template v-if="detail.report.operatorName">
                <span class="insp-sep" aria-hidden="true">·</span>
                <span>发起人：{{ detail.report.operatorName }}</span>
              </template>
            </div>
          </div>
          <div class="report-actions">
            <el-button :disabled="isActive" @click="handleRerun">重新巡检</el-button>
            <el-button :disabled="isActive" @click="emit('email', { ...detail.report, id: reportId })">发送邮件</el-button>
            <el-dropdown @command="handleCommand">
              <el-button type="primary" class="asset-primary-action" :loading="exporting" :disabled="isActive">
                导出报告<el-icon class="dropdown-icon"><ArrowDown /></el-icon>
              </el-button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item command="pdf">PDF 报告（推荐交付）</el-dropdown-item>
                  <el-dropdown-item command="docx" divided>Word 文档</el-dropdown-item>
                  <el-dropdown-item command="xlsx">Excel 表格</el-dropdown-item>
                  <el-dropdown-item command="email-logs" divided>邮件发送记录</el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
          </div>
        </header>

        <el-alert v-if="detail.report.errorMessage" :title="detail.report.errorMessage" type="error" :closable="false" class="detail-error" />

        <InspectionAIOpsCard
          v-if="reportId && !isActive"
          :inspection-id="Number(reportId)"
          :is-batch="false"
        />

        <InspectionOverview
          :generated-at="detail.report.generatedAt || detail.report.createdAt"
          :template-name="detail.report.templateName"
          :history="detail.alertHistory"
          :coverage="detail.coverage"
          :basic-information="detail.basicInformation"
        />
        <InspectionMonitoringSummary :summary="detail.monitoringSummary" :report-id="reportId" />
        <InspectionAlertHistory :history="detail.alertHistory" :refreshing="refreshing" @refresh="loadDetail" />
        <InspectionChecks :report-id="reportId || 0" :checks="detail.checks || []" :exclude-processes="!!detail.processSnapshot" />
        <InspectionProcesses v-if="detail.processSnapshot" :report-id="reportId" :snapshot="detail.processSnapshot" />

        <el-collapse class="report-appendix">
          <el-collapse-item v-for="appendix in appendices" :key="appendix.key" :name="appendix.key" :title="appendix.title">
            <el-table class="asset-list-table" :data="appendix.rows" empty-text="暂无记录">
              <el-table-column v-for="column in appendix.columns" :key="column.key" :prop="column.key" :label="column.label" min-width="150" show-overflow-tooltip />
            </el-table>
          </el-collapse-item>
          <el-collapse-item title="报告归档信息" name="report-info">
            <dl class="report-meta">
              <div><dt>报告编号</dt><dd class="insp-mono">{{ detail.report.reportNo }}</dd></div>
              <div><dt>模板版本</dt><dd class="insp-mono">v{{ detail.report.templateVersion || 1 }}</dd></div>
              <div><dt>发起人</dt><dd>{{ detail.report.operatorName || '—' }}</dd></div>
            </dl>
          </el-collapse-item>
        </el-collapse>
      </template>
    </article>
  </InspectionDetailShell>
</template>

<script setup lang="ts">
import './inspectionWorkspace.css'
import { computed, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { ArrowDown } from '@element-plus/icons-vue'
import { getHostInspectionReport, exportHostInspectionReport } from '@/api/hostInspection'
import { downloadBlob } from '@/utils/download'
import InspectionDetailShell from './components/InspectionDetailShell.vue'
import InspectionChecks from './components/InspectionChecks.vue'
import InspectionMonitoringSummary from './components/InspectionMonitoringSummary.vue'
import InspectionAlertHistory from './components/InspectionAlertHistory.vue'
import InspectionOverview from './components/InspectionOverview.vue'
import InspectionProcesses from './components/InspectionProcesses.vue'
import InspectionAIOpsCard from '@/components/aiops/InspectionAIOpsCard.vue'
import { useInspectionDetail } from './useInspectionDetail'
import { isInspectionActive, inspectionStatusText as statusText, inspectionStatusType as statusType } from './inspectionDetailPresentation'

const props = defineProps<{ modelValue: boolean; reportId?: number; embedded?: boolean }>()
const emit = defineEmits<{ (e: 'update:modelValue', value: boolean): void; (e: 'rerun', host: any): void; (e: 'email', report: any): void; (e: 'email-logs', reportId: number): void }>()
const { data: detail, loading, refreshing, error: loadError, refresh: loadDetail } = useInspectionDetail<any>({
  id: () => props.reportId,
  enabled: () => props.modelValue,
  fetch: getHostInspectionReport,
  status: result => result?.report?.status,
  keepPolling: result => result?.alertHistory?.firing > 0,
  errorMessage: '获取巡检报告失败'
})
const isActive = computed(() => isInspectionActive(detail.value?.report?.status))
const exporting = ref(false)
const handleCommand = async (command: string) => {
  if (!props.reportId) return
  if (command === 'email-logs') { emit('email-logs', props.reportId); return }
  if (command !== 'pdf' && command !== 'docx' && command !== 'xlsx') return
  if (isActive.value || exporting.value) return
  exporting.value = true
  try {
    const response = await exportHostInspectionReport(props.reportId, command)
    await downloadBlob(response as any, `${detail.value?.report?.reportNo || 'inspection'}.${command}`)
  } catch (error: any) { ElMessage.error(error.message || '导出失败') }
  finally { exporting.value = false }
}
const handleRerun = () => {
  const report = detail.value?.report
  if (report?.hostId && !isActive.value) emit('rerun', { id: report.hostId, name: report.hostName, ip: report.hostIp })
}
const appendices = computed(() => {
  const d = detail.value
  const options = [
    { key: 'disk', title: '附录 · 本地文件系统', rows: (d?.diskItems || []).filter((disk: any) => disk.storageType !== 'network'), columns: [{ key: 'device', label: '设备' }, { key: 'mountPoint', label: '挂载点' }, { key: 'fstype', label: '文件系统' }, { key: 'summaryMountPoint', label: '共用文件系统' }, { key: 'usage', label: '使用率（%）' }] },
    { key: 'disk-network', title: '附录 · 网络文件系统（NFS / SMB）', rows: (d?.diskItems || []).filter((disk: any) => disk.storageType === 'network'), columns: [{ key: 'device', label: '共享来源' }, { key: 'mountPoint', label: '挂载点' }, { key: 'fstype', label: '文件系统' }, { key: 'usage', label: '使用率（%）' }] },
    { key: 'network', title: '附录 · 监听端口明细', rows: d?.networkPorts || [], columns: [{ key: 'protocol', label: '协议' }, { key: 'listenAddr', label: '监听地址' }, { key: 'port', label: '端口' }, { key: 'displayName', label: '进程' }] },
    { key: 'process', title: '附录 · 进程明细', rows: d?.processItems || [], columns: [{ key: 'pid', label: 'PID' }, { key: 'displayName', label: '进程' }, { key: 'cpuPercent', label: 'CPU（%）' }, { key: 'memoryPercent', label: '内存（%）' }] },
    { key: 'agent', title: '附录 · Agent 状态信息', rows: d?.agentItems || [], columns: [{ key: 'label', label: '项目' }, { key: 'value', label: '值' }] }
  ]
  return options.filter(item =>
    d?.templateSnapshot?.appendices?.includes(item.key === 'disk-network' ? 'disk' : item.key) &&
    !(item.key === 'process' && d?.processSnapshot) &&
    !(item.key === 'disk-network' && !item.rows.length)
  )
})
</script>

<style scoped>
.inspection-report {
  min-height: 280px;
  color: var(--el-text-color-primary);
}

.detail-error {
  margin-bottom: 14px;
}

.report-heading {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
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
  flex-wrap: wrap;
  gap: 10px;
  align-items: center;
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

.report-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
}

.report-actions .el-button {
  margin: 0;
}

.dropdown-icon {
  margin-left: 6px;
}

.report-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 14px 36px;
  margin: 8px 0;
  font-size: 13.5px;
}

.report-meta > div {
  display: flex;
  gap: 10px;
}

.report-meta dt {
  color: #64748b;
}

.report-meta dd {
  margin: 0;
  color: #0f172a;
}

.report-appendix {
  margin-top: 24px;
}

:deep(.el-collapse-item__header) {
  font-size: 14.5px;
  font-weight: 500;
}

@media (max-width: 760px) {
  .heading-title-row h2 {
    font-size: 19px;
  }

  .report-actions {
    width: 100%;
  }
}
</style>
