<template>
  <el-progress
    type="dashboard"
    :percentage="score"
    :width="92"
    :stroke-width="8"
    :color="color"
  >
    <template #default>
      <span class="score-value">{{ score }}</span>
    </template>
  </el-progress>
</template>

<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ value?: number }>()
const score = computed(() => Math.max(0, Math.min(100, Number(props.value || 0))))
const color = computed(() => {
  if (score.value >= 90) return '#67c23a'
  if (score.value >= 75) return '#e6a23c'
  return '#f56c6c'
})
</script>

<style scoped>
.score-value {
  font-size: 22px;
  font-weight: 700;
  color: #1f2937;
}
</style>
