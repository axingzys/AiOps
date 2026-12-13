<template>
  <section class="tracing-connection" aria-labelledby="tracing-connection-heading">
    <header><div><h2 id="tracing-connection-heading">链路连接设置</h2><p>选择已授权的集群服务，或平台登记的外部链路数据源。</p></div><button type="button" class="trace-button small" @click="emit('close')">收起设置</button></header>
    <label class="source-type">连接类型<select v-model="connectionKind" name="tracing-source-kind" :disabled="Boolean(busy)"><option value="service">集群内服务</option><option value="external">外部数据源</option></select></label>
    <div v-if="!canConfigure" class="connection-notice" role="status">{{ connectionKind === 'external' ? status.externalSourcesState === 'invalid' ? '平台的外部数据源配置暂不可用，请联系平台管理员检查配置。' : '当前集群没有可选的外部数据源。请平台管理员先登记数据源及当前集群范围。' : '当前集群尚未配置链路只读访问。请由平台管理员配置允许访问的 Tempo Service 后，再测试连接。' }}</div>
    <form @submit.prevent="test">
      <fieldset :disabled="Boolean(busy) || !canConfigure">
        <template v-if="connectionKind === 'service'">
        <label v-if="status.availableServices?.length" class="service-picker">已接入的数据源<select v-model="selectedService" name="tempo-service"><option value="" disabled>请选择数据源</option><option v-for="target in status.availableServices" :key="serviceKey(target)" :value="serviceKey(target)">{{ target.namespace }}/{{ target.name }}:{{ target.port }}</option></select></label>
        <label>数据源命名空间<input v-model.trim="form.namespace" required maxlength="63" placeholder="例如 observability" autocomplete="off" /></label>
        <label>Tempo Service<input v-model.trim="form.serviceName" required maxlength="253" placeholder="例如 tempo-query-frontend" autocomplete="off" /></label>
        <label>Service 端口<input v-model.number="form.port" type="number" min="1" max="65535" required /></label>
        <label>数据范围<select v-model="form.dataScope.mode"><option value="dedicated">独立数据源：仅当前集群</option><option value="shared">共享数据源：多个集群</option></select></label>
        <template v-if="form.dataScope.mode === 'shared'"><label>集群属性<input v-model.trim="form.dataScope.clusterAttribute" required placeholder="例如 k8s.cluster.name" maxlength="128" /></label><label>当前集群属性值<input v-model.trim="form.dataScope.clusterValue" required placeholder="填写上报数据中的准确值" maxlength="256" /></label></template>
        </template>
        <template v-else>
          <label class="service-picker">平台登记的数据源<select v-model="form.externalSourceId" name="tracing-external-source" required><option value="" disabled>选择可用于当前集群的数据源</option><option v-for="source in status.externalSources || []" :key="source.id" :value="source.id">{{ source.name }}</option></select></label>
          <div v-if="selectedExternal" class="external-summary"><dl><dt>服务地址</dt><dd>{{ selectedExternal.endpointOrigin }}</dd><dt>认证</dt><dd>{{ authLabel(selectedExternal.authMode) }} · {{ selectedExternal.tenantConfigured ? '已配置租户' : '未配置租户' }}</dd><dt>连接加密</dt><dd>{{ tlsLabel(selectedExternal.tlsMode) }}</dd><dt>当前集群范围</dt><dd>{{ selectedExternal.dataScope.clusterAttribute }} = {{ selectedExternal.dataScope.clusterValue }}</dd></dl><p>集群范围和认证由平台管理，浏览器仅提交所选数据源编号。</p></div>
        </template>
      </fieldset>
      <p class="connection-help">{{ connectionKind === 'service' ? '数据源命名空间用于定位 Tempo 服务；查询条件中的业务命名空间用于限制链路数据。' : '外部数据源的认证、租户和证书由服务器管理；此处无需填写凭据或地址。' }}连接成功后，还需确认应用持续上报链路及资源归属信息。</p>
      <p v-if="error" role="alert" class="connection-error">{{ error }}</p><p v-if="tested" role="status" class="connection-success">连接测试通过，可以保存。</p>
      <footer><button type="submit" class="trace-button" :disabled="Boolean(busy) || !valid || !canConfigure">{{ busy === 'test' ? '正在测试…' : '测试连接' }}</button><button type="button" class="trace-button primary" :disabled="Boolean(busy) || !tested || !valid || !canConfigure" @click="save">{{ busy === 'save' ? '正在保存…' : '保存连接' }}</button><button v-if="status.configured && !confirmUnbind" type="button" class="trace-button danger" :disabled="Boolean(busy)" @click="confirmUnbind = true">解绑连接</button></footer>
    </form>
    <div v-if="confirmUnbind" class="unbind-confirm" role="group" aria-label="确认解绑链路连接"><p>解绑后，OpsHub 将停止查询此数据源；Tempo 中的数据不受影响。</p><button type="button" class="trace-button danger" :disabled="Boolean(busy)" @click="unbind">{{ busy === 'unbind' ? '正在解绑…' : '确认解绑' }}</button><button type="button" class="trace-button" :disabled="Boolean(busy)" @click="confirmUnbind = false">取消</button></div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { saveTracingConnection, testTracingConnection, unbindTracingConnection, type TracingConnection, type TracingStatus } from '@/api/kubernetesTracing'
