<template>
  <header class="k8s-page-header k8s-layout-section">
    <div class="k8s-page-heading">
      <el-icon class="k8s-page-icon" aria-hidden="true"><component :is="icon" /></el-icon>
      <div class="k8s-page-heading-copy">
        <h1 :id="titleId">{{ title }}</h1>
        <div v-if="description || $slots.caption" class="k8s-page-caption">
          <slot name="caption">{{ description }}</slot>
        </div>
      </div>
    </div>
    <div v-if="$slots.actions || canReset" class="k8s-page-actions">
      <KubernetesPreferenceResetButton />
      <slot name="actions" />
    </div>
  </header>
</template>

<script setup lang="ts">
import type { Component } from 'vue'
import KubernetesPreferenceResetButton from '@/components/KubernetesPreferenceResetButton.vue'
import { useActiveKubernetesPreferences } from '@/components/kubernetesPreferenceActions'

defineProps<{ title: string; icon: Component; description?: string; titleId?: string }>()
const { canReset } = useActiveKubernetesPreferences()
</script>

<style scoped>
.k8s-page-header {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px 16px;
  min-width: 0;
  margin-bottom: var(--k8s-page-gap);
  padding: 16px var(--k8s-page-padding);
  border-radius: var(--k8s-page-radius);
  background: var(--k8s-surface);
  box-shadow: var(--k8s-shadow-soft);
  color: var(--k8s-text-primary);
}
.k8s-page-heading { display: flex; align-items: flex-start; gap: 16px; min-width: 0; }
.k8s-page-heading-copy { min-width: 0; overflow-wrap: anywhere; }
.k8s-page-icon {
  width: 48px;
  height: 48px;
  flex: 0 0 48px;
  border: 1px solid var(--k8s-border);
  border-radius: 10px;
  background: var(--k8s-surface-muted);
  font-size: 22px;
}
.k8s-page-heading h1 { margin: 0; font: inherit; font-size: var(--k8s-page-title-size); font-weight: 600; line-height: 1.3; }
.k8s-page-caption { margin-top: 4px; color: var(--k8s-text-secondary); font-size: var(--k8s-page-caption-size); line-height: 1.4; }
.k8s-page-actions { display: flex; flex-wrap: wrap; align-items: center; justify-content: flex-end; gap: 8px 12px; min-width: 0; max-width: 100%; }
.k8s-page-actions :deep(.el-button + .el-button) { margin-left: 0; }
.k8s-page-actions :deep(.el-select) { max-width: 100%; }
@media (max-width: 680px) {
  .k8s-page-heading { gap: 12px; }
  .k8s-page-actions { justify-content: flex-start; }
}
</style>
