<template>
  <section class="cluster-events-panel" aria-label="集群事件" :aria-busy="loading">
    <div class="panel-toolbar">
      <el-radio-group v-model="eventType" aria-label="事件类型">
        <el-radio-button value="all">全部</el-radio-button>
        <el-radio-button value="Warning">警告</el-radio-button>
        <el-radio-button value="Normal">普通</el-radio-button>
      </el-radio-group>
      <el-input v-model="search" class="event-search" clearable :prefix-icon="Search" placeholder="搜索对象、原因或事件内容" aria-label="搜索对象、原因或事件内容" />
      <span class="result-count">{{ filteredGroups.length }} 组事件</span>
    </div>

    <div v-if="error" class="panel-error" role="alert">
      <span>{{ error }}</span>
      <el-button type="primary" plain :loading="loading" @click="emit('retry')">重试</el-button>
    </div>
    <p v-if="error && events.length" class="stale-label">上次加载结果</p>
    <el-skeleton v-if="loading && !events.length" :rows="5" animated />
    <el-table v-else-if="events.length || !error" v-loading="loading" :data="pageGroups" row-key="key" :expand-row-keys="expandedKeys" :empty-text="emptyText" @expand-change="syncExpanded">
      <el-table-column type="expand" width="36">
        <template #default="{ row }">
          <div :id="detailID(row)" class="event-detail-list">
            <article v-for="(event, index) in row.events" :key="`${row.key}-${index}`" class="event-detail">
              <div class="event-detail-heading">
                <div class="event-detail-meta">
                  <span>最近发生 {{ eventTime(latestEventTime(event)) }}</span>
                  <span>首次发生 {{ eventTime(event.firstTimestamp) }}</span>
                  <span>次数 {{ validCount(event.count) }}</span>
                  <span v-if="event.source">来源 {{ event.source }}</span>
                </div>
                <el-button type="primary" link :icon="CopyDocument" :aria-label="`复制 ${row.reason || '事件'} 正文`" @click="copyMessage(event.message)">复制正文</el-button>
              </div>
              <p class="event-message">{{ event.message || '—' }}</p>
            </article>
          </div>
        </template>
      </el-table-column>
      <el-table-column label="类型" width="86">
        <template #default="{ row }"><el-tag :type="row.type === 'Warning' ? 'warning' : 'info'" effect="light">{{ eventTypeLabel(row.type) }}</el-tag></template>
      </el-table-column>
      <el-table-column label="事件 / 原因" min-width="260">
        <template #default="{ row }">
          <div class="event-reason">{{ row.reason || '—' }}</div>
          <div class="event-preview">{{ row.message || '—' }}</div>
        </template>
      </el-table-column>
      <el-table-column label="关联对象" min-width="220">
        <template #default="{ row }">
          <router-link v-if="eventObjectLocation(clusterId, row)" :to="eventObjectLocation(clusterId, row)!" class="object-link">{{ objectLabel(row) }}</router-link>
          <span v-else class="object-name">{{ objectLabel(row) }}</span>
        </template>
      </el-table-column>
      <el-table-column label="命名空间" min-width="150">
        <template #default="{ row }"><span class="namespace">{{ row.namespace || '—' }}</span></template>
      </el-table-column>
      <el-table-column label="次数" width="76" align="right">
        <template #default="{ row }"><span class="numeric">{{ row.count ?? '—' }}</span></template>
      </el-table-column>
      <el-table-column label="最近发生" width="180">
        <template #default="{ row }"><span class="event-time">{{ eventTime(row.lastTimestamp) }}</span></template>
      </el-table-column>
      <el-table-column label="操作" width="76" align="right">
        <template #default="{ row }">
          <el-button type="primary" link :aria-expanded="expandedKeys.includes(row.key)" :aria-controls="detailID(row)" :aria-label="`${expandedKeys.includes(row.key) ? '收起' : '展开'} ${row.reason || '事件'} 详情`" @click="toggleExpanded(row)">{{ expandedKeys.includes(row.key) ? '收起' : '详情' }}</el-button>
        </template>
      </el-table-column>
    </el-table>
    <el-pagination v-if="filteredGroups.length > pageSize" v-model:current-page="page" class="panel-pagination" :page-size="pageSize" :total="filteredGroups.length" layout="total, prev, pager, next" />
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { CopyDocument, Search } from '@element-plus/icons-vue'
import type { EventInfo } from '@/api/kubernetes'
import { eventObjectLocation, eventTime, groupClusterEvents, latestEventTime, type ClusterEventGroup } from './clusterPanelModel'

