<template>
  <div class="summary-scroll">
    <table :aria-label="label">
      <colgroup><col v-for="field in fields" :key="field.label" :style="field.wide ? { width: '46%' } : undefined" /></colgroup>
      <thead><tr><th v-for="field in fields" :key="field.label" scope="col">{{ field.label }}</th></tr></thead>
      <tbody><tr><td v-for="field in fields" :key="field.label" :class="field.tone">{{ field.value }}</td></tr></tbody>
    </table>
  </div>
</template>

<script setup lang="ts">
defineProps<{ label: string; fields: { label: string; value: string | number; wide?: boolean; tone?: string }[] }>()
</script>

<style scoped>
.summary-scroll { overflow-x: auto; margin: 18px 0; }
table { border-collapse: collapse; width: 100%; min-width: 640px; font-size: 14px; line-height: 1.6; }
th, td { border: 1px solid var(--el-border-color-light); padding: 13px 16px; text-align: center; vertical-align: middle; }
th { background: var(--el-fill-color-light); color: var(--el-text-color-regular); font-weight: 600; white-space: nowrap; }
td { color: var(--el-text-color-primary); font-variant-numeric: tabular-nums; }
.danger { color: #b42318; }.success { color: #237846; }.warning { color: #9a6700; }
</style>
