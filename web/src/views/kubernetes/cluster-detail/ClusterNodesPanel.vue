<template>
  <section class="cluster-nodes-panel" aria-label="集群节点" :aria-busy="loading">
    <div class="panel-toolbar">
      <el-input v-model="search" class="node-search" clearable :prefix-icon="Search" placeholder="搜索节点名称或 IP" aria-label="搜索节点名称或 IP" />
      <el-select v-model="status" class="node-status" aria-label="节点状态">
        <el-option label="全部状态" value="all" />
        <el-option label="就绪" value="Ready" />
        <el-option label="未就绪" value="NotReady" />
        <el-option label="未知" value="Unknown" />
      </el-select>
      <span class="result-count">{{ filteredNodes.length }} 个节点</span>
    </div>

    <div v-if="error" class="panel-error" role="alert">
      <span>{{ error }}</span>
      <el-button type="primary" plain :loading="loading" @click="emit('retry')">重试</el-button>
    </div>
    <p v-if="error && nodes.length" class="stale-label">上次加载结果</p>
    <el-skeleton v-if="loading && !nodes.length" :rows="5" animated />
    <el-table v-else-if="nodes.length || !error" v-loading="loading" :data="pageNodes" row-key="name" empty-text="没有匹配的节点">
      <el-table-column label="节点名称 / IP" min-width="210">
        <template #default="{ row }">
          <router-link :to="nodeLocation(row)" class="node-link" @click="rememberNodeSnapshot(clusterId, row)">{{ row.name }}</router-link>
          <div class="node-address">{{ row.internalIP || row.externalIP || '—' }}</div>
        </template>
      </el-table-column>
      <el-table-column label="角色" min-width="140">
        <template #default="{ row }"><span class="node-role">{{ row.roles || '—' }}</span></template>
      </el-table-column>
      <el-table-column label="状态" width="110">
        <template #default="{ row }">
          <el-tag :type="statusType(row)" effect="light">{{ statusLabel(row) }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="CPU 使用 / 可分配" min-width="185">
        <template #default="{ row }">
          <template v-if="validCPU(row)">
            <div class="resource-value">{{ formatCPU(row.cpuUsed) }} / {{ formatCPU(row.cpuAllocatableMilli) }}</div>
            <div v-if="nodeResourcePercent(row, 'cpu') != null" class="resource-meter">
              <el-progress :percentage="meterPercent(row, 'cpu')" :stroke-width="4" :show-text="false" :color="meterColor(row, 'cpu')" />
              <span>{{ nodeResourcePercent(row, 'cpu') }}%</span>
            </div>
          </template>
          <span v-else class="unavailable">未采集</span>
        </template>
      </el-table-column>
      <el-table-column label="内存使用 / 可分配" min-width="210">
        <template #default="{ row }">
          <template v-if="validMemory(row)">
            <div class="resource-value">{{ formatBytes(row.memoryUsed) }} / {{ formatBytes(row.memoryAllocatableBytes) }}</div>
            <div v-if="nodeResourcePercent(row, 'memory') != null" class="resource-meter">
              <el-progress :percentage="meterPercent(row, 'memory')" :stroke-width="4" :show-text="false" :color="meterColor(row, 'memory')" />
              <span>{{ nodeResourcePercent(row, 'memory') }}%</span>
            </div>
          </template>
          <span v-else class="unavailable">未采集</span>
        </template>
      </el-table-column>
      <el-table-column label="Pod 数" min-width="95" align="right">
        <template #default="{ row }"><span class="numeric">{{ row.podCountAvailable === true ? row.podCount : '—' }}</span></template>
      </el-table-column>
      <el-table-column label="存续时间" min-width="110">
        <template #default="{ row }">{{ row.age || '—' }}</template>
      </el-table-column>
      <el-table-column label="操作" width="76" align="right">
        <template #default="{ row }"><router-link :to="nodeLocation(row)" class="node-link" :aria-label="`查看节点 ${row.name} 详情`" @click="rememberNodeSnapshot(clusterId, row)">详情</router-link></template>
      </el-table-column>
    </el-table>
    <el-pagination v-if="filteredNodes.length > pageSize" v-model:current-page="page" class="panel-pagination" :page-size="pageSize" :total="filteredNodes.length" layout="total, prev, pager, next" />
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Search } from '@element-plus/icons-vue'
import type { NodeInfo } from '@/api/kubernetes'
import { formatBytes, formatCPU } from '../nodeDetailModel'
import { rememberNodeSnapshot } from '../nodeDetailSnapshot'
import { nodeResourcePercent, nodeState } from './clusterPanelModel'

