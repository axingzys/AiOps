<template>
  <section v-if="items.length" class="host-basic-information">
    <h3 class="detail-section-title">主机基本信息</h3>
    <el-descriptions :column="2" border>
      <el-descriptions-item v-for="item in items" :key="item.key" :label="item.label">{{ item.value ?? '—' }}</el-descriptions-item>
    </el-descriptions>
  </section>
</template>
<script setup lang="ts">
defineProps<{ items: { key: string; label: string; value: string | number }[] }>()
</script>
<style scoped>
.host-basic-information { margin: 8px 0 4px; }
.detail-section-title {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0 0 12px;
  color: #0f172a;
  font-size: 15.5px;
  font-weight: 600;
}
.detail-section-title::before {
  content: '';
  width: 3px;
  height: 15px;
  border-radius: 2px;
  background: #d4af37;
}
:deep(.el-descriptions__label) { width: 136px; font-size: 13.5px; color: #475569; background: #f8fafc !important; }
:deep(.el-descriptions__content) { font-size: 13.5px; color: #0f172a; overflow-wrap: anywhere; }
:deep(.el-descriptions__cell) { padding: 10px 14px !important; }
</style>
