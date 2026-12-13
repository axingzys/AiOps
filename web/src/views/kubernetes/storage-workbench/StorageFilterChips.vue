<template>
  <div v-if="items.length" class="storage-filter-chips" aria-label="已应用的筛选">
    <span class="storage-secondary">已筛选</span>
    <el-tag v-for="item in items" :key="item.key" type="info" effect="plain">
      {{ item.label }}
      <button
        type="button"
        class="remove-filter"
        :aria-label="`移除筛选：${item.label}`"
        @click="emit('remove', item.key)"
      >
        <el-icon aria-hidden="true"><Close /></el-icon>
      </button>
    </el-tag>
    <el-button link @click="emit('reset')">清空筛选</el-button>
  </div>
</template>
<script setup lang="ts">
import { Close } from '@element-plus/icons-vue'
defineProps<{ items: Array<{ key: string; label: string }> }>()
const emit = defineEmits<{ remove: [key: string]; reset: [] }>()
</script>
<style scoped>
.remove-filter {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 24px;
  min-height: 24px;
  margin-left: 4px;
  padding: 0;
  border: 0;
  border-radius: 4px;
  background: none;
  color: inherit;
  cursor: pointer;
  vertical-align: middle;
}
.remove-filter:hover {
  background: var(--storage-soft);
}
@media (pointer: coarse) {
  .remove-filter {
    min-width: 44px;
    min-height: 44px;
  }
}
</style>
