<template>
  <div class="metrics-capability" aria-live="polite">
    <el-alert v-if="resolvedMessage" :type="resolvedType" show-icon :closable="false" :title="resolvedMessage">
      <template v-if="status && status.state !== 'ready'" #default>
        <span v-if="version">Kubernetes {{ version }} · </span>
        <span v-if="status.state === 'not_provided'">由管理员选择兼容版本并部署；部署后重新检测即可使用，无需填写 Metrics Server 地址。自动刷新开启时每 60 秒重新检测。</span>
        <el-button link type="primary" @click="$emit('retry')">重新检测</el-button>
        <a v-if="status.state === 'not_provided'" href="https://github.com/kubernetes-sigs/metrics-server#compatibility-matrix" target="_blank" rel="noopener noreferrer">查看兼容版本与部署文档</a>
      </template>
    </el-alert>
    <div v-if="status" class="metrics-sample">
      <span>当前指标：{{ stateLabel }}</span>
      <span v-if="status.coverage">已获取 {{ status.coverage.available }} / {{ status.coverage.expected }} 个样本{{ status.state === 'partial' ? '（合计仅含已采集部分）' : '' }}</span>
      <span>采样时间：{{ status.sampledAt ? new Date(status.sampledAt).toLocaleString() : '—' }}</span>
      <template v-if="!compact">
        <span v-if="status.windowSeconds">CPU 采样窗口 {{ status.windowSeconds }} 秒</span>
        <span>内存口径：working set</span>
        <span v-if="containerScope === 'regular_containers'">当前值统计普通容器；不含 init / 原生 sidecar 容器。</span>
      </template>
      <details v-else><summary>统计口径 · Metrics API</summary><p>CPU 采样窗口 {{ status.windowSeconds || '未知' }} 秒；内存口径为 working set。<span v-if="containerScope === 'regular_containers'">当前值统计普通容器；不含 init / 原生 sidecar 容器。</span></p></details>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { ResourceMetricsStatus } from '@/api/kubernetes'
const props = withDefaults(defineProps<{
  status?: ResourceMetricsStatus
  version?: string
  containerScope?: string
  message?: string
  type?: 'success' | 'warning' | 'info' | 'error'
  compact?: boolean
}>(), { message: '', version: '', type: 'info' })
defineEmits<{ (event: 'retry'): void }>()
const labels: Record<ResourceMetricsStatus['state'], string> = {
  checking: '正在检测', ready: '可用', not_provided: '未提供', forbidden: '无读取权限',
  connection_error: '连接异常', unavailable: '服务不可用', unknown: '状态未确认', no_sample: '等待采集', partial: '部分指标暂缺', stale: '数据已过期'
}
const messages: Partial<Record<ResourceMetricsStatus['state'], string>> = {
  not_provided: '当前集群未提供资源指标，请管理员部署兼容的 Metrics Server 或其他兼容组件。',
  forbidden: '当前账号没有读取此资源指标的权限，请联系管理员授权。',
  connection_error: '集群连接或身份校验异常，暂时无法获取资源指标。',
  unavailable: '资源指标服务暂不可用，请检查提供组件的运行状态和采集连接。',
  unknown: '暂时无法确认资源指标服务状态。', no_sample: '等待采集：当前资源暂无指标样本。',
  partial: '部分指标暂缺，有效资源继续展示；合计仅含已采集部分。', stale: '数据已过期，请留意采样时间。'
}
const stateLabel = computed(() => props.status ? labels[props.status.state] || props.status.state : '')
const resolvedMessage = computed(() => props.status?.state === 'ready' ? '' : props.status?.message || (props.status && messages[props.status.state]) || props.message)
const resolvedType = computed(() => props.status ? (['no_sample', 'checking'].includes(props.status.state) ? 'info' : 'warning') : props.type)
</script>
<style scoped>
.metrics-sample { display: flex; flex-wrap: wrap; gap: 6px 18px; margin-top: 10px; color: #606266; font-size: 12px; }
summary { cursor: pointer; } details p { max-width: 600px; line-height: 1.7; }
a { color: #337ecc; margin-left: 10px; }
</style>
