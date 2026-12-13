<template>
  <div class="storage-evidence-view">
    <el-collapse v-if="hasEvidence">
      <el-collapse-item :title="title">
        <pre class="evidence-json">{{ formatted }}</pre>
      </el-collapse-item>
    </el-collapse>
    <span v-else class="evidence-empty">无证据</span>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { formatStorageEvidence } from './storageDisplay'

const props = withDefaults(defineProps<{
  value?: unknown
  title?: string
}>(), {
  value: undefined,
  title: '证据'
})

const hasEvidence = computed(() => {
  if (!props.value || typeof props.value !== 'object') return false
  return Object.keys(props.value as Record<string, unknown>).length > 0
})
const formatted = computed(() => formatStorageEvidence(props.value))
</script>

<style scoped>
.evidence-json {
  background: #0f172a;
  border-radius: 6px;
  color: #e5e7eb;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  font-size: 12px;
  line-height: 1.55;
  margin: 0;
  max-height: 360px;
  overflow: auto;
  padding: 12px;
}

.evidence-empty {
  color: #909399;
  font-size: 12px;
}
</style>
