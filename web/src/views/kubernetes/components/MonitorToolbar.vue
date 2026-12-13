<template>
  <div class="monitor-toolbar">
    <span class="source-status">历史数据：{{ historyState }}</span>
    <el-button v-if="admin" size="small" @click="$emit('configure')">监控数据源</el-button>
    <el-button size="small" :loading="refreshing" @click="$emit('refresh')">刷新</el-button>
    <label class="refresh-control">自动刷新
      <el-select :model-value="interval" aria-label="监控自动刷新间隔" size="small" style="width: 105px" @update:model-value="$emit('update:interval', Number($event))">
        <el-option label="暂停" :value="0" /><el-option label="15 秒" :value="15" /><el-option label="30 秒" :value="30" /><el-option label="60 秒" :value="60" />
      </el-select>
    </label>
    <span class="source-status">{{ interval ? '历史每 60 秒刷新' : '自动刷新已暂停' }}</span>
    <el-button v-if="grafanaUrl" tag="a" :href="grafanaUrl" target="_blank" rel="noopener noreferrer" size="small">打开 Grafana</el-button>
  </div>
</template>
<script setup lang="ts">
defineProps<{ admin: boolean; interval: number; refreshing: boolean; historyState: string; grafanaUrl?: string }>()
defineEmits<{ (event: 'configure'): void; (event: 'refresh'): void; (event: 'update:interval', value: number): void }>()
</script>
<style scoped>
.monitor-toolbar { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.refresh-control { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; color: #606266; }
.source-status { color: #606266; font-size: 12px; }
</style>