import { tracingError, validNamespace } from './tracingModel'
const props = defineProps<{ clusterId: number; status: TracingStatus }>()
const emit = defineEmits<{ saved: [status: TracingStatus]; close: [] }>()
const form = reactive<TracingConnection>({ namespace: '', serviceName: '', port: 3200, externalSourceId: '', dataScope: { mode: 'dedicated' } })
const connectionKind = computed({ get: () => form.kind || 'service', set: (kind: 'service' | 'external') => { form.kind = kind; if (kind === 'external') applyExternalScope() } })
const selectedExternal = computed(() => props.status.externalSources?.find(source => source.id === form.externalSourceId))
const busy = ref(''), error = ref(''), tested = ref(false), confirmUnbind = ref(false)
let controller: AbortController | undefined
type AvailableService = NonNullable<TracingStatus['availableServices']>[number]
const serviceKey = (target: AvailableService) => `${target.namespace}/${target.name}:${target.port}`
const canConfigure = computed(() => connectionKind.value === 'external' ? Boolean(props.status.externalSources?.length) && props.status.externalSourcesState !== 'invalid' : (props.status.connection?.kind !== 'external' && props.status.readOnlyConfigured) || Boolean(props.status.availableServices?.length))
const selectedService = computed({
  get: () => {
    const target = props.status.availableServices?.find(candidate => candidate.namespace === form.namespace && candidate.name === form.serviceName && Number(candidate.port) === form.port)
    return target ? serviceKey(target) : ''
  },
  set: (key: string) => {
    const target = props.status.availableServices?.find(candidate => serviceKey(candidate) === key)
    if (target) Object.assign(form, { namespace: target.namespace, serviceName: target.name, port: Number(target.port) })
  },
})
const valid = computed(() => connectionKind.value === 'external' ? Boolean(selectedExternal.value) : validNamespace(form.namespace || '') && /^[a-z0-9](?:[-a-z0-9.]{0,251}[a-z0-9])?$/.test(form.serviceName || '') && Number.isInteger(form.port) && form.port > 0 && form.port < 65536 && (form.dataScope.mode === 'dedicated' || Boolean(form.dataScope.clusterAttribute?.trim() && form.dataScope.clusterValue?.trim())))
watch(() => [props.clusterId, props.status.generation], () => {
  controller?.abort(); busy.value = ''; error.value = ''; tested.value = false; confirmUnbind.value = false
  Object.assign(form, { kind: undefined, externalSourceId: '', namespace: '', serviceName: '', port: 3200, dataScope: { mode: 'dedicated' } }, props.status.connection ? JSON.parse(JSON.stringify(props.status.connection)) : {})
  if (!props.status.connection && props.status.availableServices?.length === 1) selectedService.value = serviceKey(props.status.availableServices[0]!)
}, { immediate: true })
watch(form, () => { tested.value = false; error.value = '' }, { deep: true, flush: 'sync' })
watch(() => form.externalSourceId, applyExternalScope)
function applyExternalScope() { if (selectedExternal.value && connectionKind.value === 'external') form.dataScope = { ...selectedExternal.value.dataScope } }
function authLabel(value: string) { return ({ none: '无额外认证', bearer: '令牌认证', basic: '用户名密码认证' } as Record<string, string>)[value] || '由平台配置' }
function tlsLabel(value: string) { return ({ system: '系统信任证书', 'custom-ca': '指定信任证书', mtls: '双向证书认证', 'plain-http': 'HTTP（未加密）' } as Record<string, string>)[value] || '由平台配置' }
function payload(): TracingConnection { return connectionKind.value === 'external' ? { kind: 'external', externalSourceId: selectedExternal.value!.id, dataScope: { ...selectedExternal.value!.dataScope } } : { namespace: form.namespace, serviceName: form.serviceName, port: form.port, dataScope: form.dataScope.mode === 'dedicated' ? { mode: 'dedicated' } : { ...form.dataScope } } }
async function run(action: 'test' | 'save' | 'unbind') {
  controller?.abort(); const request = new AbortController(); controller = request; const clusterId = props.clusterId
  busy.value = action; error.value = ''
  try {
    const status = action === 'test' ? await testTracingConnection(clusterId, payload(), request.signal) : action === 'save' ? await saveTracingConnection(clusterId, { ...payload(), expectedGeneration: props.status.generation }, request.signal) : await unbindTracingConnection(clusterId, props.status.generation, request.signal)
    if (request.signal.aborted || clusterId !== props.clusterId) return
    if (action === 'test') tested.value = true
    else { confirmUnbind.value = false; emit('saved', status) }
  } catch (cause) { if (!request.signal.aborted && clusterId === props.clusterId) { tested.value = false; error.value = tracingError(cause).message } }
  finally { if (controller === request) busy.value = '' }
}
function test() { if (canConfigure.value && valid.value && !busy.value) void run('test') }
function save() { if (canConfigure.value && tested.value && valid.value && !busy.value) void run('save') }
function unbind() { if (!busy.value) void run('unbind') }
onBeforeUnmount(() => controller?.abort())
</script>

