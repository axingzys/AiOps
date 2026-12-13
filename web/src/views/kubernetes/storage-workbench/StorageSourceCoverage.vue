<template>
  <details v-if="sources.length" class="storage-evidence source-coverage">
    <summary>
      数据来源与采集范围 <span v-if="incomplete">· {{ incomplete }} 项需关注</span>
    </summary>
    <div class="storage-evidence-content">
      <div v-for="(source, index) in sources" :key="`${source.source}-${index}`" class="source-row">
        <span>{{ labels[source.source] || source.source }}</span>
        <el-tag
          :type="['ready', 'empty', 'complete'].includes(source.state) && !source.truncated ? 'info' : 'warning'"
          size="small"
          effect="plain"
          >{{ states[source.state] || source.state }}{{ source.truncated ? ' · 已截断' : '' }}</el-tag
        >
        <time>{{ formatStorageWorkbenchTime(source.observedAt) }}</time>
      </div>
    </div>
  </details>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import type { StorageSourceCoverage } from '@/api/storageWorkbench'
import { formatStorageWorkbenchTime } from './storageWorkbenchModel'
const props = defineProps<{ sources: StorageSourceCoverage[] }>()
const incomplete = computed(
  () =>
    props.sources.filter((source) => source.truncated || !['ready', 'empty', 'complete'].includes(source.state)).length
)
const labels: Record<string, string> = {
  primary: '资源',
  pv: 'PV',
  pvc: 'PVC',
  pvcs: 'PVC 清单',
  pvs: 'PV 清单',
  storageclass: '存储类',
  pods: 'Pod',
  node: '节点',
  workload: '工作负载',
  consumers: '挂载配置'
}
const states: Record<string, string> = {
  ready: '可用',
  complete: '已采集',
  empty: '未发现',
  forbidden: '权限不可见',
  denied: '权限不可见',
  partial: '部分采集',
  error: '暂不可用',
  timeout: '超时',
  unavailable: '不可用',
  unsupported: '不支持'
}
</script>
<style scoped>
.source-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
}
.source-row > span:first-child {
  min-width: 90px;
}
</style>
