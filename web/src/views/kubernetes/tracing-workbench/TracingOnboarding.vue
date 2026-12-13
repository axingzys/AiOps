<template>
  <section class="tracing-onboarding" data-testid="tracing-diagnostics" aria-labelledby="tracing-diagnostics-heading">
    <header><div><h2 id="tracing-diagnostics-heading">接入诊断</h2><p>检查当前连接与所选业务范围。没有查到数据时，需要结合采样、时间范围和上报记录判断。</p></div><button type="button" class="trace-button small" data-testid="tracing-diagnostics-refresh" :disabled="loading" @click="diagnose">{{ loading ? '正在检查…' : '重新检查' }}</button></header>
    <p v-if="loading" class="diagnostic-message" role="status">正在检查数据源与资源归属…</p>
    <div v-else-if="error" class="diagnostic-message failure" role="alert">{{ error }}</div>
    <template v-if="diagnostics">
      <ol class="diagnostic-checks"><li v-for="check in diagnostics.checks" :key="check.key"><span class="check-status" :class="check.status">{{ checkLabel(check.status) }}</span><div><h3>{{ check.title }}</h3><p>{{ check.message }}</p></div></li></ol>
      <ul v-if="diagnostics.suggestions?.length" class="diagnostic-suggestions"><li v-for="suggestion in diagnostics.suggestions" :key="suggestion">{{ suggestion }}</li></ul>
      <p class="checked-at">检查时间：{{ formatTime(diagnostics.checkedAt) }}（北京时间）</p>
    </template>
    <details class="onboarding-guide" data-testid="tracing-guide"><summary>接入与部署指引</summary><div class="guide-body">
      <div class="guide-paths" role="group" aria-label="选择接入方式"><button v-for="path in paths" :key="path.value" type="button" :aria-pressed="guidePath === path.value" @click="guidePath = path.value">{{ path.label }}</button></div>
      <ol v-if="guidePath === 'existing'"><li>确认现有 Tempo 的查询 Service 与端口，由平台管理员加入只读访问允许列表。</li><li>在“连接设置”中选择已接入的数据源，确认独立或共享集群范围，测试后保存。</li><li>通过已知 Trace ID 或条件搜索验证；同时检查应用是否上报命名空间、Pod 与服务信息。</li></ol>
      <ol v-else-if="guidePath === 'self'"><li>由集群管理员规划 Tempo 存储、保留周期、容量及访问方式，并部署 Tempo 与 OpenTelemetry Collector。</li><li>为应用启用对应语言的 OpenTelemetry SDK 或自动插桩，将采集端点指向 Collector。</li><li>采集器补充 Kubernetes 资源归属，确保跨服务传播追踪上下文；完成后按“已有 Tempo”接入查询服务。</li></ol>
      <ol v-else><li>由平台管理员在服务器受控数据源池中登记外部 Tempo 查询地址、认证、证书和租户。</li><li>登记当前集群的共享资源属性及准确值，再在“连接设置”中选择“外部数据源”。</li><li>为应用或采集器配置相应上报端点，确认租户与集群属性一致。查询连接与采集连接需分别验证。</li></ol>
      <p class="guide-boundary">此向导提供配置指引，不执行安装或修改集群。下面的示例需要合并到应用的容器环境变量，并配合已启用的 SDK 或自动插桩。</p>
      <div class="snippet-fields"><label>应用服务名<input v-model.trim="serviceName" maxlength="128" placeholder="例如 report-api" /></label><label>采集端点<input v-model.trim="collectorEndpoint" maxlength="256" placeholder="http://otel-collector.observability.svc:4318" /></label></div>
      <div class="snippet-heading"><h3>应用环境变量示例</h3><button type="button" class="trace-button small" data-testid="tracing-guide-copy" :disabled="Boolean(snippetWarning)" @click="copySnippet">{{ copied ? '已复制配置' : '复制配置' }}</button></div>
      <p v-if="snippetWarning" class="guide-boundary" role="status">{{ snippetWarning }}</p>
      <pre v-else class="guide-snippet" tabindex="0" aria-label="应用链路采集环境变量示例">{{ applicationSnippet }}</pre><p v-if="copyError" class="failure" role="alert">{{ copyError }}</p>
      <p class="guide-boundary">共享数据源必须使用平台指定的集群属性。日志需输出 trace_id 与 span_id；只有环境变量并不能保证应用已经启用埋点。</p>
    </div></details>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { getTracingDiagnostics, type TracingDiagnostics, type TracingStatus } from '@/api/kubernetesTracing'
