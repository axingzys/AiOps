<template>
  <div class="storage-usage-cell">
    <div v-if="percent !== undefined" class="usage-collected">
      <strong>{{ percent }}%</strong>
      <span v-if="usedText">{{ usedText }}</span>
    </div>
    <el-tag v-else :type="storageUsageTagType(status)" size="small">
      {{ storageUsageText(status) }}
    </el-tag>
    <el-progress
      v-if="percent !== undefined"
      :percentage="percent"
      :stroke-width="6"
      :show-text="false"
    />
    <span class="usage-source">{{ storageUsageSourceLabel(row) }}</span>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { StorageUsageLike } from './storageDisplay'
import {
  storageUsagePercent,
  storageUsageSourceLabel,
  storageUsageStatus,
  storageUsageTagType,
  storageUsageText,
  storageUsageUsedText
} from './storageDisplay'

const props = defineProps<{
  row: StorageUsageLike
}>()

const status = computed(() => storageUsageStatus(props.row))
const percent = computed(() => storageUsagePercent(props.row))
const usedText = computed(() => storageUsageUsedText(props.row))
</script>

<style scoped>
.storage-usage-cell {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.usage-collected {
  align-items: baseline;
  display: flex;
  gap: 6px;
}

.usage-collected strong {
  color: #303133;
  font-size: 13px;
}

.usage-collected span,
.usage-source {
  color: #909399;
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
