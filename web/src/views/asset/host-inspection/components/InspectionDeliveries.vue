<template>
  <section v-loading="loading" class="deliveries">
    <header><div><h3>通知投递</h3><p>巡检结果与通知发送分别记录。重试通知会使用本次执行保存的通道和收件人。</p></div><el-button :loading="refreshing" @click="refresh">刷新通知</el-button></header>
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <el-table :data="data?.list || []" empty-text="暂无通知投递；终态且符合计划通知条件时生成。"><el-table-column label="通道" min-width="160"><template #default="{ row }">{{ row.channelName || `通道 #${row.channelId}` }}<p class="hint">{{ row.channelType }} · {{ row.purpose === 'email_report' ? '邮件报告' : '执行通知' }}</p></template></el-table-column><el-table-column label="状态" width="110"><template #default="{ row }"><el-tag :type="row.status === 'success' ? 'success' : row.status === 'failed' ? 'danger' : 'info'">{{ deliveryStatusText[row.status] || row.status }}</el-tag></template></el-table-column><el-table-column prop="attempts" label="尝试次数" width="90" /><el-table-column label="发送 / 重试时间" min-width="180"><template #default="{ row }">{{ row.sentAt || row.nextAttemptAt || row.lastAttemptAt || '等待发送' }}</template></el-table-column><el-table-column prop="errorMessage" label="说明" min-width="200" /><el-table-column label="操作" width="95" fixed="right"><template #default="{ row }"><el-button v-if="row.retryable" link type="primary" :loading="retrying === row.id" :disabled="retrying !== 0" @click="retry(row.id)">重试通知</el-button><span v-else>—</span></template></el-table-column></el-table>
    <el-pagination v-if="(data?.total || 0) > 10" v-model:current-page="page" :total="data?.total || 0" :page-size="10" layout="prev, pager, next" />
  </section>
</template>
<script setup lang="ts">
import { ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { getInspectionDeliveries, retryInspectionDelivery } from '@/api/hostInspectionWorkflow'
import { useInspectionDetail } from '../useInspectionDetail'
import { deliveryStatusText } from '../inspectionWorkflowPresentation'
const props = defineProps<{ batchId: number; active?: boolean }>()
const page = ref(1)
const retrying = ref(0)
const { data, loading, refreshing, error, refresh } = useInspectionDetail({ id: () => props.batchId, key: () => page.value, enabled: () => Boolean(props.batchId), fetch: id => getInspectionDeliveries({ batchId: id, page: page.value, pageSize: 10 }), status: result => props.active || result.list?.some(item => ['pending', 'sending'].includes(item.status) || (item.status === 'failed' && item.nextAttemptAt)) ? 'running' : 'success', errorMessage: '加载通知记录失败' })
const retry = async (id: number) => {
  if (retrying.value) return
  retrying.value = id
  try { await retryInspectionDelivery(id); ElMessage.success('通知已重新排队'); await refresh() }
  catch (cause: any) { ElMessage.error(cause?.message || '通知重试失败') }
  finally { retrying.value = 0 }
}
watch(() => props.batchId, () => { page.value = 1 })
watch(() => props.active, refresh)
</script>
<style scoped>
.deliveries { margin-top: 28px; padding-top: 24px; border-top: 1px solid var(--el-border-color-light); } header { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; justify-content: space-between; margin-bottom: 16px; } h3 { margin: 0; font-size: 16px; } p, .hint { color: var(--el-text-color-secondary); font-size: 13px; line-height: 1.6; margin: 6px 0 0; }.el-pagination { justify-content: flex-end; margin-top: 16px; }
</style>
