<template>
  <div class="storage-summary" :aria-label="label" :aria-busy="loading">
    <component
      :is="interactive ? 'button' : 'div'"
      v-for="item in items"
      :key="item.key"
      :type="interactive ? 'button' : undefined"
      :disabled="interactive ? loading : undefined"
      :aria-pressed="interactive ? active === item.key : undefined"
      :class="['summary-card', item.tone, { selected: interactive && active === item.key }]"
      @click="interactive && emit('select', item.key)"
    >
      <span>{{ item.label }}</span>
      <strong>{{ item.value }}</strong>
      <small v-if="item.description">{{ item.description }}</small>
    </component>
  </div>
</template>

<script setup lang="ts">
defineProps<{
  items: Array<{ key: string; label: string; value: string | number; tone?: string; description?: string }>
  active?: string
  label: string
  loading?: boolean
  interactive?: boolean
}>()
const emit = defineEmits<{ select: [key: string] }>()
</script>

<style scoped>
.storage-summary {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
  padding: 16px 16px 0;
}
.summary-card {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 6px;
  min-width: 0;
  padding: 14px 16px;
  border: 1px solid var(--storage-border);
  border-radius: var(--storage-radius);
  background: var(--storage-surface);
  font: inherit;
  text-align: left;
  color: var(--storage-text);
}
button.summary-card {
  cursor: pointer;
  transition:
    background-color 150ms,
    border-color 150ms;
}
button.summary-card:hover {
  background: var(--storage-soft);
}
button.summary-card:disabled {
  cursor: wait;
}
.summary-card.selected {
  border-color: var(--storage-accent);
  background: var(--storage-soft);
}
.summary-card span,
.summary-card small {
  color: var(--storage-muted);
  font-size: 12px;
}
.summary-card strong {
  font-size: 24px;
  line-height: 1.3;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.summary-card.attention strong {
  color: var(--storage-warning);
}
@media (max-width: 900px) {
  .storage-summary {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
@media (max-width: 640px) {
  .storage-summary {
    gap: 8px;
    padding: 12px 12px 0;
  }
  .summary-card {
    padding: 12px;
  }
}
</style>
