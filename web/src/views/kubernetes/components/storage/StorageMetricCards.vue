<template>
  <div class="summary-grid">
    <article
      v-for="card in cards"
      :key="card.key"
      class="summary-card"
      :class="[card.tone, { clickable: card.clickable }]"
      :role="card.clickable ? 'button' : undefined"
      :tabindex="card.clickable ? 0 : undefined"
      @click="card.action?.()"
      @keydown.enter.prevent="card.action?.()"
      @keydown.space.prevent="card.action?.()"
    >
      <div class="summary-icon">
        <el-icon><component :is="card.icon" /></el-icon>
      </div>
      <div class="summary-content">
        <span class="summary-label">{{ card.label }}</span>
        <strong>{{ card.value }}</strong>
        <small v-if="card.description">{{ card.description }}</small>
        <div v-if="card.details?.length" class="summary-detail-row">
          <button
            v-for="detail in card.details"
            :key="detail.label"
            type="button"
            class="summary-detail-chip"
            :class="{ actionable: detail.action }"
            @click.stop="detail.action?.()"
          >
            {{ detail.label }}
          </button>
        </div>
      </div>
    </article>
  </div>
</template>

<script setup lang="ts">
import type { Component } from 'vue'

interface StorageMetricCardDetail {
  label: string
  action?: () => void
}

interface StorageMetricCard {
  key: string
  label: string
  value: string
  description?: string
  icon: Component
  tone: string
  clickable?: boolean
  action?: () => void
  details?: StorageMetricCardDetail[]
}

defineProps<{
  cards: StorageMetricCard[]
}>()
</script>

<style scoped>
.summary-grid {
  display: grid;
  grid-template-columns: repeat(6, minmax(0, 1fr));
  gap: 12px;
}

.summary-card {
  min-height: 132px;
  padding: 16px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #fff;
  display: flex;
  align-items: flex-start;
  gap: 14px;
  text-align: left;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  transition: border-color 0.2s ease, box-shadow 0.2s ease, transform 0.2s ease;
}

.summary-icon {
  width: 42px;
  height: 42px;
  border-radius: 10px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  border: 1px solid #dcdfe6;
  background: #f5f7fa;
  color: #111827;
}

.summary-icon .el-icon {
  font-size: 20px;
}

.summary-content {
  min-width: 0;
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.summary-label {
  color: #64748b;
  font-size: 13px;
  font-weight: 600;
}

.summary-card strong {
  color: #0f172a;
  font-size: 26px;
  line-height: 1.05;
  overflow-wrap: anywhere;
}

.summary-card small {
  color: #64748b;
  font-size: 12px;
  min-height: 17px;
}

.summary-detail-row {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 4px;
}

.summary-detail-chip {
  min-height: 24px;
  padding: 2px 7px;
  border: 1px solid #e5e7eb;
  border-radius: 999px;
  background: #f8fafc;
  color: #475569;
  font-size: 12px;
  line-height: 1.3;
}

.summary-detail-chip.actionable {
  cursor: pointer;
}

.summary-detail-chip.actionable:hover,
.summary-detail-chip.actionable:focus-visible {
  border-color: #111827;
  color: #111827;
  outline: none;
}

.summary-card.clickable {
  cursor: pointer;
}

.summary-card.clickable:hover,
.summary-card.clickable:focus-visible {
  border-color: #111827;
  box-shadow: 0 6px 20px rgba(17, 24, 39, 0.08);
  transform: translateY(-1px);
  outline: none;
}

.summary-card.tone-blue .summary-icon { color: #2563eb; background: #eff6ff; border-color: #bfdbfe; }
.summary-card.tone-green .summary-icon { color: #059669; background: #ecfdf5; border-color: #a7f3d0; }
.summary-card.tone-slate .summary-icon { color: #334155; background: #f8fafc; border-color: #cbd5e1; }
.summary-card.tone-orange .summary-icon { color: #d97706; background: #fffbeb; border-color: #fed7aa; }
.summary-card.tone-purple .summary-icon { color: #7c3aed; background: #f5f3ff; border-color: #ddd6fe; }
.summary-card.tone-red .summary-icon { color: #dc2626; background: #fef2f2; border-color: #fecaca; }
.summary-card.tone-muted .summary-icon { color: #64748b; background: #f8fafc; border-color: #e2e8f0; }

@media (max-width: 1400px) {
  .summary-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}

@media (max-width: 768px) {
  .summary-grid {
    grid-template-columns: 1fr;
  }

  .summary-card {
    min-height: auto;
  }
}
</style>
