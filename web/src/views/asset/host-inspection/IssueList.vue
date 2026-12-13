<template>
  <section>
    <p class="help">同一主机、同一检查资源的问题持续跟踪；数据不足时保留问题，复检通过后确认恢复。</p>
    <div class="issue-filters"><el-input v-model="keyword" clearable aria-label="搜索巡检问题" placeholder="搜索问题或主机" @input="search" /><el-select v-model="query.status" clearable aria-label="问题状态" placeholder="问题状态" @change="resetPage"><el-option v-for="(label, value) in issueStatusText" :key="value" :label="label" :value="value" /></el-select><el-select v-model="query.severity" clearable aria-label="问题级别" placeholder="问题级别" @change="resetPage"><el-option label="严重风险" value="critical" /><el-option label="高风险" value="high" /><el-option label="需关注" value="warning" /></el-select><el-select v-model="query.assignee" clearable aria-label="问题负责人" placeholder="负责人" @change="resetPage"><el-option label="由我处理" value="mine" /><el-option label="尚未认领" value="unassigned" /></el-select><el-button :loading="loading" @click="load">刷新</el-button><el-button @click="resetFilters">重置</el-button></div>
    <el-tag v-if="hostId" class="host-filter">主机 #{{ hostId }}</el-tag>
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <div v-loading="loading">
      <el-table :data="issues" row-key="id" class="issue-table" empty-text="暂无符合条件的问题"><el-table-column label="问题 / 主机" min-width="250"><template #default="{ row }"><el-button link type="primary" @click="open(row.id)">{{ row.title }}</el-button><p class="cell-meta">{{ row.hostName }} · {{ row.hostIp }} · {{ row.resourceKey }}</p></template></el-table-column><el-table-column label="级别" width="110"><template #default="{ row }"><FindingSeverityTag :severity="row.severity" /></template></el-table-column><el-table-column label="状态" width="100"><template #default="{ row }"><el-tag :type="row.status === 'resolved' ? 'success' : 'info'">{{ issueStatusText[row.status] }}</el-tag></template></el-table-column><el-table-column label="负责人" width="120"><template #default="{ row }">{{ row.assigneeName || '未认领' }}</template></el-table-column><el-table-column label="最近发现" width="170"><template #default="{ row }">{{ inspectionTime(row.lastSeenAt) }}</template></el-table-column><el-table-column label="操作" width="85" fixed="right"><template #default="{ row }"><el-button link type="primary" @click="open(row.id)">处理</el-button></template></el-table-column></el-table>
      <div class="issue-cards"><article v-for="item in issues" :key="item.id"><div><FindingSeverityTag :severity="item.severity" /><el-tag :type="item.status === 'resolved' ? 'success' : 'info'">{{ issueStatusText[item.status] }}</el-tag></div><h3>{{ item.title }}</h3><p>{{ item.hostName }} · {{ item.hostIp }}</p><p>负责人：{{ item.assigneeName || '未认领' }} · 最近发现 {{ inspectionTime(item.lastSeenAt) }}</p><el-button type="primary" plain @click="open(item.id)">查看与处理</el-button></article><el-empty v-if="!issues.length && !loading" description="暂无符合条件的问题" /></div>
    </div>
    <el-pagination v-model:current-page="query.page" :page-size="query.pageSize" :total="total" layout="total, prev, pager, next" class="pagination" />
    <IssueDetailDrawer v-model="detailVisible" :issue-id="selectedId" @changed="load" />
  </section>
</template>
<script setup lang="ts">
import { onBeforeUnmount, reactive, ref, watch } from 'vue'
import { getInspectionIssues, type InspectionIssue } from '@/api/hostInspectionWorkflow'
import { issueStatusText, inspectionTime } from './inspectionWorkflowPresentation'
import IssueDetailDrawer from './IssueDetailDrawer.vue'
import FindingSeverityTag from './components/FindingSeverityTag.vue'
const props = defineProps<{ hostId?: number }>()
const query = reactive({ page: 1, pageSize: 10, status: 'open', severity: '', assignee: '', keyword: '' })
const keyword = ref('')
const issues = ref<InspectionIssue[]>([])
const total = ref(0)
const loading = ref(false)
const error = ref('')
const selectedId = ref<number>()
const detailVisible = ref(false)
let generation = 0
let timer: ReturnType<typeof setTimeout> | undefined
const load = async () => {
  const current = ++generation
  loading.value = true
  try { const result = await getInspectionIssues({ ...query, hostId: props.hostId }); if (current === generation) { issues.value = result.list || []; total.value = result.total || 0; error.value = '' } }
  catch (cause: any) { if (current === generation) { issues.value = []; error.value = cause?.message || '加载问题失败' } }
  finally { if (current === generation) loading.value = false }
}
const resetPage = () => { query.page = 1 }
const search = () => { clearTimeout(timer); timer = setTimeout(() => { query.keyword = keyword.value.trim(); resetPage() }, 250) }
const resetFilters = () => { clearTimeout(timer); keyword.value = ''; Object.assign(query, { page: 1, status: '', severity: '', assignee: '', keyword: '' }) }
const open = (id: number) => { selectedId.value = id; detailVisible.value = true }
watch(() => ({ ...query, hostId: props.hostId }), load, { immediate: true })
watch(() => props.hostId, resetPage)
onBeforeUnmount(() => { generation++; clearTimeout(timer) })
</script>
<style scoped>
.help, .cell-meta { font-size: 13px; color: var(--el-text-color-secondary); line-height: 1.6; }.issue-filters { display: flex; flex-wrap: wrap; gap: 10px; margin: 20px 0; }.issue-filters .el-input { width: 250px; }.issue-filters .el-select { width: 150px; }.issue-filters .el-button { margin: 0; }.host-filter, .el-alert { margin-bottom: 14px; }.cell-meta { margin: 5px 0; }.pagination { margin-top: 20px; justify-content: flex-end; max-width: 100%; overflow-x: auto; }.issue-cards { display: none; }
@media(max-width: 768px) { .issue-table { display: none; }.issue-cards { display: grid; gap: 12px; }.issue-cards article { border: 1px solid var(--el-border-color-light); border-radius: 8px; padding: 16px; }.issue-cards article > div { display: flex; gap: 8px; }.issue-cards h3 { font-size: 15px; line-height: 1.6; }.issue-cards p { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.6; }.issue-filters .el-input { width: 100%; }.issue-filters .el-select { flex: 1; min-width: 130px; } }
</style>
