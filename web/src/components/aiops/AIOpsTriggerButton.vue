<template>
  <el-tooltip :content="tooltip || '穿透采集五层上下文并启动 AI 交叉排他研判'" placement="top" :show-after="350">
    <el-button
      v-if="mode === 'table'"
      link
      size="small"
      class="aiops-trigger-table"
      :class="{ 'is-anomaly': highlight }"
      @click.stop="handleOpen"
    >
      <el-icon class="aiops-trigger-icon"><MagicStick /></el-icon>
      <span>{{ label }}</span>
    </el-button>

    <el-button
      v-else
      :size="size"
      class="aiops-trigger-btn"
      :class="{ 'is-anomaly': highlight, 'is-dark': dark }"
      @click.stop="handleOpen"
    >
      <el-icon class="aiops-trigger-icon"><MagicStick /></el-icon>
      <span>{{ label }}</span>
    </el-button>
  </el-tooltip>
</template>

<script setup lang="ts">
import { getActivePinia } from 'pinia'
import { MagicStick } from '@element-plus/icons-vue'
import type { DiagnosisTarget } from '@/api/aiops'
import { useAIOpsDrawerStore } from '@/stores/aiopsDrawer'

const props = withDefaults(
  defineProps<{
    target: DiagnosisTarget
    label?: string
    tooltip?: string
    mode?: 'button' | 'table'
    size?: 'small' | 'default' | 'large'
    highlight?: boolean
    dark?: boolean
  }>(),
  {
    label: 'AI 研判',
    tooltip: '',
    mode: 'button',
    size: 'default',
    highlight: false,
    dark: false,
  }
)

const handleOpen = () => {
  if (!getActivePinia()) return
  useAIOpsDrawerStore().open(props.target)
}
</script>

<style scoped>
.aiops-trigger-icon {
  margin-right: 4px;
  font-size: 14px;
}

.aiops-trigger-btn {
  border-color: #ebd59e;
  background: #fdf8ec;
  color: #7c580b;
  font-weight: 500;
  border-radius: 8px;
  transition: all 0.18s ease;
}

.aiops-trigger-btn:hover {
  border-color: #d6ad4f;
  background: #fbf0d1;
  color: #5f4205;
}

.aiops-trigger-btn.is-dark {
  background: #111827;
  border-color: #111827;
  color: #f9fafb;
}

.aiops-trigger-btn.is-dark:hover {
  background: #1f2937;
  border-color: #1f2937;
  color: #fde68a;
}

.aiops-trigger-btn.is-anomaly {
  border-color: #fca5a5;
  background: #fef2f2;
  color: #b91c1c;
}

.aiops-trigger-btn.is-anomaly:hover {
  border-color: #f87171;
  background: #fee2e2;
  color: #991b1b;
}

.aiops-trigger-table {
  color: #8c6816;
  font-weight: 500;
  padding: 2px 6px;
}

.aiops-trigger-table:hover {
  color: #63480b;
}

.aiops-trigger-table.is-anomaly {
  color: #dc2626;
  font-weight: 600;
}
</style>
