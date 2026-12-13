<template>
  <section class="apm-panel" :aria-label="title" :data-testid="'apm-' + kind">
    <header class="apm-panel-head">
      <h3>{{ title }} <small v-if="result">{{ result.total }} 项</small></h3>
      <button v-if="selected === undefined" type="button" class="apm-link apm-note" @click="emit('browse')">查看全部端点</button>
    </header>
    <div class="apm-rank-controls">
      <div class="apm-rank-tabs" role="group" :aria-label="title + '排序'">
        <button v-for="option in sortOptions" :key="option.key" type="button" :aria-pressed="criteria.sort === option.key" @click="changeSort(option.key)">{{ option.label }}</button>
      </div>
      <el-input v-model="draftSearch" size="small" clearable maxlength="256" :placeholder="kind === 'instances' ? '搜索实例' : '搜索端点'" :aria-label="kind === 'instances' ? '搜索实例' : '搜索端点'" @change="applySearch" />
    </div>
    <el-alert v-if="failure" type="error" :title="failure" :closable="false" show-icon>
      <el-button link @click="refresh">重试排行查询</el-button>
    </el-alert>
    <p v-for="warning in result?.warnings" :key="warning" class="apm-note" role="status">{{ warning }}</p>
    <div v-loading="loading" class="apm-scroll apm-rank-scroll">
      <table class="apm-table" :aria-label="title">
        <thead><tr><th scope="col">{{ kind === 'instances' ? '实例' : '端点' }}</th><th scope="col" title="按 Prometheus 抓取估算">请求</th><th scope="col" title="按 Prometheus 抓取估算">失败</th><th scope="col">{{ metricColumn.title }}</th></tr></thead>
        <tbody>
          <tr v-for="row in result?.items" :key="row.name" :class="{ 'apm-selected-row': row.name === selected }">
            <td><button type="button" class="apm-link" :title="row.name" :aria-current="row.name === selected ? 'true' : undefined" @click="emit('select', row.name)"><span class="apm-rank-name">{{ row.name }}</span></button></td>
            <td>{{ requestCount(row.requests) }}</td>
            <td :class="{ 'apm-error': (row.failedRequests ?? 0) > 0 }">{{ requestCount(row.failedRequests) }}</td>
            <td>{{ metric(row[metricKey]) }}{{ row[metricKey] == null ? '' : metricColumn.suffix }}</td>
          </tr>
        </tbody>
      </table>
      <p v-if="!loading && !failure && !result?.items?.length" class="apm-empty">
        {{ criteria.search ? '未找到匹配的名称。' : kind === 'instances' ? '本时段没有实例指标。' : '本时段没有端点指标。' }}
      </p>
    </div>
    <el-pagination v-if="result && result.total > pageSize" small :current-page="criteria.page" :page-size="pageSize" :total="result.total" :pager-count="5" layout="prev, pager, next" @current-change="changePage" />
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { getApmRanking, type ApmRankKind, type ApmRankSort, type ApmServiceQuery } from '@/api/kubernetesApm'
import { metric, requestCount, useApmResult } from './apmPresentation'

const props = defineProps<{ clusterId: number; kind: ApmRankKind; query: ApmServiceQuery; revision: number; selected?: string }>()
const emit = defineEmits<{ select: [name: string]; selectDefault: [name: string]; browse: [] }>()
const draftSearch = ref('')
const criteria = ref<{ sort: ApmRankSort; search: string; page: number }>({
  sort: props.kind === 'endpoints' ? 'failedRequests' : 'rpm', search: '', page: 1,
})
const pageSize = props.kind === 'instances' ? 10 : 20
const title = computed(() => props.selected === undefined ? '端点排行' : props.kind === 'instances' ? '实例列表' : '端点列表')
const sortOptions = [
  { key: 'failedRequests', label: '失败数' }, { key: 'rpm', label: '流量' },
  { key: 'avgMs', label: '慢请求' }, { key: 'successRate', label: '成功率' }
] as const
const metricKey = computed(() => criteria.value.sort === 'failedRequests' ? 'errorRate' : criteria.value.sort)
const metricColumn = computed(() => ({
  rpm: { title: 'RPM', suffix: '' }, avgMs: { title: '耗时', suffix: ' ms' },
  successRate: { title: '成功率', suffix: '%' }, errorRate: { title: '错误率', suffix: '%' },
}[metricKey.value]))
const { result, loading, failure, refresh } = useApmResult(
  () => JSON.stringify([props.clusterId, props.kind, props.query, props.revision, criteria.value]),
  signal => getApmRanking(props.clusterId, props.kind, { ...props.query, ...criteria.value }, signal)
)
watch(result, data => {
  const first = data?.items[0]
  if (props.selected === '' && first && !criteria.value.search && criteria.value.page === 1) emit('selectDefault', first.name)
})
function changeSort(value: ApmRankSort) {
  criteria.value = { ...criteria.value, sort: value, page: 1 }
}
function applySearch(value: string) {
  criteria.value = { ...criteria.value, search: value.trim(), page: 1 }
}
function changePage(value: number) { criteria.value = { ...criteria.value, page: value } }
</script>
