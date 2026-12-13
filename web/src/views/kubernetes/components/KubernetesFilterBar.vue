<template>
  <component :is="as" class="k8s-filter-bar k8s-layout-section" :class="{ 'k8s-filter-stacked': stacked }">
    <slot v-if="stacked" />
    <template v-else>
      <div class="k8s-filter-fields"><slot /></div>
      <div v-if="$slots.actions" class="k8s-filter-actions"><slot name="actions" /></div>
    </template>
  </component>
</template>

<script setup lang="ts">
withDefaults(defineProps<{ as?: 'div' | 'form' | 'section'; stacked?: boolean }>(), { as: 'div', stacked: false })
</script>

<style scoped>
.k8s-filter-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  justify-content: space-between;
  gap: 12px;
  min-width: 0;
  margin-bottom: var(--k8s-page-gap);
  padding: 12px var(--k8s-page-padding);
  border-radius: var(--k8s-page-radius);
  background: var(--k8s-surface);
  box-shadow: var(--k8s-shadow-soft);
  font-size: var(--k8s-page-control-size);
}
.k8s-filter-stacked { display: block; padding: 0; }
.k8s-filter-fields, .k8s-filter-actions { display: flex; flex-wrap: wrap; align-items: flex-end; gap: 10px 12px; min-width: 0; max-width: 100%; }
.k8s-filter-fields { flex: 1 1 auto; }
.k8s-filter-actions { margin-inline-start: auto; }
.k8s-filter-actions :deep(.el-button + .el-button) { margin-left: 0; }
:slotted(label) { min-width: 0; max-width: 100%; }
</style>
