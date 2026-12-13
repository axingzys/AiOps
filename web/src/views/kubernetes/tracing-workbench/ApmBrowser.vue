<template>
  <section class="apm-panel" data-testid="apm-browser" aria-label="浏览器请求指标">
    <header class="apm-panel-head">
      <div class="apm-detail-heading">
        <button type="button" class="apm-link" @click="emit('back')">← 返回浏览器服务列表</button>
        <h2 class="apm-name">{{ query.serviceName }}</h2>
        <p class="apm-note">浏览器 Fetch / XHR · {{ observedTime(query.start) }} 至 {{ observedTime(query.end) }}（北京时间）</p>
      </div>
      <div v-if="traceReady" class="apm-entity-actions">
        <el-button @click="emit('search', false)">查浏览器链路</el-button>
        <el-button v-if="(result?.summary?.failedRequests ?? 0) > 0" @click="emit('search', true)">查失败链路</el-button>
      </div>
      <span v-else class="apm-note">链路查询尚未就绪</span>
    </header>
    <el-alert v-if="failure" type="error" :title="failure" :closable="false" show-icon><el-button link @click="refresh">重试</el-button></el-alert>
    <p v-for="warning in result?.warnings" :key="warning" class="apm-note" role="status">{{ warning }}</p>
    <p v-if="result && result.summary?.requests == null" class="apm-note" role="status">本时段没有该服务的浏览器请求样本。</p>
    <dl v-loading="loading" class="apm-summary apm-browser-summary">
      <div>
        <dt>浏览器请求总数</dt>
        <dd>{{ requestCount(result?.summary?.requests) }} <small>次</small></dd>
        <dd v-if="result?.summary?.failedRequests != null" class="apm-summary-note">{{ requestCount(result.summary.failedRequests) }} 次失败</dd>
      </div>
      <div><dt>窗口末一分钟成功率</dt><dd>{{ metric(result?.lastMinute?.successRate) }} <small>%</small></dd></div>
      <div><dt>窗口末一分钟平均耗时</dt><dd>{{ metric(result?.lastMinute?.avgMs) }} <small>ms</small></dd></div>
    </dl>
  </section>
  <ApmTrends v-if="result?.trends?.length" view="browser" :window="result.window" :points="result.trends" />
</template>

<script setup lang="ts">
import { getApmBrowser, type ApmServiceQuery } from '@/api/kubernetesApm'
import { metric, observedTime, requestCount, useApmResult } from './apmPresentation'
import ApmTrends from './ApmTrends.vue'

const props = defineProps<{ clusterId: number; query: ApmServiceQuery; traceReady: boolean; revision: number }>()
const emit = defineEmits<{ back: []; search: [errorsOnly: boolean] }>()
const { result, loading, failure, refresh } = useApmResult(
  () => JSON.stringify([props.clusterId, props.query, props.revision]),
  signal => getApmBrowser(props.clusterId, props.query, signal),
)
</script>

<style scoped>
.apm .apm-browser-summary { grid-template-columns: repeat(3, minmax(0, 1fr)) }
@container (max-width: 540px) {
  .apm .apm-browser-summary { grid-template-columns: minmax(0, 1fr) }
}
</style>
