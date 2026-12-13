<template>
  <section class="trace-search-results" data-testid="tracing-search-results" aria-labelledby="trace-search-heading">
    <header><div><h2 id="trace-search-heading">搜索结果 <span v-if="result">{{ result.results.length }} 条</span></h2><p>仅展示已校验访问范围的链路；最多返回 20 条，可缩小时间或条件继续查找。</p></div></header>
    <div v-if="loading" class="search-state" role="status">正在查找链路并校验资源归属…</div>
    <div v-else-if="failure" class="search-state failure" role="alert"><h3>{{ failure.status === 403 ? '无权搜索当前范围' : failure.code === 'TRACE_SEARCH_UNSUPPORTED' || failure.status === 501 ? '当前数据源暂不支持条件搜索' : '链路搜索失败' }}</h3><p>{{ failure.message }}</p><button v-if="failure.status === 501 || failure.code === 'TRACE_SEARCH_UNSUPPORTED'" type="button" class="trace-button" @click="emit('direct')">使用链路 ID 查询</button></div>
    <template v-else-if="result">
      <div v-if="result.warnings?.length || result.truncated" class="search-notice" role="status"><p v-for="warning in result.warnings" :key="warning">{{ warning }}</p><p v-if="result.truncated">结果已截断，并非全部匹配链路。请缩小时间范围或增加筛选条件。</p></div>
      <div v-if="result.results.length" class="search-table"><table><thead><tr><th scope="col">入口服务 / 操作</th><th scope="col">开始时间（北京）</th><th scope="col">总耗时</th><th scope="col">片段 / 服务</th><th scope="col">错误片段</th></tr></thead><tbody><tr v-for="item in result.results" :key="item.traceId"><td><button type="button" :data-testid="`tracing-search-row-${item.traceId}`" @click="emit('select', item)"><strong>{{ item.rootServiceName || '未标记服务' }}</strong><span>{{ item.rootTraceName || '未标记操作' }}</span><code>{{ item.traceId }}</code></button></td><td data-label="开始时间">{{ dateTime(item.startTime) }}</td><td data-label="总耗时">{{ formatDuration(item.durationNs) }}</td><td data-label="片段 / 服务">{{ item.spanCount }} / {{ item.serviceCount }}</td><td data-label="错误片段" :class="{ 'error-count': item.errorCount }">{{ item.errorCount }}</td></tr></tbody></table></div>
      <div v-else class="search-state" role="status"><h3>没有找到符合条件的链路</h3><p>可放宽服务、耗时或错误条件，检查时间范围、采样策略与数据保留周期。没有结果不能单独说明应用未启用采集。</p></div>
    </template>
    <div v-else class="search-state" role="status">选择业务命名空间和时间范围，按服务、总耗时或错误状态搜索。</div>
  </section>
</template>

<script setup lang="ts">
import type { TracingSearchItem, TracingSearchResult } from '@/api/kubernetesTracing'
import { formatDuration } from './tracingModel'
defineProps<{ result: TracingSearchResult | null; loading: boolean; failure: { status: number; code: string; message: string } | null }>()
const emit = defineEmits<{ select: [item: TracingSearchItem]; direct: [] }>()
function dateTime(value: string) { const date = new Date(value); return Number.isFinite(date.getTime()) ? date.toLocaleString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false }) : value }
</script>

<style scoped>
.trace-search-results { border:1px solid var(--trace-line); border-radius:8px; background:var(--trace-panel); overflow:hidden; }.trace-search-results header { padding:16px; border-bottom:1px solid var(--trace-line); }h2 { font-size:15px; font-weight:600; }h2 span { margin-left:8px; font-size:12px; font-weight:400; color:var(--trace-muted); }header p { font-size:12px; color:var(--trace-muted); line-height:1.7; margin-top:5px; }.search-state { padding:30px 20px; color:var(--trace-muted); font-size:13px; line-height:1.8; }.search-state h3 { color:var(--trace-ink); font-size:16px; font-weight:500; margin-bottom:8px; }.search-state button { margin-top:14px; }.failure h3,.error-count { color:var(--trace-error); }.search-notice { padding:12px 16px; background:var(--trace-warn-bg); color:var(--trace-warn); font-size:12px; line-height:1.7; }.search-table { overflow:auto; }table { width:100%; border-collapse:collapse; text-align:left; font-size:12px; }th { font-weight:500; color:var(--trace-muted); background:var(--trace-subtle); }th,td { padding:12px 16px; border-bottom:1px solid var(--trace-line); vertical-align:middle; }td { font-variant-numeric:tabular-nums; }td:first-child { width:42%; min-width:240px; }td button { display:flex; flex-direction:column; gap:3px; border:0; padding:0; background:transparent; color:var(--trace-ink); text-align:left; max-width:100%; }td strong { font-size:13px; font-weight:600; }td span { overflow-wrap:anywhere; }td code { font:11px/1.6 var(--trace-mono); color:var(--trace-muted); overflow-wrap:anywhere; }tbody tr:hover { background:var(--trace-tint); }@media(max-width:700px) { table,tbody,tr,td { display:block; }thead { display:none; }tbody tr { padding:12px 16px; border-bottom:1px solid var(--trace-line); }td,td:first-child { width:auto; min-width:0; padding:4px 0; border:0; }td[data-label] { display:flex; justify-content:space-between; gap:12px; }td[data-label]::before { content:attr(data-label); color:var(--trace-muted); }td button { width:100%; padding-bottom:8px; } }
</style>