import { copyLogText } from '../logging-workbench/loggingPresentation'
import { tracingError } from './tracingModel'
const props = defineProps<{ clusterId: number; namespace: string; start: string; end: string; status: TracingStatus | null }>()
const emit = defineEmits<{ denied: [] }>()
const loading = ref(false), diagnostics = ref<TracingDiagnostics | null>(null), error = ref('')
const guidePath = ref('existing'), serviceName = ref(''), collectorEndpoint = ref(''), copied = ref(false), copyError = ref('')
const paths = [{ value: 'existing', label: '已有 Tempo' }, { value: 'self', label: '自建采集与存储' }, { value: 'external', label: '外部数据源' }]
let controller: AbortController | undefined
const snippetWarning = computed(() => {
  const scope = props.status?.connection?.dataScope
  if (scope?.mode !== 'shared') return ''
  if (!scope.clusterAttribute || !scope.clusterValue) return '当前共享数据源缺少集群归属属性，暂不能生成配置。请先完成连接设置。'
  return /[,=\r\n]|\$\(/.test(`${scope.clusterAttribute}${scope.clusterValue}`) ? '当前集群归属属性含有分隔符或环境变量表达式，无法安全生成环境变量示例。请由管理员在 SDK 或 Collector 中使用结构化资源属性配置，保持属性名和值与连接设置完全一致。' : ''
})
const applicationSnippet = computed(() => {
  if (snippetWarning.value) return ''
  const scope = props.status?.connection?.dataScope
  const attribute = scope?.mode === 'shared' && scope.clusterAttribute ? scope.clusterAttribute : 'k8s.cluster.name'
  const value = scope?.mode === 'shared' && scope.clusterValue ? scope.clusterValue : '<实际集群名称>'
  return `# 合并到 Deployment 中目标容器的 env；请替换尖括号占位值\nenv:\n  - name: POD_NAMESPACE\n    valueFrom:\n      fieldRef:\n        fieldPath: metadata.namespace\n  - name: POD_NAME\n    valueFrom:\n      fieldRef:\n        fieldPath: metadata.name\n  - name: OTEL_SERVICE_NAME\n    value: ${JSON.stringify(serviceName.value || '<应用服务名>')}\n  - name: OTEL_RESOURCE_ATTRIBUTES\n    value: ${JSON.stringify(`k8s.namespace.name=$(POD_NAMESPACE),k8s.pod.name=$(POD_NAME),${attribute}=${value}`)}\n  - name: OTEL_EXPORTER_OTLP_PROTOCOL\n    value: "http/protobuf"\n  - name: OTEL_EXPORTER_OTLP_ENDPOINT\n    value: ${JSON.stringify(collectorEndpoint.value || 'http://<Collector-Service>.<命名空间>.svc:4318')}`
})
async function diagnose() {
  controller?.abort(); const request = new AbortController(); controller = request
  diagnostics.value = null; error.value = ''; loading.value = true
  if (!Number.isFinite(Date.parse(props.start)) || !Number.isFinite(Date.parse(props.end)) || Date.parse(props.end) <= Date.parse(props.start)) { error.value = '请先选择有效的起止时间，再运行诊断。'; loading.value = false; return }
  try {
    const result = await getTracingDiagnostics(props.clusterId, { namespace: props.namespace || undefined, start: props.start, end: props.end }, request.signal)
    if (!request.signal.aborted) diagnostics.value = result
  } catch (cause) { if (!request.signal.aborted) { const failure = tracingError(cause); error.value = failure.message; if (failure.status === 403) emit('denied') } }
  finally { if (controller === request) loading.value = false }
}
const checkLabel = (status: string) => ({ pass: '通过', warning: '需关注', error: '异常', unknown: '待确认' } as Record<string, string>)[status] || '待确认'
function formatTime(value: string) { const date = new Date(value); return Number.isFinite(date.getTime()) ? date.toLocaleString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false }) : value }
async function copySnippet() { if (snippetWarning.value) return; copied.value = await copyLogText(applicationSnippet.value); copyError.value = copied.value ? '' : '复制失败，可在示例区域手动选择并复制。' }
watch(() => [props.clusterId, props.namespace, props.start, props.end, props.status?.generation], () => { copied.value = false; void diagnose() }, { immediate: true })
watch([serviceName, collectorEndpoint], () => { copied.value = false })
onBeforeUnmount(() => controller?.abort())
</script>

