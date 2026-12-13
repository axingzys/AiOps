<template>
  <el-drawer
    :model-value="visible"
    title="YAML 变更历史"
    size="760px"
    append-to-body
    class="yaml-history-drawer"
    @update:model-value="emit('update:visible', $event)"
  >
    <div class="yaml-history-panel">
      <el-table
        v-loading="loading"
        :data="items"
        size="small"
        class="yaml-history-table"
        empty-text="暂无 YAML 变更历史"
      >
        <el-table-column label="时间" width="160">
          <template #default="{ row }">
            {{ formatTime(row.createdAt) }}
          </template>
        </el-table-column>
        <el-table-column label="操作" width="92">
          <template #default="{ row }">
            <el-tag size="small" :type="getOperationTagType(row.operation)">
              {{ getOperationLabel(row.operation) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="操作人" min-width="100">
          <template #default="{ row }">
            {{ row.operatorName || `#${row.operatorId || '-'}` }}
          </template>
        </el-table-column>
        <el-table-column label="状态" width="82">
          <template #default="{ row }">
            <el-tag size="small" :type="row.success ? 'success' : 'danger'">
              {{ row.success ? '成功' : '失败' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="摘要" min-width="220">
          <template #default="{ row }">
            <el-tooltip
              v-if="row.diffSummary || row.errorMessage"
              :content="row.diffSummary || row.errorMessage"
              placement="top"
              effect="light"
            >
              <span class="yaml-history-summary">{{ formatSummary(row) }}</span>
            </el-tooltip>
            <span v-else class="yaml-history-empty">-</span>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="148" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" :disabled="!row.success || row.redacted" @click="emit('compare', row)">
              对比
            </el-button>
            <el-dropdown v-if="!readonly" trigger="click" @command="(command: string) => handleCommand(command, row)">
              <el-button link :disabled="!row.success || row.redacted">
                更多
              </el-button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item command="rollback" :disabled="!row.success || row.redacted">
                    回滚到此版本
                  </el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
          </template>
        </el-table-column>
      </el-table>

      <div class="yaml-history-pagination">
        <el-pagination
          :current-page="page"
          :page-size="pageSize"
          layout="total, prev, pager, next"
          :total="total"
          small
          @current-change="emit('page-change', $event)"
        />
      </div>
    </div>
  </el-drawer>
</template>

<script setup lang="ts">
import type { ResourceYamlHistory } from '@/api/kubernetes'

const props = defineProps<{
  visible: boolean
  readonly?: boolean
  loading?: boolean
  items: ResourceYamlHistory[]
  total: number
  page: number
  pageSize: number
}>()

const emit = defineEmits<{
  (event: 'update:visible', value: boolean): void
  (event: 'page-change', page: number): void
  (event: 'compare', row: ResourceYamlHistory): void
  (event: 'rollback', row: ResourceYamlHistory): void
}>()

function handleCommand(command: string, row: ResourceYamlHistory) {
  if (command === 'rollback' && !props.readonly && row.success && !row.redacted) {
    emit('rollback', row)
  }
}

function getOperationLabel(operation: string) {
  const labels: Record<string, string> = {
    update: '保存',
    rollback: '回滚',
    'dry-run': '预检查'
  }
  return labels[operation] || operation || '-'
}

function getOperationTagType(operation: string) {
  if (operation === 'rollback') return 'warning'
  if (operation === 'dry-run') return 'info'
  return 'primary'
}

function formatTime(value: string) {
  if (!value) return '-'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}

function formatSummary(row: ResourceYamlHistory) {
  const text = row.diffSummary || row.errorMessage || ''
  const firstLine = text.split('\n').find(item => item.trim()) || ''
  return firstLine.length > 42 ? `${firstLine.slice(0, 42)}...` : firstLine || '-'
}
</script>

<style scoped>
.yaml-history-panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
  height: 100%;
}

.yaml-history-pagination {
  display: flex;
  justify-content: flex-end;
}

.yaml-history-summary {
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.yaml-history-empty {
  color: #909399;
}
</style>
