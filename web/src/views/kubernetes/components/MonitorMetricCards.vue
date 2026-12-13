<template>
  <div class="monitor-metric-grid">
    <div v-for="card in cards" :key="card.label" class="monitor-metric">
      <div class="monitor-metric-label">{{ card.label }}</div>
      <div class="monitor-metric-value">{{ card.value }}</div>
      <el-progress
        v-if="typeof card.progress === 'number'"
        :percentage="normalizedProgress(card.progress)"
        :stroke-width="8"
        :show-text="false"
      />
      <div v-if="card.progressLabel && typeof card.progress === 'number'" class="monitor-metric-sub">{{ card.progressLabel }} {{ card.progress.toFixed(1) }}%</div>
      <div v-if="card.sub" class="monitor-metric-sub">{{ card.sub }}</div>
    </div>
  </div>
</template>

<script setup lang="ts">
export interface MonitorMetricCard {
  label: string
  value: string | number
  sub?: string
  progressLabel?: string
  progress?: number | null
}

defineProps<{
  cards: MonitorMetricCard[]
}>()

const normalizedProgress = (value: number) => {
  if (!Number.isFinite(value)) return 0
  return Math.min(100, Math.max(0, Number(value.toFixed(1))))
}
</script>

<style scoped>
.monitor-metric-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
  margin: 12px 0;
}

.monitor-metric {
  display: flex;
  min-width: 0;
  min-height: 112px;
  flex-direction: column;
  gap: 8px;
  padding: 12px;
  border: 1px solid #e4e7ed;
  border-radius: 8px;
  background: #ffffff;
}

.monitor-metric-label {
  color: #909399;
  font-size: 12px;
  font-weight: 600;
}

.monitor-metric-value {
  color: #111827;
  font-size: 20px;
  font-weight: 700;
  line-height: 28px;
}

.monitor-metric-sub {
  color: #606266;
  font-size: 12px;
  white-space: normal;
  line-height: 1.6;
}

@media (max-width: 1180px) {
  .monitor-metric-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 768px) {
  .monitor-metric-grid {
    grid-template-columns: 1fr;
  }
}
</style>
