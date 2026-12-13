<template>
  <div v-if="events.length" class="event-list">
    <div v-for="event in events" :key="eventKey(event)" class="event-row">
      <el-tag :type="event.type === 'Warning' ? 'warning' : 'success'" size="small">{{ event.type }}</el-tag>
      <div class="event-content">
        <strong>{{ event.reason || '-' }}</strong>
        <p>{{ event.message }}</p>
        <span>{{ formatDateTime(event.lastTimestamp) }} · {{ event.source || '-' }}</span>
      </div>
    </div>
  </div>
  <el-empty v-else :description="emptyText" :image-size="80" />
</template>

<script setup lang="ts">
import type { EventInfo } from '@/api/kubernetes'

withDefaults(defineProps<{
  events: EventInfo[]
  emptyText?: string
}>(), {
  emptyText: '暂无事件'
})

const eventKey = (event: EventInfo) => `${event.reason}-${event.lastTimestamp}-${event.count}`

const formatDateTime = (value?: string) => {
  if (!value) return '-'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}
</script>

<style scoped>
.event-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.event-row {
  display: flex;
  align-items: flex-start;
  justify-content: flex-start;
  gap: 10px;
  padding: 10px 12px;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  background: #ffffff;
}

.event-content {
  min-width: 0;
}

.event-content p {
  margin: 4px 0;
  color: #606266;
  font-size: 13px;
  line-height: 1.45;
  word-break: break-word;
}

.event-content span {
  color: #909399;
  font-size: 12px;
}
</style>