<style scoped>
.service-picker { grid-column: 1 / -1; }
.source-type { max-width:360px; margin-bottom:16px; }.external-summary { grid-column:1 / -1; padding:12px; background:var(--trace-subtle); border:1px solid var(--trace-line); border-radius:5px; }.external-summary dl { display:grid; grid-template-columns:100px minmax(0,1fr); gap:7px 12px; font-size:12px; }.external-summary dt { color:var(--trace-muted); }.external-summary dd { overflow-wrap:anywhere; }.external-summary p { font-size:12px; margin-top:12px; color:var(--trace-muted); }
.tracing-connection { background:var(--trace-panel); border:1px solid var(--trace-line); border-radius:8px; padding:18px; }.tracing-connection header { display:flex; align-items:center; justify-content:space-between; gap:12px; margin-bottom:16px; }.tracing-connection h2 { font-size:15px; }.tracing-connection header p,.connection-help { margin-top:6px; color:var(--trace-muted); font-size:12px; line-height:1.7; }.tracing-connection fieldset { border:0; padding:0; margin:0; display:grid; grid-template-columns:repeat(4,minmax(0,1fr)); gap:14px; }.tracing-connection label { display:flex; flex-direction:column; gap:7px; color:var(--trace-muted); font-size:12px; }.tracing-connection input,.tracing-connection select { width:100%; min-width:0; height:36px; border:1px solid var(--trace-line); border-radius:5px; background:var(--trace-panel); padding:0 10px; color:var(--trace-ink); font:inherit; }.tracing-connection footer { display:flex; gap:8px; margin-top:14px; flex-wrap:wrap; }.connection-notice,.unbind-confirm { padding:12px; background:var(--trace-warn-bg); color:var(--trace-warn); border-radius:5px; margin-bottom:14px; font-size:12px; line-height:1.7; }.connection-error { color:var(--trace-error); font-size:12px; margin-top:10px; }.connection-success { color:var(--trace-success); font-size:12px; margin-top:10px; }.unbind-confirm { margin-top:14px; margin-bottom:0; }.unbind-confirm p { margin-bottom:8px; }.unbind-confirm button { margin-right:8px; }
@media(max-width:1000px) { .tracing-connection fieldset { grid-template-columns:repeat(2,minmax(0,1fr)); } } @media(max-width:600px) { .tracing-connection { padding:12px; }.tracing-connection fieldset { grid-template-columns:1fr; } }
</style>