const props = defineProps<{ clusterId: number; nodes: NodeInfo[]; loading: boolean; error: string }>()
const emit = defineEmits<{ retry: [] }>()
const search = ref('')
const status = ref('all')
const page = ref(1)
const pageSize = 10
const filteredNodes = computed(() => {
  const query = search.value.trim().toLocaleLowerCase()
  return props.nodes.filter(node =>
    (status.value === 'all' || nodeState(node) === status.value) &&
    (!query || [node.name, node.internalIP, node.externalIP].some(value => value?.toLocaleLowerCase().includes(query))))
})
const pageNodes = computed(() => filteredNodes.value.slice((page.value - 1) * pageSize, page.value * pageSize))
watch([search, status, () => props.clusterId], () => { page.value = 1 })
watch(() => filteredNodes.value.length, total => { page.value = Math.min(page.value, Math.max(1, Math.ceil(total / pageSize))) })
const nodeLocation = (node: NodeInfo) => ({ name: 'K8sNodeDetail', params: { clusterId: props.clusterId, nodeName: node.name } })
const statusType = (node: NodeInfo) => nodeState(node) === 'Ready' ? 'success' : nodeState(node) === 'NotReady' ? 'danger' : 'info'
const statusLabel = (node: NodeInfo) => ({ Ready: '就绪', NotReady: '未就绪', Unknown: '未知' })[nodeState(node)]
const validCPU = (node: NodeInfo) => node.cpuMetricsAvailable === true && Number.isFinite(node.cpuUsed) && node.cpuUsed >= 0
const validMemory = (node: NodeInfo) => node.memoryMetricsAvailable === true && Number.isFinite(node.memoryUsed) && node.memoryUsed >= 0
const meterPercent = (node: NodeInfo, resource: 'cpu' | 'memory') => Math.min(100, Math.max(0, nodeResourcePercent(node, resource) || 0))
const meterColor = (node: NodeInfo, resource: 'cpu' | 'memory') => {
  const value = nodeResourcePercent(node, resource) || 0
  return value >= 90 ? '#dc4b4b' : value >= 75 ? '#d38a22' : '#4285cf'
}
</script>

<style scoped>
.cluster-nodes-panel { min-width: 0; color: #334155; font-size: 14px; }
.panel-toolbar { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; margin-bottom: 18px; }
.node-search { width: 300px; }
.node-status { width: 136px; }
.result-count { margin-left: auto; color: #64748b; }
.panel-error { display: flex; align-items: center; justify-content: space-between; gap: 16px; padding: 12px 16px; margin-bottom: 16px; border: 1px solid #f2d2ce; border-radius: 8px; color: #a63b32; background: #fff8f6; overflow-wrap: anywhere; }
.stale-label { color: #966413; margin: 0 0 12px; }
.node-link { display: inline-block; color: #2563b5; text-decoration: none; line-height: 1.5; overflow-wrap: anywhere; }
.node-link:hover { text-decoration: underline; }
.node-link:focus-visible { outline: 2px solid #4285cf; outline-offset: 3px; border-radius: 2px; }
.node-address { margin-top: 4px; color: #64748b; font-variant-numeric: tabular-nums; }
.node-role { color: #475569; }
.resource-value, .numeric { font-variant-numeric: tabular-nums; }
.resource-meter { display: flex; align-items: center; gap: 9px; margin-top: 4px; color: #64748b; font-variant-numeric: tabular-nums; }
.resource-meter :deep(.el-progress) { flex: 1; min-width: 45px; max-width: 105px; }
.resource-meter span { min-width: 42px; text-align: right; }
.unavailable { color: #64748b; }
.panel-pagination { display: flex; justify-content: flex-end; margin-top: 20px; }
:deep(.el-table) { --el-table-header-bg-color: #f6f8fb; --el-table-border-color: #e8edf3; --el-table-row-hover-bg-color: #f8fafc; font-size: 14px; }
:deep(.el-table th.el-table__cell) { color: #536276; font-weight: 600; padding: 12px 0; }
:deep(.el-table td.el-table__cell) { padding: 14px 0; }
:deep(.el-tag) { font-size: 13px; }
@media (max-width: 640px) { .node-search { width: 100%; } .result-count { margin-left: auto; } }
</style>
