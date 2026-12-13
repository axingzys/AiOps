<template>
  <div class="monitor-pods">
    <div class="pod-controls">
      <el-input v-model="query" aria-label="搜索监控 Pod" placeholder="搜索 Pod、节点或状态" clearable />
      <el-select v-model="order" aria-label="Pod 排序">
        <el-option label="异常优先" value="abnormal" /><el-option label="CPU 从高到低" value="cpu" />
        <el-option label="内存从高到低" value="memory" /><el-option label="重启从高到低" value="restarts" /><el-option label="名称" value="name" />
      </el-select>
      <span>{{ filtered.length }} / {{ pods.length }} 个 Pod</span>
    </div>
    <el-table :data="pageRows" class="monitor-table" empty-text="没有匹配的 Pod">
      <el-table-column label="Pod / 节点" min-width="240">
        <template #default="{ row }"><el-button link type="primary" class="pod-name" @click="$emit('open', row)">{{ row.name }}</el-button><small>{{ row.nodeName || '尚未分配节点' }}</small></template>
      </el-table-column>
      <el-table-column label="状态" width="120"><template #default="{ row }"><el-tag :type="row.ready ? 'success' : 'info'" size="small">{{ row.phase }}</el-tag><small>{{ row.ready ? '已就绪' : '未就绪' }}</small></template></el-table-column>
      <el-table-column label="CPU 用量" width="110" align="right"><template #default="{ row }">{{ formatMonitorCPU(row.cpuUsedMilli) }}</template></el-table-column>
      <el-table-column label="内存用量" width="120" align="right"><template #default="{ row }">{{ bytes(row.memoryUsedBytes) }}</template></el-table-column>
      <el-table-column prop="restartCount" label="累计重启" width="95" align="right" />
      <el-table-column label="采样状态" min-width="120"><template #default="{ row }">{{ sampleLabel(row.metricsStatus?.state) }}</template></el-table-column>
      <el-table-column label="操作" width="85"><template #default="{ row }"><el-button link type="primary" @click="$emit('open', row)">监控</el-button></template></el-table-column>
    </el-table>
    <el-pagination v-if="filtered.length > 10" v-model:current-page="page" :total="filtered.length" :page-size="10" layout="prev, pager, next" small />
  </div>
</template>
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { formatMonitorCPU, sortMonitorPods, type MonitorPod } from './monitorPresentation'
const props = defineProps<{ pods: MonitorPod[] }>()
defineEmits<{ (event: 'open', pod: MonitorPod): void }>()
const query = ref(''), order = ref('abnormal'), page = ref(1)
const filtered = computed(() => sortMonitorPods(props.pods, query.value, order.value))
const pageRows = computed(() => filtered.value.slice((page.value - 1) * 10, page.value * 10))
watch([query, order], () => { page.value = 1 })
watch(() => filtered.value.length, length => { page.value = Math.min(page.value, Math.max(1, Math.ceil(length / 10))) })
const sampleLabel = (state?: string) => ({ ready: '已采集', partial: '部分暂缺', stale: '已过期', forbidden: '无权限', no_sample: '等待采集', unavailable: '服务不可用', not_provided: '未提供' }[state || ''] || '未确认')
function bytes(value?: number | null) {
  if (value == null || !Number.isFinite(value)) return '—'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']; let unit = 0
  while (value >= 1024 && unit < units.length - 1) { value /= 1024; unit++ }
  return `${Number(value.toFixed(1))} ${units[unit]}`
}
</script>
<style scoped>
.pod-controls { display: flex; flex-wrap: wrap; gap: 12px; margin-bottom: 14px; align-items: center; }
.pod-controls .el-input { width: min(100%, 300px); }.pod-controls .el-select { width: 170px; }
.pod-controls span, small { color: var(--el-text-color-secondary); font-size: 12px; }
small { display: block; line-height: 1.8; }.pod-name { max-width: 100%; height: auto; white-space: normal; overflow-wrap: anywhere; text-align: left; }
.el-pagination { margin-top: 12px; justify-content: flex-end; }.monitor-table { font-variant-numeric: tabular-nums; }
</style>
