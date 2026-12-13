<template>
  <div v-if="registrations.length && notice" class="kubernetes-preference-bar" role="status">
    <span class="preference-notice">{{ notice }}</span>
    <button v-if="canReset" type="button" :disabled="resetting" @click="reset">恢复本页默认</button>
  </div>
</template>

<script setup lang="ts">
import { useActiveKubernetesPreferences } from './kubernetesPreferenceActions'

const { registrations, notice, canReset, resetting, reset } = useActiveKubernetesPreferences()
</script>

<style scoped>
.kubernetes-preference-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 8px 14px;
  margin-bottom: 12px;
  border: 1px solid #e8d5a4;
  border-radius: 8px;
  background: #fff8e7;
  font-size: 12px;
}

.preference-notice {
  color: #695316;
  line-height: 1.45;
}

button {
  flex-shrink: 0;
  border: 0;
  background: transparent;
  color: #695316;
  padding: 2px 6px;
  border-radius: 4px;
  font: inherit;
  font-weight: 600;
  cursor: pointer;
}

button:hover:not(:disabled) {
  background: #f4e6c1;
}

button:focus-visible {
  outline: 2px solid #8b6b15;
  outline-offset: 2px;
}

button:disabled {
  opacity: 0.5;
}
</style>
