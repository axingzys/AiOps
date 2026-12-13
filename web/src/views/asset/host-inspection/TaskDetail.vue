<template>
  <div class="inspection-task-page">
    <header class="task-nav-bar">
      <div class="nav-left">
        <el-button link :icon="ArrowLeft" class="back-btn" @click="handleBack">
          {{ parentBatchId ? '返回汇总报告' : '返回巡检报告' }}
        </el-button>
        <span class="nav-divider" aria-hidden="true">/</span>
        <span class="nav-context">{{ kind === 'batch' ? '批量与站点汇总报告' : '单机巡检详细报告' }}</span>
      </div>
    </header>

    <el-result v-if="!validRoute" icon="warning" title="无效的巡检报告">
      <template #extra><el-button @click="router.push('/asset/host-inspections')">返回报告列表</el-button></template>
    </el-result>

    <div v-else class="task-content">
      <BatchProgressDrawer
        v-if="kind === 'batch'"
        :model-value="true"
        :batch-id="taskId"
        embedded
        @open-report="openReport"
        @open-batch="openBatch"
      />
      <ReportDetailDrawer
        v-else
        :model-value="true"
        :report-id="taskId"
        embedded
        @rerun="openRerun"
        @email="openEmail"
        @email-logs="openEmailLogs"
      />
    </div>

    <RunInspectionDialog v-model="runVisible" :host="selectedHost" @created="handleCreated" />
    <EmailReportDialog v-model="emailVisible" target-type="report" :target-id="selectedReport?.id" :target-meta="selectedReport" />
    <EmailLogDrawer v-model="emailLogsVisible" target-type="report" :target-id="emailLogReportId" />
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft } from '@element-plus/icons-vue'
import BatchProgressDrawer from './BatchProgressDrawer.vue'
import ReportDetailDrawer from './ReportDetailDrawer.vue'
import RunInspectionDialog from './RunInspectionDialog.vue'
import EmailReportDialog from './EmailReportDialog.vue'
import EmailLogDrawer from './EmailLogDrawer.vue'

const route = useRoute()
const router = useRouter()
const kind = computed(() => String(route.params.kind || ''))
const taskId = computed(() => Number(route.params.id))
const validRoute = computed(() => ['report', 'batch'].includes(kind.value) && Number.isSafeInteger(taskId.value) && taskId.value > 0)
const parentBatchId = computed(() => {
  const id = Number(route.query.batchId)
  return kind.value === 'report' && Number.isSafeInteger(id) && id > 0 ? id : undefined
})
const runVisible = ref(false)
const selectedHost = ref<any>()
const emailVisible = ref(false)
const selectedReport = ref<any>()
const emailLogsVisible = ref(false)
const emailLogReportId = ref<number>()

const handleBack = () => router.push(parentBatchId.value ? `/asset/host-inspections/tasks/batch/${parentBatchId.value}` : '/asset/host-inspections')
const openBatch = (id: number) => router.push(`/asset/host-inspections/tasks/batch/${id}`)
const openReport = (id: number) => router.push({ path: `/asset/host-inspections/tasks/report/${id}`, query: { batchId: taskId.value } })
const openRerun = (host: any) => { selectedHost.value = host; runVisible.value = true }
const handleCreated = (report: any) => {
  const id = Number(report?.id || report?.reportId)
  if (Number.isSafeInteger(id) && id > 0) void router.push(`/asset/host-inspections/tasks/report/${id}`)
}
const openEmail = (report: any) => { selectedReport.value = report; emailVisible.value = true }
const openEmailLogs = (id: number) => { emailLogReportId.value = id; emailLogsVisible.value = true }
watch(() => route.fullPath, () => {
  runVisible.value = false
  emailVisible.value = false
  emailLogsVisible.value = false
})
</script>

<style scoped>
.inspection-task-page {
  min-width: 0;
}

.task-nav-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 10px 16px;
  margin-bottom: 12px;
  border-radius: 10px;
  background: var(--el-bg-color);
  box-shadow: 0 2px 10px rgb(0 0 0 / 3%);
}

.nav-left {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.back-btn {
  font-weight: 500;
  color: #1e293b;
}

.back-btn:hover {
  color: var(--el-color-primary);
}

.nav-divider {
  color: #cbd5e1;
}

.nav-context {
  color: #64748b;
  font-size: 13px;
}

.task-content {
  min-width: 0;
  padding: 22px 24px;
  border-radius: 12px;
  background: var(--el-bg-color);
  box-shadow: 0 2px 12px rgb(0 0 0 / 4%);
}

@media (max-width: 768px) {
  .task-content {
    padding: 16px;
  }
}
</style>
