<template>
  <div class="storage-finding-tags">
    <el-tag
      v-for="finding in visibleFindings"
      :key="finding.code || finding.type || finding.message"
      :type="storageFindingTagType(finding.severity || levelToStorageSeverity(finding.level))"
      size="small"
    >
      {{ storageFindingLabel(finding.code || finding.type) }}
    </el-tag>
    <span v-if="hiddenCount > 0" class="finding-more">+{{ hiddenCount }}</span>
    <el-tag v-if="!visibleFindings.length && successWhenEmpty" size="small" type="success">{{ emptyText }}</el-tag>
    <span v-else-if="!visibleFindings.length" class="finding-empty">{{ emptyText }}</span>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { StorageFinding } from '@/api/kubernetes'
import {
  levelToStorageSeverity,
  storageFindingLabel,
  storageFindingTagType
} from './storageDisplay'

const props = withDefaults(defineProps<{
  findings?: StorageFinding[]
  max?: number
  emptyText?: string
  successWhenEmpty?: boolean
}>(), {
  findings: () => [],
  max: 3,
  emptyText: '-',
  successWhenEmpty: false
})

const visibleFindings = computed(() => props.findings.slice(0, props.max))
const hiddenCount = computed(() => Math.max(0, props.findings.length - props.max))
</script>

<style scoped>
.storage-finding-tags {
  align-items: center;
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
}

.finding-more,
.finding-empty {
  color: #909399;
  font-size: 12px;
}
</style>
