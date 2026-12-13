<template>
  <el-drawer
    :model-value="modelValue"
    size="72%"
    title="邮件发送记录"
    class="email-log-drawer"
    @close="handleClose"
  >
    <div class="email-log-panel">
      <div class="email-log-toolbar">
        <div class="target-summary">
          <el-tag v-if="targetType" size="small" type="info">{{ targetTypeText(targetType) }}</el-tag>
          <span v-if="targetId">#{{ targetId }}</span>
          <span v-else>全部记录</span>
        </div>
        <el-button size="small" :loading="loading" @click="loadLogs">
          <el-icon><Refresh /></el-icon>
          刷新
        </el-button>
      </div>

      <el-table
        v-loading="loading"
        :data="logs"
        border
        stripe
        class="email-log-table"
        :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }"
      >
        <el-table-column label="状态" width="90">
          <template #default="{ row }">
            <el-tag size="small" :type="statusType(row.status)">{{ statusText(row.status) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="来源" width="90">
          <template #default="{ row }">{{ sourceText(row.sourceType) }}</template>
        </el-table-column>
        <el-table-column prop="subject" label="主题" min-width="220" show-overflow-tooltip />
        <el-table-column label="附件" min-width="180" show-overflow-tooltip>
          <template #default="{ row }">{{ attachmentText(row) }}</template>
        </el-table-column>
        <el-table-column label="接收人" min-width="220">
          <template #default="{ row }">
            <div class="receiver-cell">
              <span class="receiver-count">{{ row.receiverCount || 0 }} 人</span>
              <div v-if="row.receiverEmailsMasked?.length" class="receiver-tags">
                <el-tag
                  v-for="email in visibleReceiverEmails(row)"
                  :key="email"
                  size="small"
                  type="info"
                  effect="plain"
                >
                  {{ email }}
                </el-tag>
                <el-tag
                  v-if="receiverEmailExtraCount(row) > 0"
                  size="small"
                  type="info"
                  effect="plain"
                >
                  +{{ receiverEmailExtraCount(row) }}
                </el-tag>
              </div>
              <span v-else class="empty-text">-</span>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="发送/创建时间" min-width="180">
          <template #default="{ row }">
            <div class="time-cell">
              <span>{{ row.sentAt || '-' }}</span>
              <span>{{ row.createdAt || '-' }}</span>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="错误原因" min-width="220" show-overflow-tooltip>
          <template #default="{ row }">{{ row.errorMessage || '-' }}</template>
        </el-table-column>
      </el-table>

      <el-empty v-if="logs.length === 0 && !loading" description="暂无邮件发送记录" />

      <div class="email-log-pagination">
        <el-pagination
          v-model:current-page="query.page"
          :page-size="query.pageSize"
          :total="total"
          small
          layout="total, prev, pager, next"
          @current-change="loadLogs"
        />
      </div>
    </div>
  </el-drawer>
</template>

<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Refresh } from '@element-plus/icons-vue'
import {
  getHostInspectionEmailLogs,
  type HostInspectionEmailLog,
  type HostInspectionEmailLogQuery
} from '@/api/hostInspection'

type TargetType = 'report' | 'batch'

const props = defineProps<{
  modelValue: boolean
  targetType?: TargetType
  targetId?: number
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
}>()

const loading = ref(false)
const logs = ref<HostInspectionEmailLog[]>([])
const total = ref(0)
const query = reactive({
  page: 1,
  pageSize: 10
})
let requestSeq = 0

const buildQuery = (targetType = props.targetType, targetId = props.targetId): HostInspectionEmailLogQuery => {
  const params: HostInspectionEmailLogQuery = {
    page: query.page,
    pageSize: query.pageSize
  }
  if (targetType) {
    params.targetType = targetType
  }
  if (targetType === 'report' && targetId) {
    params.reportId = targetId
  }
  if (targetType === 'batch' && targetId) {
    params.batchId = targetId
  }
  return params
}

const loadLogs = async () => {
  if (!props.modelValue) return
  const currentSeq = ++requestSeq
  const targetType = props.targetType
  const targetId = props.targetId
  const page = query.page
  logs.value = []
  total.value = 0
  loading.value = true
  try {
    const res: any = await getHostInspectionEmailLogs(buildQuery(targetType, targetId))
    if (currentSeq !== requestSeq || props.targetType !== targetType || props.targetId !== targetId || query.page !== page) {
      return
    }
    logs.value = res.list || []
    total.value = res.total || 0
  } catch (error: any) {
    if (currentSeq !== requestSeq) return
    logs.value = []
    total.value = 0
    ElMessage.error(error.message || '获取邮件发送记录失败')
  } finally {
    if (currentSeq === requestSeq) {
      loading.value = false
    }
  }
}

const handleClose = () => {
  emit('update:modelValue', false)
}

const statusText = (status: string) => {
  const map: Record<string, string> = {
    pending: '待发送',
    success: '成功',
    failed: '失败'
  }
  return map[status] || status || '-'
}

const statusType = (status: string) => {
  if (status === 'success') return 'success'
  if (status === 'failed') return 'danger'
  return 'info'
}

const sourceText = (source: string) => {
  const map: Record<string, string> = {
    manual: '手动',
    schedule: '定时'
  }
  return map[source] || source || '-'
}

const targetTypeText = (type?: TargetType) => {
  if (type === 'batch') return '批次'
  if (type === 'report') return '报告'
  return ''
}

const attachmentText = (row: HostInspectionEmailLog) => {
  if (row.attachmentFiles?.length) {
    return row.attachmentFiles.join(', ')
  }
  return [row.attachmentFormat?.toUpperCase(), row.attachmentScope].filter(Boolean).join(' / ') || '-'
}

const visibleReceiverEmails = (row: HostInspectionEmailLog) => {
  return (row.receiverEmailsMasked || []).slice(0, 2)
}

const receiverEmailExtraCount = (row: HostInspectionEmailLog) => {
  return Math.max((row.receiverEmailsMasked?.length || 0) - 2, 0)
}

watch(() => [props.modelValue, props.targetType, props.targetId], ([visible]) => {
  if (visible) {
    query.page = 1
    loadLogs()
  } else {
    requestSeq++
    logs.value = []
    total.value = 0
    loading.value = false
  }
}, { immediate: true })
</script>

<style scoped>
.email-log-panel {
  display: flex;
  height: 100%;
  min-height: 0;
  flex-direction: column;
}

.email-log-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
}

.target-summary {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  color: #606266;
  font-size: 13px;
}

.email-log-table {
  flex: 1;
  min-height: 0;
}

.time-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
  color: #606266;
  font-size: 12px;
  line-height: 1.4;
}

.receiver-cell {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: 4px;
}

.receiver-count,
.empty-text {
  color: #606266;
  font-size: 12px;
  line-height: 1.4;
}

.receiver-tags {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  gap: 4px;
}

.receiver-tags :deep(.el-tag) {
  max-width: 100%;
}

.email-log-pagination {
  display: flex;
  justify-content: flex-end;
  padding-top: 12px;
  flex-shrink: 0;
}

:deep(.email-log-drawer .el-drawer__body) {
  padding: 14px 16px;
}

@media (max-width: 768px) {
  :deep(.email-log-drawer) {
    width: 96% !important;
  }
}
</style>
