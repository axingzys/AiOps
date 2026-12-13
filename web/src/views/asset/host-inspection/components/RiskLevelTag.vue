<template>
  <el-tag :type="tagType" size="small">{{ label }}</el-tag>
</template>

<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ level?: string }>()

const labelMap: Record<string, string> = {
  unknown: '待核实',
  low: '低风险',
  medium: '中风险',
  high: '高风险',
  critical: '严重'
}

const typeMap: Record<string, string> = {
  low: 'success',
  medium: 'warning',
  high: 'danger',
  critical: 'danger'
}

const label = computed(() => labelMap[props.level || ''] || '-')
const tagType = computed(() => typeMap[props.level || ''] || 'info')
</script>
