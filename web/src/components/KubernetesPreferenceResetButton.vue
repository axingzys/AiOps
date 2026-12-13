<template>
  <button
    v-if="canReset"
    type="button"
    class="k8s-preference-reset"
    data-testid="k8s-preference-reset"
    title="已自动记忆本页筛选条件，点击恢复本页默认"
    :disabled="resetting"
    @click="reset"
  >
    恢复默认
  </button>
</template>

<script setup lang="ts">
import { useActiveKubernetesPreferences } from './kubernetesPreferenceActions'

const { canReset, resetting, reset } = useActiveKubernetesPreferences()
</script>

<style scoped>
.k8s-preference-reset {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 32px;
  padding: 0 11px;
  border: 1px solid #dcdfe6;
  border-radius: 6px;
  background: #ffffff;
  color: #606266;
  font: inherit;
  font-size: 12px;
  line-height: 1;
  white-space: nowrap;
  cursor: pointer;
  transition: color 0.15s ease, border-color 0.15s ease, background-color 0.15s ease;
}

.k8s-preference-reset:hover:not(:disabled) {
  border-color: #d4af37;
  background: #fbf8ef;
  color: #695316;
}

.k8s-preference-reset:focus-visible {
  outline: 2px solid #8b6b15;
  outline-offset: 2px;
}

.k8s-preference-reset:disabled {
  opacity: 0.5;
  cursor: default;
}
</style>
