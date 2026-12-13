<template>
  <component :is="as" class="k8s-view-bar k8s-layout-section"><slot /></component>
</template>

<script setup lang="ts">
withDefaults(defineProps<{ as?: 'div' | 'nav' }>(), { as: 'nav' })
</script>

<style scoped>
.k8s-view-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  min-width: 0;
  margin-bottom: var(--k8s-page-gap);
  padding: 12px var(--k8s-page-padding);
  border-radius: var(--k8s-page-radius);
  background: var(--k8s-surface);
  box-shadow: var(--k8s-shadow-soft);
}
:slotted(.k8s-view-tab) {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  max-width: 100%;
  min-height: 40px;
  padding: 8px 16px;
  border: 1px solid var(--k8s-border);
  border-radius: var(--k8s-page-radius);
  background: var(--k8s-surface-muted);
  color: var(--k8s-text-primary);
  font: inherit;
  font-size: var(--k8s-page-control-size);
  font-weight: 500;
  line-height: 1.35;
  overflow-wrap: anywhere;
  cursor: pointer;
}
:slotted(.k8s-view-tab:hover),
:slotted(.k8s-view-tab[aria-pressed='true']),
:slotted(.k8s-view-tab[aria-selected='true']),
:slotted(.k8s-view-tab[aria-current='page']) {
  border-color: var(--k8s-text-primary);
  background: var(--k8s-surface);
}
:slotted(.k8s-view-tab:focus-visible) { outline: 2px solid var(--k8s-text-primary); outline-offset: 2px; }
@media (pointer: coarse) { :slotted(.k8s-view-tab) { min-height: 44px; } }
</style>
