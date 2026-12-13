<template>
  <div class="storage-kubectl-actions">
    <el-button
      v-for="command in commands"
      :key="command"
      size="small"
      text
      @click="copyCommand(command)"
    >
      {{ commandLabel(command) }}
    </el-button>
  </div>
</template>

<script setup lang="ts">
import { ElMessage } from 'element-plus'

defineProps<{
  commands: string[]
}>()

const copyCommand = async (command: string) => {
  await navigator.clipboard.writeText(command)
  ElMessage.success('已复制')
}

const commandLabel = (command: string) => {
  if (command.includes(' describe ')) return 'describe'
  if (command.includes(' events ')) return 'events'
  if (command.includes(' get events ')) return 'events'
  if (command.includes(' -o yaml')) return 'YAML'
  return 'kubectl'
}
</script>

<style scoped>
.storage-kubectl-actions {
  align-items: center;
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}
</style>
