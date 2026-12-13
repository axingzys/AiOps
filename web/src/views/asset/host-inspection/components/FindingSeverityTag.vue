<template>
  <el-tag :type="tagType" size="small">{{ label }}</el-tag>
</template>

<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ severity?: string }>()

const labelMap: Record<string, string> = {
  info: '提示',
  warning: '警告',
  high: '高危',
  critical: '严重'
}

const typeMap: Record<string, string> = {
  info: 'info',
  warning: 'warning',
  high: 'danger',
  critical: 'danger'
}

const label = computed(() => labelMap[props.severity || ''] || '-')
const tagType = computed(() => typeMap[props.severity || ''] || 'info')
</script>
