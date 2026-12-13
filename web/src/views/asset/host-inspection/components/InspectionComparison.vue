<template>
  <section v-loading="loading">
    <div class="comparison-heading"><p>与此前同一主机的巡检对比，确认新增、持续和已恢复的问题。</p><el-button :loading="refreshing" @click="refresh">刷新对比</el-button></div>
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <template v-if="data">
      <el-alert v-if="data.reason" :title="data.reason" :type="data.comparable ? 'info' : 'warning'" :closable="false" />
      <div class="comparison-counts"><span>新增 <strong>{{ data.newCount }}</strong></span><span>持续 <strong>{{ data.persistentCount }}</strong></span><span>恢复 <strong>{{ data.resolvedCount }}</strong></span><span>待核实 <strong>{{ data.unknownCount }}</strong></span><el-button v-if="data.baselineReportId" link type="primary" @click="router.push(`/asset/host-inspections/tasks/report/${data.baselineReportId}`)">查看对比报告</el-button></div>
      <p class="help">检查未执行、证据不足或模板发生变化时，不会据此认定历史问题已恢复。</p>
      <el-table :data="data.items || []" empty-text="本次没有可对比的问题"><el-table-column label="变化" width="105"><template #default="{ row }"><el-tag :type="row.change === 'resolved' ? 'success' : row.change === 'new' ? 'danger' : 'info'">{{ changeText[row.change] || row.change }}</el-tag></template></el-table-column><el-table-column label="检查项" min-width="220"><template #default="{ row }"><strong>{{ row.title }}</strong><p class="help">{{ row.resourceKey || '主机' }}</p></template></el-table-column><el-table-column label="级别" width="100"><template #default="{ row }"><FindingSeverityTag :severity="row.severity" /></template></el-table-column><el-table-column prop="reason" label="判断依据" min-width="230" /><el-table-column label="处理" width="100" fixed="right"><template #default="{ row }"><el-button v-if="row.issueId" link type="primary" @click="openIssue(row.issueId)">跟踪问题</el-button><span v-else>—</span></template></el-table-column></el-table>
    </template>
    <IssueDetailDrawer v-model="issueVisible" :issue-id="issueId" @changed="refresh" />
  </section>
</template>
<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { getInspectionComparison } from '@/api/hostInspectionWorkflow'
import { useInspectionDetail } from '../useInspectionDetail'
import { changeText } from '../inspectionWorkflowPresentation'
import FindingSeverityTag from './FindingSeverityTag.vue'
import IssueDetailDrawer from '../IssueDetailDrawer.vue'
const props = defineProps<{ reportId: number }>()
const router = useRouter()
const { data, loading, refreshing, error, refresh } = useInspectionDetail({ id: () => props.reportId, enabled: () => Boolean(props.reportId), fetch: getInspectionComparison, status: () => 'success', errorMessage: '加载历史对比失败' })
const issueId = ref<number>()
const issueVisible = ref(false)
const openIssue = (id: number) => { issueId.value = id; issueVisible.value = true }
</script>
<style scoped>
.comparison-heading { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 12px; align-items: center; margin-bottom: 16px; }.comparison-heading p, .help { font-size: 13px; color: var(--el-text-color-secondary); line-height: 1.6; }.comparison-counts { display: flex; flex-wrap: wrap; gap: 16px 28px; align-items: center; margin: 20px 0; font-size: 14px; }.comparison-counts strong { font-size: 24px; margin-left: 8px; }.el-alert { margin-bottom: 16px; }
</style>