<style scoped>
.tracing-onboarding { background:var(--trace-panel); border:1px solid var(--trace-line); border-radius:8px; overflow:hidden; }.tracing-onboarding header { display:flex; justify-content:space-between; align-items:center; gap:16px; padding:16px; }.tracing-onboarding h2 { font-size:15px; font-weight:600; }.tracing-onboarding header p { margin-top:5px; color:var(--trace-muted); font-size:12px; line-height:1.7; max-width:800px; }.tracing-onboarding header button { flex:none; }.diagnostic-message { padding:8px 16px 16px; font-size:12px; color:var(--trace-muted); }.diagnostic-checks { list-style:none; padding:0 16px; margin:0; }.diagnostic-checks li { display:flex; align-items:start; gap:12px; padding:12px 0; border-top:1px solid var(--trace-line); }.diagnostic-checks h3 { font-size:13px; font-weight:500; }.diagnostic-checks p { font-size:12px; line-height:1.7; color:var(--trace-muted); margin-top:4px; }.check-status { flex:none; min-width:48px; text-align:center; padding:2px 5px; border:1px solid var(--trace-line); border-radius:4px; color:var(--trace-muted); font-size:11px; }.check-status.pass { color:var(--trace-success); }.check-status.error,.failure { color:var(--trace-error); }.check-status.warning { color:var(--trace-warn); }.diagnostic-suggestions { margin:12px 16px 8px 34px; color:var(--trace-muted); font-size:12px; line-height:1.8; }.checked-at { margin:12px 16px; font-size:11px; color:var(--trace-muted); }.onboarding-guide { border-top:1px solid var(--trace-line); }.onboarding-guide summary { padding:14px 16px; font-size:13px; cursor:pointer; }.guide-body { padding:0 16px 16px; }.guide-paths { display:flex; flex-wrap:wrap; gap:4px; margin-bottom:14px; }.guide-paths button { border:1px solid var(--trace-line); border-radius:5px; padding:7px 10px; color:var(--trace-muted); background:var(--trace-panel); font-size:12px; }.guide-paths button[aria-pressed=true] { background:var(--trace-tint); color:var(--trace-ink); border-color:var(--trace-bar); }.guide-body ol { margin-left:20px; color:var(--trace-ink); font-size:12px; line-height:1.9; }.guide-boundary { margin:12px 0; color:var(--trace-muted); font-size:12px; line-height:1.8; }.snippet-fields { display:flex; flex-wrap:wrap; gap:12px; }.snippet-fields label { display:flex; flex:1 1 240px; flex-direction:column; gap:7px; font-size:12px; color:var(--trace-muted); }.snippet-fields input { width:100%; min-width:0; height:36px; border:1px solid var(--trace-line); border-radius:5px; padding:7px 9px; color:var(--trace-ink); background:var(--trace-panel); font-size:12px; }.snippet-heading { display:flex; align-items:center; justify-content:space-between; gap:12px; margin:16px 0 8px; }.snippet-heading h3 { font-size:13px; font-weight:500; }.guide-snippet { max-height:330px; overflow:auto; padding:14px; font:12px/1.7 var(--trace-mono); background:var(--trace-subtle); border:1px solid var(--trace-line); border-radius:5px; white-space:pre-wrap; overflow-wrap:anywhere; }.failure { font-size:12px; }@media(max-width:600px) { .tracing-onboarding header { align-items:start; flex-direction:column; gap:10px; } }
</style>