const props = defineProps<{ clusterId: number; events: EventInfo[]; loading: boolean; error: string }>()
const emit = defineEmits<{ retry: [] }>()
const eventType = ref('all')
const search = ref('')
const page = ref(1)
const pageSize = 10
const expandedKeys = ref<string[]>([])
const groups = computed(() => groupClusterEvents(props.events))
const filteredGroups = computed(() => {
  const query = search.value.trim().toLocaleLowerCase()
  return groups.value.filter(group =>
    (eventType.value === 'all' || group.type === eventType.value) &&
    (!query || [group.name, group.kind, group.namespace, group.reason, ...group.events.map(event => event.message)]
      .some(value => value?.toLocaleLowerCase().includes(query))))
})
const pageGroups = computed(() => filteredGroups.value.slice((page.value - 1) * pageSize, page.value * pageSize))
const emptyText = computed(() => search.value.trim() || eventType.value !== 'all' ? '没有匹配的事件' : '暂无事件')
watch([search, eventType, () => props.clusterId], () => { page.value = 1; expandedKeys.value = [] })
watch(() => filteredGroups.value.length, total => { page.value = Math.min(page.value, Math.max(1, Math.ceil(total / pageSize))) })
watch(groups, current => { const keys = new Set(current.map(group => group.key)); expandedKeys.value = expandedKeys.value.filter(key => keys.has(key)) })
const objectLabel = (group: ClusterEventGroup) => [group.kind, group.name].filter(Boolean).join(' / ') || '—'
const eventTypeLabel = (type: string) => (({ Warning: '警告', Normal: '普通' } as Record<string, string>)[type] || type || '—')
const validCount = (count: number) => Number.isFinite(count) && count >= 0 ? count : '—'
const detailID = (group: ClusterEventGroup) => `cluster-event-${props.clusterId}-${encodeURIComponent(group.key)}`
const syncExpanded = (_row: ClusterEventGroup, rows: ClusterEventGroup[]) => { expandedKeys.value = rows.map(row => row.key) }
const toggleExpanded = (row: ClusterEventGroup) => {
  expandedKeys.value = expandedKeys.value.includes(row.key) ? expandedKeys.value.filter(key => key !== row.key) : [...expandedKeys.value, row.key]
}

async function copyMessage(message: string) {
  if (!message) return
  try {
    if (navigator.clipboard?.writeText) await navigator.clipboard.writeText(message)
    else {
      const activeElement = document.activeElement as HTMLElement | null
      const selection = window.getSelection()
      const ranges = selection ? Array.from({ length: selection.rangeCount }, (_, index) => selection.getRangeAt(index).cloneRange()) : []
      const input = document.createElement('textarea')
      input.value = message
      input.setAttribute('readonly', '')
      input.style.cssText = 'position:fixed;left:-9999px;top:0;opacity:0'
      document.body.appendChild(input)
      try {
        input.select()
        if (!document.execCommand('copy')) throw new Error('copy unavailable')
      } finally {
        input.remove()
        activeElement?.focus({ preventScroll: true })
        if (selection) { selection.removeAllRanges(); ranges.forEach(range => selection.addRange(range)) }
      }
    }
    ElMessage.success('已复制事件正文')
  } catch { ElMessage.warning('复制失败，请选中正文复制') }
}
</script>

<style scoped>
.cluster-events-panel { min-width: 0; color: #334155; font-size: 14px; }
.panel-toolbar { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; margin-bottom: 18px; }
.event-search { width: 320px; }
.result-count { color: #64748b; margin-left: auto; }
.panel-error { display: flex; align-items: center; justify-content: space-between; gap: 16px; padding: 12px 16px; margin-bottom: 16px; border: 1px solid #f2d2ce; border-radius: 8px; color: #a63b32; background: #fff8f6; overflow-wrap: anywhere; }
.stale-label { color: #966413; margin: 0 0 12px; }
.event-reason { color: #334155; font-weight: 500; overflow-wrap: anywhere; }
.event-preview { margin-top: 4px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: #64748b; }
.object-link { display: inline-block; color: #2563b5; text-decoration: none; overflow-wrap: anywhere; }
.object-link:hover { text-decoration: underline; }
.object-link:focus-visible { outline: 2px solid #4285cf; outline-offset: 3px; border-radius: 2px; }
.object-name, .namespace { overflow-wrap: anywhere; }
.numeric, .event-time { font-variant-numeric: tabular-nums; }
.event-time { color: #475569; }
.event-detail-list { padding: 8px 24px 8px 54px; background: #fafbfd; }
.event-detail { padding: 16px 0; }
.event-detail + .event-detail { border-top: 1px solid #e5eaf1; }
.event-detail-heading { display: flex; align-items: flex-start; justify-content: space-between; gap: 20px; }
.event-detail-meta { display: flex; flex-wrap: wrap; gap: 8px 24px; color: #5d6c80; line-height: 1.6; }
.event-detail-heading :deep(.el-button) { flex-shrink: 0; font-size: 14px; }
.event-message { margin: 14px 0 0; white-space: pre-wrap; overflow-wrap: anywhere; color: #334155; line-height: 1.75; user-select: text; }
.panel-pagination { display: flex; justify-content: flex-end; margin-top: 20px; }
:deep(.el-table) { --el-table-header-bg-color: #f6f8fb; --el-table-border-color: #e8edf3; --el-table-row-hover-bg-color: #f8fafc; font-size: 14px; }
:deep(.el-table th.el-table__cell) { color: #536276; font-weight: 600; padding: 12px 0; }
:deep(.el-table td.el-table__cell) { padding: 14px 0; }
:deep(.el-table td.el-table__expanded-cell) { padding: 0; }
:deep(.el-tag) { font-size: 13px; }
@media (max-width: 640px) { .event-search { width: 100%; } .result-count { margin-left: 0; } .event-detail-list { padding-left: 16px; padding-right: 16px; } .event-detail-heading { flex-direction: column; gap: 8px; } }
</style>
